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

func TestPilotTrackAsideAndSheets(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("NONE")
	fake.Mangas = 3
	fake.Chapters = 4
	fake.Pages = 2
	fake.SetTrackers([]apitest.Tracker{{
		ID: 1, Name: "虚构追踪", Icon: "/tracker/fake.svg", IsLoggedIn: true,
		SupportsPrivateTracking: true, SupportsReadingDates: true, SupportsTrackDeletion: true,
		Scores:   []string{"0", "1", "2", "3", "4", "5"},
		Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}, {Name: "Completed", Value: 2}},
	}})
	fake.SetTracks([]apitest.Track{{
		ID: 1, MangaID: 1, TrackerID: 1, RemoteID: "r1", Title: "远端标题",
		Status: 1, LastChapterRead: 3, TotalChapters: 10, Score: 4, DisplayScore: "4",
	}})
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
	a.bangumiClient = offlineBangumi(t)
	t.Cleanup(func() { stopApp(a) })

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
				t.Fatalf("timed out waiting for %s; screen=%v detail=%v trackSheet=%v texts=%q",
					what, a.screen, a.detail != nil, a.trackSheet != nil, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	a.start()
	until("main window opened", func() bool {
		return a.screen == screenMain && a.libraryLoaded && a.mangaByID(1) != nil
	})

	act(func() { a.openDetailFrom(a.mangaByID(1), sectionLib) })()
	until("details and tracking loaded", func() bool {
		return a.detail != nil && a.tracking != nil && a.tracking.loaded &&
			a.mangaTracking(1).loaded && len(a.mangaTracking(1).records) == 1
	})

	// The sidebar shows the additional tracking entry when a non-Bangumi tracker is signed in.
	until("tracking sidebar", func() bool {
		return tt.HasText(m.TrackingOn("虚构追踪")) || tt.HasText(m.TrackingAlsoOn("虚构追踪"))
	})

	act(func() { a.openTrackSheet(trackSheetAll, 1, 0, 0) })()
	until("all trackers panel", func() bool {
		return a.trackSheet != nil && a.trackSheet.win.open &&
			a.trackSheet.kind == trackSheetAll &&
			tt.HasText(m.TrackingTitle()) &&
			tt.HasText("虚构追踪")
	})

	act(func() { a.openTrackSheet(trackSheetEdit, 1, 1, 1) })()
	until("edit record panel", func() bool {
		return a.trackSheet != nil && a.trackSheet.win.open &&
			a.trackSheet.kind == trackSheetEdit &&
			tt.HasText(m.TrackingProgress()) &&
			(tt.HasText("远端标题") || tt.HasText("虚构追踪"))
	})

	pilotReports(t, tt)
}
