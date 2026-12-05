package main

import (
	"os"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

var fakeTrackers = []apitest.Tracker{
	{ID: 1, Name: "Bangumi", IsLoggedIn: true, SupportsPrivateTracking: true, SupportsTrackDeletion: true,
		Scores:   []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"},
		Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}, {Name: "Completed", Value: 2}, {Name: "Dropped", Value: 3}}},
	{ID: 2, Name: "AniList", IsLoggedIn: true, Scores: []string{"0", "5", "10"},
		Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}},
	{ID: 3, Name: "MyAnimeList", IsTokenExpired: true},
}

// 需将窗口放宽到 1400x900 才能显示右侧追踪栏。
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
		return h.tt.HasText(zh.TrackingPossibleMatch("中文星海")) && h.tt.HasText(zh.TrackingConfirmAndBind())
	})
	if !h.tt.HasText("8.5") || !h.tt.HasText(zh.TrackingAlsoOn("AniList、MyAnimeList")) {
		t.Fatalf("站内评分或其他网站那一行没出来；界面 %q", h.tt.Texts())
	}
	h.fake.SetTrackSearch(1, "中文星海", []apitest.TrackSearch{{ID: 7, RemoteID: "7", Title: "中文星海"}})
	h.click(zh.TrackingConfirmAndBind())
	h.until("绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) && len(h.a.mangaTracking(1).records) == 1 })
	if h.tt.HasText(zh.TrackingConfirmAndBind()) {
		t.Fatal("绑定后还显示确认按钮")
	}
	h.click(zh.TrackingScore("8"))
	h.until("打分", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].Score == 8 && h.tt.HasText("8 · 力荐")
	})
}

func TestTrackPanelRejectGuessShowsManualSearch(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.until("猜到条目", func() bool { return h.tt.HasText(zh.TrackingWrongTitle()) })
	h.click(zh.TrackingWrongTitle())
	h.until("排除", func() bool {
		return h.tt.HasText(zh.TrackingMatchRejected()) && h.tt.HasText(zh.TrackingManualSearch())
	})
	if h.tt.HasText(zh.TrackingConfirmAndBind()) || h.tt.HasText("8.5") {
		t.Fatal("排除后评分和确认按钮应当收起")
	}
	h.click(zh.TrackingBgmEntryAction(zh.TrackingManualSearch()))
	h.until("搜索面板", func() bool { return h.tt.HasText(zh.TrackingPickBgm()) && h.tt.HasText(zh.TrackingUseEntry()) })
	h.click(zh.TrackingUseEntry())
	h.until("改回匹配", func() bool { return h.tt.HasText("中文星海") && !h.tt.HasText(zh.TrackingMatchRejected()) })
}

func TestTrackPanelAllTrackersSearchAndBindOther(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.until("其他网站", func() bool { return h.tt.HasText(zh.TrackingAlsoOn("AniList、MyAnimeList")) })
	h.fake.SetTrackSearch(2, "虚构作品 1", []apitest.TrackSearch{{ID: 21, RemoteID: "21", Title: "Kakuu Sakuhin", TotalChapters: 3}})
	h.click(zh.TrackingOpenAll(zh.TrackingAlsoOn("AniList、MyAnimeList")))
	h.until("全部追踪", func() bool { return h.tt.HasText(zh.TrackingExpired()) })
	h.click("AniList：未绑定")
	h.until("搜索", func() bool { return h.tt.HasText(zh.TrackingSearchIn("AniList")) && h.tt.HasText("Kakuu Sakuhin") })
	h.click(zh.TrackingLink())
	h.until("绑定 AniList", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].TrackerID == 2
	})
}

func TestTrackPanelEditAndUnbind(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 1, TotalChapters: 3}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) && h.tt.HasText(zh.TrackingReadToTotal("1", 3)) })
	h.click(zh.TrackingBgmEntry())
	h.until("编辑", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	h.click(zh.TrackingIncrement())
	h.until("读到 2", func() bool { return h.a.mangaTracking(1).records[0].LastChapterRead == 2 })
	h.click(zh.TrackingUnbind())
	h.until("确认", func() bool { return h.tt.HasText(zh.TrackingConfirmUnbind("Bangumi")) })
	h.click(zh.TrackingDeleteRemote("Bangumi"))
	h.until("勾上", func() bool { return h.tt.HasText(zh.TrackingDetachDelete()) })
	h.click(zh.TrackingDetachDelete())
	h.until("解除", func() bool {
		return len(h.a.mangaTracking(1).records) == 0 && !h.tt.HasText(zh.TrackingConfirmUnbind("Bangumi"))
	})
}

