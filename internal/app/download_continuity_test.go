package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

func TestDownloadRecentTracksFilesByReceipt(t *testing.T) {
	for _, tc := range []struct {
		name            string
		task            string
		chapter, local  int
		moved, replaced bool
		want            int
		server, device  bool
	}{
		{name: "before journal update", task: "original", chapter: 11, moved: true, replaced: true, want: 21, server: true},
		{name: "different task", task: "original", chapter: 11, replaced: true, want: 11},
		{name: "different task with device copy", task: "original", chapter: 11, replaced: true, local: 11, want: 11, device: true},
		{name: "both locations", task: "original", chapter: 21, moved: true, local: 21, want: 21, server: true, device: true},
		{name: "legacy server", chapter: 11, want: 11, server: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := []offline.DownloadActivity{{Batch: 1, Completed: 100, Chapter: tc.chapter, TaskID: tc.task, Title: "Fiction"}}
			server := map[int]backend.CompletedDownload{}
			if tc.moved {
				server[21] = backend.CompletedDownload{Chapter: 21, Manga: 2, TaskID: "original"}
			}
			if tc.replaced {
				server[11] = backend.CompletedDownload{Chapter: 11, Manga: 1, TaskID: "replacement"}
			} else if tc.task == "" {
				server[11] = backend.CompletedDownload{Chapter: 11, Manga: 1}
			}
			var local []offline.Manga
			if tc.local > 0 {
				local = []offline.Manga{{ID: tc.local / 10, Chapters: []offline.Chapter{{ID: tc.local, Pages: 4}}}}
			}
			files := downloadEditions(server, local, false)
			rows := recentDownloadBooks(files, history)
			if len(rows) != 1 || len(rows[0].chapters) != 1 || rows[0].last != 100 || (rows[0].removed == 0) != (tc.server || tc.device) {
				t.Fatalf("wrong history or availability: %+v", rows)
			}
			e := rows[0].chapters[0].preferred()
			if e.Chapter != tc.want || e.server != tc.server || e.device != tc.device {
				t.Fatalf("wrong location or task: %+v", e)
			}
			if tc.replaced && !files[11].server {
				t.Fatal("history changed the current inventory")
			}
		})
	}
}

