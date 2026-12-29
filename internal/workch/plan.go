package workch

import "slices"

// Via records how a step was reached and how entering it affects the stable source.
type Via uint8

const (
	// User is an explicit selection, such as opening a chapter or choosing another version. Its source becomes stable.
	User Via = iota
	// Continue follows the stable source, including when returning to it after filling a gap.
	Continue
	// Fill borrows a chapter from another source when the stable source has an unvisited row beyond it. The stable source stays unchanged.
	Fill
	// Switch adopts this step's source because the stable source has no later unvisited chapter.
	Switch
	// Preferred takes another source's version although the stable source lists the same row, for example because it is
	// downloaded. The stable source stays unchanged.
	Preferred
)

// Prefer picks among the versions of one row, in reading order, those to read regardless of source. It returns none when
// the usual source order applies. Rows in conflict groups are never offered: their versions may differ in content.
type Prefer func([]Ref) []Ref

// Step is a chapter to enter. After entering a step from PlanNext or PlanPrev, record it with Path.Enter.
type Step struct {
	Ref  Ref
	Via  Via
	back bool // Set by PlanPrev when extending the path backward; Enter prepends the step.
}

// NextKind tells the reader how to proceed after the current chapter.
type NextKind uint8

const (
	// End stops automatic progression when there is no next step.
	End NextKind = iota
	// Go advances without changing the displayed source.
	Go
	// GoNotice advances with a source-change notice, including on return from a fill.
	GoNotice
	// Ask pauses automatic progression and offers choices.
	Ask
)

// Why explains why planning needs the reader to choose.
type Why uint8

const (
	// Conflict means an ambiguous next row has no usable version: use the current source within the same conflict group, and the stable source otherwise.
	Conflict Why = iota + 1
	// Boundary means the planner cannot establish a safe fill boundary: the stable source is absent from the sequence,
	// or the gap cannot be bounded by recognizable whole units with only visited, recognizable rows in between.
	Boundary
	// Choice means multiple sources can fill the same gap and none takes precedence.
	Choice
)

type Next struct {
	Kind NextKind
	Step Step // Step to enter for Go or GoNotice.
	From int  // Previous source for GoNotice; the destination is Step.Ref.Manga.
	Why  Why  // Reason for Ask.
	// Candidates lists unvisited rows in reading order through the first recognizable whole unit, plus the next
	// stable-source row if it is farther ahead. For Choice, these are versions of one row. Via records the effect on the stable source.
	Candidates []Step
	// Extras lists intervening specials and prologues without a stable-source version. Offer them rather than entering
	// them automatically, since they may repeat content. A selected extra before the current chapter can use Detour.
	Extras []Step
	// SameRow reports that a source change only picks another version of a row the stable source lists, or returns from one.
	// Such a change needs no confirmation when some sources are unavailable.
	SameRow bool
}

// Path records the route taken in one reading session, in reading order. Transitions use this route, not just the displayed merged list.
// Operations return a new Path. Only steps visited or explicitly skipped in this session affect automatic progression, not persisted reading history.
type Path struct {
	steps []node
	skips []mark // Explicitly skipped duplicates remain visited after trimming or restarting the path.
}

type node struct {
	Step
	stable int // Stable source after entering this step.
	mark   mark
	was    []Ref // Former refs replaced during a chapter refresh; the reader may still present any of them.
}

// mark identifies a visited logical chapter by version refs and, when available, a numbering key.
// Numbering keys are relative to the sequence's first source and comparable only when that source matches.
type mark struct {
	base int
	key  Key
	refs []Ref // Versions present on entry, with the entered version first.
}

// Start begins a new session at at.
func Start(u Unified, at Ref) Path { return Path{}.Restart(u, at) }

// StartPreferred begins a new session at at, a preferred version of a row the stable source lists. Reading returns to stable afterwards.
func StartPreferred(u Unified, at Ref, stable int) Path {
	return Path{steps: []node{{Step: Step{Ref: at, Via: Preferred}, stable: stable, mark: markOf(u, at)}}}
}

