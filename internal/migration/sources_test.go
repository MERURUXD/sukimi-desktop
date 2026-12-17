package migration

import (
	"slices"
	"testing"
)

func TestSources(t *testing.T) {
	en := Source{ID: "en-source", Lang: "en"}
	zh := Source{ID: "zh-source", Lang: "zh"}
	tw := Source{ID: "tw-source", Lang: "ZH-tw"}
	all := Source{ID: "multi-source", Lang: "ALL"}
	local := Source{ID: "0", Lang: "zh"}
	current := Source{ID: "current", Lang: "zh-CN"}
	for _, tt := range []struct {
		name  string
		input []Source
		lang  string
		all   bool
		want  []Source
	}{
		{"语言基底相同或多语言，保留输入顺序", []Source{en, tw, local, all, current, zh}, "zh-CN", false, []Source{tw, all, zh}},
		{"全部语言也排除本地和当前图源", []Source{en, tw, local, current, all}, "zh-CN", true, []Source{en, tw, all}},
		{"没有同语就回退到其他图源", []Source{en, local, current}, "zh-CN", false, []Source{en}},
		{"多语言图源本身就是同语候选", []Source{en, all}, "ja", false, []Source{all}},
		{"未提供语言则不限语言", []Source{en, all}, "", false, []Source{en, all}},
		{"没有候选时返回空列表", []Source{local, current}, "zh-CN", false, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Sources(tt.input, current.ID, tt.lang, tt.all); !slices.Equal(got, tt.want) {
				t.Fatalf("Candidate sources = %+v, want %+v", got, tt.want)
			}
		})
	}
}
