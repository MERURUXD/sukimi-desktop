package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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
		t.Fatal("controller did not load all settings")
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
		t.Fatalf("unexpected global settings or restart state: %+v", result)
	}
	result, err = controller.SaveGlobal(ctx, backend.GlobalLibrarySourceSettingsPatch{KCEFEnabled: &kcef})
	if err != nil || result.KCEFRestartRequired {
		t.Fatalf("unchanged KCEF settings still require a restart: %+v %v", result, err)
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
		t.Fatalf("personal false setting was not saved: %+v %v", result, err)
	}
	if fake.writeCount() != 3 {
		t.Fatalf("unexpected number of saves: %v", fake.writes)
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
		t.Fatal("changing a returned snapshot changed the controller state")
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
		t.Fatal("global settings were saved after permission was revoked")
	}
	if fake.writeCount() != 0 {
		t.Fatal("write was sent after permission was revoked")
	}

	fake.mu.Lock()
	fake.manage = true
	fake.userID++
	fake.mu.Unlock()
	if _, err := controller.SavePersonal(ctx, backend.PersonalLibraryUpdateSettingsPatch{UpdateMangas: &on}); err == nil {
		t.Fatal("personal settings were saved after switching accounts")
	}
	if fake.writeCount() != 0 {
		t.Fatal("write was sent after switching accounts")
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
		t.Fatal("incomplete response was treated as a successful save")
	}
	after, _ := controller.Settings()
	if after.Personal == nil || after.Personal.UpdateMangas != before.Personal.UpdateMangas {
		t.Fatal("failed save altered the controller state")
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
		t.Fatalf("unexpected legacy personal settings save result: %+v %v", result, err)
	}
	if len(fake.writes) != 1 || fake.writes[0] != "LegacyLibraryUpdateSettingsWrite" {
		t.Fatalf("legacy personal settings were not written globally: %v", fake.writes)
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
		t.Fatal("invalid concurrency limit was accepted")
	}
	if fake.writeCount() != 0 {
		t.Fatal("write was sent with invalid input")
	}
}

