package app

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Avoid MyGo Transition Match here: later cells would occlude the cover flying back to the library.
// Draw the moving cover above content but below navigation glass, hiding the original during flight. Use web-app parameters.

const (
	flightDuration = 450 * time.Millisecond
	riseDuration   = 400 * time.Millisecond
)

var flightEase = ui.CubicBezier(0.2, 0, 0, 1)

// to is zero until the destination has been laid out. Hold the cover at from until then.
type flight struct {
	m        *manga
	from, to ui.Rect
	toEl     ui.Element // Destination cover; read its bounds after layout, during paint, because the destination page is newly built.
	toDetail bool
	start    time.Time
	// Source and destination sections; their detail views live under the same section. Empty means Library. slot distinguishes instances of a title.
	section, slot string
	cellR         float32
	// Shadow at the cell endpoint when hover lifts it. The hero endpoint uses heroShadow.
	cellShadow coverShadow
	shadowOf   func() coverShadow // Destination cell shadow, sampled with its bounds at paint time.
	// lost is set when the destination cell is torn down and no other cell replaces it, as when a reload takes the work off the list.
	lost bool
}

type feedFlight struct {
	slot string
	from ui.Rect
	r    float32
	sh   coverShadow
}

// coverShadow is a black cast shadow. Interpolate the actual shadows at both ends for a seamless handoff.
type coverShadow struct{ y, blur, alpha float32 }

func heroShadow(t *ui.Theme) coverShadow { return coverShadow{14, 34, pickAlpha(t.Dark, 0.5, 0.22)} }

var liftShadow = coverShadow{10, 24, 0.25}

func (s coverShadow) attr() style.Attr {
	if s.alpha <= 0 {
		return style.Of()
	}
	return style.Shadow(style.BoxShadow{X: 0, Y: s.y, Blur: s.blur, Color: style.RGBA(0, 0, 0, s.alpha)})
}

func (s coverShadow) on(e ui.Element) ui.Element {
	if s.alpha <= 0 {
		return e
	}
	return e.Style(s.attr())
}

func (s coverShadow) mix(o coverShadow, k float32) coverShadow {
	return coverShadow{lerp(s.y, o.y, k), lerp(s.blur, o.blur, k), lerp(s.alpha, o.alpha, k)}
}

// Match the web app's spring-fast motion, 350 ms with little overshoot.
var liftSpring = webSpring(350*time.Millisecond, 0.04)

type liftKey struct{}

// liftCover springs a hovered cover upward with its shadow. Its return function reads the visible shadow for flight matching.
func liftCover(cover ui.Element, on func() bool) func() coverShadow {
	k := ui.NewAnimated(float32(b2i(ui.Untrack(on))), liftSpring)
	ui.Watch(on, func(v, _ bool) { k.Set(float32(b2i(v))) })
	cover.Style(
		style.Y(func() float32 { return -3 * k.Get() }),
		style.Dynamic(func() style.Attr {
			v := min(max(k.Get(), 0), 1)
			if v <= 0.002 {
				return style.Of()
			}
			return coverShadow{}.mix(liftShadow, v).attr()
		}),
	)
	return func() coverShadow {
		v := min(max(k.Peek(), 0), 1)
		if v <= 0.002 {
			return coverShadow{}
		}
		return coverShadow{}.mix(liftShadow, v)
	}
}

// Match endpoints by entry ID, since a multi-source work card and the detail it opens can be different objects for the same entry.
// sh supplies the destination's current lifted shadow. Pass nil for an unlifted cell; details use heroShadow.
func (a *app) flyingTo(m *manga, toDetail bool, slot string, cover ui.Element, sh func() coverShadow) {
	f := a.flight
	if f == nil || a.reduceMotion || f.m.id != m.id || f.toDetail != toDetail || !toDetail && f.slot != slot {
		return
	}
	f.toEl = cover
	if !toDetail {
		f.cellShadow, f.shadowOf, f.lost = coverShadow{}, sh, false
		// A rebuilt cell registers again in the same frame, clearing this.
		ui.OnCleanup(func() {
			if f.toEl == cover {
				f.lost = true
			}
		})
	}
	// Reveal the endpoint after landing even if its caller is not rebuilt.
	cover.Style(style.When(live(func() bool { return a.flight == f }), style.Opacity(0)))
}

