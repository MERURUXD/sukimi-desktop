package workch

import "slices"

// Via 是路径上的一步怎么来的，进入时据此定稳定来源。
type Via uint8

const (
	// User 是用户打开或选定的：会话开头、换版本、选其他章节。它的来源成为稳定来源。
	User Via = iota
	// Continue 是稳定来源里接着的一话，补章之后回到稳定来源也是它。
	Continue
	// Fill 是稳定来源缺这一话、后面还有，临时从别的来源补；稳定来源不变。
	Fill
	// Switch 是稳定来源后面没有了，换到这一话的来源，以它为稳定来源。
	Switch
)

// Step 是路径上的一步，由 PlanNext、PlanPrev 给出；阅读器进入后交给 Path.Enter。
type Step struct {
	Ref  Ref
	Via  Via
	back bool // PlanPrev 在路径开头往前给的：进入时接在最前面
}

// NextKind 是下一话的四种结果，阅读器照做。
type NextKind uint8

const (
	// End 是没有可靠的下一话：停下，不猜。
	End NextKind = iota
	// Go 是同一来源接着读。
	Go
	// GoNotice 是换了来源（补章、补完回到稳定来源、换源）：照走，轻提示。
	GoNotice
	// Ask 是拿不准：停下，给候选由用户选。
	Ask
)

// Why 是停下来问的原因。
type Why uint8

const (
	// Conflict 是下一行在冲突区里，又不是当前来源接着的那一行：认不准几个来源的这几行是不是同一段内容。
	Conflict Why = iota + 1
	// Boundary 是稳定来源缺下一话、补章的边界却不可靠：要补的不是认得出号的整话，往前到上一条整话之间
	// 还有没经过的或认不出的章节，或者稳定来源不在这条序列里（没载入、重新统一后分了出去），不知道它后面还有什么。
	Boundary
	// Choice 是缺的这一话有几个来源一样合适，没有理由替用户挑。
	Choice
)

// Next 是 PlanNext 的结果。
type Next struct {
	Kind NextKind
	Step Step // Go、GoNotice 要进入的
	From int  // GoNotice 换之前的来源，换到的是 Step.Ref.Manga
	Why  Why  // Ask
	// Candidates 是 Ask 的候选，按阅读顺序：当前之后到下一条认得出号的整话为止没经过的每一行，再加上稳定来源
	// 接着的那一话；Choice 时是几个来源的同一话。Via 说明选了它稳定来源会怎样
	Candidates []Step
	// Extras 是当前与下一步之间别的来源独有的番外、序章：不自动进入（可能是重复内容），也不静默略过，
	// 换话时提示，点了照常 Enter
	Extras []Step
}

// Path 是一次阅读会话实际走过的路，按阅读顺序；统一序列只是展示，换话按它走。阅读器持有它的值，
// 变换都返回新的 Path、不改原来的。它不看已读历史：读过的照样能再读，本次会话经过的才不再自动进入。
type Path struct {
	steps []node
	skips []mark // 用户说内容重复而跳过的：截断路径、重新开始后仍算经过
}

// node 是路径上的一步与进入时记下的。
type node struct {
	Step
	stable int // 进入这一步之后的稳定来源
	mark   mark
	was    []Ref // 重新取章节后换掉的旧 ID：阅读器可能还拿着其中任何一个来问
}

// mark 是经过的一条逻辑章节。重新统一后版本可能换了 ID、并进别的行，所以既按版本认、也按键认；
// 键的号按序列里第一个来源编，只在第一个来源相同的序列里比。
type mark struct {
	base int
	key  Key
	refs []Ref // 进入时这一行的各版本，第一个是实际进入的
}

// Start 从 at 开始一次会话。
func Start(u Unified, at Ref) Path { return Path{}.Restart(u, at) }

// Restart 从 at 重新开始路径（选其他章节）：走过的作废，跳过的仍不自动进入。
func (p Path) Restart(u Unified, at Ref) Path {
	return Path{steps: []node{{Step: Step{Ref: at, Via: User}, stable: at.Manga, mark: markOf(u, at)}}, skips: p.skips}
}

// Steps 是走过的各步，按阅读顺序。
func (p Path) Steps() []Step {
	out := make([]Step, len(p.steps))
	for i, n := range p.steps {
		out[i] = n.Step
	}
	return out
}

// Stable 是当前的稳定来源，空路径为 0。
func (p Path) Stable() int {
	if len(p.steps) == 0 {
		return 0
	}
	return p.steps[len(p.steps)-1].stable
}

