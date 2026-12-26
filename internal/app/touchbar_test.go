package app

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/touchbar"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// fakeTouchBar stands in for the native console, recording pushed state and allowing the test to send actions.
type fakeTouchBar struct {
	h        *harness
	attached int
	closed   int
	shown    []touchbar.State
	intent   func(touchbar.Intent)
}

func (f *fakeTouchBar) host(onIntent func(touchbar.Intent)) (func(touchbar.State), io.Closer) {
	f.attached++
	f.intent = onIntent
	return func(s touchbar.State) { f.shown = append(f.shown, s) }, closerFunc(func() { f.closed++ })
}

type closerFunc func()

func (c closerFunc) Close() error { c(); return nil }

func (f *fakeTouchBar) on() bool { return f.attached > f.closed }

func (f *fakeTouchBar) last() touchbar.State { return f.shown[len(f.shown)-1] }

func (f *fakeTouchBar) send(in touchbar.Intent) { f.h.post(act(func() { f.intent(in) })) }

func touchBarHarness(t *testing.T, mode string) (*harness, *fakeTouchBar) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = mode
	f := &fakeTouchBar{h: h}
	h.a.shell.touchBar = func(on func(touchbar.Intent)) (func(touchbar.State), io.Closer) {
		show, sub := f.host(on)
		return show, sub
	}
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.until("Touch Bar attached and showing the chapter", func() bool { return f.on() && len(f.shown) > 0 && f.last().Total == 3 })
	return h, f
}

func TestTouchBarFollowsReader(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	s := f.last()
	if s.Placement != touchbar.Full || !s.RTL || s.Strip || s.First != 1 || s.Last != 1 || len(s.Loaded) != 3 {
		t.Fatalf("Unexpected state on entering the reader: %+v", s)
	}
	if s.Text.NextChapter != locales.In("").ReaderNextChapter() {
		t.Fatalf("Touch Bar text did not use the UI language: %q", s.Text.NextChapter)
	}
	f.send(touchbar.Intent{Kind: touchbar.Jump, Value: 3})
	h.until("release jumps to page 3", func() bool { return h.at("第 1 话", "3 / 3") && f.last().First == 3 })
	f.send(touchbar.Intent{Kind: touchbar.Chapter, Value: 1})
	h.until("switch to the next chapter", func() bool { return h.at("第 2 话", "1 / 3") && f.last().First == 1 })

	h.tt.Key(0, ui.KeyEscape)
	h.until("browsing console restored after leaving the reader", func() bool { return h.a.screen == screenMain && f.on() && f.last().BrowseID != "" })
}

func TestTouchBarScrubShowsOnlyPageNumber(t *testing.T) {
	h, f := touchBarHarness(t, "ltr")
	label := locales.In("").TouchBarScrubPage(2, 3)
	f.send(touchbar.Intent{Kind: touchbar.Scrub, Value: 2})
	h.until("main window shows the page number while scrubbing", func() bool { return h.tt.HasText(label) && h.at("第 1 话", "1 / 3") })
	f.send(touchbar.Intent{Kind: touchbar.Scrub, Value: 0})
	h.until("page number disappears on release without turning the page", func() bool { return !h.tt.HasText(label) && h.at("第 1 话", "1 / 3") })
}

func TestTouchBarSettingsUseReaderActions(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetDirection, Text: "ltr"})
	h.until("switch to left to right", func() bool { return h.a.reader.mode == "ltr" && !f.last().RTL })
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetBright, Value: 70})
	h.until("brightness matches reader settings", func() bool { return h.a.rc().ReaderBright == 70 && f.last().Bright == 70 })
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetMode, Text: "strip"})
	h.until("switch to long strip", func() bool { return h.a.reader.mode == "strip" && f.last().Strip })
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetStripWidth, Value: 999})
	h.until("strip width clamped to range", func() bool { return f.last().StripWidth == stripMax })
}

