package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

var swipeAt = ui.Point{X: 500, Y: 400}

// fingers 是两指在触控板上挪 (dx, dy)，分 n 下（每下隔一帧 16ms），手指不抬。
// 按 macOS 报的阶段：落指先来一个不带位移的 ScrollBegan，挪动是 ScrollMoved。
func (h *harness) fingers(dx, dy float32, n int) {
	if !h.touching {
		h.touching = true
		h.tt.SendScroll(swipeAt, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan})
	}
	for range n {
		h.tt.SendScroll(swipeAt, ui.ScrollEvent{DX: dx / float32(n), DY: dy / float32(n), Precise: true, Phase: ui.ScrollMoved})
	}
}

// lift 是抬手（ScrollEnded）。
func (h *harness) lift() { h.end(ui.ScrollEnded) }

// end 以 phase 结束这次手势。
func (h *harness) end(phase ui.ScrollPhase) {
	h.touching = false
	h.tt.SendScroll(swipeAt, ui.ScrollEvent{Precise: true, Phase: phase})
}

// unphased 是不报阶段的设备挪 (dx, dy)，分 n 下：只有精细滚动，抬手不来事件。
func (h *harness) unphased(dx, dy float32, n int) {
	for range n {
		h.tt.Wheel(swipeAt, dx/float32(n), dy/float32(n), true, 0)
	}
}

// momentum 是抬手后的惯性（不带阶段），直接交给阅读器，好看收没收下。返回是否都收下了。
func (h *harness) momentum(dx, dy float32, n int) bool {
	took := true
	for range n {
		act(func() {
			took = h.a.pagedScroll(ui.ScrollEvent{X: swipeAt.X, Y: swipeAt.Y, DX: dx, DY: dy, Precise: true, Momentum: true}, testerNow(h.tt)) && took
		})()
		h.tt.Frame()
	}
	return took
}

func swipeReader(t *testing.T, mode string) (*harness, *reader) {
	t.Helper()
	h := readerHarness(t, mode, 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{TextScale: 1}) // 测试默认减少动画
	r := h.a.reader
	h.until("first two page images", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil })
	return h, r
}

func TestSwipeFollowsFingersThenTurns(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	// 手指往左（内容往左）露出右边的下一页
	h.fingers(400, 0, 10)
	if r.index != 0 {
		t.Fatalf("Page turned before the fingers lifted: %d", r.index)
	}
	off, _ := r.shift(testerNow(h.tt), false)
	if off >= -300 {
		t.Errorf("Current page did not follow the fingers: %v", off)
	}
	if ss := r.screens(testerNow(h.tt), false); len(ss) != 2 || ss[1].k != 1 || ss[1].sp[0] != 1 {
		t.Fatalf("Next page did not appear on the right: %+v", ss)
	}
	h.lift()
	if !h.at("第 1 话", "2 / 3") {
		t.Fatal("Releasing after moving more than halfway did not turn the page")
	}
	// 翻过去的那页从刚才的位置接着滑到位
	if off, moving := r.shift(testerNow(h.tt), false); !moving || off <= 0 {
		t.Errorf("Slide did not continue after the page turned: %v %v", off, moving)
	}
	h.tt.Advance(swipeSettle)
	if off, moving := r.shift(testerNow(h.tt), false); moving || off != 0 {
		t.Errorf("Pages did not return to their resting position after the transition: %v %v", off, moving)
	}
}

func TestSwipeFollowsReadingDirection(t *testing.T) {
	h, r := swipeReader(t, "rtl")
	// 从右往左读：下一页在左边，手指往右挪才露出来
	h.fingers(400, 0, 10)
	h.lift()
	if r.index != 0 {
		t.Fatalf("Swiping left should not turn to the next page: %d", r.index)
	}
	h.tt.Advance(swipeSettle)
	h.fingers(-400, 0, 10)
	h.lift()
	if !h.at("第 1 话", "2 / 3") {
		t.Fatal("Swiping right in right-to-left mode did not turn to the next page")
	}
}

func TestShortSwipeSpringsBack(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 15) // 慢慢挪一小段
	h.tt.Advance(100 * time.Millisecond)
	h.lift()
	if r.index != 0 {
		t.Fatalf("Swipe turned the page despite insufficient travel: %d", r.index)
	}
	if off, moving := r.shift(testerNow(h.tt), false); !moving || off >= 0 {
		t.Errorf("Page did not spring back: %v %v", off, moving)
	}
	h.tt.Advance(swipeSettle)
	if off, _ := r.shift(testerNow(h.tt), false); off != 0 {
		t.Errorf("Page did not return to its resting position after springing back: %v", off)
	}
}

