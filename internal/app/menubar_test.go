package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

// menuBarTester 在主界面之外另建一个 Tester 画菜单栏面板，同正式版两个窗口读同一个 app。
func menuBarTester(h *harness) (*ui.Tester, *int) {
	closed := new(int)
	tt := ui.NewTesterWith(func() { h.a.menuBarView(func() { *closed++ }) }, mbW, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
		Now:         h.fake.Now,
	})
	h.t.Cleanup(tt.Close)
	return tt, closed
}

func barUntil(h *harness, bar *ui.Tester, what string, cond func() bool) {
	h.t.Helper()
	h.until(what, func() bool {
		bar.Frame()
		return cond()
	})
}

func TestMenuBarContinuesReadingWithoutHome(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	bar, closed := menuBarTester(h)
	act(h.a.mbOpened)()
	barUntil(h, bar, "面板列出最近阅读与下载", func() bool {
		return bar.HasText("虚构作品 1") && bar.HasText(zh.MenuBarDownloading(5))
	})
	if !bar.HasText(serverHost(zh, h.a.server)) {
		t.Errorf("状态行没写服务器：%q", bar.Texts())
	}
	if err := bar.Click("虚构作品 1"); err != nil {
		t.Fatal(err)
	}
	if *closed != 1 {
		t.Errorf("点了作品面板没收起：%d", *closed)
	}
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 2 话") })
}

func TestMenuBarRowsRouteThroughLinks(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	bar, closed := menuBarTester(h)
	act(h.a.mbOpened)()
	barUntil(h, bar, "下载行", func() bool { return bar.HasText(zh.MenuBarDownloading(5)) })
	if err := bar.Click(zh.MenuBarDownloading(5)); err != nil {
		t.Fatal(err)
	}
	h.until("下载页", func() bool { return h.a.section == sectionDownload })
	if err := bar.Click(zh.NavSettings()); err != nil {
		t.Fatal(err)
	}
	h.until("设置页", func() bool { return h.a.section == sectionSettings })
	if *closed != 2 {
		t.Errorf("每次点入口都该收起面板：%d", *closed)
	}
}

func TestMenuBarSignedOut(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	bar, closed := menuBarTester(h)
	act(h.a.mbOpened)()
	barUntil(h, bar, "未登录", func() bool { return bar.HasText(zh.MenuBarSignedOut()) && bar.HasText(zh.MenuBarNoReads()) })
	if bar.HasText(zh.UpdatesCheck()) {
		t.Error("没连上不该能检查更新")
	}
	if err := bar.Click(zh.NavSettings()); err != nil {
		t.Fatal(err)
	}
	if *closed != 1 || h.a.pendingLink == nil || h.a.pendingLink.kind != deepSettings {
		t.Fatalf("没进主界面时去设置要排着：closed=%d pending=%+v", *closed, h.a.pendingLink)
	}
	h.connect()
	h.until("连上后到设置", func() bool { return h.a.screen == screenMain && h.a.section == sectionSettings })
}

// 窗口关到后台时下载队列放慢；面板开着有人看，照活跃间隔取。
func TestDownloadsPollFastWhileMenuBarOpen(t *testing.T) {
	a := &app{windowAway: true, section: sectionHome}
	q := &downloads{loaded: true, queue: []download{{chapter: 1, state: backend.DownloadQueued}}}
	if !a.downloadsSlow(q) {
		t.Fatal("窗口在后台应放慢")
	}
	a.mbOpen = true
	if a.downloadsSlow(q) {
		t.Error("面板开着、队列在排时应按活跃间隔取")
	}
}
