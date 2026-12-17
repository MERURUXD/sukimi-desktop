package app

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func TestMenuMatchesWordStartsFirst(t *testing.T) {
	labels := []string{"18 分", "8 分", "80 分", "Score: 85", "不评分", "第12话"}
	got := menuMatches(len(labels), func(i int) string { return labels[i] }, " 8")
	want := []int{1, 2, 3, 0}
	if !slices.Equal(got, want) {
		t.Errorf("搜「8」得到 %v，应为词首命中在前、各档保持原序 %v", got, want)
	}
	if got := menuMatches(len(labels), func(i int) string { return labels[i] }, "12"); !slices.Equal(got, []int{5}) {
		t.Errorf("汉字后面的数字也算词首：得到 %v", got)
	}
	if got := menuMatches(3, func(i int) string { return labels[i] }, ""); !slices.Equal(got, []int{0, 1, 2}) {
		t.Errorf("空搜索应列出全部：得到 %v", got)
	}
}

// 百分制评分有 101 项，菜单顶上带搜索框：打字筛出、回车选第一项，Esc 先清空再关菜单，重开时搜索已清空。
func TestTrackScoreMenuSearch(t *testing.T) {
	heavyTest(t)
	scores := make([]string, 101)
	for i := range scores {
		scores[i] = strconv.Itoa(i)
	}
	h := trackPanelHarness(t, []apitest.Tracker{{ID: 2, Name: "AniList", IsLoggedIn: true, Scores: scores,
		Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}}})
	h.fake.SetTracks([]apitest.Track{{ID: 6, TrackerID: 2, MangaID: 1, RemoteID: "21", Title: "Kakuu Sakuhin", Status: 1, TotalChapters: 3}})
	act(func() { h.a.loadMangaTracks(1) })()
	h.until("已绑定", func() bool { return len(h.a.mangaTracking(1).records) == 1 })
	act(func() { h.a.openTrackSheet(trackSheetEdit, 1, 2, 6) })()
	h.until("编辑", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	picker := zh.SettingsPickerAria(zh.TrackingRating(), zh.TrackingUnrated())

	h.click(picker)
	h.tt.Advance(time.Second)
	if !h.tt.Focused(zh.CommonSearch()) {
		t.Fatal("评分菜单打开后搜索框没有聚焦")
	}
	typeKeys(h.tt, "8")
	h.tt.Advance(100 * time.Millisecond)
	if !h.tt.HasText(zh.TrackingScore("85")) || h.tt.HasText(zh.TrackingScore("70")) {
		t.Fatalf("搜「8」没筛出 85 或留着 70；界面 %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(100 * time.Millisecond)
	if m := h.a.menus["score"]; m == nil || !m.open || m.query != "" {
		t.Fatal("搜索框有字时 Esc 应只清空，不关菜单")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if m := h.a.menus["score"]; m != nil && m.open {
		t.Fatal("搜索框空着时 Esc 应关菜单")
	}

	h.click(picker)
	h.tt.Advance(time.Second)
	typeKeys(h.tt, "85")
	h.tt.Advance(100 * time.Millisecond)
	h.tt.Key(0, ui.KeyEnter)
	h.until("打 85 分", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].DisplayScore == "85"
	})

	h.click(zh.SettingsPickerAria(zh.TrackingRating(), zh.TrackingScore("85")))
	h.tt.Advance(time.Second)
	if m := h.a.menus["score"]; m == nil || m.query != "" || !h.tt.HasText(zh.TrackingClearRating()) {
		t.Fatal("重开评分菜单时上次的搜索没清掉")
	}
}

// 换话菜单要滚时带搜索框：筛出的话按原话跳，回车去第一项。
func TestChapterMenuSearch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 30, 2
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowUnread("第 30 话"))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.tt.Advance(time.Second)
	h.click(zh.ReaderChapters())
	h.tt.Advance(time.Second)
	if !h.tt.Focused(zh.CommonSearch()) {
		t.Fatal("换话菜单打开后搜索框没有聚焦")
	}
	typeKeys(h.tt, "12")
	h.tt.Advance(100 * time.Millisecond)
	if _, ok := h.tt.Find("第 12 话 · " + zh.ReaderStatusUnread()); !ok || h.tt.HasText("第 3 话") {
		t.Fatalf("搜「12」没筛出第 12 话；界面 %q", h.tt.Texts())
	}
	typeKeys(h.tt, "x")
	h.tt.Advance(100 * time.Millisecond)
	if !h.tt.HasText(zh.CommonNoMatch("12x")) {
		t.Fatalf("没有匹配时应说明；界面 %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyBackspace)
	h.tt.Advance(100 * time.Millisecond)
	h.tt.Key(0, ui.KeyEnter)
	h.until("到第 12 话", func() bool { return h.at("第 12 话", "1 / 2") })

	h.tt.Advance(time.Second)
	h.click(zh.ReaderChapters())
	h.tt.Advance(time.Second)
	if h.a.reader.chQuery != "" || h.a.reader.chShown != nil {
		t.Fatal("重开换话菜单时上次的搜索没清掉")
	}
}
