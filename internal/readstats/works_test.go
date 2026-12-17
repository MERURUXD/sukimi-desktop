package readstats

import (
	"testing"
	"time"
)

// 会话按作品合并来源；同一话第二次读完算重读；没有会话的那天按历史数读完的话，有会话的那天历史不再算。
func TestLogWorks(t *testing.T) {
	loc := time.FixedZone("", 8*3600)
	day := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, loc) }
	sessions := []Session{
		// 作品 1 有两个来源：10 号读完第 1 话，12 号在另一来源重读同一话，又读完第 2 话
		{Manga: 1, Chapter: 11, Start: day(10, 20), Active: 10 * time.Minute, Completed: day(10, 21)},
		{Manga: 2, Chapter: 11, Start: day(12, 20), Active: 5 * time.Minute, Completed: day(12, 21)},
		{Manga: 2, Chapter: 12, Start: day(12, 22), Active: 7 * time.Minute, Completed: day(12, 23)},
		// 作品 3 只读了一半
		{Manga: 3, Chapter: 31, Start: day(11, 9), Active: 3 * time.Minute},
	}
	reads := []Read{
		{Manga: 4, At: day(8, 10)},  // 没有会话的那天：算一话
		{Manga: 1, At: day(12, 21)}, // 有会话的那天：会话已经算过
		{Manga: 3, At: day(1, 10)},  // 这段以前读过，作品 3 不是新开始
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
	// 只看 12 号：重读的那话仍是重读，作品 1 不算新开始
	got = l.Works(day(12, 0), day(13, 0), keyOf)
	if len(got) != 1 || got[0].Chapters != 2 || got[0].Rereads != 1 || got[0].New(day(12, 0), day(13, 0)) {
		t.Errorf("Unexpected entry 12: %+v", got)
	}
}

// 先开始的一次后读完：按读完的先后定哪次是重读。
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
