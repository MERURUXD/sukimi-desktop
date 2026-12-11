package workch

import (
	"cmp"
	"slices"
	"strings"
)

// Scheme 是一个来源（或一条序列）的编号方案，整列看出来的。方案不同的来源从不合并。
type Scheme uint8

const (
	// Opaque 是认不出的名字过半：永远自成一列。
	Opaque Scheme = iota
	// Continuous 是整部连续编号。
	Continuous
	// PerVolume 是按季或卷重新编号：同一话号在不同的季（卷）里各出现一次。
	PerVolume
	// Volumes 是单行本：只写卷号的条目比写话号的多。
	Volumes
)

// chapter 是认过号的一话。
type chapter struct {
	ref  Ref
	scan string
	label
	ctx scope // PerVolume 里这一话所在的季、卷；Volumes 里每季重新数卷时的季；其余为零值
}

// scope 是按季（卷）重新编号时一话所在的季与卷；没参与重新编号的一项为 0。
// 两项分开记：每季里又按卷重编的来源两项都要；只按季编的来源与只按卷编的来源也不会被当成同一套号。
type scope struct{ season, volume int16 }

func (a scope) cmp(b scope) int {
	return cmp.Or(cmp.Compare(a.season, b.season), cmp.Compare(a.volume, b.volume))
}

// group 是跨来源比较的单位。常规话与它的拆分按整话号聚成一组，同一话两边拆法不同要整组看；
// 小数话、卷各按自己的号。class 为 Unknown 的（番外、序章、认不出的）从不合并。
type group struct {
	class Kind
	ctx   scope
	num   Num
}

func classOf(k Kind) Kind {
	switch k {
	case Regular, Part:
		return Regular
	case Decimal, Volume:
		return k
	}
	return Unknown
}

// shift 把偏移 k 加到号上。偏移是按方案的单位（整话或卷）认出来的，只加到同一套号上：
// 连载来源里零星的卷号不跟着话号偏移，单行本来源里零星的话号也不跟着卷号偏移。
func (g group) shift(k Num, s Scheme) group {
	if g.class == Unknown || (g.class == Volume) != (s == Volumes) {
		return g
	}
	g.num += k
	return g
}

// unitClass 是方案里数「几话」的单位：单行本数卷，其余数整话。
func unitClass(s Scheme) Kind {
	if s == Volumes {
		return Volume
	}
	return Regular
}

// local 是一个来源里的一个逻辑章节：同号同拆分的几个版本聚在一起。
type local struct {
	group
	part  int8
	match MatchKind
	chs   []chapter
	// titles 是能作证据的副标题：在本来源里只出现在这一话上的
	titles []string
}

func (l local) kind() Kind { return l.chs[0].kind }

// profile 是整列看过的一个来源。
type profile struct {
	manga  int
	scheme Scheme
	// season 是这个来源从第几季开始：作品名里写的，没写就看第一个有号的章节，都没写为 1。
	// 只收第二季的来源与整部连续编号的来源话号对不上，要副标题作证才合并
	season int16
	locals []local
	// unitAt 是每个整话（单行本为卷）在 locals 里第一次出现的位置
	unitAt map[group]int
}

func profileOf(s Source) *profile {
	chs, scheme := chaptersOf(s)
	p := &profile{manga: s.Manga, scheme: scheme, season: firstSeason(s.Title, chs)}
	p.locals = localsOf(chs)
	p.unitAt = map[group]int{}
	unit := unitClass(p.scheme)
	for i, l := range p.locals {
		if _, seen := p.unitAt[l.group]; l.class == unit && !seen {
			p.unitAt[l.group] = i
		}
	}
	return p
}

// chaptersOf 认出一个来源的各话：编号方案、每话所在的季（卷），以及只写了「下 / 后篇」的是第几部分。
func chaptersOf(s Source) ([]chapter, Scheme) {
	chs := make([]chapter, len(s.Chapters))
	for i, c := range s.Chapters {
		chs[i] = chapter{ref: Ref{Manga: s.Manga, Chapter: c.ID}, scan: strings.TrimSpace(c.Scanlator), label: parse(s.Title, c.Name)}
	}
	scheme := schemeOf(chs)
	resolveParts(chs)
	return chs, scheme
}

