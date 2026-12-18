package app

import (
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestPilotHomePage(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("NONE")
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	var mu sync.Mutex
	var pending []func()
	cfg := loadConfig(t.TempDir())
	cfg.Server = srv.URL
	a := newApp(cfg, &backend.MemoryTokens{}, func(fn func()) {
		mu.Lock()
		pending = append(pending, act(fn))
		mu.Unlock()
	})
	a.offlineRoot = t.TempDir()
	a.reduceMotion = true
	// The app starts on Home (sectionHome).
	t.Cleanup(func() { a.stop() })

	tt := ui.NewTester(a.view, 1280, 820)
	tt.SetLocale("zh-CN")
	until := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			fns := pending
			pending = nil
			mu.Unlock()
			for _, fn := range fns {
				fn()
			}
			tt.Frame()
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s; texts=%q", what, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	a.start()
	until("Home fully loaded", func() bool {
		return a.screen == screenMain && a.section == sectionHome && a.homePage != nil && a.homePage.loaded && tt.HasText(m.HomeHome())
	})

	// Enter edit mode, open Add Widget, and exit edit mode.
	if err := tt.Click(m.HomeEdit()); err != nil {
		t.Fatalf("could not click Edit Home: %v", err)
	}
	tt.Frame()
	if !a.homePage.editing || !tt.HasText(m.HomeAddWidget()) {
		t.Fatalf("did not enter edit mode: editing=%v texts=%q", a.homePage.editing, tt.Texts())
	}
	if err := tt.Click(m.HomeAddWidget()); err != nil {
		t.Fatalf("could not open the Add Widget panel: %v", err)
	}
	tt.Frame()
	if !a.homePage.adding {
		t.Fatal("Add Widget panel did not open")
	}
	// Add This Month's Updates, hidden by default.
	if err := tt.Click(m.HomeAddWidgetTitle(m.HomeModuleMonth())); err != nil {
		t.Fatalf("could not add the This Month's Updates module: %v", err)
	}
	tt.Frame()
	// Close the add panel.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	// Open the Continue Reading style panel and switch to the ticket style.
	act(func() { a.homePage.openSheet("continue") })()
	tt.Frame()
	if a.homePage.sheet != "continue" {
		t.Fatalf("widget style panel did not open: sheet=%q", a.homePage.sheet)
	}
	if err := tt.Click(m.HomeNextStyle()); err != nil {
		t.Fatalf("could not switch to the ticket style: %v", err)
	}
	tt.Frame()
	if got := a.homeStyleOf("continue", contStyles); got != "ticket" {
		t.Fatalf("did not switch to the ticket style: got %q", got)
	}
	if err := tt.Click(m.HomeFinishWidget()); err != nil {
		t.Fatalf("could not close the style panel: %v", err)
	}
	tt.Frame()
	if err := tt.Click(m.HomeFinishEditing()); err != nil {
		t.Fatalf("could not finish editing: %v", err)
	}
	tt.Frame()
	if a.homePage.editing {
		t.Fatal("did not leave edit mode")
	}

	pilotReports(t, tt)
}
