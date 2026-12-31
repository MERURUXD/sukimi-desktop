package app

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// appVersion is the UI version and must match the version in mygo.json, as checked by version_test.
// mygo.App.Version is only set by mygo build or dev packaging, not by go run or the tests.
const appVersion = "0.1.0"

type settingsTab struct {
	id       string
	label    func(locales.Messages) string
	navLabel func(locales.Messages) string // Optional shorter title for the narrow sidebar.
	icon     *ui.SVG
	group    settingsNavGroup
	view     func(*app)
	// A true result hides the tab when the connected server lacks its capability.
	hidden func(*app) bool
}

// lacks reports a connected server that does not implement the optional interface T. When disconnected, leave the tab visible.
func lacks[T any](a *app) bool {
	if a.conn == nil {
		return false
	}
	_, ok := a.conn.(T)
	return !ok
}

type settingsNavGroup uint8

const (
	settingsAppGroup     settingsNavGroup = iota + 1 // Local app preferences.
	settingsContentGroup                             // Library content sources and storage.
	settingsServerGroup                              // Server connection and server-side data.
	settingsAboutGroup                               // About sits last and has no group heading.
)

func (group settingsNavGroup) label(m locales.Messages) string {
	switch group {
	case settingsContentGroup:
		return m.SettingsDataGroup()
	case settingsServerGroup:
		return m.SettingsServerGroup()
	case settingsAboutGroup:
		return ""
	default:
		return m.SettingsAppGroup()
	}
}

const (
	tabGeneral = "general"
	tabServer  = "server"
)

var settingsTabs = []settingsTab{
	{id: tabGeneral, label: locales.Messages.SettingsTabGeneral, icon: iconSettings, group: settingsAppGroup, view: (*app).generalSettings},
	{id: "look", label: locales.Messages.SettingsTabLook, icon: iconLabPalette, group: settingsAppGroup, view: (*app).lookSettings},
	{id: "read", label: locales.Messages.SettingsTabRead, icon: iconBookOpen, group: settingsAppGroup, view: (*app).readSettings},
	{id: "library", label: locales.Messages.SettingsTabLibrary, icon: iconLibrary, group: settingsContentGroup, view: (*app).librarySettings},
	{id: "storage", label: locales.Messages.SettingsTabStorage, icon: iconArchive, group: settingsContentGroup, view: (*app).storageSettings},
	{id: "downloads", label: locales.Messages.SettingsTabDownloads, icon: iconDownloads, group: settingsContentGroup, view: (*app).downloadSettingsView},
	{id: "sources", label: locales.Messages.SettingsTabSources, navLabel: locales.Messages.SettingsNavSources, icon: iconGlobe, group: settingsContentGroup, view: (*app).sourceSettings},
	{id: "tracking", label: locales.Messages.SettingsTabTracking, icon: iconStar, group: settingsContentGroup, view: (*app).trackingSettings},
	{id: tabServer, label: locales.Messages.SettingsTabServer, navLabel: locales.Messages.SettingsNavServer, icon: iconServer, group: settingsServerGroup, view: (*app).serverSettings},
	{id: "backup", label: locales.Messages.SettingsTabBackup, icon: iconArchive, group: settingsServerGroup, view: (*app).backupSettingsView,
		hidden: lacks[backend.Backups]},
	{id: "sync", label: locales.Messages.SettingsTabSync, icon: iconRefresh, group: settingsServerGroup, view: (*app).syncSettingsView,
		hidden: func(a *app) bool { return !a.hasLocalSync() && a.syncBackend == nil && lacks[backend.Sync](a) }},
	{id: "about", label: locales.Messages.SettingsTabAbout, icon: iconAbout, group: settingsAboutGroup, view: (*app).aboutSettings},
}

// settingsPage is a subpage under one tab. Move rarely used, self-contained content such as reference tables and long lists here, leaving a single link in the tab.
type settingsPage struct {
	tab   string
	label func(locales.Messages) string
	view  func(*app)
}

const (
	pageShikiStorage    = "storage-shiki"
	pageOfflineStorage  = "storage-offline"
	pageBookmarkStorage = "storage-bookmarks"
	pageImageStorage    = "storage-images"
	pageAIStorage       = "storage-ai"
	pageReaderKeys      = "reader-keys"
	pageNSFWMarks       = "nsfw-marks"
	pageShelves         = "shelves"
	pageDownloadScope   = "download-scope"
	pageLicenses        = "about-licenses"
)

var settingsPages = map[string]settingsPage{
	pageShikiStorage:    {tab: "storage", label: locales.Messages.SettingsLocalShikiData, view: (*app).storageSettings},
	pageOfflineStorage:  {tab: "storage", label: locales.Messages.SettingsOfflineReading, view: (*app).storageSettings},
	pageBookmarkStorage: {tab: "storage", label: locales.Messages.SettingsStorageBookmarks, view: (*app).storageSettings},
	pageImageStorage:    {tab: "storage", label: locales.Messages.SettingsStorageImages, view: (*app).storageSettings},
	pageAIStorage:       {tab: "storage", label: locales.Messages.SettingsStorageAI, view: (*app).storageSettings},
	pageReaderKeys:      {tab: "read", label: locales.Messages.SettingsReaderOperations, view: (*app).readerKeysPage},
	pageShelves:         {tab: "library", label: locales.Messages.SettingsManageShelves, view: (*app).shelvesPage},
	pageDownloadScope:   {tab: "downloads", label: locales.Messages.SettingsDownloadScope, view: (*app).downloadScopePage},
	pageNSFWMarks:       {tab: "look", label: locales.Messages.SettingsNSFWMarks, view: (*app).nsfwMarksPage},
	pageLicenses:        {tab: "about", label: locales.Messages.SettingsAboutLicensesTitle, view: (*app).licensesPage},
}

