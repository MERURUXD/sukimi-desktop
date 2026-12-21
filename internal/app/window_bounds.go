package app

import (
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
)

const (
	// minWindowDragVisibleW matches mygo's FitWindow horizontal visibility floor (100 DIP)
	// so the top drag strip always keeps a usable grab region inside the work area.
	minWindowDragVisibleW = 100
	// windowChromeRightSpan is the non-macOS top-right control pill width plus its margins (14 + capsW + 12 = 142 DIP).
	windowChromeRightSpan   = 14 + capsW + 12
	minWindowChromeVisibleW = minWindowDragVisibleW + windowChromeRightSpan
	minWindowChromeVisibleH = dragH
)

type clampableWindow interface {
	IsDestroyed() bool
	IsMaximized() bool
	IsFullScreen() bool
	IsMinimized() bool
	Bounds() mygo.Rectangle
	SetBounds(mygo.Rectangle)
}

func validWorkArea(r mygo.Rectangle) bool {
	return r.Width > 0 && r.Height > 0
}

func rectIntersects(a, b mygo.Rectangle) bool {
	if !validWorkArea(a) || !validWorkArea(b) {
		return false
	}
	w := min(a.X+a.Width, b.X+b.Width) - max(a.X, b.X)
	h := min(a.Y+a.Height, b.Y+b.Height) - max(a.Y, b.Y)
	return w > 0 && h > 0
}

// targetWorkArea picks matching's WorkArea when it is valid and intersects bounds,
// falling back to primary's WorkArea when the window no longer overlaps a valid display.
func targetWorkArea(bounds mygo.Rectangle, matching, primary mygo.Display) mygo.Rectangle {
	if validWorkArea(matching.WorkArea) && rectIntersects(bounds, matching.WorkArea) {
		return matching.WorkArea
	}
	if validWorkArea(primary.WorkArea) {
		return primary.WorkArea
	}
	return mygo.Rectangle{}
}

// clampWindowBounds fits bounds into work so Width <= work.Width, Height <= work.Height,
// Y >= work.Y, the top drag strip (dragH = 56 DIP) stays reachable, and the custom top-right
// window buttons (Top 12, Right 14, width capsW) never spill outside work.
// It returns changed == false when work or bounds is invalid or bounds already satisfies all invariants.
func clampWindowBounds(bounds, work mygo.Rectangle) (clamped mygo.Rectangle, changed bool) {
	if !validWorkArea(work) || !validWorkArea(bounds) {
		return bounds, false
	}
	r := bounds
	if r.Width > work.Width {
		r.X, r.Width = work.X, work.Width
	}
	if r.Height > work.Height {
		r.Y, r.Height = work.Y, work.Height
	}
	minW := min(minWindowChromeVisibleW, r.Width)
	minH := min(minWindowChromeVisibleH, r.Height)
	r.X = max(work.X+minW-r.Width, min(r.X, work.X+work.Width-r.Width))
	r.Y = max(work.Y, min(r.Y, work.Y+work.Height-minH))
	return r, r != bounds
}

func clampWindowToWorkAreaWith(win clampableWindow, matching func(mygo.Rectangle) mygo.Display, primary func() mygo.Display) bool {
	if win == nil || win.IsDestroyed() || win.IsMaximized() || win.IsFullScreen() || win.IsMinimized() {
		return false
	}
	bounds := win.Bounds()
	work := targetWorkArea(bounds, matching(bounds), primary())
	clamped, changed := clampWindowBounds(bounds, work)
	if !changed {
		return false
	}
	win.SetBounds(clamped)
	return true
}

func clampWindowToWorkArea(win *mygo.Window) {
	clampWindowToWorkAreaWith(win, mygo.Screen.DisplayMatching, mygo.Screen.PrimaryDisplay)
}

// watchWindowsBounds clamps the Windows main window right after StateKey restoration and
// re-checks bounds on display topology or DPI changes.
// Windows skips mygo's FitWindow during pixel-based state restoration, and custom frameless
// chrome depends on the top drag strip and top-right buttons staying inside WorkArea.
func watchWindowsBounds(win *mygo.Window) {
	clampWindowToWorkArea(win)
	var stopped atomic.Bool
	var once sync.Once
	off := mygo.Screen.OnDisplaysChanged(func() {
		if stopped.Load() || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			if stopped.Load() || win.IsDestroyed() {
				return
			}
			clampWindowToWorkArea(win)
		})
	})
	stop := func() {
		stopped.Store(true)
		once.Do(off)
	}
	win.OnClosed(stop)
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { stop() })
}
