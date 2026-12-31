package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type moveReceiptConn struct {
	fakeDownloadPolicyConn
	beforeReply func()
	running     []bool
}

func (c *moveReceiptConn) QueueDownloads(_ context.Context, ids []int, _ bool, accepted backend.DownloadAccepted) (int, error) {
	c.beforeReply()
	accepted([]backend.DownloadTask{{Chapter: ids[0], TaskID: "new"}})
	return 1, nil
}

func (c *moveReceiptConn) EnqueueUnreadTasks(ctx context.Context, _ []int, _ map[int]bool, accepted backend.DownloadAccepted) (int, error) {
	return c.QueueDownloads(ctx, []int{7}, false, accepted)
}

func (c *moveReceiptConn) DequeueDownloads(context.Context, []int) error {
	c.beforeReply()
	return nil
}

func (c *moveReceiptConn) CompletedDownloads(context.Context) ([]backend.CompletedDownload, error) {
	return []backend.CompletedDownload{{Manga: 1, Chapter: 7, TaskID: "new"}}, nil
}

func (c *moveReceiptConn) SetDownloading(_ context.Context, running bool) error {
	c.running = append(c.running, running)
	return nil
}

func newMoveReceiptApp(t *testing.T, c *moveReceiptConn) (*app, chan func()) {
	t.Helper()
	root := t.TempDir()
	st := receiptStore(t, root)
	posted := make(chan func(), 16)
	a := &app{
		cfg:         &config{Server: "local", OfflineDir: root},
		conn:        c,
		account:     st.Owner(),
		offlineRoot: root,
		post:        func(fn func()) { posted <- fn },
	}
	a.resetSession()
	a.setOfflineState(&offlineState{store: st})
	t.Cleanup(func() {
		a.stopSession()
		runPosts(t, posted, "download workers", func() bool { return a.inflight.Load() == 0 })
	})
	return a, posted
}

func TestDownloadMoveWaitsForReceipts(t *testing.T) {
	for _, tc := range []struct {
		name        string
		cmd         downloadCommand
		pickerFirst bool
	}{
		{"enqueue", downloadCommand{kind: downloadEnqueue, ids: []int{7}}, false},
		{"retry", downloadCommand{kind: downloadRetry, ids: []int{7}}, true},
		{"unread", downloadCommand{kind: downloadUnread, ids: []int{1}}, false},
		{"keep", downloadCommand{kind: downloadEnqueue, keep: []int{7}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			to := t.TempDir()
			c := &moveReceiptConn{}
			a, posted := newMoveReceiptApp(t, c)
			st := a.offStore()
			if tc.cmd.kind == downloadRetry {
				if err := st.StartDownloads(time.Now().UnixNano(), []backend.DownloadTask{{Chapter: 7, TaskID: "old"}}); err != nil {
					t.Fatal(err)
				}
			}
			started, opened := make(chan struct{}), make(chan struct{})
			reply, releaseReply := newReleaseGate(t)
			pick, releasePicker := newReleaseGate(t)
			c.beforeReply = func() { close(started); <-reply }
			a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) {
				close(opened)
				<-pick
				return []string{to}, nil
			}
			if tc.pickerFirst {
				if err := a.pickOfflineDir(); err != nil {
					t.Fatal(err)
				}
				waitSignal(t, opened, "open picker")
			}
			a.runDownload(tc.cmd)
			waitSignal(t, started, "server request")
			if !tc.pickerFirst {
				tt := newTester(a.offlineSettings)
				if button, ok := tt.AccessByRole(ui.RoleButton, zh.SettingsOfflineChange()); !ok || !button.Disabled {
					t.Error("change location should be disabled while waiting for the server")
				}
				if err := a.pickOfflineDir(); err != nil {
					t.Fatal(err)
				}
				if a.offlinePicking {
					t.Error("opened the picker while waiting for the server")
				}
			}
			releasePicker()
			runPosts(t, posted, "picker result", func() bool { return !a.offlinePicking })
			if tc.pickerFirst && (len(a.toasts) != 1 || a.toasts[0].Title != zh.MigrationDownloadBusy()) {
				t.Errorf("missing explanation for blocked move: %+v", a.toasts)
			}
			if a.offStore() != st || a.offlineMoving {
				t.Error("detached the store before the server replied")
			}
			releaseReply()
			runPosts(t, posted, "receipt and inventory", func() bool { return a.inflight.Load() == 0 })
			if got := st.DownloadHistory(time.Now()); len(got) != 1 || got[0].TaskID != "new" {
				t.Fatalf("accepted request missing from the original store: %+v", got)
			}
			a.startOfflineMove(to)
			runPosts(t, posted, "move after command", func() bool { return a.inflight.Load() == 0 })
			if a.offlineRoot != to || a.offStore() == nil || a.offStore().Owner() != st.Owner() {
				t.Fatal("could not move the account after the command finished")
			}
			q := a.downloads
			q.tab = downloadRecent
			a.rebuildDownloadBooks(q)
			if len(q.books.rows) != 1 || q.books.chapters != 1 {
				t.Fatalf("expected one recent download after move, got %d", q.books.chapters)
			}
			if got := q.books.rows[0].chapters[0].preferred(); got.Chapter != 7 || got.TaskID != "new" || !got.server {
				t.Fatalf("wrong recent download after move: %+v", got)
			}
		})
	}
}

