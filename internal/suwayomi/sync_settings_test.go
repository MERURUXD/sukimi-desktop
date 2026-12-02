package suwayomi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncGraphQLRequest struct {
	OperationName string
	Variables     map[string]any
	Query         string
}

type syncGraphQLServer struct {
	mu        sync.Mutex
	requests  []syncGraphQLRequest
	responses map[string]string
}

func (s *syncGraphQLServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var request syncGraphQLRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.requests = append(s.requests, request)
	response, ok := s.responses[request.OperationName]
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if !ok {
		fmt.Fprintf(w, `{"errors":[{"message":"unknown operation"}],"data":null}`)
		return
	}
	fmt.Fprint(w, response)
}

func (s *syncGraphQLServer) Requests() []syncGraphQLRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]syncGraphQLRequest(nil), s.requests...)
}

func newSyncTestClient(t *testing.T, responses map[string]string) (*Session, *syncGraphQLServer) {
	t.Helper()
	fake := &syncGraphQLServer{responses: responses}
	server := httptest.NewServer(fake)
	t.Cleanup(func() {
		for _, request := range fake.Requests() {
			checkSettingsTestOperation(t, request.OperationName, request.Query)
		}
	})
	t.Cleanup(server.Close)
	return NewSession(server.URL, backend.AuthNone, &backend.MemoryTokens{}, nil), fake
}

func syncSettingsJSON(overrides map[string]any) map[string]any {
	value := map[string]any{
		"syncYomiEnabled":                 true,
		"syncYomiHost":                    "https://sync.example.test",
		"syncInterval":                    "PT15M",
		"syncDataManga":                   true,
		"syncDataChapters":                true,
		"syncDataHistory":                 false,
		"syncDataCategories":              true,
		"syncDataTracking":                false,
		"koreaderSyncChecksumMethod":      "BINARY",
		"koreaderSyncPercentageTolerance": 0.01,
		"koreaderSyncStrategyForward":     "PROMPT",
		"koreaderSyncStrategyBackward":    "DISABLED",
	}
	for key, item := range overrides {
		value[key] = item
	}
	return value
}

func syncJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func syncDataJSON(t *testing.T, wrapper string, value any) string {
	t.Helper()
	return syncJSON(t, map[string]any{"data": map[string]any{wrapper: value}})
}

func TestReadSyncSettingsUsesAccountScopeOrLegacyGlobal(t *testing.T) {
	tests := []struct {
		name       string
		access     backend.DownloadSettingsAccess
		operation  string
		wrapper    string
		legacyRead bool
	}{
		{name: "现代账号", access: backend.DownloadSettingsAccess{UserID: 7}, operation: "SyncSettingsUserRead", wrapper: "userSettings"},
		{name: "旧版全局", access: backend.DownloadSettingsAccess{Legacy: true, CanManageGlobal: true}, operation: "SyncSettingsLegacyRead", wrapper: "settings", legacyRead: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			settings := syncSettingsJSON(nil)
			client, fake := newSyncTestClient(t, map[string]string{
				test.operation: syncDataJSON(t, test.wrapper, settings),
			})
			got, err := ReadSyncSettings(context.Background(), client, test.access)
			if err != nil {
				t.Fatal(err)
			}
			if got.SyncYomi.Host != "https://sync.example.test" ||
				got.SyncYomi.Interval != "PT15M" ||
				got.SyncYomi.Data.History ||
				!got.SyncYomi.Data.Categories ||
				got.KOReader.StrategyBackward != backend.KoreaderConflictDisabled {
				t.Fatalf("同步设置 = %+v", got)
			}
			requests := fake.Requests()
			if len(requests) != 1 || requests[0].OperationName != test.operation {
				t.Fatalf("请求 = %+v", requests)
			}
			if strings.Contains(requests[0].Query, "syncYomiApiKey") {
				t.Fatal("读取同步设置时查询了 API key")
			}
			if test.legacyRead && !strings.Contains(requests[0].Query, "settings") {
				t.Fatal("旧版没有读取全局设置")
			}
			if !test.legacyRead && !strings.Contains(requests[0].Query, "userSettings") {
				t.Fatal("现代服务端没有读取当前账号设置")
			}
		})
	}
}

