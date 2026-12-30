package app

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// For server settings, label only server-wide sections; unlabeled server sections apply to the current account. On legacy servers without accounts, everyone can edit shared settings.
// sharedNote explains the scope of a shared section: its settings apply server-wide, or the current account can only view them.
func sharedNote(m locales.Messages, legacy, canManage bool) string {
	if !legacy && !canManage {
		return m.SettingsSharedReadOnly()
	}
	return m.SettingsSharedLegacy()
}

func settingSwitch(label, hint string, value, off func() bool, set func(bool)) {
	settingSwitchKey(label, label, hint, value, off, set)
}

func settingSwitchKey(key, label, hint string, value, off func() bool, set func(bool)) {
	settingSwitchWhy(key, label, hint, value, off, nil, set)
}

// needsOn explains why a control is disabled when its prerequisite switch is off. It returns an empty string when the switch is on.
// Put the reason in a tooltip on the whole row, not on a separate line. MyGo shows tooltips on disabled elements.
func needsOn(m locales.Messages, on bool, setting string) string {
	if on {
		return ""
	}
	return m.SettingsNeedsOn(setting)
}

func settingSwitchTip(key, label string, tip *settingTip, value, off func() bool, set func(bool)) {
	settingSwitchWhyTip(key, label, tip, value, off, nil, set)
}

// settingSwitchWhy disables the switch when why is nonempty or off reports true. Either callback may be nil.
// value reads the current state through live; set runs when the user toggles it.
func settingSwitchWhy(key, label, hint string, value, off func() bool, why func() string, set func(bool)) {
	settingSwitchWhyOpts(key, label, hint, settingOpts{off: off, why: why}, value, set)
}

func settingSwitchWhyTip(key, label string, tip *settingTip, value, off func() bool, why func() string, set func(bool)) {
	settingSwitchWhyOpts(key, label, "", settingOpts{off: off, why: why, tip: tip}, value, set)
}

func settingSwitchWhyOpts(key, label, hint string, o settingOpts, value func() bool, set func(bool)) {
	settingRowWith(label, hint, o, func() {
		sw := toggle(value, set).Key("sw-" + key).Label(label)
		if o.off != nil || o.why != nil {
			// Disabled opacity overrides MyGo's automatic dimming, so specify the product of the two factors.
			sw.Disabled(o.dimmed).Style(style.Disabled(style.Opacity(settingsOffAlpha * settingsOffAlpha)))
		}
	})
}

// Follow server updates only while the draft is unedited (text == base). A save failure keeps the input and shows the error inline.
type textDraft struct {
	text, base, errText string
	err                 catalogError
}

func (d *textDraft) clearErr() { d.err, d.errText = nil, "" }

func (a *app) draftText(key, value string) *textDraft {
	if a.settingTexts == nil {
		a.settingTexts = map[string]*textDraft{}
	}
	d := a.settingTexts[key]
	if d == nil {
		d = &textDraft{text: value, base: value}
		a.settingTexts[key] = d
	}
	if d.base != value {
		if d.text == d.base {
			d.text = value
		}
		d.base = value
		d.clearErr()
	}
	if d.err != nil && (d.text != d.errText || d.text == d.base) {
		d.clearErr()
	}
	return d
}

type textOpts struct {
	unit, placeholder string
	width             float32
	wide, number      bool
	password          bool // Secret field, such as an API key: the caller's save action leaves it unchanged when blank and replaces it only with a new value.
	off               bool
	offFn             func() bool // Live form of off, for sections that do not rebuild on save. May be nil.
	why               string      // Disabled reason (see needsOn); any nonempty value also disables editing.
	tip               *settingTip
}

func (a *app) settingText(key, label, hint, value string, o textOpts, save func(string) error) {
	a.settingTextLive(key, label, hint, func() string { return value }, o, save)
}

