package app

import (
	"log"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/rewind"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Coming back to a work after a long break, the reader offers once to look
// back at earlier chapters. A look-back keeps the original place apart: it
// is saved (see package rewind) and progress is not written while it lasts,
// so the look-back never moves where the work was being followed. Reading
// back to the original page, or choosing to return, ends it.
//
// The note shares the top-centre spot with the chapter-transition capsule:
// transition states that need action win, then this note, then the
// transition notices that only report.

const (
	// rewindAway is how long without reading makes an open count as coming back.
	rewindAway = 30 * 24 * time.Hour
	// rewindIdle and rewindTurns dismiss the offer when it is not taken.
	rewindIdle  = 12 * time.Second
	rewindTurns = 3
)

type resumeKind uint8

const (
	resumeNone     resumeKind = iota
	resumeAsk                 // offer to look back after a long break
	resumeBack                // reopened during a look-back: continue it or return
	resumeStarted             // a look-back began; the original place is saved
	resumeReturned            // back at the original place
)

type resumeNote struct {
	kind resumeKind
	away time.Duration // for resumeAsk
	seq  uint64
	// turns and last count forward page turns while the offer is shown.
	turns, last int
	touch       uint64
}

func (a *app) rewindStore() *rewind.Store {
	if a.rewinds == nil {
		dir := ""
		if a.cfg.path != "" {
			dir = filepath.Dir(a.cfg.path)
		}
		a.rewinds = rewind.Open(dir)
	}
	return a.rewinds
}

// rewindKey names the account look-backs are kept under; offline, the shelf's owner.
func (a *app) rewindKey() string { return a.offlineOwner().Key() }

func (a *app) note(kind resumeKind) {
	r := a.reader
	r.resumeSeq++
	p := r.pages[r.index]
	r.resume = resumeNote{kind: kind, seq: r.resumeSeq, last: p.num}
}

// offerResume runs when a chapter opens in a new reader.
func (a *app) offerResume() {
	r := a.reader
	if r == nil || len(r.pages) == 0 {
		return
	}
	if e, ok := a.rewindStore().Get(a.rewindKey(), r.d.m.id); ok {
		r.rewind = &e
		a.note(resumeBack)
		return
	}
	if _, ok := r.before(r.here()); !ok {
		return // Nothing earlier to look back at.
	}
	var last int64
	for _, c := range r.d.chapters {
		last = max(last, c.lastReadAt)
	}
	tick()
	if last <= 0 || a.now.Sub(time.Unix(last, 0)) < rewindAway {
		return
	}
	a.note(resumeAsk)
	r.resume.away = a.now.Sub(time.Unix(last, 0))
}

// rewindSpot names where the reader is now.
func (r *reader) rewindSpot() rewind.Spot {
	s, p := r.here(), r.pages[r.index]
	return rewind.Spot{Manga: s.d.m.id, Chapter: s.id, Page: p.num, Name: s.chapter().name}
}

// spotOf names the start of chapter s.
func spotOf(s step) rewind.Spot {
	return rewind.Spot{Manga: s.d.m.id, Chapter: s.id, Name: s.chapter().name}
}

// rewindStep finds a saved chapter in the reader: in its own source, or in
// another member of the work it reads through.
func (r *reader) rewindStep(sp rewind.Spot) (step, bool) {
	if sp.Manga == 0 || sp.Manga == r.d.m.id {
		if r.d.indexOf(sp.Chapter) >= 0 {
			return step{r.d, sp.Chapter}, true
		}
		return step{}, false
	}
	if r.rt == nil {
		return step{}, false
	}
	return r.rt.at(workch.Ref{Manga: sp.Manga, Chapter: sp.Chapter})
}

// goSpot opens a saved place: within the current chapter it turns to the
// page at once; otherwise it opens the chapter and land names the page to
// start at once it loads. It reports whether the place could be found.
func (a *app) goSpot(sp rewind.Spot, land **rewind.Spot) bool {
	r := a.reader
	if r.here().id == sp.Chapter {
		for i, p := range r.pages {
			if r.stepOf(p).id == sp.Chapter && p.num == sp.Page {
				a.show(i)
				break
			}
		}
		return true
	}
	s, ok := r.rewindStep(sp)
	if !ok {
		return false
	}
	*land = &sp
	a.pickChapter(s)
	return true
}

func (a *app) saveRewind() {
	r := a.reader
	if r.rewind == nil {
		return
	}
	if err := a.rewindStore().Put(a.rewindKey(), r.d.m.id, *r.rewind); err != nil {
		log.Printf("could not save the look-back place: %v", err)
	}
}

func (a *app) endRewind() {
	r := a.reader
	r.rewind, r.rewindPick, r.returning = nil, nil, nil
	r.returnLanded = false
	if err := a.rewindStore().Drop(a.rewindKey(), r.d.m.id); err != nil {
		log.Printf("could not clear the look-back place: %v", err)
	}
}

// startRewind holds the current place apart and opens an earlier chapter.
func (a *app) startRewind(to step) {
	r := a.reader
	if to == r.here() {
		return
	}
	origin := r.rewindSpot()
	r.rewindPending = &rewind.Entry{Origin: origin, At: spotOf(to)}
	a.pickChapter(to)
}

// pickRewind opens the chapter list; a chapter chosen before this one starts a look-back.
func (a *app) pickRewind() {
	r := a.reader
	r.resume = resumeNote{}
	if r.pop != popChapters {
		r.openChapterMenu()
	}
	r.rewindPick = &rewind.Entry{Origin: r.rewindSpot()}
}

// pickListed opens a chapter chosen in the chapter list. After 「选择章节…」,
// an earlier chapter starts a look-back from the place saved then.
func (a *app) pickListed(s step) {
	r := a.reader
	pick := r.rewindPick
	r.rewindPick = nil
	if pick == nil {
		a.pickChapter(s)
		return
	}
	origin, ok := r.rewindStep(pick.Origin)
	if !ok || !r.ahead(s, origin) || s == r.here() {
		a.pickChapter(s)
		return
	}
	r.rewindPending = &rewind.Entry{Origin: pick.Origin, At: spotOf(s)}
	a.pickChapter(s)
}

// returnFromRewind goes back to the original place. The look-back lasts
// until that chapter has loaded, so leaving the earlier chapter writes
// nothing and a failed load keeps the way back.
func (a *app) returnFromRewind() {
	r := a.reader
	e := r.rewind
	if e == nil {
		return
	}
	origin := e.Origin
	if r.here().id == origin.Chapter {
		r.cancelReplace()
		a.landRewind(origin)
		var none *rewind.Spot
		a.goSpot(origin, &none)
		return
	}
	r.returnLanded = false
	a.goSpot(origin, &r.returning)
}

// returnPage is the page a chapter opened by replacement starts at while
// returning from a look-back, or -1.
func (r *reader) returnPage(s step) int {
	page := -1
	for _, land := range []**rewind.Spot{&r.returning, &r.continuing} {
		switch sp := *land; {
		case sp == nil:
		case s.id != sp.Chapter:
			*land = nil // Gone elsewhere instead.
			if land == &r.returning {
				r.returnLanded = false
			}
		default:
			page = sp.Page
			if land == &r.returning {
				r.returnLanded = true
			} else {
				*land = nil
			}
		}
	}
	return page
}

// landRewind ends a look-back at its original place.
func (a *app) landRewind(origin rewind.Spot) {
	r := a.reader
	a.endRewind()
	r.returned = origin
	a.note(resumeReturned)
	// Entering the original chapter was suppressed while the look-back was on.
	a.scheduleReadAhead()
}

// continueRewind resumes a saved look-back after reopening, at the page it reached.
func (a *app) continueRewind() {
	r := a.reader
	r.resume = resumeNote{}
	if e := r.rewind; e != nil {
		a.goSpot(e.At, &r.continuing)
	}
}

// earlier lists the chapters before the current one, nearest first. Across
// the sources of a work it plans on a copy of the reading route, entering
// each step found, since the route can only plan back from chapters it
// holds; the live route is left as it is.
func (r *reader) earlier() []step {
	var out []step
	s := r.here()
	if rt := r.rt; rt != nil {
		u, path := rt.unified(), rt.path
		for {
			st, ok := workch.PlanPrev(u, path, ref(s))
			if !ok {
				return out
			}
			to, ok := rt.at(st.Ref)
			if !ok || slices.Contains(out, to) {
				return out
			}
			out = append(out, to)
			path, s = path.Enter(u, st), to
		}
	}
	if i := s.d.indexOf(s.id); i > 0 {
		for j := i - 1; j >= 0; j-- {
			out = append(out, step{s.d, s.d.chapters[j].id})
		}
	}
	return out
}

// rewindTargets lists the look-back choices from the current chapter.
func (a *app) rewindTargets(m locales.Messages) []menuItem {
	r := a.reader
	earlier := r.earlier()
	var out []menuItem
	if len(earlier) >= 1 {
		s := earlier[0]
		out = append(out, menuItem{label: m.ReaderResumePrev(), hint: s.chapter().name, do: func() { a.startRewind(s) }})
	}
	for _, n := range []int{3, 5} {
		if len(earlier) >= n {
			s := earlier[n-1]
			label := m.ReaderResumePrev3()
			if n == 5 {
				label = m.ReaderResumePrev5()
			}
			out = append(out, menuItem{label: label, hint: m.ReaderResumeFrom(s.chapter().name), do: func() { a.startRewind(s) }})
		}
	}
	if len(earlier) >= 1 {
		s := earlier[len(earlier)-1]
		out = append(out, menuItem{label: m.ReaderResumeStart(), hint: s.chapter().name, do: func() { a.startRewind(s) }})
	}
	out = append(out, menuItem{separator: true}, menuItem{label: m.ReaderResumePick(), icon: iconChapters, do: a.pickRewind})
	return out
}

// maxVisiblePage returns the highest page number currently visible in the
// active chapter, across the current two-up spread or continuous strip viewport.
func (r *reader) maxVisiblePage() int {
	p := r.pages[r.index]
	maxNum := p.num
	if r.mode == "strip" {
		for i := r.index; i <= r.lastVisible && i < len(r.pages); i++ {
			if q := r.pages[i]; q.step == p.step {
				maxNum = max(maxNum, q.num)
			}
		}
		return maxNum
	}
	for _, i := range r.spread() {
		if q := r.pages[i]; q.step == p.step {
			maxNum = max(maxNum, q.num)
		}
	}
	return maxNum
}

// rewindMoved follows the reader's position; changed reports entering another chapter.
func (a *app) rewindMoved(input, changed bool) {
	r := a.reader
	p := r.pages[r.index]
	cur := r.cur
	// Runs after the earlier chapter's departure was handled with the look-back still on.
	// Only complete the return once joinReplace has landed on the target chapter; manual
	// turns into a preloaded copy must not consume r.returning early.
	if ret := r.returning; ret != nil && r.returnLanded && cur.id == ret.Chapter {
		a.landRewind(*ret)
		return
	}
	switch n := &r.resume; n.kind {
	case resumeAsk, resumeBack:
		switch {
		case changed:
			// Moving on to another chapter is not looking back.
			r.resume = resumeNote{}
		case input:
			n.touch++
			if p.num > n.last {
				n.turns++
			}
			n.last = p.num
			if n.turns >= rewindTurns {
				r.resume = resumeNote{}
			}
		}
	}
	e := r.rewind
	if e == nil {
		return
	}
	// Strip scrolling reaches here passively once the rows settle; the input
	// that moved them was recorded by readingSeen.
	user := input || r.scrolled
	r.scrolled = false
	origin, hasOrigin := r.rewindStep(e.Origin)
	aheadOrigin := hasOrigin && r.ahead(origin, cur)
	sameChapter := cur.id == e.Origin.Chapter
	crossSameRow := !sameChapter && hasOrigin && r.sameRow(origin, cur)
	shortEnd := r.atEnd() && p.total > 0 && p.total <= e.Origin.Page
	if r.resume.kind == resumeBack {
		if user && r.returning == nil && (aheadOrigin || (sameChapter && p.num > e.Origin.Page) || (crossSameRow && (p.num > e.Origin.Page || shortEnd))) {
			r.resume = resumeNote{}
			a.endRewind()
			a.scheduleReadAhead()
		}
		return
	}
	if user && r.returning == nil {
		if aheadOrigin || (crossSameRow && (r.maxVisiblePage() >= e.Origin.Page || shortEnd)) {
			r.resume = resumeNote{}
			a.endRewind()
			a.scheduleReadAhead()
			return
		}
		if sameChapter && r.maxVisiblePage() >= e.Origin.Page {
			a.landRewind(e.Origin)
			return
		}
	}
	// Keep the page reached, so continuing after reopening starts there.
	if at := (rewind.Spot{Manga: cur.d.m.id, Chapter: cur.id, Page: p.num, Name: cur.chapter().name}); at != e.At && (changed || input) {
		e.At = at
		a.saveRewind()
	}
}

// finishRewind ends a look-back when advancing past the final page into the completion view
// at or past the original chapter (including ambiguous or conflicting rows), and records the chapter's completion.
func (a *app) finishRewind(last step) {
	r := a.reader
	e := r.rewind
	if e == nil || r.returning != nil {
		return
	}
	reached := last.id == e.Origin.Chapter
	if !reached {
		if origin, ok := r.rewindStep(e.Origin); ok {
			if r.rt != nil {
				reached = r.rt.reachedRow(origin, last)
			} else {
				reached = r.ahead(origin, last)
			}
		}
	}
	if !reached {
		return
	}
	r.resume = resumeNote{}
	a.endRewind()
	r.tracked = spot{num: -1}
	a.trackProgress(false)
}

// resumeShown reports whether the note holds the top-centre spot.
func (a *app) resumeShown() bool {
	r := a.reader
	// It steps aside while a popover or the page menu is open, so it neither covers them nor takes their focus.
	return r.resume.kind != resumeNone && !r.cross.kind.lasting() && r.end == nil && !r.compareOrig && a.motion.opening() == nil &&
		r.pop == popNone && !a.pageMenuOpen()
}

// resumeTimer dismisses the note once it is left alone; hover, focus and its menu keep it.
func (a *app) resumeTimer(capsuleHover, capsuleFocus *ui.Signal[bool]) {
	c := ui.Current()
	r := a.reader
	capsuleBusy := func() bool {
		epoch.Get()
		menu := a.menus["reader-rewind"]
		return capsuleHover.Get() || capsuleFocus.Get() || (menu != nil && menu.open)
	}
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	type timing struct {
		seq, touch uint64
		busy       bool
	}
	ui.Watch(live(func() timing { return timing{r.resume.seq, r.resume.touch, capsuleBusy()} }), func(cur, _ timing) {
		stop()
		if cur.busy {
			return
		}
		wait := crossStay
		switch r.resume.kind {
		case resumeNone:
			return
		case resumeAsk, resumeBack:
			wait = rewindIdle
		}
		seq := r.resume.seq
		cancel = c.After(wait, act(func() {
			cancel = nil
			if r.resume.seq == seq && !ui.Untrack(capsuleBusy) {
				r.resume = resumeNote{}
			}
		}))
	})
	ui.OnCleanup(stop)
}

func (a *app) resumeBody(m locales.Messages, iconStyle, contentStyle style.Attr) {
	r := a.reader
	n := r.resume
	ui.Box().Style(iconStyle, style.Margin(0, 0, 0, noticeIconMargin), style.NoShrink(true)).IgnoreInput(true).Children(func() {
		animIcon(iconHistory, toastIconSize, iconAnimOpts{Active: playOnce()})
	})
	say := func(text string, button bool) {
		right := float32(8)
		if button {
			right = 0
		}
		ui.Text(text).Style(contentStyle, style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0), style.Shrink(1),
			style.Margin(0, right, 0, 0)).IgnoreInput(true)
	}
	page := func(s rewind.Spot) string { return strconv.Itoa(s.Page + 1) }
	button := func(text string, variant kitButtonVariant, do func()) ui.Element {
		return kitButton(text, kitButtonOpts{Variant: variant, Size: sizeSM}).
			Style(contentStyle, style.NoShrink(true)).OnClick(act(do))
	}
	switch n.kind {
	case resumeAsk:
		here := r.rewindSpot()
		tick()
		say(m.ReaderResumeAway(homeAgo(m, a.now.Add(-n.away).Unix(), a.now.Unix()), here.Name, page(here)), true)
		b := kitButton(m.ReaderResumeLookBack(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM, TrailIcon: iconChevron}).
			Style(contentStyle, style.NoShrink(true))
		onGlass(b)
		src := popSource{glyph: func() { ui.Icon(iconHistory).Style(style.Width(16), style.Height(16)) }}
		a.actionMenu("reader-rewind", b, style.AnchorTopStart, m.ReaderResumeLookBack(), src, func() []menuItem { return a.rewindTargets(m) })
		barIcon(m.ReaderResumeDismiss(), iconClose, 16, false).Style(contentStyle, style.NoShrink(true)).Tooltip(m.ReaderResumeDismiss()).
			OnClick(act(func() { r.resume = resumeNote{} }))
	case resumeBack:
		e := r.rewind
		if e == nil {
			return
		}
		say(m.ReaderRewinding(e.At.Name, e.Origin.Name, page(e.Origin)), true)
		onGlass(button(m.ReaderRewindContinue(), btnSecondary, a.continueRewind))
		button(m.ReaderRewindReturn(), btnPrimary, a.returnFromRewind)
	case resumeStarted:
		if e := r.rewind; e != nil {
			say(m.ReaderRewindStarted(e.At.Name), false)
		}
	case resumeReturned:
		say(m.ReaderRewindReturned(r.returned.Name, page(r.returned)), false)
	}
}

// rewindButton returns to the original place from the top edge during a look-back.
func (a *app) rewindButton(m locales.Messages) {
	r := a.reader
	ui.DynamicOn(live(func() rewind.Spot {
		if r.rewind == nil {
			return rewind.Spot{Chapter: -1}
		}
		return r.rewind.Origin
	}), func(o rewind.Spot) {
		if o.Chapter < 0 {
			return
		}
		kitButton(m.ReaderRewindBackTo(o.Name), kitButtonOpts{
			Variant: btnGhost, Size: sizeSM, Icon: iconHistory,
			Tooltip: m.ReaderRewindBackToPage(o.Name, strconv.Itoa(o.Page+1)),
		}).Style(style.NoShrink(true)).OnClick(act(a.returnFromRewind))
	})
}

// onGlass fills a secondary button more than usual, where the usual fill is lost on the reader's glass.
func onGlass(b ui.Element) {
	ink := ui.Untrack(ui.Current().Theme).Text
	stateFill(b, ink.Alpha(0.12), ink.Alpha(0.18), ink.Alpha(0.22))
}
