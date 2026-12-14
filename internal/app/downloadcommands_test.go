package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func downloadHarness(t *testing.T) *harness {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("队列", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	return h
}

func downloadRowLabel(d apitest.Download) string {
	state := downloadStateLabel(zh, backend.DownloadState(strings.ToLower(d.State)))
	return zh.DownloadsItemAccessible(apitest.FakeManga(d.Manga).Title, "第 "+itoa(d.Chapter%1000)+" 话", state)
}

func downloadMenu(t *testing.T, h *harness, d apitest.Download, action string) {
	t.Helper()
	label := downloadRowLabel(d)
	if _, ok := h.tt.Find(label); !ok {
		// 同作品多话时这话收在作品格里：先展开
		k := dlCell{section: downloadSectionOf(backend.DownloadState(strings.ToLower(d.State))), manga: d.Manga}
		h.click(zh.DownloadsGroupAccessible(apitest.FakeManga(d.Manga).Title, len(h.a.downloads.chapters(k))))
		h.settle()
	}
	if err := h.tt.RightClick(label); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(action)
}

func waitDownload(h *harness, notice string) {
	h.t.Helper()
	h.until(notice, func() bool { return !h.a.downloadBusy() && h.tt.HasText(notice) })
}

func queueIDs(q []apitest.Download) []int {
	var ids []int
	for _, d := range q {
		ids = append(ids, d.Chapter)
	}
	return ids
}

func TestDownloadPauseContinueRetryAndRemove(t *testing.T) {
	h := downloadHarness(t)
	h.click(zh.DownloadsPauseAll())
	waitDownload(h, zh.DownloadsCommandStopSuccess())
	if !h.tt.HasText(zh.DownloadsStatusPaused()) || !h.tt.HasText(zh.DownloadsResumeAll()) {
		t.Fatal("暂停结果不可见")
	}
	h.click(zh.DownloadsResumeAll())
	waitDownload(h, zh.DownloadsCommandStartSuccess())
	if !h.tt.HasText(zh.DownloadsPauseAll()) {
		t.Fatal("继续结果不可见")
	}
	h.click(zh.DownloadsRetryChapter("第 2 话"))
	waitDownload(h, zh.DownloadsCommandRetrySuccess())
	if h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFailed())) {
		t.Fatal("重试后仍有失败话")
	}
	writes := h.fake.DownloadWrites()
	if len(writes) != 4 || writes[2].Op != "DequeueDownloads" || writes[3].Op != "EnqueueDownloads" || !slices.Equal(writes[3].IDs, []int{1002}) {
		t.Fatalf("没有先移出再入队：%+v", writes)
	}
	q := h.fake.DownloadQueue()
	if q[len(q)-1].Chapter != 1002 {
		t.Fatal("重试没有排到队尾")
	}
	downloadMenu(t, h, apitest.Download{Manga: 1, Chapter: 1002, State: "QUEUED"}, zh.DownloadsMoveToTop())
	waitDownload(h, zh.DownloadsCommandTopSuccess())
	if h.fake.DownloadQueue()[0].Chapter != 1002 {
		t.Fatal("没有置顶")
	}
	downloadMenu(t, h, apitest.Download{Manga: 1, Chapter: 1002, State: "QUEUED"}, zh.DownloadsRemoveFromQueue())
	waitDownload(h, zh.DownloadsCommandRemoveSuccess())
	if slices.Contains(queueIDs(h.fake.DownloadQueue()), 1002) {
		t.Fatal("没有移出目标话")
	}
	downloadMenu(t, h, apitest.Download{Manga: 1, Chapter: 1001, State: "DOWNLOADING"}, zh.DownloadsCancelDownload())
	waitDownload(h, zh.DownloadsCommandRemoveSuccess())
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{2001, 2002, 3001, 3002}) {
		t.Fatal("取消时改了非目标项")
	}
}