// settingsPageOpeners maps each settings subpage to the settingsLinkRow key on its parent tab for return focus.
var settingsPageOpeners = map[string]string{
	pageShikiStorage:    pageShikiStorage,
	pageOfflineStorage:  pageOfflineStorage,
	pageBookmarkStorage: pageBookmarkStorage,
	pageImageStorage:    pageImageStorage,
	pageAIStorage:       pageAIStorage,
	pageReaderKeys:      "settings-reader-keys",
	pageShelves:         "manage-shelves",
	pageDownloadScope:   "download-scope",
	pageNSFWMarks:       "settings-nsfw-marks",
	pageLicenses:        "settings-licenses-open",
}

func currentSettingsTab(id string) settingsTab {
	for _, t := range settingsTabs {
		if t.id == id {
			return t
		}
	}
	return settingsTabs[0]
}

func (t settingsTab) shown(a *app) bool { return t.hidden == nil || !t.hidden(a) }

// shownSettingsTab falls back to the first tab if the current server does not support the remembered selection.
func (a *app) shownSettingsTab() settingsTab {
	if t := currentSettingsTab(a.settingsTab); t.shown(a) {
		return t
	}
	return settingsTabs[0]
}

// shownSettingsPage is valid only while its parent tab is displayed.
func (a *app) shownSettingsPage() (settingsPage, bool) {
	p, ok := settingsPages[a.settingsPage]
	if !ok || p.tab != a.shownSettingsTab().id {
		return settingsPage{}, false
	}
	return p, true
}

func (a *app) openSettingsPage(id string) {
	if id == "" {
		a.closeSettingsPage()
		return
	}
	a.settingsPage = id
	a.settingsPageFresh = true
	a.settingsPageRefocus = false
	a.settingsPageOpener = settingsPageOpeners[id]
	a.settingsConfirmFocusCancel = ""
	a.clearSettingsConfirmRefocus()
}

func (a *app) closeSettingsPage() {
	if a.settingsPage == "" {
		return
	}
	if a.settingsPageOpener == "" {
		a.settingsPageOpener = settingsPageOpeners[a.settingsPage]
	}
	a.settingsPage = ""
	a.settingsPageFresh = false
	a.settingsPageRefocus = a.settingsPageOpener != ""
	a.settingsConfirmFocusCancel = ""
	a.clearSettingsConfirmRefocus()
}

// armSettingsConfirmCancel requests one-shot AutoFocus on the Cancel button for key when its inline confirmation opens.
func (a *app) armSettingsConfirmCancel(key string) {
	a.settingsConfirmFocusCancel = key
}

// armSettingsConfirmRefocus records the trigger button key to focus once after dismissing an inline confirmation.
func (a *app) armSettingsConfirmRefocus(key string) {
	a.settingsConfirmRefocus = key
	a.settingsConfirmRefocusDeferred = false
}

// clearSettingsConfirmRefocus clears any pending inline confirmation refocus request.
func (a *app) clearSettingsConfirmRefocus() {
	a.settingsConfirmRefocus = ""
	a.settingsConfirmRefocusDeferred = false
}

// takeSettingsConfirmCancelFocus consumes the one-shot Cancel AutoFocus for key once the Cancel button is enabled.
func (a *app) takeSettingsConfirmCancelFocus(key string, disabled bool) bool {
	if !disabled && a.settingsConfirmFocusCancel != "" && a.settingsConfirmFocusCancel == key {
		a.settingsConfirmFocusCancel = ""
		return true
	}
	return false
}

func settingsRootFocused() bool {
	if c := ui.Current(); c != nil {
		if root := c.Root(); root.Valid() {
			return ui.Untrack(root.FocusWithin)
		}
	}
	return false
}

