package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func TestDownloadMergedOwnerOpensOffline(t *testing.T) {
	h, id := offlineHarness(t, func(h *harness) { h.fake.SetQueue([]apitest.Download{}) })
	// The server kept the chapter ID but moved it to manga 2. Only the
	// old manifest has the pages and the last position on this device.
	const old = 77
	saveWorkFixtureChapter(t, h, backend.MangaDetail{ID: old, Title: "旧标题", Chapters: []backend.Chapter{
		{ID: id, Name: "第 3 话", ChapterState: backend.ChapterState{LastPage: 1}},
	}}, id, 4)
	h.fake.SetDownloaded(id, true)
	h.click(zh.NavDownloads())
	h.until("current server owner", func() bool {
		q := h.a.downloads
		return q != nil && q.collection.byChapter[id].Manga == 2 && !q.collection.loading
	})
	h.click(zh.DownloadsAvailableOffline())
	h.until("one device chapter under the current title", func() bool {
		q := h.a.downloads
		return q.tab == downloadOffline && len(q.books.rows) == 1 && q.books.byID[2] != nil && len(q.books.byID[2].chapters) == 1
	})
	h.click(joinNonEmpty(" · ", "虚构作品 2", zh.DownloadsChapterCount(1)))
	label := zh.DownloadsItemAccessible("虚构作品 2", "第 3 话", zh.DownloadsAvailableOffline())
	h.until("expanded chapter", func() bool { _, ok := h.tt.Find(label); return ok })
	h.down.Store(true)
	h.click(label)
	h.until("decoded page while disconnected", func() bool {
		r := h.a.reader
		return r != nil && len(r.pages) == 4 && r.pages[r.index].image != nil
	})
	r := h.a.reader
	if r.index != 1 || !r.pages[r.index].local || r.here().id != id || r.here().d.m.id != 2 {
		t.Fatalf("opened manga %d chapter %d page %d, local=%v", r.here().d.m.id, r.here().id, r.index, r.pages[r.index].local)
	}

	// The first turn after a disconnected open verifies the live listing.
	h.down.Store(false)
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	h.until("verified page turn", func() bool { return h.a.screen == screenMain && !h.a.progress().Pending() })
	if got := h.fake.ChapterState(id).LastPage; got != 2 || h.a.offStore().MangaOf(id) != old {
		t.Fatalf("server page %d, device owner %d", got, h.a.offStore().MangaOf(id))
	}
}

func TestDownloadMergedOwnerKeepsPendingPage(t *testing.T) {
	h, id := savedReaderHarness(t)
	st := h.a.offStore()
	if err := st.Record(offline.Progress{Chapter: id, Page: 2, At: 123}, true); err != nil {
		t.Fatal(err)
	}
	d := &detail{m: &manga{id: 7}}
	listing := backend.MangaDetail{ID: 7, Chapters: []backend.Chapter{{ID: id}}}
	h.a.resumeDownload(d, id, downloadListingResult{detail: listing, listing: beginOfflineListing(st)}, h.a.progressSnapshot())
	if c := (step{d, id}).chapter(); !d.fresh || c.lastPage != 2 || len(st.Pending()) != 1 {
		t.Fatalf("listing lost the queued page: chapter %+v, pending %+v", c, st.Pending())
	}
}
