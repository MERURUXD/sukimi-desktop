package main

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

func weekMotionHarness(t *testing.T, reduce bool) *harness {
	t.Helper()
	h := homeHarness(t)
	pinReads(h, map[int]int{1: 0, 2: 0, 3: 1})
	h.tt.Resize(float32(1280), float32(1400))
	setPrefs(h.tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.a.marksReady(marks.Favorite) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	return h
}

func TestWeekEntranceAndSwitchSettleCleanly(t *testing.T) {
	heavyTest(t)
	h := weekMotionHarness(t, false)
	h.tt.Advance(2 * time.Second)
	h.tt.Frame()
	if h.tt.FrameRequested() {
		t.Fatal("入场动效结束后还在要帧")
	}

	day1 := home.Days(testerNow(h.tt))[1]
	btn1 := zh.HomeWeekDayButton(testDayName(day1, 1), testDayDate(day1), zh.HomeWeekDayTotal(1))
	h.click(btn1)
	h.until("切到昨天", func() bool { return h.a.homePage.week.day == 1 })
	h.tt.Advance(time.Second)
	h.tt.Frame()
	if h.tt.FrameRequested() {
		t.Fatal("切天动效结束后还在要帧")
	}
}

func TestWeekReduceMotionIsInstant(t *testing.T) {
	heavyTest(t)
	h := weekMotionHarness(t, true)
	h.tt.Frame()
	if h.tt.FrameRequested() {
		t.Fatal("减少动画时初次载入还在要帧")
	}

	day1 := home.Days(testerNow(h.tt))[1]
	btn1 := zh.HomeWeekDayButton(testDayName(day1, 1), testDayDate(day1), zh.HomeWeekDayTotal(1))
	h.click(btn1)
	h.tt.Frame() // 1.0 里读尺寸的绑定在出帧后才更新，要再排一帧；真有动画时钟不走、仍会挂着
	if h.a.homePage.week.day != 1 || !h.tt.HasText("虚构作品 3") || h.tt.FrameRequested() {
		t.Fatalf("减少动画时切天没一帧到位：day=%d pending=%v", h.a.homePage.week.day, h.tt.FrameRequested())
	}

	// 悬停再移出也应一帧收起，不留挂起帧
	r, ok := h.tt.Find(btn1)
	if !ok {
		t.Fatalf("找不到昨天柱列：%q", btn1)
	}
	h.tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + 10})
	h.tt.Frame()
	if !h.tt.HasText(testDayName(day1, 1) + " · " + testDayDate(day1)) {
		t.Errorf("减少动画时悬停没立刻出信息窗：%q", h.tt.Texts())
	}
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	h.tt.Frame()
	if h.tt.HasText(testDayName(day1, 1)+" · "+testDayDate(day1)) || h.tt.FrameRequested() {
		t.Errorf("减少动画时移出没立刻收起：pending=%v texts=%q", h.tt.FrameRequested(), h.tt.Texts())
	}
}
