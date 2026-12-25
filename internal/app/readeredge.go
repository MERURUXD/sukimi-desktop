package app

import (
	"math"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// edgeHint describes a paged swipe past the loaded pages, where no neighboring screen shows what comes next.
type edgeHint struct {
	side     int // 1 when the gap opens on the left or top, -1 on the right or bottom.
	vertical bool
	back     bool
	to       step // Empty before the first chapter.
	// enters is false when letting go stays on this chapter and offers Continue Reading instead (auto-advance off).
	enters bool
}

// edgeHintNow follows turn: it names a chapter only where letting go would act on it. Waiting, choosing, and unconfirmed ends
// say nothing here, because the capsule explains them after the turn.
func (r *reader) edgeHintNow() (edgeHint, bool) {
	s := &r.swipe
	if !s.following() || s.drag == 0 || r.end != nil {
		return edgeHint{}, false
	}
	vertical := s.vertical()
	if _, ok := r.neighbor(s.drag, vertical); ok {
		return edgeHint{}, false
	}
	delta := r.revealed(s.drag, vertical)
	h := edgeHint{side: int(sign(s.drag)), vertical: vertical, back: delta < 0}
	t := r.target(delta, r.cfg.autoNext())
	switch {
	case t.past < 0:
		prev, ok := r.before(r.path[0])
		if !ok {
			return h, r.rt == nil // A multi-source route can lack a way back without this being the first chapter.
		}
		h.to, h.enters = prev, true
		return h, true
	case t.held:
		h.to = r.path[slices.Index(r.path, r.here())+1]
	case t.past > 0 && r.seesEnd():
		o := r.onward(r.path[len(r.path)-1])
		if o.kind != onGo {
			return edgeHint{}, false
		}
		h.to = o.to
	default:
		return edgeHint{}, false
	}
	h.enters = r.cfg.autoNext() || r.cross.kind == crossHeld
	return h, true
}

// edgeArmed reports whether letting go at this distance changes chapters. A quick flick can still turn before it.
func (r *reader) edgeArmed(h edgeHint) bool {
	return h.enters && r.swipeTurn(r.swipe.drag, 0, h.vertical) != 0
}

const (
	edgeHintH     = 44
	edgeHintInset = 14
	edgeHintNameW = 200
)

// edgeHintView slides a capsule in from the edge the page is pulled away from. shift is the page's visual offset.
func (a *app) edgeHintView(shift func() float32) {
	r := a.reader
	// Keep the last hint and whether it was armed, so the capsule leaves with the contents it had at release.
	var last edgeHint
	var ready bool
	held := ui.NewMemo(live(func() edgeHint {
		if h, ok := r.edgeHintNow(); ok {
			last = h
		}
		return last
	}))
	armed := ui.NewMemo(live(func() bool {
		if r.swipe.following() {
			h, ok := r.edgeHintNow()
			ready = ok && r.edgeArmed(h)
		}
		return ready
	}))
	ui.Show(live(func() bool { _, ok := r.edgeHintNow(); return ok }), func() {
		ui.DynamicOn(held.Get, func(h edgeHint) { a.edgeHintCapsule(h, shift, armed.Get) })
	})
}

// edgeHintCapsule is one glass capsule: a chevron on the outer side and the chapter's name. The whole capsule fills with the cover's accent once letting go enters it.
func (a *app) edgeHintCapsule(h edgeHint, shift func() float32, armed func() bool) {
	c := ui.Current()
	r := a.reader
	accent, on := coverAccent(r.d.m, ui.Untrack(c.Theme))
	reduce := kitPrefs().ReduceMotion
	fill := ui.NewAnimated(0, ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true})
	pop := ui.NewAnimated(1, ui.Bouncy)
	ui.Effect(func() {
		if armed() {
			fill.Set(1)
			pop.Set(1.08)
		} else {
			fill.Set(0)
			pop.Set(1)
		}
	})

	// The filled copy repeats the content in the accent's ink, so both must lay out alike.
	content := func(ink, text style.Color) {
		if h.to.d == nil {
			ui.Text(locales.In(c.Locale()).ReaderFirstChapter()).Style(style.FontSize(fontBody), style.TextColor(ink), style.SingleLine(true))
			return
		}
		icon := iconChevronRight
		if h.side > 0 {
			icon = iconBack
		}
		chevron := func() {
			el := animIcon(icon, 20, iconAnimOpts{Color: ink, Disabled: true})
			if h.vertical {
				el.Style(style.Rotate(90))
			}
		}
		name := func() {
			ui.Text(h.to.chapter().name).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(text), style.SingleLine(true), style.MaxWidth(edgeHintNameW))
		}
		if h.side > 0 || h.vertical {
			chevron()
			name()
			return
		}
		name()
		chevron()
	}
	pad := style.Padding(0, 16)
	if h.to.d != nil {
		pad = style.Padding(0, 16, 0, 11) // The chevron's own margin makes up the difference.
		if h.side < 0 && !h.vertical {
			pad = style.Padding(0, 11, 0, 16)
		}
	}
	layout := style.Of(style.Height(edgeHintH), pad, style.Gap(5), style.Radius(edgeHintH/2), style.Align(style.Center))

	// Center along the edge the page leaves.
	var place style.Attr
	switch {
	case h.vertical && h.side > 0:
		place = style.Of(style.Left(0), style.Right(0), style.Align(style.Center), style.Top(edgeHintInset))
	case h.vertical:
		place = style.Of(style.Left(0), style.Right(0), style.Align(style.Center), style.Bottom(func() float32 { return a.bottomFloor() + edgeHintInset }))
	case h.side > 0:
		place = style.Of(style.Top(0), style.Bottom(0), style.Justify(style.Center), style.Left(edgeHintInset))
	default:
		place = style.Of(style.Top(0), style.Bottom(0), style.Justify(style.Center), style.Right(edgeHintInset))
	}
	ui.Column().Key("edgeHint").IgnoreInput(true).AccessHidden(true).Style(
		style.Position(style.Absolute), place,
		style.Enter(style.Opacity(0)), style.Exit(style.Opacity(0)),
		ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 150 * time.Millisecond}}),
	).Children(func() {
		capsule := navGlass(ui.Row())
		size := capsule.Size()
		capsule.Style(
			layout,
			ui.LivePose(func() style.Transform {
				if reduce {
					return style.Transform{}
				}
				k := pop.Get()
				extent := size.Get().Width
				if h.vertical {
					extent = size.Get().Height
				}
				// Come in with the page and rest at the inset once the gap is wide enough.
				out := min(float32(math.Abs(float64(shift())))-extent-edgeHintInset, 0) * float32(h.side)
				if h.vertical {
					return style.Transform{Y: out, ScaleX: k, ScaleY: k}
				}
				return style.Transform{X: out, ScaleX: k, ScaleY: k}
			}),
		)
		capsule.Children(func() {
			content(glassMuted(), ui.Untrack(c.Theme).Text)
			if h.enters {
				ui.Row().Style(
					layout, style.Position(style.Absolute), style.Left(-1), style.Top(-1), style.Width(func() float32 { return size.Get().Width }),
					style.Background(accent), ui.LiveOpacity(fill),
				).Children(func() { content(on, on) })
			}
		})
	})
}
