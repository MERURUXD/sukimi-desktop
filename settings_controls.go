package main

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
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

func settingSwitch(c *ui.Context, label, hint string, value, off bool) bool {
	return settingSwitchKey(c, label, label, hint, value, off)
}

func settingSwitchKey(c *ui.Context, key, label, hint string, value, off bool) bool {
	return settingSwitchWhy(c, key, label, hint, value, off, "")
}

// needsOn 是设置项因另一项开关没开而变灰的原因，那一项开着时为空。
// 原因挂在整行的悬停提示上（mygo 的提示在禁用的元素上也显示），不另占一行。
func needsOn(m locales.Messages, on bool, setting string) string {
	if on {
		return ""
	}
	return m.SettingsNeedsOn(setting)
}

// settingSwitchWhy 是带变灰原因的开关行：why 非空时也算禁用。
func settingSwitchWhy(c *ui.Context, key, label, hint string, value, off bool, why string) bool {
	off = off || why != ""
	changed := false
	settingRowWith(c, label, hint, settingOpts{off: off, why: why}, func() {
		v := value
		sw := toggle(c.Key("sw-"+key), &v).Label(label).Disabled(off).Shrink(0)
		if off {
			sw.Opacity(settingsOffAlpha)
		}
		changed = sw.Changed() && v != value && !off
	})
	return changed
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

func (a *app) settingText(c *ui.Context, key, label, hint, value string, o textOpts, save func(string) error) {
	o.off = o.off || o.why != ""
	m := locales.In(c.Locale())
	d := a.draftText(key, value)
	commit := func() {
		if o.off || d.text == d.base {
			return
		}
		if err := save(strings.TrimSpace(d.text)); err != nil {
			d.err = func(m locales.Messages) string { return settingsErrorMessage(m, err) }
			d.errText = d.text // 报错只在这一行下面说：用户刚在这里按了保存
			return
		}
		d.clearErr()
	}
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
	settingRowWith(c, label, hint, settingOpts{off: o.off, why: o.why}, func() {
		ui.Row(c.Key("txt-" + key)).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			if d.text != d.base && !o.off {
				softButton(c.Key("settings-draft-undo-"+key), m.SettingsActionUndo()).OnClick(func() {
					d.text = d.base
					d.clearErr()
				})
				settingsSolidButton(c, "settings-draft-save-"+key, m.SettingsActionSave(), false, commit)
			}
			_, in := kitTextInput(c.Key("field"), &d.text, kitInputOpts{Size: sizeSM, Width: w, Label: label, Placeholder: o.placeholder,
				Unit: o.unit, Password: o.password, Disabled: o.off, Invalid: d.err != nil})
			in.OnSubmit(commit)
		})
	})
	if d.err != nil {
		settingsProblem(c, d.err(m), nil)
	}
}

func parseCount(m locales.Messages, s, what string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0, newSettingError(settingsErrCount, what+"要填 0 或正整数", what)
	}
	return n, nil
}

// 设置页的几选一一律用下拉，与网页版一致；返回按钮供调用方取位置。
func (a *app) settingPick(c *ui.Context, key, label, hint string, opts [][2]string, value string, off bool, set func(string)) ui.Element {
	var b ui.Element
	shown := value
	for _, o := range opts {
		if o[0] == value {
			shown = o[1]
		}
	}
	settingRow(c, label, hint, func() {
		items := make([]menuChoice, 0, len(opts))
		for _, o := range opts {
			items = append(items, menuChoice{label: o[1], on: o[0] == value, do: func() { set(o[0]) }})
		}
		b = a.settingValueMenu(c, "pick-"+key, label, shown, off, items)
	})
	return b
}

// settingValueMenu 是设置行右侧的下拉：不画胶囊，只有当前值与上下箭头，宽度随文字，不设上限；
// 点开时仍从这一块水滴变形成菜单。
func (a *app) settingValueMenu(c *ui.Context, key, label, shown string, off bool, items []menuChoice) ui.Element {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	b := ui.ButtonBase(c.Key(key)).Label(m.SettingsPickerAria(label, shown)).Height(32).Gap(6).Radius(settingsTileR).Shrink(0).
		AlignItems(ui.Center).Disabled(off)
	hovered := b.Hovered()
	fg := tk.InkSecondary
	if hovered && !off {
		fg = tk.Ink
	}
	face := func(fg ui.Color) func() {
		return func() {
			ui.Text(c, shown).FontSize(fontBody).TextColor(fg).SingleLine().Shrink(0)
			animIcon(c, iconChevronsUpDown, 14, iconAnimOpts{Hovered: hovered, Opacity: 0.6, Disabled: off})
		}
	}
	b.Children(face(fg))
	if off {
		// 保存中禁用按钮时强制收起菜单
		b.Opacity(0.45)
		if m := a.menus[key]; m != nil {
			m.open = false
		}
	}
	bw := b.Bounds().W
	glyph := func() {
		ui.Row(c).Width(bw).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, shown).FontSize(fontBody).TextColor(tk.InkSecondary).SingleLine().Shrink(0)
			ui.Icon(c, iconChevronsUpDown).Size(14, 14).Opacity(0.6).Shrink(0)
		})
	}
	a.choiceMenu(c, key, b, ui.AnchorTopEnd, label, popSource{tint: ui.Transparent, glyph: glyph}, items)
	return b
}

func (a *app) pickButton(c *ui.Context, key, label, shown string, off bool, items []menuChoice) ui.Element {
	return a.pickButtonAt(c, key, label, shown, off, ui.AnchorTopEnd, items)
}

// at 是菜单对齐按钮的哪个角：靠右的控件列往左展开，靠左排的字段往右展开。
func (a *app) pickButtonAt(c *ui.Context, key, label, shown string, off bool, at ui.Anchor, items []menuChoice) ui.Element {
	t := c.Theme()
	m := locales.In(c.Locale())
	b := glassButton(ui.ButtonBase(c.Key(key)).Label(m.SettingsPickerAria(label, shown)).Height(32).MaxWidth(240).Padding(0, 12, 0, 14).Gap(6).Radius(16).Shrink(0).
		AlignItems(ui.Center), t, false).Disabled(off)
	hovered := b.Hovered()
	b.Children(func() {
		ui.Text(c, shown).FontSize(fontBody).SingleLine().Shrink(1).MinWidth(0)
		animIcon(c, iconChevronsUpDown, 14, iconAnimOpts{Hovered: hovered, Opacity: 0.6, Disabled: off})
	})
	if off {
		// 保存中禁用按钮时强制收起菜单
		b.Opacity(0.45)
		if m := a.menus[key]; m != nil {
			m.open = false
		}
	}
	// 水滴里画按钮的那一份，宽度照按钮，字省略得一样
	bw := b.Bounds().W
	glyph := func() {
		ui.Row(c).Width(bw).Padding(0, 12, 0, 14).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, shown).FontSize(fontBody).SingleLine().Shrink(1).MinWidth(0)
			ui.Icon(c, iconChevronsUpDown).Size(14, 14).Opacity(0.6).Shrink(0)
		})
	}
	a.choiceMenu(c, key, b, at, label, popSource{glass: true, glyph: glyph}, items)
	return b
}

func saveProblem(c *ui.Context, err string, retry func()) {
	if err != "" {
		settingsProblem(c, err, retry)
	}
}
