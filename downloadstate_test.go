package main

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func waitGatedResponse(t *testing.T, ready <-chan struct{}) {
	t.Helper()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("旧响应未生成")
	}
}

func TestDeletedDownloadSurvivesOldLibraryResponse(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "Library")
	act(func() { h.a.loadLibrary() })()
	waitGatedResponse(t, ready)
	act(func() { h.a.runDownload(downloadCommand{kind: downloadDelete, ids: []int{2001, 2002}}) })()
	h.until("删除下载", func() bool { return h.a.downloadSnapshot() > 0 && !h.a.downloadBusy() })
	close(release)
	// 书库回调之后还会重读作品标记，结果数不止 2；书库回调清掉 busy
	h.until("旧书库回调已执行", func() bool { return *applied >= 2 && !h.a.busy })
	if h.a.mangas[1].downloaded != 0 {
		t.Fatal("旧书库响应恢复了下载角标")
	}
	act(func() { h.a.screen = screenMain })()
	act(func() { h.a.shelf.filter = shelfFilter{dl: triOnly} })()
	h.tt.Frame()
	if !h.tt.HasText(zh.LibraryNoMatch()) {
		t.Fatal("删除后已下载筛选仍包含旧作品")
	}
}

func TestDeletedDownloadSurvivesOldDetailResponse(t *testing.T) {
	h := isolatedLibraryHarness(t)
	ready, release := gateDownloadResponse(t, h, "MangaDetail")
	h.a.openDetail(h.a.mangas[1])
	waitGatedResponse(t, ready)
	applied := countPostedResults(h)
	h.a.runDownload(downloadCommand{kind: downloadDelete, ids: []int{2001}})
	h.until("删除下载", func() bool { return h.a.downloadSnapshot() > 0 && !h.a.downloadBusy() })
	close(release)
	// 结果计数到 2 不代表详情快照已经填好（章节由 fill 单独落地），下标前先等结构就绪
	// 结果计数到 2 不代表详情快照已经填好（章节由 fill 单独落地），下标前先等结构就绪；
	// 重读作品标记的那几次回调会把计数推到 2 以上，所以用 >= 而不是等某一个具体值
	h.until("旧详情回调已执行", func() bool { return *applied >= 2 && len(h.a.detail.chapters) >= 2 })
	if h.a.detail.chapters[0].downloaded || !h.a.detail.chapters[1].downloaded {
		t.Fatal("旧详情恢复了被删除的下载标记，或误改了其他话")
	}
	h.a.downloadChapters(h.a.detail, []int{0})
	h.until("能重新下载", func() bool { return !h.a.downloadBusy() })
	if h.fake.Requests("EnqueueDownloads") != 1 {
		t.Fatal("实际已删除的章节仍被跳过下载")
	}
}

// 一千多个排队章节加上完成分组：分组头与章节各有键空间，每一行都要有自己的键，不能撞掉章节行。
func TestDownloadRowKeysStayUniqueInLongQueue(t *testing.T) {
	q := &downloads{}
	for ch := 1; ch <= 1002; ch++ {
		q.queue = append(q.queue, download{chapter: ch, state: backend.DownloadQueued})
	}
	q.queue = append(q.queue, download{chapter: 5000, state: backend.DownloadFinished})
	seen := map[downloadRowKey]downloadListRow{}
	chapters := 0
	for _, r := range q.listRows() {
		if prev, ok := seen[r.key()]; ok {
			t.Fatalf("%+v 与 %+v 撞键", r, prev)
		}
		seen[r.key()] = r
		if r.kind == 2 {
			chapters++
		}
	}
	if chapters != len(q.queue) {
		t.Errorf("列表里 %d 个章节行，队列有 %d 个", chapters, len(q.queue))
	}
}
