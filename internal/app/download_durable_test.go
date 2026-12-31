package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func TestDownloadDurableServerResumeAfterDelete(t *testing.T) {
	t.Run("pending", func(t *testing.T) { checkDeletedCopyResume(t, false, false) })
	t.Run("settled_during_listing", func(t *testing.T) { checkDeletedCopyResume(t, true, false) })
	t.Run("queue_before_inventory", func(t *testing.T) { checkDeletedCopyResume(t, true, true) })
}

func checkDeletedCopyResume(t *testing.T, settle, fromQueue bool) {
	t.Helper()
	h, id := savedReaderHarness(t)
	st := h.a.offStore()
	h.fake.SetDownloaded(id, true)
	h.fake.SetFailWrites(true)
	s := h.a.progress()
	s.Set(progress.Write{Manga: 2, Chapter: id, Page: 2})
	h.a.deleteOffline([]int{id})
	h.until("pending turn without a device file", func() bool {
		return !st.Has(id) && !s.Pending() && len(st.Pending()) == 1
	})
	h.fake.SetFailWrites(false)
	release := h.fake.Hold("MangaDetail")
	defer release()
	h.post(func() {
		h.a.downloads = &downloads{}
		if fromQueue {
			h.a.readDownload(h.a.downloads, &download{chapter: id, manga: 2, title: "虚构作品 2", state: backend.DownloadFinished})
			return
		}
		h.a.readSavedEdition(h.a.downloads, savedEdition{server: true, CompletedDownload: backend.CompletedDownload{
			Chapter: id, Manga: 2, Title: "虚构作品 2", Name: "第 3 话",
		}})
	})
	h.until("listing requested", func() bool { n, _ := h.fake.Held("MangaDetail"); return n == 1 })
	wantPending := 1
	if settle {
		// Model a successful replay after the server took the listing snapshot.
		if err := st.Settle(st.Pending()[0]); err != nil {
			t.Fatal(err)
		}
		wantPending = 0
	}
	release()
	h.until("server copy ready", func() bool { return h.a.reader != nil && len(h.a.reader.pages) == 4 })
	if r := h.a.reader; r.index != 2 || len(st.Pending()) != wantPending || st.Has(id) {
		t.Fatalf("server copy opened at %d, pending %+v, saved %v", r.index, st.Pending(), st.Has(id))
	}
}

func TestDownloadDurableCancelPendingCopy(t *testing.T) {
	h, id := offlineHarness(t, func(h *harness) {
		h.fake.SetQueue([]apitest.Download{})
		h.fake.SetDownloaded(apitest.ChapterID(2, 3), true)
	})
	o := h.a.off
	h.post(func() {
		o.running = true
		h.a.saveOffline(h.a.detail, []int{0})
		h.a.finishOfflineJob(o, o.jobs[0], storage.ErrNoSpace, false)
	})
	h.until("first save blocked", func() bool { return o.full && !o.running })
	h.click(zh.NavDownloads())
	h.until("blocked queue and server file", func() bool {
		q := h.a.downloads
		return q != nil && q.collection.byChapter[id].Chapter == id && h.tt.HasText(zh.DownloadsDeviceBlocked(1))
	})
	release := h.fake.Hold("MangaDetail")
	defer release()
	before := h.fake.Requests("ChapterPages")
	tasks := []backend.DownloadTask{{Chapter: id}}
	h.post(func() { h.a.copyDownloadsToDevice(h.a.downloads, tasks, 0) })
	h.until("copy waiting for listing", func() bool { n, _ := h.fake.Held("MangaDetail"); return n == 1 })
	h.click(zh.DownloadsDeviceCancel())
	h.until("queue cancelled", func() bool { return len(o.jobs) == 0 && !o.full })
	release()
	h.until("late listing delivered", func() bool { return h.a.inflight.Load() == 0 })
	if len(o.jobs) != 0 || o.store.Has(id) || h.fake.Requests("ChapterPages") != before {
		t.Fatal("a cancelled copy restarted when the stale listing arrived")
	}
	h.post(func() { h.a.copyDownloadsToDevice(h.a.downloads, tasks, 0) })
	h.until("new copy accepted", func() bool { return h.allSaved([]int{id}) })
}

func TestDownloadDurableRetryHistoryOnly(t *testing.T) {
	for _, mode := range []string{"saved", "removed", "disk_full"} {
		t.Run(mode, func(t *testing.T) { checkDeviceHistoryRetry(t, mode) })
	}
}

