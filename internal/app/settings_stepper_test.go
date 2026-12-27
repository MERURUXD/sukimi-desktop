package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// stepperHarness opens Shiki's server settings and records every value written to the concurrent download count.
// Writes wait while hold is set and fail without reaching the server while fail is set.
func stepperHarness(t *testing.T) (h *harness, hold, fail *atomic.Bool, writes func() []int) {
	t.Helper()
	srv := shikitest.Start(t)
	h = newHarness(t, "NONE", nil, "")
	hold, fail = &atomic.Bool{}, &atomic.Bool{}
	var mu sync.Mutex
	var sent []int
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && r.URL.Path == "/api/v1/server/settings" {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var p api.ServerSettingsPatch
			_ = json.Unmarshal(body, &p)
			if p.DownloadsAtOnce != nil {
				mu.Lock()
				sent = append(sent, *p.DownloadsAtOnce)
				mu.Unlock()
			}
			for hold.Load() && r.Context().Err() == nil {
				time.Sleep(time.Millisecond)
			}
			if fail.Load() {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "虚构的写入失败"})
				return
			}
		}
		srv.Shiki.Handler().ServeHTTP(w, r)
	})))
	t.Cleanup(func() {
		hold.Store(false)
		srv.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, tabServer)
	h.until("server settings", func() bool {
		f := h.a.serverConf
		return f != nil && f.loaded && !f.loading && hasLabel(h, zh.SettingsStepUp(zh.SettingsServerDownloadsAtOnce()))
	})
	return h, hold, fail, func() []int {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sent)
	}
}

func TestSettingStepperAddsUpClicksIntoOneWrite(t *testing.T) {
	h, hold, _, writes := stepperHarness(t)
	name := zh.SettingsServerDownloadsAtOnce()
	more, less := zh.SettingsStepUp(name), zh.SettingsStepDown(name)
	scrollInto(h, more)
	hold.Store(true)
	for range 3 {
		h.click(more)
	}
	if !hasLabel(h, zh.SettingsPickerAria(name, "6")) || len(writes()) != 0 {
		t.Fatalf("Clicks should show at once and wait to be written: %v, %q", writes(), h.tt.Texts())
	}
	h.until("one write", func() bool { return h.a.serverConf.saving && len(writes()) == 1 })

	// The control keeps working during its own write, and the write that returns does not undo newer clicks.
	h.click(less)
	hold.Store(false)
	h.until("latest number written", func() bool { return !h.a.serverConf.saving && h.a.serverConf.settings.DownloadsAtOnce == 5 })
	h.until("draft settled", func() bool { return !h.a.settingSteps["server-downloads-at-once"].dirty })
	if got := writes(); !slices.Equal(got, []int{6, 5}) {
		t.Fatalf("Writes: %v, want [6 5]", got)
	}
	if !hasLabel(h, zh.SettingsPickerAria(name, "5")) {
		t.Fatalf("Saved number is not shown; visible text: %q", h.tt.Texts())
	}

	// Stepping there and back leaves nothing to write.
	h.click(more)
	h.click(less)
	h.until("draft dropped", func() bool { return !h.a.settingSteps["server-downloads-at-once"].dirty })
	if got := writes(); len(got) != 2 {
		t.Fatalf("An unchanged number was written: %v", got)
	}

	for range 12 {
		if r, ok := h.tt.AccessByRole(ui.RoleButton, more); ok && !r.Disabled {
			h.click(more)
		}
	}
	h.until("maximum written", func() bool { return h.a.serverConf.settings.DownloadsAtOnce == 10 && !h.a.serverConf.saving })
	if r, ok := h.tt.AccessByRole(ui.RoleButton, more); !ok || !r.Disabled {
		t.Fatal("The increase button should stop at the maximum")
	}
}

func TestSettingStepperFailureShowsServerValue(t *testing.T) {
	h, _, fail, writes := stepperHarness(t)
	name := zh.SettingsServerDownloadsAtOnce()
	scrollInto(h, zh.SettingsStepUp(name))
	fail.Store(true)
	h.click(zh.SettingsStepUp(name))
	f := h.a.serverConf
	h.until("write failed and reread", func() bool { return f.saveErr != nil && !f.saving && !f.loading })
	h.tt.Frame()
	if !hasLabel(h, zh.SettingsPickerAria(name, "3")) || !h.tt.HasText(f.saveErr(zh)) {
		t.Fatalf("After a failure the server value and the reason should show; visible text: %q", h.tt.Texts())
	}
	h.tt.Advance(5 * stepSaveDelay)
	h.settle()
	if got := writes(); !slices.Equal(got, []int{4}) {
		t.Fatalf("A failed write was repeated: %v", got)
	}
}

// Leaving the page keeps the pending number; ending the session drops it, so it cannot reach the next server.
func TestSettingStepperPendingWriteFollowsSession(t *testing.T) {
	h, _, _, writes := stepperHarness(t)
	more := zh.SettingsStepUp(zh.SettingsServerDownloadsAtOnce())
	scrollInto(h, more)
	h.click(more)
	openSettingsTab(h, tabGeneral)
	h.until("written after leaving the page", func() bool { return h.a.serverConf.settings.DownloadsAtOnce == 4 })

	openSettingsTab(h, tabServer)
	h.until("server settings", func() bool { return !h.a.serverConf.loading && hasLabel(h, more) })
	scrollInto(h, more)
	h.click(more)
	act(h.a.resetSession)()
	h.tt.Advance(5 * stepSaveDelay)
	h.settle()
	if got := writes(); !slices.Equal(got, []int{4}) || h.a.settingSteps != nil {
		t.Fatalf("A pending number outlived its session: %v", got)
	}
}

// Controls shorter than the row's minimum height must share its center with the label.
func TestSettingRowCentersShortControls(t *testing.T) {
	tt := newTester(func() {
		ui.Column().Style(s.Width(600)).Children(func() {
			settingRow("虚构开关", "", func() { ui.Box().Label("矮控件").Role(ui.RoleImage).Style(s.Width(44), s.Height(16)) })
		})
	})
	tt.Frame()
	name, ok1 := tt.Find("虚构开关")
	ctrl, ok2 := tt.Find("矮控件")
	if !ok1 || !ok2 {
		t.Fatal("Row is incomplete")
	}
	const center = settingsRowMinH / 2
	for what, r := range map[string]ui.Rect{"label": name, "control": ctrl} {
		if mid := r.Y + r.H/2; mid < center-1 || mid > center+1 {
			t.Errorf("%s center y=%v, want %v", what, mid, center)
		}
	}
}
