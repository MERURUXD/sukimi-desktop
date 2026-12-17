package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 界面测试默认按自绘窗口按钮、托盘与 Ctrl 那一套跑，在哪个系统上结果都一样；macOS 的另行打开测。
func init() { macUI = false }

// lights 是 macOS 上红绿灯占的地方。
var lights = ui.TitleBar{Height: 68, Left: 87, Bottom: 41}

// onMac 按 macOS 的习惯排界面，红绿灯占着左上角。
func onMac(h *harness) {
	setForTest(h.t, &macUI, true)
	h.tt.SetTitleBar(lights)
	// 1.0 的窗口按钮在构建时读 macUI，改完要 touch 才拆掉自绘胶囊。
	touch()
	h.tt.Frame()
}

func clearOfLights(t *testing.T, h *harness, label string) {
	t.Helper()
	r, ok := h.tt.Find(label)
	if !ok {
		t.Fatalf("could not find %q", label)
	}
	if r.X < lights.Left && r.Y < lights.Bottom {
		t.Errorf("%q at %+v overlaps the traffic lights", label, r)
	}
}

func TestMacChromeKeepsClearOfTrafficLights(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	onMac(h)
	for _, label := range []string{zh.ChromeMinimize(), zh.ChromeMaximize(), zh.ChromeClose()} {
		if h.tt.HasText(label) {
			t.Errorf("Custom %q was still drawn with traffic lights present", label)
		}
	}
	clearOfLights(t, h, zh.NavSearchAll())
	// 菜单项在正式版里经 act 投递，直接调用不会换栏。
	act(h.a.openSettingsCommand)()
	h.tt.Frame()
	if h.a.section != sectionSettings {
		t.Fatalf("Settings… did not open the settings page: %q", h.a.section)
	}
	clearOfLights(t, h, zh.SettingsActionBack())
}

func TestMacReaderKeepsClearOfTrafficLights(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	onMac(h)
	clearOfLights(t, h, zh.ReaderBack())
	if h.tt.HasText(zh.ChromeClose()) {
		t.Error("The reader still drew a custom close button")
	}
	act(h.a.openSettingsCommand)()
	if h.a.screen != screenReader || h.a.reader.pop != popSettings {
		t.Errorf("Settings… in the reader should open reading settings: screen=%v pop=%v", h.a.screen, h.a.reader.pop)
	}

	// ⌘ + 滚轮缩放
	r := h.a.reader
	h.a.pagedScroll(ui.ScrollEvent{Mods: ui.Super, DY: -1, X: 500, Y: 400}, time.Time{})
	if r.zoom != 1.25 {
		t.Errorf("Command+scroll did not zoom in: %v", r.zoom)
	}
}

func TestMacWording(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	onMac(h)
	h.a.cfg.OnClose = ""
	if h.a.allowClose() {
		t.Fatal("Closing should prompt if no choice has been made yet")
	}
	h.tt.Frame()
	h.tt.Frame()
	if !h.tt.HasText(zh.CloseMinimizeToTrayMac()) || h.tt.HasText(zh.CloseMinimizeToTray()) {
		t.Error("The close prompt did not use menu bar wording")
	}
}

// #167：Component Lab 的侧栏首行给红绿灯让位，全屏收起红绿灯后标题回来。
func TestMacLabKeepsClearOfTrafficLights(t *testing.T) {
	setForTest(t, &macUI, true)
	lab := newLabState(func(fn func()) { act(fn)() })
	t.Cleanup(func() {
		lab.host.stop()
		setKitPrefsOverride(kitPrefsOverride{})
		setGlassReflectLab(nil)
	})
	lab.page = ""
	tt := ui.NewTester(lab.view, 1100, 720)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	tt.SetTitleBar(lights)
	tt.Frame()
	tt.Frame()
	toggle := func() ui.Rect {
		for _, label := range []string{zh.ThemeSwitchDark(), zh.ThemeSwitchLight()} {
			if r, ok := tt.Find(label); ok {
				return r
			}
		}
		t.Fatalf("Theme toggle not found: %q", tt.Texts())
		return ui.Rect{}
	}
	if r, ok := tt.Find("Sukimi Kit"); ok && r.X < lights.Left && r.Y < lights.Bottom {
		t.Errorf("The title at %+v overlaps the traffic lights", r)
	}
	// 和主应用一样，开关与红绿灯在一行（玻璃的 1 点透明边让它低 1 点）
	want := float32(trafficLights.Y + 7)
	if r := toggle(); max(r.Y+r.H/2-want, want-r.Y-r.H/2) > 1 {
		t.Errorf("Theme toggle midpoint was %v, want approximately %v", r.Y+r.H/2, want)
	}

	tt.SetTitleBar(ui.TitleBar{})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Sukimi Kit") {
		t.Errorf("The title did not return in full screen: %q", tt.Texts())
	}
}
