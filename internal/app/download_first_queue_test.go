package app

import (
	"context"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestDownloadFirstQueueReconcilesReceipts(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		inventoryFirst, retry, cancel bool
	}{
		{name: "inventory_first", inventoryFirst: true},
		{name: "queue_first"},
		{name: "queue_recovered", retry: true},
		{name: "cancelled", inventoryFirst: true, cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			queue := make(chan error, 1)
			c := &inventoryConn{pages: make(chan []backend.CompletedDownload, 1)}
			c.downloadQueueF = func(ctx context.Context) (backend.DownloadQueue, error) {
				select {
				case err := <-queue:
					return backend.DownloadQueue{}, err
				case <-ctx.Done():
					return backend.DownloadQueue{}, ctx.Err()
				}
			}
			e := newPolicyTestEnv(t, c)
			a := e.a
			st := receiptStore(t, t.TempDir())
			a.setOfflineState(&offlineState{store: st})
			batch := time.Now().UnixNano()
			if err := st.StartDownloads(batch, []backend.DownloadTask{{Chapter: 11, TaskID: "original"}}); err != nil {
				t.Fatal(err)
			}

			// enterMain schedules a scan after the queue. Opening Downloads
			// immediately starts an independent read before that queue arrives.
			a.watchQueue()
			q := a.downloads
			q.collection.again = true
			a.loadLibraryDownloads()
			a.section = sectionDownload
			a.refreshDownloadCollection(q)
			a.section = sectionLib // No periodic inventory refresh to rescue a missed completion.
			if tc.inventoryFirst {
				c.pages <- nil
				e.waitUntil("initial inventory settled before queue", func() bool {
					return !q.collection.loading && a.inflight.Load() == 1
				})
			}
			if tc.retry {
				queue <- backend.ErrServer
				e.waitUntil("failed queue read", func() bool { return q.err != nil })
				a.loadDownloads()
			}
			close(queue)
			e.waitUntil("first empty queue", func() bool { return q.loaded })
			if !tc.inventoryFirst {
				// Its first page predates completion, even if the last page
				// arrives after the server has removed the task from the queue.
				c.pages <- nil
				e.waitUntil("initial inventory applied", func() bool { return q.collection.byChapter != nil })
			}
			e.waitUntil("initial journal write finished", func() bool {
				return a.inflight.Load() == 0 || q.collection.loading && a.inflight.Load() == 1
			})
			if !st.HasPendingDownloads() || !q.collection.loading {
				t.Fatalf("initial scan lost the receipt or skipped verification: pending=%t, scanning=%t", st.HasPendingDownloads(), q.collection.loading)
			}

			// A paginated scan can span multiple identical queue polls.
			for range 3 {
				a.loadDownloads()
				e.waitUntil("unchanged queue", func() bool { return !q.loading })
			}
			var files []backend.CompletedDownload
			if !tc.cancel {
				files = []backend.CompletedDownload{{Chapter: 11, Manga: 1, TaskID: "original"}}
			}
			c.pages <- files
			e.waitUntil("one verification scan", func() bool { return a.inflight.Load() == 0 })
			h := st.DownloadHistory(time.Now())
			if st.HasPendingDownloads() || len(h) != len(files) {
				t.Fatalf("unexpected settlement: pending=%t, history=%+v", st.HasPendingDownloads(), h)
			}
			if !tc.cancel && (h[0].Batch != batch || h[0].TaskID != "original") {
				t.Fatalf("completion lost its original receipt: %+v", h)
			}
			if len(a.toasts) != len(files) {
				t.Fatalf("got %d completion notices for %d completed files", len(a.toasts), len(files))
			}
			a.applyDownloads(q, backend.DownloadQueue{})
			if q.collection.loading {
				t.Fatal("idle poll restarted the inventory")
			}
		})
	}
}

func TestDownloadFirstQueueWithoutReceiptsKeepsInitialScan(t *testing.T) {
	c := &inventoryConn{pages: make(chan []backend.CompletedDownload, 1)}
	e := newPolicyTestEnv(t, c)
	a := e.a
	a.setOfflineState(&offlineState{store: receiptStore(t, t.TempDir())})
	a.loadLibraryDownloads()
	q := a.downloads
	a.applyDownloads(q, backend.DownloadQueue{})
	c.pages <- []backend.CompletedDownload{{Chapter: 11, Manga: 1}}
	e.waitUntil("single library scan", func() bool { return a.inflight.Load() == 0 })
	if q.collection.byChapter[11].Manga != 1 {
		t.Fatal("the first queue discarded the library inventory")
	}
}
