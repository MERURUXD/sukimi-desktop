package app

import (
	"bytes"
	"image/png"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func pagedReader(t *testing.T, double bool) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 5
	h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = "ltr", double, "off"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	counter := "1 / 5"
	if double {
		counter = "1-2 / 5"
	}
	h.until(counter, func() bool { return h.a.screen == screenReader && h.tt.HasText(counter) })
	return h
}

func doubleReader(t *testing.T) *harness { return pagedReader(t, true) }

// pageCenter is the center of the image for zero-based page num.
func (h *harness) pageCenter(num int) ui.Point {
	h.t.Helper()
	r := h.a.reader
	var p ui.Point
	h.until("page rendered", func() bool {
		b, ok := r.pageBounds(pageKey{r.path[0].id, num})
		if !ok || r.pages[num].image == nil {
			return false
		}
		p = ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
		return true
	})
	return p
}

// Right-click page 2 of a spread: anchor the menu to it, dim its partner, do not turn the page, and bookmark page 2.
func TestReaderPageMenuTargetsClickedPage(t *testing.T) {
	h := doubleReader(t)
	r := h.a.reader
	h.tt.RightClickAt(h.pageCenter(1))
	h.tt.Frame()
	second, first := pageKey{r.path[0].id, 1}, pageKey{r.path[0].id, 0}
	if k, ok := h.a.menu.key.(pageMenuKey); h.a.menu == nil || !ok || k.page != second {
		t.Fatalf("Menu should target page 2: %+v", h.a.menu)
	}
	if !h.a.pageDimmed(first) || h.a.pageDimmed(second) {
		t.Fatal("Unclicked page 1 should be dimmed")
	}
	if !h.tt.HasText("1-2 / 5") || r.index != 0 {
		t.Fatal("Right-click should not turn the page")
	}
	h.click(zh.DetailAddPageBookmark())
	id := apitest.ChapterID(2, 1)
	h.until("page 2 bookmark saved", func() bool {
		return h.fake.ChapterState(id).PageBookmarks[apitest.PageBookmarkKey(apitest.UserID)] == "1"
	})
	if h.a.menu != nil {
		t.Fatal("Selecting an item should close the menu")
	}
}

// Right-clicking blank space outside a single page does not open a menu.
func TestReaderPageMenuIgnoresMargin(t *testing.T) {
	h := pagedReader(t, false)
	h.pageCenter(0)
	b, _ := h.a.reader.pageBounds(pageKey{h.a.reader.path[0].id, 0})
	if b.X < 4 {
		t.Fatalf("No left margin outside the page to test: %+v", b)
	}
	h.tt.RightClickAt(ui.Point{X: b.X / 2, Y: b.Y + b.H/2})
	h.tt.Frame()
	if h.a.menu != nil {
		t.Fatalf("Right-click outside the page should not open a menu: %+v", h.a.menu.key)
	}
}

// Keyboard invocation targets the spread: one group per page, page numbers at right, and neither page dimmed.
func TestReaderPageMenuByKeyboardListsBothPages(t *testing.T) {
	h := doubleReader(t)
	h.pageCenter(0)
	h.tt.Key(ui.Shift, ui.KeyF10)
	h.tt.Frame()
	if h.a.menu == nil {
		t.Fatal("Shift+F10 should open the per-page menu")
	}
	var hints []string
	for _, it := range h.a.menu.items {
		if it.label == zh.DetailAddPageBookmark() {
			hints = append(hints, it.hint)
		}
	}
	if len(hints) != 2 || hints[0] != zh.ReaderPage(1) || hints[1] != zh.ReaderPage(2) {
		t.Fatalf("Bookmark items for both pages should show their page numbers: %q", hints)
	}
	if h.a.pageDimmed(pageKey{h.a.reader.path[0].id, 0}) {
		t.Fatal("Targeting the entire spread should not dim either page")
	}
}

// Copy Page encodes the original image to PNG for the clipboard.
func TestReaderPageMenuCopiesPage(t *testing.T) {
	h := doubleReader(t)
	at := h.pageCenter(0)
	h.tt.RightClickAt(at)
	h.tt.Frame()
	h.click(zh.ReaderCopyPage())
	h.until("copied status", func() bool { return h.tt.HasText(zh.ReaderPageCopied()) })
	data, err := h.tt.ClipboardData().Read(transfer.PNG)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("Clipboard content is not PNG: %v", err)
	}
}

