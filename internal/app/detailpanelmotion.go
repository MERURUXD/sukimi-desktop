package app

import (
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A cell can be rebuilt in a different layout while its sheet is up.
// Identify the exact instance, never a different metric at the same index.
type infoOrigin struct {
	cell     ui.Element
	open     *bool
	mounted  *ui.Signal[bool]
	home     *ui.Animated // opacity of the cell in the strip, fading back in as its sheet lands
	hovered  *bool
	previews *bookmarkPreviews
}

func (d *detail) bindInfoCell(cell ui.Element, open *bool) {
	d.bindInfoOrigin(cell, open, nil)
}

func (d *detail) bindInfoOrigin(cell ui.Element, open *bool, previews *bookmarkPreviews) {
	src := infoOrigin{cell, open, ui.NewSignal(true), ui.NewAnimated(1, infoCellReturn), new(bool), previews}
	cell.Style(ui.LiveOpacity(src.home), ui.Animate(&ui.Transition{Match: src}),
		// The sheet brings its own surface: only what is on the cell travels.
		// Its hover goes at once, before the cell is captured.
		style.When(live(func() bool { return *open && d.strip.origin == src }),
			style.Hover(style.Background(style.Transparent)),
			ui.Animate(&ui.Transition{Match: src, Animation: ui.Animation{Duration: -1}})),
	).OnHover(func(on bool) { *src.hovered = on }).OnClick(act(func() {
		d.strip.origin = src
		d.openInfoSheet(open)
	}))
	ui.OnCleanup(func() {
		src.mounted.Set(false)
		if d.strip.origin == src {
			d.strip.origin = infoOrigin{}
		}
	})
}

const infoSheetExit = 280 * time.Millisecond

var (
	infoSheetMove = ui.Animation{Duration: 340 * time.Millisecond, Ease: flightEase}
	// The sheet stays solid until it is all but home, then hands over to the cell in place, so the two never read as separate copies.
	infoSheetLand  = 80 * time.Millisecond
	infoCellReturn = ui.Animation{Delay: infoSheetExit - infoSheetLand, Duration: infoSheetLand / 2, Ease: ui.Linear}
)

// infoSheetHome brings the panel all the way back before it starts to fade.
func infoSheetHome(t float32) float32 {
	return flightEase(min(1, t*float32(infoSheetExit)/float32(infoSheetExit-infoSheetLand)))
}

// infoSheetMotion draws what travels between a strip cell and its sheet. All
// of it follows the panel's shown box, not a clock: opening, closing and
// turning back midway pass through the same pictures, and a sheet on its way
// out still moves after its bindings are gone.
type infoSheetMotion struct {
	src     infoOrigin
	open    *bool
	panel   ui.Element
	face    *infoCellCapture
	flights *bookmarkFlights
	from    ui.Rect // the cell's last known box, kept in case the strip is rebuilt on the way
	settled *ui.Signal[bool]
}

// Match takes the actual cell bounds from the frame before the dialog
// mounts. The modal keeps its normal layout, focus scope and exit lifetime.
// It returns nil when the sheet has no cell to come from.
func (d *detail) infoSheetEnter(open *bool, back, panel ui.Element, dim float32, flights *bookmarkFlights) *infoSheetMotion {
	src := d.strip.origin
	if kitPrefs().ReduceMotion || src.open != open || !src.cell.Valid() {
		sheetEnter(back, panel, dim)
		return nil
	}
	size := panel.Size()
	win := ui.Current().Size()
	mo := &infoSheetMotion{src: src, open: open, panel: panel, flights: flights, settled: ui.NewSignal(false)}
	if flights != nil {
		flights.motion = mo
	}
	back.Draw(func(p *ui.Painter, r ui.Rect) {
		k := mo.progress()
		p.Fill(r, style.RGBA(0, 0, 0, dim*k), 0)
		if k < 1 {
			p.AnimationFrame()
		}
	}).Style(style.Enter(style.Opacity(1)), // in place of the dialog's own fade, which would blink the cell
		style.Exit(style.Opacity(0)),
		ui.Animate(&ui.Transition{Opacity: true, Animation: popInFade, ExitDelay: infoSheetExit - infoSheetLand, ExitDuration: infoSheetLand, ExitEase: ui.Linear}))
	panel.Style(ui.Animate(&ui.Transition{Match: src, ScaleContent: true, Pose: true, Opacity: true, Animation: infoSheetMove, ExitDuration: infoSheetExit, ExitEase: infoSheetHome}),
		style.Dynamic(func() style.Attr {
			win.Get()
			s := size.Get()
			from, to := panel.LayoutBounds(), src.cell.Bounds()
			if !src.mounted.Get() || s.Width <= 0 || s.Height <= 0 || from.W <= 0 || from.H <= 0 || to.W <= 0 || to.H <= 0 {
				return style.Exit(style.Opacity(0))
			}
			return style.Exit(style.Pose(infoSheetPose(from, to)))
		}))
	mo.takeCell()
	landed := ui.NewAnimated(0, ui.Animation{Duration: infoSheetMove.Duration, Ease: ui.Linear})
	ui.OnFrame(func(ui.Frame) bool { landed.Set(1); return false })
	ui.Watch(func() bool { return landed.Get() >= 1 }, func(done, _ bool) {
		if done {
			mo.settled.Set(true)
		}
	})
	return mo
}

// progress is how far the panel has grown: 0 over the cell, 1 at rest.
func (mo *infoSheetMotion) progress() float32 {
	if r := mo.src.cell.Bounds(); !r.Empty() {
		mo.from = r
	}
	end, now := mo.panel.LayoutBounds(), mo.panel.Bounds()
	if mo.from.Empty() || now.Empty() || end.H-mo.from.H < 1 || end.H-now.H < 0.1 {
		return 1
	}
	return clamp01((now.H - mo.from.H) / (end.H - mo.from.H))
}

// contentScale fits the sheet's contents to the panel's width on the way,
// keeping their proportions. What does not fit in height is cut off.
func (mo *infoSheetMotion) contentScale() float32 {
	end := mo.panel.LayoutBounds()
	if end.W <= 0 {
		return 1
	}
	return min(1, mo.panel.Bounds().W/end.W)
}

// place maps a box of the laid out panel to where it shows on the way.
func (mo *infoSheetMotion) place(r ui.Rect) ui.Rect {
	end, now, u := mo.panel.LayoutBounds(), mo.panel.Bounds(), mo.contentScale()
	return ui.Rect{X: now.X + (r.X-end.X)*u, Y: now.Y + (r.Y-end.Y)*u, W: r.W * u, H: r.H * u}
}

// local maps a box of the window into the panel's own coordinates, undoing
// its uneven scale.
func (mo *infoSheetMotion) local(r ui.Rect) ui.Rect {
	end, now := mo.panel.LayoutBounds(), mo.panel.Bounds()
	if now.W <= 0 || now.H <= 0 {
		return ui.Rect{}
	}
	sx, sy := end.W/now.W, end.H/now.H
	return ui.Rect{X: end.X + (r.X-now.X)*sx, Y: end.Y + (r.Y-now.Y)*sy, W: r.W * sx, H: r.H * sy}
}

// facePlace maps a box of the cell, from its top left corner, to where the
// panel carries it: the label leaves its place in the cell for the sheet's
// heading, which has the same corner and a larger type.
func (mo *infoSheetMotion) facePlace(r ui.Rect, k float32) ui.Rect {
	now, u := mo.panel.Bounds(), lerp(1, float32(fontHead)/fontBody*mo.contentScale(), k)
	return ui.Rect{X: now.X + 6*k + r.X*u, Y: now.Y + 10*k + r.Y*u, W: r.W * u, H: r.H * u}
}

func infoFaceAlpha(k float32) float32    { return 1 - kitEaseInOut(clamp01((k-0.12)/0.38)) }
func infoContentAlpha(k float32) float32 { return kitEaseInOut(clamp01((k - 0.25) / 0.45)) }

// content has the sheet's contents travel with the panel. The layer lasts
// only while it moves: at rest, glass inside needs the window behind it.
func (mo *infoSheetMotion) content(e ui.Element) ui.Element {
	if mo == nil {
		return e
	}
	if !mo.settled.Peek() {
		e.Effect(infoContentEffect{mo})
	}
	ui.Watch(mo.settled.Get, func(done, _ bool) {
		if done {
			e.Effect(nil)
		}
	})
	ui.OnCleanup(func() {
		if !*mo.open { // leaving, not rebuilt with new data
			e.Effect(infoContentEffect{mo})
		}
	})
	return e
}

// glass keeps a glass button in the contents looking the same in the moving
// layer, which has no backdrop to read, as over the panel.
func (mo *infoSheetMotion) glass(b ui.Element) ui.Element {
	if mo == nil {
		return b
	}
	surface := ui.Untrack(ui.Current().Theme).Surface
	moving := func() { onFlat(surface, func() { glassFace(b, style.Transparent) }) }
	if !mo.settled.Peek() {
		moving()
	}
	ui.Watch(mo.settled.Get, func(done, _ bool) {
		if done {
			glassFace(b, style.Transparent)
		}
	})
	ui.OnCleanup(func() {
		if !*mo.open {
			moving()
		}
	})
	return b
}

type infoContentEffect struct{ mo *infoSheetMotion }

func (infoContentEffect) EffectMargin() ui.Point { return ui.Point{} }

func (fx infoContentEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	mo := fx.mo
	k := mo.progress()
	if k < 1 {
		p.AnimationFrame()
	}
	alpha := infoContentAlpha(k)
	if alpha <= 0 {
		return
	}
	w, h := content.Size()
	s := p.Scale()
	r := ui.Rect{X: box.X - inset.X/s, Y: box.Y - inset.Y/s, W: float32(w) / s, H: float32(h) / s}
	if k < 1 {
		r = mo.local(mo.place(r))
	}
	p.Clip(mo.panel.LayoutBounds(), 0, func() {
		p.ImageRegion(content, ui.Rect{}, r, ui.ImageOptions{Tint: style.RGBA(255, 255, 255, alpha)})
	})
}

func infoSheetPose(from, to ui.Rect) style.Transform {
	return style.Transform{X: to.X - from.X + (to.W-from.W)/2, Y: to.Y - from.Y + (to.H-from.H)/2, ScaleX: to.W / from.W, ScaleY: to.H / from.H}
}

// Hold the source pixels in the moving layer only. The cell stays mounted
// for focus restoration, but its place in the strip is empty until the sheet closes.
type infoCellCapture struct {
	flights *bookmarkFlights
	snap    *ui.Canvas
	size    ui.Point
}

func (*infoCellCapture) EffectMargin() ui.Point { return ui.Point{} }

func (s *infoCellCapture) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, _ ui.Point) {
	if s.snap != nil || box.W <= 0 || box.H <= 0 {
		return
	}
	w, h := content.Size()
	s.size = ui.Point{X: box.W, Y: box.H}
	s.snap = ui.NewCanvas(w, h)
	s.snap.Draw(p, func(cp *ui.Painter) {
		bounds := ui.Rect{W: float32(w), H: float32(h)}
		draw := func() { cp.ImageRegion(content, ui.Rect{}, bounds, ui.ImageOptions{}) }
		if s.flights == nil || len(s.flights.items) == 0 || s.flights.hidden() {
			draw()
			return
		}
		// Keep moving images out of the one-frame snapshot of the label.
		var mask ui.Path
		rect := func(x, y, w, h float32) { mask.MoveTo(x, y).LineTo(x+w, y).LineTo(x+w, y+h).LineTo(x, y+h).Close() }
		rect(0, 0, bounds.W, bounds.H)
		cell := s.flights.origin.cell.Bounds()
		if cell.Empty() {
			draw()
			return
		}
		sx, sy := bounds.W/cell.W, bounds.H/cell.H
		for _, item := range s.flights.items {
			if _, _, moving := s.flights.position(item); !moving {
				continue
			}
			tile := item.preview.tile.Bounds().Intersect(cell)
			if !tile.Empty() {
				rect((tile.X-cell.X)*sx, (tile.Y-cell.Y)*sy, tile.W*sx, tile.H*sy)
			}
		}
		mask.FillRule(ui.EvenOdd)
		cp.ClipPath(&mask, draw)
	})
}