func TestDownloadClearOnlyQueuedAndDeleteFinished(t *testing.T) {
	h := downloadHarness(t)
	q := apitest.FakeQueue(3)
	q[5].State = "FINISHED"
	h.fake.SetQueue(q)
	h.until("已完成话", func() bool { return h.a.downloads.counts()[backend.DownloadFinished] == 1 })
	h.click(zh.DownloadsMore())
	h.click(zh.DownloadsClearQueued(3))
	waitDownload(h, zh.DownloadsCommandRemoveSuccess())
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1001, 1002, 3002}) {
		t.Fatal("清空误删下载中、失败或已完成项")
	}
	h.click(zh.DownloadsMore())
	h.click(zh.DownloadsDeleteFinished())
	waitDownload(h, zh.DownloadsCommandDeleteSuccess())
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1001, 1002}) {
		t.Fatal("删除已下载误删其他状态")
	}
	if h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFinished())) {
		t.Fatal("删除后未刷新界面")
	}
	h.click(zh.DownloadsMore())
	h.click(zh.DownloadsViewDownloaded())
	h.until("书库下载筛选", func() bool {
		return !h.a.busy && h.a.section == sectionLib && h.tt.HasText(zh.LibraryFilterActiveCount(1))
	})
	if !slices.Equal(titles(h.a.visible), []string{"虚构作品 2"}) {
		t.Fatalf("下载筛选不对：%v", titles(h.a.visible))
	}
}

func TestDownloadRetryPartialFailureKeepsRetryTargetAndPreventsDuplicate(t *testing.T) {
	h := downloadHarness(t)
	h.fake.FailDownload("EnqueueDownloads", 1)
	h.click(zh.DownloadsRetryChapter("第 2 话"))
	h.until("可重试错误", func() bool { return h.tt.HasText(zh.DownloadsRetryAction()) })
	if !strings.Contains(strings.Join(h.tt.Texts(), " "), strings.TrimSuffix(zh.DownloadsCommandFailed(zh.DownloadsCommandRetry(), ""), "：")) {
		t.Fatal("没有显示错误")
	}
	if slices.Contains(queueIDs(h.fake.DownloadQueue()), 1002) {
		t.Fatal("第二步失败仍显示服务端存在目标话")
	}
	h.a.loadDownloads()
	h.until("轮询结束", func() bool { return !h.a.downloads.loading })
	if !h.tt.HasText(zh.DownloadsRetryAction()) {
		t.Fatal("轮询吞掉失败重试入口")
	}
	h.click(zh.DownloadsRetryAction())
	h.a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{1002}})
	waitDownload(h, zh.DownloadsCommandRetrySuccess())
	if h.fake.Requests("EnqueueDownloads") != 2 {
		t.Fatal("重复点击发出了重复请求")
	}
	if !slices.Contains(queueIDs(h.fake.DownloadQueue()), 1002) {
		t.Fatal("部分失败后没有重新入队")
	}
}

func TestDownloadDetailAndLibraryEntrypoints(t *testing.T) {
	heavyTest(t)
	h := detailHarness(t, 4)
	h.fake.SetQueue([]apitest.Download{})
	h.click(zh.DetailSelect())
	h.click(zh.DetailChapterRowUnread("第 4 话"))
	h.click(zh.DetailDownload())
	h.until("详情下载", func() bool { return h.fake.Requests("EnqueueDownloads") == 1 && !h.a.downloadBusy() })
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1004}) {
		t.Fatal("详情下载了非选择项")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Key(0, ui.KeyEscape)
	h.until("返回书库", func() bool { return h.a.detail == nil })
	if err := h.tt.RightClick("虚构作品 1"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.LibraryOrganize())
	h.click(zh.LibraryDownloadUnread())
	waitDownload(h, zh.DownloadsCommandUnreadSuccess())
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1004, 1002, 1003}) {
		t.Fatalf("右键未读下载不对：%v", queueIDs(h.fake.DownloadQueue()))
	}
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 2")
	h.click("虚构作品 3")
	h.click(zh.LibraryBulkDownloadUnread())
	waitDownload(h, zh.DownloadsCommandUnreadSuccess())
	writes := h.fake.DownloadWrites()
	if !slices.Equal(writes[len(writes)-1].IDs, []int{2003, 2004, 3001, 3002, 3003, 3004}) {
		t.Fatalf("批量未读包含已读或已下载：%+v", writes)
	}
}

