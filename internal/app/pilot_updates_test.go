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

func TestPilotUpdates(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("NONE")
	fake.Mangas = 3
	fake.Chapters = 5
	fake.Pages = 3
	fake.Now = time.Unix(1_000_000, 0)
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
	a.reduceMotion = true
	a.landing = sectionLib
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
				t.Fatalf("timed out waiting for %s; screen=%v section=%q updates=%v texts=%q",
					what, a.screen, a.section, a.updates != nil, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	a.start()
	until("main window opened", func() bool {
		return a.screen == screenMain && a.libraryLoaded
	})

	if err := tt.Click(m.NavUpdates()); err != nil {
		t.Fatalf("could not click Updates: %v", err)
	}
	until("Updates page loaded", func() bool {
		return a.section == sectionUpdate && a.updates != nil && !a.updates.loading &&
			tt.HasText(m.NavUpdates()) &&
			(tt.HasText(m.UpdatesEmpty()) || len(a.updates.rows) > 0 || tt.HasText(m.UpdatesCheck()))
	})
	if len(a.updates.rows) > 0 {
		title := a.updates.rows[0].title
		if !tt.HasText(title) {
			t.Fatalf("update row title is not visible: title=%q texts=%q", title, tt.Texts())
		}
	}

	pilotReports(t, tt)
}
