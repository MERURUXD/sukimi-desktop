package app

import (
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestPilotAppShell(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("UI_LOGIN")
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	var mu sync.Mutex
	var pending []func()
	cfg := loadConfig(t.TempDir())
	a := newApp(cfg, &backend.MemoryTokens{}, func(fn func()) {
		mu.Lock()
		pending = append(pending, act(fn))
		mu.Unlock()
	})
	a.offlineRoot = t.TempDir()
	a.reduceMotion = true
	a.landing = sectionLib // 首页模块尚未迁移，先落书库验骨架流程
	var gotTheme mygo.ThemeSource
	a.setAppearance = func(src mygo.ThemeSource) { gotTheme = src }
	t.Cleanup(func() { a.stop() })

	tt := ui.NewTester(a.view, 1100, 720)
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
				t.Fatalf("等不到%s；screen=%v section=%q texts=%q", what, a.screen, a.section, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	tt.Frame()
	if !tt.HasText(m.AuthConnectTitle()) {
		t.Fatalf("未显示连接页：%q", tt.Texts())
	}

	// 1. 连接页输入地址并提交 -> 进入登录页（开屏不自动聚焦，先点输入框）
	if err := tt.Click(m.AuthServerAddress()); err != nil {
		t.Fatalf("点击地址栏: %v", err)
	}
	typeKeys(tt, srv.URL)
	tt.Frame()
	if err := tt.Click(m.AuthConnect()); err != nil {
		t.Fatalf("点击连接: %v", err)
	}
	until("进入登录页", func() bool { return a.screen == screenLogin && tt.HasText(m.AuthLogin()) })

	// 2. 登录页输入账号密码并提交 -> 进入主界面
	if err := tt.Click(m.AuthUsername()); err != nil {
		t.Fatalf("点击用户名: %v", err)
	}
	typeKeys(tt, apitest.Username)
	tt.Frame()
	if err := tt.Click(m.AuthPassword()); err != nil {
		t.Fatalf("点击密码框: %v", err)
	}
	typeKeys(tt, apitest.Password)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	until("进入主界面并连上推送", func() bool { return a.screen == screenMain && a.libraryLoaded && tt.HasText(m.NavLibrary()) })

	// 3. 侧栏切换分区
	if err := tt.Click(m.NavLibrary()); err != nil {
		t.Fatalf("点击书库: %v", err)
	}
	tt.Frame()
	if a.section != sectionLib {
		t.Fatalf("点击书库后 section=%q", a.section)
	}
	if err := tt.Click(m.NavSettings()); err != nil {
		t.Fatalf("点击设置: %v", err)
	}
	tt.Frame()
	if a.section != sectionSettings {
		t.Fatalf("点击设置后 section=%q", a.section)
	}
	// Escape 从设置页退回书库
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.section != sectionLib {
		t.Fatalf("Escape 退出设置后 section=%q", a.section)
	}

	// 4. 主题切换按钮 + 深浅色切换
	if err := tt.Click(m.ThemeSwitchDark()); err != nil {
		t.Fatalf("点击切换深色: %v", err)
	}
	tt.Frame()
	if gotTheme != mygo.ThemeDark {
		t.Fatalf("点击主题按钮后 gotTheme=%v", gotTheme)
	}
	tt.SetDark(true)
	tt.Frame()

	// 5. Shift+H 切换 NSFW 临时显示并弹提示条
	tt.Key(ui.Shift, ui.KeyH)
	tt.Advance(250 * time.Millisecond)
	if !a.nsfwRevealed || !tt.HasText(m.LibraryNSFWRevealed()) {
		t.Fatalf("Shift+H 后 revealed=%v texts=%q", a.nsfwRevealed, tt.Texts())
	}

	pilotReports(t, tt)
}