func TestTouchBarPlacementSetting(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	h.post(act(func() { h.a.setReaderTouchBar("shared") }))
	h.until("both versions coexist", func() bool { return f.on() && f.last().Placement == touchbar.Shared })
	if h.a.cfg.ReaderTouchBar != "shared" {
		t.Fatalf("Setting was not saved: %q", h.a.cfg.ReaderTouchBar)
	}
	h.post(act(func() { h.a.setReaderTouchBar("off") }))
	h.until("Touch Bar detaches immediately when disabled", func() bool { return !f.on() })
	h.post(act(func() { h.a.setReaderTouchBar("full") }))
	h.until("full-width controls restored when re-enabled", func() bool { return f.on() && f.last().Placement == touchbar.Full && h.a.cfg.ReaderTouchBar == "" })
}

// The completion screen yields the whole bar. Pending page jumps or chapter changes must not move the page behind it.
func TestTouchBarSuspendsForFinish(t *testing.T) {
	h, f := touchBarHarness(t, "ltr")
	r := h.a.reader
	f.send(touchbar.Intent{Kind: touchbar.Chapter, Value: 1})
	h.until("chapter 2", func() bool { return h.reading("第 2 话", 1) })
	f.send(touchbar.Intent{Kind: touchbar.Chapter, Value: 1})
	h.until("chapter 3", func() bool { return h.reading("第 3 话", 1) })
	h.pageDown(3)
	h.until("full Touch Bar relinquished while completion screen is open", func() bool { return r.end != nil && f.last().Suspended })
	f.send(touchbar.Intent{Kind: touchbar.Jump, Value: 1})
	f.send(touchbar.Intent{Kind: touchbar.Chapter, Value: -1})
	h.settle()
	if r.end == nil || !h.reading("第 3 话", 3) {
		t.Fatalf("Page changed behind the completion screen: completion screen=%v, chapter %s page %d", r.end != nil, r.here().chapter().name, r.pages[r.index].num+1)
	}
}

func TestTouchBarSuspendsForChapterSearch(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	h.post(act(h.a.reader.openChapterMenu))
	h.until("full Touch Bar relinquished while the chapter menu is open", func() bool { return f.last().Suspended })
	h.post(act(func() { h.a.reader.pop = popNone }))
	h.until("space reclaimed after close", func() bool { return !f.last().Suspended })
}

func TestTouchBarSettingOnlyWithTouchBar(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.post(act(func() { h.a.reader.pop, h.a.readerTab = popSettings, 2 }))
	m := locales.In("")
	h.until("action bar", func() bool { return h.tt.HasText(m.ReaderKeepAwake()) })
	if h.tt.HasText(m.TouchBarSetting()) {
		t.Fatal("This setting should not appear on a computer without a Touch Bar")
	}
}

func TestTouchBarEscapeClosesOverlayFirst(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	h.post(act(func() { h.a.reader.pop = popSettings }))
	h.until("settings panel open", func() bool { return h.a.reader.pop == popSettings })
	f.send(touchbar.Intent{Kind: touchbar.Escape})
	h.until("panel closes first, reader stays open", func() bool { return h.a.reader != nil && h.a.reader.pop == popNone && h.a.screen == screenReader })
	f.send(touchbar.Intent{Kind: touchbar.Escape})
	h.until("second press closes the reader", func() bool { return h.a.screen != screenReader })
}

func TestTouchBarLabelsMarkedPage(t *testing.T) {
	_, f := touchBarHarness(t, "rtl")
	if got, want := f.last().Text.MarkedThis, locales.In("").TouchBarMarkedThis(1); got != want {
		t.Fatalf("Label for a bookmarked page = %q, want %q", got, want)
	}
}

func TestTouchBarRulerPreviewDoesNotSave(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	dir := t.TempDir()
	// Global scope, so the release lands in the config file rather than this work's record.
	h.post(func() { h.a.cfg.path, h.a.readerScope = filepath.Join(dir, "config.json"), scopeGlobal })
	f.send(touchbar.Intent{Kind: touchbar.Preview, Setting: touchbar.SetBright, Value: 60})
	h.until("brightness updates during drag", func() bool { return h.a.reader != nil && h.a.reader.bright == 60 })
	if loadConfig(dir).ReaderBright == 60 {
		t.Fatal("Dragging should not save the config")
	}
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetBright, Value: 60})
	h.until("saved on release", func() bool { return loadConfig(dir).ReaderBright == 60 })
}

