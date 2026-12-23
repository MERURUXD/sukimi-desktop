package workch

import (
	"slices"
	"sort"
)

// anchors is the number of distinct units with agreeing subtitles needed to infer an offset or align
// different starting seasons. The required overlap is capped by the smaller unit count.
const anchors = 3

// exact pairs a numbered group with its part for subtitle matching.
type exact struct {
	group
	part int8
}

type seqIndex struct {
	unitAt map[group]int      // Numbered unit (chapter or volume) to its first row.
	titled map[string][]exact // Subtitle to the numbered rows that carry it.
}

func (q *seq) index() seqIndex {
	x := seqIndex{unitAt: make(map[group]int, len(q.rows)), titled: make(map[string][]exact, len(q.rows))}
	unit := unitClass(q.scheme)
	for i, r := range q.rows {
		g := r.group()
		if g.class != unit {
			continue
		}
		if _, seen := x.unitAt[g]; !seen {
			x.unitAt[g] = i
		}
		for _, t := range r.titles {
			x.titled[t] = append(x.titled[t], exact{g, r.part})
		}
	}
	return x
}

// compatible finds a numbering alignment for trying to merge p into q; k is added to p's numbers.
//  1. Reject different numbering schemes and any opaque source.
//  2. Any subtitle agreement at zero keeps zero. Otherwise, adopt a unique best
//     nonzero offset with at least anchors agreements. Different translations are not contradictory evidence.
//  3. Require at least anchors agreements at the chosen offset if the sources start in different seasons.
//  4. Require at least max(1, min(anchors, units in q, units in p)) shared units. Failing that, apply the same test to units
//     and fractional chapters together, so that a source numbered 1.1, 1.2, 2.1, ... can still align.
//
// Check ordering during a trial merge (see settle and tryMerge): splits, fractional numbers,
// and conflict regions can affect the actual row positions.
func (q *seq) compatible(p *profile) (Num, bool) {
	if q.scheme == Opaque || q.scheme != p.scheme {
		return 0, false
	}
	x := q.index()
	var k Num
	if x.agreements(p, 0) == 0 {
		if off, n := x.offset(p); n >= anchors {
			k = off
		}
	}
	if q.season != p.season && x.agreements(p, k) < anchors {
		return 0, false
	}
	if x.overlap(p, k) >= max(1, min(anchors, len(x.unitAt), len(p.unitAt))) {
		return k, true
	}
	shared, ours, theirs := q.numbered(p, k)
	return k, shared >= max(1, min(anchors, ours, theirs))
}

// numbered counts distinct units and fractional chapters in q and p, and those they share at offset k.
func (q *seq) numbered(p *profile, k Num) (shared, ours, theirs int) {
	unit := unitClass(q.scheme)
	has := map[group]bool{}
	for _, r := range q.rows {
		if g := r.group(); g.class == unit || g.class == Decimal {
			has[g] = true
		}
	}
	seen := map[group]bool{}
	for _, l := range p.locals {
		if g := l.group.shift(k, p.scheme); (g.class == unit || g.class == Decimal) && !seen[g] {
			seen[g] = true
			if has[g] {
				shared++
			}
		}
	}
	return shared, len(has), len(seen)
}

// agreements counts numbered units in p with a matching subtitle at offset k
// on the same part. Matching multiple parts of one unit still counts once.
func (x seqIndex) agreements(p *profile, k Num) int {
	agreed := map[group]bool{}
	unit := unitClass(p.scheme)
	for _, l := range p.locals {
		if l.class != unit {
			continue
		}
		want := exact{l.group.shift(k, p.scheme), l.part}
		if slices.ContainsFunc(l.titles, func(t string) bool { return slices.Contains(x.titled[t], want) }) {
			agreed[l.group] = true
		}
	}
	return len(agreed)
}

// offset finds the nonzero offset with the most subtitle agreements across distinct units. A tie for first yields no offset.
func (x seqIndex) offset(p *profile) (Num, int) {
	type vote struct {
		k Num
		g group
	}
	tally := map[Num]int{}
	voted := map[vote]bool{}
	unit := unitClass(p.scheme)
	for _, l := range p.locals {
		if l.class != unit {
			continue
		}
		for _, t := range l.titles {
			for _, e := range x.titled[t] {
				if k := e.num - l.num; k != 0 && e.ctx == l.ctx && e.part == l.part && !voted[vote{k, l.group}] {
					voted[vote{k, l.group}] = true
					tally[k]++
				}
			}
		}
	}
	best, most, tie := Num(0), 0, false
	for k, n := range tally {
		switch {
		case n > most:
			best, most, tie = k, n, false
		case n == most:
			tie = true
		}
	}
	if tie {
		return 0, 0
	}
	return best, most
}