func TestDownloadMoveIgnoresLateSessionReceipt(t *testing.T) {
	to := t.TempDir()
	c := &moveReceiptConn{}
	a, posted := newMoveReceiptApp(t, c)
	old := a.offStore()
	started := make(chan struct{})
	reply, release := newReleaseGate(t)
	c.beforeReply = func() { close(started); <-reply }
	a.runDownload(downloadCommand{kind: downloadEnqueue, ids: []int{7}})
	waitSignal(t, started, "old session request")

	a.resetSession()
	a.account = backend.AccountOf(old.Owner().Instance, 2)
	other, err := offline.Open(a.offlineRoot, a.account, a.cfg.Server)
	if err != nil {
		t.Fatal(err)
	}
	a.setOfflineState(&offlineState{store: other})
	a.startOfflineMove(to)
	runPosts(t, posted, "new account move", func() bool { return a.inflight.Load() == 1 })
	if a.offlineRoot != to || a.offStore() == nil || a.offStore().Owner() != a.account {
		t.Fatal("old request blocked the new account's move")
	}
	release()
	runPosts(t, posted, "late receipt", func() bool { return a.inflight.Load() == 0 })
	for _, st := range []*offline.Store{old, other, a.offStore(), receiptStore(t, to)} {
		if st.HasPendingDownloads() || len(st.DownloadHistory(time.Now())) != 0 {
			t.Fatal("late receipt escaped its cancelled session")
		}
	}
}

func TestDownloadMoveBlocksHistoryCommandsUntilReattached(t *testing.T) {
	to := t.TempDir()
	requests := 0
	c := &moveReceiptConn{beforeReply: func() { requests++ }}
	a, posted := newMoveReceiptApp(t, c)
	a.runDownload(downloadCommand{kind: downloadStop})
	paused := waitPosted(t, posted)
	a.startOfflineMove(to)
	paused()
	checkBlocked := func(kind downloadKind) {
		t.Helper()
		before := len(a.toasts)
		a.runDownload(downloadCommand{kind: kind, ids: []int{7}})
		if a.downloadBusy() || len(a.toasts) != before+1 || a.toasts[before].Title != zh.OfflineMoving() {
			t.Fatalf("command %v not refused during move: %+v", kind, a.toasts)
		}
	}
	for _, kind := range []downloadKind{downloadEnqueue, downloadUnread, downloadRetry, downloadRemove} {
		checkBlocked(kind)
	}
	moved := waitPosted(t, posted)
	a.runDownload(downloadCommand{kind: downloadStart})
	runPosts(t, posted, "resume during move", func() bool { return !a.downloadBusy() })
	if !slices.Equal(c.running, []bool{false, true}) {
		t.Errorf("pause and resume during move: %v", c.running)
	}
	moved()
	checkBlocked(downloadRetry)
	runPosts(t, posted, "reopen", func() bool { return a.inflight.Load() == 0 })
	a.runDownload(downloadCommand{kind: downloadEnqueue, ids: []int{7}})
	runPosts(t, posted, "download at destination", func() bool { return a.inflight.Load() == 0 })
	if requests != 1 {
		t.Fatalf("expected only the post-move submission, got %d requests", requests)
	}
	if got := receiptStore(t, to).DownloadHistory(time.Now()); len(got) != 1 || got[0].TaskID != "new" {
		t.Fatalf("recent downloads at destination: %+v", got)
	}
}
