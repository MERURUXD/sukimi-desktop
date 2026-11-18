package main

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

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func downloadHarness(t *testing.T) *harness {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click("下载")
	h.until("队列", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	return h
}

func downloadRowLabel(d apitest.Download) string {
	state := downloadStateLabel(locales.In("zh-Hans"), api.DownloadState(d.State))
	return apitest.FakeManga(d.Manga).Title + " 第 " + itoa(d.Chapter%1000) + " 话，" + state + "。按菜单键查看更多操作"
}

func downloadMenu(t *testing.T, h *harness, d apitest.Download, action string) {
	t.Helper()
	if err := h.tt.RightClick(downloadRowLabel(d)); err != nil {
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
	h.click("全部暂停")
	waitDownload(h, "暂停下载完成")
	if !h.tt.HasText("已暂停") || !h.tt.HasText("全部继续") {
		t.Fatal("暂停结果不可见")
	}
	h.click("全部继续")
	waitDownload(h, "继续下载完成")
	if !h.tt.HasText("全部暂停") {
		t.Fatal("继续结果不可见")
	}
	h.click("重试 第 2 话")
	waitDownload(h, "重试下载完成")
	if h.tt.HasText("失败分组") {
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
	downloadMenu(t, h, apitest.Download{Manga: 1, Chapter: 1002, State: "QUEUED"}, "置顶")
	waitDownload(h, "置顶下载完成")
	if h.fake.DownloadQueue()[0].Chapter != 1002 {
		t.Fatal("没有置顶")
	}
	downloadMenu(t, h, apitest.Download{Manga: 1, Chapter: 1002, State: "QUEUED"}, "移出队列")
	waitDownload(h, "移出下载队列完成")
	if slices.Contains(queueIDs(h.fake.DownloadQueue()), 1002) {
		t.Fatal("没有移出目标话")
	}
	downloadMenu(t, h, apitest.Download{Manga: 1, Chapter: 1001, State: "DOWNLOADING"}, "取消下载")
	waitDownload(h, "移出下载队列完成")
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{2001, 2002, 3001, 3002}) {
		t.Fatal("取消时改了非目标项")
	}
}

func TestDownloadClearOnlyQueuedAndDeleteFinished(t *testing.T) {
	h := downloadHarness(t)
	q := apitest.FakeQueue(3)
	q[5].State = "FINISHED"
	h.fake.SetQueue(q)
	h.until("已完成话", func() bool { return h.a.downloads.counts()[api.DownloadStateFinished] == 1 })
	h.click("更多")
	h.click("清空队列（3 话）")
	waitDownload(h, "移出下载队列完成")
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1001, 1002, 3002}) {
		t.Fatal("清空误删下载中、失败或已完成项")
	}
	h.click("更多")
	h.click("删除已下载的章节")
	waitDownload(h, "删除已下载章节完成")
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1001, 1002}) {
		t.Fatal("删除已下载误删其他状态")
	}
	if h.tt.HasText("最近完成分组") {
		t.Fatal("删除后未刷新界面")
	}
	h.click("更多")
	h.click("在书库查看已下载")
	h.until("书库下载筛选", func() bool { return !h.a.busy && h.a.section == sectionLib && h.tt.HasText("筛选（已设 1 项）") })
	if !slices.Equal(titles(h.a.visible), []string{"虚构作品 2"}) {
		t.Fatalf("下载筛选不对：%v", titles(h.a.visible))
	}
}

func TestDownloadRetryPartialFailureKeepsRetryTargetAndPreventsDuplicate(t *testing.T) {
	h := downloadHarness(t)
	h.fake.FailDownload("EnqueueDownloads", 1)
	h.click("重试 第 2 话")
	h.until("可重试错误", func() bool { return h.tt.HasText("重试下载操作") })
	if !strings.Contains(strings.Join(h.tt.Texts(), " "), "重试下载失败") {
		t.Fatal("没有显示错误")
	}
	if slices.Contains(queueIDs(h.fake.DownloadQueue()), 1002) {
		t.Fatal("第二步失败仍显示服务端存在目标话")
	}
	h.a.loadDownloads()
	h.until("轮询结束", func() bool { return !h.a.downloads.loading })
	if !h.tt.HasText("重试下载操作") {
		t.Fatal("轮询吞掉失败重试入口")
	}
	h.click("重试下载操作")
	h.a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{1002}})
	waitDownload(h, "重试下载完成")
	if h.fake.Requests("EnqueueDownloads") != 2 {
		t.Fatal("重复点击发出了重复请求")
	}
	if !slices.Contains(queueIDs(h.fake.DownloadQueue()), 1002) {
		t.Fatal("部分失败后没有重新入队")
	}
}