// takeCell carries the clicked cell's label, numbers and miniature chart
// inside the panel. The capture takes one paint, without another live copy of
// the cell's controls. It also keeps the cell out of the strip while the sheet
// is open. Cleanup runs as the sheet starts to leave.
func (mo *infoSheetMotion) takeCell() {
	src := mo.src
	mo.face = &infoCellCapture{flights: mo.flights}
	hovered := *src.hovered
	src.home.Jump(1) // Reopening can interrupt the return; capture the cell at full strength.
	src.cell.Effect(mo.face)
	ui.OnCleanup(func() {
		src.cell.Effect(nil)
		src.home.Jump(0)
		src.home.Set(1)
	})
	ui.Box().IgnoreInput(true).AccessHidden(true).Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0)).Draw(func(p *ui.Painter, r ui.Rect) {
		k := mo.progress()
		if k >= 1 {
			return
		}
		p.AnimationFrame()
		// Keep text on the page underneath from showing through while the
		// panel has little of its own to show.
		p.Fill(r, p.Theme().Surface.Alpha(clamp01(k/0.12)*(1-infoContentAlpha(k))), sheetR)
		if hovered && *mo.open { // the cell's highlight melts into the surface
			p.Fill(r, kitTokens().SurfaceHover.Alpha(1-clamp01(k/0.3)), sheetR)
		}
		alpha := infoFaceAlpha(k)
		if mo.face.snap == nil || alpha <= 0 {
			return
		}
		to := mo.local(mo.facePlace(ui.Rect{W: mo.face.size.X, H: mo.face.size.Y}, k))
		p.Clip(r, 0, func() {
			p.ImageRegion(mo.face.snap.Bitmap(), ui.Rect{}, to, ui.ImageOptions{Tint: style.RGBA(255, 255, 255, alpha)})
		})
	})
}

