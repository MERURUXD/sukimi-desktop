package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// revealDock hides everything, then wakes only the dock.
func revealDock(h *harness) {
	h.t.Helper()
	h.tt.MoveTo(ui.Point{X: 430, Y: 200})
	h.tt.Advance(barIdle + time.Second)
	h.tt.MoveTo(ui.Point{X: 430, Y: h.a.reader.viewH - 5})
	h.tt.Advance(300 * time.Millisecond)
	if !h.tt.HasText(zh.ReaderSettings()) || h.tt.HasText(zh.ReaderBack()) {
		h.t.Fatalf("Only the dock should be shown; visible text: %q", h.tt.Texts())
	}
}

// When the text would leave the progress too short, the chapter buttons keep their names but show only icons.
func TestReaderDockCollapsesChapterText(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	progressW := func() float32 {
		first, ok := h.tt.Find(zh.ReaderJumpToPage(1))
		last, ok2 := h.tt.Find(zh.ReaderJumpToPage(3))
		if !ok || !ok2 {
			t.Fatalf("No progress segments; visible text: %q", h.tt.Texts())
		}
		return first.X + first.W - last.X // Right to left.
	}
	for _, c := range []struct {
		w     float32
		tight bool
	}{{1200, false}, {760, true}, {1200, false}} {
		h.tt.Resize(c.w, 700)
		revealDock(h)
		if r.dockTight != c.tight {
			t.Fatalf("At %v wide: tight=%v, want %v", c.w, r.dockTight, c.tight)
		}
		b, ok := h.tt.Find(zh.ReaderNextChapter())
		if !ok || (b.W == barBtn) != c.tight {
			t.Fatalf("At %v wide the next-chapter button is %v (found=%v)", c.w, b, ok)
		}
		if w := progressW(); w < dockProgressMin-1 {
			t.Errorf("At %v wide the progress has only %v", c.w, w)
		}
		// The decision must hold still: collapsing widens the progress, which must not undo it.
		for range 10 {
			h.tt.Frame()
			if r.dockTight != c.tight {
				t.Fatalf("At %v wide the chapter buttons flicker", c.w)
			}
		}
	}
	h.click(zh.ReaderSettings())
	h.tt.Advance(time.Second)
	if !h.tt.HasText(zh.SettingsPickerAria(zh.ReaderPageDirection(), zh.ReaderDirectionRTL())) {
		t.Fatalf("The settings panel should offer the page direction in a wide window too; visible text: %q", h.tt.Texts())
	}
}

// Both popovers rise from the dock and stay inside the smallest window.
func TestReaderDockPopoversFitSmallestWindow(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 30, 3
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 30 话", zh.ReaderStatusUnread()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.tt.Resize(860, 480)
	for _, p := range []struct{ button, panel string }{
		{zh.ReaderChapters(), zh.ReaderChapterMenu()},
		{zh.ReaderSettings(), zh.ReaderSettings()},
	} {
		revealDock(h)
		h.click(p.button)
		h.tt.Advance(time.Second)
		var box ui.Rect
		for _, n := range h.tt.AccessAll() {
			if n.Name == p.panel && n.Bounds.H > 100 {
				box = n.Bounds
			}
		}
		if box.H == 0 {
			t.Fatalf("%s did not open; visible text: %q", p.panel, h.tt.Texts())
		}
		if box.Y < edge || box.Y+box.H > 480-dockFloor {
			t.Errorf("%s at %+v leaves the room between the window edge and the dock", p.panel, box)
		}
		// Closing with the pointer must not bring up the top edge.
		h.tt.ClickAt(ui.Point{X: 430, Y: 60})
		h.tt.Advance(time.Second)
		if h.a.reader.pop != popNone || h.a.reader.index != 0 {
			t.Fatalf("The outside click should only close %s: pop=%v index=%d", p.panel, h.a.reader.pop, h.a.reader.index)
		}
		h.tt.Advance(barIdle)
		if h.tt.HasText(zh.ReaderSettings()) {
			t.Errorf("The dock stayed after %s closed", p.panel)
		}
	}
}

// Keyboard focus must be able to cross from one edge to the other even when the pointer woke only one of them.
func TestReaderTabReachesBothEdgesFromDock(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	revealDock(h)
	h.tt.MoveTo(ui.Point{X: 430, Y: 200})
	h.tt.Key(0, ui.KeyTab)
	h.tt.Frame()
	if !h.tt.Focused(zh.ReaderBack()) || !h.tt.HasText(zh.ReaderSettings()) {
		t.Fatal("Tab with only the dock shown should start from Back and keep the dock")
	}
	h.tt.Advance(barIdle + time.Second)
	h.tt.Key(0, ui.KeyTab)
	if !h.tt.Focused(zh.ReaderChapters()) {
		t.Fatal("Tab did not cross from the top to the dock")
	}

	h.tt.ClickAt(ui.Point{X: 430, Y: 300})
	revealDock(h)
	h.tt.MoveTo(ui.Point{X: 430, Y: 200})
	h.tt.Key(ui.Shift, ui.KeyTab)
	h.tt.Frame()
	if !h.tt.Focused(zh.ReaderSettings()) || !h.tt.HasText(zh.ReaderBack()) {
		t.Fatal("Shift+Tab with only the dock shown should start from the dock's end and show the top")
	}
}

// A menu keeps the edge it opened from past the idle time without revealing the other one.
func TestReaderMenuKeepsItsEdge(t *testing.T) {
	heavyTest(t)
	u := routeHarness(t, unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: numbered("第%d话", 1, 10)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%d話", 1, 30)})
	u.tt.Resize(860, 480)
	u.readAt(0, "第10话")
	u.readThrough()
	u.until("switched source", func() bool { return u.reading(1, "第11話", 1) })
	revealDock(u.harness)
	u.click(zh.ReaderRouteMenu())
	u.tt.Advance(500 * time.Millisecond)
	u.tt.MoveTo(ui.Point{X: 430, Y: 200})
	u.tt.Advance(barIdle + time.Second)
	if !u.tt.HasText(zh.ReaderRoutePick()) || !u.tt.HasText(zh.ReaderSettings()) {
		t.Fatalf("The dock hid under its open menu; visible text: %q", u.tt.Texts())
	}
	if u.tt.HasText(zh.ReaderBack()) {
		t.Error("The menu revealed the top edge")
	}
	u.tt.ClickAt(ui.Point{X: 430, Y: 200}) // Escape would hand keyboard focus back to the button, which rightly holds the dock.
	u.tt.Advance(time.Second)
	if !u.tt.HasText(zh.ReaderSettings()) {
		t.Error("The dock hid as soon as the menu closed")
	}
	u.tt.Advance(barIdle)
	if u.tt.HasText(zh.ReaderSettings()) {
		t.Error("The dock did not hide after the menu closed")
	}
}
