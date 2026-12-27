package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// appliedButFailed updates the server's image cache setting to 2048 but returns an error, as if the request timed out during the write.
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

// A Shiki admin can change settings in Settings > Server. Stepping a number writes only that setting; invalid numbers are never sent.
// If the server rejects a value, report the error and keep the original value in both places. If it applies the write despite the error, reload and show the server value.
// Do not offer Retry that would resend the old value.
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
	h.click(zh.SettingsStepUp(zh.SettingsServerDownloadsAtOnce()))
	h.click(zh.SettingsStepUp(zh.SettingsServerDownloadsAtOnce()))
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

// For non-admin users who cannot read server settings, show that only admins can change them, without an error or Retry.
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

// When Shiki server settings fail on initial load, show whole-section error and retry.
// Once loaded, a failed write + failed reread (503) must keep loaded settings, saveErr (without resend retry),
// unsaved draft, and show a non-destructive refresh error with safe reread retry.
// Switching accounts/sessions must clear serverConf and unsaved drafts.
func TestShikiServerSettingsRefreshFailureKeepsContentAndDraft(t *testing.T) {
	s := shikitest.Start(t)
	s.AddUser("reader", "reader-pass-1")
	h := newHarness(t, "NONE", nil, "")

	var failGet, failPatch atomic.Bool
	var getCalls, patchCalls atomic.Int32
	gateGet := make(chan struct{}, 2)
	var gateActive atomic.Bool
	gateReady := make(chan struct{}, 2)
	done := make(chan struct{})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/server/settings" {
			if r.Method == http.MethodGet {
				getCalls.Add(1)
				if gateActive.CompareAndSwap(true, false) {
					select {
					case gateReady <- struct{}{}:
					case <-done:
						return
					}
					select {
					case <-gateGet:
					case <-done:
						return
					}
				}
				if failGet.Load() {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusServiceUnavailable)
					_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "虚构的重读失败"})
					return
				}
			}
			if r.Method == http.MethodPatch {
				patchCalls.Add(1)
				if failPatch.Load() {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusServiceUnavailable)
					_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "虚构的写入超时"})
					return
				}
			}
		}
		s.Shiki.Handler().ServeHTTP(w, r)
	})
	front := httptest.NewServer(h.downable(handler))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	t.Cleanup(func() { close(done) })
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)

	// 1. Initial load fails -> whole-section error with Retry, no settings rows.
	failGet.Store(true)
	openSettingsTab(h, tabServer)
	h.until("initial server settings load failed", func() bool {
		f := h.a.serverConf
		return f != nil && !f.loading && f.err != nil && h.tt.HasText(zh.CommonRetry())
	})
	if h.tt.HasText(zh.SettingsServerDownloadsAtOnce()) {
		t.Fatal("initial load failure should not render server settings controls")
	}

	// 2. Retry succeeds -> loaded.
	failGet.Store(false)
	scrollInto(h, zh.CommonRetry())
	h.click(zh.CommonRetry())
	h.until("server settings loaded after retry", func() bool {
		f := h.a.serverConf
		return f != nil && f.loaded && !f.loading && f.err == nil && h.tt.HasText(zh.SettingsServerDownloadsAtOnce())
	})

	// 3. Edit server-image-cache draft and trigger write failure + 503 reread failure.
	f := h.a.serverConf
	d := h.a.draftText("server-image-cache", "1024")
	act(func() { d.text = "2048" })()
	h.tt.Frame()
	failPatch.Store(true)
	failGet.Store(true)
	scrollInto(h, zh.SettingsActionSave())
	h.click(zh.SettingsActionSave())
	h.until("write and reread both failed", func() bool {
		return !f.saving && !f.loading && f.saveErr != nil && f.err != nil
	})
	h.tt.Frame()

	// Must keep loaded settings rows, saveErr notice, unsaved draft, and refresh error with safe reread retry.
	if !h.tt.HasText(zh.SettingsServerDownloadsAtOnce()) {
		t.Fatalf("reread failure wiped server settings rows; visible: %q", h.tt.Texts())
	}
	if !h.tt.HasText(f.saveErr(zh)) {
		t.Fatalf("reread failure wiped saveErr notice %q; visible: %q", f.saveErr(zh), h.tt.Texts())
	}
	if h.a.settingTexts["server-image-cache"].text != "2048" {
		t.Fatalf("reread failure lost unsaved draft: got %q", h.a.settingTexts["server-image-cache"].text)
	}
	if !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("reread failure did not show refresh retry button; visible: %q", h.tt.Texts())
	}

	// While server state is unknown (f.err != nil), editing/saving must remain disabled until reread succeeds.
	patchesBefore := patchCalls.Load()
	wantCache := 2048
	h.a.saveServerConf(backend.ServerSettingsPatch{ImageCacheMiB: &wantCache}, nil)
	h.settle()
	if patchCalls.Load() != patchesBefore {
		t.Fatalf("saveServerConf sent PATCH while server state was unknown (f.err != nil)")
	}

	// Clicking Retry must only trigger GET (reread), never resend PATCH with old write value.
	getsBefore := getCalls.Load()
	failGet.Store(false)
	failPatch.Store(false)
	scrollInto(h, zh.CommonRetry())
	h.click(zh.CommonRetry())
	h.until("reread retry recovered", func() bool {
		return !f.loading && f.err == nil && !h.tt.HasText(zh.CommonRetry())
	})
	if patchCalls.Load() != patchesBefore {
		t.Fatalf("refresh retry resent PATCH write (%d -> %d)", patchesBefore, patchCalls.Load())
	}
	if getCalls.Load() <= getsBefore {
		t.Fatalf("refresh retry did not trigger GET reread")
	}
	if h.a.settingTexts["server-image-cache"].text != "2048" {
		t.Fatalf("reread retry overwrote unsaved draft: got %q", h.a.settingTexts["server-image-cache"].text)
	}

	// 4. Late response from previous session must be discarded and account switch must clear drafts.
	gateActive.Store(true)
	failGet.Store(true)
	h.a.loadServerConf()
	waitGatedResponse(t, gateReady)
	h.a.resetSession()
	gateGet <- struct{}{}
	h.settle()
	if h.a.serverConf != nil || h.a.settingTexts != nil {
		t.Fatal("resetSession did not clear serverConf and settingTexts")
	}

	// 5. Non-admin revisiting server settings must keep ErrForbidden without flashing a loading placeholder.
	failGet.Store(false)
	h2 := newHarness(t, "NONE", nil, "")
	h2.url = front.URL
	h2.connect()
	h2.shikiLogin("reader", "reader-pass-1")
	openSettingsTab(h2, tabServer)
	h2.until("regular user denied", func() bool {
		return h2.a.serverConf != nil && !h2.a.serverConf.loading && errors.Is(h2.a.serverConf.err, backend.ErrForbidden)
	})
	gateActive.Store(true)
	openSettingsTab(h2, tabGeneral)
	openSettingsTab(h2, tabServer)
	waitGatedResponse(t, gateReady)
	h2.tt.Frame()
	if !errors.Is(h2.a.serverConf.err, backend.ErrForbidden) {
		t.Fatalf("non-admin revisit cleared ErrForbidden while loading: err=%v", h2.a.serverConf.err)
	}
	if h2.tt.HasText(zh.CommonLoading()) {
		t.Fatalf("non-admin revisit flashed loading placeholder; visible: %q", h2.tt.Texts())
	}
	gateGet <- struct{}{}
	h2.until("non-admin revisit settled", func() bool {
		return h2.a.serverConf != nil && !h2.a.serverConf.loading && errors.Is(h2.a.serverConf.err, backend.ErrForbidden)
	})
}
