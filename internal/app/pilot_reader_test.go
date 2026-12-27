package app

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// The minimal page-turn path uses real data flow: fetch from the fake server, decode, and deliver the result to the UI.
func TestPilotReader(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("NONE")
	fake.Pages = 6
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	var mu sync.Mutex
	var pending []func()
	cfg := loadConfig(t.TempDir())
	cfg.Server, cfg.Reading = srv.URL, "ltr"
	a := newApp(cfg, &backend.MemoryTokens{}, func(fn func()) {
		mu.Lock()
		pending = append(pending, act(fn))
		mu.Unlock()
	})
	a.offlineRoot, a.reduceMotion = t.TempDir(), true
	t.Cleanup(func() { a.stop() })

	tt := ui.NewTester(func() {
		ui.Current().SetTheme(appTheme(false, false))
		a.readerView()
	}, 800, 600)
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
				t.Fatalf("Timed out waiting for %s; visible text: %q", what, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	showing := func(n int) func() bool {
		return func() bool { _, ok := tt.Find(m.ReaderPage(n)); return ok }
	}

	a.start()
	until("connection to the server", func() bool { return a.conn != nil })
	r, err := a.conn.MangaDetail(context.Background(), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	d := &detail{m: &manga{id: 1}}
	d.fill(r)
	a.screen = screenMain
	a.openChapter(d, 0, "")
	until("page 1", showing(1))
	start := a.reader.index
	box, _ := tt.Find(m.ReaderPage(start + 1))
	if box.W <= 0 || box.H <= 0 || box.H > 600.5 {
		t.Fatalf("Page bounds: %+v", box)
	}

	tt.Key(0, ui.KeyRight)
	until("arrow key turns to page 2", showing(2))
	if showing(1)() {
		t.Fatal("Previous page is still visible")
	}
	tt.Key(0, ui.KeyLeft)
	until("arrow key returns to page 1", showing(1))
	tt.Wheel(ui.Point{X: 400, Y: 300}, 0, 1, false, 0)
	until("page turn with the mouse wheel", showing(2))

	// Click the right side; turn only after the double-click interval.
	tt.ClickAt(ui.Point{X: 760, Y: 300})
	until("page turn with a click", func() bool { tt.Advance(50 * time.Millisecond); return showing(3)() })

	fit, _ := tt.Find(m.ReaderPage(3))
	tt.Pinch(ui.Point{X: 400, Y: 300}, 2)
	tt.Frame()
	zoomed, _ := tt.Find(m.ReaderPage(3))
	if zoomed.W <= fit.W*1.5 {
		t.Fatalf("Pinch did not zoom in: %+v → %+v", fit, zoomed)
	}
	tt.Press(ui.Point{X: 400, Y: 300}, 0)
	tt.MoveTo(ui.Point{X: 400, Y: 240})
	tt.Release(ui.Point{X: 400, Y: 240})
	tt.Frame()
	panned, _ := tt.Find(m.ReaderPage(3))
	if panned.Y >= zoomed.Y {
		t.Fatalf("Drag did not pan the page: %+v → %+v", zoomed, panned)
	}
	if a.reader.index != 2 {
		t.Fatalf("Drag was treated as a page turn: %d", a.reader.index)
	}

	tt.Key(0, ui.KeyEscape)
	until("reader closed", func() bool { return a.screen != screenReader })
	pilotReports(t, tt)
}

func TestPilotReaderBarsAndStrip(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("NONE")
	fake.Pages = 6
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	var mu sync.Mutex
	var pending []func()
	cfg := loadConfig(t.TempDir())
	cfg.Server, cfg.Reading = srv.URL, "ltr"
	a := newApp(cfg, &backend.MemoryTokens{}, func(fn func()) {
		mu.Lock()
		pending = append(pending, act(fn))
		mu.Unlock()
	})
	a.offlineRoot, a.reduceMotion = t.TempDir(), true
	t.Cleanup(func() { a.stop() })

	tt := ui.NewTester(func() {
		ui.Current().SetTheme(appTheme(false, false))
		a.readerView()
	}, 1200, 800)
	tt.SetLocale("zh-CN")
	drain := func() {
		mu.Lock()
		fns := pending
		pending = nil
		mu.Unlock()
		for _, fn := range fns {
			fn()
		}
		tt.Frame()
	}
	until := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			drain()
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("Timed out waiting for %s; visible text: %q", what, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	a.start()
	until("connection to the server", func() bool { return a.conn != nil })
	r, err := a.conn.MangaDetail(context.Background(), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	d := &detail{m: &manga{id: 1}}
	d.fill(r)
	a.screen = screenMain
	a.openChapter(d, 0, "")
	until("page 1 and both reader bars", func() bool {
		_, p1 := tt.Find(m.ReaderPage(1))
		_, chBtn := tt.Find(m.ReaderChapters())
		_, setBtn := tt.Find(m.ReaderSettings())
		return p1 && chBtn && setBtn
	})

	// 1. Jump to page 4 with the footer segments.
	tt.Click(m.ReaderJumpToPage(4))
	until("jump to page 4", func() bool {
		_, ok := tt.Find(m.ReaderPage(4))
		return ok && a.reader.index == 3
	})

	// 2. Toggle the page bookmark in the toolbar.
	tt.Click(m.DetailAddPageBookmark())
	until("page bookmark added", func() bool {
		_, ok := tt.Find(m.DetailRemovePageBookmark())
		return ok
	})

	// 3. Reader settings popover: toggle spreads, use background swatches and the prefetch stepper, and verify Esc closes only the popover.
	tt.Click(m.ReaderSettings())
	for range 25 {
		tt.Advance(16 * time.Millisecond)
	}
	until("settings panel opened", func() bool {
		_, ok := tt.Find(m.ReaderDoublePage())
		return ok && a.reader.pop == popSettings
	})
	tt.Click(m.ReaderDoublePage())
	tt.Frame()
	if !a.reader.twoUp {
		t.Fatal("Enabling two-page mode had no effect")
	}
	// Background swatches are under Display; the prefetch stepper is under Controls.
	tt.Click(m.ReaderTabPicture())
	tt.Advance(kitSpringSettle.Duration)
	// The swatches are below the fold.
	panel, _ := tt.Find(m.ReaderEnhance())
	for range 6 {
		tt.Wheel(ui.Point{X: panel.X, Y: panel.Y + panel.H/2}, 0, 120, false, 0)
		tt.Frame()
	}
	tt.Click(m.ReaderBackgroundSwatch(m.ReaderBackgroundBlack()))
	tt.Frame()
	if a.rc().readerBg() != "black" {
		t.Fatalf("Could not change the background swatch: got %q", a.rc().readerBg())
	}
	tt.Click(m.ReaderTabControls())
	tt.Advance(kitSpringSettle.Duration)
	beforePreload := a.cfg.readerPreload()
	tt.Click(m.ReaderIncreasePreloadScreen())
	tt.Frame()
	if a.cfg.readerPreload() != beforePreload+1 {
		t.Fatalf("Preload stepper did not take effect: %d -> %d", beforePreload, a.cfg.readerPreload())
	}
	tt.Key(0, ui.KeyEscape)
	for range 30 {
		tt.Advance(16 * time.Millisecond)
	}
	if a.reader.pop != popNone || a.screen != screenReader {
		t.Fatalf("Esc should close only the settings popup: pop=%v screen=%v", a.reader.pop, a.screen)
	}

	// 4. Switch chapters from the chapter menu.
	if len(d.chapters) > 1 {
		targetCh := d.chapters[1].name
		tt.Click(m.ReaderChapters())
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		until("chapter picker opened", func() bool {
			return a.reader.pop == popChapters
		})
		tt.Click(targetCh)
		until("switch to chapter 2", func() bool {
			return a.reader.chapterIndex(a.reader.index) == 1
		})
	}

	// 5. Switch to long-strip mode and check rendering, wheel scrolling, and Ctrl/Cmd+wheel width changes.
	tt.Key(0, ui.KeyM)
	until("long-strip mode takes effect", func() bool {
		return a.reader.mode == "strip"
	})
	tt.Frame()
	w0 := a.reader.stripWidth
	tt.Wheel(ui.Point{X: 600, Y: 400}, 0, -1, false, zoomMods())
	tt.Frame()
	if a.reader.stripWidth <= w0 {
		t.Fatalf("Zooming the strip did not increase its width: %v -> %v", w0, a.reader.stripWidth)
	}
	tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 1200, true, 0)
	tt.Frame()
	if a.reader.list.state().Y() <= 0 {
		t.Fatalf("Strip list did not scroll down: y=%v", a.reader.list.state().Y())
	}

	// 6. The dock hides when idle and reappears when the pointer reaches the bottom edge.
	tt.MoveTo(ui.Point{X: 600, Y: 400})
	tt.Frame()
	tt.Advance(barIdle + 100*time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find(m.ReaderSettings()); ok {
		t.Fatal("Dock did not hide after barIdle elapsed")
	}
	tt.MoveTo(ui.Point{X: 600, Y: a.reader.viewH - 20})
	tt.Frame()
	if _, ok := tt.Find(m.ReaderSettings()); !ok {
		t.Fatal("Moving the pointer to the bottom edge did not reveal the dock")
	}

	pilotReports(t, tt)
}
