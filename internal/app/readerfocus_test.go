package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Keep the reader toolbars mounted while any control in the top bar, bottom bar, or window controls holds keyboard focus,
// and resume the normal idle timeout after focus leaves.
func TestReaderBarsStayWhileFocusedAndResumeIdle(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("bottom bar", func() bool { return h.tt.HasText(zh.ReaderNextChapter()) })
	targets := []string{zh.ReaderSettings(), zh.ReaderNextChapter(), zh.ReaderJumpToPage(2)}
	if !macUI {
		targets = append(targets, zh.ChromeMinimize())
	}
	for _, label := range targets {
		if err := h.tt.Focus(label); err != nil {
			t.Fatalf("focus %s: %v", label, err)
		}
		// Keep the pointer in the neutral page area so only keyboard focus holds the bars open.
		h.tt.MoveTo(ui.Point{X: 500, Y: 400})
		h.tt.Advance(barIdle + time.Second)
		if !h.tt.HasText(zh.ReaderBack()) || !h.tt.HasText(zh.ReaderNextChapter()) {
			t.Fatalf("Bars hid while %s held keyboard focus", label)
		}
		if !h.tt.Focused(label) {
			t.Fatalf("Keyboard focus left %s while holding bars open", label)
		}
		// Clicking the neutral canvas clears keyboard focus and restarts the idle timer without hiding immediately.
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.Frame()
		if h.tt.Focused(label) {
			t.Fatalf("Focus did not leave %s after clicking the page canvas", label)
		}
		h.tt.Advance(barIdle / 2)
		if !h.tt.HasText(zh.ReaderBack()) {
			t.Fatalf("Bars hid immediately after focus left %s", label)
		}
		h.tt.Advance(barIdle)
		if h.tt.HasText(zh.ReaderBack()) {
			t.Fatalf("Bars did not auto-hide after focus left %s", label)
		}
		// Re-reveal via Tab for the next target.
		h.tt.Key(0, ui.KeyTab)
		if !h.tt.HasText(zh.ReaderBack()) {
			t.Fatalf("Tab did not reveal bars before testing next target after %s", label)
		}
	}
}

// Keyboard focus on the long-chapter page slider also keeps the bottom bar mounted past barIdle, then resumes idle on blur.
func TestReaderSliderFocusHoldsBarsAndResumesIdle(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, segMax+10
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("page jump slider", func() bool { return h.tt.HasText(zh.ReaderJumpPage()) })
	if err := h.tt.Focus(zh.ReaderJumpPage()); err != nil {
		t.Fatalf("focus slider: %v", err)
	}
	h.tt.MoveTo(ui.Point{X: 500, Y: 400})
	h.tt.Advance(barIdle + time.Second)
	if !h.tt.HasText(zh.ReaderJumpPage()) || !h.tt.Focused(zh.ReaderJumpPage()) {
		t.Fatal("Bottom bar hid or lost focus while the page slider held keyboard focus")
	}
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	h.tt.Frame()
	h.tt.Advance(barIdle / 2)
	if !h.tt.HasText(zh.ReaderJumpPage()) {
		t.Fatal("Bottom bar hid immediately after focus left the slider")
	}
	h.tt.Advance(barIdle)
	if h.tt.HasText(zh.ReaderJumpPage()) {
		t.Fatal("Bottom bar did not auto-hide after focus left the slider")
	}
}

// Tab and Shift+Tab reveal hidden toolbars and move keyboard focus into them, then let normal Tab traversal continue.
func TestReaderHiddenBarsRevealAndReachByTab(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	// Move the pointer off the row position where clicking opened the reader, which can overlap the bottom bar.
	h.tt.MoveTo(ui.Point{X: 500, Y: 400})
	h.tt.Advance(barIdle + time.Second)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Fatal("Bars did not auto-hide before Tab reveal test")
	}

	// Forward Tab reveals the bars and focuses the first top-bar control.
	h.tt.Key(0, ui.KeyTab)
	if !h.tt.HasText(zh.ReaderBack()) || !h.tt.HasText(zh.ReaderNextChapter()) {
		t.Fatal("Tab did not reveal hidden reader toolbars")
	}
	if !h.tt.Focused(zh.ReaderBack()) {
		t.Fatal("Tab did not focus the first top-bar control after revealing bars")
	}
	h.tt.Advance(barIdle + time.Second)
	if !h.tt.HasText(zh.ReaderBack()) || !h.tt.Focused(zh.ReaderBack()) {
		t.Fatal("Revealed toolbar hid or dropped focus while Back held focus")
	}
	// Once visible, subsequent Tab presses advance focus normally instead of being intercepted.
	h.tt.Key(0, ui.KeyTab)
	if h.tt.Focused(zh.ReaderBack()) || !h.tt.Focused(zh.ReaderChapters()) {
		t.Fatal("Second Tab did not advance from Back to Chapters")
	}
	// Activate the focused toolbar button with Enter to confirm full keyboard operability.
	h.tt.Key(0, ui.KeyEnter)
	h.until("chapter picker opened by keyboard", func() bool { return h.a.reader.pop == popChapters })
	h.tt.Key(0, ui.KeyEscape)
	h.until("chapter picker closed", func() bool { return h.a.reader.pop == popNone })

	// Clear focus and let the bars hide again, then test Shift+Tab entering the dock from its end.
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	h.tt.Advance(barIdle + time.Second)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Fatal("Bars did not auto-hide before Shift+Tab reveal test")
	}
	h.tt.Key(ui.Shift, ui.KeyTab)
	if !h.tt.HasText(zh.ReaderBack()) || !h.tt.Focused(zh.ReaderSettings()) {
		t.Fatal("Shift+Tab did not reveal bars and focus the last dock control")
	}
	// Past the page bookmark button.
	h.tt.Key(ui.Shift, ui.KeyTab)
	h.tt.Key(ui.Shift, ui.KeyTab)
	if !h.tt.Focused(zh.ReaderNextChapter()) {
		t.Fatal("Shift+Tab did not move backward from Settings to Next Chapter")
	}

	// On the final chapter in LTR mode, Next Chapter is disabled and Tab skips it.
	h.click(zh.ReaderNextChapter())
	h.until("chapter 2", func() bool { return h.at("第 2 话", "1 / 3") })
	h.click(zh.ReaderNextChapter())
	h.until("chapter 3", func() bool { return h.at("第 3 话", "1 / 3") })
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	h.tt.Advance(barIdle + time.Second)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Fatal("Bars did not auto-hide on the final chapter")
	}
	for range 3 {
		h.tt.Key(ui.Shift, ui.KeyTab)
	}
	if !h.tt.Focused(zh.ReaderJumpToPage(1)) {
		t.Fatal("Shift+Tab did not skip the disabled Next Chapter button and enter the page progress focus group")
	}
}

