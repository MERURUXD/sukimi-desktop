package main

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
)

// dlHarness 只留下载模块：别的模块里同名的封面不来打岔。
func dlHarness(t *testing.T, q []apitest.Download) *harness {
	t.Helper()
	h := homeHarness(t)
	h.a.cfg.Home.Hidden = []string{"week", "stats", "stale", "later", "random"}
	if q != nil {
		h.fake.SetQueue(q)
	}
	return h
}

// runFor 照常执行后台结果、画帧，过 d 这么久（真实时间：下载队列的轮询用的是真时钟）。
func (h *harness) runFor(d time.Duration) {
	start := time.Now()
	h.until("过一会儿", func() bool { return time.Since(start) >= d })
}

func (h *harness) queueLoaded() bool {
	return h.homeLoaded() && h.a.downloads != nil && h.a.downloads.loaded
}

func TestHomeDownloadsOnlyWithTasks(t *testing.T) {
	for _, c := range []struct {
		name string
		q    []apitest.Download
	}{
		{"队列空着", []apitest.Download{}},
		{"只剩下完的", []apitest.Download{{Manga: 1, Chapter: apitest.ChapterID(1, 1), State: "FINISHED", Progress: 1}}},
	} {
		h := dlHarness(t, c.q)
		h.connect()
		h.until("首页和队列", h.queueLoaded)
		h.tt.Frame()
		if h.tt.HasText("下载分组") {
			t.Errorf("%s：首页还有下载模块", c.name)
		}
	}
}

