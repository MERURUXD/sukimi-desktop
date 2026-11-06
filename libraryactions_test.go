package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
)

func TestLibraryBulkMarkAcrossMangasAndResetUnreadProgress(t *testing.T) {
	h := shelfHarness(t)
	h.click("多选")
	h.click("虚构作品 1")
	h.click("虚构作品 3")
	h.click("标为已读")
	h.until("两部都已追平", func() bool {
		return !h.a.libraryWriting && h.a.mangas[0].unread == 0 && h.a.mangas[2].unread == 0
	})
	for _, id := range []int{1001, 1002, 3001, 3002} {
		if !h.fake.ChapterState(id).Read {
			t.Fatalf("章节 %d 没标为已读", id)
		}
	}
	if h.fake.ChapterState(4002).Read {
		t.Fatal("标记修改了未选的作品")
	}
	h.click("多选")
	h.click("虚构作品 1")
	h.click("标为未读")
	h.until("整部未读", func() bool { return !h.a.libraryWriting && h.a.mangas[0].unread == 2 })
	for _, id := range []int{1001, 1002} {
		c := h.fake.ChapterState(id)
		if c.Read || c.LastPage != 0 {
			t.Fatalf("章节 %d 没恢复为从头未读", id)
		}
	}
	// 原本已经未读、但读到一半的话也要清零。
	c := h.fake.ChapterState(1002)
	c.LastPage = 3
	h.fake.SetChapter(1002, c)
	h.click("多选")
	h.click("虚构作品 1")
	h.click("标为未读")
	h.until("未读的半话清零", func() bool { return !h.a.libraryWriting && h.fake.ChapterState(1002).LastPage == 0 })
}

func TestLibraryMarkFailureKeepsSelectionAndCanRetry(t *testing.T) {
	h := shelfHarness(t)
	h.fake.SetFailWrites(true)
	h.click("多选")
	h.click("虚构作品 1")
	h.click("标为已读")
	h.until("失败提示", func() bool { return !h.a.libraryWriting && strings.Contains(h.a.message, "没标上") })
	if !h.a.picking || !h.a.picked[1] || h.fake.ChapterState(1002).Read {
		t.Fatal("失败后丢了选择或伪造了成功状态")
	}
	h.fake.SetFailWrites(false)
	h.click("标为已读")
	h.until("原选择重试成功", func() bool { return !h.a.libraryWriting && !h.a.picking && h.fake.ChapterState(1002).Read })
}

func TestRemoveLibraryNeedsConfirmAndKeepsDownloadsAndHistory(t *testing.T) {
	h := shelfHarness(t)
	remove := func(label string) {
		t.Helper()
		if err := h.tt.RightClick("虚构作品 2"); err != nil {
			t.Fatal(err)
		}
		h.tt.Frame()
		h.click(label)
	}
	remove("移出书库")
	if h.fake.Requests("RemoveLibraryMangas") != 0 {
		t.Fatal("未确认就移出了书库")
	}
	remove("确定移出书库")
	h.until("从书库消失", func() bool { return len(h.a.mangas) == 7 && !h.a.libraryWriting })
	if h.a.inLibrary(h.a.mangaRef(2, "虚构作品 2", "")) {
		t.Fatal("移出后仍显示在书库")
	}
	if !h.fake.ChapterState(apitest.ChapterID(2, 1)).Read || len(h.fake.DownloadQueue()) == 0 {
		t.Fatal("移出书库改了阅读状态或下载队列")
	}
	h.a.loadLibrary()
	h.until("重取书库", func() bool { return !h.a.busy })
	if slices.Contains(titles(h.a.mangas), "虚构作品 2") {
		t.Fatal("重新载入后移出的作品又回来了")
	}
}

func TestLibraryOldQueryCannotUndoBulkMark(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "Library")
	h.a.loadLibrary()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("旧书库快照没发出")
	}
	h.a.markLibrary([]int{1}, true)
	h.until("标记成功", func() bool { return !h.a.libraryWriting && h.a.mangas[0].unread == 0 })
	close(release)
	h.until("旧快照回调已执行", func() bool { return *applied == 2 })
	if h.a.mangas[0].unread != 0 {
		t.Fatal("旧书库响应覆盖了批量已读结果")
	}
}

func isolatedLibraryHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.a.session = api.NewSession(h.url, api.AuthNone, h.store, nil)
	h.a.loadLibrary()
	h.until("初始书库", func() bool { return !h.a.busy && len(h.a.mangas) == 3 })
	return h
}

func countPostedResults(h *harness) *int {
	count := new(int)
	post := h.a.post
	h.a.post = func(fn func()) {
		post(func() {
			fn()
			*count++
		})
	}
	return count
}

