package app

import (
	"errors"
	"math"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Retain the submitted value while a write is pending; clear the input only on confirmed save and keep the draft after failure.
type settingsDrafts struct {
	newCat, newCatSent string
	newCatBefore       int // Count same-name categories before submission; the server may allow duplicates.
	renameID           int // Zero means no rename. The default category also has ID zero but cannot be renamed.
	rename             string
	renameSent         bool
	repo, repoSent     string
	repoKey            string // Repository public key, Shiki only.
}

// When categoryTabShown, report category results in that tab without also posting them at the top of Settings.
func (a *app) categoryTabShown() bool {
	return a.section == sectionSettings && a.settingsTab == "library" && !a.managesShelves()
}

func toolButton(key, label string, icon *ui.SVG, off bool, do func()) ui.Element {
	return kitIconButton(label, icon, kitButtonOpts{
		Variant:  btnGhost,
		Size:     sizeSM,
		Disabled: off,
	}).Key(key).OnClick(act(do))
}

// settingsQuietButton is the filled secondary action on a settings card: cancel, retry, clear, or create.
// Cards are opaque, so glass has nothing to refract there and its weight would follow the chosen glass material.
func settingsQuietButton(label string) ui.Element {
	return quietButton(label, sizeSM)
}

// settingsQuietButtonLive is a settingsQuietButton whose label follows its state. It keeps the width of the widest of labels, so the row does not shift.
func settingsQuietButtonLive(label func() string, labels ...string) ui.Element {
	w := float32(0)
	for _, l := range labels {
		w = max(w, shapeText(l, style.Of(style.FontSize(fontBody), style.FontWeight(500)), 0).Width)
	}
	return kitButton("", kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Text: label}).
		Style(style.MinWidth(float32(math.Ceil(float64(w)))+28), style.Justify(style.Center))
}

// settingsTextButton is a low-priority action on a settings card, such as change, refresh, or undo.
func settingsTextButton(label string) ui.Element {
	return textButton(label, kitButtonOpts{})
}

// settingsTextButtonEnd is a settingsTextButton that ends its row: the text, not the hover fill, lines up with the controls of other rows.
// High contrast draws the edge, so there the edge lines up instead.
func settingsTextButtonEnd(label string) ui.Element {
	b := settingsTextButton(label)
	if !kitPrefs().HighContrast {
		b.Style(style.Margin(0, -8, 0, 0))
	}
	return b
}

// settingsTextButtonLive is a settingsTextButtonEnd whose label follows its state. While filled, it looks like a settingsQuietButton.
func settingsTextButtonLive(label func() string, filled func() bool) ui.Element {
	b := textButton("", kitButtonOpts{Text: label})
	if !kitPrefs().HighContrast {
		b.Style(style.Margin(0, -8, 0, 0))
	}
	return b.Style(style.When(filled, style.Height(sizeSM.height()), style.Padding(0, 14), style.Radius(sizeSM.radius()),
		style.Margin(0), style.Background(kitTokens().SurfaceSubtle)))
}

func settingsSolidButton(key, label string, off bool, do func()) {
	kitButton(label, kitButtonOpts{
		QuietOff: true,
		Variant:  btnPrimary,
		Size:     sizeSM,
		Disabled: off,
	}).Key(key).Style(style.Padding(0, 16)).OnClick(act(do))
}

