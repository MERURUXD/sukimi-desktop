package app

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// legacyListState adapts the 0.11 list controller to a 1.0 ScrollState and row-jump callbacks.
type legacyListState struct {
	Key     func(int) any
	scroll  *ui.ScrollState
	jump    func(int, style.Alignment)
	visible func() (int, int)
	first   func() int // The row on top, without the guesses Visible makes.
	binding int        // Identifies the latest bind, so an older view's cleanup leaves it alone.
}

// bind installs the callbacks of the list being built and removes them when its view goes away.
// Rebuilding a view in place mounts the new list before cleaning up the old one, so the cleanup must only undo its own binding.
func (l *legacyListState) bind(jump func(int, style.Alignment), visible func() (int, int)) {
	l.binding++
	mine := l.binding
	l.jump, l.visible = jump, visible
	ui.OnCleanup(func() {
		if l.binding == mine {
			l.jump, l.visible = nil, nil
		}
	})
}

// top is the row on top of the list, or 0 before it shows. It subscribes to nothing.
func (l *legacyListState) top() int {
	if l.first == nil {
		return 0
	}
	return ui.Untrack(l.first)
}

func (l *legacyListState) state() *ui.ScrollState {
	if l.scroll == nil {
		l.scroll = ui.NewScrollState()
	}
	return l.scroll
}

// ScrollToEnd uses MyGo 1.0's math.MaxFloat32 end sentinel.
func (l *legacyListState) ScrollToEnd() {
	l.state().ScrollTo(0, math.MaxFloat32)
}

// ScrollTo aligns row i. Alignment zero uses MyGo's minimum scroll to make the entire row visible.
func (l *legacyListState) ScrollTo(i int, align style.Alignment) {
	if i <= 0 && l.scroll != nil {
		l.scroll.ScrollTo(0, 0)
		return
	}
	if l.jump != nil {
		l.jump(i, align)
	}
}

// Visible returns the first and last visible rows. They are layout results, not signals, so depend on the scroll state for changes,
// even if the visible callback has not yet been installed.
func (l *legacyListState) Visible() (int, int) {
	s := l.state()
	y := s.Y()
	s.MaxY()
	if l.visible != nil {
		return l.visible()
	}
	if y > 60 {
		return 1, 1
	}
	return 0, 0
}

// afterLayout runs fn after layout on mount and whenever inputs change.
// Visible rows are not signals. Recheck after layout when rows, their heights, or the viewport change without scrolling.
// Stop the frame callback after one check so it does not keep requesting frames.
func afterLayout[K comparable](inputs func() K, fn func()) {
	laidOut := false
	loop := ui.OnFrame(func(ui.Frame) bool {
		if !laidOut {
			laidOut = true
			return true
		}
		fn()
		return false
	})
	ui.Watch(inputs, func(_, _ K) {
		laidOut = false
		loop.Start()
	})
}

// loadNearEnd calls load when the last slack rows approach visibility. pending reports total rows when more can be fetched, otherwise zero.
func (l *legacyListState) loadNearEnd(slack int, pending func() int, load func()) {
	type place struct {
		rows    int
		y, maxY float32
	}
	afterLayout(live(func() place {
		s := l.state()
		return place{pending(), s.Y(), s.MaxY()}
	}), func() {
		if n := pending(); n > 0 {
			if _, last := l.Visible(); last >= n-slack {
				load()
				touch()
			}
		}
	})
}