// overlap counts the numbered units shared at offset k, ignoring their parts.
func (x seqIndex) overlap(p *profile, k Num) int {
	n := 0
	for g := range p.unitAt {
		if _, ok := x.unitAt[g.shift(k, p.scheme)]; ok {
			n++
		}
	}
	return n
}

// tryMerge merges p into a copy of q and rejects it if p's logical chapters would be reordered, apart from a minority of strays (see settle).
// Existing rows keep their order; check the first version of each incoming logical chapter, in first-occurrence order.
func (q *seq) tryMerge(p *profile, k Num) *seq {
	c := q.clone()
	acts, ok := c.merge(p, k)
	if !ok {
		return nil
	}
	at := make(map[Ref]int, len(c.rows))
	for i, r := range c.rows {
		for _, v := range r.versions {
			at[v] = i
		}
	}
	last := -1
	for j, l := range p.locals {
		if acts[j].stray {
			continue
		}
		i := at[l.chs[0].ref]
		if i < last {
			return nil
		}
		last = i
	}
	return c
}

func (q *seq) clone() *seq {
	c := *q
	c.members = slices.Clone(q.members)
	c.rows = make([]*row, len(q.rows))
	for i, r := range q.rows {
		rc := *r
		rc.versions, rc.titles, rc.names = slices.Clone(r.versions), slices.Clone(r.titles), slices.Clone(r.names)
		c.rows[i] = &rc
	}
	return &c
}

type how uint8

const (
	free   how = iota // Insert new rows into a gap.
	join              // Add versions to an existing row.
	attach            // Add separate rows after at in a conflict region.
)

type act struct {
	how    how
	at     int  // Existing row for join or attach.
	region int  // Conflict region for attach, or for a stray left free.
	stray  bool // Out of order with the rest of its source; see settle.
}

// merge applies k where the numbering scheme permits, matching each incoming group against the existing sequence.
//   - For whole chapters, parts, and volumes, merge matching parts when the part layouts agree.
//     Different layouts (e.g. a whole chapter vs. 10上 / 10下) or existing ambiguity put the entire group in conflict.
//   - Fractional chapters merge only when their number and name agree and the rows are not ambiguous.
//   - Specials, prologues, and unrecognized chapters are placed without merging.
//
// It returns the action for each of p.locals, or false, leaving the rows unplaced, if the two orders disagree too much.
func (q *seq) merge(p *profile, k Num) ([]act, bool) {
	q.members = append(q.members, p.manga)
	locals := slices.Clone(p.locals)
	for i := range locals {
		locals[i].group = locals[i].group.shift(k, p.scheme)
	}
	rowsOf := make(map[group][]int, len(q.rows))
	for i, r := range q.rows {
		if g := r.group(); g.class != Unknown {
			rowsOf[g] = append(rowsOf[g], i)
		}
	}
	localsOf := make(map[group][]int, len(locals))
	var order []group
	for i, l := range locals {
		if l.class == Unknown {
			continue
		}
		if _, seen := localsOf[l.group]; !seen {
			order = append(order, l.group)
		}
		localsOf[l.group] = append(localsOf[l.group], i)
	}

	acts := make([]act, len(locals))
	for _, g := range order {
		rs, ls := rowsOf[g], localsOf[g]
		switch {
		case len(rs) == 0:
		case g.class == Decimal:
			for _, i := range ls {
				if r, ok := q.sameDecimal(rs, locals[i]); ok {
					acts[i] = act{how: join, at: r}
				}
			}
		case q.conflicts(rs, ls, locals):
			id := q.toRegion(rs)
			for _, i := range ls {
				acts[i] = act{how: attach, at: rs[len(rs)-1], region: id}
			}
		default:
			for _, i := range ls {
				r := slices.IndexFunc(rs, func(r int) bool { return q.rows[r].part == locals[i].part })
				acts[i] = act{how: join, at: rs[r]}
			}
		}
	}
	if !q.settle(locals, acts, rowsOf, localsOf, k) {
		return nil, false
	}
	q.rows = q.place(locals, acts)
	return acts, true
}

