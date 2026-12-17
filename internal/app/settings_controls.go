package app

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 只标共用的分组，没标的就是只对当前账号生效；旧服务端没有账号，所有人都能改。
// sharedNote 是共用设置组标题下的范围说明：这组改的是整个服务端，或当前账号只能看。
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

// needsOn 是设置项因另一项开关没开而变灰的原因，那一项开着时为空。
// 原因挂在整行的悬停提示上（mygo 的提示在禁用的元素上也显示），不另占一行。
func needsOn(m locales.Messages, on bool, setting string) string {
	if on {
		return ""
	}
	return m.SettingsNeedsOn(setting)
}

// settingSwitchWhy 是带变灰原因的开关行：why 非空时也算禁用。off、why 可为 nil。
// value 读当前值（经 live），set 在用户拨动时调用。
func settingSwitchWhy(key, label, hint string, value, off func() bool, why func() string, set func(bool)) {
	o := settingOpts{off: off, why: why}
	settingRowWith(label, hint, o, func() {
		sw := toggle(value, set).Key("sw-" + key).Label(label)
		if off != nil || why != nil {
			// 禁用态的透明度会替换引擎的自动变淡，两档要乘在一起写。
			sw.Disabled(o.dimmed).Style(style.Disabled(style.Opacity(settingsOffAlpha * settingsOffAlpha)))
		}
	})
}

// 仅在用户未编辑（text == base）时跟随服务端值更新，保存失败保留输入并在原处报错。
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
	password          bool // 留空不改，填新值才替换（如 API Key）
	off               bool
	why               string // 变灰的原因（见 needsOn），非空时也算禁用
}

func (a *app) settingText(key, label, hint, value string, o textOpts, save func(string) error) {
	a.settingTextLive(key, label, hint, func() string { return value }, o, save)
}

// settingTextLive 用于所在分区保存后不重建的文本项：草稿的基准要现取，存下后保存与撤销才收起。
func (a *app) settingTextLive(key, label, hint string, value func() string, o textOpts, save func(string) error) {
	c := ui.Current()
	off := o.off || o.why != ""
	m := locales.In(c.Locale())
	d := a.draftText(key, value())
	commit := act(func() {
		if off || d.text == d.base {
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
	if off {
		offFn = func() bool { return true }
	}
	var whyFn func() string
	if o.why != "" {
		whyFn = func() string { return o.why }
	}
	settingRowWith(label, hint, settingOpts{off: offFn, why: whyFn}, func() {
		ui.Row().Key("txt-"+key).Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			dirty := live(func() bool {
				a.draftText(key, value())
				return !off && d.text != d.base
			})
			ui.Show(dirty, func() {
				softButton(m.SettingsActionUndo()).OnClick(act(func() {
					d.text = d.base
					d.clearErr()
				}))
				settingsSolidButton("settings-draft-save-"+key, m.SettingsActionSave(), false, commit)
			})
			_, in := kitTextInput(&d.text, kitInputOpts{
				Size: sizeSM, Width: w, Label: label, Placeholder: o.placeholder,
				Unit: o.unit, Password: o.password, Disabled: off,
				InvalidFn: live(func() bool { return d.err != nil }),
			})
			in.OnSubmit(commit)
		})
	})
	settingsShow(live(func() bool { return d.err != nil }), func() {
		settingsProblem(d.err(m), nil)
	})
}

// 校验错误随草稿保留；字段名和整句都要等显示时再翻译。
func parseCount(s string, field func(locales.Messages) string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0, catalogError(func(m locales.Messages) string { return m.SettingsErrorCount(field(m)) })
	}
	return n, nil
}

// 设置页的几选一一律用下拉，与网页版一致；返回按钮供调用方取位置。
func (a *app) settingPick(key, label, hint string, opts [][2]string, value string, off bool, set func(string)) ui.Element {
	return a.settingPickLive(key, label, hint, func() [][2]string { return opts }, func() string { return value }, func() bool { return off }, set)
}

func (a *app) settingPickLive(key, label, hint string, getOpts func() [][2]string, getVal func() string, off func() bool, set func(string)) ui.Element {
	return a.settingPickHinted(key, label, func() string { return hint }, getOpts, getVal, off, set)
}

