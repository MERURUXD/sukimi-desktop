package main

import (
	"errors"

	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 异步提交后暂存已发内容，待服务端确认写回后再清空输入，失败时保留草稿。
type settingsDrafts struct {
	newCat, newCatSent string
	newCatBefore       int // 提交前同名分类有几个，服务端可能允许重名
	renameID           int // 0 表示没在改名；默认分类的 id 也是 0，但它不能改
	rename             string
	renameSent         bool
	repo, repoSent     string
	repoKey            string // 仓库公钥，仅 Shiki
}

// categoryTabShown 时分类的结果在分栏里原地说，不在页顶再说一遍。
func (a *app) categoryTabShown() bool {
	return a.section == sectionSettings && a.settingsTab == "library"
}

func toolButton(key, label string, icon *ui.SVG, off bool, do func()) {
	// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
	kitIconButton(label, icon, kitButtonOpts{
		Variant:  btnGhost,
		Size:     sizeSM,
		Disabled: off,
	}).OnClick(do)
}

func settingsSolidButton(key, label string, off bool, do func()) {
	// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
	kitButton(label, kitButtonOpts{
		Variant:  btnPrimary,
		Size:     sizeSM,
		Disabled: off,
	}).Style(style.Padding(0, 16)).OnClick(do)
}

func rowText(title, sub string, subColor style.Color) {
	ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(3)).Children(func() {
		ui.Text(title).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
		if sub != "" {
			ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(subColor), style.SingleLine(true))
		}
	})
}

func (a *app) categorySettings() {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	if a.settingsFresh && a.categoryManager != nil {
		a.loadCategoryManager()
	}
	m := a.openCategoryManager()
	d := &a.drafts
	idle := m.action == categoryIdle
	busy := !idle || m.state.loading || a.libraryWriting
	if idle && d.renameSent {
		d.renameSent = false
		if k := m.find(d.renameID); k == nil || k.name == strings.TrimSpace(d.rename) {
			d.renameID = 0
		}
	}
	if idle && d.newCatSent != "" {
		if sameName(m.items, d.newCatSent) > d.newCatBefore {
			d.newCat = ""
		}
		d.newCatSent = ""
	}
	if d.renameID != 0 && m.find(d.renameID) == nil {
		d.renameID = 0
	}
	settingsSection(msgs.SettingsCategories(), "", func() {
		if m.state.loading && !m.state.loaded {
			settingsLoading()
		}
		if m.state.err != nil {
			settingsProblem(m.state.err(locales.In(c.Locale())), a.loadCategoryManager)
		}
		editable := m.visibleItems()
		for _, k := range m.items {
			pos := -1
			for i, e := range editable {
				if e.id == k.id {
					pos = i
				}
			}
			a.manageCategoryRow(m, k, pos, len(editable), busy)
		}
		if m.state.loaded {
			settingsForm(func() {
				// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
				row, in := kitTextInput(&d.newCat, kitInputOpts{Size: sizeSM, Label: msgs.SettingsNewCategoryName(), Placeholder: msgs.SettingsNewCategoryName(), Disabled: busy})
				row.Grow(1)
				in.OnSubmit(a.submitNewCategory)
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				softButton(msgs.SettingsCategoryCreate()).Disabled(busy || strings.TrimSpace(d.newCat) == "").OnClick(a.submitNewCategory)
			})
		}
		if m.actionProblem {
			settingsProblem(m.actionText, nil)
		}
	})
}

func sameName(items []managedCategory, name string) int {
	n := 0
	for _, k := range items {
		if k.name == strings.TrimSpace(name) {
			n++
		}
	}
	return n
}

func (a *app) submitNewCategory() {
	d, m := &a.drafts, a.categoryManager
	if m == nil || strings.TrimSpace(d.newCat) == "" {
		return
	}
	d.newCatSent, d.newCatBefore = d.newCat, sameName(m.items, d.newCat)
	a.createCategory(d.newCat)
}

