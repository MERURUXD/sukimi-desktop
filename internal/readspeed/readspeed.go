// Package readspeed estimates how long the rest of a chapter, or catching up
// on a work, takes at the reader's own pace.
//
// Each sample is one visit's active time over the distinct pages it showed.
// Visits that showed few pages, or whose pace is implausible (skimming by
// jumping pages, or a long pause that the idle cutoff did not catch), are
// left out. The pace is the median of what remains, taken from the first
// level with enough samples: this work in the current mode, the current mode
// across all works, then everything.
package readspeed

import (
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readsession"
)

// Reading modes recorded with a visit.
const (
	Paged = "paged"
	Strip = "strip"
)

const (
	// MinPages is the fewest distinct pages a visit needs to count.
	MinPages = 3
	// MinSamples is the fewest usable visits a level needs.
	MinSamples = 3
	// Paces outside this range per page are treated as jumping or pausing.
	fastest = time.Second
	slowest = 3 * time.Minute
)

// SessionID returns a new visit ID that records the reading mode, since the
// server keeps the ID but does not know the mode.
func SessionID(mode string) string {
	switch mode {
	case Strip:
		return "s-" + readsession.NewID()
	case Paged:
		return "p-" + readsession.NewID()
	}
	return readsession.NewID()
}

// ModeOf reads the mode back from a visit ID, or "" when it was not recorded.
func ModeOf(id string) string {
	switch {
	case strings.HasPrefix(id, "s-"):
		return Strip
	case strings.HasPrefix(id, "p-"):
		return Paged
	}
	return ""
}

// Sample is one visit.
type Sample struct {
	Manga     int
	Session   string
	Active    time.Duration
	Pages     int
	PageCount int
}

// Basis names the level a pace came from.
type Basis int

const (
	BasisWork    Basis = iota // this work, same mode
	BasisMode                 // all works, same mode
	BasisAll                  // all works, any mode
	BasisWorkAll              // this work, any/unrecorded mode
)

// Pace is the estimated active time per page.
type Pace struct {
	PerPage time.Duration
	Basis   Basis
	Samples int
}

// ChapterRemaining describes a chapter's size and progress for
// EstimateRemaining.
type ChapterRemaining struct {
	Pages    int
	LastPage int
	Read     bool
}

// Estimate finds the pace for mode, with inWork telling which manga belong
// to the work being read. It reports false without enough usable samples.
func Estimate(samples []Sample, inWork func(manga int) bool, mode string) (Pace, bool) {
	seen := map[string]bool{}
	type rate struct {
		manga int
		mode  string
		per   time.Duration
	}
	var rates []rate
	for _, s := range samples {
		if s.Session != "" {
			if seen[s.Session] {
				continue
			}
			seen[s.Session] = true
		}
		per, ok := usableRate(s)
		if !ok {
			continue
		}
		rates = append(rates, rate{s.Manga, ModeOf(s.Session), per})
	}
	levels := []struct {
		basis Basis
		keep  func(rate) bool
	}{
		{BasisWork, func(r rate) bool { return inWork(r.manga) && r.mode == mode }},
		{BasisMode, func(r rate) bool { return r.mode == mode }},
		// Without a known mode, an old visit may be either; a visit known to
		// be in the other mode is still closer than nothing.
		{BasisAll, func(rate) bool { return true }},
	}
	for _, l := range levels {
		var pers []time.Duration
		for _, r := range rates {
			if l.keep(r) {
				pers = append(pers, r.per)
			}
		}
		if len(pers) >= MinSamples {
			return Pace{PerPage: median(pers), Basis: l.basis, Samples: len(pers)}, true
		}
	}
	return Pace{}, false
}

// TypicalPages is the median chapter size seen in samples, or 0.
func TypicalPages(samples []Sample) int {
	var n []int
	for _, s := range samples {
		if s.PageCount > 0 {
			n = append(n, s.PageCount)
		}
	}
	return medianInt(n)
}

// TypicalPagesFor returns the median positive PageCount among samples in the
// work (when inWork is non-nil), falling back to the global median across all
// samples, or 0 if none exist. Repeated non-empty Session IDs are counted once.
func TypicalPagesFor(samples []Sample, inWork func(manga int) bool) int {
	seen := map[string]bool{}
	var work, all []int
	for _, s := range samples {
		if s.PageCount <= 0 {
			continue
		}
		if s.Session != "" {
			if seen[s.Session] {
				continue
			}
			seen[s.Session] = true
		}
		all = append(all, s.PageCount)
		if inWork != nil && inWork(s.Manga) {
			work = append(work, s.PageCount)
		}
	}
	if len(work) > 0 {
		return medianInt(work)
	}
	return medianInt(all)
}

