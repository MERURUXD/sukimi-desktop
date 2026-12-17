package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func browseSnapsSaved(h *harness) bool {
	var src []backend.Source
	var ext []backend.Extension
	v := browseSnapVersion(backend.Suwayomi)
	return h.a.snaps.Load(sourcesSnapName, h.owner(), v, &src) && len(src) > 0 &&
		h.a.snaps.Load(extensionsSnapName, h.owner(), v, &ext) && len(ext) > 0
}

// browseSnapHarness 连上一次、看过浏览页，等图源和扩展两份快照存好。
func browseSnapHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.useSnaps()
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavBrowse())
	h.until("sources and extensions", func() bool {
		b := h.a.browse
		return b != nil && b.srcState.loaded && b.extState.loaded
	})
	h.until("snapshot saved", func() bool { return browseSnapsSaved(h) })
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
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavBrowse())
	h.until("initial snapshot shown", func() bool {
		b := h.a.browse
		return b != nil && len(b.sources) == sources && len(b.exts) == exts
	})
	b := h.a.browse
	if b.srcState.loaded || b.extState.loaded || !b.extCached || !h.a.extensionLocked() {
		t.Fatalf("Snapshot data should not count as freshly fetched: src=%t ext=%t cached=%t", b.srcState.loaded, b.extState.loaded, b.extCached)
	}
	before := h.fake.Requests("ChangeExtension") + h.fake.Requests("UpgradeExtensions")
	for _, e := range b.exts {
		if e.installed {
			h.a.changeExtension(e.pkg, extensionUninstall)
		}
	}
	h.a.upgradeExtensions()
	if got := h.fake.Requests("ChangeExtension") + h.fake.Requests("UpgradeExtensions"); got != before {
		t.Fatal("An extension was modified using the snapshot list")
	}
	releaseSources()
	releaseExts()
	h.until("latest version shown", func() bool { return b.srcState.loaded && b.extState.loaded && !b.extCached && !h.a.extensionLocked() })
}

// 最新的扩展列表取失败：留着快照里的列表和出错提示，装、卸、更新仍点不了，重试取到了才放开。
func TestBrowseSnapLockedWhenRefreshFails(t *testing.T) {
	h := browseSnapHarness(t)
	h.fake.SetFailOperation("Extensions", true)
	h.a.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavBrowse())
	h.until("refresh failure with the snapshot still visible", func() bool {
		b := h.a.browse
		return b != nil && b.extState.err != nil && !b.extState.loading && len(b.exts) > 0 && b.srcState.loaded
	})
	b := h.a.browse
	if !h.a.extensionLocked() {
		t.Fatal("Install, uninstall, and update were available while showing a snapshot of the extension list")
	}
	before := h.fake.Requests("ChangeExtension")
	for _, e := range b.exts {
		if e.installed {
			h.a.changeExtension(e.pkg, extensionUninstall)
			break
		}
	}
	if h.fake.Requests("ChangeExtension") != before {
		t.Fatal("An extension was modified using the snapshot list")
	}
	h.fake.SetFailOperation("Extensions", false)
	h.a.loadExtensions()
	h.until("result after retry", func() bool { return b.extState.loaded && !h.a.extensionLocked() })
}

func TestBrowseSnapsDroppedOnSignOut(t *testing.T) {
	h := browseSnapHarness(t)
	h.a.signOut()
	if browseSnapsSaved(h) {
		t.Fatal("Source and extension snapshots remained after sign-out")
	}
}

// 最新的先到了，晚到的快照不盖它。
func TestBrowseSnapNeverReplacesFresh(t *testing.T) {
	b := &browse{sources: []source{{id: "1"}}, srcState: loadState{loaded: true}, exts: []extension{{pkg: "a"}}, extState: loadState{loaded: true}}
	b.applySourcesSnap([]backend.Source{})
	b.applyExtensionsSnap([]backend.Extension{})
	if len(b.sources) != 1 || len(b.exts) != 1 || b.extCached {
		t.Fatal("A snapshot replaced the freshly loaded source or extension list")
	}
}

// 图源、扩展图标存到本机：地址里带着 apk 文件名，换版本地址就变，地址本身当版本号。
func TestIconsCachedOnDisk(t *testing.T) {
	a := &app{}
	m := a.iconRef("/api/v1/extension/icon/tachiyomi-zh.example-v1.4.2.apk")
	if src := m.coverSrc(); !src.disk || src.stamp != src.path {
		t.Fatalf("The icon was not cached on disk: %+v", src)
	}
}
