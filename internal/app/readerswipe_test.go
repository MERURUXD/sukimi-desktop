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
	h.until("前两页的图", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil })
	return h, r
}

func TestSwipeFollowsFingersThenTurns(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	// 手指往左（内容往左）露出右边的下一页
	h.fingers(400, 0, 10)
	if r.index != 0 {
		t.Fatalf("手指还没抬就翻了页：%d", r.index)
	}
	off, _ := r.shift(testerNow(h.tt), false)
	if off >= -300 {
		t.Errorf("当前页没跟着手指走：%v", off)
	}
	if ss := r.screens(testerNow(h.tt), false); len(ss) != 2 || ss[1].k != 1 || ss[1].sp[0] != 1 {
		t.Fatalf("右边没露出下一页：%+v", ss)
	}
	h.lift()
	if !h.at("第 1 话", "2 / 3") {
		t.Fatal("挪过一大半松手没翻页")
	}
	// 翻过去的那页从刚才的位置接着滑到位
	if off, moving := r.shift(testerNow(h.tt), false); !moving || off <= 0 {
		t.Errorf("翻过去没有接着滑：%v %v", off, moving)
	}
	h.tt.Advance(swipeSettle)
	if off, moving := r.shift(testerNow(h.tt), false); moving || off != 0 {
		t.Errorf("过渡走完没归位：%v %v", off, moving)
	}
}

func TestSwipeFollowsReadingDirection(t *testing.T) {
	h, r := swipeReader(t, "rtl")
	// 从右往左读：下一页在左边，手指往右挪才露出来
	h.fingers(400, 0, 10)
	h.lift()
	if r.index != 0 {
		t.Fatalf("往左挪不该翻到下一页：%d", r.index)
	}
	h.tt.Advance(swipeSettle)
	h.fingers(-400, 0, 10)
	h.lift()
	if !h.at("第 1 话", "2 / 3") {
		t.Fatal("从右往左读时往右挪没翻到下一页")
	}
}

func TestShortSwipeSpringsBack(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 15) // 慢慢挪一小段
	h.tt.Advance(100 * time.Millisecond)
	h.lift()
	if r.index != 0 {
		t.Fatalf("挪得不够也翻了：%d", r.index)
	}
	if off, moving := r.shift(testerNow(h.tt), false); !moving || off >= 0 {
		t.Errorf("没有回弹：%v %v", off, moving)
	}
	h.tt.Advance(swipeSettle)
	if off, _ := r.shift(testerNow(h.tt), false); off != 0 {
		t.Errorf("回弹后没归位：%v", off)
	}
}

func TestFlickTurnsAndBackFlickCancels(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2) // 快甩一下
	h.lift()
	if r.index != 1 {
		t.Fatalf("快甩没翻页：%d", r.index)
	}
	h.tt.Advance(swipeSettle)
	h.fingers(250, 0, 10)
	h.fingers(-60, 0, 2) // 挪过去又往回甩
	h.lift()
	if r.index != 1 {
		t.Errorf("往回甩还是翻了：%d", r.index)
	}
}

// 一次手势只翻一页，抬手后的惯性不翻；下一次手势照常翻。
func TestSwipeMomentumNeverTurns(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.lift()
	if !h.momentum(40, 0, 30) {
		t.Fatal("惯性没收下，会交给外面当滑动返回")
	}
	h.tt.Frame()
	if !h.at("第 1 话", "2 / 3") {
		t.Fatalf("一次手势加惯性应正好翻一页：%d", r.index)
	}
	h.fingers(500, 0, 10)
	h.lift()
	if !h.at("第 1 话", "3 / 3") {
		t.Error("新的一次手势没翻页")
	}
}

// 手指按在板上不动时不来事件：不论停多久都还跟着手，抬手才定。
func TestSwipeHoldsWhileFingersRest(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.tt.Advance(2 * time.Second)
	if r.index != 0 || !r.swipe.following() {
		t.Fatalf("手指停在板上没抬就按松手处理了：页 %d 跟手 %v", r.index, r.swipe.following())
	}
	if off, _ := r.shift(testerNow(h.tt), false); off >= -300 {
		t.Errorf("手指停住后画面没留在手指处：%v", off)
	}
	h.lift()
	if r.index != 1 {
		t.Errorf("停住后抬手没翻页：%d", r.index)
	}
}

// 快甩出去又停住再抬手：速度按抬手时算，停住就不算甩，挪得不够只回弹。
func TestFlickThenRestDoesNotTurn(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2)
	h.tt.Advance(300 * time.Millisecond)
	h.lift()
	if r.index != 0 {
		t.Errorf("甩出去停住再抬手也翻了：%d", r.index)
	}
}

// 手势作废（系统收走了手指）：挪得再远也只回弹。
func TestCanceledSwipeSpringsBack(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.end(ui.ScrollCanceled)
	if r.index != 0 || r.swipe.down {
		t.Fatalf("作废的手势翻了页或还在跟手：页 %d", r.index)
	}
	if off, moving := r.shift(testerNow(h.tt), false); !moving || off >= 0 {
		t.Errorf("作废后没有回弹：%v %v", off, moving)
	}
}