func settingsSolidButtonLive(key string, label func() string, off func() bool, do func()) {
	kitButton("", kitButtonOpts{
		Variant:    btnPrimary,
		Size:       sizeSM,
		Text:       label,
		DisabledFn: off,
		QuietOff:   true,
	}).Key(key).Style(style.Padding(0, 16)).OnClick(act(do))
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

	syncDrafts := func() {
		idle := m.action == categoryIdle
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
	}
	syncDrafts()
	ui.Watch(epoch.Get, func(_, _ int) { syncDrafts() })

	type catViewKey struct {
		loaded   bool
		loading  bool
		hasErr   bool
		action   categoryAction
		writing  bool
		removeID int
		renameID int
		count    int
		hash     uint64
	}
	catHash := func() uint64 {
		var h uint64
		for _, k := range m.items {
			h = h*131 + uint64(k.id)*31 + uint64(k.count)*7
			for i := 0; i < len(k.includeInUpdate); i++ {
				h = h*31 + uint64(k.includeInUpdate[i])
			}
			for i := 0; i < len(k.name); i++ {
				h = h*31 + uint64(k.name[i])
			}
		}
		return h
	}

	settingsSection(msgs.SettingsCategories(), "", func() {
		ui.DynamicOn(live(func() catViewKey {
			remID := -1
			if m.remove != nil {
				remID = m.remove.id
			}
			return catViewKey{
				loaded:   m.state.loaded,
				loading:  m.state.loading,
				hasErr:   m.state.err != nil,
				action:   m.action,
				writing:  a.libraryWriting,
				removeID: remID,
				renameID: d.renameID,
				count:    len(m.items),
				hash:     catHash(),
			}
		}), func(st catViewKey) {
			busy := st.action != categoryIdle || st.loading || st.writing
			if st.loading && !st.loaded {
				settingsLoading()
			}
			if m.state.err != nil {
				settingsProblem(m.state.err(msgs), a.loadCategoryManager)
			}
			editable := m.visibleItems()
			for _, k := range m.items {
				if k.markPreset {
					// Favorite and Read Later keep their dedicated settings and entries.
					continue
				}
				pos := -1
				for i, e := range editable {
					if e.id == k.id {
						pos = i
					}
				}
				a.manageCategoryRow(m, k, pos, len(editable), busy)
			}
			if !busy && m.remove == nil {
				a.finishSettingsConfirmRefocus("cat-delete-", "library")
			}
		})
		settingsShow(live(func() bool { return m.state.loaded }), func() {
			busyFn := live(func() bool { return m.action != categoryIdle || m.state.loading || a.libraryWriting })
			settingsForm(func() {
				row, in := kitTextInput(&d.newCat, kitInputOpts{Size: sizeSM, Label: msgs.SettingsNewCategoryName(), Placeholder: msgs.SettingsNewCategoryName(), DisabledFn: busyFn})
				row.Style(style.Grow(1))
				in.OnSubmit(act(a.submitNewCategory))
				settingsQuietButton(msgs.SettingsCategoryCreate()).Disabled(live(func() bool {
					return m.action != categoryIdle || m.state.loading || a.libraryWriting || strings.TrimSpace(d.newCat) == ""
				})).OnClick(act(a.submitNewCategory))
			})
		})
		ui.DynamicOn(live(func() string {
			if !m.actionProblem {
				return ""
			}
			return m.actionStatus.text(msgs)
		}), func(msg string) {
			if msg != "" {
				settingsProblem(msg, nil)
			}
		})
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
	hovered := ui.NewSignal(false)
	var tile ui.Element
	if pos >= 0 {
		tile = settingsListTile()
		tile.OnHover(hovered.Set)
	} else {
		tile = settingsTile()
	}
	tile.Key("cat-" + k.name)
	show := func() bool { return hovered.Get() || tile.FocusWithin() }
	deleting := m.remove != nil && m.remove.id == id
	tile.Children(func() {
		if deleting {
			key := catDeleteKey(id)
			cancelOff := !m.action.idle()
			settingsConfirmRow(settingsConfirmOpts{
				Title:           msgs.SettingsCategoryDeletePrompt(k.name),
				Hint:            msgs.SettingsCategoryDeleteHint(),
				CancelKey:       key + "-cancel",
				ConfirmLabel:    msgs.SettingsActionDelete(),
				ConfirmKey:      "settings-category-delete-confirm",
				ConfirmVariant:  btnDanger,
				FocusCancel:     a.takeSettingsConfirmCancelFocus(key, cancelOff),
				CancelDisabled:  cancelOff,
				ConfirmDisabled: busy,
				OnCancel:        a.cancelCategoryDeletion,
				OnConfirm:       a.confirmCategoryDeletion,
			})
			return
		}
		ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(8), style.Align(style.Center)).Children(func() {
			switch {
			case pos >= 0 && d.renameID == id:
				cancel := act(func() {
					if busy {
						return
					}
					d.renameID, d.rename, d.renameSent = 0, "", false
				})
				save := act(func() {
					d.renameSent = true
					a.renameCategory(id, d.rename)
				})
				row, in := kitTextInput(&d.rename, kitInputOpts{Size: sizeSM, Label: msgs.SettingsCategoryName(), Disabled: busy})
				row.Style(style.Grow(1))
				in.OnSubmit(save).AutoFocus().OnShortcut(0, ui.KeyEscape, cancel)
				settingsQuietButton(msgs.CommonCancel()).Disabled(busy).OnClick(cancel)
				settingsSolidButtonLive("settings-category-rename-save", func() string { return msgs.SettingsActionSave() },
					live(func() bool { return busy || strings.TrimSpace(d.rename) == "" }), save)
			default:
				inc := k.includeInUpdate != backend.InclusionExclude
				meta := msgs.SettingsCategoryCount(k.count)
				name := k.name
				switch {
				case k.isDefault:
					name = msgs.SettingsDefault()
				case pos < 0:
					// The web app uses this category for its shelf. Editing it here would disrupt the web app.
					meta += msgs.SettingsWebShelfSuffix()
				case !inc:
					meta += msgs.SettingsNoUpdateSuffix()
				case k.includeInUpdate == backend.InclusionInclude:
					meta += " · " + msgs.SettingsCategoryUpdateIncluded()
				default:
					meta += " · " + msgs.SettingsCategoryUpdateDefault()
				}
				tk := kitTokens()
				rowText(name, meta, mutedTextColor(tk))
				if pos < 0 {
					return
				}
				settingsRowActions(show, func() {
					off := busy || m.remove != nil
					toolButton("up", msgs.SettingsMoveCategoryUp(k.name), iconUp, off || pos == 0, func() { a.moveCategory(id, -1) })
					toolButton("down", msgs.SettingsMoveCategoryDown(k.name), iconDown, off || pos == total-1, func() { a.moveCategory(id, 1) })
					toolButton("rename", msgs.SettingsRenameCategory(k.name), iconRename, off, func() {
						d.renameID, d.rename, d.renameSent = id, k.name, false
						m.actionStatus, m.actionProblem = nil, false
					})
					a.returnSettingsConfirmFocus(
						toolButton("delete", msgs.SettingsDeleteCategory(k.name), iconTrash, off, func() { a.requestCategoryDeletion(id) }),
						catDeleteKey(id),
						off,
					)
				})
				toggle(live(func() bool {
					if cur := m.find(id); cur != nil {
						return cur.includeInUpdate != backend.InclusionExclude
					}
					return inc
				}), func(v bool) {
					if cur := m.find(id); cur != nil && (cur.includeInUpdate != backend.InclusionExclude) != v {
						a.toggleCategoryUpdate(id)
					}
				}).Label(msgs.SettingsCheckCategoryUpdates(k.name)).Style(style.Margin(0, 0, 0, 6)).Disabled(busy || m.remove != nil)
			}
		})
	})
}

func (a categoryAction) idle() bool { return a == categoryIdle }

func (a *app) extensionSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.settingsFresh && a.extensionStores != nil {
		a.loadExtensionStores()
	}
	e := a.openExtensionStores()
	d := &a.drafts

	syncDraft := func() {
		if e.action == extensionStoreIdle && d.repoSent != "" {
			if e.contains(strings.TrimSpace(d.repoSent)) {
				d.repo, d.repoKey = "", ""
				e.showKey = false
			}
			d.repoSent = ""
		}
	}
	syncDraft()
	ui.Watch(epoch.Get, func(_, _ int) { syncDraft() })

	type extViewKey struct {
		loaded  bool
		loading bool
		hasErr  bool
		action  extensionStoreAction
		extBusy bool
		remURL  string
		count   int
		change  backend.StoreKeyChange
	}
	settingsSectionTip(m.SettingsExtensionStores(), staticTip("extension-stores", m.SettingsTrustedRepositories()), func() {
		ui.DynamicOn(live(func() extViewKey {
			rem := ""
			if e.remove != nil {
				rem = e.remove.indexURL
			}
			var change backend.StoreKeyChange
			if e.change != nil {
				change = *e.change
			}
			return extViewKey{
				change:  change,
				loaded:  e.state.loaded,
				loading: e.state.loading,
				hasErr:  e.state.err != nil,
				action:  e.action,
				extBusy: a.extensionBusy(),
				remURL:  rem,
				count:   len(e.items),
			}
		}), func(st extViewKey) {
			busy := st.action != extensionStoreIdle || st.loading || st.extBusy
			if st.loading && !st.loaded {
				settingsLoading()
			}
			if e.state.err != nil {
				settingsProblem(e.state.err(m), a.loadExtensionStores)
			}
			for _, s := range e.items {
				a.storeRow(e, s, busy)
			}
			if !busy && e.remove == nil {
				a.finishSettingsConfirmRefocus("store-remove-", "sources")
				a.finishSettingsConfirmRefocus("store-trust-", "sources")
			}
			if st.loaded && len(e.items) == 0 {
				settingsNote(m.SettingsNoExtensionStores())
			}
		})
		settingsShow(live(func() bool { return e.state.loaded }), func() {
			a.storeForm(e)
		})
		ui.DynamicOn(live(func() string {
			if !e.actionProblem {
				return ""
			}
			return e.actionStatus.text(m)
		}), func(msg string) {
			if msg != "" {
				settingsProblem(msg, nil)
			}
		})
	})
}

