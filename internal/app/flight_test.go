package app

import (
	"github.com/egoist/mygo/style"
	"image"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"

	"github.com/egoist/mygo/ui"
)

// On the landing frame, the real cover must not jump: shadow, corner radius, and hover lift must match the grid cover.
func TestFlightBackLandsWithoutJump(t *testing.T) {
	heavyTest(t)
	checkFlightLanding(t, false, false)
}

// Without the pointer on it, the cover rounds itself rather than being clipped, which must not show.
func TestFlightBackLandsOnRestingCover(t *testing.T) {
	heavyTest(t)
	checkFlightLanding(t, false, true)
}

func TestFlightBackUnderShelfScrim(t *testing.T) {
	heavyTest(t)
	checkFlightLanding(t, true, false)
}

func checkFlightLanding(t *testing.T, scrolled, resting bool) {
	t.Helper()
	h := shelfHarness(t)
	if scrolled {
		h.tt.Resize(900, 540)
		h.settle()
		h.a.shelfList.state().ScrollTo(0, 158)
		h.settle()
	}
	h.motionOn()
	h.click("虚构作品 1") // Leave the pointer on the tile so the cover is lifted at the return destination.
	h.tt.Advance(time.Second)
	if resting {
		h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	}
	h.tt.Key(0, ui.KeyEscape)
	if h.a.flight == nil || h.a.flight.toDetail {
		t.Fatal("Returning to the library did not start the flight animation")
	}
	var last *image.RGBA
	var to ui.Rect
	for range 60 {
		if h.a.flight == nil {
			break
		}
		to = h.a.flight.to
		nearEnd := testerNow(h.tt).Sub(h.a.flight.start) >= flightDuration-64*time.Millisecond
		h.tt.Advance(16 * time.Millisecond)
		if h.a.flight == nil {
			img := h.tt.Image()
			if to.W == 0 {
				t.Fatal("Destination cover for the return flight was not laid out")
			}
			if scrolled && (to.Y >= dragH || to.Y+to.H < dragH+20) {
				t.Fatalf("Cover did not enter the top mask: %+v", to)
			}
			if last == nil {
				t.Fatal("Frame immediately before landing was not captured")
			}
			worst := 0
			for y := int(to.Y) - 40; y < int(to.Y+to.H)+60; y++ {
				for x := int(to.X) - 50; x < int(to.X+to.W)+50; x++ {
					worst = max(worst, colorGap(img.RGBAAt(x, y), last.RGBAAt(x, y)))
				}
			}
			if worst > 8 {
				t.Errorf("Abrupt change near the cover on the landing frame: maximum color difference %d", worst)
			}
			return
		}
		if nearEnd {
			last = h.tt.Image()
		}
	}
	t.Fatal("Return animation did not finish before timeout")
}

// returnToSmartShelf opens the second work on a smart shelf and starts the way back.
// shelve replaces what the shelf holds, as a re-read does.
func returnToSmartShelf(t *testing.T) (h *harness, shelve func(ids []int), all []int) {
	t.Helper()
	h = shelfHarness(t)
	shelve = func(ids []int) {
		s := h.a.ensureSmartShelves()
		s.raw = []backend.SmartShelfResult{{SmartShelf: backend.SmartShelf{ID: 1, Revision: 1, SmartShelfDefinition: backend.SmartShelfDefinition{
			Name: "虚构书架", Match: shelves.MatchAll,
		}}, Matched: ids}}
		s.rebuildViews()
		touch()
	}
	for _, m := range h.a.mangas {
		all = append(all, m.id)
	}
	shelve(all)
	h.a.shelf.key = shelfKey{shelfSmart, 1}
	h.settle()
	h.motionOn()
	h.click("虚构作品 2")
	h.tt.Advance(time.Second)
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(64 * time.Millisecond)
	if h.a.flight == nil || h.a.flight.to.W == 0 {
		t.Fatal("Return flight toward the cell did not start")
	}
	return h, shelve, all
}

// A re-read that takes the work off the shelf mid-flight leaves no cell to land on.
func TestFlightBackFadesWhenWorkLeavesShelf(t *testing.T) {
	h, shelve, all := returnToSmartShelf(t)
	id := h.a.flight.m.id
	shelve(slices.DeleteFunc(all, func(v int) bool { return v == id }))
	h.tt.Frame()
	if f := h.a.flight; f == nil || !f.lost {
		t.Fatalf("Flight still heads for the removed cell: %+v", f)
	}
	if n := len(h.a.coverMoves.gone); n != 0 {
		t.Fatalf("A second copy fades at the vacated cell: %d", n)
	}
	h.tt.Advance(coverGoFor + 32*time.Millisecond)
	if h.a.flight != nil {
		t.Fatal("Cover kept flying after its fade")
	}
}

// Rebuilding the destination cell is not losing it.
func TestFlightBackSurvivesRebuiltCell(t *testing.T) {
	h, _, _ := returnToSmartShelf(t)
	cell := h.a.flight.toEl
	h.a.flight.m.title = "虚构作品 改名"
	touch()
	h.tt.Frame()
	h.tt.Frame()
	if f := h.a.flight; f == nil || f.lost || f.toEl == cell {
		t.Fatalf("Flight did not move to the rebuilt cell: %+v", f)
	}
}

// Going back must not leave the page waiting out the coalescing window on stale data.
func TestCloseDetailAppliesPendingChanges(t *testing.T) {
	old := changeDelay
	changeDelay = time.Hour
	t.Cleanup(func() { changeDelay = old })
	h := shelfHarness(t)
	h.click("虚构作品 2")
	h.settle()
	h.a.changed(backend.Change{Library: true})
	h.tt.Key(0, ui.KeyEscape)
	if !h.a.changes.Change.IsZero() {
		t.Fatalf("Changes still pending after leaving the detail page: %+v", h.a.changes.Change)
	}
}

// Hover lift follows a spring. The return shadow is the one currently drawn, which the animation must match.
func TestLiftCoverSprings(t *testing.T) {
	on := ui.NewSignal(false)
	var read func() coverShadow
	tt := ui.NewTester(func() { read = liftCover(ui.Box().Style(style.Width(40), style.Height(40)), on.Get) }, float32(100), float32(100))
	sh := func() coverShadow { return read() }
	tt.Frame()
	if sh() != (coverShadow{}) {
		t.Fatalf("Cover casts a shadow without being hovered: %+v", sh())
	}
	on.Set(true)
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	if sh().alpha <= 0 || sh().alpha >= liftShadow.alpha {
		t.Fatalf("Cover lift had no transition: %+v", sh())
	}
	tt.Advance(time.Second)
	if sh() != liftShadow {
		t.Fatalf("Unexpected shadow after lifting the cover: %+v", sh())
	}
	on.Set(false)
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	if sh().alpha <= 0 || sh().alpha >= liftShadow.alpha {
		t.Fatalf("Cover settling had no transition: %+v", sh())
	}
	tt.Advance(time.Second)
	if sh() != (coverShadow{}) {
		t.Fatalf("Shadow remained after the cover settled: %+v", sh())
	}
}
