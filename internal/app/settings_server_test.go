package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// appliedButFailed 让改图片缓存为 2048 的请求在服务端改完后仍回出错，像写入途中超时那样。
func appliedButFailed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/api/v1/server/settings" {
			next.ServeHTTP(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if !bytes.Contains(body, []byte(`"imageCacheMiB":2048`)) {
			next.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(httptest.NewRecorder(), r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "虚构的超时"})
	})
}

// 连着 Shiki 的管理员在设置 › 服务端改服务端设置：下拉改一项只写那一项；数字填错不发；
// 服务端拒掉的值提示出错，界面和服务端都留着原值；写失败但服务端已经改了的，重读后照服务端显示，
// 不给重发旧值的「重试」。
func TestShikiServerSettingsForAdmin(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	h := newHarness(t, "NONE", nil, "")
	front := httptest.NewServer(h.downable(appliedButFailed(s.Shiki.Handler())))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, tabServer)
	h.until("server settings", func() bool {
		f := h.a.serverConf
		return f != nil && f.loaded && h.tt.HasText(zh.SettingsServerDownloadsAtOnce())
	})
	before, err := admin.ServerSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	scrollInto(h, zh.SettingsServerDownloadsAtOnce())
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsServerDownloadsAtOnce(), "3"), "5")
	f := h.a.serverConf
	h.until("concurrent download count saved", func() bool { return !f.saving && f.settings.DownloadsAtOnce == 5 })
	want := before
	want.DownloadsAtOnce = 5
	if got, err := admin.ServerSettings(context.Background()); err != nil || got != want {
		t.Fatalf("server settings: got %+v, %v; want %+v", got, err, want)
	}

	scrollInto(h, zh.SettingsServerFakeIP())
	sw, ok := h.tt.AccessByRole(ui.RoleSwitch, zh.SettingsServerFakeIP())
	if !ok {
		t.Fatal("Missing fake-ip toggle")
	}
	h.tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	h.until("fake-ip enabled", func() bool { return !f.saving && f.settings.PluginFakeIP })
	want.PluginFakeIP = true
	if got, err := admin.ServerSettings(context.Background()); err != nil || got != want {
		t.Fatalf("server settings after enabling fake-ip: %+v, %v", got, err)
	}

	d := h.a.draftText("server-image-cache", "1024")
	act(func() { d.text = "很多" })()
	h.tt.Frame()
	scrollInto(h, zh.SettingsActionSave())
	h.click(zh.SettingsActionSave())
	h.settle()
	if f.saving || f.saveErr != nil {
		t.Fatal("An invalid number was sent to the server")
	}
	act(func() { d.text = "32" })()
	h.tt.Frame()
	h.click(zh.SettingsActionSave())
	h.until("request rejected by the server", func() bool { return !f.saving && !f.loading && f.saveErr != nil })
	if f.settings.ImageCacheMiB != 1024 || !h.tt.HasText(f.saveErr(zh)) {
		t.Fatalf("After rejection, the UI showed %d with notice %q; visible text: %q", f.settings.ImageCacheMiB, f.saveErr, h.tt.Texts())
	}
	if got, _ := admin.ServerSettings(context.Background()); got != want {
		t.Fatalf("Unexpected server state after rejection: %+v", got)
	}

	act(func() { d.text = "2048" })()
	h.tt.Frame()
	h.click(zh.SettingsActionSave())
	h.until("settings reloaded after the failed write", func() bool { return !f.saving && !f.loading && f.settings.ImageCacheMiB == 2048 })
	if f.saveErr == nil || h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("write failure notice %q; visible text: %q", f.saveErr, h.tt.Texts())
	}
}

// 普通用户读不到服务端设置：只说明仅管理员可改，不报错、不给重试。
func TestShikiServerSettingsForUser(t *testing.T) {
	s := shikitest.Start(t)
	s.AddUser("reader", "reader-pass-1")
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin("reader", "reader-pass-1")
	openSettingsTab(h, tabServer)
	h.until("settings loaded", func() bool { f := h.a.serverConf; return f != nil && f.err != nil })
	h.settle()
	if !errors.Is(h.a.serverConf.err, backend.ErrForbidden) || !h.tt.HasText(zh.SettingsSharedReadOnly()) ||
		h.tt.HasText(zh.SettingsServerDownloadsAtOnce()) || h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("Regular user saw %v; visible text: %q", h.a.serverConf.err, h.tt.Texts())
	}
}