func TestDownloadDetailAndLibraryEntrypoints(t *testing.T) {
	h := detailHarness(t, 4)
	h.fake.SetQueue([]apitest.Download{})
	h.click("多选")
	h.click("第 4 话 · 未读")
	h.click("下载")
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
	h.click("下载没读的话")
	waitDownload(h, "下载未读章节完成")
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1004, 1002, 1003}) {
		t.Fatalf("右键未读下载不对：%v", queueIDs(h.fake.DownloadQueue()))
	}
	h.click("多选")
	h.click("虚构作品 2")
	h.click("虚构作品 3")
	h.click("下载没读的")
	waitDownload(h, "下载未读章节完成")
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
	h.a.session = api.NewSession(srv.URL, api.AuthNone, &api.MemoryTokens{}, nil)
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
	waitDownload(h, "移出下载队列完成")
	close(release)
	h.until("旧快照丢弃", func() bool { return !h.a.downloads.loading })
	if h.tt.HasText("失败分组") {
		t.Fatal("旧轮询覆盖了移出结果")
	}
}

func TestDownloadSessionResetDiscardsOldCommand(t *testing.T) {
	h := downloadHarness(t)
	ready, release := gateDownloadResponse(t, h, "StopDownloader")
	h.click("全部暂停")
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("命令未发出")
	}
	h.a.resetSession()
	h.a.screen = screenConnect
	close(release)
	h.until("旧任务返回", func() bool {
		return h.tt.HasText("服务端地址") && h.a.downloads == nil
	})
	if h.tt.HasText("暂停下载完成") {
		t.Fatal("换会话后收到旧成功提示")
	}
}

func TestDownloadMutationFailuresAreVisibleAndRetryable(t *testing.T) {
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
			h.until("可重试错误", func() bool { return h.tt.HasText("重试下载操作") })
			if !strings.Contains(strings.Join(h.tt.Texts(), " "), tc.cmd.label(locales.In("zh-Hans"))+"失败") {
				t.Fatal("错误不可见")
			}
			if !slices.Equal(queueIDs(h.fake.DownloadQueue()), before) {
				t.Fatal("失败改动了队列")
			}
			h.click("重试下载操作")
			waitDownload(h, tc.cmd.label(locales.In("zh-Hans"))+"完成")
			if h.fake.Requests(tc.op) != 2 {
				t.Fatal("没有重新发出目标操作")
			}
		})
	}
}

func TestDownloadPollingResumesAfterReturning(t *testing.T) {
	h := downloadHarness(t)
	h.click("书库")
	h.until("轮询停止", func() bool { return !h.a.downloads.polling && !h.a.downloads.loading })
	h.fake.SetQueue([]apitest.Download{})
	h.click("下载")
	h.until("重新取到空队列", func() bool { return h.tt.HasText("没有要下载的") })
}

func TestDownloadDeleteFailureAndDetailCounts(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetQueue([]apitest.Download{{Manga: 1, Chapter: 1002, State: "FINISHED"}, {Manga: 3, Chapter: 3001, State: "QUEUED"}})
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("已下载章节", func() bool { return h.tt.HasText("已下载 1") })
	h.settle()
	h.click("下载")
	h.until("已完成队列", func() bool { return h.tt.HasText("最近完成分组") })
	h.fake.FailDownload("DeleteDownloads", 1)
	downloadMenu(t, h, apitest.Download{Manga: 1, Chapter: 1002, State: "FINISHED"}, "删除已下载的这一话")
	h.until("删除错误", func() bool { return h.tt.HasText("重试下载操作") })
	if !h.tt.HasText("最近完成分组") {
		t.Fatal("失败后提前移除了已下载项")
	}
	h.click("重试下载操作")
	waitDownload(h, "删除已下载章节完成")
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{3001}) {
		t.Fatal("删除影响非目标章节")
	}
	h.click("书库")
	h.until("详情下载状态更新", func() bool { return h.tt.HasText("已下载 0") })
}

func TestDownloadUnreadEmptyDoesNotWrite(t *testing.T) {
	h := downloadHarness(t)
	h.a.runDownload(downloadCommand{kind: downloadUnread, ids: []int{2}})
	waitDownload(h, "没有需要下载的未读章节")
	if h.fake.Requests("EnqueueDownloads") != 0 {
		t.Fatal("没有未读仍然发送了入队")
	}
}

func TestDownloadAlreadyDownloadedNoticeStillLoadsQueue(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 2") })
	h.click("虚构作品 2")
	h.until("已下载详情", func() bool { return h.tt.HasText("已下载 2") })
	h.settle()
	h.click("多选")
	h.click("全选")
	h.click("下载")
	h.until("所选章节都已下载", func() bool { return h.tt.HasText("所选章节都已下载") })
	if h.fake.Requests("EnqueueDownloads") != 0 {
		t.Fatal("对已下载章节重复入队")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.click("下载")
	h.until("下载队列正常显示", func() bool { return h.tt.HasText("失败分组") && h.tt.HasText("全部暂停") })
}

func TestDownloadCancelledCommandDoesNotWrite(t *testing.T) {
	h := downloadHarness(t)
	ctx, cancel := context.WithCancel(h.a.sessionCtx)
	cancel()
	_, _, err := executeDownload(ctx, h.a.session, downloadCommand{kind: downloadRetry, ids: []int{1002}}, h.a.messages())
	if err == nil || h.fake.Requests("DequeueDownloads") != 0 || h.fake.Requests("EnqueueDownloads") != 0 {
		t.Fatal("已取消的会话仍然写入队列")
	}
}