// If the toolbar is hidden when copying from a page menu, reveal it to show the result.
func TestReaderPageMenuResultWakesBar(t *testing.T) {
	h := doubleReader(t)
	at := h.pageCenter(0)
	r := h.a.reader
	h.tt.Advance(time.Minute)
	h.tt.Frame()
	hidden := r.barSince
	h.tt.RightClickAt(at)
	h.tt.Frame()
	h.click(zh.ReaderCopyPage())
	h.until("copied status", func() bool { return r.notice.text(zh) == zh.ReaderPageCopied() })
	if !r.barSince.After(hidden) {
		t.Fatal("Showing the result should reveal the top bar")
	}
}

// If one page has two renderings (the halves of a split wide page), unmounting one must leave the other registered.
func TestReaderTrackPageKeepsOtherScreens(t *testing.T) {
	r := &reader{}
	k := pageKey{1, 0}
	extra := ui.NewSignal(true)
	var kept ui.Element
	tt := ui.NewTester(func() {
		kept = ui.Box().Style(style.Width(100), style.Height(100))
		r.trackPage(k, kept)
		ui.Show(extra.Get, func() { r.trackPage(k, ui.Box().Style(style.Width(100), style.Height(100))) })
	}, 400, 300)
	tt.Frame()
	if len(r.pageEls[k]) != 2 {
		t.Fatalf("Expected two surfaces, got %d", len(r.pageEls[k]))
	}
	extra.Set(false)
	tt.Frame()
	if els := r.pageEls[k]; len(els) != 1 || els[0] != kept {
		t.Fatalf("Remaining surface should still be tracked after removing the other: %v", els)
	}
	if _, ok := r.pageBounds(k); !ok {
		t.Fatal("Remaining surface position should still be measurable")
	}
}

// Open the context menu while a single-click turn awaits double-click disambiguation. Cancel the pending turn so the menu's page cannot move underneath it.
func TestReaderPageMenuCancelsPendingTap(t *testing.T) {
	h := pagedReader(t, false)
	r := h.a.reader
	at := h.pageCenter(0)
	fire := holdClicks(h)
	h.tt.ClickAt(ui.Point{X: r.viewW - 20, Y: r.viewH / 2})
	h.tt.RightClickAt(at)
	h.tt.Frame()
	fire()
	if h.a.menu == nil || r.index != 0 || !h.tt.HasText("1 / 5") {
		t.Fatalf("The page should not turn after opening the menu: menu %v, page %d", h.a.menu != nil, r.index)
	}
}

// In a narrow strip, right-click on either margin does nothing; right-click on the image still opens its menu.
func TestReaderPageMenuStripMargin(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 5
	h.a.cfg.Reading = "strip"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	act(func() { r.stripWidth = 50 })()
	h.settle()
	at := h.pageCenter(0)
	b, _ := r.pageBounds(pageKey{r.path[0].id, 0})
	if b.X < 8 {
		t.Fatalf("Expected margins on both sides of the page: %+v", b)
	}
	h.tt.RightClickAt(ui.Point{X: b.X / 2, Y: at.Y})
	h.tt.Frame()
	if h.a.menu != nil {
		t.Fatal("Right-click on the margin should not open a menu")
	}
	h.tt.RightClickAt(at)
	h.tt.Frame()
	if h.a.menu == nil {
		t.Fatal("Right-click on the image should open the menu")
	}
}

// If the spread changes while the menu is open, e.g. after a swipe or timer, close it rather than leave it over the old page.
func TestReaderPageMenuClosesWhenScreenChanges(t *testing.T) {
	h := pagedReader(t, false)
	h.tt.RightClickAt(h.pageCenter(0))
	h.tt.Frame()
	if h.a.menu == nil {
		t.Fatal("Per-page menu should open")
	}
	act(func() { h.a.turn(1) })()
	h.tt.Frame()
	if h.a.menu != nil || h.a.reader.index != 1 {
		t.Fatalf("Menu should close when the displayed page changes: menu %v, page %d", h.a.menu != nil, h.a.reader.index)
	}
}