func TestLibrarySourceSettingsRefreshFailureKeepsSnapshotAndUI(t *testing.T) {
	ctx := context.Background()
	fake := newLibrarySourceSettingsControllerFake()
	var failAccess, failRead bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OperationName string `json:"operationName"`
		}
		var body []byte
		if r.Body != nil {
			var buf [4096]byte
			n, _ := r.Body.Read(buf[:])
			body = buf[:n]
			_ = json.Unmarshal(body, &req)
		}
		fake.mu.Lock()
		fa, fr := failAccess, failRead
		fake.mu.Unlock()
		if fa && req.OperationName == "LibrarySourceSettingsAccount" {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": nil, "errors": []map[string]any{{"message": "Temporary outage"}}})
			return
		}
		if fr && req.OperationName == "GlobalLibrarySourceSettingsRead" {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": nil, "errors": []map[string]any{{"message": "Temporary outage"}}})
			return
		}
		r.Body = http.NoBody
		// Forward using a fresh request with the buffered body.
		req2 := r.Clone(r.Context())
		req2.Body = io.NopCloser(bytes.NewReader(body))
		fake.ServeHTTP(w, req2)
	}))
	t.Cleanup(srv.Close)

	ctrl := NewLibrarySourceSettingsController(suwayomi.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil))
	if err := ctrl.Load(ctx); err != nil {
		t.Fatal(err)
	}
	beforeSnap, ok := ctrl.Settings()
	if !ok || beforeSnap.Global == nil {
		t.Fatal("expected loaded settings snapshot")
	}
	beforeAcc, ok := ctrl.Access()
	if !ok || !beforeAcc.CanManageGlobal {
		t.Fatal("expected loaded access")
	}

	// Failing refresh on access keeps previous snapshot & access.
	fake.mu.Lock()
	failAccess = true
	fake.mu.Unlock()
	if err := ctrl.Load(ctx); err == nil {
		t.Fatal("expected refresh error")
	}
	if afterAcc, ok := ctrl.Access(); !ok || afterAcc != beforeAcc {
		t.Fatalf("failed access refresh wiped controller access: ok=%v acc=%+v", ok, afterAcc)
	}
	if afterSnap, ok := ctrl.Settings(); !ok || afterSnap.Global == nil || afterSnap.Global.LocalSourcePath != beforeSnap.Global.LocalSourcePath {
		t.Fatalf("failed access refresh wiped controller snapshot: ok=%v snap=%+v", ok, afterSnap)
	}

	// Failing refresh on settings read also keeps previous snapshot.
	fake.mu.Lock()
	failAccess, failRead = false, true
	fake.mu.Unlock()
	if err := ctrl.Load(ctx); err == nil {
		t.Fatal("expected settings read error")
	}
	if afterSnap, ok := ctrl.Settings(); !ok || afterSnap.Global == nil || afterSnap.Global.LocalSourcePath != beforeSnap.Global.LocalSourcePath {
		t.Fatalf("failed settings refresh wiped controller snapshot: ok=%v snap=%+v", ok, afterSnap)
	}

	// UI-level check on Sources tab: refresh failure keeps controls and unsaved draft alongside retry.
	fake.mu.Lock()
	failAccess, failRead = false, false
	fake.mu.Unlock()
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.a.libSrc = &libSrcSettings{ctrl: ctrl}
	h.a.loadLibSrc()
	openSettingsTab(h, "sources")
	h.until("source settings loaded", func() bool {
		return h.a.libSrc != nil && h.a.libSrc.loaded && h.tt.HasText(zh.SettingsLocalMangaPath())
	})
	d := h.a.draftText("localpath", "/demo/local")
	act(func() { d.text = "/demo/unsaved-local" })()
	h.tt.Frame()

	fake.mu.Lock()
	failAccess = true
	fake.mu.Unlock()
	openSettingsTab(h, tabGeneral)
	openSettingsTab(h, "sources")
	h.until("source refresh failed", func() bool {
		return h.a.libSrc != nil && !h.a.libSrc.loading && h.a.libSrc.err != nil
	})
	h.tt.Frame()
	if !h.tt.HasText(zh.SettingsLocalMangaPath()) || !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("source refresh failure wiped loaded settings or missed retry; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["localpath"].text != "/demo/unsaved-local" {
		t.Fatalf("source refresh failure lost draft: got %q", h.a.settingTexts["localpath"].text)
	}
	if slices.Contains(h.tt.Texts(), zh.SettingsActionSave()) {
		t.Fatal("source refresh failure should disable editing and hide Save button while snapshot may be stale")
	}
	writesBefore := fake.writeCount()
	draftLocal := "/demo/unsaved-local"
	on := true
	h.a.saveLibSrcGlobal(settingsGroupSources, backend.GlobalLibrarySourceSettingsPatch{LocalSourcePath: &draftLocal})
	h.a.saveLibSrcPersonal(settingsGroupCheck, backend.PersonalLibraryUpdateSettingsPatch{UpdateMangas: &on})
	h.settle()
	if fake.writeCount() != writesBefore {
		t.Fatalf("saveLibSrc sent writes while refresh error was active: before=%d after=%d", writesBefore, fake.writeCount())
	}

	// Retry recovers and re-enables editing.
	fake.mu.Lock()
	failAccess = false
	fake.mu.Unlock()
	scrollInto(h, zh.CommonRetry())
	h.click(zh.CommonRetry())
	h.until("source retry recovered", func() bool {
		return h.a.libSrc != nil && !h.a.libSrc.loading && h.a.libSrc.err == nil && !h.tt.HasText(zh.CommonRetry())
	})
	if !slices.Contains(h.tt.Texts(), zh.SettingsActionSave()) {
		t.Fatal("source retry recovery should re-enable editing and show Save button for unsaved draft")
	}

	// Unchanged refresh must not rebuild source settings controls.
	h.tt.Frame()
	remakesBefore := len(h.tt.Remakes())
	h.a.loadLibSrc()
	h.until("source unchanged refresh settled", func() bool {
		return h.a.libSrc != nil && !h.a.libSrc.loading && h.a.libSrc.err == nil
	})
	h.tt.Frame()
	for _, r := range h.tt.Remakes()[remakesBefore:] {
		if r.Remade() && strings.Contains(r.At, "settings_libsrc.go") {
			t.Fatalf("unchanged source refresh rebuilt %d nodes at %s (%s)", r.Made, r.At, r.Cause)
		}
	}

	// Session reset clears state and drafts.
	h.a.resetSession()
	if h.a.libSrc != nil || h.a.settingTexts != nil {
		t.Fatal("resetSession did not clear libSrc and settingTexts")
	}
}