// gateDownloadResponse 在响应已生成后再延迟返回，能稳定重现旧快照晚到。
func gateDownloadResponse(t *testing.T, h *harness, op string) (<-chan struct{}, chan struct{}) {
	t.Helper()
	ready, release := make(chan struct{}), make(chan struct{})
	var gated atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OperationName string `json:"operationName"`
		}
		if r.Body != nil {
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &req)
			r.Body = io.NopCloser(strings.NewReader(string(body)))
		}
		rec := httptest.NewRecorder()
		h.fake.ServeHTTP(rec, r)
		if req.OperationName == op && gated.CompareAndSwap(false, true) {
			close(ready)
			<-release
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	h.a.conn = suwayomi.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	return ready, release
}

func TestDownloadOldPollCannotRestoreRemovedItem(t *testing.T) {
	h := downloadHarness(t)
	h.until("轮询空闲", func() bool { return !h.a.downloads.loading })
	ready, release := gateDownloadResponse(t, h, "Downloads")
	h.a.loadDownloads()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("旧快照未发出")
	}
	h.a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{1002}})
	waitDownload(h, zh.DownloadsCommandRemoveSuccess())
	close(release)
	h.until("旧快照丢弃", func() bool { return !h.a.downloads.loading })
	if h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFailed())) {
		t.Fatal("旧轮询覆盖了移出结果")
	}
}

func TestDownloadSessionResetDiscardsOldCommand(t *testing.T) {
	h := downloadHarness(t)
	ready, release := gateDownloadResponse(t, h, "StopDownloader")
	h.click(zh.DownloadsPauseAll())
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("命令未发出")
	}
	h.a.resetSession()
	h.a.screen = screenConnect
	close(release)
	h.until("旧任务返回", func() bool {
		return h.tt.HasText(zh.AuthServerAddress()) && h.a.downloads == nil
	})
	if h.tt.HasText(zh.DownloadsCommandStopSuccess()) {
		t.Fatal("换会话后收到旧成功提示")
	}
}

func TestDownloadMutationFailuresAreVisibleAndRetryable(t *testing.T) {
	heavyTest(t)
	for _, tc := range []struct {
		name, op string
		cmd      downloadCommand
	}{
		{"暂停", "StopDownloader", downloadCommand{kind: downloadStop}},
		{"移出", "DequeueDownloads", downloadCommand{kind: downloadRemove, ids: []int{1002}}},
		{"置顶", "ReorderDownload", downloadCommand{kind: downloadTop, ids: []int{3002}}},
		{"加入", "EnqueueDownloads", downloadCommand{kind: downloadEnqueue, ids: []int{3003}}},
		{"查未读", "DownloadUnreadIds", downloadCommand{kind: downloadUnread, ids: []int{1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := downloadHarness(t)
			before := queueIDs(h.fake.DownloadQueue())
			h.fake.FailDownload(tc.op, 1)
			h.a.runDownload(tc.cmd)
			h.until("可重试错误", func() bool { return h.tt.HasText(zh.DownloadsRetryAction()) })
			if !strings.Contains(strings.Join(h.tt.Texts(), " "), strings.TrimSuffix(zh.DownloadsCommandFailed(tc.cmd.label(zh), ""), "：")) {
				t.Fatal("错误不可见")
			}
			if !slices.Equal(queueIDs(h.fake.DownloadQueue()), before) {
				t.Fatal("失败改动了队列")
			}
			h.click(zh.DownloadsRetryAction())
			waitDownload(h, tc.cmd.success(zh))
			if h.fake.Requests(tc.op) != 2 {
				t.Fatal("没有重新发出目标操作")
			}
		})
	}
}

func TestDownloadPollingResumesAfterReturning(t *testing.T) {
	h := downloadHarness(t)
	// 不在下载页时轮询不会再整条停掉：定时器到点照常取一次（只是换成空闲间隔）。
	// 这里等的是「真的又取了一次」，不是「轮询停了」。
	before := h.fake.Requests("Downloads")
	h.click(zh.NavLibrary())
	h.until("离开下载页后还会轮询", func() bool { return h.fake.Requests("Downloads") > before })
	h.fake.SetQueue([]apitest.Download{})
	h.click(zh.NavDownloads())
	h.until("重新取到空队列", func() bool { return h.tt.HasText(zh.DownloadsEmptyTitle()) })
}

func TestDownloadDeleteFailureAndDetailCounts(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetQueue([]apitest.Download{{Manga: 1, Chapter: 1002, State: "FINISHED"}, {Manga: 3, Chapter: 3001, State: "QUEUED"}})
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("已下载章节", func() bool { return h.tt.HasText(zh.DetailChapterFilterDownloaded(1)) })
	h.settle()
	h.click(zh.NavDownloads())
	h.until("已完成队列", func() bool { return h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFinished())) })
	h.fake.FailDownload("DeleteDownloads", 1)
	downloadMenu(t, h, apitest.Download{Manga: 1, Chapter: 1002, State: "FINISHED"}, zh.DownloadsDeleteChapter())
	h.until("删除错误", func() bool { return h.tt.HasText(zh.DownloadsRetryAction()) })
	if !h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFinished())) {
		t.Fatal("失败后提前移除了已下载项")
	}
	h.click(zh.DownloadsRetryAction())
	waitDownload(h, zh.DownloadsCommandDeleteSuccess())
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{3001}) {
		t.Fatal("删除影响非目标章节")
	}
	h.click(zh.NavLibrary())
	h.until("详情下载状态更新", func() bool { return h.tt.HasText(zh.DetailChapterFilterDownloaded(0)) })
}