// Restart starts the path again at at, dropping old steps but retaining explicit skips.
func (p Path) Restart(u Unified, at Ref) Path {
	return Path{steps: []node{{Step: Step{Ref: at, Via: User}, stable: at.Manga, mark: markOf(u, at)}}, skips: p.skips}
}

// Steps returns the visited steps in reading order.
func (p Path) Steps() []Step {
	out := make([]Step, len(p.steps))
	for i, n := range p.steps {
		out[i] = n.Step
	}
	return out
}

// Stable returns the current stable source, or zero for an empty path.
func (p Path) Stable() int {
	if len(p.steps) == 0 {
		return 0
	}
	return p.steps[len(p.steps)-1].stable
}

// index finds a path position by its current ref or by any former ref retained after a refresh.
func (p Path) index(r Ref) int {
	return slices.IndexFunc(p.steps, func(n node) bool { return n.Ref == r || slices.Contains(n.was, r) })
}

// current resolves missing refs to a current version from the same source when it can locate the marked row.
// Unresolved steps stay as they were. If two steps resolve to the same ref, keep the earlier position
// and retain the later step's former refs and visited version refs.
func (p Path) current(u Unified) Path {
	if !slices.ContainsFunc(p.steps, func(n node) bool { s, _ := lookup(u, n.Ref); return s == nil }) {
		return p
	}
	steps := make([]node, 0, len(p.steps))
	at := make(map[Ref]int, len(p.steps)) // Reconciled ref to position in steps.
	for _, n := range p.steps {
		if s, _ := lookup(u, n.Ref); s == nil {
			if s, j := locate(u, n.mark); s != nil {
				if v, ok := version(s.Entries[j], n.Ref.Manga); ok {
					n.was = append(slices.Clone(n.was), n.Ref)
					// Retain the new ref as a lookup anchor if the sequence's first source later changes.
					n.mark.refs = append(slices.Clone(n.mark.refs), v)
					n.Ref = v
				}
			}
		}
		if k, dup := at[n.Ref]; dup {
			m := &steps[k]
			m.was = append(slices.Clone(m.was), n.was...)
			m.mark.refs = append(slices.Clone(m.mark.refs), n.mark.refs...)
			continue
		}
		at[n.Ref] = len(steps)
		steps = append(steps, n)
	}
	return Path{steps: steps, skips: p.skips}
}

// Enter records a chosen step or replays an existing one without changing the route.
// A new backward extension is prepended; any other new step is appended.
func (p Path) Enter(u Unified, s Step) Path {
	p = p.current(u)
	switch {
	case len(p.steps) == 0:
		return p.Restart(u, s.Ref)
	case p.index(s.Ref) >= 0:
		return p
	case s.back:
		n := node{Step: s, stable: s.Ref.Manga, mark: markOf(u, s.Ref)}
		return Path{steps: append([]node{n}, p.steps...), skips: p.skips}
	}
	stable := p.Stable()
	if s.Via == User || s.Via == Switch {
		stable = s.Ref.Manga
	}
	n := node{Step: s, stable: stable, mark: markOf(u, s.Ref)}
	return Path{steps: append(p.steps[:len(p.steps):len(p.steps)], n), skips: p.skips}
}

// Detour replaces the current tail at with an earlier, unvisited step in the same sequence.
// Keep the tail's stable source, but remove its visit so it can be offered again. When the detour
// is not applicable, fall back to Enter and return false.
func (p Path) Detour(u Unified, at Ref, s Step) (Path, bool) {
	p = p.current(u)
	k := p.index(at)
	if k < 0 || k != len(p.steps)-1 || p.index(s.Ref) >= 0 {
		return p.Enter(u, s), false
	}
	q, i := lookup(u, p.steps[k].Ref)
	if q == nil {
		return p.Enter(u, s), false
	}
	if j := q.IndexOf(s.Ref); j < 0 || j >= i {
		return p.Enter(u, s), false
	}
	n := node{Step: s, stable: p.steps[k].stable, mark: markOf(u, s.Ref)}
	return Path{steps: append(p.steps[:k:k], n), skips: p.skips}, true
}

