package workch

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// 样本全是虚构作品，章节名按各站常见的命名习惯造。

// source 造一个来源：作品号 1、2、3… 在结果里写作 A、B、C…；章节 ID 为 作品号*1000+序号；
// 名字里「|」之后是扫描组。
func source(manga int, title string, names ...string) Source {
	s := Source{Manga: manga, Title: title}
	for i, n := range names {
		name, scan, _ := strings.Cut(n, "|")
		s.Chapters = append(s.Chapters, Chapter{ID: manga*1000 + i + 1, Name: name, Scanlator: scan})
	}
	return s
}

// numbered 造 from…to 的章节名。
func numbered(format string, from, to int) []string {
	var out []string
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprintf(format, i))
	}
	return out
}

func concat(parts ...[]string) []string { return slices.Concat(parts...) }

// render 把一条序列写成一行一条：「=」是 Same，「?n」是第 n 个冲突区，版本写成「来源字母:章节名」。
func render(s Sequence, srcs ...Source) []string {
	names := map[Ref]string{}
	for _, src := range srcs {
		for _, c := range src.Chapters {
			names[Ref{src.Manga, c.ID}] = string(rune('A'+src.Manga-1)) + ":" + c.Name
		}
	}
	out := make([]string, len(s.Entries))
	for i, e := range s.Entries {
		var b strings.Builder
		switch e.Match {
		case Same:
			b.WriteString("= ")
		case Ambiguous:
			fmt.Fprintf(&b, "?%d ", e.Conflict)
		}
		for k, v := range e.Versions {
			if k > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(names[v])
		}
		out[i] = b.String()
	}
	return out
}

func renderAll(u Unified, srcs ...Source) [][]string {
	out := make([][]string, len(u.Sequences))
	for i, s := range u.Sequences {
		out[i] = render(s, srcs...)
	}
	return out
}

func members(u Unified) [][]int {
	out := make([][]int, len(u.Sequences))
	for i, s := range u.Sequences {
		out[i] = s.Members
	}
	return out
}

func check(t *testing.T, got, want [][]string) {
	t.Helper()
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("got\n%s\nwant\n%s", show(got), show(want))
	}
}

func show(seqs [][]string) string {
	var b strings.Builder
	for i, s := range seqs {
		fmt.Fprintf(&b, "  sequence %d:\n", i)
		for _, e := range s {
			fmt.Fprintf(&b, "    %s\n", e)
		}
	}
	return b.String()
}

// matches 数一条序列里各种合并结果的行数。
func matches(s Sequence) (single, same, ambiguous int) {
	for _, e := range s.Entries {
		switch e.Match {
		case Single:
			single++
		case Same:
			same++
		case Ambiguous:
			ambiguous++
		}
	}
	return
}

// 1. 连续编号、更新快慢不同：并成一条，慢的那边有的都并上。
func TestDifferentSpeedsMerge(t *testing.T) {
	a := source(1, "白饭喵喵", numbered("第%d话", 1, 10)...)
	b := source(2, "白饭喵喵", numbered("Ch.%d", 1, 30)...)
	for _, primary := range []int{1, 2} {
		u := Unify(primary, []Source{a, b}, nil)
		if len(u.Sequences) != 1 {
			t.Fatalf("preferred member %d: got %d sequences; want 1\n%s", primary, len(u.Sequences), show(renderAll(u, a, b)))
		}
		s := u.Sequences[0]
		if single, same, amb := matches(s); len(s.Entries) != 30 || same != 10 || single != 20 || amb != 0 {
			t.Errorf("preferred member %d: got %d rows (%d Same, %d Single, %d Ambiguous); want 30 rows and 10 Same", primary, len(s.Entries), same, single, amb)
		}
		for i, e := range s.Entries {
			if e.Key.Kind != Regular || e.Key.Num != Num(i+1)*1000 {
				t.Errorf("preferred member %d: row %d is %+v; want chapter %d", primary, i, e.Key, i+1)
			}
		}
		if units, other := s.Count(); units != 30 || other != 0 {
			t.Errorf("preferred member %d: count %d chapters and %d others; want 30 chapters and 0 others", primary, units, other)
		}
		if s.Members[0] != primary {
			t.Errorf("preferred member %d: members %v; preferred member should come first", primary, s.Members)
		}
	}
	// 同一行里首选来源的版本在前
	if got := render(Unify(2, []Source{a, b}, nil).Sequences[0], a, b)[0]; got != "= B:Ch.1 A:第1话" {
		t.Errorf("unexpected first row with B preferred: %q", got)
	}
}

// 2. 中间缺话：另一来源补上，次序不乱。
func TestMidGapIsFilled(t *testing.T) {
	a := source(1, "白饭喵喵", concat(numbered("第%d话", 13, 14), numbered("第%d话", 17, 18))...)
	b := source(2, "白饭喵喵", numbered("第%d話", 13, 18)...)
	check(t, renderAll(Unify(1, []Source{a, b}, nil), a, b), [][]string{{
		"= A:第13话 B:第13話",
		"= A:第14话 B:第14話",
		"B:第15話",
		"B:第16話",
		"= A:第17话 B:第17話",
		"= A:第18话 B:第18話",
	}})
}

