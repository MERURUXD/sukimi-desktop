package main

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// 详情的章节列表。单来源时每话一行，同以前；多来源作品默认是统一视图：internal/workch 把各成员的章节
// 并成逻辑章节，每个逻辑章节一行，几个来源都有的可展开看各版本，只有一个来源有的标「仅 X」，
// 拿不准的冲突区摊开列出、上面带一句说明，结构对不上的来源在最后另起一段。来源菜单可以只看一个成员的原始列表。
//
// 排列分两层：chapterBase 是贵的那部分（统一、认号），只在成员的章节列表换了时重算；chapterView 是一轮界面更新里
// 排好的行，按筛选、排序、展开和此刻的阅读状态排，便宜，每轮重排一次。

type listMode uint8

const (
	listSingle  listMode = iota // 单来源：详情自己的章节
	listUnified                 // 全部来源
	listSource                  // 只看一个成员的原始列表
)

type lineKind uint8

const (
	lineChapter  lineKind = iota // 一话；统一视图里是一个逻辑章节，点主体读代表版本
	lineVersion                  // 展开的一个版本
	lineConflict                 // 冲突区上方的说明
	lineSection                  // 结构对不上的序列的段头
)

// lineKey 是一行在列表里的身份。章节行用第一个版本的章节 id（单来源就是这一话的），统一结果重算后仍认得出；
// 版本行用那一版的；说明按冲突区号，段头按序列。
type lineKey struct {
	kind lineKind
	seq  int
	id   int
}

// chapterLoc 是一话所在的详情与下标，只在排出它的这一轮里有效；晚些时候用要按章节 id 重新找。
type chapterLoc struct {
	d *detail
	i int
}

func (l chapterLoc) ch() *chapter { return &l.d.chapters[l.i] }

// chapterLine 是排好的一行。
type chapterLine struct {
	key      lineKey
	match    workch.MatchKind
	versions []chapterLoc   // 章节行：各版本，首选来源在前；版本行：就是这一版
	head     workch.Heading // 号栏按它写；统一视图里的号取统一结果的键，几个来源的号对齐
	name     string         // 名字栏：去掉号之后剩下的，没剩下时是原名
	only     int            // 只有这个成员有这一话（统一视图、各成员都载入了才标）
	source   int            // 冲突区里标出是哪个成员的
	conflict int
	expanded bool // 章节行：版本展开着
	tail     bool // 版本行：展开的最后一个
	// 说明与段头
	region    region
	seqInfo   workch.Sequence
	seqCounts [2]int
}

// region 是冲突区说明要的：哪一话、是不是同一个来源里的重复（各行都来自同一个成员）。
type region struct {
	kind   workch.Kind
	num    workch.Num
	manga  int
	repeat bool
}

// chapterView 是一轮排好的章节列表。
type chapterView struct {
	mode  listMode
	lines []chapterLine // 按显示顺序
	index map[lineKey]int
	all   [][]chapterLine // 各序列没筛过的章节行，按阅读顺序（「标到这一话为止已读」用）
	// counts 是筛选分段上的数：全部、未读、已下载、书签。统一视图按行算，几个版本的一话算一行
	counts  [4]int
	next    int // 「下一话」那一行的 key.id，0 为没有
	primary int
	recent  int // 最近读过的成员，没有为 0
	// 统一视图的头部计数
	partial         bool
	loaded, members int
	units, other    int
	scheme          workch.Scheme
	failed          []int // 没取到章节的成员（不含当前这部）
	// loading：要看的章节还在取（只看的那个来源，或统一视图里一行都还没有、还有成员在取）
	loading bool
	waiting *detail // 只看的那个来源还没有章节时是它（可能为 nil：还没开始取）
}

// chapterBase 是统一结果与各话的号，lists 里的章节列表都没换才沿用。
type chapterBase struct {
	stamp   []listStamp
	unified workch.Unified
	heads   map[int]workch.Heading
}

// listStamp 认一份章节列表：fill 每次都新开切片，底层数组没换、长度没变就是同一份。
type listStamp struct {
	manga, primary int
	first          *chapter
	n              int
}

func stampOf(d *detail, primary int) listStamp {
	s := listStamp{manga: d.m.id, primary: primary, n: len(d.chapters)}
	if len(d.chapters) > 0 {
		s.first = &d.chapters[0]
	}
	return s
}

