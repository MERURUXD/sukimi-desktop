package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// Keep notices queued while the window is hidden. Their timers start only when the window returns.
func TestFailureArrivingWhileHiddenShowsOnReturn(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.tt.SetWindowHidden(true)
	h.a.fail("测试失败")
	h.tt.Frame()
	h.tt.Advance(3 * failLife)
	h.tt.Frame()
	h.tt.SetWindowHidden(false)
	if h.failures() != 1 || h.shownText("测试失败") == "" {
		t.Fatalf("failure that arrived while hidden was missing on return: %q", h.tt.Texts())
	}
	h.tt.Advance(failLife)
	if h.failures() != 0 {
		t.Fatal("failure notice did not disappear when its timer expired")
	}
}

// Overlay notices on the content without pushing it down or leaving a notice at the top of the next page.
func TestFailureDoesNotShiftPage(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.click(zh.NavUpdates())
	h.until("Updates page", func() bool { return h.tt.HasText(zh.UpdatesCheck()) })
	before, _ := h.tt.Find(zh.UpdatesCheck())
	h.a.fail(zh.ShelfPutFailed("特别关心", "网络错误"))
	if h.failures() != 1 {
		t.Fatal("failure notice was not shown")
	}
	after, _ := h.tt.Find(zh.UpdatesCheck())
	if before != after {
		t.Fatalf("failure notice shifted the page: %v → %v", before, after)
	}
}

func TestSayIsNotFailure(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.a.say(zh.OfflineAlreadySaved())
	if h.shownText(zh.OfflineAlreadySaved()) == "" || h.failures() != 0 {
		t.Fatalf("unexpected ordinary notice: %q", h.tt.Texts())
	}
	h.tt.Advance(5 * time.Second)
	if h.shownText(zh.OfflineAlreadySaved()) != "" {
		t.Fatal("ordinary notice did not disappear automatically")
	}
}

// Show bookmark errors only in the reader toolbar while reading. Do not show the same notice below after leaving the reader.
func TestBookmarkErrorInReaderNotRepeated(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.a.reader != nil })
	h.a.bookmarkNotice(h.a.reader.d, locales.Messages.DetailBookmarkAccountUnavailable)
	if h.a.reader.bookmarkError == nil || h.failures() != 0 {
		t.Fatalf("reader open: top bar %v, bottom failures %d", h.a.reader.bookmarkError, h.failures())
	}
	d := h.a.reader.d
	h.a.reader, h.a.screen = nil, screenMain
	h.a.bookmarkNotice(d, locales.Messages.DetailBookmarkAccountUnavailable)
	if h.failures() != 1 {
		t.Fatalf("bookmark error with the reader closed should appear at the bottom; got %d notices", h.failures())
	}
}

// A session switch discards all old-session notices, including queued ones and especially failed downloads with Retry.
func TestSessionResetClearsToasts(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	cmd := downloadCommand{kind: downloadEnqueue, ids: []int{1}}
	h.a.downloadNotice(nil)
	h.a.downloads.failed, h.a.downloads.actionErr = &cmd, func(locales.Messages) string { return "连接被拒绝" }
	if h.failures() != 1 || !h.tt.HasText(zh.DownloadsRetryAction()) {
		t.Fatalf("unexpected download failure notice: %q", h.tt.Texts())
	}
	h.a.fail("排着的旧提示")
	h.a.resetSession()
	h.tt.Frame()
	if h.failures() != 0 || h.tt.HasText(zh.DownloadsRetryAction()) || h.tt.HasText("排着的旧提示") {
		t.Fatalf("old notice remained after changing sessions: %q", h.tt.Texts())
	}
}

// When a download command completes while reading, replace pending feedback with the result.
func TestDownloadFeedbackUpdatesInReader(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	cmd := downloadCommand{kind: downloadEnqueue, ids: []int{1}}
	h.a.downloadNotice(nil)
	h.a.downloads.command = &cmd
	progress := cmd.progress(zh)
	if h.shownText(progress) == "" {
		t.Fatal("progress was not shown")
	}
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.a.downloads.command, h.a.downloads.notice = nil, locales.Messages.DownloadsSelectedAlreadyDownloaded
	if h.shownText(progress) != "" || h.shownText(zh.DownloadsSelectedAlreadyDownloaded()) == "" {
		t.Fatalf("reader progress notice did not change to a result: %q", h.tt.Texts())
	}
}