// schemeOf 判断编号方案；按季（卷）重新编号的，顺带把每话所在的季（卷）记进 ctx。
// 认不出的名字过半才算 Opaque：番外、序章多的来源也认得清，只是它们本就不合并。
func schemeOf(chs []chapter) Scheme {
	unknown, numbered, vols := 0, 0, 0
	for _, c := range chs {
		switch c.kind {
		case Unknown:
			unknown++
		case Regular, Part, Decimal:
			numbered++
		case Volume:
			numbered++
			vols++
		}
	}
	// 认不出的过半也照样记下季、卷：Opaque 只是不与别的来源合并，自己里面有号的几话仍要分得开
	scheme := numberedScheme(chs, numbered, vols)
	if unknown*2 > len(chs) {
		return Opaque
	}
	return scheme
}

// numberedScheme 按有号的章节判断方案，并把季、卷记进 ctx。
func numberedScheme(chs []chapter, numbered, vols int) Scheme {
	season := func(c *chapter) int16 { return c.season }
	volume := func(c *chapter) int16 { return c.volume }
	none := make([]int16, len(chs))
	seasons := ctxOf(chs, season, true, nil)
	bySeason := repeats(chs, none, seasons)
	if !bySeason {
		seasons = none
	}
	if vols*2 > numbered {
		// 单行本也可能每季从第 1 卷起：记下季，不同季的同号卷不当成同一卷的两个版本
		for i := range chs {
			chs[i].ctx = scope{season: seasons[i]}
		}
		return Volumes
	}
	// 季沿用前面写的：第一季常不写，「第1话 … 第二季 第1话」才认得出重新编号。卷只比写明的：MangaDex 上
	// 同一话常是一组写了卷、一组没写，没写的排在卷边界上，沿用前一卷就会被当成重新编号。
	// 卷在同一季里比：每季各自从第 1 卷起的来源，卷号重复不说明卷内重新编号
	byVolume := repeats(chs, seasons, ctxOf(chs, volume, false, nil))
	if !bySeason && !byVolume {
		return Continuous
	}
	volumes := none
	if byVolume {
		volumes = ctxOf(chs, volume, true, seasons)
	}
	for i := range chs {
		chs[i].ctx = scope{seasons[i], volumes[i]}
	}
	return PerVolume
}

// ctxOf 是每话所在的季（卷）。inherit 时没写的沿用前面最近写的，开头没写的算 1；否则没写的为 0。
// within 不为空时，它一变（进了新的一季）就从 1 重新算：上一季最后的卷不带进下一季。
func ctxOf(chs []chapter, marker func(*chapter) int16, inherit bool, within []int16) []int16 {
	ctx := make([]int16, len(chs))
	cur := int16(1)
	for i := range chs {
		if within != nil && i > 0 && within[i] != within[i-1] {
			cur = 1
		}
		m := marker(&chs[i])
		if !inherit {
			ctx[i] = m
			continue
		}
		if m > 0 {
			cur = m
		}
		ctx[i] = cur
	}
	return ctx
}

// repeats 看同一个整话号（小数话按自己的号，单行本为卷号）在同一个 outer 里是否出现在两个不同的 inner 里；inner 为 0（没写）不算。
// 按整话比，不管拆没拆：「S1 E1 Part 1」与「S2 E1」同样说明重新编号。
func repeats(chs []chapter, outer, inner []int16) bool {
	type key struct {
		outer int16
		class Kind
		num   Num
	}
	first := make(map[key]int16, len(chs))
	for i, c := range chs {
		if classOf(c.kind) == Unknown || inner[i] == 0 {
			continue
		}
		k := key{outer[i], classOf(c.kind), c.num}
		if was, ok := first[k]; !ok {
			first[k] = inner[i]
		} else if was != inner[i] {
			return true
		}
	}
	return false
}

// firstSeason 见 profile.season。
func firstSeason(title string, chs []chapter) int16 {
	if h, ok := find(seasonRes, fold(title)); ok {
		if n := small(h.num); n > 0 {
			return n
		}
	}
	for _, c := range chs {
		if classOf(c.kind) != Unknown {
			return max(c.season, 1)
		}
	}
	return 1
}

// loneLast 是找不到前面部分的「下 / 后篇」的拆分号，排在同一话的其他部分之后；写明的拆分号封顶在它之下。
const loneLast int8 = 127