// Tab reveal must not consume Tab from text fields, open menus, or dialogs, nor alter page turns or add a bare T shortcut.
func TestReaderTabDoesNotStealFromFieldsMenusDialogsOrPageTurns(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 20, 3
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 20 话", zh.ReaderStatusUnread()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText(zh.ReaderChapters()) })

	// 1. Text field inside the chapter picker keeps normal Tab navigation.
	h.click(zh.ReaderChapters())
	h.tt.Advance(time.Second)
	if !h.tt.Focused(zh.CommonSearch()) {
		t.Fatal("Chapter search field did not gain focus")
	}
	h.tt.Key(0, ui.KeyTab)
	if h.tt.Focused(zh.CommonSearch()) {
		t.Fatal("Tab was consumed instead of moving focus out of the chapter search field")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("chapter picker closed", func() bool { return h.a.reader.pop == popNone })

	// Hide bars for the remaining checks.
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	h.tt.Advance(barIdle + time.Second)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Fatal("Bars did not auto-hide")
	}

	// 2. Open page context menu while bars are hidden: Tab must not reveal the bars.
	h.tt.Key(ui.Shift, ui.KeyF10)
	h.until("page context menu", func() bool { return h.a.pageMenuOpen() })
	h.tt.Key(0, ui.KeyTab)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Fatal("Tab revealed hidden toolbars while the page context menu was open")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("page context menu closed", func() bool { return !h.a.pageMenuOpen() })

	// 3. Open close-window dialog while bars are hidden: Tab must stay in the dialog and not reveal the bars.
	act(func() { h.a.closeAsk = &closeAsk{pick: "tray", open: true} })()
	h.until("close prompt dialog", func() bool { return h.tt.HasText(zh.CommonCancel()) })
	h.tt.Key(0, ui.KeyTab)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Fatal("Tab revealed hidden toolbars while a dialog was open")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("close prompt closed", func() bool { return h.a.closeAsk == nil })

	// 4. Bare T does not reveal bars, and existing page-turn keys remain unchanged while bars are hidden.
	h.tt.Key(0, ui.KeyT)
	h.tt.Frame()
	if h.tt.HasText(zh.ReaderBack()) {
		t.Fatal("Bare T shortcut unexpectedly revealed the reader toolbars")
	}
	h.tt.Key(0, ui.KeyRight)
	h.until("page 2 with Right", func() bool { return h.a.reader.index == 1 })
	h.tt.Key(0, ui.KeyLeft)
	h.until("page 1 with Left", func() bool { return h.a.reader.index == 0 })
	h.tt.Key(0, ui.KeySpace)
	h.until("page 2 with Space", func() bool { return h.a.reader.index == 1 })
	h.tt.Key(ui.Shift, ui.KeySpace)
	h.until("page 1 with Shift+Space", func() bool { return h.a.reader.index == 0 })
	if h.tt.HasText(zh.ReaderBack()) {
		t.Fatal("Page-turn keys unexpectedly revealed the hidden toolbars")
	}
}

// Mouse-only toolbar clicks must not leave sticky focus that prevents pointer idle auto-hide.
func TestReaderMouseOnlyToolbarClickStillAutoHides(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("bottom bar", func() bool { return h.tt.HasText(zh.ReaderJumpToPage(2)) })
	h.click(zh.ReaderJumpToPage(2))
	h.until("jumped to page 2", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.MoveTo(ui.Point{X: 500, Y: 400})
	h.tt.Advance(barIdle / 2)
	if !h.tt.HasText(zh.ReaderBack()) {
		t.Fatal("Bars hid immediately after mouse click on bottom bar")
	}
	h.tt.Advance(barIdle)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Fatal("Mouse-only click on a toolbar control prevented pointer idle auto-hide")
	}
}
