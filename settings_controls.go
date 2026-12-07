package main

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
	unported("settings_controls.go:app.settingText")
}

func parseCount(m locales.Messages, s, what string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0, newSettingError(settingsErrCount, what+"要填 0 或正整数", what)
	}
	return n, nil
}

// 设置页的几选一一律用下拉，与网页版一致；返回按钮供调用方取位置。
func (a *app) settingPick(key, label, hint string, opts [][2]string, value string, off bool, set func(string)) ui.Element {
	var b ui.Element
	shown := value
	for _, o := range opts {
		if o[0] == value {
			shown = o[1]
		}
	}
	settingRow(label, hint, func() {
		items := make([]menuChoice, 0, len(opts))
		for _, o := range opts {
			items = append(items, menuChoice{label: o[1], on: o[0] == value, do: func() { set(o[0]) }})
		}
		b = a.settingValueMenu("pick-"+key, label, shown, off, items)
	})
	return b
}

// settingValueMenu 是设置行右侧的下拉：不画胶囊，只有当前值与上下箭头，宽度随文字，不设上限；
// 点开时仍从这一块水滴变形成菜单。
func (a *app) settingValueMenu(key, label, shown string, off bool, items []menuChoice) ui.Element {
	panic(unported("settings_controls.go:app.settingValueMenu"))
}

func (a *app) pickButton(key, label, shown string, off bool, items []menuChoice) ui.Element {
	return a.pickButtonAt(key, label, shown, off, style.AnchorTopEnd, items)
}

// at 是菜单对齐按钮的哪个角：靠右的控件列往左展开，靠左排的字段往右展开。
func (a *app) pickButtonAt(key, label, shown string, off bool, at style.Anchor, items []menuChoice) ui.Element {
	panic(unported("settings_controls.go:app.pickButtonAt"))
}

func saveProblem(err string, retry func()) {
	if err != "" {
		settingsProblem(err, retry)
	}
}
