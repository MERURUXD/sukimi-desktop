package readstats

import (
	"cmp"
	"slices"
	"time"
)

// Session is one visit to a chapter in the reader. A zero Completed time means the session has no recorded completion.
type Session struct {
	Manga     int
	Chapter   int64
	Start     time.Time
	Active    time.Duration
	Completed time.Time
}

// Read records a completed chapter's last-read time from history, used for counts on days without any session start or completion.
type Read struct {
	Manga int
	At    time.Time
}

// Log holds the sessions and reading history used for work-level statistics.
type Log struct {
	loc      *time.Location
	sessions []Session
	reads    []Read
	timed    map[int]bool      // Local dates with a session start or completion; omit all history-based completion counts on those dates
	rereads  []bool            // Parallel to sessions: true for a completion after the first for that chapter ID in completion order.
	first    map[int]time.Time // Earliest recorded reading time per manga entry
}

// NewLog organizes session and history records. It sorts sessions by start time and marks later completions of the same chapter ID as rereads in completion-time order. Tied completions retain the sorted session order.
func NewLog(sessions []Session, reads []Read, loc *time.Location) *Log {
	l := &Log{loc: loc, sessions: slices.Clone(sessions), reads: reads, timed: map[int]bool{}, first: map[int]time.Time{}}
	slices.SortStableFunc(l.sessions, func(a, b Session) int { return a.Start.Compare(b.Start) })
	note := func(manga int, at time.Time) {
		if f, ok := l.first[manga]; !ok || at.Before(f) {
			l.first[manga] = at
		}
	}
	// Order completions by finish time: a session that starts earlier can finish later.
	done := make([]int, 0, len(l.sessions))
	for i, s := range l.sessions {
		l.timed[key(Midnight(s.Start.In(loc), loc))] = true
		if !s.Completed.IsZero() {
			l.timed[key(Midnight(s.Completed.In(loc), loc))] = true
			done = append(done, i)
		}
		note(s.Manga, s.Start)
	}
	slices.SortStableFunc(done, func(a, b int) int { return l.sessions[a].Completed.Compare(l.sessions[b].Completed) })
	l.rereads = make([]bool, len(l.sessions))
	seen := map[int64]bool{}
	for _, i := range done {
		ch := l.sessions[i].Chapter
		l.rereads[i] = seen[ch]
		seen[ch] = true
	}
	for _, r := range reads {
		note(r.Manga, r.At)
	}
	return l
}

// WorkStat holds reading totals for one work in a period. The caller supplies the Key by grouping manga entries into works.
type WorkStat struct {
	Key      int64
	Mangas   []int // Manga entries read in the period, most recent first; ties use ascending manga ID
	Duration time.Duration
	Chapters int // Chapters finished, including rereads
	Rereads  int // Completions counted as rereads
	Last     time.Time
	First    time.Time // Earliest recorded reading time across all entries for this work, not limited to the period
	Timed    bool      // A session for this work started or finished within the period
}

// New reports whether the earliest recorded reading time of this work is in [from, to).
func (w WorkStat) New(from, to time.Time) bool {
	return !w.First.IsZero() && !w.First.Before(from) && w.First.Before(to)
}

// Works aggregates reading by work over [from, to): active duration belongs to the session start, and completions to their finish times.
// On local dates with no session starts or completions anywhere in the log, count chapter completions by their last-read times in history. Sort works by most recent activity, then by ascending work key.
func (l *Log) Works(from, to time.Time, keyOf func(manga int) int64) []WorkStat {
	in := func(t time.Time) bool { return !t.IsZero() && !t.Before(from) && t.Before(to) }
	byKey := map[int64]*WorkStat{}
	last := map[int64]map[int]time.Time{}
	// Find the earliest recorded reading across all entries for each work, not just those read within the period.
	first := map[int64]time.Time{}
	for id, f := range l.first {
		k := keyOf(id)
		if g, ok := first[k]; !ok || f.Before(g) {
			first[k] = f
		}
	}
	touch := func(manga int, at time.Time) *WorkStat {
		k := keyOf(manga)
		w := byKey[k]
		if w == nil {
			w = &WorkStat{Key: k, First: first[k]}
			byKey[k] = w
			last[k] = map[int]time.Time{}
		}
		if at.After(w.Last) {
			w.Last = at
		}
		if at.After(last[k][manga]) {
			last[k][manga] = at
		}
		return w
	}
	for i, s := range l.sessions {
		if in(s.Start) {
			w := touch(s.Manga, s.Start)
			w.Duration += s.Active
			w.Timed = true
		}
		if in(s.Completed) {
			w := touch(s.Manga, s.Completed)
			w.Chapters++
			w.Timed = true
			if l.rereads[i] {
				w.Rereads++
			}
		}
	}
	for _, r := range l.reads {
		if !in(r.At) || l.timed[key(Midnight(r.At.In(l.loc), l.loc))] {
			continue
		}
		touch(r.Manga, r.At).Chapters++
	}
	out := make([]WorkStat, 0, len(byKey))
	for k, w := range byKey {
		for id := range last[k] {
			w.Mangas = append(w.Mangas, id)
		}
		at := last[k]
		slices.SortFunc(w.Mangas, func(a, b int) int {
			if c := at[b].Compare(at[a]); c != 0 {
				return c
			}
			return cmp.Compare(a, b)
		})
		out = append(out, *w)
	}
	slices.SortFunc(out, func(a, b WorkStat) int {
		if c := b.Last.Compare(a.Last); c != 0 {
			return c
		}
		return cmp.Compare(a.Key, b.Key)
	})
	return out
}
