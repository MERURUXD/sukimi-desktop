package app

import (
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Layout building blocks for Settings: sections, rows, link rows, and inline feedback. See design/settings.md for the rules and rationale.
//
// A section is a stack of opaque Surface rows separated by settingsTileGap, which exposes the canvas.
// Clip the section to settingsGroupR; the individual rows use the smaller settingsTileR.
// No outlines, shadows, or dividers. High-contrast mode alone adds a thin border around each section.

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
// settingsSectionRows counts rows built inside the current settingsLiveSection so empty sections skip the high-contrast border.
// All three are read and written synchronously during the same build.
var settingsDepth, settingsBareDepth, settingsSectionRows int

// mutedTextColor preserves the theme's TextMuted in normal mode and switches to tk.InkMuted in high contrast.
func mutedTextColor(tk uiTokens) style.Color {
	if tk.HighContrast {
		return tk.InkMuted
	}
	return style.Palette.TextMuted
}

// mutedTextStyle preserves the theme's TextMuted in normal mode and switches to tk.InkMuted in high contrast.
func mutedTextStyle(tk uiTokens) style.Attr {
	return style.TextColor(mutedTextColor(tk))
}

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
	return settingsLiveSectionWith(title, note, nil, busy, body)
}

// settingsSectionTip groups a stack of rows under a heading with an expandable info-tip popover.
func settingsSectionTip(title string, tip *settingTip, body func()) ui.Element {
	return settingsLiveSectionWith(title, nil, tip, nil, body)
}

// settingsBusySectionTip combines a heading info-tip popover with a busy spinner beside the heading.
func settingsBusySectionTip(title string, tip *settingTip, busy func() bool, body func()) ui.Element {
	return settingsLiveSectionWith(title, nil, tip, busy, body)
}

func settingsLiveSectionWith(title string, note func() string, tip *settingTip, busy func() bool, body func()) ui.Element {
	c := ui.Current()
	tk := kitTokens()
	return ui.Column().Style(style.Margin(settingsGroupGap, 0, 0, 0)).Children(func() {
		if title != "" || note != nil {
			ui.Column().Style(style.Gap(2), style.Padding(0, settingsRowPadX, settingsHeadGap, settingsRowPadX)).Children(func() {
				if title != "" {
					ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
						ui.Text(title).Role(ui.RoleHeading).Level(2).Label(locales.In(c.Locale()).CommonSectionGroup(title)).Style(style.FontSize(fontTitle), style.FontWeight(600), style.Shrink(1), style.MinWidth(0))
						if tip != nil {
							settingTipButton(title, tip)
						}
						if busy != nil {
							ui.Show(busy, func() {
								spinner().Style(style.Width(12), style.Height(12), style.Opacity(0.6), style.Margin(0, 0, 0, 4))
							})
						}
					})
				}
				if note != nil {
					ui.Text(note).Style(style.FontSize(fontSmall), mutedTextStyle(tk))
				}
			})
		}
		group := ui.Column().Style(style.Gap(settingsTileGap), style.Radius(settingsGroupR), style.Overflow(style.Clip))
		if title != "" {
			group.Role(ui.RoleRegion).Label(locales.In(c.Locale()).CommonSectionGroup(title))
		}
		prevRows := settingsSectionRows
		settingsSectionRows = 0
		func() {
			defer func() { settingsSectionRows = prevRows }()
			group.Children(body)
			if tk.HighContrast && settingsSectionRows > 0 {
				group.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
			}
		}()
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
	settingsSectionRows++
	return ui.Column().Style(style.Padding(settingsRowPadY, settingsRowPadX, settingsRowPadY, settingsRowPadX+indent),
		style.Background(tk.Surface), style.Radius(settingsTileR))
}

// settingsListTile highlights an entire list entry on hover or focus within.
// Keep row action buttons permanently mounted inside settingsRowActions(show, ...)
// rather than unmounting them with ui.Show, so forward Tab can reach them without
// reserving idle layout width.
func settingsListTile() ui.Element {
	tile := settingsTile()
	tk := kitTokens()
	bg := style.Background(tk.Surface.Mix(tk.Ink, 0.04))
	return tile.Style(style.Hover(bg), style.FocusWithin(bg))
}

