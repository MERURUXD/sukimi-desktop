package workch

import (
	"cmp"
	"slices"
)

// Source 是一个成员来源的章节。
type Source struct {
	Manga int
	// Title 是作品名：章节名以它开头时先剥掉；写了第几季的，另作结构依据（见 profile.season）
	Title    string
	Chapters []Chapter // 来源顺序，从旧到新
}

// Chapter 是一话的输入。只收名字与扫描组：服务端话号会插值，页数、发布时间与抓取时间都不作证据。
type Chapter struct {
	ID        int
	Name      string
	Scanlator string
}

// Ref 是一个实际版本。页码、书签、下载、历史都按它走，统一视图只是投影。
type Ref struct{ Manga, Chapter int }

// MatchKind 是一行的合并结果。界面只在 Same 时聚合各版本的状态。
type MatchKind uint8

const (
	// Single 是只有一个版本。
	Single MatchKind = iota
	// Same 是几个版本可靠地是同一话。
	Same
	// Ambiguous 是冲突区里的一个版本：认不准它和相邻几行是否同一话，不聚合。
	Ambiguous
)

// Key 是一行的逻辑身份，在一条序列里唯一。靠号认身份的行（没进冲突区的整话、拆分、卷）只填号，
// 重新统一后仍是同一个键；其余的（小数话、番外、序章、认不出的、冲突区里的）另带 Ref，取第一个版本。
// 不同序列的号互不相干，两条序列可能有相同的键。
type Key struct {
	Kind   Kind
	Season int16 // 按季（卷）重新编号的序列里的季、卷；没参与重新编号的为 0
	Volume int16
	Num    Num  // 偏移按序列里第一个来源的号算
	Part   int8 // 0 为整话；只有「下 / 后篇」、前面的部分没出现时是 127，不与写明序号的部分相等
	Ref    Ref
}

// Entry 是统一序列里的一行。
type Entry struct {
	Key   Key
	Match MatchKind
	// Versions 是这一行的每个实际版本，按来源并入的先后（首选来源在前）、再按来源里的顺序。
	// Ambiguous 与 Single 只有一个版本，Same 至少两个
	Versions []Ref
	// Conflict 是冲突区编号，自上而下从 1 起；0 为不在冲突区。同一冲突区的行一般相邻
	Conflict int
}

// Sequence 是一串逻辑章节，按阅读顺序。
type Sequence struct {
	Members []int // 参与这条序列的作品，按并入先后
	Scheme  Scheme
	Entries []Entry
	index   map[Ref]int
}

// Unified 是一部作品统一后的章节。
type Unified struct {
	// Sequences 的第一条含首选来源（首选没载入或没有章节时，是并入顺序里的第一个来源）；
	// 其余每条是并不进前面任何一条的来源（结构不兼容、重叠不够或先后交叉）
	Sequences []Sequence
	Partial   bool // 有成员没载入
}

