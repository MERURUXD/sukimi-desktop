package app

import (
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestPilotDownloadsHistoryOffline(t *testing.T) {
	epoch = ui.NewSignal(0)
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
	a.offlineRoot = t.TempDir()
	a.reduceMotion = true
	a.landing = sectionLib
	t.Cleanup(func() { a.stop() })

	tt := ui.NewTesterWith(a.view, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
	})
	t.Cleanup(tt.Close)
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
				t.Fatalf("Timed out waiting for %s; screen=%v section=%q downloads=%v history=%v offline=%v texts=%q",
					what, a.screen, a.section, a.downloads != nil, a.history != nil, a.off != nil, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	a.start()
	until("main window opened", func() bool {
		return a.screen == screenMain && a.libraryLoaded
	})

	// 1. Download queue.
	if err := tt.Click(m.NavDownloads()); err != nil {
		t.Fatalf("Clicking Downloads: %v", err)
	}
	until("Downloads page loaded", func() bool {
		return a.section == sectionDownload && a.downloads != nil && a.downloads.loaded &&
			tt.HasText(m.DownloadsTitle()) && (tt.HasText(m.DownloadsEmptyTitle()) || len(a.downloads.queue) > 0)
	})
	if len(a.downloads.queue) > 0 {
		d := a.downloads.queue[0]
		if !tt.HasText(d.title) {
			t.Fatalf("Download row title was not visible: title=%q texts=%q", d.title, tt.Texts())
		}
	}

	// 2. History.
	if err := tt.Click(m.NavHistory()); err != nil {
		t.Fatalf("Clicking History: %v", err)
	}
	until("History page loaded", func() bool {
		return a.section == sectionHistory && a.history != nil && !a.history.loading &&
			tt.HasText(m.NavHistory())
	})
	if len(a.history.rows) > 0 {
		until("visible history entries", func() bool {
			b := a.history.build(fake.Now)
			return b.shown > 0 || tt.HasText(m.HistoryEmpty()) || tt.HasText(m.HistoryUnfinishedEmpty())
		})
	}

	// 3. Offline shelf (open it while empty).
	st, err := offline.Open(a.offlineRoot, backend.AccountOf(backend.SuwayomiAt(srv.URL), apitest.UserID), srv.URL)
	if err != nil {
		t.Fatalf("Opening the local copy: %v", err)
	}
	act(func() { a.showOffline(st, nil) })()
	until("offline shelf", func() bool {
		return a.screen == screenOffline && a.off != nil && tt.HasText(m.OfflineShelfTitle()) && tt.HasText(m.OfflineReconnect())
	})

	pilotReports(t, tt)
}
