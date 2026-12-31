package app

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

type legacyBooksConn struct {
	fakeDownloadPolicyConn
	full    bool
	book    []backend.Chapter
	details []int
	batches [][]int
}

func (c *legacyBooksConn) CompletedDownloads(context.Context) ([]backend.CompletedDownload, error) {
	if c.full {
		return nil, nil
	}
	return nil, backend.ErrNotSupported
}

func (c *legacyBooksConn) chapters(id int) []backend.Chapter {
	if id == 1 && c.book != nil {
		return c.book
	}
	return []backend.Chapter{{ID: id*10 + 1, Name: "One", ChapterState: backend.ChapterState{Downloaded: true}}}
}

func (c *legacyBooksConn) StoredMangaDetail(_ context.Context, id int) (backend.MangaDetail, error) {
	c.details = append(c.details, id)
	switch id {
	case 2:
		return backend.MangaDetail{}, fmt.Errorf("restricted: %w", backend.ErrForbidden)
	case 3:
		return backend.MangaDetail{}, backend.ErrNotFound
	}
	return backend.MangaDetail{ID: id, Title: "Current title", SourceID: "7", Chapters: c.chapters(id)}, nil
}

func (c *legacyBooksConn) DownloadListings(_ context.Context, ids []int) (map[int][]backend.Chapter, error) {
	c.batches = append(c.batches, slices.Clone(ids))
	out := make(map[int][]backend.Chapter)
	for _, id := range ids {
		if id == 2 || id == 3 {
			return nil, backend.ErrForbidden
		}
		out[id] = slices.DeleteFunc(slices.Clone(c.chapters(id)), func(ch backend.Chapter) bool { return ch.Missing })
	}
	return out, nil
}

func TestDownloadLegacyInventoryAfterRestart(t *testing.T) {
	root := t.TempDir()
	owner := backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "legacy"}, 1)
	reopen := func() *offline.Store {
		st, err := offline.Open(root, owner, "https://legacy.invalid")
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := reopen()
	batch := time.Now().UnixNano()
	if err := st.StartDownloads(batch, []backend.DownloadTask{
		{Chapter: 11, Manga: 1}, {Chapter: 21, Manga: 2}, {Chapter: 31, Manga: 3}, {Chapter: 41, Manga: 4},
	}); err != nil {
		t.Fatal(err)
	}
	// Book 2 used to be accessible. Its old title must not enter the inventory.
	if _, err := st.SettleDownloads(batch, map[int]backend.CompletedDownload{
		21: {Chapter: 21, Manga: 2, Title: "Private"},
	}, nil, false); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"pending", "confirmed", "full inventory"} {
		c := &legacyBooksConn{full: phase == "full inventory"}
		e := newPolicyTestEnv(t, c)
		a := e.a
		st = reopen()
		a.setOfflineState(&offlineState{store: st})
		a.mangas = []*manga{{id: 4, title: "Library", downloaded: 1}}
		a.loadLibraryDownloads()
		e.waitUntil(phase, func() bool { return a.inflight.Load() == 0 })
		inv := &a.downloads.collection
		if c.full {
			if inv.err != nil || inv.partial || len(inv.byChapter)+len(c.details)+len(c.batches) != 0 {
				t.Fatal("complete inventory consulted legacy history")
			}
			continue
		}
		file := inv.byChapter[11]
		if inv.err != nil || !inv.partial || len(inv.byChapter) != 2 || file.Manga != 1 || file.Title != "Current title" || file.SourceID != "7" || inv.byChapter[41].Title != "Library" {
			t.Fatalf("%s: files %+v, failed %t", phase, inv.byChapter, inv.err != nil)
		}
		if !slices.Equal(c.details, []int{1, 2, 3}) || len(c.batches) != 1 || !slices.Equal(c.batches[0], []int{4}) {
			t.Fatalf("%s: details %v, batches %v", phase, c.details, c.batches)
		}
		if !slices.ContainsFunc(st.DownloadHistory(time.Now()), func(d offline.DownloadActivity) bool {
			return d.Chapter == 11 && d.Manga == 1 && d.Title == file.Title
		}) {
			t.Fatalf("%s: restored request was not confirmed", phase)
		}
	}
}

