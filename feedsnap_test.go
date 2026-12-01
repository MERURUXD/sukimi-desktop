package main

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func feedSnapsSaved(h *harness) bool {
	var u updatesSnap
	var hs historySnap
	return h.a.snaps.Load(updatesSnapName, h.url, feedSnapVersion(backend.Suwayomi), &u) && len(u.Rows) > 0 &&
		h.a.snaps.Load(historySnapName, h.url, feedSnapVersion(backend.Suwayomi), &hs) && len(hs.Rows) > 0
}

// feedSnapHarness 连上一次、看过更新页和历史页，等两份快照存好。
func feedSnapHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.useSnaps()
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 3, 5, 3
	h.fake.Now = h.tt.Now()
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavUpdates())
	h.until("更新列表", func() bool { return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) > 0 })
	h.click(zh.NavHistory())
	h.until("历史列表", func() bool { return h.a.history != nil && !h.a.history.loading && len(h.a.history.rows) > 0 })
	h.until("快照存好", func() bool { return feedSnapsSaved(h) })
	return h
}

// 重新连上时更新页（连同侧栏角标）和历史页先按上次的列出，最新的到了替换。
func TestFeedSnapsShownUntilFreshArrives(t *testing.T) {
	h := feedSnapHarness(t)
	ups, reads := len(h.a.updates.rows), len(h.a.history.rows)
	since := h.a.cfg.NoticeSince
	releaseUpdates := h.fake.Hold("UpdatesFeed")
	defer releaseUpdates()
	releaseHistory := h.fake.Hold("History")
	defer releaseHistory()
	h.a.connect()
	h.until("更新页先按快照", func() bool { return h.a.updates != nil && len(h.a.updates.rows) == ups })
	u := h.a.updates
	if !u.loading {
		t.Fatal("最新的更新还没到就不在取了")
	}
	if n, _ := u.unread(); n == 0 {
		t.Fatal("侧栏角标没按快照算")
	}
	if h.a.cfg.NoticeSince != since {
		t.Fatal("快照里的更新动了提醒基线")
	}
	h.click(zh.NavHistory())
	h.until("历史页先按快照", func() bool { return h.a.history != nil && len(h.a.history.rows) == reads })
	hs := h.a.history
	if !hs.loading || hs.user == nil {
		t.Fatalf("历史快照：loading=%t 账号=%v", hs.loading, hs.user)
	}
	h.settle()
	if !h.tt.HasText("虚构作品 1") {
		t.Fatalf("快照里的历史没列出来：%q", h.tt.Texts())
	}
	snapRev, histRev := u.rev, hs.rev
	releaseUpdates()
	releaseHistory()
	h.until("换成最新的", func() bool {
		return !u.loading && u.rev > snapRev && !hs.loading && hs.rev > histRev
	})
}

func TestFeedSnapsDroppedOnSignOut(t *testing.T) {
	h := feedSnapHarness(t)
	h.a.signOut()
	var u updatesSnap
	var hs historySnap
	if h.a.snaps.Load(updatesSnapName, h.url, feedSnapVersion(backend.Suwayomi), &u) || h.a.snaps.Load(historySnapName, h.url, feedSnapVersion(backend.Suwayomi), &hs) {
		t.Fatal("退出登录后更新、历史快照还在")
	}
}

// 最新的先到了，晚到的快照不盖它。
func TestFeedSnapsNeverReplaceFresh(t *testing.T) {
	u := &updates{rows: []update{{id: 1}}, rev: 1}
	u.applySnap(updatesSnap{Rows: []updateSnap{{ID: 2}, {ID: 3}}})
	if len(u.rows) != 1 || u.rows[0].id != 1 {
		t.Fatal("快照盖了最新的更新")
	}
	h := &history{rows: []read{{id: 1}}, rev: 1}
	h.applySnap(historySnap{Rows: []readSnap{{ID: 2}, {ID: 3}}})
	if len(h.rows) != 1 || h.rows[0].id != 1 {
		t.Fatal("快照盖了最新的历史")
	}
}
