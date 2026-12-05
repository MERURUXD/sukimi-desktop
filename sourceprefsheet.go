package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func (a *app) sourcePrefsSheet(c *ui.Context) {
	p := a.sourcePrefs
	if p == nil {
		return
	}
	if !a.prefsOpen {
		// 无论怎么关上的（Esc、点外面、关闭按钮），没发出的密码与凭据都不留
		p.forgetSecrets()
		return
	}
	t, m := c.Theme(), locales.In(c.Locale())
	title := m.BrowseSourcePreferencesTitle()
	if p.title != "" {
		title = m.BrowseSourcePreferencesTitleNamed(p.title)
	}
	openDialog(c, "source-prefs-sheet", &a.prefsOpen, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(560).MaxHeight(640).Padding(20, 12, 20, 12).Radius(sheetR)).Label(title)
		sheetHead(c, title, func() { a.prefsOpen = false })
		ui.Scroll(c).Shrink(1).MinHeight(0).Margin(8, 0, 0, 0).Children(func() {
			ui.Column(c).Padding(0, 8).Children(func() {
				switch {
				case p.state.loading:
					ui.Spinner(c).Margin(16, 0)
				case p.state.err != nil:
					problemLine(c, p.state.err(m), a.loadSourcePreferences)
				case len(p.items) == 0 && len(p.login) == 0:
					emptyBlock(c, m.BrowseSourcePreferencesEmpty(), "").Margin(8, 0)
				}
				a.sourceLoginForm(c, p)
				for i := range p.items {
					if p.items[i].visible {
						a.sourcePrefRow(c, p, i)
					}
				}
			})
		})
		if p.actionText != "" {
			s := ui.Text(c, p.actionText).FontSize(fontSmall).Margin(12, 8, 0, 8).Wrap()
			if p.actionFailed {
				s.TextColor(errText(t))
			} else {
				s.TextColor(t.TextMuted)
			}
		}
	})
}

func (a *app) sourcePrefRow(c *ui.Context, p *sourcePreferences, i int) {
	t, m := c.Theme(), locales.In(c.Locale())
	row := &p.items[i]
	off := !row.enabled || p.writing
	save := func(v sourcePreferenceValue) {
		if err := a.saveSourcePreference(i, v); err != nil {
			p.actionText, p.actionFailed = browseErrorText(m, err), true
		}
	}
	title := row.title
	if title == "" {
		title = row.key
	}
	summary := row.summary
	if v, ok := row.value.(sourcePreferenceText); ok && row.kind == sourcePrefList {
		// 安卓的摘要里 %s 是当前选中项
		label := string(v)
		for _, o := range row.choices() {
			if o.value == string(v) {
				label = o.label
			}
		}
		if label == "" {
			label = m.BrowseSourcePreferenceUnselected()
		}
		summary = strings.ReplaceAll(summary, "%s", label)
	}
	// inRow 为真时用 Grow(1).Basis(0) 占剩余宽度；竖排时不能设 Basis(0)，否则会压成零高度。
	text := func(inRow bool) {
		col := ui.Column(c).MinWidth(0).Gap(2)
		if inRow {
			col.Grow(1).Basis(0)
		}
		col.Children(func() {
			ui.Text(c, title).FontSize(fontBody).FontWeight(500).Wrap()
			if summary != "" {
				ui.Text(c, summary).FontSize(fontSmall).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
			}
		})
	}
	box := ui.Column(c.Key("pref-"+strconv.Itoa(i))).Padding(10, 0).Gap(10)
	if !row.enabled {
		box.Opacity(0.45)
	}
	box.Children(func() {
		switch row.kind {
		case sourcePrefToggle:
			on := bool(row.value.(sourcePreferenceBool))
			ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
				text(true)
				want := sourcePreferenceBool(!on)
				// 使用临时变量 shown，使界面状态仅在服务端确认后更新。
				// 扩展声明的勾选框偏好同样点了就写，这里一律画成开关，免得用户去找保存按钮。
				shown := on
				if toggle(c.Key("sw"), &shown).Label(title).Disabled(off).Changed() && shown != on {
					save(want)
				}
			})
		case sourcePrefList:
			current, _ := row.value.(sourcePreferenceText)
			label := string(current)
			for _, o := range row.choices() {
				if o.value == string(current) {
					label = o.label
				}
			}
			if label == "" {
				label = m.BrowseSourcePreferenceUnselected()
			}
			ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
				text(true)
				var items []menuChoice
				for _, o := range row.options {
					v := sourcePreferenceText(o.value)
					items = append(items, menuChoice{label: o.label, on: v == current, do: func() { save(v) }})
				}
				a.pickButton(c, "pref-list-"+title, title, label, off, items)
			})
		case sourcePrefMulti:
			text(false)
			picked, _ := row.value.(sourcePreferenceMulti)
			ui.Row(c).Gap(6).Wrap().Label(title).Children(func() {
				for _, o := range row.options {
					on := slices.Contains(picked, o.value)
					next := slices.Clone(picked)
					if on {
						next = slices.DeleteFunc(next, func(v string) bool { return v == o.value })
					} else {
						next = append(next, o.value)
					}
					b := chip(c, o.label, on).Disabled(off)
					b.OnClick(func() { save(sourcePreferenceMulti(next)) })
				}
			})
		case sourcePrefText, sourcePrefSecret:
			text(false)
			value, _ := row.value.(sourcePreferenceText)
			dirty := row.draft != string(value)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				o := kitInputOpts{Size: sizeSM, Label: title, Disabled: off, Password: row.kind == sourcePrefSecret}
				if o.Password && row.set {
					o.Placeholder = m.BrowseSourcePreferenceSecretSet()
				}
				field, in := kitTextInput(c.Key("text"), &row.draft, o)
				field.Grow(1)
				in.OnSubmit(func() { a.commitPrefText(p, i) })
				if _, ok := a.conn.(backend.SourceLogins); ok && row.kind == sourcePrefSecret && row.set && !dirty {
					softButton(c.Key("clear-preference"), m.BrowseSourcePreferenceClear()).Disabled(off).OnClick(func() {
						if err := a.clearSourceSecret(i); err != nil {
							p.actionText, p.actionFailed = browseErrorText(m, err), true
						}
					})
				}
				if dirty {
					softButton(c.Key("undo-preference"), m.BrowseSourcePreferenceUndo()).OnClick(func() { row.draft = string(value) })
					label := m.BrowseSourcePreferenceSave()
					solidFace(c, ui.ButtonBase(c.Key("save")).Label(label).Height(32).Padding(0, 16).Radius(16).Disabled(off), t.Text, 16).
						Children(func() { ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(t.Background) }).
						OnClick(func() { a.commitPrefText(p, i) })
				}
			})
		default:
			text(false)
		}
	})
}

func (a *app) commitPrefText(p *sourcePreferences, i int) {
	if err := a.commitSourcePreferenceText(i); err != nil {
		p.actionText, p.actionFailed = browseErrorText(a.messages(), err), true
	}
}
