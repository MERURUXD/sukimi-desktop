package app

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// For a multi-source work, chapter navigation and prefetch follow the session path
// (workch.PlanNext and PlanPrev), not the unified display list. A single source keeps its own order.

// route is an in-memory reading path for a multi-source work. It lives only for the current reader session.
// Prefetch adds chapters to the page table. Only entering a chapter adds it to the path (followRoute).
type route struct {
	home *detail // Work detail with member chapter lists and the cached unified result (work.base).
	path workch.Path
	// dupes holds chapter IDs skipped as duplicate content; do not save reading progress for them.
	dupes map[int]bool
	// Recheck availability as the reader advances, including after a disk reconnects.
	files func() chapterFiles
}

func ref(s step) workch.Ref { return workch.Ref{Manga: s.d.m.id, Chapter: s.id} }

// unified shares the detail view's result and reuses it while member chapter lists are unchanged.
func (rt *route) unified() workch.Unified {
	rt.home.unify()
	return rt.home.work.base.unified
}

// at resolves a chapter reference only if its member is loaded and its chapter list contains it.
func (rt *route) at(r workch.Ref) (step, bool) {
	md := rt.home.member(r.Manga)
	if md == nil || md.loading || md.indexOf(r.Chapter) < 0 {
		return step{}, false
	}
	return step{md, r.Chapter}, true
}

// prefer picks the versions to read from any source because they need no download: see preferredVersions.
// Navigation passes over an upload its source has replaced, so a copy of one does not count.
func (rt *route) prefer(vs []workch.Ref) []workch.Ref {
	var locs []chapterLoc
	for _, v := range vs {
		if s, ok := rt.at(v); ok && s.d.replacements()[s.id] == 0 {
			locs = append(locs, chapterLoc{s.d, s.d.indexOf(s.id)})
		}
	}
	var out []workch.Ref
	var files chapterFiles
	if rt.files != nil {
		files = rt.files()
	}
	for _, l := range preferredVersions(locs, files.saved) {
		out = append(out, workch.Ref{Manga: l.d.m.id, Chapter: l.ch().id})
	}
	return out
}

// has reports whether s is already on the session path.
func (rt *route) has(s step) bool { return rt.index(s) >= 0 }

func (rt *route) index(s step) int {
	r := ref(s)
	return slices.IndexFunc(rt.path.Steps(), func(st workch.Step) bool { return st.Ref == r })
}

// loading reports whether any member chapter lists are still pending. Wait rather than plan from an incomplete result.
func (rt *route) loading() bool {
	missing, failed := rt.home.membersMissing()
	return rt.home.membersPending(missing, failed) > 0
}

type onwardKind uint8

const (
	onEnd    onwardKind = iota // No next chapter.
	onGo                       // Continue to the chapter in to.
	onAsk                      // Stop and show candidate chapters.
	onWait                     // Wait for chapter lists still loading.
	onUnsure                   // No reliable next chapter; an unavailable source may have one.
)

type onward struct {
	kind onwardKind
	to   step
	next workch.Next // Planner result: onGo uses next.Step; onAsk uses next.Candidates.
	ask  askKind
}

// wholeNum is one chapter number unit; workch.Num stores thousandths.
const wholeNum workch.Num = 1000

// plan finds the next step from s along p. If member lists are missing and still loading, wait.
// Once loads settle, a partial result requires confirmation for source changes or number gaps and cannot establish the end.
func (rt *route) plan(p workch.Path, s step) onward {
	u := rt.unified()
	if u.Partial && rt.loading() {
		return onward{kind: onWait}
	}
	n := workch.PlanNextPreferring(u, p, ref(s), rt.prefer)
	switch n.Kind {
	case workch.Go, workch.GoNotice:
		to, ok := rt.at(n.Step.Ref)
		if !ok {
			return onward{kind: onWait}
		}
		if u.Partial && (n.Kind == workch.GoNotice && !n.SameRow || skipsNumber(u, ref(s), n.Step.Ref)) {
			n.Candidates = []workch.Step{n.Step}
			return onward{kind: onAsk, next: n, ask: askPartial}
		}
		return onward{kind: onGo, to: to, next: n}
	case workch.Ask:
		return onward{kind: onAsk, next: n, ask: askOf(n.Why)}
	}
	if u.Partial {
		return onward{kind: onUnsure, next: n}
	}
	return onward{kind: onEnd, next: n}
}