func TestSaveSyncSettingsWritesOnlyExplicitAPIKey(t *testing.T) {
	tests := []struct {
		name      string
		access    backend.DownloadSettingsAccess
		operation string
		wrapper   string
	}{
		{name: "现代账号", access: backend.DownloadSettingsAccess{UserID: 7}, operation: "SyncSettingsUserSave", wrapper: "setUserSettings"},
		{name: "旧版全局", access: backend.DownloadSettingsAccess{Legacy: true, CanManageGlobal: true}, operation: "SyncSettingsLegacySave", wrapper: "setSettings"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			host := "https://new.example.test"
			enabled := false
			tolerance := 0.25
			strategy := backend.KoreaderConflictDisabled
			patch := backend.SyncSettingsPatch{
				SyncYomiEnabled:                 &enabled,
				SyncYomiHost:                    &host,
				KoreaderSyncPercentageTolerance: &tolerance,
				KoreaderSyncStrategyBackward:    &strategy,
			}
			updated := syncSettingsJSON(map[string]any{
				"syncYomiEnabled":                 false,
				"syncYomiHost":                    host,
				"koreaderSyncPercentageTolerance": tolerance,
				"koreaderSyncStrategyBackward":    "DISABLED",
			})
			responseValue := map[string]any{"userSettings": updated}
			if test.access.Legacy {
				responseValue = map[string]any{"settings": updated}
			}
			client, fake := newSyncTestClient(t, map[string]string{
				test.operation: syncDataJSON(t, test.wrapper, responseValue),
			})
			apiKey := "demo-sync-api-key"
			got, err := SaveSyncSettings(context.Background(), client, test.access, patch, &apiKey)
			if err != nil {
				t.Fatal(err)
			}
			if got.SyncYomi.Enabled || got.SyncYomi.Host != host || got.KOReader.PercentageTolerance != tolerance {
				t.Fatalf("保存结果 = %+v", got)
			}
			if got.KOReader.StrategyBackward != backend.KoreaderConflictDisabled {
				t.Fatalf("禁用策略没有保存：%+v", got.KOReader)
			}
			requests := fake.Requests()
			if len(requests) != 1 || requests[0].OperationName != test.operation {
				t.Fatalf("请求 = %+v", requests)
			}
			variables, _ := requests[0].Variables["patch"].(map[string]any)
			if variables["syncYomiApiKey"] != apiKey {
				t.Fatalf("API key 没有原样随本次请求发送")
			}
			if variables["syncYomiHost"] != host || variables["syncYomiEnabled"] != false {
				t.Fatalf("保存变量 = %+v", variables)
			}
			if variables["koreaderSyncStrategyBackward"] != "DISABLED" {
				t.Fatalf("禁用策略没有随保存发送：%+v", variables)
			}
			if strings.Contains(requests[0].Query, "syncYomiApiKey") {
				t.Fatal("保存响应查询了 API key")
			}
		})
	}
}

func TestSaveSyncSettingsOmitsAPIKeyWhenNotExplicit(t *testing.T) {
	host := "https://new.example.test"
	patch := backend.SyncSettingsPatch{SyncYomiHost: &host}
	client, fake := newSyncTestClient(t, map[string]string{
		"SyncSettingsUserSave": syncDataJSON(t, "setUserSettings", map[string]any{
			"userSettings": syncSettingsJSON(map[string]any{"syncYomiHost": host}),
		}),
	})
	if _, err := SaveSyncSettings(context.Background(), client, backend.DownloadSettingsAccess{UserID: 7}, patch, nil); err != nil {
		t.Fatal(err)
	}
	requests := fake.Requests()
	variables, _ := requests[0].Variables["patch"].(map[string]any)
	if _, exists := variables["syncYomiApiKey"]; exists {
		t.Fatal("没有显式输入 API key 时仍然发送了该字段")
	}
}

func TestSyncSettingsRejectsAmbiguousResponses(t *testing.T) {
	client, _ := newSyncTestClient(t, map[string]string{
		"SyncSettingsUserRead": syncDataJSON(t, "userSettings", map[string]any{
			"syncYomiEnabled": true,
		}),
	})
	if _, err := ReadSyncSettings(context.Background(), client, backend.DownloadSettingsAccess{UserID: 7}); err == nil {
		t.Fatal("缺少字段的同步设置响应被接受")
	}

	client, _ = newSyncTestClient(t, map[string]string{
		"SyncSettingsUserRead": syncDataJSON(t, "userSettings", syncSettingsJSON(map[string]any{
			"koreaderSyncPercentageTolerance": 1.5,
		})),
	})
	if _, err := ReadSyncSettings(context.Background(), client, backend.DownloadSettingsAccess{UserID: 7}); err == nil {
		t.Fatal("越界容差被接受")
	}
}