var (
	settingsRowActionsShown  = style.Of(style.Position(style.Relative), style.Width(style.Auto), style.Height(style.Auto), style.Overflow(style.Visible), style.Opacity(1))
	settingsRowActionsHidden = style.Of(style.Position(style.Absolute), style.Width(0), style.Height(0), style.Overflow(style.Clip), style.Opacity(0))
)

// settingsRowActions keeps inline row actions permanently mounted for forward Tab reachability
// while taking them out of layout flow and clipping them to 0x0 when idle, so row text matches
// the unhovered width without premature truncation.
func settingsRowActions(show func() bool, body func()) {
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.Dynamic(func() style.Attr {
		if show() {
			return settingsRowActionsShown
		}
		return settingsRowActionsHidden
	})).Children(body)
}

// settingsForm places an inline entry form at the end of a section, with the input filling the row and the action at the right.
func settingsForm(body func()) {
	settingsTile().Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(body)
	})
}

// settingTip configures an optional info-tip popover attached beside a row label or section heading.
type settingTip struct {
	key   string          // Stable suffix for element key "tip-" + key.
	text  string          // Static single-paragraph tip.
	lines func() []string // Dynamic multi-paragraph tip (overrides text when non-nil).
	alert func() bool     // Optional live reminder indicator (tinted icon + small dot).
}

func staticTip(key, text string) *settingTip {
	if text == "" {
		return nil
	}
	return &settingTip{key: key, text: text}
}

func liveTip(key string, lines func() []string, alert func() bool) *settingTip {
	if lines == nil {
		return nil
	}
	return &settingTip{key: key, lines: lines, alert: alert}
}

type settingTipState struct {
	key     string
	open    bool
	motion  popMotion
	hovered bool
}

var activeSettingTip *settingTipState

func settingTipOpen(key string) bool {
	return activeSettingTip != nil && activeSettingTip.key == key && activeSettingTip.open
}

func closeSettingTip() {
	if activeSettingTip == nil {
		return
	}
	activeSettingTip.open = false
	activeSettingTip = nil
}

func settingTipLines(tip *settingTip) []string {
	if tip == nil {
		return nil
	}
	if tip.lines != nil {
		raw := tip.lines()
		out := make([]string, 0, len(raw))
		for _, line := range raw {
			if line != "" {
				out = append(out, line)
			}
		}
		return out
	}
	if tip.text != "" {
		return []string{tip.text}
	}
	return nil
}

const settingTipSize = 22

