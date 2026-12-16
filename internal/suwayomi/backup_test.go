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
		t.Fatalf("读取权限：%v（操作：%v）", err, fake.ops)
	}
	if access.Legacy || !access.CanManageGlobal || access.UserID != 7 {
		t.Fatalf("权限不对：%+v", access)
	}
	loaded, err := client.ReadAutoBackupSettings(context.Background(), access)
	if err != nil {
		t.Fatalf("读取自动备份设置：%v", err)
	}
	if loaded.IncludeUserSettings == nil || !*loaded.IncludeUserSettings || loaded.Interval != 1 {
		t.Fatalf("自动备份设置不对：%+v", loaded)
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
		t.Fatalf("保存自动备份设置：%v", err)
	}
	if saved.Interval != 2 || saved.TTL != 30 || saved.Time != "05:30" || saved.Path != "/demo/backups" ||
		saved.IncludeUserSettings == nil || *saved.IncludeUserSettings || saved.IncludeServerSettings {
		t.Fatalf("保存后的设置不对：%+v", saved)
	}
	if fake.operationCount("SaveAutoBackupSettings") != 1 {
		t.Fatalf("保存请求次数不对")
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
			t.Fatalf("旧版权限不对：%+v %v", access, err)
		}
		loaded, err := client.ReadAutoBackupSettings(context.Background(), access)
		if err != nil || loaded.IncludeUserSettings != nil {
			t.Fatalf("旧版设置不对：%+v %v", loaded, err)
		}
		user := true
		if _, err := client.SaveAutoBackupSettings(context.Background(), access, backend.AutoBackupSettingsPatch{IncludeUserSettings: &user}); !errors.Is(err, backend.ErrBackupLegacyUserSwitch) {
			t.Fatalf("旧版应拒绝个人设置开关：%v", err)
		}
		if fake.operationCount("SaveLegacyAutoBackupSettings") != 0 {
			t.Fatal("旧版个人设置开关不应发出保存请求")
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
			t.Fatalf("无权限账号识别不对：%+v %v", access, err)
		}
		if _, err := client.ReadAutoBackupSettings(context.Background(), access); !errors.Is(err, backend.ErrBackupPermission) {
			t.Fatalf("无权限应拒绝读取：%v", err)
		}
		if fake.operationCount("AutoBackupSettings") != 0 {
			t.Fatal("无权限时不应读取设置")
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
		t.Fatalf("创建备份：%v", err)
	}
	if artifact.Name() != "demo.tachibk" {
		t.Fatalf("备份文件名不对：%q", artifact.Name())
	}
	var out bytes.Buffer
	if err := client.DownloadBackup(context.Background(), artifact, &out); err != nil {
		t.Fatalf("下载备份：%v", err)
	}
	if out.String() != "backup-data" {
		t.Fatalf("下载内容不对：%q", out.String())
	}
	if fake.operationCount("CreateBackup") != 1 {
		t.Fatal("创建请求次数不对")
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
		t.Fatalf("同源重定向应保留鉴权：%v", err)
	}
	if out.String() != "backup-data" {
		t.Fatalf("下载内容不对：%q", out.String())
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
		t.Fatalf("下载应续期后重试：%v", err)
	}
	if out.String() != "backup-data" {
		t.Fatalf("下载内容不对：%q", out.String())
	}
	if fake.operationCount("RefreshToken") != 1 {
		t.Fatalf("续期请求次数不对：%d", fake.operationCount("RefreshToken"))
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
		t.Fatalf("登录续期后读取权限：%v", err)
	}
	if access.CanManageGlobal || access.UserID != 9 {
		t.Fatalf("续期后仍应按当前账号判断权限：%+v", access)
	}
	if _, err := client.ReadAutoBackupSettings(context.Background(), access); !errors.Is(err, backend.ErrBackupPermission) {
		t.Fatalf("无权限账号应拒绝读取设置：%v", err)
	}
	if fake.operationCount("RefreshToken") != 1 || fake.operationCount("AutoBackupSettings") != 0 {
		t.Fatalf("权限检查请求次数不对：%v", fake.ops)
	}
}

