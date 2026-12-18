package marks

import (
	"maps"
	"slices"
	"testing"
)

func TestParseTagsFollowsWeb(t *testing.T) {
	got := ParseTags(map[string]string{
		"sukimi.tags.1":  `{"add":["  热血   少年 ","热血 少年",3,"Romance"],"hide":["连载中"]}`,
		"sukimi.tags.2":  `{"add":[],"hide":[]}`, // Ignore empty entries.
		"sukimi.tags.3":  `坏值`,
		"sukimi.tags.4":  `[1,2]`,
		"sukimi.tags.0":  `{"add":["零"]}`,
		"sukimi.tags.x":  `{"add":["坏键"]}`,
		"sukimi.tags.07": `{"add":["前导零"]}`,
		"sukimi.tags.7":  `{"add":["规范的"]}`,
	})
	want := map[int]TagEdit{
		1: {Add: []string{"热血 少年", "Romance"}, Hide: []string{"连载中"}},
		7: {Add: []string{"规范的"}},
	}
	if !maps.EqualFunc(got, want, func(a, b TagEdit) bool { return slices.Equal(a.Add, b.Add) && slices.Equal(a.Hide, b.Hide) }) {
		t.Fatalf("%+v", got)
	}
}

func TestTagEditsLikeWeb(t *testing.T) {
	genre := []string{"Romance", "连载中", "romance", "校园"}
	e := HideSource(TagEdit{}, "连载中", true)
	e = AddTag(e, "治愈")
	e = AddTag(e, "治愈 ") // Duplicate.
	if got := TagsOf(genre, e); !slices.Equal(got, []string{"Romance", "校园", "治愈"}) {
		t.Fatalf("TagsOf %v", got)
	}
	e = AddTag(e, "连载中") // Matching a hidden source tag makes it visible again.
	if len(e.Hide) != 0 || slices.Contains(e.Add, "连载中") {
		t.Fatalf("Unexpected hidden value from AddTag: %+v", e)
	}
	if got := FilterTags(genre, AddTag(e, "完结")); !slices.Equal(got, []string{"恋爱", "校园", "治愈", "完结"}) {
		t.Fatalf("FilterTags %v", got)
	}
	if got := SerializeTags(TagEdit{Add: []string{"<b>&"}}); got != `{"add":["<b>&"],"hide":[]}` {
		t.Fatalf("Serialize %s", got)
	}
	if SerializeTags(RemoveTag(TagEdit{Add: []string{"A"}}, "a")) != "" {
		t.Fatal("Removing all tags should delete the key")
	}
	if got := RenameTag(TagEdit{Add: []string{"甲", "乙"}}, "甲", "乙"); !slices.Equal(got.Add, []string{"乙"}) {
		t.Fatalf("Unexpected merge result: %v", got.Add)
	}
	if CleanTag("一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十多出来") != "一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十" {
		t.Fatal("Result was not capped at 30")
	}
	if !MatchTags([]string{"恋爱"}, map[string]int{"恋爱": 1, "恐怖": 2}) || MatchTags([]string{"恋爱", "恐怖"}, map[string]int{"恐怖": 2}) ||
		MatchTags([]string{"日常"}, map[string]int{"恋爱": 1}) {
		t.Fatal("MatchTags")
	}
	usage := TagUsage(map[int]TagEdit{2: {Add: []string{"b", "A"}}, 1: {Add: []string{"a"}}})
	if !slices.Equal(usage, []TagCount{{"a", 2}, {"b", 1}}) {
		t.Fatalf("TagUsage %v", usage)
	}
}
