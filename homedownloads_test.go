package main

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// 隐藏其余模块以避免同名封面干扰点击
func dlHarness(t *testing.T, q []apitest.Download) *harness {
	t.Helper()
	h := homeHarness(t)
	h.a.cfg.Home.Hidden = []string{"week", "stats", "stale", "later", "random"}
	if q != nil {
		h.fake.SetQueue(q)
	}
	return h
}

// 下载队列轮询使用真实时钟而非 Tester 虚拟时钟，故等待真实流逝 d 时长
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
		if h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads())) {
			t.Errorf("%s：首页还有下载模块", c.name)
		}
	}
}

func TestHomeDownloadsRows(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("下载", func() bool { return h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads())) })
	for _, s := range []string{
		zh.HomeDownloadTasks(6),
		zh.HomeDownloadRowLabel("虚构作品 1", "第 2 话", zh.HomeDownloadFailed()),
		zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%"),
		"第 1 话" + zh.HomeDownloadProgress(2, 5),
		zh.HomeDownloadRowLabel("虚构作品 2", "第 1 话", zh.HomeDownloadQueued()),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("下载模块没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	if !h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 2", "第 2 话", zh.HomeDownloadQueued())) ||
		h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 3", "第 1 话", zh.HomeDownloadQueued())) {
		t.Error("一列该正好排 4 行")
	}
	if h.tt.HasText(zh.HomeDownloadTasks(6) + " · " + zh.HomeDownloadPaused()) {
		t.Error("下载器开着，摘要不该写已暂停")
	}
	fail, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 1", "第 2 话", zh.HomeDownloadFailed()))
	going, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%"))
	if fail.Y >= going.Y {
		t.Errorf("失败的 %v 没排在下载中的 %v 前面", fail, going)
	}
}

func TestHomeDLCols(t *testing.T) {
	cases := []struct {
		card       float32
		rows, cols int
		colW       float32
	}{
		{398, 4, 1, 358},
		{576, 4, 1, 480},
		{816, 8, 2, 376},
		{816, 3, 1, 480},
		{1156, 12, 3, 356},
		{1636, 10, 3, 480},
		{1636, 16, 4, 381},
	}
	for _, c := range cases {
		w := c.card - 2*homeCardPad
		if fit := homeDLFit(w) * homeDLPerCol; c.rows > fit {
			t.Fatalf("卡宽 %v 最多 %d 行，用例给了 %d", c.card, fit, c.rows)
		}
		if n, colW := homeDLCols(w, c.rows); n != c.cols || colW != c.colW {
			t.Errorf("卡宽 %v、%d 行：%d 列 × %v，想要 %d 列 × %v", c.card, c.rows, n, colW, c.cols, c.colW)
		}
	}
}

func TestHomeDownloadsColumns(t *testing.T) {
	h := dlHarness(t, nil)
	h.a.cfg.Home.Size = map[string]home.Span{"downloads": home.Full}
	h.tt.Resize(float32(1100), float32(900))
	h.connect()
	h.until("下载", func() bool {
		return h.queueLoaded() && h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 3", "第 1 话", zh.HomeDownloadQueued()))
	})
	first, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 1", "第 2 话", zh.HomeDownloadFailed()))
	fourth, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 2", "第 2 话", zh.HomeDownloadQueued()))
	fifth, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 3", "第 1 话", zh.HomeDownloadQueued()))
	if fourth.X != first.X || fourth.Y <= first.Y {
		t.Errorf("前 4 行该竖着排在第一列：第 1 行 %v，第 4 行 %v", first, fourth)
	}
	if fifth.X <= first.X || fifth.Y != first.Y {
		t.Errorf("第 5 行该排到第二列顶上：第 1 行 %v，第 5 行 %v", first, fifth)
	}
	if _, colW := homeDLCols(1100-pageLeft-shelfRight-2*homeCardPad, 6); fifth.X-first.X != colW+homeDLColGap {
		t.Errorf("两列错开 %v，想要列宽 %v 加列距 %v", fifth.X-first.X, colW, homeDLColGap)
	}
}