// settingTextLive reads the draft baseline on demand for sections that do not rebuild on save, so Save and Undo disappear when the draft matches the saved value.
func (a *app) settingTextLive(key, label, hint string, value func() string, o textOpts, save func(string) error) {
	c := ui.Current()
	off := func() bool { return o.off || o.why != "" || o.offFn != nil && o.offFn() }
	m := locales.In(c.Locale())
	d := a.draftText(key, value())
	commit := act(func() {
		if off() || d.text == d.base {
			return
		}
		if err := save(strings.TrimSpace(d.text)); err != nil {
			d.err = func(m locales.Messages) string { return settingsErrorMessage(m, err) }
			d.errText = d.text
			return
		}
		d.clearErr()
		a.draftText(key, value())
	})
	w := o.width
	switch {
	case w > 0:
	case o.wide:
		w = 280
	case o.number:
		w = 110
	default:
		w = 180
	}
	var offFn func() bool
	if o.off || o.why != "" || o.offFn != nil {
		offFn = off
	}
	var whyFn func() string
	if o.why != "" {
		whyFn = func() string { return o.why }
	}
	settingRowWith(label, hint, settingOpts{off: offFn, why: whyFn, tip: o.tip}, func() {
		ui.Row().Key("txt-"+key).Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			dirty := live(func() bool {
				a.draftText(key, value())
				return !off() && d.text != d.base
			})
			ui.Show(dirty, func() {
				settingsTextButton(m.SettingsActionUndo()).OnClick(act(func() {
					d.text = d.base
					d.clearErr()
				}))
				settingsSolidButton("settings-draft-save-"+key, m.SettingsActionSave(), false, commit)
			})
			_, in := kitTextInput(&d.text, kitInputOpts{
				Size: sizeSM, Width: w, Label: label, Placeholder: o.placeholder,
				Unit: o.unit, Password: o.password, DisabledFn: live(off),
				InvalidFn: live(func() bool { return d.err != nil }),
			})
			in.OnSubmit(commit)
		})
	})
	settingsShow(live(func() bool { return d.err != nil }), func() {
		settingsProblem(d.err(m), nil)
	})
}

// Keep the validation error with the draft; localize both the field name and message at render time.
func parseCount(s string, field func(locales.Messages) string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0, catalogError(func(m locales.Messages) string { return m.SettingsErrorCount(field(m)) })
	}
	return n, nil
}

// Use dropdowns for single-choice settings, matching the web app. Return the button so callers can get its position.
func (a *app) settingPick(key, label, hint string, opts [][2]string, value string, off bool, set func(string)) ui.Element {
	return a.settingPickLive(key, label, hint, func() [][2]string { return opts }, func() string { return value }, func() bool { return off }, set)
}

func (a *app) settingPickLive(key, label, hint string, getOpts func() [][2]string, getVal func() string, off func() bool, set func(string)) ui.Element {
	return a.settingPickHinted(key, label, func() string { return hint }, getOpts, getVal, off, set)
}

func (a *app) settingPickTip(key, label string, tip *settingTip, getOpts func() [][2]string, getVal func() string, off func() bool, set func(string)) ui.Element {
	return a.settingPickHintedOpts(key, label, nil, settingOpts{tip: tip}, getOpts, getVal, off, set)
}

// settingPickHinted is a dropdown row whose hint follows the current state.
func (a *app) settingPickHinted(key, label string, hint func() string, getOpts func() [][2]string, getVal func() string, off func() bool, set func(string)) ui.Element {
	return a.settingPickHintedOpts(key, label, hint, settingOpts{}, getOpts, getVal, off, set)
}

func (a *app) settingPickHintedOpts(key, label string, hint func() string, o settingOpts, getOpts func() [][2]string, getVal func() string, off func() bool, set func(string)) ui.Element {
	var b ui.Element
	shown := func() string {
		v := getVal()
		for _, o := range getOpts() {
			if o[0] == v {
				return o[1]
			}
		}
		return v
	}
	settingRowLiveWith(label, hint, o, func() {
		b = a.settingValueMenuLive("pick-"+key, label, shown, off, func() []menuChoice {
			v := getVal()
			opts := getOpts()
			items := make([]menuChoice, 0, len(opts))
			for _, o := range opts {
				o := o
				items = append(items, menuChoice{label: o[1], checkable: true, on: o[0] == v, do: func() { set(o[0]) }})
			}
			return items
		})
	})
	return b
}

// settingValueMenu is an unfilled dropdown at the right of a settings row. It shows only the current value and chevrons, with no width cap.
// When opened, it still morphs into the menu from the trigger.
func (a *app) settingValueMenu(key, label, shown string, off bool, items []menuChoice) ui.Element {
	return a.settingValueMenuLive(key, label, func() string { return shown }, func() bool { return off }, func() []menuChoice { return items })
}

func (a *app) settingValueMenuLive(key, label string, shown func() string, off func() bool, items func() []menuChoice) ui.Element {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	if off == nil {
		off = func() bool { return false }
	}
	hov := ui.NewSignal(false)
	var hovBool bool
	b := ui.ButtonBase().Key(key).Label(func() string { return m.SettingsPickerAria(label, shown()) }).Disabled(off).Style(
		style.Height(32), style.Gap(6), style.Radius(settingsTileR), style.NoShrink(true), style.Align(style.Center),
		style.Disabled(style.Opacity(0.45)),
	)
	b.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	b.Children(func() {
		ui.Text(shown).Style(style.FontSize(fontBody), style.SingleLine(true), style.NoShrink(true), style.TextColor(func() style.Color {
			if hov.Get() && !off() {
				return tk.Ink
			}
			return tk.InkSecondary
		}))
		animIcon(iconChevronsUpDown, 14, iconAnimOpts{Hovered: hov.Get, Opacity: 0.6, Disabled: ui.Untrack(off)})
	})
	glyph := func() {
		ui.Row().Style(style.Width(glyphWidth(b)), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(shown).Style(style.FontSize(fontBody), style.TextColor(tk.InkSecondary), style.SingleLine(true), style.NoShrink(true))
			ui.Icon(iconChevronsUpDown).Style(style.Width(14), style.Height(14), style.Opacity(0.6), style.NoShrink(true))
		})
	}
	a.choiceMenuLive(key, b, style.AnchorTopEnd, label, popSource{tint: style.Transparent, hovered: &hovBool, glyph: glyph}, items)
	return b
}

