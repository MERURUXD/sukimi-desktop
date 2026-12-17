package app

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
	fingerprint               string // 固定的签名公钥指纹，仅 Shiki
}

type extensionStoreAction string

const (
	extensionStoreIdle    extensionStoreAction = ""
	extensionStoreAdd     extensionStoreAction = "add"
	extensionStoreRemove  extensionStoreAction = "remove"
	extensionStoreRefresh extensionStoreAction = "refresh"
	extensionStoreTrust   extensionStoreAction = "trust"
)

type extensionStores struct {
	items         []extensionStore
	state         loadState
	action        extensionStoreAction
	remove        *extensionStore
	change        *backend.StoreKeyChange // 等管理员确认的换钥
	keyOptional   bool                    // 加仓库可以不给公钥（Shiki）
	showKey       bool                    // keyOptional 时展开了手动填公钥
	actionStatus  actionMessage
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
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		r, err := s.ExtensionStores(ctx)
		// 问不出来按必须填公钥画：填了公钥的请求新旧服务端都认。
		optional := false
		if signed, ok := s.(backend.SignedStores); ok && err == nil {
			optional, _ = signed.StoreKeyOptional(ctx)
		}
		return func() {
			if a.extensionStores == e && e.query == query {
				e.keyOptional = optional
				e.setItems(r, err)
			}
		}
	})
}

func (e *extensionStores) setItems(r []backend.Store, err error) {
	if errors.Is(err, backend.ErrIncomplete) {
		err = catalogError(locales.Messages.SettingsExtensionServerNoList)
	}
	e.state = loadState{loaded: err == nil}
	if err != nil {
		e.state.err = func(m locales.Messages) string { return m.SettingsExtensionLoadFailed(errorDetail(m, err)) }
		return
	}
	e.items = nil
	for _, n := range r {
		e.items = append(e.items, extensionStore{id: n.ID, indexURL: n.URL, name: n.Name, badge: n.Badge, legacy: n.Legacy, fingerprint: n.Fingerprint})
	}
	if e.remove != nil && !e.hasID(e.remove.id) {
		e.remove = nil
	}
	// 仓库没了，或固定的公钥已经不是要换掉的那个，确认就作废
	if c := e.change; c != nil && !slices.ContainsFunc(e.items, func(s extensionStore) bool {
		return s.id == c.Store && s.fingerprint == c.Fingerprint
	}) {
		e.change = nil
	}
}

// noteStoreKeyChange 记下安装、更新或刷新时发现的换钥，设置页的仓库行据此请管理员确认。
func (a *app) noteStoreKeyChange(err error) bool {
	var changed *backend.StoreKeyChangedError
	if !errors.As(err, &changed) {
		return false
	}
	e := a.openExtensionStores()
	e.change, e.remove = &changed.Change, nil
	return true
}

func (a *app) refreshExtensionStore(id string) {
	if e := a.extensionStores; e != nil && e.action == extensionStoreIdle {
		e.change, e.remove = nil, nil
		a.writeExtensionStore(id, "", extensionStoreRefresh)
	}
}

func (a *app) cancelStoreKeyChange() {
	if e := a.extensionStores; e != nil && e.action == extensionStoreIdle {
		e.change = nil
	}
}

