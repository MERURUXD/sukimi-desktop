package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func TestDownloadHistoryUnreadableIsNotEmpty(t *testing.T) {
	h, id := offlineHarness(t, func(h *harness) { h.fake.SetQueue([]apitest.Download{}) })
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.until("device save finished", func() bool { return !h.a.off.running && h.a.inflight.Load() == 0 })

	// Simulate a temporarily unreadable history at sign-in. The rest of
	// the account and the saved chapter must remain usable.
	root, acct := h.a.offlineRoot, h.a.account
	path := filepath.Join(offline.Dir(root, acct), "downloads.json")
	if err := os.Rename(path, path+".kept"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	st, err := offline.Open(root, acct, h.a.cfg.Server)
	if err != nil {
		t.Fatal(err)
	}
	h.a.setOfflineState(&offlineState{store: st})
	h.click(zh.NavDownloads())
	h.until("catalog loaded", func() bool {
		q := h.a.downloads
		return q != nil && q.loaded && q.collection.byChapter != nil && h.a.inflight.Load() == 0
	})
	h.click(zh.DownloadsAvailableOffline())
	h.until("still readable on this computer", func() bool { return h.a.offlineHas(id) && h.a.downloads.books.chapters == 1 })
	h.click(zh.DownloadsRecent())
	h.settle()
	if !h.tt.HasText(zh.DownloadsHistoryUnavailable()) || h.tt.HasText(zh.DownloadsNoHistory()) || h.tt.HasText(zh.DownloadsHistoryCount(0)) {
		t.Fatalf("unreadable history was reported as empty: %v", h.tt.Texts())
	}
	if err := os.Rename(path, path+".blocked"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".kept", path); err != nil {
		t.Fatal(err)
	}
	h.click(zh.CommonRetry())
	h.until("history restored without a new login", func() bool {
		return h.tt.HasText(zh.DownloadsHistoryCount(1)) && !h.tt.HasText(zh.DownloadsHistoryUnavailable()) && len(h.a.downloads.books.rows) == 1
	})
}

func TestDownloadLocalFiltersDoNotClaimStorageIsEmpty(t *testing.T) {
	h, _ := offlineHarness(t, func(h *harness) { h.fake.SetQueue([]apitest.Download{}) })
	h.a.setOfflineState(nil)
	h.a.offlineOpenErr = errors.New("unavailable storage")
	h.click(zh.NavDownloads())
	h.until("server catalog loaded", func() bool {
		q := h.a.downloads
		return q != nil && q.collection.byChapter != nil && len(q.books.rows) > 0 && h.a.inflight.Load() == 0
	})
	for _, tab := range []string{zh.DownloadsAvailableOffline(), zh.DownloadsRecent()} {
		h.click(tab)
		h.settle()
		if !h.tt.HasText(zh.OfflineStoreOpenFailed(offlineErrorText(zh, h.a.offlineOpenErr))) || h.tt.HasText(zh.DownloadsDeviceEmpty()) || h.tt.HasText(zh.DownloadsNoHistory()) {
			t.Fatalf("wrong empty state for %s: %v", tab, h.tt.Texts())
		}
	}
	h.click(zh.CommonRetry())
	h.until("storage recovered, history confirmed empty", func() bool {
		return h.a.offStore() != nil && h.a.offlineOpenErr == nil && h.tt.HasText(zh.DownloadsNoHistory())
	})
}

func TestDownloadServerReceiptWithoutLocalStorage(t *testing.T) {
	e := newPolicyTestEnv(t, &keepReceiptConn{taskID: "new"})
	e.a.setOfflineState(nil)
	e.a.runDownload(downloadCommand{kind: downloadEnqueue, ids: []int{7}})
	e.waitUntil("server accepted the chapter", func() bool { return !e.a.downloadBusy() })
	q := e.a.downloads
	want := joinNonEmpty(" · ", zh.DownloadsCommandEnqueueSuccess(), zh.DownloadsHistoryProblem())
	if got := q.notice.text(zh); got != want || q.failed != nil {
		t.Fatalf("notice=%q failed=%v", got, q.failed)
	}
}
