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

func TestPilotHomePage(t *testing.T) {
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
	// 默认落地首页 sectionHome
	t.Cleanup(func() { a.stop() })

	tt := ui.NewTester(a.view, 1280, 820)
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
				t.Fatalf("等不到%s；texts=%q", what, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	a.start()
	until("首页载入完成", func() bool {
		return a.screen == screenMain && a.section == sectionHome && a.homePage != nil && a.homePage.loaded && tt.HasText(m.HomeHome())
	})

	// 进入编辑模式 -> 打开「添加小组件」面板 -> 退出编辑
	if err := tt.Click(m.HomeEdit()); err != nil {
		t.Fatalf("点击编辑首页: %v", err)
	}
	tt.Frame()
	if !a.homePage.editing || !tt.HasText(m.HomeAddWidget()) {
		t.Fatalf("未进入编辑模式：editing=%v texts=%q", a.homePage.editing, tt.Texts())
	}
	if err := tt.Click(m.HomeAddWidget()); err != nil {
		t.Fatalf("打开添加小组件面板: %v", err)
	}
	tt.Frame()
	if !a.homePage.adding {
		t.Fatal("添加小组件面板未打开")
	}
	// 添加默认隐藏的「本月更新」模块
	if err := tt.Click(m.HomeAddWidgetTitle(m.HomeModuleMonth())); err != nil {
		t.Fatalf("添加本月更新模块: %v", err)
	}
	tt.Frame()
	// 关闭添加面板
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	// 打开「继续阅读」小组件样式编辑面板并切到票据样式
	act(func() { a.homePage.openSheet("continue") })()
	tt.Frame()
	if a.homePage.sheet != "continue" {
		t.Fatalf("小组件样式面板未打开：sheet=%q", a.homePage.sheet)
	}
	if err := tt.Click(m.HomeNextStyle()); err != nil {
		t.Fatalf("切换票据样式: %v", err)
	}
	tt.Frame()
	if got := a.homeStyleOf("continue", contStyles); got != "ticket" {
		t.Fatalf("未切到票据样式：got %q", got)
	}
	if err := tt.Click(m.HomeFinishWidget()); err != nil {
		t.Fatalf("关闭样式面板: %v", err)
	}
	tt.Frame()
	if err := tt.Click(m.HomeFinishEditing()); err != nil {
		t.Fatalf("完成编辑: %v", err)
	}
	tt.Frame()
	if a.homePage.editing {
		t.Fatal("未退出编辑模式")
	}

	pilotReports(t, tt)
}