func TestMarkUnreadInvalidatesPendingChapterOpen(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.a.openDetail(h.a.mangas[0])
	h.until("初始详情", func() bool { return !h.a.detail.loading && h.a.detail.user != nil })
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "ChapterPages")
	h.a.openChapter(h.a.detail, 1)
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("页面请求没发出")
	}
	h.a.markLibrary([]int{1}, false)
	h.until("标未读完成", func() bool { return !h.a.libraryWriting })
	close(release)
	h.until("页面回调已执行", func() bool { return *applied == 2 })
	if h.a.reader != nil || h.fake.Requests("SaveProgress") != 0 || h.fake.ChapterState(1002).LastPage != 0 {
		t.Fatal("晚到的页面请求恢复了旧的阅读进度")
	}
}

func TestLibraryBulkMarkRefreshesCachedHistory(t *testing.T) {
	h := historyHarness(t, nil)
	h.click("书库")
	h.a.markLibrary([]int{1}, true)
	h.until("书库标记完成", func() bool { return !h.a.libraryWriting })
	h.click("历史")
	h.until("历史控件", func() bool { return h.tt.HasText("未读完") })
	h.click("未读完")
	h.until("历史重新取好", func() bool { return !h.a.history.loading && !h.a.history.stale })
	if h.tt.HasText("虚构作品 1") {
		t.Fatal("历史还把已读完的作品当作未读完")
	}
}

func TestRemoveLibraryUpdatesCachedSourceBadge(t *testing.T) {
	h := browseHarness(t)
	h.click("打开图源 青空漫画")
	h.until("图源作品", func() bool { return h.tt.HasText("虚构作品 1，已在书库，打开详情") })
	h.click("虚构作品 1，已在书库，打开详情")
	h.until("详情已加载", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click("在书库")
	h.click("移出书库")
	h.click("在书库")
	h.click("确定移出书库")
	h.until("移出完成", func() bool { return !h.a.libraryWriting && h.tt.HasText("加入书库") })
	h.click("返回浏览")
	h.until("图源标记已更新", func() bool { return h.tt.HasText("虚构作品 1，打开详情") })
	if h.tt.HasText("虚构作品 1，已在书库，打开详情") {
		t.Fatal("移出后图源缓存仍把作品标为在书库")
	}
}

func TestLibraryMarkBlocksNewReaderAndDetailRequests(t *testing.T) {
	h := isolatedLibraryHarness(t)
	ready, release := gateDownloadResponse(t, h, "LibraryChapterStates")
	h.a.markLibrary([]int{1}, false)
	waitGatedResponse(t, ready)
	done := false
	h.a.readChapterByID(h.a.mangas[0], 1002, func() { done = true })
	d := h.a.openDetail(h.a.mangas[0])
	if !done || d != nil || h.fake.Requests("MangaDetail") != 0 || h.fake.Requests("ChapterPages") != 0 {
		t.Fatal("标记进行中仍发出了可能带回旧进度的读取")
	}
	close(release)
	h.until("标记完成", func() bool { return !h.a.libraryWriting })
	if h.fake.ChapterState(1002).LastPage != 0 {
		t.Fatal("标未读没有清掉旧进度")
	}
}

func TestLibraryMarkCannotRacePendingDetailLoad(t *testing.T) {
	h := isolatedLibraryHarness(t)
	ready, release := gateDownloadResponse(t, h, "MangaDetail")
	h.a.openDetail(h.a.mangas[0])
	waitGatedResponse(t, ready)
	h.a.markLibrary([]int{1}, false)
	if h.a.libraryWriting || h.fake.Requests("LibraryChapterStates") != 0 {
		t.Fatal("详情尚在载入时仍开始写入旧章节状态")
	}
	close(release)
	h.until("详情读取完成", func() bool { return !h.a.detail.loading })
	h.a.markLibrary([]int{1}, false)
	h.until("详情读取后可标记", func() bool { return !h.a.libraryWriting && h.fake.ChapterState(1002).LastPage == 0 })
}

func TestLibraryMarkInvalidatesOldUpdatesFeed(t *testing.T) {
	h := isolatedLibraryHarness(t)
	u := &updates{}
	h.a.updates = u
	h.a.loadUpdates(u, 0, updatesPage)
	h.until("初始更新", func() bool { return !u.loading })
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "UpdatesFeed")
	h.a.loadUpdates(u, 0, updatesPage)
	waitGatedResponse(t, ready)
	h.a.markLibrary([]int{1}, true)
	h.until("批量已读完成", func() bool { return !h.a.libraryWriting })
	close(release)
	h.until("旧更新回调已执行", func() bool { return *applied == 2 })
	found := false
	for _, row := range u.rows {
		if row.id == 1002 {
			found = true
			if !row.read {
				t.Fatal("旧更新响应恢复了未读标记")
			}
		}
	}
	if !found {
		t.Fatal("测试没有检查到目标更新章节")
	}
}
