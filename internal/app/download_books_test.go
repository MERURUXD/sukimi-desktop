package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func TestDownloadBooksAlignEditionsAndIgnoreIncompleteDeviceFiles(t *testing.T) {
	card := &manga{id: 1, title: "Fiction", work: &shelfWork{Work: backend.Work{PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}}
	a := app{shelfWorks: map[int]*manga{1: card, 2: card}}
	remote := map[int]backend.CompletedDownload{
		11: {Chapter: 11, Manga: 1, Title: "Fiction", Name: "第 1 话", Order: 1},
		12: {Chapter: 12, Manga: 1, Title: "Fiction", Name: "第 2 话", Order: 2},
		31: {Chapter: 31, Manga: 3, Title: "Not in library", Name: "第 1 话", CompletedAt: 10},
	}
	local := []offline.Manga{{ID: 1, Chapters: []offline.Chapter{{ID: 11, Name: "第 1 话", Pages: 3}, {ID: 12, Name: "第 2 话"}, {ID: 13, Name: "第 3 话"}}},
		{ID: 2, Title: "Fiction", Chapters: []offline.Chapter{{ID: 21, Name: "第 1 话", Order: 1, Pages: 2}, {ID: 22, Name: "第 2 话", Order: 2, Pages: 2}}}}
	files := downloadEditions(remote, local, false)
	if len(files) != 5 || !files[11].server || !files[11].device {
		t.Fatalf("Wrong file union: %+v", files)
	}
	books := a.savedDownloadBooks(files, local, nil, false)
	if len(books) != 2 || books[0].id != 3 || len(books[1].chapters) != 2 || books[1].device != 2 {
		t.Fatalf("Unexpected works: %+v", books)
	}
	if len(books[1].chapters[0].versions) != 2 || !books[1].chapters[1].preferred().device {
		t.Fatalf("Lost alternate edition: %+v", books[1])
	}
	if got := a.savedDownloadBooks(files, local, nil, true); len(got) != 1 || len(got[0].chapters) != 2 {
		t.Fatal("Device filter did not preserve the logical count")
	}
	if got := downloadEditions(remote, local, true); len(got) != 3 || got[11].server {
		t.Fatal("Missing disk exposed server files")
	}
}

func TestDownloadBooksCountWorksAndChapters(t *testing.T) {
	h, id := offlineHarness(t, func(h *harness) {
		h.fake.Mangas = 4
		h.fake.SetQueue([]apitest.Download{})
		h.fake.SetDownloaded(2003, true)
	})
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.click(zh.NavDownloads())
	h.until("two titles including one dual-location chapter", func() bool {
		q := h.a.downloads
		return q != nil && q.collection.byChapter != nil && len(q.books.rows) == 2 && h.a.inflight.Load() == 0
	})
	h.settle()
	if !h.tt.HasText(zh.DownloadsTitleCount(2)) || !h.tt.HasText(zh.DownloadsChapterCount(5)) {
		t.Fatalf("expected 2 titles and 5 distinct chapters, got %v", h.tt.Texts())
	}
	h.click(zh.DownloadsAvailableOffline())
	h.until("one locally readable chapter", func() bool { return h.tt.HasText(zh.DownloadsTitleCount(1)) && h.a.downloads.books.chapters == 1 })
	h.click(zh.DownloadsRecent())
	h.until("one action in the local history", func() bool { return h.tt.HasText(zh.DownloadsHistoryCount(1)) })
}

func TestDownloadBooksStayReadableWithoutQueueOrLibrary(t *testing.T) {
	h, id := offlineHarness(t, func(h *harness) { h.fake.SetQueue([]apitest.Download{}) })
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.click(zh.NavDownloads())
	h.until("all saved chapters", func() bool {
		q := h.a.downloads
		return q != nil && len(q.books.rows) == 1 && len(q.books.rows[0].chapters) == 3
	})
	q := h.a.downloads
	if len(q.queue) != 0 || h.tt.HasText(zh.DownloadsEmptyTitle()) {
		t.Fatal("An empty queue incorrectly hid the collection")
	}
	h.click(zh.DownloadsRecent())
	h.until("one recent device action", func() bool {
		return len(q.books.rows) == 1 && len(q.books.rows[0].chapters) == 1 && h.tt.HasText(zh.DownloadsHistoryClear())
	})
	h.click(zh.DownloadsHistoryClear())
	h.settle()
	h.click(zh.CommonCancel())
	if len(q.books.rows) == 0 {
		t.Fatal("Cancelling clear lost recent history")
	}
	h.click(zh.DownloadsHistoryClear())
	h.settle()
	h.click(zh.CommonClear())
	h.until("cleared only the history", func() bool { return len(q.books.rows) == 0 && h.tt.HasText(zh.DownloadsNoHistory()) })
	if !h.a.offlineHas(id) {
		t.Fatal("Clearing history deleted a file")
	}
	h.click(zh.DownloadsAvailableOffline())
	h.until("offline filter", func() bool { return len(q.books.rows) == 1 && len(q.books.rows[0].chapters) == 1 })
	h.a.mangas = slices.DeleteFunc(h.a.mangas, func(m *manga) bool { return m.id == 2 })
	h.a.libraryRev++
	touch()
	h.settle()
	h.click(joinNonEmpty(" · ", "虚构作品 2", zh.DownloadsChapterCount(1)))
	label := zh.DownloadsItemAccessible("虚构作品 2", "第 3 话", zh.DownloadsAvailableOffline())
	h.until("expanded saved chapter", func() bool { _, ok := h.tt.Find(label); return ok })
	before := h.fake.Requests("ChapterPages")
	h.click(label)
	h.until("read local download", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 4") })
	if h.fake.Requests("ChapterPages") != before {
		t.Error("Opening the stored file contacted its source")
	}
}

func TestDownloadBooksConfirmOnlyManualCompletion(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 4
	h.fake.SetQueue([]apitest.Download{})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("initial inventory", func() bool { return h.a.downloads != nil && h.a.downloads.collection.byChapter != nil })
	q := h.a.downloads
	st := h.a.offStore()
	if len(st.DownloadHistory(time.Now())) != 0 {
		t.Fatal("The server inventory leaked into personal history")
	}
	act(func() { h.a.runDownload(downloadCommand{kind: downloadEnqueue, ids: []int{1001, 1002}}) })()
	h.until("queued batch", func() bool { return q.command == nil && q.pending() == 2 && !q.collection.loading })
	h.fake.FinishDownload(1001, false)
	h.fake.FinishDownload(1002, false)
	h.fake.SetDownloaded(3004, true)
	act(h.a.loadDownloads)()
	h.until("confirmed batch", func() bool { return len(st.DownloadHistory(time.Now())) == 2 && q.pending() == 0 })
	h.click(zh.DownloadsRecent())
	h.until("one row for a batch", func() bool { return len(q.books.rows) == 1 && len(q.books.rows[0].chapters) == 2 })
	h.fake.SetDownloaded(1001, false)
	act(func() { h.a.refreshDownloadCollection(q) })()
	h.until("removed label", func() bool { return q.books.rows[0].removed == 1 && h.tt.HasText(zh.DownloadsRecentRemoved(1)) })
}

func TestDownloadDeviceOutOfSpaceKeepsBatchAndRetries(t *testing.T) {
	h, _ := offlineHarness(t, func(h *harness) { h.fake.SetQueue([]apitest.Download{}) })
	o := h.a.off
	h.post(func() {
		o.running = true // Hold the first write and fail it after all chapters are queued.
		h.a.saveOffline(h.a.detail, []int{0, 1, 2})
		h.a.finishOfflineJob(o, o.jobs[0], offlinePageError{page: 1, cause: storage.ErrNoSpace}, false)
	})
	h.until("blocked batch", func() bool { return o.full && !o.running })
	if len(o.jobs) != 3 || len(o.failed) != 0 || len(o.store.DownloadHistory(time.Now())) != 0 {
		t.Fatalf("space failure dropped or completed a request: %v", o.jobs)
	}
	batch := o.jobs[0].batch
	h.click(zh.NavDownloads())
	h.until("blocked notice", func() bool { return h.tt.HasText(zh.DownloadsDeviceBlocked(3)) })
	h.click(zh.DownloadsDeviceResume())
	h.until("batch resumed", func() bool { return h.allSaved([]int{2001, 2002, 2003}) })
	records := o.store.DownloadHistory(time.Now())
	if len(records) != 3 || slices.ContainsFunc(records, func(d offline.DownloadActivity) bool { return d.Batch != batch }) {
		t.Fatalf("resuming changed or lost the activity: %v", records)
	}
}

func TestDownloadDeviceFailureCanRetryOrCancel(t *testing.T) {
	for _, retry := range []bool{true, false} {
		h, id := offlineHarness(t, func(h *harness) { h.fake.SetQueue([]apitest.Download{}) })
		h.fake.SetFailOperation("ChapterPages", true)
		o := h.a.off
		h.post(func() { h.a.saveOffline(h.a.detail, []int{h.a.detail.indexOf(id)}) })
		h.until("one failed device job", func() bool { return !o.running && len(o.failed) == 1 })
		h.click(zh.NavDownloads())
		h.until("failure notice", func() bool { return h.tt.HasText(zh.DownloadsDeviceFailed(1)) })
		h.fake.SetFailOperation("ChapterPages", false)
		if retry {
			h.click(zh.CommonRetry())
			h.until("retried device file", func() bool { return !o.running && h.a.offlineHas(id) })
		} else {
			h.click(zh.DownloadsDeviceCancel())
			h.until("cancelled device job", func() bool { return len(o.failed) == 0 })
			if h.a.offlineHas(id) || len(o.jobs) > 0 || len(o.store.DownloadHistory(time.Now())) != 0 {
				t.Fatal("cancelled device job counted as a completion")
			}
		}
	}
}

func TestDownloadBooksFinishedTaskAppearsOnlyOnceAndDeleteIsScoped(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetQueue([]apitest.Download{{Manga: 1, Chapter: 1002, State: "FINISHED"}, {Manga: 3, Chapter: 3001, State: "QUEUED"}})
	h.connect()
	h.until("library ready", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("indexed finished chapter", func() bool {
		q := h.a.downloads
		return q != nil && q.loaded && q.books.byID[1] != nil
	})
	q := h.a.downloads
	for _, row := range q.listRows(1) {
		if row.state == backend.DownloadFinished {
			t.Fatal("one finished task appeared in both the queue and the collection")
		}
	}
	if !slices.Equal(q.ids(backend.DownloadFinished), []int{1002}) {
		t.Fatal("the display filter changed the raw queue")
	}
	h.click(joinNonEmpty(" · ", "虚构作品 1", zh.DownloadsChapterCount(1), zh.DownloadsNeedsServer()))
	label := zh.DownloadsItemAccessible("虚构作品 1", "第 2 话", zh.DownloadsNeedsServer())
	h.until("chapter", func() bool { _, ok := h.tt.Find(label); return ok })
	if err := h.tt.RightClick(label); err != nil {
		t.Fatal(err)
	}
	h.click(zh.DownloadsServerDelete())
	if len(h.fake.DownloadQueue()) != 2 {
		t.Fatal("file removed without confirmation")
	}
	h.tt.Advance(repeatClickTime)
	h.click(zh.DownloadsConfirmDelete(1))
	h.until("only selected file gone", func() bool { return q.books.byID[1] == nil && q.books.byID[2] != nil && !h.a.downloadBusy() })
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{3001}) {
		t.Fatal("unrelated queued task was modified")
	}
}
