package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The timings follow iOS bar search: the buttons beside go first, the capsule overshoots by about 3%,
// and its content sharpens on the way. Closing hides the content at once and brings the buttons back last.
var (
	expandOpen     = ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.25}}
	expandClose    = ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.05}}
	expandBodyIn   = ui.Animation{Duration: 150 * time.Millisecond, Delay: 60 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true}
	expandBodyOut  = ui.Animation{Duration: 60 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true}
	expandAsideIn  = ui.Animation{Duration: 130 * time.Millisecond, Delay: 110 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true}
	expandAsideOut = ui.Animation{Duration: 80 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true}
)

const (
	expandGap         = float32(8)
	expandBlur        = float32(6)
	expandBlurMin     = float32(0.5)
	expandBlurMinFade = float32(0.05)
)

// expandBlurRadius clips imperceptible sub-pixel blur and blur on nearly-invisible elements
// so mygo drops the offscreen blur layer instead of allocating and repainting it each frame.
func expandBlurRadius(v float32) float32 {
	a := clamp01(v)
	if a <= expandBlurMinFade {
		return 0
	}
	r := expandBlur * (1 - a)
	if r < expandBlurMin {
		return 0
	}
	return r
}

type expandBarOpts struct {
	Open func() bool
	Rest func() float32 // Width while closed.
	// Width is the least width while open. The capsule covers Beside, and grows to the left for what that lacks.
	Width  float32
	Face   func()
	Beside func() // Optional controls to the right, covered while open.
}

// expandBar is a glass capsule that opens sideways over the controls beside it.
// The controls keep their places: the bar is laid out from its right edge.
func expandBar(o expandBarOpts) (capsule ui.Element) {
	open := boolF(ui.Untrack(o.Open))
	grow := ui.NewAnimated(open, expandOpen)
	aside := ui.NewAnimated(1-open, expandAsideIn)
	rest := ui.AnimateTo(o.Rest, expandClose)
	reduce := kitPrefs().ReduceMotion
	ui.Watch(o.Open, func(on, _ bool) {
		v := boolF(on)
		switch {
		case reduce:
			grow.Jump(v)
			aside.Jump(1 - v)
		case on:
			grow.Animate(1, expandOpen)
			aside.Animate(0, expandAsideOut)
		default:
			grow.Animate(0, expandClose)
			aside.Animate(1, expandAsideIn)
		}
	})

	covered := func() float32 { return 0 } // Width of the controls beside, with the gap before them.
	bar := ui.Row().Style(s.Position(s.Relative), s.Height(ctrlH), s.NoShrink(true), s.Align(s.Center), s.Justify(s.End))
	bar.Children(func() {
		ui.Box().Key("slot").Style(s.Width(rest.Get), s.NoShrink(true))
		// Before the controls in the tree, for Tab to go from left to right, and above them on the screen.
		capsule = ui.Box().Key("capsule")
		if o.Beside != nil {
			// The keyboard still reaches the controls while open: the focus leaving the capsule is what closes it.
			side := ui.Row().Key("beside").AccessHidden(o.Open).Style(
				s.Gap(expandGap), s.Align(s.Center), s.NoShrink(true), s.Margin(0, 0, 0, expandGap),
				s.Opacity(func() float32 { return clamp01(aside.Get()) }),
				s.Blur(func() float32 { return expandBlurRadius(aside.Get()) }),
			)
			size := side.Size()
			covered = func() float32 { return size.Get().Width + expandGap }
			side.Children(o.Beside)
			// Takes the presses meant for the fading controls until the capsule is over them.
			ui.Box().Key("shield").KeepFocus().PassThrough(func() bool { return !o.Open() }).OnPress(func(bool) {}).
				Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0))
		}
		// The width of the controls is measured, so the closed capsule must not depend on it: it lags by a frame.
		// Past fully open the capsule swells on both sides, and the layout around it stays still.
		widen := func() float32 { return max(covered()+rest.Get(), o.Width) - rest.Get() }
		swell := func() float32 { return widen() * max(grow.Get()-1, 0) / 2 }
		capsule.Style(
			s.ZIndex(1), s.Position(s.Absolute), s.Top(0), s.Height(ctrlH), s.Radius(ctrlR),
			s.Left(func() float32 { return -swell() }),
			s.Width(func() float32 { return rest.Get() + widen()*max(grow.Get(), 0) }),
		)
		// The hover wash suits a button. On a field it would dull the glass to the color of the page.
		calm := ui.NewMemo(func() bool { return o.Open() || grow.Get() > 0.01 })
		capsule.Material(liquid{interactive: true, role: glassClear, ground: flatGround, calm: calm}).
			Style(s.BorderWidth(1), s.BorderColor(s.Transparent)).Children(o.Face)
		ui.Watch(calm.Get, func(_, _ bool) { capsule.Repaint() })
	})
	bar.Style(s.MinWidth(func() float32 {
		closed := rest.Get() + covered()
		if closed >= o.Width {
			return closed
		}
		return lerp(closed, o.Width, clamp01(grow.Get()))
	}))
	return capsule
}