func TestFlickTurnsAndBackFlickCancels(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2) // 快甩一下
	h.lift()
	if r.index != 1 {
		t.Fatalf("Quick flick did not turn the page: %d", r.index)
	}
	h.tt.Advance(swipeSettle)
	h.fingers(250, 0, 10)
	h.fingers(-60, 0, 2) // 挪过去又往回甩
	h.lift()
	if r.index != 1 {
		t.Errorf("Flicking back still turned the page: %d", r.index)
	}
}

// 一次手势只翻一页，抬手后的惯性不翻；下一次手势照常翻。
func TestSwipeMomentumNeverTurns(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.lift()
	if !h.momentum(40, 0, 30) {
		t.Fatal("Momentum was not consumed and would propagate as a swipe-back gesture")
	}
	h.tt.Frame()
	if !h.at("第 1 话", "2 / 3") {
		t.Fatalf("A single gesture with momentum should turn exactly one page: %d", r.index)
	}
	h.fingers(500, 0, 10)
	h.lift()
	if !h.at("第 1 话", "3 / 3") {
		t.Error("New gesture did not turn the page")
	}
}

// 手指按在板上不动时不来事件：不论停多久都还跟着手，抬手才定。
func TestSwipeHoldsWhileFingersRest(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.tt.Advance(2 * time.Second)
	if r.index != 0 || !r.swipe.following() {
		t.Fatalf("Resting fingers on the trackpad were treated as a release: page %d, tracking=%v", r.index, r.swipe.following())
	}
	if off, _ := r.shift(testerNow(h.tt), false); off >= -300 {
		t.Errorf("Page did not stay at the finger position after the fingers stopped moving: %v", off)
	}
	h.lift()
	if r.index != 1 {
		t.Errorf("Lifting the fingers after holding still did not turn the page: %d", r.index)
	}
}

// 快甩出去又停住再抬手：速度按抬手时算，停住就不算甩，挪得不够只回弹。
func TestFlickThenRestDoesNotTurn(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2)
	h.tt.Advance(300 * time.Millisecond)
	h.lift()
	if r.index != 0 {
		t.Errorf("Flicking, stopping, and then lifting still turned the page: %d", r.index)
	}
}

// 手势作废（系统收走了手指）：挪得再远也只回弹。
func TestCanceledSwipeSpringsBack(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.end(ui.ScrollCanceled)
	if r.index != 0 || r.swipe.down {
		t.Fatalf("Canceled gesture turned the page or kept tracking the fingers: page %d", r.index)
	}
	if off, moving := r.shift(testerNow(h.tt), false); !moving || off >= 0 {
		t.Errorf("Page did not spring back after cancellation: %v %v", off, moving)
	}
}

// Windows 精密触控板的 ScrollBegan 随第一下挪动一起来，那一下也算进位移。
func TestSwipeBeganCarriesFirstMove(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.tt.SendScroll(swipeAt, ui.ScrollEvent{DX: 300, Precise: true, Phase: ui.ScrollBegan})
	h.tt.SendScroll(swipeAt, ui.ScrollEvent{DX: 100, Precise: true, Phase: ui.ScrollMoved})
	if off, _ := r.shift(testerNow(h.tt), false); off > -390 {
		t.Errorf("Displacement in ScrollBegan was not included: %v", off)
	}
	h.lift()
	if r.index != 1 {
		t.Errorf("Releasing did not turn the page: %d", r.index)
	}
}

// 没报 ScrollBegan 就来挪动（手势从别处开始）：照样跟手，抬手翻页。
func TestSwipeWithoutBegan(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	for range 10 {
		h.tt.SendScroll(swipeAt, ui.ScrollEvent{DX: 50, Precise: true, Phase: ui.ScrollMoved})
	}
	if !r.swipe.following() {
		t.Fatal("Movement without ScrollBegan did not follow the fingers")
	}
	h.lift()
	if r.index != 1 {
		t.Errorf("Releasing did not turn the page: %d", r.index)
	}
}

// 不报阶段的设备没有抬手事件，靠安静一阵推断。
func TestUnphasedSwipeReleasesWhenQuiet(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.unphased(500, 0, 10)
	if r.index != 0 || !r.swipe.following() {
		t.Fatalf("Movement without phase events did not follow the fingers: page %d", r.index)
	}
	h.tt.Advance(swipeQuiet + 50*time.Millisecond)
	if r.index != 1 {
		t.Errorf("Inactivity was not treated as release after the fingers stopped moving: %d", r.index)
	}
}