// 3. 写法不同的同一话：都认成第 10 话并上。
func TestFormatVariantsMerge(t *testing.T) {
	for _, v := range []string{
		"第010话", "第10話", "Chapter 10", "Ch.10", "#10", "10话", "第十話", "第１０话",
		"【第10话】出航", "Vol.2 Ch.10 - Setting Sail", "第3卷 第10话", "10", "10 - 出航",
		"Episode 10", "ch10", "第 10 回",
	} {
		a := source(1, "灯塔之歌", "第9话", "第10话", "第11话")
		b := source(2, "灯塔之歌", "Ch.9", v, "Ch.11")
		check(t, renderAll(Unify(1, []Source{a, b}, nil), a, b), [][]string{{
			"= A:第9话 B:Ch.9",
			"= A:第10话 B:" + v,
			"= A:第11话 B:Ch.11",
		}})
	}
	// 汉字数字过百
	a := source(1, "灯塔之歌", "第101话", "第102话", "第103话")
	b := source(2, "灯塔之歌", "第一百零一话", "第一百零二话", "第一百零三话")
	check(t, renderAll(Unify(1, []Source{a, b}, nil), a, b), [][]string{{
		"= A:第101话 B:第一百零一话",
		"= A:第102话 B:第一百零二话",
		"= A:第103话 B:第一百零三话",
	}})
}

// 4. 同号不同扫描组：同一来源里（MangaDex 式）与跨来源都是同一话的不同版本。章节没有页数字段，页数不作证据。
func TestScanlatorVersions(t *testing.T) {
	a := source(1, "白饭喵喵",
		"Ch.1 - 出门|灯塔汉化", "Ch.1 - 出发|夜航组",
		"Ch.2 - 雨天|灯塔汉化", "Ch.2|夜航组",
		"Ch.3|灯塔汉化")
	b := source(2, "白饭喵喵", "第1话", "第2话", "第3话", "第4话")
	check(t, renderAll(Unify(1, []Source{a, b}, nil), a, b), [][]string{{
		"= A:Ch.1 - 出门 A:Ch.1 - 出发 B:第1话",
		"= A:Ch.2 - 雨天 A:Ch.2 B:第2话",
		"= A:Ch.3 B:第3话",
		"B:第4话",
	}})
}

// MangaDex 上同一话常是一组写了卷、一组没写；没写卷的排在卷边界上，也仍是连续编号，不当成按卷重编。
func TestUnmarkedVolumeAtBoundaryIsContinuous(t *testing.T) {
	a := source(1, "白饭喵喵", "Vol.1 Ch.9 - 雨天|灯塔汉化", "Ch.10|夜航组", "Vol.2 Ch.10 - 晴天|灯塔汉化", "Vol.2 Ch.11|灯塔汉化")
	b := source(2, "白饭喵喵", "第9话", "第10话", "第11话")
	check(t, renderAll(Unify(1, []Source{a, b}, nil), a, b), [][]string{{
		"= A:Vol.1 Ch.9 - 雨天 B:第9话",
		"= A:Ch.10 A:Vol.2 Ch.10 - 晴天 B:第10话",
		"= A:Vol.2 Ch.11 B:第11话",
	}})
}

// 12. 同一来源里同号、扫描组相同或都没写：可能是重传也可能是拆分，拿不准，不悄悄并掉。
func TestSameScanlatorDuplicatesAreAmbiguous(t *testing.T) {
	a := source(1, "白饭喵喵", "第1话|灯塔汉化", "第2话|灯塔汉化", "第2话 修正版|灯塔汉化", "第3话", "第3话", "第4话|灯塔汉化")
	b := source(2, "白饭喵喵", "第1话", "第2话", "第3话", "第4话")
	check(t, renderAll(Unify(1, []Source{a}, nil), a), [][]string{{
		"A:第1话",
		"?1 A:第2话",
		"?1 A:第2话 修正版",
		"?2 A:第3话",
		"?2 A:第3话",
		"A:第4话",
	}})
	// 另一来源的同号章节也进冲突区，不知道它对的是哪一个
	check(t, renderAll(Unify(1, []Source{a, b}, nil), a, b), [][]string{{
		"= A:第1话 B:第1话",
		"?1 A:第2话",
		"?1 A:第2话 修正版",
		"?1 B:第2话",
		"?2 A:第3话",
		"?2 A:第3话",
		"?2 B:第3话",
		"= A:第4话 B:第4话",
	}})
}

// 5a. 小数话：号相同且副标题一致才并；副标题不同、或都没写，各自一行。
func TestDecimalsNeedEqualSubtitle(t *testing.T) {
	a := source(1, "灯塔之歌", "第10话", "第10.5话 海边的约定", "第11话", "第11.5话", "第12话")
	b := source(2, "灯塔之歌", "Ch.10", "Ch.10.5 - 海边的约定", "Ch.11", "Ch.11.5", "Ch.12")
	c := source(3, "灯塔之歌", "第10话", "第10.5话 山中小屋", "第11话", "第12话")
	check(t, renderAll(Unify(1, []Source{a, b, c}, nil), a, b, c), [][]string{{
		"= A:第10话 B:Ch.10 C:第10话",
		"= A:第10.5话 海边的约定 B:Ch.10.5 - 海边的约定",
		"C:第10.5话 山中小屋",
		"= A:第11话 B:Ch.11 C:第11话",
		"A:第11.5话",
		"B:Ch.11.5",
		"= A:第12话 B:Ch.12 C:第12话",
	}})
}