// Only loaded thumbnails in the clicked strip can supply a starting frame.
type bookmarkPageID struct {
	manga         *detail
	chapter, page int
}

func (bm detailPageMark) previewID() bookmarkPageID {
	return bookmarkPageID{bm.manga, bm.chID, bm.page}
}

type bookmarkPreview struct {
	tile ui.Element
	bmp  *ui.Bitmap
}
type bookmarkPreviews map[bookmarkPageID]bookmarkPreview

type bookmarkFlight struct {
	preview         bookmarkPreview
	frame, viewport ui.Element
}
type bookmarkFlights struct {
	origin infoOrigin
	motion *infoSheetMotion
	items  []*bookmarkFlight
	hidden func() bool
}

// Use the panel's actual scale in both directions, including a close during entry.
// The backdrop paints above the scroll clip and outside the panel's nonuniform scale.
func (a *app) bookmarkFlights(d *detail, back ui.Element) *bookmarkFlights {
	src := d.strip.origin
	if src.previews == nil || src.open != &d.bookmarksSheet || kitPrefs().ReduceMotion {
		return nil
	}
	f := &bookmarkFlights{origin: src, hidden: func() bool { return a.nsfwBlurred(d.m) }}
	back.DrawOver(func(p *ui.Painter, _ ui.Rect) {
		if f.hidden() || f.motion == nil {
			return
		}
		p.Clip(f.motion.panel.Bounds(), 0, func() {
			for _, item := range f.items {
				if r, k, ok := f.position(item); ok {
					p.Clip(r, lerp(radiusSM-2, radiusMD, k), func() { p.Image(item.preview.bmp, r, ui.Cover) })
				}
			}
		})
	})
	return f
}