func (a *app) flightView() {
	c := ui.Current()
	ui.DynamicOn(live(func() *flight { return a.flight }), func(f *flight) {
		if f == nil {
			return
		}
		if f.start.IsZero() {
			f.start = c.Now()
		}
		home := f.section
		if home == "" {
			home = sectionLib
		}
		reduce := kitPrefs().ReduceMotion
		prog := ui.NewSignal(float32(0))
		// left fades the cover out where it is once it has nowhere to land.
		left := ui.NewSignal(float32(1))
		var lostAt time.Time
		// Retire a flight even if it never rendered, or the destination can remain hidden.
		ui.OnFrame(func(fr ui.Frame) bool {
			if a.flight != f {
				return false
			}
			elapsed := fr.Now.Sub(f.start)
			if f.lost && f.to.W > 0 && lostAt.IsZero() {
				lostAt = fr.Now
			}
			if !lostAt.IsZero() {
				v := 1 - clamp01(float32(fr.Now.Sub(lostAt))/float32(coverGoFor))
				left.Set(kitEaseOut(v))
				if v > 0 && !reduce && a.section == home {
					return true
				}
				a.flight = nil
				touch()
				return false
			}
			// Paint one frame exactly at the destination before restoring the real cover. The prior frame can still be a fraction of a pixel away;
			// combining that final step and the handoff can jump a full pixel when edge rounding changes.
			done := reduce || a.section != home || elapsed >= flightDuration && prog.Peek() == 1
			if done {
				a.flight = nil
				touch()
				return false
			}
			prog.Set(flightEase(clamp01(float32(elapsed) / float32(flightDuration))))
			return true
		})
		if reduce || f.from.W == 0 {
			return
		}
		t := ui.Untrack(c.Theme)
		cellR := f.cellR
		if cellR == 0 {
			cellR = coverR
		}
		fromR, toR := float32(coverR), cellR
		if f.toDetail {
			fromR, toR = toR, fromR
		}
		shadows := func() (from, to coverShadow) {
			if f.toDetail {
				return f.cellShadow, heroShadow(t)
			}
			return heroShadow(t), f.cellShadow
		}
		box := ui.Box().IgnoreInput(true).Style(
			style.Position(style.Absolute), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
			style.Dynamic(func() style.Attr {
				k := prog.Get()
				fromSh, toSh := shadows()
				r, radius, sh, alpha := f.from, fromR, fromSh, float32(1)
				switch {
				case f.to.W > 0:
					r = lerpRect(f.from, f.to, k)
					radius = lerp(fromR, toR, k)
					sh = fromSh.mix(toSh, k)
				case !f.toDetail:
					alpha = 1 - k
				}
				gone := left.Get()
				return style.Of(
					style.Left(r.X), style.Top(r.Y), style.Width(r.W), style.Height(r.H),
					style.Radius(radius), style.Opacity(alpha*gone), style.Scale(coverSmall+(1-coverSmall)*gone), sh.attr(),
				)
			}),
		)
		box.Draw(func(*ui.Painter, ui.Rect) {
			if b := f.toEl.Bounds(); b.W > 0 {
				f.to = b
			}
			if f.shadowOf != nil {
				f.cellShadow = f.shadowOf()
			}
		})
		if f.toDetail {
			box.Children(func() { a.flightImage(f.m, a.nsfwBlurLevel(f.m, nil)) })
		} else {
			box.Children(func() { a.flightArt(box, f.m) })
		}
	})
}

// flightArt draws m's cover in box, on its way to a cell. It leaves out the fill as the settled cover it lands on does,
// or its corners change on landing.
func (a *app) flightArt(box ui.Element, m *manga) {
	blur, opaque := a.nsfwBlurLevel(m, nil), a.coverOpaque(m)
	box.Style(style.When(func() bool { return opaque() && blur.Get() <= 0 }, style.Background(style.Transparent)))
	a.flightImage(m, blur)
}

func (a *app) flightImage(m *manga, blur *ui.Animated) {
	ui.Show(live(func() bool { return a.cover(m) != nil }), func() {
		img := ui.Image(live(func() ui.ImageSource { return m.image })).Fit(ui.Cover)
		nsfwBlurred(img.Element, blur).Style(style.Width(style.Fill), style.Height(style.Fill))
	})
}

func lerp(a, b, k float32) float32 { return a + (b-a)*k }

func lerpRect(a, b ui.Rect, k float32) ui.Rect {
	return ui.Rect{X: lerp(a.X, b.X, k), Y: lerp(a.Y, b.Y, k), W: lerp(a.W, b.W, k), H: lerp(a.H, b.H, k)}
}

// Only animate during a short window after since+delay; items scrolled into view later, such as further chapters, appear settled.
func rise(e ui.Element, since time.Time, delay time.Duration, dy float32) {
	if since.IsZero() || kitPrefs().ReduceMotion {
		return
	}
	c := ui.Current()
	if c.Now().Sub(since)-delay >= riseDuration {
		return
	}
	v := ui.NewSignal(float32(0))
	ui.OnFrame(func(fr ui.Frame) bool {
		k := float32(fr.Now.Sub(since)-delay) / float32(riseDuration)
		if k >= 1 {
			v.Set(1)
			return false
		}
		v.Set(flightEase(max(k, 0)))
		return true
	})
	e.Style(style.Opacity(v.Get))
	if dy != 0 {
		e.Style(style.Y(func() float32 { return dy * (1 - v.Get()) }))
	}
}

func riseProgress(since time.Time, delay time.Duration) float32 {
	c := ui.Current()
	k := float32(c.Now().Sub(since)-delay) / float32(riseDuration)
	if since.IsZero() || k >= 1 || kitPrefs().ReduceMotion {
		return 1
	}
	return flightEase(max(k, 0))
}