func TestDownloadRecentKeepsPreMergeDeviceCopy(t *testing.T) {
	const addr = "https://downloads.invalid"
	root := t.TempDir()
	open := func() *offline.Store {
		t.Helper()
		st, err := offline.Open(root, suwayomiAccount(addr), addr)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := open()
	batch := time.Now().UnixNano()
	if err := st.StartDownloads(batch, []backend.DownloadTask{{Chapter: 11, TaskID: "original"}}); err != nil {
		t.Fatal(err)
	}
	var server map[int]backend.CompletedDownload
	for _, id := range []int{11, 21} {
		server = map[int]backend.CompletedDownload{id: {Chapter: id, Manga: id / 10, TaskID: "original"}}
		if _, err := st.SettleDownloads(batch, server, nil, true); err != nil {
			t.Fatal(err)
		}
		if id == 11 {
			saveOfflineChapter(t, st, 1, "Fiction", id)
		}
	}
	st = open()
	history := st.DownloadHistory(time.Now())
	check := func(local []offline.Manga, want int) {
		t.Helper()
		rows := recentDownloadBooks(downloadEditions(server, local, false), history)
		if len(rows) != 1 || len(rows[0].chapters) != 1 || rows[0].removed != 0 {
			t.Fatalf("expected one readable completion, got %+v", rows)
		}
		if e := rows[0].chapters[0].preferred(); e.Chapter != want || e.device != (want == 11) || e.server != (want == 21) {
			t.Fatalf("expected physical chapter %d, got %+v", want, e)
		}
	}
	check(st.Mangas(), 11)
	check(nil, 21)
}

func TestDownloadPreferredEditionUsesChapterProgress(t *testing.T) {
	card := &manga{id: 1, title: "Fiction", work: &shelfWork{Work: backend.Work{PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}}
	a := app{shelfWorks: map[int]*manga{1: card, 2: card}}
	local := []offline.Manga{
		{ID: 1, Title: card.title, Chapters: []offline.Chapter{{ID: 11, Name: "第1话", Pages: 6, SavedAt: 100}}},
		{ID: 2, Title: card.title, Chapters: []offline.Chapter{{ID: 21, Name: "第1话", Pages: 6, LastPage: 2}}},
	}
	remote := map[int]backend.CompletedDownload{
		11: {Manga: 1, Chapter: 11, Name: "第1话", Title: card.title},
		21: {Manga: 2, Chapter: 21, Name: "第1话", Title: card.title},
	}
	lists := map[int][]backend.Chapter{1: {{ID: 11, Name: "第1话"}}, 2: {{ID: 21, Name: "第1话"}}}
	check := func(want int, device []offline.Manga, lists map[int][]backend.Chapter) {
		t.Helper()
		books := a.savedDownloadBooks(downloadEditions(remote, device, false), device, lists, false)
		if len(books) != 1 || len(books[0].chapters) != 1 || len(books[0].chapters[0].versions) != 2 {
			t.Fatalf("expected one aligned chapter, got %+v", books)
		}
		ch := books[0].chapters[0]
		if got := ch.preferred().Chapter; got != want {
			t.Fatalf("preferred %d, want %d from %+v", got, want, ch.versions)
		}
	}
	check(21, local, nil)
	check(21, local, lists)
	local[1].Chapters[0].Read = true
	check(11, local, lists)
	local[1].Chapters[0].Read = false
	local[1].Chapters[0].LastPage = 0
	lists[2][0].LastReadAt = 99
	check(11, local, lists)
	before := []backend.Chapter{lists[2][0]}
	lists[2][0].LastPage = 1
	if sameDownloadListing(before, lists[2]) {
		t.Fatal("progress-only refresh reused an outdated listing")
	}
	check(21, local, lists)
	check(21, nil, lists)
	check(11, local[:1], lists)
	local[0].Chapters[0].LastPage, local[0].Chapters[0].LastReadAt = 1, 101
	check(11, local, lists)
	a.detail = &detail{m: &manga{id: 2}, chapters: []chapter{{id: 21, lastPage: 2, lastReadAt: 102}}}
	check(21, local, lists)
}

func TestDownloadShelfOpensInProgressDeviceEdition(t *testing.T) {
	h, id := savedReaderHarness(t)
	st := h.a.offStore()
	saveOfflineChapter(t, st, 1, "虚构作品 1", 1003)
	h.click(zh.NavDownloads())
	h.until("inventory", func() bool {
		q := h.a.downloads
		return q != nil && q.loaded && q.collection.byChapter != nil && !q.collection.loading
	})
	q := h.a.downloads
	act(func() {
		card := &manga{id: 1, title: "风铃列车", work: &shelfWork{Work: backend.Work{PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}}
		h.a.shelfWorks = map[int]*manga{1: card, 2: card}
		q.collection.byChapter = map[int]backend.CompletedDownload{}
		q.collection.listings = map[int][]backend.Chapter{1: {{ID: 1003, Name: "第 3 话"}}, 2: {{ID: id, Name: "第 3 话"}}}
		q.collection.version++
	})()
	h.settle()
	b := q.books.byID[1]
	if b == nil || len(b.chapters) != 1 || len(b.chapters[0].versions) != 2 {
		t.Fatalf("expected two saved versions in one row: %+v", b)
	}
	h.click(joinNonEmpty(" · ", b.title, zh.DownloadsChapterCount(1), h.a.downloadBookHint(q, b, zh)))
	h.settle()
	if got := b.chapters[0].preferred().Chapter; got != 1003 {
		t.Fatalf("expected the first version without progress, got %d", got)
	}
	c := h.fake.ChapterState(id)
	c.LastPage, c.LastReadAt = 2, time.Now().Unix()
	h.fake.SetChapter(id, c)
	if err := st.Record(offline.Progress{Chapter: id, Page: 2, At: c.LastReadAt}, false); err != nil {
		t.Fatal(err)
	}
	touch()
	h.settle()
	before := h.fake.Requests("ChapterPages")
	note := joinNonEmpty(" · ", zh.DownloadsVersions(2), zh.DownloadsAvailableOffline())
	h.click(zh.DownloadsItemAccessible("虚构作品 2", "第 3 话", note))
	h.until("resume the second stored edition", func() bool { return h.a.screen == screenReader && len(h.a.reader.pages) == 4 })
	if r := h.a.reader; r.here().id != id || r.index != 2 || h.fake.Requests("ChapterPages") != before {
		t.Fatalf("expected stored chapter %d at page 2, got chapter %d at page %d", id, r.here().id, r.index)
	}
}
