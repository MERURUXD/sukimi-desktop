package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Layout building blocks for Settings: sections, rows, link rows, and inline feedback. See design/settings.md for the rules and rationale.
//
// A section is a stack of opaque Surface rows separated by settingsTileGap, which exposes the canvas.
// Clip the section to settingsGroupR; the individual rows use the smaller settingsTileR.
// No outlines, shadows, or dividers. High-contrast mode alone adds a thin border to each row.

const (
	settingsGroupGap = 28 // Spacing between sections.
	settingsHeadGap  = 10 // Spacing between a section heading and its first row.
	settingsRowPadX  = 16 // Horizontal row padding. Offset the content column by this amount to align row text with the page heading.
	settingsRowPadY  = 12
	settingsRowMinH  = 56 // Give both single-label rows and rows with a hint the same minimum height.
	settingsTileGap  = 2
	settingsGroupR   = chromeR
	settingsTileR    = 4
	settingsIndent   = 28  // Additional label indent per dependency level.
	settingsCtrlGap  = 24  // Minimum gap between the label column and the control.
	settingsOffAlpha = 0.5 // Opacity for labels, hints, and controls in disabled rows.
)

// settingsDepth counts dependent row levels while building (settingsSub increments it); a positive settingsBareDepth removes row backgrounds.
// Both are read and written synchronously during the same build.
var settingsDepth, settingsBareDepth int

// settingsColumn fills the available width without a maximum. It extends by settingsRowPadX on each side so the row text aligns with the page heading.
func settingsColumn(body func()) ui.Element {
	return ui.Column().Style(style.Margin(0, -settingsRowPadX, 0, -settingsRowPadX)).Children(body)
}

// settingsSection groups a stack of rows under an optional heading and scope note.
// With no title or note, only the section gap separates subdivisions of the same topic.
func settingsSection(title, note string, body func()) ui.Element {
	return settingsBusySection(title, note, nil, body)
}

// settingsBusySection shows a spinner beside the heading while loading or saving, keeping the rows in place.
// busy may be nil; passing a non-nil busy callback requires a non-empty title because the spinner renders beside the heading.
func settingsBusySection(title, note string, busy func() bool, body func()) ui.Element {
	var noted func() string
	if note != "" {
		noted = func() string { return note }
	}
	return settingsLiveSection(title, noted, busy, body)
}

// settingsLiveSection allows the scope note to change. note and busy may be nil.
// Passing a non-nil busy callback requires a non-empty title; otherwise the spinner has no heading to attach to.
func settingsLiveSection(title string, note func() string, busy func() bool, body func()) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	return ui.Column().Style(style.Margin(settingsGroupGap, 0, 0, 0)).Children(func() {
		if title != "" || note != nil {
			ui.Column().Style(style.Gap(2), style.Padding(0, settingsRowPadX, settingsHeadGap, settingsRowPadX)).Children(func() {
				if title != "" {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(title).Label(locales.In(c.Locale()).CommonSectionGroup(title)).Style(style.FontSize(fontTitle), style.FontWeight(600), style.Shrink(1), style.MinWidth(0))
						if busy != nil {
							ui.Show(busy, func() {
								spinner().Style(style.Width(12), style.Height(12), style.Opacity(0.6))
							})
						}
					})
				}
				if note != nil {
					ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(t.TextMuted))
				}
			})
		}
		ui.Column().Style(style.Gap(settingsTileGap), style.Radius(settingsGroupR), style.Overflow(style.Clip)).Children(body)
	})
}

// settingsSub nests dependent rows under the preceding row, indenting their labels by settingsIndent.
func settingsSub(body func()) {
	settingsDepth++
	defer func() { settingsDepth-- }()
	body()
}

// settingsBare renders rows on a glass overlay, such as a popover or dialog, without an opaque background or horizontal row padding.
// Keep the material to two layers rather than stacking opaque tiles on the overlay.
func settingsBare(body func()) {
	settingsBareDepth++
	defer func() { settingsBareDepth-- }()
	body()
}

func settingsTile() ui.Element {
	tk := kitTokens()
	indent := float32(settingsDepth) * settingsIndent
	if settingsBareDepth > 0 {
		return ui.Column().Style(style.Padding(settingsRowPadY/2, 0, settingsRowPadY/2, indent))
	}
	row := ui.Column().Style(style.Padding(settingsRowPadY, settingsRowPadX, settingsRowPadY, settingsRowPadX+indent),
		style.Background(tk.Surface), style.Radius(settingsTileR))
	if tk.HighContrast {
		row.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
	}
	return row
}