// Windows 精密触控板的 ScrollBegan 随第一下挪动一起来，那一下也算进位移。
func TestSwipeBeganCarriesFirstMove(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.tt.SendScroll(swipeAt, ui.ScrollEvent{DX: 300, Precise: true, Phase: ui.ScrollBegan})
	h.tt.SendScroll(swipeAt, ui.ScrollEvent{DX: 100, Precise: true, Phase: ui.ScrollMoved})
	if off, _ := r.shift(testerNow(h.tt), false); off > -390 {
		t.Errorf("ScrollBegan 带的位移没算上：%v", off)
	}
	h.lift()
	if r.index != 1 {
		t.Errorf("抬手没翻页：%d", r.index)
	}
}

// 没报 ScrollBegan 就来挪动（手势从别处开始）：照样跟手，抬手翻页。
func TestSwipeWithoutBegan(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	for range 10 {
		h.tt.SendScroll(swipeAt, ui.ScrollEvent{DX: 50, Precise: true, Phase: ui.ScrollMoved})
	}
	if !r.swipe.following() {
		t.Fatal("没有 ScrollBegan 的挪动没跟手")
	}
	h.lift()
	if r.index != 1 {
		t.Errorf("抬手没翻页：%d", r.index)
	}
}

// 不报阶段的设备没有抬手事件，靠安静一阵推断。
func TestUnphasedSwipeReleasesWhenQuiet(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.unphased(500, 0, 10)
	if r.index != 0 || !r.swipe.following() {
		t.Fatalf("不报阶段的挪动没跟手：页 %d", r.index)
	}
	h.tt.Advance(swipeQuiet + 50*time.Millisecond)
	if r.index != 1 {
		t.Errorf("手指不动一阵后没按松手处理：%d", r.index)
	}
}

func TestSwipeTakesSidewaysScroll(t *testing.T) {
	h, _ := swipeReader(t, "ltr")
	if !h.a.pagedScroll(ui.ScrollEvent{X: 500, Y: 400, DX: 20, Precise: true}, testerNow(h.tt)) {
		t.Error("横着滑没收下，会触发应用的滑动返回")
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
		t.Errorf("放大后滑动应只平移：页 %d 偏移 %v→%v", r.index, y, r.panY)
	}
	h.fingers(600, 0, 10) // 横向放得下，挪不动也不翻
	h.lift()
	if r.index != 0 {
		t.Errorf("放大时滑到边翻了页：%d", r.index)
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
		t.Fatal("适应宽度时页面没有超出窗口")
	}
	h.fingers(0, 5000, 40)
	h.lift()
	if r.index != 0 {
		t.Fatalf("一次手势挪到头就翻了页：%d", r.index)
	}
	h.momentum(0, 60, 30)
	if r.index != 0 {
		t.Fatalf("惯性撞到边翻了页：%d", r.index)
	}
	h.fingers(0, 500, 10)
	h.lift()
	if r.index != 1 {
		t.Errorf("到头后新的一次手势没翻页：%d", r.index)
	}
}

func TestVerticalSwipeTurnsOnlyWhenOn(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	if h.a.cfg.swipeVertical() {
		t.Fatal("竖向滑动翻页默认应关")
	}
	if h.a.pagedScroll(ui.ScrollEvent{X: 500, Y: 400, DY: 30, Precise: true}, testerNow(h.tt)) {
		t.Error("没开时竖着滑不该收下")
	}
	h.lift()
	h.fingers(0, 500, 10)
	h.lift()
	if r.index != 0 {
		t.Fatalf("没开时竖着滑翻了页：%d", r.index)
	}
	act(func() { h.a.setSwipeVertical(true) })()
	if !h.a.cfg.ReaderSwipeY {
		t.Fatal("开关没写进设置")
	}
	h.fingers(0, 500, 10)
	if ss := r.screens(testerNow(h.tt), false); len(ss) != 2 || !r.swipe.shownVertical() {
		t.Fatalf("竖着滑没在下方露出下一页：%+v", ss)
	}
	h.lift()
	if r.index != 1 {
		t.Fatalf("往下滚没翻到下一页：%d", r.index)
	}
	h.tt.Advance(swipeSettle)
	h.fingers(0, -500, 10)
	h.lift()
	if r.index != 0 {
		t.Errorf("往上滚没翻回上一页：%d", r.index)
	}
}

func TestPinchTakesOverSwipe(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.tt.Pinch(swipeAt, 1.5)
	h.fingers(100, 0, 5)
	h.lift()
	if r.index != 0 {
		t.Errorf("捏合后松手还是翻了页：%d", r.index)
	}
}

func TestSwipeWithReducedMotion(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.a.reduceMotion = true
	h.fingers(500, 0, 10)
	if off, _ := r.shift(testerNow(h.tt), true); off != 0 {
		t.Errorf("减少动画时画面跟着手指走了：%v", off)
	}
	h.lift()
	if r.index != 1 || !r.swipe.at.IsZero() {
		t.Errorf("减少动画时应直接翻页、不过渡：页 %d", r.index)
	}
}

