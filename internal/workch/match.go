package workch

import (
	"cmp"
	"slices"
)

// anchors 是认定两边对得上要的锚点数：重叠的整话数不少于 min(anchors, 较短一方的整话数)；
// 认定整体偏移、或两边从不同的季开始仍合并，要这么多处副标题一致。
const anchors = 3

// exact 是一行的完整号：组加拆分。
type exact struct {
	group
	part int8
}

// seqIndex 是判断兼容时对序列的索引。
type seqIndex struct {
	unitAt  map[group]int      // 整话（单行本为卷）→ 序列里第一行
	unitEnd map[group]int      // 整话 → 序列里最后一行：进冲突区的章节挂在这后面
	exactAt map[exact]int      // 整话的每一部分 → 序列里第一行
	titled  map[string][]exact // 副标题 → 带它的行
	decimal map[group][]int    // 小数话 → 序列里的行，判断先后时用 sameDecimal 找会并上的那一行
	q       *seq
}

func (q *seq) index() seqIndex {
	x := seqIndex{unitAt: make(map[group]int, len(q.rows)), unitEnd: make(map[group]int, len(q.rows)), exactAt: make(map[exact]int, len(q.rows)), titled: make(map[string][]exact, len(q.rows)), decimal: map[group][]int{}, q: q}
	unit := unitClass(q.scheme)
	for i, r := range q.rows {
		g := r.group()
		if g.class == Decimal {
			x.decimal[g] = append(x.decimal[g], i)
		}
		if g.class != unit {
			continue
		}
		if _, seen := x.unitAt[g]; !seen {
			x.unitAt[g] = i
		}
		x.unitEnd[g] = i
		if _, seen := x.exactAt[exact{g, r.part}]; !seen {
			x.exactAt[exact{g, r.part}] = i
		}
		for _, t := range r.titles {
			x.titled[t] = append(x.titled[t], exact{g, r.part})
		}
	}
	return x
}

// compatible 判断来源 p 能否并进序列 q；能的话给出 p 的号要加上的恒定偏移。
//  1. 方案不同不并；认不出号的来源自成一列。
//  2. 副标题作证：零偏移下有一致的就按零偏移；一处都没有、而某个恒定偏移下有 anchors 处以上一致且不交叉，
//     认定整体偏移。副标题不一致不算反证（各家译法不同）。
//  3. 两边从不同的季开始（作品名写了第二季、或章节从 S2 开始），要 anchors 处副标题一致才并。
//  4. 重叠的整话不到 min(anchors, 较短一方的整话数)（至少 1）不并：没有锚就不知道往哪插。
//  5. 重叠的整话在两边先后不一致（交叉）不并。
func (q *seq) compatible(p *profile) (Num, bool) {
	if q.scheme == Opaque || q.scheme != p.scheme {
		return 0, false
	}
	x := q.index()
	var k Num
	if x.agreements(p, 0) == 0 {
		if off, n := x.offset(p); n >= anchors {
			if _, crossed := x.overlap(p, off); !crossed {
				k = off
			}
		}
	}
	if q.season != p.season && x.agreements(p, k) < anchors {
		return 0, false
	}
	n, crossed := x.overlap(p, k)
	return k, !crossed && n >= max(1, min(anchors, len(x.unitAt), len(p.unitAt)))
}

// agreements 数 p 里有几个整话按偏移 k 对上序列里副标题一致的一行。按整话数：一话拆成几部分、
// 每部分副标题都一样，也只是一处证据。
func (x seqIndex) agreements(p *profile, k Num) int {
	agreed := map[group]bool{}
	unit := unitClass(p.scheme)
	for _, l := range p.locals {
		if l.class != unit {
			continue
		}
		want := exact{l.group.shift(k), l.part}
		if slices.ContainsFunc(l.titles, func(t string) bool { return slices.Contains(x.titled[t], want) }) {
			agreed[l.group] = true
		}
	}
	return len(agreed)
}

