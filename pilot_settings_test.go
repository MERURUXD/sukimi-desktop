package main

import (
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestPilotSettingsPages(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("NONE")
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	var mu sync.Mutex
	var pending []func()
	cfg := loadConfig(t.TempDir())
	cfg.Server = srv.URL
	a := newApp(cfg, &backend.MemoryTokens{}, func(fn func()) {
		mu.Lock()
		pending = append(pending, act(fn))
		mu.Unlock()
	})
	a.offlineRoot = t.TempDir()
	a.reduceMotion = true
	a.landing = sectionLib
	t.Cleanup(func() { a.stop() })

	tt := ui.NewTester(a.view, 1160, 760)
	tt.SetLocale("zh-CN")
	until := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			fns := pending
			pending = nil
			mu.Unlock()
			for _, fn := range fns {
				fn()
			}
			tt.Frame()
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("等不到%s；tab=%q page=%q texts=%q", what, a.settingsTab, a.settingsPage, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	a.start()
	until("进入书库", func() bool { return a.screen == screenMain && a.libraryLoaded })

	// 进入设置页 -> 默认通用栏
	if err := tt.Click(m.NavSettings()); err != nil {
		t.Fatalf("打开设置: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.SettingsGeneralStartup()) {
		t.Fatalf("通用栏未渲染：%q", tt.Texts())
	}

	// 切换的外观栏并切应用图标
	if err := tt.Click(m.SettingsTabLook()); err != nil {
		t.Fatalf("切到外观栏: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.SettingsTheme()) {
		t.Fatalf("外观栏未渲染：%q", tt.Texts())
	}
	if err := tt.Click(m.SettingsAppIconInk()); err != nil {
		t.Fatalf("切换墨色图标: %v", err)
	}
	tt.Frame()
	if a.cfg.appIcon() != appIconInk {
		t.Fatalf("应用图标=%q", a.cfg.appIcon())
	}

	// 切到阅读栏 -> 打开「操作与快捷键」二级页 -> 点返回按钮回到阅读栏
	if err := tt.Click(m.SettingsTabRead()); err != nil {
		t.Fatalf("切到阅读栏: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.SettingsReadingModeSection()) {
		t.Fatalf("阅读栏未渲染：%q", tt.Texts())
	}
	// 阅读栏较长，向下滚动到页底再点「快捷键与手势」
	for range 12 {
		tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 120, true, 0)
	}
	tt.Frame()
	if err := tt.Click(m.SettingsReaderOperations()); err != nil {
		r, _ := tt.Find(m.SettingsReaderOperations())
		t.Fatalf("打开操作二级页 (rect=%+v): %v", r, err)
	}
	tt.Frame()
	if a.settingsPage != pageReaderKeys || !tt.HasText("← →") {
		t.Fatalf("快捷键二级页未渲染 page=%q texts=%q", a.settingsPage, tt.Texts())
	}
	if err := tt.Click(m.SettingsBackTo(m.SettingsTabRead())); err != nil {
		t.Fatalf("返回阅读栏: %v", err)
	}
	tt.Frame()
	if a.settingsPage != "" {
		t.Fatalf("二级页未关闭 page=%q", a.settingsPage)
	}

	// 切到服务端栏与关于栏
	if err := tt.Click(m.SettingsTabServer()); err != nil {
		t.Fatalf("切到服务端栏: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.SettingsServerCurrent()) {
		t.Fatalf("服务端栏未渲染：%q", tt.Texts())
	}
	if err := tt.Click(m.SettingsTabAbout()); err != nil {
		t.Fatalf("切到关于栏: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.SettingsActionCheckUpdate()) {
		t.Fatalf("关于栏未渲染：%q", tt.Texts())
	}

	// 点侧栏返回回到书库
	if err := tt.Click(m.SettingsActionBack()); err != nil {
		t.Fatalf("退出设置: %v", err)
	}
	tt.Frame()
	if a.section != sectionLib {
		t.Fatalf("退出设置后 section=%q", a.section)
	}

	pilotReports(t, tt)
}