// 5b. 序章、番外、公告从不跨来源合并，按各自来源里的位置插入；「最终话」没写号，认不出第几话，同样只按位置排。
// 「第0话」写了号，是第 0 话，两边都写就并上。
func TestProloguesAndSpecialsNeverMerge(t *testing.T) {
	a := source(1, "白饭喵喵", "序章", "第1话", "第2话", "番外 夏日祭", "第3话", "新年特别篇", "第4话", "最终话")
	b := source(2, "白饭喵喵", "Prologue", "Ch.1", "Ch.2", "Extra", "Ch.3", "Omake", "Ch.4", "休刊公告", "单行本附录")
	u := Unify(1, []Source{a, b}, nil)
	check(t, renderAll(u, a, b), [][]string{{
		"A:序章",
		"B:Prologue",
		"= A:第1话 B:Ch.1",
		"= A:第2话 B:Ch.2",
		"A:番外 夏日祭",
		"B:Extra",
		"= A:第3话 B:Ch.3",
		"A:新年特别篇",
		"B:Omake",
		"= A:第4话 B:Ch.4",
		"A:最终话",
		"B:休刊公告",
		"B:单行本附录",
	}})
	if units, other := u.Sequences[0].Count(); units != 4 || other != 9 {
		t.Errorf("count %d chapters and %d others; want 4 chapters and 9 others", units, other)
	}
	kinds := map[string]Kind{"A:序章": Prologue, "B:Extra": Special, "A:最终话": Unknown, "B:休刊公告": Special}
	for i, line := range render(u.Sequences[0], a, b) {
		if want, ok := kinds[line]; ok && u.Sequences[0].Entries[i].Key.Kind != want {
			t.Errorf("%s was classified as %d; want %d", line, u.Sequences[0].Entries[i].Key.Kind, want)
		}
	}

	c := source(3, "白饭喵喵", "楔子", "第0话", "第1话", "第2话")
	d := source(4, "白饭喵喵", "第0话 预告", "Chapter 1 - Prologue", "Chapter 2 - 出发")
	check(t, renderAll(Unify(3, []Source{c, d}, nil), c, d), [][]string{{
		"C:楔子",
		"= C:第0话 D:第0话 预告",
		"= C:第1话 D:Chapter 1 - Prologue",
		"= C:第2话 D:Chapter 2 - 出发",
	}})
}

// 6. 整话对上拆开的上 / 下：不合并，三者进同一冲突区。两边拆法一样（上下、前后篇、10-1 / 10-2、(1) / (2)
// 都是拆成两部分）就逐部分并上；上 / 下对上 上 / 中 / 下 拆法不同，也进冲突区。
func TestWholeVersusParts(t *testing.T) {
	whole := source(1, "灯塔之歌", "第9话", "第10话", "第11话")
	halves := source(2, "灯塔之歌", "第9话", "第10话上", "第10话下", "第11话")
	u := Unify(1, []Source{whole, halves}, nil)
	check(t, renderAll(u, whole, halves), [][]string{{
		"= A:第9话 B:第9话",
		"?1 A:第10话",
		"?1 B:第10话上",
		"?1 B:第10话下",
		"= A:第11话 B:第11话",
	}})
	if units, other := u.Sequences[0].Count(); units != 3 || other != 0 {
		t.Errorf("conflict region counts %d chapters and %d others; want 3 chapters and 0 others", units, other)
	}

	for _, pair := range [][2]string{
		{"第10话 前篇", "第10话 后篇"},
		{"第10-1话", "第10-2话"},
		{"第10话(1)", "第10话(2)"},
		{"Chapter 10 Part 1", "Chapter 10 Part 2"},
		{"10上", "10下"},
	} {
		other := source(3, "灯塔之歌", "第9话", pair[0], pair[1], "第11话")
		check(t, renderAll(Unify(2, []Source{halves, other}, nil), halves, other), [][]string{{
			"= B:第9话 C:第9话",
			"= B:第10话上 C:" + pair[0],
			"= B:第10话下 C:" + pair[1],
			"= B:第11话 C:第11话",
		}})
	}

	thirds := source(3, "灯塔之歌", "第9话", "第10话 上", "第10话 中", "第10话 下", "第11话")
	check(t, renderAll(Unify(2, []Source{halves, thirds}, nil), halves, thirds), [][]string{{
		"= B:第9话 C:第9话",
		"?1 B:第10话上",
		"?1 B:第10话下",
		"?1 C:第10话 上",
		"?1 C:第10话 中",
		"?1 C:第10话 下",
		"= B:第11话 C:第11话",
	}})
}

// 只出了「下」、前面的部分没出现的，不知道是第几部分：不与写明的「上」合并，两边拆法不同进冲突区。
func TestLoneFinalPartStaysApart(t *testing.T) {
	upper := source(1, "灯塔之歌", "第9话", "第10话上", "第11话")
	lower := source(2, "灯塔之歌", "第9话", "第10话下", "第11话")
	check(t, renderAll(Unify(1, []Source{upper, lower}, nil), upper, lower), [][]string{{
		"= A:第9话 B:第9话",
		"?1 A:第10话上",
		"?1 B:第10话下",
		"= A:第11话 B:第11话",
	}})
	// 两边都只有「下」：同是最后一部分，照常合并
	other := source(3, "灯塔之歌", "第9话", "第10话 后篇", "第11话")
	check(t, renderAll(Unify(2, []Source{lower, other}, nil), lower, other), [][]string{{
		"= B:第9话 C:第9话",
		"= B:第10话下 C:第10话 后篇",
		"= B:第11话 C:第11话",
	}})
}

// 不带「第」「话」的「10-1」「10-2」也是拆分：与另一来源的整话拆法不同，进冲突区。
func TestBareHyphenatedParts(t *testing.T) {
	whole := source(1, "灯塔之歌", "第9话", "第10话", "第11话")
	bare := source(2, "灯塔之歌", "9", "10-1|甲组", "10-2|乙组", "11")
	check(t, renderAll(Unify(1, []Source{whole, bare}, nil), whole, bare), [][]string{{
		"= A:第9话 B:9",
		"?1 A:第10话",
		"?1 B:10-1",
		"?1 B:10-2",
		"= A:第11话 B:11",
	}})
}

// 每季重新编号、而且每话都拆开的来源：也认得出重新编号，两季的同号部分不当成同一话的两个版本。
func TestSplitOnlySeasonResetIsPerVolume(t *testing.T) {
	split := source(1, "灯塔之歌", "S1 E1 Part 1|甲组", "S1 E1 Part 2|甲组", "S2 E1 Part 1|乙组", "S2 E1 Part 2|乙组")
	u := Unify(1, []Source{split}, nil)
	if len(u.Sequences) != 1 || u.Sequences[0].Scheme != PerVolume {
		t.Fatalf("want one season-based sequence; got %d\n%s", len(u.Sequences), show(renderAll(u, split)))
	}
	if got := len(u.Sequences[0].Entries); got != 4 {
		t.Errorf("want 4 rows (two parts for each of two seasons); got %d\n%s", got, show(renderAll(u, split)))
	}
	for _, e := range u.Sequences[0].Entries {
		if e.Match != Single {
			t.Errorf("same-numbered parts from different seasons were treated as one chapter: %v\n%s", e, show(renderAll(u, split)))
		}
	}
}

