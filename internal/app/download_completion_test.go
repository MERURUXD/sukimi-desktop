package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// Completing on the server and accepting the toast action is one download.
// Clearing that activity never deletes a file or triggers another download.
func TestDownloadCompletionOfferKeepsOneBatchAndClearsOnlyHistory(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 4
	h.fake.SetQueue([]apitest.Download{})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("inventory", func() bool { return h.a.downloads != nil && h.a.downloads.collection.byChapter != nil })
	q, st := h.a.downloads, h.a.offStore()
	act(func() { h.a.runDownload(downloadCommand{kind: downloadEnqueue, ids: []int{1001, 1002}}) })()
	h.until("accepted", func() bool { return q.command == nil && q.pending() == 2 && !q.collection.loading })
	h.fake.FinishDownload(1001, false)
	act(h.a.loadDownloads)()
	h.until("first chapter", func() bool { return len(st.DownloadHistory(time.Now())) == 1 && !q.collection.loading })
	if h.tt.HasText(zh.DetailSaveLocally()) {
		t.Fatal("offered an incomplete batch")
	}
	h.fake.FinishDownload(1002, false)
	act(h.a.loadDownloads)()
	h.until("completed", func() bool {
		return h.tt.HasText(zh.DownloadsConfirmedCount(2)) && h.tt.HasText(zh.DetailSaveLocally())
	})
	h.click(zh.DetailSaveLocally())
	h.until("both files committed", func() bool { return st.Has(1001) && st.Has(1002) && h.a.inflight.Load() == 0 })
	h.click(zh.DownloadsRecent())
	h.until("one row", func() bool { return len(q.books.rows) == 1 && len(q.books.rows[0].chapters) == 2 })
	if got := st.DownloadHistory(time.Now()); len(got) != 2 || got[0].Batch != got[1].Batch {
		t.Fatalf("duplicate activity after offline download: %+v", got)
	}
	for _, ch := range q.books.rows[0].chapters {
		if len(ch.versions) != 1 || !ch.versions[0].server || !ch.versions[0].device {
			t.Fatalf("locations were not refreshed: %+v", ch)
		}
	}
	h.click(zh.DownloadsHistoryClear())
	h.settle()
	h.click(zh.CommonClear())
	h.until("cleared history", func() bool { return len(st.DownloadHistory(time.Now())) == 0 && len(q.books.rows) == 0 })
	for _, id := range []int{1001, 1002} {
		if !st.Has(id) || q.collection.byChapter[id].Chapter != id {
			t.Fatalf("clear removed chapter %d", id)
		}
	}
}
