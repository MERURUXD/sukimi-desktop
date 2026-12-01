package main

import (
	"errors"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

func homeAgo(m locales.Messages, at, now int64) string {
	d := now - at
	switch {
	case d < 60:
		return m.HomeJustNow()
	case d < 3600:
		return m.HomeMinutesAgo(int(d / 60))
	case d < 86400:
		return m.HomeHoursAgo(int(d / 3600))
	case d < 2*86400:
		return m.FormatYesterday()
	}
	days := max(d/86400, 1)
	switch {
	case days < 30:
		return m.HomeDaysAgo(int(days))
	case days < 365:
		return m.HomeMonthsAgo(int(days / 30))
	}
	return m.HomeYearsAgo(int(days / 365))
}

func homeAlsoReadingProgress(m locales.Messages, r homeRead, now int64) string {
	next := ""
	if r.Target.Next {
		next = "next"
	}
	return m.HomeAlsoReadingProgress(next, r.Target.Chapter.Name, homeAgo(m, r.at, now))
}

func homeDateLong(m locales.Messages, date time.Time) string {
	return m.HomeDateLong(int(date.Month()), date.Day())
}

func homeDateShort(m locales.Messages, date time.Time) string {
	return m.HomeDateShort(int(date.Month()), date.Day())
}

func homeMonthHeading(m locales.Messages, date time.Time) string {
	return m.HomeMonthHeading(int(date.Month()))
}

func homeMonthShort(m locales.Messages, date time.Time) string {
	return m.HomeMonthShort(int(date.Month()))
}

func homeElapsed(m locales.Messages, d int64) string {
	days := max(d/86400, 1)
	switch {
	case days < 30:
		return m.HomeDayDuration(int(days))
	case days < 365:
		return m.HomeMonthDuration(int(days / 30))
	}
	return m.HomeYearDuration(int(days / 365))
}

func homeModuleTitle(m locales.Messages, id string) string {
	switch id {
	case "continue":
		return m.HomeModuleContinue()
	case "week":
		return m.HomeModuleWeek()
	case "month":
		return m.HomeModuleMonth()
	case "stats":
		return m.HomeModuleStats()
	case "stale":
		return m.HomeModuleStale()
	case "later":
		return m.HomeModuleLater()
	case "random":
		return m.HomeModuleRandom()
	case "downloads":
		return m.HomeModuleDownloads()
	}
	return id
}

func homeMangaStatus(m locales.Messages, status backend.MangaStatus) string {
	switch status {
	case backend.StatusOngoing:
		return m.HomeStatusOngoing()
	case backend.StatusCompleted:
		return m.HomeStatusCompleted()
	case backend.StatusPublishingFinished:
		return m.HomeStatusPublishingFinished()
	case backend.StatusOnHiatus:
		return m.HomeStatusOnHiatus()
	case backend.StatusCancelled:
		return m.HomeStatusCancelled()
	case backend.StatusLicensed:
		return m.HomeStatusLicensed()
	default:
		return ""
	}
}

func homeStyleName(m locales.Messages, id string) string {
	if id == "ticket" {
		return m.HomeStyleTicketName()
	}
	return m.HomeStyleRegularName()
}

func homeStyleDescription(m locales.Messages, id string) string {
	if id == "ticket" {
		return m.HomeStyleTicketDescription()
	}
	return m.HomeStyleRegularDescription()
}

func homeEmptyHintText(m locales.Messages, id string) string {
	switch id {
	case "continue":
		return m.HomeEmptyContinue()
	case "week":
		return m.HomeEmptyWeek()
	case "month":
		return m.HomeEmptyMonth()
	case "stats":
		return m.HomeEmptyStats()
	case "stale":
		return m.HomeEmptyStale()
	case "later":
		return m.HomeEmptyLater()
	case "random":
		return m.HomeEmptyRandom()
	case "downloads":
		return m.HomeEmptyDownloads()
	}
	return ""
}

func homeLaneName(m locales.Messages, lane home.Lane) string {
	switch lane.ID {
	case home.LaneFavorite:
		return m.HomeLaneFavorite()
	case home.LaneRecent:
		return m.HomeLaneRecent()
	default:
		return m.HomeLaneUpdates()
	}
}

func homeLaneAction(m locales.Messages, id string) string {
	switch id {
	case home.LaneFavorite:
		return m.HomeGoFavorites()
	case home.LaneRecent:
		return m.HomeGoHistory()
	default:
		return m.HomeGoUpdates()
	}
}

func homeLaneTotal(m locales.Messages, lane home.Lane) string {
	if lane.Kind == home.Reads {
		return m.HomeWorks(lane.Mangas())
	}
	return m.HomeChapters(lane.ChaptersTotal())
}

func homeCellSub(m locales.Messages, lane home.Lane, day int) string {
	if lane.Kind == home.Reads {
		return m.HomeWeekCellReads(lane.CellCount(day))
	}
	return m.HomeWeekCellUpdates(lane.CellCount(day))
}

func homeWeekPopupMeta(m locales.Messages, lane home.Lane, day int) string {
	if lane.Kind == home.Reads {
		return homeCellSub(m, lane, day)
	}
	return homeUpdatesMeta(m, lane.Days[day])
}

func homeUpdatesMeta(m locales.Messages, entries []home.Entry) string {
	summary := home.SummarizeUpdates(entries)
	return m.HomeUpdateSummary(summary.Works, summary.Chapters, summary.Unfinished)
}

func homeWeekSummary(m locales.Messages, lanes []home.Lane, partial bool) string {
	summary := home.SummarizeWeek(lanes, partial)
	var parts []string
	if summary.Chapters > 0 {
		parts = append(parts, m.HomeNewChapters(summary.Chapters))
	}
	if summary.Reads > 0 {
		parts = append(parts, m.HomeReadWorks(summary.Reads))
	}
	if summary.Partial {
		parts = append(parts, m.HomeWeekPartial())
	}
	return strings.Join(parts, " · ")
}

func homeWeekDayName(m locales.Messages, date time.Time, offset int) string {
	switch offset {
	case 0:
		return m.FormatToday()
	case 1:
		return m.FormatYesterday()
	default:
		return m.HomeWeekdayShort(date)
	}
}

func homeWeekDayShort(m locales.Messages, date time.Time, offset int) string {
	switch offset {
	case 0:
		return m.HomeWeekTodayShort()
	case 1:
		return m.HomeWeekYesterdayShort()
	default:
		return m.HomeWeekdayNarrow(date)
	}
}

func homeWeekFilterShort(m locales.Messages, laneID string) string {
	switch laneID {
	case home.LaneFavorite:
		return m.HomeWeekFilterFavoriteShort()
	case home.LaneRecent:
		return m.HomeWeekFilterRecentShort()
	default:
		return m.HomeWeekFilterUpdatesShort()
	}
}

func homeWeekFilterFull(m locales.Messages, laneID string) string {
	switch laneID {
	case home.LaneFavorite:
		return m.HomeLaneFavorite()
	case home.LaneRecent:
		return m.HomeLaneRecent()
	default:
		return m.HomeLaneUpdates()
	}
}

func homeWeekEmptyFilter(m locales.Messages, filter string) string {
	switch filter {
	case home.LaneFavorite:
		return m.HomeWeekFilterEmptyFavorite()
	case home.LaneUpdates:
		return m.HomeWeekFilterEmptyUpdates()
	case home.LaneRecent:
		return m.HomeWeekFilterEmptyRecent()
	default:
		return m.HomeTodayEmpty()
	}
}

func homeMonthDayBase(m locales.Messages, day home.MonthDay) string {
	date := homeDateLong(m, day.Date)
	if day.Today {
		return date + m.HomeMonthDayTodaySuffix()
	}
	return date
}

func homeMonthDayLabel(m locales.Messages, day home.MonthDay) string {
	if len(day.Entries) > 0 {
		today := ""
		if day.Today {
			today = m.HomeMonthDayTodaySuffix()
		}
		return m.HomeMonthDayWithUpdates(int(day.Date.Month()), day.Date.Day(), today, len(day.Entries), day.Chapters())
	}
	date := homeMonthDayBase(m, day)
	if day.Future {
		return m.HomeMonthDayFuture(date)
	}
	return m.HomeMonthDayEmpty(date)
}

func homeMonthSummary(m locales.Messages, month home.Month, date time.Time) string {
	if chapters := month.Chapters(); chapters > 0 {
		return m.HomeMonthSummaryUpdates(int(date.Month()), chapters)
	}
	return m.HomeMonthSummary(int(date.Month()))
}

func homeStatsChapterUnit(m locales.Messages, count int) string {
	return m.HomeStatsChapterUnit(count)
}

func homeStatsWorkUnit(m locales.Messages, count int) string {
	return m.HomeStatsWorkUnit(count)
}

func homeStatsDayUnit(m locales.Messages, count int) string {
	return m.HomeStatsDayUnit(count)
}

func homeStatsMonthChip(m locales.Messages, delta int) string {
	switch {
	case delta > 0:
		return m.HomeStatsMonthChipMore(delta)
	case delta < 0:
		return m.HomeStatsMonthChipLess(-delta)
	default:
		return m.HomeStatsMonthChipSame()
	}
}

func homeStatsMonthAria(m locales.Messages, month string, count, delta int) string {
	switch {
	case delta > 0:
		return m.HomeStatsMonthAriaMore(month, count, delta)
	case delta < 0:
		return m.HomeStatsMonthAriaLess(month, count, -delta)
	default:
		return m.HomeStatsMonthAriaSame(month, count)
	}
}

func homeStatsErrorMessage(m locales.Messages, err error) string {
	if errors.Is(err, errStatsIncomplete) {
		return m.HomeStatsIncomplete()
	}
	return m.HomeStatsLoadFailed(errorDetail(m, err))
}

func homeWeekErrorMessage(m locales.Messages, err error) string {
	if errors.Is(err, errWeekIncomplete) {
		return m.HomeWeekIncomplete()
	}
	return m.HomeWeekLoadFailed(errorDetail(m, err))
}
