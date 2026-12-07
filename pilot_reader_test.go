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
