package readstats

import (
	"testing"
	"time"
)

// Aggregate sessions across work members and count repeat completions as rereads. Use history only on dates without sessions.
func TestLogWorks(t *testing.T) {
	loc := time.FixedZone("", 8*3600)
	day := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, loc) }
	sessions := []Session{
		// Work 1 has two sources. Chapter 1 finished on the 10th, was reread on another source on the 12th, then chapter 2 was finished.
		{Manga: 1, Chapter: 11, Start: day(10, 20), Active: 10 * time.Minute, Completed: day(10, 21)},
		{Manga: 2, Chapter: 11, Start: day(12, 20), Active: 5 * time.Minute, Completed: day(12, 21)},
		{Manga: 2, Chapter: 12, Start: day(12, 22), Active: 7 * time.Minute, Completed: day(12, 23)},
		// Work 3 has only a partial read.
		{Manga: 3, Chapter: 31, Start: day(11, 9), Active: 3 * time.Minute},
	}
	reads := []Read{
		{Manga: 4, At: day(8, 10)},  // On the day without sessions, count one chapter from history.
		{Manga: 1, At: day(12, 21)}, // Do not count history again on a day already covered by sessions.
		{Manga: 3, At: day(1, 10)},  // Work 3 was read before the period and is not newly started.
	}
	l := NewLog(sessions, reads, loc)
	keyOf := func(m int) int64 {
		if m == 2 {
			return 1
		}
		return int64(m)
	}
	from, to := day(7, 0), day(14, 0)
	got := l.Works(from, to, keyOf)
	if len(got) != 3 {
		t.Fatalf("Unexpected works: %+v", got)
	}
	w1, w3, w4 := got[0], got[1], got[2]
	if w1.Key != 1 || w1.Chapters != 3 || w1.Rereads != 1 || w1.Duration != 22*time.Minute || !w1.Last.Equal(day(12, 23)) {
		t.Errorf("Unexpected work 1: %+v", w1)
	}
	if len(w1.Mangas) != 2 || w1.Mangas[0] != 2 || w1.Mangas[1] != 1 || !w1.New(from, to) {
		t.Errorf("Work 1: unexpected sources %v or new starts %v", w1.Mangas, w1.New(from, to))
	}
	if w3.Key != 3 || w3.Chapters != 0 || w3.Duration != 3*time.Minute || w3.New(from, to) {
		t.Errorf("Unexpected work 3: %+v", w3)
	}
	if w4.Key != 4 || w4.Chapters != 1 || w4.Duration != 0 || w4.Timed {
		t.Errorf("Unexpected work 4: %+v", w4)
	}
	// When selecting only the 12th, the repeated completion still counts as a reread and work 1 is not new.
	got = l.Works(day(12, 0), day(13, 0), keyOf)
	if len(got) != 1 || got[0].Chapters != 2 || got[0].Rereads != 1 || got[0].New(day(12, 0), day(13, 0)) {
		t.Errorf("Unexpected entry 12: %+v", got)
	}
}

// The session that starts first finishes later; completion order determines which read is the reread.
func TestLogRereadByCompletion(t *testing.T) {
	loc := time.UTC
	at := func(h int) time.Time { return time.Date(2026, 1, 5, h, 0, 0, 0, loc) }
	l := NewLog([]Session{
		{Manga: 1, Chapter: 7, Start: at(1), Completed: at(9)},
		{Manga: 1, Chapter: 7, Start: at(2), Completed: at(3)},
	}, nil, loc)
	if !l.rereads[0] || l.rereads[1] {
		t.Errorf("Unexpected reread result: %v", l.rereads)
	}
}
