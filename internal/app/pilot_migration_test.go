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

func TestPilotMigrationSheet(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("NONE")
	fake.Mangas = 3
	fake.Chapters = 5
	fake.Pages = 3
	fake.Now = time.Unix(1_000_000, 0)
	target := apitest.FakeManga(4)
	target.Source, target.Category = 3, 2
	fake.SetManga(4, target)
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
				t.Fatalf("timed out waiting for %s; screen=%v migSheet=%v texts=%q",
					what, a.screen, a.migSheet != nil, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	a.start()
	until("main window opened", func() bool {
		return a.screen == screenMain && a.libraryLoaded && a.mangaByID(1) != nil
	})

	act(func() { a.openMigration(a.mangaByID(1)) })()
	until("migration panel", func() bool {
		return a.migSheet != nil && a.migSheet.open &&
			tt.HasText(m.MigrationUiTitle()) &&
			(tt.HasText(m.MigrationUiIncludeLanguages()) || a.migrationSearch != nil)
	})
	until("candidate search completed", func() bool {
		s := a.migrationSearch
		if s == nil || s.srcState.loading {
			return false
		}
		for _, hit := range s.hits {
			if hit.state == searchWait {
				return false
			}
		}
		return tt.HasText(m.MigrationUiIncludeLanguages())
	})

	pilotReports(t, tt)
}