// Show the toolbar to report a bookmark error, then let it hide normally. Do not carry the error onto the next page.
func TestBookmarkErrorDoesNotPinReaderBar(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText(zh.ReaderBack()) })
	h.tt.Advance(barIdle + time.Second)
	act(func() { h.a.bookmarkNotice(h.a.reader.d, locales.Messages.DetailBookmarkAccountUnavailable) })()
	h.tt.Frame()
	if !h.tt.HasText(zh.DetailBookmarkAccountUnavailable()) {
		t.Fatalf("top bar did not show the error; visible text: %q", h.tt.Texts())
	}
	h.tt.Advance(barIdle + time.Second)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Error("top bar did not hide after a bookmark error")
	}
	h.tt.Key(0, ui.KeyPageDown)
	if h.a.reader.bookmarkError != nil {
		t.Error("bookmark error remained after turning the page")
	}
}

// Position the notice above the current footer: raise it in multi-select and lower it on exit without retaining the old footer height.
func TestToastFollowsMountedBottomBars(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), 720)
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	toastY := func(text string) float32 {
		h.post(func() { act(func() { h.a.say(text) })() })
		h.until("notice "+text, func() bool { return h.tt.HasText(text) })
		h.tt.Advance(time.Second)
		b, _ := h.tt.Find(text)
		return b.Y
	}
	before := toastY("虚构提示 1")
	act(func() { h.a.togglePicking() })()
	h.until("selection toolbar", func() bool { return h.a.bottomFloor() > 0 })
	if during := toastY("虚构提示 2"); during >= before {
		t.Errorf("toast did not move clear of the selection bar: before y=%v, while selecting y=%v", before, during)
	}
	act(func() { h.a.togglePicking() })()
	h.until("exit selection mode", func() bool { return h.a.bottomFloor() == 0 })
	if after := toastY("虚构提示 3"); after != before {
		t.Errorf("toast did not return to its position after selection ended: before y=%v, after y=%v", before, after)
	}
}

func TestToastCapsuleReveal(t *testing.T) {
	t.Run("global", func(t *testing.T) { checkCapsuleReveal(t, false) })
	t.Run("reader", func(t *testing.T) { checkCapsuleReveal(t, true) })
}

func checkCapsuleReveal(t *testing.T, readerNotice bool) {
	for _, reduced := range []bool{false, true} {
		resetEpoch()
		a := &app{screen: screenReader}
		view := a.toastView
		height := barH
		if readerNotice {
			a.reader = &reader{mode: "ltr"}
			view = func() { a.readerNotice(func() bool { return false }, ui.NewSignal(float32(barH))) }
			height = noticeH
		}
		tt := ui.NewTester(view, 640, 180)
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
		if readerNotice {
			act(func() { a.cross(crossing{kind: crossUnsure}) })()
		} else {
			a.say("一条足够长的虚构通知，用来观察胶囊从中心展开")
		}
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
				t.Errorf("reduced motion should show the full toast immediately; width %d → %d", early, full)
			}
			continue
		}
		if early < 12 || early > height+4 || left+early/2 < 316 || left+early/2 > 324 {
			t.Errorf("icon should appear alone in the center first; left %d, width %d", left, early)
		}
		if !(early < mid && mid < full) {
			t.Errorf("toast did not expand horizontally in stages; width %d → %d → %d", early, mid, full)
		}
	}
}

