package app

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func receiptStore(t *testing.T, root string) *offline.Store {
	t.Helper()
	owner := backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "test"}, 1)
	st, err := offline.Open(root, owner, "local")
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestDownloadReceiptsSurviveInterruptedCommand(t *testing.T) {
	ids := make([]int, 2*api.MaxBatch+1)
	for i := range ids {
		ids[i] = i + 1
	}
	for name, cmd := range map[string]downloadCommand{
		"selected": {kind: downloadEnqueue, ids: ids},
		"retry":    {kind: downloadRetry, ids: ids},
		"unread":   {kind: downloadUnread, ids: []int{1}},
		"mixed":    {kind: downloadUnread, ids: []int{1}, works: []int{2}},
	} {
		t.Run(name, func(t *testing.T) {
			var stop func()
			want := []backend.DownloadTask{{Chapter: 1, TaskID: "1"}, {Chapter: api.MaxBatch + 1, TaskID: itoa(api.MaxBatch + 1)}}
			if len(cmd.works) != 0 {
				want = want[:1]
			}
			accepted := map[int]backend.CompletedDownload{}
			conn := shiki.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				enc := json.NewEncoder(w)
				switch r.Method + " " + r.URL.Path {
				case "GET /api/v1/info":
					enc.Encode(api.ServerInfo{Name: shiki.Name, APILevel: 29, InstanceID: "test"})
					return
				case "POST /api/v1/chapters/of":
					// Keep all three chunks. Encoding and parsing 20,001
					// unused timestamps can outlast the command under -race.
					n := len(ids)
					if len(cmd.works) != 0 {
						n = 1
					}
					rows := make([]struct {
						ID      int `json:"id"`
						MangaID int `json:"mangaId"`
					}, n)
					for i := range rows {
						rows[i].ID, rows[i].MangaID = n-i, 1
					}
					enc.Encode(rows)
					return
				case "POST /api/v1/downloads/keep", "POST /api/v1/downloads":
					if len(accepted) < len(want) {
						id := want[len(accepted)].Chapter
						accepted[id] = backend.CompletedDownload{Chapter: id, TaskID: itoa(id)}
						enc.Encode(api.DownloadEnqueued{Queued: 1, Tasks: []api.DownloadTask{{ChapterID: int64(id), TaskID: itoa(id)}}})
						return
					}
				}
				// Quit during the next chunk or the multi-source lookup.
				stop()
				w.WriteHeader(http.StatusInternalServerError)
			}))
			e := newPolicyTestEnv(t, conn)
			root := t.TempDir()
			e.a.setOfflineState(&offlineState{store: receiptStore(t, root)})
			stop = e.a.stopSession
			e.a.runDownload(cmd)
			e.waitUntil("interrupted download", func() bool { return e.a.inflight.Load() == 0 })
			if len(accepted) != len(want) || e.a.sessionCtx.Err() == nil {
				t.Fatal("did not interrupt after the expected receipts")
			}
			st := receiptStore(t, root)
			done, err := st.SettleDownloads(time.Now().UnixNano(), accepted, nil, false)
			if err != nil || len(done) != 1 || !slices.Equal(done[0].Tasks, want) || st.HasPendingDownloads() {
				t.Fatalf("after restart: done=%v pending=%v err=%v", done, st.HasPendingDownloads(), err)
			}
		})
	}
}

type keepReceiptConn struct {
	inventoryConn
	taskID string
}

func (c *keepReceiptConn) QueueDownloads(_ context.Context, ids []int, _ bool, accepted backend.DownloadAccepted) (int, error) {
	accepted([]backend.DownloadTask{{Chapter: ids[0], TaskID: c.taskID}})
	return 1, nil
}

func TestDownloadKeepUsesActualReceipt(t *testing.T) {
	for _, tc := range []struct{ id, notice string }{
		{"", zh.DownloadsKept()},
		{"replacement", zh.DownloadsCommandEnqueueSuccess()},
	} {
		t.Run(tc.notice, func(t *testing.T) {
			e := newPolicyTestEnv(t, &keepReceiptConn{taskID: tc.id})
			st := receiptStore(t, t.TempDir())
			e.a.setOfflineState(&offlineState{store: st})
			e.a.runDownload(downloadCommand{kind: downloadEnqueue, keep: []int{1}})
			e.waitUntil("keep response", func() bool { return !e.a.downloadBusy() })
			if got := e.a.downloads.notice.text(zh); got != tc.notice || st.HasPendingDownloads() != (tc.id != "") {
				t.Fatalf("task %q: notice=%q pending=%v", tc.id, got, st.HasPendingDownloads())
			}
		})
	}
}

func TestDownloadServerReceiptWriteFailure(t *testing.T) {
	e := newPolicyTestEnv(t, &keepReceiptConn{taskID: "new"})
	root := t.TempDir()
	st := receiptStore(t, root)
	e.a.setOfflineState(&offlineState{store: st})
	if err := os.MkdirAll(filepath.Join(offline.Dir(root, st.Owner()), "downloads.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.a.runDownload(downloadCommand{kind: downloadEnqueue, ids: []int{7}})
	e.waitUntil("receipt write failed", func() bool { return !e.a.downloadBusy() })
	q := e.a.downloads
	want := joinNonEmpty(" · ", zh.DownloadsCommandEnqueueSuccess(), zh.DownloadsHistoryProblem())
	if got := q.notice.text(zh); got != want || q.failed != nil || st.HasPendingDownloads() {
		t.Fatalf("notice=%q failed=%v pending=%v", got, q.failed, st.HasPendingDownloads())
	}
}

func TestDownloadSelectionPreservesLegacyBookAcrossRestart(t *testing.T) {
	root := t.TempDir()
	conn := &keepReceiptConn{}
	e := newPolicyTestEnv(t, conn)
	e.a.setOfflineState(&offlineState{store: receiptStore(t, root)})
	d := &detail{m: &manga{id: 77, title: "Outside the library"}, chapters: []chapter{{id: 123}}}
	e.a.downloadSelection([]chapterLoc{{d, 0}, {d, 0}}, nil)
	e.waitUntil("user submission", func() bool { return !e.a.downloadBusy() })
	st := receiptStore(t, root)
	if !st.DownloadMangaIDs(time.Now())[77] || !st.HasPendingDownloads() {
		t.Fatal("could not locate the submitted chapter after restarting with an empty library")
	}
}
