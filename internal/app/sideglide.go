package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// As the sidebar folds or opens, a grid that gets another number of columns is laid out once, for the room it ends up with,
// and its cells glide there from where they showed, on the sidebar's own curve. Laid out for the room of each frame
// instead, it would jump whenever another column fits. A grid that keeps its columns does follow each frame.
//
// A window being resized has no known end. Its grids follow each frame, and glide each time they get another number of
// columns, a drag turning back or going on taking them over on the way.

// pageRoom is the width a page's content gets in a window of width w once the sidebar rests.
func (a *app) pageRoom(w float32) float32 {
	return w - (edge + lerp(railW, sideW, boolF(a.sideOpen())) + sidePageGap) - shelfRight
}

// rowRoom is the width of a grid's rows: at rest what room says, which is where the sidebar goes, and on the way there
// what the page has if cols finds as many columns to fit on either side.
func (a *app) rowRoom(room func() float32, cols func(w float32) int) func() float32 {
	return live(func() float32 {
		w, open := room(), a.sideOpen()
		other := w + sideW - railW
		if !open {
			other = w - sideW + railW
		}
		if cols(w) != cols(other) {
			return w
		}
		return max(w+lerp(railW, sideW, boolF(open))-a.sideWidth(), 0)
	})
}

// sideMoving reports whether the sidebar is on its way, from the frame it is told to go.
func (a *app) sideMoving() bool {
	return a.sidePose != nil && ui.Untrack(a.sidePose.Get) != boolF(a.sideOpen())
}

// pageRow is a row of a page's grid, room wide from the page's moving edge.
func (a *app) pageRow(room func() float32, gap, bottom float32, cells func()) {
	ui.Row().Style(style.Padding(a.pagePad(0, 0, bottom, 0))).Children(func() {
		ui.Row().Style(style.Width(room), style.NoShrink(true), style.Gap(gap), style.Align(style.Start)).Children(cells)
	})
}

// glides gives the cells of one grid the identity by which a cell made anew takes over from the one before it. Only a
// moving sidebar hands it on, or whoever calls glide: cells made for other reasons show at their places at once.
type glides[K comparable] map[K]*glideMark

type glideMark struct{ _ byte } // Not empty: pointers to empty values may be equal.

func (g glides[K]) add(a *app, key K, cell ui.Element) {
	g.glide(a.sideMoving(), sideFold, key, cell)
}

// addDealt is add for a grid that also glides as the window gives it other columns.
func (g glides[K]) addDealt(a *app, d *gridDeal, key K, cell ui.Element) {
	g.glide(a.sideMoving() || d.moving(), a.dealMotion(), key, cell)
}

func (g glides[K]) glide(moving bool, an ui.Animation, key K, cell ui.Element) {
	mark, fresh := g.mark(moving, key)
	appears := moving && fresh
	if appears {
		cell.Style(style.Enter(style.Opacity(0)))
	}
	// Naming nothing would animate all that paints, so name what no cell uses.
	cell.Style(ui.Animate(&ui.Transition{Match: mark, Opacity: appears, ClipInset: true, Animation: an}))
}

// mark is the identity of a cell, handed on only while moving, and whether it is a new one.
func (g glides[K]) mark(moving bool, key K) (*glideMark, bool) {
	mark := g[key]
	fresh := mark == nil
	if fresh || !moving {
		mark = &glideMark{}
		g[key] = mark
	}
	return mark, fresh
}

// dealGlide takes cells to other columns as the window is resized. A curve, unlike a spring, is over at its end, with no
// slow last pixels in the size of the covers. It has to set off at speed: a window still being resized starts it anew in
// each frame from where the cells are.
var dealGlide = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.CubicBezier(0.5, 1, 0.89, 1)}

// dealMotion is how cells glide to other columns, with the sidebar or the window.
func (a *app) dealMotion() ui.Animation {
	if a.sideMoving() {
		return sideFold
	}
	return dealGlide
}

