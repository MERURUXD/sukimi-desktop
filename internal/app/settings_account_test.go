package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func shikiSettings(t *testing.T, c *client.Client) api.UserSettings {
	t.Helper()
	v, err := c.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// Shiki personal settings live in Library and Downloads. Editing one writes only that setting; values above the limit are not sent, and remote changes update this client.
func TestShikiAccountSettings(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), float32(2400))
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("live updates connected", func() bool { return h.a.live })

	openSettingsTab(h, "downloads")
	h.until("Downloads tab", func() bool { return h.tt.HasText(zh.SettingsDeleteAfterRead()) })
	h.clickSettingControl(zh.SettingsDeleteAfterRead())
	h.until("Delete-after-reading setting saved to server", func() bool { return shikiSettings(t, admin).DeleteAfterRead })
	hoverRow(h, zh.SettingsIgnoreReuploads())
	h.settle()
	if !h.tt.HasText(zh.SettingsNeedsOn(zh.SettingsAutoDownloadChapters())) {
		t.Error("Dependent options did not explain why they were disabled with auto-download off")
	}
	h.tt.MoveTo(ui.Point{X: 0, Y: 0})
	h.until("write completion", func() bool { return h.a.accountSettings.saving == "" })
	h.clickSettingControl(zh.SettingsAutoDownloadChapters())
	h.until("Automatic download setting saved to server", func() bool { return shikiSettings(t, admin).AutoDownload })
	h.until("write completion", func() bool { return h.a.accountSettings.saving == "" })

	h.until("limit field editable", func() bool { return h.a.settingTexts["dl-limit"] != nil })
	act(func() { h.a.settingTexts["dl-limit"].text = "1001" })()
	h.tt.Frame()
	h.click(zh.SettingsActionSave())
	h.until("Over-limit warning", func() bool {
		return h.tt.HasText(zh.SettingsAutoDownloadLimitTooMany(strconv.Itoa(backend.MaxAutoDownloadLimit)))
	})
	if shikiSettings(t, admin).AutoDownloadLimit != 0 {
		t.Fatal("A value above the limit was sent to the server")
	}

	openSettingsTab(h, "library")
	h.until("Library tab", func() bool { return h.tt.HasText(zh.SettingsSkipCompleted()) })
	if !shikiSettings(t, admin).UpdateSkipCompleted {
		t.Fatal("Shiki should skip completed titles by default")
	}
	h.clickSettingControl(zh.SettingsSkipCompleted())
	h.until("Skip-completed setting saved to server", func() bool { return !shikiSettings(t, admin).UpdateSkipCompleted })

	no := false
	if _, err := admin.UpdateSettings(context.Background(), api.UserSettingsPatch{UpdateSkipUnread: &no}); err != nil {
		t.Fatal(err)
	}
	h.until("Settings updated after a change on another device", func() bool { return !h.a.accountSettings.v.UpdateSkipUnread })
}

// If a change arrives during a personal settings read, discard the in-flight result and read again.
func TestAccountSettingsChangeDuringLoad(t *testing.T) {
	s := shikitest.Start(t)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, "library")
	h.until("Library tab", func() bool { return h.a.accountSettings != nil && h.a.accountSettings.loaded })

	as := h.a.accountSettings
	h.a.loadAccountSettings()
	reads := as.reads
	h.a.changes.Change = backend.Change{Settings: true}
	h.a.applyChanges()
	if as.reads == reads {
		t.Fatal("Personal settings should be refetched if they change during a load")
	}
	h.until("reload completion", func() bool { return !as.loading })

	// If a change arrives during a save, wait for the save to finish before reading.
	no := false
	h.a.saveAccountSettings(settingsGroupCheck, backend.SettingsPatch{UpdateSkipUnread: &no})
	reads = as.reads
	h.a.changes.Change = backend.Change{Settings: true}
	h.a.applyChanges()
	if as.reads != reads || as.loading || !as.again {
		t.Fatal("Refetch should wait until the save finishes rather than running during it")
	}
	h.until("reload after save", func() bool { return as.saving == "" && as.reads > reads && !as.loading })
	if as.v.UpdateSkipUnread {
		t.Fatal("The post-save reload should show the saved value")
	}
}