// returnSettingsPageFocus gives b keyboard focus once if it opened the settings subpage that was just left.
func (a *app) returnSettingsPageFocus(b ui.Element, key string) ui.Element {
	if a.settingsPageRefocus && a.settingsPageOpener == key {
		a.settingsPageRefocus = false
		a.settingsPageOpener = ""
		b.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	return b
}

// returnSettingsConfirmFocus gives b keyboard focus once if its inline confirmation was just dismissed.
// When b is disabled, the pending key is deferred until b becomes enabled unless the user moves focus elsewhere first.
func (a *app) returnSettingsConfirmFocus(b ui.Element, key string, disabled bool) ui.Element {
	if a.settingsConfirmRefocus != "" && a.settingsConfirmRefocus == key {
		if disabled {
			a.settingsConfirmRefocusDeferred = true
			return b
		}
		deferred := a.settingsConfirmRefocusDeferred
		a.clearSettingsConfirmRefocus()
		if deferred && settingsRootFocused() {
			return b
		}
		b.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	return b
}

// focusSettingsFallback moves keyboard focus to an available mounted Settings control when the
// original return-focus target has been unmounted.
func (a *app) focusSettingsFallback(tabID string) {
	if a.settingsPage != "" && a.settingsPageBackEl.Valid() {
		a.settingsPageBackEl.Focus(ui.FocusOptions{PreventScroll: true})
		return
	}
	if el, ok := a.settingsNavEl[tabID]; ok && el.Valid() {
		el.Focus(ui.FocusOptions{PreventScroll: true})
		return
	}
	if a.settingsBackEl.Valid() {
		a.settingsBackEl.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

// finishSettingsConfirmRefocus clears a pending confirm refocus matching prefix if its trigger
// button was not mounted in the current render and restores focus to a fallback Settings control
// unless the user already moved focus elsewhere while waiting.
func (a *app) finishSettingsConfirmRefocus(prefix, tabID string) {
	if a.settingsConfirmRefocus != "" && strings.HasPrefix(a.settingsConfirmRefocus, prefix) {
		deferred := a.settingsConfirmRefocusDeferred
		a.clearSettingsConfirmRefocus()
		if deferred && settingsRootFocused() {
			return
		}
		a.focusSettingsFallback(tabID)
	}
}

const (
	settingsSignOutKey = "settings-sign-out"
	readerMetaClearKey = "reader-meta-clear"
)

func catDeleteKey(id int) string       { return "cat-delete-" + strconv.Itoa(id) }
func tagDeleteKey(name string) string  { return "tag-delete-" + name }
func userDeleteKey(id int) string      { return "user-delete-" + strconv.Itoa(id) }
func storeRemoveKey(url string) string { return "store-remove-" + url }
func storeTrustKey(id string) string   { return "store-trust-" + id }
func offlineOrphanDeleteKey(o backend.Account) string {
	return fmt.Sprintf("offline-orphan-delete-%s-%s-%d", o.Kind, o.ID, o.User)
}

// settingsBackStep dismisses an open inline confirmation or short form first,
// then returns from a subpage to its parent tab, or exits Settings from a tab.
func (a *app) settingsBackStep() {
	a.menu = nil
	if _, ok := a.shownSettingsPage(); ok {
		if a.dismissSettingsInline(true) {
			return
		}
		a.closeSettingsPage()
		return
	}
	if a.dismissSettingsInline(false) {
		return
	}
	a.leaveSettings()
}

// dismissSettingsInline cancels an active inline confirmation or short form on
// the currently visible settings subpage or tab. When a mutation is already in
// flight it consumes Back without bypassing CancelDisabled or leaving the page.
func (a *app) dismissSettingsInline(subpage bool) bool {
	if subpage {
		switch a.settingsPage {
		case pageShelves:
			if a.shelfEditor != nil && a.shelfEditor.open {
				a.closeShelfEditor()
				return true
			}
			if a.shelfRowOpen() {
				a.shelfManage.close() // An open row goes before the page.
				return true
			}
		case pageOfflineStorage:
			if a.offlineOrphans.confirm != nil {
				if !a.offlineOrphans.busy && !a.offlineMoving {
					a.settingsConfirmFocusCancel = ""
					a.armSettingsConfirmRefocus(offlineOrphanDeleteKey(*a.offlineOrphans.confirm))
					a.offlineOrphans.confirm = nil
				}
				return true
			}
		}
		return false
	}

	switch a.shownSettingsTab().id {
	case tabServer:
		if v := a.accounts; v != nil && v.changing {
			if !v.changeBusy {
				v.changing, v.changeErr = false, nil
				v.current, v.next, v.again = "", "", ""
			}
			return true
		}
		if a.askOut {
			a.settingsConfirmFocusCancel = ""
			a.armSettingsConfirmRefocus(settingsSignOutKey)
			a.askOut = false
			return true
		}
		if v := a.accounts; v != nil && v.deleteFor != 0 {
			if !v.busy {
				a.settingsConfirmFocusCancel = ""
				a.armSettingsConfirmRefocus(userDeleteKey(v.deleteFor))
				v.deleteFor = 0
			}
			return true
		}
		if v := a.accounts; v != nil && v.resetFor != 0 {
			if !v.busy {
				v.resetFor, v.resetPassword = 0, ""
			}
			return true
		}
	case "library":
		if t := &a.tagManage; t.editing != "" || t.confirm != "" {
			if t.confirm != "" {
				a.settingsConfirmFocusCancel = ""
				a.armSettingsConfirmRefocus(tagDeleteKey(t.confirm))
			}
			t.editing, t.text, t.confirm = "", "", ""
			return true
		}
		if m := a.categoryManager; m != nil && m.remove != nil {
			if m.action.idle() {
				a.cancelCategoryDeletion()
			}
			return true
		}
		if a.drafts.renameID != 0 {
			if !a.categoryRowBusy() {
				a.drafts.renameID, a.drafts.rename, a.drafts.renameSent = 0, "", false
			}
			return true
		}
	case "sources":
		if e := a.extensionStores; e != nil && e.remove != nil {
			if e.action == extensionStoreIdle {
				a.cancelExtensionStoreRemoval()
			}
			return true
		}
		if e := a.extensionStores; e != nil && e.change != nil {
			if e.action == extensionStoreIdle {
				a.cancelStoreKeyChange()
			}
			return true
		}
	case "read":
		if x := a.layoutIndex; x != nil && x.confirm {
			if !a.metaWrites.clearing {
				a.settingsConfirmFocusCancel = ""
				a.armSettingsConfirmRefocus(readerMetaClearKey)
				x.confirm = false
			}
			return true
		}
	case "sync":
		if s := a.localSync; s != nil && s.phase == syncConsent {
			s.phase = syncReady
			return true
		}
	case "tracking":
		if a.trackerLogin != nil {
			a.closeTrackerLogin()
			return true
		}
	}
	return false
}

func (a *app) categoryRowBusy() bool {
	if a.libraryWriting {
		return true
	}
	m := a.categoryManager
	return m != nil && (!m.action.idle() || m.state.loading)
}

// clearSettingsPageInline resets non-busy inline state owned by a settings subpage.
func (a *app) clearSettingsPageInline(page string) {
	a.settingsConfirmFocusCancel = ""
	a.clearSettingsConfirmRefocus()
	switch page {
	case pageShelves:
		if a.shelfRowOpen() && !a.shelfManageBusy() {
			a.shelfManage.close()
		}
	case pageOfflineStorage:
		if !a.offlineOrphans.busy && !a.offlineMoving {
			a.offlineOrphans.confirm = nil
		}
	}
}

// clearSettingsInline resets all non-busy inline confirmations, short forms,
// and sensitive drafts when leaving Settings or switching tabs.
func (a *app) clearSettingsInline() {
	closeSettingTip()
	a.clearSettingsPageInline(pageShelves)
	a.clearSettingsPageInline(pageOfflineStorage)
	a.askOut = false
	if v := a.accounts; v != nil {
		if !v.changeBusy {
			v.changing, v.changeErr = false, nil
			v.current, v.next, v.again = "", "", ""
		}
		if !v.busy {
			v.deleteFor = 0
			v.resetFor, v.resetPassword = 0, ""
			v.newPassword = ""
		}
	}
	a.tagManage = tagManage{}
	if m := a.categoryManager; m != nil && m.remove != nil && m.action.idle() {
		a.cancelCategoryDeletion()
	}
	if a.drafts.renameID != 0 && !a.libraryWriting && (a.categoryManager == nil || a.categoryManager.action.idle()) {
		a.drafts.renameID, a.drafts.rename, a.drafts.renameSent = 0, "", false
	}
	if e := a.extensionStores; e != nil && e.action == extensionStoreIdle && e.remove != nil {
		a.cancelExtensionStoreRemoval()
	}
	if x := a.layoutIndex; x != nil && x.confirm && !a.metaWrites.clearing {
		x.confirm = false
	}
	if s := a.localSync; s != nil && s.phase == syncConsent {
		s.phase = syncReady
	}
	if l := a.trackerLogin; l != nil {
		l.token = ""
	}
	a.settingsConfirmFocusCancel = ""
	a.clearSettingsConfirmRefocus()
	if a.section != sectionSettings || a.settingsPage == "" {
		a.settingsPageFresh = false
		a.settingsPageRefocus = false
		a.settingsPageOpener = ""
	}
}

func (a *app) leaveSettings() {
	closeSettingTip()
	a.menu = nil
	a.settingsPage = ""
	a.settingsPageFresh = false
	a.settingsPageRefocus = false
	a.settingsPageOpener = ""
	a.settingsConfirmFocusCancel = ""
	a.clearSettingsConfirmRefocus()
	a.section = a.settingsBack
	if a.section == "" || a.section == sectionSettings {
		a.section = sectionLib
	}
}

func (a *app) settingsHead(toggleRoom bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	// Keep 10 px of right padding so the theme toggle stays aligned with the main sidebar when entering or leaving Settings.
	ui.Row().Style(style.Height(32), style.Gap(4), style.Padding(0, 10, 0, 8), style.Align(style.Center)).Children(func() {
		hov := ui.NewSignal(false)
		b := ui.ButtonBase().Key("settings-back").Label(m.SettingsActionBack()).Tooltip(m.SettingsActionBackTooltip()).Style(
			style.Width(32), style.Height(32), style.Radius(16),
			style.Align(style.Center), style.Justify(style.Center),
			style.Hover(style.Background(rowHover)),
		)
		b.OnHover(hov.Set)
		b.Children(func() {
			animIcon(iconBack, 18, iconAnimOpts{Hovered: hov.Get})
		})
		b.OnClick(act(a.leaveSettings))
		a.settingsBackEl = b
		ui.OnCleanup(func() {
			if a.settingsBackEl == b {
				a.settingsBackEl = ui.Element{}
			}
		})
		ui.Text(m.SettingsTitle()).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold))
		ui.Spacer()
		if toggleRoom {
			toggleSlot()
		}
	})
}

func (a *app) settingsNav(t *ui.Theme) {
	c := ui.Current()
	m := locales.In(c.Locale())
	var group settingsNavGroup
	for _, tab := range settingsTabs {
		tab := tab
		if !tab.shown(a) {
			continue
		}
		if tab.group != group {
			if group != 0 && tab.group.label(m) == "" {
				ui.Box().Style(style.Height(12))
			}
			group = tab.group
			if s := group.label(m); s != "" {
				navGroup(t, s)
			}
		}
		on := live(func() bool { return tab.id == a.shownSettingsTab().id })
		hov := ui.NewSignal(false)
		label := tab.label(m)
		if tab.navLabel != nil {
			label = tab.navLabel(m)
		}
		item := ui.SidebarItem(tab.id, nil, label).Style(
			style.Height(34), style.Padding(0, 12, 0, 12+navGlyphSize+navGlyphGap), style.Radius(itemR),
			style.Checked(style.Background(style.Transparent)),
		)
		item.OnHover(hov.Set)
		ui.Effect(func() {
			if on() {
				item.Current(ui.CurrentPage)
			} else {
				item.Current(ui.CurrentNone)
			}
		})
		item.OnClick(act(func() {
			a.settingsTab = tab.id
			a.settingsPage = ""
			a.settingsPageFresh = false
			a.settingsPageRefocus = false
			a.settingsPageOpener = ""
			a.settingsConfirmFocusCancel = ""
			a.clearSettingsConfirmRefocus()
		}))
		if a.settingsNavEl == nil {
			a.settingsNavEl = map[string]ui.Element{}
		}
		a.settingsNavEl[tab.id] = item
		ui.OnCleanup(func() {
			if a.settingsNavEl[tab.id] == item {
				delete(a.settingsNavEl, tab.id)
			}
		})
		icon := tab.icon
		item.Children(func() {
			animIcon(icon, navGlyphSize, iconAnimOpts{
				Hovered: hov.Get,
				Active:  on,
				Color:   navGlyphColor(t, false),
			}).Style(style.Position(style.Absolute), style.Left(12), style.Top((34-navGlyphSize)/2))
			ui.Show(on, func() {
				rowSlide("settings-nav", navSelected(t), itemR)
			})
		})
	}
	ui.Spacer()
	a.serverStatus(t, false)
}

func (a *app) settingsView() {
	c := ui.Current()
	m := locales.In(c.Locale())
	root := c.Root()
	ui.Watch(func() bool {
		return root.Valid() && root.FocusWithin()
	}, func(in, _ bool) {
		if in && a.settingsConfirmRefocusDeferred {
			a.clearSettingsConfirmRefocus()
		}
	})
	var previous settingsRoute
	ui.DynamicOn(live(func() settingsRoute {
		tab := a.shownSettingsTab()
		_, sub := a.shownSettingsPage()
		p := ""
		if sub {
			p = a.settingsPage
		}
		r := settingsRoute{tab: tab.id, page: p}
		if tab.id == "storage" {
			r.folders = a.storageFolders()
		}
		return r
	}), func(r settingsRoute) {
		enter := settingsEnter(previous, r)
		if r.tab == "storage" && previous.tab == r.tab && !kitPrefs().ReduceMotion {
			enter = style.Of() // The bar carries over between these pages.
		}
		previous = r
		tab := a.shownSettingsTab()
		page, sub := a.shownSettingsPage()
		key, title, view := tab.id, tab.label(m), tab.view
		if sub {
			key, title, view = tab.id+"/"+a.settingsPage, page.label(m), page.view
		}
		ui.ScrollView().Key("settings-"+key).Style(style.Width(style.Fill), style.Height(style.Fill), enter).Children(func() {
			column := ui.Column().Style(style.Padding(a.pagePad(shelfTop, shelfRight, 64, 0)))
			column.Children(func() {
				var trail func()
				if tab.id == "storage" {
					a.storageMount(r.page)
					trail = func() { a.storageTotal(m) }
				}
				focusBack := sub && a.settingsPageFresh
				if focusBack {
					a.settingsPageFresh = false
				}
				text, pageBack := settingsTitle(title, tab.label(m), sub, focusBack, trail, act(a.closeSettingsPage))
				if sub && pageBack.Valid() {
					a.settingsPageBackEl = pageBack
					ui.OnCleanup(func() {
						if a.settingsPageBackEl == pageBack {
							a.settingsPageBackEl = ui.Element{}
						}
					})
				}
				if tab.id == "storage" && sub {
					a.storageTitle(text)
				}
				settingsColumn(func() {
					a.settingsFresh = a.settingsSeen != key
					a.settingsSeen = key
					view(a)
				})
				if !sub && a.settingsPageRefocus {
					a.settingsPageRefocus = false
					a.settingsPageOpener = ""
					a.focusSettingsFallback(tab.id)
				}
			})
			if tab.id == "storage" {
				a.storageFlight(column, m)
			}
		})
	})
}

// settingsTitle renders the tab title. On a subpage, the back button comes first and identifies the parent tab to screen readers and in its tooltip.
// trail, which may be nil, draws at the right end.
func settingsTitle(title, parent string, sub, focusBack bool, trail, back func()) (text, backBtn ui.Element) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		if sub {
			b := headerIcon(glassButton(ui.ButtonBase().Key("settings-page-back").Style(
				style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center),
			), ui.Untrack(c.Theme), false), m.SettingsBackTo(parent), iconBack, 18).OnClick(back)
			if focusBack {
				b.AutoFocus(ui.FocusOptions{PreventScroll: true})
			}
			backBtn = b
		}
		text = ui.Text(title).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.MinWidth(0))
		if trail != nil {
			text.Style(style.Grow(1), style.Shrink(1), style.MaxLines(1)) // A second line would push down what the pages share.
			trail()
		}
	})
	return text, backBtn
}

