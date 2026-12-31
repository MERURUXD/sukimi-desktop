package app

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// After a completed chapter, the server's Continue Reading target follows that source and can skip a chapter available only in another member of the work.
// Let member lists settle and plan from the completed chapter along the session route. If there is no reliable next step,
// show the chapter list rather than guessing. For an unfinished chapter, keep the actual version and saved page.

// resume holds a Continue Reading request that plans the next chapter before opening the reader.
type resume struct {
	home  *detail     // Work detail used for planning: the open detail or a temporary one that loads member lists.
	last  workch.Ref  // Last completed chapter and its source; zero when nothing has been read yet.
	begin workch.Ref  // Chapter that single would open. When reading starts or starts over, a stored version of it from another source is opened instead.
	from  string      // Anchor key for the reader's entry animation.
	valid func() bool // Whether the original screen and reader request still apply.
	done  func()      // Called once when the request opens, falls back, or is discarded.
	// single uses ordinary opening for a single source; unsure falls back to the chapter list when there is no reliable next step.
	single func(done func())
	unsure func()
	// Optional opener for the chosen chapter. By default, open it directly.
	open func(to step, st readerStart)
}

// multiWork checks whether id belongs to a multi-source work in the current library projection. It makes no request.
func (a *app) multiWork(id int) bool {
	card := a.shelfWorks[id]
	return card != nil && card.work.multi()
}

// resumeAlone resumes m from Home using a temporary detail. last is the completed chapter and next is the server's next chapter for that source.
func (a *app) resumeAlone(m *manga, last, next int, from string, done func()) {
	a.detailForReading(m, last, from, done, func(d *detail) {
		request, origin := a.readerRequest, a.readerOrigin()
		a.resumeWork(&resume{
			home: d, last: workch.Ref{Manga: m.id, Chapter: last}, from: from, done: done,
			valid:  func() bool { return a.readerRequest == request && a.readerOrigin() == origin },
			single: func(done func()) { a.readChapterByID(m, next, from, done) },
			unsure: func() {
				a.openDetailFrom(m, sectionHome)
				a.say(a.messages().WorkResumeUnsure())
			},
		})
	})
}

// resumeWork replaces any pending resume. A temporary detail loads its own work membership and member lists.
func (a *app) resumeWork(rs *resume) {
	if old := a.resuming; old != nil {
		a.dropResume(old)
	}
	a.resuming = rs
	if rs.home != a.detail {
		a.initWorkDetail(rs.home)
	}
	a.resumeCheck()
}

// endResume completes the request without disposing of the detail that can be passed to the reader.
func (a *app) endResume(rs *resume) {
	if a.resuming == rs {
		a.resuming = nil
	}
	rs.done()
}

// dropResume completes the request and cancels the temporary detail, if any.
func (a *app) dropResume(rs *resume) {
	a.endResume(rs)
	if rs.home != a.detail {
		rs.home.cancelWorkDetail()
	}
}

// settled requires a detail for each member, including the starting one, with no refresh in flight and either fresh data or an error.
// A snapshot alone can omit new chapters. A failed refresh lets planning proceed with the partial result.
func (rs *resume) settled() bool {
	for _, id := range rs.home.work.work.MangaIDs {
		md := rs.home.member(id)
		if md == nil || md.refreshing || !md.fresh && md.err == nil {
			return false
		}
	}
	return true
}

// resumeCheck advances the pending request as work membership and chapter lists become available.
func (a *app) resumeCheck() {
	rs := a.resuming
	if rs == nil {
		return
	}
	drop := func() { a.dropResume(rs) }
	if !rs.valid() {
		drop()
		return
	}
	switch rs.home.work.sources() {
	case sourcesOne:
		a.resumeSingle(rs)
		return
	case sourcesPending:
		return
	case sourcesUnknown:
		if rs.last == (workch.Ref{}) {
			a.resumeSingle(rs)
			return
		}
		drop()
		rs.unsure()
		return
	}
	if !rs.settled() {
		return
	}
	rt := &route{home: rs.home, files: a.chapterFiles}
	if rs.last == (workch.Ref{}) {
		a.resumeBegin(rs, rt)
		return
	}
	at, ok := rt.at(rs.last)
	if !ok {
		drop()
		rs.unsure()
		return
	}
	u := rt.unified()
	p := workch.Start(u, rs.last)
	o := rt.plan(p, at)
	if o.kind == onEnd {
		// All sources have reached the end; fall back to the single-source target.
		a.resumeBegin(rs, rt)
		return
	}
	if o.kind != onGo {
		drop()
		rs.unsure()
		return
	}
	a.resumeOpen(rs, o.to, p.Enter(u, o.next.Step), hintOf(o.to, o.next))
}

// resumeSingle hands the request to the ordinary opener, which takes ownership of the completion callback.
func (a *app) resumeSingle(rs *resume) {
	done := rs.done
	rs.done = func() {}
	a.dropResume(rs)
	rs.single(done)
}

// resumeBegin opens a stored version of the chapter reading starts at, or that chapter itself through single.
func (a *app) resumeBegin(rs *resume, rt *route) {
	u := rt.unified()
	for _, q := range u.Sequences {
		i := q.IndexOf(rs.begin)
		if i < 0 || q.Entries[i].Match == workch.Ambiguous {
			continue
		}
		vs := rt.prefer(q.Entries[i].Versions)
		if len(vs) == 0 || slices.Contains(vs, rs.begin) {
			break
		}
		if to, ok := rt.at(vs[0]); ok {
			a.resumeOpen(rs, to, workch.StartPreferred(u, vs[0], rs.begin.Manga), routeHint{})
			return
		}
	}
	a.resumeSingle(rs)
}

// resumeOpen opens the chosen chapter with the path that led to it.
func (a *app) resumeOpen(rs *resume, to step, path workch.Path, hint routeHint) {
	// Pass the detail to the reader without canceling it here. openReaderAt disposes of the temporary detail if opening fails.
	a.endResume(rs)
	st := readerStart{home: rs.home, path: path, hint: hint}
	if rs.open != nil {
		rs.open(to, st)
		return
	}
	a.openReaderAt(to.d, to.d.indexOf(to.id), rs.from, st)
}
