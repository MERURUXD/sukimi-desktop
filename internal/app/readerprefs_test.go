package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func savedConfig(h *harness) *config {
	return loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json"))
}

// panelTab 切到阅读设置的某一栏。
func panelTab(h *harness, label string) {
	h.t.Helper()
	h.click(label)
	h.tt.Frame()
}

// panelClick 在阅读设置面板里滚到这一项再点；面板比窗口矮时要滚。
// 名称和开关同名时 Click 点到开关。再按面板宽度点右边会把刚拨开的开关拨回去。
func panelClick(h *harness, label string) {
	h.t.Helper()
	for range 20 {
		if r, ok := h.tt.Find(label); ok && r.Y > 60 && r.Y+r.H < 600 {
			h.click(label)
			return
		}
		h.tt.Wheel(ui.Point{X: 700, Y: 300}, 0, 120, false, 0)
		h.tt.Frame()
	}
	h.t.Fatalf("面板里滚不到 %q", label)
}

func TestReaderPrefsDefaults(t *testing.T) {
	var c config
	if c.readerFit() != "screen" || c.readerBg() != "auto" || c.readerTap() != "auto" || c.readerPreload() != 3 ||
		!c.autoNext() || !c.keepAwake() {
		t.Errorf("默认值不对：%q %q %q %d %v %v", c.readerFit(), c.readerBg(), c.readerTap(), c.readerPreload(), c.autoNext(), c.keepAwake())
	}
	c = config{ReaderFit: "坏值", ReaderPreload: 99}
	if c.readerFit() != "screen" || c.readerPreload() != preloadMax {
		t.Errorf("坏值没回到默认或限住：%q %d", c.readerFit(), c.readerPreload())
	}
	if c.tapZones(false) != "lr" || c.tapZones(true) != "tb" {
		t.Error("自动分区应分页左右、长条上下")
	}
}

func TestFitWidthScrollsBeforeTurning(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("第一页载入", func() bool { return h.a.reader.pages[0].image != nil })
	h.tt.Key(0, ui.KeyZ)
	h.tt.Frame()
	r := h.a.reader
	if r.fit != "width" {
		t.Fatalf("Z 没换到适应宽度：%q", r.fit)
	}
	h.until("记进这部作品", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.fit"] == "width" })
	_, height := r.shownSize()
	top := (height - r.viewH) / 2
	if r.panY != top {
		t.Fatalf("长页没从顶上看：%v，应为 %v", r.panY, top)
	}
	h.tt.Wheel(ui.Point{X: 500, Y: 400}, 0, 1, false, 0)
	h.tt.Frame()
	if r.index != 0 || r.panY >= top {
		t.Fatalf("滚轮没先往下移画面：第 %d 页，偏移 %v", r.index, r.panY)
	}
	r.panY = -top
	h.tt.Wheel(ui.Point{X: 500, Y: 400}, 0, 1, false, 0)
	h.until("滚到底再滚翻页", func() bool { return h.at("第 1 话", "2 / 3") && r.pages[1].image != nil })
	if r.panY != top {
		t.Errorf("翻页后没回到顶上：%v", r.panY)
	}
}

func TestAutoNextOffStopsAtChapterEnd(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading, h.a.cfg.ReaderAutoNext = "ltr", "off"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
		h.tt.Frame()
	}
	h.until("停在末页并给继续读", func() bool {
		return h.at("第 1 话", "3 / 3") && h.tt.HasText(zh.ReaderCrossContinue("第 2 话"))
	})
	h.tt.Key(0, ui.KeyBracketRight)
	h.until("] 进下一话", func() bool { return h.at("第 2 话", "1 / 3") })
	h.tt.Key(0, ui.KeyBracketLeft)
	h.until("[ 回上一话", func() bool { return h.at("第 1 话", "1 / 3") })
}

func TestAutoNextOffStripDoesNotAppend(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading, h.a.cfg.ReaderAutoNext = "strip", "off"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.settle()
	h.settle()
	if n := len(h.a.reader.pages); n != 3 {
		t.Fatalf("关了自动进下一话，长条还接了下一话：%d 页", n)
	}
	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabControls())
	h.until("设置面板", func() bool { return h.tt.HasText(zh.ReaderAutoNext()) })
	panelClick(h, zh.ReaderAutoNext())
	h.until("打开后接上下一话", func() bool { return len(h.a.reader.pages) == 6 })
	if !savedConfig(h).autoNext() {
		t.Error("开关没存下")
	}
}

