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

func TestPilotBrowseSourceAndSearch(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("NONE")
	fake.Mangas = 3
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
				t.Fatalf("等不到%s；screen=%v section=%q browse=%v open=%v search=%v texts=%q",
					what, a.screen, a.section, a.browse != nil, a.browse != nil && a.browse.open != nil, a.search != nil, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	a.start()
	until("进入主界面", func() bool {
		return a.screen == screenMain && a.libraryLoaded
	})

	// 1. 打开浏览页，看到图源列表
	if err := tt.Click(m.NavBrowse()); err != nil {
		t.Fatalf("点击浏览: %v", err)
	}
	until("浏览页图源载入", func() bool {
		return a.section == sectionBrowse && a.browse != nil && a.browse.srcState.loaded &&
			tt.HasText(m.BrowseTitle()) && tt.HasText("青空漫画")
	})

	// 2. 打开一个图源，看到列表/空态/载入结束
	if err := tt.Click("青空漫画"); err != nil {
		t.Fatalf("点击图源: %v", err)
	}
	until("打开图源页", func() bool {
		return a.browse != nil && a.browse.open != nil && a.browse.open.src.name == "青空漫画" &&
			!a.browse.open.loading && tt.HasText("青空漫画")
	})

	// 3. 返回浏览（侧键 / 返回快捷键走 onBack）
	tt.Key(0, ui.KeyBack)
	until("退回浏览列表", func() bool {
		return a.browse != nil && a.browse.open == nil && tt.HasText(m.BrowseTitle())
	})

	// 4. 走全局搜索路径
	act(func() {
		a.searchInput = "青空"
		a.startSearch()
	})()
	until("进入搜索页", func() bool {
		return a.section == sectionSearch && a.search != nil && tt.HasText(m.BrowseSearchTitle("青空"))
	})
	until("搜索有结果或完成", func() bool {
		s := a.search
		if s == nil {
			return false
		}
		groups, waiting, _ := s.shown()
		return !s.pending && waiting == 0 && (len(groups) > 0 || len(s.order) > 0)
	})

	pilotReports(t, tt)
}