func TestTouchBarYieldsWhileRouteAskOpen(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	h.post(act(func() { h.a.reader.ask = &routeAsk{open: true} }))
	h.until("Touch Bar relinquished while the candidate panel is open", func() bool { return f.last().Suspended })
	at := h.a.reader.index
	f.send(touchbar.Intent{Kind: touchbar.Chapter, Value: 1})
	f.send(touchbar.Intent{Kind: touchbar.Escape})
	h.post(func() {})
	if h.a.reader.index != at || h.a.reader.ask == nil {
		t.Fatal("Touch Bar intents should be ignored with the candidate panel open")
	}
}

func TestTouchBarFilterDragOnlyProcessesVisiblePages(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	r := h.a.reader
	h.until("current and next pages loaded", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil })
	rev, looks, next := r.upscaleRev, r.lookRev, r.pages[1].image
	for _, v := range []int{10, 15, 25} {
		f.send(touchbar.Intent{Kind: touchbar.Preview, Setting: touchbar.SetWarm, Value: v})
	}
	h.until("preview reaches the final step", func() bool { return r.pages[0].look.warm == 25 })
	if r.upscaleRev != rev || r.lookRev != looks || r.pages[1].loading || r.pages[1].image != next || h.a.rc().ReaderWarm != 0 {
		t.Fatal("Dragging reset upscaling, reprocessed neighboring pages, or wrote the config")
	}
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetWarm, Value: 25})
	h.until("neighboring pages receive the filter after release", func() bool { return r.pages[1].look.warm == 25 })
	// Appearance changes do not reset upscaling (output does not depend on filters; see relookReaderUpscale). Committing updates only settings and look, once.
	if r.lookRev != looks+1 || r.upscaleRev != rev || r.look.warm != 25 || h.a.rc().ReaderWarm != 25 {
		t.Fatal("Release should commit exactly once")
	}
	f.send(touchbar.Intent{Kind: touchbar.Preview, Setting: touchbar.SetBright, Value: 60})
	h.until("brightness preview", func() bool { return r.pages[0].look.bright == 60 })
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetBright, Value: 100})
	h.until("drag back to the original value", func() bool { return r.pages[0].look == r.look })
}

func TestTouchBarClosingCancelsFilterPreview(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	r := h.a.reader
	f.send(touchbar.Intent{Kind: touchbar.Preview, Setting: touchbar.SetBright, Value: 60})
	h.until("preview takes effect", func() bool { return r.pages[0].look.bright == 60 })
	h.post(func() { h.a.setReaderTouchBar("off") })
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetBright, Value: 60})
	h.until("original value restored after detaching", func() bool { return !f.on() && r.bright == 100 && r.pages[0].look.bright == 100 })
}

func TestTouchBarGPUPreviewReusesBitmap(t *testing.T) {
	fullEnhance(t)
	h, f := touchBarHarness(t, "rtl")
	r := h.a.reader
	h.until("page ready", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil })
	for _, warm := range []int{0, 25} {
		if warm != 0 {
			f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetWarm, Value: warm})
			h.until("warm tint applied", func() bool { return r.pages[0].look.warm == warm && r.pages[1].look.warm == warm })
		}
		rev, current, next := r.upscaleRev, r.pages[0].image, r.pages[1].image
		for _, v := range []int{90, 60, 75} {
			f.send(touchbar.Intent{Kind: touchbar.Preview, Setting: touchbar.SetBright, Value: v})
			h.until("preview uses the unfiltered bitmap", func() bool {
				return r.bright == float64(v) && !r.pages[0].loading && r.pages[0].look.warm == 0
			})
			if warm != 0 && v == 90 {
				current = r.pages[0].image
			}
			if r.pages[0].image != current || r.pages[1].image != next || r.upscaleRev != rev || r.pages[0].look.bright != 100 {
				t.Fatal("Brightness adjustment reprocessed a page")
			}
		}
		f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetBright, Value: 100})
		h.until("drag back to the original value", func() bool { return !r.previewing && r.pages[0].look == r.look })
	}
}

