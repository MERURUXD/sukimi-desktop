package app

import (
	"context"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type confirmationConn struct {
	inventoryConn
	request       backend.DownloadTask
	err           error
	unconditional bool
}

func (c *confirmationConn) DeleteCompletedDownload(_ context.Context, task backend.DownloadTask) (backend.Downloaded, error) {
	c.request = task
	return backend.Downloaded{}, c.err
}

func (c *confirmationConn) DeleteDownloads(context.Context, []int) ([]backend.Downloaded, error) {
	c.unconditional = true
	return nil, nil
}

func (c *confirmationConn) QueueDownloads(context.Context, []int, bool, backend.DownloadAccepted) (int, error) {
	return 0, nil
}

func TestDownloadConfirmTargetsOriginalFile(t *testing.T) {
	for _, tc := range []struct {
		task    string
		err     error
		message string
	}{
		{"first", backend.ErrDownloadChanged, zh.DownloadsChanged()},
		{"", backend.ErrNotSupported, zh.DownloadsDeleteRequiresUpdate()},
	} {
		t.Run(tc.message, func(t *testing.T) {
			c := &confirmationConn{err: tc.err}
			env := newPolicyTestEnv(t, c)
			a := env.a
			q := &downloads{}
			a.downloads = q
			row := backend.CompletedDownload{Manga: 2, Chapter: 2001, TaskID: tc.task, Retained: true}
			items := a.editionActions(q, savedEdition{CompletedDownload: row, server: true}, 0)
			del := items[len(items)-1]
			if del.confirm != a.messages().DownloadsConfirmDelete(1) {
				t.Fatal("missing confirmation for the server file")
			}
			del.do()
			if a.downloadBusy() || !del.armed() {
				t.Fatal("started deletion on the first click")
			}
			row.TaskID = "replacement"
			q.collection.byChapter = map[int]backend.CompletedDownload{row.Chapter: row}
			a.now = a.now.Add(repeatClickTime)
			del.do()
			env.waitUntil("confirmed request", func() bool { return !a.downloadBusy() })
			want := backend.DownloadTask{Chapter: row.Chapter, TaskID: tc.task}
			if c.unconditional || c.request != want || q.failed == nil || q.failed.confirmed == nil ||
				q.actionErr == nil || q.actionErr(zh) != tc.message || q.collection.byChapter[row.Chapter].TaskID != row.TaskID {
				t.Fatalf("request=%+v unconditional=%v failed=%+v error=%v", c.request, c.unconditional, q.failed, q.actionErr != nil)
			}
		})
	}
}

func TestDownloadUnconfirmedQueueCannotDeleteReplacement(t *testing.T) {
	c := &confirmationConn{}
	_, err := executeDownload(t.Context(), c, downloadCommand{kind: downloadDelete, ids: []int{2001}}, nil, nil)
	if err == nil || c.unconditional || c.request.Chapter != 0 {
		t.Fatalf("unconfirmed queue deletion: err=%v unconditional=%v request=%+v", err, c.unconditional, c.request)
	}
}

func TestDownloadNoReceiptNoSuccess(t *testing.T) {
	for _, kind := range []downloadKind{downloadEnqueue, downloadRetry} {
		c := &confirmationConn{}
		env := newPolicyTestEnv(t, c)
		st := receiptStore(t, t.TempDir())
		env.a.setOfflineState(&offlineState{store: st})
		env.a.runDownload(downloadCommand{kind: kind, ids: []int{123}})
		env.waitUntil("no task queued", func() bool { return !env.a.downloadBusy() })
		if got := env.a.downloads.notice.text(zh); got != zh.DownloadsNotQueued() || st.HasPendingDownloads() {
			t.Fatalf("kind=%v notice=%q pending=%v", kind, got, st.HasPendingDownloads())
		}
	}
}
