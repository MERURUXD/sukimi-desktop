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
	BasisWork Basis = iota // this work, same mode
	BasisMode              // all works, same mode
	BasisAll               // all works, any mode
)

// Pace is the estimated active time per page.
type Pace struct {
	PerPage time.Duration
	Basis   Basis
	Samples int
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
		if s.Pages < MinPages || s.Active <= 0 {
			continue
		}
		per := s.Active / time.Duration(s.Pages)
		if per < fastest || per > slowest {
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
	if len(n) == 0 {
		return 0
	}
	slices.Sort(n)
	return n[len(n)/2]
}

func median(d []time.Duration) time.Duration {
	slices.Sort(d)
	if len(d)%2 == 1 {
		return d[len(d)/2]
	}
	return (d[len(d)/2-1] + d[len(d)/2]) / 2
}
