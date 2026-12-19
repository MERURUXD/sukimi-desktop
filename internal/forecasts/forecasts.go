// Package forecasts projects server-supplied update history, per-edition
// release windows, and scheduled refresh metadata into calendar and work-level
// domain views. It never reimplements Shiki's prediction algorithm or invents
// release dates.
package forecasts

import (
	"cmp"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Reason classifies a server-supplied UpdatePrediction.Reason value while
// preserving unknown values verbatim.
type Reason string

const (
	ReasonNone                Reason = ""
	ReasonCompleted           Reason = "completed"
	ReasonCancelled           Reason = "cancelled"
	ReasonHiatus              Reason = "hiatus"
	ReasonConflict            Reason = "conflict"
	ReasonInsufficientSamples Reason = "insufficient_samples"
	ReasonBehind              Reason = "behind"
	ReasonMissingDate         Reason = "missing_date"
	ReasonIrregular           Reason = "irregular"
	ReasonOverdue             Reason = "overdue"
	ReasonStale               Reason = "stale"
)

// Known reports whether r is one of the known non-empty server reason codes.
// Unknown future codes return false and remain preserved verbatim in r.
func (r Reason) Known() bool {
	switch r {
	case ReasonCompleted,
		ReasonCancelled,
		ReasonHiatus,
		ReasonConflict,
		ReasonInsufficientSamples,
		ReasonBehind,
		ReasonMissingDate,
		ReasonIrregular,
		ReasonOverdue,
		ReasonStale:
		return true
	default:
		return false
	}
}

// String returns the raw reason string verbatim.
func (r Reason) String() string {
	return string(r)
}

// WorkKey uniquely identifies a grouped work or standalone manga without
// numeric ID collisions between WorkID and MangaID.
type WorkKey struct {
	WorkID  int64
	MangaID int
}

// WorkKeyOf builds a collision-free identity key. Grouped works always clear
// MangaID; standalone manga keep WorkID zero.
func WorkKeyOf(workID int64, primaryMangaID int) WorkKey {
	if workID > 0 {
		return WorkKey{WorkID: workID}
	}
	return WorkKey{MangaID: primaryMangaID}
}

// IsZero reports whether the key identifies no work or manga.
func (k WorkKey) IsZero() bool {
	return k.WorkID == 0 && k.MangaID == 0
}

// ReleaseEvent records an actual chapter release returned by the server.
type ReleaseEvent struct {
	WorkID         int64
	PrimaryMangaID int
	MangaID        int
	SourceID       string
	ChapterID      int
	At             time.Time
}

// PredictionEvent projects a server-supplied release window onto one local
// calendar day. NextCheck is intentionally excluded here and exposed separately
// as ScheduledCheck metadata.
type PredictionEvent struct {
	WorkID            int64
	PrimaryMangaID    int
	MangaID           int
	SourceID          string
	Start             time.Time
	End               time.Time
	Reason            Reason
	Samples           int
	MultiDay          bool
	ContinuesFromPrev bool
	ContinuesToNext   bool
}

// ScheduledCheck exposes the server's next eligible scheduled library refresh
// timestamp for an edition. It is scheduling metadata only and never represents
// a predicted chapter release window.
type ScheduledCheck struct {
	WorkID         int64
	PrimaryMangaID int
	MangaID        int
	SourceID       string
	NextCheck      time.Time
}

// CalendarDay groups actual releases and predicted release windows overlapping
// a single local calendar day [Date, next local midnight).
type CalendarDay struct {
	Date      time.Time
	Actual    []ReleaseEvent
	Predicted []PredictionEvent
}

// IsEmpty reports whether the day has neither actual releases nor predicted windows.
func (d CalendarDay) IsEmpty() bool {
	return len(d.Actual) == 0 && len(d.Predicted) == 0
}

// Calendar holds the local-timezone calendar projection of server forecasts
// over [Since, Until). Days contains only non-empty dates sorted ascending.
// ScheduledChecks holds NextCheck metadata separately from Days.
type Calendar struct {
	Since           time.Time
	Until           time.Time
	Location        *time.Location
	Days            []CalendarDay
	ScheduledChecks []ScheduledCheck
}

// IsEmpty reports whether no actual releases or predicted windows fall in [Since, Until).
func (c Calendar) IsEmpty() bool {
	return len(c.Days) == 0
}

// Day returns the bucket matching t's local date in c.Location, if present.
func (c Calendar) Day(t time.Time) (CalendarDay, bool) {
	if t.IsZero() || len(c.Days) == 0 {
		return CalendarDay{}, false
	}
	loc := c.Location
	if loc == nil {
		loc = time.Local
	}
	target := localMidnight(t, loc)
	idx, ok := slices.BinarySearchFunc(c.Days, target, func(d CalendarDay, want time.Time) int {
		return d.Date.Compare(want)
	})
	if !ok {
		return CalendarDay{}, false
	}
	return c.Days[idx], true
}

// EditionForecast summarizes one edition's server prediction and scheduling
// metadata without fabricating or merging dates across editions.
type EditionForecast struct {
	SourceID    string
	MangaID     int
	Start       time.Time
	End         time.Time
	HasWindow   bool
	IsOverdue   bool
	Reason      Reason
	ReasonKnown bool
	Samples     int
	// NextCheck is scheduled refresh metadata only, never a release date.
	NextCheck time.Time
}

// WorkSummary aggregates server history and per-edition forecasts for one work
// (or standalone manga) identity.
type WorkSummary struct {
	WorkID         int64
	PrimaryMangaID int
	Key            WorkKey
	// History retains all actual releases chronologically (oldest first),
	// including backfill or late old chapters outside any calendar window.
	History    []ReleaseEvent
	Editions   []EditionForecast
	HasWindow  bool
	HasOverdue bool
}

// EarliestWindow returns the edition with the earliest valid server release
// window without merging dates across staggered editions.
func (s WorkSummary) EarliestWindow() (EditionForecast, bool) {
	var best EditionForecast
	found := false
	for _, ed := range s.Editions {
		if !ed.HasWindow {
			continue
		}
		if !found || compareEditionWindow(ed, best) < 0 {
			best = ed
			found = true
		}
	}
	return best, found
}

// LatestRelease returns the chronologically latest actual chapter release.
func (s WorkSummary) LatestRelease() (ReleaseEvent, bool) {
	if len(s.History) == 0 {
		return ReleaseEvent{}, false
	}
	return s.History[len(s.History)-1], true
}

// NextScheduledCheck returns the earliest non-zero NextCheck metadata across
// editions. This is a scheduled library refresh tick, not a release date.
func (s WorkSummary) NextScheduledCheck() (time.Time, bool) {
	var earliest time.Time
	for _, ed := range s.Editions {
		if ed.NextCheck.IsZero() {
			continue
		}
		if earliest.IsZero() || ed.NextCheck.Before(earliest) {
			earliest = ed.NextCheck
		}
	}
	return earliest, !earliest.IsZero()
}

// EditionByManga returns the forecast for the given member manga ID, if present.
func (s WorkSummary) EditionByManga(mangaID int) (EditionForecast, bool) {
	for _, ed := range s.Editions {
		if ed.MangaID == mangaID {
			return ed, true
		}
	}
	return EditionForecast{}, false
}

// HasReason reports whether any edition carries the exact reason r.
func (s WorkSummary) HasReason(r Reason) bool {
	for _, ed := range s.Editions {
		if ed.Reason == r {
			return true
		}
	}
	return false
}

// BuildCalendar buckets actual chapter releases and valid predicted release
// windows into local calendar days within [since, until) using local-timezone
// midnight boundaries (DST-safe, including zones that skip midnight).
//
// NextCheck timestamps are never placed into release calendar day buckets; they
// are returned separately in Calendar.ScheduledChecks.
func BuildCalendar(items []backend.UpdateForecast, since, until time.Time, loc *time.Location) Calendar {
	if loc == nil {
		loc = time.Local
	}
	cal := Calendar{
		Since:    since,
		Until:    until,
		Location: loc,
	}
	if since.IsZero() || until.IsZero() || !until.After(since) || len(items) == 0 {
		return cal
	}

	type releaseDedupKey struct {
		work      WorkKey
		mangaID   int
		sourceID  string
		chapterID int
		atNano    int64
	}
	type predDedupKey struct {
		work      WorkKey
		mangaID   int
		sourceID  string
		startNano int64
		endNano   int64
		reason    Reason
		samples   int
		checkNano int64
	}
	type checkDedupKey struct {
		work      WorkKey
		mangaID   int
		sourceID  string
		checkNano int64
	}

	seenReleases := make(map[releaseDedupKey]struct{})
	seenPreds := make(map[predDedupKey]struct{})
	seenChecks := make(map[checkDedupKey]struct{})

	var releases []ReleaseEvent
	var preds []PredictionEvent
	var checks []ScheduledCheck

	for _, f := range items {
		primary := resolvePrimaryMangaID(f)
		wk := WorkKeyOf(f.WorkID, primary)

		for _, h := range f.History {
			if h.At.IsZero() || h.At.Before(since) || !h.At.Before(until) {
				continue
			}
			atNano := int64(0)
			if h.ChapterID == 0 {
				atNano = h.At.UTC().UnixNano()
			}
			dk := releaseDedupKey{
				work:      wk,
				mangaID:   h.MangaID,
				sourceID:  h.SourceID,
				chapterID: h.ChapterID,
				atNano:    atNano,
			}
			if _, dup := seenReleases[dk]; dup {
				continue
			}
			seenReleases[dk] = struct{}{}
			releases = append(releases, ReleaseEvent{
				WorkID:         f.WorkID,
				PrimaryMangaID: primary,
				MangaID:        h.MangaID,
				SourceID:       h.SourceID,
				ChapterID:      h.ChapterID,
				At:             h.At,
			})
		}

		for _, p := range f.Predictions {
			if !p.NextCheck.IsZero() {
				ck := checkDedupKey{
					work:      wk,
					mangaID:   p.MangaID,
					sourceID:  p.SourceID,
					checkNano: timeNano(p.NextCheck),
				}
				if _, dup := seenChecks[ck]; !dup {
					seenChecks[ck] = struct{}{}
					checks = append(checks, ScheduledCheck{
						WorkID:         f.WorkID,
						PrimaryMangaID: primary,
						MangaID:        p.MangaID,
						SourceID:       p.SourceID,
						NextCheck:      p.NextCheck,
					})
				}
			}

			if !hasValidWindow(p) || !windowOverlaps(p.Start, p.End, since, until) {
				continue
			}
			reason := Reason(p.Reason)
			pk := predDedupKey{
				work:      wk,
				mangaID:   p.MangaID,
				sourceID:  p.SourceID,
				startNano: timeNano(p.Start),
				endNano:   timeNano(p.End),
				reason:    reason,
				samples:   p.Samples,
				checkNano: timeNano(p.NextCheck),
			}
			if _, dup := seenPreds[pk]; dup {
				continue
			}
			seenPreds[pk] = struct{}{}
			preds = append(preds, PredictionEvent{
				WorkID:         f.WorkID,
				PrimaryMangaID: primary,
				MangaID:        p.MangaID,
				SourceID:       p.SourceID,
				Start:          p.Start,
				End:            p.End,
				Reason:         reason,
				Samples:        p.Samples,
				MultiDay:       isMultiDay(p.Start, p.End, loc),
			})
		}
	}

	type dayKey struct {
		y int
		m time.Month
		d int
	}
	buckets := make(map[dayKey]*CalendarDay)
	bucketFor := func(dayStart time.Time) *CalendarDay {
		y, m, d := dayStart.Date()
		dk := dayKey{y: y, m: m, d: d}
		if b := buckets[dk]; b != nil {
			return b
		}
		b := &CalendarDay{Date: dayStart}
		buckets[dk] = b
		return b
	}

	for _, ev := range releases {
		dayStart := localMidnight(ev.At, loc)
		b := bucketFor(dayStart)
		b.Actual = append(b.Actual, ev)
	}

	for _, ev := range preds {
		effStart := ev.Start
		if effStart.Before(since) {
			effStart = since
		}
		effEnd := ev.End
		if effEnd.After(until) {
			effEnd = until
		}
		for dayStart := localMidnight(effStart, loc); dayStart.Before(until); dayStart = nextLocalDay(dayStart, loc) {
			dayEnd := nextLocalDay(dayStart, loc)
			if !dayStart.Before(effEnd) && !ev.End.Equal(ev.Start) {
				break
			}
			if ev.End.Equal(ev.Start) && !dayStart.Equal(localMidnight(ev.Start, loc)) {
				break
			}
			if !windowOverlaps(ev.Start, ev.End, maxTime(dayStart, since), minTime(dayEnd, until)) {
				continue
			}
			dayEv := ev
			dayEv.ContinuesFromPrev = ev.Start.Before(dayStart)
			dayEv.ContinuesToNext = ev.End.After(dayEnd)
			b := bucketFor(dayStart)
			b.Predicted = append(b.Predicted, dayEv)
			if !dayEnd.Before(effEnd) {
				break
			}
		}
	}

	if len(buckets) > 0 {
		days := make([]CalendarDay, 0, len(buckets))
		for _, b := range buckets {
			slices.SortFunc(b.Actual, compareReleaseEvent)
			slices.SortFunc(b.Predicted, comparePredictionEvent)
			days = append(days, *b)
		}
		slices.SortFunc(days, func(a, b CalendarDay) int {
			return a.Date.Compare(b.Date)
		})
		cal.Days = days
	}

	if len(checks) > 0 {
		slices.SortFunc(checks, compareScheduledCheck)
		cal.ScheduledChecks = checks
	}

	return cal
}

// SummarizeWork projects a single backend.UpdateForecast into a deduplicated
// WorkSummary. IsOverdue is derived solely from HasWindow and now.After(End).
func SummarizeWork(f backend.UpdateForecast, now time.Time) WorkSummary {
	summaries := SummarizeWorks([]backend.UpdateForecast{f}, now)
	if len(summaries) == 0 {
		return WorkSummary{}
	}
	return summaries[0]
}

// SummarizeWorks groups and deduplicates forecasts by work identity while
// preserving all per-edition predictions and full release history (including
// out-of-window backfill chapters).
func SummarizeWorks(items []backend.UpdateForecast, now time.Time) []WorkSummary {
	if len(items) == 0 {
		return nil
	}

	type releaseDedupKey struct {
		mangaID   int
		sourceID  string
		chapterID int
		atNano    int64
	}
	type editionDedupKey struct {
		mangaID   int
		sourceID  string
		startNano int64
		endNano   int64
		reason    Reason
		samples   int
		checkNano int64
	}
	type group struct {
		summary      WorkSummary
		seenReleases map[releaseDedupKey]struct{}
		seenEditions map[editionDedupKey]struct{}
	}

	groups := make(map[WorkKey]*group, len(items))
	order := make([]WorkKey, 0, len(items))

	for _, f := range items {
		primary := resolvePrimaryMangaID(f)
		wk := WorkKeyOf(f.WorkID, primary)
		g := groups[wk]
		if g == nil {
			g = &group{
				summary: WorkSummary{
					WorkID:         f.WorkID,
					PrimaryMangaID: primary,
					Key:            wk,
				},
				seenReleases: make(map[releaseDedupKey]struct{}),
				seenEditions: make(map[editionDedupKey]struct{}),
			}
			groups[wk] = g
			order = append(order, wk)
		} else if g.summary.PrimaryMangaID == 0 && primary != 0 {
			g.summary.PrimaryMangaID = primary
		}

		for _, h := range f.History {
			if h.At.IsZero() {
				continue
			}
			atNano := int64(0)
			if h.ChapterID == 0 {
				atNano = h.At.UTC().UnixNano()
			}
			rk := releaseDedupKey{
				mangaID:   h.MangaID,
				sourceID:  h.SourceID,
				chapterID: h.ChapterID,
				atNano:    atNano,
			}
			if _, dup := g.seenReleases[rk]; dup {
				continue
			}
			g.seenReleases[rk] = struct{}{}
			g.summary.History = append(g.summary.History, ReleaseEvent{
				WorkID:         g.summary.WorkID,
				PrimaryMangaID: g.summary.PrimaryMangaID,
				MangaID:        h.MangaID,
				SourceID:       h.SourceID,
				ChapterID:      h.ChapterID,
				At:             h.At,
			})
		}

		for _, p := range f.Predictions {
			reason := Reason(p.Reason)
			ek := editionDedupKey{
				mangaID:   p.MangaID,
				sourceID:  p.SourceID,
				startNano: timeNano(p.Start),
				endNano:   timeNano(p.End),
				reason:    reason,
				samples:   p.Samples,
				checkNano: timeNano(p.NextCheck),
			}
			if _, dup := g.seenEditions[ek]; dup {
				continue
			}
			g.seenEditions[ek] = struct{}{}
			hasWin := hasValidWindow(p)
			isOverdue := hasWin && !now.IsZero() && now.After(p.End)
			ed := EditionForecast{
				SourceID:    p.SourceID,
				MangaID:     p.MangaID,
				Start:       p.Start,
				End:         p.End,
				HasWindow:   hasWin,
				IsOverdue:   isOverdue,
				Reason:      reason,
				ReasonKnown: reason.Known(),
				Samples:     p.Samples,
				NextCheck:   p.NextCheck,
			}
			g.summary.Editions = append(g.summary.Editions, ed)
			if hasWin {
				g.summary.HasWindow = true
			}
			if isOverdue {
				g.summary.HasOverdue = true
			}
		}
	}

	out := make([]WorkSummary, 0, len(order))
	for _, wk := range order {
		s := groups[wk].summary
		slices.SortFunc(s.History, compareReleaseEvent)
		slices.SortFunc(s.Editions, compareEditionForecast)
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b WorkSummary) int {
		aStandalone := a.WorkID == 0
		bStandalone := b.WorkID == 0
		if aStandalone != bStandalone {
			if !aStandalone {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.WorkID, b.WorkID); c != 0 {
			return c
		}
		return cmp.Compare(a.PrimaryMangaID, b.PrimaryMangaID)
	})
	return out
}

func resolvePrimaryMangaID(f backend.UpdateForecast) int {
	if f.PrimaryMangaID != 0 {
		return f.PrimaryMangaID
	}
	for _, p := range f.Predictions {
		if p.MangaID != 0 {
			return p.MangaID
		}
	}
	for _, h := range f.History {
		if h.MangaID != 0 {
			return h.MangaID
		}
	}
	return 0
}

func hasValidWindow(p backend.UpdatePrediction) bool {
	return !p.Start.IsZero() && !p.End.IsZero() && !p.End.Before(p.Start)
}

func windowOverlaps(wStart, wEnd, rStart, rEnd time.Time) bool {
	if !rEnd.After(rStart) || wEnd.Before(wStart) {
		return false
	}
	if wEnd.Equal(wStart) {
		return !wStart.Before(rStart) && wStart.Before(rEnd)
	}
	return wStart.Before(rEnd) && wEnd.After(rStart)
}

func isMultiDay(start, end time.Time, loc *time.Location) bool {
	startDay := localMidnight(start, loc)
	lastInstant := end
	if end.After(start) {
		lastInstant = end.Add(-time.Nanosecond)
	}
	return !startDay.Equal(localMidnight(lastInstant, loc))
}

// localMidnight returns the first instant of t's local date in loc.
func localMidnight(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return startOfLocalDay(y, m, d, loc)
}

// startOfLocalDay returns the first instant whose local date in loc is the
// given date. Some zones (e.g. America/Havana) move clocks forward at midnight,
// so 00:00 does not exist and time.Date normalizes it back into the previous
// date; the day then begins at the zone transition instead.
func startOfLocalDay(y int, m time.Month, d int, loc *time.Location) time.Time {
	// Normalize out-of-range days (e.g. March 32) before comparing dates.
	y, m, d = time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Date()
	t := time.Date(y, m, d, 0, 0, 0, 0, loc)
	if !localDateBefore(t, y, m, d) {
		return t
	}
	if _, end := t.ZoneBounds(); !end.IsZero() && !localDateBefore(end, y, m, d) {
		return end
	}
	return t
}

// localDateBefore reports whether t's own local date precedes y-m-d.
func localDateBefore(t time.Time, y int, m time.Month, d int) bool {
	ty, tm, td := t.Date()
	if ty != y {
		return ty < y
	}
	if tm != m {
		return tm < m
	}
	return td < d
}

// nextLocalDay returns the start of the local date after day's. The result is
// always strictly after day so calendar iteration cannot stall on a zone
// transition that time.Date fails to resolve.
func nextLocalDay(day time.Time, loc *time.Location) time.Time {
	y, m, d := day.In(loc).Date()
	for i := 1; i <= 3; i++ {
		if next := startOfLocalDay(y, m, d+i, loc); next.After(day) {
			return next
		}
	}
	return day.Add(24 * time.Hour)
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func timeNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UTC().UnixNano()
}

func compareReleaseEvent(a, b ReleaseEvent) int {
	if c := a.At.Compare(b.At); c != 0 {
		return c
	}
	if c := cmp.Compare(a.WorkID, b.WorkID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.PrimaryMangaID, b.PrimaryMangaID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.MangaID, b.MangaID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.SourceID, b.SourceID); c != 0 {
		return c
	}
	return cmp.Compare(a.ChapterID, b.ChapterID)
}

func comparePredictionEvent(a, b PredictionEvent) int {
	if c := a.Start.Compare(b.Start); c != 0 {
		return c
	}
	if c := a.End.Compare(b.End); c != 0 {
		return c
	}
	if c := cmp.Compare(a.WorkID, b.WorkID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.PrimaryMangaID, b.PrimaryMangaID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.MangaID, b.MangaID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.SourceID, b.SourceID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Reason, b.Reason); c != 0 {
		return c
	}
	return cmp.Compare(a.Samples, b.Samples)
}

func compareScheduledCheck(a, b ScheduledCheck) int {
	if c := a.NextCheck.Compare(b.NextCheck); c != 0 {
		return c
	}
	if c := cmp.Compare(a.WorkID, b.WorkID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.PrimaryMangaID, b.PrimaryMangaID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.MangaID, b.MangaID); c != 0 {
		return c
	}
	return cmp.Compare(a.SourceID, b.SourceID)
}

func compareEditionWindow(a, b EditionForecast) int {
	if c := a.Start.Compare(b.Start); c != 0 {
		return c
	}
	if c := a.End.Compare(b.End); c != 0 {
		return c
	}
	if c := cmp.Compare(a.MangaID, b.MangaID); c != 0 {
		return c
	}
	return cmp.Compare(a.SourceID, b.SourceID)
}

func compareEditionForecast(a, b EditionForecast) int {
	if a.HasWindow != b.HasWindow {
		if a.HasWindow {
			return -1
		}
		return 1
	}
	if a.HasWindow {
		if c := compareEditionWindow(a, b); c != 0 {
			return c
		}
	} else {
		if c := cmp.Compare(a.MangaID, b.MangaID); c != 0 {
			return c
		}
		if c := cmp.Compare(a.SourceID, b.SourceID); c != 0 {
			return c
		}
	}
	if c := cmp.Compare(a.Reason, b.Reason); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Samples, b.Samples); c != 0 {
		return c
	}
	return a.NextCheck.Compare(b.NextCheck)
}
