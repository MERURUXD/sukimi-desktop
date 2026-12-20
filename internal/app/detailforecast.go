package app

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/forecasts"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

const (
	localForecastRecentDays  = 10
	localForecastMinDays     = 3
	localForecastMaxInterval = 90
	localForecastMinUnix     = int64(946684800) // 2000-01-01 00:00:00 UTC
)

type localRegularity uint8

const (
	localRegLow localRegularity = iota
	localRegMid
	localRegHigh
)

type localEditionCadence struct {
	mangaID      int
	sourceID     string
	intervalDays int
	regularity   localRegularity
	samples      int
	lateDays     int
	stalled      bool
	start        time.Time
	end          time.Time
	history      []forecasts.ReleaseEvent
}

type resolvedForecast struct {
	summary       forecasts.WorkSummary
	hasSum        bool
	localFallback bool
	localByManga  map[int]localEditionCadence
}

var nonMainForecastTerms = []string{
	"公告", "通知", "告知", "预告", "番外", "特别篇", "特別篇", "附录", "附錄", "休刊",
	"お知らせ", "予告", "番外編",
	"notice", "announce", "extra", "special", "hiatus",
}

func isMainForecastChapter(title, name string) (isMain bool, isVolume bool) {
	h := workch.Head(title, name)
	if h.Kind == workch.Special || h.Kind == workch.Prologue {
		return false, false
	}
	lower := strings.ToLower(name)
	for _, term := range nonMainForecastTerms {
		if strings.Contains(lower, term) {
			return false, false
		}
	}
	if h.Kind == workch.Volume {
		return true, true
	}
	return true, false
}

func medianInt(vals []int) int {
	cp := slices.Clone(vals)
	slices.Sort(cp)
	n := len(cp)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return cp[n/2]
	}
	return int(math.Round(float64(cp[n/2-1]+cp[n/2]) / 2))
}

func estimateEditionLocal(src *detail, now time.Time, loc *time.Location) (localEditionCadence, bool) {
	if src == nil || src.m == nil || len(src.chapters) == 0 {
		return localEditionCadence{}, false
	}
	if loc == nil {
		loc = time.Local
	}
	maxValid := now.Unix() + 86400
	title := src.name()

	type relPt struct {
		chID int
		at   time.Time
	}
	var regularPts, volumePts []relPt
	for _, ch := range src.chapters {
		if ch.uploaded <= localForecastMinUnix || ch.uploaded >= maxValid {
			continue
		}
		isMain, isVol := isMainForecastChapter(title, ch.name)
		if !isMain {
			continue
		}
		pt := relPt{chID: ch.id, at: time.Unix(ch.uploaded, 0).In(loc)}
		if isVol {
			volumePts = append(volumePts, pt)
		} else {
			regularPts = append(regularPts, pt)
		}
	}

	// Prefer chapter releases over tankobon volumes so mixed volume+chapter series don't conflict.
	pts := regularPts
	if len(pts) < localForecastMinDays {
		if len(volumePts) >= localForecastMinDays {
			pts = volumePts
		} else {
			return localEditionCadence{}, false
		}
	}

	// Deduplicate by local calendar day, keeping the latest timestamp per day.
	byDay := map[time.Time]relPt{}
	for _, pt := range pts {
		day := localDayStart(pt.at, loc)
		if cur, ok := byDay[day]; !ok || pt.at.After(cur.at) {
			byDay[day] = pt
		}
	}
	days := make([]time.Time, 0, len(byDay))
	for day := range byDay {
		days = append(days, day)
	}
	slices.SortFunc(days, func(x, y time.Time) int { return x.Compare(y) })
	if len(days) > localForecastRecentDays {
		days = days[len(days)-localForecastRecentDays:]
	}
	if len(days) < localForecastMinDays {
		return localEditionCadence{}, false
	}

	gaps := make([]int, len(days)-1)
	for i := range gaps {
		g := int(math.Round(days[i+1].Sub(days[i]).Hours() / 24))
		gaps[i] = max(g, 1)
	}
	rawMedian := medianInt(gaps)
	if rawMedian > localForecastMaxInterval {
		return localEditionCadence{}, false
	}
	interval := min(max(rawMedian, 1), localForecastMaxInterval)
	slack := max(1, int(math.Round(float64(interval)*0.2)))
	hits := 0
	for _, g := range gaps {
		diff := g - interval
		if diff < 0 {
			diff = -diff
		}
		if diff <= slack {
			hits++
		}
	}
	hitRatio := float64(hits) / float64(len(gaps))
	reg := localRegLow
	switch {
	case hitRatio >= 0.75:
		reg = localRegHigh
	case hitRatio >= 0.50:
		reg = localRegMid
	}

	lastDay := days[len(days)-1]
	nextDay := lastDay.AddDate(0, 0, interval)
	todayDay := localDayStart(now, loc)
	lateDays := max(0, int(math.Round(todayDay.Sub(nextDay).Hours()/24)))
	stalled := lateDays > max(interval*3, 30)

	padDays := 0
	switch reg {
	case localRegHigh:
		if interval >= 14 {
			padDays = 1
		}
	case localRegMid:
		padDays = min(slack, 3)
	case localRegLow:
		padDays = min(max(slack, 2), 5)
	}
	winStart := nextDay.AddDate(0, 0, -padDays)
	winEnd := nextDay.AddDate(0, 0, padDays).Add(23*time.Hour + 59*time.Minute)

	sourceID := cmp.Or(src.sourceID, src.m.source)
	hist := make([]forecasts.ReleaseEvent, 0, len(days))
	for _, day := range days {
		pt := byDay[day]
		hist = append(hist, forecasts.ReleaseEvent{
			MangaID:   src.m.id,
			SourceID:  sourceID,
			ChapterID: pt.chID,
			At:        pt.at,
		})
	}
	return localEditionCadence{
		mangaID:      src.m.id,
		sourceID:     sourceID,
		intervalDays: interval,
		regularity:   reg,
		samples:      len(days),
		lateDays:     lateDays,
		stalled:      stalled,
		start:        winStart,
		end:          winEnd,
		history:      hist,
	}, true
}