func TestSwipeTakesSidewaysScroll(t *testing.T) {
	h, _ := swipeReader(t, "ltr")
	if !h.a.pagedScroll(ui.ScrollEvent{X: 500, Y: 400, DX: 20, Precise: true}, testerNow(h.tt)) {
		t.Error("Horizontal swipe was not consumed and would trigger the app's swipe-back gesture")
	}
}

func TestZoomedSwipeOnlyPans(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.tt.Pinch(swipeAt, 2)
	h.tt.Frame()
	y := r.panY
	h.fingers(0, 3000, 20)
	h.lift()
	if r.index != 0 || r.panY == y {
		t.Errorf("Swipe while zoomed should only pan: page %d, offset %v→%v", r.index, y, r.panY)
	}
	h.fingers(600, 0, 10) // 横向放得下，挪不动也不翻
	h.lift()
	if r.index != 0 {
		t.Errorf("Swiping to the edge while zoomed turned the page: %d", r.index)
	}
}

// 页面溢出时先平移，一次手势挪到头也不翻；到头后新的一次手势才翻。
func TestOverflowPansBeforeTurning(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	act(func() {
		h.a.setFit("width")
		h.a.setSwipeVertical(true)
	})()
	h.tt.Frame()
	if !r.overflows() {
		t.Fatal("Page did not overflow the window in fit-width mode")
	}
	h.fingers(0, 5000, 40)
	h.lift()
	if r.index != 0 {
		t.Fatalf("Reaching the edge in the same gesture turned the page: %d", r.index)
	}
	h.momentum(0, 60, 30)
	if r.index != 0 {
		t.Fatalf("Momentum hitting the edge turned the page: %d", r.index)
	}
	h.fingers(0, 500, 10)
	h.lift()
	if r.index != 1 {
		t.Errorf("New gesture at the edge did not turn the page: %d", r.index)
	}
}

func TestVerticalSwipeTurnsOnlyWhenOn(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	if h.a.cfg.swipeVertical() {
		t.Fatal("Vertical swipe page turns should be disabled by default")
	}
	if h.a.pagedScroll(ui.ScrollEvent{X: 500, Y: 400, DY: 30, Precise: true}, testerNow(h.tt)) {
		t.Error("Vertical swipe should not be consumed when the setting is off")
	}
	h.lift()
	h.fingers(0, 500, 10)
	h.lift()
	if r.index != 0 {
		t.Fatalf("Vertical swipe turned the page with the setting off: %d", r.index)
	}
	act(func() { h.a.setSwipeVertical(true) })()
	if !h.a.cfg.ReaderSwipeY {
		t.Fatal("Toggle was not persisted in settings")
	}
	h.fingers(0, 500, 10)
	if ss := r.screens(testerNow(h.tt), false); len(ss) != 2 || !r.swipe.shownVertical() {
		t.Fatalf("Vertical swipe did not reveal the next page below: %+v", ss)
	}
	h.lift()
	if r.index != 1 {
		t.Fatalf("Scrolling down did not turn to the next page: %d", r.index)
	}
	h.tt.Advance(swipeSettle)
	h.fingers(0, -500, 10)
	h.lift()
	if r.index != 0 {
		t.Errorf("Scrolling up did not return to the previous page: %d", r.index)
	}
}

func TestPinchTakesOverSwipe(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.tt.Pinch(swipeAt, 1.5)
	h.fingers(100, 0, 5)
	h.lift()
	if r.index != 0 {
		t.Errorf("Release after a pinch still turned the page: %d", r.index)
	}
}

func TestSwipeWithReducedMotion(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.a.reduceMotion = true
	h.fingers(500, 0, 10)
	if off, _ := r.shift(testerNow(h.tt), true); off != 0 {
		t.Errorf("Page followed the fingers despite reduced motion: %v", off)
	}
	h.lift()
	if r.index != 1 || !r.swipe.at.IsZero() {
		t.Errorf("Reduced motion should turn the page immediately, with no transition: page %d", r.index)
	}
}

