package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// 触控板翻页。手指在板上时是不带惯性的精细滚动，手势的起止看 ScrollEvent.Phase：ScrollBegan 开始一次手势
// （macOS 落指时就来，不带位移；Windows 精密触控板随第一下挪动一起来），ScrollEnded 是抬手，ScrollCanceled 是手势作废，
// 抬手后接着来的惯性不带阶段。手指按在板上不动时不来事件，照样跟手，等抬手再定。
// 不报阶段的设备（高精度滚轮、Linux 的 X11 等）只能推断：安静了 swipeQuiet、或惯性开始算抬手。
//
// 一次手势挪够 swipeLock 时定性，之后整段（含惯性）不变：放大时、或画面溢出且能往这个方向挪时只移动画面，
// 挪到头也不翻，翻页要新的一次手势；否则跟手翻页，抬手时按位移与速度决定翻过去还是回弹，作废的只回弹，
// 一次手势最多翻一屏，惯性不翻。阅读器收下的滚动不再交给 MyGo 当作两指滑动返回。
const (
	swipeLock     = 8                      // 挪够这么远才定方向与性质
	swipeCommit   = 0.3                    // 跟手挪过一屏宽（竖向为高）的这么多，松手就翻
	swipeFlick    = 0.35                   // 松手时朝露出的那屏快过这个速度（DIP/ms）也翻
	swipeFlickMin = 16                     // 快甩也要挪过这么远，轻碰不翻
	swipeSample   = 80 * time.Millisecond  // 估松手速度用的最近一段
	swipeSettle   = 280 * time.Millisecond // 松手后翻过去或回弹的过渡
	swipeBand     = 0.55                   // 没有相邻一屏时的回弹阻尼
	swipeQuiet    = 200 * time.Millisecond // 不报阶段的设备上手指安静这么久算抬手
	pageGap       = 24                     // 滑动时相邻两屏之间的空隙
)

type swipeKind uint8

const (
	swipeOpen swipeKind = iota // 还没挪够，未定性
	swipePan                   // 只移动画面
	swipePage                  // 跟手翻页
	swipePass                  // 不归阅读器：未开竖向翻页时竖着滑一页放得下的画面
)

type swipeAxis uint8

const (
	axisFree swipeAxis = iota // 放大时两个方向一起挪
	axisX
	axisY
)

type swipeMove struct {
	at time.Time
	d  float32
}

// pageSwipe 是一次两指滑动与它松手后的过渡。手指离开后 kind 留着，惯性按它处理，直到下一次手势开始。
type pageSwipe struct {
	down bool
	// phased 表示这次手势报阶段，抬手等 ScrollEnded / ScrollCanceled，不靠安静推断
	phased     bool
	kind       swipeKind
	axis       swipeAxis
	sumX, sumY float32 // 定性前累计的位移
	// drag 是跟手翻页时当前屏沿翻页方向挪了多少（向右 / 下为正，未加回弹）
	drag  float32
	last  time.Time
	moves []swipeMove
	// 松手后的过渡：from 是起点偏移，按一屏的间距计，窗口变了也对得上；at 为零值表示没有；slideY 为真时过渡是竖向的。
	// out 是翻过去时离开的那一屏，过渡中照它画在另一侧，不按翻页规则重算（关了自动进下一话时往回翻，
	// 规则不让翻回去，那一屏也要留着）；回弹时为空
	from   float32
	at     time.Time
	slideY bool
	out    shownScreen
}

// shownScreen 按页认一屏，页表在前面接上一话、下标整体后移也找得回。
type shownScreen struct {
	pages  []pageKey
	halved bool
	half   int
}

func (r *reader) remember(s pageScreen) shownScreen {
	keys := make([]pageKey, len(s.sp))
	for i, p := range s.sp {
		keys[i] = r.key(r.pages[p])
	}
	return shownScreen{keys, s.halved, s.half}
}

// recall 找回记下的那一屏；有页已不在页表里时没有。
func (r *reader) recall(o shownScreen) (pageScreen, bool) {
	if len(o.pages) == 0 {
		return pageScreen{}, false
	}
	sp := make([]int, len(o.pages))
	for i, k := range o.pages {
		if sp[i] = r.find(k); sp[i] < 0 {
			return pageScreen{}, false
		}
	}
	return r.screenOf(sp, o.halved, o.half), true
}

func (s *pageSwipe) vertical() bool { return s.axis == axisY }

func (s *pageSwipe) following() bool { return s.down && s.kind == swipePage }

