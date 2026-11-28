package main

import (
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type extensionAction string

const (
	extensionInstall   extensionAction = "install"
	extensionUpdate    extensionAction = "update"
	extensionUninstall extensionAction = "uninstall"
)

// patch 只设置一个命令，避免同时发出安装、更新和卸载。
func (action extensionAction) patch() (api.UpdateExtensionPatchInput, bool) {
	yes := true
	switch action {
	case extensionInstall:
		return api.UpdateExtensionPatchInput{Install: &yes}, true
	case extensionUpdate:
		return api.UpdateExtensionPatchInput{Update: &yes}, true
	case extensionUninstall:
		return api.UpdateExtensionPatchInput{Uninstall: &yes}, true
	}
	return api.UpdateExtensionPatchInput{}, false
}

func (b *browse) extensionBusy() bool {
	return b.extAction != "" || b.srcState.loading || b.extState.loading
}

// extensionLocked：装、卸、更新扩展的按钮点不了。列表还是快照里的（最新的没取到）时也不让点，
// 按旧列表判断要不要装、能不能更新会和服务端对不上。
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

func (a *app) runExtensionAction(pkg string, action extensionAction, all bool) {
	b, s, ctx := a.browse, a.session, a.sessionCtx
	patch, valid := action.patch()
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
	b.extAction, b.actionText = action, a.messages().BrowseExtensionBusy(string(action))
	a.later(func() func() {
		var actionErr error
		if all {
			r, err := api.UpgradeExtensions(ctx, s, ids)
			actionErr = err
			if err == nil && (r == nil || r.UpdateExtensions == nil || len(r.UpdateExtensions.Extensions) != len(ids)) {
				actionErr = newBrowseError(browseErrExtensionsResponse)
			}
		} else {
			r, err := api.ChangeExtension(ctx, s, ids[0], patch)
			actionErr = err
			if err == nil && (r == nil || r.UpdateExtension == nil || action != extensionUninstall && r.UpdateExtension.Extension == nil) {
				actionErr = newBrowseError(browseErrExtensionResponse)
			}
		}
		// 批量操作也可能部分完成后报错，始终重读，保留服务端已经完成的变化。
		exts, extErr := api.Extensions(ctx, s)
		sources, srcErr := api.Sources(ctx, s)
		return func() {
			m := a.messages()
			b.extAction = ""
			a.takeExtensions(b, exts, extErr)
			a.takeSources(b, sources, srcErr)
			var problems []string
			if actionErr != nil {
				problems = append(problems, m.BrowseExtensionFailed(string(action), browseErrorText(m, actionErr)))
			}
			if extErr != nil {
				problems = append(problems, b.extState.err)
			}
			if srcErr != nil {
				problems = append(problems, b.srcState.err)
			}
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
						problems = append(problems, m.BrowseExtensionPartial(string(action)))
						break
					}
				}
			}
			b.actionText = m.BrowseExtensionDone(string(action))
			if len(problems) > 0 {
				b.actionText = strings.Join(problems, m.BrowseListSeparator())
			}
		}
	})
}

func (b *browse) setSources(r *api.SourcesResponse, err error, ms ...locales.Messages) {
	m := locales.In("")
	if len(ms) > 0 {
		m = ms[0]
	}
	b.srcState = loadState{loaded: err == nil}
	if err != nil {
		b.srcState.err = m.BrowseSourcesLoadFailed(errorDetail(m, err))
		return
	}
	b.sources = sourcesOf(r)
}

func sourcesOf(r *api.SourcesResponse) []source {
	var out []source
	for _, n := range r.Sources.Nodes {
		out = append(out, source{
			id: n.Id, name: n.DisplayName, lang: n.Lang, icon: n.IconUrl, ext: n.Extension.Name,
			version: n.Extension.VersionName, latest: n.SupportsLatest, nsfw: n.ContentWarning != api.ContentWarningSafe,
		})
	}
	return out
}

func (b *browse) setExtensions(r *api.ExtensionsResponse, err error, ms ...locales.Messages) {
	m := locales.In("")
	if len(ms) > 0 {
		m = ms[0]
	}
	b.extState = loadState{loaded: err == nil}
	if err != nil {
		b.extState.err = m.BrowseExtensionsLoadFailed(errorDetail(m, err))
		return
	}
	b.exts, b.extCached = extensionsOf(r), false
}

func extensionsOf(r *api.ExtensionsResponse) []extension {
	var out []extension
	for _, n := range r.Extensions.Nodes {
		if n.IsObsolete && !n.IsInstalled {
			continue
		}
		out = append(out, extension{
			pkg: n.PkgName, name: n.Name, lang: n.Lang, version: n.VersionName, icon: n.IconUrl,
			installed: n.IsInstalled, update: n.HasUpdate, nsfw: n.ContentWarning != api.ContentWarningSafe,
		})
	}
	return out
}
