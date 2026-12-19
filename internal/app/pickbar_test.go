package app

import (
	"image"
	"math"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func assertBoundsInside(t *testing.T, name string, inner, outer ui.Rect) {
	t.Helper()
	if inner.W <= 0 || inner.H <= 0 {
		t.Fatalf("%s has empty bounds: %+v", name, inner)
	}
	if inner.X < outer.X-0.5 || inner.X+inner.W > outer.X+outer.W+0.5 {
		t.Fatalf("%s (%+v) clipped outside pickbar (%+v)", name, inner, outer)
	}
	if inner.Y < outer.Y-0.5 || inner.Y+inner.H > outer.Y+outer.H+0.5 {
		t.Fatalf("%s (%+v) vertically outside pickbar (%+v)", name, inner, outer)
	}
}

func assertRectClose(t *testing.T, name string, got, want ui.Rect) {
	t.Helper()
	if math.Abs(float64(got.X-want.X)) > 0.5 || math.Abs(float64(got.Y-want.Y)) > 0.5 ||
		math.Abs(float64(got.W-want.W)) > 0.5 || math.Abs(float64(got.H-want.H)) > 0.5 {
		t.Fatalf("%s shifted: got %+v, want %+v", name, got, want)
	}
}

func samplePillEdgeDelta(before, after image.Image, bounds ui.Rect, winW, winH float32) float64 {
	sx := float32(before.Bounds().Dx()) / winW
	sy := float32(before.Bounds().Dy()) / winH
	// Sample interior padding near the left edge of the compact pill (away from the centered icon).
	px := int((bounds.X + 4) * sx)
	py := int((bounds.Y + bounds.H/2) * sy)
	r1, g1, b1, _ := before.At(px, py).RGBA()
	r2, g2, b2, _ := after.At(px, py).RGBA()
	dr := math.Abs(float64(int(r2>>8) - int(r1>>8)))
	dg := math.Abs(float64(int(g2>>8) - int(g1>>8)))
	db := math.Abs(float64(int(b2>>8) - int(b1>>8)))
	return dr + dg + db
}

func TestPickBarNeedsCompactThresholdAndMeasurements(t *testing.T) {
	var compactBelowWidest, fullAtWidest, compactWhenLabelsOverflow bool
	tt := newTester(func() {
		en := locales.In("en")
		zhMsg := locales.In("zh-Hans")
		// Below widest-60 (848 < 1240-60), stay compact to preserve regular-width icon layout.
		compactBelowWidest = pickBarNeedsCompact(848, 1240, en.LibrarySelectedCount(1, en.LibraryUnitTitle()), en.LibrarySelectAll(), []string{en.LibraryRemoveFromLater()})
		// At widest (760 >= 760-60) with 4 concise Chinese actions, full labels fit.
		fullAtWidest = !pickBarNeedsCompact(760, 760, zhMsg.DetailPickSelected(2), zhMsg.DetailSelectAll(), []string{
			zhMsg.DetailMarkRead(), zhMsg.DetailMarkUnread(), zhMsg.DetailDownload(), zhMsg.DetailAddBookmarks(),
		})
		// At widest (1240) with 8 long English labels that exceed bar width, fall back to compact.
		compactWhenLabelsOverflow = pickBarNeedsCompact(1240, 1240, en.LibrarySelectedCount(1, en.LibraryUnitTitle()), en.LibrarySelectAll(), []string{
			"Add selected titles to favorites", "Move selected titles to archive shelf", "Mark selected titles as 18+ content",
			"Mark all chapters as read", "Mark all chapters as unread", "Edit categories for selected titles",
			"Download all unread chapters", "Remove all selected titles from library",
		})
	})
	tt.Frame()
	if !compactBelowWidest {
		t.Fatal("pickBarNeedsCompact should stay compact below widest-60")
	}
	if !fullAtWidest {
		t.Fatal("pickBarNeedsCompact should show full labels at widest when labels fit")
	}
	if !compactWhenLabelsOverflow {
		t.Fatal("pickBarNeedsCompact should enable compact mode when labels exceed widest")
	}
}

func TestShelfPickBarNarrowExitAndArmedRemove(t *testing.T) {
	h := shelfHarness(t)
	h.until("marks", func() bool { return h.a.marksReady(marks.Favorite) && h.a.marksReady(marks.NSFW) })
	h.tt.Resize(860, 700)

	cases := []struct {
		locale string
		name   string
		dark   bool
	}{
		{"en", "light", false},
		{"en", "dark", true},
		{"zh-Hans", "light", false},
		{"zh-Hans", "dark", true},
	}
	for _, tc := range cases {
		t.Run(tc.locale+"/"+tc.name, func(t *testing.T) {
			h.tt.SetLocale(tc.locale)
			h.tt.SetDark(tc.dark)
			act(func() {
				h.a.removeConfirm = nil
				if h.a.picking {
					h.a.togglePicking()
				}
			})()
			h.tt.Frame()

			m := locales.In(tc.locale)
			h.click(m.LibraryMultiSelect())
			h.click("虚构作品 1")
			h.tt.Frame()

			bar, ok := h.tt.AccessNamed(m.LibrarySelectionActions())
			if !ok {
				t.Fatalf("pickbar not found for %s/%s", tc.locale, tc.name)
			}
			exitBefore, ok := h.tt.AccessNamed(m.LibraryExitSelection())
			if !ok {
				t.Fatalf("exit button not found for %s/%s", tc.locale, tc.name)
			}
			assertBoundsInside(t, "exit (normal)", exitBefore.Bounds, bar.Bounds)

			if moreBtn, ok := h.tt.AccessNamed(m.LibraryMoreActions()); ok {
				assertBoundsInside(t, "more (normal)", moreBtn.Bounds, bar.Bounds)
			} else if tc.locale == "en" {
				t.Fatalf("overflow button %q not found at 860x700 for English", m.LibraryMoreActions())
			}

			removeBefore, ok := h.tt.AccessNamed(m.LibraryRemoveFromLibrary())
			if !ok {
				t.Fatalf("remove button not found")
			}

			// Arm two-step removal: layout must not shift and exit must remain strictly inside the bar.
			h.click(m.LibraryRemoveFromLibrary())
			h.tt.Frame()
			if !h.a.removalConfirmed([]int{1}) {
				t.Fatalf("expected removal to be armed after first click")
			}
			bar, _ = h.tt.AccessNamed(m.LibrarySelectionActions())
			removeAfter, ok := h.tt.AccessNamed(m.LibraryConfirmRemoveFromLibrary())
			if !ok {
				t.Fatalf("armed remove button not found")
			}
			assertBoundsInside(t, "armed remove", removeAfter.Bounds, bar.Bounds)
			assertRectClose(t, "armed remove bounds", removeAfter.Bounds, removeBefore.Bounds)

			exitAfter, ok := h.tt.AccessNamed(m.LibraryExitSelection())
			if !ok {
				t.Fatalf("exit button not found when removal is armed")
			}
			assertBoundsInside(t, "exit (armed)", exitAfter.Bounds, bar.Bounds)
			assertRectClose(t, "exit bounds", exitAfter.Bounds, exitBefore.Bounds)

			// Clicking Exit must work cleanly and leave selection mode.
			h.click(m.LibraryExitSelection())
			h.until("exit selection", func() bool { return !h.a.picking })
		})
	}
}

func TestShelfPickBarRegularLayoutAndArmedRemove(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.until("marks", func() bool { return h.a.marksReady(marks.Favorite) && h.a.marksReady(marks.NSFW) })
	h.tt.Resize(1100, 720)

	cases := []struct {
		locale string
		name   string
		dark   bool
		title  string
		id     int
		left   int
	}{
		{"en", "light", false, "虚构作品 1", 1, 7},
		{"en", "dark", true, "虚构作品 2", 2, 6},
		{"zh-Hans", "light", false, "虚构作品 3", 3, 5},
		{"zh-Hans", "dark", true, "虚构作品 4", 4, 4},
	}
	for _, tc := range cases {
		t.Run(tc.locale+"/"+tc.name, func(t *testing.T) {
			h.tt.SetLocale(tc.locale)
			h.tt.SetDark(tc.dark)
			act(func() {
				h.a.removeConfirm = nil
				if h.a.picking {
					h.a.togglePicking()
				}
			})()
			h.tt.Frame()

			m := locales.In(tc.locale)
			h.click(m.LibraryMultiSelect())
			h.click(tc.title)
			h.tt.Frame()

			bar, ok := h.tt.AccessNamed(m.LibrarySelectionActions())
			if !ok {
				t.Fatal("pickbar not found")
			}
			exit, ok := h.tt.AccessNamed(m.LibraryExitSelection())
			if !ok {
				t.Fatal("exit button not found")
			}
			assertBoundsInside(t, "exit", exit.Bounds, bar.Bounds)

			// At regular 1100x720 width, all 8 compact 41px icon buttons fit directly without an overflow trigger.
			if _, hasMore := h.tt.AccessNamed(m.LibraryMoreActions()); hasMore {
				t.Fatal("unexpected overflow trigger at 1100x720 regular width")
			}

			removeBefore, ok := h.tt.AccessNamed(m.LibraryRemoveFromLibrary())
			if !ok {
				t.Fatal("remove button not found")
			}
			if math.Abs(float64(removeBefore.Bounds.W-pickBarCompactIconW)) > 1 {
				t.Fatalf("expected 41px compact icon pill at 1100x720, got width %.1f", removeBefore.Bounds.W)
			}
			imgBefore := h.tt.Image()

			// First click arms removal: keeps exact bounds and adds token-based DangerWash/DangerBorder highlight.
			h.click(m.LibraryRemoveFromLibrary())
			h.tt.Frame()
			if !h.a.removalConfirmed([]int{tc.id}) {
				t.Fatal("removal should be armed after first click")
			}
			removeAfter, ok := h.tt.AccessNamed(m.LibraryConfirmRemoveFromLibrary())
			if !ok {
				t.Fatal("armed remove button not found")
			}
			assertRectClose(t, "armed remove bounds", removeAfter.Bounds, removeBefore.Bounds)
			bar, _ = h.tt.AccessNamed(m.LibrarySelectionActions())
			assertBoundsInside(t, "armed remove", removeAfter.Bounds, bar.Bounds)

			// Move pointer away from the button so hover fill does not mask the resting armed DangerWash.
			h.tt.MoveTo(ui.Point{X: 1, Y: 1})
			h.tt.Frame()
			imgAfter := h.tt.Image()
			if delta := samplePillEdgeDelta(imgBefore, imgAfter, removeAfter.Bounds, 1100, 720); delta < 8 {
				t.Fatalf("expected visible DangerWash highlight on armed remove button, pixel delta=%.1f", delta)
			}

			// Second click confirms and removes the selected title.
			h.click(m.LibraryConfirmRemoveFromLibrary())
			h.until("removed", func() bool { return len(h.a.mangas) == tc.left && !h.a.libraryWriting })
		})
	}
}

func TestSelectionBarLongTextAndOverflow(t *testing.T) {
	a := &app{cfg: &config{}}
	exited := false
	overflowRan := false
	moreLabel := locales.In("en").LibraryMoreActions()
	tt := newTester(func() {
		a.selectionBar(860, 1240, selectionBarText{
			status:  "999 titles selected across multiple library categories with a very long localized status text",
			toggle:  "Select every visible title in this filtered library",
			label:   "Selection actions",
			more:    moreLabel,
			exit:    "Exit selection",
			exitTip: "Exit selection (Esc)",
		}, func() {}, func() { exited = true }, []shelfPickAction{
			{key: "favorite", label: "Add selected titles to favorites", icon: iconStar, run: func() { overflowRan = true }},
			{key: "shelve", label: "Move selected titles to archive shelf", icon: iconArchive, run: func() {}},
			{key: "nsfw", label: "Mark selected titles as 18+ content", icon: iconEyeOff, run: func() {}},
			{key: "mark-read", label: "Mark all chapters as read", icon: iconCheckAll, primary: true, run: func() {}},
			{key: "mark-unread", label: "Mark all chapters as unread", icon: iconCircle, run: func() {}},
			{key: "categories", label: "Edit categories for selected titles", icon: iconFolders, primary: true, run: func() {}},
			{key: "download", label: "Download all unread chapters", icon: iconDownloaded, primary: true, run: func() {}},
			{key: "remove", label: "Confirm permanent removal of all selected titles from library", icon: iconTrash, danger: true, armed: true, run: func() {}},
		}, false)
	})
	tt.Resize(860, 700)
	tt.SetLocale("en")
	tt.Frame()

	bar, ok := tt.AccessNamed("Selection actions")
	if !ok {
		t.Fatal("pickbar not found")
	}
	exit, ok := tt.AccessNamed("Exit selection")
	if !ok {
		t.Fatal("exit button not found")
	}
	assertBoundsInside(t, "exit (long text)", exit.Bounds, bar.Bounds)

	more, ok := tt.AccessNamed(moreLabel)
	if !ok {
		t.Fatal("overflow menu trigger not found")
	}
	assertBoundsInside(t, "overflow trigger", more.Bounds, bar.Bounds)

	// Open the overflow menu and execute an overflowed action.
	if err := tt.Click(moreLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Add selected titles to favorites"); err != nil {
		t.Fatalf("failed to click overflowed action: %v (texts=%q)", err, tt.Texts())
	}
	tt.Frame()
	if !overflowRan {
		t.Fatal("overflowed action did not execute")
	}

	if err := tt.Click("Exit selection"); err != nil {
		t.Fatal(err)
	}
	if !exited {
		t.Fatal("exit callback did not fire")
	}
}
