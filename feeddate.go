package main

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

func localDay(t time.Time) time.Time {
	y, month, day := t.Date()
	return time.Date(y, month, day, 0, 0, 0, 0, t.Location())
}

func feedDayLabel(m locales.Messages, day, now time.Time, weekday bool) string {
	today := localDay(now)
	switch {
	case !day.Before(today):
		return m.FormatToday()
	case !day.Before(today.AddDate(0, 0, -1)):
		return m.FormatYesterday()
	case day.Year() != now.Year() && weekday:
		return m.FormatHistoryYearDay(day)
	case day.Year() != now.Year():
		return m.FormatCalendarYearDay(day)
	case weekday:
		return m.FormatHistoryDay(day)
	default:
		return m.FormatCalendarDay(day)
	}
}

func ago(m locales.Messages, t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return m.FormatJustNow()
	case d < time.Hour:
		return m.FormatMinutesAgo(int(d.Minutes()))
	case d < 24*time.Hour:
		return m.FormatHoursAgo(int(d.Hours()))
	default:
		return m.FormatDaysAgo(int(d.Hours() / 24))
	}
}

func chapterDate(m locales.Messages, sec int64, now time.Time) string {
	if sec <= 0 {
		return ""
	}
	t := time.Unix(sec, 0).In(now.Location())
	layout := m.FormatChapterDateShort()
	if t.Year() != now.Year() {
		layout = m.FormatChapterDateWithYear()
	}
	return t.Format(layout)
}
