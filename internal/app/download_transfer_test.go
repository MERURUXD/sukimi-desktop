package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// Ordinary chapter requests still succeed after replacement. Only a
// request for the original task can distinguish it from today's file.
type transferConn struct {
	backend.Conn
	want              backend.DownloadTask
	phase             string
	checked, ordinary atomic.Int32
}

func (c *transferConn) ChapterPages(ctx context.Context, id int) ([]string, error) {
	c.ordinary.Add(1)
	return c.Conn.ChapterPages(ctx, id)
}
func (c *transferConn) CompletedDownloadPages(ctx context.Context, task backend.DownloadTask) (backend.DownloadPages, error) {
	if task != c.want {
		return backend.DownloadPages{}, backend.ErrIncomplete
	}
	if c.checked.Add(1) == 1 {
		switch c.phase {
		case "retry-volume":
			return backend.DownloadPages{}, backend.ErrDownloadsMissing
		case "retry-file":
			return backend.DownloadPages{Paths: []string{"/unreadable"}}, nil
		}
	}
	switch c.phase {
	case "queued", "reconnected", "upgraded":
		return backend.DownloadPages{}, backend.ErrDownloadChanged
	case "fetch":
		return backend.DownloadPages{Paths: []string{"/expired-receipt"}}, nil
	}
	pages, err := c.Conn.ChapterPages(ctx, task.Chapter)
	plan := backend.DownloadPages{Paths: pages}
	if c.phase == "commit" {
		plan.Confirm = func(context.Context) error { return backend.ErrDownloadChanged }
	}
	return plan, err
}
func (c *transferConn) Fetch(ctx context.Context, path string) ([]byte, error) {
	if path == "/unreadable" {
		return nil, backend.ErrDownloadUnreadable
	}
	if path == "/expired-receipt" {
		return nil, backend.ErrDownloadChanged
	}
	return c.Conn.Fetch(ctx, path)
}

func TestDownloadTransferKeepsOriginalReceipt(t *testing.T) {
	for _, phase := range []string{"queued", "reconnected", "upgraded", "fetch", "commit", "retry-volume", "retry-file", "unchanged"} {
		t.Run(phase, func(t *testing.T) {
			h, id := offlineHarness(t, func(h *harness) {
				h.fake.SetQueue([]apitest.Download{})
				h.fake.SetDownloaded(apitest.ChapterID(2, 3), true)
			})
			a, o := h.a, h.a.off
			task := backend.DownloadTask{Chapter: id, Manga: 2, TaskID: "original"}
			if phase == "upgraded" {
				task.TaskID = ""
			}
			c := &transferConn{Conn: a.conn, want: task, phase: phase}
			q := &downloads{}
			q.collection.byChapter = map[int]backend.CompletedDownload{id: {Chapter: id, Manga: 2, TaskID: task.TaskID}}
			h.post(func() {
				a.conn = c
				a.downloads = q
				o.full = true
				a.copyDownloadsToDevice(q, []backend.DownloadTask{task}, 0)
			})
			h.until("transfer waiting", func() bool { return o.hasQueued(id) && !o.running })
			h.post(func() {
				if phase == "reconnected" {
					a.parkOffline()
					a.setOfflineState(&offlineState{store: o.store})
					a.unparkOffline()
				}
				a.off.full = false
				a.pumpOffline()
			})
			h.until("transfer settled", func() bool { return !a.off.running && !a.off.full && len(a.off.jobs) == 0 })
			wantChecks := int32(1)
			saved := phase == "unchanged"
			if phase == "retry-volume" || phase == "retry-file" {
				if len(o.failed) != 1 || o.failed[0].transfer == nil || *o.failed[0].transfer != task || o.store.Has(id) || len(o.store.DownloadHistory(time.Now())) != 0 {
					t.Fatal("the failed transfer did not retain its original receipt for retry")
				}
				h.post(func() { o.enqueue(o.failed); a.pumpOffline() })
				h.until("storage available again", func() bool { return o.store.Has(id) && !o.running && len(o.failed) == 0 })
				saved = true
				wantChecks = 2
			}
			st := a.offStore()
			wantRecords := 0
			if saved {
				wantRecords = 1
			} else {
				h.until("a new choice is required", func() bool { return h.tt.HasText(zh.DownloadsChanged()) })
			}
			if got := st.DownloadHistory(time.Now()); c.checked.Load() != wantChecks || c.ordinary.Load() != 0 || len(a.off.failed) != 0 || st.Has(id) != saved || len(got) != wantRecords {
				t.Fatalf("checked=%d ordinary=%d retry=%d saved=%t history=%+v", c.checked.Load(), c.ordinary.Load(), len(a.off.failed), st.Has(id), got)
			}
		})
	}
}

func TestDownloadTransferAtQuota(t *testing.T) {
	for _, phase := range []string{"queued", "fetch", "commit", "unchanged"} {
		t.Run(phase, func(t *testing.T) {
			h, id := offlineHarness(t)
			st, ctx := h.a.offStore(), h.a.sessionCtx
			step := func(int, int) {}
			snap := offlineManga(h.a.detail)
			old := offlineJob{manga: 2, chapter: apitest.ChapterID(2, 1), snapshot: &snap}
			if err := storeChapter(ctx, h.a.gql(), nil, st, old, 1<<30, step); err != nil {
				t.Fatal(err)
			}
			quota := st.Usage()
			task := backend.DownloadTask{Manga: 2, Chapter: id, TaskID: "original"}
			c := &transferConn{Conn: h.a.conn, want: task, phase: phase}
			job := offlineJob{manga: 2, chapter: id, transfer: &task, snapshot: &snap}
			err := storeChapter(ctx, c, nil, st, job, quota, step)
			if phase == "unchanged" {
				if err != nil || !st.Has(id) || st.Has(old.chapter) || st.Usage() > quota {
					t.Fatalf("valid transfer: err=%v saved=%v usage=%d quota=%d", err, st.SavedChapterIDs(), st.Usage(), quota)
				}
			} else if !errors.Is(err, backend.ErrDownloadChanged) || !st.Has(old.chapter) || st.Has(id) {
				t.Fatalf("stale transfer: err=%v saved=%v", err, st.SavedChapterIDs())
			}
		})
	}
}