// resolveDetailForecast prefers Shiki's server prediction and falls back to the
// Sukimi-Web-aligned local release-day cadence estimator only when Shiki
// returns conflict or irregular without a window.
func (a *app) resolveDetailForecast(d *detail, now time.Time, loc *time.Location) resolvedForecast {
	key := a.detailForecastKey(d)
	st := a.workForecast(key)
	if st == nil || st.status != forecastsReady {
		return resolvedForecast{}
	}
	sum := st.summary
	terminal := d.status == backend.StatusCompleted ||
		d.status == backend.StatusPublishingFinished ||
		d.status == backend.StatusCancelled ||
		d.status == backend.StatusOnHiatus ||
		sum.HasReason(forecasts.ReasonCompleted) ||
		sum.HasReason(forecasts.ReasonCancelled) ||
		sum.HasReason(forecasts.ReasonHiatus)
	if terminal {
		return resolvedForecast{summary: sum, hasSum: true}
	}
	if _, ok := sum.EarliestWindow(); ok {
		return resolvedForecast{summary: sum, hasSum: true}
	}
	if sum.HasReason(forecasts.ReasonOverdue) {
		return resolvedForecast{summary: sum, hasSum: true}
	}
	if !sum.HasReason(forecasts.ReasonConflict) && !sum.HasReason(forecasts.ReasonIrregular) {
		return resolvedForecast{summary: sum, hasSum: true}
	}

	sources := []*detail{d}
	if d.work != nil && d.work.multi() {
		for _, id := range d.work.work.MangaIDs {
			if md := d.member(id); md != nil && md != d && !detailUnavailable(md) {
				sources = append(sources, md)
			}
		}
	}
	var editions []forecasts.EditionForecast
	var history []forecasts.ReleaseEvent
	byManga := map[int]localEditionCadence{}
	hasWin, hasOverdue := false, false
	for _, src := range sources {
		cad, ok := estimateEditionLocal(src, now, loc)
		if !ok {
			continue
		}
		byManga[cad.mangaID] = cad
		ed := forecasts.EditionForecast{
			MangaID:   cad.mangaID,
			SourceID:  cad.sourceID,
			Start:     cad.start,
			End:       cad.end,
			HasWindow: !cad.stalled,
			IsOverdue: !cad.stalled && cad.lateDays > 0,
			Samples:   cad.samples,
		}
		switch {
		case cad.stalled:
			ed.Reason = forecasts.ReasonStale
		case cad.lateDays > 0:
			ed.Reason = forecasts.ReasonOverdue
		default:
			ed.Reason = forecasts.ReasonNone
		}
		ed.ReasonKnown = ed.Reason == forecasts.ReasonNone || ed.Reason.Known()
		if ed.HasWindow {
			hasWin = true
		}
		if ed.IsOverdue {
			hasOverdue = true
		}
		editions = append(editions, ed)
		history = append(history, cad.history...)
	}
	if len(editions) == 0 {
		return resolvedForecast{summary: sum, hasSum: true}
	}
	slices.SortFunc(history, func(x, y forecasts.ReleaseEvent) int {
		return x.At.Compare(y.At)
	})
	return resolvedForecast{
		summary: forecasts.WorkSummary{
			WorkID:         sum.WorkID,
			PrimaryMangaID: d.m.id,
			Key:            sum.Key,
			History:        history,
			Editions:       editions,
			HasWindow:      hasWin,
			HasOverdue:     hasOverdue,
		},
		hasSum:        true,
		localFallback: true,
		localByManga:  byManga,
	}
}