func (f *bookmarkFlights) position(item *bookmarkFlight) (ui.Rect, float32, bool) {
	if !f.origin.cell.Valid() || !item.preview.tile.Valid() || !item.frame.Valid() {
		return ui.Rect{}, 0, false
	}
	src, to := item.preview.tile.Bounds(), item.frame.LayoutBounds()
	view := item.viewport.LayoutBounds()
	start := f.origin.cell.Bounds()
	if f.motion == nil || src.Empty() || to.Empty() || !view.Contains(to.Center()) || !start.Contains(src.Center()) {
		return ui.Rect{}, 0, false
	}
	k := f.motion.progress()
	// The page leaves with the cell's other pages, and meets its card's frame
	// by the time the cards show.
	src.X, src.Y = src.X-start.X, src.Y-start.Y
	u := kitEaseInOut(clamp01(k / 0.7))
	return lerpRect(f.motion.facePlace(src, k), f.motion.place(to), u), u, k < 1
}

func (a *app) bookmarkPanelImage(d *detail, f *bookmarkFlights, bm detailPageMark, frame, viewport ui.Element, bmp *ui.Bitmap) ui.Element {
	if f == nil {
		return ui.Image(bmp).Fit(ui.Cover).Element
	}
	id := bm.previewID()
	src := (*f.origin.previews)[id]
	if src.bmp != bmp || !src.tile.Valid() {
		return ui.Image(bmp).Fit(ui.Cover).Element
	}
	item := &bookmarkFlight{src, frame, viewport}
	f.items = append(f.items, item)
	ui.OnCleanup(func() {
		// The exiting layer still paints after the bindings have been disposed.
		if !d.bookmarksSheet {
			return
		}
		f.items = slices.DeleteFunc(f.items, func(it *bookmarkFlight) bool { return it == item })
	})
	return ui.Box().Draw(func(p *ui.Painter, r ui.Rect) {
		if _, _, moving := f.position(item); !moving || f.hidden() {
			p.Image(bmp, r, ui.Cover)
		}
	})
}
