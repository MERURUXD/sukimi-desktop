//go:build mygo1pending

package main

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func removeHistoryRow(t *testing.T, h *harness, title string) {
	t.Helper()
	if err := h.tt.RightClick(title); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.HistoryHide())
}

func TestRemoveHistoryHidesWholeDayAndReturnsAfterReading(t *testing.T) {
	h := historyHarness(t, nil)
	libs := h.fake.Requests("Library")
	removeHistoryRow(t, h, "虚构作品 1")
	h.until("同一天整条历史移除", func() bool {
		return slices.Equal(historyShown(h), []string{"m2:2002", "m3:3001"})
	})
	if h.fake.Requests("HideHistory") != 1 {
		t.Fatal("没有保存历史隐藏标记")
	}
	h.until("重读书库里的最后阅读", func() bool { return h.fake.Requests("Library") > libs && !h.a.busy })
	for _, m := range h.a.mangas {
		if m.id == 1 && m.readHiddenAt == 0 {
			t.Error("重读书库后作品身上没有移除时刻")
		}
	}
	h.a.loadHistory(h.a.history, false)
	h.until("重取后仍隐藏", func() bool { return !h.a.history.loading })
	if h.tt.HasText("虚构作品 1") {
		t.Fatal("重取历史后被移除的作品又出现")
	}
	c := h.fake.ChapterState(apitest.ChapterID(1, 2))
	c.LastReadAt = h.tt.Now().Add(time.Minute).Unix()
	h.fake.SetChapter(c.ID, c)
	h.a.loadHistory(h.a.history, false)
	h.until("重新阅读后出现", func() bool { return !h.a.history.loading && h.tt.HasText("虚构作品 1") })
}

func TestRemoveHistoryFailureKeepsRowAndCanRetry(t *testing.T) {
	h := historyHarness(t, func(f *apitest.Server) { f.SetFailWrites(true) })
	removeHistoryRow(t, h, "虚构作品 1")
	h.until("移除失败提示", func() bool { return h.shownText(zh.HistoryHideFailed("")) != "" })
	if !h.tt.HasText("虚构作品 1") {
		t.Fatal("写入失败却藏掉了历史")
	}
	h.fake.SetFailWrites(false)
	removeHistoryRow(t, h, "虚构作品 1")
	h.until("重试移除", func() bool { return len(historyShown(h)) == 2 })
}

func TestRemoveHistoryRequiresKnownUser(t *testing.T) {
	h := historyHarness(t, func(f *apitest.Server) { f.NoUser = true })
	removeHistoryRow(t, h, "虚构作品 1")
	h.until("账号未知提示", func() bool { return h.shownText(zh.HistoryUserNotReady()) != "" })
	if h.fake.Requests("HideHistory") != 0 || !h.tt.HasText("虚构作品 1") {
		t.Fatal("未取得账号就修改了历史")
	}
}

func TestBookmarkWriteKeepsHistoryTime(t *testing.T) {
	h := historyHarness(t, nil)
	at := h.a.history.rows[0].at
	id := h.a.history.rows[0].id
	if _, err := suwayomi.SetBookmarks(h.a.sessionCtx, h.a.gql(), []int{id}, true); err != nil {
		t.Fatal(err)
	}
	h.a.loadHistory(h.a.history, false)
	h.until("历史重新加载", func() bool { return !h.a.history.loading })
	for _, row := range h.a.history.rows {
		if row.id == id && row.at != at {
			t.Fatal("只改书签却改变了历史的阅读时间")
		}
	}
}
