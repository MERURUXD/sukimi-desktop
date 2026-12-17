package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

func TestHomeMessagesChineseAndEnglish(t *testing.T) {
	zh := locales.In("zh-Hans")
	en := locales.In("en")
	date := time.Date(2026, time.November, 18, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		got, want string
	}{
		{"中文章数", zh.HomeChapters(2), "2 话"},
		{"英文单数", en.HomeChapters(1), "1 chapter"},
		{"英文复数", en.HomeChapters(2), "2 chapters"},
		{"英文继续阅读", en.HomeContinueAction("next", "Sukimi", "Chapter 2"), "Continue reading Chapter 2, the next chapter of “Sukimi”"},
		{"英文操作", en.HomeModuleActionsQuoted("This week"), "Actions for “This week”"},
		{"英文页码", en.HomeReadPageOf(12, 40), "Page 12 of 40"},
		{"英文错误", en.HomeContinueLoadFailed("offline"), "Could not load continue reading: offline"},
		{"英文读屏下载行", en.HomeDownloadRowLabel("Demo", "Chapter 1", "Queued"), "Demo, Chapter 1, Queued"},
		{"英文总览", en.HomeUpdateSummary(1, 2, 1), "1 title · 2 chapters · 1 unread title"},
		{"中文日期", zh.HomeDateLong(11, 18), "11 月 18 日"},
		{"英文日期", en.HomeDateLong(11, 18), "11/18"},
		{"中文星期", zh.HomeWeekdayShort(date), "周三"},
		{"英文星期", en.HomeWeekdayShort(date), "Wed"},
		{"英文统计月份", en.HomeStatsMonthDone(11), "Finished in month 11"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, c.got, c.want)
		}
	}
}

func TestHomeAgoUsesMessages(t *testing.T) {
	now := int64(1000 * 86400)
	cases := []struct {
		name string
		m    locales.Messages
		ago  int64
		want string
	}{
		{"中文刚刚", locales.In("zh-Hans"), 30, "刚刚"},
		{"英文刚过去", locales.In("en"), 30, "just now"},
		{"中文分钟", locales.In("zh-Hans"), 5 * 60, "5 分钟前"},
		{"英文单数分钟", locales.In("en"), 60, "1 minute ago"},
		{"英文复数小时", locales.In("en"), 2 * 3600, "2 hours ago"},
		{"英文昨天", locales.In("en"), 30 * 3600, "Yesterday"},
	}
	for _, c := range cases {
		if got := homeAgo(c.m, now-c.ago, now); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestHomeDerivedCopy(t *testing.T) {
	zh := locales.In("zh-Hans")
	entries := []home.Entry{
		{Manga: 1, Chapters: 2, Unread: 1},
		{Manga: 2, Chapters: 1},
	}
	if got := homeUpdatesMeta(zh, entries); got != "2 部 · 3 话 · 1 部未读完" {
		t.Errorf("unexpected Updates summary: %q", got)
	}
	readingLane := home.Lane{Kind: home.Reads}
	readingLane.Days[0] = []home.Entry{{Manga: 1, Chapter: "Chapter 5"}}
	if got := homeWeekPopupMeta(locales.In("en"), readingLane, 0); got != "Read 1 title" {
		t.Errorf("unexpected English reading summary: %q", got)
	}
	day := home.MonthDay{
		Date:    time.Date(2026, time.November, 4, 12, 0, 0, 0, time.Local),
		InMonth: true,
		Today:   true,
		Entries: entries,
	}
	if got := homeMonthDayLabel(zh, day); got != "11 月 4 日（今天），2 部更新 3 话" {
		t.Errorf("unexpected month calendar cell: %q", got)
	}
	lanes := []home.Lane{
		{ID: home.LaneUpdates, Kind: home.Updates},
		{ID: home.LaneRecent, Kind: home.Reads},
	}
	lanes[0].Days[0] = entries
	lanes[1].Days[1] = []home.Entry{{Manga: 1, Pct: 40}}
	if got := homeWeekSummary(zh, lanes, false); got != "新章节 3 话 · 读了 1 部" {
		t.Errorf("unexpected weekly summary: %q", got)
	}
}
