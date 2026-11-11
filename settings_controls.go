package main

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// 设置页「服务端设置」各分栏共用的控件：开关、文字或数字输入、下拉选项、共用说明。

// sharedNote 是共用设置组标题下那行字。旧服务端没有账号，谁都能改。
func sharedNote(c *ui.Context, legacy, canManage bool) {
	s := "所有连这台服务端的人共用，改了对大家都生效"
	switch {
	case legacy:
		s = "所有连这台服务端的人共用"
	case !canManage:
		s = "所有连这台服务端的人共用，只有管理员能改"
	}
	settingHint(c, s)
}

func personalNote(c *ui.Context, legacy bool) {
	if !legacy {
		settingHint(c, "只对当前账号生效")
	}
}

// settingSwitch 是右边一个开关的一行，点了返回 true（值由调用方去存）。
func settingSwitch(c *ui.Context, label, hint string, value, off bool) bool {
	changed := false
	settingRow(c, label, hint, func() {
		v := value
		sw := ui.Switch(c.Key("sw-"+label), &v).Label(label).Disabled(off).Shrink(0)
		if off {
			sw.Opacity(0.45)
		}
		changed = sw.Changed() && !off
	})
	return changed
}

// textDraft 是输入框里还没保存的字。服务端上的值变了、而用户没动过时跟着变；保存失败字还在。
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
	width             float32 // 0 时按 wide / 数字给默认宽度
	wide, number      bool
	password          bool // 填新的才替换，留空不改（如 API Key）
	off               bool
}

// settingText 是右边一个输入框的一行。改过之后出现「撤销」「保存」，回车也是保存；
// 点保存时调 save，返回错误就弹提示、字留着。
func (a *app) settingText(c *ui.Context, key, label, hint, value string, o textOpts, save func(string) error) {
	d := a.draftText(key, value)
	commit := func() {
		if o.off || d.text == d.base {
			return
		}
		if err := save(strings.TrimSpace(d.text)); err != nil {
			c.Toast(err.Error())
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
				softButton(c, "撤销").OnClick(func() { d.text = d.base })
				solidButton(c, "保存", false, commit)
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

// parseCount 读非负整数，错了给一句能看懂的话。
func parseCount(s, what string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0, &settingError{what + "要填 0 或正整数"}
	}
	return n, nil
}

type settingError struct{ s string }

func (e *settingError) Error() string { return e.s }

// settingPick 是右边一个下拉的一行：选项多时用玻璃菜单，不铺一长排分段。
func (a *app) settingPick(c *ui.Context, key, label, hint string, opts [][2]string, value string, off bool, set func(string)) {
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
		a.pickButton(c, "pick-"+key, label, shown, off, items)
	})
}

// pickButton 是下拉按钮：显示选中的那项，点开的菜单从按钮里长出来（choiceMenu）。选项字太长时按钮最宽 240，省略。
func (a *app) pickButton(c *ui.Context, key, label, shown string, off bool, items []menuChoice) {
	t := c.Theme()
	face := func() {
		ui.Text(c, shown).FontSize(fontBody).SingleLine().Shrink(1).MinWidth(0)
		ui.Icon(c, iconChevronDown).Size(12, 12).Opacity(0.7).Shrink(0)
	}
	b := glassButton(ui.ButtonBase(c.Key(key)).Label(label+"："+shown).Height(32).MaxWidth(240).Padding(0, 12, 0, 14).Gap(6).Radius(16).Shrink(0).
		AlignItems(ui.Center), t, false).Disabled(off).Children(face)
	if off {
		// 选了一项后在保存，按钮变成不能点：菜单照样缩回按钮里
		b.Opacity(0.45)
		if m := a.menus[key]; m != nil {
			m.open = false
		}
	}
	// 水滴里画按钮的那一份，宽度照按钮，字省略得一样
	glyph := func() {
		ui.Row(c).Width(b.Bounds().W).Padding(0, 12, 0, 14).Gap(6).AlignItems(ui.Center).Children(face)
	}
	a.choiceMenu(c, key, b, ui.AnchorTopEnd, label, popSource{glass: true, glyph: glyph}, items)
}

// settingsSaveState 是一组设置的保存状态：组标题右边转圈，失败时组下面一行红字加重试。
func saveProblem(c *ui.Context, err string, retry func()) {
	if err != "" {
		problemLine(c, err, retry)
	}
}
