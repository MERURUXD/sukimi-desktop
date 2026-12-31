package app

import (
	"context"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Serve the real inventory fixture along with the missing-volume controls.
type volumeDownloadsConn struct{ *missingFilesConn }

func (c *volumeDownloadsConn) CompletedDownloads(ctx context.Context) ([]backend.CompletedDownload, error) {
	return c.Conn.(backend.DownloadCollection).CompletedDownloads(ctx)
}

func TestDownloadVolumeRecoveryRequiresFreshInventory(t *testing.T) {
	for _, mode := range []string{"forget", "another_client", "recheck"} {
		t.Run(mode, func(t *testing.T) {
			h, local := savedReaderHarness(t)
			a := h.a
			st := a.offStore()
			c := &volumeDownloadsConn{&missingFilesConn{Conn: a.conn}}
			a.conn = c
			const server = 1002
			h.fake.SetDownloaded(server, true)
			h.click(zh.NavDownloads())
			h.until("known server file", func() bool {
				q := a.downloads
				return q != nil && q.loaded && !q.collection.loading && q.books.byID[1] != nil && q.books.byID[2] != nil
			})
			q := a.downloads
			history := len(st.DownloadHistory(time.Now()))
			c.mu.Lock()
			c.missing = true
			c.mu.Unlock()
			h.fake.SetFailOperation("SavedChapters", true)
			act(a.loadDownloads)()
			h.until("drive missing", func() bool {
				return q.missing && q.collection.err != nil && !q.collection.loading && q.books.byID[1] == nil
			})
			if mode != "recheck" {
				h.fake.SetDownloaded(server, false)
			}
			switch mode {
			case "forget":
				act(func() { a.runDownload(downloadCommand{kind: downloadForget}) })()
			case "another_client":
				c.mu.Lock()
				c.missing = false
				c.mu.Unlock()
				act(a.loadDownloads)()
			case "recheck":
				c.mu.Lock()
				c.mounted = true
				c.mu.Unlock()
				act(func() { a.runDownload(downloadCommand{kind: downloadRecheck}) })()
			}
			h.until("queue resumed but inventory still unreachable", func() bool {
				return !q.missing && !q.loading && q.command == nil && !q.collection.loading && q.collection.err != nil
			})
			h.settle()
			for _, book := range a.libraryShelfManga() {
				if book.id == 1 && book.hasDownloads() {
					t.Fatal("unverified server chapter was counted on the shelf")
				}
			}
			if q.books.byID[1] != nil || a.serverFileAvailable(server) {
				t.Fatal("queue recovery alone restored a stale download")
			}
			if !st.Has(local) || q.books.byID[2] == nil || history == 0 || len(st.DownloadHistory(time.Now())) != history {
				t.Fatal("a volume change lost a device file or personal history")
			}
			h.fake.SetFailOperation("SavedChapters", false)
			act(func() { a.refreshDownloadCollection(q) })()
			h.until("fresh server files", func() bool {
				return q.collection.err == nil && !q.collection.loading && a.serverFileAvailable(server) && (q.books.byID[1] != nil) == (mode == "recheck")
			})
		})
	}
}
