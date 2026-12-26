package app

import "github.com/egoist/mygo/ui"

const (
	menuSwell    = 11 // Total growth of a held menu's longer side, in DIP.
	menuSwellMax = 0.08
	menuPullMax  = 30
	// Swelling moves the rows under a still pointer, so only a pointer that itself moved this far leaves its row.
	menuSlideSlop = 4
)

// menuPress is one mouse press held on a menu: the panel swells, stretches after a pointer pulled past its edges, and the
// highlight slides to the row under the pointer, which runs on release. MyGo sends a press only to the row it began on, so
// each row forwards its pointer events here. It only poses the panel; layout and anything anchored to it stay at rest.
type menuPress struct {
	rowAt     func(ui.Point) int // The row under a window point, or -1.
	open      func() bool        // Whether the menu still takes input.
	elastic   func() bool        // Whether a press may move the panel now.
	highlight func(row int)      // -1 clears the highlight.
	choose    func(row int, at ui.Point)

	elasticPose

	held, moves bool
	slid        bool // The pointer left where it pressed.
	at          ui.Point
	from, over  int
}

// mount lets the press move panel. reveal, when set, fades the pose out as the menu closes, so the button it shrinks into
// takes over exactly in place.
func (mp *menuPress) mount(panel ui.Element, reveal func() float32) {
	mp.held = false
	mp.elasticPose = elasticPose{swell: menuSwell, swellMax: menuSwellMax, pullMax: menuPullMax, reveal: reveal}
	mp.attach(panel)
}

// row wires the element of row i.
func (mp *menuPress) row(i int, el ui.Element) {
	el.OnPointer(func(e ui.PointerEvent) { mp.pointer(i, e) })
	// A held row rebuilt by new data never hears its release.
	ui.OnCleanup(func() {
		if mp.held && mp.from == i {
			mp.held = false
			mp.c.Post(func() {
				if !mp.held {
					mp.settle()
				}
			})
		}
	})
}

func (mp *menuPress) pointer(i int, e ui.PointerEvent) {
	if e.Kind == ui.PointerPress {
		// A finger drag is a scroll the user meant, not a choice.
		if e.Button != 0 || e.Pointer == ui.PointerTouch || !mp.open() {
			return
		}
		mp.held, mp.from, mp.over = true, i, i
		mp.slid, mp.at = false, e.Window
		mp.moves = !kitPrefs().ReduceMotion && mp.elastic()
		if mp.moves {
			mp.lift.Set(1)
		}
		return
	}
	if !mp.held || mp.from != i {
		return
	}
	switch e.Kind {
	case ui.PointerMove:
		if !mp.open() {
			return
		}
		if dx, dy := e.Window.X-mp.at.X, e.Window.Y-mp.at.Y; dx*dx+dy*dy > menuSlideSlop*menuSlideSlop {
			mp.slid = true
		}
		if !mp.slid {
			return
		}
		if mp.moves && !mp.elastic() {
			mp.moves = false // A key opened a submenu meanwhile.
			mp.settle()
		}
		if mp.moves {
			mp.pull(e.Window)
		}
		if at := mp.rowAt(e.Window); at != mp.over {
			mp.over = at
			mp.highlight(at)
		}
	case ui.PointerRelease:
		if e.Button != 0 {
			return
		}
		at := mp.rowAt(e.Window)
		mp.held = false
		mp.settle()
		// MyGo clicks the row the press began on if the pointer is still over it.
		if at == i || !mp.open() {
			return
		}
		if !mp.slid {
			at = i
		}
		if at >= 0 {
			mp.choose(at, e.Window)
		}
	case ui.PointerCancel:
		mp.held = false
		mp.settle()
	}
}

// menuRowAt finds the row under at, ignoring rows scrolled out of view.
func menuRowAt(rows []ui.Element, view ui.Element, at ui.Point) int {
	in := func(el ui.Element) bool {
		b := el.Bounds()
		return at.X >= b.X && at.X < b.X+b.W && at.Y >= b.Y && at.Y < b.Y+b.H
	}
	if !view.Valid() || !in(view) {
		return -1
	}
	for i, el := range rows {
		if el.Valid() && in(el) {
			return i
		}
	}
	return -1
}