// settingTipButton renders a compact info button that opens a panelGlass popover in place on click.
// Never attach a Tooltip to the anchor button, because MyGo hides popovers sharing the same anchor.
func settingTipButton(label string, tip *settingTip) {
	if tip == nil {
		return
	}
	c := ui.Current()
	root := c.Root()
	m := locales.In(c.Locale())
	hasLines := live(func() bool { return len(settingTipLines(tip)) > 0 })
	ui.Show(hasLines, func() {
		st := &settingTipState{key: tip.key}
		tk := kitTokens()
		hov := ui.NewSignal(false)
		alerting := func() bool { return tip.alert != nil && tip.alert() }
		announceTip := func() {
			raw := ui.Untrack(func() []string { return settingTipLines(tip) })
			lines := make([]string, 0, len(raw))
			for _, line := range raw {
				if s := strings.TrimSpace(line); s != "" {
					lines = append(lines, s)
				}
			}
			if len(lines) == 0 {
				return
			}
			c.Announce(strings.Join(lines, m.SettingsListSeparator()))
		}
		toggleTip := act(func() {
			if activeSettingTip != nil && activeSettingTip != st {
				activeSettingTip.open = false
			}
			st.open = !st.open
			if st.open {
				activeSettingTip = st
				announceTip()
			} else if activeSettingTip == st {
				activeSettingTip = nil
			}
		})
		openTip := act(func() {
			if activeSettingTip != nil && activeSettingTip != st {
				activeSettingTip.open = false
			}
			wasOpen := st.open
			st.open = true
			activeSettingTip = st
			if !wasOpen {
				announceTip()
			}
		})
		ui.OnCleanup(func() {
			st.open = false
			if activeSettingTip == st {
				activeSettingTip = nil
			}
		})
		btn := ui.ButtonBase().Key("tip-"+tip.key).Label(m.SettingsTipAria(label)).
			HasPopup(ui.PopupDialog).Expanded(live(func() bool { return st.open })).
			Description(live(func() string {
				if alerting() {
					return m.SettingsTipAlert()
				}
				return ""
			})).
			Style(
				style.Width(settingTipSize), style.Height(settingTipSize), style.Radius(settingTipSize/2),
				style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
				style.Hover(style.Background(tk.Surface.Mix(tk.Ink, 0.06))),
				style.Pressed(style.Background(tk.Surface.Mix(tk.Ink, 0.10))),
			).OnHover(func(in bool) {
			st.hovered = in
			hov.Set(in)
		}).OnFocusLeave(func() {
			// Shut without pulling focus back when keyboard focus moves to another control in the window.
			// Ignore focus clearing to nil (e.g. window losing focus).
			if st.open && root.Valid() && ui.Untrack(root.FocusWithin) {
				tick()
				st.open = false
				if activeSettingTip == st {
					activeSettingTip = nil
				}
				touch()
			}
		}).OnClick(toggleTip)
		btn.Children(func() {
			iconColor := func() style.Color {
				if alerting() {
					return tk.Warning
				}
				if hov.Get() || st.open {
					return tk.Ink
				}
				return mutedTextColor(tk)
			}
			animIcon(iconInfo, 14, iconAnimOpts{Hovered: hov.Get, ColorOf: iconColor})
			if tip.alert != nil {
				ui.Show(live(alerting), func() {
					ui.Box().AccessHidden(true).Style(
						style.Position(style.Absolute), style.Top(2), style.Right(2),
						style.Width(5), style.Height(5), style.Radius(2.5),
						style.Background(tk.Warning),
					)
				})
			}
		})
		glyph := func() {
			color := mutedTextColor(tk)
			if alerting() {
				color = tk.Warning
			}
			ui.Box().Style(
				style.Width(settingTipSize), style.Height(settingTipSize),
				style.Align(style.Center), style.Justify(style.Center),
			).Children(func() {
				ui.Icon(iconInfo).Style(style.Width(14), style.Height(14), style.TextColor(color), style.NoShrink(true))
				if tip.alert != nil && alerting() {
					ui.Box().AccessHidden(true).Style(
						style.Position(style.Absolute), style.Top(2), style.Right(2),
						style.Width(5), style.Height(5), style.Radius(2.5),
						style.Background(tk.Warning),
					)
				}
			})
		}
		popMorph(btn, &st.open, &st.motion, popSource{
			glass:   false,
			tint:    style.Transparent,
			hovered: &st.hovered,
			glyph:   glyph,
			reopen:  openTip,
		}, menuR,
			func() ui.Placement {
				return ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: -settingTipSize}
			},
			func(p ui.Element) {
				p.Style(style.Width(300), style.MaxWidth(style.Percent(85))).Label(m.SettingsTipAria(label))
			},
			func() {
				ui.Column().Style(style.Padding(12, 14), style.Gap(8)).Children(func() {
					ui.Dynamic(func() {
						for _, line := range settingTipLines(tip) {
							ui.Text(line).Style(style.FontSize(fontSmall), style.LineHeight(1.45), style.TextColor(style.Palette.Text))
						}
					})
				})
			})
	})
}

func settingNameTip(label string, tip *settingTip) {
	if tip == nil {
		settingName(label)
		return
	}
	ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
		settingName(label).Style(style.Shrink(1), style.MinWidth(0))
		settingTipButton(label, tip)
	})
}

type settingOpts struct {
	off func() bool   // Dim the label and hint together when unavailable.
	why func() string // Explain why the row is unavailable (see needsOn) in a tooltip on the entire row.
	tip *settingTip   // Optional expandable info-tip button shown beside the row label.
	// lead draws a small mark before the label, such as the color a chart above gives the row.
	lead func()
}