// 两个来源里同一话的几部分先后相反：算交叉，不合并，免得把其中一个来源的部分顺序读反。
func TestReversedPartsCross(t *testing.T) {
	forward := source(1, "灯塔之歌", "Ch.9", "Ch.10 Part 1", "Ch.10 Part 2", "Ch.11")
	reversed := source(2, "灯塔之歌", "Ch.9", "Ch.10 Part 2", "Ch.10 Part 1", "Ch.11")
	u := Unify(1, []Source{forward, reversed}, nil)
	if got := members(u); !slices.EqualFunc(got, [][]int{{1}, {2}}, slices.Equal) {
		t.Errorf("members %v; want [[1] [2]]\n%s", got, show(renderAll(u, forward, reversed)))
	}
}

// 副标题证据按整话数：一话拆成三部分、各有副标题，也只算一处，不够让只收第二季的来源并进来。
func TestSplitSubtitlesCountOnce(t *testing.T) {
	parts := []string{"第1话 上 归来", "第1话 中 旧灯塔", "第1话 下 潮声", "第2话", "第3话"}
	whole := source(1, "灯塔之歌", parts...)
	second := source(2, "灯塔之歌 第二季", parts...)
	u := Unify(1, []Source{whole, second}, nil)
	if got := members(u); !slices.EqualFunc(got, [][]int{{1}, {2}}, slices.Equal) {
		t.Errorf("members %v; want [[1] [2]]\n%s", got, show(renderAll(u, whole, second)))
	}
}

// 每季里又按卷重新编号：季与卷都记下，不同卷的同号话不当成同一话的两个版本。
func TestVolumeResetWithinSeasons(t *testing.T) {
	src := source(1, "灯塔之歌", "S1 Vol.1 Ch.1|甲组", "S1 Vol.2 Ch.1|乙组", "S2 Vol.1 Ch.1|丙组", "S2 Vol.2 Ch.1|丁组")
	u := Unify(1, []Source{src}, nil)
	if len(u.Sequences) != 1 || len(u.Sequences[0].Entries) != 4 {
		t.Fatalf("want one sequence with 4 rows\n%s", show(renderAll(u, src)))
	}
	if units, _ := u.Sequences[0].Count(); units != 4 {
		t.Errorf("count %d chapters; want 4", units)
	}
	for _, e := range u.Sequences[0].Entries {
		if e.Match != Single {
			t.Errorf("same-numbered chapters from different volumes were treated as one chapter: %+v\n%s", e, show(renderAll(u, src)))
		}
	}
}

// 单行本每季从第 1 卷起：不同季的同号卷不当成同一卷的两个版本。
func TestVolumesResetBySeason(t *testing.T) {
	src := source(1, "灯塔之歌", "S1 Vol.1|甲组", "S1 Vol.2|甲组", "S2 Vol.1|乙组", "S2 Vol.2|乙组")
	u := Unify(1, []Source{src}, nil)
	if len(u.Sequences) != 1 || u.Sequences[0].Scheme != Volumes {
		t.Fatalf("want one volume sequence\n%s", show(renderAll(u, src)))
	}
	if units, _ := u.Sequences[0].Count(); units != 4 {
		t.Errorf("count %d volumes; want 4\n%s", units, show(renderAll(u, src)))
	}
}

// 挂进冲突区的两部分之间夹着番外：番外仍在两部分之间，不被挪到后一部分之后。
func TestAttachedPartsKeepInterveningChapter(t *testing.T) {
	whole := source(1, "灯塔之歌", "Ch.9", "Ch.10", "Ch.11")
	split := source(2, "灯塔之歌", "Ch.9", "Ch.10 Part 1", "番外 灯塔守", "Ch.10 Part 2", "Ch.11")
	check(t, renderAll(Unify(1, []Source{whole, split}, nil), whole, split), [][]string{{
		"= A:Ch.9 B:Ch.9",
		"?1 A:Ch.10",
		"?1 B:Ch.10 Part 1",
		"B:番外 灯塔守",
		"?1 B:Ch.10 Part 2",
		"= A:Ch.11 B:Ch.11",
	}})
}

// 副标题一致、会并上的小数话在两边位置相反：算交叉，不合并。
func TestReversedDecimalCrosses(t *testing.T) {
	a := source(1, "灯塔之歌", "Ch.1", "Ch.1.5 - 灯塔守", "Ch.2", "Ch.3")
	b := source(2, "灯塔之歌", "Ch.1", "Ch.2", "Ch.1.5 - 灯塔守", "Ch.3")
	u := Unify(1, []Source{a, b}, nil)
	if got := members(u); !slices.EqualFunc(got, [][]int{{1}, {2}}, slices.Equal) {
		t.Errorf("members %v; want [[1] [2]]\n%s", got, show(renderAll(u, a, b)))
	}
}

// 整话对上下篇进冲突区、另一边的小数话排在上下篇前面：并完会把这个来源的先后读反，不合并。
func TestDecimalBeforeConflictedPartsCrosses(t *testing.T) {
	a := source(1, "灯塔之歌", "Ch.9", "Ch.10", "Ch.10.5 灯塔守", "Ch.11")
	b := source(2, "灯塔之歌", "Ch.9", "Ch.10.5 灯塔守", "Ch.10 Part 1", "Ch.10 Part 2", "Ch.11")
	u := Unify(1, []Source{a, b}, nil)
	if got := members(u); !slices.EqualFunc(got, [][]int{{1}, {2}}, slices.Equal) {
		t.Errorf("members %v; want [[1] [2]]\n%s", got, show(renderAll(u, a, b)))
	}
}

