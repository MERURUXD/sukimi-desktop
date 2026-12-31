package app

import (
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
		attempts int32
	}{
		{"untried", false, 1},
		{"already failed on screen", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := offlineHarness(t)
			c := &missingDownloadCover{Conn: h.a.conn}
			a, d := h.a, h.a.detail
			act(func() {
				a.conn = c
				d.m.path, d.m.coverDisk, d.m.coverFailed = "/fixture/missing-cover", false, tc.failed
				a.saveOffline(d, []int{0, 1, 2})
			})()
			h.until("all three chapters saved", func() bool { return len(a.offStore().SavedChapterIDs()) == 3 && len(a.off.jobs) == 0 })
			if got := c.requests.Load(); got != tc.attempts {
				t.Fatalf("cover requests while copying one book: got %d want %d", got, tc.attempts)
			}
		})
	}
}
