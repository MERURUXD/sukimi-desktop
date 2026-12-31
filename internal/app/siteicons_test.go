package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestWebsiteIcons(t *testing.T) {
	resetEpoch()
	a := &app{cfg: &config{}}
	b := &browse{}
	a.browse = b
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			a.sourceRow(zh, b, &source{id: "1", name: "拷貝漫畫", ext: "拷貝漫畫", icon: "/old-copy"})
			a.extRow(zh, &extension{pkg: "zaimanhua", name: "zaimanhua", icon: "/old-zai"})
			a.sourceRow(zh, b, &source{id: "2", name: "再漫画测试", ext: "other", icon: "/other"})
			for _, name := range []string{"Bangumi", "AniList", "MyAnimeList", "MangaUpdates", "Kitsu", "Shikimori", "MangaBaka", "Unknown"} {
				trackerBadge(name, 30)
			}
		})
	}, 600, 500)
	tt.Frame()
	checkReactiveInvariants(t, tt)
	if len(a.icons) != 1 || a.icons["/other"] == nil {
		t.Errorf("only an unrecognized source should use the remote icon cache, got %v", a.icons)
	}
	texts := tt.Texts()
	for _, initial := range []string{"拷", "z", "B", "A", "M", "K", "S"} {
		if slices.Contains(texts, initial) {
			t.Errorf("still showing initial %q for a known site", initial)
		}
	}
	for _, fallback := range []string{"再", "U"} {
		if !slices.Contains(texts, fallback) {
			t.Errorf("missing fallback %q", fallback)
		}
	}
}
