package main

import (
	"errors"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

var (
	iconUp     = lucide(`<path d="m18 15-6-6-6 6"/>`)
	iconRename = lucide(`<path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/>`)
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

func spinRight(c *ui.Context, busy bool) func() {
	if !busy {
		return nil
	}
	return func() { ui.Spinner(c).Size(12, 12).Opacity(0.6) }
}

func toolButton(c *ui.Context, key, label string, icon *ui.SVG, off bool, do func()) {
	b := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(label).Size(30, 30).Radius(15).Center().Shrink(0).Disabled(off).
		Children(func() {
			i := ui.Icon(c, icon).Size(14, 14).Opacity(0.75)
			if off {
				i.Opacity(0.25)
			}
		})
	if b.Hovered() && !off {
		b.Background(ui.RGBA(128, 128, 128, 0.2))
	}
	b.OnClick(do)
}

func settingsSolidButton(c *ui.Context, key, label string, off bool, do func()) {
	t := c.Theme()
	ui.ButtonBase(c.Key("solid-"+key)).Label(label).Height(32).Padding(0, 16).Radius(16).Shrink(0).Background(t.Text).Disabled(off).
		Children(func() { ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(t.Background).SingleLine() }).
		OnClick(do)
}

func rowText(c *ui.Context, title, sub string, subColor ui.Color) {
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
		ui.Text(c, title).FontSize(fontBody).FontWeight(500).SingleLine()
		if sub != "" {
			ui.Text(c, sub).FontSize(fontSmall).TextColor(subColor).SingleLine()
		}
	})
}

func (a *app) categorySettings(c *ui.Context) {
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
	sectionHead(c, msgs.SettingsCategories(), "", spinRight(c, busy && m.state.loaded)).Margin(30, 0, 6, 0)
	if m.state.loading && !m.state.loaded {
		ui.Spinner(c).Margin(12, 0)
	}
	if m.state.err != nil {
		problemLine(c, m.state.err(locales.In(c.Locale())), a.loadCategoryManager)
	}
	editable := m.visibleItems()
	for _, k := range m.items {
		pos := -1
		for i, e := range editable {
			if e.id == k.id {
				pos = i
			}
		}
		a.manageCategoryRow(c, m, k, pos, len(editable), busy)
	}
	if m.state.loaded {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(12, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key("new-cat"), &d.newCat).Label(msgs.SettingsNewCategoryName()).Placeholder(msgs.SettingsNewCategoryName()).Height(36).Radius(18).
				Grow(1).MinWidth(0).Disabled(busy).OnSubmit(a.submitNewCategory)
			softButton(c.Key("settings-category-create"), msgs.SettingsCategoryCreate()).Disabled(busy || strings.TrimSpace(d.newCat) == "").OnClick(a.submitNewCategory)
		})
	}
	if m.actionProblem {
		problemLine(c, m.actionText, nil)
	}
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

func (a *app) manageCategoryRow(c *ui.Context, m *categoryManager, k managedCategory, pos, total int, busy bool) {
	msgs := locales.In(c.Locale())
	t := c.Theme()
	d := &a.drafts
	id := k.id
	row := ui.Row(c.Key("cat"+strconv.Itoa(id))).MinHeight(52).Padding(6, 10).Gap(8).Radius(rowR).AlignItems(ui.Center)
	show := row.Hovered() || row.FocusWithin()
	if show && pos >= 0 {
		row.Background(rowHover)
	}
	deleting := m.remove != nil && m.remove.id == id
	row.Children(func() {
		switch {
		case deleting:
			rowText(c, msgs.SettingsCategoryDeletePrompt(k.name), msgs.SettingsCategoryDeleteHint(), t.TextMuted)
			softButton(c.Key("settings-category-delete-cancel"), msgs.CommonCancel()).Disabled(!m.action.idle()).OnClick(a.cancelCategoryDeletion)
			settingsSolidButton(c, "settings-category-delete-confirm", msgs.SettingsActionDelete(), busy, a.confirmCategoryDeletion)
		case pos >= 0 && d.renameID == id:
			cancel := func() { d.renameID, d.renameSent = 0, false }
			save := func() {
				d.renameSent = true
				a.renameCategory(id, d.rename)
			}
			ui.TextInput(c.Key("rename"), &d.rename).Label(msgs.SettingsCategoryName()).Height(36).Radius(18).Grow(1).MinWidth(0).AutoFocus().
				Disabled(busy).OnSubmit(save).OnShortcut(0, ui.KeyEscape, cancel)
			softButton(c.Key("settings-category-rename-cancel"), msgs.CommonCancel()).OnClick(cancel)
			settingsSolidButton(c, "settings-category-rename-save", msgs.SettingsActionSave(), busy || strings.TrimSpace(d.rename) == "", save)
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
			rowText(c, name, meta, t.TextMuted)
			if pos < 0 {
				return
			}
			if show {
				off := busy || m.remove != nil
				toolButton(c, "up", msgs.SettingsMoveCategoryUp(k.name), iconUp, off || pos == 0, func() { a.moveCategory(id, -1) })
				toolButton(c, "down", msgs.SettingsMoveCategoryDown(k.name), iconDown, off || pos == total-1, func() { a.moveCategory(id, 1) })
				toolButton(c, "rename", msgs.SettingsRenameCategory(k.name), iconRename, off, func() {
					d.renameID, d.rename, d.renameSent = id, k.name, false
					m.actionText, m.actionProblem = "", false
				})
				toolButton(c, "delete", msgs.SettingsDeleteCategory(k.name), iconTrash, off, func() { a.requestCategoryDeletion(id) })
			}
			shown := inc
			toggle(c.Key("inc"), &shown).Label(msgs.SettingsCheckCategoryUpdates(k.name)).Margin(0, 0, 0, 6).
				Disabled(busy || m.remove != nil).OnClick(func() { a.toggleCategoryUpdate(id) })
		}
	})
}

