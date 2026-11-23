package main

import (
	"bytes"
	"errors"
	"image/png"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

type fakeShell struct {
	hidden, quits int
	atLogin       bool
	sets          []bool
	setErr        error
}

func (f *fakeShell) install(a *app) {
	a.shell = shell{
		show:        func() {},
		hide:        func() { f.hidden++ },
		quit:        func() { f.quits++ },
		openAtLogin: func() bool { return f.atLogin },
		setOpenAtLogin: func(on bool) error {
			f.sets = append(f.sets, on)
			if f.setErr != nil {
				return f.setErr
			}
			f.atLogin = on
			return nil
		},
	}
}

func turnedPage(t *testing.T, onClose string) (*harness, *fakeShell) {
	t.Helper()
	h := progressHarness(t, 6)
	progressDelay = time.Hour
	t.Cleanup(func() { progressDelay = 30 * time.Millisecond })
	h.a.cfg.OnClose = onClose
	f := &fakeShell{}
	f.install(h.a)
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	h.tt.Key(0, ui.KeyPageDown)
	if !h.a.writesPending() {
		t.Fatal("翻页后没有待写的进度")
	}
	return h, f
}

func setQuitWait(t *testing.T, d time.Duration) {
	old := quitWait
	quitWait = d
	t.Cleanup(func() { quitWait = old })
}

func TestCloseToTrayHidesAndWritesProgress(t *testing.T) {
	h, f := turnedPage(t, "tray")
	if h.a.allowClose() {
		t.Fatal("缩到托盘时窗口被关掉了")
	}
	if f.hidden != 1 || f.quits != 0 {
		t.Errorf("藏窗口 %d 次，退出 %d 次", f.hidden, f.quits)
	}
	h.until("关窗时马上写", func() bool { return h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":1") })
	if f.quits != 0 {
		t.Error("缩到托盘后退出了")
	}
}

func TestCloseQuitsWhenNothingPending(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cfg.OnClose = "quit"
	f := &fakeShell{}
	f.install(h.a)
	if !h.a.allowClose() {
		t.Error("没有要写的，关窗口却没放行")
	}
	if f.hidden != 0 || f.quits != 0 {
		t.Errorf("藏窗口 %d 次，自己又退了 %d 次（应交给关窗口退出）", f.hidden, f.quits)
	}
}

func TestQuitWaitsForWriteInFlight(t *testing.T) {
	setQuitWait(t, time.Hour) // 只能是写完触发的退出
	h, f := turnedPage(t, "quit")
	h.fake.SetWriteDelay(300 * time.Millisecond)
	if h.a.allowClose() {
		t.Fatal("进度还在写就关掉了")
	}
	h.until("写完后退出", func() bool { return f.quits > 0 })
	if !h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":1") {
		t.Error("退出了但进度没写上")
	}
	if !h.a.readyToQuit() || !h.a.allowClose() {
		t.Error("写完后再退出、关窗口没放行")
	}
	if f.quits != 1 {
		t.Errorf("退出调了 %d 次", f.quits)
	}
}

func TestQuitGivesUpAfterTimeout(t *testing.T) {
	setQuitWait(t, 50*time.Millisecond)
	h, f := turnedPage(t, "quit")
	h.fake.SetWriteDelay(500 * time.Millisecond)
	if h.a.readyToQuit() {
		t.Fatal("进度还在写就放行退出")
	}
	h.until("等够了退出", func() bool { return f.quits > 0 })
	if h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":1") {
		t.Error("写完才退，没按时限放弃")
	}
	h.until("写入回来", func() bool { return h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":1") })
	if f.quits != 1 {
		t.Errorf("退出调了 %d 次", f.quits)
	}
}

func TestLateTimeoutDoesNotQuitAgain(t *testing.T) {
	setQuitWait(t, 300*time.Millisecond)
	h, f := turnedPage(t, "quit")
	if h.a.allowClose() {
		t.Fatal("进度还在写就关掉了")
	}
	h.until("写完后退出", func() bool { return f.quits > 0 })
	time.Sleep(2 * quitWait)
	h.until("计时器到点", func() bool { return true })
	if f.quits != 1 {
		t.Errorf("退出调了 %d 次", f.quits)
	}
}

func TestFailedWriteDoesNotHoldQuit(t *testing.T) {
	setQuitWait(t, time.Hour)
	h, f := turnedPage(t, "quit")
	h.fake.SetFailWrites(true)
	if h.a.allowClose() {
		t.Fatal("进度还在写就关掉了")
	}
	h.until("写失败也退出", func() bool { return f.quits > 0 })
}

func TestOpenAtLoginSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	f := &fakeShell{}
	f.install(h.a)
	h.a.start()
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabGeneral())
	clickSwitch := func() { h.clickSettingControl(zh.SettingsStartAtLogin()) }
	clickSwitch()
	if !slices.Equal(f.sets, []bool{true}) || !h.a.atLogin {
		t.Fatalf("打开开关：设了 %v，显示 %v", f.sets, h.a.atLogin)
	}
	f.setErr = errors.New("没有权限")
	h.a.message = "先前的错误"
	h.tt.Frame()
	clickSwitch()
	if !slices.Equal(f.sets, []bool{true, false}) {
		t.Errorf("关掉开关：设了 %v", f.sets)
	}
	h.until("提示没设上", func() bool { return h.tt.HasText(zh.SettingsStartAtLoginFailed("")) })
	if h.tt.HasText("先前的错误") {
		t.Fatal("新的开机启动错误应替换先前的提示")
	}
	if !h.a.atLogin {
		t.Error("没设上，开关却显示成关了")
	}
	f.setErr = nil
	h.tt.SetLocale("en")
	m := locales.In("en")
	problem := m.SettingsStartAtLoginFailed("没有权限")
	if !h.tt.HasText(problem) || h.tt.HasText(zh.SettingsStartAtLoginFailed("")) {
		t.Fatalf("切换语言后开机启动错误未更新：%q", h.tt.Texts())
	}
	h.clickSettingControl(m.SettingsStartAtLogin())
	if h.a.atLogin || h.tt.HasText(problem) {
		t.Errorf("再关一次：显示 %v，提示还在 %v", h.a.atLogin, h.tt.HasText(problem))
	}
}

func TestTrayIconIsSmall(t *testing.T) {
	b, err := trayIcon()
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if s := img.Bounds().Size(); s.X != 32 || s.Y != 32 {
		t.Errorf("托盘图标 %v", s)
	}
	if _, _, _, a := img.At(16, 16).RGBA(); a == 0 {
		t.Error("托盘图标中间是空的")
	}
}
