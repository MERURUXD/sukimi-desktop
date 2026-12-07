//go:build mygo1pending

package main

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func init() { downloadsPoll = 20 * time.Millisecond }

func TestDownloadsGroupedAndRefreshed(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("队列", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	var got []string
	for _, r := range h.a.downloads.rows() {
		if r.d == nil {
			got = append(got, string(r.state)+":"+itoa(r.count))
		}
	}
	if want := "error:1 downloading:1 queued:4"; joinWords(got) != want {
		t.Errorf("分组 %q，应为 %q", joinWords(got), want)
	}
	if !h.tt.HasText(zh.DownloadsStatusDownloading(1) + " · " + zh.DownloadsStatusQueued(4) + " · " + zh.DownloadsStatusFailed(1)) {
		t.Errorf("状态行不对；界面文字 %q", h.tt.Texts())
	}
	if !h.tt.HasText(zh.NavPendingDownloads(5)) {
		t.Error("侧栏「下载」后面没有话数")
	}
	q := apitest.FakeQueue(3)
	q[2].State = "FINISHED"
	h.fake.SetQueue(q)
	h.until("重取", func() bool { return h.a.downloads.counts()[backend.DownloadFinished] == 1 })
}

func TestDownloadsEnglishQueueBehavior(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("downloads queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	h.tt.SetLocale("en")
	h.a.shell.locale = func() string { return "en" }

	for _, text := range []string{
		"Failed",
		"Downloading",
		"Queued",
		"1 chapter downloading · 4 chapters queued · 1 chapter failed",
		"Download failed after 3 retries",
	} {
		if !h.tt.HasText(text) {
			t.Errorf("English download queue is missing %q; text %q", text, h.tt.Texts())
		}
	}
	if got := h.a.downloads.rows()[0]; got.state != backend.DownloadFailed || got.count != 1 {
		t.Fatalf("first download group = %+v, want one failed chapter", got)
	}
	h.click("More")
	if !h.tt.HasText("Clear queue (4 chapters)") || !h.tt.HasText("Retry all failed downloads") {
		t.Fatalf("English download menu is incomplete; text %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)

	h.click("Pause all")
	waitDownload(h, "Downloads paused")
	if !h.tt.HasText("Resume all") {
		t.Fatalf("paused English queue has no resume action; text %q", h.tt.Texts())
	}
	h.click("Resume all")
	waitDownload(h, "Downloads resumed")
	if !h.tt.HasText("Pause all") {
		t.Fatalf("resumed English queue has no pause action; text %q", h.tt.Texts())
	}

	h.fake.SetQueue([]apitest.Download{})
	h.until("empty English download queue", func() bool {
		return len(h.a.downloads.queue) == 0 && h.tt.HasText("Nothing to download")
	})
	if !h.tt.HasText("Select chapters on a manga page and choose Download to add them here.") {
		t.Fatalf("English empty queue has no guidance; text %q", h.tt.Texts())
	}
}

func joinWords(s []string) string {
	out := ""
	for i, w := range s {
		if i > 0 {
			out += " "
		}
		out += w
	}
	return out
}

// 下载命令在书库等页面结束后，轮询链要接着排，不然首页与更新页的下载状态会冻住。
func TestDownloadsPollingContinuesOutsidePages(t *testing.T) {
	oldPoll, oldIdle := downloadsPoll, downloadsIdlePoll
	downloadsPoll, downloadsIdlePoll = 5*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { downloadsPoll, downloadsIdlePoll = oldPoll, oldIdle })

	h := newHarness(t, "NONE", nil, "")
	h.fake.Queue = []apitest.Download{}
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.click(zh.NavDownloads())
	h.until("下载页", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	q := h.a.downloads
	h.click(zh.NavLibrary())
	h.until("书库页", func() bool { return h.a.section == sectionLib })

	// 命令结束后（不在下载页）由产品自己排下一次：这里只驱动产品的 scheduleDownloads
	q.loading, q.command, q.err = false, nil, nil
	before := h.fake.Requests("Downloads")
	h.a.scheduleDownloads(q)
	h.until("离开下载页后按到点再取一次", func() bool { return h.fake.Requests("Downloads") > before })
}