func (a *app) manageCategoryRow(m *categoryManager, k managedCategory, pos, total int, busy bool) {
	c := ui.Current()
	msgs := locales.In(c.Locale())

	d := &a.drafts
	id := k.id
	// TODO(mygo 1.0): settingsTile no longer takes a context: give the key to the element it makes with .Key
	tile := settingsTile()
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	show := tile.Hovered() || tile.FocusWithin()
	if show && pos >= 0 {
		tk := kitTokens()
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		tile.Background(tk.Surface.Mix(tk.Ink, 0.04))
	}
	deleting := m.remove != nil && m.remove.id == id
	tile.Children(func() {
		ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(8), style.Align(style.Center)).Children(func() {
			switch {
			case deleting:
				rowText(msgs.SettingsCategoryDeletePrompt(k.name), msgs.SettingsCategoryDeleteHint(), style.Palette.TextMuted)
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				softButton(msgs.CommonCancel()).Disabled(!m.action.idle()).OnClick(a.cancelCategoryDeletion)
				settingsSolidButton("settings-category-delete-confirm", msgs.SettingsActionDelete(), busy, a.confirmCategoryDeletion)
			case pos >= 0 && d.renameID == id:
				cancel := func() { d.renameID, d.renameSent = 0, false }
				save := func() {
					d.renameSent = true
					a.renameCategory(id, d.rename)
				}
				// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
				row, in := kitTextInput(&d.rename, kitInputOpts{Size: sizeSM, Label: msgs.SettingsCategoryName(), Disabled: busy})
				row.Grow(1)
				in.AutoFocus().OnSubmit(save).OnShortcut(0, ui.KeyEscape, cancel)
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				softButton(msgs.CommonCancel()).OnClick(cancel)
				settingsSolidButton("settings-category-rename-save", msgs.SettingsActionSave(), busy || strings.TrimSpace(d.rename) == "", save)
			default:
				inc := k.includeInUpdate != backend.InclusionExclude
				meta := msgs.SettingsCategoryCount(k.count)
				name := k.name
				switch {
				case k.isDefault:
					name = msgs.SettingsDefault()
				case pos < 0:
					// 网页版用来存书架的分类，在这里改了网页版会乱
					meta += msgs.SettingsWebShelfSuffix()
				case !inc:
					meta += msgs.SettingsNoUpdateSuffix()
				}
				rowText(name, meta, style.Palette.TextMuted)
				if pos < 0 {
					return
				}
				if show {
					off := busy || m.remove != nil
					toolButton("up", msgs.SettingsMoveCategoryUp(k.name), iconUp, off || pos == 0, func() { a.moveCategory(id, -1) })
					toolButton("down", msgs.SettingsMoveCategoryDown(k.name), iconDown, off || pos == total-1, func() { a.moveCategory(id, 1) })
					toolButton("rename", msgs.SettingsRenameCategory(k.name), iconRename, off, func() {
						d.renameID, d.rename, d.renameSent = id, k.name, false
						m.actionText, m.actionProblem = "", false
					})
					toolButton("delete", msgs.SettingsDeleteCategory(k.name), iconTrash, off, func() { a.requestCategoryDeletion(id) })
				}
				shown := inc
				// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if toggle(&shown).Label(msgs.SettingsCheckCategoryUpdates(k.name)).Style(style.Margin(0, 0, 0, 6)).
					Disabled(busy || m.remove != nil).Changed() && shown != inc {
					a.toggleCategoryUpdate(id)
				}
			}
		})
	})
}

func (a categoryAction) idle() bool { return a == categoryIdle }

func (a *app) extensionSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := c.Theme()
	if a.settingsFresh && a.extensionStores != nil {
		a.loadExtensionStores()
	}
	e := a.openExtensionStores()
	d := &a.drafts
	idle := e.action == extensionStoreIdle
	busy := !idle || e.state.loading || a.extensionBusy()
	if idle && d.repoSent != "" {
		if e.contains(strings.TrimSpace(d.repoSent)) {
			d.repo, d.repoKey = "", ""
		}
		d.repoSent = ""
	}
	settingsSection(m.SettingsExtensionStores(), m.SettingsTrustedRepositories(), func() {
		if e.state.loading && !e.state.loaded {
			settingsLoading()
		}
		if e.state.err != nil {
			settingsProblem(e.state.err(m), a.loadExtensionStores)
		}
		for _, s := range e.items {
			a.storeRow(e, s, busy)
		}
		if e.state.loaded && len(e.items) == 0 {
			settingsNote(m.SettingsNoExtensionStores())
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if e.state.loaded {
			// Shiki 只装用仓库公钥签过名的插件，加仓库时必须给公钥
			signed := a.conn != nil && a.conn.Kind() == backend.Shiki
			empty := strings.TrimSpace(d.repo) == "" || signed && strings.TrimSpace(d.repoKey) == ""
			add := func() {
				if empty {
					return
				}
				d.repoSent = d.repo
				key := ""
				if signed {
					key = d.repoKey
				}
				a.addExtensionStore(d.repo, key)
			}
			label := m.SettingsActionAdd()
			if e.action == extensionStoreAdd {
				label = m.SettingsExtensionAdding()
			}
			input := func(key string, value *string, name, hint string) ui.Element {
				// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
				row, in := kitTextInput(value, kitInputOpts{Size: sizeSM, Label: name, Placeholder: hint, Disabled: busy})
				in.OnSubmit(add)
				return row.Grow(1)
			}
			settingsTile().Children(func() {
				ui.Column().Style(style.Gap(8)).Children(func() {
					if signed {
						input("repo", &d.repo, m.SettingsExtensionStoreAddress(), m.SettingsExtensionStorePlaceholder())
					}
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						if signed {
							input("repo-key", &d.repoKey, m.SettingsExtensionStoreKey(), m.SettingsExtensionStoreKeyPlaceholder())
						} else {
							input("repo", &d.repo, m.SettingsExtensionStoreAddress(), m.SettingsExtensionStorePlaceholder())
						}
						glassButton(ui.ButtonBase().Key("add-repo").Label(label).Style(style.Height(32), style.Padding(0, 16), style.Radius(16)), t, false).Style(style.NoShrink(true)).
							Disabled(busy || empty).
							Children(func() { ui.Text(label).Style(style.FontSize(fontBody), style.SingleLine(true)) }).OnClick(add)
					})
				})
			})
		}
		if e.actionProblem {
			settingsProblem(e.actionText, nil)
		}
	})
}

