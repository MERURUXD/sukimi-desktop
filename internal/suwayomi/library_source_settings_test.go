package suwayomi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type librarySourceSettingsTestServer struct {
	mu sync.Mutex

	legacy, admin, manage bool
	userID                int
	accountError          string
	incompleteAccount     bool
	incompleteGlobalRead  bool
	incompleteWrite       bool
	global                map[string]any
	personal              map[string]any
	requests              []string
	queries               []string
	patches               []map[string]any
}

func newLibrarySourceSettingsTestServer() *librarySourceSettingsTestServer {
	return &librarySourceSettingsTestServer{
		admin:  true,
		manage: true,
		userID: 7,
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

func (s *librarySourceSettingsTestServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var request struct {
		OperationName string         `json:"operationName"`
		Query         string         `json:"query"`
		Variables     map[string]any `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, request.OperationName)
	s.queries = append(s.queries, request.Query)
	if patch, ok := request.Variables["patch"].(map[string]any); ok {
		s.patches = append(s.patches, patch)
	}

	writeData := func(field string, value any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{field: value}})
	}
	writeError := func(message string) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data":   nil,
			"errors": []map[string]any{{"message": message}},
		})
	}

	switch request.OperationName {
	case "LibrarySourceSettingsAccount":
		if s.accountError != "" {
			writeError(s.accountError)
			return
		}
		if s.legacy {
			writeError("Cannot query field 'user' on type 'Query'")
			return
		}
		roles := []string{"USER"}
		if s.admin {
			roles = []string{"ADMIN"}
		}
		permissions := []string{}
		if s.manage {
			permissions = []string{"MANAGE_SETTINGS"}
		}
		user := map[string]any{"id": s.userID, "roles": roles, "permissions": permissions}
		if s.incompleteAccount {
			user = map[string]any{"id": s.userID}
		}
		writeData("user", user)
	case "GlobalLibrarySourceSettingsRead":
		if !s.admin && !s.manage {
			writeError("Forbidden")
			return
		}
		writeData("settings", s.globalResponse(s.incompleteGlobalRead))
	case "PersonalLibraryUpdateSettingsRead":
		if s.legacy {
			writeError("Cannot query field 'userSettings' on type 'Query'")
			return
		}
		writeData("userSettings", s.personal)
	case "LegacyLibrarySourceSettingsRead":
		writeData("settings", s.legacyResponse())
	case "GlobalLibrarySourceSettingsWrite":
		if !s.admin && !s.manage {
			writeError("Forbidden")
			return
		}
		if s.incompleteWrite {
			writeData("setSettings", map[string]any{"settings": map[string]any{}})
			return
		}
		s.applyGlobal(request.Variables)
		writeData("setSettings", map[string]any{"settings": s.globalResponse(false)})
	case "PersonalLibraryUpdateSettingsWrite":
		if s.incompleteWrite {
			writeData("setUserSettings", map[string]any{"userSettings": map[string]any{}})
			return
		}
		s.applyPersonal(request.Variables)
		writeData("setUserSettings", map[string]any{"userSettings": s.personal})
	case "LegacyLibraryUpdateSettingsWrite":
		if s.incompleteWrite {
			writeData("setSettings", map[string]any{"settings": map[string]any{}})
			return
		}
		s.applyGlobal(request.Variables)
		writeData("setSettings", map[string]any{"settings": s.personal})
	default:
		writeError("unknown operation " + request.OperationName)
	}
}

func (s *librarySourceSettingsTestServer) globalResponse(incomplete bool) map[string]any {
	out := map[string]any{
		"globalUpdateInterval":           s.global["globalUpdateInterval"],
		"maxSourcesInParallel":           s.global["maxSourcesInParallel"],
		"localSourcePath":                s.global["localSourcePath"],
		"kcefEnabled":                    s.global["kcefEnabled"],
		"flareSolverrEnabled":            s.global["flareSolverrEnabled"],
		"flareSolverrUrl":                s.global["flareSolverrUrl"],
		"flareSolverrTimeout":            s.global["flareSolverrTimeout"],
		"flareSolverrSessionName":        s.global["flareSolverrSessionName"],
		"flareSolverrSessionTtl":         s.global["flareSolverrSessionTtl"],
		"flareSolverrAsResponseFallback": s.global["flareSolverrAsResponseFallback"],
	}
	if incomplete {
		delete(out, "flareSolverrSessionTtl")
	}
	return out
}

func (s *librarySourceSettingsTestServer) legacyResponse() map[string]any {
	out := s.globalResponse(false)
	for key, value := range s.personal {
		out[key] = value
	}
	return out
}

func (s *librarySourceSettingsTestServer) applyGlobal(variables map[string]any) {
	patch, _ := variables["patch"].(map[string]any)
	for key, value := range patch {
		s.global[key] = value
		if _, ok := s.personal[key]; ok {
			s.personal[key] = value
		}
	}
}

func (s *librarySourceSettingsTestServer) applyPersonal(variables map[string]any) {
	patch, _ := variables["patch"].(map[string]any)
	for key, value := range patch {
		s.personal[key] = value
	}
}

func (s *librarySourceSettingsTestServer) count(operation string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, got := range s.requests {
		if got == operation {
			count++
		}
	}
	return count
}

func (s *librarySourceSettingsTestServer) lastPatch() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.patches) == 0 {
		return nil
	}
	return s.patches[len(s.patches)-1]
}

func librarySourceSettingsTestClient(t *testing.T, server *librarySourceSettingsTestServer) graphql.Client {
	t.Helper()
	httpServer := httptest.NewServer(server)
	t.Cleanup(func() {
		server.mu.Lock()
		defer server.mu.Unlock()
		for i, query := range server.queries {
			checkSettingsTestOperation(t, server.requests[i], query)
		}
	})
	t.Cleanup(httpServer.Close)
	return graphql.NewClient(httpServer.URL, httpServer.Client())
}

func TestLibrarySourceSettingsModernScopesAndExplicitZeroFalse(t *testing.T) {
	ctx := context.Background()
	fake := newLibrarySourceSettingsTestServer()
	client := librarySourceSettingsTestClient(t, fake)

	access, err := ReadLibrarySourceSettingsAccess(ctx, client)
	if err != nil || access.Legacy || !access.CanManageGlobal || access.UserID != 7 {
		t.Fatalf("Reading permissions gave %+v, %v", access, err)
	}
	snapshot, err := ReadLibrarySourceSettings(ctx, client, access)
	if err != nil || snapshot.Global == nil || snapshot.Personal == nil {
		t.Fatalf("Reading modern settings gave %+v, %v", snapshot, err)
	}
	if snapshot.Global.UpdateInterval != 24 || snapshot.Global.MaxSourcesInParallel != 4 ||
		snapshot.Personal.ExcludeUnreadChapters != true || snapshot.Personal.UpdateMangas != true {
		t.Fatalf("Read incorrect values from modern settings: %+v", snapshot)
	}

	interval, concurrency := 0.0, 1
	path, kcef := " /demo/empty ", false
	enabled, flareURL := false, ""
	timeout, ttl := 0, 0
	sessionName, fallback := " ", false
	patch := backend.GlobalLibrarySourceSettingsPatch{
		UpdateInterval:       &interval,
		MaxSourcesInParallel: &concurrency,
		LocalSourcePath:      &path,
		KCEFEnabled:          &kcef,
		FlareSolverrSettingsPatch: backend.FlareSolverrSettingsPatch{
			Enabled: &enabled, URL: &flareURL, Timeout: &timeout,
			SessionName: &sessionName, SessionTTL: &ttl, ResponseFallback: &fallback,
		},
	}
	normalized, err := backend.NormalizeGlobalLibrarySourceSettingsPatch(*snapshot.Global, patch)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := SaveGlobalLibrarySourceSettings(ctx, client, normalized)
	if err != nil {
		t.Fatal(err)
	}
	if saved.UpdateInterval != 0 || saved.MaxSourcesInParallel != 1 || saved.LocalSourcePath != "/demo/empty" ||
		saved.KCEFEnabled || saved.FlareSolverr.Enabled || saved.FlareSolverr.URL != "" ||
		saved.FlareSolverr.Timeout != 0 || saved.FlareSolverr.SessionName != "" ||
		saved.FlareSolverr.SessionTTL != 0 || saved.FlareSolverr.ResponseFallback {
		t.Fatalf("0 or false was not saved as an explicit value: %+v", saved)
	}
	globalPatch := fake.lastPatch()
	for _, key := range []string{"globalUpdateInterval", "maxSourcesInParallel", "localSourcePath", "kcefEnabled", "flareSolverrEnabled", "flareSolverrUrl", "flareSolverrTimeout", "flareSolverrSessionName", "flareSolverrSessionTtl", "flareSolverrAsResponseFallback"} {
		if _, ok := globalPatch[key]; !ok {
			t.Fatalf("Global save omitted explicit field %s: %v", key, globalPatch)
		}
	}

	unread, started, completed, update := false, false, false, false
	personalPatch := backend.PersonalLibraryUpdateSettingsPatch{
		ExcludeUnreadChapters: &unread,
		ExcludeNotStarted:     &started,
		ExcludeCompleted:      &completed,
		UpdateMangas:          &update,
	}
	personal, err := SavePersonalLibraryUpdateSettings(ctx, client, false, personalPatch)
	if err != nil {
		t.Fatal(err)
	}
	if personal.ExcludeUnreadChapters || personal.ExcludeNotStarted || personal.ExcludeCompleted || personal.UpdateMangas {
		t.Fatalf("Personal setting false was not saved: %+v", personal)
	}
	if fake.count("GlobalLibrarySourceSettingsWrite") != 1 || fake.count("PersonalLibraryUpdateSettingsWrite") != 1 ||
		fake.count("LegacyLibraryUpdateSettingsWrite") != 0 {
		t.Fatal("Modern settings were written to the wrong scope")
	}
}

func TestLibrarySourceSettingsLegacyWritesPersonalFieldsToGlobal(t *testing.T) {
	ctx := context.Background()
	fake := newLibrarySourceSettingsTestServer()
	fake.legacy = true
	client := librarySourceSettingsTestClient(t, fake)

	access, err := ReadLibrarySourceSettingsAccess(ctx, client)
	if err != nil || !access.Legacy || !access.CanManageGlobal {
		t.Fatalf("Reading legacy permissions gave %+v, %v", access, err)
	}
	snapshot, err := ReadLibrarySourceSettings(ctx, client, access)
	if err != nil || snapshot.Global == nil || snapshot.Personal == nil {
		t.Fatalf("Reading legacy settings gave %+v, %v", snapshot, err)
	}
	update := false
	saved, err := SavePersonalLibraryUpdateSettings(ctx, client, true, backend.PersonalLibraryUpdateSettingsPatch{UpdateMangas: &update})
	if err != nil || saved.UpdateMangas {
		t.Fatalf("unexpected legacy personal settings save result: %+v %v", saved, err)
	}
	if got, _ := fake.global["updateMangas"].(bool); got {
		t.Fatal("Legacy personal fields were not written to global settings")
	}
	if fake.count("LegacyLibraryUpdateSettingsWrite") != 1 || fake.count("PersonalLibraryUpdateSettingsWrite") != 0 {
		t.Fatal("Legacy personal fields were routed incorrectly")
	}
}

func TestLibrarySourceSettingsPermissionsAndIncompleteResponses(t *testing.T) {
	ctx := context.Background()
	t.Run("普通账号不读取全局设置", func(t *testing.T) {
		fake := newLibrarySourceSettingsTestServer()
		fake.admin, fake.manage = false, false
		client := librarySourceSettingsTestClient(t, fake)
		access, err := ReadLibrarySourceSettingsAccess(ctx, client)
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := ReadLibrarySourceSettings(ctx, client, access)
		if err != nil || snapshot.Global != nil || snapshot.Personal == nil {
			t.Fatalf("Incorrect scope for a non-admin account: %+v %v", snapshot, err)
		}
		if fake.count("GlobalLibrarySourceSettingsRead") != 0 {
			t.Fatal("Non-admin account read global settings")
		}
	})

	for _, tc := range []struct {
		name, message string
		incomplete    bool
	}{
		{"权限拒绝不回退", "Forbidden", false},
		{"字段缺失不回退", "Cannot query field 'id' on type 'User'", false},
		{"账号响应不完整", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newLibrarySourceSettingsTestServer()
			fake.accountError, fake.incompleteAccount = tc.message, tc.incomplete
			client := librarySourceSettingsTestClient(t, fake)
			if _, err := ReadLibrarySourceSettingsAccess(ctx, client); err == nil {
				t.Fatal("Permissions query failure was treated as a legacy server")
			}
		})
	}

	t.Run("读取响应不完整", func(t *testing.T) {
		fake := newLibrarySourceSettingsTestServer()
		fake.incompleteGlobalRead = true
		client := librarySourceSettingsTestClient(t, fake)
		access, err := ReadLibrarySourceSettingsAccess(ctx, client)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ReadLibrarySourceSettings(ctx, client, access); err == nil {
			t.Fatal("Incomplete global settings were treated as success")
		}
	})

	t.Run("写入响应不完整", func(t *testing.T) {
		fake := newLibrarySourceSettingsTestServer()
		fake.incompleteWrite = true
		client := librarySourceSettingsTestClient(t, fake)
		on := true
		if _, err := SaveGlobalLibrarySourceSettings(ctx, client, backend.GlobalLibrarySourceSettingsPatch{KCEFEnabled: &on}); err == nil {
			t.Fatal("Incomplete write response was treated as success")
		}
		if _, err := SavePersonalLibraryUpdateSettings(ctx, client, false, backend.PersonalLibraryUpdateSettingsPatch{UpdateMangas: &on}); err == nil {
			t.Fatal("Incomplete personal settings write response was treated as success")
		}
	})
}

func TestLibrarySourceSettingsValidation(t *testing.T) {
	current := backend.GlobalLibrarySourceSettings{
		UpdateInterval:       24,
		MaxSourcesInParallel: 4,
		FlareSolverr: backend.FlareSolverrSettings{
			URL: "http://localhost:8191",
		},
	}
	for _, interval := range []float64{0, 6, 12, 24, 48, 72, 168} {
		value := interval
		if _, err := backend.NormalizeGlobalLibrarySourceSettingsPatch(current, backend.GlobalLibrarySourceSettingsPatch{UpdateInterval: &value}); err != nil {
			t.Fatalf("Valid interval %v was rejected: %v", interval, err)
		}
	}

	invalidInterval := 1.0
	zeroConcurrency, highConcurrency := 0, 21
	badURL, credentialURL := "ftp://example.test", "http://user:pass@example.test"
	negative, path, enabled, emptyURL := -1, "bad\x00path", true, ""
	for _, patch := range []backend.GlobalLibrarySourceSettingsPatch{
		{UpdateInterval: &invalidInterval},
		{MaxSourcesInParallel: &zeroConcurrency},
		{MaxSourcesInParallel: &highConcurrency},
		{LocalSourcePath: &path},
		{FlareSolverrSettingsPatch: backend.FlareSolverrSettingsPatch{URL: &badURL}},
		{FlareSolverrSettingsPatch: backend.FlareSolverrSettingsPatch{URL: &credentialURL}},
		{FlareSolverrSettingsPatch: backend.FlareSolverrSettingsPatch{Timeout: &negative}},
		{FlareSolverrSettingsPatch: backend.FlareSolverrSettingsPatch{SessionTTL: &negative}},
		{FlareSolverrSettingsPatch: backend.FlareSolverrSettingsPatch{Enabled: &enabled, URL: &emptyURL}},
	} {
		if _, err := backend.NormalizeGlobalLibrarySourceSettingsPatch(current, patch); err == nil {
			t.Fatalf("Invalid settings were accepted: %+v", patch)
		}
	}
}

func TestLibrarySourceSettingsQueriesDoNotRequestSecrets(t *testing.T) {
	ctx := context.Background()
	fake := newLibrarySourceSettingsTestServer()
	client := librarySourceSettingsTestClient(t, fake)
	access, err := ReadLibrarySourceSettingsAccess(ctx, client)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadLibrarySourceSettings(ctx, client, access); err != nil {
		t.Fatal(err)
	}
	on := true
	if _, err := SaveGlobalLibrarySourceSettings(ctx, client, backend.GlobalLibrarySourceSettingsPatch{KCEFEnabled: &on}); err != nil {
		t.Fatal(err)
	}
	if _, err := SavePersonalLibraryUpdateSettings(ctx, client, false, backend.PersonalLibraryUpdateSettingsPatch{UpdateMangas: &on}); err != nil {
		t.Fatal(err)
	}

	fake.mu.Lock()
	queries := strings.ToLower(strings.Join(fake.queries, "\n"))
	fake.mu.Unlock()
	for _, secret := range []string{"authpassword", "databasepassword", "socksproxypassword", "syncyomiapiKey"} {
		if strings.Contains(queries, strings.ToLower(secret)) {
			t.Fatalf("Requested secret field %s", secret)
		}
	}
	if !strings.Contains(queries, "globalsupdateinterval") && !strings.Contains(queries, "globalupdateinterval") {
		t.Fatal("Expected settings fields were not read")
	}
}

func TestLibrarySourceSettingsLegacyWireIncludesBothScopes(t *testing.T) {
	wire := legacyLibrarySourceSettingsWire{}
	raw := []byte(fmt.Sprintf(`{
		"globalUpdateInterval": 12,
		"maxSourcesInParallel": 3,
		"localSourcePath": "/demo",
		"kcefEnabled": true,
		"flareSolverrEnabled": false,
		"flareSolverrUrl": "",
		"flareSolverrTimeout": 0,
		"flareSolverrSessionName": "",
		"flareSolverrSessionTtl": 0,
		"flareSolverrAsResponseFallback": false,
		"excludeUnreadChapters": false,
		"excludeNotStarted": true,
		"excludeCompleted": false,
		"updateMangas": true
	}`))
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	snapshot, err := wire.value()
	if err != nil || snapshot.Global == nil || snapshot.Personal == nil ||
		snapshot.Global.UpdateInterval != 12 || snapshot.Personal.ExcludeNotStarted != true {
		t.Fatalf("Legacy response did not parse both global and personal fields: %+v %v", snapshot, err)
	}
}