// tap presses label like a user and waits until the action goes through. Browse Touch Bar keys include a data revision,
// so a background library reload can push an identical-looking bar with new keys and invalidate old taps. Retry against the new revision as a user would.
// Use the same staleness check as browseIntent: call pushBrowseBar first, then compare revisions.
func (f *fakeTouchBar) tap(label string) {
	f.h.t.Helper()
	f.deliver(label, func() touchbar.Intent { return f.browseTap(label) }, func() {})
}

// deliver sends the intent built from the latest pushed state, rebuilding it
// when a newer revision has made it stale. landed runs right after the intent,
// before anything else can push another revision.
func (f *fakeTouchBar) deliver(what string, build func() touchbar.Intent, landed func()) {
	f.h.t.Helper()
	for range 5 {
		in := build()
		handled, dropped := false, false
		f.h.post(act(func() {
			if l := f.h.a.touchBar; f.h.a.screen == screenMain && l != nil && l.browse != nil {
				f.h.a.pushBrowseBar(l)
				dropped = in.Text != l.last.BrowseID
			}
			f.intent(in)
			if !dropped {
				landed()
			}
			handled = true
		}))
		f.h.until("tap delivered", func() bool { return handled })
		if !dropped {
			return
		}
	}
	f.h.t.Fatalf("Touch Bar kept republishing controls, so %q could not be delivered", what)
}

func (f *fakeTouchBar) browseTap(label string) touchbar.Intent {
	f.h.t.Helper()
	s := f.last()
	for i, c := range s.Controls {
		if c.Label == label && c.Enabled {
			return touchbar.Intent{Kind: touchbar.Browse, Text: s.BrowseID, Value: i}
		}
	}
	f.h.t.Fatalf("No enabled control %q; current controls: %+v", label, s.Controls)
	return touchbar.Intent{}
}

func TestTouchBarBrowseNavigationAndFocus(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	f := &fakeTouchBar{h: h}
	h.a.shell.touchBar = f.host
	h.connect()
	h.until("library controls", func() bool { return len(f.shown) > 0 && h.tt.HasText("虚构作品 2") && len(f.last().Controls) > 1 })
	f.tap(zh.NavNavigation())
	h.until("navigation panel", func() bool { return len(h.a.touchBar.path) > 0 })
	old := f.browseTap(zh.NavHistory())
	h.post(func() { h.a.libraryRev++ })
	f.send(f.browseTap(zh.NavSettings()))
	h.until("browse settings", func() bool { return h.tt.HasText(zh.TouchBarBrowseSetting()) && len(h.a.touchBar.path) == 0 })
	f.send(old)
	f.tap(zh.TouchBarBrowseSetting())
	h.until("settings panel", func() bool { return len(h.a.touchBar.path) > 0 })
	before := f.last()
	f.tap(zh.TouchBarShared())
	h.until("both work independently", func() bool { return f.last().Placement == touchbar.Shared && h.a.cfg.ReaderTouchBar == "" })
	if after := f.last(); after.BrowseGroup != before.BrowseGroup || after.BrowseID == before.BrowseID {
		t.Fatal("Changing selection should keep the panel open and invalidate the old action")
	}
	f.tap(zh.ReaderBack())
	h.until("collapse panel", func() bool { return len(h.a.touchBar.path) == 0 })
	if f.last().BrowseGroup == before.BrowseGroup {
		t.Fatal("Leaving the panel should reset pagination")
	}
	f.tap(zh.ReaderBack())
	h.until("return to the library", func() bool { return h.a.section == sectionLib && h.tt.HasText("虚构作品 2") })
	f.tap(zh.LibrarySearch())
	h.until("search input takes over the Touch Bar", func() bool { return f.last().Suspended })
	h.click("虚构作品 2")
	h.until("detail view regains the Touch Bar", func() bool { return h.a.shownDetail() != nil && !f.last().Suspended })
	h.post(act(func() { h.a.closeAsk = &closeAsk{open: true, pick: "tray"} }))
	h.until("dialog takes over the Touch Bar", func() bool { return f.last().Suspended && h.tt.HasText(zh.CloseWindowPrompt()) })
	h.tt.Key(0, ui.KeyEscape)
	h.until("Touch Bar restored after closing the dialog", func() bool { return !f.last().Suspended && h.a.closeAsk == nil })
	h.post(act(func() { h.a.setBrowseTouchBar("off") }))
	h.until("Browse closed", func() bool { return !f.on() })
}