func settingLine(left, control func()) ui.Element {
	return settingLineWith(settingOpts{}, left, control)
}

func settingLineWith(o settingOpts, left, control func()) ui.Element {
	tile := settingsTile().Children(func() {
		ui.Row().Style(style.Wrap(true), style.GapX(settingsCtrlGap), style.GapY(10), // A wrapping row puts its line at the top of MinHeight, which left short controls such as switches and sliders above the center.
			style.Align(style.Center), style.AlignContent(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(func() {
			if o.lead != nil {
				left = settingsLead(o.lead, left)
			}
			col := ui.Column().Style(style.Grow(1), style.Basis(220), style.MinWidth(0), style.Gap(3)).Children(left)
			if o.off != nil || o.why != nil {
				col.Style(style.Opacity(func() float32 {
					if o.dimmed() {
						return settingsOffAlpha
					}
					return 1
				}))
			}
			switch {
			case control == nil:
			case settingsBareDepth > 0:
				control()
			default:
				onFlat(kitTokens().Surface, control)
			}
		})
	})
	if o.why != nil {
		tile.Tooltip(o.why)
	}
	return tile
}

// settingsLead puts lead before the names of a row.
func settingsLead(lead, names func()) func() {
	return func() {
		ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
			lead()
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(names)
		})
	}
}

func settingRow(label, hint string, control func()) ui.Element {
	return settingRowWith(label, hint, settingOpts{}, control)
}

func settingRowWith(label, hint string, o settingOpts, control func()) ui.Element {
	return settingLineWith(o, func() {
		settingNameTip(label, o.tip)
		if hint != "" { // An empty hint would consume a line and shift the label off the control's center.
			settingHint(hint)
		}
	}, control)
}

func settingName[V ui.StringValue](s V) ui.Element {
	return ui.Text(s).Style(style.FontSize(fontBody), style.FontWeight(500))
}

func settingHint[V ui.StringValue](s V) ui.Element {
	return ui.Text(s).Style(style.FontSize(fontSmall), mutedTextStyle(kitTokens()))
}

// settingsLink makes the entire row open a subpage or panel. The right side shows the current value and a chevron.
func settingsLink(key, label, hint, value string, open func()) ui.Element {
	var text func() string
	if value != "" {
		text = func() string { return value }
	}
	return settingsLinkLive(key, label, hint, text, open)
}
func settingsLinkLive(key, label, hint string, value func() string, open func()) ui.Element {
	var text func() string
	if hint != "" {
		text = func() string { return hint }
	}
	return settingsLinkRow(key, label, text, value, iconChevronRight, settingsLinkOpts{}, open)
}

// settingsFolderLink makes the entire row open a folder outside the app, which the arrow on its folder icon tells apart from the chevron of a subpage.
// Use it only when that is the row's sole action.
func settingsFolderLink(key, label string, hint func() string, open func()) ui.Element {
	return settingsFolderLinkWith(key, label, hint, nil, open)
}

func settingsFolderLinkWith(key, label string, hint func() string, lead, open func()) ui.Element {
	m := locales.In(ui.Current().Locale())
	// The tooltip doubles as the accessible description, which tells the row opens a folder.
	return settingsLinkRow(key, label, hint, nil, iconOpenFolder, settingsLinkOpts{Lead: lead}, open).Tooltip(m.SettingsActionOpenFolder())
}

type settingsLinkOpts struct {
	Lead func()           // As settingOpts.lead.
	Name func(ui.Element) // Takes the label, for one that flies into the title of its page.
}