// skipsNumber detects a forward gap greater than one between regular chapters in the same sequence, season, and volume.
func skipsNumber(u workch.Unified, a, b workch.Ref) bool {
	for _, q := range u.Sequences {
		i, j := q.IndexOf(a), q.IndexOf(b)
		if i < 0 || j < 0 {
			continue
		}
		x, y := q.Entries[i].Key, q.Entries[j].Key
		return x.Kind == workch.Regular && y.Kind == workch.Regular && x.Season == y.Season && x.Volume == y.Volume &&
			y.Num-x.Num > wholeNum
	}
	return false
}

// back follows the recorded path in reverse; before its first step, it follows that chapter's source order.
func (rt *route) back(s step) (workch.Step, step, bool) {
	st, ok := workch.PlanPrev(rt.unified(), rt.path, ref(s))
	if !ok {
		return st, step{}, false
	}
	to, ok := rt.at(st.Ref)
	return st, to, ok
}

// ahead compares path order, then unified sequence order, then chapter order within the same source.
// Incomparable steps are not forward and do not imply that from was finished.
func (rt *route) ahead(from, to step) bool {
	if i, j := rt.index(from), rt.index(to); i >= 0 && j >= 0 {
		return i < j
	}
	for _, q := range rt.unified().Sequences {
		if i, j := q.IndexOf(ref(from)), q.IndexOf(ref(to)); i >= 0 && j >= 0 {
			return i < j
		}
	}
	return from.d == to.d && from.d.indexOf(from.id) < to.d.indexOf(to.id)
}

// sameRow reports whether a and b belong to the same non-ambiguous unified row.
func (rt *route) sameRow(a, b step) bool {
	ra, rb := ref(a), ref(b)
	for _, q := range rt.unified().Sequences {
		i, j := q.IndexOf(ra), q.IndexOf(rb)
		if i >= 0 && j >= 0 {
			return i == j && q.Entries[i].Match != workch.Ambiguous
		}
	}
	return false
}

// reachedRow reports whether to is at or past from in the unified sequence, including ambiguous rows and same-conflict entries.
func (rt *route) reachedRow(from, to step) bool {
	if rt.ahead(from, to) {
		return true
	}
	ra, rb := ref(from), ref(to)
	for _, q := range rt.unified().Sequences {
		i, j := q.IndexOf(ra), q.IndexOf(rb)
		if i >= 0 && j >= 0 {
			return i <= j || (q.Entries[i].Conflict != 0 && q.Entries[i].Conflict == q.Entries[j].Conflict)
		}
	}
	return from.d == to.d && from.d.indexOf(from.id) <= to.d.indexOf(to.id)
}

// versions returns alternatives in the same unified row or in another row of the same conflict group.
func (rt *route) versions(s step) []workch.Step {
	me := ref(s)
	for _, q := range rt.unified().Sequences {
		i := q.IndexOf(me)
		if i < 0 {
			continue
		}
		var out []workch.Step
		add := func(e workch.Entry) {
			for _, v := range e.Versions {
				if v != me {
					out = append(out, workch.Step{Ref: v, Via: workch.User})
				}
			}
		}
		e := q.Entries[i]
		add(e)
		for j, f := range q.Entries {
			if j != i && e.Conflict != 0 && f.Conflict == e.Conflict {
				add(f)
			}
		}
		return out
	}
	return nil
}

// duplicate reports whether this session suppresses both page and completion progress for the chapter.
func (r *reader) duplicate(id int) bool { return r.rt != nil && r.rt.dupes[id] }

// onward plans from the path as of s (routeAt), or takes the next chapter in the same source if no path exists.
// At the end of that source, wait for pending membership or route setup; unknown membership leaves the end uncertain.
func (r *reader) onward(s step) onward {
	if r.rt != nil {
		p, _ := r.routeAt(s)
		return r.rt.plan(p, s)
	}
	if to, ok := s.beside(1); ok {
		return onward{kind: onGo, to: to}
	}
	if r.home != nil {
		switch r.home.work.sources() {
		case sourcesPending, sourcesMany:
			return onward{kind: onWait}
		case sourcesUnknown:
			return onward{kind: onUnsure}
		}
	}
	return onward{}
}

