package app

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// 多来源作品的连续阅读：换话、预取、往回与先后都按会话路径（internal/workch 的 PlanNext、PlanPrev），
// 不按某一部的来源顺序；统一列表只是展示。单来源作品没有路径，换话照来源顺序，同以前。

// route 是一次阅读的会话路径。只在作品有几个来源时有（从作品详情打开，或阅读器自带作品详情），只在本次阅读里有，不存。
// 路径只记读到过的话：预取接在页表里、还没翻到的不算，翻进去时才按规划进入（followRoute）。
type route struct {
	home *detail // 作品详情：各成员的章节与统一结果（work.base）都在它上面
	path workch.Path
	// dupes 是标成重复跳过的话（章节 id）：离开时不按读完写进度
	dupes map[int]bool
}

func ref(s step) workch.Ref { return workch.Ref{Manga: s.d.m.id, Chapter: s.id} }

// unified 是作品此刻的统一结果，与详情的统一列表共用：成员的章节列表没换就不重算。
func (rt *route) unified() workch.Unified {
	rt.home.unify()
	return rt.home.work.base.unified
}

// at 是版本 r 在阅读器里的一话；它那个成员的章节不在手上时为假。
func (rt *route) at(r workch.Ref) (step, bool) {
	md := rt.home.member(r.Manga)
	if md == nil || md.loading || md.indexOf(r.Chapter) < 0 {
		return step{}, false
	}
	return step{md, r.Chapter}, true
}

// has 说 s 已在路径上（读到过）。
func (rt *route) has(s step) bool { return rt.index(s) >= 0 }

func (rt *route) index(s step) int {
	r := ref(s)
	return slices.IndexFunc(rt.path.Steps(), func(st workch.Step) bool { return st.Ref == r })
}

// loading 说还有成员的章节在取：统一结果可能缺了它们的章节，先等，不按缺的猜。
func (rt *route) loading() bool {
	missing, failed := rt.home.membersMissing()
	return rt.home.membersPending(missing, failed) > 0
}

// onwardKind 是从一话往后读的几种打算。
type onwardKind uint8

const (
	onEnd    onwardKind = iota // 没有下一话
	onGo                       // 接着读 to
	onAsk                      // 停下来给候选
	onWait                     // 还有来源的章节在取，取到再说
	onUnsure                   // 没有可靠的下一话，但有来源的章节没取到：后面可能还有
)

// onward 是从一话往后读的打算。
type onward struct {
	kind onwardKind
	to   step
	next workch.Next // 规划器给的：onGo 时进入 next.Step，onAsk 时候选在 next.Candidates
	ask  askKind
}

// wholeNum 是一整话的号差（workch.Num 是千分位定点）。
const wholeNum workch.Num = 1000

