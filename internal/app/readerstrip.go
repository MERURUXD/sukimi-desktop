package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 长条里话与话之间的分隔，和分页模式的跨话胶囊（readercross.go）说的是同一件事。分隔画在每一话末页那一行的下面，
// 行号仍是页号：进度、书签、跳页、预载都不用换算；用按钮或换话菜单跳过去时从新话开头排，顶上自然没有分隔。
// 页表最后一话的末页下面是末尾块：下一话在取、没取到、关了连续阅读、无法确认、到头了。

// edgeKind 是某一话末页下面画的东西。
type edgeKind uint8

const (
	edgeNone     edgeKind = iota
	edgeNext              // 下一话已接在下面
	edgeLoading           // 下一话在取（或马上要取）
	edgeWait              // 规划在等其他来源的章节
	edgeFailed            // 下一话没取到
	edgeHeld              // 关了连续阅读：停在这里给继续读
	edgeUnsure            // 无法确认还有没有下一话
	edgeChecking          // 这部的章节列表在重取：等它再说有没有下一话
	edgeEnd               // 确实到头了：往下拉打开完成界面
	edgeDone              // 要在候选里选下一话：只说这一话读完了
)

// stripEdge 是一话末页下面那一块此刻的样子；值变了才重建。
type stripEdge struct {
	kind     edgeKind
	from, to step
	ended    bool
	source   int
	list     bool // edgeUnsure：拿不准的是这部的章节列表，不是其他来源的章节
	dark     bool // 阅读背景是深色：换了背景设置或主题就重画
}

// edgeAfter 是第 i 页下面画的东西：不是一话的末页时没有。
func (a *app) edgeAfter(i int) stripEdge {
	r := a.reader
	if i < 0 || i >= len(r.pages) {
		return stripEdge{}
	}
	p := r.pages[i]
	if p.num != p.total-1 {
		return stripEdge{}
	}
	s := r.stepOf(p)
	e := stripEdge{from: s, ended: r.ended[s]}
	if p.step+1 < len(r.path) {
		e.kind, e.to = edgeNext, r.path[p.step+1]
		if r.rt != nil && e.to.d != s.d {
			e.source = e.to.d.m.id
		}
		return e
	}
	o := r.onward(s)
	switch o.kind {
	case onGo:
		e.to = o.to
		_, busy := r.fetching[o.to]
		switch {
		case busy:
			e.kind = edgeLoading
		case r.miss.to == o.to:
			e.kind = edgeFailed
		case !a.cfg.autoNext() || a.conn == nil && !a.offlineHas(o.to.id):
			// 断网时没存的下一话不预取（readerShift）：给继续读，点了才去取、没取到就说
			e.kind = edgeHeld
		default:
			e.kind = edgeLoading
		}
	case onWait:
		e.kind = edgeWait
	case onUnsure:
		e.kind = edgeUnsure
	case onEnd:
		switch a.endState(s) {
		case endKnown:
			e.kind = edgeEnd
		case endPending:
			e.kind = edgeChecking
		default:
			e.kind, e.list = edgeUnsure, true
		}
	default:
		e.kind = edgeDone
	}
	return e
}

// stripGo 是末尾块上的「继续读」：同翻过末页（先滚到底，记下 pushed），取下一话接在下面，取到时那一下还作数就滚过去。
func (a *app) stripGo(to step) {
	r := a.reader
	r.list.ScrollToEnd()
	r.pushed = true
	a.fetchChapter(r, to, joinAppendGo)
}

// stripRetry 是末尾块上的「重试」：没取到的下一话照原来的接法再取，无法确认时重取没载入的来源。
func (a *app) stripRetry(e stripEdge) {
	r := a.reader
	switch e.kind {
	case edgeFailed:
		how := r.miss.how
		r.miss = missed{}
		if how == joinAppendGo {
			a.stripGo(e.to) // 没取到的是「继续读」那次
			return
		}
		a.fetchChapter(r, e.to, how)
	case edgeUnsure:
		a.reloadEnd()
	}
}