// storeForm adds a repository. Shiki installs extensions signed by the repository key; ask only for the address by default when the server can obtain the key.
// Keep explicit key entry behind a button for independently checked keys or repositories that do not publish one. Older servers require both fields.
func (a *app) storeForm(e *extensionStores) {
	c := ui.Current()
	m := locales.In(c.Locale())
	d := &a.drafts
	signed := a.conn != nil && a.conn.Kind() == backend.Shiki
	type formKey struct{ optional, showKey bool }
	ui.DynamicOn(live(func() formKey { return formKey{e.keyOptional, e.showKey} }), func(st formKey) {
		keyed := signed && (!st.optional || st.showKey)
		busyFn := live(func() bool { return e.action != extensionStoreIdle || e.state.loading || a.extensionBusy() })
		emptyFn := live(func() bool {
			return strings.TrimSpace(d.repo) == "" || signed && !st.optional && strings.TrimSpace(d.repoKey) == ""
		})
		add := act(func() {
			if emptyFn() {
				return
			}
			d.repoSent = d.repo
			key := ""
			if keyed {
				key = d.repoKey
			}
			a.addExtensionStore(d.repo, key)
		})
		input := func(key string, value *string, name, hint string) ui.Element {
			row, in := kitTextInput(value, kitInputOpts{Size: sizeSM, Label: name, Placeholder: hint, DisabledFn: busyFn})
			in.OnSubmit(add)
			return row.Key(key).Style(style.Grow(1))
		}
		repo := func() {
			placeholder := m.SettingsExtensionStorePlaceholder()
			if signed {
				placeholder = m.SettingsExtensionStoreIndexPlaceholder()
			}
			input("repo", &d.repo, m.SettingsExtensionStoreAddress(), placeholder)
		}
		settingsTile().Children(func() {
			ui.Column().Style(style.Gap(8)).Children(func() {
				if keyed {
					repo()
				}
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					if keyed {
						input("repo-key", &d.repoKey, m.SettingsExtensionStoreKey(), m.SettingsExtensionStoreKeyPlaceholder())
					} else {
						repo()
					}
					settingsQuietButtonLive(live(func() string {
						if e.action == extensionStoreAdd {
							return m.SettingsExtensionAdding()
						}
						return m.SettingsActionAdd()
					})).Key("settings-extension-add").
						Disabled(live(func() bool { return busyFn() || emptyFn() })).OnClick(add)
				})
				if signed && st.optional {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						note, toggleLabel := m.SettingsExtensionStoreKeyAuto(), m.SettingsExtensionStoreKeyByHand()
						if st.showKey {
							note, toggleLabel = m.SettingsExtensionStoreKeyOptional(), m.SettingsExtensionStoreKeyHide()
						}
						settingHint(note).Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
						settingsTextButtonEnd(toggleLabel).OnClick(act(func() {
							// Collapsing manual key entry clears its draft and omits it from later requests.
							e.showKey, d.repoKey = !e.showKey, ""
						}))
					})
				}
			})
		})
	})
}