// offset 找副标题一致的整话最多的非零偏移；并列最多的不认。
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

// overlap 数两边都有的整话，并看它们在来源里的先后与在序列里是否一致。先后按整话比，
// 也按会并上的每一行比（整话的每一部分、副标题一致的小数话）：「Part 2」排在「Part 1」前面、
// 1.5 话排到第 2 话后面的来源同样算交叉。
func (x seqIndex) overlap(p *profile, k Num) (n int, crossed bool) {
	var units, parts []pair
	overlapped := map[group]bool{}
	unit := unitClass(p.scheme)
	for s, l := range p.locals {
		g := l.group.shift(k)
		switch l.class {
		case unit:
			// 整话的每一部分都按整话比：「5上、6上、5下」里的 5下 排在 6 之后，同样算交叉
			if q, ok := x.unitAt[g]; ok {
				units = append(units, pair{s, q, x.unitEnd[g]})
				overlapped[g] = true
			}
			if q, ok := x.exactAt[exact{g, l.part}]; ok {
				parts = append(parts, pair{s, q, q})
			}
		case Decimal:
			// 会并上的小数话也要先后一致，只是不算进重叠的整话数
			if q, ok := x.q.sameDecimal(x.decimal[g], l); ok {
				parts = append(parts, pair{s, q, q})
			}
		}
	}
	return len(overlapped), crosses(units) || crosses(parts)
}

// pair 是同一章节在来源里的位置 s 与在序列里占的行 q…end。整话按它在序列里的第一行到最后一行算：
// 自己排乱的来源（「10上、11、10下」）让第 10 话跨过第 11 话，另一来源的第 10 话会挂到第 11 话后面。
type pair struct{ s, q, end int }

// crosses 说按来源里的先后排，序列里是否有往回走的：后一个的第一行早于前一个的最后一行。
// 同一整话的几部分对着同一段行，不算。
func crosses(ps []pair) bool {
	slices.SortFunc(ps, func(a, b pair) int { return cmp.Compare(a.s, b.s) })
	for i := 1; i < len(ps); i++ {
		a, b := ps[i-1], ps[i]
		if a.q != b.q && b.q <= a.end {
			return true
		}
	}
	return false
}

// how 是来源里一个逻辑章节并进序列的方式。
type how uint8

const (
	free   how = iota // 另起一行，按位置插进空档
	join              // 并进已有的一行
	attach            // 进冲突区：在 at 那行后面另起几行
)

type act struct {
	how    how
	at     int // join、attach 的那一行
	region int // attach 进的冲突区
}

// merge 把来源 p（号已加偏移 k）逐话并进序列。合并不传递：只和已成形的序列比。
//   - 常规话与拆分：同一整话两边拆法一样（都是整话，或都拆成同样几部分）就逐部分合并；拆法不同
//     （整话对上 10上 / 10下）或任一边本就拿不准，整组标成同一个冲突区，谁也不并。
//   - 小数话：号相同且副标题一致才并，否则各自一行。
//   - 番外、序章、认不出的：从不合并，按位置插入。
func (q *seq) merge(p *profile, k Num) {
	q.members = append(q.members, p.manga)
	locals := slices.Clone(p.locals)
	for i := range locals {
		locals[i].group = locals[i].group.shift(k)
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
	q.rows = q.place(locals, acts)
}

// conflicts 说这一整话两边拆法不同，或已经在冲突区里，或来源自己就有拿不准的重复。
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

// toRegion 把这几行标进同一个冲突区（已有的沿用），返回冲突区号。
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

// sameDecimal 找号相同、副标题一致的小数话。
func (q *seq) sameDecimal(rs []int, l local) (int, bool) {
	if l.match == Ambiguous {
		return 0, false
	}
	for _, r := range rs {
		row := q.rows[r]
		if row.region == 0 && slices.ContainsFunc(l.titles, func(t string) bool { return slices.Contains(row.titles, t) }) {
			return r, true
		}
	}
	return 0, false
}