type accountSettingsProxy struct {
	shiki           *shikitest.Server
	failGet         atomic.Bool
	failPatch       atomic.Bool
	getCalls        atomic.Int32
	patchCalls      atomic.Int32
	gateGetActive   atomic.Bool
	gateGetReady    chan struct{}
	gateGet         chan struct{}
	gatePatchActive atomic.Bool
	gatePatchReady  chan struct{}
	gatePatch       chan struct{}
	done            chan struct{}
}

func startAccountSettingsProxy(t *testing.T, h *harness) *accountSettingsProxy {
	t.Helper()
	s := shikitest.Start(t)
	p := &accountSettingsProxy{
		shiki:          s,
		gateGetReady:   make(chan struct{}, 4),
		gateGet:        make(chan struct{}, 4),
		gatePatchReady: make(chan struct{}, 4),
		gatePatch:      make(chan struct{}, 4),
		done:           make(chan struct{}),
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/me/settings" {
			switch r.Method {
			case http.MethodGet:
				p.getCalls.Add(1)
				if p.gateGetActive.CompareAndSwap(true, false) {
					select {
					case p.gateGetReady <- struct{}{}:
					case <-p.done:
						return
					}
					select {
					case <-p.gateGet:
					case <-p.done:
						return
					}
				}
				if p.failGet.Load() {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusServiceUnavailable)
					_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "虚构的重读失败"})
					return
				}
			case http.MethodPatch:
				p.patchCalls.Add(1)
				if p.gatePatchActive.CompareAndSwap(true, false) {
					select {
					case p.gatePatchReady <- struct{}{}:
					case <-p.done:
						return
					}
					select {
					case <-p.gatePatch:
					case <-p.done:
						return
					}
				}
				if p.failPatch.Load() {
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
	t.Cleanup(func() { close(p.done) })
	h.url = front.URL
	return p
}

