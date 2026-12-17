package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// holdClicks 扣住等双击判定的翻页，由返回的函数放行（被作废的放行了也不该翻）。
func holdClicks(h *harness) (fire func()) {
	var held []func()
	h.a.afterClick = func(fn func()) { held = append(held, fn) }
	return func() {
		fns := held
		held = nil
		for _, fn := range fns {
			act(fn)()
		}
		h.tt.Frame()
	}
}

func TestDoubleClickZoomsWithoutTurning(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("第一页的图", func() bool { return r.pages[0].image != nil })
	fire := holdClicks(h)
	// 两侧翻页区和中间都能双击放大
	for _, x := range []float32{900, 500, 100} {
		h.tt.ClickAt(ui.Point{X: x, Y: 400})
		h.tt.ClickAt(ui.Point{X: x, Y: 400})
		fire()
		if r.zoom != clickZoom || r.index != 0 {
			t.Fatalf("在 x=%v 双击：缩放 %v 页 %d", x, r.zoom, r.index)
		}
		// 点中的右（左）侧留在原处：放大后画面朝反方向偏
		if x == 900 && r.panX > 0 || x == 100 && r.panX < 0 {
			t.Errorf("没有以点击处为中心放大：x=%v 偏移 %v", x, r.panX)
		}
		h.tt.ClickAt(ui.Point{X: x, Y: 400})
		fire()
		if r.zoom != clickZoom || r.index != 0 {
			t.Fatalf("放大时单击翻了页或复位了：缩放 %v 页 %d", r.zoom, r.index)
		}
		h.tt.Advance(time.Second)
		h.tt.ClickAt(ui.Point{X: x, Y: 400})
		h.tt.ClickAt(ui.Point{X: x, Y: 400})
		fire()
		if r.zoom != 1 || r.panX != 0 || r.panY != 0 || r.index != 0 {
			t.Fatalf("再双击没有复位：缩放 %v 偏移 %v,%v 页 %d", r.zoom, r.panX, r.panY, r.index)
		}
		h.tt.Advance(time.Second)
	}
}

func TestSingleClickWaitsForDoubleClick(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	fire := holdClicks(h)
	for want := 1; want <= 2; want++ {
		h.tt.ClickAt(ui.Point{X: 900, Y: 400})
		h.tt.Frame()
		if r.index != want-1 {
			t.Fatal("单击没有等双击判定就翻页了")
		}
		fire()
		if r.index != want || r.zoom != 1 {
			t.Fatalf("过后应翻到第 %d 页：页 %d 缩放 %v", want+1, r.index, r.zoom)
		}
		h.tt.Advance(time.Second) // 超过双击间隔，下一下是新的单击
	}
}

func TestPendingClickDropped(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	fire := holdClicks(h)
	h.tt.ClickAt(ui.Point{X: 900, Y: 400})
	h.tt.Key(0, ui.KeyPageDown)
	fire()
	if r.index != 1 {
		t.Fatalf("键盘翻页后，之前的单击又翻了一页：%d", r.index)
	}
	// 拖动不算点击
	h.tt.Press(ui.Point{X: 900, Y: 400}, 0)
	h.tt.MoveTo(ui.Point{X: 850, Y: 400})
	h.tt.Release(ui.Point{X: 850, Y: 400})
	fire()
	if r.index != 1 {
		t.Errorf("拖动翻了页：%d", r.index)
	}
	// 等着的这会儿捏合放大了
	h.tt.Advance(time.Second)
	h.tt.ClickAt(ui.Point{X: 900, Y: 400})
	h.tt.Pinch(ui.Point{X: 500, Y: 400}, 1.5)
	fire()
	if r.index != 1 || r.zoom != 1.5 {
		t.Errorf("放大后单击仍翻了页：页 %d 缩放 %v", r.index, r.zoom)
	}
}

// 中间的「重试」照常生效，点它不翻页。
func TestRetryClickDoesNotTurn(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetBadPages(map[int]bool{0: true})
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("失败提示", func() bool { return h.tt.HasText(zh.ReaderPageLoadFailed()) })
	fire := holdClicks(h)
	h.fake.SetBadPages(nil)
	h.click(zh.ReaderRetry())
	fire()
	h.until("重试后显示", func() bool { return h.a.reader.pages[0].image != nil })
	if h.a.reader.index != 0 || h.a.reader.zoom != 1 {
		t.Errorf("点重试后页 %d 缩放 %v", h.a.reader.index, h.a.reader.zoom)
	}
}

// 适应宽度时页面高过窗口，按下会进入拖动，单击两侧仍要能翻页。
func TestClickTurnsWhenPageOverflows(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("第一页的图", func() bool { return r.pages[0].image != nil })
	act(func() { h.a.setFit("width") })()
	h.tt.Frame()
	if !r.overflows() {
		t.Fatal("适应宽度时页面没有超出窗口")
	}
	fire := holdClicks(h)
	h.tt.ClickAt(ui.Point{X: 900, Y: 400})
	fire()
	if r.index != 1 {
		t.Errorf("单击右侧没翻页：%d", r.index)
	}
}

func TestDoubleClickZoomGlides(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("第一页的图", func() bool { return r.pages[0].image != nil })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	h.tt.Advance(zoomGlideTime / 4)
	if p, moving := r.shownPose(testerNow(h.tt)); !moving || p.zoom <= 1 || p.zoom >= clickZoom {
		t.Errorf("过渡中途的缩放不对：%v %v", p.zoom, moving)
	}
	h.tt.Advance(zoomGlideTime)
	if p, moving := r.shownPose(testerNow(h.tt)); moving || p.zoom != clickZoom {
		t.Errorf("过渡没有停在目标：%v %v", p.zoom, moving)
	}
}
