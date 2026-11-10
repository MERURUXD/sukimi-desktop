package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// sourcePrefsSheet 是图源页右上角齿轮打开的设置面板。开关、勾选、单选、多选一改就写；文本要点「保存」。
func (a *app) sourcePrefsSheet(c *ui.Context) {
	p := a.sourcePrefs
	if p == nil || !a.prefsOpen {
		return
	}
	t := c.Theme()
	title := "图源设置"
	if p.title != "" {
		title = p.title + " 设置"
	}
	ui.DialogBase(c, &a.prefsOpen, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(560).MaxHeight(640).Padding(20, 12, 20, 12).Radius(sheetR), t, true).Label(title)
		sheetHead(c, title, func() { a.prefsOpen = false })
		ui.Scroll(c).Shrink(1).MinHeight(0).Margin(8, 0, 0, 0).Children(func() {
			ui.Column(c).Padding(0, 8).Children(func() {
				switch {
				case p.state.loading:
					ui.Spinner(c).Margin(16, 0)
				case p.state.err != "":
					ui.Row(c).Gap(10).AlignItems(ui.Center).Margin(8, 0).Children(func() {
						ui.Text(c, p.state.err).FontSize(fontBody).TextColor(t.Danger).Grow(1).SingleLine()
						linkButton(c, "重试", a.loadSourcePreferences)
					})
				case len(p.items) == 0:
					ui.Text(c, "这个图源没有可以改的设置").FontSize(fontBody).TextColor(t.TextMuted).Margin(8, 0)
				}
				for i := range p.items {
					if p.items[i].visible {
						a.sourcePrefRow(c, p, i)
					}
				}
			})
		})
		if p.actionText != "" {
			s := ui.Text(c, p.actionText).FontSize(fontSmall).Margin(12, 8, 0, 8).Wrap()
			if strings.Contains(p.actionText, "失败") {
				s.TextColor(t.Danger)
			} else {
				s.TextColor(t.TextMuted)
			}
		}
	})
}

func (a *app) sourcePrefRow(c *ui.Context, p *sourcePreferences, i int) {
	t := c.Theme()
	row := &p.items[i]
	off := !row.enabled || p.writing
	save := func(v sourcePreferenceValue) {
		if err := a.saveSourcePreference(i, v); err != nil {
			p.actionText = err.Error()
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
		summary = strings.ReplaceAll(summary, "%s", label)
	}
	// inRow：和控件并排时标题占剩下的宽；上下排时不能给 Basis，不然在竖排里变成了高度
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
		case sourcePrefSwitch, sourcePrefCheckBox:
			on := bool(row.value.(sourcePreferenceBool))
			ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
				text(true)
				want := sourcePreferenceBool(!on)
				// 开关跟着服务端的值走，点一下按当前值取反写一次
				shown := on
				if row.kind == sourcePrefSwitch {
					ui.Switch(c.Key("sw"), &shown).Label(title).Disabled(off).OnClick(func() { save(want) })
				} else {
					ui.Checkbox(c.Key("cb"), &shown, "").Label(title).Disabled(off).OnClick(func() { save(want) })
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
			ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
				text(true)
				b := glassButton(ui.ButtonBase(c.Key("list")).Label(title+"："+label).Height(32).Padding(0, 14).Gap(6).Radius(16).Shrink(0).
					MaxWidth(220).AlignItems(ui.Center), t, false).Disabled(off).Children(func() {
					ui.Text(c, label).FontSize(fontBody).SingleLine().Shrink(1).MinWidth(0)
					ui.Icon(c, iconChevronDown).Size(12, 12).Opacity(0.6)
				})
				b.OnClick(func() {
					var items []menuItem
					for _, o := range row.options {
						v := sourcePreferenceText(o.value)
						items = append(items, menuItem{label: o.label, do: func() { save(v) }})
					}
					a.openMenuBelow(b, "pref-list", title, items)
				})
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
		case sourcePrefText:
			text(false)
			value, _ := row.value.(sourcePreferenceText)
			dirty := row.draft != string(value)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c.Key("text"), &row.draft).Label(title).Height(36).Radius(18).Grow(1).MinWidth(0).Disabled(off).
					OnSubmit(func() { a.commitPrefText(p, i) })
				if dirty {
					softButton(c, "撤销").OnClick(func() { row.draft = string(value) })
					ui.ButtonBase(c.Key("save")).Label("保存").Height(32).Padding(0, 16).Radius(16).Background(t.Text).Disabled(off).
						Children(func() { ui.Text(c, "保存").FontSize(fontBody).FontWeight(600).TextColor(t.Background) }).
						OnClick(func() { a.commitPrefText(p, i) })
				}
			})
		}
	})
}

func (a *app) commitPrefText(p *sourcePreferences, i int) {
	if err := a.commitSourcePreferenceText(i); err != nil {
		p.actionText = err.Error()
	}
}