func settingsLinkRow(key, label string, hint, value func() string, icon *ui.SVG, o settingsLinkOpts, open func()) ui.Element {
	tk := kitTokens()
	settingsSectionRows++
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).OnHover(hovered.Set).OnClick(act(open))
	if value != nil {
		b.Value(value)
	}
	b.Style(style.Radius(settingsTileR), style.Align(style.Stretch),
		style.Padding(settingsRowPadY, settingsRowPadX, settingsRowPadY, settingsRowPadX+float32(settingsDepth)*settingsIndent),
		style.Background(tk.Surface),
		style.Hover(style.Background(tk.Surface.Mix(tk.Ink, 0.04))),
		style.Pressed(style.Background(tk.Surface.Mix(tk.Ink, 0.08))),
		style.Disabled(style.Opacity(0.45)),
		ui.Animate(&kitColorTransition))
	return b.Children(func() {
		ui.Row().Style(style.Grow(1), style.GapX(settingsCtrlGap), style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Children(func() {
			names := func() {
				name := settingName(label)
				if o.Name != nil {
					o.Name(name)
				}
				if hint != nil {
					settingHint(hint)
				}
			}
			if o.Lead != nil {
				names = settingsLead(o.Lead, names)
			}
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(names)
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if value != nil {
					ui.Text(value).Style(style.FontSize(fontBody), style.TextColor(tk.InkSecondary), style.FontFeatures("tnum"), style.SingleLine(true))
				}
				animIcon(icon, 16, iconAnimOpts{Hovered: hovered.Get, Opacity: 0.6})
			})
		})
	})
}

// settingsProblem shows an inline section error. Omit the Retry button when retry is nil.
// Wrap retry in act so retries that set state and start background work show their loading and disabled states before completion.
func settingsProblem(msg string, retry func()) {
	c := ui.Current()
	var label string
	if retry != nil {
		label = locales.In(c.Locale()).CommonRetry()
	}
	settingsProblemAction(msg, label, false, retry)
}

