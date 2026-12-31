package app

import (
	"cmp"
	"context"
	"iter"
	"maps"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// A saved subset cannot reveal duplicate numbers, volumes or conflicts in
// the rest of a series. Snapshot just the groups for a batched listing.
type downloadGroup struct {
	members  []int
	onDevice bool
}

type downloadGroups map[int]downloadGroup

func (a *app) downloadGroups() downloadGroups {
	if _, ok := a.conn.(backend.DownloadListings); !ok {
		return nil
	}
	groups := downloadGroups{}
	add := func(id int, w *backend.Work) {
		if w == nil || len(w.MangaIDs) < 2 {
			return
		}
		groups[id] = downloadGroup{members: w.MangaIDs, onDevice: a.off != nil && a.off.savedManga[id]}
	}
	for id, g := range a.marks.personal.groups {
		add(id, &g.Work)
	}
	for id, card := range a.shelfWorks {
		if card.work != nil {
			add(id, &card.work.Work)
		}
	}
	return groups
}

func (g downloadGroups) needed(counts map[int]int) map[int]bool {
	present := func(id int) bool { return g[id].onDevice || counts[id] > 0 }
	needed := map[int]bool{}
	for id, group := range g {
		if needed[id] || !present(id) {
			continue
		}
		// A single source of saved files cannot match another source.
		if !slices.ContainsFunc(group.members, func(other int) bool { return other != id && present(other) }) {
			continue
		}
		for _, member := range group.members {
			needed[member] = true
		}
	}
	return needed
}

// Requests belong to a single inventory. Failed or empty reads do not
// immediately retry, and a newer inventory supersedes any outstanding fill.
type downloadListingRead struct {
	requested map[int]bool
	loading   bool
}

// Device saves and work membership may arrive after the inventory snapshot.
// Fetch only newly needed members, without rescanning completed downloads.
func (a *app) ensureDownloadListings() {
	q := a.downloads
	server, ok := a.conn.(backend.DownloadListings)
	if !ok || q == nil || q.serverFilesBlocked() {
		return
	}
	c := &q.collection
	read := c.listingRead
	if c.loading || c.again || read == nil || read.loading {
		return
	}
	needed := a.downloadGroups().needed(c.counts)
	if maps.Equal(needed, read.requested) {
		return
	}
	for id := range c.listings {
		if !needed[id] {
			delete(c.listings, id)
			c.version++
		}
	}
	missing := map[int]bool{}
	for id := range needed {
		if !read.requested[id] {
			missing[id] = true
		}
	}
	read.requested = needed
	if len(missing) == 0 {
		return
	}
	read.loading = true
	ctx, files := a.sessionCtx, c.byChapter
	a.later(func() func() {
		list := fetchDownloadListings(ctx, server, missing, maps.Values(files))
		return func() {
			if a.downloads != q || c.listingRead != read {
				return
			}
			read.loading = false
			if len(list) > 0 {
				if c.listings == nil {
					c.listings = make(map[int][]backend.Chapter)
				}
				maps.Copy(c.listings, list)
				c.version++
			}
			a.ensureDownloadListings()
		}
	})
}

func fetchDownloadListings(ctx context.Context, server backend.DownloadListings, needed map[int]bool, rows iter.Seq[backend.CompletedDownload]) map[int][]backend.Chapter {
	if len(needed) == 0 {
		return nil
	}
	list, err := server.DownloadListings(ctx, slices.Sorted(maps.Keys(needed)))
	if err != nil || list == nil {
		return nil
	} // Keep individual editions readable.
	withWithdrawn := map[int]bool{}
	for row := range rows {
		if row.Missing && needed[row.Manga] {
			list[row.Manga] = append(list[row.Manga], backend.Chapter{ID: row.Chapter, Name: row.Name, Scanlator: row.Scanlator, Order: row.Order, Missing: true})
			withWithdrawn[row.Manga] = true
		}
	}
	for mid := range withWithdrawn {
		slices.SortFunc(list[mid], func(x, y backend.Chapter) int {
			return cmp.Or(cmp.Compare(x.Order, y.Order), cmp.Compare(y.ID, x.ID))
		})
	}
	return list
}

func sameDownloadListing(x, y []backend.Chapter) bool {
	return slices.EqualFunc(x, y, func(a, b backend.Chapter) bool {
		return a.ID == b.ID && a.Name == b.Name && a.Scanlator == b.Scanlator && a.Missing == b.Missing && a.Order == b.Order &&
			a.Read == b.Read && a.LastPage == b.LastPage && a.LastReadAt == b.LastReadAt
	})
}