// workHome returns the open work detail only if it owns this exact member detail.
func (a *app) workHome(d *detail) *detail {
	if h := a.detail; h != nil && h.work != nil && h.member(d.m.id) == d {
		return h
	}
	return nil
}

// startRoute starts at the current chapter if multi-source membership is discovered after opening the reader.
// Navigation and member-load callbacks check for a route before single-source ordering can skip a chapter supplied by another source.
// The associated work detail loads member chapters, including when the reader owns that detail.
func (a *app) startRoute() {
	r := a.reader
	if r == nil || r.rt != nil || r.home == nil || !r.home.work.multi() || len(r.pages) == 0 {
		return
	}
	r.rt = &route{home: r.home, dupes: map[int]bool{}, files: a.chapterFiles}
	r.rt.path = workch.Start(r.rt.unified(), ref(r.here()))
	// Discard unread chapters prefetched in single-source order; the route may fill a gap from another source.
	// fetchChapter discards in-flight append results, including failures, that no longer match the next chapter.
	k := slices.Index(r.path, r.here())
	r.path = r.path[:k+1]
	r.pages = slices.DeleteFunc(r.pages, func(p page) bool { return p.step > k })
}

// followRoute records entry into the current chapter and applies any hint from the planned step.
func (a *app) followRoute() {
	r := a.reader
	if r.rt == nil {
		a.startRoute()
		return
	}
	s := r.here()
	p, n := r.routeAt(s)
	r.rt.path = p
	if n.Kind == workch.Go || n.Kind == workch.GoNotice {
		a.setHint(hintOf(s, n))
	}
}

// routeAt projects the path as if s had been entered, without mutating it.
// A tall strip can reach the bottom of a prefetched chapter while the preceding chapter is still the current one.
//
// Keep the path unchanged for known steps or chapters outside the page table. For a later chapter, replay the planner
// from the closest preceding path step, keeping the version already joined even if a download has finished or gone since; for an earlier chapter, try the backward planner. Record unrecognized steps as user choices.
// The second result is the forward plan for s, if any, so the reader can surface a source-change hint.
func (r *reader) routeAt(s step) (workch.Path, workch.Next) {
	rt := r.rt
	p, u := rt.path, rt.unified()
	k := slices.Index(r.path, s)
	if k < 0 || rt.has(s) {
		return p, workch.Next{}
	}
	j := k - 1
	for j >= 0 && !rt.has(r.path[j]) {
		j--
	}
	if j < 0 {
		if k+1 < len(r.path) {
			if st, ok := workch.PlanPrev(u, p, ref(r.path[k+1])); ok && st.Ref == ref(s) {
				return p.Enter(u, st), workch.Next{}
			}
		}
		return p.Enter(u, workch.Step{Ref: ref(s), Via: workch.User}), workch.Next{}
	}
	var n workch.Next
	for i := j + 1; i <= k; i++ {
		at := ref(r.path[i])
		joined := func(vs []workch.Ref) []workch.Ref {
			if slices.Contains(vs, at) {
				return []workch.Ref{at}
			}
			return nil
		}
		if n = workch.PlanNextPreferring(u, p, ref(r.path[i-1]), joined); (n.Kind == workch.Go || n.Kind == workch.GoNotice) && n.Step.Ref == at {
			p = p.Enter(u, n.Step)
			continue
		}
		n = workch.Next{}
		p = p.Enter(u, workch.Step{Ref: at, Via: workch.User})
	}
	return p, n
}

// rerouted holds the path and hint to install after a chapter change succeeds.
type rerouted struct {
	path workch.Path
	hint routeHint
	// finish permits normal completion bookkeeping for the chapter being left; it does not mark it complete by itself.
	// Version switches, backward moves, manual chapter jumps, and duplicate skips suppress completion on departure.
	finish bool
}

// reroute installs re.path only when the replacement pages are applied. A failed load applies neither.
func (a *app) reroute(to step, re rerouted) {
	r := a.reader
	if to == r.here() {
		r.cancelReplace()
		return
	}
	if r.reroute == nil {
		r.reroute = map[step]rerouted{}
	}
	re.hint.at = to
	r.reroute[to] = re
	a.fetchChapter(r, to, joinReplace)
}