func (a *app) trustStoreKey() {
	if e := a.extensionStores; e != nil && e.change != nil && e.action == extensionStoreIdle {
		a.writeExtensionStore(e.change.Store, "", extensionStoreTrust)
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
		e.actionStatus = locales.Messages.SettingsExtensionInvalidURL
		e.actionProblem = true
		return
	}
	if e.contains(indexURL) {
		e.actionStatus = locales.Messages.SettingsExtensionDuplicate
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
			e.remove, e.change, e.actionStatus, e.actionProblem = &s, nil, nil, false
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

// target 加仓库时是索引地址，删除、刷新与换公钥时是仓库 ID。
func (a *app) writeExtensionStore(target, publicKey string, action extensionStoreAction) {
	e, s, ctx := a.extensionStores, a.conn, a.sessionCtx
	if s == nil || e == nil || a.extensionBusy() {
		return
	}
	e.query++
	e.actionProblem = false
	e.action, e.state.loading = action, false
	var change backend.StoreKeyChange
	switch action {
	case extensionStoreAdd:
		e.actionStatus = locales.Messages.SettingsExtensionAdding
	case extensionStoreRemove:
		e.actionStatus = locales.Messages.SettingsExtensionRemoving
	case extensionStoreRefresh:
		e.actionStatus = locales.Messages.SettingsExtensionRefreshing
	case extensionStoreTrust:
		e.actionStatus, change = locales.Messages.SettingsExtensionTrusting, *e.change
	}
	if a.browse == nil {
		a.browse = &browse{}
	}
	b := a.browse
	a.later(func() func() {
		var actionErr error
		expected := target
		switch action {
		case extensionStoreAdd:
			added, err := s.AddExtensionStore(ctx, target, publicKey)
			actionErr = err
			if errors.Is(err, backend.ErrIncomplete) {
				actionErr = catalogError(locales.Messages.SettingsExtensionServerNoConfirmAdd)
			} else if err == nil {
				expected = added.ID
			}
		case extensionStoreRemove:
			actionErr = s.RemoveExtensionStore(ctx, target)
			if errors.Is(actionErr, backend.ErrIncomplete) {
				actionErr = catalogError(locales.Messages.SettingsExtensionServerNoConfirmRemove)
			}
		case extensionStoreRefresh:
			actionErr = s.(backend.SignedStores).RefreshExtensionStore(ctx, target)
		case extensionStoreTrust:
			actionErr = s.(backend.SignedStores).TrustStoreKey(ctx, change)
		}
		// 即使写失败也可能已经部分完成，仓库、扩展和图源均按服务端现状重读。
		stores, storeErr := s.ExtensionStores(ctx)
		exts, extErr := s.Extensions(ctx)
		sources, srcErr := browseSources(ctx, s)
		if errors.Is(extErr, backend.ErrIncomplete) {
			extErr = catalogError(locales.Messages.SettingsExtensionServerNoExtensions)
		}
		if errors.Is(srcErr, backend.ErrIncomplete) {
			srcErr = catalogError(locales.Messages.SettingsExtensionServerNoSources)
		}
		return func() {
			e.action = extensionStoreIdle
			e.setItems(stores, storeErr)
			a.takeExtensions(b, exts, extErr)
			a.takeSources(b, sources, srcErr)
			if action == extensionStoreTrust {
				e.change = nil // 不论成败都作废；仓库又换了钥匙就重新刷新
			}
			// 刷新发现换钥不算失败：仓库行里请管理员确认
			if action == extensionStoreRefresh && a.noteStoreKeyChange(actionErr) {
				e.actionStatus, e.actionProblem = nil, false
				return
			}
			if errors.Is(actionErr, backend.ErrNoStoreKey) {
				e.showKey = true
			}
			adding := action == extensionStoreAdd
			partial := actionErr == nil && (adding || action == extensionStoreRemove) && e.state.loaded && e.hasID(expected) != adding
			if msg := storeProblems(action, actionErr, partial, e.state.err, b.extState.err, b.srcState.err); msg != nil {
				e.actionStatus, e.actionProblem = msg, true
				return
			}
			switch action {
			case extensionStoreAdd:
				e.actionStatus = locales.Messages.SettingsExtensionAdded
			case extensionStoreRemove:
				e.actionStatus = locales.Messages.SettingsExtensionRemoved
			case extensionStoreRefresh:
				e.actionStatus = locales.Messages.SettingsExtensionRefreshed
			case extensionStoreTrust:
				e.actionStatus = locales.Messages.SettingsExtensionTrusted
			}
			e.remove = nil
			e.actionProblem = false
			// 增删看列表就知道成了；刷新和换公钥列表多半不变，另说一声
			if action == extensionStoreRefresh || action == extensionStoreTrust {
				a.say(e.actionStatus.text(a.messages()))
			}
		}
	})
}

// 重读仓库、扩展和图源后固定这一轮的结果，切换语言时只重译，不再查当前列表。
func storeProblems(action extensionStoreAction, actionErr error, partial bool, reload ...catalogError) actionMessage {
	if actionErr == nil && !partial && !slices.ContainsFunc(reload, func(e catalogError) bool { return e != nil }) {
		return nil
	}
	return func(m locales.Messages) string {
		var problems []string
		if actionErr != nil {
			detail := errorDetail(m, actionErr)
			switch action {
			case extensionStoreAdd:
				problems = append(problems, m.SettingsExtensionAddFailed(detail))
			case extensionStoreRemove:
				problems = append(problems, m.SettingsExtensionRemoveFailed(detail))
			case extensionStoreRefresh:
				problems = append(problems, m.SettingsExtensionRefreshFailed(detail))
			case extensionStoreTrust:
				problems = append(problems, m.SettingsExtensionTrustFailed(detail))
			}
		}
		for _, err := range reload {
			if err != nil {
				problems = append(problems, err(m))
			}
		}
		if partial {
			label := m.SettingsActionAdd()
			if action == extensionStoreRemove {
				label = m.SettingsRemove()
			}
			problems = append(problems, m.SettingsExtensionNotCompleted(label))
		}
		return strings.Join(problems, m.SettingsListSeparator())
	}
}