func (a *app) generalSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.hasLanguagePicker() {
		settingsSection("", "", func() { a.languageSetting() })
	}
	if a.shell.touchBar != nil {
		settingsSection("", "", func() {
			a.settingPickLive("settings-browse-touchbar", m.TouchBarBrowseSetting(), "",
				func() [][2]string { return pairs(readerTouchBarOptions(m)) },
				live(a.cfg.browseTouchBar), nil, a.setBrowseTouchBar)
		})
	}
	settingsSection(m.SettingsGeneralStartup(), "", func() {
		startName := forOS(m.SettingsStartAtLoginMac(), m.SettingsStartAtLogin())
		settingSwitchKey("settings-at-login", startName, "",
			live(func() bool { return a.atLogin }), nil, func(v bool) {
				a.atLogin = v
				a.setAtLogin()
			})
		settingsShow(live(func() bool { return a.atLoginErr != nil }), func() {
			settingsProblem(m.SettingsStartAtLoginFailed(errorDetail(m, a.atLoginErr)), nil)
		})
		if a.shell.showMenuBar != nil {
			settingSwitchKey("settings-menu-bar-icon", m.SettingsMenuBarIcon(), "",
				live(a.cfg.menuBarIcon), nil, a.setMenuBarIcon)
		}
		a.settingPickLive("settings-close-window", m.SettingsChangeWindowClose(), "",
			func() [][2]string { return pairs(settingsCloseOptions(m)) },
			live(func() string { return closeActions[pick(closeActions, a.cfg.OnClose)].value }),
			nil, func(v string) {
				a.cfg.OnClose = v
				a.saveConfig()
			})
	})
	settingsSection(m.SettingsNotifications(), "", func() {
		settingSwitchKey("settings-chapter-notice", m.SettingsNewChapterNotice(), "",
			live(func() bool { return a.cfg.chapterNotice() }), nil, func(v bool) {
				a.cfg.setChapterNotice(v)
				a.saveConfig()
			})
		settingsSub(func() {
			type copy struct{ label, hint string }
			settingsDynamicOn(live(func() copy {
				list := a.remindShelves()
				if onlyFavorites(list) || !a.shelfDefs.loaded {
					return copy{label: m.SettingsNoticeFavorites()}
				}
				var names []string
				for _, b := range list {
					names = append(names, b.label(m))
				}
				if len(names) == 0 {
					return copy{m.SettingsNoticeShelves(), m.SettingsNoticeShelvesNone(m.ShelfOptionRemind())}
				}
				return copy{m.SettingsNoticeShelves(), strings.Join(names, m.LibraryListSeparator())}
			}), func(x copy) {
				settingSwitchWhy("settings-notice-favorites", x.label, x.hint,
					live(func() bool { return a.cfg.NoticeFavorites }), nil,
					live(func() string { return needsOn(m, a.cfg.chapterNotice(), m.SettingsNewChapterNotice()) }),
					func(v bool) {
						a.cfg.NoticeFavorites = v
						a.saveConfig()
					})
			})
		})
	})
}

