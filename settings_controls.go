package main

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 旧服务端没有账号，所有人都可修改共用设置。
func sharedNote(c *ui.Context, legacy, canManage bool) {
	m := locales.In(c.Locale())
	s := m.SettingsSharedEditable()
	switch {
	case legacy:
		s = m.SettingsSharedLegacy()
	case !canManage:
		s = m.SettingsSharedReadOnly()
	}
	settingHint(c, s)
}

func personalNote(c *ui.Context, legacy bool) {
	if !legacy {
		settingHint(c, locales.In(c.Locale()).SettingsPersonalOnly())
	}
}

func settingSwitch(c *ui.Context, label, hint string, value, off bool) bool {
	return settingSwitchKey(c, label, label, hint, value, off)
}

func settingSwitchKey(c *ui.Context, key, label, hint string, value, off bool) bool {
	changed := false
	settingRow(c, label, hint, func() {
		v := value
		sw := ui.Switch(c.Key("sw-"+key), &v).Label(label).Disabled(off).Shrink(0)
		if off {
			sw.Opacity(0.45)
		}
		changed = sw.Changed() && !off
	})
	return changed
}

// 仅在用户未编辑（text == base）时跟随服务端值更新，保存失败保留输入。
type textDraft struct{ text, base string }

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
	}
	return d
}

type textOpts struct {
	unit, placeholder string
	width             float32
	wide, number      bool
	password          bool // 留空不改，填新值才替换（如 API Key）
	off               bool
}

func (a *app) settingText(c *ui.Context, key, label, hint, value string, o textOpts, save func(string) error) {
	m := locales.In(c.Locale())
	d := a.draftText(key, value)
	commit := func() {
		if o.off || d.text == d.base {
			return
		}
		if err := save(strings.TrimSpace(d.text)); err != nil {
			c.Toast(settingsErrorMessage(m, err))
		}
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
	settingRow(c, label, hint, func() {
		ui.Row(c.Key("txt-" + key)).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			if d.text != d.base && !o.off {
				settingsSoftButton(c, "settings-draft-undo-"+key, m.SettingsActionUndo()).OnClick(func() { d.text = d.base })
				settingsSolidButton(c, "settings-draft-save-"+key, m.SettingsActionSave(), false, commit)
			}
			in := ui.TextInput(c.Key("in"), &d.text).Label(label).Width(w).Height(34).Radius(17).FontSize(fontBody).Disabled(o.off).OnSubmit(commit)
			if o.placeholder != "" {
				in.Placeholder(o.placeholder)
			}
			if o.password {
				in.Password()
			}
			if o.off {
				in.Opacity(0.45)
			}
			if o.unit != "" {
				ui.Text(c, o.unit).FontSize(fontSmall).TextColor(c.Theme().TextMuted).Shrink(0)
			}
		})
	})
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
		b = a.pickButton(c, "pick-"+key, label, shown, off, items)
	})
	return b
}

func (a *app) pickButton(c *ui.Context, key, label, shown string, off bool, items []menuChoice) ui.Element {
	return a.pickButtonAt(c, key, label, shown, off, ui.AnchorTopEnd, items)
}

var iconChevronsUpDown = lucide(`<path d="m7 15 5 5 5-5"/><path d="m7 9 5-5 5 5"/>`)

// at 是菜单对齐按钮的哪个角：靠右的控件列往左展开，靠左排的字段往右展开。
func (a *app) pickButtonAt(c *ui.Context, key, label, shown string, off bool, at ui.Anchor, items []menuChoice) ui.Element {
	t := c.Theme()
	m := locales.In(c.Locale())
	face := func() {
		ui.Text(c, shown).FontSize(fontBody).SingleLine().Shrink(1).MinWidth(0)
		ui.Icon(c, iconChevronsUpDown).Size(14, 14).Opacity(0.6).Shrink(0)
	}
	b := glassButton(ui.ButtonBase(c.Key(key)).Label(m.SettingsPickerAria(label, shown)).Height(32).MaxWidth(240).Padding(0, 12, 0, 14).Gap(6).Radius(16).Shrink(0).
		AlignItems(ui.Center), t, false).Disabled(off).Children(face)
	if off {
		// 保存中禁用按钮时强制收起菜单
		b.Opacity(0.45)
		if m := a.menus[key]; m != nil {
			m.open = false
		}
	}
	// 水滴里画按钮的那一份，宽度照按钮，字省略得一样
	glyph := func() {
		ui.Row(c).Width(b.Bounds().W).Padding(0, 12, 0, 14).Gap(6).AlignItems(ui.Center).Children(face)
	}
	a.choiceMenu(c, key, b, at, label, popSource{glass: true, glyph: glyph}, items)
	return b
}

func settingsSoftButton(c *ui.Context, key, label string) ui.Element {
	t := c.Theme()
	return glassButton(ui.ButtonBase(c.Key(key)).Label(label).Height(32).Padding(0, 16).Radius(16), t, false).
		Children(func() { ui.Text(c, label).FontSize(fontBody).SingleLine() })
}

func saveProblem(c *ui.Context, err string, retry func()) {
	if err != "" {
		problemLine(c, err, retry)
	}
}