// 本话末页往后滑：后面没有接上的一屏，越拉越紧；松手照翻页键的规矩进下一话。
func TestSwipePastChapterEnd(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	act(func() { h.a.show(2) })()
	h.until("本话末页", func() bool { return h.at("第 1 话", "3 / 3") })
	h.fingers(500, 0, 10)
	if _, ok := r.neighbor(-500, false); !ok {
		if off, _ := r.shift(testerNow(h.tt), false); off <= -400 {
			t.Errorf("没有下一屏时没有越拉越紧：%v", off)
		}
	}
	h.lift()
	h.until("滑进下一话", func() bool { return h.at("第 2 话", "1 / 3") })
}

func TestSwipeTurnsWholeSpread(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	act(func() { h.a.setDouble(true) })()
	h.until("第三页的图", func() bool { return r.pages[2].image != nil })
	first := r.spread()
	h.fingers(500, 0, 10)
	h.lift()
	if got := r.spread(); got[0] != first[len(first)-1]+1 {
		t.Errorf("双页时一次手势应翻一屏：%v → %v", first, got)
	}
}

// 第一话第一页往回滑：前面什么都没有，越拉越紧，松手回弹。
func TestSwipeBandsAtFirstPage(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(-600, 0, 10)
	if _, ok := r.neighbor(600, false); ok {
		t.Fatal("第一页前面不该有一屏")
	}
	if off, _ := r.shift(testerNow(h.tt), false); off <= 0 || off >= 300 {
		t.Errorf("没有越拉越紧：%v", off)
	}
	h.lift()
	if r.index != 0 {
		t.Errorf("第一页往回滑翻动了：%d", r.index)
	}
	h.tt.Advance(swipeSettle)
	if off, _ := r.shift(testerNow(h.tt), false); off != 0 {
		t.Errorf("没有回弹归位：%v", off)
	}
}

// 不报阶段的设备靠安静推断抬手时，速度按最后一次挪动时算：快甩一下也翻。
func TestUnphasedFlickReleasesWhenQuiet(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.unphased(60, 0, 2)
	h.tt.Advance(swipeQuiet + 50*time.Millisecond)
	if r.index != 1 {
		t.Errorf("没有抬手事件时快甩没翻页：%d", r.index)
	}
}

// 翻页过渡没走完就接着滑：接住的偏移只管画面，翻不翻按这次手势自己挪的算。
func TestCaughtSlideDoesNotTurnBack(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2)
	h.lift()
	if r.index != 1 {
		t.Fatalf("快甩没翻页：%d", r.index)
	}
	h.fingers(12, 0, 6) // 过渡中慢慢再往前挪一点
	h.lift()
	if r.index != 1 {
		t.Errorf("接住过渡后小挪一下翻动了：%d", r.index)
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
		t.Errorf("修饰键缩放后松手还是翻了页：页 %d 缩放 %v→%v", r.index, z, r.zoom)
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
		t.Fatalf("接连两次快甩应各翻一页：%d", r.index)
	}
	stride := r.stride(false)
	for range 20 {
		if off, _ := r.shift(testerNow(h.tt), false); off > stride || off < -stride {
			t.Fatalf("偏移超过一屏：%v", off)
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
	h.until("第三页的图", func() bool { return r.pages[2].image != nil })
	act(func() { h.a.show(1) })()
	h.tt.Frame()
	last := r.current().id
	h.fingers(500, 0, 10)
	h.lift()
	if r.current().id != last {
		t.Fatalf("最后一屏往后滑换了屏：%v → %v", last, r.current().id)
	}
	if off, _ := r.shift(testerNow(h.tt), false); off > 0 {
		t.Errorf("没换屏却当作翻过去滑到了另一侧：%v", off)
	}
}

// 关了自动进下一话时往回翻进已接上的上一话：过渡中离开的那一屏照样留着，不因规则不让翻回去就消失。
func TestBackwardChapterTurnKeepsOutgoingScreen(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	r := h.a.reader
	h.until("第 2 话", func() bool { return h.at("第 2 话", "1 / 3") })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("接上第 1 话", func() bool { return h.at("第 1 话", "3 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("回到第 2 话", func() bool { return h.at("第 2 话", "1 / 3") })
	act(func() { h.a.setAutoNext(false) })()
	was := r.current().id
	h.fingers(-60, 0, 2)
	h.lift()
	if !h.at("第 1 话", "3 / 3") {
		t.Fatal("往回快甩没翻进上一话")
	}
	ss := r.screens(testerNow(h.tt), false)
	if len(ss) != 2 || ss[1].id != was {
		t.Errorf("过渡中离开的那一屏没留着：%+v", ss)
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
		t.Errorf("窗口变小后偏移超出一屏：%v（一屏 %v）", off, r.stride(false))
	}
}