// Skip treats r as a duplicate for automatic progression in this session. It neither marks it read nor changes history or replay.
func (p Path) Skip(u Unified, r Ref) Path {
	p = p.current(u)
	if k := p.index(r); k >= 0 {
		r = p.steps[k].Ref // Resolve former refs before recording the skip.
	}
	return Path{steps: p.steps, skips: append(p.skips[:len(p.skips):len(p.skips)], markOf(u, r))}
}

// SwitchVersion replaces at with another version on the same row or in the same conflict group.
// The new source becomes stable, the old version counts as visited, and steps after at are discarded.
// If to already occurred earlier, rewind to that position and retain the intervening version refs. Return false for an invalid switch.
func (p Path) SwitchVersion(u Unified, at, to Ref) (Path, bool) {
	p = p.current(u)
	k := p.index(at)
	if k < 0 {
		return p, false
	}
	at = p.steps[k].Ref
	s, i := lookup(u, at)
	if s == nil || to == at {
		return p, false
	}
	if j := s.IndexOf(to); j < 0 || j != i && (s.Entries[i].Conflict == 0 || s.Entries[j].Conflict != s.Entries[i].Conflict) {
		return p, false
	}
	from := k
	if j := p.index(to); j >= 0 && j < k {
		from = j
	}
	m := markOf(u, to)
	for _, n := range p.steps[from : k+1] {
		m.refs = append(m.refs, n.mark.refs...)
	}
	n := node{Step: Step{Ref: to, Via: User}, stable: to.Manga, mark: m}
	return Path{steps: append(slices.Clone(p.steps[:from]), n), skips: p.skips}, true
}

// BeforeSwitch rewinds to the step before the latest source change at or before at, excluding Continue transitions
// such as a return after a fill. Return false if there is no such transition.
func (p Path) BeforeSwitch(u Unified, at Ref) (Path, Step, bool) {
	p = p.current(u)
	for k := p.index(at); k > 0; k-- {
		if n := p.steps[k]; n.Via != Continue && n.Ref.Manga != p.steps[k-1].Ref.Manga {
			return Path{steps: p.steps[:k:k], skips: p.skips}, p.steps[k-1].Step, true
		}
	}
	return p, Step{}, false
}

// PlanNext replays the recorded step after at, or plans a new step when at is the tail:
//  1. Find the first unvisited row L. Collect intervening rows without a stable-source version that are not needed to continue (see aside) as Extras; if no L remains, return End.
//  2. If the stable source is absent from the sequence, ask (Boundary). Within the same conflict group, follow the current source or ask (Conflict).
//  3. Use the stable source's version of L if available, including when returning from a fill. PlanNextPreferring takes a preferred version instead.
//  4. Otherwise ask on a conflict or an uncertain boundary. Fill if the stable source has a later unvisited row; otherwise switch.
//     Prefer the last fill source, then the sequence's first source. Ask (Choice) if multiple equally suitable sources remain.
//
// Stay in the sequence containing at. With one source and one version per row, follow that source's chapter order.
func PlanNext(u Unified, p Path, at Ref) Next { return PlanNextPreferring(u, p, at, nil) }

// PlanNextPreferring is PlanNext with a preference among the versions of the next row. It never changes which row comes next.
// Among several preferred versions, take the stable source, then the current one, then the usual order for filling a gap.
func PlanNextPreferring(u Unified, p Path, at Ref, prefer Prefer) Next {
	p = p.current(u)
	k := p.index(at)
	switch {
	case k < 0:
		return Next{}
	case k+1 < len(p.steps):
		n := move(at, p.steps[k+1].Step, nil)
		n.SameRow = sameRow(p.steps[k].Step, n.Step)
		return n
	}
	pl, ok := p.planner(u)
	if !ok {
		return Next{}
	}
	pl.prefers = prefer
	n := pl.next()
	n.SameRow = sameRow(p.steps[len(p.steps)-1].Step, n.Step)
	return n
}

