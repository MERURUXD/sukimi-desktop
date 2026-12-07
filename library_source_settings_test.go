//go:build mygo1pending

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
)

type librarySourceSettingsControllerFake struct {
	mu sync.Mutex

	legacy, manage bool
	userID         int
	incomplete     bool
	global         map[string]any
	personal       map[string]any
	writes         []string
}

func newLibrarySourceSettingsControllerFake() *librarySourceSettingsControllerFake {
	return &librarySourceSettingsControllerFake{
		manage: true,
		userID: 11,
		global: map[string]any{
			"globalUpdateInterval":           24.0,
			"maxSourcesInParallel":           4,
			"localSourcePath":                "/demo/local",
			"kcefEnabled":                    false,
			"flareSolverrEnabled":            false,
			"flareSolverrUrl":                "http://localhost:8191",
			"flareSolverrTimeout":            60,
			"flareSolverrSessionName":        "demo",
			"flareSolverrSessionTtl":         15,
			"flareSolverrAsResponseFallback": true,
			"excludeUnreadChapters":          true,
			"excludeNotStarted":              false,
			"excludeCompleted":               true,
			"updateMangas":                   true,
		},
		personal: map[string]any{
			"excludeUnreadChapters": true,
			"excludeNotStarted":     false,
			"excludeCompleted":      true,
			"updateMangas":          true,
		},
	}
}

func (f *librarySourceSettingsControllerFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var request struct {
		OperationName string         `json:"operationName"`
		Variables     map[string]any `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	data := func(field string, value any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{field: value}})
	}
	fail := func(message string) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data":   nil,
			"errors": []map[string]any{{"message": message}},
		})
	}

	switch request.OperationName {
	case "LibrarySourceSettingsAccount":
		if f.legacy {
			fail("Cannot query field 'user' on type 'Query'")
			return
		}
		roles := []string{"USER"}
		permissions := []string{}
		if f.manage {
			roles = []string{"ADMIN"}
			permissions = []string{"MANAGE_SETTINGS"}
		}
		data("user", map[string]any{"id": f.userID, "roles": roles, "permissions": permissions})
	case "GlobalLibrarySourceSettingsRead":
		if !f.manage {
			fail("Forbidden")
			return
		}
		data("settings", f.globalResponse())
	case "PersonalLibraryUpdateSettingsRead":
		data("userSettings", f.personal)
	case "LegacyLibrarySourceSettingsRead":
		data("settings", f.legacyResponse())
	case "GlobalLibrarySourceSettingsWrite":
		f.writes = append(f.writes, request.OperationName)
		if f.incomplete {
			data("setSettings", map[string]any{"settings": map[string]any{}})
			return
		}
		f.applyGlobal(request.Variables)
		data("setSettings", map[string]any{"settings": f.globalResponse()})
	case "PersonalLibraryUpdateSettingsWrite":
		f.writes = append(f.writes, request.OperationName)
		if f.incomplete {
			data("setUserSettings", map[string]any{"userSettings": map[string]any{}})
			return
		}
		f.applyPersonal(request.Variables)
		data("setUserSettings", map[string]any{"userSettings": f.personal})
	case "LegacyLibraryUpdateSettingsWrite":
		f.writes = append(f.writes, request.OperationName)
		if f.incomplete {
			data("setSettings", map[string]any{"settings": map[string]any{}})
			return
		}
		f.applyGlobal(request.Variables)
		data("setSettings", map[string]any{"settings": f.personal})
	default:
		fail("unknown operation " + request.OperationName)
	}
}

func (f *librarySourceSettingsControllerFake) globalResponse() map[string]any {
	return map[string]any{
		"globalUpdateInterval":           f.global["globalUpdateInterval"],
		"maxSourcesInParallel":           f.global["maxSourcesInParallel"],
		"localSourcePath":                f.global["localSourcePath"],
		"kcefEnabled":                    f.global["kcefEnabled"],
		"flareSolverrEnabled":            f.global["flareSolverrEnabled"],
		"flareSolverrUrl":                f.global["flareSolverrUrl"],
		"flareSolverrTimeout":            f.global["flareSolverrTimeout"],
		"flareSolverrSessionName":        f.global["flareSolverrSessionName"],
		"flareSolverrSessionTtl":         f.global["flareSolverrSessionTtl"],
		"flareSolverrAsResponseFallback": f.global["flareSolverrAsResponseFallback"],
	}
}

func (f *librarySourceSettingsControllerFake) legacyResponse() map[string]any {
	out := f.globalResponse()
	for key, value := range f.personal {
		out[key] = value
	}
	return out
}

func (f *librarySourceSettingsControllerFake) applyGlobal(variables map[string]any) {
	patch, _ := variables["patch"].(map[string]any)
	for key, value := range patch {
		f.global[key] = value
		if _, ok := f.personal[key]; ok {
			f.personal[key] = value
		}
	}
}

func (f *librarySourceSettingsControllerFake) applyPersonal(variables map[string]any) {
	patch, _ := variables["patch"].(map[string]any)
	for key, value := range patch {
		f.personal[key] = value
	}
}

func (f *librarySourceSettingsControllerFake) writeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.writes)
}

func newLibrarySourceSettingsController(t *testing.T, fake *librarySourceSettingsControllerFake) *LibrarySourceSettingsController {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return NewLibrarySourceSettingsController(suwayomi.NewSession(server.URL, backend.AuthNone, &backend.MemoryTokens{}, nil))
}

func TestLibrarySourceSettingsControllerSavesScopesAndRestartState(t *testing.T) {
	ctx := context.Background()
	fake := newLibrarySourceSettingsControllerFake()
	controller := newLibrarySourceSettingsController(t, fake)
	if err := controller.Load(ctx); err != nil {
		t.Fatal(err)
	}
	snapshot, ok := controller.Settings()
	if !ok || snapshot.Global == nil || snapshot.Personal == nil {
		t.Fatal("控制器没有载入完整设置")
	}

	interval, concurrency := 0.0, 1
	path, kcef := " /demo/empty ", true
	enabled, flareURL := false, ""
	timeout, ttl := 0, 0
	sessionName, fallback := " ", false
	result, err := controller.SaveGlobal(ctx, backend.GlobalLibrarySourceSettingsPatch{
		UpdateInterval:       &interval,
		MaxSourcesInParallel: &concurrency,
		LocalSourcePath:      &path,
		KCEFEnabled:          &kcef,
		FlareSolverrSettingsPatch: backend.FlareSolverrSettingsPatch{
			Enabled: &enabled, URL: &flareURL, Timeout: &timeout,
			SessionName: &sessionName, SessionTTL: &ttl, ResponseFallback: &fallback,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.KCEFRestartRequired || result.Settings.Global == nil ||
		result.Settings.Global.UpdateInterval != 0 || result.Settings.Global.MaxSourcesInParallel != 1 ||
		result.Settings.Global.LocalSourcePath != "/demo/empty" || !result.Settings.Global.KCEFEnabled ||
		result.Settings.Global.FlareSolverr.Enabled || result.Settings.Global.FlareSolverr.URL != "" ||
		result.Settings.Global.FlareSolverr.Timeout != 0 || result.Settings.Global.FlareSolverr.SessionTTL != 0 ||
		result.Settings.Global.FlareSolverr.ResponseFallback {
		t.Fatalf("全局设置或重启状态错误：%+v", result)
	}
	result, err = controller.SaveGlobal(ctx, backend.GlobalLibrarySourceSettingsPatch{KCEFEnabled: &kcef})
	if err != nil || result.KCEFRestartRequired {
		t.Fatalf("KCEF 未变化仍要求重启：%+v %v", result, err)
	}

	off := false
	result, err = controller.SavePersonal(ctx, backend.PersonalLibraryUpdateSettingsPatch{
		ExcludeUnreadChapters: &off,
		ExcludeNotStarted:     &off,
		ExcludeCompleted:      &off,
		UpdateMangas:          &off,
	})
	if err != nil || result.Settings.Personal == nil ||
		result.Settings.Personal.ExcludeUnreadChapters || result.Settings.Personal.ExcludeNotStarted ||
		result.Settings.Personal.ExcludeCompleted || result.Settings.Personal.UpdateMangas {
		t.Fatalf("个人 false 值没有保存：%+v %v", result, err)
	}
	if fake.writeCount() != 3 {
		t.Fatalf("保存次数错误：%v", fake.writes)
	}
}

func TestLibrarySourceSettingsControllerReturnsSnapshotCopy(t *testing.T) {
	ctx := context.Background()
	fake := newLibrarySourceSettingsControllerFake()
	controller := newLibrarySourceSettingsController(t, fake)
	if err := controller.Load(ctx); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := controller.Settings()
	snapshot.Global.UpdateInterval = 168
	snapshot.Personal.UpdateMangas = false
	again, _ := controller.Settings()
	if again.Global.UpdateInterval != 24 || !again.Personal.UpdateMangas {
		t.Fatal("调用方修改返回快照时改到了控制器状态")
	}
}

func TestLibrarySourceSettingsControllerRechecksAccountAndPermission(t *testing.T) {
	ctx := context.Background()
	fake := newLibrarySourceSettingsControllerFake()
	controller := newLibrarySourceSettingsController(t, fake)
	if err := controller.Load(ctx); err != nil {
		t.Fatal(err)
	}
	on := true
	fake.mu.Lock()
	fake.manage = false
	fake.mu.Unlock()
	if _, err := controller.SaveGlobal(ctx, backend.GlobalLibrarySourceSettingsPatch{KCEFEnabled: &on}); err == nil {
		t.Fatal("权限收回后仍保存全局设置")
	}
	if fake.writeCount() != 0 {
		t.Fatal("权限收回后仍发出了写入")
	}

	fake.mu.Lock()
	fake.manage = true
	fake.userID++
	fake.mu.Unlock()
	if _, err := controller.SavePersonal(ctx, backend.PersonalLibraryUpdateSettingsPatch{UpdateMangas: &on}); err == nil {
		t.Fatal("换成另一个账号后仍保存个人设置")
	}
	if fake.writeCount() != 0 {
		t.Fatal("账号变化后仍发出了写入")
	}
}

func TestLibrarySourceSettingsControllerIncompleteReplyDoesNotUpdateState(t *testing.T) {
	ctx := context.Background()
	fake := newLibrarySourceSettingsControllerFake()
	controller := newLibrarySourceSettingsController(t, fake)
	if err := controller.Load(ctx); err != nil {
		t.Fatal(err)
	}
	before, _ := controller.Settings()
	fake.mu.Lock()
	fake.incomplete = true
	fake.mu.Unlock()
	on := true
	if _, err := controller.SavePersonal(ctx, backend.PersonalLibraryUpdateSettingsPatch{UpdateMangas: &on}); err == nil {
		t.Fatal("不完整响应被当成保存成功")
	}
	after, _ := controller.Settings()
	if after.Personal == nil || after.Personal.UpdateMangas != before.Personal.UpdateMangas {
		t.Fatal("保存失败后控制器状态被改动")
	}
}

func TestLibrarySourceSettingsControllerLegacyPersonalRouting(t *testing.T) {
	ctx := context.Background()
	fake := newLibrarySourceSettingsControllerFake()
	fake.legacy = true
	controller := newLibrarySourceSettingsController(t, fake)
	if err := controller.Load(ctx); err != nil {
		t.Fatal(err)
	}
	off := false
	result, err := controller.SavePersonal(ctx, backend.PersonalLibraryUpdateSettingsPatch{UpdateMangas: &off})
	if err != nil || result.Settings.Personal == nil || result.Settings.Personal.UpdateMangas {
		t.Fatalf("旧版个人设置保存错误：%+v %v", result, err)
	}
	if len(fake.writes) != 1 || fake.writes[0] != "LegacyLibraryUpdateSettingsWrite" {
		t.Fatalf("旧版个人设置没有写全局：%v", fake.writes)
	}
}

func TestLibrarySourceSettingsControllerRejectsInvalidBeforeWrite(t *testing.T) {
	ctx := context.Background()
	fake := newLibrarySourceSettingsControllerFake()
	controller := newLibrarySourceSettingsController(t, fake)
	if err := controller.Load(ctx); err != nil {
		t.Fatal(err)
	}
	bad := 0
	if _, err := controller.SaveGlobal(ctx, backend.GlobalLibrarySourceSettingsPatch{MaxSourcesInParallel: &bad}); err == nil {
		t.Fatal("非法并发数被接受")
	}
	if fake.writeCount() != 0 {
		t.Fatal("输入无效时仍发出了写入")
	}
}
