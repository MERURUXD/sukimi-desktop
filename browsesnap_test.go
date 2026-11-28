package main

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

func browseSnapsSaved(h *harness) bool {
	var src api.SourcesResponse
	var ext api.ExtensionsResponse
	return h.a.snaps.Load(sourcesSnapName, h.url, browseSnapVersion(api.Sources_Operation), &src) && len(src.Sources.Nodes) > 0 &&
		h.a.snaps.Load(extensionsSnapName, h.url, browseSnapVersion(api.Extensions_Operation), &ext) && len(ext.Extensions.Nodes) > 0
}

// browseSnapHarness 连上一次、看过浏览页，等图源和扩展两份快照存好。
func browseSnapHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.useSnaps()
	h.fake.Mangas = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavBrowse())
	h.until("图源和扩展", func() bool {
		b := h.a.browse
		return b != nil && b.srcState.loaded && b.extState.loaded
	})
	h.until("快照存好", func() bool { return browseSnapsSaved(h) })
	return h
}

// 重新连上后浏览页先按上次的列出图源和扩展；扩展列表是快照时装、卸、更新都点不了，最新的到了才放开。
func TestBrowseSnapShownUntilFreshArrives(t *testing.T) {
	h := browseSnapHarness(t)
	sources, exts := len(h.a.browse.sources), len(h.a.browse.exts)
	releaseSources := h.fake.Hold("Sources")
	defer releaseSources()
	releaseExts := h.fake.Hold("Extensions")
	defer releaseExts()
	h.a.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavBrowse())
	h.until("先按快照", func() bool {
		b := h.a.browse
		return b != nil && len(b.sources) == sources && len(b.exts) == exts
	})
	b := h.a.browse
	if b.srcState.loaded || b.extState.loaded || !b.extCached || !h.a.extensionLocked() {
		t.Fatalf("快照不该算取到了最新的：src=%t ext=%t cached=%t", b.srcState.loaded, b.extState.loaded, b.extCached)
	}
	before := h.fake.Requests("ChangeExtension") + h.fake.Requests("UpgradeExtensions")
	for _, e := range b.exts {
		if e.installed {
			h.a.changeExtension(e.pkg, extensionUninstall)
		}
	}
	h.a.upgradeExtensions()
	if got := h.fake.Requests("ChangeExtension") + h.fake.Requests("UpgradeExtensions"); got != before {
		t.Fatal("按快照里的扩展列表改了扩展")
	}
	releaseSources()
	releaseExts()
	h.until("换成最新的", func() bool { return b.srcState.loaded && b.extState.loaded && !b.extCached && !h.a.extensionLocked() })
}

// 最新的扩展列表取失败：留着快照里的列表和出错提示，装、卸、更新仍点不了，重试取到了才放开。
func TestBrowseSnapLockedWhenRefreshFails(t *testing.T) {
	h := browseSnapHarness(t)
	h.fake.SetFailOperation("Extensions", true)
	h.a.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavBrowse())
	h.until("取失败且列着快照", func() bool {
		b := h.a.browse
		return b != nil && b.extState.err != "" && !b.extState.loading && len(b.exts) > 0 && b.srcState.loaded
	})
	b := h.a.browse
	if !h.a.extensionLocked() {
		t.Fatal("扩展列表还是快照里的，却能装、卸、更新")
	}
	before := h.fake.Requests("ChangeExtension")
	for _, e := range b.exts {
		if e.installed {
			h.a.changeExtension(e.pkg, extensionUninstall)
			break
		}
	}
	if h.fake.Requests("ChangeExtension") != before {
		t.Fatal("按快照里的扩展列表改了扩展")
	}
	h.fake.SetFailOperation("Extensions", false)
	h.a.loadExtensions()
	h.until("重试取到", func() bool { return b.extState.loaded && !h.a.extensionLocked() })
}

func TestBrowseSnapsDroppedOnSignOut(t *testing.T) {
	h := browseSnapHarness(t)
	h.a.signOut()
	if browseSnapsSaved(h) {
		t.Fatal("退出登录后图源、扩展快照还在")
	}
}

// 最新的先到了，晚到的快照不盖它。
func TestBrowseSnapNeverReplacesFresh(t *testing.T) {
	b := &browse{sources: []source{{id: "1"}}, srcState: loadState{loaded: true}, exts: []extension{{pkg: "a"}}, extState: loadState{loaded: true}}
	b.applySourcesSnap(&api.SourcesResponse{})
	b.applyExtensionsSnap(&api.ExtensionsResponse{})
	if len(b.sources) != 1 || len(b.exts) != 1 || b.extCached {
		t.Fatal("快照盖了最新的图源或扩展列表")
	}
}

// 图源、扩展图标存到本机：地址里带着 apk 文件名，换版本地址就变，地址本身当版本号。
func TestIconsCachedOnDisk(t *testing.T) {
	a := &app{}
	m := a.iconRef("/api/v1/extension/icon/tachiyomi-zh.example-v1.4.2.apk")
	if src := m.coverSrc(); !src.disk || src.stamp != src.path {
		t.Fatalf("图标不落盘：%+v", src)
	}
}
