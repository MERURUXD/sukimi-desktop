package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

type heldPageFetch struct {
	backend.Conn
	path    string
	calls   atomic.Int32
	started chan context.Context
	release chan struct{}
}

func (g *heldPageFetch) Fetch(ctx context.Context, path string) ([]byte, error) {
	if path == g.path && g.calls.Add(1) == 1 {
		g.started <- ctx
		<-g.release // Return a late error even when the transport was canceled.
		return nil, errors.New("obsolete page")
	}
	return g.Conn.Fetch(ctx, path)
}

func TestReaderJumpDiscardsSamePagePrefetch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 2, 3
	h.a.cfg.Reading, h.a.cfg.ReaderPreload = "ltr", preloadMax
	h.connect()
	h.until("library connected", func() bool { return h.tt.HasText("虚构作品 2") })
	target := apitest.ChapterID(2, 2)
	gate := &heldPageFetch{
		Conn: h.a.conn, path: fakeChapterPaths(target, 1)[0],
		started: make(chan context.Context, 1), release: make(chan struct{}),
	}
	release := releaseOnce(t, gate.release)
	h.a.conn = gate
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("first image of next chapter prefetched", func() bool { return len(gate.started) > 0 })
	old := <-gate.started
	r := h.a.reader
	h.click(zh.ReaderNextChapter())
	h.until("fresh first image", func() bool { return r.here().id == target && r.pages[0].image != nil })
	if old.Err() == nil {
		t.Error("discarded page table still owns a live fetch")
	}
	release()
	h.until("obsolete fetch returned", func() bool { return h.a.inflight.Load() == 0 })
	if p := r.pages[0]; p.err != nil || p.loading || p.image == nil || gate.calls.Load() != 2 {
		t.Fatalf("old fetch affected the replacement page: error=%v loading=%v calls=%d", p.err != nil, p.loading, gate.calls.Load())
	}
}

func TestReaderJumpBackCancelsSameChapterReload(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 2, 3
	h.a.cfg.Reading, h.a.cfg.ReaderPreload = "ltr", preloadMax
	h.connect()
	h.until("backend connected", func() bool { return h.a.conn != nil })
	watch := &cancelWatchConn{Conn: h.a.conn}
	h.a.conn = watch
	h.readChapter()
	r := h.a.reader
	first := r.here()
	h.until("second chapter appended", func() bool { return len(r.path) == 2 })
	started, canceled, release := watch.arm(first.id)
	defer releaseOnce(t, release)()
	h.post(act(h.a.reloadChapter))
	waitGate(t, h, started, "first chapter reload")
	h.post(act(func() { h.a.show(3) }))
	h.until("second chapter visible", func() bool { return r.here() != first })
	select {
	case <-canceled:
		t.Fatal("moving inside the same table canceled a valid reload")
	default:
	}
	h.click(zh.ReaderPreviousChapter())
	waitGate(t, h, canceled, "jump replaced the reload's original page table")
	h.until("fresh first chapter", func() bool { return r.here() == first && h.pagesSettled() && h.a.inflight.Load() == 0 })
	if r.activeReload != nil || r.notice != nil {
		t.Fatal("superseded reload left a loading state or error")
	}
}