// settingsProblemAction shows an inline section error with an optional custom action button.
func settingsProblemAction(msg, actionLabel string, disabled bool, action func()) {
	c := ui.Current()
	settingsTile().Children(func() {
		ui.Row().Style(style.Gap(12), style.Align(style.Center), style.MinHeight(settingsRowMinH-2*settingsRowPadY)).Label(msg).Children(func() {
			ui.Text(msg).Role(ui.RoleAlert).Style(style.FontSize(fontBody), style.TextColor(errText(ui.Untrack(c.Theme))), style.Grow(1), style.Shrink(1), style.MinWidth(0))
			if action != nil && actionLabel != "" {
				settingsQuietButton(actionLabel).Style(style.NoShrink(true)).Disabled(disabled).OnClick(act(action))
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
			ui.Text(s).Role(ui.RoleStatus).Style(style.FontSize(fontBody), mutedTextStyle(kitTokens()), style.Grow(1), style.MinWidth(0))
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

// settingsDynamicOn wraps ui.DynamicOn and restores the current nesting and bare-row state when the dynamic subtree rebuilds later.
func settingsDynamicOn[T comparable](read func() T, body func(T)) {
	depth, bare := settingsDepth, settingsBareDepth
	ui.DynamicOn(read, func(v T) {
		d, b := settingsDepth, settingsBareDepth
		settingsDepth, settingsBareDepth = depth, bare
		defer func() { settingsDepth, settingsBareDepth = d, b }()
		body(v)
	})
}

func (o settingOpts) dimmed() bool {
	return o.off != nil && o.off() || o.why != nil && o.why() != ""
}

// settingRowLive supports a hint whose text and visibility can change.
func settingRowLive(label string, hint func() string, control func()) ui.Element {
	return settingRowLiveWith(label, hint, settingOpts{}, control)
}

func settingRowLiveWith(label string, hint func() string, o settingOpts, control func()) ui.Element {
	return settingLineWith(o, func() {
		settingNameTip(label, o.tip)
		if hint != nil {
			settingsShow(func() bool { return hint() != "" }, func() {
				settingHint(hint)
			})
		}
	}, control)
}

// settingsConfirmOpts configures an inline confirmation row or action pair inside a settings section.
type settingsConfirmOpts struct {
	Title, Hint     string
	Body            func() // Optional left-side content; when nil, Title and Hint render via rowText.
	CancelLabel     string // Defaults to CommonCancel().
	CancelKey       string // Optional key for the Cancel button; defaults to ConfirmKey+"-cancel" when ConfirmKey is set.
	ConfirmLabel    string
	ConfirmKey      string
	ConfirmVariant  kitButtonVariant // Defaults to btnDanger when zero: glass is never a confirm button.
	FocusCancel     bool             // One-shot: focus Cancel when first rendered and !CancelDisabled.
	CancelDisabled  bool
	ConfirmDisabled bool
	AskedAt         *time.Time // When the confirmation was asked for. Required where a refresh remakes the row; see onConfirmClickSince.
	OnCancel        func()
	OnConfirm       func()
}

func settingsConfirmVariant(o settingsConfirmOpts) kitButtonVariant {
	if o.ConfirmVariant == 0 {
		return btnDanger
	}
	return o.ConfirmVariant
}

// onConfirmClick runs do when b, a button that just replaced the one asking for the confirmation, is clicked.
// b often sits under the pointer, and MyGo's click count resets on the new element, so the rest of a double click would confirm unseen.
// Drop pointer clicks until b has shown for the multi-click interval, extending it for rapid repeats. The keyboard and assistive technology confirm at once.
// The interval counts from when b is made. Where a refresh remakes b, as inside a ui.Dynamic reading epoch, use onConfirmClickSince.
func onConfirmClick(b ui.Element, do func()) ui.Element {
	made := ui.Current().Now()
	return onConfirmClickSince(b, &made, do)
}

// onConfirmClickSince is onConfirmClick counting the interval from *since. The caller keeps it with the confirmation
// state and sets it when asking, so that remaking b does not start the interval over.
func onConfirmClickSince(b ui.Element, since *time.Time, do func()) ui.Element {
	c := ui.Current()
	pressed := false
	return b.OnPointer(func(e ui.PointerEvent) {
		if e.Kind == ui.PointerPress {
			pressed = true
		}
	}).OnClick(func() {
		byPointer := pressed
		pressed = false
		if now := c.Now(); byPointer && now.Sub(*since) < repeatClickTime {
			*since = now
			return
		}
		do()
	})
}

// settingsConfirmActions renders the Cancel + Confirm button pair directly as children of the caller's row.
func settingsConfirmActions(o settingsConfirmOpts) {
	c := ui.Current()
	cancelLabel := o.CancelLabel
	if cancelLabel == "" {
		cancelLabel = locales.In(c.Locale()).CommonCancel()
	}
	variant := settingsConfirmVariant(o)
	cancel := act(func() {
		if !o.CancelDisabled && o.OnCancel != nil {
			o.OnCancel()
		}
	})
	confirm := act(func() {
		if !o.ConfirmDisabled && o.OnConfirm != nil {
			o.OnConfirm()
		}
	})
	back := settingsQuietButton(cancelLabel).Disabled(o.CancelDisabled).OnClick(cancel)
	cancelKey := o.CancelKey
	if cancelKey == "" && o.ConfirmKey != "" {
		cancelKey = o.ConfirmKey + "-cancel"
	}
	if cancelKey != "" {
		back.Key(cancelKey)
	}
	if o.FocusCancel && !o.CancelDisabled {
		back.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	btn := kitButton(o.ConfirmLabel, kitButtonOpts{
		Variant:  variant,
		Size:     sizeSM,
		Disabled: o.ConfirmDisabled,
	})
	if o.AskedAt != nil {
		onConfirmClickSince(btn, o.AskedAt, confirm)
	} else {
		onConfirmClick(btn, confirm)
	}
	if o.ConfirmKey != "" {
		btn.Key(o.ConfirmKey)
	}
	if variant == btnPrimary {
		btn.Style(style.Padding(0, 16))
	}
}

// settingsConfirmRow renders an inline confirmation row inside a settings tile with prompt copy, Cancel, and Confirm buttons.
func settingsConfirmRow(o settingsConfirmOpts) ui.Element {
	tk := kitTokens()
	return ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(8), style.Align(style.Center)).Children(func() {
		if o.Body != nil {
			o.Body()
		} else if o.Title != "" || o.Hint != "" {
			rowText(o.Title, o.Hint, mutedTextColor(tk))
		}
		settingsConfirmActions(o)
	})
}