// sameRow implements Next.SameRow for moving from one step to the next.
func sameRow(from, to Step) bool {
	return to.Via == Preferred || to.Via == Continue && from.Via == Preferred
}

// PlanPrev replays the recorded step before at, or extends the path backward within the first step's stable source.
func PlanPrev(u Unified, p Path, at Ref) (Step, bool) {
	p = p.current(u)
	switch k := p.index(at); {
	case k < 0:
		return Step{}, false
	case k > 0:
		return p.steps[k-1].Step, true
	}
	first := p.steps[0]
	s, i := locate(u, first.mark)
	want := first.stable
	if want == 0 {
		want = first.Ref.Manga
	}
	// Take the same version as PlanNext would, so that going back does not change the translation.
	// Skip steps already on the path: a switch within a conflict group may have already recorded one.
	for j := i - 1; s != nil && j >= 0; j-- {
		for _, r := range s.Entries[j].Versions {
			if r.Manga == want && p.index(r) < 0 {
				return Step{Ref: r, Via: Continue, back: true}, true
			}
		}
	}
	return Step{}, false
}

func move(from Ref, s Step, extras []Step) Next {
	n := Next{Kind: Go, Step: s, Extras: extras}
	if s.Ref.Manga != from.Manga {
		n.Kind, n.From = GoNotice, from.Manga
	}
	return n
}

func markOf(u Unified, r Ref) mark {
	m := mark{refs: []Ref{r}}
	if s, i := lookup(u, r); s != nil {
		e := s.Entries[i]
		m.base, m.key = s.Members[0], e.Key
		for _, v := range e.Versions {
			if v != r {
				m.refs = append(m.refs, v)
			}
		}
	}
	return m
}

// lookup finds the sequence and row containing r.
func lookup(u Unified, r Ref) (*Sequence, int) {
	for k := range u.Sequences {
		if i := u.Sequences[k].IndexOf(r); i >= 0 {
			return &u.Sequences[k], i
		}
	}
	return nil, -1
}

// locate finds a marked row by its surviving version refs, then by a numbering key in a sequence with the same first source.
func locate(u Unified, m mark) (*Sequence, int) {
	for _, r := range m.refs {
		if s, i := lookup(u, r); s != nil {
			return s, i
		}
	}
	if m.key.Ref != (Ref{}) {
		return nil, -1
	}
	for k := range u.Sequences {
		if s := &u.Sequences[k]; s.Members[0] == m.base {
			if i := slices.IndexFunc(s.Entries, func(e Entry) bool { return e.Key == m.key }); i >= 0 {
				return s, i
			}
		}
	}
	return nil, -1
}

// version picks the first version of the row from source m.
func version(e Entry, m int) (Ref, bool) {
	if i := slices.IndexFunc(e.Versions, func(r Ref) bool { return r.Manga == m }); i >= 0 {
		return e.Versions[i], true
	}
	return Ref{}, false
}

// passed tracks rows already visited or explicitly skipped in this session.
type passed struct {
	refs map[Ref]bool
	keys map[Key]bool // Only numbering keys are needed here; ref-based keys already match by version ref.
}

func (p Path) passedIn(s *Sequence) passed {
	ps := passed{refs: map[Ref]bool{}, keys: map[Key]bool{}}
	add := func(m mark) {
		for _, r := range m.refs {
			ps.refs[r] = true
		}
		if m.key.Ref == (Ref{}) && m.base == s.Members[0] {
			ps.keys[m.key] = true
		}
	}
	for _, n := range p.steps {
		add(n.mark)
	}
	for _, m := range p.skips {
		add(m)
	}
	return ps
}