// settingsListTile highlights an entire list entry on hover or focus within. Callers can reveal the row's action buttons in the same states.
func settingsListTile() ui.Element {
	tile := settingsTile()
	tk := kitTokens()
	bg := style.Background(tk.Surface.Mix(tk.Ink, 0.04))
	return tile.Style(style.Hover(bg), style.FocusWithin(bg))
}

// settingsForm places an inline entry form at the end of a section, with the input filling the row and the action at the right.
func settingsForm(body func()) {
	settingsTile().Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(body)
	})
}

type settingOpts struct {
	off func() bool   // Dim the label and hint together when unavailable.
	why func() string // Explain why the row is unavailable (see needsOn) in a tooltip on the entire row.
}

func settingLine(left, control func()) ui.Element {
	return settingLineWith(settingOpts{}, left, control)
}

func settingLineWith(o settingOpts, left, control func()) ui.Element {
	tile := settingsTile().Children(func() {
		ui.Row().Style(style.Wrap(true), style.GapX(settingsCtrlGap), style.GapY(10), style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(func() {
			col := ui.Column().Style(style.Grow(1), style.Basis(220), style.MinWidth(0), style.Gap(3)).Children(left)
			if o.off != nil || o.why != nil {
				col.Style(style.Opacity(func() float32 {
					if o.dimmed() {
						return settingsOffAlpha
					}
					return 1
				}))
			}
			if control != nil {
				control()
			}
		})
	})
	if o.why != nil {
		tile.Tooltip(o.why)
	}
	return tile
}

func settingRow(label, hint string, control func()) ui.Element {
	return settingRowWith(label, hint, settingOpts{}, control)
}

func settingRowWith(label, hint string, o settingOpts, control func()) ui.Element {
	return settingLineWith(o, func() {
		settingName(label)
		if hint != "" { // An empty hint would consume a line and shift the label off the control's center.
			settingHint(hint)
		}
	}, control)
}

func settingName[V ui.StringValue](s V) ui.Element {
	return ui.Text(s).Style(style.FontSize(fontBody), style.FontWeight(500))
}

func settingHint[V ui.StringValue](s V) ui.Element {
	return ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
}

// settingsLink makes the entire row open a subpage, panel, or external destination. The right side shows the current value and a chevron.
func settingsLink(key, label, hint, value string, open func()) ui.Element {
	var text func() string
	if value != "" {
		text = func() string { return value }
	}
	return settingsLinkLive(key, label, hint, text, open)
}
func settingsLinkLive(key, label, hint string, value func() string, open func()) ui.Element {
	tk := kitTokens()
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).OnHover(hovered.Set).OnClick(act(open))
	b.Style(style.Radius(settingsTileR), style.Align(style.Stretch),
		style.Padding(settingsRowPadY, settingsRowPadX, settingsRowPadY, settingsRowPadX+float32(settingsDepth)*settingsIndent),
		style.Background(tk.Surface),
		style.Hover(style.Background(tk.Surface.Mix(tk.Ink, 0.04))),
		style.Pressed(style.Background(tk.Surface.Mix(tk.Ink, 0.08))),
		ui.Animate(&kitColorTransition))
	if tk.HighContrast {
		b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
	}
	return b.Children(func() {
		ui.Row().Style(style.Grow(1), style.GapX(settingsCtrlGap), style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				settingName(label)
				if hint != "" {
					settingHint(hint)
				}
			})
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if value != nil {
					ui.Text(value).Style(style.FontSize(fontBody), style.TextColor(tk.InkSecondary), style.FontFeatures("tnum"), style.SingleLine(true))
				}
				animIcon(iconChevronRight, 16, iconAnimOpts{Hovered: hovered.Get, Opacity: 0.6})
			})
		})
	})
}