// 两季拆法不同（第一季拆开、第二季整话）也认得出重新编号。
func TestSeasonResetAcrossSplitLayouts(t *testing.T) {
	src := source(1, "灯塔之歌", "S1 E1 Part 1", "S1 E1 Part 2", "S2 E1")
	u := Unify(1, []Source{src}, nil)
	if units, _ := u.Sequences[0].Count(); u.Sequences[0].Scheme != PerVolume || units != 2 {
		t.Errorf("numbering plan %d, count %d chapters; want season-based with 2 chapters\n%s", u.Sequences[0].Scheme, units, show(renderAll(u, src)))
	}
}

// 整体偏移只加在话号上：连载来源里零星的卷照原号合并。
func TestOffsetLeavesVolumesAlone(t *testing.T) {
	a := source(1, "灯塔之歌", "Vol.1", "Ch.101 - 出航", "Ch.102 - 雾中信号", "Ch.103 - 旧灯塔")
	b := source(2, "灯塔之歌 第二季", "Vol.1", "Ch.1 - 出航", "Ch.2 - 雾中信号", "Ch.3 - 旧灯塔")
	check(t, renderAll(Unify(1, []Source{a, b}, nil), a, b), [][]string{{
		"= A:Vol.1 B:Vol.1",
		"= A:Ch.101 - 出航 B:Ch.1 - 出航",
		"= A:Ch.102 - 雾中信号 B:Ch.2 - 雾中信号",
		"= A:Ch.103 - 旧灯塔 B:Ch.3 - 旧灯塔",
	}})
}

// 副标题里提到别的话（「第1话的后续」）不当话号：取名字里最靠前的那个。
func TestLeadingChapterMarkerWins(t *testing.T) {
	src := source(1, "灯塔之歌", "Ch.1|甲组", "Ch.2 - 第1话的后续|乙组", "Ch.3|甲组")
	u := Unify(1, []Source{src}, nil)
	if units, _ := u.Sequences[0].Count(); units != 3 {
		t.Errorf("count %d chapters; want 3\n%s", units, show(renderAll(u, src)))
	}
}

// 括号里的上 / 下后面直接接副标题也认作拆分，两半不当同一话的两个版本。
func TestBracketedPartBeforeSubtitle(t *testing.T) {
	src := source(1, "灯塔之歌", "第9话", "第10话（上）出航|甲组", "第10话（下）返航|乙组", "第11话")
	u := Unify(1, []Source{src}, nil)
	for _, e := range u.Sequences[0].Entries {
		if e.Match != Single {
			t.Fatalf("the first and second halves merged into one row\n%s", show(renderAll(u, src)))
		}
	}
	if e := u.Sequences[0].Entries[1]; e.Key.Kind != Part {
		t.Errorf("unexpected interpretation of chapter 10 (first half): %d", e.Key.Kind)
	}
}

// 每季里又按卷重编、新一季开头没写卷：不沿用上一季最后的卷。
func TestVolumeInheritanceResetsEachSeason(t *testing.T) {
	src := source(1, "灯塔之歌", "S1 Vol.1 Ch.1|甲组", "S1 Vol.2 Ch.1|甲组", "S2 Ch.1|甲组", "S2 Vol.2 Ch.1|乙组")
	u := Unify(1, []Source{src}, nil)
	if units, _ := u.Sequences[0].Count(); units != 4 {
		t.Errorf("count %d chapters; want 4\n%s", units, show(renderAll(u, src)))
	}
}

// 认不出的名字过半的来源：自己里面写明不同季的同号话仍分得开。
func TestOpaqueKeepsSeasons(t *testing.T) {
	src := source(1, "灯塔之歌", "S1 E1|甲组", "海边", "灯塔", "S2 E1|乙组", "归来")
	u := Unify(1, []Source{src}, nil)
	for _, e := range u.Sequences[0].Entries {
		if e.Match == Same {
			t.Fatalf("same-numbered chapters from different seasons were treated as one chapter\n%s", show(renderAll(u, src)))
		}
	}
}

// 同一来源里同号的几话中间隔着别的话：不当同一话的几个译本，标成拿不准。相邻的照常算译本。
func TestScatteredDuplicatesAreAmbiguous(t *testing.T) {
	src := source(1, "灯塔之歌", "第1话|甲组", "第2话|甲组", "第1话|乙组", "第3话|甲组", "第3话|乙组")
	u := Unify(1, []Source{src}, nil)
	var got []MatchKind
	for _, e := range u.Sequences[0].Entries {
		got = append(got, e.Match)
	}
	if want := []MatchKind{Ambiguous, Ambiguous, Single, Same}; !slices.Equal(got, want) {
		t.Errorf("got %v，want %v\n%s", got, want, show(renderAll(u, src)))
	}
}

// 同一来源里两个扫描组拆法不同（甲组两部分、乙组三部分）：同号的部分不当可互换的译本。
func TestMixedSplitLayoutsInOneSource(t *testing.T) {
	src := source(1, "灯塔之歌", "Ch.9|甲组", "Ch.10 Part 1|甲组", "Ch.10 Part 1|乙组", "Ch.10 Part 2|甲组", "Ch.10 Part 2|乙组", "Ch.10 Part 3|乙组", "Ch.11|甲组")
	u := Unify(1, []Source{src}, nil)
	for _, e := range u.Sequences[0].Entries {
		if e.Match == Same {
			t.Fatalf("parts split differently were treated as versions of the same chapter\n%s", show(renderAll(u, src)))
		}
	}
	// 拆法相同的照常算译本
	same := source(2, "灯塔之歌", "Ch.10 Part 1|甲组", "Ch.10 Part 1|乙组", "Ch.10 Part 2|甲组", "Ch.10 Part 2|乙组")
	for _, e := range Unify(2, []Source{same}, nil).Sequences[0].Entries {
		if e.Match != Same {
			t.Errorf("parts split the same way did not merge: %+v", e)
		}
	}
}