// settle handles matches that run against q's order. Sources often list a few chapters or volumes out of place, which says
// nothing about the rest, so mark those as strays instead of rejecting the source. The matches must mostly agree on order,
// and an inferred offset k needs full agreement because it is weaker evidence than equal numbers.
//   - A stray with the same name as its counterpart still joins it, taking the existing row's position.
//   - Otherwise the number may mean something else. Leave the stray in its own source's position, in conflict with its counterpart.
func (q *seq) settle(locals []local, acts []act, rowsOf, localsOf map[group][]int, k Num) bool {
	var placed []int
	for i, a := range acts {
		if a.how != free {
			placed = append(placed, i)
		}
	}
	strays := outOfOrder(placed, func(i int) int { return acts[i].at })
	if len(strays) == 0 {
		return true
	}
	if k != 0 || 2*len(strays) >= len(placed) {
		return false
	}
	for _, i := range strays {
		acts[i].stray = true
	}
	for _, i := range strays {
		a, g := acts[i], locals[i].group
		if a.how != join || sharesName(q.rows[a.at], locals[i]) {
			continue
		}
		id := q.toRegion(rowsOf[g])
		for _, j := range localsOf[g] {
			if acts[j].stray {
				acts[j] = act{how: free, region: id, stray: true}
			} else {
				acts[j].how, acts[j].region = attach, id
			}
		}
	}
	return true
}

// outOfOrder returns the items outside a longest non-decreasing subsequence of at, in their original order.
func outOfOrder[T any](items []T, at func(T) int) []T {
	if slices.IsSortedFunc(items, func(a, b T) int { return at(a) - at(b) }) {
		return nil
	}
	tails := make([]int, 0, len(items)) // Position in items of the smallest tail for each subsequence length.
	prev := make([]int, len(items))
	for i, it := range items {
		n := sort.Search(len(tails), func(n int) bool { return at(items[tails[n]]) > at(it) })
		prev[i] = -1
		if n > 0 {
			prev[i] = tails[n-1]
		}
		if n == len(tails) {
			tails = append(tails, i)
		} else {
			tails[n] = i
		}
	}
	kept := make([]bool, len(items))
	for i := tails[len(tails)-1]; i >= 0; i = prev[i] {
		kept[i] = true
	}
	var out []T
	for i, it := range items {
		if !kept[i] {
			out = append(out, it)
		}
	}
	return out
}

// sharesName reports whether some version of r and l have the same name apart from the number, including no name at all.
func sharesName(r *row, l local) bool {
	return slices.ContainsFunc(l.names, func(t string) bool { return slices.Contains(r.names, t) })
}

// conflicts reports a difference in part layouts, an existing conflict, or ambiguity within the incoming source.
func (q *seq) conflicts(rs, ls []int, locals []local) bool {
	var qp, sp []int8
	for _, r := range rs {
		if q.rows[r].region != 0 {
			return true
		}
		qp = append(qp, q.rows[r].part)
	}
	for _, i := range ls {
		if locals[i].match == Ambiguous {
			return true
		}
		sp = append(sp, locals[i].part)
	}
	slices.Sort(qp)
	slices.Sort(sp)
	return !slices.Equal(qp, sp)
}

// toRegion marks the given rows as ambiguous, reusing the highest existing region ID or allocating one.
func (q *seq) toRegion(rs []int) int {
	id := 0
	for _, r := range rs {
		id = max(id, q.rows[r].region)
	}
	if id == 0 {
		q.regions++
		id = q.regions
	}
	for _, r := range rs {
		q.rows[r].region, q.rows[r].match = id, Ambiguous
	}
	return id
}

// sameDecimal finds a non-conflicting row with the same name among rows of the same fractional group.
func (q *seq) sameDecimal(rs []int, l local) (int, bool) {
	if l.match == Ambiguous {
		return 0, false
	}
	for _, r := range rs {
		if q.rows[r].region == 0 && sharesName(q.rows[r], l) {
			return r, true
		}
	}
	return 0, false
}