func TestTapZonesTopBottomAndOff(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	fire := holdClicks(h)
	act(func() { h.a.setTapZones("tb") })()
	h.tt.Frame()
	h.tt.ClickAt(ui.Point{X: 500, Y: 560})
	fire()
	h.until("点下面是下一页", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.ClickAt(ui.Point{X: 500, Y: 120})
	fire()
	h.until("点上面是上一页", func() bool { return h.at("第 1 话", "1 / 3") })
	act(func() { h.a.setTapZones("off") })()
	h.tt.Frame()
	h.tt.ClickAt(ui.Point{X: 500, Y: 560})
	h.tt.ClickAt(ui.Point{X: 100, Y: 400})
	fire()
	if h.a.reader.index != 0 {
		t.Error("关了点击分区还在翻页")
	}
}

func TestStripTapTurnsPage(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.settle()
	h.tt.ClickAt(ui.Point{X: 500, Y: 560})
	h.until("点下面跳到下一页", func() bool { return h.a.reader.index == 1 })
}

func TestReaderShortcutsSwitchModeAndDirection(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.Key(0, ui.KeyD)
	h.until("D 换方向", func() bool { return h.a.reader.mode == "ltr" })
	h.tt.Key(0, ui.KeyM)
	h.until("M 换长条", func() bool { return h.a.reader.mode == "strip" })
	h.tt.Key(0, ui.KeyM)
	h.until("M 回分页", func() bool { return h.a.reader.mode == "ltr" })
	h.tt.Key(0, ui.KeyRight)
	h.until("翻到第 2 页", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.Key(ui.Shift, ui.KeySpace)
	h.until("Shift + 空格往回", func() bool { return h.at("第 1 话", "1 / 3") })
}

// Two-page mode changes preload units from pages to screens in all three places.
func TestPreloadWordingFollowsDoublePage(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("single-page preload uses pages", func() bool { return h.tt.HasText(zh.ReaderPreload(3)) })
	act(func() { h.a.setDouble(true) })()
	h.until("two-page preload uses screens", func() bool { return h.tt.HasText(zh.ReaderPreloadScreens(3)) })
	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabControls())
	h.until("settings panel uses screens", func() bool { return h.tt.HasText(zh.ReaderPreloadScreenCount()) })
	panelClick(h, zh.ReaderIncreasePreloadScreen())
	h.until("four screens preloaded", func() bool { return h.tt.HasText(zh.ReaderPreloadScreens(4)) })
	act(h.a.leaveReader)()
	h.until("back to the detail page", func() bool { return h.a.screen == screenMain })
	act(func() { h.a.setDouble(true) })() // The reader sets a per-manga override; app settings follow the global default.
	h.openSettings(zh.SettingsReading())
	scrollInto(h, zh.SettingsPreloadScreenCount())
	scrollInto(h, zh.ReaderIncreasePreloadScreen())
}

func TestPreloadStepperSaves(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabControls())
	h.until("设置面板", func() bool { return h.tt.HasText(zh.ReaderPreloadPages()) })
	panelClick(h, zh.ReaderIncreasePreload())
	h.until("预加载 4 页", func() bool { return h.tt.HasText(zh.ReaderPreload(4)) })
	if h.a.reader.preload != 4 || savedConfig(h).ReaderPreload != 4 {
		t.Errorf("预加载没改到：%d", h.a.reader.preload)
	}
}

func TestBackgroundChoiceColorsReader(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabPicture())
	black := zh.ReaderBackgroundSwatch(zh.ReaderBackgroundBlack())
	h.until("设置面板", func() bool { return h.tt.HasText(black) })
	panelClick(h, black)
	h.tt.ClickAt(ui.Point{X: 500, Y: 400}) // 关面板
	h.settle()
	if got := h.tt.Image().RGBAAt(4, 350); !sameColor(got, s.Hex("#000000")) {
		t.Errorf("背景没换成黑色：%v", got)
	}
	if savedConfig(h).ReaderBg != "black" {
		t.Error("背景没存下")
	}
}

