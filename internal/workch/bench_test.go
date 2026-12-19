package workch

import (
	"fmt"
	"testing"
)

func benchSources(n int, numSources int) []Source {
	if n == 0 {
		srcs := make([]Source, numSources)
		for i := range srcs {
			srcs[i] = Source{Manga: i + 1, Title: "灯塔之歌"}
		}
		return srcs
	}
	var a, en, md []string
	for i := 1; i <= n; i++ {
		title := subtitlePool[i%len(subtitlePool)] + fmt.Sprint(i)
		a = append(a, fmt.Sprintf("第%d话 %s", i, title))
		en = append(en, fmt.Sprintf("Vol.%d Ch.%d - %s", i/10+1, i, title))
		md = append(md, fmt.Sprintf("Ch.%d|甲组", i))
		if i%50 == 0 {
			a = append(a, "番外 "+title)
			en = append(en, fmt.Sprintf("Ch.%d.5 - %s", i, title))
		}
	}
	all := []Source{source(1, "灯塔之歌", a...), source(2, "灯塔之歌", en...), source(3, "灯塔之歌", md...)}
	return all[:numSources]
}

func BenchmarkCombinedEmpty(b *testing.B) {
	srcs := benchSources(0, 3)
	for b.Loop() {
		_, _ = UnifyWithHeads(1, srcs, nil)
	}
}

func BenchmarkCombinedTypical(b *testing.B) {
	srcs := benchSources(100, 2)
	for b.Loop() {
		_, _ = UnifyWithHeads(1, srcs, nil)
	}
}

func BenchmarkCombined3x1000(b *testing.B) {
	srcs := benchSources(1000, 3)
	for b.Loop() {
		_, _ = UnifyWithHeads(1, srcs, nil)
	}
}

func BenchmarkHeadsEmpty(b *testing.B) {
	src := benchSources(0, 1)[0]
	for b.Loop() {
		_ = Heads(src)
	}
}

func BenchmarkHeadsTypical(b *testing.B) {
	src := benchSources(100, 1)[0]
	for b.Loop() {
		_ = Heads(src)
	}
}

func BenchmarkHeads1x1000(b *testing.B) {
	src := benchSources(1000, 1)[0]
	for b.Loop() {
		_ = Heads(src)
	}
}

func BenchmarkUnifyEmpty(b *testing.B) {
	srcs := benchSources(0, 3)
	for b.Loop() {
		_ = Unify(1, srcs, nil)
	}
}

func BenchmarkUnifyTypical(b *testing.B) {
	srcs := benchSources(100, 2)
	for b.Loop() {
		_ = Unify(1, srcs, nil)
	}
}
