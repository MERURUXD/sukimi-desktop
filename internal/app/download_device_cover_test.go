package app

import (
	"bytes"
	"context"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type missingDownloadCover struct {
	backend.Conn
	requests atomic.Int32
}

func (c *missingDownloadCover) Fetch(ctx context.Context, path string) ([]byte, error) {
	if path == "/fixture/missing-cover" {
		c.requests.Add(1)
		return nil, backend.ErrUnavailable
	}
	return c.Conn.Fetch(ctx, path)
}

func TestDownloadDeviceUnavailableCover(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failed   bool
		pending  int
		attempts int32
	}{
		{"untried", false, 0, 1},
		{"already failed on screen", true, 0, 0},
		{"in flight on screen", false, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := offlineHarness(t)
			c := &missingDownloadCover{Conn: h.a.conn}
			a, d := h.a, h.a.detail
			act(func() {
				a.conn = c
				d.m.path, d.m.coverDisk, d.m.coverFailed = "/fixture/missing-cover", false, tc.failed
				d.m.coverPending = tc.pending
				a.saveOffline(d, []int{0, 1, 2})
			})()
			h.until("all three chapters saved", func() bool { return len(a.offStore().SavedChapterIDs()) == 3 && len(a.off.jobs) == 0 })
			if got := c.requests.Load(); got != tc.attempts {
				t.Fatalf("cover requests while copying one book: got %d want %d", got, tc.attempts)
			}
		})
	}
}

func TestDownloadDeviceCoverArrivesWhileQueued(t *testing.T) {
	h, id := offlineHarness(t, func(h *harness) { h.a.cacheRoot = t.TempDir() })
	a, d := h.a, h.a.detail
	c := &missingDownloadCover{Conn: a.conn}
	const path = "/fixture/missing-cover"
	act(func() {
		a.conn = c
		d.m.path, d.m.coverDisk, d.m.coverStamp, d.m.coverPending = path, true, "queued", 1
		a.off.full = true
		a.saveOffline(d, []int{d.indexOf(id)})
	})()
	if len(a.off.jobs) != 1 || a.off.running {
		t.Fatal("chapter did not wait in the queue")
	}
	data := pngBytes(t)
	if err := a.coverCache().Put(path, "queued", data); err != nil {
		t.Fatal(err)
	}
	act(func() { a.off.full = false; a.pumpOffline() })()
	h.until("chapter saved", func() bool { return a.offStore().Has(id) && len(a.off.jobs) == 0 })
	if got, err := a.offStore().Cover(d.m.id); err != nil || !bytes.Equal(got, data) || c.requests.Load() != 0 {
		t.Fatalf("thumbnail delivered in the meantime: cover=%d, err=%v, duplicate requests=%d", len(got), err, c.requests.Load())
	}
}
