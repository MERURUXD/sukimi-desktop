package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The enlarged cover is the cover of the page, moved and grown. One picture, drawn above the page and below the dialog's
// controls, makes the whole way in both directions, so nothing is handed over while the dialog opens and closes, and a
// reversal goes on from where the picture is. The cover on the page stays hidden until the picture is back on it.

var coverZoomAnim = ui.Animation{Duration: flightDuration, Ease: flightEase}

const (
	coverZoomDim = 0.72
	// coverZoomEdge is the part of the way next to the page over which a cover scrolled partly under the floating bar and the
	// top fade changes places with the picture, which is drawn above both. The two are nearly in the same place there.
	coverZoomEdge = 0.04
)

var coverZoomShadow = coverShadow{30, 80, 0.5}

// coverZoomPicture draws the scrim and the picture. Call it before openDialog, to be below the dialog. big is where the
// dialog has room for the picture.
func (a *app) coverZoomPicture(d *detail, big ui.Reader[ui.Rect]) {
	t := ui.Untrack(ui.Current().Theme)
	open := live(func() bool { return d.zoom })
	k := ui.NewAnimated(boolF(ui.Untrack(open)), coverZoomAnim)
	up := ui.NewSignal(ui.Untrack(open))
	ui.Watch(open, func(v, _ bool) {
		if v {
			up.Set(true)
		}
		if kitPrefs().ReduceMotion {
			k.Jump(boolF(v))
		} else {
			k.Set(boolF(v))
		}
	})
	ui.Watch(up.Get, func(v, _ bool) {
		if !v {
			d.full = nil
		}
	})
	covered := func() bool { return ui.Untrack(d.list.state().Y) > 0 }
	away := func() bool {
		return up.Get() && !kitPrefs().ReduceMotion && (k.Get() > coverZoomEdge || !covered())
	}
	d.coverAway = ui.Untrack(away)
	ui.Watch(away, func(v, _ bool) {
		d.coverAway = v
		touch()
	})
	ui.OnCleanup(func() { d.coverAway = false })

	// The overlay is there before the dialog opens, though empty: layers stack in the order they are made, and one made
	// as the dialog opens could end up dimming its controls.
	ui.Overlay(func() {
		ui.Show(up.Get, func() {
			// Paint one frame exactly on the page's cover before showing that again, as flight does.
			ui.Show(func() bool { return !open() && k.Get() <= 0 }, func() {
				painted := kitPrefs().ReduceMotion
				ui.OnFrame(func(ui.Frame) bool {
					if painted {
						up.Set(false)
						return false
					}
					painted = true
					return true
				})
			})
			ui.Box().IgnoreInput(true).AccessHidden(true).Style(
				style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(style.Fill), style.Height(style.Fill),
				style.Background(func() style.Color { return style.RGBA(0, 0, 0, coverZoomDim*clamp01(k.Get())) }),
			)
			box := ui.Box().IgnoreInput(true).AccessHidden(true).Style(
				style.Position(style.Absolute), style.Overflow(style.Clip),
				style.Dynamic(func() style.Attr {
					p, to := clamp01(k.Get()), big.Get()
					if to.W <= 0 && p > 0 {
						return style.Opacity(0)
					}
					r, radius, sh, alpha := to, float32(coverR), coverZoomShadow, float32(1)
					if from := d.heroEl.Bounds(); p < 1 {
						if from.W > 0 {
							r = lerpRect(from, to, p)
							radius = lerp(coverR*from.W/coverW, coverR, p)
							sh = heroShadow(t).mix(coverZoomShadow, p)
							if covered() {
								alpha = clamp01(p / coverZoomEdge)
							}
						} else {
							alpha = p
						}
					}
					return style.Of(
						style.Left(r.X), style.Top(r.Y), style.Width(r.W), style.Height(r.H),
						style.Radius(radius), style.Opacity(alpha), sh.attr(),
					)
				}),
			)
			box.Children(func() {
				img := ui.Image(live(func() ui.ImageSource {
					if d.full != nil {
						return d.full
					}
					return a.cover(d.m)
				})).Fit(ui.Cover)
				a.nsfwImage(img.Element, d.m, true).Style(style.Width(style.Fill), style.Height(style.Fill))
			})
		})
	})
}
