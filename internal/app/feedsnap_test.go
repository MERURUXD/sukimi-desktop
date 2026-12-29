package app

import (
	"errors"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func feedSnapsSaved(h *harness) bool {
	var u updatesSnap
	var hs historySnap
	return h.a.snaps.Load(updatesSnapName, h.owner(), feedSnapVersion(backend.Suwayomi), &u) && len(u.Rows) > 0 &&
		h.a.snaps.Load(historySnapName, h.owner(), feedSnapVersion(backend.Suwayomi), &hs) && len(hs.Rows) > 0
}

// feedSnapHarness connects, visits Updates and History, then waits for both snapshots to save.
func feedSnapHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.useSnaps()
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 3, 5, 3
	h.fake.Now = testerNow(h.tt)
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavUpdates())
	h.until("updates list", func() bool { return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) > 0 })
	h.click(zh.NavHistory())
	h.until("history list", func() bool { return h.a.history != nil && !h.a.history.loading && len(h.a.history.rows) > 0 })
	h.until("snapshot saved", func() bool { return feedSnapsSaved(h) })
	return h
}

// On reconnect, Updates (including its sidebar badge) and History show previous results first and replace them when live data arrives.
func TestFeedSnapsShownUntilFreshArrives(t *testing.T) {
	h := feedSnapHarness(t)
	ups, reads := len(h.a.updates.rows), len(h.a.history.rows)
	since := h.a.cfg.NoticeSince
	releaseUpdates := h.fake.Hold("UpdatesFeed")
	defer releaseUpdates()
	releaseHistory := h.fake.Hold("History")
	defer releaseHistory()
	h.a.connect()
	h.until("Updates page showing the snapshot first", func() bool { return h.a.updates != nil && len(h.a.updates.rows) == ups })
	u := h.a.updates
	if !u.loading {
		t.Fatal("The Updates request stopped before fresh data arrived")
	}
	if n, _ := u.unread(); n == 0 {
		t.Fatal("The sidebar badge did not use the snapshot")
	}
	if h.a.cfg.NoticeSince != since {
		t.Fatal("Updates in the snapshot changed the notification baseline")
	}
	h.click(zh.NavHistory())
	h.until("History page showing the snapshot first", func() bool { return h.a.history != nil && len(h.a.history.rows) == reads })
	hs := h.a.history
	if !hs.loading {
		t.Fatal("The History request stopped before fresh data arrived")
	}
	h.settle()
	if !h.tt.HasText("虚构作品 1") {
		t.Fatalf("History from the snapshot was not listed: %q", h.tt.Texts())
	}
	snapRev, histRev := u.rev, hs.rev
	releaseUpdates()
	releaseHistory()
	h.until("latest version shown", func() bool {
		return !u.loading && u.rev > snapRev && !hs.loading && hs.rev > histRev
	})
}

func TestFeedSnapsDroppedOnSignOut(t *testing.T) {
	h := feedSnapHarness(t)
	h.a.signOut()
	var u updatesSnap
	var hs historySnap
	if h.a.snaps.Load(updatesSnapName, h.owner(), feedSnapVersion(backend.Suwayomi), &u) || h.a.snaps.Load(historySnapName, h.owner(), feedSnapVersion(backend.Suwayomi), &hs) {
		t.Fatal("Updates and History snapshots remained after sign-out")
	}
}

// A late snapshot cannot overwrite live data that arrived first.
func TestFeedSnapsNeverReplaceFresh(t *testing.T) {
	u := &updates{rows: []update{{id: 1}}, rev: 1}
	u.applySnap(updatesSnap{Rows: []updateSnap{{ID: 2}, {ID: 3}}})
	if len(u.rows) != 1 || u.rows[0].id != 1 {
		t.Fatal("A snapshot replaced fresh Updates data")
	}
	h := &history{rows: []read{{id: 1}}, rev: 1}
	h.applySnap(historySnap{Rows: []readSnap{{ID: 2}, {ID: 3}}})
	if len(h.rows) != 1 || h.rows[0].id != 1 {
		t.Fatal("A snapshot replaced fresh History data")
	}
}

// A snapshot can indicate a partial badge count, but never contains a live cursor.
func TestFeedSnapCannotAppendFirstPage(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	u := &updates{}
	hs := &history{}
	u.applySnap(updatesSnap{Rows: []updateSnap{{ID: 42}}, More: true})
	hs.applySnap(historySnap{Rows: []readSnap{{ID: 42}}, More: true})
	if n, partial := u.unread(); n != 1 || !partial {
		t.Fatalf("snapshot badge: %d, partial %v", n, partial)
	}
	now := testerNow(h.tt)
	offline := errors.New("offline")
	conn := &scriptedLoadConn{Conn: h.a.conn, updatesErr: offline, historyErr: offline,
		updatesPage1: fakeUpdatesPage(now, 42, 1, "updates-2"), historyPage1: fakeHistoryPage(now, 42, 1, "history-2"),
		updatesPage2: fakeUpdatesPage(now, 43, 1, ""), historyPage2: fakeHistoryPage(now, 43, 1, "")}
	h.a.conn = conn
	load := func(next bool) {
		h.a.loadUpdates(u, next, updatesPage)
		h.a.loadHistory(hs, next)
		h.until("requests settled", func() bool { return !u.loading && !hs.loading })
	}
	load(false)
	if u.err == nil || hs.err == nil {
		t.Fatal("missing refresh error")
	}
	conn.mu.Lock()
	conn.historyErr, conn.updatesErr = nil, nil
	conn.mu.Unlock()
	load(true)
	if len(u.rows) != 1 || len(hs.rows) != 1 || u.err == nil || hs.err == nil {
		t.Fatalf("pagination replaced refresh error or appended first page: updates %d, history %d", len(u.rows), len(hs.rows))
	}
	load(false)
	load(true)
	if _, more := u.unread(); len(u.rows) != 2 || len(hs.rows) != 2 || u.rows[1].id != 43 || hs.rows[1].id != 43 || more {
		t.Fatal("retry did not restore live pagination")
	}
}