// stale 是不报阶段的手势安静够久，按抬手算。
func (s *pageSwipe) stale(now time.Time) bool {
	return s.down && !s.phased && now.Sub(s.last) >= swipeQuiet
}

// shownVertical 是画面正沿哪个方向滑：跟手时按手势，过渡时按过渡。
func (s *pageSwipe) shownVertical() bool {
	if s.following() {
		return s.vertical()
	}
	return s.slideY
}

// along 是滚动沿手势方向的分量：没放大时锁定一个方向，斜着滑不带出另一方向。
func (s *pageSwipe) along(dx, dy float32) (float32, float32) {
	switch s.axis {
	case axisX:
		return dx, 0
	case axisY:
		return 0, dy
	}
	return dx, dy
}

// speed 是松手前最近一段内容沿翻页方向的速度（DIP/ms）；停住不动再松手为 0。
func (s *pageSwipe) speed(now time.Time) float32 {
	var d float32
	for _, m := range s.moves {
		if now.Sub(m.at) <= swipeSample {
			d += m.d
		}
	}
	return d / float32(swipeSample.Milliseconds())
}

func (s *pageSwipe) follow(d float32, now time.Time) {
	s.drag += d
	keep := s.moves[:0]
	for _, m := range s.moves {
		if now.Sub(m.at) <= swipeSample {
			keep = append(keep, m)
		}
	}
	s.moves = append(keep, swipeMove{now, d})
}

// stride 是相邻两屏沿翻页方向的间距。
func (r *reader) stride(vertical bool) float32 {
	if vertical {
		return r.viewH + pageGap
	}
	return r.viewW + pageGap
}

// nextSide 是下一屏摆在当前屏的哪一侧：竖向在下，从右往左读在左，否则在右。
func (r *reader) nextSide(vertical bool) int {
	if !vertical && r.mode == "rtl" {
		return -1
	}
	return 1
}

// neighbor 是当前屏挪了 off 时露出的那一屏；到头（没有、或要换话）时没有。
func (r *reader) neighbor(off float32, vertical bool) (turnTarget, bool) {
	if off == 0 {
		return turnTarget{}, false
	}
	t := r.target(r.revealed(off, vertical), r.cfg.autoNext())
	return t, t.past == 0 && !t.held && r.screenAt(t).id != r.current().id
}

// revealed 是当前屏挪了 off 时露出的那一屏要翻的方向。
func (r *reader) revealed(off float32, vertical bool) int {
	return -int(sign(off)) * r.nextSide(vertical)
}

// band 是跟手位移 off 实际显示的偏移：有相邻一屏时跟手到底，没有时越拉越紧。
func (r *reader) band(off float32, vertical bool) float32 {
	stride := r.stride(vertical)
	if _, ok := r.neighbor(off, vertical); ok {
		return min(stride, max(-stride, off))
	}
	a := float32(math.Abs(float64(off)))
	return sign(off) * (1 - 1/(a*swipeBand/stride+1)) * stride
}

// shift 是这一帧当前屏沿翻页方向的偏移；moving 表示还在跟手或过渡没走完。减少动画时不跟手、不过渡。
func (r *reader) shift(now time.Time, reduce bool) (off float32, moving bool) {
	s := &r.swipe
	switch {
	case reduce:
		return 0, s.following()
	case s.following():
		return r.band(s.drag, s.vertical()), true
	case s.at.IsZero():
		return 0, false
	}
	t := float32(now.Sub(s.at)) / float32(swipeSettle)
	if t >= 1 {
		return 0, false
	}
	k := 1 - (1-t)*(1-t)*(1-t)
	return s.from * (1 - k) * r.stride(s.slideY), true
}

// stopSlide 让当前屏立刻归位：换了页或排法后，之前的滑动不再算数。手势本身（含要吞掉的惯性）不动。
func (r *reader) stopSlide() {
	r.swipe.drag, r.swipe.at, r.swipe.out = 0, time.Time{}, shownScreen{}
}