func (a *app) lookSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	dark, reduce := ui.Untrack(c.Theme).Dark, kitPrefs().ReduceMotion
	settingsSection(m.SettingsTheme(), "", func() {
		var themes []lookChoice
		for _, o := range settingsAppearanceOptions(m) {
			themes = append(themes, lookChoice{o[0], o[1], lookThemePicture(o[0])})
		}
		chosen := func() string { return appearances[pick(appearances, a.cfg.Appearance)].value }
		lookChoices("settings-appearance", m.SettingsAppearance(), "", themes, chosen,
			func(v string, card ui.Element) {
				if v == chosen() && a.themeOverride == "" {
					return
				}
				a.cfg.Appearance, a.themeOverride = v, ""
				a.saveConfig()
				at := card.Bounds()
				a.beginShift(dark, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2}, a.applyAppearance)
			})
		a.appIconSetting()
	})
	a.glassSettings()
	settingsSection(m.SettingsDetailSection(), "", func() {
		a.lookDetailStage()
		settingSwitchKey("settings-flow-backdrop", m.SettingsFlowBackdrop(), "",
			live(func() bool { return a.cfg.flowBackdrop() }), nil, func(v bool) {
				a.cfg.setFlowBackdrop(v)
				a.saveConfig()
			})
		settingSwitchKey("settings-detail-info-strip", m.SettingsDetailInfoStrip(), m.SettingsDetailInfoStripSample(),
			live(func() bool { return a.cfg.detailInfoStrip() }), nil, func(v bool) {
				a.cfg.setDetailInfoStrip(v)
				a.saveConfig()
				if !v {
					a.detail.closeInfoSheets()
				} else if d := a.detail; d != nil && d.m != nil && a.conn != nil && a.sessionCtx != nil {
					if key := a.detailForecastKey(d); !key.IsZero() {
						if st := a.workForecast(key); st == nil || st.status == forecastsUnloaded {
							a.loadWorkForecast(key)
						}
					}
					if scope, fallback := a.detailTimelineScope(d); scope.valid() {
						if tl := a.matchingTimeline(d); tl == nil || tl.status == timelineUnloaded {
							a.loadTimeline(scope, timelineRange{}, fallback)
						}
					}
				}
			})
	})
	settingsSection(m.SettingsMotion(), "", func() {
		settingRowWith(m.SettingsReduceMotion(), "", settingOpts{tip: staticTip("reduce-motion", forOS(m.SettingsReduceMotionHintMac(), m.SettingsReduceMotionHint()))}, func() {
			ui.Text(m.SettingsFollowSystem()).Style(style.FontSize(fontBody), style.TextColor(kitTokens().InkSecondary))
		})
	})
	a.nsfwSettings()
}