// 本话末页往后滑：后面没有接上的一屏，越拉越紧；松手照翻页键的规矩进下一话。
func TestSwipePastChapterEnd(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	act(func() { h.a.show(2) })()
	h.until("last page of the current chapter", func() bool { return h.at("第 1 话", "3 / 3") })
	h.fingers(500, 0, 10)
	if _, ok := r.neighbor(-500, false); !ok {
		if off, _ := r.shift(testerNow(h.tt), false); off <= -400 {
			t.Errorf("Drag resistance did not increase when there was no next spread: %v", off)
		}
	}
	h.lift()
	h.until("swipe into the next chapter", func() bool { return h.at("第 2 话", "1 / 3") })
}

func TestSwipeTurnsWholeSpread(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	act(func() { h.a.setDouble(true) })()
	h.until("third page image", func() bool { return r.pages[2].image != nil })
	first := r.spread()
	h.fingers(500, 0, 10)
	h.lift()
	if got := r.spread(); got[0] != first[len(first)-1]+1 {
		t.Errorf("One gesture in two-page view should turn one spread: %v → %v", first, got)
	}
}

// 第一话第一页往回滑：前面什么都没有，越拉越紧，松手回弹。
func TestSwipeBandsAtFirstPage(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(-600, 0, 10)
	if _, ok := r.neighbor(600, false); ok {
		t.Fatal("There should not be a spread before the first page")
	}
	if off, _ := r.shift(testerNow(h.tt), false); off <= 0 || off >= 300 {
		t.Errorf("Drag resistance did not increase: %v", off)
	}
	h.lift()
	if r.index != 0 {
		t.Errorf("Swiping back on the first page changed pages: %d", r.index)
	}
	h.tt.Advance(swipeSettle)
	if off, _ := r.shift(testerNow(h.tt), false); off != 0 {
		t.Errorf("Page did not spring back to its resting position: %v", off)
	}
}

// 不报阶段的设备靠安静推断抬手时，速度按最后一次挪动时算：快甩一下也翻。
func TestUnphasedFlickReleasesWhenQuiet(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.unphased(60, 0, 2)
	h.tt.Advance(swipeQuiet + 50*time.Millisecond)
	if r.index != 1 {
		t.Errorf("Quick flick without a release event did not turn the page: %d", r.index)
	}
}

// 翻页过渡没走完就接着滑：接住的偏移只管画面，翻不翻按这次手势自己挪的算。
func TestCaughtSlideDoesNotTurnBack(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2)
	h.lift()
	if r.index != 1 {
		t.Fatalf("Quick flick did not turn the page: %d", r.index)
	}
	h.fingers(12, 0, 6) // 过渡中慢慢再往前挪一点
	h.lift()
	if r.index != 1 {
		t.Errorf("A small movement after catching the transition turned the page back: %d", r.index)
	}
}

func TestModifierZoomTakesOverSwipe(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.tt.Wheel(swipeAt, 0, -1, false, zoomMods())
	z := r.zoom
	h.fingers(100, 0, 5)
	h.lift()
	if r.index != 0 || z <= 1 || r.zoom != z {
		t.Errorf("Releasing after modifier-key zoom still turned the page: page %d, zoom %v→%v", r.index, z, r.zoom)
	}
}

// 接连快甩：新手势开始时上一次过渡直接到位，偏移始终不超过一屏，露出的不会是空白。
func TestChainedFlicksStayWithinOneScreen(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2)
	h.lift()
	h.fingers(60, 0, 2)
	h.lift()
	if r.index != 2 {
		t.Fatalf("Two consecutive flicks should turn one page each: %d", r.index)
	}
	stride := r.stride(false)
	for range 20 {
		if off, _ := r.shift(testerNow(h.tt), false); off > stride || off < -stride {
			t.Fatalf("Offset exceeded one spread: %v", off)
		}
		h.tt.Frame()
	}
}

// 双页停在本话最后一屏、关了自动进下一话：往后滑没换屏，只回弹，不把这屏挪到另一侧。
func TestSwipeAtLastSpreadSpringsBack(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	act(func() {
		h.a.setAutoNext(false)
		h.a.setDouble(true)
	})()
	h.until("third page image", func() bool { return r.pages[2].image != nil })
	act(func() { h.a.show(1) })()
	h.tt.Frame()
	last := r.current().id
	h.fingers(500, 0, 10)
	h.lift()
	if r.current().id != last {
		t.Fatalf("Swiping forward from the last spread changed spreads: %v → %v", last, r.current().id)
	}
	if off, _ := r.shift(testerNow(h.tt), false); off > 0 {
		t.Errorf("Swipe slid to the other side as if it had turned a page, despite no spread change: %v", off)
	}
}

