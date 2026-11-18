package main

import (
	"net/url"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type extensionStore struct {
	indexURL, name, badge string
	legacy                bool
}

type extensionStoreAction string

const (
	extensionStoreIdle   extensionStoreAction = ""
	extensionStoreAdd    extensionStoreAction = "add"
	extensionStoreRemove extensionStoreAction = "remove"
)

type extensionStores struct {
	items         []extensionStore
	state         loadState
	action        extensionStoreAction
	remove        *extensionStore
	actionText    string
	actionProblem bool
	query         int
}

func (a *app) openExtensionStores() *extensionStores {
	if a.extensionStores == nil {
		a.extensionStores = &extensionStores{}
		a.loadExtensionStores()
	}
	return a.extensionStores
}

func (a *app) loadExtensionStores() {
	if a.session == nil {
		return
	}
	if a.extensionStores == nil {
		a.extensionStores = &extensionStores{}
	}
	e := a.extensionStores
	if e.action != extensionStoreIdle {
		return
	}
	e.query++
	query := e.query
	e.state = loadState{loading: true}
	m := a.messages()
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.ExtensionStores(ctx, s)
		return func() {
			if a.extensionStores == e && e.query == query {
				e.setItems(r, err, m)
			}
		}
	})
}

func (e *extensionStores) setItems(r *api.ExtensionStoresResponse, err error, m locales.Messages) {
	if err == nil && (r == nil || r.ExtensionStores.Nodes == nil) {
		err = localizedSettingError(m.SettingsExtensionServerNoList())
	}
	e.state = loadState{loaded: err == nil}
	if err != nil {
		e.state.err = m.SettingsExtensionLoadFailed(errorDetail(m, err))
		return
	}
	e.items = nil
	for _, n := range r.ExtensionStores.Nodes {
		e.items = append(e.items, extensionStore{indexURL: n.IndexUrl, name: n.Name, badge: n.BadgeLabel, legacy: n.IsLegacy})
	}
	if e.remove != nil && !e.contains(e.remove.indexURL) {
		e.remove = nil
	}
}

func (e *extensionStores) contains(indexURL string) bool {
	return slices.ContainsFunc(e.items, func(s extensionStore) bool { return s.indexURL == indexURL })
}

func (a *app) addExtensionStore(raw string) {
	if a.session == nil {
		return
	}
	e := a.openExtensionStores()
	if e.action != extensionStoreIdle || e.remove != nil {
		return
	}
	indexURL := strings.TrimSpace(raw)
	u, err := url.Parse(indexURL)
	if err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" || u.User != nil {
		e.actionText = a.messages().SettingsExtensionInvalidURL()
		e.actionProblem = true
		return
	}
	if e.contains(indexURL) {
		e.actionText = a.messages().SettingsExtensionDuplicate()
		e.actionProblem = true
		return
	}
	a.writeExtensionStore(indexURL, extensionStoreAdd)
}

func (a *app) requestExtensionStoreRemoval(indexURL string) {
	e := a.extensionStores
	if a.session == nil || e == nil || e.action != extensionStoreIdle {
		return
	}
	for _, s := range e.items {
		if s.indexURL == indexURL {
			e.remove, e.actionText, e.actionProblem = &s, "", false
			return
		}
	}
}

func (a *app) cancelExtensionStoreRemoval() {
	if e := a.extensionStores; e != nil && e.action == extensionStoreIdle {
		e.remove = nil
		e.actionProblem = false
	}
}

func (a *app) confirmExtensionStoreRemoval() {
	if e := a.extensionStores; e != nil && e.remove != nil && e.action == extensionStoreIdle {
		a.writeExtensionStore(e.remove.indexURL, extensionStoreRemove)
	}
}

func (a *app) writeExtensionStore(indexURL string, action extensionStoreAction) {
	e, s, ctx := a.extensionStores, a.session, a.sessionCtx
	if s == nil || e == nil || a.extensionBusy() {
		return
	}
	m := a.messages()
	e.query++
	e.actionProblem = false
	e.action, e.state.loading = action, false
	if action == extensionStoreAdd {
		e.actionText = m.SettingsExtensionAdding()
	} else {
		e.actionText = m.SettingsExtensionRemoving()
	}
	if a.browse == nil {
		a.browse = &browse{}
	}
	b := a.browse
	a.later(func() func() {
		var actionErr error
		expectedURL := indexURL
		if action == extensionStoreAdd {
			r, err := api.AddExtensionStore(ctx, s, indexURL)
			actionErr = err
			if err == nil {
				if r == nil || r.AddExtensionStore == nil || r.AddExtensionStore.ExtensionStore.IndexUrl == "" {
					actionErr = localizedSettingError(m.SettingsExtensionServerNoConfirmAdd())
				} else {
					expectedURL = r.AddExtensionStore.ExtensionStore.IndexUrl
				}
			}
		} else {
			r, err := api.RemoveExtensionStore(ctx, s, indexURL)
			actionErr = err
			if err == nil && (r == nil || r.RemoveExtensionStore == nil || r.RemoveExtensionStore.ExtensionStore != nil && r.RemoveExtensionStore.ExtensionStore.IndexUrl != indexURL) {
				actionErr = localizedSettingError(m.SettingsExtensionServerNoConfirmRemove())
			}
		}
		// 即使写失败也可能已经部分完成，仓库、扩展和图源均按服务端现状重读。
		stores, storeErr := api.ExtensionStores(ctx, s)
		exts, extErr := api.Extensions(ctx, s)
		sources, srcErr := api.Sources(ctx, s)
		if extErr == nil && (exts == nil || exts.Extensions.Nodes == nil) {
			extErr = localizedSettingError(m.SettingsExtensionServerNoExtensions())
		}
		if srcErr == nil && (sources == nil || sources.Sources.Nodes == nil) {
			srcErr = localizedSettingError(m.SettingsExtensionServerNoSources())
		}
		return func() {
			e.action = extensionStoreIdle
			e.setItems(stores, storeErr, m)
			b.setExtensions(exts, extErr, a.messages())
			b.setSources(sources, srcErr, a.messages())
			var problems []string
			if actionErr != nil {
				if action == extensionStoreAdd {
					problems = append(problems, m.SettingsExtensionAddFailed(errorDetail(m, actionErr)))
				} else {
					problems = append(problems, m.SettingsExtensionRemoveFailed(errorDetail(m, actionErr)))
				}
			}
			for _, message := range []string{e.state.err, b.extState.err, b.srcState.err} {
				if message != "" {
					problems = append(problems, message)
				}
			}
			if actionErr == nil && e.state.loaded && e.contains(expectedURL) != (action == extensionStoreAdd) {
				actionLabel := m.SettingsActionAdd()
				if action == extensionStoreRemove {
					actionLabel = m.SettingsRemove()
				}
				problems = append(problems, m.SettingsExtensionNotCompleted(actionLabel))
			}
			if action == extensionStoreAdd {
				e.actionText = m.SettingsExtensionAdded()
			} else {
				e.actionText = m.SettingsExtensionRemoved()
			}
			if len(problems) > 0 {
				e.actionText = strings.Join(problems, m.SettingsListSeparator())
				e.actionProblem = true
			} else {
				e.remove = nil
				e.actionProblem = false
			}
		}
	})
}