// readerFromDetail 说阅读器是从这部作品的详情页打开的：关掉就回到详情。
func (a *app) readerFromDetail() bool {
	r, d := a.reader, a.shownDetail()
	return d != nil && (d == r.d || d.member(r.d.m.id) == r.d)
}

// readerToDetail 是「返回作品详情」：从详情页打开的就是关掉阅读器；否则关掉后打开这部作品的详情，
// 详情的返回回到打开阅读器之前的那一栏。断网时没有详情页，只关掉阅读器。
func (a *app) readerToDetail() {
	r := a.reader
	if a.readerFromDetail() || a.conn == nil {
		a.closeReader()
		return
	}
	m := r.d.m
	if r.home != nil {
		m = r.home.m
	}
	from := a.section
	a.dropMotion()
	a.leaveReader()
	a.openDetailFrom(m, from)
}

// stripTone 是长条里分隔的颜色：跟着阅读背景而不是主题，白底上深字、黑底上浅字。
func (a *app) stripTone(t *ui.Theme) (ink, muted, fill, hair style.Color) {
	ink, muted = readerInk(t, a.cfg.readerBg())
	if readerDark(t, a.cfg.readerBg()) {
		return ink, muted, style.RGBA(255, 255, 255, 0.08), style.RGBA(255, 255, 255, 0.14)
	}
	return ink, muted, style.RGBA(0, 0, 0, 0.06), style.RGBA(0, 0, 0, 0.12)
}

const (
	edgeH     = 56 // 只有一颗小胶囊的分隔
	edgePillH = 32
)