func TestTouchBarChapterPreviewAndCommit(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain && f.last().BrowseID != "" && len(f.last().Controls) > 2 })
	var label string
	scrub := func(kind touchbar.Kind) func() touchbar.Intent {
		return func() touchbar.Intent {
			s := f.last()
			for i, c := range s.Controls {
				if c.Kind == "track" {
					pos := (c.Current + 1) % c.Total
					label = c.Labels[pos]
					return touchbar.Intent{Kind: kind, Text: s.BrowseID, Value: i, Position: pos}
				}
			}
			t.Fatal("Chapter scrubber was not shown")
			return touchbar.Intent{}
		}
	}
	f.deliver("chapter preview", scrub(touchbar.BrowsePreview), func() {
		if got := h.a.barPreview.Peek(); label == "" || got != label || h.a.barChapterID != 0 {
			t.Errorf("preview = %q with chapter %d chosen; want %q and none", got, h.a.barChapterID, label)
		}
	})
	f.deliver("chapter choice", scrub(touchbar.Browse), func() {})
	h.until("detail view remains open after locating the chapter", func() bool { return h.a.barPreview.Get() == "" && h.a.barChapterID != 0 && h.a.screen == screenMain })
}

func barControlIndex(t *testing.T, b *browseBar, label string) int {
	t.Helper()
	for i, c := range b.controls {
		if c.Label == label {
			return i
		}
	}
	t.Fatalf("Could not find %q; current controls: %+v", label, b.controls)
	return -1
}

// Touch Bar layout controls (mode, direction, fit) always target the current work when
// per-work preferences are available, even if the settings popover is open in global scope.
func TestTouchBarLayoutAlwaysTargetsCurrentWork(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	globalFit := h.a.cfg.ReaderFit
	h.post(act(func() {
		h.a.setMode("ltr")
		h.a.setFit("width")
		h.a.reader.pop = popSettings
		h.a.readerScope = scopeGlobal
	}))
	h.until("settings open in global scope", func() bool { return h.a.reader.pop == popSettings && h.a.readerScope == scopeGlobal })

	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetDirection, Text: "rtl"})
	h.until("Touch Bar direction flips work back to rtl", func() bool { return h.a.reader.mode == "rtl" && h.a.reader.dir == "rtl" })
	if h.a.cfg.Reading != "rtl" {
		t.Fatalf("Touch Bar SetDirection altered global Reading: %q", h.a.cfg.Reading)
	}

	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetDirection, Text: "ltr"})
	h.until("Touch Bar direction switches work to ltr", func() bool { return h.a.reader.mode == "ltr" && h.a.reader.dir == "ltr" })
	if h.a.cfg.Reading != "rtl" {
		t.Fatalf("Touch Bar SetDirection should keep global Reading rtl, got %q", h.a.cfg.Reading)
	}

	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetMode, Text: "strip"})
	h.until("Touch Bar mode switches work to strip", func() bool { return h.a.reader.mode == "strip" })
	if h.a.cfg.Reading != "rtl" {
		t.Fatalf("Touch Bar SetMode(strip) should keep global Reading rtl, got %q", h.a.cfg.Reading)
	}

	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetMode, Text: "paged"})
	h.until("Touch Bar mode restores work paged ltr", func() bool { return h.a.reader.mode == "ltr" })
	if h.a.cfg.Reading != "rtl" {
		t.Fatalf("Touch Bar SetMode(paged) should keep global Reading rtl, got %q", h.a.cfg.Reading)
	}

	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetFit, Text: "height"})
	h.until("Touch Bar fit updates work fit to height", func() bool { return h.a.reader.fit == "height" })
	if h.a.cfg.ReaderFit != globalFit {
		t.Fatalf("Touch Bar SetFit altered global ReaderFit: got %q, want %q", h.a.cfg.ReaderFit, globalFit)
	}
}