// 追踪网站不知道总话数时，本地图源的章节数只用来显示，不能挡住「+」：图源可能只收了后几话。
func TestTrackPanelIncrementPastSourceCount(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 3}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) && len(h.a.mangaTracking(1).records) == 1 })
	h.click(zh.TrackingBgmEntry())
	h.until("编辑", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	h.click(zh.TrackingIncrement())
	h.until("读到 4", func() bool { return h.a.mangaTracking(1).records[0].LastChapterRead == 4 })
}

func TestTrackPanelNoLoginPointsToSettings(t *testing.T) {
	h := trackPanelHarness(t, []apitest.Tracker{{ID: 1, Name: "Bangumi"}, {ID: 2, Name: "AniList"}})
	h.until("没登录", func() bool { return h.tt.HasText(zh.TrackingNotSignedIn()) })
	if h.tt.HasText(zh.TrackingConfirmAndBind()) {
		t.Fatal("没登录 Bangumi 时不该给绑定按钮")
	}
	h.until("站内评分照常", func() bool { return h.tt.HasText("8.5") })
	h.click(zh.TrackingNotSignedInAria())
	h.until("设置", func() bool { return h.a.section == sectionSettings && h.a.settingsTab == "tracking" })
}

func TestTrackPanelVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h := trackPanelHarness(t, fakeTrackers)
	h.until("猜到条目", func() bool { return h.tt.HasText(zh.TrackingConfirmAndBind()) })
	saveShot(t, h, "track-guess.png")
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 2, TotalChapters: 3, Score: 9, DisplayScore: "9"}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) })
	saveShot(t, h, "track-bound.png")
	h.click(zh.TrackingBgmEntry())
	h.until("编辑", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	saveShot(t, h, "track-edit.png")
	h.click(zh.CommonDone())
	h.until("关编辑", func() bool { return h.a.trackSheet == nil })
	h.click(zh.TrackingBangumiDetails())
	h.until("条目详情", func() bool { return h.tt.HasText(zh.TrackingStatusPlan()) })
	saveShot(t, h, "track-bgm-info.png")
}

// 排除自动匹配后能撤销，回到按标题自动匹配的条目。
func TestTrackPanelRestoreAutoMatch(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.until("猜到条目", func() bool { return h.tt.HasText(zh.TrackingWrongTitle()) })
	if h.tt.HasText(zh.TrackingRestoreAutoMatch()) {
		t.Fatal("还是自动匹配时不该给「恢复自动匹配」")
	}
	h.click(zh.TrackingWrongTitle())
	h.until("排除", func() bool {
		return h.tt.HasText(zh.TrackingMatchRejected()) && h.tt.HasText(zh.TrackingRestoreAutoMatch())
	})
	h.click(zh.TrackingRestoreAutoMatch())
	h.until("回到自动匹配", func() bool {
		return h.tt.HasText(zh.TrackingPossibleMatch("中文星海")) && h.tt.HasText(zh.TrackingConfirmAndBind()) && !h.tt.HasText(zh.TrackingRestoreAutoMatch())
	})
}

// 编辑追踪记录的面板里能从网站刷新这条记录。
func TestTrackPanelRefreshRecord(t *testing.T) {
	heavyTest(t)
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 1, TotalChapters: 3}})
	h.a.loadMangaTracks(1)
	h.until("已绑定", func() bool { return h.tt.HasText(zh.TrackingDetails()) && h.tt.HasText(zh.TrackingReadToTotal("1", 3)) })
	h.click(zh.TrackingBgmEntry())
	h.until("编辑", func() bool { return h.tt.HasText(zh.TrackingRefreshRecord()) })
	h.fake.SetRemoteTrack(apitest.Track{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 2, TotalChapters: 3})
	h.click(zh.TrackingRefreshRecord())
	h.until("刷新后读到 2", func() bool {
		r := h.a.mangaTracking(1).records
		return h.fake.Requests("FetchTrack") == 1 && len(r) == 1 && r[0].LastChapterRead == 2
	})
}
