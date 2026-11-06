package main

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

type extensionStore struct {
	indexURL, name, badge string
	legacy                bool
}

type extensionStoreAction string

const (
	extensionStoreIdle   extensionStoreAction = ""
	extensionStoreAdd    extensionStoreAction = "添加"
	extensionStoreRemove extensionStoreAction = "移除"
)

type extensionStores struct {
	items      []extensionStore
	state      loadState
	action     extensionStoreAction
	remove     *extensionStore
	actionText string
	query      int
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
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.ExtensionStores(ctx, s)
		return func() {
			if a.extensionStores == e && e.query == query {
				e.setItems(r, err)
			}
		}
	})
}

func (e *extensionStores) setItems(r *api.ExtensionStoresResponse, err error) {
	if err == nil && (r == nil || r.ExtensionStores.Nodes == nil) {
		err = fmt.Errorf("服务端未返回扩展仓库列表")
	}
	e.state = loadState{loaded: err == nil}
	if err != nil {
		e.state.err = "扩展仓库载入失败：" + err.Error()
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
		e.actionText = "请输入有效的 HTTP 或 HTTPS 扩展仓库地址"
		return
	}
	if e.contains(indexURL) {
		e.actionText = "这个扩展仓库已经添加"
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
			e.remove, e.actionText = &s, ""
			return
		}
	}
}

func (a *app) cancelExtensionStoreRemoval() {
	if e := a.extensionStores; e != nil && e.action == extensionStoreIdle {
		e.remove = nil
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
	e.query++
	e.action, e.actionText, e.state.loading = action, "正在"+string(action)+"扩展仓库…", false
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
					actionErr = fmt.Errorf("服务端未确认添加扩展仓库")
				} else {
					expectedURL = r.AddExtensionStore.ExtensionStore.IndexUrl
				}
			}
		} else {
			r, err := api.RemoveExtensionStore(ctx, s, indexURL)
			actionErr = err
			if err == nil && (r == nil || r.RemoveExtensionStore == nil || r.RemoveExtensionStore.ExtensionStore != nil && r.RemoveExtensionStore.ExtensionStore.IndexUrl != indexURL) {
				actionErr = fmt.Errorf("服务端未确认移除扩展仓库")
			}
		}
		// 即使写失败也可能已经部分完成，仓库、扩展和图源均按服务端现状重读。
		stores, storeErr := api.ExtensionStores(ctx, s)
		exts, extErr := api.Extensions(ctx, s)
		sources, srcErr := api.Sources(ctx, s)
		if extErr == nil && (exts == nil || exts.Extensions.Nodes == nil) {
			extErr = fmt.Errorf("服务端未返回扩展列表")
		}
		if srcErr == nil && (sources == nil || sources.Sources.Nodes == nil) {
			srcErr = fmt.Errorf("服务端未返回图源列表")
		}
		return func() {
			e.action = extensionStoreIdle
			e.setItems(stores, storeErr)
			b.setExtensions(exts, extErr)
			b.setSources(sources, srcErr)
			var problems []string
			if actionErr != nil {
				problems = append(problems, string(action)+"扩展仓库失败："+actionErr.Error())
			}
			for _, message := range []string{e.state.err, b.extState.err, b.srcState.err} {
				if message != "" {
					problems = append(problems, message)
				}
			}
			if actionErr == nil && e.state.loaded && e.contains(expectedURL) != (action == extensionStoreAdd) {
				problems = append(problems, "服务端未完成"+string(action)+"扩展仓库，请重试")
			}
			e.actionText = "扩展仓库" + string(action) + "完成"
			if len(problems) > 0 {
				e.actionText = strings.Join(problems, "；")
			} else {
				e.remove = nil
			}
		}
	})
}
