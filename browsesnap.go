package main

import "github.com/MERURUXD/sukimi-desktop/internal/api"

// 浏览页快照：最近一次取到的图源和扩展列表各存一份（服务端原样的结果）。浏览页第一次建出来时先按它们列出，
// 同时发出的查询取回后替换。只用来显示：全局搜索等图源列表取到最新的（srcState.loaded）才开始，
// 装、卸、更新扩展等扩展列表取到最新的才能点（extensionLocked）。
const (
	sourcesSnapName    = "browse/sources"
	extensionsSnapName = "browse/extensions"
	browseSnapFormat   = "1"
)

func browseSnapVersion(op string) string { return queryVersion(op) + "." + browseSnapFormat }

// takeSources、takeExtensions 采用取回的列表，取到了就存一份。结果交出去后不再改：set* 只从里面读。
func (a *app) takeSources(b *browse, r *api.SourcesResponse, err error) {
	b.setSources(r, err, a.messages())
	if err == nil {
		a.saveSnap(sourcesSnapName, browseSnapVersion(api.Sources_Operation), r)
	}
}

func (a *app) takeExtensions(b *browse, r *api.ExtensionsResponse, err error) {
	b.setExtensions(r, err, a.messages())
	if err == nil {
		a.saveSnap(extensionsSnapName, browseSnapVersion(api.Extensions_Operation), r)
	}
}

// showBrowseSnap 在浏览页刚建出来、查询已经发出后调用；哪份最新的先到了就不用那份快照。
func (a *app) showBrowseSnap(b *browse) {
	if a.snaps == nil {
		return
	}
	snaps, server := a.snaps, a.server
	a.later(func() func() {
		var src api.SourcesResponse
		var ext api.ExtensionsResponse
		hasSrc := snaps.Load(sourcesSnapName, server, browseSnapVersion(api.Sources_Operation), &src) && src.Sources.Nodes != nil
		hasExt := snaps.Load(extensionsSnapName, server, browseSnapVersion(api.Extensions_Operation), &ext) && ext.Extensions.Nodes != nil
		return func() {
			if a.browse != b {
				return
			}
			if hasSrc {
				b.applySourcesSnap(&src)
			}
			if hasExt {
				b.applyExtensionsSnap(&ext)
			}
		}
	})
}

// 只换列表，不动 srcState：最新的还在取（或取失败）的状态照旧显示。
func (b *browse) applySourcesSnap(r *api.SourcesResponse) {
	if b.srcState.loaded || b.sources != nil {
		return
	}
	b.sources = sourcesOf(r)
}

func (b *browse) applyExtensionsSnap(r *api.ExtensionsResponse) {
	if b.extState.loaded || b.exts != nil {
		return
	}
	b.exts, b.extCached = extensionsOf(r), true
}