// stripEdgeView 画第 at 页下面的分隔或末尾块。
func (a *app) stripEdgeView(at pageKey, width style.Attr) {
	c := ui.Current()
	r := a.reader
	ui.DynamicOn(live(func() stripEdge {
		e := a.edgeAfter(r.find(at))
		e.dark = e.kind != edgeNone && readerDark(c.Theme(), a.cfg.readerBg())
		return e
	}), func(e stripEdge) {
		if e.kind == edgeNone {
			return
		}
		m := locales.In(c.Locale())
		t := ui.Untrack(c.Theme)
		ink, muted, fill, hair := a.stripTone(t)
		text := func(s string, col style.Color, weight int, shrink bool) {
			el := ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(col), style.SingleLine(true))
			if weight > 0 {
				el.Style(style.FontWeight(weight))
			}
			if shrink {
				el.Style(style.MinWidth(0), style.Shrink(1)).TooltipTruncated()
			} else {
				el.Style(style.NoShrink(true))
			}
		}
		icon := func(ic *ui.SVG, col style.Color) {
			animIcon(ic, 14, iconAnimOpts{Color: col, Disabled: true})
		}
		name := func(s step) string { return s.chapter().name }
		finished := func() {
			if e.ended {
				icon(iconCircleCheck, ink)
				text(m.ReaderCrossFinished(name(e.from)), ink, 600, false)
			} else {
				text(name(e.from), muted, 0, false)
			}
		}
		// 两条细线中间一颗小胶囊：分组本来只靠留白，这里两话首尾相接、留白分不出，细线是有意的例外
		line := func(pill func()) {
			ui.Row().Style(style.Height(edgeH), style.Align(style.Center), width).Children(func() {
				ui.Box().Style(style.Height(1), style.Grow(1), style.Background(hair))
				ui.Row().Style(
					style.Height(edgePillH), style.Radius(edgePillH/2), style.Padding(0, 12, 0, 8), style.Margin(0, 12),
					style.Gap(6), style.Align(style.Center), style.MinWidth(0), style.Shrink(1), style.Background(fill),
				).Children(pill)
				ui.Box().Style(style.Height(1), style.Grow(1), style.Background(hair))
			})
		}
		// 末尾块在列表最底下：底边留出唤起底栏的那一段，指针去点按钮时底栏不会冒出来盖住它
		block := func(pill func(), below func()) {
			col := ui.Column().Style(style.Align(style.Center), style.Gap(8), style.Padding(0, 0, barWake, 0), width)
			r.edgeControls(at, col)
			col.Children(func() {
				line(pill)
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Justify(style.Center), style.Margin(-8, 0, 0, 0)).Children(below)
			})
		}
		arrow := func() { icon(iconArrowRight, muted) }
		button := func(label string, v kitButtonVariant, trail *ui.SVG, do func()) {
			kitButton(label, kitButtonOpts{Variant: v, Size: sizeSM, TrailIcon: trail}).Style(style.NoShrink(true)).OnClick(act(do))
		}
		switch e.kind {
		case edgeNext:
			line(func() {
				finished()
				arrow()
				text(name(e.to), ink, 600, true)
				if e.source != 0 && r.home != nil {
					text(m.ReaderCrossFrom(r.home.sourceName(e.source)), muted, 0, false)
				}
			})
		case edgeLoading:
			line(func() {
				spinnerColored(muted)
				text(m.ReaderCrossLoading(), muted, 0, false)
				text(name(e.to), ink, 600, true)
			})
		case edgeWait:
			line(func() {
				spinnerColored(muted)
				text(m.ReaderRouteLoading(), muted, 0, true)
			})
		case edgeFailed:
			block(func() {
				icon(iconUpdates, errText(t))
				text(m.ReaderCrossFailed(name(e.to)), ink, 600, false)
				text(crossReason(m, r.miss.err), muted, 0, true)
			}, func() {
				button(m.CommonRetry(), btnPrimary, nil, func() { a.stripRetry(e) })
				button(m.ReaderCrossExit(), btnSecondary, nil, a.closeReader)
			})
		case edgeHeld:
			block(finished, func() {
				button(m.ReaderCrossContinue(name(e.to)), btnPrimary, iconArrowRight, func() { a.stripGo(e.to) })
				button(m.ReaderBackToDetail(), btnSecondary, nil, a.readerToDetail)
			})
		case edgeUnsure:
			block(finished, func() {
				say := m.ReaderRouteUnsure()
				if e.list {
					say = m.ReaderEndUnsure()
				}
				text(say, muted, 0, true)
				// 同分页的胶囊：服务端多出了新话时回作品详情，断网时不给重试
				ui.Show(live(func() bool { return e.list && a.listNewer(e.from) }), func() {
					button(m.ReaderBackToDetail(), btnSecondary, nil, a.readerToDetail)
				}, func() {
					if a.conn != nil {
						button(m.CommonRetry(), btnSecondary, nil, func() { a.stripRetry(e) })
					}
				})
			})
		case edgeChecking:
			line(func() {
				spinnerColored(muted)
				text(m.ReaderEndChecking(), muted, 0, true)
			})
		case edgeEnd:
			block(finished, func() {
				ui.Column().Style(style.Align(style.Center), style.Gap(8), style.Margin(8, 0, 0, 0)).Children(func() {
					a.pullRing(ink, hair)
					text(m.ReaderEndPull(), muted, 0, false)
				})
			})
		case edgeDone:
			line(finished)
		}
	})
}

// edgeControls 登记末尾块里带按钮的那一块：点在上面不算翻页的点击（stripTap）。
func (r *reader) edgeControls(at pageKey, el ui.Element) {
	if r.edgeEls == nil {
		r.edgeEls = map[pageKey]ui.Element{}
	}
	r.edgeEls[at] = el
	ui.OnCleanup(func() {
		if r.edgeEls[at] == el {
			delete(r.edgeEls, at)
		}
	})
}

// onEdgeControls 说窗口里的点 p 落在末尾块的按钮那一块上。
func (r *reader) onEdgeControls(p ui.Point) bool {
	for _, el := range r.edgeEls {
		if b := el.Bounds(); p.X >= b.X && p.X < b.X+b.W && p.Y >= b.Y && p.Y < b.Y+b.H {
			return true
		}
	}
	return false
}
