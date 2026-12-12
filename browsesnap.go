package main

import (
	"maps"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 浏览页快照：最近一次取到的图源和扩展列表各存一份。浏览页第一次建出来时先按它们列出，
// 同时发出的查询取回后替换。只用来显示：全局搜索等图源列表取到最新的（srcState.loaded）才开始，
// 装、卸、更新扩展等扩展列表取到最新的才能点（extensionLocked）。
const (
	sourcesSnapName    = "browse/sources"
	extensionsSnapName = "browse/extensions"
	browseSnapFormat   = "3"
)

func browseSnapVersion(kind backend.Kind) string { return snapVersion(kind, browseSnapFormat) }

// takeSources、takeExtensions 采用取回的列表，取到了就存一份。结果交出去后不再改：set* 只从里面读。
func (a *app) takeSources(b *browse, r []backend.Source, err error) {
	b.setSources(r, err)
	if a.search != nil {
		a.searchSources(a.search) // 全局搜索在等图源列表
	}
	if err == nil {
		// 插件安装或更新后，书库和未安装来源的快照可能仍是旧的。
		adult := maps.Clone(a.marks.adult)
		if adult == nil {
			adult = map[string]bool{}
		}
		for _, s := range r {
			adult[s.ID] = s.Rating == backend.Adult
		}
		if !maps.Equal(a.marks.adult, adult) {
			a.marks.adult = adult
			a.marks.rev++
		}
		a.saveSnap(sourcesSnapName, browseSnapVersion(a.kind()), r)
	}
}

func (a *app) takeExtensions(b *browse, r []backend.Extension, err error) {
	b.setExtensions(r, err)
	if err == nil {
		a.saveSnap(extensionsSnapName, browseSnapVersion(a.kind()), r)
	}
}

// showBrowseSnap 在浏览页刚建出来、查询已经发出后调用；哪份最新的先到了就不用那份快照。
func (a *app) showBrowseSnap(b *browse) {
	if a.snaps == nil {
		return
	}
	snaps, server, version := a.snaps, a.account, browseSnapVersion(a.kind())
	a.later(func() func() {
		var src []backend.Source
		var ext []backend.Extension
		hasSrc := snaps.Load(sourcesSnapName, server, version, &src) && src != nil
		hasExt := snaps.Load(extensionsSnapName, server, version, &ext) && ext != nil
		return func() {
			if a.browse != b {
				return
			}
			if hasSrc {
				b.applySourcesSnap(src)
			}
			if hasExt {
				b.applyExtensionsSnap(ext)
			}
		}
	})
}

// 只换列表，不动 srcState：最新的还在取（或取失败）的状态照旧显示。
func (b *browse) applySourcesSnap(r []backend.Source) {
	if b.srcState.loaded || b.sources != nil {
		return
	}
	b.sources = sourcesOf(r)
}

func (b *browse) applyExtensionsSnap(r []backend.Extension) {
	if b.extState.loaded || b.exts != nil {
		return
	}
	b.exts, b.extCached = extensionsOf(r), true
}