func (ps passed) has(e Entry) bool {
	return ps.keys[e.Key] || slices.ContainsFunc(e.Versions, func(r Ref) bool { return ps.refs[r] })
}

type planner struct {
	s      *Sequence
	at     int // Sequence row of the path's last step.
	cur    Ref
	stable int
	fill   int // Source of the latest Fill still on the path, or zero.
	done   passed
	lastS  int // Last unvisited row after at with a stable-source version, or -1.

	prefers Prefer
}

func (p Path) planner(u Unified) (*planner, bool) {
	c := p.steps[len(p.steps)-1]
	s, i := lookup(u, c.Ref)
	if s == nil {
		s, i = locate(u, c.mark)
	}
	if s == nil {
		return nil, false
	}
	pl := &planner{s: s, at: i, cur: c.Ref, stable: c.stable, done: p.passedIn(s), lastS: -1}
	for k := len(p.steps) - 1; k >= 0; k-- {
		if p.steps[k].Via == Fill {
			pl.fill = p.steps[k].Ref.Manga
			break
		}
	}
	for j := len(s.Entries) - 1; j > i; j-- {
		if _, ok := version(s.Entries[j], pl.stable); ok && !pl.done.has(s.Entries[j]) {
			pl.lastS = j
			break
		}
	}
	return pl, true
}

func (pl *planner) next() Next {
	es := pl.s.Entries
	var extras []int
	l := -1
	for j := pl.at + 1; j < len(es) && l < 0; j++ {
		switch {
		case pl.done.has(es[j]):
		case pl.aside(es[j]):
			extras = append(extras, j)
		default:
			l = j
		}
	}
	if l < 0 {
		return Next{Kind: End, Extras: pl.steps(extras)}
	}
	e := es[l]
	// Without the stable source in this sequence, even following the current source in a conflict group is unsafe:
	// it could turn a temporary fill into a permanent switch.
	if !slices.Contains(pl.s.Members, pl.stable) {
		return pl.ask(Boundary)
	}
	if e.Match == Ambiguous && e.Conflict == es[pl.at].Conflict {
		if v, ok := version(e, pl.cur.Manga); ok {
			return move(pl.cur, Step{Ref: v, Via: pl.via(l, v)}, pl.steps(extras))
		}
		return pl.ask(Conflict)
	}
	e.Versions = pl.preferred(e)
	if _, ok := version(es[l], pl.stable); ok {
		v := e.Versions[0]
		for _, m := range []int{pl.stable, pl.cur.Manga, pl.fill, pl.s.Members[0]} {
			if r, ok := version(e, m); ok {
				v = r
				break
			}
		}
		return move(pl.cur, Step{Ref: v, Via: pl.via(l, v)}, pl.steps(extras))
	}
	switch {
	case e.Match == Ambiguous:
		return pl.ask(Conflict)
	case !pl.solid(l):
		return pl.ask(Boundary)
	}
	srcs := pl.prefer(e)
	if len(srcs) > 1 {
		n := Next{Kind: Ask, Why: Choice, Extras: pl.steps(extras)}
		for _, m := range srcs {
			v, _ := version(e, m)
			n.Candidates = append(n.Candidates, Step{Ref: v, Via: pl.via(l, v)})
		}
		return n
	}
	v, _ := version(e, srcs[0])
	return move(pl.cur, Step{Ref: v, Via: pl.via(l, v)}, pl.steps(extras))
}

// aside identifies rows to offer without auto-entering, since they may duplicate content: specials, prologues,
// and entries that only share the number of a chapter with a row of its own, such as "推图06" or "第6话机翻" next to "第6话".
func (pl *planner) aside(e Entry) bool {
	if _, mine := version(e, pl.stable); mine {
		return false
	}
	if e.Key.Kind == Special || e.Key.Kind == Prologue {
		return true
	}
	k := e.Key
	k.Ref = Ref{}
	return e.Key.Ref != (Ref{}) && e.Key.Kind == unitClass(pl.s.Scheme) &&
		slices.ContainsFunc(pl.s.Entries, func(o Entry) bool { return o.Key == k && o.Match != Ambiguous })
}

