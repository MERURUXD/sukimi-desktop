//go:build mygo1pending

package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
)

func TestBackupSettingsSaveErrorFollowsLocale(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	settings := newFakeServerSettings()
	h.fake.Extra = func(op string, vars map[string]any) (string, bool) {
		if op == "SaveAutoBackupSettings" {
			return "!synthetic server detail", true
		}
		return settings.serve(op, vars)
	}
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.shell.locale = func() string { return "en" }
	h.tt.SetLocale("en")
	openSettingsTab(h, "backup")
	h.until("自动备份选项", func() bool { return h.tt.HasText("Per-account settings") })
	clickControl(h, "Per-account settings")

	const en = "Could not save: The backup request to the server failed"
	const zh = "保存失败：备份服务端请求失败"
	h.until("英文保存错误", func() bool { return h.tt.HasText(en) })
	if h.tt.HasText("synthetic server detail") {
		t.Fatal("设置页显示了服务端原始错误")
	}
	h.a.shell.locale = func() string { return "zh-Hans" }
	h.tt.SetLocale("zh-Hans")
	if !h.tt.HasText(zh) || h.tt.HasText(en) {
		t.Fatalf("切换语言后备份保存错误没有更新，界面文字 %q", h.tt.Texts())
	}
}

func TestBackupValidationErrorFollowsLocale(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	path := filepath.Join(t.TempDir(), "empty.tachibk")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) { return []string{path}, nil }
	h.a.shell.locale = func() string { return "en" }
	h.tt.SetLocale("en")
	openSettingsTab(h, "backup")
	h.click("Choose a backup file")

	const en = "The backup file failed validation: The backup file is empty"
	const zh = "备份文件未通过检查：备份文件为空"
	h.until("英文校验错误", func() bool { return h.tt.HasText(en) })
	h.a.shell.locale = func() string { return "zh-Hans" }
	h.tt.SetLocale("zh-Hans")
	if !h.tt.HasText(zh) || h.tt.HasText(en) {
		t.Fatalf("切换语言后备份校验错误没有更新，界面文字 %q", h.tt.Texts())
	}
}

func TestBackupValidationOmitsRawRefreshResponse(t *testing.T) {
	const private = "synthetic-private-response"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"data":{"refreshToken":{"accessToken":"`+private+`"}}}`)
	}))
	t.Cleanup(server.Close)
	tokens := &backend.MemoryTokens{}
	if err := tokens.Save("synthetic-refresh"); err != nil {
		t.Fatal(err)
	}
	ctrl := &backupController{client: suwayomi.NewSession(server.URL, backend.AuthLogin, tokens, nil)}
	_, err := ctrl.validate(t.Context(), strings.NewReader("synthetic backup"), "demo.tachibk")
	var cause *graphql.HTTPError
	if !errors.As(err, &cause) || cause.StatusCode != http.StatusBadGateway || !strings.Contains(cause.Error(), private) {
		t.Fatal("校验错误没有保留含模拟敏感信息的原始续期原因")
	}
	if strings.Contains(err.Error(), private) || strings.Contains(backupErrorDetail(locales.In("en"), err), private) {
		t.Fatal("校验错误或其界面提示泄漏了模拟敏感信息")
	}
}

func TestBackupSavedNoticeFollowsLanguage(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/graphql":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":{"createBackup":{"url":"/backup/test.tachibk"}}}`)
		case "/backup/test.tachibk":
			_, _ = io.WriteString(w, "synthetic backup")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	h.a.conn = suwayomi.NewSession(srv.URL, backend.AuthNone, h.store, nil)
	h.a.backupView = &backupView{ctrl: &backupController{client: h.a.gql()}}
	path := filepath.Join(t.TempDir(), "example.tachibk")
	h.a.shell.saveCover = func(mygo.SaveDialogOptions) (string, error) { return path, nil }
	h.tt = newTester(h.a.backupSettingsView)
	h.tt.SetLocale("en")
	h.a.createBackup()
	en := locales.In("en").SettingsBackupSaved("example.tachibk")
	h.until("备份已保存", func() bool { return h.tt.HasText(en) })
	if data, err := os.ReadFile(path); err != nil || string(data) != "synthetic backup" {
		t.Fatalf("写入备份文件失败：%v", err)
	}
	h.tt.SetLocale("zh-Hans")
	if !h.tt.HasText(locales.In("zh-Hans").SettingsBackupSaved("example.tachibk")) || h.tt.HasText(en) {
		t.Fatal("切换语言后备份成功通知没有更新")
	}
}