func TestKoSyncStatusConnectAndDisconnect(t *testing.T) {
	status := map[string]any{
		"isLoggedIn":    true,
		"serverAddress": "https://ko.example.test",
		"username":      "demo-reader",
	}
	client, fake := newSyncTestClient(t, map[string]string{
		"KoSyncStatus":     syncDataJSON(t, "koSyncStatus", status),
		"ConnectKoSync":    syncDataJSON(t, "connectKoSyncAccount", map[string]any{"status": status}),
		"DisconnectKoSync": syncDataJSON(t, "logoutKoSyncAccount", map[string]any{"status": map[string]any{"isLoggedIn": false, "serverAddress": nil, "username": nil}}),
	})
	access := backend.DownloadSettingsAccess{UserID: 7}
	got, err := ReadKoSyncStatus(context.Background(), client, access)
	if err != nil {
		t.Fatal(err)
	}
	if !got.IsLoggedIn || got.Username == nil || *got.Username != "demo-reader" {
		t.Fatalf("KOReader 状态 = %+v", got)
	}

	credentials := backend.KoSyncCredentials{
		ServerAddress: "https://ko.example.test",
		Username:      "demo-reader",
		Password:      "demo-ko-password",
	}
	connected, err := ConnectKoSync(context.Background(), client, access, credentials)
	if err != nil {
		t.Fatal(err)
	}
	if connected.FailureMessage != "" {
		t.Fatal("连接成功时返回了失败说明")
	}
	requests := fake.Requests()
	connect := requests[1]
	input, _ := connect.Variables["input"].(map[string]any)
	if input["password"] != credentials.Password {
		t.Fatal("KOReader 密码没有按网页契约原样发送")
	}
	if strings.Contains(connect.Query, "password") {
		t.Fatal("KOReader 查询或响应选择包含密码")
	}
	if strings.Contains(connect.Query, "message") {
		t.Fatal("KOReader 连接响应选择了可能含凭据的自由文本")
	}

	disconnected, err := DisconnectKoSync(context.Background(), client, access)
	if err != nil {
		t.Fatal(err)
	}
	if disconnected.IsLoggedIn {
		t.Fatal("断开后仍显示已登录")
	}

	failureClient, _ := newSyncTestClient(t, map[string]string{
		"ConnectKoSync": syncDataJSON(t, "connectKoSyncAccount", map[string]any{
			"status": map[string]any{"isLoggedIn": false, "serverAddress": nil, "username": nil},
		}),
	})
	failed, err := ConnectKoSync(context.Background(), failureClient, access, credentials)
	if err != nil {
		t.Fatal(err)
	}
	if failed.FailureMessage != "连接 KOReader 同步账号失败" {
		t.Fatalf("连接失败说明 = %q", failed.FailureMessage)
	}
}

func TestStartSyncAndReadLastSyncStatus(t *testing.T) {
	client, fake := newSyncTestClient(t, map[string]string{
		"StartSync": syncDataJSON(t, "startSync", map[string]any{"result": "SUCCESS"}),
		"LastSyncStatus": syncDataJSON(t, "lastSyncStatus", map[string]any{
			"state":     "SUCCESS",
			"startDate": "1700000000000",
			"endDate":   "1700000005000",
		}),
	})
	access := backend.DownloadSettingsAccess{UserID: 7}
	result, err := StartSync(context.Background(), client, access)
	if err != nil {
		t.Fatal(err)
	}
	if result != backend.StartSyncSuccess {
		t.Fatalf("手动同步结果 = %q", result)
	}
	status, err := ReadLastSyncStatus(context.Background(), client, access)
	if err != nil {
		t.Fatal(err)
	}
	if status == nil ||
		status.State != backend.SyncStateSuccess ||
		!status.StartDate.Equal(time.UnixMilli(1700000000000)) ||
		status.EndDate == nil ||
		!status.EndDate.Equal(time.UnixMilli(1700000005000)) ||
		status.FailureMessage != "" {
		t.Fatalf("同步状态 = %+v", status)
	}
	if len(fake.Requests()) != 2 {
		t.Fatal("创建 controller 或读取设置时自动触发了手动同步")
	}
	if strings.Contains(fake.Requests()[1].Query, "errorMessage") {
		t.Fatal("同步状态查询选择了可能含凭据的自由文本")
	}
}

func TestSyncStatusRejectsMissingOrUnknownState(t *testing.T) {
	client, _ := newSyncTestClient(t, map[string]string{
		"LastSyncStatus": `{"data":{}}`,
	})
	if _, err := ReadLastSyncStatus(context.Background(), client, backend.DownloadSettingsAccess{UserID: 7}); err == nil {
		t.Fatal("缺少 lastSyncStatus 字段的响应被接受")
	}

	client, _ = newSyncTestClient(t, map[string]string{
		"LastSyncStatus": syncDataJSON(t, "lastSyncStatus", map[string]any{
			"state":     "UNKNOWN",
			"startDate": "1700000000000",
			"endDate":   nil,
		}),
	})
	if _, err := ReadLastSyncStatus(context.Background(), client, backend.DownloadSettingsAccess{UserID: 7}); err == nil {
		t.Fatal("未知同步状态被接受")
	}
}