// 只有小数话在两季里重复：同样认出按季重编，两季的 1.5 话不当同一话的译本。
func TestDecimalRepeatsMarkSeasonReset(t *testing.T) {
	src := source(1, "灯塔之歌", "S1 E1|甲组", "S1 E1.5 出航|甲组", "S2 E1.5 返航|乙组", "S2 E2|乙组")
	u := Unify(1, []Source{src}, nil)
	for _, e := range u.Sequences[0].Entries {
		if e.Match == Same {
			t.Fatalf("chapter 1.5 from two seasons merged into one row\n%s", show(renderAll(u, src)))
		}
	}
}

// 7. 按季重新编号的来源与整部连续编号的来源不合并，各成一列；按季编号的几个来源之间照常合并。
func TestPerSeasonNumberingStaysApart(t *testing.T) {
	continuous := source(1, "灯塔之歌", numbered("第%d话", 1, 16)...)
	perSeason := source(2, "灯塔之歌", concat(numbered("第%d话", 1, 12), numbered("第二季 第%d话", 1, 4))...)
	english := source(3, "灯塔之歌", concat(numbered("Season 1 Chapter %d", 1, 12), numbered("Season 2 Chapter %d", 1, 4))...)
	short := source(4, "灯塔之歌", concat(numbered("S1 E%d", 1, 12), numbered("S2 E%d", 1, 3))...)
	u := Unify(1, []Source{continuous, perSeason, english, short}, nil)
	if got := members(u); !slices.EqualFunc(got, [][]int{{1}, {2, 3, 4}}, slices.Equal) {
		t.Fatalf("members %v; want [[1] [2 3 4]]\n%s", got, show(renderAll(u, continuous, perSeason, english, short)))
	}
	if u.Sequences[0].Scheme != Continuous || u.Sequences[1].Scheme != PerVolume {
		t.Errorf("unexpected numbering plans: %d, %d", u.Sequences[0].Scheme, u.Sequences[1].Scheme)
	}
	got := render(u.Sequences[1], continuous, perSeason, english, short)
	if len(got) != 16 || got[12] != "= B:第二季 第1话 C:Season 2 Chapter 1 D:S2 E1" || got[0] != "= B:第1话 C:Season 1 Chapter 1 D:S1 E1" {
		t.Errorf("unexpected sequence with per-season numbering:\n%s", strings.Join(got, "\n"))
	}
	if units, _ := u.Sequences[1].Count(); units != 16 {
		t.Errorf("per-season sequence counts %d chapters; want 16", units)
	}

	// 只收了第二季、从 S2 E1 起的来源：与连续编号的第 1 话不是同一话，没有副标题作证就不并
	s2 := source(5, "灯塔之歌", numbered("S2 E%d", 1, 4)...)
	if got := members(Unify(1, []Source{continuous, s2}, nil)); !slices.EqualFunc(got, [][]int{{1}, {5}}, slices.Equal) {
		t.Errorf("source has only season 2: members %v; want [[1] [5]]", got)
	}
}

// 8. 整体偏移：B 连续编号，第二季从 101 话起；A 只收第二季、从第 1 话起。
func TestWholeSeriesOffset(t *testing.T) {
	subtitles := []string{"归来", "旧灯塔", "雾中信号", "潮汐表", "最后的守夜人"}
	withTitles := func(format string, from int) []string {
		var out []string
		for i, s := range subtitles {
			out = append(out, fmt.Sprintf(format, from+i, s))
		}
		return out
	}
	b := source(2, "灯塔之歌", concat([]string{"第99话 告别", "第100话 第一季完"}, withTitles("第%d话 %s", 101))...)

	// 副标题有 3 处以上按 +100 对上、零偏移一处都对不上：认定偏移并上
	a := source(1, "灯塔之歌 第二季", withTitles("第%d话 %s", 1)...)
	check(t, renderAll(Unify(1, []Source{a, b}, nil), a, b), [][]string{{
		"B:第99话 告别",
		"B:第100话 第一季完",
		"= A:第1话 归来 B:第101话 归来",
		"= A:第2话 旧灯塔 B:第102话 旧灯塔",
		"= A:第3话 雾中信号 B:第103话 雾中信号",
		"= A:第4话 潮汐表 B:第104话 潮汐表",
		"= A:第5话 最后的守夜人 B:第105话 最后的守夜人",
	}})
	// 偏移与首选是谁无关
	if got := members(Unify(2, []Source{a, b}, nil)); !slices.EqualFunc(got, [][]int{{2, 1}}, slices.Equal) {
		t.Errorf("B preferred: members %v; want [[2 1]]", got)
	}

	// 只有 2 处副标题一致：不认偏移，A 写着第二季，不并
	two := source(1, "灯塔之歌 第二季", "第1话 归来", "第2话 旧灯塔", "第3话", "第4话", "第5话")
	if got := members(Unify(1, []Source{two, b}, nil)); !slices.EqualFunc(got, [][]int{{1}, {2}}, slices.Equal) {
		t.Errorf("two subtitle clues: members %v; want [[1] [2]]", got)
	}

	// 都没有副标题
	bare := source(2, "灯塔之歌", numbered("第%d话", 99, 105)...)
	noTitles := source(1, "灯塔之歌 第二季", numbered("第%d话", 1, 5)...)
	if got := members(Unify(1, []Source{noTitles, bare}, nil)); !slices.EqualFunc(got, [][]int{{1}, {2}}, slices.Equal) {
		t.Errorf("no subtitles, A indicates season 2: members %v; want [[1] [2]]", got)
	}
	// 作品名没写季，B 只收了 101 话以后：话号一处也不重叠，不并
	onlyS2 := source(2, "灯塔之歌", numbered("第%d话", 101, 105)...)
	plain := source(1, "灯塔之歌", numbered("第%d话", 1, 5)...)
	if got := members(Unify(1, []Source{plain, onlyS2}, nil)); !slices.EqualFunc(got, [][]int{{1}, {2}}, slices.Equal) {
		t.Errorf("no subtitles and no overlapping chapter numbers: members %v; want [[1] [2]]", got)
	}
	// 已知做不到：作品名与章节名都没写季、也没有副标题，B 又从第 1 话收起，这和「更新快慢不同」的数据一模一样，
	// 按零偏移并上（A 的第 1 话对 B 的第 1 话）。改了这条行为要看得见。
	full := source(2, "灯塔之歌", numbered("第%d话", 1, 105)...)
	u := Unify(1, []Source{plain, full}, nil)
	if got := members(u); !slices.EqualFunc(got, [][]int{{1, 2}}, slices.Equal) || u.Sequences[0].Entries[0].Match != Same {
		t.Errorf("no season clues: members %v; want a zero-offset merge into [[1 2]]", got)
	}
}

