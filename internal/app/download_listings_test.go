package app

import (
	"context"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

type alignmentConn struct {
	inventoryConn
	calls [][]int
	fail  bool
	hold  <-chan struct{}
}

func (c *alignmentConn) DownloadListings(ctx context.Context, ids []int) (map[int][]backend.Chapter, error) {
	c.calls = append(c.calls, slices.Clone(ids))
	if c.hold != nil {
		select {
		case <-c.hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if c.fail {
		return nil, backend.ErrIncomplete
	}
	out := make(map[int][]backend.Chapter)
	for _, id := range ids {
		out[id] = []backend.Chapter{{ID: id*10 + 1, Name: "第 1 话"}}
	}
	return out, nil
}

func alignmentLibrary(ids ...int) backend.WorkLibrary {
	return backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{
		Work:  backend.Work{ID: 42, PrimaryMangaID: 1, MangaIDs: ids},
		Manga: backend.Manga{ID: 1, Title: "Fiction"},
	}}}
}

func TestDownloadAlignmentListingFailureWaitsForNextInventory(t *testing.T) {
	c := &alignmentConn{fail: true}
	c.pages = make(chan []backend.CompletedDownload, 1)
	e := newPolicyTestEnv(t, c)
	a := e.a
	rows := []backend.CompletedDownload{
		{Manga: 1, Chapter: 11, Name: "第 1 话", Title: "Fiction"},
		{Manga: 2, Chapter: 21, Name: "第 1 话", Title: "Fiction"},
	}
	idle := func() bool { return a.inflight.Load() == 0 }
	c.pages <- rows
	a.loadLibraryDownloads()
	e.waitUntil("first inventory", idle)
	q := a.downloads
	a.acceptShelfWorks(alignmentLibrary(1, 2))
	e.waitUntil("failed listing", idle)
	a.acceptShelfWorks(alignmentLibrary(1, 2))
	a.loadLibraryDownloads()
	e.waitUntil("no automatic retry", idle)
	a.rebuildDownloadBooks(q)
	if len(c.calls) != 1 || len(q.books.byID[1].chapters) != 2 {
		t.Fatalf("expected one attempt and separate editions, got %v and %+v", c.calls, q.books.rows)
	}
	c.fail = false
	c.pages <- rows
	a.refreshDownloadCollection(q)
	e.waitUntil("normal refresh", idle)
	a.rebuildDownloadBooks(q)
	if len(c.calls) != 2 || len(q.books.byID[1].chapters) != 1 {
		t.Fatalf("next inventory did not recover alignment: %v, %+v", c.calls, q.books.rows)
	}
}

func TestDownloadAlignmentDeletionSupersedesLateListing(t *testing.T) {
	hold := make(chan struct{})
	c := &alignmentConn{hold: hold}
	c.pages = make(chan []backend.CompletedDownload, 1)
	e := newPolicyTestEnv(t, c)
	a := e.a
	first := backend.CompletedDownload{Manga: 1, Chapter: 11, Name: "第 1 话", Title: "Fiction"}
	c.pages <- []backend.CompletedDownload{first, {Manga: 2, Chapter: 21, Name: "第 1 话", Title: "Fiction"}}
	a.loadLibraryDownloads()
	e.waitUntil("first inventory", func() bool { return a.inflight.Load() == 0 })
	q := a.downloads
	a.acceptShelfWorks(alignmentLibrary(1, 2))
	c.pages <- []backend.CompletedDownload{first}
	a.refreshDownloadCollection(q)
	e.waitUntil("deletion visible before listing returns", func() bool { return len(q.collection.byChapter) == 1 })
	close(hold)
	e.waitUntil("stale listing returned", func() bool { return a.inflight.Load() == 0 })
	a.rebuildDownloadBooks(q)
	if len(c.calls) != 1 || len(q.collection.listings) != 0 || len(q.books.byID[1].chapters[0].versions) != 1 {
		t.Fatalf("stale listing survived deletion: %v, %+v", c.calls, q.collection.listings)
	}
}

func TestDownloadAlignmentAfterDeviceChange(t *testing.T) {
	c := &alignmentConn{}
	c.pages = make(chan []backend.CompletedDownload, 1)
	e := newPolicyTestEnv(t, c)
	a := e.a
	const addr = "https://alignment.invalid"
	st, err := offline.Open(t.TempDir(), suwayomiAccount(addr), addr)
	if err != nil {
		t.Fatal(err)
	}
	a.setOfflineState(&offlineState{store: st})
	a.acceptShelfWorks(alignmentLibrary(1, 2))
	c.pages <- []backend.CompletedDownload{{Manga: 1, Chapter: 11, Name: "第 1 话", Title: "Fiction"}}
	a.loadLibraryDownloads()
	q := a.downloads
	check := func(calls, versions int) {
		t.Helper()
		e.waitUntil("alignment settled without another inventory", func() bool { return a.inflight.Load() == 0 })
		a.rebuildDownloadBooks(q)
		b := q.books.byID[1]
		if b == nil || len(b.chapters) != 1 || len(b.chapters[0].versions) != versions || len(c.calls) != calls {
			t.Fatalf("want %d listing requests and one chapter with %d versions, got %v and %+v", calls, versions, c.calls, b)
		}
	}
	check(0, 1)
	saveOfflineChapter(t, st, 2, "Fiction", 21)
	a.deviceDownloadsChanged(st)
	a.deviceDownloadsChanged(st)
	check(1, 2)
	a.deviceDownloadsChanged(st)
	a.acceptShelfWorks(alignmentLibrary(1, 2))
	check(1, 2)
	a.deleteOffline([]int{21})
	check(1, 1)
	saveOfflineChapter(t, st, 2, "Fiction", 21)
	a.deviceDownloadsChanged(st)
	check(2, 2)
}

func TestDownloadAlignmentAfterGroupLoad(t *testing.T) {
	for _, when := range []string{"library", "personal", "during inventory"} {
		t.Run(when, func(t *testing.T) {
			c := &alignmentConn{}
			c.pages = make(chan []backend.CompletedDownload, 1)
			e := newPolicyTestEnv(t, c)
			a := e.a
			a.loadLibraryDownloads()
			group := alignmentLibrary(1, 2)
			if when == "during inventory" {
				a.acceptShelfWorks(group)
			}
			c.pages <- []backend.CompletedDownload{
				{Manga: 1, Chapter: 11, Name: "第 1 话", Title: "Fiction"},
				{Manga: 2, Chapter: 21, Name: "第 1 话", Title: "Fiction"},
			}
			idle := func() bool { return a.inflight.Load() == 0 }
			e.waitUntil("first inventory", idle)
			switch when {
			case "personal":
				a.marks.loads = map[string]*markLoad{}
				for _, f := range personalFeatures {
					a.marks.loads[f] = &markLoad{}
				}
				a.acceptPersonalMarks(backend.WorkMarkSnapshot{Groups: []backend.WorkMarkGroup{{Work: group.Entries[0].Work}}})
			case "library":
				a.acceptShelfWorks(group)
			}
			e.waitUntil("late work membership", idle)
			a.rebuildDownloadBooks(a.downloads)
			b := a.downloads.books.byID[1]
			if len(c.calls) != 1 || !slices.Equal(c.calls[0], []int{1, 2}) || b == nil || len(b.chapters) != 1 || len(b.chapters[0].versions) != 2 {
				t.Fatalf("missing alignment after %s: calls %v, book %+v", when, c.calls, b)
			}
			a.acceptShelfWorks(alignmentLibrary(1, 2, 3))
			e.waitUntil("additional member", idle)
			if len(c.calls) != 2 || !slices.Equal(c.calls[1], []int{3}) {
				t.Fatalf("wanted only the new member, got %v", c.calls)
			}
		})
	}
}
