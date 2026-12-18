package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestHomeWeekTitlesAndLabelsFollowLocale(t *testing.T) {
	a := newApp(loadConfig(t.TempDir()), nil, func(func()) {})
	t.Cleanup(a.stop)
	var p homePage
	p.week.works = map[int]weekWork{1: {title: "雨"}, 2: {title: "Snow"}, 3: {title: "Sun"}}
	entries := []home.Entry{
		{Manga: 1, Chapter: "Extra", Chapters: 1},
		{Manga: 2, Chapter: "Spring", Chapters: 1},
		{Manga: 3, Chapters: 1},
	}
	lanes := []home.Lane{{ID: home.LaneUpdates}}
	lanes[0].Days[0] = entries
	days := home.Days(time.Date(2026, time.July, 7, 12, 0, 0, 0, time.UTC))
	tt := newTester(func() {
		ui.Column().Children(func() {
			a.weekBarTooltip(&p, lanes, days, home.WeekDayStats(lanes), 0, home.WeekCatUpdates, 60, 64, 500, 100, true, true, weekPalette{})
			a.weekRailTile(&p, &p.week, home.WeekEntry{Entry: entries[0], Kind: home.LaneUpdates}, 0, 120, 0, weekMotion{}, weekPalette{})
			a.homeTileView("grid", homeTile{m: a.weekManga(&p, 2), week: true, done: true, sub: entries[1].Chapter})
		})
	})
	// Only two titles are displayed. The number is the total, not the number of additional works.
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	assertHomeResidualLabels(t, tt, "雨, Snow (3 total)", "雨, Extra, Read", "Snow, Spring, Read")
	tt.SetLocale("zh-Hans")
	assertHomeResidualLabels(t, tt, "雨、Snow 等 3 部", "雨，Extra，已读", "Snow，Spring，已读")
}

func TestSourceAndTrackerLabelsFollowLocale(t *testing.T) {
	var a app
	search := &workLinkSearch{spellings: []string{"風铃", "风铃", "風鈴"}}
	d := &detail{m: &manga{id: 1, title: "風铃"}, work: &workDetail{link: search}}
	tk := backend.Tracker{ID: 4, Name: "Tracker"}
	v := trackView{trackers: []backend.Tracker{tk}}
	sh := &trackSheet{trackerID: tk.ID}
	a.mangaTracking(d.m.id).searches[tk.ID] = &trackSearchState{items: []backend.TrackSearchResult{
		{Title: "風鈴", PublishingType: "Comic", TotalChapters: 1},
	}}
	tt := newTester(func() {
		ui.Column().Children(func() {
			a.workLinkView(d, locales.In(ui.Current().Locale()))
			a.trackerSheetRow(d, sh, v, tk, nil, false)
			a.searchTrackSheet(d, sh, v)
		})
	})
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	assertHomeResidualLabels(t, tt, "Also looking for “风铃, 風鈴”", "Tracker: Not linked", "風鈴, Comic, 1 chapter")
	tt.SetLocale("zh-Hans")
	assertHomeResidualLabels(t, tt, "也查「风铃、風鈴」", "Tracker：未绑定", "風鈴，Comic，共 1 话")
}

func TestTrackerProgressChapterCount(t *testing.T) {
	for _, tc := range []struct {
		total int
		want  string
	}{
		{1, "Read 1 / 1 chapter"},
		{1200, "Read 1 / 1200 chapters"},
	} {
		got := readToText(locales.In("en"), backend.Track{LastChapterRead: 1, TotalChapters: tc.total})
		if got != tc.want {
			t.Errorf("readToText(total=%d) = %q, want %q", tc.total, got, tc.want)
		}
	}
}

func TestExtensionInstallLocaleRoundTrip(t *testing.T) {
	h := extensionHarness(t)
	act(func() { h.a.browse.query = "星砂漫画" })()
	h.tt.Frame()
	h.click(zh.BrowseActionInstallNamed("星砂漫画"))
	extensionDone(h)
	checkLocaleRoundTrip(h, "扩展安装完成", "Extensions installed")
	if got := h.fake.Requests("ChangeExtension"); got != 1 || !h.tt.HasExactText("星砂漫画") {
		t.Errorf("Changing languages should not alter the extension name or reinstall it; got %d install requests", got)
	}
}

func TestCategoryChangeFailureLocaleRoundTrip(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "library")
	h.until("category list", func() bool { return h.tt.HasText("在追") })
	h.fake.SetFailWrites(true)
	h.click(zh.SettingsCheckCategoryUpdates("在追"))
	// GraphQL error details come from the server; translate only the app's own message.
	const detail = "input: 分类管理写入失败（测试）"
	checkLocaleRoundTrip(h,
		"修改更新规则分类未确认完成："+detail+"；请核对后重试",
		"Update rules category change was not confirmed: "+detail+". Check the result, then retry.")
	if got := h.fake.Requests("UpdateCategory"); got != 1 {
		t.Errorf("Changing languages should not retry the category write; got %d requests", got)
	}
}
