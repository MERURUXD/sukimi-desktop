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

func TestPilotLibraryToDetailToReader(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("NONE")
	fake.Mangas = 6
	fake.Chapters = 5
	fake.Pages = 4
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	var mu sync.Mutex
	var pending []func()
	cfg := loadConfig(t.TempDir())
	cfg.Server = srv.URL
	cfg.Reading = "ltr"
	a := newApp(cfg, &backend.MemoryTokens{}, func(fn func()) {
		mu.Lock()
		pending = append(pending, act(fn))
		mu.Unlock()
	})
	a.offlineRoot = t.TempDir()
	a.reduceMotion = true
	a.landing = sectionLib
	a.bangumiClient = offlineBangumi(t)
	t.Cleanup(func() { stopApp(a) })

	tt := ui.NewTester(a.view, 1200, 760)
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
				t.Fatalf("Timed out waiting for %s; screen=%v section=%q detail=%v texts=%q", what, a.screen, a.section, a.detail != nil, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	a.start()
	until("library loaded", func() bool {
		return a.screen == screenMain && a.libraryLoaded && len(a.mangas) == 6 && tt.HasText(a.mangas[0].title)
	})

	// 1. Enter Library multi-select, select all, and exit with Esc.
	if err := tt.Click(m.LibraryMultiSelect()); err != nil {
		t.Fatalf("Enter multiselect: %v", err)
	}
	tt.Frame()
	if !a.picking || !tt.HasText(m.LibrarySelectAll()) {
		t.Fatalf("Multiselect bar did not appear: picking=%v texts=%q", a.picking, tt.Texts())
	}
	if err := tt.Click(m.LibrarySelectAll()); err != nil {
		t.Fatalf("Select all: %v", err)
	}
	tt.Frame()
	if len(a.picked) != 6 {
		t.Fatalf("Unexpected Select All count: %d", len(a.picked))
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.picking {
		t.Fatal("Esc did not exit multiselect")
	}

	// 2. Open work details and wait for chapters to load.
	firstTitle := a.mangas[0].title
	if err := tt.Click(firstTitle); err != nil {
		t.Fatalf("Click title %q: %v", firstTitle, err)
	}
	until("chapters loaded in manga details", func() bool {
		return a.detail != nil && !a.detail.loading && len(a.detail.chapters) == 5 && tt.HasText(a.detail.chapters[0].name)
	})

	// 3. Use Start Reading or Continue Reading in details and verify page 1 appears.
	if err := tt.Click(a.detail.chapters[0].name); err != nil {
		t.Fatalf("Click chapter: %v", err)
	}
	until("reader opens on page 1", func() bool {
		_, ok := tt.Find(m.ReaderPage(1))
		return a.screen == screenReader && ok
	})

	// 4. Press Esc to return to details and again to return to Library.
	tt.Key(0, ui.KeyEscape)
	until("return to the detail page", func() bool {
		return a.screen == screenMain && a.detail != nil && tt.HasText(m.DetailChaptersHeading())
	})
	tt.Key(0, ui.KeyEscape)
	until("return to the library", func() bool {
		return a.detail == nil && tt.HasText(m.LibraryTitle())
	})

	pilotReports(t, tt)
}
