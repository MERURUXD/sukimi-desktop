package shiki

import (
	"context"
	"strconv"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Session recording and per-day reading detail start at this API level.
const readingStatsAPILevel = 5

var _ backend.ReadingStats = (*Session)(nil)

func (s *Session) ReadingStats(ctx context.Context, q backend.StatsQuery) (backend.StatsReport, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil {
		return backend.StatsReport{}, err
	}
	if level < readingStatsAPILevel {
		return backend.StatsReport{}, backend.ErrNotSupported
	}
	// Grouping source entries in rankings requires the work-reading API level.
	byWork := level >= workReadingAPILevel
	if q.WorkID != 0 && !byWork {
		return backend.StatsReport{}, backend.ErrNotSupported
	}
	st, err := callOn(s, c, epoch, func(c *client.Client) (api.Stats, error) {
		return c.Stats(ctx, client.StatsQuery{Since: q.Since, Until: q.Until, UTCOffset: q.Offset, Top: q.Top, GroupByWork: byWork,
			WorkID: q.WorkID, MangaID: q.MangaID})
	})
	if err != nil {
		return backend.StatsReport{}, err
	}
	r := statsReportOf(st, q.Offset)
	r.ByWork = byWork
	return r, nil
}

func statsReportOf(st api.Stats, offset time.Duration) backend.StatsReport {
	r := backend.StatsReport{
		Duration:    time.Duration(st.DurationMs) * time.Millisecond,
		Pages:       int(st.Reading.PagesRead),
		UniquePages: int(st.Reading.UniquePages),
	}
	zone := time.FixedZone("", int(offset/time.Second))
	for _, d := range st.Days {
		date, err := time.ParseInLocation(time.DateOnly, d.Date, zone)
		if err != nil {
			continue
		}
		chapters := d.ChaptersRead
		if d.Reading.ReportedSessions > 0 || d.Reading.Completions > 0 {
			chapters = d.Reading.Completions
		}
		r.Days = append(r.Days, backend.StatsDay{
			Date: date, Duration: time.Duration(d.DurationMs) * time.Millisecond,
			Chapters: chapters, Pages: int(d.Reading.PagesRead),
		})
	}
	for _, w := range st.TopWorks {
		r.Top = append(r.Top, backend.StatsWork{WorkID: w.WorkID, Manga: statsMangaOf(w.Manga), Duration: time.Duration(w.DurationMs) * time.Millisecond})
	}
	for _, m := range st.TopManga {
		r.Top = append(r.Top, backend.StatsWork{Manga: statsMangaOf(m.Manga), Duration: time.Duration(m.DurationMs) * time.Millisecond})
	}
	return r
}

func statsMangaOf(m api.Manga) backend.Manga {
	return backend.Manga{
		ID: int(m.ID), Title: m.Title, Author: m.Author, Artist: m.Artist, Genre: m.Genres,
		Status: backend.MangaStatus(m.Status), SourceID: strconv.FormatInt(m.SourceID, 10),
		Cover: m.Cover, CoverVersion: m.Cover,
	}
}