func (a categoryAction) idle() bool { return a == categoryIdle }

func (a *app) extensionSettings(c *ui.Context) {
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
	sectionHead(c, m.SettingsExtensionStores(), "", spinRight(c, !idle)).Margin(30, 0, 6, 0)
	settingHint(c, m.SettingsTrustedRepositories())
	if e.state.loading && !e.state.loaded {
		ui.Spinner(c).Margin(12, 0)
	}
	if e.state.err != nil {
		problemLine(c, e.state.err(m), a.loadExtensionStores)
	}
	ui.Column(c).Margin(6, 0, 0, 0).Children(func() {
		for _, s := range e.items {
			a.storeRow(c, e, s, busy)
		}
	})
	if e.state.loaded && len(e.items) == 0 {
		ui.Text(c, m.SettingsNoExtensionStores()).FontSize(fontBody).TextColor(t.TextMuted).Wrap().Margin(8, 0, 0, 0)
	}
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
			return ui.TextInput(c.Key(key), value).Label(name).Placeholder(hint).
				Height(36).Radius(18).Grow(1).MinWidth(0).Disabled(busy).OnSubmit(add)
		}
		top := float32(12)
		if signed {
			input("repo", &d.repo, m.SettingsExtensionStoreAddress(), m.SettingsExtensionStorePlaceholder()).Margin(12, 0, 0, 0)
			top = 8
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(top, 0, 0, 0).Children(func() {
			if signed {
				input("repo-key", &d.repoKey, m.SettingsExtensionStoreKey(), m.SettingsExtensionStoreKeyPlaceholder())
			} else {
				input("repo", &d.repo, m.SettingsExtensionStoreAddress(), m.SettingsExtensionStorePlaceholder())
			}
			glassButton(ui.ButtonBase(c.Key("add-repo")).Label(label).Height(32).Padding(0, 16).Radius(16), t, false).Shrink(0).
				Disabled(busy || empty).
				Children(func() { ui.Text(c, label).FontSize(fontBody).SingleLine() }).OnClick(add)
		})
	}
	if e.actionProblem {
		problemLine(c, e.actionText, nil)
	}
}

func (a *app) storeRow(c *ui.Context, e *extensionStores, s extensionStore, busy bool) {
	m := locales.In(c.Locale())
	t := c.Theme()
	name := s.name
	if name == "" {
		name = s.indexURL
	}
	removing := e.remove != nil && e.remove.indexURL == s.indexURL
	ui.Row(c.Key("repo-"+s.indexURL)).MinHeight(52).Padding(6, 10).Gap(8).Radius(rowR).AlignItems(ui.Center).Label(name).Children(func() {
		if removing {
			rowText(c, m.SettingsRemoveExtensionPrompt(name), m.SettingsRemoveExtensionHint(), t.TextMuted)
			softButton(c.Key("settings-extension-remove-cancel"), m.CommonCancel()).Disabled(e.action != extensionStoreIdle).OnClick(a.cancelExtensionStoreRemoval)
			settingsSolidButton(c, "settings-extension-remove-confirm", m.SettingsRemove(), busy, a.confirmExtensionStoreRemoval)
			return
		}
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, name).FontSize(fontBody).FontWeight(500).SingleLine().Shrink(1).MinWidth(0)
				if s.legacy {
					ui.Box(c).Height(18).Padding(0, 7).Radius(9).Center().Shrink(0).Background(fillColor(t)).Children(func() {
						ui.Text(c, m.SettingsExtensionLegacy()).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted)
					})
				}
			})
			ui.Text(c, s.indexURL).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
		toolButton(c, "remove", m.SettingsRemoveExtensionTooltip(name), iconClose, busy || e.remove != nil, func() { a.requestExtensionStoreRemoval(s.indexURL) })
	})
}

func (a *app) trackingSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	t := c.Theme()
	tr := a.trackingData()
	if a.settingsFresh || !tr.loaded && !tr.loading && tr.problem == nil {
		a.loadTrackers()
	}
	sectionHead(c, m.SettingsTrackingSites(), "", spinRight(c, tr.loading && tr.loaded)).Margin(30, 0, 6, 0)
	settingHint(c, m.SettingsTrackingHint())
	if tr.problem != nil {
		var listErr trackerListError
		if errors.As(tr.problem, &listErr) {
			problemLine(c, m.SettingsTrackingLoadError(errorDetail(m, listErr.cause)), a.loadTrackers)
		} else {
			problemLine(c, errorDetail(m, tr.problem), a.loadTrackers)
		}
		return
	}
	if tr.loading && !tr.loaded {
		ui.Spinner(c).Margin(12, 0)
		return
	}
	ui.Column(c).Margin(6, 0, 0, 0).Children(func() {
		for _, k := range tr.trackers {
			state, color := m.SettingsTrackingLoggedIn(), t.TextMuted
			switch {
			case k.TokenExpired:
				state, color = m.SettingsTrackingExpired(), errText(t)
			case !k.LoggedIn:
				state = m.SettingsTrackingLoggedOut()
			}
			row := ui.Row(c.Key("tracker"+strconv.Itoa(k.ID))).MinHeight(52).Padding(6, 10).Gap(12).AlignItems(ui.Center).
				Label(m.SettingsTrackingStatus(k.Name, state))
			if !k.LoggedIn && !k.TokenExpired {
				row.Opacity(0.55)
			}
			row.Children(func() {
				trackerBadge(c, k.Name, 30)
				rowText(c, k.Name, state, color)
			})
		}
	})
}