// swipeScroll 处理触控板的精细滚动，返回是否收下。
func (a *app) swipeScroll(ev ui.ScrollEvent, now time.Time) bool {
	r := a.reader
	s := &r.swipe
	switch ev.Phase {
	case ui.ScrollEnded, ui.ScrollCanceled:
		if s.down {
			a.releaseSwipe(now, now, ev.Phase == ui.ScrollEnded)
		}
		return s.kind != swipePass
	case ui.ScrollBegan:
		a.beginSwipe(true, now)
	case ui.ScrollMoved:
		if !s.down || !s.phased {
			a.beginSwipe(true, now) // 开头的 ScrollBegan 给了别处
		}
	default:
		// 不报阶段：抬手后的惯性，或不报阶段的设备上手指在板上
		if s.stale(now) {
			a.quietRelease(now)
		}
		if ev.Momentum {
			if s.down {
				a.releaseSwipe(now, now, true) // 惯性来了，手指已离开
			}
			switch s.kind {
			case swipePan:
				r.scrollPan(s.along(ev.DX, ev.DY))
			case swipePage:
			default:
				return false
			}
			return true
		}
		if !s.down && (ev.DX != 0 || ev.DY != 0) {
			a.beginSwipe(false, now)
		}
	}
	if !s.down || ev.DX == 0 && ev.DY == 0 {
		return s.kind != swipePass // macOS 落指的 ScrollBegan 不带位移
	}
	s.last = now
	switch s.kind {
	case swipeOpen:
		s.sumX, s.sumY = s.sumX+ev.DX, s.sumY+ev.DY
		if r.zoom > 1 {
			s.kind = swipePan
			r.scrollPan(s.sumX, s.sumY)
		} else if math.Hypot(float64(s.sumX), float64(s.sumY)) >= swipeLock {
			a.lockSwipe(now)
		}
	case swipePan:
		r.scrollPan(s.along(ev.DX, ev.DY))
	case swipePage:
		d := -ev.DX
		if s.vertical() {
			d = -ev.DY
		}
		s.follow(d, now)
	}
	return s.kind != swipePass
}

// beginSwipe 开始一次手势；上一次还没等到抬手的，按它最后一次挪动时抬手算。
func (a *app) beginSwipe(phased bool, now time.Time) {
	s := &a.reader.swipe
	if s.down {
		a.releaseSwipe(s.last, now, true)
	}
	s.down, s.phased, s.kind, s.axis, s.sumX, s.sumY, s.moves = true, phased, swipeOpen, axisFree, 0, 0, s.moves[:0]
}

// lockSwipe 在手势挪够时定方向与性质，补上之前攒下的位移。
func (a *app) lockSwipe(now time.Time) {
	r := a.reader
	s := &r.swipe
	s.axis = axisX
	if math.Abs(float64(s.sumY)) > math.Abs(float64(s.sumX)) {
		s.axis = axisY
	}
	dx, dy := s.along(s.sumX, s.sumY)
	switch {
	case r.overflows() && r.canPan(dx, dy):
		s.kind = swipePan
		r.scrollPan(dx, dy)
	case s.vertical() && !a.cfg.swipeVertical():
		s.kind = swipePass
		if r.overflows() {
			s.kind = swipePan // 挪到头了：收下，不翻页也不交给外面
		}
	default:
		// 上一次松手的过渡没走完就接着滑时让它直接到位，不接住：偏移始终不超过一屏，
		// 只画当前屏与一块相邻屏就够，翻不翻也只看这次手势
		r.stopSlide()
		s.kind = swipePage
		s.follow(-dx-dy, now)
	}
}

// quietRelease 是不报阶段的设备上靠安静推断的抬手：抬手发生在最后一次挪动之后，速度按那时算，
// 不然推断时刻离最后一次挪动总超过 swipeSample，快甩也算成停住再松手。
func (a *app) quietRelease(now time.Time) {
	s := &a.reader.swipe
	a.releaseSwipe(s.last, now, true)
}

// releaseSwipe 是手指离开：跟手翻页的按 lifted 时的位移与速度翻过去或回弹，过渡从 now 起；
// commit 为假是手势作废，只回弹。
func (a *app) releaseSwipe(lifted, now time.Time, commit bool) {
	r := a.reader
	s := &r.swipe
	s.down, s.phased, s.sumX, s.sumY = false, false, 0, 0
	if s.kind != swipePage {
		return
	}
	vertical := s.vertical()
	shown := r.band(s.drag, vertical)
	delta := 0
	if commit {
		delta = r.swipeTurn(s.drag, s.speed(lifted), vertical)
	}
	stride := r.stride(vertical)
	from, out := shown/stride, shownScreen{}
	if delta != 0 {
		was := r.current()
		a.turn(delta)
		if r.current().id != was.id {
			// 翻过去的那屏从刚才露出的位置接着滑到位
			from += float32(r.nextSide(vertical) * delta)
			out = r.remember(was)
		}
	}
	s.drag, s.moves = 0, s.moves[:0]
	if from != 0 && !a.reduceMotion {
		s.from, s.at, s.slideY, s.out = from, now, vertical, out
	}
}