type shortcutText func(locales.Messages) string

func shortcutKey(key string) shortcutText {
	return func(locales.Messages) string { return key }
}

func shortcutPageKeys(m locales.Messages) string {
	return m.SettingsKeyPageUp() + " / " + m.SettingsKeyPageDown()
}
func shortcutShiftSpace(m locales.Messages) string { return "Shift + " + m.SettingsKeySpace() }
func shortcutCtrlWheel(m locales.Messages) string {
	return zoomKeyName() + " + " + m.SettingsKeyWheel()
}

var readerKeys = []struct {
	name shortcutText
	keys []shortcutText
}{
	{locales.Messages.SettingsKeyPagedTurn, []shortcutText{shortcutKey("← →"), shortcutPageKeys, locales.Messages.SettingsKeySpace, locales.Messages.SettingsKeyWheel, locales.Messages.SettingsKeyTapZones}},
	{locales.Messages.SettingsKeyStripTurn, []shortcutText{shortcutKey("↑ ↓"), shortcutPageKeys, locales.Messages.SettingsKeySpace, locales.Messages.SettingsKeyTapZones}},
	{locales.Messages.SettingsKeyBack, []shortcutText{shortcutShiftSpace}},
	{locales.Messages.SettingsKeyChapter, []shortcutText{shortcutKey("[ ]")}},
	{locales.Messages.SettingsKeyMode, []shortcutText{shortcutKey("M")}},
	{locales.Messages.SettingsKeyFit, []shortcutText{shortcutKey("Z")}},
	{locales.Messages.SettingsKeyDirection, []shortcutText{shortcutKey("D")}},
	{locales.Messages.SettingsKeyFullscreen, []shortcutText{shortcutKey("F")}},
	{locales.Messages.SettingsKeyBookmarkSmall, []shortcutText{shortcutKey("B")}},
	{locales.Messages.SettingsKeyBookmarkLarge, []shortcutText{shortcutKey("Shift + B")}},
	{locales.Messages.SettingsKeyZoom, []shortcutText{shortcutCtrlWheel, locales.Messages.SettingsKeyPinch}},
	{locales.Messages.SettingsKeyStripWidth, []shortcutText{shortcutCtrlWheel, locales.Messages.SettingsKeyPinch}},
	{locales.Messages.SettingsKeyPan, []shortcutText{locales.Messages.SettingsKeyDrag, locales.Messages.SettingsKeyWheel}},
	{locales.Messages.SettingsKeyCompareOriginal, []shortcutText{locales.Messages.SettingsKeyHoldO}},
	{locales.Messages.SettingsKeyExitReader, []shortcutText{shortcutKey("Esc")}},
}

