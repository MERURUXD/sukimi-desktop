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
				t.Fatalf("unexpected sync settings: %+v", got)
			}
			requests := fake.Requests()
			if len(requests) != 1 || requests[0].OperationName != test.operation {
				t.Fatalf("unexpected request: %+v", requests)
			}
			if strings.Contains(requests[0].Query, "syncYomiApiKey") {
				t.Fatal("reading sync settings queried the API key")
			}
			if test.legacyRead && !strings.Contains(requests[0].Query, "settings") {
				t.Fatal("legacy server did not read global settings")
			}
			if !test.legacyRead && !strings.Contains(requests[0].Query, "userSettings") {
				t.Fatal("modern server did not read the current account's settings")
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
				t.Fatalf("unexpected save result: %+v", got)
			}
			if got.KOReader.StrategyBackward != backend.KoreaderConflictDisabled {
				t.Fatalf("disabled policy was not saved: %+v", got.KOReader)
			}
			requests := fake.Requests()
			if len(requests) != 1 || requests[0].OperationName != test.operation {
				t.Fatalf("unexpected request: %+v", requests)
			}
			variables, _ := requests[0].Variables["patch"].(map[string]any)
			if variables["syncYomiApiKey"] != apiKey {
				t.Fatalf("API key was not sent unchanged in this request")
			}
			if variables["syncYomiHost"] != host || variables["syncYomiEnabled"] != false {
				t.Fatalf("unexpected save variables: %+v", variables)
			}
			if variables["koreaderSyncStrategyBackward"] != "DISABLED" {
				t.Fatalf("disabled policy was omitted from the save request: %+v", variables)
			}
			if strings.Contains(requests[0].Query, "syncYomiApiKey") {
				t.Fatal("save response queried the API key")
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
		t.Fatal("API key field was sent even though no key was explicitly entered")
	}
}

func TestSyncSettingsRejectsAmbiguousResponses(t *testing.T) {
	client, _ := newSyncTestClient(t, map[string]string{
		"SyncSettingsUserRead": syncDataJSON(t, "userSettings", map[string]any{
			"syncYomiEnabled": true,
		}),
	})
	if _, err := ReadSyncSettings(context.Background(), client, backend.DownloadSettingsAccess{UserID: 7}); err == nil {
		t.Fatal("sync settings response with missing fields was accepted")
	}

	client, _ = newSyncTestClient(t, map[string]string{
		"SyncSettingsUserRead": syncDataJSON(t, "userSettings", syncSettingsJSON(map[string]any{
			"koreaderSyncPercentageTolerance": 1.5,
		})),
	})
	if _, err := ReadSyncSettings(context.Background(), client, backend.DownloadSettingsAccess{UserID: 7}); err == nil {
		t.Fatal("out-of-range tolerance was accepted")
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
		t.Fatalf("unexpected KOReader status: %+v", got)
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
	if !connected.Status.IsLoggedIn {
		t.Fatal("successful connection should show signed-in status")
	}
	requests := fake.Requests()
	connect := requests[1]
	input, _ := connect.Variables["input"].(map[string]any)
	if input["password"] != credentials.Password {
		t.Fatal("KOReader password was not sent unchanged as required by the web contract")
	}
	if strings.Contains(connect.Query, "password") {
		t.Fatal("KOReader query or response selection included the password")
	}
	if strings.Contains(connect.Query, "message") {
		t.Fatal("KOReader connection response selected free text that could contain credentials")
	}

	disconnected, err := DisconnectKoSync(context.Background(), client, access)
	if err != nil {
		t.Fatal(err)
	}
	if disconnected.IsLoggedIn {
		t.Fatal("status still showed signed in after disconnecting")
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
	if failed.Status.IsLoggedIn {
		t.Fatal("failed connection should not show signed-in status")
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
		t.Fatalf("unexpected manual sync result: %q", result)
	}
	status, err := ReadLastSyncStatus(context.Background(), client, access)
	if err != nil {
		t.Fatal(err)
	}
	if status == nil ||
		status.State != backend.SyncStateSuccess ||
		!status.StartDate.Equal(time.UnixMilli(1700000000000)) ||
		status.EndDate == nil ||
		!status.EndDate.Equal(time.UnixMilli(1700000005000)) {
		t.Fatalf("unexpected sync status: %+v", status)
	}
	if len(fake.Requests()) != 2 {
		t.Fatal("constructing the controller or reading settings triggered a manual sync")
	}
	if strings.Contains(fake.Requests()[1].Query, "errorMessage") {
		t.Fatal("sync status query selected free text that could contain credentials")
	}
}

func TestSyncStatusRejectsMissingOrUnknownState(t *testing.T) {
	client, _ := newSyncTestClient(t, map[string]string{
		"LastSyncStatus": `{"data":{}}`,
	})
	if _, err := ReadLastSyncStatus(context.Background(), client, backend.DownloadSettingsAccess{UserID: 7}); err == nil {
		t.Fatal("response without lastSyncStatus was accepted")
	}

	client, _ = newSyncTestClient(t, map[string]string{
		"LastSyncStatus": syncDataJSON(t, "lastSyncStatus", map[string]any{
			"state":     "UNKNOWN",
			"startDate": "1700000000000",
			"endDate":   nil,
		}),
	})
	if _, err := ReadLastSyncStatus(context.Background(), client, backend.DownloadSettingsAccess{UserID: 7}); err == nil {
		t.Fatal("unknown sync status was accepted")
	}
}

func TestSyncErrorStateIsReported(t *testing.T) {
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
	if status == nil || status.State != backend.SyncStateError {
		t.Fatalf("unexpected sync error status: %+v", status)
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
		t.Fatalf("expired session returned unexpected result: %v", err)
	}
	for _, request := range fake.Requests() {
		if request.OperationName == "SyncSettingsUserRead" {
			t.Fatal("expired session still sent a sync settings request")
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
		t.Fatal("failed save did not return an error")
	}
	if strings.Contains(err.Error(), apiKey) {
		t.Fatal("save error echoed the API key")
	}
}

func TestSyncRequestErrorPreservesCategoryAndCause(t *testing.T) {
	cause := &json.SyntaxError{}
	err := syncSettingsError(cause, backend.ErrKoSyncResponse)
	var syntax *json.SyntaxError
	if !errors.Is(err, backend.ErrKoSyncResponse) || !errors.As(err, &syntax) || syntax != cause {
		t.Fatal("sync error lost its category or cause")
	}
	if err.Error() != backend.ErrKoSyncResponse.Error() {
		t.Fatal("sync error text should only show the safe error category")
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
			t.Fatalf("Invalid settings were accepted: %+v", patch)
		}
	}
	validInterval := "PT0S"
	if err := backend.ValidateSyncSettingsPatch(backend.SyncSettingsPatch{SyncInterval: &validInterval}); err != nil {
		t.Fatalf("valid interval was rejected: %v", err)
	}
}

func TestSyncSettingsAccessIsExplicit(t *testing.T) {
	client, fake := newSyncTestClient(t, nil)
	if _, err := ReadSyncSettings(context.Background(), client, backend.DownloadSettingsAccess{}); err == nil {
		t.Fatal("account-scoped read was accepted without a modern account")
	}
	if len(fake.Requests()) != 0 {
		t.Fatal("a request was sent without confirmed permissions")
	}
	if !reflect.DeepEqual(fake.Requests(), []syncGraphQLRequest(nil)) {
		t.Fatal("unexpected request log")
	}
}
