package readspeed

import (
	"math"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// ChapterInput supplies the known state of one concrete chapter version.
type ChapterInput struct {
	ID       int
	Pages    int // 0 or negative when the server has not counted pages
	LastPage int // zero-based last viewed page index
	Read     bool
}

// EstimateStatus distinguishes a genuinely zero duration (nothing unread) from
// missing pace or page-count data.
type EstimateStatus uint8

const (
	EstimateUnknown EstimateStatus = iota
	EstimateReady
)

// WorkEstimate holds a resolved reading-time estimate along with its pace basis.
type WorkEstimate struct {
	Duration time.Duration
	Pace     Pace
	Pages    int
	Status   EstimateStatus
}

// OK reports whether Duration is known, including 0 when all chapters are read.
func (e WorkEstimate) OK() bool { return e.Status == EstimateReady }

// WorkInput describes a work's member IDs, reading mode, and chapter state.
// Supply Unified + ByRef for multi-source works or Chapters for single-source works.
type WorkInput struct {
	MangaIDs []int
	Mode     string
	Unified  *workch.Unified
	ByRef    map[workch.Ref]ChapterInput
	Chapters []ChapterInput
}

// ContinueEstimate holds the remaining time for the Continue Reading target
// chapter and, when available, the catch-up time for the full work.
type ContinueEstimate struct {
	Chapter WorkEstimate
	CatchUp WorkEstimate
}

// WorkSnapshot caches pace and typical page count for one work and mode over an
// immutable *Index so repeated chapter and work calculations stay O(chapters).
type WorkSnapshot struct {
	Index    *Index
	MangaIDs []int
	Mode     string
	Pace     Pace
	HasPace  bool
	Typical  int
}

// NewWorkSnapshot resolves the pace fallback chain (BasisWork -> BasisMode -> BasisAll)
// and typical page count (work median -> global median) for mangaIDs and mode.
func (idx *Index) NewWorkSnapshot(mangaIDs []int, mode string) WorkSnapshot {
	ids := slices.Clone(mangaIDs)
	pace, hasPace := idx.Estimate(ids, mode)
	return WorkSnapshot{
		Index:    idx,
		MangaIDs: ids,
		Mode:     mode,
		Pace:     pace,
		HasPace:  hasPace,
		Typical:  idx.TypicalPages(ids),
	}
}

// NewWorkOnlySnapshot resolves pace (BasisWork -> BasisWorkAll) and typical
// page count strictly from samples belonging to mangaIDs, never falling back
// to other works.
func (idx *Index) NewWorkOnlySnapshot(mangaIDs []int, mode string) WorkSnapshot {
	ids := slices.Clone(mangaIDs)
	pace, hasPace := idx.EstimateWorkOnly(ids, mode)
	return WorkSnapshot{
		Index:    idx,
		MangaIDs: ids,
		Mode:     mode,
		Pace:     pace,
		HasPace:  hasPace,
		Typical:  idx.TypicalPagesWorkOnly(ids),
	}
}

// EstimateChapter estimates the total active reading time for a single chapter.
// Non-positive page counts fall back to the snapshot's typical page count.
func (s WorkSnapshot) EstimateChapter(pages int) (WorkEstimate, bool) {
	if !s.HasPace || s.Pace.PerPage <= 0 {
		return WorkEstimate{}, false
	}
	n := resolvePages(pages, s.Typical)
	if n <= 0 {
		return WorkEstimate{}, false
	}
	return WorkEstimate{
		Duration: time.Duration(n) * s.Pace.PerPage,
		Pace:     s.Pace,
		Pages:    n,
		Status:   EstimateReady,
	}, true
}

// EstimateChapterRemaining estimates the active reading time left in one chapter.
//
// When lastVisible >= 0, it represents the zero-based highest page currently
// visible on screen (such as the last page of a double-page spread), so
// max(0, total-lastVisible-1) pages remain.
// When lastVisible < 0, the chapter is treated as unopened on screen and
// max(0, total-max(0, ch.LastPage)) pages remain.
func (s WorkSnapshot) EstimateChapterRemaining(ch ChapterInput, lastVisible int) (WorkEstimate, bool) {
	if !s.HasPace || s.Pace.PerPage <= 0 {
		return WorkEstimate{}, false
	}
	if ch.Read {
		return WorkEstimate{Pace: s.Pace, Status: EstimateReady}, true
	}
	n := resolvePages(ch.Pages, s.Typical)
	if n <= 0 {
		return WorkEstimate{}, false
	}
	var left int
	if lastVisible >= 0 {
		left = max(0, n-lastVisible-1)
	} else {
		left = max(0, n-max(0, ch.LastPage))
	}
	return WorkEstimate{
		Duration: time.Duration(left) * s.Pace.PerPage,
		Pace:     s.Pace,
		Pages:    left,
		Status:   EstimateReady,
	}, true
}

// AggregateUnified reduces a workch.Unified chapter projection to logical
// ChapterRemaining rows.
//
// Only workch.Same rows within the same workch.Sequence aggregate their version
// states (read if any version is read, best known positive page count, highest
// LastPage among unread versions). workch.Ambiguous rows — even sharing Conflict
// or Num — and entries with identical Key across different Sequences are never
// merged.
//
// It reports ok=false when any Single or Ambiguous row, or any workch.Same row
// with no known read version, is missing a version ref in byRef so callers
// never silently substitute TypicalPages for a missing chapter record.
func AggregateUnified(u workch.Unified, byRef map[workch.Ref]ChapterInput) ([]ChapterRemaining, bool) {
	var rows []ChapterRemaining
	for _, seq := range u.Sequences {
		for _, e := range seq.Entries {
			if e.Match == workch.Same {
				if len(e.Versions) == 0 {
					continue
				}
				agg := ChapterRemaining{}
				missing := false
				for _, ref := range e.Versions {
					ch, ok := byRef[ref]
					if !ok {
						missing = true
						continue
					}
					if ch.Read {
						agg.Read = true
					} else if ch.LastPage > agg.LastPage {
						agg.LastPage = ch.LastPage
					}
					if ch.Pages > agg.Pages {
						agg.Pages = ch.Pages
					}
				}
				// If a version is missing and none of the present versions is already
				// read, we cannot know whether the missing version is read or has a
				// better page count / resume position.
				if missing && !agg.Read {
					return nil, false
				}
				rows = append(rows, agg)
				continue
			}
			// Single and Ambiguous rows are never aggregated across rows or versions.
			for _, ref := range e.Versions {
				ch, ok := byRef[ref]
				if !ok {
					return nil, false
				}
				rows = append(rows, ChapterRemaining{
					Pages:    ch.Pages,
					LastPage: ch.LastPage,
					Read:     ch.Read,
				})
			}
		}
	}
	return rows, true
}

// EstimateWorkCatchUp estimates the active time needed to finish all unread
// logical chapters across a workch.Unified projection.
func (s WorkSnapshot) EstimateWorkCatchUp(u workch.Unified, byRef map[workch.Ref]ChapterInput) (WorkEstimate, bool) {
	if !s.HasPace || s.Pace.PerPage <= 0 {
		return WorkEstimate{}, false
	}
	rows, ok := AggregateUnified(u, byRef)
	if !ok {
		return WorkEstimate{}, false
	}
	return s.estimateRows(rows)
}

// EstimateCatchUp estimates the active time needed to finish all unread chapters
// in a single-source chapter slice.
func (s WorkSnapshot) EstimateCatchUp(chapters []ChapterInput) (WorkEstimate, bool) {
	if !s.HasPace || s.Pace.PerPage <= 0 {
		return WorkEstimate{}, false
	}
	rows := make([]ChapterRemaining, len(chapters))
	for i, c := range chapters {
		rows[i] = ChapterRemaining{Pages: c.Pages, LastPage: c.LastPage, Read: c.Read}
	}
	return s.estimateRows(rows)
}

// EstimateWork estimates catch-up time for WorkInput, using Unified when set and
// Chapters otherwise.
func (s WorkSnapshot) EstimateWork(in WorkInput) (WorkEstimate, bool) {
	if in.Unified != nil {
		return s.EstimateWorkCatchUp(*in.Unified, in.ByRef)
	}
	return s.EstimateCatchUp(in.Chapters)
}

// EstimateContinue estimates the remaining time for the Continue Reading target
// chapter (from its saved LastPage) and, when work chapters are provided, the
// whole-work catch-up duration.
//
// It returns ok=false when the target chapter cannot be estimated. CatchUp.OK()
// may independently be false when another unread chapter has an unknown page count.
func (s WorkSnapshot) EstimateContinue(target ChapterInput, work WorkInput) (ContinueEstimate, bool) {
	ch, ok := s.EstimateChapterRemaining(target, -1)
	if !ok {
		return ContinueEstimate{}, false
	}
	out := ContinueEstimate{Chapter: ch}
	if work.Unified != nil || len(work.Chapters) > 0 {
		if cu, ok := s.EstimateWork(work); ok {
			out.CatchUp = cu
		}
	}
	return out, true
}

func (s WorkSnapshot) estimateRows(rows []ChapterRemaining) (WorkEstimate, bool) {
	dur, ok := EstimateRemaining(s.Pace, rows, s.Typical)
	if !ok {
		return WorkEstimate{}, false
	}
	return WorkEstimate{
		Duration: dur,
		Pace:     s.Pace,
		Pages:    int(dur / s.Pace.PerPage),
		Status:   EstimateReady,
	}, true
}

// EstimateWorks batch-computes catch-up estimates keyed by caller ID (such as
// primary manga ID) over the shared pre-indexed Index. Works with unknown pace
// or unknown unread page counts are omitted from the returned map.
func (idx *Index) EstimateWorks(inputs map[int]WorkInput) map[int]WorkEstimate {
	if idx == nil || len(inputs) == 0 {
		return nil
	}
	out := make(map[int]WorkEstimate, len(inputs))
	for id, in := range inputs {
		snap := idx.NewWorkSnapshot(in.MangaIDs, in.Mode)
		if est, ok := snap.EstimateWork(in); ok {
			out[id] = est
		}
	}
	return out
}

// DurationMinutes is the canonical duration-to-minutes conversion shared with
// smart shelves (`estimatedMinutes`) so displayed minutes and shelf rules never
// disagree: negative durations return (0, false), exact 0 returns (0, true),
// and positive durations round to the nearest minute with a minimum of 1
// (matching rsDuration).
func DurationMinutes(d time.Duration) (int, bool) {
	if d < 0 {
		return 0, false
	}
	if d == 0 {
		return 0, true
	}
	return max(1, int(math.Round(d.Minutes()))), true
}

// EstimatedMinutes is the canonical WorkEstimate-to-minutes conversion shared
// with smart shelves (`estimatedMinutes`). Unknown estimates return (0, false);
// known estimates delegate to DurationMinutes.
func EstimatedMinutes(est WorkEstimate) (int, bool) {
	if !est.OK() {
		return 0, false
	}
	return DurationMinutes(est.Duration)
}

func resolvePages(pages, typical int) int {
	if pages > 0 {
		return pages
	}
	if typical > 0 {
		return typical
	}
	return 0
}