// plan 是按路径 p 从 s 往后读的打算。有成员的章节没载入时保守：还在取就等；没取到的，同一来源接着读、
// 话号相连的照读（没载入的来源只可能多出番外或别的版本），换来源或跳了号就问，没有下一话时不说「最后一话」。
func (rt *route) plan(p workch.Path, s step) onward {
	u := rt.unified()
	if u.Partial && rt.loading() {
		return onward{kind: onWait}
	}
	n := workch.PlanNext(u, p, ref(s))
	switch n.Kind {
	case workch.Go, workch.GoNotice:
		to, ok := rt.at(n.Step.Ref)
		if !ok {
			return onward{kind: onWait}
		}
		if u.Partial && (n.Kind == workch.GoNotice || skipsNumber(u, ref(s), n.Step.Ref)) {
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

// skipsNumber 说从 a 接着读 b 跳过了话号：两话都是认得出号的整话，号不相连。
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

// back 是 s 之前的一话：路径上走过的照原样往回，路径开头再往前按开头那一话的来源顺序。
func (rt *route) back(s step) (workch.Step, step, bool) {
	st, ok := workch.PlanPrev(rt.unified(), rt.path, ref(s))
	if !ok {
		return st, step{}, false
	}
	to, ok := rt.at(st.Ref)
	return st, to, ok
}

// ahead 判断从 from 换到 to 是不是往后读：都在路径上按路径的先后，否则按统一序列里的先后，再不然按同一部里的
// 来源顺序；比不出来算往回，不把 from 当成读完。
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

// versions 是 s 这一话的其他版本：同一行的，和同一冲突区里其他行的。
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

// duplicate 说这一话在本次阅读里标成了重复：不写进度（读到的页、读完都不记）。
func (r *reader) duplicate(id int) bool { return r.rt != nil && r.rt.dupes[id] }

// onward 是从 s 往后读的打算：多来源按读到 s 时的路径（routeAt）规划，单来源是同一部里的下一话。这部到头了而作品
// 有几个来源还不清楚（归属在查、没查成，或刚查到有几个、路径还没开始）时不说到头：别的来源可能接得上，同 plan 里没载入的成员。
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

// workHome 是 d 所在的作品详情：从作品详情（统一列表里哪个成员都算）打开阅读器时是它，否则为 nil。
func (a *app) workHome(d *detail) *detail {
	if h := a.detail; h != nil && h.work != nil && h.member(d.m.id) == d {
		return h
	}
	return nil
}

// startRoute 在作品详情比阅读器晚知道有几个来源时，从此刻读的这一话开始一条路径。换话（下一话、上一话）
// 与成员的章节到了（memberLoaded）都先叫它：没有路径时按单来源换话会跳过别的来源补的那一话。
// 成员的章节由开着的作品详情去取（refreshWorkDetail → loadMembers），阅读器自带的那份也一样。
func (a *app) startRoute() {
	r := a.reader
	if r == nil || r.rt != nil || r.home == nil || !r.home.work.multi() || len(r.pages) == 0 {
		return
	}
	r.rt = &route{home: r.home, dupes: map[int]bool{}}
	r.rt.path = workch.Start(r.rt.unified(), ref(r.here()))
	// 此前按单来源预取接上的后几话可能与路径不合（缺的那一话在别的来源）：还没读到的去掉，
	// 由路径重新预取；在途的单来源预取接不上（fetchChapter 按 after 核对）
	k := slices.Index(r.path, r.here())
	r.path = r.path[:k+1]
	r.pages = slices.DeleteFunc(r.pages, func(p page) bool { return p.step > k })
}

// followRoute 在读到页表里的一话时把它记进路径（routeAt），换了来源就在顶栏说。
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

// routeAt 是读到页表里的 s 时的路径。路径只记读到过的话，可页表里还没读到的也要能往后规划：长条窗口高时，
// 最上面一行还在前一话，预取接上的整话已经露在下面、到了底；照读到它时会怎样进入来规划，不当成路径外的一话说到头。
//
// 已在路径上的、不在页表里的照旧。接在后面的，从页表里它之前最近的、路径上有的那一话起，一话话按规划进入；
// 接在前面的（往回翻进上一话）按规划往回进入；规划不认的（预取之后统一结果变了）读者已经读到了，照实记成读者选的。
// n 是按规划往后进入 s 的那一步，换了来源时顶栏据此提示；不是这样进入的为空。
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
		if n = workch.PlanNext(u, p, ref(r.path[i-1])); (n.Kind == workch.Go || n.Kind == workch.GoNotice) && n.Step.Ref == at {
			p = p.Enter(u, n.Step)
			continue
		}
		n = workch.Next{}
		p = p.Enter(u, workch.Step{Ref: at, Via: workch.User})
	}
	return p, n
}

// rerouted 是换话请求到了时要换上的路径与提示。
type rerouted struct {
	path workch.Path
	hint routeHint
	// finish 说离开原来那一话算不算读完。只有读完往后走（「下一话」、读完后在候选里选下一话）才算；
	// 换版本、回头、选别的章节、跳过重复都不算，离开时不按先后补记读完
	finish bool
}

// reroute 换到 to 这一话；页取到、换上时路径才换成 re.path：没取到就还在原来那一话，路径也不变。
func (a *app) reroute(to step, re rerouted) {
	r := a.reader
	if to == r.here() {
		return
	}
	if r.reroute == nil {
		r.reroute = map[step]rerouted{}
	}
	re.hint.at = to
	r.reroute[to] = re
	a.fetchChapter(r, to, joinReplace)
}

// routeHint 是进入一话时顶栏上的提示：换了来源（补章、补完回到原来的来源、换源），其他来源在此有番外。
// 只在读 at 这一话时显示。
type routeHint struct {
	at     step
	from   int // 换来源前的成员，没换为 0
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

// setHint 换上提示；有话要说就亮出顶栏，随后照常收起。
func (a *app) setHint(h routeHint) {
	r := a.reader
	r.hint = h
	if !h.empty() {
		r.barSince = a.now
	}
}

// shownHint 是此刻读的这一话的提示。
func (r *reader) shownHint() routeHint {
	if r.rt == nil || r.hint.at != r.here() {
		return routeHint{}
	}
	return r.hint
}

// stepNext 是「下一话」：接着读规划给的那一话，拿不准就给候选。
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

// stopAt 是往后读读不下去时：问、等或说到头了。past 说是翻过末页停下的（pastEnd），不是按了「下一话」、跳过重复。
func (a *app) stopAt(s step, o onward, past bool) {
	r, m := a.reader, a.messages()
	if len(o.next.Extras) > 0 {
		h := r.shownHint()
		h.at, h.extras = s, o.next.Extras
		a.setHint(h)
	}
	// 长条里没有胶囊：翻过末页停下的由末尾块说；按钮、跳过重复时末尾块不一定在眼前，在顶栏说（同往回、跳话没取到）
	say := func(c crossing, notice string) {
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
		say(crossing{kind: crossLoading, from: s}, m.ReaderRouteLoading())
	case onUnsure:
		say(crossing{kind: crossUnsure, from: s}, m.ReaderRouteUnsure())
	case onEnd:
		r.notice = m.ReaderLastChapter()
	}
}

// stepPrev 是「上一话」：沿路径往回。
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

// pickChapter 是在换话菜单里选了一话：多来源时路径从这一话重新开始（走过的作废，标过重复的仍不自动进入）。
func (a *app) pickChapter(s step) {
	r := a.reader
	if rt := r.rt; rt != nil {
		a.reroute(s, rerouted{path: rt.path.Restart(rt.unified(), ref(s))})
		return
	}
	a.goChapter(s)
}

// askKind 是候选面板问的是什么：前四种是下一话拿不准，后两种是读者从纠错菜单里点开的。
type askKind uint8

const (
	askConflict askKind = iota // 下一行在冲突区里
	askBoundary                // 稳定来源缺下一话，补章的边界不可靠
	askChoice                  // 缺的这一话几个来源一样合适
	askPartial                 // 有来源的章节没取到，换来源或跳号拿不准
	askVersion                 // 换这一话的版本
	askExtras                  // 其他来源在此有的番外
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

// routeAsk 是开着的候选面板。
type routeAsk struct {
	open  bool // 绑在对话框上：点外面、按 Esc 关掉时变假
	kind  askKind
	at    step // 问的时候读的那一话
	from  int  // 缺下一话的稳定来源（边界、几个来源都有时说明用）
	cands []workch.Step
}

func (a *app) askRoute(at step, kind askKind, cands []workch.Step) {
	r := a.reader
	if r.rt == nil || len(cands) == 0 {
		return
	}
	r.ask = &routeAsk{open: true, kind: kind, at: at, from: r.rt.path.Stable(), cands: cands}
}

// pickRoute 是在候选面板里选了一话：换版本时这一话换成它，其余接着读它。
func (a *app) pickRoute(ask *routeAsk, c workch.Step) {
	r := a.reader
	ask.open = false
	if r.ask == ask {
		r.ask = nil
	}
	rt := r.rt
	to, ok := rt.at(c.Ref)
	if !ok {
		return
	}
	u := rt.unified()
	if ask.kind == askExtras {
		// 刚进这一话时提示的番外排在它前面：回头看，这一话不算读完，看完番外还会接着读它
		p, back := rt.path.Detour(u, ref(ask.at), c)
		a.reroute(to, rerouted{path: p, finish: !back})
		return
	}
	if ask.kind == askVersion {
		if p, ok := rt.path.SwitchVersion(u, ref(ask.at), c.Ref); ok {
			a.reroute(to, rerouted{path: p})
		}
		return
	}
	a.reroute(to, rerouted{path: rt.path.Enter(u, c), finish: true})
}

// routeFix 是纠错菜单里的一项。都只改本次阅读的路径，不标已读、不写服务端。
type routeFix uint8

const (
	fixVersion routeFix = iota // 换这一话的版本
	fixSkip                    // 内容重复，跳过这一话
	fixBack                    // 回到换来源之前
	fixPick                    // 选其他章节
	fixExtras                  // 其他来源在此有的番外
)

// routeFixes 是此刻读的这一话能用的纠错。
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

// skipDuplicate 把 s 当作重复内容跳过：本次阅读不再自动进入，离开时不记成读完、读到的页也不写，接着读下一话。
func (a *app) skipDuplicate(s step) {
	r := a.reader
	rt := r.rt
	rt.dupes[s.id] = true
	a.progress().Clear(s.id)
	p := rt.path.Skip(rt.unified(), ref(s))
	o := rt.plan(p, s)
	if o.kind == onGo {
		a.reroute(o.to, rerouted{path: p.Enter(rt.unified(), o.next.Step), hint: hintOf(o.to, o.next)})
		return
	}
	rt.path = p
	a.stopAt(s, o, false)
}
