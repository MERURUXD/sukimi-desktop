package app

import (
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
)

const (
	// minWindowDragVisibleW matches mygo's FitWindow horizontal visibility floor (100 DIP)
	// so the top drag strip always keeps a usable grab region inside a display's work area.
	minWindowDragVisibleW = 100
	// minWindowDragVisibleH is the minimum vertical grab strip height required inside a display's work area.
	minWindowDragVisibleH = 24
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

func rectIntersection(a, b mygo.Rectangle) mygo.Rectangle {
	if !validWorkArea(a) || !validWorkArea(b) {
		return mygo.Rectangle{}
	}
	x0 := max(a.X, b.X)
	y0 := max(a.Y, b.Y)
	x1 := min(a.X+a.Width, b.X+b.Width)
	y1 := min(a.Y+a.Height, b.Y+b.Height)
	if x1 <= x0 || y1 <= y0 {
		return mygo.Rectangle{}
	}
	return mygo.Rectangle{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

func rectIntersects(a, b mygo.Rectangle) bool {
	return validWorkArea(rectIntersection(a, b))
}

// windowDragRect returns the screen-space rectangle of the top drag strip
// (Top 0, Left 0, Right capsRoom(), Height dragH).
func windowDragRect(bounds mygo.Rectangle) mygo.Rectangle {
	if !validWorkArea(bounds) {
		return mygo.Rectangle{}
	}
	w := bounds.Width - windowChromeRightSpan
	if w <= 0 {
		return mygo.Rectangle{}
	}
	return mygo.Rectangle{
		X:      bounds.X,
		Y:      bounds.Y,
		Width:  w,
		Height: min(dragH, bounds.Height),
	}
}

// windowButtonsRect returns the screen-space rectangle of the custom top-right
// window control pill (Top edge, Right 14, Width capsW, Height barH).
func windowButtonsRect(bounds mygo.Rectangle) mygo.Rectangle {
	if !validWorkArea(bounds) {
		return mygo.Rectangle{}
	}
	w := min(capsW, bounds.Width)
	rightInset := min(14, max(0, bounds.Width-w))
	h := min(barH, bounds.Height)
	topInset := min(edge, max(0, bounds.Height-h))
	return mygo.Rectangle{
		X:      bounds.X + bounds.Width - rightInset - w,
		Y:      bounds.Y + topInset,
		Width:  w,
		Height: h,
	}
}

// appendRectDiff appends the non-empty sub-rectangles of a \ b to dst.
func appendRectDiff(dst []mygo.Rectangle, a, b mygo.Rectangle) []mygo.Rectangle {
	ix0 := max(a.X, b.X)
	iy0 := max(a.Y, b.Y)
	ix1 := min(a.X+a.Width, b.X+b.Width)
	iy1 := min(a.Y+a.Height, b.Y+b.Height)
	if ix0 >= ix1 || iy0 >= iy1 {
		return append(dst, a)
	}
	if a.Y < iy0 {
		dst = append(dst, mygo.Rectangle{X: a.X, Y: a.Y, Width: a.Width, Height: iy0 - a.Y})
	}
	if iy1 < a.Y+a.Height {
		dst = append(dst, mygo.Rectangle{X: a.X, Y: iy1, Width: a.Width, Height: a.Y + a.Height - iy1})
	}
	if a.X < ix0 {
		dst = append(dst, mygo.Rectangle{X: a.X, Y: iy0, Width: ix0 - a.X, Height: iy1 - iy0})
	}
	if ix1 < a.X+a.Width {
		dst = append(dst, mygo.Rectangle{X: ix1, Y: iy0, Width: a.X + a.Width - ix1, Height: iy1 - iy0})
	}
	return dst
}

// rectCoveredByDisplays reports whether every point of r lies inside the union
// of valid display WorkAreas.
func rectCoveredByDisplays(r mygo.Rectangle, displays []mygo.Display) bool {
	if !validWorkArea(r) {
		return false
	}
	uncovered := []mygo.Rectangle{r}
	for _, d := range displays {
		if !validWorkArea(d.WorkArea) {
			continue
		}
		var next []mygo.Rectangle
		for _, u := range uncovered {
			next = appendRectDiff(next, u, d.WorkArea)
		}
		uncovered = next
		if len(uncovered) == 0 {
			return true
		}
	}
	return false
}

// windowChromeReachable reports whether both the top drag strip has a usable
// grabbable region inside at least one display's WorkArea and the top-right
// window buttons rectangle is fully covered by the union of all displays' WorkAreas.
// Checking only chrome regions across all displays preserves cross-screen placements
// and Windows 11 snapped/full-height windows whose invisible resize borders extend
// several pixels outside WorkArea.
func windowChromeReachable(bounds mygo.Rectangle, displays []mygo.Display) bool {
	if !validWorkArea(bounds) {
		return false
	}
	btn := windowButtonsRect(bounds)
	if !rectCoveredByDisplays(btn, displays) {
		return false
	}
	drag := windowDragRect(bounds)
	if !validWorkArea(drag) {
		return true
	}
	minW := min(minWindowDragVisibleW, drag.Width)
	minH := min(minWindowDragVisibleH, drag.Height)
	for _, d := range displays {
		inter := rectIntersection(drag, d.WorkArea)
		if inter.Width >= minW && inter.Height >= minH {
			return true
		}
	}
	return false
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

func clampWindowToWorkAreaWith(
	win clampableWindow,
	displays func() []mygo.Display,
	matching func(mygo.Rectangle) mygo.Display,
	primary func() mygo.Display,
) bool {
	if win.IsDestroyed() || win.IsMaximized() || win.IsFullScreen() || win.IsMinimized() {
		return false
	}
	bounds := win.Bounds()
	if !validWorkArea(bounds) {
		return false
	}
	if windowChromeReachable(bounds, displays()) {
		return false
	}
	work := targetWorkArea(bounds, matching(bounds), primary())
	clamped, changed := clampWindowBounds(bounds, work)
	if !changed {
		return false
	}
	win.SetBounds(clamped)
	return true
}

func clampWindowToWorkArea(win *mygo.Window) {
	if win == nil {
		return
	}
	clampWindowToWorkAreaWith(win, mygo.Screen.Displays, mygo.Screen.DisplayMatching, mygo.Screen.PrimaryDisplay)
}

// watchWindowsBounds clamps the Windows main window right after StateKey restoration and
// re-checks bounds on display topology/DPI changes as well as restore/unmaximize transitions.
// Windows skips mygo's FitWindow during pixel-based state restoration, and custom frameless
// chrome depends on the top drag strip and top-right buttons staying inside a display WorkArea.
func watchWindowsBounds(win *mygo.Window) {
	if win == nil {
		return
	}
	clampWindowToWorkArea(win)
	var stopped atomic.Bool
	var once sync.Once
	recheck := func() {
		if stopped.Load() || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			if stopped.Load() || win.IsDestroyed() {
				return
			}
			clampWindowToWorkArea(win)
		})
	}
	offDisplays := mygo.Screen.OnDisplaysChanged(recheck)
	offRestore := win.OnRestore(recheck)
	offUnmaximize := win.OnUnmaximize(recheck)
	stop := func() {
		stopped.Store(true)
		once.Do(func() {
			offDisplays()
			offRestore()
			offUnmaximize()
		})
	}
	win.OnClosed(stop)
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { stop() })
}
