package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func TestDownloadLegacyOwnerOpensFromDetailAndDownloads(t *testing.T) {
	h, id := offlineHarness(t, func(h *harness) {
		h.fake.SetQueue([]apitest.Download{})
		h.fake.SetDownloaded(apitest.ChapterID(2, 3), true)
	})
	a := h.a
	a.server = connect.LocalAddr
	// The surviving title was tracked first. Refreshing it adds chapter 3
	// to its listing, but the device copy is still under the old title.
	other := apitest.ChapterID(2, 1)
	saveWorkFixtureChapter(t, h, backend.MangaDetail{ID: 2, Title: "虚构作品 2", Chapters: []backend.Chapter{
		{ID: other, Name: "第 1 话"},
	}}, other, 2)
	saveWorkFixtureChapter(t, h, backend.MangaDetail{ID: 77, Title: "旧标题", Chapters: []backend.Chapter{
		{ID: id, Name: "第 3 话"},
	}}, id, 4)
	st := a.offStore()
	act(func() {
		a.deviceDownloadsChanged(st)
		a.refreshDetail(a.detail)
	})()
	h.until("merged chapter listing", func() bool {
		for _, m := range st.Mangas() {
			if m.ID == 2 && len(m.Chapters) == 3 {
				return true
			}
		}
		return false
	})
	lists := h.fake.Requests("ChapterPages")
	checkReader := func(owner int) {
		t.Helper()
		h.until("decoded local page", func() bool {
			r := a.reader
			return a.screen == screenReader && r != nil && len(r.pages) == 4 && r.pages[r.index].image != nil
		})
		r := a.reader
		if !r.pages[r.index].local || r.here().id != id || r.here().d.m.id != owner || h.fake.Requests("ChapterPages") != lists {
			t.Fatalf("opened manga %d chapter %d, local=%v, page list requests=%d", r.here().d.m.id, r.here().id, r.pages[r.index].local, h.fake.Requests("ChapterPages")-lists)
		}
	}
	h.read(zh.DetailChapterRowUnread("第 3 话"))
	checkReader(2)
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to detail", func() bool { return a.screen == screenMain })
	h.settle()
	h.fake.SetDownloaded(id, false)
	h.click(zh.NavDownloads())
	h.until("device-only chapter under the old title", func() bool {
		q := a.downloads
		return q != nil && q.collection.byChapter != nil && !q.collection.loading && q.collection.byChapter[id].Chapter == 0 && q.books.byID[77] != nil
	})
	h.click(joinNonEmpty(" · ", "旧标题", zh.DownloadsChapterCount(1)))
	label := zh.DownloadsItemAccessible("旧标题", "第 3 话", zh.DetailDownloaded())
	h.until("expanded legacy chapter", func() bool { _, ok := h.tt.Find(label); return ok })
	h.down.Store(true)
	h.click(label)
	checkReader(77)
}

func TestDownloadLegacyOwnerReplaysToMergedTitle(t *testing.T) {
	root := t.TempDir()
	st := receiptStore(t, root)
	saveOfflineChapter(t, st, 2, "新标题", 2001)
	saveOfflineChapter(t, st, 77, "旧标题", 2003)
	if err := st.PutMangaAt(offline.Manga{ID: 2, Chapters: []offline.Chapter{{ID: 2001}, {ID: 2003}}}, 2, st.Stamp()); err != nil {
		t.Fatal(err)
	}
	a := &app{account: st.Owner(), conn: &stubSyncConn{}, off: &offlineState{store: st}}
	a.keepProgress(st, progress.Write{Manga: 2, Chapter: 2003, Read: true, At: 10})
	st = receiptStore(t, root)
	if !st.Queued(offline.Progress{Chapter: 2003, Read: true, At: 10, ServerManga: 2}) {
		t.Fatalf("lost the merged title before replay: %+v", st.Pending())
	}
	// No inventory is available at startup. Only the new title can verify the turn.
	conn := &stubSyncConn{details: map[int]backend.MangaDetail{
		2: {ID: 2, Chapters: []backend.Chapter{{ID: 2003}}},
	}}
	h := newSyncAppHarness(t, st.Owner(), st, conn)
	h.do(h.a.syncOffline)
	h.waitIdle()
	want := []backend.Progress{{Chapter: 2003, Read: true, At: 10}}
	if got := conn.savedProgress(); !slices.Equal(got, want) || len(st.Pending()) != 0 || st.MangaOf(2003) != 77 || st.Pages(2003) != 1 {
		t.Fatalf("saved=%+v pending=%+v device owner=%d", got, st.Pending(), st.MangaOf(2003))
	}
}