// TestAccountSettingsSaveFailureReloadsAndKeepsDraft verifies that a failed Shiki account settings save
// rereads authoritative server state without a blind retry button, preserves unsaved text drafts,
// surfaces reread errors with a GET-only retry button while blocking further writes, and recovers on retry.
func TestAccountSettingsSaveFailureReloadsAndKeepsDraft(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), float32(2400))
	p := startAccountSettingsProxy(t, h)
	admin := p.shiki.Admin()
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)

	openSettingsTab(h, "downloads")
	h.until("account download settings loaded", func() bool {
		s := h.a.accountSettings
		return s != nil && s.loaded && !s.loading && h.tt.HasText(zh.SettingsAutoDownloadChapters())
	})
	s := h.a.accountSettings

	// Enable auto-download so dl-limit is active and editable.
	h.clickSettingControl(zh.SettingsAutoDownloadChapters())
	h.until("auto-download enabled", func() bool {
		return s.saving == "" && s.v.AutoDownload && h.a.settingTexts["dl-limit"] != nil
	})

	// 1. Write fails + automatic reread succeeds: no blind Retry button, saveErr shown,
	// authoritative server value refreshed, and unsaved dl-limit draft preserved.
	act(func() { h.a.settingTexts["dl-limit"].text = "77" })()
	h.tt.Frame()

	delAfterRead := true
	if _, err := admin.UpdateSettings(context.Background(), api.UserSettingsPatch{DeleteAfterRead: &delAfterRead}); err != nil {
		t.Fatal(err)
	}

	getsBefore := p.getCalls.Load()
	p.failPatch.Store(true)
	limit := 77
	h.a.saveAccountSettings(settingsGroupAutoDownload, backend.SettingsPatch{AutoDownloadLimit: &limit})
	h.until("account save failed and reread finished", func() bool {
		return s.saving == "" && !s.loading && s.saveErr != nil && p.getCalls.Load() > getsBefore
	})
	h.tt.Frame()
	if !s.v.DeleteAfterRead {
		t.Fatal("account settings reread did not refresh authoritative server state")
	}
	if h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("account save failure should not render blind Retry button; visible: %q", h.tt.Texts())
	}
	if !h.tt.HasText(settingsSaveErrorMessage(zh, s.saveErr)) {
		t.Fatalf("account save failure did not keep saveErr after reread; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["dl-limit"].text != "77" {
		t.Fatalf("reread overwrote unsaved dl-limit draft: got %q", h.a.settingTexts["dl-limit"].text)
	}

	// 2. Write fails AND automatic reread also fails: keep loaded rows, saveErr, draft,
	// show settingsProblem with GET-only Retry, block new writes, and recover on Retry.
	patchesBefore := p.patchCalls.Load()
	p.failGet.Store(true)
	h.a.saveAccountSettings(settingsGroupAutoDownload, backend.SettingsPatch{AutoDownloadLimit: &limit})
	h.until("account save and reread both failed", func() bool {
		return s.saving == "" && !s.loading && s.saveErr != nil && s.err != nil
	})
	h.tt.Frame()
	if !s.loaded || !h.tt.HasText(zh.SettingsAutoDownloadLimit()) || !h.tt.HasText(zh.SettingsDeleteAfterRead()) {
		t.Fatalf("reread failure wiped loaded account settings rows; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["dl-limit"].text != "77" {
		t.Fatalf("reread failure lost unsaved dl-limit draft: got %q", h.a.settingTexts["dl-limit"].text)
	}
	if !h.tt.HasText(settingsSaveErrorMessage(zh, s.saveErr)) {
		t.Fatalf("reread failure wiped saveErr notice; visible: %q", h.tt.Texts())
	}
	if !h.tt.HasText(settingsErrorMessage(zh, s.err)) {
		t.Fatalf("reread failure did not show read error message; visible: %q", h.tt.Texts())
	}
	if !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("reread failure did not show safe GET Retry button; visible: %q", h.tt.Texts())
	}

	patchesAfterFail := p.patchCalls.Load()
	if patchesAfterFail != patchesBefore+1 {
		t.Fatalf("unexpected PATCH count: got %d, want %d", patchesAfterFail, patchesBefore+1)
	}

	// New writes must be blocked while s.err != nil.
	h.a.saveAccountSettings(settingsGroupAutoDownload, backend.SettingsPatch{AutoDownloadLimit: &limit})
	h.settle()
	if p.patchCalls.Load() != patchesAfterFail {
		t.Fatalf("saveAccountSettings sent PATCH while s.err != nil (%d -> %d)", patchesAfterFail, p.patchCalls.Load())
	}

	// Clicking Retry must only trigger GET (never resend PATCH) and recover editability.
	getsBeforeRetry := p.getCalls.Load()
	p.failGet.Store(false)
	p.failPatch.Store(false)
	scrollInto(h, zh.CommonRetry())
	h.click(zh.CommonRetry())
	h.until("account reread retry recovered", func() bool {
		return !s.loading && s.err == nil && !h.tt.HasText(zh.CommonRetry())
	})
	if p.patchCalls.Load() != patchesAfterFail {
		t.Fatalf("reread Retry resent PATCH write (%d -> %d)", patchesAfterFail, p.patchCalls.Load())
	}
	if p.getCalls.Load() <= getsBeforeRetry {
		t.Fatal("reread Retry did not trigger GET request")
	}
	if h.a.settingTexts["dl-limit"].text != "77" {
		t.Fatalf("reread Retry overwrote unsaved dl-limit draft: got %q", h.a.settingTexts["dl-limit"].text)
	}

	// After recovery, new writes must be accepted again.
	scrollInto(h, zh.SettingsActionSave())
	h.click(zh.SettingsActionSave())
	h.until("draft saved after recovery", func() bool {
		return s.saving == "" && s.v.AutoDownloadLimit == 77 && p.patchCalls.Load() == patchesAfterFail+1
	})
}

