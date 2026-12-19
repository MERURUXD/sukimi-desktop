// Package timeline aggregates full-detail reading visits into local calendar
// days with deterministic session deduplication, honest reread detection, and
// exact edition/page jump targets. It performs no I/O and touches no UI state.
package timeline

import (
	"cmp"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Target identifies the exact original edition and optional zero-based landing
// page for jumping back to a recorded visit.
type Target struct {
	MangaID   int
	SourceID  string
	ChapterID int
	Page      int
	HasPage   bool
}

// Visit is a deduplicated reading visit enriched with its jump target and
// honest reread status.
type Visit struct {
	backend.ReadingVisit
	Target Target
	// Reread is true only when concrete evidence of an earlier prior visit to
	// the same chapter edition exists in the loaded history: a dated visit
	// that started before this one.
	Reread bool
	// RereadUnknown is true when Reread is false and an earlier visit cannot be
	// ruled out: the history is not Complete, or an undated visit to the same
	// chapter edition may have come first.
	RereadUnknown bool
}

// Day holds all deduplicated visits starting on one local calendar date.
type Day struct {
	Date        time.Time // Local midnight in the requested location.
	TotalActive time.Duration
	Visits      []Visit  // Newest first, with deterministic tie-breakers.
	MangaIDs    []int    // Unique covered manga IDs, sorted ascending.
	SourceIDs   []string // Unique non-empty covered source IDs, sorted ascending.
}

// Options configures timeline aggregation.
type Options struct {
	// Location selects local calendar day boundaries. Defaults to time.Local.
	Location *time.Location
	// Complete must be true only when the caller knows the supplied visits cover
	// the entire, unbounded history (no Since/Until filter and no next cursor).
	Complete bool
}

// Timeline is the day-grouped reading timeline.
type Timeline struct {
	Days []Day // Newest day first.
	// Undated holds visits whose Started timestamp is zero so they never create
	// a bogus calendar day bucket (e.g. 0001-01-01).
	Undated     []Visit
	TotalVisits int
	TotalActive time.Duration
	// FirstReadAt is zero unless FirstReadKnown is true.
	FirstReadAt time.Time
	// FirstReadKnown is true only when Complete is true and at least one visit
	// with a non-zero start time is present.
	FirstReadKnown bool
	Complete       bool
}

// DayBounds returns the inclusive-start, exclusive-end [since, until) local
// calendar day boundaries containing t in loc, using AddDate so DST transitions
// never shift a day boundary by an hour.
func DayBounds(t time.Time, loc *time.Location) (since, until time.Time) {
	if loc == nil {
		loc = time.Local
	}
	y, m, d := t.In(loc).Date()
	since = time.Date(y, m, d, 0, 0, 0, 0, loc)
	until = since.AddDate(0, 0, 1)
	return since, until
}

// RangeBounds converts inclusive calendar days [start, end] into local midnight
// [since, until) query bounds in loc. A zero start or end leaves that bound open.
func RangeBounds(start, end time.Time, loc *time.Location) (since, until time.Time) {
	if !start.IsZero() {
		since, _ = DayBounds(start, loc)
	}
	if !end.IsZero() {
		_, until = DayBounds(end, loc)
	}
	return since, until
}

// MergeVisits merges incoming cursor-page visits into existing visits without
// duplicating non-empty Session.IDs across page boundaries. Visits sharing a
// non-empty Session.ID are merged in place using the same rules as Build
// (longest Active, union of non-nil Pages, latest Ended/Completed, preserving
// nil Pages as unknown distinct from non-nil empty). Visits with an empty
// Session.ID are appended without deduplication. Inputs are never mutated.
func MergeVisits(existing, incoming []backend.ReadingVisit) []backend.ReadingVisit {
	out := make([]backend.ReadingVisit, 0, len(existing)+len(incoming))
	index := make(map[string]int, len(existing)+len(incoming))
	add := func(raw backend.ReadingVisit) {
		v := cloneVisit(raw)
		if v.ID == "" {
			out = append(out, v)
			return
		}
		if i, ok := index[v.ID]; ok {
			out[i] = mergeVisit(out[i], v)
			return
		}
		index[v.ID] = len(out)
		out = append(out, v)
	}
	for _, v := range existing {
		add(v)
	}
	for _, v := range incoming {
		add(v)
	}
	return out
}

// Build deduplicates visits, computes honest reread flags and first-read date,
// and groups visits by local calendar day newest first.
func Build(visits []backend.ReadingVisit, opts Options) Timeline {
	loc := opts.Location
	if loc == nil {
		loc = time.Local
	}
	deduped := MergeVisits(nil, visits)
	if len(deduped) == 0 {
		return Timeline{Complete: opts.Complete}
	}

	// Sort chronologically (oldest first) so reread detection only marks a
	// visit when a concrete prior visit to the same chapter edition exists.
	slices.SortFunc(deduped, compareVisitsAsc)

	type chapterKey struct {
		mangaID   int
		chapterID int
	}
	// Only a dated visit can prove that a later one is a reread. Undated visits
	// sort first for display but may have happened at any time, so a chapter
	// that has one leaves its other visits' order unknown.
	seenChapter := make(map[chapterKey]bool, len(deduped))
	visitsOf := make(map[chapterKey]int, len(deduped))
	undatedOf := make(map[chapterKey]int)
	for _, raw := range deduped {
		ck := chapterKey{mangaID: raw.MangaID, chapterID: raw.Chapter}
		visitsOf[ck]++
		if raw.Started.IsZero() {
			undatedOf[ck]++
		}
	}

	enriched := make([]Visit, len(deduped))
	var firstRead time.Time
	var totalActive time.Duration
	for i, raw := range deduped {
		if raw.Active > 0 {
			totalActive += raw.Active
		}
		if !raw.Started.IsZero() && (firstRead.IsZero() || raw.Started.Before(firstRead)) {
			firstRead = raw.Started
		}
		ck := chapterKey{mangaID: raw.MangaID, chapterID: raw.Chapter}
		reread := false
		unordered := false
		if raw.Started.IsZero() {
			unordered = visitsOf[ck] > 1
		} else {
			reread = seenChapter[ck]
			seenChapter[ck] = true
			unordered = undatedOf[ck] > 0
		}
		enriched[i] = Visit{
			ReadingVisit:  raw,
			Target:        targetOf(raw),
			Reread:        reread,
			RereadUnknown: !reread && (!opts.Complete || unordered),
		}
	}

	type dayKey struct {
		year  int
		month time.Month
		day   int
	}
	buckets := make(map[dayKey]*Day)
	order := make([]dayKey, 0)
	var undated []Visit
	for _, v := range enriched {
		if v.Started.IsZero() {
			undated = append(undated, v)
			continue
		}
		y, m, d := v.Started.In(loc).Date()
		k := dayKey{year: y, month: m, day: d}
		day := buckets[k]
		if day == nil {
			day = &Day{Date: time.Date(y, m, d, 0, 0, 0, 0, loc)}
			buckets[k] = day
			order = append(order, k)
		}
		if v.Active > 0 {
			day.TotalActive += v.Active
		}
		day.Visits = append(day.Visits, v)
	}
	if len(undated) > 0 {
		slices.SortFunc(undated, func(a, b Visit) int {
			return compareVisitsDesc(a.ReadingVisit, b.ReadingVisit)
		})
	}

	days := make([]Day, 0, len(order))
	for _, k := range order {
		day := buckets[k]
		slices.SortFunc(day.Visits, func(a, b Visit) int {
			return compareVisitsDesc(a.ReadingVisit, b.ReadingVisit)
		})
		mangaSet := make(map[int]struct{})
		sourceSet := make(map[string]struct{})
		for _, v := range day.Visits {
			if v.MangaID != 0 {
				mangaSet[v.MangaID] = struct{}{}
			}
			if v.SourceID != "" {
				sourceSet[v.SourceID] = struct{}{}
			}
		}
		if len(mangaSet) > 0 {
			day.MangaIDs = make([]int, 0, len(mangaSet))
			for id := range mangaSet {
				day.MangaIDs = append(day.MangaIDs, id)
			}
			slices.Sort(day.MangaIDs)
		}
		if len(sourceSet) > 0 {
			day.SourceIDs = make([]string, 0, len(sourceSet))
			for id := range sourceSet {
				day.SourceIDs = append(day.SourceIDs, id)
			}
			slices.Sort(day.SourceIDs)
		}
		days = append(days, *day)
	}
	slices.SortFunc(days, func(a, b Day) int {
		return b.Date.Compare(a.Date)
	})

	tl := Timeline{
		Days:        days,
		Undated:     undated,
		TotalVisits: len(enriched),
		TotalActive: totalActive,
		Complete:    opts.Complete,
	}
	if opts.Complete && !firstRead.IsZero() {
		tl.FirstReadAt = firstRead
		tl.FirstReadKnown = true
	}
	return tl
}

func targetOf(v backend.ReadingVisit) Target {
	t := Target{
		MangaID:   v.MangaID,
		SourceID:  v.SourceID,
		ChapterID: v.Chapter,
	}
	if len(v.Pages) > 0 {
		t.Page = v.Pages[0].Start
		t.HasPage = true
	}
	return t
}

func cloneVisit(v backend.ReadingVisit) backend.ReadingVisit {
	v.Pages = normalizePages(v.Pages)
	return v
}

func mergeVisit(a, b backend.ReadingVisit) backend.ReadingVisit {
	out := a
	if out.Chapter == 0 {
		out.Chapter = b.Chapter
	}
	if out.MangaID == 0 {
		out.MangaID = b.MangaID
	}
	if out.SourceID == "" {
		out.SourceID = b.SourceID
	}
	out.Started = earliestNonZero(a.Started, b.Started)
	out.Active = max(a.Active, b.Active)
	out.Ended = latestNonZero(a.Ended, b.Ended)
	out.Completed = latestNonZero(a.Completed, b.Completed)
	out.PageCount = max(a.PageCount, b.PageCount)
	out.Pages = unionPages(a.Pages, b.Pages)
	return out
}

func earliestNonZero(a, b time.Time) time.Time {
	switch {
	case a.IsZero():
		return b
	case b.IsZero():
		return a
	case b.Before(a):
		return b
	default:
		return a
	}
}

func latestNonZero(a, b time.Time) time.Time {
	switch {
	case a.IsZero():
		return b
	case b.IsZero():
		return a
	case b.After(a):
		return b
	default:
		return a
	}
}

// unionPages preserves nil (unknown) distinct from a non-nil empty slice
// (explicitly zero pages viewed). If either input is non-nil, the result is
// non-nil.
func unionPages(a, b []backend.PageRange) []backend.PageRange {
	if a == nil && b == nil {
		return nil
	}
	combined := make([]backend.PageRange, 0, len(a)+len(b))
	combined = append(combined, a...)
	combined = append(combined, b...)
	return normalizePages(combined)
}

// normalizePages sorts and merges valid [Start, End) ranges while keeping nil
// distinct from a non-nil empty slice.
func normalizePages(rs []backend.PageRange) []backend.PageRange {
	if rs == nil {
		return nil
	}
	valid := make([]backend.PageRange, 0, len(rs))
	for _, r := range rs {
		start := r.Start
		if start < 0 {
			start = 0
		}
		if r.End <= start {
			continue
		}
		valid = append(valid, backend.PageRange{Start: start, End: r.End})
	}
	if len(valid) == 0 {
		return []backend.PageRange{}
	}
	slices.SortFunc(valid, func(a, b backend.PageRange) int {
		if c := cmp.Compare(a.Start, b.Start); c != 0 {
			return c
		}
		return cmp.Compare(a.End, b.End)
	})
	out := valid[:1]
	for _, r := range valid[1:] {
		last := &out[len(out)-1]
		if r.Start <= last.End {
			last.End = max(last.End, r.End)
		} else {
			out = append(out, r)
		}
	}
	return out
}

func compareVisitsAsc(a, b backend.ReadingVisit) int {
	if c := a.Started.Compare(b.Started); c != 0 {
		return c
	}
	if c := a.Completed.Compare(b.Completed); c != 0 {
		return c
	}
	if c := a.Ended.Compare(b.Ended); c != 0 {
		return c
	}
	if c := cmp.Compare(a.ID, b.ID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.MangaID, b.MangaID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Chapter, b.Chapter); c != 0 {
		return c
	}
	if c := cmp.Compare(a.SourceID, b.SourceID); c != 0 {
		return c
	}
	return cmp.Compare(a.Active, b.Active)
}

func compareVisitsDesc(a, b backend.ReadingVisit) int {
	if c := b.Started.Compare(a.Started); c != 0 {
		return c
	}
	if c := b.Ended.Compare(a.Ended); c != 0 {
		return c
	}
	if c := b.Completed.Compare(a.Completed); c != 0 {
		return c
	}
	if c := cmp.Compare(a.ID, b.ID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.MangaID, b.MangaID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Chapter, b.Chapter); c != 0 {
		return c
	}
	if c := cmp.Compare(a.SourceID, b.SourceID); c != 0 {
		return c
	}
	return cmp.Compare(b.Active, a.Active)
}
