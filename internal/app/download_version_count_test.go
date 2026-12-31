package app

import (
	"context"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

type versionCountConn struct {
	inventoryConn
	lists map[int][]backend.Chapter
	calls [][]int
}

func (c *versionCountConn) DownloadListings(_ context.Context, ids []int) (map[int][]backend.Chapter, error) {
	c.calls = append(c.calls, slices.Clone(ids))
	out := map[int][]backend.Chapter{}
	for _, id := range ids {
		out[id] = slices.Clone(c.lists[id])
	}
	return out, nil
}

func TestDownloadVersionCountAfterServerDelete(t *testing.T) {
	c := &versionCountConn{lists: map[int][]backend.Chapter{
		1: {{ID: 11, Name: "第1话", Scanlator: "甲组"}, {ID: 12, Name: "第1话", Scanlator: "乙组"}},
		2: {{ID: 21, Name: "第1话"}},
	}}
	c.pages = make(chan []backend.CompletedDownload, 1)
	e := newPolicyTestEnv(t, c)
	a := e.a
	idle := func() bool { return a.inflight.Load() == 0 }
	group := alignmentLibrary(1, 2)
	a.acceptShelfWorks(group)
	d := &detail{m: &manga{id: 1, title: "Fiction"}}
	d.fill(backend.MangaDetail{Chapters: c.lists[1]})
	b := &detail{m: &manga{id: 2, title: "Fiction"}}
	b.fill(backend.MangaDetail{Chapters: c.lists[2]})
	d.work = &workDetail{work: group.Entries[0].Work, others: map[int]*detail{2: b}}
	a.detail = d
	st := receiptStore(t, t.TempDir())
	saveOfflineChapter(t, st, 1, "Fiction", 11)
	saveOfflineChapter(t, st, 1, "Fiction", 12)
	if err := st.PutManga(offlineManga(d), 1); err != nil {
		t.Fatal(err)
	}
	a.setOfflineState(&offlineState{store: st})
	c.pages <- []backend.CompletedDownload{{Manga: 2, Chapter: 21, Title: "Fiction", Name: "第1话"}}
	a.loadLibraryDownloads()
	e.waitUntil("initial inventory", idle)
	q := a.downloads
	check := func(stage string, all, local []int) {
		t.Helper()
		count := a.buildChapterView(d).counts[2]
		for _, tab := range []downloadTab{downloadAll, downloadOffline} {
			want := all
			if tab == downloadOffline {
				want = local
			}
			q.tab = tab
			a.rebuildDownloadBooks(q)
			book := q.books.byID[1]
			if count != 1 || q.books.chapters != count || book == nil || len(book.chapters) != 1 || book.device != 1 {
				t.Fatalf("%s, tab %d: detail %d, collection %d, book %+v", stage, tab, count, q.books.chapters, book)
			}
			var got []int
			for _, v := range book.chapters[0].versions {
				got = append(got, v.Chapter)
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatalf("%s, tab %d: got versions %v, want %v", stage, tab, got, want)
			}
		}
	}
	both := []int{11, 12}
	check("before deletion", []int{11, 12, 21}, both)

	// Hold the replacement inventory until the immediate deletion is visible.
	deleted := []backend.Downloaded{{Manga: 2, Chapter: 21}}
	q.collection.removeDeleted(deleted)
	a.savedDownloads(deleted)
	a.refreshDownloadCollection(q)
	check("deletion confirmed", both, both)
	c.pages <- nil
	e.waitUntil("inventory without B", idle)
	check("after refresh", both, both)
	if len(c.calls) != 2 || !slices.Equal(c.calls[1], []int{1, 2}) {
		t.Fatalf("expected both listings even after deleting B, got %v", c.calls)
	}

	a.deleteOffline([]int{12})
	e.waitUntil("one device copy", idle)
	one := []int{11}
	check("one copy", one, one)
	c.pages <- []backend.CompletedDownload{{Manga: 1, Chapter: 11}, {Manga: 2, Chapter: 21, Unavailable: true}}
	a.refreshDownloadCollection(q)
	e.waitUntil("one ID in both locations", idle)
	check("one ID in both locations", one, one)
	if len(c.calls) != 2 {
		t.Fatalf("one available ID triggered extra requests: %v", c.calls)
	}

	c.pages <- []backend.CompletedDownload{{Manga: 1, Chapter: 12, Title: "Fiction", Name: "第1话", Scanlator: "乙组"}}
	a.refreshDownloadCollection(q)
	e.waitUntil("different IDs on the same member", idle)
	check("one version per location", both, one)
	if len(c.calls) != 3 || !slices.Equal(c.calls[2], []int{1, 2}) {
		t.Fatalf("distinct IDs on the same member need both listings: %v", c.calls)
	}
}

func TestDownloadVersionCountUnsavedMemberDisputesMatch(t *testing.T) {
	// A alone treats both labels as versions. B lists the same two names
	// without labels, making the match ambiguous in the unified detail.
	c := &versionCountConn{lists: map[int][]backend.Chapter{
		1: {{ID: 10, Name: "第1话", Scanlator: "连载"}, {ID: 11, Name: "第2话", Scanlator: "连载"},
			{ID: 12, Name: "同人集02", Scanlator: "同人"}, {ID: 13, Name: "第3话", Scanlator: "连载"}},
		2: {{ID: 20, Name: "第1话"}, {ID: 21, Name: "第2话"}, {ID: 22, Name: "同人集02"}, {ID: 23, Name: "第3话"}},
	}}
	c.pages = make(chan []backend.CompletedDownload, 1)
	e := newPolicyTestEnv(t, c)
	a := e.a
	st := receiptStore(t, t.TempDir())
	saveOfflineChapter(t, st, 1, "Fiction", 11)
	a.setOfflineState(&offlineState{store: st})
	a.acceptShelfWorks(alignmentLibrary(1, 2))
	c.pages <- nil
	a.loadLibraryDownloads()
	idle := func() bool { return a.inflight.Load() == 0 }
	e.waitUntil("one device ID", idle)
	if len(c.calls) != 0 {
		t.Fatalf("one device ID fetched listings: %v", c.calls)
	}

	saveOfflineChapter(t, st, 1, "Fiction", 12)
	d := &detail{m: &manga{id: 1, title: "Fiction"}}
	d.fill(backend.MangaDetail{Chapters: c.lists[1]})
	if err := st.PutManga(offlineManga(d), 1); err != nil {
		t.Fatal(err)
	}
	a.deviceDownloadsChanged(st)
	q := a.downloads
	q.tab = downloadOffline
	a.rebuildDownloadBooks(q)
	e.waitUntil("second device ID on the same member", idle)
	a.rebuildDownloadBooks(q)
	if len(c.calls) != 1 || !slices.Equal(c.calls[0], []int{1, 2}) || q.books.chapters != 2 {
		t.Fatalf("expected one batch and two disputed rows, got %v and %d rows", c.calls, q.books.chapters)
	}
}

func TestDownloadVersionCountOfflineSnapshot(t *testing.T) {
	var a app
	a.acceptShelfWorks(alignmentLibrary(1, 2))
	local := []offline.Manga{{ID: 1, Title: "Fiction", Chapters: []offline.Chapter{
		{ID: 11, Name: "第1话", Scanlator: "甲组", Pages: 1},
		{ID: 12, Name: "第1话", Scanlator: "乙组", Pages: 1},
	}}}
	check := func(want int) {
		t.Helper()
		books := a.savedDownloadBooks(downloadEditions(nil, local, false), local, nil, true)
		if len(books) != 1 || len(books[0].chapters) != want || books[0].device != want {
			t.Fatalf("expected %d offline rows, got %+v", want, books)
		}
	}
	check(1)
	a.mangas = []*manga{{id: 1, total: 3}}
	check(2)
	local[0].Chapters = append(local[0].Chapters, offline.Chapter{ID: 13, Name: "第1话", Scanlator: "甲组"})
	check(2)
}
