package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

func TestDownloadInventoryReplaysMovedTurns(t *testing.T) {
	// The first reconnect attempt runs before the server sends its files.
	// The chapter survived a merge, but the original manga no longer exists.
	const old, current, chapter = 7, 2, 2001
	owner := testSyncOwner()
	st, err := offline.Open(t.TempDir(), owner, "http://example.invalid")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: old, Chapters: []offline.Chapter{{ID: chapter}}}, 1); err != nil {
		t.Fatal(err)
	}
	writeTestChapter(t, st, old, chapter)
	p := offline.Progress{Chapter: chapter, Page: 2, At: 44}
	if err := st.Record(p, true); err != nil {
		t.Fatal(err)
	}
	conn := &stubSyncConn{
		detailErr: map[int]error{old: backend.ErrNotFound},
		details:   map[int]backend.MangaDetail{current: {ID: current, Chapters: []backend.Chapter{{ID: chapter, Pages: 6}}}},
	}
	h := newSyncAppHarness(t, owner, st, conn)
	q := &downloads{}
	h.do(func() { h.a.downloads = q; h.a.syncOffline() })
	h.waitIdle()
	if !st.Queued(p) || len(conn.savedProgress()) != 0 {
		t.Fatal("unresolved turn was lost or sent to the old manga")
	}
	for range 2 {
		h.do(func() {
			h.a.acceptDownloadCollection(q, []backend.CompletedDownload{{Manga: current, Chapter: chapter}}, false, nil)
		})
		h.waitIdle()
	}
	saved := conn.savedProgress()
	if len(saved) != 1 || saved[0].Chapter != chapter || saved[0].Page != p.Page || saved[0].At != p.At || st.Queued(p) {
		t.Fatalf("expected one verified replay, got %+v, pending %+v", saved, st.Pending())
	}
	if !st.Has(chapter) || st.MangaOf(chapter) != old {
		t.Fatal("replay moved the device copy")
	}
}
