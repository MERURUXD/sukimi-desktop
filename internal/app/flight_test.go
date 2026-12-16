package app

import (
	"github.com/egoist/mygo/style"
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 飞回书库落地那帧换成真封面时不能跳：阴影、圆角与悬停抬起都要和格子封面一致。
func TestFlightBackLandsWithoutJump(t *testing.T) {
	heavyTest(t)
	checkFlightLanding(t, false)
}

func TestFlightBackUnderShelfScrim(t *testing.T) {
	heavyTest(t)
	checkFlightLanding(t, true)
}

func checkFlightLanding(t *testing.T, scrolled bool) {
	t.Helper()
	h := shelfHarness(t)
	if scrolled {
		h.tt.Resize(900, 540)
		h.settle()
		h.a.shelfList.state().ScrollTo(0, 158)
		h.settle()
	}
	h.motionOn()
	h.click("虚构作品 1") // 指针留在格子上，飞回时目标封面是悬停抬起的
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(detailFocusHalf + testerRefresh)
	if h.a.flight == nil || h.a.flight.toDetail {
		t.Fatal("返回书库没有起飞")
	}
	var last *image.RGBA
	var to ui.Rect
	for range 60 {
		if h.a.flight == nil {
			break
		}
		to = h.a.flight.to
		nearEnd := testerNow(h.tt).Sub(h.a.flight.start) >= flightDuration-64*time.Millisecond
		h.tt.Advance(16 * time.Millisecond)
		if h.a.flight == nil {
			img := h.tt.Image()
			if to.W == 0 {
				t.Fatal("飞回目标封面没排出来")
			}
			if scrolled && (to.Y >= dragH || to.Y+to.H < dragH+20) {
				t.Fatalf("封面未进入顶部遮罩：%+v", to)
			}
			if last == nil {
				t.Fatal("落地前一帧未截到")
			}
			worst := 0
			for y := int(to.Y) - 40; y < int(to.Y+to.H)+60; y++ {
				for x := int(to.X) - 50; x < int(to.X+to.W)+50; x++ {
					worst = max(worst, colorGap(img.RGBAAt(x, y), last.RGBAAt(x, y)))
				}
			}
			if worst > 8 {
				t.Errorf("落地那帧封面附近跳变：最大色差 %d", worst)
			}
			return
		}
		if nearEnd {
			last = h.tt.Image()
		}
	}
	t.Fatal("飞回动画超时没结束")
}

// 悬停抬起随弹簧过渡，返回的阴影就是此刻画出的那份（飞行据此对齐）。
func TestLiftCoverSprings(t *testing.T) {
	on := ui.NewSignal(false)
	var read func() coverShadow
	tt := ui.NewTester(func() { read = liftCover(ui.Box().Style(style.Width(40), style.Height(40)), on.Get) }, float32(100), float32(100))
	sh := func() coverShadow { return read() }
	tt.Frame()
	if sh() != (coverShadow{}) {
		t.Fatalf("没悬停却带阴影：%+v", sh())
	}
	on.Set(true)
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	if sh().alpha <= 0 || sh().alpha >= liftShadow.alpha {
		t.Fatalf("抬起没有过渡：%+v", sh())
	}
	tt.Advance(time.Second)
	if sh() != liftShadow {
		t.Fatalf("抬起后阴影不对：%+v", sh())
	}
	on.Set(false)
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	if sh().alpha <= 0 || sh().alpha >= liftShadow.alpha {
		t.Fatalf("放下没有过渡：%+v", sh())
	}
	tt.Advance(time.Second)
	if sh() != (coverShadow{}) {
		t.Fatalf("放下后还有阴影：%+v", sh())
	}
}
