package app

import (
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// downloadAheadMax keeps the setting within the range of a stepper. The server
// accepts up to backend.MaxDownloadAhead.
const downloadAheadMax = 20

func (c *config) downloadAhead() int { return min(downloadAheadMax, max(0, c.DownloadAhead)) }

// startReadAhead applies the saved count to a new session. It sends nothing:
// the first settled chapter asks whether the server supports read-ahead.
func (a *app) startReadAhead() {
	if _, ok := a.conn.(backend.DownloadPolicy); ok && a.cfg.downloadAhead() > 0 {
		a.setReadAheadCount(a.cfg.downloadAhead())
	}
}

func (a *app) setDownloadAhead(n int) {
	was := a.cfg.downloadAhead()
	a.cfg.DownloadAhead = min(downloadAheadMax, max(0, n))
	a.saveConfig()
	a.setReadAheadCount(a.cfg.downloadAhead())
	if ra := &a.downloadPolicy().readAhead; was > 0 && a.cfg.downloadAhead() == 0 && !ra.hasActive && !ra.inflight && !ra.unconfirmed {
		// An earlier run may have left a window this session knows nothing about.
		a.clearReadAheadWindow()
	}
}

// openDownloadPolicy reads the scope when settings open, unless the server cannot have one.
func (a *app) openDownloadPolicy() *downloadPolicyState {
	st := a.downloadPolicy()
	if st.status == dlPolicyUnloaded || a.settingsFresh && st.status != dlPolicyLoading {
		a.loadDownloadPolicy()
	}
	return st
}

func (a *app) downloadPolicyShown() bool {
	st := a.dlPolicy
	return st != nil && st.supported != nil && *st.supported
}

func downloadScopeSummary(m locales.Messages, s backend.DownloadScope) string {
	chosen := s.Favorites || s.ShelfID > 0 || s.DefaultCategory == backend.InclusionInclude
	except := s.DefaultCategory == backend.InclusionExclude
	for _, v := range s.Categories {
		chosen = chosen || v == backend.InclusionInclude
		except = except || v == backend.InclusionExclude
	}
	switch {
	case chosen:
		return m.SettingsDownloadScopeChosen()
	case except:
		return m.SettingsDownloadScopeExcept()
	}
	return m.SettingsDownloadScopeAll()
}

// downloadPolicyRows follow the automatic download switch. They do not depend
// on it: read-ahead works on its own and obeys the scope's exclusions.
func (a *app) downloadPolicyRows(m locales.Messages) {
	settingRowWith(m.SettingsDownloadAhead(), "", settingOpts{tip: staticTip("download-ahead", m.SettingsDownloadAheadHint())}, func() {
		stepper(stepperOpts{
			key: "step-download-ahead", max: downloadAheadMax, value: live(a.cfg.downloadAhead), roll: &digitRoll{},
			label: live(func() string {
				return m.SettingsPickerAria(m.SettingsDownloadAhead(), strconv.Itoa(a.cfg.downloadAhead()))
			}),
			dec:  func() string { return m.SettingsStepDown(m.SettingsDownloadAhead()) },
			inc:  func() string { return m.SettingsStepUp(m.SettingsDownloadAhead()) },
			step: func(delta int) { a.setDownloadAhead(a.cfg.downloadAhead() + delta) },
		})
	})
	a.returnSettingsPageFocus(
		settingsLinkLive("download-scope", m.SettingsDownloadScope(), "", live(func() string {
			if st := a.dlPolicy; st != nil && st.scopeLoaded {
				return downloadScopeSummary(m, st.scope)
			}
			return ""
		}), func() { a.openSettingsPage(pageDownloadScope) }),
		"download-scope",
	)
}

// scopeShelf is a manual shelf the server can include in or exclude from downloads.
type scopeShelf struct {
	category int
	name     string
}

func (a *app) scopeShelves(m locales.Messages) []scopeShelf {
	var out []scopeShelf
	for _, b := range a.bookshelves() {
		if b.key.kind == shelfSmart {
			continue
		}
		for _, id := range b.categories {
			out = append(out, scopeShelf{id, b.label(m)})
		}
	}
	return out
}

// scopeSmartShelves lists the smart shelves that can be chosen, and the chosen
// one even when it cannot be used, so that it can be seen and replaced.
func (a *app) scopeSmartShelves(m locales.Messages, chosen int64) (opts [][2]string, blocked bool) {
	opts = [][2]string{{"0", m.SettingsDownloadScopeSmartNone()}}
	for _, v := range a.autoDownloadSafeShelves() {
		opts = append(opts, [2]string{strconv.FormatInt(v.ID, 10), v.Name})
	}
	key := strconv.FormatInt(chosen, 10)
	if hasOption(opts, key) {
		return opts, false
	}
	name := m.ShelfRuleGoneShelf()
	if v, ok := a.smartShelves.byID[chosen]; ok {
		name = v.Name
	}
	return append(opts, [2]string{key, name}), true
}

func (a *app) downloadScopePage() {
	m := locales.In(ui.Current().Locale())
	if a.settingsFresh || a.smartShelves == nil {
		a.loadSmartShelves()
	}
	a.openDownloadPolicy()

	type pageKey struct {
		unsupported, loaded, shelves, favorites bool
		loadErr, manualSaveErr                  error
	}
	hasFavoriteShelf := func() bool {
		b, ok := a.bookshelf(shelfKey{kind: shelfFavorite})
		return ok && len(b.categories) > 0
	}
	ui.DynamicOn(live(func() pageKey {
		st := a.downloadPolicy()
		return pageKey{
			unsupported: st.status == dlPolicyUnsupported,
			loaded:      st.scopeLoaded, shelves: a.shelfDefs.loaded,
			// Servers whose favorites are a shelf list them below. A choice made before that stays visible.
			favorites: !hasFavoriteShelf() || st.scope.Favorites,
			loadErr:   st.err, manualSaveErr: st.manualSaveErr,
		}
	}), func(k pageKey) {
		if k.unsupported {
			settingsSection("", "", func() { settingsNote(m.ErrorNotSupported()) })
			return
		}
		manualSaving := live(func() bool {
			st := a.downloadPolicy()
			return st.status == dlPolicySaving && st.saveTarget == dlScopeTargetManual
		})
		off := live(func() bool {
			st := a.downloadPolicy()
			return st.status == dlPolicySaving || st.status == dlPolicyLoading || st.status == dlPolicyFailed || !st.scopeLoaded || st.scopeUnconfirmed
		})
		rereadManual := func() {
			a.downloadPolicy().clearSaveErr(dlScopeTargetManual)
			a.loadDownloadPolicy()
		}
		settingsBusySectionTip(m.ShelfManual(), staticTip("download-scope", m.SettingsDownloadScopeNote()), manualSaving, func() {
			if k.loadErr != nil {
				settingsProblem(settingsErrorMessage(m, k.loadErr), a.loadDownloadPolicy)
			}
			if k.manualSaveErr != nil && (k.loaded || k.loadErr == nil) {
				settingsProblem(settingsSaveErrorMessage(m, k.manualSaveErr), rereadManual)
			}
			if !k.loaded || !k.shelves {
				if k.loadErr == nil && k.manualSaveErr == nil {
					settingsLoading()
				}
				return
			}
			if k.favorites {
				settingSwitchKey("download-scope-favorites", m.LibraryFavorite(), "",
					live(func() bool { return a.downloadPolicy().scope.Favorites }), off, func(on bool) {
						a.setDownloadScope(dlScopeTargetManual, backend.DownloadScopePatch{Favorites: &on})
					})
			}
			ui.DynamicOn(live(func() string { return scopeShelfSignature(a.scopeShelves(m)) }), func(string) {
				for _, s := range append(a.scopeShelves(m), scopeShelf{0, m.SettingsDownloadScopeUnshelved()}) {
					a.scopeShelfRow(m, s, off)
				}
			})
		})
		if k.loaded {
			a.scopeSmartRow(m, off)
		}
	})
}

func scopeShelfSignature(list []scopeShelf) string {
	var sig []byte
	for _, s := range list {
		sig = strconv.AppendInt(sig, int64(s.category), 10)
		sig = strconv.AppendQuote(sig, s.name)
	}
	return string(sig)
}

func (a *app) scopeShelfRow(m locales.Messages, s scopeShelf, off func() bool) {
	value := func() backend.Inclusion {
		scope := a.downloadPolicy().scope
		v := scope.DefaultCategory
		if s.category != 0 {
			v = scope.Categories[s.category]
		}
		if v == "" {
			return backend.InclusionUnset // A shelf made after the scope was read.
		}
		return v
	}
	opts := [][2]string{
		{string(backend.InclusionUnset), m.SettingsDownloadScopeUnset()},
		{string(backend.InclusionInclude), m.SettingsDownloadScopeInclude()},
		{string(backend.InclusionExclude), m.SettingsDownloadScopeExclude()},
	}
	a.settingPickLive("download-scope-"+strconv.Itoa(s.category), s.name, "",
		func() [][2]string { return opts }, live(func() string { return string(value()) }), off, func(v string) {
			if backend.Inclusion(v) != value() {
				a.setCategoryDownload(s.category, backend.Inclusion(v))
			}
		})
}

func (a *app) scopeSmartRow(m locales.Messages, off func() bool) {
	type smartKey struct {
		state   smartShelvesLoadState
		read    bool
		rev     uint64
		saveErr error
	}
	ui.DynamicOn(live(func() smartKey {
		s := a.smartShelves
		st := a.downloadPolicy()
		if s == nil {
			return smartKey{saveErr: st.smartSaveErr}
		}
		return smartKey{state: s.state, read: s.rev > 0, rev: s.rev, saveErr: st.smartSaveErr}
	}), func(k smartKey) {
		if k.state == smartShelvesUnsupported {
			return
		}
		smartSaving := live(func() bool {
			st := a.downloadPolicy()
			return st.status == dlPolicySaving && st.saveTarget == dlScopeTargetSmart
		})
		settingsBusySection(m.ShelfSmart(), "", smartSaving, func() {
			if k.saveErr != nil {
				rereadSmart := func() {
					a.downloadPolicy().clearSaveErr(dlScopeTargetSmart)
					a.loadDownloadPolicy()
				}
				settingsProblem(settingsSaveErrorMessage(m, k.saveErr), rereadSmart)
			}
			if !k.read {
				if k.state == smartShelvesFailed {
					settingsProblem(settingsErrorMessage(m, a.smartShelves.err), a.loadSmartShelves)
				} else {
					settingsLoading()
				}
				return
			}
			chosen := func() int64 { return a.downloadPolicy().scope.ShelfID }
			options := func() [][2]string { opts, _ := a.scopeSmartShelves(m, chosen()); return opts }
			hint := live(func() string {
				if _, blocked := a.scopeSmartShelves(m, chosen()); blocked {
					return m.SettingsDownloadScopeSmartBlocked()
				}
				return ""
			})
			a.settingPickHinted("download-scope-smart", m.SettingsDownloadScopeSmart(), hint, options,
				live(func() string { return strconv.FormatInt(chosen(), 10) }), off, func(v string) {
					id, err := strconv.ParseInt(v, 10, 64)
					if err != nil || id == chosen() {
						return
					}
					safe := a.autoDownloadSafeShelves()
					if id != 0 && !slices.ContainsFunc(safe, func(s shelves.ShelfView) bool { return s.ID == id }) {
						return // It changed while the menu was open.
					}
					a.setDownloadScope(dlScopeTargetSmart, backend.DownloadScopePatch{ShelfID: &id})
				})
		})
	})
}

// openSmartUpdates reads the preference when settings open.
func (a *app) openSmartUpdates() {
	if s := &a.ensureUpdateForecasts().smart; s.status == forecastsUnloaded || a.settingsFresh && s.status != forecastsLoading {
		a.loadSmartUpdates()
	}
}

func (a *app) smartUpdatesSaving() bool {
	return a.updateForecasts != nil && a.updateForecasts.smart.saving
}

// smartUpdatesRow reports its own failures: the preference is read and written
// apart from the other account settings.
func (a *app) smartUpdatesRow(m locales.Messages) {
	type rowKey struct {
		known      bool
		load, save error
	}
	smart := func() *smartUpdatesState { return &a.ensureUpdateForecasts().smart }
	ui.DynamicOn(live(func() rowKey {
		s := smart()
		if s.status == forecastsUnsupported {
			return rowKey{}
		}
		return rowKey{known: s.value != smartUpdatesUnknown, load: s.err, save: s.saveErr}
	}), func(k rowKey) {
		reread := act(func() {
			smart().saveErr = nil
			a.loadSmartUpdates()
		})
		switch {
		case k.save != nil:
			settingsProblem(settingsSaveErrorMessage(m, k.save), reread)
		case k.load != nil:
			settingsProblem(settingsErrorMessage(m, k.load), reread)
		}
		if !k.known {
			return // Hidden until the server is known to have it.
		}
		settingSwitchTip("settings-smart-updates", m.SettingsSmartUpdates(), staticTip("smart-updates", m.SettingsSmartUpdatesHint()),
			live(func() bool {
				s := smart()
				if s.saving {
					return s.pending.Enabled()
				}
				return s.value.Enabled()
			}), live(a.smartUpdatesSaving), a.setSmartUpdates)
	})
}