func TestToastStackInputAndTimeout(t *testing.T) {
	resetEpoch()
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
		t.Fatalf("new toast did not move the older toast up: %v → %v", before, after)
	}
	if err := tt.Hover("撤销测试"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(undoLife)
	if !tt.HasText("先到的提示") {
		t.Fatal("older toast expired while hovered")
	}
	if err := tt.Click("撤销测试"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("底层操作"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if clicks != 11 || tt.HasText("先到的提示") || tt.HasText("后到的提示") {
		t.Fatalf("click result %d, remaining %v", clicks, tt.Texts())
	}
}

func TestToastErrorAlertDescriptionAndMenuQueue(t *testing.T) {
	t.Run("fail_emits_alert_without_moving_focus", func(t *testing.T) {
		resetEpoch()
		a := &app{screen: screenReader}
		tt := ui.NewTester(func() {
			ui.Button("保持焦点操作")
			a.toastView()
		}, 640, 300)
		defer tt.Close()
		tt.Frame()
		tt.UseScreenReader()
		tt.Frame()
		_ = tt.Alerts()

		btn, ok := tt.AccessByRole(ui.RoleButton, "保持焦点操作")
		if !ok {
			t.Fatal("focus anchor button not found")
		}
		tt.ClickAt(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
		tt.Frame()

		const msg = "虚构操作失败"
		a.fail(msg)
		tt.Frame()

		if _, ok := tt.AccessByRole(ui.RoleAlert, msg); !ok {
			t.Errorf("fail() toast missing RoleAlert node named %q", msg)
		}
		alerts := tt.Alerts()
		if !slices.ContainsFunc(alerts, func(s string) bool { return strings.Contains(s, msg) }) {
			t.Errorf("fail() toast did not emit Alert containing %q; got %v", msg, alerts)
		}
		if cur, ok := tt.AccessByRole(ui.RoleButton, "保持焦点操作"); !ok || !cur.Focused {
			t.Error("fail() toast moved focus away from anchor button")
		}
	})

	t.Run("error_toast_description_rendered_and_labeled", func(t *testing.T) {
		resetEpoch()
		a := &app{screen: screenReader}
		tt := ui.NewTester(a.toastView, 640, 300)
		defer tt.Close()
		tt.Frame()
		tt.UseScreenReader()
		tt.Frame()
		_ = tt.Alerts()

		const title = "虚构同步失败"
		const desc = "连接虚构服务端超时，请稍后重试"
		a.toast(ui.Toast{ID: "desc-err", Title: title, Description: desc, Type: toastError, Timeout: failLife})
		tt.Frame()

		wantLabel := joinDot(title, desc)
		if _, ok := tt.AccessByRole(ui.RoleAlert, wantLabel); !ok {
			t.Errorf("error toast with Description missing RoleAlert node named %q", wantLabel)
		}
		if !tt.HasText(title) || !tt.HasText(desc) {
			t.Errorf("error toast did not render both Title and Description; texts=%q", tt.Texts())
		}
		alerts := tt.Alerts()
		if !slices.ContainsFunc(alerts, func(s string) bool { return strings.Contains(s, title) && strings.Contains(s, desc) }) {
			t.Errorf("error toast Alert missing Title/Description; got %v", alerts)
		}
	})

	t.Run("outage_feedback_uses_role_alert", func(t *testing.T) {
		resetEpoch()
		a := &app{screen: screenReader}
		tt := ui.NewTester(func() {
			a.toastView()
			ui.Dynamic(func() {
				epoch.Get()
				a.outageFeedback()
			})
		}, 640, 300)
		defer tt.Close()
		tt.Frame()
		tt.UseScreenReader()
		tt.Frame()
		_ = tt.Alerts()

		act(func() { a.outage = true })()
		tt.Frame()
		tt.Frame()

		want := zh.ServerLost()
		if _, ok := tt.AccessByRole(ui.RoleAlert, want); !ok {
			t.Errorf("outage toast missing RoleAlert node named %q", want)
		}
		alerts := tt.Alerts()
		if !slices.ContainsFunc(alerts, func(s string) bool { return strings.Contains(s, want) }) {
			t.Errorf("outage toast did not emit Alert containing %q; got %v", want, alerts)
		}
	})

	t.Run("error_toast_queued_while_menu_open_alerts_on_close", func(t *testing.T) {
		resetEpoch()
		a := &app{screen: screenReader}
		tt := ui.NewTester(a.toastView, 640, 300)
		defer tt.Close()
		tt.Frame()
		tt.UseScreenReader()
		tt.Frame()
		_ = tt.Alerts()

		act(func() {
			a.menu = &popMenu{label: "虚构菜单", items: []menuItem{{label: "菜单项"}}}
		})()
		tt.Frame()

		const msg = "虚构菜单期间失败"
		a.fail(msg)
		tt.Frame()
		if alerts := tt.Alerts(); len(alerts) != 0 {
			t.Fatalf("error toast alerted while menu was still open: %v", alerts)
		}

		act(func() { a.menu = nil })()
		tt.Frame()

		if _, ok := tt.AccessByRole(ui.RoleAlert, msg); !ok {
			t.Errorf("queued error toast missing RoleAlert node after menu close")
		}
		alerts := tt.Alerts()
		if !slices.ContainsFunc(alerts, func(s string) bool { return strings.Contains(s, msg) }) {
			t.Errorf("queued error toast did not emit Alert after menu close; got %v", alerts)
		}
	})
}

// A new build is announced with a way to the page that installs it, not with directions to it.
func TestUpdateNoticeOpensAbout(t *testing.T) {
	h := libraryUIHarness(t)
	act(h.a.sayUpdateFound)()
	h.until("the notice", func() bool { return h.tt.HasText(zh.UpdateFound()) })
	h.settle()
	h.click(zh.UpdateShow())
	h.until("the about tab", func() bool { return h.a.section == sectionSettings && h.a.settingsTab == "about" })
}
