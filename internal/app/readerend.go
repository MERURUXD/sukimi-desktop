package app

import (
	"math"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 完成界面：翻过最后一话的末页、确知没有下一话时接在后面，像多出来的一页。它不是页：不算页数、双页配对、
// 书签、进度、预载和超分队列，页表原样留着，往回翻就是最后一页。
// 读到这里多半是追平了更新而不是读完全作，标题按作品状态说。

// endTitle 是完成界面的标题。
type endTitle uint8

const (
	endLast     endTitle = iota // 状态未知、停更、授权：已读到最后一话
	endCaughtUp                 // 连载中、休载：已追至最新话
	endSeries                   // 已完结且每话都读过：全作阅读完成
	endFinal                    // 已完结但中间有没读的：最终话已读完
)

type readerEnd struct {
	last step
	// spent 是这部作品读过的时长；timed 为假是没取到（Suwayomi 没有阅读统计），整行不显示
	spent time.Duration
	timed bool
}

// endSummary 是完成界面的标题与读过、没读的话数。按各话此刻的已读现算：前几话的已读写成了才记上（saved），
// 完成界面开着时写成的跟着变。
type endSummary struct {
	title  endTitle
	read   int  // 读过的话数，刚读完的这一话算上（还在写），没写成的（unsaved）不算
	unread int  // 没读的话数，图源上已经没有的不算
	first  step // 第一话没读的
}

// endOf 按作品状态与作品各话的已读定完成界面要说的：一话有一个来源的版本读过就算读过，同详情的统一列表。
func (r *reader) endOf(last step) endSummary {
	var e endSummary
	for _, vs := range r.workChapters(last) {
		there := slices.IndexFunc(vs, func(s step) bool { return !s.chapter().missing })
		switch {
		case slices.ContainsFunc(vs, func(s step) bool { return s == last && !r.unsaved.has(s.id) || s.chapter().read }):
			e.read++
		case there < 0:
			// 各版本在图源上都已经没有了：不算没读
		default:
			if e.unread == 0 {
				e.first = vs[there] // 首选来源的版本没有了，就去图源上还在的那个
			}
			e.unread++
		}
	}
	switch last.d.status {
	case backend.StatusOngoing, backend.StatusOnHiatus:
		e.title = endCaughtUp
	case backend.StatusCompleted, backend.StatusPublishingFinished:
		e.title = endSeries
		if e.unread > 0 {
			e.title = endFinal
		}
	}
	return e
}

// workChapters 是 last 所在作品按阅读顺序的各话，每话是手上有的各个版本，首选来源在前：多来源作品是统一结果里
// last 所在的那一串（规划说到头时各成员都已载入），单来源是这部的章节。
func (r *reader) workChapters(last step) [][]step {
	if rt := r.rt; rt != nil {
		for _, seq := range rt.unified().Sequences {
			if seq.IndexOf(ref(last)) < 0 {
				continue
			}
			var out [][]step
			for _, en := range seq.Entries {
				var vs []step
				for _, v := range en.Versions {
					if s, ok := rt.at(v); ok {
						vs = append(vs, s)
					}
				}
				if len(vs) > 0 {
					out = append(out, vs)
				}
			}
			return out
		}
	}
	d := last.d
	out := make([][]step, len(d.chapters))
	for i, c := range d.chapters {
		out[i] = []step{{d, c.id}}
	}
	return out
}

func (t endTitle) text(m locales.Messages) string {
	switch t {
	case endCaughtUp:
		return m.ReaderEndCaughtUp()
	case endSeries:
		return m.ReaderEndSeries()
	case endFinal:
		return m.ReaderEndFinal()
	}
	return m.ReaderEndLast()
}

// endSure 是翻过最后一话的末页时能不能确知没有下一话。
type endSure uint8

const (
	endKnown   endSure = iota
	endPending         // 章节列表在重取：等它
	endUnknown         // 断网、读到最后时没核对成：重取再说
	// endNewer 是读的途中服务端多出了新话：阅读器开着时不换章节列表，重取也一样，回作品详情才看得到
	endNewer
)

// endLists 是决定 last 之后有没有下一话的章节列表：这部，多来源作品再加上其他成员（规划说到头时它们都已载入）。
func (r *reader) endLists(last step) []*detail {
	ds := []*detail{last.d}
	if r.rt != nil && r.home.work != nil {
		for _, id := range r.home.work.work.MangaIDs {
			if md := r.home.member(id); md != nil && md != last.d {
				ds = append(ds, md)
			}
		}
	}
	return ds
}

// confirmEnd 在最后一话的末页进了预载范围时（readerShift）向服务端再取一次决定有没有下一话的章节列表：
// 手上的可能是打开详情时取的，阅读器开着时服务端的变更通知压着不处理（applyChanges），读的途中多出的新话
// 只有再取一次才知道。每份在本次阅读里核对一次；没核对成的，again 时（翻过末页、重试）再取。
func (a *app) confirmEnd(again bool) {
	r := a.reader
	last := r.path[len(r.path)-1]
	if a.conn == nil || r.onward(last).kind != onEnd {
		return
	}
	if r.endAsked == nil {
		r.endAsked = map[*detail]uint64{}
	}
	h := r.home
	for _, d := range r.endLists(last) {
		if gen, asked := r.endAsked[d]; asked && (d.listed > gen || r.checking(d) || !again) {
			continue
		}
		r.endAsked[d] = d.listed
		switch {
		case r.checking(d):
			// 在取、排着的不再发，那一份到了也算核对过
		case h != nil && d != h && h.member(d.m.id) == d:
			// 其他成员排进取成员的队列，同受并发上限
			h.work.pending = append(h.work.pending, d.m.id)
		default:
			a.refreshDetail(d)
		}
	}
	if h != nil {
		a.pumpMembers(h)
	}
}

// checking 说 d 的章节列表在取，或作为其他成员排着等取（pumpMembers）。
func (r *reader) checking(d *detail) bool {
	if d.refreshing {
		return true
	}
	h := r.home
	return h != nil && d != h && h.work != nil && slices.Contains(h.work.pending, d.m.id)
}

// endState 看决定有没有下一话的章节列表读到最后时核对过没有（confirmEnd）。
func (a *app) endState(last step) endSure {
	r := a.reader
	if a.conn == nil {
		return endUnknown
	}
	sure := endKnown
	for _, d := range r.endLists(last) {
		gen, asked := r.endAsked[d]
		switch {
		case r.checking(d):
			return endPending
		case d.newer:
			sure = endNewer
		case (!asked || d.listed == gen) && sure == endKnown:
			sure = endUnknown
		}
	}
	return sure
}

// listNewer 说 from 之后拿不准有没有下一话是因为服务端多出了新话：这时给「返回作品详情」而不是重试。
func (a *app) listNewer(from step) bool { return a.endState(from) == endNewer }

// reachEnd 是翻过了最后一话的末页（seesEnd）：确知没有下一话才进完成界面，列表在重取就等，拿不准只说无法确认。
func (a *app) reachEnd(last step) {
	switch a.endState(last) {
	case endKnown:
		a.finish(last)
	case endPending:
		a.cross(crossing{kind: crossLoading, from: last, list: true})
	default:
		a.cross(crossing{kind: crossUnsure, from: last, list: true})
	}
}

// finish 打开完成界面，按作品取一次阅读时长。
func (a *app) finish(last step) {
	r := a.reader
	// 长条的当前页是最上面一行：到了底它可能还在前一话，短短的最后一话整个露在下面、从没当过当前页。完成界面接在
	// 末页后面，先把当前页挪到末页，照读到末页记进度，详情里的读过才与完成界面数的一样
	if r.mode == "strip" && r.here() != last {
		r.index = len(r.pages) - 1
		a.readerSettled()
	}
	e := &readerEnd{last: last}
	r.end, r.cross, r.pushed = e, crossing{}, false
	r.pull.Set(0)
	// 完成界面不是页：停表，回到页上（unfinish）再接着记。正读的这一次还没报（隔一阵、换话、关阅读器才报），
	// 停表时报上去
	a.readingPause()
	rs, ok := a.conn.(backend.ReadingStats)
	if !ok {
		return
	}
	q := backend.StatsQuery{MangaID: int64(last.d.m.id)}
	if r.home != nil && r.home.work.multi() {
		q = backend.StatsQuery{WorkID: r.home.work.work.ID}
	}
	ctx := a.sessionCtx
	// 刚报的发完再取，时长里才有这一次；没发出去就不显示
	a.afterReading(func(sent bool) {
		if !sent || a.reader != r || r.end != e {
			return
		}
		a.later(func() func() {
			rep, err := rs.ReadingStats(ctx, q)
			return func() {
				if a.reader == r && r.end == e && err == nil {
					e.spent, e.timed = rep.Duration, true
				}
			}
		})
	})
}

// unfinish 从完成界面回到最后一页。
func (a *app) unfinish() {
	r := a.reader
	r.end, r.barSince = nil, a.now
	a.readingResume()
}

// endPrimary 是完成界面的主按钮（Enter）：返回作品详情。
func (a *app) endPrimary() { a.readerToDetail() }

// readEnd 是完成界面上的「读第 N 话」：去第一话没读的。
func (a *app) readEnd(to step) {
	a.reader.end = nil
	a.readingResume() // 没换成时人还在最后一页上读
	a.pickChapter(to)
}

// originLabel 是「返回」打开阅读器之前那一栏的按钮文字。
func (a *app) originLabel(m locales.Messages) string {
	for _, n := range navItems {
		if n.section == a.section {
			return m.DetailBackTo(n.label(m))
		}
	}
	return m.ReaderBack()
}

// pullable 说长条正停在最后一话的底上（seesEnd），往下拉能打开完成界面。
func (a *app) pullable() bool {
	r := a.reader
	if r.mode != "strip" || r.end != nil || !r.seesEnd() {
		return false
	}
	last := r.path[len(r.path)-1]
	return r.onward(last).kind == onEnd && a.endState(last) == endKnown
}

// seesEnd 说人看到了页表最后一页的末尾、排版已定：翻过末页、往下拉、等到的东西接着处理只认这一处。
// 分页是这一屏含末页、照进度算读到了它（atEnd：双页配对、拆不拆已定，拆开的到了后一半）；长条是滚到了底、
// 末页的比例已知：还在载（或没载成）时按占位的比例排，载完可能更高，底就不在这里了。
func (r *reader) seesEnd() bool {
	last := len(r.pages) - 1
	if r.mode == "strip" {
		return r.atBottom() && r.pages[last].aspect > 0
	}
	return slices.Contains(r.spread(), last) && r.atEnd()
}

// stillPushed 说翻过末页的那一下（pushed）还作数：人离开了末尾（seesEnd 不再成立）就作废，回到末尾也不复活。
func (r *reader) stillPushed() bool {
	if r.pushed && !r.seesEnd() {
		r.pushed = false
	}
	return r.pushed
}

// dropWait 是人离开了停下等人的那个位置：翻过末页的那一下和停下等人的胶囊都作废。
func (r *reader) dropWait() {
	r.pushed = false
	if r.cross.kind.lasting() {
		r.cross = crossing{}
	}
}

// atBottom 说长条滚到了底：末尾块整个露出来了。
func (r *reader) atBottom() bool {
	s := r.list.state()
	return s.Y() >= s.MaxY()-0.5
}

// pullFull 是往下拉多远打开完成界面：约三分之一屏。
func (r *reader) pullFull() float32 { return max(r.viewH/3, 1) }

// stripPull 是长条到了底还往下拉：拉够 pullFull 打开完成界面，没拉够松手（或安静了 swipeQuiet）就回弹。
// 惯性不算拉。
func (a *app) stripPull(ev ui.ScrollEvent, now time.Time) bool {
	r := a.reader
	pull := r.pull.Peek()
	switch {
	case ev.Phase == ui.ScrollEnded || ev.Phase == ui.ScrollCanceled:
		r.pull.Set(0)
		return false
	case ev.Momentum || !a.pullable():
		r.pull.Set(0)
		return false
	case ev.DY <= 0 && pull == 0:
		return false
	}
	if now.Sub(r.pullAt) >= swipeQuiet {
		pull = 0
	}
	pull, r.pullAt = max(0, pull+ev.DY), now
	r.pull.Set(pull)
	if pull >= r.pullFull() {
		a.finish(r.path[len(r.path)-1])
	}
	return true
}

// pullRing 是末尾块里跟着往下拉填满的小圆圈。
func (a *app) pullRing(col, track style.Color) {
	r := a.reader
	ring := ui.Box().Style(style.Width(pullRingD), style.Height(pullRingD), style.NoShrink(true))
	// 拉着的时候按帧重画，安静够久就回弹清零
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if r.pull.Peek() > 0 && f.Now.Sub(r.pullAt) >= swipeQuiet {
			r.pull.Set(0)
		}
		ring.Repaint()
		return r.pull.Peek() > 0
	})
	ui.Watch(func() bool { return r.pull.Get() > 0 }, func(on, _ bool) {
		if on {
			loop.Start()
		}
	})
	ring.Draw(func(p *ui.Painter, b ui.Rect) {
		const w = 3
		cx, cy, rad := b.X+b.W/2, b.Y+b.H/2, b.W/2-w/2
		p.StrokePath(new(ui.Path).Circle(cx, cy, rad), w, track)
		if k := min(r.pull.Peek()/r.pullFull(), 1); k > 0 {
			p.StrokePath(topCircle(cx, cy, rad).Trim(0, k), w, col)
		}
	})
}