func checkDeviceHistoryRetry(t *testing.T, mode string) {
	t.Helper()
	h, id := offlineHarness(t, func(h *harness) { h.fake.SetQueue([]apitest.Download{}) })
	o := h.a.off
	path := filepath.Join(offline.Dir(h.a.offlineRoot, o.store.Owner()), "downloads.json")
	// Block only the atomic history replacement. Pages and manifest can commit.
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	h.post(func() { h.a.saveOffline(h.a.detail, []int{h.a.detail.indexOf(id)}) })
	h.until("file saved despite history failure", func() bool { return !o.running && o.store.Has(id) })
	if len(o.failed) != 1 || len(o.store.DownloadHistory(time.Now())) != 0 {
		t.Fatalf("expected one retryable completion, got %+v", o.failed)
	}
	batch := o.failed[0].batch
	wantRequests := h.fake.Requests("ChapterPages")
	next := apitest.ChapterID(2, 2)
	wantRecords := 1
	if mode == "disk_full" {
		wantRequests++
		wantRecords++
		// Only the history retry runs out of space. A later file must
		// wait behind it, then transfer once under its own batch.
		h.post(func() {
			o.running = true
			o.enqueue(o.failed)
			h.a.saveOffline(h.a.detail, []int{h.a.detail.indexOf(next)})
			h.a.finishOfflineJob(o, o.jobs[0], storage.ErrNoSpace, false)
		})
		h.until("history retry blocked", func() bool { return o.full && !o.running })
		if len(o.jobs) != 2 || o.jobs[0].chapter != id || o.jobs[1].chapter != next || o.store.Has(next) {
			t.Fatalf("space failure reordered the queue: %+v", o.jobs)
		}
	}
	h.click(zh.NavDownloads())
	action := zh.CommonRetry()
	if mode == "disk_full" {
		action = zh.DownloadsDeviceResume()
	}
	h.until("history failure shown", func() bool {
		_, ok := h.tt.Find(action)
		return ok && h.shownText(zh.DownloadsHistoryProblem()) != ""
	})
	if h.tt.HasText(zh.DownloadsDeviceFailed(1)) {
		t.Fatal("a committed file was reported as a failed download")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if mode == "removed" {
		wantRecords = 0
		h.post(func() { h.a.deleteOffline([]int{id}) })
		h.until("file removed before history retry", func() bool { return !o.store.Has(id) })
	}
	h.click(action)
	h.until("history retry settled", func() bool { return len(o.failed)+len(o.jobs) == 0 && !o.running })
	records := o.store.DownloadHistory(time.Now())
	if len(records) != wantRecords || h.fake.Requests("ChapterPages") != wantRequests {
		t.Fatalf("unexpected transfer or history count: requests %d, records %+v", h.fake.Requests("ChapterPages"), records)
	}
	if mode == "disk_full" && (!o.store.Has(next) || records[1].Chapter != next || records[1].Batch == batch) {
		t.Fatalf("resuming lost the following batch: %+v", records)
	}
	if mode == "removed" {
		if o.store.Has(id) {
			t.Fatal("retrying the history recreated a deleted file")
		}
	} else if !o.store.Has(id) || records[0].Batch != batch || records[0].Chapter != id {
		t.Fatalf("retry lost the original batch: %+v", records)
	}
}

func TestDownloadDurableReconnectAfterCommit(t *testing.T) {
	h, id := offlineHarness(t)
	o := h.a.off
	o.running = true
	h.a.saveOffline(h.a.detail, []int{h.a.detail.indexOf(id)})
	batch := o.jobs[0].batch
	// Pause at the boundary between committing the file and recording it.
	saveOfflineChapter(t, o.store, 2, "虚构作品 2", id)
	before := h.fake.Requests("ChapterPages")
	h.a.parkOffline()
	st, err := offline.Open(h.a.offlineRoot, o.store.Owner(), h.url)
	if err != nil {
		t.Fatal(err)
	}
	h.post(func() {
		h.a.setOfflineState(&offlineState{store: st})
		h.a.unparkOffline()
	})
	h.until("recovered queue drained", func() bool { return h.a.off != o && h.allSaved([]int{id}) })
	records := st.DownloadHistory(time.Now())
	if len(records) != 1 || records[0].Batch != batch || records[0].Chapter != id || h.fake.Requests("ChapterPages") != before {
		t.Fatalf("reconnect must finish the journal only: %+v", records)
	}
}

func TestDownloadDurableFailureSurvivesMove(t *testing.T) {
	t.Run("moved", func(t *testing.T) { checkFailedCopyAfterMove(t, false) })
	t.Run("failed", func(t *testing.T) { checkFailedCopyAfterMove(t, true) })
}

func checkFailedCopyAfterMove(t *testing.T, fail bool) {
	t.Helper()
	h, id := offlineHarness(t, func(h *harness) { h.fake.SetQueue([]apitest.Download{}) })
	o := h.a.off
	h.fake.SetFailOperation("ChapterPages", true)
	h.post(func() { h.a.saveOffline(h.a.detail, []int{h.a.detail.indexOf(id)}) })
	h.until("failed job", func() bool { return !o.running && len(o.failed) == 1 })
	batch := o.failed[0].batch
	to := t.TempDir()
	wantRoot := to
	if fail {
		wantRoot = h.a.offlineRoot
		setForTest(t, &moveOfflineRoot, func(string, string) (func() (func() error, error), string, error) {
			return nil, "", offline.ErrMoveTargetOccupied
		})
	}
	h.post(func() { h.a.startOfflineMove(to) })
	h.until("store reopened", func() bool { return !h.a.offlineMoving && h.a.off != nil && h.a.off != o })
	if h.a.offlineRoot != wantRoot || len(h.a.off.failed) != 1 || h.a.off.failed[0].chapter != id || h.a.off.failed[0].batch != batch {
		t.Fatalf("move discarded or changed a retry: %+v", h.a.off.failed)
	}
	h.fake.SetFailOperation("ChapterPages", false)
	h.click(zh.NavDownloads())
	h.until("retry available after move", func() bool { return h.tt.HasText(zh.DownloadsDeviceFailed(1)) })
	h.click(zh.CommonRetry())
	h.until("retry saved at destination", func() bool { return h.allSaved([]int{id}) })
	if records := h.a.off.store.DownloadHistory(time.Now()); len(records) != 1 || records[0].Batch != batch {
		t.Fatalf("retry lost its original batch: %+v", records)
	}
}