func (a *app) readSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	cf := a.cfg
	isStrip := live(func() bool { return a.cfg.reading() == "strip" })
	settingsSection(m.SettingsReadingModeSection(), "", func() {
		modes := [][2]string{{"paged", m.SettingsReadingModePaged()}, {"strip", m.SettingsReadingModeStrip()}}
		a.settingPickLive("settings-reading-mode", m.SettingsReadingMode(), "",
			func() [][2]string { return modes },
			live(func() string {
				if a.cfg.reading() == "strip" {
					return "strip"
				}
				return "paged"
			}), nil, func(v string) {
				if v == "paged" {
					v = a.cfg.pagedDir()
				}
				a.cfg.setReading(v)
				a.saveConfig()
			})
		dirs := [][2]string{{"rtl", m.SettingsRightToLeft()}, {"ltr", m.SettingsLeftToRight()}}
		a.settingPickHinted("settings-page-direction", m.SettingsPageDirection(), live(func() string {
			if isStrip() {
				return m.SettingsPageDirectionHintStrip()
			}
			return ""
		}),
			func() [][2]string { return dirs },
			live(func() string { return a.cfg.pagedDir() }),
			isStrip, func(v string) {
				a.cfg.setReading(v)
				a.saveConfig()
			})
		a.settingPickLive("settings-reader-fit", m.SettingsReaderFit(), "",
			func() [][2]string { return pairs(readerFitOptions(m)) },
			live(func() string { return a.cfg.readerFit() }), nil, a.setFit)
		a.settingPickLive("settings-reader-background", m.SettingsReadingBackground(), "",
			func() [][2]string { return pairs(readerBgOptions(m)) },
			live(func() string { return a.cfg.readerBg() }), nil, a.setReaderBg)
		a.settingPickLive("settings-tap-zones", m.SettingsTapZones(), "",
			func() [][2]string { return pairs(readerTapOptions(m)) },
			live(func() string { return a.cfg.readerTap() }), nil, a.setTapZones)
	})
	if a.canPerWork() {
		settingsSection("", "", a.layoutIndexRow)
	}
	settingsSection("", "", func() {
		// With two pages per spread, count screens instead of pages (see reader.perScreen). The unit follows the default reading mode.
		double := live(func() bool { return a.cfg.ReaderDouble && a.cfg.reading() != "strip" })
		settingLine(func() {
			settingName(func() string {
				if double() {
					return m.SettingsPreloadScreenCount()
				}
				return m.SettingsPreload()
			})
		}, func() { a.preloadStepper(double) })
		settingSwitchKey("settings-auto-next", m.SettingsAutoNext(), "", live(func() bool { return a.cfg.autoNext() }), nil, a.setAutoNext)
		settingSwitchKey("settings-keep-awake", m.SettingsKeepAwake(), "", live(func() bool { return a.cfg.keepAwake() }), nil, a.setKeepAwake)
		settingSwitchKey("settings-swipe-vertical", m.SettingsSwipeVertical(), "", live(func() bool { return a.cfg.swipeVertical() }), nil, a.setSwipeVertical)
		a.pageCacheRow()
	})
	settingsSection(m.SettingsImposition(), "", func() {
		settingSwitchKey("settings-reader-double", m.SettingsDoublePage(), "", live(func() bool { return cf.ReaderDouble }), nil, a.setDouble)
		settingsSub(func() {
			settingSwitchWhy("settings-reader-first-page", m.SettingsFirstPageAlone(), "",
				live(func() bool { return cf.offsetFirst() }), nil,
				live(func() string { return needsOn(m, cf.ReaderDouble, m.SettingsDoublePage()) }),
				a.setOffsetFirst)
			settingSwitchWhyTip("settings-reader-stitch", m.SettingsStitchSpreads(), staticTip("reader-stitch", m.SettingsStitchSpreadsHint()),
				live(func() bool { return cf.ReaderStitch }), nil,
				live(func() string { return needsOn(m, cf.ReaderDouble, m.SettingsDoublePage()) }),
				a.setStitch)
		})
		settingSwitchKey("settings-reader-gap", m.SettingsPageGap(), "", live(func() bool { return cf.ReaderGap }), nil, a.setGap)
		settingSwitchKey("settings-reader-crop", m.SettingsCrop(), "", live(func() bool { return cf.ReaderCrop }), nil, a.setCrop)
		settingSwitchKey("settings-reader-split", m.SettingsSplitWide(), "", live(func() bool { return cf.ReaderSplit }), nil, a.setSplit)
	})
	settingsSection("", "", func() {
		a.settingPickHinted("settings-reader-enhance", m.SettingsReaderEnhance(), live(func() string { return a.readerEnhanceHint(m) }),
			func() [][2]string { return pairs(readerEnhanceOptionsFor(m, a.upscaleInstalled(), cf.readerEnhance())) },
			live(func() string { return cf.readerEnhance() }), nil, a.setEnhance)
		settingsSub(func() {
			settingSwitchWhy("settings-reader-sharpen", m.SettingsReaderSharpen(), "",
				live(func() bool { return cf.readerSharpen() }), nil,
				live(func() string { return needsOn(m, cf.readerEnhance() != enhanceOff, m.SettingsReaderEnhance()) }),
				a.setSharpen)
		})
		bright, warm := float64(cf.bright()), float64(cf.ReaderWarm)
		settingRow(m.SettingsFilterBrightness(), "", func() {
			percentSlider(m.SettingsFilterBrightness(), &bright, 30, 100, nil, func() { a.setFilters(int(bright), cf.ReaderWarm, cf.ReaderGray, cf.ReaderInvert) })
		})
		settingRow(m.SettingsFilterWarmth(), "", func() {
			percentSlider(m.SettingsFilterWarmth(), &warm, 0, 60, nil, func() { a.setFilters(cf.bright(), int(warm), cf.ReaderGray, cf.ReaderInvert) })
		})
		settingSwitchKey("settings-filter-grayscale", m.SettingsGrayscale(), "", live(func() bool { return cf.ReaderGray }), nil, func(v bool) {
			a.setFilters(cf.bright(), cf.ReaderWarm, v, cf.ReaderInvert)
		})
		settingSwitchKey("settings-filter-invert", m.SettingsInvert(), "", live(func() bool { return cf.ReaderInvert }), nil, func(v bool) {
			a.setFilters(cf.bright(), cf.ReaderWarm, cf.ReaderGray, v)
		})
	})
	a.upscaleSettings()
	settingsSection("", "", func() {
		a.returnSettingsPageFocus(
			settingsLink("settings-reader-keys", m.SettingsReaderOperations(), "", "", act(func() { a.openSettingsPage(pageReaderKeys) })),
			"settings-reader-keys",
		)
	})
}

