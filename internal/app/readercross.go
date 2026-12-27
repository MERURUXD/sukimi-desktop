package app

import (
	"errors"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Chapter transitions share one state model: paged mode uses a centered glass capsule,
// and strip mode uses chapter separators (readerstrip.go). A new transition replaces and retimes the capsule instead of stacking it.
// Held, loading, failed, and uncertain states do not time out; they clear when resolved or the reader leaves that position.
// The request to advance past the last page belongs to the reader (pushed), not the capsule.
// Leaving the end (seesEnd) invalidates it even if the reader returns. A pending result can replay the turn (settleCross)
// or enter the loaded chapter (joinAppendGo) only if the request still stands.

type crossKind uint8

const (
	crossNone crossKind = iota
	// crossFinished announces a forward transition when the previous chapter is already marked complete.
	crossFinished
	// crossJump enters another chapter without announcing completion of the previous one.
	crossJump
	// crossBack turns backward into the previous chapter.
	crossBack
	// crossHeld stops at the last page with auto-advance disabled; an empty to means the reader must choose a candidate.
	crossHeld
	// crossLoading waits for the target's pages; an empty target means chapter lists are still settling.
	crossLoading
	// crossFailed means the destination chapter could not be loaded.
	crossFailed
	// crossUnsure means the app could not confirm whether there is a next chapter: a member list is missing or the current list could not be verified.
	crossUnsure
)

// lasting reports whether the state must stay until resolved or the reader leaves that position.
func (k crossKind) lasting() bool { return k >= crossHeld }

// crossStay is how long the completion, jump, and back messages stay expanded.
const crossStay = 2300 * time.Millisecond

type crossing struct {
	kind     crossKind
	from, to step
	// Destination member for a cross-source transition on a multi-source route; otherwise zero.
	source int
	err    error
	retry  func() // For crossFailed, retry the same load or route change.
	// list distinguishes checking the current chapter list from loading other source lists.
	list bool
	seq  uint64 // Increments on each replacement so the capsule restarts its timer.
}

// missed records a failed next-chapter load for the strip's retry action.
// Do not prefetch it again until the server reconnects (retryFailedLoads); retry uses how, and a paged turn past the end can fetch it again.
type missed struct {
	to  step
	err error
	how int
}

// cross replaces the transition, increments its sequence, and records the destination member when a multi-source route crosses sources.
func (a *app) cross(c crossing) {
	r := a.reader
	if r.rt != nil && c.from.d != nil && c.to.d != nil && c.from.d != c.to.d {
		c.source = c.to.d.m.id
	}
	r.crossSeq++
	c.seq = r.crossSeq
	r.cross = c
}

// crossed reports a forward page turn as completion only if from already has a recorded end.
// Turning back to a previous chapter's last page and forward again does not itself complete that chapter.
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

// pastEnd handles a turn beyond the final page after pushed has been set: fetch, wait, ask, or report the end.
// If continuation is available but autoNext is false, stay on the final page and offer Continue Reading.
func (a *app) pastEnd(autoNext bool) {
	r := a.reader
	last := r.path[len(r.path)-1]
	switch o := r.onward(last); {
	case o.kind == onEnd:
		a.noteExtras(last, o.next.Extras)
		a.reachEnd(last)
	case o.kind != onGo && o.kind != onAsk:
		a.stopAt(last, o, true)
	case o.kind == onAsk && r.mode == "strip":
		a.stopAt(last, o, true)
	case !autoNext:
		a.cross(crossing{kind: crossHeld, from: last, to: o.to})
	case o.kind == onAsk:
		a.stopAt(last, o, true)
	case r.mode != "strip":
		a.cross(crossing{kind: crossLoading, from: last, to: o.to})
		a.fetchChapter(r, o.to, joinAppendGo)
	case a.stripHeld(o.to):
		r.cross = crossing{}
		if r.miss.to == o.to {
			r.miss = missed{}
		}
		a.stripGo(o.to)
	}
}

// retryCross retries the original chapter request, or reloads the missing source and chapter-list information needed to confirm the end.
func (a *app) retryCross() {
	r := a.reader
	switch c := r.cross; c.kind {
	case crossFailed:
		a.cross(crossing{kind: crossLoading, from: c.from, to: c.to})
		c.retry()
	case crossUnsure:
		a.reloadEnd()
		a.cross(crossing{kind: crossLoading, from: c.from, list: c.list})
		a.settleCross() // Reevaluate immediately when there is nothing to reload.
	}
}

// reloadEnd retries unknown work membership, missing member lists,
// and confirmation that the current chapter list is up to date.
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

// settleCross clears loading once chapter lists settle, not while pages for a known target are loading.
// It replays the turn only if stillPushed remains valid, including across a reading-mode change that leaves the reader at the end.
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

// crossFail saves background or strip next-chapter failures for the end block and a later turn past the end.
// A paged request abandoned by leaving the end is already downgraded to background prefetch by fetchChapter.
// Other paged failures get a retry capsule; backward or jump failures in strip mode use the notice beside the back button.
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

// crossReason omits the generic page-load prefix because the capsule already identifies the failed load.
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

// crossView describes the capsule contents. A sequence change rebuilds the contents, not the capsule itself.
// ended records whether from was marked complete, for the text shown alongside Continue Reading.
type crossView struct {
	kind     crossKind
	from, to step
	source   int
	list     bool
	ended    bool
	seq      uint64
}

// crossCapsule centers the paged-mode capsule and moves it below the back button when the top edge is visible.
func (a *app) crossCapsule(showBar func() bool) {
	c := ui.Current()
	r := a.reader
	m := locales.In(c.Locale())

	// Replacing a transient message restarts crossStay. Clear expired messages in reader state
	// so a theme or reduced-motion rebuild cannot show them again.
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
		// A look-back note outranks transition notices that only report; hold O hides the top capsule.
		return r.mode != "strip" && r.end == nil && r.cross.kind != crossNone && !a.motion.entering() && !r.compareOrig &&
			(r.cross.kind.lasting() || r.resume.kind == resumeNone)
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
				style.Padding(crossPad), style.Gap(8), style.Radius(crossH/2), style.Align(style.Center),
			)
			navGlass(box).PassThrough(true)
			animateCapsule(box, crossH/2, false)
			iconStyle, contentStyle := capsuleReveal(box, crossH, crossPad+crossIconMargin)
			box.Children(func() {
				ui.DynamicOn(live(func() crossView {
					x := r.cross
					return crossView{x.kind, x.from, x.to, x.source, x.list, r.ended[x.from], x.seq}
				}), func(v crossView) { a.crossBody(m, v, iconStyle, contentStyle) })
			})
		})
	})
}

