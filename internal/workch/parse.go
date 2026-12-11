// Package workch 把一部作品几个来源的章节并成统一的章节序列：先从章节名认出第几话（parse.go），
// 再整列看每个来源的编号方案（profile.go），然后判断来源能否并进已成形的序列、逐话合并（match.go），
// 最后排出阅读顺序与计数（unify.go）。
//
// 只认章节名里写着的号。服务端给的话号会把没号的章节插值成相邻两话之间的小数，分不出是名字里写的
// 还是插出来的，所以不收。拿不准时宁可不并（另起一行、标成冲突区或另成一列），也不把不同的话并成一行。
// 发布时间与抓取时间都不参与排序。
package workch

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind 是从章节名认出的种类。
type Kind uint8

const (
	// Unknown 是认不出第几话的，含「最终话」这类没写号的正篇：不知道号就不能当锚。
	Unknown Kind = iota
	// Regular 是整话，「第0话」也算。
	Regular
	// Decimal 是 10.5 这类小数话：副标题也一致才跨来源合并。
	Decimal
	// Part 是一话拆开的一部分：10上、10-1、10 (1)、前篇。
	Part
	// Volume 是只写了卷号的条目（单行本）。
	Volume
	// Prologue 是序章、楔子：从不跨来源合并。
	Prologue
	// Special 是番外、特别篇、公告这类：从不跨来源合并。
	Special
)

// Num 是千分位定点的号：10.5 记作 10500，比较时不碰浮点。
type Num int32

const (
	whole    Num = 1000
	maxWhole     = 1_000_000
)

// label 是从一个章节名认出的。
type label struct {
	kind Kind
	num  Num  // Regular、Decimal、Part 的话号，Volume 的卷号
	part int8 // Part 的第几部分，从 1 起
	// last 说写的是「下 / 后篇」：它是第几部分要看同一话还有哪些部分（上 / 下是 2，上 / 中 / 下是 3），见 resolveParts
	last   bool
	volume int16  // 名字里的卷号，0 为没写
	season int16  // 名字里的季号（第二季、Season 2、S2、第二部），0 为没写
	title  string // 话号之后的副标题，只留字母与数字；可空
}

const (
	numPat    = `([0-9]+(?:\.[0-9]+)?|[零〇一二两三四五六七八九十百千万]+)`
	arabicPat = `([0-9]+(?:\.[0-9]+)?)`
	partWords = `上篇|中篇|下篇|前篇|后篇|後篇|前编|后编|後編|上|中|下`
)

