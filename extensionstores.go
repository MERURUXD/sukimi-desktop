package main

import (
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type extensionStore struct {
	id, indexURL, name, badge string
	legacy                    bool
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
	if a.conn == nil {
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
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		r, err := s.ExtensionStores(ctx)
		return func() {
			if a.extensionStores == e && e.query == query {
				e.setItems(r, err, m)
			}
		}
	})
}

func (e *extensionStores) setItems(r []backend.Store, err error, m locales.Messages) {
	if errors.Is(err, backend.ErrIncomplete) {
		err = localizedSettingError(m.SettingsExtensionServerNoList())
	}
	e.state = loadState{loaded: err == nil}
	if err != nil {
		e.state.err = func(m locales.Messages) string { return m.SettingsExtensionLoadFailed(errorDetail(m, err)) }
		return
	}
	e.items = nil
	for _, n := range r {
		e.items = append(e.items, extensionStore{id: n.ID, indexURL: n.URL, name: n.Name, badge: n.Badge, legacy: n.Legacy})
	}
	if e.remove != nil && !e.hasID(e.remove.id) {
		e.remove = nil
	}
}

func (e *extensionStores) contains(indexURL string) bool {
	return slices.ContainsFunc(e.items, func(s extensionStore) bool { return s.indexURL == indexURL })
}

func (e *extensionStores) hasID(id string) bool {
	return slices.ContainsFunc(e.items, func(s extensionStore) bool { return s.id == id })
}

// publicKey 是 Shiki 校验插件签名用的仓库公钥，Suwayomi 不用。
func (a *app) addExtensionStore(raw, publicKey string) {
	if a.conn == nil {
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
	a.writeExtensionStore(indexURL, strings.TrimSpace(publicKey), extensionStoreAdd)
}

func (a *app) requestExtensionStoreRemoval(indexURL string) {
	e := a.extensionStores
	if a.conn == nil || e == nil || e.action != extensionStoreIdle {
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
		a.writeExtensionStore(e.remove.id, "", extensionStoreRemove)
	}
}

// target 加仓库时是索引地址，删仓库时是仓库 ID。
func (a *app) writeExtensionStore(target, publicKey string, action extensionStoreAction) {
	e, s, ctx := a.extensionStores, a.conn, a.sessionCtx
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
		expected := target
		if action == extensionStoreAdd {
			added, err := s.AddExtensionStore(ctx, target, publicKey)
			actionErr = err
			if errors.Is(err, backend.ErrIncomplete) {
				actionErr = localizedSettingError(m.SettingsExtensionServerNoConfirmAdd())
			} else if err == nil {
				expected = added.ID
			}
		} else {
			actionErr = s.RemoveExtensionStore(ctx, target)
			if errors.Is(actionErr, backend.ErrIncomplete) {
				actionErr = localizedSettingError(m.SettingsExtensionServerNoConfirmRemove())
			}
		}
		// 即使写失败也可能已经部分完成，仓库、扩展和图源均按服务端现状重读。
		stores, storeErr := s.ExtensionStores(ctx)
		exts, extErr := s.Extensions(ctx)
		sources, srcErr := browseSources(ctx, s)
		if errors.Is(extErr, backend.ErrIncomplete) {
			extErr = localizedSettingError(m.SettingsExtensionServerNoExtensions())
		}
		if errors.Is(srcErr, backend.ErrIncomplete) {
			srcErr = localizedSettingError(m.SettingsExtensionServerNoSources())
		}
		return func() {
			e.action = extensionStoreIdle
			e.setItems(stores, storeErr, m)
			a.takeExtensions(b, exts, extErr)
			a.takeSources(b, sources, srcErr)
			var problems []string
			if actionErr != nil {
				if action == extensionStoreAdd {
					problems = append(problems, m.SettingsExtensionAddFailed(errorDetail(m, actionErr)))
				} else {
					problems = append(problems, m.SettingsExtensionRemoveFailed(errorDetail(m, actionErr)))
				}
			}
			for _, err := range []catalogError{e.state.err, b.extState.err, b.srcState.err} {
				if err != nil {
					problems = append(problems, err(m))
				}
			}
			if actionErr == nil && e.state.loaded && e.hasID(expected) != (action == extensionStoreAdd) {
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
