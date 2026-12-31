package app

import (
	"slices"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
)

func TestDownloadReplayOwnerUsesInventory(t *testing.T) {
	st := receiptStore(t, t.TempDir())
	if err := st.PutManga(offline.Manga{ID: 77, Title: "同名作品", Chapters: []offline.Chapter{
		{ID: 2001}, {ID: 2002}, {ID: 2003, Name: "同名章节"},
	}}, 1); err != nil {
		t.Fatal(err)
	}
	ps := []offline.Progress{
		{Chapter: 2001, Page: 2, At: 10, ServerManga: 66},
		{Chapter: 2002, Page: 1, At: 11},
		{Chapter: 2003, Page: 3, At: 12},
	}
	for _, p := range ps {
		if err := st.Record(p, true); err != nil {
			t.Fatal(err)
		}
	}
	var lookups atomic.Int32
	conn := &stubSyncConn{
		onDetailStart: func(int) { lookups.Add(1) },
		details: map[int]backend.MangaDetail{2: {ID: 2, Title: "同名作品", Chapters: []backend.Chapter{
			{ID: 2001}, {ID: 2002, ChapterState: backend.ChapterState{LastPage: 4}}, {ID: 2004, Name: "同名章节"},
		}}},
	}
	h := newSyncAppHarness(t, st.Owner(), st, conn)
	h.do(func() {
		h.a.downloads = &downloads{collection: downloadCollection{
			byChapter: map[int]backend.CompletedDownload{
				2001: {Chapter: 2001, Manga: 2}, 2003: {Chapter: 2003, Manga: 2},
			},
			unavailable: map[int]int{2002: 2},
		}}
		h.a.syncOffline()
	})
	h.waitIdle()
	want := []backend.Progress{{Chapter: 2001, Page: 2, At: 10}}
	if got := conn.savedProgress(); lookups.Load() != 1 || !slices.Equal(got, want) || !slices.Equal(st.Pending(), ps[2:]) {
		t.Fatalf("lookups=%d saved=%+v pending=%+v", lookups.Load(), got, st.Pending())
	}
}

func TestDownloadReplayOwnerSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	st := receiptStore(t, root)
	saveOfflineChapter(t, st, 77, "旧标题", 2001)
	a := &app{account: st.Owner(), conn: &stubSyncConn{}, off: &offlineState{store: st}}
	a.keepProgress(st, progress.Write{Manga: 2, Chapter: 2001, Page: 1, At: 10})
	// A later offline turn has only the device manifest. Neither that turn
	// nor an invalid inventory entry may erase the last known server owner.
	if err := st.Record(offline.Progress{Chapter: 2001, Page: 2, At: 11}, true); err != nil {
		t.Fatal(err)
	}
	st = receiptStore(t, root)
	conn := &stubSyncConn{
		detailErr: map[int]error{2: backend.ErrForbidden},
		details:   map[int]backend.MangaDetail{2: {ID: 2, Chapters: []backend.Chapter{{ID: 2001}}}},
	}
	h := newSyncAppHarness(t, st.Owner(), st, conn)
	h.do(h.a.syncOffline)
	h.waitIdle()
	if !st.Queued(offline.Progress{Chapter: 2001, Page: 2, At: 11, ServerManga: 2}) || len(conn.savedProgress()) != 0 {
		t.Fatalf("failed verification lost the pending turn: %+v", st.Pending())
	}
	conn.detailErr = nil
	h.do(func() {
		h.a.downloads = &downloads{collection: downloadCollection{
			byChapter:   map[int]backend.CompletedDownload{2001: {Chapter: 2001, Manga: -1}},
			unavailable: map[int]int{2001: -1},
		}}
		h.a.syncOffline()
	})
	h.waitIdle()
	want := []backend.Progress{{Chapter: 2001, Page: 2, At: 11}}
	if got := conn.savedProgress(); !slices.Equal(got, want) || len(st.Pending()) != 0 || st.MangaOf(2001) != 77 || !st.Has(2001) {
		t.Fatalf("saved=%+v pending=%+v device owner=%d", got, st.Pending(), st.MangaOf(2001))
	}
}

func TestDownloadReplayOwnerRejectsOtherAccount(t *testing.T) {
	st := receiptStore(t, t.TempDir())
	saveOfflineChapter(t, st, 77, "旧标题", 2001)
	p := offline.Progress{Chapter: 2001, Page: 1, At: 10, ServerManga: 2}
	if err := st.Record(p, true); err != nil {
		t.Fatal(err)
	}
	var lookups atomic.Int32
	conn := &stubSyncConn{onDetailStart: func(int) { lookups.Add(1) }}
	h := newSyncAppHarness(t, backend.AccountOf(st.Owner().Instance, st.Owner().User+1), st, conn)
	h.do(func() {
		h.a.keepProgress(st, progress.Write{Manga: 3, Chapter: 2001, Page: 2, At: 11})
		h.a.syncOffline()
	})
	h.waitIdle()
	if lookups.Load() != 0 || !st.Queued(p) || len(conn.savedProgress()) != 0 {
		t.Fatalf("another account touched the pending turn: lookups=%d pending=%+v", lookups.Load(), st.Pending())
	}
}