// 9. 单行本按卷与连载按话不合并，各成一列；几个单行本来源之间按卷合并，计数数卷。
func TestVolumesStayApartFromSerial(t *testing.T) {
	serial := source(1, "白饭喵喵", numbered("第%d话", 1, 20)...)
	tankobon := source(2, "白饭喵喵", numbered("第%d卷", 1, 4)...)
	english := source(3, "白饭喵喵", concat(numbered("Vol.%d", 1, 3), []string{"Vol.3 Extra"})...)
	u := Unify(1, []Source{serial, tankobon, english}, nil)
	if got := members(u); !slices.EqualFunc(got, [][]int{{1}, {2, 3}}, slices.Equal) {
		t.Fatalf("members %v; want [[1] [2 3]]", got)
	}
	check(t, [][]string{render(u.Sequences[1], serial, tankobon, english)}, [][]string{{
		"= B:第1卷 C:Vol.1",
		"= B:第2卷 C:Vol.2",
		"= B:第3卷 C:Vol.3",
		"C:Vol.3 Extra",
		"B:第4卷",
	}})
	if units, other := u.Sequences[1].Count(); u.Sequences[1].Scheme != Volumes || units != 4 || other != 1 {
		t.Errorf("volume sequence plan %d, count %d volumes and %d others; want 4 volumes and 1 other", u.Sequences[1].Scheme, units, other)
	}
}

// 10. 重制版：号相同、副标题全不同。没有内容就分不出，按零偏移并上（副标题不同不算反证）。改了这条行为要看得见。
func TestRemakeMergesByNumber(t *testing.T) {
	original := source(1, "灯塔之歌", "第1话 灯塔", "第2话 少年", "第3话 风暴")
	remake := source(2, "灯塔之歌（重制版）", "第1话 新的开始", "第2话 重逢", "第3话 风暴前夜")
	u := Unify(1, []Source{original, remake}, nil)
	if single, same, _ := matches(u.Sequences[0]); len(u.Sequences) != 1 || same != 3 || single != 0 {
		t.Errorf("unexpected remake sequence:\n%s", show(renderAll(u, original, remake)))
	}
}

// 11. 认不出的名字一个不丢，按来源顺序排；认不出的占多数时整个来源自成一列。
func TestUnparseableNamesKeepOrder(t *testing.T) {
	opaque := source(1, "雨夜书店", "勇者归来", "第?话", "雨夜", "★★★", "终章之后")
	mixed := source(2, "雨夜书店", "第1话", "雨夜", "第2话", "第??话", "第3话")
	other := source(3, "雨夜书店", "Ch.1", "Ch.2", "Ch.3")
	u := Unify(1, []Source{opaque, mixed, other}, nil)
	check(t, renderAll(u, opaque, mixed, other), [][]string{
		{"A:勇者归来", "A:第?话", "A:雨夜", "A:★★★", "A:终章之后"},
		{"= B:第1话 C:Ch.1", "B:雨夜", "= B:第2话 C:Ch.2", "B:第??话", "= B:第3话 C:Ch.3"},
	})
	if u.Sequences[0].Scheme != Opaque {
		t.Errorf("unparseable source uses numbering plan %d; want Opaque", u.Sequences[0].Scheme)
	}
}

// 13. 作品名里有数字：剥掉作品名后再认，书名里的数字不当话号。
func TestTitleDigitsAreNotChapterNumbers(t *testing.T) {
	a := source(1, "2001夜物语", "2001夜物语 1", "2001夜物语 2", "2001夜物语 3")
	b := source(2, "2001夜物语", "2001 夜物语 第1话", "2001 夜物语 第2话", "2001 夜物语 第3话")
	check(t, renderAll(Unify(1, []Source{a, b}, nil), a, b), [][]string{{
		"= A:2001夜物语 1 B:2001 夜物语 第1话",
		"= A:2001夜物语 2 B:2001 夜物语 第2话",
		"= A:2001夜物语 3 B:2001 夜物语 第3话",
	}})
}

// 重叠的话在两边先后不一致：不并。
func TestCrossingOrderStaysApart(t *testing.T) {
	a := source(1, "灯塔之歌", numbered("第%d话", 1, 5)...)
	b := source(2, "灯塔之歌", "第1话", "第2话", "第4话", "第3话", "第5话")
	if got := members(Unify(1, []Source{a, b}, nil)); !slices.EqualFunc(got, [][]int{{1}, {2}}, slices.Equal) {
		t.Errorf("members %v; want [[1] [2]]", got)
	}
}

