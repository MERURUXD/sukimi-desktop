package app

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
			// Dismissing by Escape, click-outside, or Close clears any unsent password or credential drafts.
			p.forgetSecrets()
		}
	})
	ui.Show(live(func() bool { return a.prefsOpen }), func() {
		c := ui.Current()
		t := ui.Untrack(c.Theme)
		m := locales.In(c.Locale())
		titleText := func() string {
			if p.title != "" {
				return m.BrowseSourcePreferencesTitleNamed(p.title)
			}
			return m.BrowseSourcePreferencesTitle()
		}
		title := live(titleText)
		openDialog(&a.prefsOpen, func(backdrop, panel ui.Element) {
			sheetEnter(backdrop, panel, sheetDim(t))
			panelGlass(panel.Style(style.Width(560), style.MaxHeight(sheetMaxHeightFunc(c.Size(), 640, 280)), style.Padding(20, 12, 20, 12), style.Radius(sheetR))).Label(title)
			sheetHead(title, act(func() { a.prefsOpen = false }))
			ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0), barLane(8, 12)).Children(func() {
				ui.Column().Style(style.Padding(0, 8)).Children(func() {
					type statusKey struct {
						loading bool
						errText string
						empty   bool
					}
					ui.DynamicOn(live(func() statusKey {
						var k statusKey
						k.loading = p.state.loading
						if p.state.err != nil {
							k.errText = p.state.err(m)
						}
						k.empty = len(p.items) == 0 && len(p.login) == 0
						return k
					}), func(statusKey) {
						switch {
						case p.state.loading:
							spinner().Style(style.Margin(16, 0))
						case p.state.err != nil:
							problemLine(p.state.err(m), act(a.loadSourcePreferences))
						case len(p.items) == 0 && len(p.login) == 0:
							panelEmpty(m.BrowseSourcePreferencesEmpty(), "").Style(style.Margin(8, 0))
						}
					})
					a.sourceLoginForm(p)
					// Rebuild only when the slice is replaced or visible rows change; do not tear down inputs while typing or opening a dropdown.
					type itemsKey struct {
						first *sourcePreference
						sig   string
					}
					ui.DynamicOn(live(func() itemsKey {
						var k itemsKey
						if len(p.items) > 0 {
							k.first = &p.items[0]
						}
						var sb strings.Builder
						for i := range p.items {
							if !p.items[i].visible {
								continue
							}
							sb.WriteString(strconv.Itoa(i))
							sb.WriteByte(':')
							sb.WriteString(string(p.items[i].kind))
							sb.WriteByte(':')
							sb.WriteString(p.items[i].key)
							sb.WriteByte(':')
							sb.WriteString(p.items[i].title)
							sb.WriteByte('\x00')
						}
						k.sig = sb.String()
						return k
					}), func(itemsKey) {
						for i := range p.items {
							if p.items[i].visible {
								a.sourcePrefRow(p, i)
							}
						}
					})
				})
			})
			ui.Show(live(func() bool { return p.actionStatus != nil }), func() {
				s := ui.Text(live(func() string { return p.actionStatus.text(m) })).Style(style.FontSize(fontSmall), style.Margin(12, 8, 0, 8), style.Wrap(true))
				s.Style(style.TextColor(live(func() style.Color {
					if p.actionFailed {
						return errText(t)
					}
					return panelMuted()
				})))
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
			p.validationFailed(err)
		}
	}
	title := row.title
	if title == "" {
		title = row.key
	}
	summary := live(func() string {
		s := row.summary
		if v, ok := row.value.(sourcePreferenceText); ok && row.kind == sourcePrefList {
			// The Android summary placeholder %s represents the selected value.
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
	// In a row, Grow(1).Basis(0) fills the remaining width. Avoid Basis(0) in a column because it would collapse the input vertically.
	text := func(inRow bool) {
		col := ui.Column().Style(style.MinWidth(0), style.Gap(2))
		if inRow {
			col.Style(style.Grow(1), style.Basis(0))
		}
		col.Children(func() {
			ui.Text(title).Style(style.FontSize(fontBody), style.FontWeight(500), style.Wrap(true))
			ui.Show(func() bool { return summary() != "" }, func() {
				ui.Text(summary).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(panelMuted()), style.Wrap(true))
			})
		})
	}
	box := ui.Column().Key("pref-"+strconv.Itoa(i)).Style(
		style.Padding(10, 0), style.Gap(10),
		style.Opacity(live(func() float32 { return pickAlpha(row.enabled, 1, 0.45) })),
	)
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
			type listKey struct {
				current string
				off     bool
				opts    string
			}
			ui.DynamicOn(live(func() listKey {
				current, _ := row.value.(sourcePreferenceText)
				var sb strings.Builder
				for _, o := range row.options {
					sb.WriteString(o.value)
					sb.WriteByte('\x00')
					sb.WriteString(o.label)
					sb.WriteByte('\x01')
				}
				return listKey{current: string(current), off: off(), opts: sb.String()}
			}), func(k listKey) {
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
						items = append(items, menuChoice{label: o.label, checkable: true, on: v == current, do: func() { save(v) }})
					}
					a.pickButton("pref-list-"+title, title, label, k.off, items)
				})
			})
		case sourcePrefMulti:
			text(false)
			ui.DynamicOn(live(func() string {
				picked, _ := row.value.(sourcePreferenceMulti)
				return strings.Join(picked, "\x00")
			}), func(string) {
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
						filterChip(o.label, chipIs(on), chipOpts{}).Disabled(off).OnClick(act(func() { save(sourcePreferenceMulti(next)) }))
					}
				})
			})
		case sourcePrefText, sourcePrefSecret:
			text(false)
			// Rebuild only when the secret's stored/not-stored status changes, to refresh the placeholder. Keep the input mounted while row.draft changes.
			ui.DynamicOn(live(func() bool { return row.kind == sourcePrefSecret && row.set }), func(secretSet bool) {
				dirty := live(func() bool {
					value, _ := row.value.(sourcePreferenceText)
					return row.draft != string(value)
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					o := kitInputOpts{Size: sizeSM, Label: title, DisabledFn: off, Password: row.kind == sourcePrefSecret}
					if secretSet {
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
						textButton(m.BrowseSourcePreferenceClear(), kitButtonOpts{}).Disabled(off).Key("clear-preference").
							OnClick(act(func() {
								if err := a.clearSourceSecret(i); err != nil {
									p.validationFailed(err)
								}
							}))
					})
					ui.Show(dirty, func() {
						textButton(m.BrowseSourcePreferenceUndo(), kitButtonOpts{}).Key("undo-preference").
							OnClick(act(func() {
								value, _ := row.value.(sourcePreferenceText)
								row.draft = string(value)
							}))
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
		p.validationFailed(err)
	}
}
