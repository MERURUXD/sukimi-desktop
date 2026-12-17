package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 窗口藏着时到的提示留在队里，等窗口回来才开始计时。
func TestFailureArrivingWhileHiddenShowsOnReturn(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.tt.SetWindowHidden(true)
	h.a.fail("测试失败")
	h.tt.Frame()
	h.tt.Advance(3 * failLife)
	h.tt.Frame()
	h.tt.SetWindowHidden(false)
	if h.failures() != 1 || h.shownText("测试失败") == "" {
		t.Fatalf("藏着时到的失败回来看不到：%q", h.tt.Texts())
	}
	h.tt.Advance(failLife)
	if h.failures() != 0 {
		t.Fatal("失败提示到时没有收起")
	}
}

// 提示叠在内容上，不把页面往下推，也不跟着换页留在页顶。
func TestFailureDoesNotShiftPage(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.click(zh.NavUpdates())
	h.until("更新页", func() bool { return h.tt.HasText(zh.UpdatesCheck()) })
	before, _ := h.tt.Find(zh.UpdatesCheck())
	h.a.fail(zh.LibraryFavoriteFailed("网络错误"))
	if h.failures() != 1 {
		t.Fatal("没有显示失败提示")
	}
	after, _ := h.tt.Find(zh.UpdatesCheck())
	if before != after {
		t.Fatalf("失败提示把页面推动了：%v → %v", before, after)
	}
}

func TestSayIsNotFailure(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.a.say(zh.OfflineAlreadySaved())
	if h.shownText(zh.OfflineAlreadySaved()) == "" || h.failures() != 0 {
		t.Fatalf("普通提示：%q", h.tt.Texts())
	}
	h.tt.Advance(5 * time.Second)
	if h.shownText(zh.OfflineAlreadySaved()) != "" {
		t.Fatal("普通提示没有自动收起")
	}
}

// 阅读器开着时书签出错只在阅读器顶栏说，退出后底部不再冒出同一条。
func TestBookmarkErrorInReaderNotRepeated(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.a.reader != nil })
	h.a.bookmarkNotice(h.a.reader.d, zh.DetailBookmarkAccountUnavailable())
	if h.a.reader.bookmarkError == "" || h.failures() != 0 {
		t.Fatalf("阅读器开着：顶栏 %q，底部失败 %d 条", h.a.reader.bookmarkError, h.failures())
	}
	d := h.a.reader.d
	h.a.reader, h.a.screen = nil, screenMain
	h.a.bookmarkNotice(d, zh.DetailBookmarkAccountUnavailable())
	if h.failures() != 1 {
		t.Fatalf("阅读器关着时书签出错应在底部提示：%d 条", h.failures())
	}
}

// 换会话后旧会话的提示（尤其带重试的下载失败）全部作废，排着的也不再交出。
func TestSessionResetClearsToasts(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	cmd := downloadCommand{kind: downloadEnqueue, ids: []int{1}}
	h.a.downloadNotice("")
	h.a.downloads.failed, h.a.downloads.actionErr = &cmd, func(locales.Messages) string { return "连接被拒绝" }
	if h.failures() != 1 || !h.tt.HasText(zh.DownloadsRetryAction()) {
		t.Fatalf("下载失败提示：%q", h.tt.Texts())
	}
	h.a.fail("排着的旧提示")
	h.a.resetSession()
	h.tt.Frame()
	if h.failures() != 0 || h.tt.HasText(zh.DownloadsRetryAction()) || h.tt.HasText("排着的旧提示") {
		t.Fatalf("换会话后旧提示还在：%q", h.tt.Texts())
	}
}

// 阅读器开着时下载命令结束，进度提示也要换成结果。
func TestDownloadFeedbackUpdatesInReader(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	cmd := downloadCommand{kind: downloadEnqueue, ids: []int{1}}
	h.a.downloadNotice("")
	h.a.downloads.command = &cmd
	progress := cmd.progress(zh)
	if h.shownText(progress) == "" {
		t.Fatal("没有显示进度")
	}
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.a.downloads.command, h.a.downloads.notice = nil, zh.DownloadsSelectedAlreadyDownloaded()
	if h.shownText(progress) != "" || h.shownText(zh.DownloadsSelectedAlreadyDownloaded()) == "" {
		t.Fatalf("阅读器里进度没换成结果：%q", h.tt.Texts())
	}
}

