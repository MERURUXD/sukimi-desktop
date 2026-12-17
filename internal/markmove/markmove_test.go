package markmove

import (
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 来源（Suwayomi）：图源 ID 就是 Mihon 图源 ID。作品 5、6 在源 7001，作品 9 在已卸掉的源 7009。
func suwayomi() Side {
	return Side{
		Origins: backend.OriginIndex{
			Manga: []backend.MangaOrigin{{ID: 5, Source: "7001", URL: "/m/fog"}, {ID: 6, Source: "7001", URL: "/m/star"}, {ID: 9, Source: "7009", URL: "/m/gone"}},
			Mihon: map[string][]string{"7001": {"7001"}, "7002": {"7002"}, "7009": {"7009"}},
		},
		Categories: []backend.Category{{ID: 0, Default: true}, {ID: 3, Name: "追更", Meta: map[string]string{"sukimi.shelf": "1"}}, {ID: 4, Name: "完结"}},
		Marks: map[string]string{
			"sukimi.later.5":      "1700000000",
			"sukimi.favorite.6":   "1700000001",
			"sukimi.tags.5":       `{"add":["治愈"],"hide":[]}`,
			"sukimi.nsfw.m.6":     "0",
			"sukimi.nsfw.c.4":     "1",
			"sukimi.nsfw.s.7002":  "1",
			"sukimi.later.9":      "1700000002", // 作品不在目标书库
			"sukimi.nsfw.s.7003":  "1",          // 目标没有这个图源
			"sukimi.nsfw.x.1":     "1",          // 认不出
			"sukimi.later.abc":    "1",          // 认不出
			"sukimi.favorite.007": "1",          // 前导零，网页版也不认
		},
	}
}

// 目标（Shiki）：自己的图源与作品编号；图源 41 答应 7001，42 答应 7002。
func shiki() Side {
	return Side{
		Origins: backend.OriginIndex{
			Manga: []backend.MangaOrigin{{ID: 105, Source: "41", URL: "/m/fog"}, {ID: 106, Source: "41", URL: "/m/star"}, {ID: 107, Source: "42", URL: "/m/fog"}},
			Mihon: map[string][]string{"41": {"7001"}, "42": {"7002"}},
		},
		Categories: []backend.Category{{ID: 0, Default: true}, {ID: 1, Name: "完结"}, {ID: 2, Name: "追更"}},
		Marks:      map[string]string{"sukimi.favorite.106": "1600000000"},
	}
}

func TestMakePreservesSourceNSFWOverrides(t *testing.T) {
	from, to := suwayomi(), shiki()
	from.Marks = map[string]string{"sukimi.nsfw.s.7001": "0", "sukimi.nsfw.s.7002": "1"}
	from.Categories = nil
	to.Marks["sukimi.nsfw.s.42"] = "0"
	p := Make(from, to, nil)
	want := []backend.MetaEntry{{Key: "sukimi.nsfw.s.41", Value: "0"}}
	if !slices.Equal(p.Set, want) || p.Moved != 1 || p.Kept != 1 {
		t.Fatalf("Migration should copy explicit off overrides and preserve existing off overrides at the destination: %+v", p)
	}
}

func TestMakeRekeysWhatItKnows(t *testing.T) {
	p := Make(suwayomi(), shiki(), nil)
	got := map[string]string{}
	for _, e := range p.Set {
		got[e.Key] = e.Value
	}
	want := map[string]string{
		"sukimi.later.105":  "1700000000",
		"sukimi.tags.105":   `{"add":["治愈"],"hide":[]}`,
		"sukimi.nsfw.m.106": "0",
		"sukimi.nsfw.c.1":   "1",
		"sukimi.nsfw.s.42":  "1",
	}
	if len(got) != len(want) {
		t.Fatalf("Wrote %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if !slices.Equal(p.Shelve, []int{2}) {
		t.Errorf("Shelved state: %v", p.Shelve)
	}
	// 特别关心 106 目标上已有，不覆盖
	if p.Moved != 6 || p.Kept != 1 || p.Unmatched != 2 || p.Unknown != 3 {
		t.Errorf("Counts: %+v", p)
	}
	for _, e := range p.Set {
		if strings.Contains(e.Key, ".5") && !strings.Contains(e.Key, "105") {
			t.Errorf("Copied the source work ID unchanged: %s", e.Key)
		}
	}
}

// 搬完再搬一次什么也不写。
func TestMakeTwiceWritesNothing(t *testing.T) {
	from, to := suwayomi(), shiki()
	p := Make(from, to, nil)
	for _, e := range p.Set {
		to.Marks[e.Key] = e.Value
	}
	for i, c := range to.Categories {
		if slices.Contains(p.Shelve, c.ID) {
			to.Categories[i].Meta = map[string]string{"sukimi.shelf": "1"}
		}
	}
	again := Make(from, to, nil)
	if len(again.Set) != 0 || len(again.Shelve) != 0 || again.Moved != 0 || again.Kept != p.Moved+p.Kept {
		t.Fatalf("Second run returned %+v", again)
	}
}

// 名字重了的分类哪边都不对上。
func TestMakeSkipsAmbiguousCategories(t *testing.T) {
	from, to := suwayomi(), shiki()
	to.Categories = append(to.Categories, backend.Category{ID: 9, Name: "完结"})
	p := Make(from, to, nil)
	if slices.ContainsFunc(p.Set, func(e backend.MetaEntry) bool { return strings.HasPrefix(e.Key, "sukimi.nsfw.c.") }) {
		t.Fatalf("Matched an ambiguous category name: %v", p.Set)
	}
}

// 书库对不上的作品（作品 9）由 Unplaced 列出，调用方另外找来对应的目标作品后，它的标记照样换键写过去。
func TestMakeUsesFoundManga(t *testing.T) {
	from, to := suwayomi(), shiki()
	if got := Unplaced(from, to); !slices.Equal(got, []int{9}) {
		t.Fatalf("Unplaced = %v", got)
	}
	before := Make(from, to, nil)
	p := Make(from, to, map[int]int{9: 120})
	if p.Moved != before.Moved+1 || p.Unmatched != before.Unmatched-1 {
		t.Fatalf("moved %d→%d, unmatched %d→%d", before.Moved, p.Moved, before.Unmatched, p.Unmatched)
	}
	if !slices.ContainsFunc(p.Set, func(e backend.MetaEntry) bool { return e.Key == "sukimi.later.120" && e.Value == "1700000002" }) {
		t.Fatalf("set = %+v", p.Set)
	}
}