func TestKeepAwakeAndFullScreenFollowReader(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	awake, full := 0, false
	h.a.shell.keepAwake = func() func() { awake++; return func() { awake-- } }
	h.a.shell.setFullScreen = func(v bool) { full = v }
	h.a.shell.fullScreen = func() bool { return full }
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	if awake != 1 {
		t.Fatalf("进阅读器没常亮：%d", awake)
	}
	act(func() { h.a.setKeepAwake(false) })()
	if awake != 0 {
		t.Fatal("关了开关没解除常亮")
	}
	act(func() { h.a.setKeepAwake(true) })()
	h.a.leaveWindow()
	if awake != 0 {
		t.Fatal("窗口藏到托盘后还常亮")
	}
	h.a.backToWindow()
	if awake != 1 {
		t.Fatal("窗口回来没再常亮")
	}
	h.tt.Key(0, ui.KeyF)
	h.tt.Frame()
	if !full {
		t.Fatal("F 没进全屏")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain })
	if awake != 0 || full {
		t.Errorf("退出阅读器没还原：常亮 %d，全屏 %v", awake, full)
	}
}

func TestSavePageWritesOriginalBytes(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	dir := t.TempDir()
	var asked mygo.SaveDialogOptions
	h.a.shell.saveCover = func(o mygo.SaveDialogOptions) (string, error) {
		asked = o
		return filepath.Join(dir, "页面.png"), nil
	}
	h.click(zh.ReaderSettings())
	h.until("设置面板", func() bool { return h.tt.HasText(zh.ReaderSavePage()) })
	h.click(zh.ReaderSavePage())
	h.until("已保存", func() bool { return h.tt.HasText(zh.ReaderPageSaved()) })
	if !strings.HasSuffix(asked.DefaultPath, "第1页.png") || !strings.Contains(asked.DefaultPath, "虚构作品 2") {
		t.Errorf("默认文件名不对：%q", asked.DefaultPath)
	}
	got, err := os.ReadFile(filepath.Join(dir, "页面.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(got, []byte("\x89PNG")) {
		t.Error("存下的不是原图")
	}
}

func TestReloadChapterKeepsPage(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.Key(0, ui.KeyRight)
	h.until("第 2 页", func() bool { return h.at("第 1 话", "2 / 3") })
	h.until("这页载入", func() bool { return h.a.reader.pages[1].image != nil })
	old := h.a.reader.pages[1].image
	h.a.reloadChapter()
	h.until("重新载入完", func() bool {
		r := h.a.reader
		return !r.reloading && r.pages[1].image != nil && r.pages[1].image != old
	})
	if !h.at("第 1 话", "2 / 3") {
		t.Error("重新载入后没停在原来那页")
	}
}

func TestWidePageScrollsSideways(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.PageWidth, h.fake.PageHeight = 180, 90
	act(func() { h.a.cfg.Reading, h.a.cfg.ReaderFit = "rtl", "height" })()
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("第一页载入", func() bool { return h.a.screen == screenReader && h.a.reader.pages[0].image != nil })
	h.tt.Frame()
	r := h.a.reader
	w, _ := r.shownSize()
	edge := (w - r.viewW) / 2
	if r.panX != -edge {
		t.Fatalf("右到左的宽页没从右边看起：%v，应为 %v", r.panX, -edge)
	}
	h.tt.Wheel(ui.Point{X: 500, Y: 400}, 0, 1, false, 0)
	h.tt.Frame()
	if r.index != 0 || r.panX <= -edge {
		t.Fatalf("竖着滚没往阅读方向横移：第 %d 页，偏移 %v", r.index, r.panX)
	}
}

func TestReadSettingsPicksSave(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabRead())
	fit := zh.SettingsPickerAria(zh.SettingsReaderFit(), zh.ReaderFitScreen())
	scrollInto(h, fit)
	pickMenu(h, fit, zh.ReaderFitOriginal())
	background := zh.SettingsPickerAria(zh.SettingsReadingBackground(), zh.ReaderBackgroundAuto())
	scrollInto(h, background)
	pickMenu(h, background, zh.ReaderBackgroundWhite())
	tap := zh.SettingsPickerAria(zh.SettingsTapZones(), zh.ReaderTapAutomatic())
	scrollInto(h, tap)
	pickMenu(h, tap, zh.ReaderTapVertical())
	more := zh.ReaderIncreasePreload()
	scrollInto(h, more)
	for range 3 {
		h.click(more)
		h.tt.Frame()
	}
	c := savedConfig(h)
	if c.readerFit() != "original" || c.readerBg() != "white" || c.readerTap() != "tb" || c.readerPreload() != 6 {
		t.Errorf("设置页没存下：%q %q %q %d", c.readerFit(), c.readerBg(), c.readerTap(), c.readerPreload())
	}
}