// Unify 把各来源的章节并成统一序列。来源按首选在前、再按认出的整话数从多到少、再按作品号依次并入，
// 结果与 sources 的顺序无关。missing 是没载入的成员：只让 Partial 为真，不影响别的来源怎么并。
// 没有章节的来源不成序列。
func Unify(primary int, sources []Source, missing []int) Unified {
	ps := make([]*profile, 0, len(sources))
	for _, s := range sources {
		if len(s.Chapters) > 0 {
			ps = append(ps, profileOf(s))
		}
	}
	slices.SortFunc(ps, func(a, b *profile) int {
		if (a.manga == primary) != (b.manga == primary) {
			if a.manga == primary {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(len(b.unitAt), len(a.unitAt)); c != 0 {
			return c
		}
		return cmp.Compare(a.manga, b.manga)
	})

	var seqs []*seq
next:
	for _, p := range ps {
		for i, q := range seqs {
			if k, ok := q.compatible(p); ok {
				if c := q.tryMerge(p, k); c != nil {
					seqs[i] = c
					continue next
				}
			}
		}
		q := &seq{scheme: p.scheme, season: p.season}
		q.merge(p, 0)
		seqs = append(seqs, q)
	}

	u := Unified{Partial: len(missing) > 0}
	for _, q := range seqs {
		u.Sequences = append(u.Sequences, q.sequence())
	}
	return u
}

// IndexOf 是含这个版本的那一行，没有为 -1。
func (s Sequence) IndexOf(r Ref) int {
	if i, ok := s.index[r]; ok {
		return i
	}
	return -1
}

// Count 是头部的计数：units 是几话（单行本序列为几卷），同一话的拆分、冲突区里同号的几行都算一话；
// other 是其余的行（小数话、番外、序章、认不出的）。
func (s Sequence) Count() (units, other int) {
	unit := unitClass(s.Scheme)
	seen := map[group]bool{}
	for _, e := range s.Entries {
		g := group{class: classOf(e.Key.Kind), ctx: scope{e.Key.Season, e.Key.Volume}, num: e.Key.Num}
		if g.class != unit {
			other++
			continue
		}
		if !seen[g] {
			seen[g] = true
			units++
		}
	}
	return units, other
}

// Coverage 是一个来源在一条序列里的覆盖情况，界面用它说这个来源比合并后少几话。
// 数的单位同 Count：整话（单行本序列为卷），番外、小数话这些不算。
type Coverage struct {
	// In 说这个来源在这条序列里：没有章节的、结构不兼容另成一列的为假。
	In bool
	// Units 是序列里可靠认号的话数，Has 是其中这个来源有的。
	Units, Has int
	// Unsure 说序列里有拿不准是不是同一话的（冲突区）：那几话两边都不数，所以 Units 不是全部。
	Unsure bool
	Scheme Scheme
}

// Missing 是这个来源缺的话数。
func (c Coverage) Missing() int { return c.Units - c.Has }

// CoverageOf 是 manga 相对主序列的覆盖情况。冲突区里的话不算覆盖也不算缺（只让 Unsure 为真）：
// 认不准是不是同一话时，数出来的「缺几话」两个方向都可能是错的。
func (u Unified) CoverageOf(manga int) Coverage {
	if len(u.Sequences) == 0 {
		return Coverage{}
	}
	s := u.Sequences[0]
	if !slices.Contains(s.Members, manga) {
		return Coverage{}
	}
	c := Coverage{In: true, Scheme: s.Scheme}
	unit := unitClass(s.Scheme)
	has, unsure := map[group]bool{}, map[group]bool{}
	for _, e := range s.Entries {
		g := group{class: classOf(e.Key.Kind), ctx: scope{e.Key.Season, e.Key.Volume}, num: e.Key.Num}
		if g.class != unit {
			continue
		}
		if e.Match == Ambiguous || e.Conflict != 0 {
			unsure[g] = true
			continue
		}
		has[g] = has[g] || slices.ContainsFunc(e.Versions, func(r Ref) bool { return r.Manga == manga })
	}
	c.Unsure = len(unsure) > 0
	for g, ok := range has {
		if unsure[g] {
			continue
		}
		c.Units++
		if ok {
			c.Has++
		}
	}
	return c
}

// seq 是合并中的序列。
type seq struct {
	members []int
	scheme  Scheme
	season  int16 // 第一个来源的，见 profile.season
	rows    []*row
	regions int // 已用的冲突区号
}

type row struct {
	kind     Kind
	ctx      scope
	num      Num
	part     int8
	match    MatchKind
	region   int
	versions []Ref
	titles   []string // 各版本能作证据的副标题
}

func (r *row) group() group { return group{class: classOf(r.kind), ctx: r.ctx, num: r.num} }

func (r *row) key() Key {
	k := Key{Kind: r.kind}
	if r.group().class != Unknown {
		k.Season, k.Volume, k.Num, k.Part = r.ctx.season, r.ctx.volume, r.num, r.part
	}
	if r.region != 0 || r.kind != Regular && r.kind != Part && r.kind != Volume {
		k.Ref = r.versions[0]
	}
	return k
}

// pos 是有号的行在空档里排先后用的。
type pos struct {
	ctx  scope
	num  Num
	part int8
}

func (a pos) cmp(b pos) int {
	return cmp.Or(a.ctx.cmp(b.ctx), cmp.Compare(a.num, b.num), cmp.Compare(a.part, b.part))
}

// place 按各逻辑章节的去向排出新的行序。序列以已有的行为骨架：来源里并上的章节是锚（在序列里的位置
// 随来源顺序递增的才算），没并上的挂到来源里前一个锚之后、下一个锚之前的空档。
func (q *seq) place(locals []local, acts []act) []*row {
	n := len(q.rows)
	anchor := make([]bool, n)
	after := make([][]int, n) // 进冲突区、挂在某行后面的逻辑章节
	gaps := map[int][]int{}   // 锚所在的行（-1 为开头）→ 落在它后面空档里的逻辑章节
	last := -1
	// 挂在同一行后面的两部分之间夹着没并上的章节（「10 Part 1、番外、10 Part 2」）时，把它们一起挂上，
	// 不让夹在中间的章节落到后一部分之后：since 是最近一次挂到 last 行时 gaps[last] 的长度，没有为 -1
	since := -1
	for i, a := range acts {
		switch a.how {
		case free:
			gaps[last] = append(gaps[last], i)
			continue
		case join:
			r := q.rows[a.at]
			r.versions = append(r.versions, refs(locals[i].chs)...)
			r.titles = append(r.titles, locals[i].titles...)
			r.match = Same
		case attach:
			if a.at == last && since >= 0 {
				after[last] = append(after[last], gaps[last][since:]...)
				gaps[last] = gaps[last][:since]
			}
			after[a.at] = append(after[a.at], i)
		}
		since = -1
		if a.how == attach && a.at >= last {
			since = len(gaps[a.at])
		}
		if a.at > last {
			anchor[a.at] = true
			last = a.at
		}
	}

	out := make([]*row, 0, n+len(locals))
	emitRow := func(r int) {
		out = append(out, q.rows[r])
		for _, i := range after[r] {
			out = append(out, q.newRows(locals[i], acts[i].region)...)
		}
	}
	emitLocal := func(i int) { out = append(out, q.newRows(locals[i], 0)...) }
	prev := -1
	for r := 0; r <= n; r++ {
		if r < n && !anchor[r] {
			continue
		}
		gap := gaps[prev]
		interleave(r-prev-1, len(gap),
			func(i int) (pos, bool) { return q.rows[prev+1+i].pos() },
			func(j int) (pos, bool) { return locals[gap[j]].pos() },
			func(i int) { emitRow(prev + 1 + i) },
			func(j int) { emitLocal(gap[j]) })
		if r < n {
			emitRow(r)
		}
		prev = r
	}
	return splitRegions(out)
}

func (r *row) pos() (pos, bool) {
	return pos{r.ctx, r.num, r.part}, r.group().class != Unknown
}

func (l local) pos() (pos, bool) {
	return pos{l.ctx, l.num, l.part}, l.class != Unknown
}

// interleave 把同一空档里原有的 g 行与新来的 n 个章节交错排出：有号的按号排（同号原有的在前），
// 没号的跟着各自那边前面最近的一条；两边各自的先后不变。
func interleave(g, n int, gPos, nPos func(int) (pos, bool), emitG, emitN func(int)) {
	// unnumbered 从 k 起排出没号的，停在下一个有号的
	unnumbered := func(k, end int, at func(int) (pos, bool), emit func(int)) int {
		for ; k < end; k++ {
			if _, ok := at(k); ok {
				break
			}
			emit(k)
		}
		return k
	}
	i := unnumbered(0, g, gPos, emitG)
	j := unnumbered(0, n, nPos, emitN)
	for i < g || j < n {
		takeG := j == n
		if i < g && j < n {
			gp, _ := gPos(i)
			np, _ := nPos(j)
			takeG = gp.cmp(np) <= 0
		}
		if takeG {
			emitG(i)
			i = unnumbered(i+1, g, gPos, emitG)
		} else {
			emitN(j)
			j = unnumbered(j+1, n, nPos, emitN)
		}
	}
}

// newRows 是一个没并上的逻辑章节另起的行。冲突区（进已有的，或自己有拿不准的重复）里每个版本各占一行。
func (q *seq) newRows(l local, region int) []*row {
	base := row{kind: l.kind(), ctx: l.ctx, num: l.num, part: l.part, titles: l.titles}
	if region == 0 && l.match != Ambiguous {
		r := base
		r.match, r.versions = l.match, refs(l.chs)
		return []*row{&r}
	}
	if region == 0 {
		q.regions++
		region = q.regions
	}
	rows := make([]*row, len(l.chs))
	for i, c := range l.chs {
		r := base
		r.match, r.region, r.versions = Ambiguous, region, []Ref{c.ref}
		rows[i] = &r
	}
	return rows
}

// splitRegions 把刚进冲突区、原先合并着的行拆成每个版本一行。
func splitRegions(rows []*row) []*row {
	if !slices.ContainsFunc(rows, func(r *row) bool { return r.region != 0 && len(r.versions) > 1 }) {
		return rows
	}
	out := make([]*row, 0, len(rows))
	for _, r := range rows {
		if r.region == 0 || len(r.versions) == 1 {
			out = append(out, r)
			continue
		}
		for _, v := range r.versions {
			c := *r
			c.versions = []Ref{v}
			out = append(out, &c)
		}
	}
	return out
}

func refs(chs []chapter) []Ref {
	out := make([]Ref, len(chs))
	for i, c := range chs {
		out[i] = c.ref
	}
	return out
}

// sequence 定稿：冲突区按自上而下重新编号。
func (q *seq) sequence() Sequence {
	s := Sequence{Members: q.members, Scheme: q.scheme, Entries: make([]Entry, len(q.rows)), index: map[Ref]int{}}
	ids := map[int]int{}
	for i, r := range q.rows {
		e := Entry{Key: r.key(), Match: r.match, Versions: r.versions}
		if r.region != 0 {
			if _, ok := ids[r.region]; !ok {
				ids[r.region] = len(ids) + 1
			}
			e.Conflict = ids[r.region]
		}
		s.Entries[i] = e
		for _, v := range r.versions {
			s.index[v] = i
		}
	}
	return s
}
