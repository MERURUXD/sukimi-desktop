package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// Suwayomi accepts a retry by removing the failed task and submitting
// a fresh one. The first chapter was completed by the earlier action.
func TestDownloadRetrySplitsLegacyBatch(t *testing.T) {
	h := downloadHarness(t)
	q, st := h.a.downloads, h.a.offStore()
	batch := time.Now().Add(-time.Minute).UnixNano()
	if err := st.StartDownloads(batch, []backend.DownloadTask{{Chapter: 1001, Manga: 1}, {Chapter: 1002, Manga: 1}}); err != nil {
		t.Fatal(err)
	}
	h.fake.FinishDownload(1001, false)
	h.post(h.a.loadDownloads)
	h.until("first file complete, second failed", func() bool { return len(st.DownloadHistory(time.Now())) == 1 && q.counts()[backend.DownloadFailed] > 0 })
	h.click(zh.DownloadsRetryChapter("第 2 话"))
	h.until("submitted a replacement", func() bool { return h.fake.Requests("EnqueueDownloads") == 1 && q.command == nil })
	h.fake.FinishDownload(1002, false)
	h.post(h.a.loadDownloads)
	h.until("retry finished", func() bool { return len(st.DownloadHistory(time.Now())) == 2 })
	records := st.DownloadHistory(time.Now())
	if records[0].Chapter != 1001 || records[0].Batch != batch || records[1].Chapter != 1002 || records[1].Batch <= batch || st.HasPendingDownloads() {
		t.Fatalf("retry joined the previous action: %+v", records)
	}
}

func TestDownloadClearRetiresOnlyFinishedDeviceWrites(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(map[bool]string{false: "retry", true: "blocked"}[full], func(t *testing.T) {
			h, id := offlineHarness(t, func(h *harness) { h.fake.SetQueue([]apitest.Download{}) })
			o, st := h.a.off, h.a.offStore()
			path := filepath.Join(offline.Dir(h.a.offlineRoot, st.Owner()), "downloads.json")
			if err := os.MkdirAll(path, 0700); err != nil {
				t.Fatal(err)
			}
			h.post(func() { h.a.saveOffline(h.a.detail, []int{h.a.detail.indexOf(id)}) })
			h.until("first file present, history needs retry", func() bool { return !o.running && st.Has(id) && len(o.failed) == 1 })
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			next := apitest.ChapterID(2, 2)
			// Leave a genuine transfer behind the blocked history write.
			h.post(func() {
				if full {
					o.enqueue(o.failed)
					// The first chapter in that batch had already finished.
					o.batchDone = 1
				}
				o.full = true
				h.a.saveOffline(h.a.detail, []int{h.a.detail.indexOf(next)})
			})
			h.until("new file waiting", func() bool { return o.hasQueued(next) })
			// A separate completed activity makes Clear available.
			batch := time.Now().UnixNano()
			if err := st.StartDownloads(batch, backend.ChapterTasks([]int{9010})); err != nil {
				t.Fatal(err)
			}
			if _, err := st.SettleDownloads(batch, map[int]backend.CompletedDownload{9010: {Chapter: 9010, Manga: 9}}, nil, true); err != nil {
				t.Fatal(err)
			}
			before := h.fake.Requests("ChapterPages")
			h.post(h.a.clearDownloadHistory)
			h.until("history cleared", func() bool { return len(st.DownloadHistory(time.Now())) == 0 && h.a.inflight.Load() == 0 })
			if !st.Has(id) || len(o.failed) != 0 || !o.full || len(o.jobs) != 1 || o.hasQueued(id) || o.jobs[0].chapter != next || !o.hasQueued(next) {
				t.Fatalf("clear retained a history retry or changed the transfer: failed=%+v jobs=%+v", o.failed, o.jobs)
			}
			if o.batchDone != 0 {
				t.Fatalf("next transfer would inherit %d completions from a cleared batch", o.batchDone)
			}
			h.post(func() { o.full = false; h.a.pumpOffline() })
			h.until("only the later file recorded", func() bool { return !o.running && st.Has(next) })
			if got := st.DownloadHistory(time.Now()); len(got) != 1 || got[0].Chapter != next || h.fake.Requests("ChapterPages") != before+1 || !st.Has(id) {
				t.Fatalf("clear lost or resurrected a file: %+v", got)
			}
		})
	}
}

func TestDownloadFailedClearKeepsDeviceRetry(t *testing.T) {
	h, id := offlineHarness(t, func(h *harness) { h.fake.SetQueue([]apitest.Download{}) })
	o, st := h.a.off, h.a.offStore()
	batch := time.Now().UnixNano()
	if err := st.StartDownloads(batch, backend.ChapterTasks([]int{9010})); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleDownloads(batch, map[int]backend.CompletedDownload{9010: {Chapter: 9010, Manga: 9}}, nil, true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(offline.Dir(h.a.offlineRoot, st.Owner()), "downloads.json")
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	block := filepath.Join(path, "occupied")
	if err := os.WriteFile(block, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	h.post(func() { h.a.saveOffline(h.a.detail, []int{h.a.detail.indexOf(id)}) })
	h.until("device record needs retry", func() bool { return !o.running && st.Has(id) && len(o.failed) == 1 })
	started := false
	h.post(func() { h.a.clearDownloadHistory(); started = true })
	h.until("could not clear the original", func() bool { return started && h.a.inflight.Load() == 0 })
	if len(o.failed) != 1 || len(st.DownloadHistory(time.Now())) != 1 {
		t.Fatal("failed Clear discarded a record")
	}
	for _, file := range []string{block, path} {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(path+".saved", path); err != nil {
		t.Fatal(err)
	}
	before := h.fake.Requests("ChapterPages")
	h.post(func() { o.enqueue(o.failed); h.a.pumpOffline() })
	h.until("retry settled", func() bool { return !o.running && len(o.jobs)+len(o.failed) == 0 })
	if got := st.DownloadHistory(time.Now()); len(got) != 2 || got[0].Chapter != 9010 || got[1].Chapter != id || h.fake.Requests("ChapterPages") != before {
		t.Fatalf("retry lost a record or repeated the transfer: %+v", got)
	}
}
