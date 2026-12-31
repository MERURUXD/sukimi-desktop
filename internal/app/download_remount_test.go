package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

type remountConn struct {
	inventoryConn
	skipped map[int]bool
}

func (c *remountConn) EnqueueUnreadTasks(_ context.Context, _ []int, skip map[int]bool, _ backend.DownloadAccepted) (int, error) {
	c.skipped = skip
	return 0, nil
}

// Seed an old embedded download on a real directory, wait for the
// disconnect to invalidate the index, then leave the Downloads screen.
func detachedDownloads(t *testing.T) (*policyTestEnv, *remountConn) {
	t.Helper()
	c := &remountConn{}
	c.pages = make(chan []backend.CompletedDownload)
	close(c.pages)
	e := newPolicyTestEnv(t, c)
	a := e.a
	root := filepath.Join(t.TempDir(), "selected")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	a.server, a.cfg.Server = connect.LocalAddr, "local"
	a.account = backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "test"}, 1)
	a.offlineRoot, a.cfg.OfflineDir = root, root
	st, err := a.offlineLocation().Open(a.account, a.cfg.Server)
	if err != nil {
		t.Fatal(err)
	}
	saveOfflineChapter(t, st, 2, "潮汐书店", 21)
	a.setOfflineState(&offlineState{store: st})
	if err := os.Rename(root, root+".away"); err != nil {
		t.Fatal(err)
	}
	if err := a.downloadLocationProbe()(); !errors.Is(err, offline.ErrLocationUnavailable) {
		t.Fatalf("expected disconnect: %v", err)
	}
	e.drain()
	if a.offStore() != nil || !errors.Is(a.offlineOpenErr, offline.ErrLocationUnavailable) {
		t.Fatal("old index still available")
	}
	return e, c
}

func TestEmbeddedDownloadRechecksLegacyFilesBeforeEnqueue(t *testing.T) {
	for _, tc := range []struct {
		name string
		cmd  downloadCommand
		want []int
	}{
		{"single", downloadCommand{kind: downloadEnqueue, ids: []int{21}}, nil},
		{"selection", downloadCommand{kind: downloadEnqueue, ids: []int{21, 22}, keep: []int{23}}, []int{22, 23}},
		{"unread", downloadCommand{kind: downloadUnread, ids: []int{2}}, nil},
		{"probe pending", downloadCommand{kind: downloadEnqueue, ids: []int{21}}, nil},
		{"remote", downloadCommand{kind: downloadEnqueue, ids: []int{21}}, []int{21}},
		{"still detached", downloadCommand{kind: downloadEnqueue, ids: []int{21}}, []int{21}},
		{"replacement", downloadCommand{kind: downloadEnqueue, ids: []int{21}}, []int{21}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, c := detachedDownloads(t)
			a := e.a
			root := a.offlineRoot
			switch tc.name {
			case "still detached":
			case "replacement":
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.Rename(root+".away", root); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "remote" {
				a.server = "https://example.invalid"
			}
			if tc.name == "probe pending" {
				a.reopenOffline(a.account, false)
			}
			a.runDownload(tc.cmd)
			if tc.name == "probe pending" {
				// No UI callback has been drained. The already running reopen
				// must be the only outstanding request, even after a second tap.
				a.runDownload(downloadCommand{kind: downloadEnqueue, ids: []int{24}})
				if !a.downloadHistoryBusy() || a.inflight.Load() != 1 {
					t.Fatal("submitted a second command or opened the store twice")
				}
				a.refreshDownloadCollection(a.downloads)
			}
			e.waitUntil("download check", func() bool { return !a.downloadBusy() && a.inflight.Load() == 0 })
			if tc.name == "probe pending" && (a.downloads.collection.again || a.downloads.collection.byChapter == nil) {
				t.Fatal("deduplication suppressed a deferred inventory refresh")
			}
			if !slices.Equal(c.kept, tc.want) || tc.cmd.kind == downloadUnread && !c.skipped[21] {
				t.Fatalf("queued %v, skipped %v", c.kept, c.skipped)
			}
			if tc.name == "still detached" || tc.name == "replacement" {
				if a.off != nil || !errors.Is(a.offlineOpenErr, offline.ErrLocationUnavailable) {
					t.Fatal("accepted an unavailable directory")
				}
			} else if tc.name != "remote" && !a.offlineHas(21) {
				t.Fatal("restored file still missing")
			}
		})
	}
}

func TestEmbeddedReadAheadRechecksLegacyFiles(t *testing.T) {
	e, c := detachedDownloads(t)
	a := e.a
	if err := os.Rename(a.offlineRoot+".away", a.offlineRoot); err != nil {
		t.Fatal(err)
	}
	a.setReadAheadCount(2)
	r := e.newSingleReader(2, []int{20, 21, 22, 23}, 0)
	a.dispatchReadAhead(r, r.cur, a.dlPolicy.readAhead.seq)
	e.waitUntil("read-ahead check", func() bool { return a.inflight.Load() == 0 })
	if got := c.getAheadCalls(); len(got) != 1 || !slices.Equal(got[0].chapters, []int{22}) {
		t.Fatalf("read-ahead included a legacy file or extended its window: %+v", got)
	}
}

func TestEmbeddedDownloadRemountDoesNotCrossSessions(t *testing.T) {
	for _, change := range []string{"account", "directory", "session"} {
		t.Run(change, func(t *testing.T) {
			e, c := detachedDownloads(t)
			a := e.a
			if err := os.Rename(a.offlineRoot+".away", a.offlineRoot); err != nil {
				t.Fatal(err)
			}
			a.runDownload(downloadCommand{kind: downloadEnqueue, ids: []int{22}})
			switch change {
			case "account":
				a.account = backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "test"}, 2)
			case "directory":
				a.offlineRoot = t.TempDir()
			case "session":
				a.resetSession()
			}
			e.waitUntil("old reopen", func() bool { return a.inflight.Load() == 0 })
			if len(c.kept) > 0 || a.off != nil || a.downloadBusy() || a.downloadJournal.reopening != nil {
				t.Fatal("stale reopen retained the old command or attached its files")
			}
		})
	}
}