func TestHomeDownloadsPausedMeta(t *testing.T) {
	h := dlHarness(t, nil)
	h.fake.DownloaderStopped = true
	h.connect()
	h.until("下载", func() bool { return h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads())) })
	for _, s := range []string{
		zh.HomeDownloadTasks(6) + " · " + zh.HomeDownloadPaused(),
		zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", zh.HomeDownloadPaused()),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("暂停时没有 %q；界面文字 %q", s, h.tt.Texts())
		}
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
		{running, download{state: backend.DownloadDownloading, progress: 0.4}, "40%", 0.4},
		{paused, download{state: backend.DownloadDownloading, progress: 0.4}, zh.HomeDownloadPaused(), 0.4},
		{running, download{state: backend.DownloadQueued}, zh.HomeDownloadQueued(), 0},
		{running, download{state: backend.DownloadFinished, progress: 1}, zh.HomeDownloadJustFinished(), 1},
		{running, download{state: backend.DownloadFailed, progress: 0.3, tries: 3}, zh.HomeDownloadFailed(), 0},
		{running, download{state: backend.DownloadDownloading, progress: 1.2}, "100%", 1},
	}
	m := locales.In("zh-Hans")
	for _, c := range cases {
		if s, p := homeDownloadState(m, c.q, c.d); s != c.state || p != c.pct {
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
	h.until("下载", func() bool { return h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads())) })
	for _, s := range []string{
		zh.HomeDownloadTasks(1),
		zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", zh.HomeDownloadQueued()),
		zh.HomeDownloadRowLabel("虚构作品 2", "第 1 话", zh.HomeDownloadJustFinished()),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	queued, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", zh.HomeDownloadQueued()))
	done, _ := h.tt.Find(zh.HomeDownloadRowLabel("虚构作品 2", "第 1 话", zh.HomeDownloadJustFinished()))
	if done.Y <= queued.Y {
		t.Error("下完的该排在没下完的后面")
	}
}

func TestHomeDownloadsAllGoesToDownloads(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("下载", func() bool { return h.tt.HasText(zh.HomeGoDownloads()) })
	h.click(zh.HomeGoDownloads())
	h.until("下载页", func() bool {
		return h.a.section == sectionDownload && h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupDownloading()))
	})
}

func TestHomeDownloadsRowOpensDetailAndReturns(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("下载", func() bool {
		return h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%"))
	})
	h.click(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%"))
	h.until("详情", func() bool {
		return h.a.detail != nil && h.a.detail.m.id == 1 && h.tt.HasText(zh.DetailBackTo(zh.NavHome()))
	})
	if d := h.a.detail; d.slot != "dl:1001" || d.slotR != miniR {
		t.Errorf("从下载行打开的详情记的那一格 %q、圆角 %v", d.slot, d.slotR)
	}
	h.click(zh.DetailBackTo(zh.NavHome()))
	h.until("回到首页", func() bool {
		return h.a.detail == nil && h.a.section == sectionHome && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads()))
	})
}

func TestHomeDownloadsFollowQueue(t *testing.T) {
	heavyTest(t)
	h := dlHarness(t, nil)
	h.connect()
	h.until("下载", func() bool { return h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%")) })
	q := apitest.FakeQueue(3)
	q[0].Progress = 0.8
	h.fake.SetQueue(q)
	h.until("进度跟着走", func() bool {
		return h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "80%")) &&
			h.tt.HasText("第 1 话"+zh.HomeDownloadProgress(4, 5))
	})
	// 队列里还有在排的任务：仍按活跃间隔取
	h.fake.SetQueue([]apitest.Download{{Manga: 1, Chapter: apitest.ChapterID(1, 1), State: "FINISHED", Progress: 1}})
	h.until("都下完了", func() bool {
		return h.queueLoaded() && !h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads()))
	})

	// 队列没有在排的任务时降频：把空闲间隔拉到一小时之外，确认这期间不再按活跃间隔取
	oldIdle := downloadsIdlePoll
	downloadsIdlePoll = time.Hour
	t.Cleanup(func() { downloadsIdlePoll = oldIdle })
	h.a.loadDownloads()
	h.until("按空闲间隔重排", func() bool { return !h.a.downloads.loading })
	h.a.downloads.pollID++
	h.a.scheduleDownloads(h.a.downloads)
	before := h.fake.Requests("Downloads")
	h.runFor(300 * time.Millisecond)
	if n := h.fake.Requests("Downloads") - before; n > 0 {
		t.Errorf("队列没有在排的任务，0.3 秒里还取了 %d 次（空闲时按 %v 取一次）", n, oldIdle)
	}
	h.fake.SetQueue(apitest.FakeQueue(3))
	act(func() { h.a.section = sectionDownload })()
	h.until("下载页立刻重取", func() bool {
		return h.fake.Requests("Downloads") > before && h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupDownloading()))
	})
	// 队列里没有在排的任务、又不在下载页时按空闲间隔取；模块藏起来后不能退回活跃间隔
	h.fake.SetQueue([]apitest.Download{})
	act(func() { h.a.section = sectionHome })()
	h.a.cfg.Home.Hidden = append(h.a.cfg.Home.Hidden, "downloads")
	h.until("队列清空", func() bool {
		return h.a.downloads.pending() == 0 && !h.a.downloads.loading && len(h.a.downloads.queue) == 0
	})
	h.a.downloads.pollID++
	h.a.scheduleDownloads(h.a.downloads)
	before = h.fake.Requests("Downloads")
	h.runFor(300 * time.Millisecond)
	if n := h.fake.Requests("Downloads") - before; n > 0 {
		t.Errorf("下载模块藏起来了，0.3 秒里还取了 %d 次（空闲时按 %v 取一次）", n, downloadsIdlePoll)
	}
}

