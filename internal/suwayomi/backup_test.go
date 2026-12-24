package suwayomi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type backupFakeUpload struct {
	op        string
	variables map[string]any
	name      string
	data      []byte
}

type backupFake struct {
	t        *testing.T
	mu       sync.Mutex
	base     string
	ops      []string
	uploads  []backupFakeUpload
	handler  func(string, map[string]any, *backupFakeUpload) (any, []string, int)
	download http.HandlerFunc
}

func (f *backupFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/backup") {
		if f.download == nil {
			http.NotFound(w, r)
			return
		}
		f.download(w, r)
		return
	}
	if r.URL.Path != "/api/graphql" {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		f.serveUpload(w, r)
		return
	}
	var request struct {
		OperationName string         `json:"operationName"`
		Query         string         `json:"query"`
		Variables     map[string]any `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if f.t != nil {
		checkSettingsTestOperation(f.t, request.OperationName, request.Query)
	}
	f.record(request.OperationName)
	data, messages, status := f.handler(request.OperationName, request.Variables, nil)
	f.writeReply(w, data, messages, status)
}

func (f *backupFake) serveUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		http.Error(w, "bad multipart", http.StatusBadRequest)
		return
	}
	defer r.MultipartForm.RemoveAll()
	var request struct {
		OperationName string         `json:"operationName"`
		Query         string         `json:"query"`
		Variables     map[string]any `json:"variables"`
	}
	if err := json.Unmarshal([]byte(r.FormValue("operations")), &request); err != nil {
		http.Error(w, "bad operations", http.StatusBadRequest)
		return
	}
	if f.t != nil {
		checkSettingsTestOperation(f.t, request.OperationName, request.Query)
	}
	file, header, err := r.FormFile("0")
	if err != nil {
		http.Error(w, "missing file", http.StatusBadRequest)
		return
	}
	defer file.Close()
	body, err := io.ReadAll(file)
	if err != nil {
		http.Error(w, "bad file", http.StatusBadRequest)
		return
	}
	upload := &backupFakeUpload{
		op:        request.OperationName,
		variables: request.Variables,
		name:      header.Filename,
		data:      body,
	}
	f.mu.Lock()
	f.ops = append(f.ops, request.OperationName)
	f.uploads = append(f.uploads, *upload)
	f.mu.Unlock()
	data, messages, status := f.handler(request.OperationName, request.Variables, upload)
	f.writeReply(w, data, messages, status)
}

func (f *backupFake) record(op string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, op)
}

func (f *backupFake) writeReply(w http.ResponseWriter, data any, messages []string, status int) {
	if status == 0 {
		status = http.StatusOK
	}
	if status != http.StatusOK {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if len(messages) > 0 {
		items := make([]map[string]string, 0, len(messages))
		for _, message := range messages {
			items = append(items, map[string]string{"message": message})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"errors": items})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func (f *backupFake) operationCount(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	var count int
	for _, item := range f.ops {
		if item == op {
			count++
		}
	}
	return count
}

func (f *backupFake) uploadsCopy() []backupFakeUpload {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]backupFakeUpload(nil), f.uploads...)
}

func newBackupTestClient(t *testing.T, handler func(string, map[string]any, *backupFakeUpload) (any, []string, int), download http.HandlerFunc) (*BackupClient, *backupFake, *httptest.Server, *Session) {
	t.Helper()
	fake := &backupFake{t: t, handler: handler, download: download}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	fake.base = server.URL
	session := NewSession(server.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	return NewBackupClient(session), fake, server, session
}

func commonBackupSettings() map[string]any {
	return map[string]any{
		"backupInterval":                  1,
		"backupTime":                      "04:00",
		"backupTTL":                       14,
		"backupPath":                      "",
		"autoBackupIncludeManga":          true,
		"autoBackupIncludeCategories":     true,
		"autoBackupIncludeChapters":       true,
		"autoBackupIncludeHistory":        false,
		"autoBackupIncludeTracking":       true,
		"autoBackupIncludeClientData":     false,
		"autoBackupIncludeServerSettings": true,
	}
}

func commonBackupAccess() (any, []string, int) {
	return map[string]any{"user": map[string]any{
		"id": 7, "roles": []string{"ADMIN"}, "permissions": []string{},
	}}, nil, 0
}

func TestAutoBackupSettingsNewServerAndSave(t *testing.T) {
	settings := commonBackupSettings()
	settings["autoBackupIncludeUserSettings"] = true
	client, fake, _, _ := newBackupTestClient(t, func(op string, variables map[string]any, _ *backupFakeUpload) (any, []string, int) {
		switch op {
		case "BackupSettingsAccount":
			return map[string]any{"user": map[string]any{
				"id": 7, "roles": []string{"ADMIN"}, "permissions": []string{},
			}}, nil, 0
		case "AutoBackupSettings":
			return map[string]any{"settings": settings}, nil, 0
		case "AutoBackupUserSettings":
			return map[string]any{"settings": map[string]any{"autoBackupIncludeUserSettings": true}}, nil, 0
		case "SaveAutoBackupSettings":
			input := variables["input"].(map[string]any)
			patch := input["settings"].(map[string]any)
			for key, value := range patch {
				settings[key] = value
			}
			return map[string]any{"setSettings": map[string]any{"settings": settings}}, nil, 0
		default:
			return nil, []string{"unknown operation"}, 0
		}
	}, nil)

	access, err := client.ReadSettingsAccess(context.Background())
	if err != nil {
		t.Fatalf("Could not read permissions: %v (operations: %v)", err, fake.ops)
	}
	if access.Legacy || !access.CanManageGlobal || access.UserID != 7 {
		t.Fatalf("Incorrect permissions: %+v", access)
	}
	loaded, err := client.ReadAutoBackupSettings(context.Background(), access)
	if err != nil {
		t.Fatalf("Could not load automatic backup settings: %v", err)
	}
	if loaded.IncludeUserSettings == nil || !*loaded.IncludeUserSettings || loaded.Interval != 1 {
		t.Fatalf("Incorrect automatic backup settings: %+v", loaded)
	}

	interval, ttl, when, path := 2, 30, "05:30", "/demo/backups"
	user, server := false, false
	saved, err := client.SaveAutoBackupSettings(context.Background(), access, backend.AutoBackupSettingsPatch{
		BackupInterval:        &interval,
		BackupTTL:             &ttl,
		BackupTime:            &when,
		BackupPath:            &path,
		IncludeUserSettings:   &user,
		IncludeServerSettings: &server,
	})
	if err != nil {
		t.Fatalf("Could not save automatic backup settings: %v", err)
	}
	if saved.Interval != 2 || saved.TTL != 30 || saved.Time != "05:30" || saved.Path != "/demo/backups" ||
		saved.IncludeUserSettings == nil || *saved.IncludeUserSettings || saved.IncludeServerSettings {
		t.Fatalf("Incorrect settings after saving: %+v", saved)
	}
	if fake.operationCount("SaveAutoBackupSettings") != 1 {
		t.Fatalf("Incorrect number of save requests")
	}
}

func TestAutoBackupSettingsLegacyAndPermission(t *testing.T) {
	t.Run("旧版", func(t *testing.T) {
		settings := commonBackupSettings()
		client, fake, _, _ := newBackupTestClient(t, func(op string, variables map[string]any, _ *backupFakeUpload) (any, []string, int) {
			switch op {
			case "BackupSettingsAccount":
				return nil, []string{"Validation error: Cannot query field 'user' on type 'Query'"}, 0
			case "AutoBackupSettings":
				return map[string]any{"settings": settings}, nil, 0
			case "SaveLegacyAutoBackupSettings":
				return map[string]any{"setSettings": map[string]any{"settings": settings}}, nil, 0
			default:
				return nil, []string{"unknown operation"}, 0
			}
		}, nil)
		access, err := client.ReadSettingsAccess(context.Background())
		if err != nil || !access.Legacy || !access.CanManageGlobal {
			t.Fatalf("Incorrect permissions on the legacy server: %+v %v", access, err)
		}
		loaded, err := client.ReadAutoBackupSettings(context.Background(), access)
		if err != nil || loaded.IncludeUserSettings != nil {
			t.Fatalf("Incorrect settings on the legacy server: %+v %v", loaded, err)
		}
		user := true
		if _, err := client.SaveAutoBackupSettings(context.Background(), access, backend.AutoBackupSettingsPatch{IncludeUserSettings: &user}); !errors.Is(err, backend.ErrBackupLegacyUserSwitch) {
			t.Fatalf("The legacy server should reject the personal settings toggle: %v", err)
		}
		if fake.operationCount("SaveLegacyAutoBackupSettings") != 0 {
			t.Fatal("The personal settings toggle should not send a save request to the legacy server")
		}
	})

	t.Run("无权限", func(t *testing.T) {
		client, fake, _, _ := newBackupTestClient(t, func(op string, _ map[string]any, _ *backupFakeUpload) (any, []string, int) {
			if op != "BackupSettingsAccount" {
				return nil, []string{"不应查询设置"}, 0
			}
			return map[string]any{"user": map[string]any{
				"id": 9, "roles": []string{"USER"}, "permissions": []string{},
			}}, nil, 0
		}, nil)
		access, err := client.ReadSettingsAccess(context.Background())
		if err != nil || access.CanManageGlobal {
			t.Fatalf("Incorrect identification of the account without permissions: %+v %v", access, err)
		}
		if _, err := client.ReadAutoBackupSettings(context.Background(), access); !errors.Is(err, backend.ErrBackupPermission) {
			t.Fatalf("Reading should be rejected without permissions: %v", err)
		}
		if fake.operationCount("AutoBackupSettings") != 0 {
			t.Fatal("Settings should not be fetched without permissions")
		}
	})
}

func TestCreateBackupUsesSameOriginAndAuthForDownload(t *testing.T) {
	client, fake, server, session := newBackupTestClient(t, func(op string, _ map[string]any, _ *backupFakeUpload) (any, []string, int) {
		if op != "CreateBackup" {
			return nil, []string{"unknown operation"}, 0
		}
		return map[string]any{"createBackup": map[string]any{"url": "/backup/demo.tachibk"}}, nil, 0
	}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/backup/demo.tachibk" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("backup-data"))
	})
	session.auth = backend.AuthLogin
	session.access = "test-token"
	session.expires = time.Now().Add(time.Hour)
	artifact, err := client.CreateBackup(context.Background(), nil)
	if err != nil {
		t.Fatalf("Could not create the backup: %v", err)
	}
	if artifact.Name() != "demo.tachibk" {
		t.Fatalf("Incorrect backup filename: %q", artifact.Name())
	}
	var out bytes.Buffer
	if err := client.DownloadBackup(context.Background(), artifact, &out); err != nil {
		t.Fatalf("Could not download the backup: %v", err)
	}
	if out.String() != "backup-data" {
		t.Fatalf("Incorrect downloaded content: %q", out.String())
	}
	if fake.operationCount("CreateBackup") != 1 {
		t.Fatal("Incorrect number of backup creation requests")
	}

	_ = server
}

func TestDownloadBackupAllowsSameOriginRedirectWithAuth(t *testing.T) {
	client, _, _, session := newBackupTestClient(t, func(op string, _ map[string]any, _ *backupFakeUpload) (any, []string, int) {
		if op != "CreateBackup" {
			return nil, []string{"unknown operation"}, 0
		}
		return map[string]any{"createBackup": map[string]any{"url": "/backup/start"}}, nil, 0
	}, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/backup/start":
			http.Redirect(w, r, "/backup/final", http.StatusFound)
		case "/backup/final":
			if r.Header.Get("Authorization") != "Bearer test-token" {
				http.Error(w, "missing auth", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte("backup-data"))
		default:
			http.NotFound(w, r)
		}
	})
	session.auth = backend.AuthLogin
	session.access = "test-token"
	session.expires = time.Now().Add(time.Hour)
	artifact, err := client.CreateBackup(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := client.DownloadBackup(context.Background(), artifact, &out); err != nil {
		t.Fatalf("A same-origin redirect should retain authentication: %v", err)
	}
	if out.String() != "backup-data" {
		t.Fatalf("Incorrect downloaded content: %q", out.String())
	}
}

func TestDownloadBackupRefreshesRejectedAccessToken(t *testing.T) {
	client, fake, _, session := newBackupTestClient(t, func(op string, _ map[string]any, _ *backupFakeUpload) (any, []string, int) {
		switch op {
		case "CreateBackup":
			return map[string]any{"createBackup": map[string]any{"url": "/backup/demo.tachibk"}}, nil, 0
		case "RefreshToken":
			return map[string]any{"refreshToken": map[string]any{"accessToken": "new-token"}}, nil, 0
		default:
			return nil, []string{"unknown operation"}, 0
		}
	}, func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer old-token":
			http.Error(w, "expired", http.StatusUnauthorized)
		case "Bearer new-token":
			_, _ = w.Write([]byte("backup-data"))
		default:
			http.Error(w, "missing auth", http.StatusUnauthorized)
		}
	})
	session.auth = backend.AuthLogin
	session.access = "old-token"
	session.expires = time.Now().Add(time.Hour)
	if err := session.store.Save("refresh-token"); err != nil {
		t.Fatal(err)
	}
	artifact, err := client.CreateBackup(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := client.DownloadBackup(context.Background(), artifact, &out); err != nil {
		t.Fatalf("The download should retry after refreshing the token: %v", err)
	}
	if out.String() != "backup-data" {
		t.Fatalf("Incorrect downloaded content: %q", out.String())
	}
	if fake.operationCount("RefreshToken") != 1 {
		t.Fatalf("Incorrect number of token refresh requests: %d", fake.operationCount("RefreshToken"))
	}
}

func TestBackupSettingsPermissionAfterLoginRefresh(t *testing.T) {
	accountCalls := 0
	client, fake, _, session := newBackupTestClient(t, func(op string, _ map[string]any, _ *backupFakeUpload) (any, []string, int) {
		switch op {
		case "BackupSettingsAccount":
			accountCalls++
			if accountCalls == 1 {
				return nil, nil, http.StatusUnauthorized
			}
			return map[string]any{"user": map[string]any{
				"id": 9, "roles": []string{"USER"}, "permissions": []string{},
			}}, nil, 0
		case "RefreshToken":
			return map[string]any{"refreshToken": map[string]any{"accessToken": "new-token"}}, nil, 0
		default:
			return nil, []string{"unknown operation"}, 0
		}
	}, nil)
	session.auth = backend.AuthLogin
	session.access = "old-token"
	session.expires = time.Now().Add(time.Hour)
	if err := session.store.Save("refresh-token"); err != nil {
		t.Fatal(err)
	}
	access, err := client.ReadSettingsAccess(context.Background())
	if err != nil {
		t.Fatalf("Could not read permissions after refreshing the session: %v", err)
	}
	if access.CanManageGlobal || access.UserID != 9 {
		t.Fatalf("Permission checks should still use the current account after refresh: %+v", access)
	}
	if _, err := client.ReadAutoBackupSettings(context.Background(), access); !errors.Is(err, backend.ErrBackupPermission) {
		t.Fatalf("Reading settings should be rejected for an account without permissions: %v", err)
	}
	if fake.operationCount("RefreshToken") != 1 || fake.operationCount("AutoBackupSettings") != 0 {
		t.Fatalf("Incorrect number of permission check requests: %v", fake.ops)
	}
}

func TestBackupRejectsCrossOriginAndLimits(t *testing.T) {
	t.Run("跨域地址", func(t *testing.T) {
		client, _, _, _ := newBackupTestClient(t, func(string, map[string]any, *backupFakeUpload) (any, []string, int) {
			return map[string]any{"createBackup": map[string]any{"url": "https://evil.invalid/backup"}}, nil, 0
		}, nil)
		if _, err := client.CreateBackup(context.Background(), nil); !errors.Is(err, backend.ErrBackupCrossOrigin) {
			t.Fatalf("A cross-origin URL should be rejected: %v", err)
		}
	})

	t.Run("跨域重定向", func(t *testing.T) {
		client, _, _, _ := newBackupTestClient(t, func(string, map[string]any, *backupFakeUpload) (any, []string, int) {
			return map[string]any{"createBackup": map[string]any{"url": "/backup"}}, nil, 0
		}, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://evil.invalid/backup", http.StatusFound)
		})
		artifact, err := client.CreateBackup(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := client.DownloadBackup(context.Background(), artifact, io.Discard); !errors.Is(err, backend.ErrBackupCrossOrigin) {
			t.Fatalf("A cross-origin redirect should be rejected: %v", err)
		}
	})

	t.Run("下载上限", func(t *testing.T) {
		client, _, _, _ := newBackupTestClient(t, func(string, map[string]any, *backupFakeUpload) (any, []string, int) {
			return map[string]any{"createBackup": map[string]any{"url": "/backup"}}, nil, 0
		}, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte("12345"))
		})
		client.maxDownloadBytes = 4
		artifact, err := client.CreateBackup(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := client.DownloadBackup(context.Background(), artifact, io.Discard); !errors.Is(err, backend.ErrBackupTooLarge) {
			t.Fatalf("The download size limit was not enforced: %v", err)
		}
	})

	t.Run("下载上限不能越界写入", func(t *testing.T) {
		client, _, _, _ := newBackupTestClient(t, func(string, map[string]any, *backupFakeUpload) (any, []string, int) {
			return map[string]any{"createBackup": map[string]any{"url": "/backup"}}, nil, 0
		}, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte("12345"))
		})
		client.maxDownloadBytes = 4
		artifact, err := client.CreateBackup(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := client.DownloadBackup(context.Background(), artifact, &out); !errors.Is(err, backend.ErrBackupTooLarge) {
			t.Fatalf("The download size limit was not enforced: %v", err)
		}
		if got := out.String(); got != "1234" {
			t.Fatalf("Oversized content should not be written to the destination: %q", got)
		}
	})
}

func TestValidateBackupMultipartAndLimits(t *testing.T) {
	client, fake, _, _ := newBackupTestClient(t, func(op string, variables map[string]any, upload *backupFakeUpload) (any, []string, int) {
		if op != "ValidateBackup" || upload == nil {
			return nil, []string{"unknown operation"}, 0
		}
		if upload.name != "demo.tachibk" || string(upload.data) != "backup-data" {
			return nil, []string{"file mismatch"}, 0
		}
		input := variables["input"].(map[string]any)
		if input["backup"] != nil {
			return nil, []string{"backup slot should be null"}, 0
		}
		return map[string]any{"validateBackup": map[string]any{
			"missingSources":  []any{map[string]any{"id": "source-1", "name": "虚构图源"}},
			"missingTrackers": []any{map[string]any{"name": "虚构追踪"}},
		}}, nil, 0
	}, nil)
	file := bytes.NewReader([]byte("backup-data"))
	validated, err := client.ValidateBackup(context.Background(), file, "demo.tachibk")
	if err != nil {
		t.Fatalf("Backup validation failed: %v", err)
	}
	if len(validated.MissingSources()) != 1 || validated.MissingSources()[0].Name != "虚构图源" ||
		len(validated.MissingTrackers()) != 1 || validated.MissingTrackers()[0].Name != "虚构追踪" {
		t.Fatalf("Incorrect missing-source or missing-tracker details: %+v %+v", validated.MissingSources(), validated.MissingTrackers())
	}
	if len(fake.uploadsCopy()) != 1 {
		t.Fatal("Incorrect number of multipart uploads")
	}

	client.maxUploadBytes = 4
	if _, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("12345")), "big.tachibk"); !errors.Is(err, backend.ErrBackupTooLarge) {
		t.Fatalf("The upload size limit was not enforced: %v", err)
	}
	if len(fake.uploadsCopy()) != 1 {
		t.Fatal("An oversized file should not be uploaded")
	}

	client.maxGraphQLResponseBytes = 8
	if _, err := client.ReadSettingsAccess(context.Background()); !errors.Is(err, backend.ErrBackupResponseTooLarge) {
		t.Fatalf("The response size limit was not enforced: %v", err)
	}
}

func TestRestoreConfirmationIsSingleUseAndBindsSession(t *testing.T) {
	client, fake, _, session := newBackupTestClient(t, func(op string, _ map[string]any, _ *backupFakeUpload) (any, []string, int) {
		switch op {
		case "BackupSettingsAccount":
			return commonBackupAccess()
		case "ValidateBackup":
			return map[string]any{"validateBackup": map[string]any{
				"missingSources": []any{}, "missingTrackers": []any{},
			}}, nil, 0
		case "RestoreBackup":
			return map[string]any{"restoreBackup": map[string]any{"id": "restore-1"}}, nil, 0
		case "RestoreStatus":
			return map[string]any{"restoreStatus": map[string]any{
				"state": "SUCCESS", "mangaProgress": 3, "totalManga": 3,
			}}, nil, 0
		default:
			return nil, []string{"unknown operation"}, 0
		}
	}, nil)

	validated, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("backup-data")), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	confirmation := validated.Confirm(backend.RestoreOptions{})
	job, err := client.RestoreBackup(context.Background(), validated, bytes.NewReader([]byte("backup-data")), confirmation)
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if job.ID() != "restore-1" {
		t.Fatalf("Incorrect restore task ID: %q", job.ID())
	}
	if _, err := client.RestoreBackup(context.Background(), validated, bytes.NewReader([]byte("backup-data")), confirmation); !errors.Is(err, backend.ErrBackupConfirmation) {
		t.Fatalf("The same confirmation must not be replayed: %v", err)
	}
	if fake.operationCount("RestoreBackup") != 1 {
		t.Fatal("A replayed confirmation should not trigger another upload")
	}
	status, err := client.RestoreStatus(context.Background(), job)
	if err != nil || !status.Terminal() || !status.Succeeded() {
		t.Fatalf("Incorrect success status: %+v %v", status, err)
	}

	second, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("backup-data")), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	session.epoch++
	session.mu.Unlock()
	if _, err := client.RestoreBackup(context.Background(), second, bytes.NewReader([]byte("backup-data")), second.Confirm(backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("A session change should prevent restore: %v", err)
	}
}

func TestRestoreRejectsDifferentSessionAndChangedFile(t *testing.T) {
	client, fake, server, session := newBackupTestClient(t, func(op string, _ map[string]any, _ *backupFakeUpload) (any, []string, int) {
		switch op {
		case "BackupSettingsAccount":
			return commonBackupAccess()
		case "ValidateBackup":
			return map[string]any{"validateBackup": map[string]any{
				"missingSources": []any{}, "missingTrackers": []any{},
			}}, nil, 0
		case "RestoreBackup":
			return map[string]any{"restoreBackup": map[string]any{"id": "restore-1"}}, nil, 0
		default:
			return nil, []string{"unknown operation"}, 0
		}
	}, nil)
	validated, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("backup-data")), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	otherSession := NewSession(server.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	otherClient := NewBackupClient(otherSession)
	if _, err := otherClient.RestoreBackup(context.Background(), validated, bytes.NewReader([]byte("backup-data")), validated.Confirm(backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("A different Session should be rejected even on the same origin and epoch: %v", err)
	}

	changed, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("backup-data")), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.RestoreBackup(context.Background(), changed, bytes.NewReader([]byte("backup-xxxx")), changed.Confirm(backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupChanged) {
		t.Fatalf("A file changed after validation should be rejected: %v", err)
	}
	if fake.operationCount("RestoreBackup") != 0 {
		t.Fatal("No restore request should be sent after the file changes")
	}

	growing := &backupGrowingReader{Reader: bytes.NewReader([]byte("backup-data"))}
	if _, err := client.RestoreBackup(context.Background(), validated, growing, validated.Confirm(backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupChanged) {
		t.Fatalf("Appending content after validation should cause rejection: %v", err)
	}
	if fake.operationCount("RestoreBackup") != 0 {
		t.Fatal("No restore request should be sent when content has been appended to the file")
	}

	file := backupReaderWithSeekHook{Reader: bytes.NewReader([]byte("backup-data")), onSeekEnd: func() { session.SignOut() }}
	if _, err := client.RestoreBackup(t.Context(), validated, file, validated.Confirm(backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("Signing out during the local file check should stop the restore: %v", err)
	}
	if fake.operationCount("RestoreBackup") != 0 {
		t.Fatal("No restore request should be sent after the session changes")
	}
}

type backupGrowingReader struct {
	*bytes.Reader
	appended bool
}

func (r *backupGrowingReader) Seek(offset int64, whence int) (int64, error) {
	position, err := r.Reader.Seek(offset, whence)
	if err == nil && whence == io.SeekStart && !r.appended {
		data, readErr := io.ReadAll(r.Reader)
		if readErr != nil {
			return position, readErr
		}
		r.Reader = bytes.NewReader(append(data, '!'))
		r.appended = true
	}
	return position, err
}

type backupReaderWithSeekHook struct {
	*bytes.Reader
	onSeekEnd func()
}

func (r backupReaderWithSeekHook) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekEnd {
		r.onSeekEnd()
	}
	return r.Reader.Seek(offset, whence)
}

func TestRestoreConfirmationConcurrentCopiesOnlyUploadOnce(t *testing.T) {
	client, fake, _, _ := newBackupTestClient(t, func(op string, _ map[string]any, _ *backupFakeUpload) (any, []string, int) {
		switch op {
		case "BackupSettingsAccount":
			return commonBackupAccess()
		case "ValidateBackup":
			return map[string]any{"validateBackup": map[string]any{
				"missingSources": []any{}, "missingTrackers": []any{},
			}}, nil, 0
		case "RestoreBackup":
			return map[string]any{"restoreBackup": map[string]any{"id": "restore-concurrent"}}, nil, 0
		default:
			return nil, []string{"unknown operation"}, 0
		}
	}, nil)
	validated, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("backup-data")), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	confirmation := validated.Confirm(backend.RestoreOptions{})
	start := make(chan struct{})
	results := make(chan error, 2)
	var wait sync.WaitGroup
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			_, err := client.RestoreBackup(context.Background(), validated, bytes.NewReader([]byte("backup-data")), confirmation)
			results <- err
		}()
	}
	close(start)
	wait.Wait()
	close(results)
	var succeeded, rejected int
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, backend.ErrBackupConfirmation):
			rejected++
		default:
			t.Fatalf("Concurrent restores returned an unexpected error: %v", err)
		}
	}
	if succeeded != 1 || rejected != 1 {
		t.Fatalf("Unexpected concurrent confirmation results: %d succeeded, %d rejected", succeeded, rejected)
	}
	if fake.operationCount("RestoreBackup") != 1 {
		t.Fatal("Concurrent use of the same confirmation should upload only once")
	}
}

func TestRestoreBackupOmitsUserSettingsFlagOnLegacyServer(t *testing.T) {
	client, fake, _, _ := newBackupTestClient(t, func(op string, variables map[string]any, upload *backupFakeUpload) (any, []string, int) {
		switch op {
		case "BackupSettingsAccount":
			return nil, []string{"Validation error: Cannot query field 'user' on type 'Query'"}, 0
		case "ValidateBackup":
			return map[string]any{"validateBackup": map[string]any{
				"missingSources": []any{}, "missingTrackers": []any{},
			}}, nil, 0
		case "RestoreBackup":
			input := variables["input"].(map[string]any)
			flags := input["flags"].(map[string]any)
			if _, ok := flags["includeUserSettings"]; ok {
				return nil, []string{"Validation error: Field 'includeUserSettings' is not defined by type 'PartialBackupFlagsInput'"}, 0
			}
			if upload == nil || string(upload.data) != "backup-data" {
				return nil, []string{"file mismatch"}, 0
			}
			return map[string]any{"restoreBackup": map[string]any{"id": "restore-legacy"}}, nil, 0
		default:
			return nil, []string{"unknown operation"}, 0
		}
	}, nil)
	validated, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("backup-data")), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	job, err := client.RestoreBackup(context.Background(), validated, bytes.NewReader([]byte("backup-data")), validated.Confirm(backend.RestoreOptions{}))
	if err != nil {
		t.Fatalf("A restore on the legacy server should omit the unsupported personal settings field: %v", err)
	}
	if job.ID() != "restore-legacy" || fake.operationCount("RestoreBackup") != 1 {
		t.Fatalf("Incorrect legacy restore request: %+v", job)
	}
	if _, err := client.RestoreBackup(
		context.Background(),
		validated,
		bytes.NewReader([]byte("backup-data")),
		validated.Confirm(backend.RestoreOptions{IncludeUserSettings: true}),
	); !errors.Is(err, backend.ErrBackupLegacyUserSwitch) {
		t.Fatalf("A legacy server should not accept the personal settings restore option: %v", err)
	}
	if fake.operationCount("RestoreBackup") != 1 {
		t.Fatal("No upload should take place after rejecting the personal settings option on the legacy server")
	}
}

func TestRestoreBackupSendsUserSettingsFlagOnModernServer(t *testing.T) {
	client, _, _, _ := newBackupTestClient(t, func(op string, variables map[string]any, _ *backupFakeUpload) (any, []string, int) {
		switch op {
		case "BackupSettingsAccount":
			return commonBackupAccess()
		case "ValidateBackup":
			return map[string]any{"validateBackup": map[string]any{
				"missingSources": []any{}, "missingTrackers": []any{},
			}}, nil, 0
		case "RestoreBackup":
			input := variables["input"].(map[string]any)
			flags := input["flags"].(map[string]any)
			if flags["includeServerSettings"] != true || flags["includeUserSettings"] != true {
				return nil, []string{"flags mismatch"}, 0
			}
			return map[string]any{"restoreBackup": map[string]any{"id": "restore-modern"}}, nil, 0
		default:
			return nil, []string{"unknown operation"}, 0
		}
	}, nil)
	validated, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("backup-data")), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	job, err := client.RestoreBackup(
		context.Background(),
		validated,
		bytes.NewReader([]byte("backup-data")),
		validated.Confirm(backend.RestoreOptions{IncludeServerSettings: true, IncludeUserSettings: true}),
	)
	if err != nil {
		t.Fatalf("A restore on the modern server should send the personal settings option: %v", err)
	}
	if job.ID() != "restore-modern" {
		t.Fatalf("Incorrect restore task ID: %q", job.ID())
	}
}

func TestBackupUploadChecksEpochBeforeSend(t *testing.T) {
	client, fake, _, session := newBackupTestClient(t, func(string, map[string]any, *backupFakeUpload) (any, []string, int) {
		return map[string]any{"validateBackup": map[string]any{
			"missingSources": []any{}, "missingTrackers": []any{},
		}}, nil, 0
	}, nil)
	client.beforeUploadSend = func() {
		session.mu.Lock()
		session.epoch++
		session.mu.Unlock()
	}
	if _, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("backup-data")), "demo.tachibk"); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("An epoch change before sending should cause rejection: %v", err)
	}
	if len(fake.uploadsCopy()) != 0 {
		t.Fatal("No multipart request should be sent after the epoch changes")
	}
}

func TestRestoreUploadDoesNotReplayAfterUnauthorized(t *testing.T) {
	client, fake, _, session := newBackupTestClient(t, func(op string, _ map[string]any, _ *backupFakeUpload) (any, []string, int) {
		switch op {
		case "BackupSettingsAccount":
			return commonBackupAccess()
		case "ValidateBackup":
			return map[string]any{"validateBackup": map[string]any{
				"missingSources": []any{}, "missingTrackers": []any{},
			}}, nil, 0
		case "RestoreBackup":
			return nil, nil, http.StatusUnauthorized
		default:
			return nil, []string{"unknown operation"}, 0
		}
	}, nil)
	session.auth = backend.AuthLogin
	session.access = "test-token"
	session.expires = time.Now().Add(time.Hour)
	validated, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("backup-data")), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.RestoreBackup(context.Background(), validated, bytes.NewReader([]byte("backup-data")), validated.Confirm(backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupUploadUnauth) {
		t.Fatalf("A restore response with HTTP 401 should report an expired session: %v", err)
	}
	if fake.operationCount("RestoreBackup") != 1 {
		t.Fatal("The restore upload must not be replayed blindly")
	}
}

func TestRestoreStatusMissingJob(t *testing.T) {
	for _, tc := range []struct {
		name string
		data map[string]any
		want error
	}{
		{"null", map[string]any{"restoreStatus": nil}, backend.ErrNotFound},
		{"missing field", map[string]any{}, backend.ErrBackupRestoreStatus},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _, _, session := newBackupTestClient(t, func(string, map[string]any, *backupFakeUpload) (any, []string, int) {
				return tc.data, nil, 0
			}, nil)
			job := RestoreJob{valid: true, id: "restore-1", session: session, sessionEpoch: session.currentEpoch()}
			if _, err := client.RestoreStatus(context.Background(), job); !errors.Is(err, tc.want) {
				t.Fatalf("RestoreStatus: %v, want %v", err, tc.want)
			}
		})
	}
}

func TestRestoreStatusFailureAndUnknownState(t *testing.T) {
	client, _, _, session := newBackupTestClient(t, func(op string, _ map[string]any, _ *backupFakeUpload) (any, []string, int) {
		if op != "RestoreStatus" {
			return nil, []string{"unknown operation"}, 0
		}
		return map[string]any{"restoreStatus": map[string]any{
			"state": "FAILURE", "mangaProgress": 1, "totalManga": 3,
		}}, nil, 0
	}, nil)
	job := RestoreJob{valid: true, id: "restore-1", session: session, sessionEpoch: session.currentEpoch()}
	status, err := client.RestoreStatus(context.Background(), job)
	if err != nil || !status.Terminal() || status.Succeeded() {
		t.Fatalf("Failure status should not be reported as success: %+v %v", status, err)
	}
	unknown, _, _, _ := newBackupTestClient(t, func(string, map[string]any, *backupFakeUpload) (any, []string, int) {
		return map[string]any{"restoreStatus": map[string]any{
			"state": "NOT_A_STATE", "mangaProgress": 0, "totalManga": 0,
		}}, nil, 0
	}, nil)
	unknownJob := RestoreJob{valid: true, id: "restore-2", session: unknown.session, sessionEpoch: unknown.session.currentEpoch()}
	if _, err := unknown.RestoreStatus(context.Background(), unknownJob); !errors.Is(err, backend.ErrBackupRestoreState) {
		t.Fatalf("An unknown status should return an error: %v", err)
	}
}

func TestBackupMultipartContents(t *testing.T) {
	client, fake, _, _ := newBackupTestClient(t, func(op string, _ map[string]any, upload *backupFakeUpload) (any, []string, int) {
		if op != "ValidateBackup" || upload == nil {
			return nil, []string{"unknown operation"}, 0
		}
		return map[string]any{"validateBackup": map[string]any{
			"missingSources": []any{}, "missingTrackers": []any{},
		}}, nil, 0
	}, nil)
	if _, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("abc")), "a.tachibk"); err != nil {
		t.Fatal(err)
	}
	uploads := fake.uploadsCopy()
	if len(uploads) != 1 {
		t.Fatal("No multipart request was received")
	}
	if uploads[0].name != "a.tachibk" || string(uploads[0].data) != "abc" {
		t.Fatalf("Incorrect multipart file: %+v", uploads[0])
	}
	input := uploads[0].variables["input"].(map[string]any)
	if input["backup"] != nil {
		t.Fatalf("The backup slot should be null: %#v", input)
	}
}

// Once the server has the whole file, a missing answer leaves open whether it is restoring. Only a refusal means it is not.
func TestRestoreWithoutAnswerIsUnconfirmed(t *testing.T) {
	for name, tc := range map[string]struct {
		reply func() (any, []string, int)
		want  error
	}{
		"connection lost": {func() (any, []string, int) { panic(http.ErrAbortHandler) }, backend.ErrBackupRestoreUnconfirmed},
		"gateway timeout": {func() (any, []string, int) { return nil, nil, http.StatusGatewayTimeout }, backend.ErrBackupRestoreUnconfirmed},
		"refused":         {func() (any, []string, int) { return nil, []string{"synthetic refusal"}, 0 }, backend.ErrBackupRestoreFailed},
		"not accepted":    {func() (any, []string, int) { return nil, nil, http.StatusRequestEntityTooLarge }, backend.ErrBackupRestoreFailed},
	} {
		t.Run(name, func(t *testing.T) {
			client, _, _, _ := newBackupTestClient(t, func(op string, _ map[string]any, _ *backupFakeUpload) (any, []string, int) {
				switch op {
				case "BackupSettingsAccount":
					return commonBackupAccess()
				case "ValidateBackup":
					return map[string]any{"validateBackup": map[string]any{"missingSources": []any{}, "missingTrackers": []any{}}}, nil, 0
				}
				return tc.reply()
			}, nil)
			file := func() *bytes.Reader { return bytes.NewReader([]byte("backup-data")) }
			v, err := client.ValidateBackup(t.Context(), file(), "demo.tachibk")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.RestoreBackup(t.Context(), v, file(), v.Confirm(backend.RestoreOptions{})); !errors.Is(err, tc.want) {
				t.Fatalf("RestoreBackup = %v, want %v", err, tc.want)
			}
		})
	}
}
