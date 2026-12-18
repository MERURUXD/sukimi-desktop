package app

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
	h.until("this week", func() bool {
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
		t.Fatal("Frames were still requested after the entrance animation finished")
	}

	day1 := home.Days(testerNow(h.tt))[1]
	btn1 := zh.HomeWeekDayButton(testDayName(day1, 1), testDayDate(day1), zh.HomeWeekDayTotal(1))
	h.click(btn1)
	h.until("switch to yesterday", func() bool { return h.a.homePage.week.day == 1 })
	h.tt.Advance(time.Second)
	h.tt.Frame()
	if h.tt.FrameRequested() {
		t.Fatal("Frames were still requested after the day change animation finished")
	}
}

func TestWeekReduceMotionIsInstant(t *testing.T) {
	heavyTest(t)
	h := weekMotionHarness(t, true)
	h.tt.Frame()
	if h.tt.FrameRequested() {
		t.Fatal("Initial load requested more frames with Reduce Motion enabled")
	}

	day1 := home.Days(testerNow(h.tt))[1]
	btn1 := zh.HomeWeekDayButton(testDayName(day1, 1), testDayDate(day1), zh.HomeWeekDayTotal(1))
	h.click(btn1)
	h.tt.Frame() // At 1.0, the size binding updates after the frame is drawn, so lay out one more frame. A real animation would stay pending without clock advancement.
	if h.a.homePage.week.day != 1 || !h.tt.HasText("虚构作品 3") || h.tt.FrameRequested() {
		t.Fatalf("Day change did not settle in one frame with Reduce Motion: day=%d pending=%v", h.a.homePage.week.day, h.tt.FrameRequested())
	}

	// Hovering and leaving must also collapse in one frame, leaving no pending frame.
	r, ok := h.tt.Find(btn1)
	if !ok {
		t.Fatalf("Could not find yesterday's bar column: %q", btn1)
	}
	h.tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + 10})
	h.tt.Frame()
	if !h.tt.HasText(testDayName(day1, 1) + " · " + testDayDate(day1)) {
		t.Errorf("Hover did not show the popover immediately with Reduce Motion: %q", h.tt.Texts())
	}
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	h.tt.Frame()
	if h.tt.HasText(testDayName(day1, 1)+" · "+testDayDate(day1)) || h.tt.FrameRequested() {
		t.Errorf("Moving off did not close the popover immediately with Reduce Motion: pending=%v texts=%q", h.tt.FrameRequested(), h.tt.Texts())
	}
}