// 重叠的整话少于 min(3, 较短一方的整话数) 不并；够了就并。
func TestOverlapThreshold(t *testing.T) {
	a := source(1, "灯塔之歌", numbered("第%d话", 1, 10)...)
	for _, c := range []struct {
		from, to int
		merged   bool
	}{
		{11, 20, false}, // 不重叠
		{10, 20, false}, // 重叠 1 话
		{8, 20, true},   // 重叠 3 话
		{1, 2, true},    // 较短一方只有 2 话，全重叠
	} {
		b := source(2, "灯塔之歌", numbered("Ch.%d", c.from, c.to)...)
		if got := len(Unify(1, []Source{a, b}, nil).Sequences) == 1; got != c.merged {
			t.Errorf("B covers chapters %d–%d: merged %v; want %v", c.from, c.to, got, c.merged)
		}
	}
}

// 合并不传递：每个来源按并入顺序只和已成形的序列比，并进第一条兼容的，之后不回头重比。
func TestMergeIsNotTransitive(t *testing.T) {
	a := source(1, "灯塔之歌", numbered("第%d话", 1, 10)...)
	b := source(2, "灯塔之歌", numbered("第%d话", 15, 30)...)
	c := source(3, "灯塔之歌", numbered("第%d话", 8, 20)...)
	// 并入顺序：A（首选），再 B（16 话）、C（13 话）。B 与 A 不重叠，自成一列；C 与 A 重叠 8–10 话，
	// 并进 A 的序列。C 与 B 也对得上，但 A、B 不因此并成一条
	u := Unify(1, []Source{a, b, c}, nil)
	if got := members(u); !slices.EqualFunc(got, [][]int{{1, 3}, {2}}, slices.Equal) {
		t.Errorf("members %v; want [[1 3] [2]]", got)
	}
}

// 14. 成员顺序打乱，结果不变。
func TestMemberOrderDoesNotMatter(t *testing.T) {
	srcs := []Source{
		source(1, "灯塔之歌", concat([]string{"序章"}, numbered("第%d话", 1, 12), []string{"番外"})...),
		source(2, "灯塔之歌", concat(numbered("Ch.%d", 1, 9), []string{"Ch.9.5 - 灯塔日常"}, numbered("Ch.%d", 10, 20))...),
		source(3, "灯塔之歌", concat(numbered("第%d话", 1, 9), []string{"第10话上", "第10话下"}, numbered("第%d话", 11, 15))...),
		source(4, "灯塔之歌", numbered("第%d卷", 1, 3)...),
		source(5, "灯塔之歌", "雨夜", "勇者归来"),
	}
	want := Unify(1, srcs, nil)
	for perm := range permutations(len(srcs)) {
		shuffled := make([]Source, len(srcs))
		for i, p := range perm {
			shuffled[i] = srcs[p]
		}
		if got := Unify(1, shuffled, nil); !equalUnified(got, want) {
			t.Fatalf("order %v changed the result:\n%s\nwant\n%s", perm, show(renderAll(got, srcs...)), show(renderAll(want, srcs...)))
		}
	}
}

func permutations(n int) func(func([]int) bool) {
	return func(yield func([]int) bool) {
		p := make([]int, n)
		for i := range p {
			p[i] = i
		}
		var rec func(k int) bool
		rec = func(k int) bool {
			if k == n {
				return yield(slices.Clone(p))
			}
			for i := k; i < n; i++ {
				p[k], p[i] = p[i], p[k]
				if !rec(k + 1) {
					return false
				}
				p[k], p[i] = p[i], p[k]
			}
			return true
		}
		rec(0)
	}
}

func equalUnified(a, b Unified) bool {
	return a.Partial == b.Partial && slices.EqualFunc(a.Sequences, b.Sequences, func(x, y Sequence) bool {
		return x.Scheme == y.Scheme && slices.Equal(x.Members, y.Members) && slices.EqualFunc(x.Entries, y.Entries, func(e, f Entry) bool {
			return e.Key == f.Key && e.Match == f.Match && e.Conflict == f.Conflict && slices.Equal(e.Versions, f.Versions)
		})
	})
}

// 15. 有成员没载入：标出 Partial，别的来源照常合并。
func TestMissingMemberOnlySetsPartial(t *testing.T) {
	a := source(1, "白饭喵喵", numbered("第%d话", 1, 10)...)
	b := source(2, "白饭喵喵", numbered("Ch.%d", 1, 30)...)
	c := source(3, "白饭喵喵", numbered("第%d卷", 1, 3)...)
	full := Unify(1, []Source{a, c}, nil)
	partial := Unify(1, []Source{a, c}, []int{2})
	if full.Partial || !partial.Partial {
		t.Errorf("Partial: all loaded %v, missing one %v", full.Partial, partial.Partial)
	}
	partial.Partial = false
	if !equalUnified(full, partial) {
		t.Errorf("missing member changed the merge:\n%s\nwant\n%s", show(renderAll(partial, a, b, c)), show(renderAll(full, a, b, c)))
	}
	// 首选没载入：第一条序列换成并入顺序里的第一个来源
	if got := members(Unify(2, []Source{a, c}, []int{2})); !slices.EqualFunc(got, [][]int{{1}, {3}}, slices.Equal) {
		t.Errorf("preferred member did not load: members %v", got)
	}
}

func TestIndexOf(t *testing.T) {
	a := source(1, "白饭喵喵", "序章", "第1话", "第2话")
	b := source(2, "白饭喵喵", "Ch.1", "Ch.2", "Ch.3")
	s := Unify(1, []Source{a, b}, nil).Sequences[0]
	for ref, want := range map[Ref]int{{1, 1001}: 0, {1, 1002}: 1, {2, 2001}: 1, {2, 2003}: 3, {3, 3001}: -1} {
		if got := s.IndexOf(ref); got != want {
			t.Errorf("IndexOf(%v) = %d，want %d", ref, got, want)
		}
	}
}