// unit identifies a recognizable whole chapter (or a volume in a volume-based sequence) outside conflict groups.
// An entry that only shares a chapter's number does not count.
// Split parts such as 上 / 下 are not anchors: a fill could otherwise cover only half a chapter.
func (pl *planner) unit(e Entry) bool {
	return e.Match != Ambiguous && e.Key.Kind == unitClass(pl.s.Scheme) && e.Key.Ref == (Ref{})
}

// solid requires a whole unit at l and a preceding visited whole unit as an anchor.
// All intervening rows must have been visited and recognized; an unknown row might be the missing chapter.
func (pl *planner) solid(l int) bool {
	es := pl.s.Entries
	if !pl.unit(es[l]) {
		return false
	}
	for j := l - 1; j >= 0; j-- {
		switch e := es[j]; {
		case !pl.done.has(e) || e.Key.Kind == Unknown:
			return false
		case pl.unit(e):
			return true
		}
	}
	return false
}

// preferred narrows the versions of an unambiguous row to the preferred ones, or keeps them all if there are none.
func (pl *planner) preferred(e Entry) []Ref {
	if pl.prefers != nil && e.Match != Ambiguous {
		if vs := pl.prefers(e.Versions); len(vs) > 0 {
			return vs
		}
	}
	return e.Versions
}

// prefer chooses the latest fill source first and the sequence's first source second; otherwise it keeps all available sources.
func (pl *planner) prefer(e Entry) []int {
	var srcs []int
	for _, v := range e.Versions {
		if !slices.Contains(srcs, v.Manga) {
			srcs = append(srcs, v.Manga)
		}
	}
	for _, m := range []int{pl.fill, pl.s.Members[0]} {
		if m != 0 && slices.Contains(srcs, m) {
			return []int{m}
		}
	}
	return srcs
}

// via classifies what choosing version v at row j does to the stable source.
func (pl *planner) via(j int, v Ref) Via {
	switch {
	case v.Manga == pl.stable:
		return Continue
	case pl.lists(j):
		return Preferred
	case pl.lastS > j:
		return Fill
	}
	return Switch
}

// lists reports whether the stable source has a version of the unambiguous row j.
func (pl *planner) lists(j int) bool {
	e := pl.s.Entries[j]
	_, ok := version(e, pl.stable)
	return ok && e.Match != Ambiguous
}

// ask offers unvisited rows through the first whole unit, plus the next stable-source row if it lies farther ahead.
func (pl *planner) ask(why Why) Next {
	es := pl.s.Entries
	var rows []int
	for j := pl.at + 1; j < len(es); j++ {
		if pl.done.has(es[j]) {
			continue
		}
		rows = append(rows, j)
		if pl.unit(es[j]) {
			break
		}
	}
	for j := pl.at + 1; j <= pl.lastS; j++ {
		if _, ok := version(es[j], pl.stable); ok && !pl.done.has(es[j]) {
			if len(rows) == 0 || j > rows[len(rows)-1] {
				rows = append(rows, j)
			}
			break
		}
	}
	return Next{Kind: Ask, Why: why, Candidates: pl.steps(rows)}
}

// steps chooses one version per row, among the preferred ones if any: stable source, latest fill source, first sequence source, then the row's first version.
func (pl *planner) steps(rows []int) []Step {
	var out []Step
	for _, j := range rows {
		e := pl.s.Entries[j]
		e.Versions = pl.preferred(e)
		v := e.Versions[0]
		for _, m := range []int{pl.stable, pl.fill, pl.s.Members[0]} {
			if r, ok := version(e, m); ok {
				v = r
				break
			}
		}
		out = append(out, Step{Ref: v, Via: pl.via(j, v)})
	}
	return out
}