// TestAccountSettingsReloadGuardsAndNormalRefresh verifies that a normal background refresh does not block
// writes, whereas an in-flight post-failure reread blocks new writes until the reread completes.
func TestAccountSettingsReloadGuardsAndNormalRefresh(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	p := startAccountSettingsProxy(t, h)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)

	openSettingsTab(h, "library")
	h.until("account library settings loaded", func() bool {
		s := h.a.accountSettings
		return s != nil && s.loaded && !s.loading && h.tt.HasText(zh.SettingsSkipUnread())
	})
	s := h.a.accountSettings

	// 1. Normal background refresh (s.failed == ""): writes remain allowed.
	p.gateGetActive.Store(true)
	h.a.loadAccountSettings()
	waitGatedResponse(t, p.gateGetReady)
	if !s.loading || s.failed != "" {
		t.Fatalf("expected normal refresh state (loading=true, failed=\"\"), got loading=%v failed=%q", s.loading, s.failed)
	}
	patchesBefore := p.patchCalls.Load()
	skip := !s.v.UpdateSkipUnread
	h.a.saveAccountSettings(settingsGroupCheck, backend.SettingsPatch{UpdateSkipUnread: &skip})
	h.until("write accepted during normal background refresh", func() bool {
		return s.saving == "" && p.patchCalls.Load() == patchesBefore+1 && s.v.UpdateSkipUnread == skip
	})
	p.gateGet <- struct{}{}
	h.until("normal background refresh finished", func() bool { return !s.loading })

	// 2. Post-failure reread (s.loading && s.failed != ""): writes must be blocked until reread finishes.
	p.failPatch.Store(true)
	p.gateGetActive.Store(true)
	nextSkip := !skip
	h.a.saveAccountSettings(settingsGroupCheck, backend.SettingsPatch{UpdateSkipUnread: &nextSkip})
	h.until("post-failure reread gated", func() bool {
		select {
		case <-p.gateGetReady:
			return true
		default:
			return false
		}
	})
	h.until("post-failure reread in-flight", func() bool {
		return s.saving == "" && s.loading && s.failed == settingsGroupCheck
	})

	patchesDuringReload := p.patchCalls.Load()
	p.failPatch.Store(false)
	h.a.saveAccountSettings(settingsGroupCheck, backend.SettingsPatch{UpdateSkipUnread: &nextSkip})
	h.settle()
	if s.saving != "" || p.patchCalls.Load() != patchesDuringReload {
		t.Fatalf("saveAccountSettings accepted write during post-failure reread: saving=%q patches=%d->%d", s.saving, patchesDuringReload, p.patchCalls.Load())
	}

	p.gateGet <- struct{}{}
	h.until("post-failure reread finished", func() bool { return !s.loading && s.err == nil })
}

// TestAccountSettingsStaleCallbacksIgnored verifies that late read and write callbacks belonging to a
// replaced accountSettings instance are ignored without mutating old state or triggering reads on the new instance.
func TestAccountSettingsStaleCallbacksIgnored(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	p := startAccountSettingsProxy(t, h)
	// Exercise the real requests without starting the live feed or mounting
	// Settings. Both can independently trigger a read on the replacement.
	session := shiki.NewSession(h.url, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := session.Login(t.Context(), shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	h.a.conn = session
	h.a.accountSettings = &accountSettings{}
	h.a.loadAccountSettings()
	h.drain("account library settings loaded", func() bool {
		s := h.a.accountSettings
		return s != nil && s.loaded && !s.loading
	})

	// 1. Stale read callback ignored when a.accountSettings != s.
	oldS := h.a.accountSettings
	p.failGet.Store(true)
	p.gateGetActive.Store(true)
	h.a.loadAccountSettings()
	waitGatedResponse(t, p.gateGetReady)

	newS := &accountSettings{}
	act(func() { h.a.accountSettings = newS })()
	p.gateGet <- struct{}{}
	h.drain("stale read drained", func() bool { return h.a.inflight.Load() == 0 })
	h.settle()
	if !oldS.loading || oldS.err != nil {
		t.Fatalf("stale read callback mutated replaced accountSettings: loading=%v err=%v", oldS.loading, oldS.err)
	}
	if newS.reads != 0 {
		t.Fatalf("stale read callback touched new accountSettings: reads=%d", newS.reads)
	}

	// 2. Stale failed write callback ignored when a.accountSettings != s (must not trigger reread on new instance).
	oldS2 := &accountSettings{loaded: true, v: oldS.v}
	act(func() { h.a.accountSettings = oldS2 })()
	p.failPatch.Store(true)
	p.gatePatchActive.Store(true)
	skip := false
	h.a.saveAccountSettings(settingsGroupCheck, backend.SettingsPatch{UpdateSkipUnread: &skip})
	waitGatedResponse(t, p.gatePatchReady)

	newS2 := &accountSettings{}
	act(func() { h.a.accountSettings = newS2 })()
	getsBefore := p.getCalls.Load()
	p.gatePatch <- struct{}{}
	h.drain("stale write drained", func() bool { return h.a.inflight.Load() == 0 })
	h.settle()
	if oldS2.saving == "" || oldS2.saveErr != nil {
		t.Fatalf("stale write callback mutated replaced accountSettings: saving=%q saveErr=%v", oldS2.saving, oldS2.saveErr)
	}
	if newS2.reads != 0 || p.getCalls.Load() != getsBefore {
		t.Fatalf("stale write failure triggered reread on new accountSettings: newS2.reads=%d gets=%d->%d", newS2.reads, getsBefore, p.getCalls.Load())
	}
}