// gridDeal notes when a grid on screen last got another number of columns. It belongs to one view of the grid, so that a
// page opened again in another window size shows its cells at once.
type gridDeal struct {
	a    *app
	now  func() time.Time // The window's clock: app.now rests while a window is only resized or scrolled.
	cols int
	at   time.Time
}

func (a *app) newGridDeal(c *ui.Context) *gridDeal { return &gridDeal{a: a, now: c.Now} }

// deal is called with the number of columns as the rows are laid out, or 0 while another grid shows in their place. Rows
// must hold that number, for the list to make them anew: cells made as the page's size is read, which is once a frame has
// shown, do not take over from the ones before.
func (d *gridDeal) deal(cols int) {
	if d.cols > 0 && cols > 0 && cols != d.cols {
		d.at = d.now()
	}
	d.cols = cols
}

// moving reports whether cells made now are on their way to other columns.
func (d *gridDeal) moving() bool {
	return !d.a.reduceMotion && !d.at.IsZero() && d.now().Sub(d.at) < dealGlide.Duration
}

// fadeIn fades e in. An Enter would not: it is for what is made in an element that was there before.
func fadeIn(e ui.Element, an ui.Animation) {
	k := ui.NewAnimated(0, an)
	k.Set(1)
	e.Style(style.Opacity(k.Get))
}

// foldEnds are the widths a room now full wide has with the sidebar at rest: where it goes, and on the other side.
func (a *app) foldEnds(full float32) (to, other float32) {
	open := a.sideOpen()
	// Rounded, so that the end is the very width the page then measures.
	to = float32(math.Round(float64(full+a.sideWidth()-lerp(railW, sideW, boolF(open)))*8) / 8)
	if open {
		return max(to, 0), to + sideW - railW
	}
	return to, max(to-sideW+railW, 0)
}

// foldLerp is what f says for the room of a resting sidebar, room wide, and on the way there between that and what it says
// for the room on the other side.
func (a *app) foldLerp(room float32, f func(w float32) float32) float32 {
	to, open := f(room), boolF(a.sideOpen())
	if a.sidePose == nil {
		return to
	}
	left := absFloat32(a.sideWidth()-lerp(railW, sideW, open)) / (sideW - railW)
	if left == 0 {
		return to
	}
	return lerp(to, f(max(room+lerp(railW, sideW, open)-lerp(sideW, railW, open), 0)), min(left, 1))
}

// gridPlace keeps a list of tile rows at the item it shows on top when another number of columns deals the items out over
// other rows. A list stays with the key of its top row, so the row that takes the item takes that key too.
type gridPlace struct{ cols, item, shift int }

// gridRowKey is above the keys of a page's other rows.
const gridRowKey = 1 << 20

func (g *gridPlace) key(row int) int { return gridRowKey + row + g.shift }

// deal is called with the new number of columns, and the tile row on top, or a negative one above the tiles.
func (g *gridPlace) deal(cols, top int) {
	if g.cols > 0 && cols != g.cols {
		if top < 0 {
			g.item, g.shift = 0, 0
		} else {
			if g.item/g.cols != top {
				g.item = top * g.cols
			}
			g.shift += top - g.item/cols
		}
	}
	g.cols = cols
}

// feedPlace does the same for the lines of a feed, whose keys come from their first item.
type feedPlace struct {
	cols int
	item string
}

// hold is called with the new number of columns, and the keys of the items on the line on top, if it has any.
func (f *feedPlace) hold(cols int, top []string) {
	if cols != f.cols && len(top) > 0 {
		f.item = f.key(top)
	}
	f.cols = cols
}

func (f *feedPlace) key(items []string) string {
	for _, k := range items {
		if k == f.item {
			return k
		}
	}
	return items[0]
}

// topLine returns the keys of the items on the feed line on top. lead is the number of rows before the lines.
func topLine(l *legacyListState, lead int, lines []feedLine, keys func(feedLine) []string) []string {
	if i := l.top() - lead; i >= 0 && i < len(lines) {
		return keys(lines[i])
	}
	return nil
}