func TestHomeDownloadsRecoverAfterFailure(t *testing.T) {
	h := dlHarness(t, nil)
	h.fake.FailDownload("Downloads", 1)
	h.connect()
	// 不等 NSFW 标记：标记读到前队列可能已经自己重取好了
	h.until("取坏了", func() bool {
		return h.a.homePage != nil && h.a.homePage.loaded && h.a.downloads != nil && h.a.downloads.err != nil
	})
	act(func() { h.a.section = sectionHistory })()
	h.runFor(100 * time.Millisecond)
	act(func() { h.a.section = sectionHome })()
	h.until("回首页重取", func() bool {
		return h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads())) && h.a.downloads.err == nil
	})
}

func TestHomeDownloadsPauseWhileAway(t *testing.T) {
	h := dlHarness(t, nil)
	h.connect()
	h.until("下载", func() bool { return h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "40%")) })
	// 队列还在下也要放慢：藏起来没人看。downloadsPoll 在测试里是 20ms、空闲间隔仍是 30 秒，
	// 一旦按活跃间隔取，0.3 秒能取十几次。先等在途的那一轮落地并按离窗重排。
	h.a.leaveWindow()
	h.until("按离窗重排", func() bool { return h.a.downloads.slow && !h.a.downloads.loading })
	before := h.fake.Requests("Downloads")
	h.runFor(300 * time.Millisecond)
	if n := h.fake.Requests("Downloads") - before; n > 0 {
		t.Errorf("藏到托盘了，0.3 秒里还取了 %d 次", n)
	}
	// 回到窗口不等那一整轮空闲间隔，马上取到新进度
	q := apitest.FakeQueue(3)
	q[0].Progress = 0.8
	h.fake.SetQueue(q)
	h.a.backToWindow()
	h.until("回来接着取", func() bool {
		return h.tt.HasText(zh.HomeDownloadRowLabel("虚构作品 1", "第 1 话", "80%"))
	})
}

func TestHomeDownloadsHideNSFW(t *testing.T) {
	h := dlHarness(t, nil)
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)), "1")
	h.connect()
	h.until("下载模块", func() bool {
		return h.homeLoaded() && h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads()))
	})
	if h.hasTextLike("虚构作品 1，", "") {
		t.Fatal("首页下载模块里还有隐藏的 NSFW 作品")
	}
	if !h.hasTextLike("虚构作品 2，", "") {
		t.Fatal("没标 NSFW 的下载也不见了")
	}
	act(func() { h.a.cfg.NSFWHide = "off" })()
	h.settle()
	if !h.hasTextLike("虚构作品 1，", "") {
		t.Fatal("关掉隐藏后那部的下载没回来")
	}
}

func TestHomeDownloadsHideNSFWSourceOutsideLibrary(t *testing.T) {
	h := dlHarness(t, nil)
	// 假作品 2 属于图源 3；拿出书库后只能靠队列带回的图源判断
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWSourceKey("3")), "1")
	h.connect()
	h.until("下载模块", func() bool {
		return h.homeLoaded() && h.queueLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleDownloads()))
	})
	h.a.mangas = slices.DeleteFunc(h.a.mangas, func(m *manga) bool { return m.id == 2 })
	delete(h.a.strays, 2)
	h.a.libraryRev++
	h.settle()
	if h.hasTextLike("虚构作品 2，", "") {
		t.Fatal("整源标了 NSFW、不在书库的作品还出现在首页下载模块")
	}
}