// EstimateRemaining estimates the active time needed to finish all unread
// chapters at pace.PerPage. Chapters without a positive page count fall back
// to typicalPages. It reports false when pace.PerPage <= 0 or any unread
// chapter still has an unknown page count.
func EstimateRemaining(pace Pace, chapters []ChapterRemaining, typicalPages int) (time.Duration, bool) {
	if pace.PerPage <= 0 {
		return 0, false
	}
	pages := 0
	for _, c := range chapters {
		if c.Read {
			continue
		}
		n := c.Pages
		if n <= 0 {
			n = typicalPages
		}
		if n <= 0 {
			return 0, false
		}
		pages += max(0, n-max(0, c.LastPage))
	}
	return time.Duration(pages) * pace.PerPage, true
}

type mangaModeKey struct {
	manga int
	mode  string
}

// Index pre-indexes deduplicated samples once so pace and typical-page
// lookups across many works avoid rescanning the full sample slice.
// An Index is immutable after NewIndex returns and safe for concurrent reads.
type Index struct {
	allRates     []time.Duration
	byMode       map[string][]time.Duration
	byManga      map[int][]time.Duration
	byMangaMode  map[mangaModeKey][]time.Duration
	allPages     []int
	pagesByManga map[int][]int
}

// NewIndex builds a reusable lookup index over samples in a single pass plus
// per-bucket sorting. Rate deduplication matches Estimate; page-count
// deduplication matches TypicalPagesFor.
func NewIndex(samples []Sample) *Index {
	idx := &Index{
		byMode:       map[string][]time.Duration{},
		byManga:      map[int][]time.Duration{},
		byMangaMode:  map[mangaModeKey][]time.Duration{},
		pagesByManga: map[int][]int{},
	}
	seenRate := map[string]bool{}
	seenPages := map[string]bool{}
	for _, s := range samples {
		if s.PageCount > 0 {
			dup := false
			if s.Session != "" {
				if seenPages[s.Session] {
					dup = true
				} else {
					seenPages[s.Session] = true
				}
			}
			if !dup {
				idx.allPages = append(idx.allPages, s.PageCount)
				idx.pagesByManga[s.Manga] = append(idx.pagesByManga[s.Manga], s.PageCount)
			}
		}
		if s.Session != "" {
			if seenRate[s.Session] {
				continue
			}
			seenRate[s.Session] = true
		}
		per, ok := usableRate(s)
		if !ok {
			continue
		}
		mode := ModeOf(s.Session)
		key := mangaModeKey{manga: s.Manga, mode: mode}
		idx.allRates = append(idx.allRates, per)
		idx.byMode[mode] = append(idx.byMode[mode], per)
		idx.byManga[s.Manga] = append(idx.byManga[s.Manga], per)
		idx.byMangaMode[key] = append(idx.byMangaMode[key], per)
	}
	slices.Sort(idx.allRates)
	for _, v := range idx.byMode {
		slices.Sort(v)
	}
	for _, v := range idx.byManga {
		slices.Sort(v)
	}
	for _, v := range idx.byMangaMode {
		slices.Sort(v)
	}
	slices.Sort(idx.allPages)
	for _, v := range idx.pagesByManga {
		slices.Sort(v)
	}
	return idx
}

// Estimate returns the pace for a work identified by mangaIDs using the same
// three-level fallback (BasisWork, BasisMode, BasisAll) as Estimate. Duplicate
// IDs in mangaIDs are ignored.
func (idx *Index) Estimate(mangaIDs []int, mode string) (Pace, bool) {
	if idx == nil {
		return Pace{}, false
	}
	if len(mangaIDs) == 1 {
		if pers := idx.byMangaMode[mangaModeKey{manga: mangaIDs[0], mode: mode}]; len(pers) >= MinSamples {
			return Pace{PerPage: sortedMedian(pers), Basis: BasisWork, Samples: len(pers)}, true
		}
	} else if len(mangaIDs) > 1 {
		var pers []time.Duration
		for _, id := range uniqueIDs(mangaIDs) {
			pers = append(pers, idx.byMangaMode[mangaModeKey{manga: id, mode: mode}]...)
		}
		if len(pers) >= MinSamples {
			return Pace{PerPage: median(pers), Basis: BasisWork, Samples: len(pers)}, true
		}
	}
	if pers := idx.byMode[mode]; len(pers) >= MinSamples {
		return Pace{PerPage: sortedMedian(pers), Basis: BasisMode, Samples: len(pers)}, true
	}
	if len(idx.allRates) >= MinSamples {
		return Pace{PerPage: sortedMedian(idx.allRates), Basis: BasisAll, Samples: len(idx.allRates)}, true
	}
	return Pace{}, false
}

