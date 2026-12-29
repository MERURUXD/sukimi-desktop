package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// chipState describes a selectable chip.
type chipState uint8

const (
	chipOff chipState = iota
	chipOn
	chipExcluded   // Tri-state exclusion uses warning-colored text and a leading minus on a subdued background.
	chipAscending  // An ascending sort chip is selected and adds a trailing arrow.
	chipDescending // Selected descending sort.
)

func (st chipState) selected() bool {
	return st == chipOn || st == chipAscending || st == chipDescending
}

// chipIs supplies a constant state for chips whose state changes only on rebuild.
func chipIs(on bool) func() chipState {
	st := chipOff
	if on {
		st = chipOn
	}
	return func() chipState { return st }
}

type chipOpts struct {
	// Count is the smaller, muted count after the name. Supply the full accessible description through Label.
	Count string
	// Label is the accessible label; an empty value falls back to the name.
	Label func() string
	// Cell sizes chips by their text first and shares leftover width evenly. Center text without icons; exclusions get a leading minus.
	// Use this for a fixed number of tri-state choices, such as shelf status, that fit on one line.
	Cell bool
}

// chipFill uses a lighter shade than SurfaceSubtle to keep a row of unselected chips from looking like a solid gray block.
func chipFill(dark, hover bool) style.Color {
	switch {
	case dark && hover:
		return style.RGBA(255, 255, 255, 0.11)
	case dark:
		return style.RGBA(255, 255, 255, 0.07)
	case hover:
		return style.RGBA(0, 0, 0, 0.08)
	}
	return style.RGBA(0, 0, 0, 0.05)
}

// filterChip is the shared selectable chip for filters, multi-select, wrapping single-select, tri-state, and sorting.
// Unselected chips use muted fill and regular text; selected chips use solid ink, canvas-colored text, and a leading check; exclusions use warning text and a minus.
// Keep font weight fixed. Only color and icons change, so a selection changes the width by at most one icon.
func filterChip(label string, state func() chipState, opts chipOpts) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk := kitTokens()
	h := sizeSM.height()
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(label).Role(ui.RoleToggleButton).
		Checked(func() bool { return state().selected() }).Style(
		style.Height(h), style.Padding(0, 14), style.Gap(6), style.Radius(h/2),
		style.Align(style.Center), ui.Animate(&kitColorTransition),
		// Hover styles take constants, so bind the background to both state and hover instead.
		style.Background(func() style.Color {
			if state().selected() {
				if hov.Get() {
					return tk.Ink.Mix(tk.Canvas, 0.1)
				}
				return tk.Ink
			}
			return chipFill(t.Dark, hov.Get())
		}),
		style.Disabled(style.Opacity(0.4)),
	)
	if tk.HighContrast {
		b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
	}
	if opts.Cell {
		b.Style(style.Padding(0, 12), style.Grow(1), style.Basis(style.Auto), style.MinWidth(0), style.Justify(style.Center))
	}
	if opts.Label != nil {
		b.Label(opts.Label)
	} else {
		b.Label(label)
	}
	pressSqueeze(b, kitPrefs().ReduceMotion, 0.03)
	b.OnHover(hov.Set)
	ink := func() style.Color {
		switch st := state(); {
		case st.selected():
			return tk.Canvas
		case st == chipExcluded:
			return excludeColor(t)
		}
		return tk.Ink
	}
	b.Children(func() {
		ui.DynamicOn(state, func(st chipState) {
			if opts.Cell {
				text := label
				if st == chipExcluded {
					text = "−" + label
				}
				ui.Text(text).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0), style.TextColor(ink))
				return
			}
			switch st {
			case chipOn:
				ui.Icon(iconCheck).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(ink))
			case chipExcluded:
				ui.Icon(iconMinus).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(ink))
			}
			ui.Text(label).TooltipTruncated().Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0), style.Shrink(1), style.TextColor(ink))
			if opts.Count != "" {
				ui.Text(opts.Count).Style(style.FontSize(fontSmall), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true),
					style.TextColor(func() style.Color {
						if state().selected() {
							return tk.Canvas.Alpha(0.7)
						}
						return tk.InkSecondary
					}))
			}
			if st == chipAscending || st == chipDescending {
				arrow := ui.Icon(iconArrowDown).Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(ink))
				if st == chipAscending {
					arrow.Style(style.Rotate(180))
				}
			}
		})
	})
	return b
}
