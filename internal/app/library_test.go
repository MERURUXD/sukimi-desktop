package app

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func titles(ms []*manga) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.title)
	}
	return out
}

func TestNaturalCompare(t *testing.T) {
	got := []string{"第 10 话", "第 2 话", "B", "a", "第 02 话x", "第 1 话"}
	slices.SortFunc(got, naturalCompare)
	want := []string{"a", "B", "第 1 话", "第 2 话", "第 02 话x", "第 10 话"}
	if !slices.Equal(got, want) {
		t.Errorf("Sorted order = %q, want %q", got, want)
	}
}

func TestNaturalCompareSharedPrefix(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"星海巡游 第 19 话", "星海巡游 第 100 话", -1},
		{"星海巡游 0002", "星海巡游 2", 0},
		{"巡游🪐 Édition 8", "巡游🪐 édition 02", 1},
		{"巡游K 03", "巡游K 3", 0},
		{"星海", "星海巡游", -1},
		{"\xff第 9 话", "\ufffd第 10 话", -1}, // Same decoded rune, different widths.
	} {
		if got, back := naturalCompare(tc.a, tc.b), naturalCompare(tc.b, tc.a); got != tc.want || back != -tc.want {
			t.Errorf("compare %q and %q = %d, reversed = %d, want %d and %d", tc.a, tc.b, got, back, tc.want, -tc.want)
		}
	}
}

func TestShelfSortsMissingValuesLast(t *testing.T) {
	all := []*manga{
		{title: "没读过", read: 0},
		{title: "早", read: 100},
		{title: "晚", read: 300},
		{title: "也没读过", read: 0},
	}
	for _, desc := range []bool{true, false} {
		got := titles(shelf{sort: "read", desc: desc}.apply(all))
		want := []string{"晚", "早", "也没读过", "没读过"}
		if !desc {
			want = []string{"早", "晚", "也没读过", "没读过"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("desc=%v: sorted order = %q, want %q (unread works last, ties by title)", desc, got, want)
		}
	}
}

func TestShelfFilters(t *testing.T) {
	all := []*manga{
		{title: "A", author: "张三", categories: []int{5}, unread: 2},
		{title: "B", author: "李四", downloaded: 1},
		{title: "C", author: "张三", categories: []int{0}, unread: 1, downloaded: 3},
	}
	for _, m := range all {
		m.search = strings.ToLower(m.title + "\n" + m.author)
	}
	cases := []struct {
		name string
		s    shelf
		want []string
	}{
		{"全部", shelf{}, []string{"A", "B", "C"}},
		{"搜作者", shelf{query: " 张三 "}, []string{"A", "C"}},
		{"搜书名不分大小写", shelf{query: "b"}, []string{"B"}},
	}
	for _, tc := range cases {
		tc.s.sort = "title"
		if got := titles(tc.s.apply(all)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseSort(t *testing.T) {
	cases := []struct {
		in   string
		key  string
		desc bool
	}{
		{"", "updated", true},
		{"title", "title", false},
		{"title:desc", "title", true},
		{"read:asc", "read", false},
		{"bogus:asc", "updated", false},
	}
	for _, c := range cases {
		if k, d := parseSort(c.in); k != c.key || d != c.desc {
			t.Errorf("parseSort(%q) = %q %v, want %q %v", c.in, k, d, c.key, c.desc)
		}
		if k, d := parseSort(formatSort(c.key, c.desc)); k != c.key || d != c.desc {
			t.Errorf("%q %v changed after save and reload", c.key, c.desc)
		}
	}
}

func benchLibrary(n int) []*manga {
	all := make([]*manga, n)
	for i := range all {
		all[i] = &manga{
			id: i, title: "某某漫画系列第 " + strconv.Itoa(n-i) + " 卷", author: "作者" + strconv.Itoa(i%50),
			categories: []int{i % 4}, unread: i % 7, updated: int64(i * 37 % 1000),
		}
		all[i].search = strings.ToLower(all[i].title + "\n" + all[i].author)
	}
	return all
}

// Library filters and sorts each frame, so this must take far less than one frame (about 16 ms).
func BenchmarkShelfApply(b *testing.B) {
	all := benchLibrary(2000)
	for _, s := range []shelf{
		{sort: "title"},
		{sort: "updated", desc: true},
		{sort: "title", query: "作者1"},
	} {
		b.Run(s.sort+"/"+s.query, func(b *testing.B) {
			for b.Loop() {
				s.apply(all)
			}
		})
	}
}

// Exercise different prefixes as well as volume numbers within a series.
func BenchmarkShelfMixedTitles(b *testing.B) {
	words := []string{"远方", "雪原", "星", "灯塔", "白昼", "初夏", "港口", "空", "青", "旅", "光", "森", "アルバム", "Luna", "Day", "山"}
	all := benchLibrary(2000)
	for i, m := range all {
		k := i * 73 % len(all)
		m.title = words[k%len(words)] + words[k/len(words)%len(words)] + " " + strconv.Itoa(k/(len(words)*len(words))+1)
	}
	s := shelf{sort: "title"}
	b.ReportAllocs()
	for b.Loop() {
		s.apply(all)
	}
}
