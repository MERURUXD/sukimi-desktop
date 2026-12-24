package workch

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

var subtitlePool = []string{"出航", "雾中信号", "旧灯塔", "潮汐表", "守夜人", "归来", "雨夜", "白饭", "猫的早晨", "远方来信", "风暴", "海图"}

// randomSource generates fictional chapters with varied number spellings, gaps, extras, prologues, fractions, splits, duplicates and unrecognized names.
// Numbers are mostly ascending. Generating subtitles from chapter numbers gives different sources matching subtitles.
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
	case 0: // Collected volumes.
		for v := 1; v <= 1+r.IntN(8); v++ {
			names = append(names, fmt.Sprintf("第%d卷", v))
		}
	case 1: // Restart chapter numbering each season.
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
			case k < 8: // Omit this chapter.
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
			case k < 17: // Entries that share the chapter's number.
				names = append(names, fmt.Sprintf("推图%02d", n))
			case k < 20:
				names = append(names, fmt.Sprintf("人气投票%d", n), fmt.Sprintf("推图%d", n))
			}
		}
	}
	// Simulate an upload-order mix-up. A merged sequence must still respect this source's ordering.
	if len(names) > 2 && r.IntN(4) == 0 {
		i := r.IntN(len(names) - 1)
		names[i], names[i+1] = names[i+1], names[i]
	}
	// Some sources list their chapters label by label, repeating a few names in a shorter run at the front.
	if r.IntN(5) == 0 {
		label := []string{"|丁组", ""}[r.IntN(2)]
		var early []string
		for i, n := range names {
			n, _, _ = strings.Cut(n, "|")
			names[i] = n + label
			if len(early) < 4 && r.IntN(3) == 0 {
				early = append(early, n+"|丙组")
			}
		}
		names = append(early, names...)
	}
	return source(manga, "灯塔之歌", names...)
}

// Three sources provide 1,000 chapters each: continuous numbering with subtitles, English labels, and MangaDex-style versions, with extras and fractions.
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
	// Check that the benchmark measures a real merge: one sequence with 1,000 three-version rows, 20 extras from A and 20 fractional chapters from B.
	u := Unify(1, srcs, nil)
	if _, same, _ := matches(u.Sequences[0]); len(u.Sequences) != 1 || same != 1000 || len(u.Sequences[0].Entries) != 1040 {
		b.Fatalf("%d sequences; first sequence has %d rows and %d Same results", len(u.Sequences), len(u.Sequences[0].Entries), same)
	}
	for b.Loop() {
		Unify(1, srcs, nil)
	}
}
