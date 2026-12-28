package app

import (
	"strings"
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

func findDockAccessNode(nodes []ui.AccessInfo, match func(ui.AccessInfo) bool) (ui.AccessInfo, bool) {
	for _, n := range nodes {
		if match(n) {
			return n, true
		}
	}
	return ui.AccessInfo{}, false
}

// Chapter and settings dock triggers expose dialog popup semantics, dynamic expanded state, and chapter context.
func TestReaderDockPopoverSemantics(t *testing.T) {
	heavyTest(t)
	for _, pages := range []int{30, 60} {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 5, pages
		h.a.cfg.Reading = "ltr"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 3 话", zh.ReaderStatusUnread()))
		h.until("reader", func() bool { return h.a.screen == screenReader && len(h.a.reader.pages) > 0 })
		h.tt.Resize(1200, 700)
		revealDock(h)

		checkButton := func(name string, wantExpanded bool, checkChapterCtx bool) {
			t.Helper()
			n, ok := findDockAccessNode(h.tt.AccessAll(), func(a ui.AccessInfo) bool {
				return a.Role == ui.RoleButton && a.Name == name
			})
			if !ok {
				t.Fatalf("pages=%d: button %q not found in accessibility tree", pages, name)
			}
			if n.HasPopup != ui.PopupDialog {
				t.Errorf("pages=%d: %q HasPopup=%v, want %v", pages, name, n.HasPopup, ui.PopupDialog)
			}
			if n.Expanded != wantExpanded {
				t.Errorf("pages=%d: %q Expanded=%v, want %v", pages, name, n.Expanded, wantExpanded)
			}
			if checkChapterCtx {
				if !strings.Contains(n.Value, "第 3 话") {
					t.Errorf("pages=%d: %q Value=%q should contain current chapter name", pages, name, n.Value)
				}
				if !strings.Contains(n.Description, "虚构作品 2") || !strings.Contains(n.Description, "第 3 话") {
					t.Errorf("pages=%d: %q Description=%q should contain work and chapter name", pages, name, n.Description)
				}
			}
		}

		checkButton(zh.ReaderChapters(), false, true)
		checkButton(zh.ReaderSettings(), false, false)

		h.click(zh.ReaderChapters())
		h.tt.Advance(time.Second)
		checkButton(zh.ReaderChapters(), true, true)
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Advance(time.Second)
		checkButton(zh.ReaderChapters(), false, true)

		revealDock(h)
		h.click(zh.ReaderSettings())
		h.tt.Advance(time.Second)
		checkButton(zh.ReaderSettings(), true, false)
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Advance(time.Second)
		checkButton(zh.ReaderSettings(), false, false)
	}
}

// Page progress segments collapse into one Tab stop, move focus with arrows/Home/End without turning pages,
// expose dynamic current-page semantics, and preserve global arrow shortcuts outside the group as well as the >60 slider.
func TestReaderDockProgressFocusGroupAndCurrentPage(t *testing.T) {
	heavyTest(t)
	for _, mode := range []string{"ltr", "rtl"} {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 30
		h.a.cfg.Reading = mode
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader && len(h.a.reader.pages) > 0 })
		h.tt.Resize(1200, 700)
		revealDock(h)

		// Tab from Back to Settings across a 30-page chapter must take a fixed small number of presses (one stop for pageProgress).
		h.tt.MoveTo(ui.Point{X: 430, Y: 200})
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		if !h.tt.Focused(zh.ReaderBack()) {
			t.Fatalf("mode=%s: first Tab should focus Back", mode)
		}
		tabs := 0
		for range 12 {
			h.tt.Key(0, ui.KeyTab)
			h.tt.Frame()
			tabs++
			if h.tt.Focused(zh.ReaderSettings()) {
				break
			}
		}
		if !h.tt.Focused(zh.ReaderSettings()) {
			t.Fatalf("mode=%s: Tab did not reach Settings within 12 presses (pageProgress should be 1 Tab stop)", mode)
		}
		if tabs > 10 {
			t.Errorf("mode=%s: reaching Settings from Back took %d Tabs, want <= 10", mode, tabs)
		}

		// Tab into pageProgress segment 1.
		for range 12 {
			h.tt.Key(ui.Shift, ui.KeyTab)
			h.tt.Frame()
			if h.tt.Focused(zh.ReaderJumpToPage(1)) {
				break
			}
		}
		if !h.tt.Focused(zh.ReaderJumpToPage(1)) {
			t.Fatalf("mode=%s: Shift+Tab did not land on page 1 segment", mode)
		}

		// Verify initial current-page semantics on segment 1 vs segment 2.
		segNode := func(page int) ui.AccessInfo {
			t.Helper()
			n, ok := findDockAccessNode(h.tt.AccessAll(), func(a ui.AccessInfo) bool {
				return a.Role == ui.RoleButton && a.Name == zh.ReaderJumpToPage(page)
			})
			if !ok {
				t.Fatalf("mode=%s: segment %d not found", mode, page)
			}
			return n
		}
		if s1 := segNode(1); s1.Current != ui.CurrentPage || !s1.Checked {
			t.Errorf("mode=%s: page 1 segment Current=%v Checked=%v, want CurrentPage/true", mode, s1.Current, s1.Checked)
		}
		if s2 := segNode(2); s2.Current != ui.CurrentNone || s2.Checked {
			t.Errorf("mode=%s: page 2 segment Current=%v Checked=%v, want CurrentNone/false", mode, s2.Current, s2.Checked)
		}

		// Arrow key in reading direction moves segment focus without turning the page.
		nextKey := ui.KeyRight
		if mode == "rtl" {
			nextKey = ui.KeyLeft
		}
		startIndex := h.a.reader.index
		h.tt.Key(0, nextKey)
		h.tt.Frame()
		if !h.tt.Focused(zh.ReaderJumpToPage(2)) {
			t.Fatalf("mode=%s: arrow key did not move focus to segment 2", mode)
		}
		if h.a.reader.index != startIndex {
			t.Fatalf("mode=%s: arrow key inside pageProgress turned page (%d -> %d)", mode, startIndex, h.a.reader.index)
		}

		// Home/End jump focus to first and last segments without turning the page.
		h.tt.Key(0, ui.KeyEnd)
		h.tt.Frame()
		if !h.tt.Focused(zh.ReaderJumpToPage(30)) || h.a.reader.index != startIndex {
			t.Fatalf("mode=%s: End key did not focus segment 30 without turning page", mode)
		}
		h.tt.Key(0, ui.KeyHome)
		h.tt.Frame()
		if !h.tt.Focused(zh.ReaderJumpToPage(1)) || h.a.reader.index != startIndex {
			t.Fatalf("mode=%s: Home key did not focus segment 1 without turning page", mode)
		}

		// Move to segment 2 and press Enter to jump to page 2; verify current-page semantics follow.
		h.tt.Key(0, nextKey)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyEnter)
		h.tt.Frame()
		if h.a.reader.index != startIndex+1 {
			t.Fatalf("mode=%s: Enter on segment 2 did not jump to page 2 (index=%d, want %d)", mode, h.a.reader.index, startIndex+1)
		}
		if s1 := segNode(1); s1.Current != ui.CurrentNone || s1.Checked {
			t.Errorf("mode=%s: old page 1 segment Current=%v Checked=%v, want CurrentNone/false", mode, s1.Current, s1.Checked)
		}
		if s2 := segNode(2); s2.Current != ui.CurrentPage || !s2.Checked {
			t.Errorf("mode=%s: new page 2 segment Current=%v Checked=%v, want CurrentPage/true", mode, s2.Current, s2.Checked)
		}

		// Double-page spread marks every active page in the spread as current.
		act(func() { h.a.setDouble(true) })()
		h.tt.Frame()
		if sp := h.a.reader.spread(); len(sp) > 1 {
			for _, idx := range sp {
				pnum := h.a.reader.pages[idx].num + 1
				if sn := segNode(pnum); sn.Current != ui.CurrentPage || !sn.Checked {
					t.Errorf("mode=%s: double-page spread page %d Current=%v Checked=%v, want CurrentPage/true", mode, pnum, sn.Current, sn.Checked)
				}
			}
		}
		act(func() { h.a.setDouble(false) })()
		h.tt.Frame()

		// Clicking the canvas moves focus out of pageProgress, restoring global arrow page turning.
		h.tt.ClickAt(ui.Point{X: 430, Y: 200})
		h.tt.Frame()
		beforeTurn := h.a.reader.index
		h.tt.Key(0, nextKey)
		h.tt.Frame()
		if h.a.reader.index != beforeTurn+1 {
			t.Errorf("mode=%s: global arrow key after leaving pageProgress did not turn page (%d -> %d)", mode, beforeTurn, h.a.reader.index)
		}
	}

	// Chapters with > segMax pages keep the slider control.
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 2, segMax+5
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && len(h.a.reader.pages) > 0 })
	h.tt.Resize(1200, 700)
	revealDock(h)
	if _, ok := findDockAccessNode(h.tt.AccessAll(), func(a ui.AccessInfo) bool {
		return a.Role == ui.RoleSlider && a.Name == zh.ReaderJumpPage()
	}); !ok {
		t.Fatalf("chapter with %d pages should keep the slider control", segMax+5)
	}
}

