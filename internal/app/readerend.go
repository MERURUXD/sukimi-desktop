package app

import (
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The completion view appears after the last page only after confirming there is no next chapter.
// It is not a page: no page number, pairing, bookmark, progress, prefetch, or upscale. The page table stays intact, so turning back returns to the last page.
// Choose wording from the publication status; catching up is not necessarily finishing the series.

type endTitle uint8

const (
	endLast     endTitle = iota // Default for other publication statuses: reached the last chapter.
	endCaughtUp                 // Ongoing or on hiatus: caught up to the latest chapter.
	endSeries                   // Publication complete and no unread chapters remain.
	endFinal                    // Publication complete, but some earlier chapters are unread.
)

type readerEnd struct {
	last   step
	extras []workch.Step
	// spent is total reading time; hide the statistics row if it is unavailable (for example, with Suwayomi).
	spent time.Duration
	timed bool
}

// newEnd builds a completion state with extras populated strictly from trailing extras after last.
func (r *reader) newEnd(last step) *readerEnd {
	return &readerEnd{last: last, extras: r.onward(last).next.Extras}
}

// endSummary is computed from current read state. Earlier chapters count as read once their completion writes succeed;
// the view updates if those writes finish while it is open.
type endSummary struct {
	title  endTitle
	read   int  // Count the current finish while its write is pending. After a failed write, count only chapters with a version marked read.
	unread int  // Exclude unread chapters that are no longer available from any source.
	first  step // First unread chapter with an available version.
}

// endOf counts a unified chapter as read if any version is marked read, as in the detail view; it also counts the current finish provisionally.
func (r *reader) endOf(last step, unsaved bool) endSummary {
	var e endSummary
	for _, vs := range r.workChapters(last) {
		there := slices.IndexFunc(vs, func(s step) bool { return !s.chapter().missing })
		switch {
		case slices.ContainsFunc(vs, func(s step) bool { return s == last && !unsaved || s.chapter().read }):
			e.read++
		case there < 0:
			// Do not count unread chapters if all versions are missing.
		default:
			if e.unread == 0 {
				e.first = vs[there] // Use the first available version when the preferred version is missing.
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

// workChapters returns chapter entries in reading order, with loaded versions of each chapter and the preferred version first.
// For a multi-source work use the sequence containing last; otherwise use the source chapter list.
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

// endSure describes whether verification supports the reader's tentative end of the chapter lists.
type endSure uint8

const (
	endKnown   endSure = iota
	endPending         // A chapter list is being refreshed.
	endUnknown         // Verification did not succeed or the server is disconnected.
	// endNewer means the server found new chapters. Refreshing again does not replace the open reader's list; return to details.
	endNewer
)

// endLists returns the source of last and the other loaded member details to verify on a multi-source route.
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

// confirmEnd rechecks the chapter lists only when no next chapter is planned; readerShift starts the check near the last page.
// The reader can still be using lists from when details opened, and applyChanges defers server notifications while it is open.
// Check each list once per session; with again (a turn past the end or a retry), retry unsuccessful checks that are no longer pending.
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
			// A queued or active request already covers this check.
		case h != nil && d != h && h.member(d.m.id) == d:
			// Queue other members through the normal concurrency limit.
			h.work.pending = append(h.work.pending, d.m.id)
		default:
			a.refreshDetail(d)
		}
	}
	if h != nil {
		a.pumpMembers(h)
	}
}

// checking reports a refresh in progress or a member queued for pumpMembers.
func (r *reader) checking(d *detail) bool {
	if d.refreshing {
		return true
	}
	h := r.home
	return h != nil && d != h && h.work != nil && slices.Contains(h.work.pending, d.m.id)
}

// endState checks whether the relevant chapter lists were verified as the reader approached the end (confirmEnd).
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

// listNewer distinguishes a newly published chapter from a retryable check failure: offer Return to Details instead of Retry.
func (a *app) listNewer(from step) bool { return a.endState(from) == endNewer }

// reachEnd opens completion at a verified end, waits for an outstanding check, or reports uncertainty.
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

// finish opens the completion view and requests a reading-time total for the work or its single source.
func (a *app) finish(last step) {
	r := a.reader
	// Strip mode tracks the topmost visible page, which can still be in the preceding chapter when the entire short final chapter is in view.
	// Move to the last page and settle its progress so the detail view and completion count agree.
	if r.mode == "strip" && r.here() != last {
		r.index = len(r.pages) - 1
		a.readerSettled()
	}
	a.finishRewind(last)
	e := r.swipe.preview
	if e == nil || e.last != last {
		e = r.newEnd(last)
	}
	// readerSettled calls followRoute, which may replace r.hint with the transition into last; preserve trailing extras on r.hint too.
	a.noteExtras(last, e.extras)
	r.stopSlide()
	r.end, r.cross, r.pushed, r.pulled = e, crossing{}, false, false
	r.pull.Set(0)
	// The completion view is not a page. Pause and report the active reading interval now,
	// rather than waiting for the periodic report, a chapter change, or reader close. Resume on return to the page.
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
	// Wait for the report before querying stats so the total includes this interval. Hide stats if the report was not sent.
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

func (a *app) unfinish() {
	r := a.reader
	r.barSince = a.now
	a.resumeLastSpread()
}

func (a *app) resumeLastSpread() {
	r := a.reader
	r.stopSlide()
	r.end = nil
	a.readingResume()
}

// endPrimary is the completion view's Enter action: return to work details.
func (a *app) endPrimary() { a.readerToDetail() }

// readEnd opens the first unread chapter from the completion view.
func (a *app) readEnd(to step) {
	a.reader.end = nil
	a.readingResume() // If navigation fails, the reader is still on the last page.
	a.pickChapter(to)
}

// originLabel names the section that opened the reader, with a generic Back fallback.
func (a *app) originLabel(m locales.Messages) string {
	for _, n := range navItems {
		if n.section == a.section {
			return m.DetailBackTo(n.label(m))
		}
	}
	return m.ReaderBack()
}

// pullable requires strip mode at the settled end and confirmation that there is no next chapter.
func (a *app) pullable() bool {
	r := a.reader
	if r.mode != "strip" || r.end != nil || !r.seesEnd() {
		return false
	}
	last := r.path[len(r.path)-1]
	return r.onward(last).kind == onEnd && a.endState(last) == endKnown
}

// seesEnd reports that the reader has reached the last page in its settled layout.
// In paged mode the spread must include it and progress must count it (including the final half of a split page).
// In strip mode the last page aspect ratio must be known; a placeholder can put the bottom at the wrong position.
func (r *reader) seesEnd() bool {
	last := len(r.pages) - 1
	if r.mode == "strip" {
		return r.atBottom() && r.pages[last].aspect > 0
	}
	return slices.Contains(r.spread(), last) && r.atEnd()
}

// stillPushed invalidates the past-end request when the reader leaves seesEnd. Returning does not restore it.
func (r *reader) stillPushed() bool {
	if r.pushed && !r.seesEnd() {
		r.pushed = false
	}
	return r.pushed
}

// stillPulled invalidates the past-start request once the reader leaves the first page (or first half of a split page), or scrolls away from the top in strip mode. Returning does not restore it.
func (r *reader) stillPulled() bool {
	if r.pulled && (r.index != 0 || r.halved() && r.half != 0 || r.mode == "strip" && !r.atTop()) {
		r.pulled = false
	}
	return r.pulled
}

// dropWait clears pending boundary requests and any persistent capsule after leaving that position.
func (r *reader) dropWait() {
	r.pushed = false
	r.pulled = false
	if r.cross.kind.lasting() {
		r.cross = crossing{}
	}
}

// atTop uses a small tolerance for fractional scroll positions.
func (r *reader) atTop() bool {
	return r.list.state().Y() <= 0.5
}

// atBottom uses a small tolerance for fractional scroll positions.
func (r *reader) atBottom() bool {
	s := r.list.state()
	return s.Y() >= s.MaxY()-0.5
}

// pullFull sets the pull threshold to one third of the viewport height, with a minimum of one.
func (r *reader) pullFull() float32 { return max(r.viewH/3, 1) }

// stripPull opens completion as soon as the pull reaches pullFull. Below it, release, cancellation, or swipeQuiet clears the pull.
// Momentum neither contributes nor preserves an existing pull.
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
	case pull == 0 && ev.DY <= max(ev.DX, -ev.DX):
		return false // Not pulling down: scrolling back, or a sideways swipe that leaves the reader.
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

func (a *app) pullRing(col, track style.Color) {
	r := a.reader
	ring := ui.Box().Style(style.Width(pullRingD), style.Height(pullRingD), style.NoShrink(true))
	// Repaint while the pull is active, and clear its progress after the quiet interval.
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

// topCircle starts at the top and runs clockwise so Trim fills in the expected order.
func topCircle(cx, cy, r float32) *ui.Path {
	const k = 0.5522847498
	p := new(ui.Path).MoveTo(cx, cy-r)
	p.CubeTo(cx+r*k, cy-r, cx+r, cy-r*k, cx+r, cy)
	p.CubeTo(cx+r, cy+r*k, cx+r*k, cy+r, cx, cy+r)
	p.CubeTo(cx-r*k, cy+r, cx-r, cy+r*k, cx-r, cy)
	p.CubeTo(cx-r, cy-r*k, cx-r*k, cy-r, cx, cy-r)
	return p
}

func (a *app) endKeys() {
	r := a.reader
	// The underlying pages do not take keys here (readerTakesKeys). Handle exit, details, and backward navigation; there is no next page.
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
}

func (a *app) endView(e *readerEnd) {
	c := ui.Current()
	r := a.reader
	m := locales.In(c.Locale())

	stage := ui.Column().Style(
		style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
		style.Align(style.Center), style.Justify(style.Center), style.Padding(barH, 24),
		style.Background(func() style.Color {
			epoch.Get()
			return readerBackground(c.Theme(), a.rc().readerBg())
		}),
	)
	stage.IgnoreInput(live(func() bool { return r.end != e }))
	if r.mode == "strip" {
		var back float32
		stage.OnScroll(func(ev ui.ScrollEvent) bool {
			if ev.Momentum {
				return true
			}
			if max(ev.DX, -ev.DX) >= max(ev.DY, -ev.DY) {
				return false // A sideways swipe leaves the reader.
			}
			if back = min(back+ev.DY, 0); back <= -swipeLock {
				act(a.unfinish)()
			}
			return true
		})
	}

	sum := ui.NewMemo(live(func() endSummary { return r.endOf(e.last, a.unsaved.has(e.last.id)) }))
	stage.Children(func() {
		a.readerThemed([]style.Attr{style.Align(style.Center)}, func() {
			ink, muted, fill, _ := a.stripTone(ui.Untrack(c.Theme))
			ui.Box().Style(style.Width(endIconD), style.Height(endIconD), style.Radius(endIconD/2), style.Background(fill),
				style.Align(style.Center), style.Justify(style.Center), style.Margin(0, 0, 20, 0)).
				Children(func() { animIcon(iconBookCheck, 44, iconAnimOpts{Color: ink, Disabled: true}) })
			ui.Text(func() string { return sum.Get().title.text(m) }).
				Style(style.FontSize(fontPage), style.FontWeight(700), style.TextColor(ink), style.TextAlign(style.Center))
			ui.Column().Style(style.Align(style.Center), style.Gap(8), style.Margin(8, 0, 0, 0)).Children(func() {
				ui.Text(r.d.name()+" · "+e.last.chapter().name).Style(style.FontSize(fontBody), style.TextColor(muted), style.TextAlign(style.Center), style.MaxWidth(560))
				ui.Show(live(func() bool { return e.timed }), func() {
					ui.Text(live(func() string { return m.ReaderEndStats(sum.Get().read, rsDuration(m, e.spent)) })).
						Style(style.FontSize(fontSmall), style.TextColor(muted), style.FontFeatures("tnum"))
				})
				ui.DynamicOn(sum.Get, func(s endSummary) {
					if s.title != endFinal {
						return
					}
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.MaxWidth(560), style.MinWidth(0)).Children(func() {
						ui.Text(m.ReaderEndUnread(s.unread)).Style(style.FontSize(fontSmall), style.TextColor(muted), style.SingleLine(true), style.NoShrink(true))
						readLabel := m.ReaderEndRead(s.first.chapter().name)
						kitButton(readLabel, kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Shrink: true, Tooltip: readLabel}).
							Style(style.MinWidth(0)).
							OnClick(act(func() { a.readEnd(s.first) }))
					})
				})
				if len(e.extras) > 0 {
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.MaxWidth(560), style.MinWidth(0)).Children(func() {
						ui.Text(m.ReaderRouteExtras()).Style(style.FontSize(fontSmall), style.TextColor(muted), style.SingleLine(true), style.MinWidth(0), style.Shrink(1)).TooltipTruncated()
						kitButton(m.ReaderRouteExtrasShow(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Label: m.ReaderRouteExtrasOpen()}).
							OnClick(act(func() { a.askRoute(e.last, askExtras, e.extras) }))
					})
				}
				// The hidden top edge cannot show a progress write failure, so report it here.
				ui.DynamicOn(live(func() string {
					if len(a.unsaved.writes) == 0 {
						return ""
					}
					return m.ReaderProgressSaveFailed(errorDetail(m, a.unsaved.err))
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

const endIconD = 88
