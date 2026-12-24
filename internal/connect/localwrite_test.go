package connect

import (
	"context"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Only committed writes to synced data notify the host. Reads, failures and
// a cleared callback stay silent.
func TestLocalWriteNotifiesSyncedChanges(t *testing.T) {
	ctx := t.Context()
	d := NewDialer(t.TempDir())
	t.Cleanup(func() { d.StopLocal(context.Background()) })
	info, err := d.Probe(ctx, LocalAddr)
	if err != nil {
		t.Fatal(err)
	}
	c := d.Open(LocalAddr, info, &backend.MemoryTokens{}, nil)
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	var n atomic.Int32
	d.OnLocalWrite(func() { n.Add(1) })
	if _, err := c.Categories(ctx); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 0 {
		t.Fatal("read reported as a write")
	}
	if _, err := c.CreateCategory(ctx, "fictional", false); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 1 {
		t.Fatalf("category write notified %d times", n.Load())
	}
	if _, err := c.CreateCategory(ctx, "fictional", false); err == nil {
		t.Fatal("duplicate category accepted")
	}
	if n.Load() != 1 {
		t.Fatal("failed write reported")
	}
	d.OnLocalWrite(nil)
	if _, err := c.CreateCategory(ctx, "fictional 2", false); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 1 {
		t.Fatal("cleared callback still ran")
	}
}

// The caller must not see a synced write's result before the host hears of
// it, or a round that the result starts could miss the change.
func TestLocalWriteNotifiesBeforeResponse(t *testing.T) {
	ctx := t.Context()
	d := NewDialer(t.TempDir())
	t.Cleanup(func() { d.StopLocal(context.Background()) })
	info, err := d.Probe(ctx, LocalAddr)
	if err != nil {
		t.Fatal(err)
	}
	c := d.Open(LocalAddr, info, &backend.MemoryTokens{}, nil)
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	notified, release := make(chan struct{}), make(chan struct{})
	d.OnLocalWrite(func() {
		close(notified)
		<-release
	})
	done := make(chan error, 1)
	go func() { _, err := c.CreateCategory(ctx, "fictional", false); done <- err }()
	select {
	case <-notified:
	case err := <-done:
		close(release)
		t.Fatalf("write returned without notifying: %v", err)
	}
	early := false
	select {
	case err = <-done:
		early = true
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if !early {
		err = <-done
	}
	if err != nil {
		t.Fatal(err)
	}
	if early {
		t.Fatal("caller saw the result before the notification finished")
	}
}

func TestSyncedWriteRoutes(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		want         bool
	}{
		{"PATCH", "/api/v1/chapters/state", true},
		{"PUT", "/api/v1/library/7", true},
		{"POST", "/api/v1/library/works", true},
		{"DELETE", "/api/v1/categories/3", true},
		{"POST", "/api/v1/history/delete", true},
		{"POST", "/api/v1/manga/7/migrate", true},
		{"POST", "/api/v1/library/update", false},
		{"POST", "/api/v1/manga/summaries", false},
		{"POST", "/api/v1/chapters/of", false},
		{"GET", "/api/v1/library", false},
		{"POST", "/api/v1/reading/sessions", false},
	} {
		if got := syncedWrite(httptest.NewRequest(tc.method, tc.path, nil)); got != tc.want {
			t.Errorf("%s %s = %v", tc.method, tc.path, got)
		}
	}
}
