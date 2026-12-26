package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Strip separators describe the same chapter boundaries as paged notices (readercross.go). Each sits below the final page inside that page's row.
// Row indices still match page indices for progress, bookmarks, jumps, and preload. Jumping to another chapter starts a new list without a separator above it.
// The last page of the page table carries an end block for loading, a failed fetch, paused auto-advance, uncertainty, or a confirmed end.

type edgeKind uint8

const (
	edgeNone     edgeKind = iota
	edgeNext              // The next chapter is already appended below.
	edgeLoading           // The next chapter is loading or about to load.
	edgeWait              // Waiting for work membership or another source's chapter list before planning the next step.
	edgeFailed            // The next chapter failed to load.
	edgeHeld              // Auto-advance is off or the next chapter is unavailable offline; offer Continue reading.
	edgeUnsure            // It is not yet known whether another chapter exists.
	edgeChecking          // Refreshing the chapter list to check whether there is a next chapter.
	edgeEnd               // Confirmed end: pull beyond it to open the completion view.
	edgeDone              // A next chapter must be chosen from candidates; offer Continue reading to open candidates.
)

// stripEdge is the render state below a chapter's last page. Rebuild that part of the row only when this value changes.
type stripEdge struct {
	kind     edgeKind
	from, to step
	ended    bool
	source   int
	list     bool // edgeUnsure is about the current manga's list, rather than missing lists from other sources.
	dark     bool // Rebuild when the effective reading background changes between light and dark.
}

// stripHeld reports whether strip mode holds before loading to until the reader explicitly continues.
func (a *app) stripHeld(to step) bool {
	return !a.cfg.autoNext() || a.conn == nil && !a.offlineHas(to.id)
}

// edgeAfter returns the UI below page i, or none if i is not the last page of a chapter.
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
		case a.stripHeld(o.to):
			// Offline prefetch skips uncached chapters (readerShift). An explicit Continue reading attempt can report the failure.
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
	case onAsk:
		e.kind = edgeDone
	default:
		e.kind = edgeDone
	}
	return e
}

// stripGo treats Continue reading like advancing past the final page: scroll to the bottom, set pushed, and enter the appended chapter only if the request still stands.
func (a *app) stripGo(to step) {
	r := a.reader
	r.list.ScrollToEnd()
	r.pushed = true
	a.fetchChapter(r, to, joinAppendGo)
}

// stripAsk re-evaluates onward from from and opens the candidate sheet only if a choice is still required.
func (a *app) stripAsk(from step) {
	if o := a.reader.onward(from); o.kind == onAsk {
		a.stopAt(from, o, true)
	}
}

// stripRetry retries a failed fetch with its original join mode, or rechecks missing or stale chapter lists when the outcome is uncertain.
func (a *app) stripRetry(e stripEdge) {
	r := a.reader
	switch e.kind {
	case edgeFailed:
		how := r.miss.how
		r.miss = missed{}
		if how == joinAppendGo {
			a.stripGo(e.to) // Retry the explicit Continue reading request.
			return
		}
		a.fetchChapter(r, e.to, how)
	case edgeUnsure:
		a.reloadEnd()
	}
}

// The open work detail must contain the reader's entry detail instance as a member.
func (a *app) readerFromDetail() bool {
	r, d := a.reader, a.shownDetail()
	return d != nil && (d == r.d || d.member(r.d.m.id) == r.d)
}

// readerToDetail closes the reader when the entry work's detail is already open. Otherwise open the entry work's detail after closing the reader;
// Back from that detail returns to the previous section. With no connection, just close the reader.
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

// stripTone follows the effective reading background, using dark text on light pages and light text on dark pages.
func (a *app) stripTone(t *ui.Theme) (ink, muted, fill, hair style.Color) {
	ink, muted = readerInk(t, a.rc().readerBg())
	if readerDark(t, a.rc().readerBg()) {
		return ink, muted, style.RGBA(255, 255, 255, 0.08), style.RGBA(255, 255, 255, 0.14)
	}
	return ink, muted, style.RGBA(0, 0, 0, 0.06), style.RGBA(0, 0, 0, 0.12)
}

const (
	edgeH     = 56 // Height of a separator that only has a small pill.
	edgePillH = 32
)

// stripEdgeView renders a separator or end block beneath the page identified by at.
func (a *app) stripEdgeView(at pageKey, width style.Attr) {
	c := ui.Current()
	r := a.reader
	ui.DynamicOn(live(func() stripEdge {
		e := a.edgeAfter(r.find(at))
		e.dark = e.kind != edgeNone && readerDark(c.Theme(), a.rc().readerBg())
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
		// The pill's thin rules are intentional: these chapters meet end to end, so spacing alone would not make the boundary clear.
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
		// Reserve the bottom bar's wake area below the end block so reaching for its buttons does not bring the bar up over them.
		block := func(pill func(), below func()) {
			col := ui.Column().Style(style.Align(style.Center), style.Gap(8), style.Padding(0, 0, barWake, 0), width)
			r.edgeControls(at, col)
			col.Children(func() {
				line(pill)
				a.readerThemed([]style.Attr{style.Width(style.Fill), style.Align(style.Center)}, func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Justify(style.Center), style.Margin(-8, 0, 0, 0)).Children(below)
				})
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
				icon(iconUpdates, errText(readerTheme(t, a.rc().readerBg(), false)))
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
				// As in the paged notice, return to details if the server has new chapters; omit Retry when offline.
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
			block(finished, func() {
				button(m.ReaderCrossContinueAny(), btnPrimary, iconArrowRight, func() { a.stripAsk(e.from) })
				button(m.ReaderBackToDetail(), btnSecondary, nil, a.readerToDetail)
			})
		}
	})
}

// edgeControls registers the controls block so taps in it are not treated as page turns by stripTap.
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

// onEdgeControls tests a window-space point against the registered end-block button areas.
func (r *reader) onEdgeControls(p ui.Point) bool {
	for _, el := range r.edgeEls {
		if b := el.Bounds(); p.X >= b.X && p.X < b.X+b.W && p.Y >= b.Y && p.Y < b.Y+b.H {
			return true
		}
	}
	return false
}