func TestDownloadLegacyInventoryRechecksWithdrawnFiles(t *testing.T) {
	c := &legacyBooksConn{book: []backend.Chapter{{ID: 11, Missing: true, ChapterState: backend.ChapterState{Downloaded: true}}}}
	e := newPolicyTestEnv(t, c)
	a := e.a
	a.mangas = []*manga{{id: 1, title: "Withdrawn"}, {id: 4, title: "Live", downloaded: 1}, {id: 5, title: "Other", downloaded: 1}}
	a.detail = &detail{m: a.mangas[0], chapters: []chapter{{id: 11, missing: true, downloaded: true}}}
	idle := func() bool { return a.inflight.Load() == 0 }
	a.loadLibraryDownloads()
	e.waitUntil("withdrawn file in open detail", idle)
	q := a.downloads
	if !a.detail.chapters[0].downloaded || !q.collection.byChapter[11].Missing || q.collection.counts[1] != 1 {
		t.Fatal("live-only listing cleared a downloaded withdrawn chapter")
	}
	a.detail = nil
	a.refreshDownloadCollection(q)
	e.waitUntil("withdrawn file after closing detail", idle)
	if !q.collection.byChapter[11].Missing || len(q.collection.byChapter) != 3 {
		t.Fatalf("lost withdrawn file after closing detail: %+v", q.collection.byChapter)
	}
	c.book[0].Downloaded = false
	a.refreshDownloadCollection(q)
	e.waitUntil("confirmed deletion", idle)
	if _, found := q.collection.byChapter[11]; found || a.mangas[0].downloaded != 0 {
		t.Fatal("kept a withdrawn file after the server reported its deletion")
	}
	if !slices.Equal(c.details, []int{1, 1, 1}) || len(c.batches) != 3 {
		t.Fatalf("unexpected lookups: %v, %v", c.details, c.batches)
	}
	for _, ids := range c.batches {
		if !slices.Equal(ids, []int{4, 5}) {
			t.Fatalf("expected one batch of ordinary books, got %v", ids)
		}
	}
}

func TestDownloadLegacyInventoryWhenConfirmedChaptersDisappear(t *testing.T) {
	for _, scenario := range []string{"withdrawn", "removed", "listed but deleted", "unchanged"} {
		t.Run(scenario, func(t *testing.T) {
			saved := backend.ChapterState{Downloaded: true}
			c := &legacyBooksConn{book: []backend.Chapter{{ID: 11, ChapterState: saved}, {ID: 12, ChapterState: saved}}}
			e := newPolicyTestEnv(t, c)
			a := e.a
			a.mangas = []*manga{{id: 4, title: "Other", downloaded: 1}}
			a.detail = &detail{m: &manga{id: 1, title: "Outside"}, chapters: []chapter{{id: 11, downloaded: true}, {id: 12, downloaded: true}}}
			idle := func() bool { return a.inflight.Load() == 0 }
			a.loadLibraryDownloads()
			e.waitUntil("two live files", idle)
			q := a.downloads
			if q.collection.counts[1] != 2 || len(c.details) != 0 {
				t.Fatalf("initial files %+v, detail calls %v", q.collection.byChapter, c.details)
			}
			a.detail = nil
			var wantDetails []int
			wantCount := 2
			switch scenario {
			case "withdrawn", "removed":
				// Two new chapters keep the live listing the same length.
				c.book[0].Missing, c.book[1].Missing = true, true
				c.book = append(c.book, backend.Chapter{ID: 13}, backend.Chapter{ID: 14})
				wantDetails = []int{1}
				if scenario == "removed" {
					c.book = c.book[2:]
					wantCount = 0
				}
			case "listed but deleted":
				c.book[0].Downloaded = false
				wantCount = 1
			}
			a.refreshDownloadCollection(q)
			e.waitUntil("closed detail refresh", idle)
			inv := &q.collection
			if inv.err != nil || inv.counts[1] != wantCount || inv.counts[4] != 1 || inv.byChapter[11].Missing != (scenario == "withdrawn") {
				t.Fatalf("wrong files after refresh: %+v", inv.byChapter)
			}
			if !slices.Equal(c.details, wantDetails) || len(c.batches) != 2 || !slices.Equal(c.batches[1], []int{1, 4}) {
				t.Fatalf("details %v, batches %v", c.details, c.batches)
			}
		})
	}
}

func TestDownloadInventoryDowngradeRecoversKnownBooks(t *testing.T) {
	c := &legacyBooksConn{full: true}
	e := newPolicyTestEnv(t, c)
	a := e.a
	a.mangas = []*manga{{id: 4, title: "Book", downloaded: 1}}
	idle := func() bool { return a.inflight.Load() == 0 }
	a.loadLibraryDownloads()
	e.waitUntil("complete inventory", idle)
	q := a.downloads
	a.acceptDownloadCollection(q, []backend.CompletedDownload{{Chapter: 41, Manga: 4, Title: "Book"}}, false, nil)
	c.full = false
	a.refreshDownloadCollection(q)
	e.waitUntil("legacy refresh", idle)
	if !q.collection.partial || len(q.collection.byChapter) != 1 || q.collection.byChapter[41].Manga != 4 || len(c.batches) != 1 {
		t.Fatalf("lost known download after downgrade: %+v, queries %v", q.collection.byChapter, c.batches)
	}
}
