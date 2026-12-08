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
	ui.DynamicOn(live(func() *sourcePreferences { return a.sourcePrefs }), a.sourcePrefsDialog)
}

func (a *app) sourcePrefsDialog(p *sourcePreferences) {
	if p == nil {
		return
	}
	ui.Watch(live(func() bool { return a.prefsOpen }), func(open, _ bool) {
		if !open {
			// 无论怎么关上的（Esc、点外面、关闭按钮），没发出的密码与凭据都不留
			p.forgetSecrets()
		}
	})
	ui.Show(live(func() bool { return a.prefsOpen }), func() {
		c := ui.Current()
		t := ui.Untrack(c.Theme)
		m := locales.In(c.Locale())
		title := live(func() string {
			if p.title != "" {
				return m.BrowseSourcePreferencesTitleNamed(p.title)
			}
			return m.BrowseSourcePreferencesTitle()
		})
		openDialog(&a.prefsOpen, func(backdrop, panel ui.Element) {
			sheetEnter(backdrop, panel, sheetDim(t))
			navGlass(panel.Style(style.Width(560), style.MaxHeight(640), style.Padding(20, 12, 20, 12), style.Radius(sheetR))).Label(title)
			sheetHead(title(), act(func() { a.prefsOpen = false }))
			ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0), style.Margin(8, 0, 0, 0)).Children(func() {
				ui.Column().Style(style.Padding(0, 8)).Children(func() {
					ui.Dynamic(func() {
						epoch.Get()
						switch {
						case p.state.loading:
							spinner().Style(style.Margin(16, 0))
						case p.state.err != nil:
							problemLine(p.state.err(m), act(a.loadSourcePreferences))
						case len(p.items) == 0 && len(p.login) == 0:
							emptyBlock(m.BrowseSourcePreferencesEmpty(), "").Style(style.Margin(8, 0))
						}
					})
					a.sourceLoginForm(p)
					ui.Dynamic(func() {
						epoch.Get()
						for i := range p.items {
							if p.items[i].visible {
								a.sourcePrefRow(p, i)
							}
						}
					})
				})
			})
			ui.Show(live(func() bool { return p.actionText != "" }), func() {
				s := ui.Text(live(func() string { return p.actionText })).Style(style.FontSize(fontSmall), style.Margin(12, 8, 0, 8), style.Wrap(true))
				s.Style(style.TextColor(func() style.Color {
					if p.actionFailed {
						return errText(t)
					}
					return style.Palette.TextMuted
				}))
			})
		})
	})
}

func (a *app) sourcePrefRow(p *sourcePreferences, i int) {
	c := ui.Current()
	m := locales.In(c.Locale())
	row := &p.items[i]
	off := live(func() bool { return !row.enabled || p.writing })
	save := func(v sourcePreferenceValue) {
		if err := a.saveSourcePreference(i, v); err != nil {
			p.actionText, p.actionFailed = browseErrorText(m, err), true
		}
	}
	title := row.title
	if title == "" {
		title = row.key
	}
	summary := live(func() string {
		s := row.summary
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
			s = strings.ReplaceAll(s, "%s", label)
		}
		return s
	})
	// inRow 为真时用 Grow(1).Basis(0) 占剩余宽度；竖排时不能设 Basis(0)，否则会压成零高度。
	text := func(inRow bool) {
		col := ui.Column().Style(style.MinWidth(0), style.Gap(2))
		if inRow {
			col.Style(style.Grow(1), style.Basis(0))
		}
		col.Children(func() {
			ui.Text(title).Style(style.FontSize(fontBody), style.FontWeight(500), style.Wrap(true))
			ui.Show(func() bool { return summary() != "" }, func() {
				ui.Text(summary).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted), style.Wrap(true))
			})
		})
	}
	box := ui.Column().Key("pref-"+strconv.Itoa(i)).Style(style.Padding(10, 0), style.Gap(10))
	if !row.enabled {
		box.Style(style.Opacity(0.45))
	}
	box.Children(func() {
		switch row.kind {
		case sourcePrefToggle:
			ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
				text(true)
				toggle(live(func() bool { return bool(row.value.(sourcePreferenceBool)) }), func(v bool) {
					if v != bool(row.value.(sourcePreferenceBool)) {
						save(sourcePreferenceBool(v))
					}
				}).Label(title).Disabled(off)
			})
		case sourcePrefList:
			ui.Dynamic(func() {
				epoch.Get()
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
						o := o
						v := sourcePreferenceText(o.value)
						items = append(items, menuChoice{label: o.label, on: v == current, do: func() { save(v) }})
					}
					a.pickButton("pref-list-"+title, title, label, off(), items)
				})
			})
		case sourcePrefMulti:
			text(false)
			ui.Dynamic(func() {
				epoch.Get()
				picked, _ := row.value.(sourcePreferenceMulti)
				ui.Row().Style(style.Gap(6), style.Wrap(true)).Label(title).Children(func() {
					for _, o := range row.options {
						o := o
						on := slices.Contains(picked, o.value)
						next := slices.Clone(picked)
						if on {
							next = slices.DeleteFunc(next, func(v string) bool { return v == o.value })
						} else {
							next = append(next, o.value)
						}
						chip(o.label, on).Disabled(off).OnClick(act(func() { save(sourcePreferenceMulti(next)) }))
					}
				})
			})
		case sourcePrefText, sourcePrefSecret:
			text(false)
			ui.Dynamic(func() {
				epoch.Get()
				value, _ := row.value.(sourcePreferenceText)
				dirty := live(func() bool { return row.draft != string(value) })
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					o := kitInputOpts{Size: sizeSM, Label: title, DisabledFn: off, Password: row.kind == sourcePrefSecret}
					if o.Password && row.set {
						o.Placeholder = m.BrowseSourcePreferenceSecretSet()
					}
					field, in := kitTextInput(&row.draft, o)
					field.Style(style.Grow(1))
					in.Key("text")
					in.OnSubmit(act(func() { a.commitPrefText(p, i) }))
					ui.Show(live(func() bool {
						_, ok := a.conn.(backend.SourceLogins)
						return ok && row.kind == sourcePrefSecret && row.set && !dirty()
					}), func() {
						softButton(m.BrowseSourcePreferenceClear()).Disabled(off).Key("clear-preference").
							OnClick(act(func() {
								if err := a.clearSourceSecret(i); err != nil {
									p.actionText, p.actionFailed = browseErrorText(m, err), true
								}
							}))
					})
					ui.Show(dirty, func() {
						softButton(m.BrowseSourcePreferenceUndo()).Key("undo-preference").
							OnClick(act(func() { row.draft = string(value) }))
						label := m.BrowseSourcePreferenceSave()
						solidFace(ui.ButtonBase().Key("save").Label(label).Disabled(off).Style(style.Height(32), style.Padding(0, 16), style.Radius(16)), style.Palette.Text, 16).
							Children(func() {
								ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.Background))
							}).
							OnClick(act(func() { a.commitPrefText(p, i) }))
					})
				})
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