// 关了自动进下一话时往回翻进已接上的上一话：过渡中离开的那一屏照样留着，不因规则不让翻回去就消失。
func TestBackwardChapterTurnKeepsOutgoingScreen(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	r := h.a.reader
	h.until("chapter 2", func() bool { return h.at("第 2 话", "1 / 3") })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("Chapter 1 prepended", func() bool { return h.at("第 1 话", "3 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("return to Chapter 2", func() bool { return h.at("第 2 话", "1 / 3") })
	act(func() { h.a.setAutoNext(false) })()
	was := r.current().id
	h.fingers(-60, 0, 2)
	h.lift()
	if !h.at("第 1 话", "3 / 3") {
		t.Fatal("Backward flick did not turn into the previous chapter")
	}
	ss := r.screens(testerNow(h.tt), false)
	if len(ss) != 2 || ss[1].id != was {
		t.Errorf("Outgoing spread was not retained during the transition: %+v", ss)
	}
}

// 过渡中窗口变小：偏移按一屏的间距计，不会超出新的一屏。
func TestSlideFollowsViewportResize(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2)
	h.lift()
	h.tt.Resize(float32(testerW)/2, 800)
	h.tt.Frame()
	if off, moving := r.shift(testerNow(h.tt), false); !moving || off > r.stride(false) {
		t.Errorf("Offset exceeded one spread after the window shrank: %v (spread width %v)", off, r.stride(false))
	}
}

func TestSwipeCompletion(t *testing.T) {
	for _, mode := range []string{"ltr", "rtl"} {
		t.Run(mode, func(t *testing.T) {
			h := readerHarness(t, mode, 2, "第 3 话")
			setPrefs(h.tt, ui.Preferences{TextScale: 1})
			r := h.a.reader
			h.pageDown(2)
			h.until("verified last spread", func() bool { return r.seesEnd() && h.a.endState(r.here()) == endKnown })
			dx := float32(r.nextSide(false)) * r.stride(false) * 0.6
			h.fingers(dx, 0, 10)
			if r.end != nil || !h.tt.HasText(zh.ReaderEndSeries()) {
				t.Error("missing completion preview before lift")
			}
			h.end(ui.ScrollCanceled)
			h.tt.Advance(swipeSettle)
			if r.end != nil || h.tt.HasText(zh.ReaderEndSeries()) {
				t.Fatal("canceled preview persisted")
			}
			h.fingers(dx, 0, 10)
			h.lift()
			if r.end == nil || len(r.screens(testerNow(h.tt), false)) != 2 {
				t.Error("missing outgoing spread on lift")
			}
			h.tt.Advance(swipeSettle)
			h.fingers(-dx, 0, 10)
			h.tt.Advance(swipeQuiet * 2)
			if r.end == nil {
				t.Fatal("left completion before lift")
			}
			h.end(ui.ScrollCanceled)
			h.tt.Advance(swipeSettle)
			if r.end == nil {
				t.Fatal("canceled return left completion")
			}
			h.fingers(-dx, 0, 10)
			h.lift()
			if r.end != nil || !r.seesEnd() || !h.tt.HasText(zh.ReaderEndSeries()) {
				t.Fatal("missing outgoing completion on return")
			}
			h.tt.Advance(swipeSettle)
			if h.tt.HasText(zh.ReaderEndSeries()) || !r.seesEnd() {
				t.Fatal("did not settle on last spread")
			}
		})
	}
}

func TestSwipeCompletionVertical(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	r := h.a.reader
	h.pageDown(3)
	h.until("completion", func() bool { return r.end != nil })
	h.fingers(0, -500, 10)
	h.lift()
	if r.end == nil {
		t.Fatal("vertical turns disabled")
	}
	act(func() { h.a.setSwipeVertical(true) })()
	h.fingers(0, -24, 3)
	h.tt.Advance(swipeQuiet)
	h.lift()
	if r.end == nil {
		t.Fatal("short drag left completion")
	}
	h.a.reduceMotion = true
	h.fingers(0, -500, 10)
	if r.end == nil {
		t.Fatal("reduced motion committed before lift")
	}
	h.lift()
	if r.end != nil || !r.seesEnd() || h.tt.HasText(zh.ReaderEndSeries()) {
		t.Fatal("reduced motion did not return immediately on lift")
	}
	if !h.momentum(0, -500, 4) || !r.seesEnd() {
		t.Fatal("momentum turned another page")
	}
}
