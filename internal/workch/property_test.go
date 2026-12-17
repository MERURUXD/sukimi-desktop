package workch

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

var subtitlePool = []string{"出航", "雾中信号", "旧灯塔", "潮汐表", "守夜人", "归来", "雨夜", "白饭", "猫的早晨", "远方来信", "风暴", "海图"}

// randomSource 造一个随机的虚构来源：混着各种写法、缺话、番外、序章、小数话、拆分、重复与认不出的名字。
// 章节大体按话号先后排，同一话号的副标题按号取，好让不同来源之间有一致的副标题。
func randomSource(r *rand.Rand, manga int) Source {
	styles := []func(n int) string{
		func(n int) string { return fmt.Sprintf("第%d话", n) },
		func(n int) string { return fmt.Sprintf("Ch.%d", n) },
		func(n int) string { return fmt.Sprintf("Chapter %d - %s", n, subtitlePool[n%len(subtitlePool)]) },
		func(n int) string { return fmt.Sprintf("#%d", n) },
		func(n int) string { return fmt.Sprintf("第%d話 %s", n, subtitlePool[(n*7)%len(subtitlePool)]) },
		func(n int) string { return fmt.Sprintf("Vol.%d Ch.%d", n/10+1, n) },
	}
	style := styles[r.IntN(len(styles))]
	var names []string
	switch r.IntN(10) {
	case 0: // 单行本
		for v := 1; v <= 1+r.IntN(8); v++ {
			names = append(names, fmt.Sprintf("第%d卷", v))
		}
	case 1: // 按季重新编号
		for s := 1; s <= 2; s++ {
			for n := 1; n <= 3+r.IntN(8); n++ {
				names = append(names, fmt.Sprintf("S%d E%d", s, n))
			}
		}
	default:
		if r.IntN(5) == 0 {
			names = append(names, "序章")
		}
		from := 1 + r.IntN(15)
		for n := from; n <= from+r.IntN(40); n++ {
			switch k := r.IntN(100); {
			case k < 8: // 缺话
			case k < 12:
				names = append(names, style(n)+" 上", style(n)+" 下")
			case k < 16:
				names = append(names, style(n)+"|甲组", style(n)+"|乙组")
			case k < 19:
				names = append(names, style(n), style(n))
			default:
				names = append(names, style(n))
			}
			switch k := r.IntN(100); {
			case k < 4:
				names = append(names, fmt.Sprintf("第%d.5话 %s", n, subtitlePool[n%len(subtitlePool)]))
			case k < 7:
				names = append(names, "番外 "+subtitlePool[r.IntN(len(subtitlePool))])
			case k < 9:
				names = append(names, "休刊公告")
			case k < 11:
				names = append(names, subtitlePool[r.IntN(len(subtitlePool))]+"？")
			}
		}
	}
	// 偶尔有来源把相邻两话排反（上传顺序错乱）：合并后这个来源自己的先后仍不能变
	if len(names) > 2 && r.IntN(4) == 0 {
		i := r.IntN(len(names) - 1)
		names[i], names[i+1] = names[i+1], names[i]
	}
	return source(manga, "灯塔之歌", names...)
}

// 随机样本上的不变量：每个实际章节恰好出现一次，三态与版本数一致，冲突区只在 Ambiguous 上，
// 键在序列里唯一，IndexOf 与行一致，按号排的来源在序列里先后不变，成员顺序不影响结果。
func TestRandomSourcesKeepInvariants(t *testing.T) {
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 0))
		srcs := make([]Source, 1+r.IntN(5))
		for i := range srcs {
			srcs[i] = randomSource(r, i+1)
		}
		primary := 1 + r.IntN(len(srcs))
		u := Unify(primary, srcs, nil)
		fail := func(format string, args ...any) {
			t.Helper()
			t.Fatalf("Seed %d: %s\n%s", seed, fmt.Sprintf(format, args...), show(renderAll(u, srcs...)))
		}

		seen := map[Ref]int{}
		for _, s := range u.Sequences {
			keys := map[Key]bool{}
			for i, e := range s.Entries {
				switch {
				case e.Match == Same && len(e.Versions) < 2, e.Match != Same && len(e.Versions) != 1:
					fail("row %d has an unexpected version count of %d for match kind %d", i, len(e.Versions), e.Match)
				case (e.Conflict != 0) != (e.Match == Ambiguous):
					fail("row %d has an unexpected conflict region %d for match kind %d", i, e.Conflict, e.Match)
				case keys[e.Key]:
					fail("row %d repeats key %+v", i, e.Key)
				}
				keys[e.Key] = true
				for _, v := range e.Versions {
					seen[v]++
					if s.IndexOf(v) != i {
						fail("IndexOf(%v) = %d, but the entry is at row %d", v, s.IndexOf(v), i)
					}
				}
			}
		}
		total := 0
		for _, src := range srcs {
			total += len(src.Chapters)
			for _, c := range src.Chapters {
				if n := seen[Ref{src.Manga, c.ID}]; n != 1 {
					fail("%s (%d) appears %d times", c.Name, c.ID, n)
				}
			}
		}
		if len(seen) != total {
			fail("result has %d versions, but input has %d", len(seen), total)
		}

		// 同一来源里同号同拆分的几话聚在第一次出现处，只看每个逻辑章节第一次出现的那一话
		for _, src := range srcs {
			for _, s := range u.Sequences {
				if !slices.Contains(s.Members, src.Manga) {
					continue
				}
				last := -1
				for _, l := range profileOf(src).locals {
					at := s.IndexOf(l.chs[0].ref)
					if at < last {
						fail("source %d chapter %d is ordered before the preceding chapter", src.Manga, l.chs[0].ref.Chapter)
					}
					last = at
				}
			}
		}

		shuffled := slices.Clone(srcs)
		r.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		if !equalUnified(Unify(primary, shuffled, nil), u) {
			fail("result changes when source members are shuffled")
		}
	}
}

// 3 个来源各 1000 话：带副标题的连续编号、英文写法、MangaDex 式两组各一份，夹着番外与小数话。
func BenchmarkUnify3x1000(b *testing.B) {
	var a, en, md []string
	for n := 1; n <= 1000; n++ {
		title := subtitlePool[n%len(subtitlePool)] + fmt.Sprint(n)
		a = append(a, fmt.Sprintf("第%d话 %s", n, title))
		en = append(en, fmt.Sprintf("Vol.%d Ch.%d - %s", n/10+1, n, title))
		md = append(md, fmt.Sprintf("Ch.%d|甲组", n))
		if n%50 == 0 {
			a = append(a, "番外 "+title)
			en = append(en, fmt.Sprintf("Ch.%d.5 - %s", n, title))
		}
	}
	srcs := []Source{source(1, "灯塔之歌", a...), source(2, "灯塔之歌", en...), source(3, "灯塔之歌", md...)}
	// 先确认量的是真合并：一条序列，1000 行三个版本，另有 A 的 20 个番外与 B 的 20 个小数话
	u := Unify(1, srcs, nil)
	if _, same, _ := matches(u.Sequences[0]); len(u.Sequences) != 1 || same != 1000 || len(u.Sequences[0].Entries) != 1040 {
		b.Fatalf("%d sequences; first sequence has %d rows and %d Same results", len(u.Sequences), len(u.Sequences[0].Entries), same)
	}
	for b.Loop() {
		Unify(1, srcs, nil)
	}
}