const pullRingD = 44

// topCircle 是从正上方起、顺时针的一整圈。
func topCircle(cx, cy, r float32) *ui.Path {
	const k = 0.5522847498
	p := new(ui.Path).MoveTo(cx, cy-r)
	p.CubeTo(cx+r*k, cy-r, cx+r, cy-r*k, cx+r, cy)
	p.CubeTo(cx+r, cy+r*k, cx+r*k, cy+r, cx, cy+r)
	p.CubeTo(cx-r*k, cy+r, cx-r, cy+r*k, cx-r, cy)
	p.CubeTo(cx-r, cy-r*k, cx-r*k, cy-r, cx, cy-r)
	return p
}

// endView 是完成界面：盖住页面，中间一摞书、标题、作品与最后一话、阅读统计和去处。
func (a *app) endView(e *readerEnd) {
	c := ui.Current()
	r := a.reader
	m := locales.In(c.Locale())
	t := ui.Untrack(c.Theme)
	ink, muted, fill, _ := a.stripTone(t)
	reduce := kitPrefs().ReduceMotion

	stage := ui.Column().Style(
		style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
		style.Align(style.Center), style.Justify(style.Center), style.Padding(barH, 24),
		style.Background(func() style.Color {
			epoch.Get()
			return readerBackground(c.Theme(), a.cfg.readerBg())
		}),
	)
	// 底下的页面不接键（readerTakesKeys），这里只接 Esc、Enter 和往回翻：往回回到最后一页（turn），往后没有了
	key := func(mods ui.Modifiers, k ui.Key, fn func()) {
		ui.Shortcut(mods, k, act(func() {
			if a.readerKeysFree(r) {
				fn()
			}
		}))
	}
	key(0, ui.KeyEscape, a.closeReader)
	key(0, ui.KeyEnter, a.endPrimary)
	key(0, ui.KeyPageUp, a.unfinish)
	key(ui.Shift, ui.KeySpace, a.unfinish)
	key(0, ui.KeyUp, func() {
		if r.mode == "strip" {
			a.unfinish()
		}
	})
	key(0, ui.KeyLeft, func() {
		if r.mode != "strip" {
			a.turn(r.forward(true))
		}
	})
	key(0, ui.KeyRight, func() {
		if r.mode != "strip" {
			a.turn(r.forward(false))
		}
	})

	// 往回滚、往回横移回到最后一页：过 swipeLock 才算，免得碰一下触控板就走
	var back float32
	stage.OnScroll(func(ev ui.ScrollEvent) bool {
		if ev.Momentum {
			return true
		}
		d := ev.DY
		if r.mode != "strip" && math.Abs(float64(ev.DX)) > math.Abs(float64(ev.DY)) {
			d = ev.DX * float32(r.nextSide(false))
		}
		if back = min(back+d, 0); back <= -swipeLock {
			act(a.unfinish)()
		}
		return true
	})

	// 出现后的下一帧才放进里面的东西：它们的父元素上一帧已在，才演进场
	armed := ui.NewSignal(false)
	ui.OnFrame(func(ui.Frame) bool {
		armed.Set(true)
		return false
	}).Start()
	// 一摞书在圆浮起之后落下
	play := ui.NewSignal(false)
	stop := c.After(300*time.Millisecond, func() { play.Set(true) })
	ui.OnCleanup(stop)

	enter := func(el ui.Element, delay, dur time.Duration, rise bool) ui.Element {
		if reduce {
			delay, dur, rise = 0, 150*time.Millisecond, false
		}
		from := []style.Attr{style.Opacity(0)}
		if rise {
			from = append(from, style.Scale(0.94))
		}
		return el.Style(style.Enter(from...),
			ui.Animate(&ui.Transition{Opacity: true, Pose: rise, Animation: ui.Animation{Duration: dur, Delay: delay, Ease: kitEaseOut}}))
	}
	sum := ui.NewMemo(live(func() endSummary { return r.endOf(e.last) }))
	stage.Children(func() {
		ui.Show(armed.Get, func() {
			enter(ui.Box().Style(style.Width(endIconD), style.Height(endIconD), style.Radius(endIconD/2), style.Background(fill),
				style.Align(style.Center), style.Justify(style.Center), style.Margin(0, 0, 24, 0)), 0, 360*time.Millisecond, true).
				Children(func() { animIcon(iconBooks, 56, iconAnimOpts{Active: play.Get, Color: ink}) })
			enter(ui.Text(func() string { return sum.Get().title.text(m) }), 300*time.Millisecond, 240*time.Millisecond, false).
				Style(style.FontSize(fontPage), style.FontWeight(700), style.TextColor(ink), style.TextAlign(style.Center))
			enter(ui.Column(), 360*time.Millisecond, 240*time.Millisecond, false).Style(style.Align(style.Center), style.Gap(8), style.Margin(8, 0, 0, 0)).Children(func() {
				ui.Text(r.d.name()+" · "+e.last.chapter().name).Style(style.FontSize(fontBody), style.TextColor(muted), style.TextAlign(style.Center), style.MaxWidth(560))
				ui.Show(live(func() bool { return e.timed }), func() {
					ui.Text(live(func() string { return m.ReaderEndStats(sum.Get().read, rsDuration(m, e.spent)) })).
						Style(style.FontSize(fontSmall), style.TextColor(muted), style.FontFeatures("tnum"))
				})
				ui.DynamicOn(sum.Get, func(s endSummary) {
					if s.title != endFinal {
						return
					}
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(m.ReaderEndUnread(s.unread)).Style(style.FontSize(fontSmall), style.TextColor(muted))
						kitButton(m.ReaderEndRead(s.first.chapter().name), kitButtonOpts{Variant: btnSecondary, Size: sizeSM}).
							OnClick(act(func() { a.readEnd(s.first) }))
					})
				})
				// 顶栏收着，进度没写成在这里说
				ui.DynamicOn(live(func() string {
					if len(r.unsaved.writes) == 0 {
						return ""
					}
					return m.ReaderProgressSaveFailed(errorDetail(m, r.unsaved.err))
				}), func(msg string) {
					if msg != "" {
						problemLine(msg, act(a.retryProgress))
					}
				})
				ui.Row().Style(style.Gap(12), style.Margin(20, 0, 0, 0)).Children(func() {
					kitButton(m.ReaderBackToDetail(), kitButtonOpts{Variant: btnPrimary, Size: sizeLG}).OnClick(act(a.endPrimary))
					if !a.readerFromDetail() {
						kitButton(a.originLabel(m), kitButtonOpts{Variant: btnSecondary, Size: sizeLG}).OnClick(act(a.closeReader))
					}
				})
			})
		})
	})
}

const endIconD = 104