// routeHint describes a source change (gap fill, return to the original source, or another switch) or extras from other sources.
// It is shown only while at is the current chapter.
type routeHint struct {
	at     step
	from   int // Previous member ID, or zero if the source did not change.
	via    workch.Via
	extras []workch.Step
}

func (h routeHint) empty() bool { return h.from == 0 && len(h.extras) == 0 }

func hintOf(at step, n workch.Next) routeHint {
	h := routeHint{at: at, via: n.Step.Via, extras: n.Extras}
	if n.Kind == workch.GoNotice {
		h.from = n.From
	}
	return h
}

// setHint reveals the controls for a nonempty hint; they hide on their normal timer.
func (a *app) setHint(h routeHint) {
	r := a.reader
	r.hint = h
	if !h.empty() {
		r.barSince = a.now
	}
}

func (r *reader) shownHint() routeHint {
	if r.rt == nil || r.hint.at != r.here() {
		return routeHint{}
	}
	return r.hint
}

// stepNext handles Next Chapter: follow the planned step or surface the reason continuation cannot proceed.
func (a *app) stepNext() {
	a.startRoute()
	r := a.reader
	s := r.here()
	o := r.onward(s)
	rt := r.rt
	switch {
	case rt == nil:
		if o.kind == onGo {
			a.goChapter(o.to)
		}
	case o.kind == onGo:
		a.reroute(o.to, rerouted{path: rt.path.Enter(rt.unified(), o.next.Step), hint: hintOf(o.to, o.next), finish: true})
	default:
		a.stopAt(s, o, false)
	}
}

// noteExtras records trailing or intervening other-source extras for s while preserving any existing source-switch hint on s.
func (a *app) noteExtras(s step, extras []workch.Step) {
	if len(extras) == 0 {
		return
	}
	r := a.reader
	h := routeHint{at: s}
	if r.rt != nil && r.hint.at == s {
		h = r.hint
	}
	h.extras = extras
	a.setHint(h)
}

// stopAt handles a choice, a wait, or the end. past identifies a turn past the last page rather than Next Chapter or Skip Duplicate.
func (a *app) stopAt(s step, o onward, past bool) {
	r := a.reader
	a.noteExtras(s, o.next.Extras)
	// In strip mode, the end block handles a turn past the last page. Use the notice beside the back button for other actions, when that block may be offscreen.
	say := func(c crossing, notice actionMessage) {
		if r.mode == "strip" && !past {
			r.notice = notice
			return
		}
		a.cross(c)
	}
	switch o.kind {
	case onAsk:
		a.askRoute(s, o.ask, o.next.Candidates)
	case onWait:
		say(crossing{kind: crossLoading, from: s}, locales.Messages.ReaderRouteLoading)
	case onUnsure:
		say(crossing{kind: crossUnsure, from: s}, locales.Messages.ReaderRouteUnsure)
	case onEnd:
		r.notice = locales.Messages.ReaderLastChapter
	}
}

func (a *app) stepPrev() {
	a.startRoute()
	r := a.reader
	if rt := r.rt; rt != nil {
		if st, to, ok := rt.back(r.here()); ok {
			a.reroute(to, rerouted{path: rt.path.Enter(rt.unified(), st)})
		}
		return
	}
	if to, ok := r.before(r.here()); ok {
		a.goChapter(to)
	}
}

// pickChapter uses ordinary navigation without a route. With a route, a successful jump restarts it at the chosen chapter and retains duplicate skips.
func (a *app) pickChapter(s step) {
	r := a.reader
	if rt := r.rt; rt != nil {
		a.reroute(s, rerouted{path: rt.path.Restart(rt.unified(), ref(s))})
		return
	}
	a.goChapter(s)
}

// askKind distinguishes the four next-chapter decisions from the two reader-initiated correction choices.
type askKind uint8

const (
	askConflict askKind = iota // The next row is in a conflict group.
	askBoundary                // The stable source has a gap and the fill boundary is uncertain.
	askChoice                  // Several sources are equally suitable for the missing chapter.
	askPartial                 // A source switch or number gap is uncertain because a chapter list is unavailable.
	askVersion                 // Switch the current chapter's version.
	askExtras                  // Pick an extra from another source.
)