func (a *app) storeRow(e *extensionStores, s extensionStore, busy bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := ui.Untrack(c.Theme)
	name := s.name
	if name == "" {
		name = s.indexURL
	}
	removing := e.remove != nil && e.remove.indexURL == s.indexURL
	var change *backend.StoreKeyChange
	if e.change != nil && e.change.Store == s.id {
		change = e.change
	}
	_, signed := a.conn.(backend.SignedStores)
	settingsListTile().Key("store-" + s.indexURL).Label(name).Children(func() {
		if removing {
			key := storeRemoveKey(s.indexURL)
			cancelOff := e.action != extensionStoreIdle
			settingsConfirmRow(settingsConfirmOpts{
				Title:           m.SettingsRemoveExtensionPrompt(name),
				Hint:            m.SettingsRemoveExtensionHint(),
				CancelKey:       key + "-cancel",
				ConfirmLabel:    m.SettingsRemove(),
				ConfirmKey:      "settings-extension-remove-confirm",
				ConfirmVariant:  btnDanger,
				FocusCancel:     a.takeSettingsConfirmCancelFocus(key, cancelOff),
				CancelDisabled:  cancelOff,
				ConfirmDisabled: busy,
				OnCancel:        a.cancelExtensionStoreRemoval,
				OnConfirm:       a.confirmExtensionStoreRemoval,
			})
			return
		}
		if change != nil {
			key := storeTrustKey(s.id)
			cancelOff := e.action != extensionStoreIdle
			settingsConfirmRow(settingsConfirmOpts{
				Body: func() {
					ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(3)).Children(func() {
						settingName(m.SettingsExtensionKeyChangedTitle(name))
						settingHint(m.SettingsExtensionKeyPinned(change.Fingerprint))
						settingHint(m.SettingsExtensionKeyPublished(change.NewFingerprint))
						settingHint(m.SettingsExtensionKeyChangedHint())
					})
				},
				CancelKey:       key + "-cancel",
				ConfirmLabel:    m.SettingsExtensionKeyTrust(),
				ConfirmKey:      "settings-extension-key-trust",
				ConfirmVariant:  btnPrimary,
				FocusCancel:     a.takeSettingsConfirmCancelFocus(key, cancelOff),
				CancelDisabled:  cancelOff,
				ConfirmDisabled: busy,
				OnCancel:        a.cancelStoreKeyChange,
				OnConfirm:       a.trustStoreKey,
			})
			return
		}
		tk := kitTokens()
		ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(name).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
					if s.legacy {
						ui.Box().Style(style.Height(18), style.Padding(0, 7), style.Radius(9), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(fillColor(t))).Children(func() {
							ui.Text(m.SettingsExtensionLegacy()).Style(style.FontSize(fontSmall), style.FontWeight(600), mutedTextStyle(tk))
						})
					}
				})
				ui.Text(s.indexURL).Style(style.FontSize(fontSmall), mutedTextStyle(tk), style.SingleLine(true))
				if s.fingerprint != "" {
					ui.Text(m.SettingsExtensionStoreFingerprint(s.fingerprint)).Style(style.FontSize(fontSmall), mutedTextStyle(tk), style.SingleLine(true))
				}
			})
			off := busy || e.remove != nil
			if signed {
				a.returnSettingsConfirmFocus(
					toolButton("refresh", m.SettingsExtensionStoreRefreshTooltip(name), iconRefresh, off, func() { a.refreshExtensionStore(s.id) }),
					storeTrustKey(s.id),
					off,
				)
			}
			a.returnSettingsConfirmFocus(
				toolButton("remove", m.SettingsRemoveExtensionTooltip(name), iconTrash, off, func() { a.requestExtensionStoreRemoval(s.indexURL) }),
				storeRemoveKey(s.indexURL),
				off,
			)
		})
	})
}