func TestSyncErrorStateUsesGenericFailureMessage(t *testing.T) {
	client, _ := newSyncTestClient(t, map[string]string{
		"LastSyncStatus": syncDataJSON(t, "lastSyncStatus", map[string]any{
			"state":     "ERROR",
			"startDate": "1700000000000",
			"endDate":   nil,
		}),
	})
	status, err := ReadLastSyncStatus(context.Background(), client, backend.DownloadSettingsAccess{UserID: 7})
	if err != nil {
		t.Fatal(err)
	}
	if status == nil || status.FailureMessage != "同步失败，请稍后重试" {
		t.Fatalf("同步错误状态 = %+v", status)
	}
}

func TestExpiredSessionStopsBeforeSyncRequest(t *testing.T) {
	fake := &syncGraphQLServer{responses: map[string]string{
		"RefreshToken": `{"errors":[{"message":"Invalid refresh token"}],"data":null}`,
	}}
	server := httptest.NewServer(fake)
	defer server.Close()
	store := &backend.MemoryTokens{}
	if err := store.Save("expired-refresh-token"); err != nil {
		t.Fatal(err)
	}
	client := NewSession(server.URL, backend.AuthLogin, store, nil)
	_, err := ReadSyncSettings(context.Background(), client, backend.DownloadSettingsAccess{UserID: 7})
	if !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("过期会话返回 %v", err)
	}
	for _, request := range fake.Requests() {
		if request.OperationName == "SyncSettingsUserRead" {
			t.Fatal("过期会话仍发出了同步设置请求")
		}
	}
}

func TestSyncErrorsDoNotExposeExplicitSecrets(t *testing.T) {
	host := "https://new.example.test"
	patch := backend.SyncSettingsPatch{SyncYomiHost: &host}
	apiKey := "demo-secret-api-key"
	client, _ := newSyncTestClient(t, map[string]string{
		"SyncSettingsUserSave": `{"errors":[{"message":"rejected demo-secret-api-key"}],"data":null}`,
	})
	_, err := SaveSyncSettings(context.Background(), client, backend.DownloadSettingsAccess{UserID: 7}, patch, &apiKey)
	if err == nil {
		t.Fatal("保存失败没有返回错误")
	}
	if strings.Contains(err.Error(), apiKey) {
		t.Fatal("保存错误回显了 API key")
	}
}

func TestSyncRequestErrorPreservesCategoryAndCause(t *testing.T) {
	cause := &json.SyntaxError{}
	err := syncSettingsError(cause, backend.ErrKoSyncResponse)
	var syntax *json.SyntaxError
	if !errors.Is(err, backend.ErrKoSyncResponse) || !errors.As(err, &syntax) || syntax != cause {
		t.Fatal("同步错误没有保留错误分类和原因")
	}
	if err.Error() != backend.ErrKoSyncResponse.Error() {
		t.Fatal("同步错误文本应只显示安全的错误分类")
	}
}

func TestSyncSettingsPatchValidation(t *testing.T) {
	invalidInterval := "15 minutes"
	invalidStrategy := backend.KoreaderSyncConflictStrategy("UNKNOWN")
	tolerance := 1.1
	for _, patch := range []backend.SyncSettingsPatch{
		{SyncInterval: &invalidInterval},
		{KoreaderSyncStrategyForward: &invalidStrategy},
		{KoreaderSyncPercentageTolerance: &tolerance},
	} {
		if err := backend.ValidateSyncSettingsPatch(patch); err == nil {
			t.Fatalf("非法设置被接受：%+v", patch)
		}
	}
	validInterval := "PT0S"
	if err := backend.ValidateSyncSettingsPatch(backend.SyncSettingsPatch{SyncInterval: &validInterval}); err != nil {
		t.Fatalf("合法间隔被拒绝：%v", err)
	}
}

func TestSyncSettingsAccessIsExplicit(t *testing.T) {
	client, fake := newSyncTestClient(t, nil)
	if _, err := ReadSyncSettings(context.Background(), client, backend.DownloadSettingsAccess{}); err == nil {
		t.Fatal("缺少现代账号的读取被接受")
	}
	if len(fake.Requests()) != 0 {
		t.Fatal("权限不明确时仍发出了请求")
	}
	if !reflect.DeepEqual(fake.Requests(), []syncGraphQLRequest(nil)) {
		t.Fatal("请求记录异常")
	}
}