// 每个式子的第 1 组是认出后要从名字里抹掉的一段，第 2 组是号，第 3 组（若有）是「第10-1话」里的拆分序号。
// 英文词前面的 (?:^|[^a-z]) 只是词界，不在第 1 组里。hint 是式子要用到的字，名字里一个都没有就不跑正则：
// 认一个名字要试十来个式子，多数一开头就能排除。
var (
	seasonRes = compile(
		"季", `(第\s*`+numPat+`\s*季)`,
		"部", `(第\s*`+numPat+`\s*部)(?:[^分]|$)`, // 「第1部分」是拆分，不是季
		"s", `(?:^|[^a-z])(season\s*\.?\s*`+arabicPat+`)`,
		"s", `(?:^|[^a-z])(s\.?`+arabicPat+`)`,
	)
	volumeRes = compile(
		"卷册冊", `(第\s*`+numPat+`\s*[卷册冊])`,
		"v", `(?:^|[^a-z])(vol(?:ume)?\s*\.?\s*`+arabicPat+`)`,
	)
	// 写明是第几话的，按先后试；都没有才看裸数字（bare）。
	chapterRes = compile(
		"第", `(第\s*`+numPat+`\s*(?:-\s*([0-9]+)\s*)?[话話回章集节節])`,
		"ce", `(?:^|[^a-z])((?:chapter|chap|ch|episode|ep|e)\s*[.:]?\s*`+arabicPat+`(?:-([0-9]+))?)`,
		"#", `(#\s*`+arabicPat+`)`,
		"话話回", `(`+arabicPat+`\s*[话話回])`, // 不认汉字数字：「最后一话」不是第 1 话
	)
	bareRe = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)(?:-([0-9]+))?`) // 「10-1」的 1 是拆分序号，同「第10-1话」
	// 紧跟在话号后面的拆分。
	partNumRe = regexp.MustCompile(`^\s*([(\[【]\s*([0-9]+)\s*[)\]】])`)
	// 带括号的「(上)」后面直接接副标题也算（括号就是边界）；不带括号的「上」后面要有边界，「上半」不算。
	// 第 1、2 组是带括号的整段与字，第 3、4 组是不带括号的
	partWordRe = regexp.MustCompile(`^\s*(?:([(\[【]\s*(` + partWords + `)\s*[)\]】])|((` + partWords + `))(?:$|[\s:\-~·、,.!?]))`)
	partTagRes = compile(
		"p", `^\s*[-:,]?\s*((?:part|pt)\s*\.?\s*([0-9]+))`,
		"分", `^\s*(第\s*`+numPat+`\s*部分)`,
	)
)

type pattern struct {
	hint string
	re   *regexp.Regexp
}

// compile 收一串「hint, 式子」。
func compile(pairs ...string) []pattern {
	ps := make([]pattern, len(pairs)/2)
	for i := range ps {
		ps[i] = pattern{hint: pairs[2*i], re: regexp.MustCompile(pairs[2*i+1])}
	}
	return ps
}

// keywords 是番外、序章的字样，按表逐个找，比一条长的正则交替快得多。英文词前后不能挨着字母。
var keywords = []struct {
	text string
	kind Kind
}{
	{"番外", Special}, {"特别篇", Special}, {"特別篇", Special}, {"特别话", Special}, {"特別話", Special},
	{"特典", Special}, {"附录", Special}, {"附錄", Special}, {"后记", Special}, {"後記", Special},
	{"彩蛋", Special}, {"小剧场", Special}, {"小劇場", Special}, {"公告", Special}, {"通知", Special},
	{"休刊", Special}, {"请假", Special}, {"請假", Special},
	{"extra", Special}, {"bonus", Special}, {"omake", Special}, {"special", Special}, {"side story", Special},
	{"sidestory", Special}, {"afterword", Special}, {"interlude", Special}, {"oneshot", Special},
	{"one-shot", Special}, {"announcement", Special}, {"notice", Special}, {"hiatus", Special},
	{"序章", Prologue}, {"序幕", Prologue}, {"楔子", Prologue}, {"序话", Prologue}, {"序話", Prologue},
	{"prologue", Prologue},
}

// findKeyword 是名字里最靠前的番外、序章字样。
func findKeyword(s string) (kind Kind, a, b int) {
	a = -1
	for _, k := range keywords {
		for off := 0; ; {
			i := strings.Index(s[off:], k.text)
			if i < 0 {
				break
			}
			i += off
			j := i + len(k.text)
			if k.text[0] < utf8.RuneSelf && (i > 0 && isLower(s[i-1]) || j < len(s) && isLower(s[j])) {
				off = i + 1
				continue
			}
			if a < 0 || i < a {
				kind, a, b = k.kind, i, j
			}
			break
		}
	}
	return kind, a, b
}

func isLower(c byte) bool { return 'a' <= c && c <= 'z' }

// parse 认一个章节名。title 是作品名：名字以它开头时先剥掉，书名里的数字不当话号。
func parse(title, name string) label {
	l, _ := scan(fold(name), fold(title))
	return l
}

// span 是名字里的一段，下标按 fold 之后的名字算。
type span struct{ a, b int }

// cuts 是认号时用掉的几段（话号、拆分、番外序章字样、单行本的卷号），列表里另起一栏写，名字里不必再写；
// from 是剥掉作品名之后的起点。
type cuts struct {
	from int
	n    int
	at   [3]span
}

func (c *cuts) add(a, b int) {
	c.at[c.n] = span{c.from + a, c.from + b}
	c.n++
}

// scan 认 fold 过的章节名，同时记下用掉的几段。
func scan(name, title string) (label, cuts) {
	s := stripTitle(name, title)
	used := cuts{from: len(name) - len(s)}
	var l label
	// 季号、卷号先认出来抹掉，剩下的数字才可能是话号
	if h, ok := find(seasonRes, s); ok {
		l.season = small(h.num)
		s = blank(s, h.a, h.b)
	}
	var vol span
	if h, ok := find(volumeRes, s); ok {
		l.volume = small(h.num)
		s = blank(s, h.a, h.b)
		vol = span{h.a, h.b}
	}

	at, end := -1, -1
	if h, ok := chapterNumber(s); ok {
		at, end, l.num = h.a, h.b, h.n
		if h.extra != "" {
			l.part = small8(h.extra)
		}
	}
	var part span
	if at >= 0 && l.part == 0 {
		s, part = l.readPart(s, end)
	}

	// 番外、序章的字样在话号前面、没有话号，或紧跟在话号后面（「12 extra」「第10话 番外」）才算；
	// 「Ch.1 - Prologue」是第 1 话，副标题叫 Prologue
	kind, ka, kb := findKeyword(s)
	if ka >= 0 && (at < 0 || ka < at || kind == Special && ka >= end && strings.TrimSpace(s[end:ka]) == "") {
		l.kind, l.num, l.part, l.last = kind, 0, 0, false
		l.title = normTitle(blank(s, ka, kb))
		used.add(ka, kb)
		return l, used
	}

	switch {
	case at >= 0 && l.num%whole != 0:
		l.kind, l.part, l.last = Decimal, 0, false
	case at >= 0 && (l.part > 0 || l.last):
		l.kind = Part
	case at >= 0:
		l.kind = Regular
	case l.volume > 0:
		l.kind, l.num = Volume, Num(l.volume)*whole
		used.add(vol.a, vol.b)
	}
	if at >= 0 {
		s = blank(s, at, end)
		used.add(at, end)
		if part.b > part.a {
			used.add(part.a, part.b)
		}
	}
	l.title = normTitle(s)
	return l, used
}

// Heading 是列表里一话的写法：号单列一栏，名字里只留号以外的部分。
type Heading struct {
	Kind Kind
	Num  Num  // Regular、Decimal、Part 的话号，Volume 的卷号
	Part int8 // Part 的第几部分，同 Key.Part：只写了「下 / 后篇」的为 127
	// Rest 是原名去掉作品名、话号与拆分、番外序章字样（单行本是卷号）之后剩下的，季、卷照留；
	// 剩下的没有字母或数字时为空
	Rest string
}

// Heads 是一整列的 Head：只写了「下 / 后篇」的，这一列里同一话写明了前面几部分时定为接着的那一部分
// （同 resolveParts，「上 / 下」是 1、2），否则仍记 127。
func Heads(title string, names []string) []Heading {
	hs := make([]Heading, len(names))
	top := map[Num]int8{}
	for i, name := range names {
		hs[i] = Head(title, name)
		if h := hs[i]; h.Kind == Part && h.Part != loneLast {
			top[h.Num] = max(top[h.Num], h.Part)
		}
	}
	for i := range hs {
		if h := &hs[i]; h.Kind == Part && h.Part == loneLast && top[h.Num] > 0 {
			h.Part = top[h.Num] + 1
		}
	}
	return hs
}

// Head 认出列表里一话的号与剩下的名字。只看这一个名字：同一来源里「下」是第几部分要整列看，这里一律记 127。
func Head(title, name string) Heading {
	folded := fold(name)
	l, used := scan(folded, fold(title))
	h := Heading{Kind: l.kind, Num: l.num, Part: l.part}
	if l.kind == Part && l.last {
		h.Part = loneLast
	}
	// fold 逐字换，换前换后字数相同：按字对回原名的下标
	at := make([]int, len(folded)+1)
	for i, j := 0, 0; i < len(name); {
		_, n := utf8.DecodeRuneInString(name[i:])
		_, m := utf8.DecodeRuneInString(folded[j:])
		at[j] = i
		i, j = i+n, j+m
	}
	at[len(folded)] = len(name)
	cut := used.at[:used.n]
	slices.SortFunc(cut, func(x, y span) int { return x.a - y.a })
	var b strings.Builder
	from := used.from
	for _, c := range cut {
		b.WriteString(name[at[from]:at[c.a]])
		b.WriteByte(' ')
		from = c.b
	}
	b.WriteString(name[at[from]:])
	rest := emptyBrackets.ReplaceAllString(b.String(), " ")
	rest = strings.Join(strings.Fields(rest), " ")
	rest = strings.TrimFunc(rest, func(r rune) bool { return strings.ContainsRune(restTrim, r) })
	if strings.ContainsFunc(rest, isWordRune) {
		h.Rest = rest
	}
	return h
}

var emptyBrackets = regexp.MustCompile(`[(\[【（［]\s*[)\]】）］]`)

// restTrim 是剩下的名字两头要去掉的分隔符。
const restTrim = " \t-–—:：·・|｜_,，.。、~～/"

type hit struct {
	a, b  int
	num   string
	extra string
}

// find 取各式子里在名字中最靠前的一处；同一处有几个式子认得出，取排在前面的式子。
// 「Ch.2 - 第1话的后续」是第 2 话：副标题里提到的别的话不算。
func find(ps []pattern, s string) (hit, bool) {
	var best hit
	found := false
	for _, p := range ps {
		if !strings.ContainsAny(s, p.hint) {
			continue
		}
		if m := p.re.FindStringSubmatchIndex(s); m != nil && (!found || m[2] < best.a) {
			best, found = hit{a: m[2], b: m[3], num: s[m[4]:m[5]]}, true
			if len(m) >= 8 && m[6] >= 0 {
				best.extra = s[m[6]:m[7]]
			}
		}
	}
	return best, found
}

type numHit struct {
	a, b  int
	n     Num
	extra string
}

// chapterNumber 先找写明的话号；没有的话，名字以数字开头（括号不算）就用它，整个名字只有一个数字也用它。
func chapterNumber(s string) (numHit, bool) {
	if h, ok := find(chapterRes, s); ok {
		n, ok := parseNum(h.num)
		return numHit{h.a, h.b, n, h.extra}, ok
	}
	locs := bareRe.FindAllStringSubmatchIndex(s, -1)
	if len(locs) == 0 {
		return numHit{}, false
	}
	m := locs[0]
	lead := !strings.ContainsFunc(s[:m[0]], isWordRune)
	if !lead && len(locs) > 1 {
		return numHit{}, false
	}
	n, ok := parseNum(s[m[2]:m[3]])
	h := numHit{a: m[0], b: m[1], n: n}
	if m[4] >= 0 {
		h.extra = s[m[4]:m[5]]
	}
	return h, ok
}

// readPart 认话号后面的拆分，认出就抹掉，并给出抹掉的是哪一段。
func (l *label) readPart(s string, end int) (string, span) {
	rest := s[end:]
	if m := partNumRe.FindStringSubmatchIndex(rest); m != nil {
		l.part = small8(rest[m[4]:m[5]])
		return blank(s, end+m[2], end+m[3]), span{end + m[2], end + m[3]}
	}
	if m := partWordRe.FindStringSubmatchIndex(rest); m != nil {
		if m[2] < 0 {
			m = append(m[:2], m[6:]...) // 不带括号：把第 3、4 组挪到第 1、2 组的位置
		}
		switch rest[m[4]:m[5]] {
		case "上", "上篇", "前篇", "前编":
			l.part = 1
		case "中", "中篇":
			l.part = 2
		default:
			l.last = true
		}
		return blank(s, end+m[2], end+m[3]), span{end + m[2], end + m[3]}
	}
	if h, ok := find(partTagRes, rest); ok {
		if n, ok := parseNum(h.num); ok && n%whole == 0 {
			l.part = int8(min(n/whole, Num(loneLast)-1))
			return blank(s, end+h.a, end+h.b), span{end + h.a, end + h.b}
		}
	}
	return s, span{}
}

// fold 把全角字母数字与标点换成半角、转小写。
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '！' && r <= '～':
			r -= 0xFEE0
		case r == '\u3000':
			r = ' '
		}
		return unicode.ToLower(r)
	}, s)
}

// stripTitle 在名字以作品名开头、后面隔着空白或标点时剥掉作品名（开头的括号不算）。
func stripTitle(name, title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return name
	}
	lead := len(name) - len(strings.TrimLeftFunc(name, func(r rune) bool { return !isWordRune(r) }))
	rest, ok := strings.CutPrefix(name[lead:], title)
	if !ok || rest == "" {
		return name
	}
	if r, _ := utf8.DecodeRuneInString(rest); isWordRune(r) {
		return name
	}
	return rest
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// normTitle 只留字母与数字，译法相同而标点、空白不同的副标题也算一致。
func normTitle(s string) string {
	return strings.Map(func(r rune) rune {
		if isWordRune(r) {
			return r
		}
		return -1
	}, s)
}

// blank 把 s[a:b] 换成等长的空格，别处的下标不变。
func blank(s string, a, b int) string {
	return s[:a] + strings.Repeat(" ", b-a) + s[b:]
}

// parseNum 认阿拉伯数字（小数取到千分位）或汉字数字。
func parseNum(s string) (Num, bool) {
	if s == "" {
		return 0, false
	}
	if s[0] < '0' || s[0] > '9' {
		n, ok := cnNumber(s)
		if !ok || n > maxWhole {
			return 0, false
		}
		return Num(n) * whole, true
	}
	w, f, _ := strings.Cut(s, ".")
	n, err := strconv.Atoi(w)
	if err != nil || n > maxWhole {
		return 0, false
	}
	frac := 0
	if f != "" {
		frac, _ = strconv.Atoi((f + "00")[:3])
	}
	return Num(n)*whole + Num(frac), true
}

var (
	cnDigits = map[rune]int{'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	cnUnits  = map[rune]int{'十': 10, '百': 100, '千': 1000, '万': 10000}
)

// cnNumber 认「十」「二十三」「一百零二」，也认逐位写的「一〇二」。
func cnNumber(s string) (int, bool) {
	if utf8.RuneCountInString(s) > 12 {
		return 0, false
	}
	if !strings.ContainsAny(s, "十百千万") {
		n := 0
		for _, r := range s {
			n = n*10 + cnDigits[r]
		}
		return n, true
	}
	total, section, digit := 0, 0, 0
	for _, r := range s {
		if d, ok := cnDigits[r]; ok {
			digit = d
			continue
		}
		u := cnUnits[r]
		if u == 10000 {
			total = (total + section + digit) * u
			section, digit = 0, 0
			continue
		}
		if digit == 0 && u == 10 {
			digit = 1 // 「十」「十五」省了开头的「一」
		}
		section += digit * u
		digit = 0
	}
	return total + section + digit, true
}

// small 把季号、卷号这类小整数收进 int16，认不出为 0。
func small(s string) int16 {
	n, ok := parseNum(s)
	if !ok {
		return 0
	}
	return int16(min(n/whole, 32767))
}

func small8(s string) int8 {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return int8(min(n, int(loneLast)-1))
}