// settingPickHinted 是说明随状态变化的下拉行。
func (a *app) settingPickHinted(key, label string, hint func() string, getOpts func() [][2]string, getVal func() string, off func() bool, set func(string)) ui.Element {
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
	settingRowLive(label, hint, func() {
		b = a.settingValueMenuLive("pick-"+key, label, shown, off, func() []menuChoice {
			v := getVal()
			opts := getOpts()
			items := make([]menuChoice, 0, len(opts))
			for _, o := range opts {
				o := o
				items = append(items, menuChoice{label: o[1], on: o[0] == v, do: func() { set(o[0]) }})
			}
			return items
		})
	})
	return b
}

// settingValueMenu 是设置行右侧的下拉：不画胶囊，只有当前值与上下箭头，宽度随文字，不设上限；
// 点开时仍从这一块水滴变形成菜单。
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
		ui.Row().Style(style.Width(b.Bounds().W), style.Gap(6), style.Align(style.Center)).Children(func() {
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

// at 是菜单对齐按钮的哪个角：靠右的控件列往左展开，靠左排的字段往右展开。
func (a *app) pickButtonAt(key, label, shown string, off bool, at style.Anchor, items []menuChoice) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	hov := ui.NewSignal(false)
	var hovBool bool
	b := glassButton(ui.ButtonBase().Key(key).Label(m.SettingsPickerAria(label, shown)).Disabled(off).Style(
		style.Height(32), style.MaxWidth(240), style.Padding(0, 12, 0, 14), style.Gap(6),
		style.Radius(16), style.NoShrink(true), style.Align(style.Center),
		style.Disabled(style.Opacity(0.45)),
	), t, false)
	b.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	b.Children(func() {
		glassText(shown).Style(style.FontSize(fontBody), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
		glassGlyph(iconChevronsUpDown, 14, iconAnimOpts{Hovered: hov.Get, Opacity: 0.6, Disabled: off})
	})
	glyph := func() {
		ui.Row().Style(style.Width(b.Bounds().W), style.Padding(0, 12, 0, 14), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(shown).Style(style.FontSize(fontBody), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
			ui.Icon(iconChevronsUpDown).Style(style.Width(14), style.Height(14), style.Opacity(0.6), style.NoShrink(true))
		})
	}
	a.choiceMenu(key, b, at, label, popSource{glass: true, hovered: &hovBool, glyph: glyph}, items)
	return b
}

func (a *app) pickButtonAtLive(key, label string, shown func() string, off func() bool, at style.Anchor, items func() []menuChoice) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	hov := ui.NewSignal(false)
	var hovBool bool
	b := glassButton(ui.ButtonBase().Key(key).Label(func() string { return m.SettingsPickerAria(label, shown()) }).Style(
		style.Height(32), style.MaxWidth(240), style.Padding(0, 12, 0, 14), style.Gap(6),
		style.Radius(16), style.NoShrink(true), style.Align(style.Center),
		style.Disabled(style.Opacity(0.45)),
	), t, false)
	disabledNow := false
	if off != nil {
		b.Disabled(off)
		disabledNow = ui.Untrack(off)
	}
	b.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	b.Children(func() {
		glassText(shown).Style(style.FontSize(fontBody), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
		glassGlyph(iconChevronsUpDown, 14, iconAnimOpts{Hovered: hov.Get, Opacity: 0.6, Disabled: disabledNow})
	})
	glyph := func() {
		ui.Row().Style(style.Width(b.Bounds().W), style.Padding(0, 12, 0, 14), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(shown()).Style(style.FontSize(fontBody), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
			ui.Icon(iconChevronsUpDown).Style(style.Width(14), style.Height(14), style.Opacity(0.6), style.NoShrink(true))
		})
	}
	a.choiceMenuLive(key, b, at, label, popSource{glass: true, hovered: &hovBool, glyph: glyph}, items)
	return b
}

func saveProblem(err string, retry func()) {
	if err != "" {
		settingsProblem(err, retry)
	}
}
