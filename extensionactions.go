package main

import (
	"fmt"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

type extensionAction string

const (
	extensionInstall   extensionAction = "安装"
	extensionUpdate    extensionAction = "更新"
	extensionUninstall extensionAction = "卸载"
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
	if b == nil || s == nil || !valid || a.extensionBusy() {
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
	b.extAction, b.actionText = action, "正在"+string(action)+"扩展…"
	a.later(func() func() {
		var actionErr error
		if all {
			r, err := api.UpgradeExtensions(ctx, s, ids)
			actionErr = err
			if err == nil && (r == nil || r.UpdateExtensions == nil || len(r.UpdateExtensions.Extensions) != len(ids)) {
				actionErr = fmt.Errorf("服务端未返回全部扩展的更新结果")
			}
		} else {
			r, err := api.ChangeExtension(ctx, s, ids[0], patch)
			actionErr = err
			if err == nil && (r == nil || r.UpdateExtension == nil || action != extensionUninstall && r.UpdateExtension.Extension == nil) {
				actionErr = fmt.Errorf("服务端未返回扩展操作结果")
			}
		}
		// 批量操作也可能部分完成后报错，始终重读，保留服务端已经完成的变化。
		exts, extErr := api.Extensions(ctx, s)
		sources, srcErr := api.Sources(ctx, s)
		return func() {
			b.extAction = ""
			b.setExtensions(exts, extErr)
			b.setSources(sources, srcErr)
			var problems []string
			if actionErr != nil {
				problems = append(problems, string(action)+"扩展失败："+actionErr.Error())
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
						problems = append(problems, "部分扩展未完成"+string(action)+"，请重试")
						break
					}
				}
			}
			b.actionText = "扩展" + string(action) + "完成"
			if len(problems) > 0 {
				b.actionText = strings.Join(problems, "；")
			}
		}
	})
}

func (b *browse) setSources(r *api.SourcesResponse, err error) {
	b.srcState = loadState{loaded: err == nil}
	if err != nil {
		b.srcState.err = "图源载入失败：" + err.Error()
		return
	}
	b.sources = nil
	for _, n := range r.Sources.Nodes {
		b.sources = append(b.sources, source{
			id: n.Id, name: n.DisplayName, lang: n.Lang, icon: n.IconUrl, ext: n.Extension.Name,
			version: n.Extension.VersionName, latest: n.SupportsLatest, nsfw: n.ContentWarning != api.ContentWarningSafe,
		})
	}
}

func (b *browse) setExtensions(r *api.ExtensionsResponse, err error) {
	b.extState = loadState{loaded: err == nil}
	if err != nil {
		b.extState.err = "扩展载入失败：" + err.Error()
		return
	}
	b.exts = nil
	for _, n := range r.Extensions.Nodes {
		if n.IsObsolete && !n.IsInstalled {
			continue
		}
		b.exts = append(b.exts, extension{
			pkg: n.PkgName, name: n.Name, lang: n.Lang, version: n.VersionName, icon: n.IconUrl,
			installed: n.IsInstalled, update: n.HasUpdate, nsfw: n.ContentWarning != api.ContentWarningSafe,
		})
	}
}