// readerKeysPage is a read-only list of shortcuts and gestures. The arrow-key explanation follows the default reading direction.
func (a *app) readerKeysPage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	note := m.SettingsReaderNoteLTR()
	switch a.cfg.reading() {
	case "rtl":
		note = m.SettingsReaderNoteRTL()
	case "strip":
		note = m.SettingsReaderNoteStrip()
	}
	settingsSection("", note, func() {
		for _, k := range readerKeys {
			name := k.name(m)
			settingLine(func() { settingName(name) }, func() {
				ui.Row().Style(style.Wrap(true), style.Gap(6), style.Shrink(1)).Children(func() {
					for _, key := range k.keys {
						kitKeycap(key(m))
					}
				})
			})
		}
	})
}

func (a *app) serverSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := ui.Untrack(c.Theme)
	login := a.info.Auth == backend.AuthLogin
	settingsSection(m.SettingsServerCurrent(), "", func() {
		settingRow(m.SettingsServerAddress(), serverHost(m, a.server), func() {
			settingsTextButtonEnd(m.SettingsServerChange()).OnClick(act(a.changeServer))
		})
		settingLine(func() {
			settingName(m.SettingsServerVersion())
			version := a.info.Version
			known := version != "" && !a.info.VersionUnknown
			if !known {
				version += m.SettingsServerVersionUnknown()
			}
			hint := settingHint(strings.TrimSpace(a.info.Name + " " + version))
			if !known {
				hint.Style(style.TextColor(errText(t)))
			}
		}, nil)
		auth := m.SettingsServerNoAuth()
		if login {
			auth = m.SettingsServerLogin()
		}
		settingRow(m.SettingsServerAuth(), auth, nil)
		settingRow(m.SettingsServerLive(), "", func() {
			ui.DynamicOn(live(func() bool { return a.live }), func(on bool) {
				tone, state := toneNeutral, m.SettingsServerDisconnected()
				if on {
					tone, state = toneSuccess, m.SettingsServerConnected()
				}
				kitStatusDot(state, tone)
			})
		})
	})
	if login {
		settingsSection(m.SettingsServerAccount(), "", func() {
			a.changePasswordRow()
			settingRow(m.SettingsSignedIn(), "", func() {
				ui.Show(live(func() bool { return !a.askOut }), func() {
					b := settingsTextButtonEnd(m.SettingsServerSignOut()).Key(settingsSignOutKey).OnClick(act(func() {
						a.askOut = true
						a.armSettingsConfirmCancel(settingsSignOutKey)
					}))
					a.returnSettingsConfirmFocus(b, settingsSignOutKey, false)
				})
				ui.Show(live(func() bool { return a.askOut }), func() {
					ui.Row().Style(style.Gap(8)).Children(func() {
						settingsConfirmActions(settingsConfirmOpts{
							CancelKey:      settingsSignOutKey + "-cancel",
							ConfirmLabel:   m.SettingsServerConfirmSignOut(),
							ConfirmKey:     "settings-sign-out-confirm",
							ConfirmVariant: btnPrimary,
							FocusCancel:    a.takeSettingsConfirmCancelFocus(settingsSignOutKey, false),
							OnCancel: func() {
								a.settingsConfirmFocusCancel = ""
								a.armSettingsConfirmRefocus(settingsSignOutKey)
								a.askOut = false
							},
							OnConfirm: func() {
								a.settingsConfirmFocusCancel = ""
								a.askOut = false
								a.signOut()
							},
						})
					})
				})
			})
		})
	}
	a.usersSection()
	a.serverConfSettings()
}

func (a *app) openDataDirectory() {
	if a.shell.openDataDir == nil {
		a.fail(a.messages().SettingsDataDirUnavailable())
		return
	}
	open := a.shell.openDataDir
	a.later(func() func() {
		err := open()
		return func() {
			if err != nil {
				a.fail(a.messages().SettingsDataDirOpenFailed(errorDetail(a.messages(), err)))
			} else {
			}
		}
	})
}

func (a *app) applyAppearance() {
	if a.themeOverride != "" && a.followsSystem() {
		a.setAppearance(mygo.ThemeSource(a.themeOverride))
		return
	}
	a.setAppearance(mygo.ThemeSource(appearances[pick(appearances, a.cfg.Appearance)].value))
}

// Let the system own the open-at-login setting. Users can also change it outside Sukimi.
func (a *app) setAtLogin() {
	if a.shell.setOpenAtLogin == nil {
		return
	}
	a.atLoginErr = a.shell.setOpenAtLogin(a.atLogin)
	if a.shell.openAtLogin != nil {
		a.atLogin = a.shell.openAtLogin()
	}
}