// index 是 r 在路径上的位置。也认这一步用过的旧 ID（was）：重新取章节后路径上换成了新 ID，
// 阅读器拿此前任何一个 ID 问照样找得到。
func (p Path) index(r Ref) int {
	return slices.IndexFunc(p.steps, func(n node) bool { return n.Ref == r || slices.Contains(n.was, r) })
}

// current 把路径对上 u：ID 已不在 u 里的步换成同一行里同一来源现在的版本（按经过记录找回那一行），
// 往回、往前重放时才不会给出已经没有的章节；找不回的照旧。换完后两步成了同一话的（重新统一把两行并成
// 一行），并进前面那一步，后面那一步用过的 ID 与经过记录都归它：路径上永远不会有两步是同一话。
func (p Path) current(u Unified) Path {
	if !slices.ContainsFunc(p.steps, func(n node) bool { s, _ := lookup(u, n.Ref); return s == nil }) {
		return p
	}
	steps := make([]node, 0, len(p.steps))
	at := make(map[Ref]int, len(p.steps)) // 已排好的步现在的 ID → 位置
	for _, n := range p.steps {
		if s, _ := lookup(u, n.Ref); s == nil {
			if s, j := locate(u, n.mark); s != nil {
				if v, ok := version(s.Entries[j], n.Ref.Manga); ok {
					n.was = append(slices.Clone(n.was), n.Ref)
					// 新 ID 也记进经过：之后序列的第一个来源变了、按键找不回时，还能按它找到这一行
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

// Enter 记下阅读器进入了 s（PlanNext、PlanPrev 给的一步，或 Ask 的候选、Extras 里的一条）。已在路径上的
// 只是来回翻，路径不变；PlanPrev 在开头往前给的接在最前面；其余接在最后。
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

// Detour 是从路径末尾的 at 回头进入排在它前面的 s（Extras 里的番外、序章：刚进 at 时提示的就排在它前面）。
// at 还没读完，从路径上拿掉，读完 s 再规划时还会给出 at；稳定来源沿用 at 那一步的。s 不在 at 前面、或 at
// 不是路径末尾时同 Enter，返回 false。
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

// Skip 把 r 这一话当作重复内容：本次会话不再自动进入。不标已读、不写历史，r 在路径上的照样能翻回去。
func (p Path) Skip(u Unified, r Ref) Path {
	p = p.current(u)
	if k := p.index(r); k >= 0 {
		r = p.steps[k].Ref // 拿旧 ID 跳过路径上的一话
	}
	return Path{steps: p.steps, skips: append(p.skips[:len(p.skips):len(p.skips)], markOf(u, r))}
}

// SwitchVersion 把路径上的 at 换成同一行（或同一冲突区）的另一个版本 to，以 to 的来源为稳定来源；
// at 之后走过的作废。换掉的那一版也算经过。to 已在 at 之前走过（冲突区里换回先读的那一版）时，路径
// 截回到 to，其间走过的也算经过，路径上不会有两步是同一话。to 不是 at 的另一个版本时不变，返回 false。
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

// BeforeSwitch 找 at 及之前最近一次离开稳定来源（补章、换源、换版本；补完回到稳定来源不算）之前的那一步，
// 路径截到那一步，阅读器回到它。没有这样的一步时返回 false。
func (p Path) BeforeSwitch(u Unified, at Ref) (Path, Step, bool) {
	p = p.current(u)
	for k := p.index(at); k > 0; k-- {
		if n := p.steps[k]; n.Via != Continue && n.Ref.Manga != p.steps[k-1].Ref.Manga {
			return Path{steps: p.steps[:k:k], skips: p.skips}, p.steps[k-1].Step, true
		}
	}
	return p, Step{}, false
}

// PlanNext 是路径上 at 之后的一话：at 后面已经走过的照原样（Go 或 GoNotice）；at 是最后一步时规划：
//  1. 从 at 往后找第一条本次会话没经过的行 L。别的来源独有的番外、序章不当 L，放进 Extras 提示；没有 L 为 End。
//  2. at 在冲突区里、L 也在同一冲突区：L 是当前来源的就接着读，否则 Ask（Conflict）。
//  3. 稳定来源有 L 的版本：接着读它（同源连续，或补章后回到稳定来源）。
//  4. 稳定来源缺 L：L 在冲突区里 Ask（Conflict）；边界不可靠 Ask（Boundary）；否则补章，稳定来源后面还有是
//     Fill，没有了是 Switch。版本按上次补章用的来源、序列的第一个来源（首选）、其余挑，其余不止一个 Ask（Choice）。
//
// 只在 at 所在的序列里走，结构不兼容的序列永远不自动进入。单来源且每行一个版本时就是来源里的下一话。
func PlanNext(u Unified, p Path, at Ref) Next {
	p = p.current(u)
	k := p.index(at)
	switch {
	case k < 0:
		return Next{}
	case k+1 < len(p.steps):
		return move(at, p.steps[k+1].Step, nil)
	}
	pl, ok := p.planner(u)
	if !ok {
		return Next{}
	}
	return pl.next()
}

// PlanPrev 是路径上 at 之前的一话：走过的照原样往回；at 是路径开头时，按开头那一话的来源里的顺序往前。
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
	// 同一来源在一行里有几个版本时取最后一个：版本按来源里的顺序排，它是来源里紧挨着的上一条。
	// 已在路径上的跳过（冲突区里换成过更早的版本时会有），不然往回会在两步之间来回
	for j := i - 1; s != nil && j >= 0; j-- {
		for _, r := range slices.Backward(s.Entries[j].Versions) {
			if r.Manga == first.Ref.Manga && p.index(r) < 0 {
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

// lookup 是含版本 r 的序列与行。
func lookup(u Unified, r Ref) (*Sequence, int) {
	for k := range u.Sequences {
		if i := u.Sequences[k].IndexOf(r); i >= 0 {
			return &u.Sequences[k], i
		}
	}
	return nil, -1
}

// locate 是经过的一行现在的位置：先按版本找；都不在了（重新取章节后换了 ID）再按键找。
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

// version 是这一行里来源 m 的第一个版本。
func version(e Entry, m int) (Ref, bool) {
	if i := slices.IndexFunc(e.Versions, func(r Ref) bool { return r.Manga == m }); i >= 0 {
		return e.Versions[i], true
	}
	return Ref{}, false
}

// passed 是本次会话在一条序列里经过的。
type passed struct {
	refs map[Ref]bool
	keys map[Key]bool // 只收按号认身份的键：带 Ref 的键与版本一一对应，按版本认就够了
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

// planner 是在路径最后一步规划下一话用的。
type planner struct {
	s      *Sequence
	at     int // 最后一步在序列里的行
	cur    Ref
	stable int
	fill   int // 最近一次补章用的来源，没有为 0
	done   passed
	lastS  int // 稳定来源在 at 之后最后一条没经过的行，没有为 -1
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
	// 稳定来源不在这条序列里（没载入、或重新统一后分开了）：不知道它后面还有什么，一律问，
	// 冲突区里沿当前来源接着读也不行，否则会把临时补章的来源当成新的稳定来源
	if !slices.Contains(pl.s.Members, pl.stable) {
		return pl.ask(Boundary)
	}
	if e.Match == Ambiguous && e.Conflict == es[pl.at].Conflict {
		if v, ok := version(e, pl.cur.Manga); ok {
			return move(pl.cur, Step{Ref: v, Via: pl.via(l, v)}, pl.steps(extras))
		}
		return pl.ask(Conflict)
	}
	if v, ok := version(e, pl.stable); ok {
		return move(pl.cur, Step{Ref: v, Via: Continue}, pl.steps(extras))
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

// aside 是别的来源独有的番外、序章：自动读进去可能是重复内容，只提示。
func (pl *planner) aside(e Entry) bool {
	_, mine := version(e, pl.stable)
	return (e.Key.Kind == Special || e.Key.Kind == Prologue) && !mine
}

// unit 是认得出号的整话（单行本序列为卷），且不在冲突区：补章的两头只认它。上 / 下这类拆开的部分不算，
// 补进来可能只读了半话。
func (pl *planner) unit(e Entry) bool {
	return e.Match != Ambiguous && e.Key.Kind == unitClass(pl.s.Scheme)
}

// solid 说从别的来源补 l 这一话的边界可靠：l 是整话，往前到最近一条整话（锚）之间都已经过，
// 且没有认不出的章节（它可能就是稳定来源里写法认不出的这一话）。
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

// prefer 是稳定来源缺这一话时可从哪些来源补：上次补章用的、序列的第一个来源（首选），都没有就是其余全部。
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

// via 是从别的来源进入 j 这一行的版本 v 对稳定来源意味着什么。
func (pl *planner) via(j int, v Ref) Via {
	switch {
	case v.Manga == pl.stable:
		return Continue
	case pl.lastS > j:
		return Fill
	}
	return Switch
}

// ask 停下来给候选：当前之后没经过的每一行，到第一条整话为止；稳定来源接着的那一话更靠后时也列上。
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

// steps 是这几行各自的代表版本：稳定来源的、上次补章用的、首选的，都没有取第一个。
func (pl *planner) steps(rows []int) []Step {
	var out []Step
	for _, j := range rows {
		e := pl.s.Entries[j]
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