func (a *app) trackingSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := ui.Untrack(c.Theme)
	tr := a.trackingData()
	if a.settingsFresh || !tr.loaded && !tr.loading && tr.problem == nil {
		a.loadTrackers()
	}
	_, logins := a.conn.(backend.TrackerLogins)
	var tip *settingTip
	if !logins {
		tip = staticTip("tracking-sites", m.SettingsTrackingHint())
	}
	type trKey struct {
		loaded     bool
		loading    bool
		hasErr     bool
		loggingOut int
		loginID    int
		count      int
		hash       uint64
	}
	trHash := func() uint64 {
		var h uint64
		for _, k := range tr.trackers {
			h = h*131 + uint64(k.ID)*17
			if k.LoggedIn {
				h += 3
			}
			if k.TokenExpired {
				h += 5
			}
		}
		return h
	}
	showProblem := func() {
		var listErr trackerListError
		if errors.As(tr.problem, &listErr) {
			settingsProblem(m.SettingsTrackingLoadError(errorDetail(m, listErr.cause)), a.loadTrackers)
		} else {
			settingsProblem(errorDetail(m, tr.problem), a.loadTrackers)
		}
	}
	settingsSectionTip(m.SettingsTrackingSites(), tip, func() {
		ui.DynamicOn(live(func() trKey {
			lid := 0
			if a.trackerLogin != nil {
				lid = a.trackerLogin.tracker
			}
			return trKey{
				loaded:     tr.loaded,
				loading:    !tr.loaded && tr.loading,
				hasErr:     tr.problem != nil,
				loggingOut: tr.loggingOut,
				loginID:    lid,
				count:      len(tr.trackers),
				hash:       trHash(),
			}
		}), func(st trKey) {
			if !st.loaded && tr.problem != nil {
				showProblem()
				return
			}
			if st.loading && !st.loaded {
				settingsLoading()
				return
			}
			if tr.problem != nil {
				showProblem()
			}
			tk := kitTokens()
			for _, k := range tr.trackers {
				k := k
				state, color := m.SettingsTrackingLoggedIn(), mutedTextColor(tk)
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
				settingsTile().Key("tracker-" + k.Name).Children(func() {
					row := ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(12), style.Align(style.Center)).
						Label(m.SettingsTrackingStatus(k.Name, state))
					if !k.LoggedIn && !k.TokenExpired && !logins {
						row.Style(style.Opacity(0.55))
					}
					row.Children(func() {
						trackerBadge(k.Name, 30)
						rowText(k.Name, state, color)
						switch {
						case !logins || open:
						case k.LoggedIn && !k.TokenExpired:
							settingsTextButtonEnd(m.TrackingLogout()).Disabled(st.loggingOut != 0).Label(m.TrackingLogoutOf(k.Name)).
								OnClick(act(func() { a.logoutTracker(k) }))
						default:
							settingsQuietButton(m.TrackingLogin()).Label(m.TrackingLoginTo(k.Name)).
								OnClick(act(func() { a.startTrackerLogin(c.OpenURL, k) }))
						}
					})
					if open {
						a.trackerLoginPanel(l)
					}
				})
			}
		})
	})
}