// resolveParts 给「下 / 后篇」定号：同一话里其余部分的最大号加一，「上 / 下」是 1、2，「上 / 中 / 下」是 1、2、3。
// 前面的部分一个都没有时不知道它是第几部分，记作 loneLast：不与任何写明序号的部分合并，
// 否则只有「10上」的来源和只有「10下」的来源会把上下两半当成同一话。
func resolveParts(chs []chapter) {
	type key struct {
		ctx scope
		num Num
	}
	top := map[key]int8{}
	for _, c := range chs {
		if c.kind == Part && !c.last {
			k := key{c.ctx, c.num}
			top[k] = max(top[k], c.part)
		}
	}
	for i := range chs {
		if c := &chs[i]; c.kind == Part && c.last {
			c.part = loneLast
			if n := top[key{c.ctx, c.num}]; n > 0 {
				c.part = n + 1
			}
		}
	}
}

// localsOf 把同号同拆分的章节聚成逻辑章节，顺序按各自第一次出现。
func localsOf(chs []chapter) []local {
	type key struct {
		group
		part int8
	}
	at := make(map[key]int, len(chs))
	ls := make([]local, 0, len(chs))
	var scattered map[int]bool // 同号的几话中间隔着别的话：不当同一话的几个译本
	for i, c := range chs {
		// 多数逻辑章节只有一个版本，直接切 chs；容量卡在 1，有重复时 append 另开数组，不会写到下一话上
		one := chs[i : i+1 : i+1]
		g := group{class: classOf(c.kind), ctx: c.ctx, num: c.num}
		if g.class == Unknown {
			ls = append(ls, local{group: g, chs: one})
			continue
		}
		k := key{g, c.part}
		if j, ok := at[k]; ok {
			if j != len(ls)-1 {
				if scattered == nil {
					scattered = map[int]bool{}
				}
				scattered[j] = true
			}
			ls[j].chs = append(ls[j].chs, c)
			continue
		}
		at[k] = len(ls)
		ls = append(ls, local{group: g, part: c.part, chs: one})
	}

	// 同一个副标题出现在好几话上（例如每话都写作品名）就不算证据
	owner := make(map[string]int, len(ls))
	for i, l := range ls {
		for _, c := range l.chs {
			if c.title == "" || l.class == Unknown {
				continue
			}
			if o, ok := owner[c.title]; !ok {
				owner[c.title] = i
			} else if o != i {
				owner[c.title] = -1
			}
		}
	}
	mixed := mixedLayouts(ls)
	for i := range ls {
		l := &ls[i]
		l.match = matchOf(l.chs)
		if scattered[i] || mixed[l.group] {
			l.match = Ambiguous
		}
		for _, c := range l.chs {
			if c.title != "" && owner[c.title] == i && !slices.Contains(l.titles, c.title) {
				l.titles = append(l.titles, c.title)
			}
		}
	}
	return ls
}

// mixedLayouts 是同一来源里各扫描组拆法不同、又有同号部分的整话（甲组拆两部分、乙组拆三部分）：
// 同号的部分不能当可互换的译本，整话里的每一部分都拿不准，与两个来源拆法不同时一样。
// 没有同号部分的（甲组只有上、乙组只有下）不会被当成译本，不算。
func mixedLayouts(ls []local) map[group]bool {
	layouts := map[group]map[string][]int8{}
	for _, l := range ls {
		if l.class == Unknown {
			continue
		}
		if layouts[l.group] == nil {
			layouts[l.group] = map[string][]int8{}
		}
		for _, c := range l.chs {
			layouts[l.group][c.scan] = append(layouts[l.group][c.scan], l.part)
		}
	}
	var mixed map[group]bool
	for g, byScan := range layouts {
		var seen [][]int8
		for _, parts := range byScan {
			slices.Sort(parts)
			for _, o := range seen {
				if !slices.Equal(o, parts) && slices.ContainsFunc(o, func(x int8) bool { return slices.Contains(parts, x) }) {
					if mixed == nil {
						mixed = map[group]bool{}
					}
					mixed[g] = true
				}
			}
			seen = append(seen, parts)
		}
	}
	return mixed
}

// matchOf 判断同一来源里同号的几个版本：扫描组各不相同是同一话的不同译本；扫描组相同或没写，
// 可能是重传也可能是拆分，拿不准。
func matchOf(chs []chapter) MatchKind {
	if len(chs) == 1 {
		return Single
	}
	seen := map[string]bool{}
	for _, c := range chs {
		if c.scan == "" || seen[c.scan] {
			return Ambiguous
		}
		seen[c.scan] = true
	}
	return Same
}
