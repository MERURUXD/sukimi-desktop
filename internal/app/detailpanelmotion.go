package app

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A cell can be rebuilt in a different layout while its sheet is up.
// Identify the exact instance, never a different metric at the same index.
type infoOrigin struct {
	cell    ui.Element
	open    *bool
	mounted *ui.Signal[bool]
	home    *ui.Animated // opacity of the cell in the strip, fading back in as its sheet lands
}

func (d *detail) bindInfoCell(cell ui.Element, open *bool) {
	src := infoOrigin{cell, open, ui.NewSignal(true), ui.NewAnimated(1, infoCellReturn)}
	cell.Style(ui.LiveOpacity(src.home), ui.Animate(&ui.Transition{Match: src})).OnClick(act(func() {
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

var (
	infoSheetMove = ui.Animation{Duration: 340 * time.Millisecond, Ease: flightEase}
	// The sheet leaves over 260 ms. The cell waits until it is nearly home, so the two never read as separate copies.
	infoCellReturn = ui.Animation{Delay: 120 * time.Millisecond, Duration: 160 * time.Millisecond, Ease: kitEaseInOut}
)

// Match takes the actual cell bounds from the frame before the dialog
// mounts. The modal keeps its normal layout, focus scope and exit lifetime.
func (d *detail) infoSheetEnter(open *bool, back, panel ui.Element, dim float32) style.Attr {
	src := d.strip.origin
	if kitPrefs().ReduceMotion || src.open != open || !src.cell.Valid() {
		sheetEnter(back, panel, dim)
		return style.Of()
	}
	size := panel.Size()
	win := ui.Current().Size()
	back.Style(style.Background(style.RGBA(0, 0, 0, dim)),
		style.Enter(style.Opacity(0)), style.Exit(style.Opacity(0)),
		ui.Animate(&ui.Transition{Opacity: true, Animation: popInFade, ExitDuration: 260 * time.Millisecond, ExitEase: ui.Linear}))
	panel.Style(ui.Animate(&ui.Transition{Match: src, ScaleContent: true, Pose: true, Opacity: true, Animation: infoSheetMove, ExitDuration: 260 * time.Millisecond, ExitEase: kitEaseInOut}),
		style.Dynamic(func() style.Attr {
			win.Get()
			s := size.Get()
			from, to := panel.LayoutBounds(), src.cell.Bounds()
			if !src.mounted.Get() || s.Width <= 0 || s.Height <= 0 || from.W <= 0 || from.H <= 0 || to.W <= 0 || to.H <= 0 {
				return style.Exit(style.Opacity(0))
			}
			return style.Exit(style.Pose(infoSheetPose(from, to)))
		}))
	fade := ui.NewAnimated(0, ui.Animation{Delay: 60 * time.Millisecond, Duration: 145 * time.Millisecond, Ease: kitEaseInOut})
	ui.OnFrame(func(ui.Frame) bool { fade.Set(1); return false })
	// Keep text on the underlying page from showing through the expanding
	// surface. Reveal the resting glass only as the content comes in.
	ui.Box().IgnoreInput(true).AccessHidden(true).Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Radius(sheetR),
		style.Background(style.Palette.Surface), ui.LiveOpacity(func() float32 { return 1 - fade.Get() }))
	infoCellFace(src, panel, fade)
	return ui.LiveOpacity(fade)
}

func infoSheetPose(from, to ui.Rect) style.Transform {
	return style.Transform{X: to.X - from.X + (to.W-from.W)/2, Y: to.Y - from.Y + (to.H-from.H)/2, ScaleX: to.W / from.W, ScaleY: to.H / from.H}
}

// Hold the source pixels in the moving layer only. The cell stays mounted
// for focus restoration, but its place in the strip is empty until the sheet closes.
type infoCellCapture struct {
	snap *ui.Canvas
	size ui.Point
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
		cp.ImageRegion(content, ui.Rect{}, ui.Rect{W: float32(w), H: float32(h)}, ui.ImageOptions{})
	})
}

// Carry the actual label, numbers and miniature chart together. Capture just
// the clicked cell for one paint, without another live copy of its controls.
// The effect paints nothing, so it also keeps the cell out of the strip while
// the sheet is open. Cleanup runs as the sheet starts to leave.
func infoCellFace(src infoOrigin, panel ui.Element, fade *ui.Animated) {
	shot := &infoCellCapture{}
	src.home.Jump(1) // Reopening can interrupt the return; capture the cell at full strength.
	src.cell.Effect(shot)
	ui.OnCleanup(func() {
		src.cell.Effect(nil)
		src.home.Jump(0)
		src.home.Set(1)
	})
	ui.Show(func() bool { return fade.Get() < 1 }, func() {
		ui.Box().IgnoreInput(true).AccessHidden(true).Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0),
			ui.LiveOpacity(func() float32 { return 1 - fade.Get() })).Draw(func(p *ui.Painter, r ui.Rect) {
			if shot.snap == nil {
				return
			}
			// Undo the different horizontal and vertical scales of the expanding
			// panel so that the contents keep their original proportions.
			b := panel.Bounds()
			if b.W <= 0 || b.H <= 0 {
				return
			}
			scale := min(1, b.W/shot.size.X, b.H/shot.size.Y)
			w, h := shot.size.X*scale*r.W/b.W, shot.size.Y*scale*r.H/b.H
			p.ImageRegion(shot.snap.Bitmap(), ui.Rect{}, ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + (r.H-h)/2, W: w, H: h}, ui.ImageOptions{})
			p.AnimationFrame()
		})
	})
}