// update 让 b 对上 lists（已有章节的成员）；unify 为假时只认号。
func (b *chapterBase) update(lists []*detail, primary int, missing []int, unify bool) {
	stamp := make([]listStamp, 0, len(lists)+len(missing))
	for _, d := range lists {
		stamp = append(stamp, stampOf(d, primary))
	}
	for _, id := range missing {
		stamp = append(stamp, listStamp{manga: id, primary: -1})
	}
	if b.heads != nil && slices.Equal(b.stamp, stamp) && (b.unified.Sequences != nil) == unify {
		return
	}
	b.stamp, b.heads, b.unified = stamp, map[int]workch.Heading{}, workch.Unified{}
	var sources []workch.Source
	for _, d := range lists {
		title := d.name()
		src := workch.Source{Manga: d.m.id, Title: title, Chapters: make([]workch.Chapter, len(d.chapters))}
		for i, c := range d.chapters {
			src.Chapters[i] = workch.Chapter{ID: c.id, Name: c.name, Scanlator: c.scanlator}
		}
		for i, h := range workch.Heads(src) {
			b.heads[d.chapters[i].id] = h
		}
		sources = append(sources, src)
	}
	if unify {
		b.unified = workch.Unify(primary, sources, missing)
		if b.unified.Sequences == nil {
			b.unified.Sequences = []workch.Sequence{}
		}
	}
}

// listMode 是此刻章节列表看的是什么，以及原始列表看的是哪份详情。
func (d *detail) listMode() (listMode, *detail) {
	w := d.work
	if !w.multi() {
		return listSingle, d
	}
	if w.view != 0 {
		return listSource, d.member(w.view)
	}
	return listUnified, nil
}

// chapterView 是此刻的章节列表；同一轮界面更新里只排一次，读它的地方都拿到同一份。
func (a *app) chapterView(d *detail) *chapterView {
	n := epoch.Get()
	if d.view == nil || d.viewAt != n {
		d.view, d.viewAt = a.buildChapterView(d), n
	}
	return d.view
}

func (a *app) buildChapterView(d *detail) *chapterView {
	mode, src := d.listMode()
	v := &chapterView{mode: mode, index: map[lineKey]int{}}
	// 统一视图不依赖当前这部自己取没取到：它没取到时同其他没载入的成员一样算缺，照样列出已载入的
	if d.loading && mode == listSingle {
		return v
	}
	switch mode {
	case listUnified:
		a.unifiedLines(d, v)
	case listSource:
		if src == nil || src.loading {
			v.waiting, v.loading = src, src == nil || src.err == nil || src.refreshing
			return v
		}
		a.sourceLines(d, src, v)
	default:
		a.sourceLines(d, d, v)
	}
	for k, l := range v.lines {
		v.index[l.key] = k
	}
	return v
}

// sourceLines 是一份详情的原始列表：单来源时就是详情自己，同以前。
func (a *app) sourceLines(d, src *detail, v *chapterView) {
	b := &src.base
	b.update([]*detail{src}, 0, nil, false)
	all := make([]chapterLine, len(src.chapters))
	for i, ch := range src.chapters {
		h := b.heads[ch.id]
		all[i] = chapterLine{key: lineKey{kind: lineChapter, id: ch.id}, versions: []chapterLoc{{src, i}}, head: h, name: cmp.Or(h.Rest, ch.name)}
		st := a.lineState(v, &all[i])
		v.count(st)
	}
	v.all = [][]chapterLine{all}
	if i, action := nextToReadAction(src.chapters, src.lastRead); i >= 0 && action != detailReadActionRestart {
		v.next = src.chapters[i].id
	}
	for k := range all {
		i := k
		if !d.asc {
			i = len(all) - 1 - k
		}
		if l := all[i]; d.shownBy(a.lineState(v, &l)) {
			v.lines = append(v.lines, l)
		}
	}
}

func (v *chapterView) count(st lineState) {
	v.counts[0]++
	if !st.read {
		v.counts[1]++
	}
	if st.downloaded {
		v.counts[2]++
	}
	if st.bookmarked {
		v.counts[3]++
	}
}

// shownBy 说一行在当前筛选下显示不显示。
func (d *detail) shownBy(st lineState) bool {
	return !(d.filter == 1 && st.read || d.filter == 2 && !st.downloaded || d.filter == 3 && !st.bookmarked)
}

// unify 让 work.base 对上各成员此刻的章节，返回载入了章节的成员和缺章节、没取到的成员。统一列表与阅读器的
// 会话路径共用这一份结果，成员的章节列表没换就不重算。
func (d *detail) unify() (lists []*detail, missing, failed []int) {
	w := d.work
	missing, failed = d.membersMissing()
	for _, id := range w.work.MangaIDs {
		if md := d.member(id); md != nil && !md.loading {
			lists = append(lists, md)
		}
	}
	w.base.update(lists, w.work.PrimaryMangaID, missing, true)
	return lists, missing, failed
}

