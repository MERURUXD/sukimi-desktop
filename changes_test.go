package main

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
)

func init() { changeDelay = 30 * time.Millisecond }

// 别的设备标了已读：开着的详情和书库的未读数跟着变；读着的时候先压着，退出阅读器再重读。
func TestShikiFollowsChangesFromOtherDevice(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	front := httptest.NewServer(h.downable(withPages(t, s.Shiki.Handler(), 3)))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("推送连上", func() bool { return h.a.live })
	h.tt.SetLocale("zh-Hans")
	h.click("星海")
	h.until("详情", func() bool {
		return h.a.detail != nil && !h.a.detail.loading && h.tt.HasText(zh.DetailChapterRowUnread("第 1 话"))
	})

	read := func(ch int) {
		t.Helper()
		yes := true
		if _, err := admin.PatchChapters(context.Background(), api.PatchChapters{ChapterIDs: []int64{int64(ch)}, Read: &yes}); err != nil {
			t.Fatal(err)
		}
	}
	read(chapters[0])
	h.until("详情跟着变", func() bool { return h.tt.HasText(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead())) })
	h.until("书库未读数跟着变", func() bool { return h.a.detail.m.unread == 2 })

	h.settle()
	h.read(zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话"))
	h.until("页载入", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 3") })
	read(chapters[2])
	h.until("变更到了又压着", func() bool { return len(h.a.changes.Manga) > 0 && !h.a.changes.armed })
	if h.tt.HasText(zh.DetailChapterRowProgress("第 3 话", zh.DetailRead())) || h.a.detail.m.unread != 2 {
		t.Fatal("阅读器开着时不该重读")
	}
	h.a.leaveReader()
	h.until("退出阅读器后重读", func() bool { return h.a.detail.m.unread == 1 })
}