const (
	searchOpenW = float32(220)
	searchRestW = float32(128) // Closed with a query, which stays readable beside the usable controls.
	searchGlyph = float32(15)
)

type searchRevealOpts struct {
	Label       string
	Placeholder string // Defaults to Label.
	// Submitted is for a search run by Enter: clearing the text would not undo its results, so there is no clear action.
	Submitted bool
	// Committed, when set on a Submitted search, is the last submitted query that Escape restores to when cancelling a draft.
	Committed *string
	// CollapseFocus, when valid, takes focus when Escape collapses a non-empty field so keyboard Tab order stays in the toolbar.
	CollapseFocus *ui.Element
}

// searchReveal is a page toolbar's search: a button that opens into a field over the controls beside it.
// It stays open while it has the focus, then closes to the button, or to a short field if there is a query.
// Focusing the returned input opens it.
func searchReveal(value *string, o searchRevealOpts, beside func()) *ui.TextInputElement {
	tk := kitTokens()
	reduce := kitPrefs().ReduceMotion
	if o.Placeholder == "" {
		o.Placeholder = o.Label
	}
	open := ui.NewSignal(false)
	hovered := ui.NewSignal(false)
	hasQuery := live(func() bool { return *value != "" })
	isButton := func() bool { return !open.Get() && !hasQuery() }
	notButton := func() bool { return !isButton() }
	body := ui.NewAnimated(boolF(!ui.Untrack(isButton)), expandBodyIn)
	ui.Watch(isButton, func(closed, _ bool) {
		switch {
		case reduce:
			body.Jump(boolF(!closed))
		case closed:
			body.Animate(0, expandBodyOut)
		default:
			body.Animate(1, expandBodyIn)
		}
	})

	var in *ui.TextInputElement
	var button ui.Element
	capsule := expandBar(expandBarOpts{
		Open: open.Get,
		Rest: func() float32 {
			if hasQuery() {
				return searchRestW
			}
			return ctrlH
		},
		Width: searchOpenW,
		Face: func() {
			fill := s.Of(s.Position(s.Absolute), s.Left(-1), s.Top(-1), s.Right(-1), s.Bottom(-1), s.Radius(ctrlR)) // Over the capsule's border, too.
			// A press on the glyph or the padding types here, too, instead of closing the field.
			ui.Box().Key("pad").KeepFocus().OnPress(func(down bool) {
				if down {
					in.Focus()
				}
			}).Style(fill)
			// Below the field, whose row lets the pointer through.
			button = ui.ButtonBase().Key("button").Label(o.Label).Tooltip(o.Label).PassThrough(notButton).AccessHidden(notButton).Style(fill)
			ui.Effect(func() { button.TabStop(isButton()) })
			button.OnClick(func() { in.Focus() })
			var row ui.Element
			row, in = kitTextInput(value, kitInputOpts{
				Bare: true, Search: !o.Submitted, Label: o.Label, Placeholder: o.Placeholder,
				OnEscape: func() {
					if o.Submitted && o.Committed != nil && *value != *o.Committed {
						act(func() { *value = *o.Committed })()
					}
					// While a query stays in the field, the closed state is the compact input and button remains AccessHidden.
					if *value != "" {
						if o.CollapseFocus != nil && o.CollapseFocus.Valid() {
							o.CollapseFocus.Focus()
							return
						}
						ui.Current().Blur()
						return
					}
					button.Focus()
				},
			})
			row.PassThrough(true).AccessHidden(isButton).Style(fill, s.Overflow(s.Clip))
			ui.Effect(func() { in.TabStop(!isButton()) })
			in.Style(
				s.Opacity(func() float32 { return clamp01(body.Get()) }),
				s.Blur(func() float32 { return expandBlurRadius(body.Get()) }),
			)
			ui.Watch(in.Focused, func(on, _ bool) { open.Set(on) })
			ui.Box().Key("glyph").PassThrough(true).Style(
				s.Position(s.Absolute), s.Left((ctrlH-searchGlyph)/2-1), s.Top((ctrlH-searchGlyph)/2-1),
			).Children(func() {
				animIcon(iconSearch, searchGlyph, iconAnimOpts{Hovered: hovered.Get, Active: open.Get})
			})
		},
		Beside: beside,
	})
	capsule.OnHover(hovered.Set)
	capsule.Style(s.BorderColor(func() s.Color {
		switch {
		case open.Get():
			return tk.BorderStrong
		case tk.HighContrast:
			return tk.Border
		}
		return s.Transparent
	}))
	return in
}
