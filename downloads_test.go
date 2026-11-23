package main

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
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
	if want := "ERROR:1 DOWNLOADING:1 QUEUED:4"; joinWords(got) != want {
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
	h.until("重取", func() bool { return h.a.downloads.counts()["FINISHED"] == 1 })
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
	if got := h.a.downloads.rows()[0]; got.state != api.DownloadStateError || got.count != 1 {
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
