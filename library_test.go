package main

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
		t.Errorf("排出来 %q，应为 %q", got, want)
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
		got := titles(shelf{category: allCategories, sort: "read", desc: desc}.apply(all, 0))
		want := []string{"晚", "早", "也没读过", "没读过"}
		if !desc {
			want = []string{"早", "晚", "也没读过", "没读过"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("desc=%v 排出来 %q，应为 %q（没读过的排最后，同值按书名）", desc, got, want)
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
		{"全部", shelf{category: allCategories}, []string{"A", "B", "C"}},
		{"默认分类含没分类的", shelf{category: 0}, []string{"B", "C"}},
		{"其他分类", shelf{category: 5}, []string{"A"}},
		{"搜作者", shelf{category: allCategories, query: " 张三 "}, []string{"A", "C"}},
		{"搜书名不分大小写", shelf{category: allCategories, query: "b"}, []string{"B"}},
		{"未读", shelf{category: allCategories, unread: true}, []string{"A", "C"}},
		{"未读且已下载", shelf{category: allCategories, unread: true, downloaded: true}, []string{"C"}},
	}
	for _, tc := range cases {
		tc.s.sort = "title"
		if got := titles(tc.s.apply(all, 0)); !slices.Equal(got, tc.want) {
			t.Errorf("%s：得到 %q，应为 %q", tc.name, got, tc.want)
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
			t.Errorf("parseSort(%q) = %q %v，应为 %q %v", c.in, k, d, c.key, c.desc)
		}
		if k, d := parseSort(formatSort(c.key, c.desc)); k != c.key || d != c.desc {
			t.Errorf("%q %v 存了再读回来变了", c.key, c.desc)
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

// 书库每帧都重新筛选排序，要远低于一帧的时间（约 16ms）。
func BenchmarkShelfApply(b *testing.B) {
	all := benchLibrary(2000)
	for _, s := range []shelf{
		{category: allCategories, sort: "title"},
		{category: allCategories, sort: "updated", desc: true},
		{category: 1, sort: "title", query: "作者1"},
	} {
		b.Run(s.sort+"/"+s.query, func(b *testing.B) {
			for b.Loop() {
				s.apply(all, 0)
			}
		})
	}
}
