package main

import (
	"os"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
)

var fakeTrackers = []apitest.Tracker{
	{ID: 1, Name: "Bangumi", IsLoggedIn: true, SupportsPrivateTracking: true, SupportsTrackDeletion: true,
		Scores:   []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"},
		Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}, {Name: "Completed", Value: 2}, {Name: "Dropped", Value: 3}}},
	{ID: 2, Name: "AniList", IsLoggedIn: true, Scores: []string{"0", "5", "10"},
		Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
	{ID: 3, Name: "MyAnimeList", IsTokenExpired: true},
}

// trackPanelHarness 打开虚构作品 1 的详情，窗口放宽到右栏出得来；公开评分接假的 bgm.tv。
func trackPanelHarness(t *testing.T, trackers []apitest.Tracker) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.fake.SetTrackers(trackers)
	fakePublicBangumi(t, h, nil)
	h.tt.SetSize(1400, 900)
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	return h
}

func TestTrackPanelGuessThenBindAndScore(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	h.until("猜到条目", func() bool {
		return h.tt.HasText("可能是「中文星海」") && h.tt.HasText("确认并绑定追踪")
	})
	if !h.tt.HasText("8.5") || !h.tt.HasText("也追踪到 AniList、MyAnimeList") {
		t.Fatalf("站内评分或其他网站那一行没出来；界面 %q", h.tt.Texts())
	}
	h.fake.SetTrackSearch(1, "中文星海", []apitest.TrackSearch{{ID: 7, RemoteID: "7", Title: "中文星海"}})
	h.click("确认并绑定追踪")
	h.until("绑定", func() bool { return h.tt.HasText("详细") && len(h.a.mangaTracking(1).records) == 1 })
	if h.tt.HasText("确认并绑定追踪") {
		t.Fatal("绑定后还显示确认按钮")
	}
	h.click("8 分")
	h.until("打分", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].Score == 8 && h.tt.HasText("8 · 力荐")
	})
}

func TestTrackPanelRejectGuessShowsManualSearch(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	h.until("猜到条目", func() bool { return h.tt.HasText("不是这部") })
	h.click("不是这部")
	h.until("排除", func() bool { return h.tt.HasText("已排除自动匹配的条目") && h.tt.HasText("手动搜索") })
	if h.tt.HasText("确认并绑定追踪") || h.tt.HasText("8.5") {
		t.Fatal("排除后评分和确认按钮应当收起")
	}
	h.click("手动搜索 Bangumi 条目")
	h.until("搜索面板", func() bool { return h.tt.HasText("换一个 Bangumi 条目") && h.tt.HasText("用这个条目") })
	h.click("用这个条目")
	h.until("改回匹配", func() bool { return h.tt.HasText("中文星海") && !h.tt.HasText("已排除自动匹配的条目") })
}

func TestTrackPanelAllTrackersSearchAndBindOther(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	h.until("其他网站", func() bool { return h.tt.HasText("也追踪到 AniList、MyAnimeList") })
	h.fake.SetTrackSearch(2, "虚构作品 1", []apitest.TrackSearch{{ID: 21, RemoteID: "21", Title: "Kakuu Sakuhin", TotalChapters: 3}})
	h.click("也追踪到 AniList、MyAnimeList，打开全部追踪")
	h.until("全部追踪", func() bool { return h.tt.HasText("登录已过期，去网页版重新登录") })
	h.click("AniList：还没绑定")
	h.until("搜索", func() bool { return h.tt.HasText("在 AniList 搜索并绑定") && h.tt.HasText("Kakuu Sakuhin") })
	h.click("绑定")
	h.until("绑定 AniList", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].TrackerId == 2
	})
}

func TestTrackPanelEditAndUnbind(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 1, TotalChapters: 3}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText("详细") && h.tt.HasText("读到 1 / 3 话") })
	h.click("Bangumi 追踪记录")
	h.until("编辑", func() bool { return h.tt.HasText("同步到网站") })
	h.click("多一话")
	h.until("读到 2", func() bool { return h.a.mangaTracking(1).records[0].LastChapterRead == 2 })
	h.click("解除绑定")
	h.until("确认", func() bool { return h.tt.HasText("解除和 Bangumi 的绑定？") })
	h.click("同时删除 Bangumi 上的记录")
	h.until("勾上", func() bool { return h.tt.HasText("解除并删除") })
	h.click("解除并删除")
	h.until("解除", func() bool {
		return len(h.a.mangaTracking(1).records) == 0 && !h.tt.HasText("解除和 Bangumi 的绑定？")
	})
}

func TestTrackPanelNoLoginPointsToSettings(t *testing.T) {
	h := trackPanelHarness(t, []apitest.Tracker{{ID: 1, Name: "Bangumi"}, {ID: 2, Name: "AniList"}})
	h.until("没登录", func() bool { return h.tt.HasText("还没登录追踪网站") })
	if h.tt.HasText("确认并绑定追踪") {
		t.Fatal("没登录 Bangumi 时不该给绑定按钮")
	}
	h.until("站内评分照常", func() bool { return h.tt.HasText("8.5") })
	h.click("还没登录追踪网站，去设置 › 追踪")
	h.until("设置", func() bool { return h.a.section == sectionSettings && h.a.settingsTab == "tracking" })
}

func TestTrackPanelVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h := trackPanelHarness(t, fakeTrackers)
	h.until("猜到条目", func() bool { return h.tt.HasText("确认并绑定追踪") })
	saveShot(t, h, "track-guess.png")
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 2, TotalChapters: 3, Score: 9, DisplayScore: "9"}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText("详细") })
	saveShot(t, h, "track-bound.png")
	h.click("Bangumi 追踪记录")
	h.until("编辑", func() bool { return h.tt.HasText("同步到网站") })
	saveShot(t, h, "track-edit.png")
	h.click("完成")
	h.until("关编辑", func() bool { return h.a.trackSheet == nil })
	h.click("Bangumi 条目详情")
	h.until("条目详情", func() bool { return h.tt.HasText("想读") })
	saveShot(t, h, "track-bgm-info.png")
}