func TestDownloadUnreadEmptyDoesNotWrite(t *testing.T) {
	h := downloadHarness(t)
	h.a.runDownload(downloadCommand{kind: downloadUnread, ids: []int{2}})
	waitDownload(h, zh.DownloadsNoUnreadChapters())
	if h.fake.Requests("EnqueueDownloads") != 0 {
		t.Fatal("没有未读仍然发送了入队")
	}
}

func TestDownloadAlreadyDownloadedNoticeStillLoadsQueue(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 2") })
	h.click("虚构作品 2")
	h.until("已下载详情", func() bool { return h.tt.HasText(zh.DetailChapterFilterDownloaded(2)) })
	h.settle()
	h.click(zh.DetailSelect())
	h.click(zh.DetailSelectAll())
	h.click(zh.DetailDownload())
	h.until("所选章节都已下载", func() bool { return h.tt.HasText(zh.DownloadsSelectedAlreadyDownloaded()) })
	if h.fake.Requests("EnqueueDownloads") != 0 {
		t.Fatal("对已下载章节重复入队")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.click(zh.NavDownloads())
	h.until("下载队列正常显示", func() bool {
		return h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFailed())) && h.tt.HasText(zh.DownloadsPauseAll())
	})
}

func TestDownloadCancelledCommandDoesNotWrite(t *testing.T) {
	h := downloadHarness(t)
	ctx, cancel := context.WithCancel(h.a.sessionCtx)
	cancel()
	_, _, err := executeDownload(ctx, h.a.gql(), downloadCommand{kind: downloadRetry, ids: []int{1002}}, h.a.messages())
	if err == nil || h.fake.Requests("DequeueDownloads") != 0 || h.fake.Requests("EnqueueDownloads") != 0 {
		t.Fatal("已取消的会话仍然写入队列")
	}
}

// 提示条上的重试经 act：请求还在路上时进度提示当场出现，不等结果回来才刷新。
func TestDownloadToastRetryShowsProgressAtOnce(t *testing.T) {
	h := downloadHarness(t)
	h.fake.FailDownload("EnqueueDownloads", 1)
	h.click(zh.DownloadsRetryChapter("第 2 话"))
	h.until("可重试错误", func() bool { return h.tt.HasText(zh.DownloadsRetryAction()) })
	release := h.fake.Hold("EnqueueDownloads")
	defer release()
	h.click(zh.DownloadsRetryAction())
	// 只出帧不跑后台回调：别的结果回来时的 touch 会掩盖没刷新
	h.tt.Frame()
	h.tt.Frame()
	if !h.a.downloadBusy() {
		t.Fatal("点了重试却没有在跑的命令")
	}
	if !h.tt.HasText(zh.DownloadsCommandRetryProgress()) {
		t.Fatalf("重试请求在路上时没有进度提示；界面文字 %q", h.tt.Texts())
	}
	release()
	waitDownload(h, zh.DownloadsCommandRetrySuccess())
}