// swipeTurn 是松手时要翻的方向：挪过 swipeCommit，或朝露出的那屏快甩；往回甩的不翻。
func (r *reader) swipeTurn(drag, speed float32, vertical bool) int {
	if drag == 0 {
		return 0
	}
	toward := speed * sign(drag)
	dist := float32(math.Abs(float64(drag)))
	switch {
	case toward <= -swipeFlick/2:
		return 0
	case dist >= r.stride(vertical)*swipeCommit, toward >= swipeFlick && dist >= swipeFlickMin:
		return r.revealed(drag, vertical)
	}
	return 0
}

// yieldSwipe 在捏合或修饰键滚轮缩放时交出跟手翻页：当前屏回弹，这次手势剩下的滚动只移动画面。
func (a *app) yieldSwipe(now time.Time) {
	r := a.reader
	s := &r.swipe
	if !s.following() {
		return
	}
	if off, _ := r.shift(now, a.reduceMotion); off != 0 {
		s.from, s.at, s.slideY, s.out = off/r.stride(s.vertical()), now, s.vertical(), shownScreen{}
	}
	s.kind, s.drag = swipePan, 0
}

// scrollPan 按滚动挪动放大或溢出的画面，返回挪动了没有。没放大、只是横向放不下时竖着滚就顺着阅读方向横移。
func (r *reader) scrollPan(dx, dy float32) bool {
	if _, h := r.shownSize(); r.zoom == 1 && h <= r.viewH+0.5 && dx == 0 {
		dx, dy = dy, 0
		if r.mode == "rtl" {
			dx = -dx
		}
	}
	x, y := r.panX, r.panY
	r.panX, r.panY = r.panX-dx, r.panY-dy
	r.clampPan()
	return x != r.panX || y != r.panY
}

// canPan 判断画面能不能按这次滚动挪动。
func (r *reader) canPan(dx, dy float32) bool {
	x, y := r.panX, r.panY
	moved := r.scrollPan(dx, dy)
	r.panX, r.panY = x, y
	return moved
}

func sign(v float32) float32 {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}

// screenID 认一屏：首页的 pageKey 与拆开时看哪一半（不拆为 -1）。滑动翻过去时那一屏的元素原样留着。
type screenID [3]int

// pageScreen 是正画着的一屏；k 为 0 是当前屏，±1 是滑动时露出的相邻一屏（右 / 下为正）。
type pageScreen struct {
	id     screenID
	sp     []int
	halved bool
	half   int
	k      int
}

func (r *reader) screenOf(sp []int, halved bool, half int) pageScreen {
	k := r.key(r.pages[sp[0]])
	id := screenID{k[0], k[1], -1}
	if halved {
		id[2] = half
	}
	return pageScreen{id: id, sp: sp, halved: halved, half: half}
}

// current 是正显示的一屏。
func (r *reader) current() pageScreen { return r.screenOf(r.spread(), r.halved(), r.half) }

// screenAt 是落点 t 显示的一屏。
func (r *reader) screenAt(t turnTarget) pageScreen {
	return r.screenOf(pickSpread(r.pages, r.double(), r.cfg.offsetFirst(), t.index, t.pin), r.splits(t.index), t.half)
}

// screens 是这一帧要画的几屏：当前屏，滑动时加上露出的那一屏。
func (r *reader) screens(now time.Time, reduce bool) []pageScreen {
	out := []pageScreen{r.current()}
	vertical := r.swipe.shownVertical()
	off, _ := r.shift(now, reduce)
	if off == 0 {
		return out
	}
	n, ok := r.recall(r.swipe.out)
	if r.swipe.following() || len(r.swipe.out.pages) == 0 {
		var t turnTarget
		t, ok = r.neighbor(off, vertical)
		n = r.screenAt(t)
	}
	if ok {
		n.k = -int(sign(off))
		out = append(out, n)
	}
	return out
}

// slots 是一屏里各页的画面，按从左到右。
func (r *reader) slots(s pageScreen) []pageSlot {
	out := make([]pageSlot, 0, len(s.sp))
	for _, i := range s.sp {
		q := r.pages[i]
		p := pageSlot{at: r.key(q), image: q.image, failed: q.err != nil, halved: s.halved}
		if s.halved {
			p.half = s.half
		}
		out = append(out, p)
	}
	if r.mode == "rtl" {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out
}
