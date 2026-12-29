package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The enlarged cover is the cover of the page, moved and grown. One picture, drawn above the page and below the dialog's
// controls, makes the whole way in both directions, so nothing is handed over while the dialog opens and closes, and a
// reversal goes on from where the picture is. The cover on the page stays hidden until the picture is back on it.
// Near the page the picture passes under the floating bar and the top fade, as covers in flight do (see topPass).

var coverZoomAnim = ui.Animation{Duration: flightDuration, Ease: flightEase}

const coverZoomDim = 0.72

var coverZoomShadow = coverShadow{30, 80, 0.5}

// zoomFlight is a picture of the page that enlarges to the middle of the window and goes back.
type zoomFlight struct {
	open    func() bool
	covered func() bool // Whether the picture on the page may lie partly under the floating bar, and so has to pass under it.
	away    func(bool)  // Told when the page is to hide its own picture, and when to show it again.
	view    *latestView // Kept with what away changes.
	closed  func()      // Called once the picture is back.
	from    func() (r ui.Rect, radius float32, sh coverShadow)
	body    func()
	posed   func(r ui.Rect, p float32) // Optional: told where the picture is drawn, and how far it is on its way.
	dimmed  func() bool                // Optional: whether the page is under the full scrim already, as the picture comes from elsewhere.
	fresh   bool                       // Made to open, so it starts on the page even though open already holds.
}

func (a *app) coverZoomPicture(d *detail, big ui.Reader[ui.Rect]) {
	t := ui.Untrack(ui.Current().Theme)
	a.zoomPicture(zoomFlight{
		open:    live(func() bool { return d.zoom }),
		covered: func() bool { return ui.Untrack(d.list.state().Y) > 0 },
		away:    func(v bool) { d.coverAway = v },
		view:    &d.coverZoom,
		closed:  func() { d.full = nil },
		from: func() (ui.Rect, float32, coverShadow) {
			r := d.heroEl.Bounds()
			return r, coverR * r.W / coverW, heroShadow(t)
		},
		body: func() {
			img := ui.Image(live(func() ui.ImageSource {
				if d.full != nil {
					return d.full
				}
				return a.cover(d.m)
			})).Fit(ui.Cover)
			a.nsfwImage(img.Element, d.m, true).Style(style.Width(style.Fill), style.Height(style.Fill))
		},
	}, big)
}

// zoomPicture draws the scrim and the picture. Call it before openDialog, to be below the dialog. big is where the
// dialog has room for the picture.
func (a *app) zoomPicture(f zoomFlight, big ui.Reader[ui.Rect]) {
	open := f.open
	k := ui.NewAnimated(boolF(ui.Untrack(open)), coverZoomAnim)
	if f.fresh && !kitPrefs().ReduceMotion {
		k = ui.NewAnimated(0, coverZoomAnim)
		k.Set(1)
	}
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
			f.closed()
		}
	})
	away := func() bool {
		return up.Get() && !kitPrefs().ReduceMotion
	}
	f.away(ui.Untrack(away))
	ui.Watch(away, func(v, _ bool) {
		f.away(v)
		touch()
	})
	f.view.onCleanup(func() { f.away(false) })

	dimmed := func() bool { return f.dimmed != nil && f.dimmed() }
	pose := func() (r ui.Rect, radius float32, sh coverShadow, alpha, p float32) {
		p, r = clamp01(k.Get()), big.Get()
		if r.W <= 0 { // The dialog is not laid out yet. The page hides its own picture already, so hold its place.
			if r, _, _ = f.from(); r.W <= 0 {
				return r, 0, coverShadow{}, 0, 0
			}
			p = 0
		}
		radius, sh, alpha = coverR, coverZoomShadow, 1
		if p < 1 {
			if from, fromR, fromSh := f.from(); from.W > 0 {
				r, radius, sh = lerpRect(from, r, p), lerp(fromR, coverR, p), fromSh.mix(coverZoomShadow, p)
			} else {
				alpha = p
			}
		}
		return r, radius, sh, alpha, p
	}
	// over is how far the picture is above the floating bar and the top fade.
	over := func() float32 {
		if !f.covered() || dimmed() || kitPrefs().ReduceMotion {
			return 1
		}
		from, _, _ := f.from()
		if from.W <= 0 || from.Y >= topBlurH {
			return 1
		}
		r, _, _, alpha, p := pose()
		if alpha < 1 || r.W <= 0 || r.Y >= topBlurH {
			return 1
		}
		return topPassOver(p)
	}
	picture := func(masked bool) {
		pic := ui.Box().IgnoreInput(true).AccessHidden(true).Style(
			style.Position(style.Absolute), style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				r, radius, sh, alpha, p := pose()
				if r.W <= 0 {
					return style.Opacity(0)
				}
				if f.posed != nil {
					f.posed(r, p)
				}
				return style.Of(
					style.Left(r.X), style.Top(r.Y), style.Width(r.W), style.Height(r.H),
					style.Radius(radius), style.Opacity(alpha), sh.attr(),
				)
			}),
		)
		if masked {
			ui.Effect(func() {
				// Always read pose() so this effect stays reactive even when over() short-circuits.
				r, _, sh, alpha, _ := pose()
				if over() >= 1 || r.W <= 0 || alpha <= 0 || sh.alpha <= 0 {
					pic.Effect(nil)
					return
				}
				blur := max(sh.blur, 0)
				e := 1.5*blur + 1
				y := sh.y
				if y < 0 {
					y = -y
				}
				pic.Effect(flatten{margin: ui.Point{X: e, Y: y + e}})
			})
		}
		pic.Children(f.body)
	}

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
				style.Background(func() style.Color {
					p := clamp01(k.Get())
					if dimmed() {
						p = 1
					}
					return style.RGBA(0, 0, 0, coverZoomDim*p)
				}),
			)
			a.passTop(over, picture)
		})
	})
}