// unifiedLines 排统一视图：主序列在前，结构对不上的序列各起一段跟在后面。
func (a *app) unifiedLines(d *detail, v *chapterView) {
	w := d.work
	v.primary = w.work.PrimaryMangaID
	lists, missing, failed := d.unify()
	u := w.base.unified
	v.partial, v.loaded, v.members, v.failed = u.Partial, len(lists), len(w.work.MangaIDs), failed
	pending := d.membersPending(missing, failed)
	defer func() { v.loading = v.counts[0] == 0 && pending > 0 }()
	// 最近读过的成员：代表版本在没有读到一半的版本时取它的
	var latest int64
	for _, md := range lists {
		for _, ch := range md.chapters {
			if ch.lastReadAt > latest {
				latest, v.recent = ch.lastReadAt, md.m.id
			}
		}
	}
	at := map[int]chapterLoc{}
	for _, md := range lists {
		for i, ch := range md.chapters {
			at[ch.id] = chapterLoc{md, i}
		}
	}
	if len(u.Sequences) > 0 {
		v.units, v.other = u.Sequences[0].Count()
		v.scheme = u.Sequences[0].Scheme
	}
	v.all = make([][]chapterLine, len(u.Sequences))
	for si, seq := range u.Sequences {
		all := make([]chapterLine, 0, len(seq.Entries))
		regions := map[int]region{}
		for _, e := range seq.Entries {
			l := chapterLine{key: lineKey{kind: lineChapter, seq: si, id: e.Versions[0].Chapter}, match: e.Match, conflict: e.Conflict}
			for _, r := range e.Versions {
				if loc, ok := at[r.Chapter]; ok {
					l.versions = append(l.versions, loc)
				}
			}
			if len(l.versions) == 0 {
				continue
			}
			first := l.versions[0]
			own := w.base.heads[first.ch().id]
			l.head = workch.Heading{Kind: e.Key.Kind, Num: e.Key.Num, Part: e.Key.Part}
			l.name = cmp.Or(own.Rest, first.ch().name)
			switch {
			case e.Match == workch.Ambiguous:
				l.source = first.d.m.id
			case e.Match == workch.Single && len(seq.Members) > 1 && !u.Partial:
				l.only = first.d.m.id
			}
			if e.Conflict != 0 {
				r, seen := regions[e.Conflict]
				if !seen {
					r = region{kind: e.Key.Kind, num: e.Key.Num, manga: first.d.m.id, repeat: true}
				}
				r.repeat = r.repeat && r.manga == first.d.m.id
				regions[e.Conflict] = r
			}
			all = append(all, l)
			v.count(a.lineState(v, &all[len(all)-1]))
		}
		v.all[si] = all
		if si == 0 {
			v.next = a.nextLine(v, all)
		}
		a.placeSequence(d, v, si, seq, all, regions)
	}
	// 书库作品卡只信服务端最后一次说变了之后取到的章节：来自快照的（fresh 为假）、说变了还没重新取到的
	// （stale：排队、途中作废、取失败）都可能比书库摘要旧
	if len(missing) == 0 && len(v.all) > 0 && !slices.ContainsFunc(lists, func(md *detail) bool { return !md.fresh || md.stale }) {
		a.noteTally(w.work, a.mainCount(v))
	}
}

// mainCount 是主序列（不看筛选）的行数、未读行数与最近读的时间，书库的作品卡用。结构对不上的序列不算：
// 它们是同一部作品换个分法，算进来就重复了，换话也从不自动进入。
func (a *app) mainCount(v *chapterView) shelfCount {
	var c shelfCount
	for k := range v.all[0] {
		st := a.lineState(v, &v.all[0][k])
		c.total++
		if !st.read {
			c.unread++
		}
		c.read = max(c.read, st.lastReadAt)
	}
	return c
}

// placeSequence 把一条序列按排序、筛选、展开排进列表。
func (a *app) placeSequence(d *detail, v *chapterView, si int, seq workch.Sequence, all []chapterLine, regions map[int]region) {
	w := d.work
	if si > 0 {
		units, other := seq.Count()
		v.lines = append(v.lines, chapterLine{key: lineKey{kind: lineSection, seq: si}, seqInfo: seq, seqCounts: [2]int{units, other}})
	}
	shownRegion := 0
	for k := range all {
		i := k
		if !d.asc {
			i = len(all) - 1 - k
		}
		l := all[i]
		if !d.shownBy(a.lineState(v, &l)) {
			continue
		}
		if l.conflict != 0 && l.conflict != shownRegion {
			v.lines = append(v.lines, chapterLine{key: lineKey{kind: lineConflict, seq: si, id: l.conflict}, region: regions[l.conflict]})
		}
		shownRegion = l.conflict
		l.expanded = len(l.versions) > 1 && w.expanded[l.key.id]
		v.lines = append(v.lines, l)
		if !l.expanded {
			continue
		}
		for n, loc := range l.versions {
			ch := loc.ch()
			v.lines = append(v.lines, chapterLine{
				key:      lineKey{kind: lineVersion, seq: si, id: ch.id},
				versions: []chapterLoc{loc}, head: w.base.heads[ch.id], name: ch.name,
				source: loc.d.m.id, tail: n == len(l.versions)-1,
			})
		}
	}
}

