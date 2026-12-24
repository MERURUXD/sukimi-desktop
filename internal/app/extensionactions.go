package app

import (
	"errors"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type extensionAction = backend.ExtensionAction

const (
	extensionInstall   = backend.InstallExtension
	extensionUpdate    = backend.UpdateExtension
	extensionUninstall = backend.UninstallExtension
)

func (b *browse) extensionBusy() bool {
	return b.extAction != "" || b.srcState.loading || b.extState.loading
}

// extensionLocked disables installation, removal, and updates while the extension list is only a local snapshot.
// Acting on stale install or update status can conflict with the server.
func (a *app) extensionLocked() bool {
	return a.extensionBusy() || a.browse != nil && a.browse.extCached
}

func (a *app) extensionBusy() bool {
	return a.browse != nil && a.browse.extensionBusy() || a.extensionStores != nil && a.extensionStores.action != extensionStoreIdle
}

func (a *app) changeExtension(pkg string, action extensionAction) {
	a.runExtensionAction(pkg, action, false)
}

func (a *app) upgradeExtensions() {
	a.runExtensionAction("", extensionUpdate, true)
}

func extensionBusyMessage(action extensionAction) actionMessage {
	return func(m locales.Messages) string { return m.BrowseExtensionBusy(string(action)) }
}

// Snapshot the operation and both reread outcomes. Later list updates must not rewrite this feedback.
func (b *browse) finishExtension(action extensionAction, err error, partial bool, done actionMessage) {
	extErr, srcErr := b.extState.err, b.srcState.err
	if err == nil && extErr == nil && srcErr == nil && !partial {
		b.actionStatus = done
		return
	}
	b.actionStatus = func(m locales.Messages) string {
		var problems []string
		switch {
		case err == errExtensionFileTooLarge:
			problems = append(problems, m.BrowseExtensionFileTooLarge())
		case err != nil:
			problems = append(problems, m.BrowseExtensionFailed(string(action), browseErrorText(m, err)))
		}
		if extErr != nil {
			problems = append(problems, extErr(m))
		}
		if srcErr != nil {
			problems = append(problems, srcErr(m))
		}
		if partial {
			problems = append(problems, m.BrowseExtensionPartial(string(action)))
		}
		return strings.Join(problems, m.BrowseListSeparator())
	}
}

func (a *app) runExtensionAction(pkg string, action extensionAction, all bool) {
	b, s, ctx := a.browse, a.conn, a.sessionCtx
	valid := action == extensionInstall || action == extensionUpdate || action == extensionUninstall
	if b == nil || s == nil || !valid || a.extensionLocked() {
		return
	}
	var ids []string
	for _, e := range b.exts {
		if all && e.installed && e.update || !all && e.pkg == pkg && (action == extensionInstall && !e.installed ||
			action == extensionUpdate && e.installed && e.update ||
			action == extensionUninstall && e.installed) {
			ids = append(ids, e.pkg)
		}
	}
	if len(ids) == 0 {
		return
	}
	b.extAction, b.actionStatus = action, extensionBusyMessage(action)
	a.later(func() func() {
		var actionErr error
		if all {
			actionErr = s.UpdateExtensions(ctx, ids)
			if errors.Is(actionErr, backend.ErrIncomplete) {
				actionErr = newBrowseError(browseErrExtensionsResponse)
			}
		} else {
			actionErr = s.ChangeExtension(ctx, ids[0], action)
			if errors.Is(actionErr, backend.ErrIncomplete) {
				actionErr = newBrowseError(browseErrExtensionResponse)
			}
		}
		// A bulk operation can partially succeed before returning an error. Always reload to retain the changes that actually landed.
		exts, extErr := s.Extensions(ctx)
		sources, srcErr := browseSources(ctx, s)
		return func() {
			b.extAction = ""
			a.takeExtensions(b, exts, extErr)
			a.takeSources(b, sources, srcErr)
			if actionErr != nil {
				a.noteStoreKeyChange(actionErr)
			}
			partial := false
			if actionErr == nil && extErr == nil {
				for _, id := range ids {
					found, done := false, false
					for _, e := range b.exts {
						if e.pkg == id {
							found = true
							done = action == extensionInstall && e.installed ||
								action == extensionUpdate && e.installed && !e.update ||
								action == extensionUninstall && !e.installed
							break
						}
					}
					if !done && (found || action != extensionUninstall) {
						partial = true
						break
					}
				}
			}
			b.finishExtension(action, actionErr, partial, func(m locales.Messages) string {
				return m.BrowseExtensionDone(string(action))
			})
		}
	})
}

func (b *browse) setSources(r []backend.Source, err error) {
	b.srcState = loadState{loaded: err == nil}
	if err != nil {
		b.srcState.err = func(m locales.Messages) string { return m.BrowseSourcesLoadFailed(errorDetail(m, err)) }
		return
	}
	b.splitSources(r)
}

func (b *browse) splitSources(r []backend.Source) {
	b.sources, b.unavailable = nil, nil
	for i, src := range sourcesOf(r) {
		if r[i].Unavailable {
			b.unavailable = append(b.unavailable, src)
		} else {
			b.sources = append(b.sources, src)
		}
	}
}

func sourcesOf(r []backend.Source) []source {
	var out []source
	for _, n := range r {
		out = append(out, source{
			id: n.ID, name: n.Name, lang: n.Lang, icon: n.Icon, ext: n.Extension,
			managed: n.Local, version: n.Version, latest: n.Latest, rating: n.Rating,
		})
	}
	return out
}

func (b *browse) setExtensions(r []backend.Extension, err error) {
	b.extState = loadState{loaded: err == nil}
	if err != nil {
		b.extState.err = func(m locales.Messages) string { return m.BrowseExtensionsLoadFailed(errorDetail(m, err)) }
		return
	}
	b.exts, b.extCached = extensionsOf(r), false
}

func extensionsOf(r []backend.Extension) []extension {
	var out []extension
	for _, n := range r {
		out = append(out, extension{
			pkg: n.ID, name: n.Name, lang: n.Lang, version: n.Version, icon: n.Icon,
			installed: n.Installed, update: n.Update, rating: n.Rating,
		})
	}
	return out
}