func (a *app) storeRow(e *extensionStores, s extensionStore, busy bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := c.Theme()
	name := s.name
	if name == "" {
		name = s.indexURL
	}
	removing := e.remove != nil && e.remove.indexURL == s.indexURL
	// TODO(mygo 1.0): settingsListTile no longer takes a context: give the key to the element it makes with .Key
	settingsListTile().Label(name).Children(func() {
		ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(8), style.Align(style.Center)).Children(func() {
			if removing {
				rowText(m.SettingsRemoveExtensionPrompt(name), m.SettingsRemoveExtensionHint(), style.Palette.TextMuted)
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				softButton(m.CommonCancel()).Disabled(e.action != extensionStoreIdle).OnClick(a.cancelExtensionStoreRemoval)
				settingsSolidButton("settings-extension-remove-confirm", m.SettingsRemove(), busy, a.confirmExtensionStoreRemoval)
				return
			}
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(name).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
					if s.legacy {
						ui.Box().Style(style.Height(18), style.Padding(0, 7), style.Radius(9), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(fillColor(t))).Children(func() {
							ui.Text(m.SettingsExtensionLegacy()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
						})
					}
				})
				ui.Text(s.indexURL).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			})
			toolButton("remove", m.SettingsRemoveExtensionTooltip(name), iconClose, busy || e.remove != nil, func() { a.requestExtensionStoreRemoval(s.indexURL) })
		})
	})
}

func (a *app) trackingSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := c.Theme()
	tr := a.trackingData()
	if a.settingsFresh || !tr.loaded && !tr.loading && tr.problem == nil {
		a.loadTrackers()
	}
	_, logins := a.conn.(backend.TrackerLogins)
	note := ""
	if !logins {
		note = m.SettingsTrackingHint()
	}
	settingsSection(m.SettingsTrackingSites(), note, func() {
		if tr.problem != nil {
			var listErr trackerListError
			if errors.As(tr.problem, &listErr) {
				settingsProblem(m.SettingsTrackingLoadError(errorDetail(m, listErr.cause)), a.loadTrackers)
			} else {
				settingsProblem(errorDetail(m, tr.problem), a.loadTrackers)
			}
			return
		}
		if tr.loading && !tr.loaded {
			settingsLoading()
			return
		}
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, k := range tr.trackers {
			state, color := m.SettingsTrackingLoggedIn(), style.Palette.TextMuted
			switch {
			case k.TokenExpired && logins:
				state, color = m.TrackingLoginExpired(), errText(t)
			case k.TokenExpired:
				state, color = m.SettingsTrackingExpired(), errText(t)
			case !k.LoggedIn && logins:
				state = m.TrackingLoggedOut()
			case !k.LoggedIn:
				state = m.SettingsTrackingLoggedOut()
			}
			l := a.trackerLogin
			open := l != nil && l.tracker == k.ID
			// TODO(mygo 1.0): settingsTile no longer takes a context: give the key to the element it makes with .Key
			settingsTile().Children(func() {
				row := ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(12), style.Align(style.Center)).
					Label(m.SettingsTrackingStatus(k.Name, state))
				if !k.LoggedIn && !k.TokenExpired && !logins {
					// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
					row.Style(ui.LiveOpacity(0.55))
				}
				row.Children(func() {
					trackerBadge(k.Name, 30)
					rowText(k.Name, state, color)
					switch {
					case !logins || open:
					case k.LoggedIn && !k.TokenExpired:
						// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
						softButton(m.TrackingLogout()).Disabled(tr.loggingOut != 0).Label(m.TrackingLogoutOf(k.Name)).
							OnClick(func() { a.logoutTracker(k) })
					default:
						// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
						softButton(m.TrackingLogin()).Label(m.TrackingLoginTo(k.Name)).
							OnClick(func() {
								// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
								a.startTrackerLogin(c.Services().OpenURL, k)
							})
					}
				})
				if open {
					a.trackerLoginPanel(l)
				}
			})
		}
	})
}
