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
	fingerprint               string // Pinned signing-key fingerprint, used only by Shiki.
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
	change        *backend.StoreKeyChange // Key rotation awaiting admin confirmation.
	keyOptional   bool                    // Shiki permits adding a repository without supplying a public key.
	showKey       bool                    // Manual key entry expanded when keyOptional is true.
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
		// If capability detection fails, require the public key. Both the old and new server accept explicit keys.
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
	// Discard the confirmation if the repository is gone or no longer pins the key being replaced.
	if c := e.change; c != nil && !slices.ContainsFunc(e.items, func(s extensionStore) bool {
		return s.id == c.Store && s.fingerprint == c.Fingerprint
	}) {
		e.change = nil
	}
}

// noteStoreKeyChange records rotations reported by install, update, or refresh. The repository row then asks an admin to confirm.
func (a *app) noteStoreKeyChange(err error) bool {
	var changed *backend.StoreKeyChangedError
	if !errors.As(err, &changed) {
		return false
	}
	e := a.openExtensionStores()
	e.change, e.remove = &changed.Change, nil
	if a.section == sectionSettings && a.settingsTab == "sources" && a.settingsPage == "" {
		a.armSettingsConfirmCancel(storeTrustKey(changed.Change.Store))
	}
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
		if e.change != nil {
			key := storeTrustKey(e.change.Store)
			if a.settingsConfirmFocusCancel == key {
				a.settingsConfirmFocusCancel = ""
			}
			if _, signed := a.conn.(backend.SignedStores); signed && e.hasID(e.change.Store) {
				a.armSettingsConfirmRefocus(key)
			}
		}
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

// publicKey is the repository key Shiki uses to verify extension signatures. Suwayomi does not use it.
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
			a.armSettingsConfirmCancel(storeRemoveKey(indexURL))
			return
		}
	}
}

func (a *app) cancelExtensionStoreRemoval() {
	if e := a.extensionStores; e != nil && e.action == extensionStoreIdle {
		if e.remove != nil {
			key := storeRemoveKey(e.remove.indexURL)
			if a.settingsConfirmFocusCancel == key {
				a.settingsConfirmFocusCancel = ""
			}
			if e.contains(e.remove.indexURL) {
				a.armSettingsConfirmRefocus(key)
			}
		}
		e.remove = nil
		e.actionProblem = false
	}
}

func (a *app) confirmExtensionStoreRemoval() {
	if e := a.extensionStores; e != nil && e.remove != nil && e.action == extensionStoreIdle {
		a.writeExtensionStore(e.remove.id, "", extensionStoreRemove)
	}
}

// target is an index URL for add and a repository ID for remove, refresh, or key rotation.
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
		// A failed write can still leave partial changes. Reload repositories, extensions, and sources to show the server's state.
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
				e.change = nil // Invalidate the confirmation on either outcome; refresh again if the repository has rotated its key again.
			}
			// A rotation discovered during refresh is not a refresh failure. Ask for confirmation in the repository row.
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
			// Add/remove are visible in the list. Refresh and key rotation may leave it unchanged, so report them separately.
			if action == extensionStoreRefresh || action == extensionStoreTrust {
				a.say(e.actionStatus.text(a.messages()))
			}
		}
	})
}

// Capture this run's result after rereading repositories, extensions, and sources. A locale change only retranslates the message.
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