// nextLine 是统一视图主序列里的「下一话」，规则同单来源（nextToReadAction），按行的聚合状态算。
func (a *app) nextLine(v *chapterView, all []chapterLine) int {
	agg := make([]chapter, len(all))
	last, latest := 0, int64(0)
	for k := range all {
		st := a.lineState(v, &all[k])
		agg[k] = chapter{id: all[k].key.id, read: st.read, lastPage: st.lastPage, lastReadAt: st.lastReadAt}
		if st.lastReadAt > latest {
			last, latest = all[k].key.id, st.lastReadAt
		}
	}
	if i, action := nextToReadAction(agg, last); i >= 0 && action != detailReadActionRestart {
		return agg[i].id
	}
	return 0
}

// lineState 是一行此刻的状态。几个版本可靠地是同一话（Same）时聚合：任一版本读过就算读过；
// 没有读过的、有一版读到一半就显示那一版的页；下载、本机副本、书签任一版本有就算有。其余只看自己。
type lineState struct {
	rep                                   chapterLoc // 代表版本：点行主体读的那一版
	read, downloaded, bookmarked, missing bool
	offline, offlineWait                  bool
	lastPage, pages                       int
	uploaded, lastReadAt                  int64
}

func (s lineState) inProgress() bool { return !s.read && s.lastPage > 0 }

func (a *app) lineState(v *chapterView, l *chapterLine) lineState {
	rep := v.rep(l.versions)
	r := rep.ch()
	st := lineState{rep: rep, missing: r.missing, uploaded: r.uploaded, pages: r.pages}
	for _, loc := range l.versions {
		ch := loc.ch()
		st.read = st.read || ch.read
		st.downloaded = st.downloaded || ch.downloaded
		st.bookmarked = st.bookmarked || ch.bookmarked
		st.lastReadAt = max(st.lastReadAt, ch.lastReadAt)
		if a.off != nil {
			st.offline = st.offline || a.offlineHas(ch.id)
			st.offlineWait = st.offlineWait || a.offlineQueued(ch.id)
		}
	}
	if !st.read {
		st.lastPage = r.lastPage
	}
	return st
}

// rep 选代表版本：读到一半的那一版（几版都读到一半取最近读的）→ 最近读过的来源 → 首选来源 → 第一个版本。
func (v *chapterView) rep(vs []chapterLoc) chapterLoc {
	if len(vs) == 1 {
		return vs[0]
	}
	best := -1
	for i, l := range vs {
		if c := l.ch(); c.inProgress() && (best < 0 || c.lastReadAt > vs[best].ch().lastReadAt) {
			best = i
		}
	}
	if best >= 0 {
		return vs[best]
	}
	for _, m := range []int{v.recent, v.primary} {
		if m == 0 {
			continue
		}
		if i := slices.IndexFunc(vs, func(l chapterLoc) bool { return l.d.m.id == m }); i >= 0 {
			return vs[i]
		}
	}
	return vs[0]
}

// line 是这一轮里身份为 key 的行。
func (v *chapterView) line(key lineKey) (*chapterLine, bool) {
	if k, ok := v.index[key]; ok {
		return &v.lines[k], true
	}
	return nil, false
}

// chapterLines 是显示着的章节行，按显示顺序（多选、全选、Shift 区间用）。
func (v *chapterView) chapterLines() []*chapterLine {
	var out []*chapterLine
	for k := range v.lines {
		if v.lines[k].key.kind == lineChapter {
			out = append(out, &v.lines[k])
		}
	}
	return out
}

// through 是同一序列里阅读顺序上到 key 为止的章节行（不看筛选）。
func (v *chapterView) through(key lineKey) []chapterLine {
	if key.seq >= len(v.all) {
		return nil
	}
	all := v.all[key.seq]
	i := slices.IndexFunc(all, func(l chapterLine) bool { return l.key.id == key.id })
	if i < 0 {
		return nil
	}
	return all[:i+1]
}

// sourceName 是成员在列表里的称呼：图源名，没有时用作品名。
func (d *detail) sourceName(id int) string {
	if d.work != nil {
		sum := memberSummary(d.work, id)
		if name := workSourceName(sum.SourceName, sum.SourceID); name != "" {
			return name
		}
	}
	if md := d.member(id); md != nil {
		return md.name()
	}
	return strconv.Itoa(id)
}
