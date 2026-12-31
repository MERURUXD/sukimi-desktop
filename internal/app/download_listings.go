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
// the rest of a series. Snapshot membership and saved IDs for a batched read.
type downloadGroups map[int][]int

func (a *app) downloadGroups() (downloadGroups, map[int]int) {
	if _, ok := a.conn.(backend.DownloadListings); !ok {
		return nil, nil
	}
	groups := downloadGroups{}
	add := func(id int, w *backend.Work) {
		if w == nil || len(w.MangaIDs) < 2 {
			return
		}
		groups[id] = w.MangaIDs
	}
	for id, g := range a.marks.personal.groups {
		add(id, &g.Work)
	}
	for id, card := range a.shelfWorks {
		if card.work != nil {
			add(id, &card.work.Work)
		}
	}
	if st := a.offStore(); st != nil && len(groups) != 0 {
		owners := st.SavedChapterOwners()
		moved, _ := a.deviceDownloadOwners(a.downloads)
		for chapter, book := range moved {
			if owners[chapter] != 0 {
				owners[chapter] = book.id
			}
		}
		return groups, owners
	}
	return groups, nil
}

// Count distinct chapter IDs across both locations. Two translations can
// belong to the same member, and an unsaved member can dispute the match.
func (g downloadGroups) needed(serverCounts, deviceOnly map[int]int) map[int]bool {
	localCounts := map[int]int{}
	for _, id := range deviceOnly {
		if g[id] != nil {
			localCounts[id]++
		}
	}
	copies := func(id int) int { return serverCounts[id] + localCounts[id] }
	needed := map[int]bool{}
	for id, members := range g {
		if needed[id] || copies(id) == 0 {
			continue
		}
		if copies(id) < 2 && !slices.ContainsFunc(members, func(other int) bool { return other != id && copies(other) > 0 }) {
			continue
		}
		for _, member := range members {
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
	groups, device := a.downloadGroups()
	for chapter := range device {
		if _, ok := c.byChapter[chapter]; ok {
			delete(device, chapter)
		}
	}
	needed := groups.needed(c.counts, device)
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
