package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) sourcePrefsSheet() {
	c := ui.Current()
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
	openDialog("source-prefs-sheet", &a.prefsOpen, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Width(560).MaxHeight(640).Padding(20, 12, 20, 12).Radius(sheetR)).Label(title)
		sheetHead(title, func() { a.prefsOpen = false })
		ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0), style.Margin(8, 0, 0, 0)).Children(func() {
			ui.Column().Style(style.Padding(0, 8)).Children(func() {
				switch {
				case p.state.loading:
					spinner().Style(style.Margin(16, 0))
				case p.state.err != nil:
					problemLine(p.state.err(m), a.loadSourcePreferences)
				case len(p.items) == 0 && len(p.login) == 0:
					emptyBlock(m.BrowseSourcePreferencesEmpty(), "").Style(style.Margin(8, 0))
				}
				a.sourceLoginForm(p)
				for i := range p.items {
					if p.items[i].visible {
						a.sourcePrefRow(p, i)
					}
				}
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.actionText != "" {
			s := ui.Text(p.actionText).Style(style.FontSize(fontSmall), style.Margin(12, 8, 0, 8))
			if p.actionFailed {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				s.TextColor(errText(t))
			} else {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				s.TextColor(style.Palette.TextMuted)
			}
		}
	})
}

func (a *app) sourcePrefRow(p *sourcePreferences, i int) {
	c := ui.Current()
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
		col := ui.Column().Style(style.MinWidth(0), style.Gap(2))
		if inRow {
			// TODO(mygo 1.0): .Basis is an attribute now: put s.Basis(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
			col.Grow(1).Basis(0)
		}
		col.Children(func() {
			ui.Text(title).Style(style.FontSize(fontBody), style.FontWeight(500))
			if summary != "" {
				ui.Text(summary).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted))
			}
		})
	}
	box := ui.Column().Key("pref-"+strconv.Itoa(i)).Style(style.Padding(10, 0), style.Gap(10))
	if !row.enabled {
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		box.Style(ui.LiveOpacity(0.45))
	}
	box.Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch row.kind {
		case sourcePrefToggle:
			on := bool(row.value.(sourcePreferenceBool))
			ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
				text(true)
				want := sourcePreferenceBool(!on)
				// 使用临时变量 shown，使界面状态仅在服务端确认后更新。
				// 扩展声明的勾选框偏好同样点了就写，这里一律画成开关，免得用户去找保存按钮。
				shown := on
				// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if toggle(&shown).Label(title).Disabled(off).Changed() && shown != on {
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
			ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
				text(true)
				var items []menuChoice
				for _, o := range row.options {
					v := sourcePreferenceText(o.value)
					items = append(items, menuChoice{label: o.label, on: v == current, do: func() { save(v) }})
				}
				a.pickButton("pref-list-"+title, title, label, off, items)
			})
		case sourcePrefMulti:
			text(false)
			picked, _ := row.value.(sourcePreferenceMulti)
			ui.Row().Style(style.Gap(6), style.Wrap(true)).Label(title).Children(func() {
				for _, o := range row.options {
					on := slices.Contains(picked, o.value)
					next := slices.Clone(picked)
					if on {
						next = slices.DeleteFunc(next, func(v string) bool { return v == o.value })
					} else {
						next = append(next, o.value)
					}
					b := chip(o.label, on).Disabled(off)
					b.OnClick(func() { save(sourcePreferenceMulti(next)) })
				}
			})
		case sourcePrefText, sourcePrefSecret:
			text(false)
			value, _ := row.value.(sourcePreferenceText)
			dirty := row.draft != string(value)
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				o := kitInputOpts{Size: sizeSM, Label: title, Disabled: off, Password: row.kind == sourcePrefSecret}
				if o.Password && row.set {
					o.Placeholder = m.BrowseSourcePreferenceSecretSet()
				}
				// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
				field, in := kitTextInput(&row.draft, o)
				field.Grow(1)
				in.OnSubmit(func() { a.commitPrefText(p, i) })
				if _, ok := a.conn.(backend.SourceLogins); ok && row.kind == sourcePrefSecret && row.set && !dirty {
					// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
					softButton(m.BrowseSourcePreferenceClear()).Disabled(off).OnClick(func() {
						if err := a.clearSourceSecret(i); err != nil {
							p.actionText, p.actionFailed = browseErrorText(m, err), true
						}
					})
				}
				if dirty {
					// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
					softButton(m.BrowseSourcePreferenceUndo()).OnClick(func() { row.draft = string(value) })
					label := m.BrowseSourcePreferenceSave()
					solidFace(ui.ButtonBase().Key("save").Label(label).Style(style.Height(32), style.Padding(0, 16), style.Radius(16)).Disabled(off), style.Palette.Text, 16).
						Children(func() {
							ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.Background))
						}).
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