func TestBackupRejectsCrossOriginAndLimits(t *testing.T) {
	t.Run("跨域地址", func(t *testing.T) {
		client, _, _, _ := newBackupTestClient(t, func(string, map[string]any, *backupFakeUpload) (any, []string, int) {
			return map[string]any{"createBackup": map[string]any{"url": "https://evil.invalid/backup"}}, nil, 0
		}, nil)
		if _, err := client.CreateBackup(context.Background(), nil); !errors.Is(err, backend.ErrBackupCrossOrigin) {
			t.Fatalf("跨域地址应拒绝：%v", err)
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
			t.Fatalf("跨域重定向应拒绝：%v", err)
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
			t.Fatalf("下载上限未生效：%v", err)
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
			t.Fatalf("下载上限未生效：%v", err)
		}
		if got := out.String(); got != "1234" {
			t.Fatalf("超过上限的内容不应写入目标：%q", got)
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
		t.Fatalf("校验备份：%v", err)
	}
	if len(validated.MissingSources()) != 1 || validated.MissingSources()[0].Name != "虚构图源" ||
		len(validated.MissingTrackers()) != 1 || validated.MissingTrackers()[0].Name != "虚构追踪" {
		t.Fatalf("缺图源或追踪信息不对：%+v %+v", validated.MissingSources(), validated.MissingTrackers())
	}
	if len(fake.uploadsCopy()) != 1 {
		t.Fatal("multipart 上传次数不对")
	}

	client.maxUploadBytes = 4
	if _, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("12345")), "big.tachibk"); !errors.Is(err, backend.ErrBackupTooLarge) {
		t.Fatalf("上传上限未生效：%v", err)
	}
	if len(fake.uploadsCopy()) != 1 {
		t.Fatal("超限文件不应上传")
	}

	client.maxGraphQLResponseBytes = 8
	if _, err := client.ReadSettingsAccess(context.Background()); !errors.Is(err, backend.ErrBackupResponseTooLarge) {
		t.Fatalf("响应上限未生效：%v", err)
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
		t.Fatalf("恢复：%v", err)
	}
	if job.ID() != "restore-1" {
		t.Fatalf("恢复任务 id 不对：%q", job.ID())
	}
	if _, err := client.RestoreBackup(context.Background(), validated, bytes.NewReader([]byte("backup-data")), confirmation); !errors.Is(err, backend.ErrBackupConfirmation) {
		t.Fatalf("同一确认不能重放：%v", err)
	}
	if fake.operationCount("RestoreBackup") != 1 {
		t.Fatal("重放不应再次上传")
	}
	status, err := client.RestoreStatus(context.Background(), job)
	if err != nil || !status.Terminal() || !status.Succeeded() {
		t.Fatalf("成功状态不对：%+v %v", status, err)
	}

	second, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("backup-data")), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	session.epoch++
	session.mu.Unlock()
	if _, err := client.RestoreBackup(context.Background(), second, bytes.NewReader([]byte("backup-data")), second.Confirm(backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("会话变化应拒绝恢复：%v", err)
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
		t.Fatalf("不同 Session 即使同源同 epoch 也应拒绝：%v", err)
	}

	changed, err := client.ValidateBackup(context.Background(), bytes.NewReader([]byte("backup-data")), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.RestoreBackup(context.Background(), changed, bytes.NewReader([]byte("backup-xxxx")), changed.Confirm(backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupChanged) {
		t.Fatalf("校验后文件变化应拒绝：%v", err)
	}
	if fake.operationCount("RestoreBackup") != 0 {
		t.Fatal("文件变化时不应发出恢复请求")
	}

	growing := &backupGrowingReader{Reader: bytes.NewReader([]byte("backup-data"))}
	if _, err := client.RestoreBackup(context.Background(), validated, growing, validated.Confirm(backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupChanged) {
		t.Fatalf("校验后追加内容应拒绝：%v", err)
	}
	if fake.operationCount("RestoreBackup") != 0 {
		t.Fatal("文件追加内容时不应发出恢复请求")
	}

	file := backupReaderWithSeekHook{Reader: bytes.NewReader([]byte("backup-data")), onSeekEnd: func() { session.SignOut() }}
	if _, err := client.RestoreBackup(t.Context(), validated, file, validated.Confirm(backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("检查本地文件期间退出账号应停止恢复：%v", err)
	}
	if fake.operationCount("RestoreBackup") != 0 {
		t.Fatal("会话变化后不应发出恢复请求")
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
			t.Fatalf("并发恢复返回意外错误：%v", err)
		}
	}
	if succeeded != 1 || rejected != 1 {
		t.Fatalf("并发确认结果不对：成功 %d，拒绝 %d", succeeded, rejected)
	}
	if fake.operationCount("RestoreBackup") != 1 {
		t.Fatal("同一确认并发调用只能上传一次")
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
		t.Fatalf("旧版恢复不应发送不存在的个人设置字段：%v", err)
	}
	if job.ID() != "restore-legacy" || fake.operationCount("RestoreBackup") != 1 {
		t.Fatalf("旧版恢复请求不对：%+v", job)
	}
	if _, err := client.RestoreBackup(
		context.Background(),
		validated,
		bytes.NewReader([]byte("backup-data")),
		validated.Confirm(backend.RestoreOptions{IncludeUserSettings: true}),
	); !errors.Is(err, backend.ErrBackupLegacyUserSwitch) {
		t.Fatalf("旧版不应接受个人设置恢复选项：%v", err)
	}
	if fake.operationCount("RestoreBackup") != 1 {
		t.Fatal("旧版个人设置选项被拒绝后不应上传")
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
		t.Fatalf("新版恢复应发送个人设置选项：%v", err)
	}
	if job.ID() != "restore-modern" {
		t.Fatalf("恢复任务 id 不对：%q", job.ID())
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
		t.Fatalf("发送前 epoch 变化应拒绝：%v", err)
	}
	if len(fake.uploadsCopy()) != 0 {
		t.Fatal("epoch 变化后不应发出 multipart 请求")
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
		t.Fatalf("恢复 401 应报登录失效：%v", err)
	}
	if fake.operationCount("RestoreBackup") != 1 {
		t.Fatal("恢复上传不能盲重放")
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
		t.Fatalf("失败状态不应报告成功：%+v %v", status, err)
	}
	unknown, _, _, _ := newBackupTestClient(t, func(string, map[string]any, *backupFakeUpload) (any, []string, int) {
		return map[string]any{"restoreStatus": map[string]any{
			"state": "NOT_A_STATE", "mangaProgress": 0, "totalManga": 0,
		}}, nil, 0
	}, nil)
	unknownJob := RestoreJob{valid: true, id: "restore-2", session: unknown.session, sessionEpoch: unknown.session.currentEpoch()}
	if _, err := unknown.RestoreStatus(context.Background(), unknownJob); !errors.Is(err, backend.ErrBackupRestoreState) {
		t.Fatalf("未知状态应报错：%v", err)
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
		t.Fatal("没有收到 multipart")
	}
	if uploads[0].name != "a.tachibk" || string(uploads[0].data) != "abc" {
		t.Fatalf("multipart 文件不对：%+v", uploads[0])
	}
	input := uploads[0].variables["input"].(map[string]any)
	if input["backup"] != nil {
		t.Fatalf("backup 槽位应为 null：%#v", input)
	}
}