func askOf(w workch.Why) askKind {
	switch w {
	case workch.Conflict:
		return askConflict
	case workch.Choice:
		return askChoice
	}
	return askBoundary
}

type routeAsk struct {
	open  bool // Bound to the dialog; dismissing it by clicking outside or pressing Escape clears this flag.
	kind  askKind
	at    step // Chapter that was current when the panel opened.
	from  int  // Stable source when the question opened, used in boundary and candidate-choice explanations.
	cands []workch.Step
}

func (a *app) askRoute(at step, kind askKind, cands []workch.Step) {
	r := a.reader
	if r.rt == nil || len(cands) == 0 {
		return
	}
	p, _ := r.routeAt(at)
	r.ask = &routeAsk{open: true, kind: kind, at: at, from: p.Stable(), cands: cands}
}

// pickRoute applies a candidate: replace the current version, take an extras detour, or continue the path.
func (a *app) pickRoute(ask *routeAsk, c workch.Step) {
	r := a.reader
	ask.open = false
	if r.ask == ask {
		r.ask = nil
	}
	rt := r.rt
	if rt == nil {
		return
	}
	to, ok := rt.at(c.Ref)
	if !ok {
		return
	}
	if r.end != nil {
		r.end = nil
		a.readingResume() // If navigation fails, the reader is still on the last page.
	}
	u := rt.unified()
	// Project through ask.at without mutating r.rt.path yet; reroute installs the result only if loading to succeeds.
	base, _ := r.routeAt(ask.at)
	if ask.kind == askExtras {
		// An extra listed before this chapter is a backward detour: leave this chapter unfinished and return to it afterward.
		p, back := base.Detour(u, ref(ask.at), c)
		a.reroute(to, rerouted{path: p, finish: !back})
		return
	}
	if ask.kind == askVersion {
		if p, ok := base.SwitchVersion(u, ref(ask.at), c.Ref); ok {
			a.reroute(to, rerouted{path: p})
		}
		return
	}
	a.reroute(to, rerouted{path: base.Enter(u, c), finish: true})
}

// routeFix is a path correction for this session, not a command to mark chapters read on the server.
type routeFix uint8

const (
	fixVersion routeFix = iota // Switch the current chapter's version.
	fixSkip                    // Skip duplicate content.
	fixBack                    // Return to before the source switch.
	fixPick                    // Pick another chapter.
	fixExtras                  // Pick an extra from another source.
)

func (r *reader) routeFixes() []routeFix {
	rt := r.rt
	if rt == nil {
		return nil
	}
	s := r.here()
	var out []routeFix
	if len(rt.versions(s)) > 0 {
		out = append(out, fixVersion)
	}
	out = append(out, fixSkip)
	if _, _, ok := rt.path.BeforeSwitch(rt.unified(), ref(s)); ok {
		out = append(out, fixBack)
	}
	out = append(out, fixPick)
	if len(r.shownHint().extras) > 0 {
		out = append(out, fixExtras)
	}
	return out
}

func (a *app) fixRoute(f routeFix) {
	r := a.reader
	rt := r.rt
	if rt == nil {
		return
	}
	s, u := r.here(), rt.unified()
	switch f {
	case fixVersion:
		a.askRoute(s, askVersion, rt.versions(s))
	case fixSkip:
		a.skipDuplicate(s)
	case fixBack:
		if p, st, ok := rt.path.BeforeSwitch(u, ref(s)); ok {
			if to, ok := rt.at(st.Ref); ok {
				a.reroute(to, rerouted{path: p})
			}
		}
	case fixPick:
		r.openChapterMenu()
	case fixExtras:
		a.askRoute(s, askExtras, r.shownHint().extras)
	}
}

// skipDuplicate drops pending progress for s and suppresses page and finished progress for it. The session path skips it during automatic navigation.
func (a *app) skipDuplicate(s step) {
	r := a.reader
	rt := r.rt
	rt.dupes[s.id] = true
	a.progress().Drop(s.id)
	a.unsaved.take(s.id)
	p := rt.path.Skip(rt.unified(), ref(s))
	o := rt.plan(p, s)
	if o.kind == onGo {
		a.reroute(o.to, rerouted{path: p.Enter(rt.unified(), o.next.Step), hint: hintOf(o.to, o.next)})
		return
	}
	rt.path = p
	a.stopAt(s, o, false)
}
