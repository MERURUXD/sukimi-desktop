// Package readsession records a chapter visit: its start, active reading time,
// pages shown on screen, and whether the reader reached the end.
//
// Only foreground time counts, and only through Idle after the last input.
// If the gap since the last counted time exceeds Split, Stale tells the caller
// to start a new visit instead of attributing the next reading period to the
// old visit's start date.
//
// Call methods on the UI thread. Callers provide timestamps so tests can
// exercise these rules without waiting for the wall clock.
package readsession

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const (
	// Idle is the longest the clock runs after the last input.
	Idle = 5 * time.Minute
	// Split is the break length beyond which reading again starts a new visit.
	Split = 30 * time.Minute
	// MaxActive caps reported active time per visit to the server's limit.
	MaxActive = 24 * time.Hour
	// MaxPages caps the page count and is exclusive for zero-based page indices.
	// Excess indices are ignored and a larger page count is treated as unknown.
	MaxPages = 10000
	// MaxRanges caps the number of page ranges in one report.
	MaxRanges = 256
)

type Visit struct {
	id        string
	chapter   int
	started   time.Time
	pageCount int
	completed time.Time
	pages     []backend.PageRange

	active  time.Duration
	running bool
	mark    time.Time // time through which the clock has advanced
	input   time.Time // most recent user input
	counted time.Time // latest time credited as active; used by Stale
}

// NewID encodes 128 random bits as hex in the format the server accepts.
func NewID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Start begins a visit for chapter. Set running if the window is in the
// foreground, and use zero for an unknown page count.
func Start(id string, chapter, pageCount int, now time.Time, running bool) *Visit {
	if pageCount < 1 || pageCount > MaxPages {
		pageCount = 0
	}
	// The server stores milliseconds. Align the start so truncation does not
	// make the reported end-minus-start interval shorter than active time.
	now = now.Truncate(time.Millisecond)
	return &Visit{id: id, chapter: chapter, pageCount: pageCount, started: now, running: running, mark: now, input: now, counted: now}
}

func (v *Visit) ID() string     { return v.id }
func (v *Visit) Chapter() int   { return v.chapter }
func (v *Visit) PageCount() int { return v.pageCount }

// advance counts foreground time through now, capped at Idle after the last input.
func (v *Visit) advance(now time.Time) {
	if !now.After(v.mark) {
		return
	}
	if v.running {
		end := now
		if limit := v.input.Add(Idle); limit.Before(end) {
			end = limit
		}
		if end.After(v.mark) {
			v.active += end.Sub(v.mark)
			v.counted = end
		}
	}
	v.mark = now
}

// Touch records user input such as a page turn, scroll, pointer move, or key press.
func (v *Visit) Touch(now time.Time) {
	v.advance(now)
	if now.After(v.input) {
		v.input = now
	}
	if v.running && now.After(v.counted) {
		v.counted = now
	}
}

// Pause stops the clock when the window goes to the background, is minimized, or is obscured.
func (v *Visit) Pause(now time.Time) {
	v.advance(now)
	v.running = false
}

// Resume returns the clock to foreground operation and treats the return as input.
func (v *Visit) Resume(now time.Time) {
	v.advance(now)
	v.running = true
	v.Touch(now)
}

// Idle reports whether at least Idle has elapsed since the last input.
func (v *Visit) Idle(now time.Time) bool { return !now.Before(v.input.Add(Idle)) }

// Continue inherits the previous visit's last input time, so an automatic
// chapter change does not extend the idle cutoff.
func (v *Visit) Continue(prev *Visit) {
	if prev.input.Before(v.input) {
		v.input = prev.input
	}
}

// Stale reports that the gap since the last counted time exceeds Split.
// Check before Touch, See, Complete, or Resume, which can renew activity.
func (v *Visit) Stale(now time.Time) bool {
	last := v.counted
	if v.running {
		idle := v.input.Add(Idle)
		if now.Before(idle) {
			idle = now
		}
		if idle.After(last) {
			last = idle
		}
	}
	return now.Sub(last) > Split
}

// See records user input and marks the zero-based page as shown.
func (v *Visit) See(page int, now time.Time) {
	v.Touch(now)
	v.Show(page, now)
}

// Show records a visible zero-based page without treating it as input. Use
// it for image loads or completed layouts so they do not reset the idle clock.
// It ignores page indices outside the chapter or server limit.
func (v *Visit) Show(page int, now time.Time) {
	v.advance(now)
	limit := MaxPages
	if v.pageCount > 0 {
		limit = v.pageCount
	}
	if page < 0 || page >= limit {
		return
	}
	v.pages = addPage(v.pages, page)
}

// Complete records user input and the chapter's final page being reached.
func (v *Visit) Complete(now time.Time) {
	v.Touch(now)
	v.ReachEnd(now)
}

// ReachEnd records the first time the final page is reached without treating it as input.
func (v *Visit) ReachEnd(now time.Time) {
	v.advance(now)
	if v.completed.IsZero() {
		v.completed = now
	}
}

// Report returns the cumulative visit through now, including its end time if end is true.
func (v *Visit) Report(now time.Time, end bool) backend.ReadingSession {
	v.advance(now)
	s := backend.ReadingSession{
		ID: v.id, Chapter: v.chapter, Started: v.started, Active: min(v.active, MaxActive),
		Completed: v.completed, PageCount: v.pageCount, Pages: slices.Clone(v.pages),
	}
	if s.Pages == nil {
		s.Pages = []backend.PageRange{}
	}
	if len(s.Pages) > MaxRanges {
		// Keep the first ranges rather than have the server reject the visit.
		// The server unions page ranges across cumulative reports.
		s.Pages = s.Pages[:MaxRanges]
	}
	if end {
		s.Ended = now
		if s.Ended.Sub(s.Started) < s.Active {
			s.Ended = s.Started.Add(s.Active)
		}
	}
	return s
}

// addPage merges page into sorted, nonadjacent ranges.
func addPage(rs []backend.PageRange, page int) []backend.PageRange {
	i, _ := slices.BinarySearchFunc(rs, page, func(r backend.PageRange, p int) int {
		switch {
		case r.End < p:
			return -1
		case r.Start > p:
			return 1
		}
		return 0
	})
	// At i, the first range with End >= page may contain or touch page.
	if i < len(rs) {
		r := &rs[i]
		switch {
		case page >= r.Start && page < r.End:
			return rs
		case page == r.End:
			r.End++
			if i+1 < len(rs) && rs[i+1].Start == r.End {
				r.End = rs[i+1].End
				rs = slices.Delete(rs, i+1, i+2)
			}
			return rs
		case page == r.Start-1:
			r.Start--
			return rs
		}
	}
	return slices.Insert(rs, i, backend.PageRange{Start: page, End: page + 1})
}
