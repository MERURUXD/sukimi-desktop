package app

import (
	"maps"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Browse snapshots cache the most recent source and extension lists and populate the initial view.
// The concurrent fetch replaces each snapshot. They are for display only: global search waits for srcState.loaded,
// and extension changes remain locked until the extension list is current (extensionLocked).
const (
	sourcesSnapName    = "browse/sources"
	extensionsSnapName = "browse/extensions"
	browseSnapFormat   = "3"
)

func browseSnapVersion(kind backend.Kind) string { return snapVersion(kind, browseSnapFormat) }

// takeSources and takeExtensions accept lists and save successful results. Treat returned lists as immutable; set* only reads them.
func (a *app) takeSources(b *browse, r []backend.Source, err error) {
	b.setSources(r, err)
	if err == nil {
		a.syncLocalSource(b)
		if a.browse == b {
			a.pruneBrowsePins(b)
		}
	}
	if b.pendingLocalSource && a.browse == b {
		a.loadSources()
	}
	if a.search != nil {
		a.searchSources(a.search) // Global search may be waiting for the source list.
	}
	if err == nil {
		// Library and unavailable-source snapshots can still be stale after installing or updating an extension.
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

// showBrowseSnap runs after the initial requests have started. Skip each snapshot if the fresh list has already arrived.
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
				a.syncLocalSource(b)
			}
			if hasExt {
				b.applyExtensionsSnap(ext)
			}
		}
	})
}

// Replace only the list. Preserve the fresh request's loading or error state in srcState.
func (b *browse) applySourcesSnap(r []backend.Source) {
	if b.srcState.loaded || b.sources != nil {
		return
	}
	b.splitSources(r)
}

func (b *browse) applyExtensionsSnap(r []backend.Extension) {
	if b.extState.loaded || b.exts != nil {
		return
	}
	b.exts, b.extCached = extensionsOf(r), true
}
