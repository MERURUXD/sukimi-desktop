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

// browseSnapHarness connects, opens Browse, and waits for both source and extension snapshots to be saved.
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

// On reconnect, Browse lists cached sources and extensions first. Install, uninstall, and update are disabled until the live extension list arrives.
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

// If fetching extensions fails, keep the snapshot and show the error. Install, uninstall, and update stay disabled until a retry succeeds.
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

// A late snapshot cannot overwrite live data that arrived first.
func TestBrowseSnapNeverReplacesFresh(t *testing.T) {
	b := &browse{sources: []source{{id: "1"}}, srcState: loadState{loaded: true}, exts: []extension{{pkg: "a"}}, extState: loadState{loaded: true}}
	b.applySourcesSnap([]backend.Source{})
	b.applyExtensionsSnap([]backend.Extension{})
	if len(b.sources) != 1 || len(b.exts) != 1 || b.extCached {
		t.Fatal("A snapshot replaced the freshly loaded source or extension list")
	}
}

// Source and extension icons are cached locally. The URL includes the APK filename and changes with the version, so use the URL as the version key.
func TestIconsCachedOnDisk(t *testing.T) {
	a := &app{}
	m := a.iconRef("/api/v1/extension/icon/tachiyomi-zh.example-v1.4.2.apk")
	if src := m.coverSrc(); !src.disk || src.stamp != src.path {
		t.Fatalf("The icon was not cached on disk: %+v", src)
	}
}