func TestAutoNextOffTrimsAppendedChapterInStrip(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("长条接上下一话", func() bool { return len(h.a.reader.pages) == 6 })
	act(func() { h.a.setAutoNext(false) })()
	h.tt.Frame()
	if n := len(h.a.reader.pages); n != 3 {
		t.Fatalf("关了自动进下一话，已接上的下一话还在：%d 页", n)
	}
}

func TestExpiredSessionReleasesReaderState(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	awake, full := 0, false
	h.a.shell.keepAwake = func() func() { awake++; return func() { awake-- } }
	h.a.shell.setFullScreen = func(v bool) { full = v }
	h.a.shell.fullScreen = func() bool { return full }
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.a.toggleFullScreen()
	h.a.expired(h.a.gql())
	if awake != 0 || full {
		t.Errorf("登录过期离开阅读器没还原：常亮 %d，全屏 %v", awake, full)
	}
}

// 设置页的滤镜亮度、暖色和阅读器面板一样用滑块，松手后保存，键盘修改立即保存。
func TestReadSettingsFilterSliders(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabRead())
	scrollInto(h, zh.SettingsFilterWarmth())
	for _, label := range []string{zh.SettingsFilterBrightness(), zh.SettingsFilterWarmth()} {
		if _, ok := h.tt.AccessByRole(ui.RoleSlider, label); !ok {
			t.Fatalf("「%s」应是滑块", label)
		}
	}
	el, _ := h.tt.AccessByRole(ui.RoleSlider, zh.SettingsFilterBrightness())
	at := el.Bounds.Center()
	h.tt.PressButton(at, 0, 1)
	if savedConfig(h).bright() != 100 {
		t.Fatal("拖动亮度滑条中途写了配置")
	}
	h.tt.ReleaseButton(at, 0)
	committed := savedConfig(h).bright()
	h.tt.Key(0, ui.KeyLeft)
	if savedConfig(h).bright() != committed-5 {
		t.Fatal("键盘调整亮度没有立即提交")
	}
	h.tt.Frame()
	saveShot(t, h, "read-settings-sliders.png")
	if b := savedConfig(h).bright(); b >= 100 || b < 30 || b%5 != 0 {
		t.Fatalf("拖亮度后存的是 %d", b)
	}
	if !h.tt.HasText(strconv.Itoa(savedConfig(h).bright()) + "%") {
		t.Fatalf("滑块旁没显示当前百分比；界面文字 %q", h.tt.Texts())
	}
}

func TestReaderPanelPicksKeepPanelOpen(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderSettings())
	fit := zh.SettingsPickerAria(zh.SettingsReaderFit(), zh.ReaderFitScreen())
	h.until("设置面板", func() bool { return h.tt.HasText(fit) })
	pickMenu(h, fit, zh.ReaderFitWidth())
	h.until("换适配", func() bool { return h.a.reader.fit == "width" })
	if !h.tt.HasText(zh.SettingsPickerAria(zh.SettingsReaderFit(), zh.ReaderFitWidth())) {
		t.Fatal("在面板里选了缩放适配，面板跟着关了")
	}
	panelTab(h, zh.ReaderTabControls())
	tap := zh.SettingsPickerAria(zh.SettingsTapZones(), zh.ReaderTapAutomatic())
	for range 20 {
		r, _ := h.tt.Find(tap)
		if r.Y+r.H < 640 {
			break
		}
		h.tt.Scroll(ui.Point{X: r.X, Y: 400}, 0, 200)
		h.tt.Frame()
	}
	pickMenu(h, tap, zh.ReaderTapOff())
	if got := savedConfig(h).readerTap(); got != "off" {
		t.Fatalf("面板里选的点击分区没存下：%q", got)
	}
	saveShot(t, h, "reader-panel-picks.png")
}
