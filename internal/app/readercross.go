package app

import (
	"errors"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 跨话时告诉人发生了什么。分页模式是顶上居中的一颗玻璃胶囊，长条是话与话之间的分隔（readerstrip.go），
// 两处认的是同一件事。胶囊一次只有一颗：连续跨话时换字、重新计时，不叠第二颗；
// 停下来等人的几种（关了连续阅读、在取、没取到、无法确认）不自动收，换了屏（showSpread）或处理掉为止。
// 翻过末页的那一下（往后翻、长条末尾块的「继续读」）不记在胶囊上，记在阅读器上（pushed）：只在人还看着末尾时
// （seesEnd）作数，分页换了屏、长条滚离了底就作废，回到末尾也不复活；等的东西到了，还作数才照翻过去再处理一次
// （settleCross）、拽进取到的下一话（joinAppendGo）。

// crossKind 是跨话时的那件事。
type crossKind uint8

const (
	crossNone crossKind = iota
	// crossFinished 是看过上一话的末页翻进下一话
	crossFinished
	// crossJump 是没看完上一话就进了别的一话（按钮、换话菜单、候选面板）：不说已读完
	crossJump
	// crossBack 是往回翻进上一话
	crossBack
	// crossHeld 是关了连续阅读，翻过末页停下；to 为空是下一话要在候选里选
	crossHeld
	// crossLoading 是下一话在取；to 为空是在等决定有没有下一话的章节（其他来源的，或重取中的这部的列表，见 list）
	crossLoading
	// crossFailed 是要去的那一话没取到
	crossFailed
	// crossUnsure 是无法确认还有没有下一话：有来源的章节没取到，或这部的列表没核对成（list）
	crossUnsure
)

// lasting 说这一种等人处理，不按时收起；换了屏就作废（showSpread）。
func (k crossKind) lasting() bool { return k >= crossHeld }

// crossStay 是转瞬的几种（读完、跳话、往回）展开后停留多久再收起。
const crossStay = 2300 * time.Millisecond

type crossing struct {
	kind     crossKind
	from, to step
	// source 是换了来源时进入的那个成员（多来源作品），没换为 0
	source int
	err    error
	retry  func() // crossFailed：照原来的接法再取一次
	// list 说在等的、拿不准的是这部的章节列表（重取中、读到最后时没核对成、断网），不是其他来源的章节
	list bool
	seq  uint64 // 每换一次加一：胶囊据此重新计时
}

// missed 是下一话没取到（后台预取，或长条末尾的「继续读」）：长条末尾据此给重试，照 how 再取；
// 取到或重试前不再自动预取，分页翻到头时照常再取（joinAppendGo）。
type missed struct {
	to  step
	err error
	how int
}

// cross 换上这次跨话；换了来源（多来源作品里进了另一个成员）就记下新来源。
func (a *app) cross(c crossing) {
	r := a.reader
	if r.rt != nil && c.from.d != nil && c.to.d != nil && c.from.d != c.to.d {
		c.source = c.to.d.m.id
	}
	r.crossSeq++
	c.seq = r.crossSeq
	r.cross = c
}

// crossed 是翻页从 from 进了 to 这一话：往后读时 from 读到了末页、进度也记成读完（ended）才说已读完，
// 往回瞄一眼上一话的末页再翻回来不算。
func (a *app) crossed(from, to step, forward bool) {
	r := a.reader
	k := crossBack
	if forward {
		k = crossJump
		if r.ended[from] {
			k = crossFinished
		}
	}
	a.cross(crossing{kind: k, from: from, to: to})
}

// pastEnd 是翻过了页表最后一页（看到了末尾，记下了 pushed）：接着取下一话、停下等人，或说到头了。
// autoNext 为假时停在末页给「继续读」。
func (a *app) pastEnd(autoNext bool) {
	r := a.reader
	last := r.path[len(r.path)-1]
	switch o := r.onward(last); {
	case o.kind == onEnd:
		a.reachEnd(last)
	case o.kind != onGo && o.kind != onAsk:
		a.stopAt(last, o, true)
	case !autoNext:
		a.cross(crossing{kind: crossHeld, from: last, to: o.to})
	case o.kind == onAsk:
		a.stopAt(last, o, true)
	case r.mode != "strip":
		a.cross(crossing{kind: crossLoading, from: last, to: o.to})
		a.fetchChapter(r, o.to, joinAppendGo)
	}
}

// retryCross 是胶囊上的「重试」：没取到的那一话再取；无法确认时重取没载入的来源与不是最新的列表，等它们到了再说。
func (a *app) retryCross() {
	r := a.reader
	switch c := r.cross; c.kind {
	case crossFailed:
		a.cross(crossing{kind: crossLoading, from: c.from, to: c.to})
		c.retry()
	case crossUnsure:
		a.reloadEnd()
		a.cross(crossing{kind: crossLoading, from: c.from, list: c.list})
		a.settleCross() // 没有可重取的时当场再说一次
	}
}

// reloadEnd 重取决定后面有没有下一话的章节：没查成的作品归属（查到了再取成员），没载入的来源，
// 和读到最后时没核对成的章节列表。
func (a *app) reloadEnd() {
	r := a.reader
	if h := r.home; h != nil {
		if h.work.sources() == sourcesUnknown {
			a.refreshWorkDetail(h)
		}
		a.loadMembers(h)
	}
	a.confirmEnd(true)
}

// settleCross 在等着的章节到了时（memberLoaded → readerSettled）收起「正在载入」；
// 翻过末页的那一下还作数（stillPushed：没离开过末尾，换了阅读模式也还看着末尾），就照翻过去处理一次。
func (a *app) settleCross() {
	r := a.reader
	c, last := r.cross, r.path[len(r.path)-1]
	if c.kind != crossLoading || c.to.d != nil || r.onward(last).kind == onWait || c.list && a.endState(last) == endPending {
		return
	}
	r.cross = crossing{}
	if r.stillPushed() {
		a.pastEnd(a.cfg.autoNext())
	}
}

// crossFail 是取 s 失败：下一话的后台预取（长条里接着读的、分页里等的时候翻离了末页的也是）记下，
// 留给长条末尾和下一次翻过末页；
// 人要的那次在胶囊上说，带重试；长条里没有胶囊，往回、跳话没取到照旧在顶栏说。
func (a *app) crossFail(s step, how int, re rerouted, rerouting bool, err error) {
	r := a.reader
	switch {
	case how == joinAppend, how == joinAppendGo && r.mode == "strip":
		r.miss = missed{s, err, how}
		return
	case r.mode == "strip":
		r.notice = readerLoadMessage(a.messages(), err)
		return
	}
	from := r.here()
	if how == joinAppendGo {
		from = r.path[len(r.path)-1]
	}
	retry := func() { a.fetchChapter(r, s, how) }
	if rerouting {
		retry = func() { a.reroute(s, re) }
	}
	a.cross(crossing{kind: crossFailed, from: from, to: s, err: err, retry: retry})
}

// crossReason 是没取到的原因，不带「页面载入失败」的前缀：胶囊前半句已经说了。
func crossReason(m locales.Messages, err error) string {
	if errors.Is(err, errReaderNoPages) {
		return m.ReaderNoPages()
	}
	var pe readerPagesError
	if errors.As(err, &pe) {
		return errorDetail(m, pe.cause)
	}
	return errorDetail(m, err)
}

// crossView 是胶囊此刻的内容；seq 变了就重建，连续跨话时胶囊本身留着、只换字。
// ended 是 from 读到了末页、进度也记成读完（停下给继续读时据此说不说已读完）。
type crossView struct {
	kind     crossKind
	from, to step
	source   int
	list     bool
	ended    bool
	seq      uint64
}

// crossCapsule 画分页模式跨话的胶囊：顶部居中，顶栏出来时让到它下面。只有按钮接输入。
func (a *app) crossCapsule(showBar func() bool) {
	c := ui.Current()
	r := a.reader
	m := locales.In(c.Locale())

	// 转瞬的几种展开 crossStay 后收起，换了一次就重新计时。到时从阅读器状态里清掉：胶囊跟着换主题、减少动画重建时，
	// 收起了的不会再冒出来
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.Watch(live(func() uint64 { return r.cross.seq }), func(_, _ uint64) {
		stop()
		if k := r.cross.kind; k == crossNone || k.lasting() {
			return
		}
		cancel = c.After(crossStay, act(func() {
			cancel = nil
			r.cross = crossing{}
		}))
	})
	ui.OnCleanup(stop)
	shown := func() bool {
		epoch.Get()
		return r.mode != "strip" && r.end == nil && r.cross.kind != crossNone && !a.motion.entering()
	}

	reduce := kitPrefs().ReduceMotion
	place := ui.Row().Style(
		style.Position(style.Absolute), style.Left(0), style.Right(0), style.Padding(0, 16), style.Justify(style.Center),
		style.Top(func() float32 {
			if showBar() {
				return edge + barH + 8
			}
			return edge
		}),
	).PassThrough(true)
	if !reduce {
		place.Style(ui.Animate(&ui.Transition{Position: true, Animation: ui.Animation{Duration: 320 * time.Millisecond, Ease: kitEaseOut}}))
	}
	place.Children(func() {
		ui.Show(shown, func() {
			box := ui.Row().Style(
				style.Height(crossH), style.MaxWidth(crossW), style.MinWidth(0), style.Shrink(1),
				style.Padding(4), style.Gap(8), style.Radius(crossH/2), style.Align(style.Center),
			)
			navGlass(box).PassThrough(true)
			// 从中间往两边展开成胶囊，收起时反过来；减少动画时只淡入淡出
			pill := style.ClipInset(style.Inset{Left: 50, Right: 50, Percent: true, Radius: crossH / 2})
			if reduce {
				box.Style(style.Enter(style.Opacity(0)), style.Exit(style.Opacity(0)),
					ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 150 * time.Millisecond}}))
			} else {
				box.Style(
					style.Enter(style.Opacity(0), style.Scale(0.8), pill),
					style.Exit(style.Opacity(0), style.Scale(0.8), pill),
					ui.Animate(&ui.Transition{Opacity: true, Pose: true, ClipInset: true,
						Animation: ui.Animation{Duration: 480 * time.Millisecond, Ease: kitEaseOut}, ExitDuration: 320 * time.Millisecond}),
				)
			}
			box.Children(func() {
				ui.DynamicOn(live(func() crossView {
					x := r.cross
					return crossView{x.kind, x.from, x.to, x.source, x.list, r.ended[x.from], x.seq}
				}), func(v crossView) { a.crossBody(m, v) })
			})
		})
	})
}

