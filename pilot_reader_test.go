package main

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 翻页最小路径走真实数据流：假服务端取页、解码，经投递回到界面。
func TestPilotReader(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("NONE")
	fake.Pages = 6
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	var mu sync.Mutex
	var pending []func()
	cfg := loadConfig(t.TempDir())
	cfg.Server, cfg.Reading = srv.URL, "ltr"
	a := newApp(cfg, &backend.MemoryTokens{}, func(fn func()) {
		mu.Lock()
		pending = append(pending, act(fn))
		mu.Unlock()
	})
	a.offlineRoot, a.reduceMotion = t.TempDir(), true
	t.Cleanup(func() { a.stop() })

	tt := ui.NewTester(func() {
		ui.Current().SetTheme(appTheme(false, false))
		a.readerView()
	}, 800, 600)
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
				t.Fatalf("等不到%s；界面文字 %q", what, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	showing := func(n int) func() bool {
		return func() bool { _, ok := tt.Find(m.ReaderPage(n)); return ok }
	}

	a.start()
	until("连上服务端", func() bool { return a.conn != nil })
	r, err := a.conn.MangaDetail(context.Background(), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	d := &detail{m: &manga{id: 1}}
	d.fill(r)
	a.screen = screenMain
	a.openChapter(d, 0, "")
	until("第 1 页", showing(1))
	start := a.reader.index
	pilotShot(t, tt, "reader-1")
	box, _ := tt.Find(m.ReaderPage(start + 1))
	if box.W <= 0 || box.H <= 0 || box.H > 600.5 {
		t.Fatalf("页面框 %+v", box)
	}

	tt.Key(0, ui.KeyRight)
	until("方向键翻到第 2 页", showing(2))
	if showing(1)() {
		t.Fatal("上一页还在")
	}
	tt.Key(0, ui.KeyLeft)
	until("方向键翻回第 1 页", showing(1))
	tt.Wheel(ui.Point{X: 400, Y: 300}, 0, 1, false, 0)
	until("滚轮翻页", showing(2))

	// 点击右侧区域：等过双击间隔才翻
	tt.ClickAt(ui.Point{X: 760, Y: 300})
	until("点击翻页", func() bool { tt.Advance(50 * time.Millisecond); return showing(3)() })
	pilotShot(t, tt, "reader-3")

	fit, _ := tt.Find(m.ReaderPage(3))
	tt.Pinch(ui.Point{X: 400, Y: 300}, 2)
	tt.Frame()
	zoomed, _ := tt.Find(m.ReaderPage(3))
	if zoomed.W <= fit.W*1.5 {
		t.Fatalf("捏合没有放大：%+v → %+v", fit, zoomed)
	}
	tt.Press(ui.Point{X: 400, Y: 300}, 0)
	tt.MoveTo(ui.Point{X: 400, Y: 240})
	tt.Release(ui.Point{X: 400, Y: 240})
	tt.Frame()
	panned, _ := tt.Find(m.ReaderPage(3))
	if panned.Y >= zoomed.Y {
		t.Fatalf("拖动没有平移：%+v → %+v", zoomed, panned)
	}
	if a.reader.index != 2 {
		t.Fatalf("拖动被当成翻页：%d", a.reader.index)
	}
	pilotShot(t, tt, "reader-zoomed")

	tt.Key(0, ui.KeyEscape)
	until("关闭阅读器", func() bool { return a.screen != screenReader })
	pilotReports(t, tt)
}

func TestPilotReaderBarsAndStrip(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("NONE")
	fake.Pages = 6
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	var mu sync.Mutex
	var pending []func()
	cfg := loadConfig(t.TempDir())
	cfg.Server, cfg.Reading = srv.URL, "ltr"
	a := newApp(cfg, &backend.MemoryTokens{}, func(fn func()) {
		mu.Lock()
		pending = append(pending, act(fn))
		mu.Unlock()
	})
	a.offlineRoot, a.reduceMotion = t.TempDir(), true
	t.Cleanup(func() { a.stop() })

	tt := ui.NewTester(func() {
		ui.Current().SetTheme(appTheme(false, false))
		a.readerView()
	}, 1200, 800)
	tt.SetLocale("zh-CN")
	drain := func() {
		mu.Lock()
		fns := pending
		pending = nil
		mu.Unlock()
		for _, fn := range fns {
			fn()
		}
		tt.Frame()
	}
	until := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			drain()
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("等不到%s；界面文字 %q", what, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	a.start()
	until("连上服务端", func() bool { return a.conn != nil })
	r, err := a.conn.MangaDetail(context.Background(), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	d := &detail{m: &manga{id: 1}}
	d.fill(r)
	a.screen = screenMain
	a.openChapter(d, 0, "")
	until("第 1 页和顶底栏", func() bool {
		_, p1 := tt.Find(m.ReaderPage(1))
		_, chBtn := tt.Find(m.ReaderChapters())
		_, setBtn := tt.Find(m.ReaderSettings())
		return p1 && chBtn && setBtn
	})

	// 1. 底栏分段跳到第 4 页
	tt.Click(m.ReaderJumpToPage(4))
	until("跳到第 4 页", func() bool {
		_, ok := tt.Find(m.ReaderPage(4))
		return ok && a.reader.index == 3
	})

	// 2. 顶栏页书签切换
	tt.Click(m.DetailAddPageBookmark())
	until("页书签已添加", func() bool {
		_, ok := tt.Find(m.DetailRemovePageBookmark())
		return ok
	})

	// 3. 顶栏阅读设置弹层：双页开关、背景色块、预加载步进、Esc 仅关弹层
	tt.Click(m.ReaderSettings())
	for range 25 {
		tt.Advance(16 * time.Millisecond)
	}
	until("设置面板打开", func() bool {
		_, ok := tt.Find(m.ReaderDoublePage())
		return ok && a.reader.pop == popSettings
	})
	tt.Click(m.ReaderDoublePage())
	tt.Frame()
	if !a.reader.twoUp {
		t.Fatal("开启双页未生效")
	}
	// 阅读设置面板高度受限会滚动，先向下滚出背景色块和预加载步进器
	panelBox, _ := tt.Find(m.ReaderSettings())
	scrollPt := ui.Point{X: panelBox.X + panelBox.W/2, Y: panelBox.Y + 120}
	if swBox, ok := tt.Find(m.ReaderDoublePage()); ok {
		scrollPt = ui.Point{X: swBox.X + swBox.W/2, Y: swBox.Y + swBox.H/2}
	}
	tt.Wheel(scrollPt, 0, 600, true, 0)
	tt.Frame()
	tt.Click(m.ReaderBackgroundSwatch(m.ReaderBackgroundBlack()))
	tt.Frame()
	if a.cfg.readerBg() != "black" {
		t.Fatalf("切换背景色块失败：got %q", a.cfg.readerBg())
	}
	beforePreload := a.cfg.readerPreload()
	tt.Click(m.ReaderIncreasePreloadScreen())
	tt.Frame()
	if a.cfg.readerPreload() != beforePreload+1 {
		t.Fatalf("预加载步进未生效：%d -> %d", beforePreload, a.cfg.readerPreload())
	}
	tt.Key(0, ui.KeyEscape)
	for range 30 {
		tt.Advance(16 * time.Millisecond)
	}
	if a.reader.pop != popNone || a.screen != screenReader {
		t.Fatalf("Esc 应只关闭设置弹层：pop=%v screen=%v", a.reader.pop, a.screen)
	}

	// 4. 换话菜单切到另一话
	if len(d.chapters) > 1 {
		targetCh := d.chapters[1].name
		tt.Click(m.ReaderChapters())
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		until("换话菜单打开", func() bool {
			return a.reader.pop == popChapters
		})
		tt.Click(targetCh)
		until("切到第 2 话", func() bool {
			return a.reader.pages[a.reader.index].ch == 1
		})
	}

	// 5. 切到长条模式，校验渲染、滚轮滚动与 Ctrl/Cmd 滚轮调宽
	tt.Click(m.ReaderStrip())
	until("长条模式生效", func() bool {
		return a.reader.mode == "strip"
	})
	tt.Frame()
	w0 := a.reader.stripWidth
	tt.Wheel(ui.Point{X: 600, Y: 400}, 0, -1, false, zoomMods())
	tt.Frame()
	if a.reader.stripWidth <= w0 {
		t.Fatalf("长条缩放未增大宽度：%v -> %v", w0, a.reader.stripWidth)
	}
	tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 1200, true, 0)
	tt.Frame()
	if a.reader.list.state().Y() <= 0 {
		t.Fatalf("长条列表未向下滚动：y=%v", a.reader.list.state().Y())
	}

	// 6. 工具栏空闲自动收起，指针移到顶部边缘重新唤起
	tt.MoveTo(ui.Point{X: 600, Y: 400})
	tt.Frame()
	tt.Advance(barIdle + 100*time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find(m.ReaderSettings()); ok {
		t.Fatal("空闲超过 barIdle 后工具栏未收起")
	}
	tt.MoveTo(ui.Point{X: 600, Y: 20})
	tt.Frame()
	if _, ok := tt.Find(m.ReaderSettings()); !ok {
		t.Fatal("指针移到顶部边缘未唤起工具栏")
	}

	pilotReports(t, tt)
}