// EstimateWorkOnly returns the pace using only samples belonging to mangaIDs:
// same-mode records first (BasisWork), then any/unrecorded mode records for the
// same work (BasisWorkAll). It never falls back to other works. Duplicate IDs
// in mangaIDs are ignored.
func (idx *Index) EstimateWorkOnly(mangaIDs []int, mode string) (Pace, bool) {
	if idx == nil || len(mangaIDs) == 0 {
		return Pace{}, false
	}
	if len(mangaIDs) == 1 {
		if pers := idx.byMangaMode[mangaModeKey{manga: mangaIDs[0], mode: mode}]; len(pers) >= MinSamples {
			return Pace{PerPage: sortedMedian(pers), Basis: BasisWork, Samples: len(pers)}, true
		}
		if pers := idx.byManga[mangaIDs[0]]; len(pers) >= MinSamples {
			return Pace{PerPage: sortedMedian(pers), Basis: BasisWorkAll, Samples: len(pers)}, true
		}
		return Pace{}, false
	}
	ids := uniqueIDs(mangaIDs)
	var sameMode []time.Duration
	for _, id := range ids {
		sameMode = append(sameMode, idx.byMangaMode[mangaModeKey{manga: id, mode: mode}]...)
	}
	if len(sameMode) >= MinSamples {
		return Pace{PerPage: median(sameMode), Basis: BasisWork, Samples: len(sameMode)}, true
	}
	var allWork []time.Duration
	for _, id := range ids {
		allWork = append(allWork, idx.byManga[id]...)
	}
	if len(allWork) >= MinSamples {
		return Pace{PerPage: median(allWork), Basis: BasisWorkAll, Samples: len(allWork)}, true
	}
	return Pace{}, false
}

// TypicalPagesWorkOnly returns the median positive PageCount for mangaIDs, or
// 0 when this work has no recorded page counts. It never falls back to other
// works. Duplicate IDs in mangaIDs are ignored.
func (idx *Index) TypicalPagesWorkOnly(mangaIDs []int) int {
	if idx == nil || len(mangaIDs) == 0 {
		return 0
	}
	if len(mangaIDs) == 1 {
		if n := idx.pagesByManga[mangaIDs[0]]; len(n) > 0 {
			return n[len(n)/2]
		}
		return 0
	}
	var n []int
	for _, id := range uniqueIDs(mangaIDs) {
		n = append(n, idx.pagesByManga[id]...)
	}
	return medianInt(n)
}

// TypicalPages returns the median positive PageCount for mangaIDs, falling
// back to the global median across all indexed samples, or 0 if none exist.
// Duplicate IDs in mangaIDs are ignored.
func (idx *Index) TypicalPages(mangaIDs []int) int {
	if idx == nil {
		return 0
	}
	if len(mangaIDs) == 1 {
		if n := idx.pagesByManga[mangaIDs[0]]; len(n) > 0 {
			return n[len(n)/2]
		}
	} else if len(mangaIDs) > 1 {
		var n []int
		for _, id := range uniqueIDs(mangaIDs) {
			n = append(n, idx.pagesByManga[id]...)
		}
		if len(n) > 0 {
			return medianInt(n)
		}
	}
	if len(idx.allPages) == 0 {
		return 0
	}
	return idx.allPages[len(idx.allPages)/2]
}

func uniqueIDs(ids []int) []int {
	if len(ids) <= 16 {
		out := make([]int, 0, len(ids))
		for _, id := range ids {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		return out
	}
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// UsableRate returns a visit's per-page reading rate when it has enough
// distinct pages and falls within the plausible reading-speed range.
func UsableRate(s Sample) (time.Duration, bool) {
	return usableRate(s)
}

func usableRate(s Sample) (time.Duration, bool) {
	if s.Pages < MinPages || s.Active <= 0 {
		return 0, false
	}
	per := s.Active / time.Duration(s.Pages)
	if per < fastest || per > slowest {
		return 0, false
	}
	return per, true
}

func medianInt(n []int) int {
	if len(n) == 0 {
		return 0
	}
	slices.Sort(n)
	return n[len(n)/2]
}

func median(d []time.Duration) time.Duration {
	slices.Sort(d)
	return sortedMedian(d)
}

func sortedMedian(d []time.Duration) time.Duration {
	if len(d)%2 == 1 {
		return d[len(d)/2]
	}
	return (d[len(d)/2-1] + d[len(d)/2]) / 2
}