func (a *app) pickButton(key, label, shown string, off bool, items []menuChoice) ui.Element {
	return a.pickButtonAt(key, label, shown, off, style.AnchorTopEnd, items)
}

func pickButtonFace(b ui.Element) uiTokens {
	tk := kitTokens()
	prefs := kitPrefs()
	bg := tk.SurfaceSubtle
	hover := bg.Mix(tk.SurfaceSelected, 0.65)
	if !prefs.ReduceMotion {
		b.Style(ui.Animate(&kitColorTransition))
	}
	stateFill(b, bg, hover, hover.Mix(tk.SurfacePressed, 0.8))
	b.Style(style.TextColor(tk.Ink))
	if tk.HighContrast {
		b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
	}
	pressSqueeze(b, prefs.ReduceMotion, 0.02)
	return tk
}

// at selects the trigger corner: menus in the right column open to the left, and menus for left-aligned fields open to the right.
func (a *app) pickButtonAt(key, label, shown string, off bool, at style.Anchor, items []menuChoice) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	hov := ui.NewSignal(false)
	var hovBool bool
	b := ui.ButtonBase().Key(key).Label(m.SettingsPickerAria(label, shown)).Disabled(off).Style(
		style.Height(32), style.MaxWidth(240), style.Padding(0, 12, 0, 14), style.Gap(6),
		style.Radius(16), style.NoShrink(true), style.Align(style.Center),
		style.Disabled(style.Opacity(0.45)),
	)
	tk := pickButtonFace(b)
	b.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	b.Children(func() {
		ui.Text(shown).Style(style.FontSize(fontBody), style.TextColor(tk.Ink), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
		animIcon(iconChevronsUpDown, 14, iconAnimOpts{Hovered: hov.Get, Color: tk.Ink, Opacity: 0.6, Disabled: off})
	})
	glyph := func() {
		ui.Row().Style(style.Width(glyphWidth(b)), style.Padding(0, 12, 0, 14), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(shown).Style(style.FontSize(fontBody), style.TextColor(tk.Ink), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
			ui.Icon(iconChevronsUpDown).Style(style.Width(14), style.Height(14), style.Opacity(0.6), style.NoShrink(true))
		})
	}
	a.choiceMenu(key, b, at, label, popSource{glass: false, tint: tk.SurfaceSubtle, hovered: &hovBool, glyph: glyph}, items)
	return b
}

func (a *app) pickButtonAtLive(key, label string, shown func() string, off func() bool, at style.Anchor, items func() []menuChoice) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	hov := ui.NewSignal(false)
	var hovBool bool
	b := ui.ButtonBase().Key(key).Label(func() string { return m.SettingsPickerAria(label, shown()) }).Style(
		style.Height(32), style.MaxWidth(240), style.Padding(0, 12, 0, 14), style.Gap(6),
		style.Radius(16), style.NoShrink(true), style.Align(style.Center),
		style.Disabled(style.Opacity(0.45)),
	)
	tk := pickButtonFace(b)
	disabledNow := false
	if off != nil {
		b.Disabled(off)
		disabledNow = ui.Untrack(off)
	}
	b.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	b.Children(func() {
		ui.Text(shown).Style(style.FontSize(fontBody), style.TextColor(tk.Ink), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
		animIcon(iconChevronsUpDown, 14, iconAnimOpts{Hovered: hov.Get, Color: tk.Ink, Opacity: 0.6, Disabled: disabledNow})
	})
	glyph := func() {
		ui.Row().Style(style.Width(glyphWidth(b)), style.Padding(0, 12, 0, 14), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(shown()).Style(style.FontSize(fontBody), style.TextColor(tk.Ink), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
			ui.Icon(iconChevronsUpDown).Style(style.Width(14), style.Height(14), style.Opacity(0.6), style.NoShrink(true))
		})
	}
	a.choiceMenuLive(key, b, at, label, popSource{glass: false, tint: tk.SurfaceSubtle, hovered: &hovBool, glyph: glyph}, items)
	return b
}

func saveProblem(err string, retry func()) {
	if err != "" {
		settingsProblem(err, retry)
	}
}