// settingsProblem shows an inline section error. Omit the Retry button when retry is nil.
// Wrap retry in act so retries that set state and start background work show their loading and disabled states before completion.
func settingsProblem(msg string, retry func()) {
	c := ui.Current()
	settingsTile().Children(func() {
		ui.Row().Style(style.Gap(12), style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Label(msg).Children(func() {
			ui.Text(msg).Style(style.FontSize(fontBody), style.TextColor(errText(ui.Untrack(c.Theme))), style.Grow(1), style.Shrink(1), style.MinWidth(0))
			if retry != nil {
				softButton(locales.In(c.Locale()).CommonRetry()).Style(style.NoShrink(true)).OnClick(act(retry))
			}
		})
	})
}

// settingsLoading reserves one row while fetching data, keeping the layout steady when a row replaces it.
func settingsLoading() {
	settingsTile().Children(func() {
		ui.Row().Style(style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(func() {
			spinner()
		})
	})
}

// settingsNote uses muted text for a section's empty or scope note without a control.
func settingsNote(s string) {
	settingsTile().Children(func() {
		ui.Row().Style(style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(func() {
			ui.Text(s).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0))
		})
	})
}

// settingsShow wraps ui.Show and restores the current nesting and bare-row state when the conditional branch builds later.
func settingsShow(cond func() bool, body func()) {
	depth, bare := settingsDepth, settingsBareDepth
	ui.Show(cond, func() {
		d, b := settingsDepth, settingsBareDepth
		settingsDepth, settingsBareDepth = depth, bare
		defer func() { settingsDepth, settingsBareDepth = d, b }()
		body()
	})
}

func (o settingOpts) dimmed() bool {
	return o.off != nil && o.off() || o.why != nil && o.why() != ""
}

// settingRowLive supports a hint whose text and visibility can change.
func settingRowLive(label string, hint func() string, control func()) ui.Element {
	return settingLine(func() {
		settingName(label)
		settingsShow(func() bool { return hint() != "" }, func() {
			settingHint(hint)
		})
	}, control)
}

// settingsConfirmOpts configures an inline confirmation row or action pair inside a settings section.
// Cancel is auto-focused and bound to ui.KeyEscape on both the container and action buttons so pressing
// Esc dismisses only the inline confirmation without leaving Settings.
type settingsConfirmOpts struct {
	Title, Hint     string
	Body            func() // Optional left-side content; when nil, Title and Hint render via rowText.
	CancelLabel     string // Defaults to CommonCancel().
	ConfirmLabel    string
	ConfirmKey      string
	ConfirmAria     string           // Optional accessibility label override for the confirm button.
	ConfirmVariant  kitButtonVariant // Defaults to btnDanger; callers may pass btnPrimary or btnGlass.
	CancelDisabled  bool
	ConfirmDisabled bool
	OnCancel        func()
	OnConfirm       func()
}

func settingsConfirmCancelAction(o settingsConfirmOpts) func() {
	return act(func() {
		if !o.CancelDisabled && o.OnCancel != nil {
			o.OnCancel()
		}
	})
}

// settingsConfirmActions renders the Cancel + Confirm button pair with Esc cancellation and initial focus on Cancel.
func settingsConfirmActions(o settingsConfirmOpts) ui.Element {
	c := ui.Current()
	cancelLabel := o.CancelLabel
	if cancelLabel == "" {
		cancelLabel = locales.In(c.Locale()).CommonCancel()
	}
	variant := o.ConfirmVariant
	if variant == 0 {
		variant = btnDanger
	}
	cancel := settingsConfirmCancelAction(o)
	confirm := act(func() {
		if !o.ConfirmDisabled && o.OnConfirm != nil {
			o.OnConfirm()
		}
	})
	return ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).OnShortcut(0, ui.KeyEscape, cancel).Children(func() {
		softButton(cancelLabel).Disabled(o.CancelDisabled).AutoFocus().OnShortcut(0, ui.KeyEscape, cancel).OnClick(cancel)
		btn := kitButton(o.ConfirmLabel, kitButtonOpts{
			Variant:  variant,
			Size:     sizeSM,
			Disabled: o.ConfirmDisabled,
		}).OnShortcut(0, ui.KeyEscape, cancel).OnClick(confirm)
		if o.ConfirmKey != "" {
			btn.Key(o.ConfirmKey)
		}
		if o.ConfirmAria != "" {
			btn.Label(o.ConfirmAria)
		}
		if variant == btnPrimary {
			btn.Style(style.Padding(0, 16))
		}
	})
}

// settingsConfirmRow renders an inline confirmation row inside a settings tile with prompt copy, Cancel, and Confirm buttons.
func settingsConfirmRow(o settingsConfirmOpts) ui.Element {
	cancel := settingsConfirmCancelAction(o)
	return ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(8), style.Align(style.Center)).
		OnShortcut(0, ui.KeyEscape, cancel).Children(func() {
		if o.Body != nil {
			o.Body()
		} else if o.Title != "" || o.Hint != "" {
			rowText(o.Title, o.Hint, style.Palette.TextMuted)
		}
		settingsConfirmActions(o)
	})
}