func TestHomeDownloadsRows(t *testing.T) {
	// 默认队列：1 的第 1 话下到 40%，第 2 话失败，其余四话排队
	h := dlHarness(t, nil)
	h.connect()
	h.until("下载", func() bool { return h.queueLoaded() && h.tt.HasText("下载分组") })
	for _, s := range []string{"6 个任务", "虚构作品 1，第 2 话，下载失败", "虚构作品 1，第 1 话，40%", "第 1 话 · 2 / 5 页", "虚构作品 2，第 1 话，排队中"} {
		if !h.tt.HasText(s) {
			t.Errorf("下载模块没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	// 只放三行
	if h.tt.HasText("虚构作品 2，第 2 话，排队中") {
		t.Error("超过三行了")
	}
	// 失败的排最前，然后是下载中
	fail, _ := h.tt.Find("虚构作品 1，第 2 话，下载失败")
	going, _ := h.tt.Find("虚构作品 1，第 1 话，40%")
	if fail.Y >= going.Y {
		t.Errorf("失败的 %v 没排在下载中的 %v 前面", fail, going)
	}
}

func TestHomeDownloadState(t *testing.T) {
	running := &downloads{running: true}
	paused := &downloads{}
	cases := []struct {
		q     *downloads
		d     download
		state string
		pct   float32
	}{
		{running, download{state: api.DownloadStateDownloading, progress: 0.4}, "40%", 0.4},
		{paused, download{state: api.DownloadStateDownloading, progress: 0.4}, "已暂停", 0.4},
		{running, download{state: api.DownloadStateQueued}, "排队中", 0},
		{running, download{state: api.DownloadStateFinished, progress: 1}, "刚下完", 1},
		{running, download{state: api.DownloadStateError, progress: 0.3, tries: 3}, "下载失败", 0},
		{running, download{state: api.DownloadStateDownloading, progress: 1.2}, "100%", 1},
	}
	for _, c := range cases {
		if s, p := homeDownloadState(c.q, c.d); s != c.state || p != c.pct {
			t.Errorf("%v：%q %v，想要 %q %v", c.d.state, s, p, c.state, c.pct)
		}
	}
}

func TestHomeDownloadsFinishedFillsLastRow(t *testing.T) {
	h := dlHarness(t, []apitest.Download{
		{Manga: 2, Chapter: apitest.ChapterID(2, 1), State: "FINISHED", Progress: 1},
		{Manga: 1, Chapter: apitest.ChapterID(1, 1), State: "QUEUED"},
	})
	h.connect()
	h.until("下载", func() bool { return h.queueLoaded() && h.tt.HasText("下载分组") })
	for _, s := range []string{"1 个任务", "虚构作品 1，第 1 话，排队中", "虚构作品 2，第 1 话，刚下完"} {
		if !h.tt.HasText(s) {
			t.Errorf("没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	queued, _ := h.tt.Find("虚构作品 1，第 1 话，排队中")
	done, _ := h.tt.Find("虚构作品 2，第 1 话，刚下完")
	if done.Y <= queued.Y {
		t.Error("下完的该排在没下完的后面")
	}
}

func TestHomeDownloadsAllGoesToDownloads(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("下载", func() bool { return h.tt.HasText("去下载页") })
	h.click("去下载页")
	h.until("下载页", func() bool { return h.a.section == sectionDownload && h.tt.HasText("正在下载分组") })
}

func TestHomeDownloadsRowOpensDetailAndReturns(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("下载", func() bool { return h.tt.HasText("虚构作品 1，第 1 话，40%") })
	h.click("虚构作品 1，第 1 话，40%")
	h.until("详情", func() bool { return h.a.detail != nil && h.a.detail.m.id == 1 && h.tt.HasText("返回首页") })
	if d := h.a.detail; d.slot != "dl:1001" || d.slotR != miniR {
		t.Errorf("从下载行打开的详情记的那一格 %q、圆角 %v", d.slot, d.slotR)
	}
	h.click("返回首页")
	h.until("回到首页", func() bool { return h.a.detail == nil && h.a.section == sectionHome && h.tt.HasText("下载分组") })
}

// 首页露着下载模块时队列接着轮询：服务端那边变了，模块跟着变；都下完了模块收起来
func TestHomeDownloadsFollowQueue(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("下载", func() bool { return h.tt.HasText("虚构作品 1，第 1 话，40%") })
	q := apitest.FakeQueue(3)
	q[0].Progress = 0.8
	h.fake.SetQueue(q)
	h.until("进度跟着走", func() bool {
		return h.tt.HasText("虚构作品 1，第 1 话，80%") && h.tt.HasText("第 1 话 · 4 / 5 页")
	})
	h.fake.SetQueue([]apitest.Download{{Manga: 1, Chapter: apitest.ChapterID(1, 1), State: "FINISHED", Progress: 1}})
	h.until("都下完了", func() bool { return h.queueLoaded() && !h.tt.HasText("下载分组") })

	// 闲着时只在首页隔很久才取；进下载页立刻重取，不等那一轮
	before := h.fake.Requests("Downloads")
	h.runFor(300 * time.Millisecond)
	if n := h.fake.Requests("Downloads") - before; n > 0 {
		t.Errorf("队列闲着，首页 0.3 秒里还取了 %d 次（下载页隔 %v 取一次）", n, downloadsPoll)
	}
	h.fake.SetQueue(apitest.FakeQueue(3))
	h.a.section = sectionDownload
	h.until("下载页立刻重取", func() bool { return h.fake.Requests("Downloads") > before && h.tt.HasText("正在下载分组") })

	// 藏起来了、或在别的页：不再跟着取
	h.a.section = sectionHome
	h.a.cfg.Home.Hidden = append(h.a.cfg.Home.Hidden, "downloads")
	h.runFor(200 * time.Millisecond)
	before = h.fake.Requests("Downloads")
	h.runFor(300 * time.Millisecond)
	if n := h.fake.Requests("Downloads") - before; n > 0 {
		t.Errorf("藏起来了还取了 %d 次", n)
	}
}

// 首页上取坏了一次：切到别的页再回来照样重取，不卡在取坏之前
func TestHomeDownloadsRecoverAfterFailure(t *testing.T) {
	h := dlHarness(t, nil)
	h.fake.FailDownload("Downloads", 1)
	h.connect()
	h.until("取坏了", func() bool { return h.homeLoaded() && h.a.downloads != nil && h.a.downloads.err != "" })
	h.a.section = sectionHistory
	h.runFor(100 * time.Millisecond)
	h.a.section = sectionHome
	h.until("回首页重取", func() bool { return h.queueLoaded() && h.tt.HasText("下载分组") && h.a.downloads.err == "" })
}

// 窗口藏到托盘时不轮询，回来那一帧接着取
func TestHomeDownloadsPauseWhileAway(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("下载", func() bool { return h.tt.HasText("虚构作品 1，第 1 话，40%") })
	h.a.awayState.away = true
	h.runFor(100 * time.Millisecond)
	before := h.fake.Requests("Downloads")
	h.runFor(300 * time.Millisecond)
	if n := h.fake.Requests("Downloads") - before; n > 0 {
		t.Errorf("藏到托盘了还取了 %d 次", n)
	}
	q := apitest.FakeQueue(3)
	q[0].Progress = 0.8
	h.fake.SetQueue(q)
	h.a.awayState.away = false
	h.until("回来接着取", func() bool { return h.tt.HasText("虚构作品 1，第 1 话，80%") })
}