const (
	crossPad        = 4
	crossIconMargin = 8
	crossH          = 40
	crossW          = 560
)

// Only the capsule buttons take input. Icons and text let clicks and trackpad gestures pass through,
// so truncated text cannot show a hover tooltip.
func (a *app) crossBody(m locales.Messages, v crossView, iconStyle, contentStyle style.Attr) {
	r := a.reader
	t := ui.Untrack(ui.Current().Theme)
	muted := func(text string) ui.Element {
		return ui.Text(text).Style(style.FontSize(fontBody), style.TextColor(glassMuted()), style.SingleLine(true), style.NoShrink(true))
	}
	bold := func(text string) ui.Element {
		return ui.Text(text).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
	}
	leading := func(draw func()) {
		ui.Box().Style(iconStyle, style.Margin(0, 0, 0, crossIconMargin), style.NoShrink(true)).IgnoreInput(true).Children(draw)
	}
	glyph := func(icon *ui.SVG, col style.Color) {
		leading(func() { animIcon(icon, toastIconSize, iconAnimOpts{Active: playOnce(), Color: col}) })
	}
	button := func(text string, variant kitButtonVariant, trail *ui.SVG, do func()) {
		kitButton(text, kitButtonOpts{Variant: variant, Size: sizeSM, TrailIcon: trail}).
			Style(contentStyle, style.NoShrink(true)).OnClick(act(do))
	}
	name := func(s step) string { return s.chapter().name }
	text := func(build func()) {
		// Without a button, match the trailing margin to the icon's leading margin.
		ui.Row().Style(contentStyle, style.Gap(6), style.MinWidth(0), style.Shrink(1), style.Align(style.Center),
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
			animIcon(iconArrowRight, 14, iconAnimOpts{Color: glassMuted(), Opacity: 0.55, Disabled: true})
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
		// Like the strip separator, show just the title of from if that chapter is not marked complete.
		// Let this label grow into spare space so it truncates before the Continue Reading button's chapter name.
		icon, said := iconBookOpen, name(v.from)
		if v.ended {
			icon, said = iconCircleCheck, m.ReaderCrossFinished(name(v.from))
		}
		glyph(icon, style.Color{})
		muted(said).Style(contentStyle, style.MinWidth(0), style.Grow(1)).IgnoreInput(true)
		label := m.ReaderCrossContinueAny()
		if v.to.d != nil {
			label = m.ReaderCrossContinue(name(v.to))
		}
		kitButton(label, kitButtonOpts{Variant: btnPrimary, Size: sizeSM, TrailIcon: iconArrowRight, Shrink: true}).Style(contentStyle).
			OnClick(act(func() { a.turn(1) }))
	case crossLoading:
		leading(func() { spinner().Style(style.Width(toastIconSize), style.Height(toastIconSize)) })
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
		ui.Row().Style(contentStyle, style.Gap(6), style.MinWidth(0), style.Shrink(1), style.Align(style.Center)).IgnoreInput(true).Children(func() {
			ui.Text(m.ReaderCrossFailed(name(v.to))).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
			reason := crossReason(m, r.cross.err)
			ui.Text(reason).Style(style.FontSize(fontBody), style.TextColor(glassMuted()), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
		})
		button(m.CommonRetry(), btnSecondary, nil, a.retryCross)
		button(m.ReaderCrossExit(), btnGhost, nil, a.closeReader)
	case crossUnsure:
		glyph(iconRefresh, style.Color{})
		say := m.ReaderRouteUnsure()
		if v.list {
			say = m.ReaderEndUnsure()
		}
		ui.Box().Style(contentStyle, style.MinWidth(0), style.Shrink(1), style.Margin(0, 8, 0, 0)).IgnoreInput(true).Children(func() {
			ui.Text(say).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
		})
		// A newer server list requires returning to details; retry cannot swap out the list in this reader. Hide retry while disconnected.
		ui.Show(live(func() bool { return v.list && a.listNewer(v.from) }), func() {
			button(m.ReaderBackToDetail(), btnSecondary, nil, a.readerToDetail)
		}, func() {
			if a.conn != nil {
				button(m.CommonRetry(), btnSecondary, nil, a.retryCross)
			}
		})
	}
}
