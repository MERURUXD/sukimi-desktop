package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func TestDownloadAlignmentNeedsAllMembers(t *testing.T) {
	card := &manga{id: 1, title: "Fiction", work: &shelfWork{Work: backend.Work{PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}}
	a := app{shelfWorks: map[int]*manga{1: card, 2: card}}
	q := &downloads{}
	q.collection.byChapter = map[int]backend.CompletedDownload{
		13: {Chapter: 13, Manga: 1, Title: "Fiction", SourceID: "A", Name: "第3话"},
		23: {Chapter: 23, Manga: 2, Title: "Fiction", SourceID: "B", Name: "第3话"},
	}
	one := []backend.Chapter{{ID: 13, Name: "第3话"}}
	two := []backend.Chapter{{ID: 23, Name: "第3话"}}
	for _, tc := range []struct {
		name  string
		lists map[int][]backend.Chapter
		rows  int
	}{
		{"complete", map[int][]backend.Chapter{1: one, 2: two}, 1},
		{"undownloaded duplicate", map[int][]backend.Chapter{1: {{ID: 12, Name: "第3话"}, {ID: 13, Name: "第3话"}}, 2: two}, 2},
		{"unavailable", nil, 2},
		{"incomplete", map[int][]backend.Chapter{1: one}, 2},
		{"stale", map[int][]backend.Chapter{1: {{ID: 12, Name: "第3话"}}, 2: two}, 2},
		{"recovered", map[int][]backend.Chapter{1: one, 2: two}, 1},
	} {
		q.collection.listings = tc.lists
		q.collection.version++
		a.rebuildDownloadBooks(q)
		b := q.books.byID[1]
		if b == nil || len(b.chapters) != tc.rows {
			t.Errorf("%s: want %d saved rows, got %+v", tc.name, tc.rows, b)
			continue
		}
		if tc.name != "complete" && !b.open {
			t.Errorf("%s: the book collapsed on refresh", tc.name)
		}
		b.open = true
		var ids []int
		for _, ch := range b.chapters {
			for _, v := range ch.versions {
				ids = append(ids, v.Chapter)
			}
		}
		slices.Sort(ids)
		if !slices.Equal(ids, []int{13, 23}) {
			t.Errorf("%s: saved chapters %v, want only 13 and 23", tc.name, ids)
		}
	}
}

func TestDownloadAlignmentMissingMemberOnlyAffectsItsWork(t *testing.T) {
	first := &manga{id: 1, work: &shelfWork{Work: backend.Work{PrimaryMangaID: 1, MangaIDs: []int{1, 2, 3}}}}
	second := &manga{id: 4, work: &shelfWork{Work: backend.Work{PrimaryMangaID: 4, MangaIDs: []int{4, 5}}}}
	a := app{shelfWorks: map[int]*manga{1: first, 2: first, 3: first, 4: second, 5: second}}
	q := &downloads{}
	q.collection.byChapter = map[int]backend.CompletedDownload{}
	q.collection.listings = map[int][]backend.Chapter{}
	for _, m := range []int{1, 2, 4, 5} {
		id := 10*m + 2
		q.collection.byChapter[id] = backend.CompletedDownload{Chapter: id, Manga: m, Name: "第2话", Title: "Fiction"}
		q.collection.listings[m] = []backend.Chapter{{ID: id - 1, Name: "第1话"}, {ID: id, Name: "第2话"}, {ID: id + 1, Name: "第3话"}}
	}
	for _, tc := range []struct {
		list []backend.Chapter
		rows int
	}{
		{nil, 2},
		{[]backend.Chapter{{ID: 31, Name: "第1话"}, {ID: 32, Name: "第2话上"}, {ID: 33, Name: "第2话下"}, {ID: 34, Name: "第3话"}}, 2},
		{[]backend.Chapter{{ID: 31, Name: "第1话"}, {ID: 32, Name: "第2话"}, {ID: 34, Name: "第3话"}}, 1},
	} {
		q.collection.listings[3] = tc.list
		q.collection.version++
		a.rebuildDownloadBooks(q)
		if b := q.books.byID[1]; b == nil || len(b.chapters) != tc.rows {
			t.Errorf("third member %v: want %d rows, got %+v", tc.list, tc.rows, b)
		}
		if b := q.books.byID[4]; b == nil || len(b.chapters) != 1 || len(b.chapters[0].versions) != 2 {
			t.Fatalf("unrelated work lost its match: %+v", b)
		}
	}
}

func TestDownloadAlignmentUsesUnsavedChaptersToResolveNumbering(t *testing.T) {
	card := &manga{id: 1, title: "灯塔之歌 第二季", work: &shelfWork{Work: backend.Work{PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}}
	a := app{shelfWorks: map[int]*manga{1: card, 2: card}}
	server := map[int]backend.CompletedDownload{
		11: {Chapter: 11, Manga: 1, Title: card.title, Name: "第1话 归来"},
		21: {Chapter: 21, Manga: 2, Title: "灯塔之歌", Name: "第101话 归来"},
	}
	lists := map[int][]backend.Chapter{
		1: {{ID: 11, Name: "第1话 归来"}, {ID: 12, Name: "第2话 旧灯塔"}, {ID: 13, Name: "第3话 雾中信号"}},
		2: {{ID: 20, Name: "第100话 第一季完"}, {ID: 21, Name: "第101话 归来"}, {ID: 22, Name: "第102话 旧灯塔"}, {ID: 23, Name: "第103话 雾中信号"}},
	}
	books := a.savedDownloadBooks(downloadEditions(server, nil, false), nil, lists, false)
	if len(books) != 1 || len(books[0].chapters) != 1 || len(books[0].chapters[0].versions) != 2 {
		t.Fatalf("expected a single saved chapter across the season offset, got %+v", books)
	}
}

func TestDownloadAlignmentSingleSourceKeepsOriginalRows(t *testing.T) {
	var a app
	q := &downloads{}
	q.collection.byChapter = map[int]backend.CompletedDownload{
		13: {Chapter: 13, Manga: 1, Name: "第3话", Scanlator: "A", Order: 2},
		14: {Chapter: 14, Manga: 1, Name: "第3话", Scanlator: "B", Order: 1},
	}
	a.rebuildDownloadBooks(q)
	b := q.books.byID[1]
	if b == nil || len(b.chapters) != 2 || b.chapters[0].preferred().Chapter != 14 || b.chapters[1].preferred().Chapter != 13 {
		t.Fatalf("expected both editions in original order, got %+v", b)
	}
	if b.chapters[0].preferred().Name == b.chapters[1].preferred().Name {
		t.Error("the two translations have indistinguishable labels")
	}
}

func TestDownloadAlignmentOpensUnlistedDeviceCopy(t *testing.T) {
	h, id := offlineHarness(t, func(h *harness) { h.fake.SetQueue([]apitest.Download{}) })
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.click(zh.NavDownloads())
	h.until("download inventory", func() bool {
		q := h.a.downloads
		return q != nil && q.loaded && q.collection.byChapter != nil && !q.collection.loading
	})
	q := h.a.downloads
	act(func() {
		card := &manga{id: 1, title: "风铃列车", work: &shelfWork{Work: backend.Work{PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}}
		h.a.shelfWorks = map[int]*manga{1: card, 2: card}
		q.collection.byChapter = map[int]backend.CompletedDownload{
			1003: {Chapter: 1003, Manga: 1, Name: "第 3 话", Title: "风铃列车", SourceID: "竹林书屋"},
		}
		q.collection.listings = map[int][]backend.Chapter{
			1: {{ID: 1003, Name: "第 3 话"}},
			2: {{ID: 2001, Name: "第 1 话"}, {ID: 2002, Name: "第 2 话"}},
		}
		q.collection.version++
	})()
	h.settle()
	b := q.books.byID[1]
	if b == nil {
		t.Fatal("saved work missing from the collection")
	}
	h.click(joinNonEmpty(" · ", b.title, zh.DownloadsChapterCount(len(b.chapters)), h.a.downloadBookHint(q, b, zh)))
	h.settle()
	if len(b.chapters) != 2 || !h.tt.HasText("第 3 话 · 竹林书屋") {
		t.Fatalf("expected separate editions with sources, got %q", h.tt.Texts())
	}
	before := h.fake.Requests("ChapterPages")
	local := h.a.offStore().Mangas()[0]
	name := joinNonEmpty(" · ", "第 3 话", h.a.sourceLabel(local.SourceID))
	h.click(zh.DownloadsItemAccessible(local.Title, name, zh.DownloadsAvailableOffline()))
	h.until("stored pages", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 4") })
	if h.a.reader.here().id != id || h.fake.Requests("ChapterPages") != before {
		t.Fatalf("expected local chapter %d without a page request, opened %d", id, h.a.reader.here().id)
	}
}

func TestDownloadAlignmentOfflineManifest(t *testing.T) {
	work := &backend.WorkMarkGroup{Work: backend.Work{ID: 42, PrimaryMangaID: 2, MangaIDs: []int{1, 2}}}
	var a app
	a.marks.personal.groups = map[int]*backend.WorkMarkGroup{1: work, 2: work}
	local := []offline.Manga{
		{ID: 1, Title: "Fiction", SourceID: "A", Chapters: []offline.Chapter{
			{ID: 11, Name: "第1话", Pages: 2}, {ID: 12, Name: "第3话"}, {ID: 13, Name: "第3话", Pages: 2},
		}},
		{ID: 2, Title: "Fiction", SourceID: "B", Chapters: []offline.Chapter{
			{ID: 21, Name: "第1话", Pages: 3}, {ID: 23, Name: "第3话", Pages: 3},
		}},
	}
	files := downloadEditions(nil, local, false)
	books := a.savedDownloadBooks(files, local, nil, true)
	if len(books) != 1 || books[0].id != 2 || books[0].device != 3 || len(books[0].chapters) != 3 {
		t.Fatalf("expected one matched chapter and two separate copies of chapter 3, got %+v", books)
	}
	rows := books[0].chapters
	if len(rows[0].versions) != 2 || rows[0].preferred().Chapter != 21 {
		t.Errorf("expected the primary source first, got %+v", rows[0])
	}
	ids := []int{rows[1].preferred().Chapter, rows[2].preferred().Chapter}
	slices.Sort(ids)
	if !slices.Equal(ids, []int{13, 23}) || len(rows[1].versions) != 1 || len(rows[2].versions) != 1 {
		t.Errorf("expected only stored copies of chapter 3, got %+v", rows[1:])
	}
	a.mangas = []*manga{{id: 1, total: 4}}
	if got := a.savedDownloadBooks(files, local, nil, false); len(got) != 1 || len(got[0].chapters) != 4 {
		t.Fatalf("a manifest known to be stale still merged chapters: %+v", got)
	}
}

func TestDownloadAlignmentUnlistedCopyDoesNotHideOtherMatches(t *testing.T) {
	card := &manga{id: 1, title: "Fiction", work: &shelfWork{Work: backend.Work{PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}}
	a := app{shelfWorks: map[int]*manga{1: card, 2: card}}
	remote := map[int]backend.CompletedDownload{
		11: {Chapter: 11, Manga: 1, Title: card.title, SourceID: "A", Name: "第1话", CompletedAt: 9},
		12: {Chapter: 12, Manga: 1, Title: card.title, SourceID: "A", Name: "第2话", CompletedAt: 10},
	}
	local := []offline.Manga{{ID: 2, Title: card.title, SourceID: "B", Chapters: []offline.Chapter{
		{ID: 21, Name: "第1话", Pages: 1, SavedAt: 3}, {ID: 22, Name: "第2话", Pages: 1, SavedAt: 4},
	}}}
	lists := map[int][]backend.Chapter{
		1: {{ID: 11, Name: "第1话"}, {ID: 12, Name: "第2话"}},
		2: {{ID: 21, Name: "第1话"}},
	}
	files := downloadEditions(remote, local, false)
	books := a.savedDownloadBooks(files, local, lists, false)
	if len(books) != 1 || len(books[0].chapters) != 3 || books[0].device != 2 || books[0].last != 10 {
		t.Fatalf("expected a match, a server file and an unlisted device file, got %+v", books)
	}
	rows := books[0].chapters
	if len(rows[0].versions) != 2 || rows[0].preferred().Chapter != 21 || rows[1].preferred().Chapter != 12 || rows[2].preferred().Chapter != 22 {
		t.Fatalf("wrong versions or preferred file: %+v", rows)
	}
	device := a.savedDownloadBooks(files, local, lists, true)
	if len(device) != 1 || len(device[0].chapters) != 2 || device[0].last != 4 {
		t.Fatalf("expected two device copies, got %+v", device)
	}
	for i, row := range device[0].chapters {
		if len(row.versions) != 1 || row.preferred().Chapter != 21+i {
			t.Errorf("offline row %d: %+v", i, row)
		}
	}
}