// 书签出错时亮出顶栏把错误说给用户，随后顶栏照常收起；翻页后不再带着这条错误。
func TestBookmarkErrorDoesNotPinReaderBar(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText(zh.ReaderBack()) })
	h.tt.Advance(barIdle + time.Second)
	act(func() { h.a.bookmarkNotice(h.a.reader.d, zh.DetailBookmarkAccountUnavailable()) })()
	h.tt.Frame()
	if !h.tt.HasText(zh.DetailBookmarkAccountUnavailable()) {
		t.Fatalf("出错时顶栏没把错误亮出来；界面文字 %q", h.tt.Texts())
	}
	h.tt.Advance(barIdle + time.Second)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Error("书签出错后顶栏一直不收起")
	}
	h.tt.Key(0, ui.KeyPageDown)
	if h.a.reader.bookmarkError != "" {
		t.Error("翻页后还留着书签错误")
	}
}

// 提示条叠在当前挂着的底栏上面：进多选时抬高，退出多选后落回原处，不留着已拆掉的多选栏高度。
func TestToastFollowsMountedBottomBars(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), 720)
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	toastY := func(text string) float32 {
		h.post(func() { act(func() { h.a.say(text) })() })
		h.until("提示 "+text, func() bool { return h.tt.HasText(text) })
		h.tt.Advance(time.Second)
		b, _ := h.tt.Find(text)
		return b.Y
	}
	before := toastY("虚构提示 1")
	act(func() { h.a.togglePicking() })()
	h.until("多选栏", func() bool { return h.a.bottomFloor() > 0 })
	if during := toastY("虚构提示 2"); during >= before {
		t.Errorf("多选时提示条没有让开底栏：之前 y=%v，多选时 y=%v", before, during)
	}
	act(func() { h.a.togglePicking() })()
	h.until("退出多选", func() bool { return h.a.bottomFloor() == 0 })
	if after := toastY("虚构提示 3"); after != before {
		t.Errorf("退出多选后提示条没回原处：之前 y=%v，之后 y=%v", before, after)
	}
}

func TestToastCapsuleReveal(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		epoch = ui.NewSignal(0)
		a := &app{screen: screenReader}
		tt := ui.NewTester(a.toastView, 640, 180)
		setPrefs(tt, ui.Preferences{ReduceMotion: reduced, TextScale: 1})
		tt.Frame()
		bg := tt.Image().RGBAAt(0, 0)
		span := func() (int, int) {
			img := tt.Image()
			lo, hi := img.Bounds().Dx(), 0
			for y := 0; y < img.Bounds().Dy(); y++ {
				for x := 0; x < img.Bounds().Dx(); x++ {
					if colorGap(bg, img.RGBAAt(x, y)) > 12 {
						lo = min(lo, x)
						hi = max(hi, x)
					}
				}
			}
			return lo, max(0, hi-lo+1)
		}
		a.say("一条足够长的虚构通知，用来观察胶囊从中心展开")
		tt.Frame()
		tt.Advance(180 * time.Millisecond)
		left, early := span()
		tt.Advance(130 * time.Millisecond)
		_, mid := span()
		tt.Advance(time.Second)
		_, full := span()
		tt.Close()
		if reduced {
			if full == 0 || early < full*9/10 {
				t.Errorf("减少动画时应直接显示整条提示，宽度 %d → %d", early, full)
			}
			continue
		}
		if early < 12 || early > barH+4 || left+early/2 < 316 || left+early/2 > 324 {
			t.Errorf("图标应先在中间单独出现，左边 %d，宽度 %d", left, early)
		}
		if !(early < mid && mid < full) {
			t.Errorf("提示没有分阶段横向展开，宽度 %d → %d → %d", early, mid, full)
		}
	}
}

func TestToastStackInputAndTimeout(t *testing.T) {
	epoch = ui.NewSignal(0)
	a := &app{screen: screenReader}
	clicks := 0
	tt := ui.NewTester(func() {
		ui.Button("底层操作").OnClick(func() { clicks++ })
		a.toastView()
	}, 640, 300)
	defer tt.Close()
	tt.Frame()
	a.sayFor("先到的提示", 2*time.Second)
	tt.Frame()
	tt.Advance(time.Second)
	before, _ := tt.Find("先到的提示")
	a.sayAction("后到的提示", "撤销测试", undoLife, func() { clicks += 10 })
	tt.Frame()
	tt.Advance(650 * time.Millisecond)
	after, ok := tt.Find("先到的提示")
	if !ok || after.Y >= before.Y {
		t.Fatalf("新提示没有把旧提示上移 %v → %v", before, after)
	}
	if err := tt.Hover("撤销测试"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(undoLife)
	if !tt.HasText("先到的提示") {
		t.Fatal("悬停时旧提示过期")
	}
	if err := tt.Click("撤销测试"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("底层操作"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if clicks != 11 || tt.HasText("先到的提示") || tt.HasText("后到的提示") {
		t.Fatalf("点击结果 %d，剩余 %v", clicks, tt.Texts())
	}
}