const (
	crossH = 40
	crossW = 560
)

// playOnce 让图标跟着出现播一次：出现后的下一帧才算激活，图标从未激活变成激活时播。
func playOnce() func() bool {
	on := ui.NewSignal(false)
	ui.OnFrame(func(ui.Frame) bool {
		on.Set(true)
		return false
	}).Start()
	return on.Get
}

// crossBody 是胶囊里的一行：图标、文字，停下等人的几种带按钮。只有按钮接输入，图标与文字不挡点击和触控板滑动，
// 截断的字也就没有悬停提示。
func (a *app) crossBody(m locales.Messages, v crossView) {
	r := a.reader
	t := ui.Untrack(ui.Current().Theme)
	muted := func(text string) ui.Element {
		return glassText(text).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
	}
	bold := func(text string) ui.Element {
		return glassText(text).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
	}
	glyph := func(icon *ui.SVG, col style.Color) {
		ui.Box().Style(style.Margin(0, 0, 0, 8), style.NoShrink(true)).IgnoreInput(true).Children(func() {
			glassGlyph(icon, 20, iconAnimOpts{Active: playOnce(), Color: col})
		})
	}
	button := func(text string, variant kitButtonVariant, trail *ui.SVG, do func()) {
		kitButton(text, kitButtonOpts{Variant: variant, Size: sizeSM, TrailIcon: trail, GlassInk: variant != btnPrimary}).
			Style(style.NoShrink(true)).OnClick(act(do))
	}
	name := func(s step) string { return s.chapter().name }
	text := func(build func()) {
		// 没有按钮时右边留出与图标那侧一样的边
		ui.Row().Style(style.Gap(6), style.MinWidth(0), style.Shrink(1), style.Align(style.Center),
			style.Margin(0, 8, 0, 0)).IgnoreInput(true).Children(build)
	}
	from := func() {
		if v.source != 0 && r.home != nil {
			muted(m.ReaderCrossFrom(r.home.sourceName(v.source)))
		}
	}
	switch v.kind {
	case crossFinished:
		glyph(iconCircleCheck, style.Color{})
		text(func() {
			muted(m.ReaderCrossFinished(name(v.from)))
			glassGlyph(iconArrowRight, 14, iconAnimOpts{Color: style.Palette.TextMuted, Opacity: 0.55, Disabled: true})
			bold(name(v.to))
			from()
		})
	case crossJump:
		glyph(iconBookOpen, style.Color{})
		text(func() {
			bold(name(v.to))
			from()
		})
	case crossBack:
		glyph(iconHistory, style.Color{})
		text(func() {
			muted(m.ReaderCrossBack())
			bold(name(v.to))
			from()
		})
	case crossHeld:
		// 同长条的分隔：往回瞄一眼没读过的上一话的末页再往后翻，只写这一话的名字，不说已读完。
		// 这一句从零长起（Grow），只占「继续读」剩下的：话名长时先截短它，按钮里的话名还放不下才截
		icon, said := iconBookOpen, name(v.from)
		if v.ended {
			icon, said = iconCircleCheck, m.ReaderCrossFinished(name(v.from))
		}
		glyph(icon, style.Color{})
		muted(said).Style(style.MinWidth(0), style.Grow(1)).IgnoreInput(true)
		label := m.ReaderCrossContinueAny()
		if v.to.d != nil {
			label = m.ReaderCrossContinue(name(v.to))
		}
		kitButton(label, kitButtonOpts{Variant: btnPrimary, Size: sizeSM, TrailIcon: iconArrowRight, Shrink: true}).
			OnClick(act(func() { a.turn(1) }))
	case crossLoading:
		ui.Box().Style(style.Margin(0, 0, 0, 8), style.NoShrink(true)).IgnoreInput(true).Children(func() { spinner() })
		text(func() {
			switch {
			case v.to.d == nil && v.list:
				muted(m.ReaderEndChecking())
				return
			case v.to.d == nil:
				muted(m.ReaderRouteLoading())
				return
			}
			muted(m.ReaderCrossLoading())
			bold(name(v.to))
		})
	case crossFailed:
		glyph(iconUpdates, errText(t))
		ui.Row().Style(style.Gap(6), style.MinWidth(0), style.Shrink(1), style.Align(style.Center)).IgnoreInput(true).Children(func() {
			glassText(m.ReaderCrossFailed(name(v.to))).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
			reason := crossReason(m, r.cross.err)
			glassText(reason).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
		})
		button(m.CommonRetry(), btnSecondary, nil, a.retryCross)
		button(m.ReaderCrossExit(), btnGhost, nil, a.closeReader)
	case crossUnsure:
		glyph(iconRefresh, style.Color{})
		say := m.ReaderRouteUnsure()
		if v.list {
			say = m.ReaderEndUnsure()
		}
		ui.Box().Style(style.MinWidth(0), style.Shrink(1), style.Margin(0, 8, 0, 0)).IgnoreInput(true).Children(func() {
			glassText(say).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
		})
		// 服务端多出了新话时重取也换不了手上的列表，回作品详情去看；断网时重取不到，不给重试
		ui.Show(live(func() bool { return v.list && a.listNewer(v.from) }), func() {
			button(m.ReaderBackToDetail(), btnSecondary, nil, a.readerToDetail)
		}, func() {
			if a.conn != nil {
				button(m.CommonRetry(), btnSecondary, nil, a.retryCross)
			}
		})
	}
}