// The dock counter exposes page position, chapter remaining time, catch-up time, and pace basis to keyboard and screen readers.
func TestReaderDockCounterAccessibleSummary(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 5, 30
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 3 话", zh.ReaderStatusUnread()))
	h.until("reader", func() bool { return h.a.screen == screenReader && len(h.a.reader.pages) > 0 })
	h.tt.Resize(1200, 700)
	revealDock(h)

	counterNode := func() ui.AccessInfo {
		t.Helper()
		n, ok := findDockAccessNode(h.tt.AccessAll(), func(a ui.AccessInfo) bool {
			return a.Role == ui.RoleStatus && strings.Contains(a.Name, "1 / 30")
		})
		if !ok {
			t.Fatalf("dockCounter status node not found in accessibility tree")
		}
		return n
	}

	// Without sufficient pace data, only the page position is announced and Description stays empty.
	before := counterNode()
	if !before.Focusable {
		t.Errorf("dockCounter should be focusable")
	}
	if before.Name != "1 / 30" {
		t.Errorf("without pace samples, dockCounter Name=%q, want %q", before.Name, "1 / 30")
	}
	if before.Description != "" {
		t.Errorf("without pace samples, dockCounter Description=%q, want empty", before.Description)
	}

	// Inject paged reading speed samples so chapter remaining, catch-up time, and pace basis are available.
	seedReadPaceForDetail(h.a, h.a.reader.d.m.id)
	bumpEpoch()
	h.tt.Frame()
	revealDock(h)

	pace, ch, up, ok := h.a.readerRemaining()
	if !ok || up <= 0 {
		t.Fatalf("expected valid remaining and catch-up estimate after seeding pace (ok=%v ch=%v up=%v)", ok, ch, up)
	}
	wantRemain := remainText(zh, ch)
	wantTip := readerRemainTip(zh, pace, readerMode(h.a.reader), ch, up)

	after := counterNode()
	if !after.Focusable {
		t.Errorf("dockCounter should remain focusable with pace data")
	}
	if !strings.Contains(after.Name, "1 / 30") || !strings.Contains(after.Name, wantRemain) {
		t.Errorf("dockCounter Name=%q should contain page count and %q", after.Name, wantRemain)
	}
	if after.Description != wantTip {
		t.Errorf("dockCounter Description=%q, want %q", after.Description, wantTip)
	}
}
