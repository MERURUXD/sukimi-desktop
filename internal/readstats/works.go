package readstats

import (
	"cmp"
	"slices"
	"time"
)

// Session 是一次阅读会话：进入某一话读的一次。Completed 为零说这一次没读到最后。
type Session struct {
	Manga     int
	Chapter   int64
	Start     time.Time
	Active    time.Duration
	Completed time.Time
}

// Read 是历史里一话最后一次读的时间：没有会话记录的日子按它数读完的话。
type Read struct {
	Manga int
	At    time.Time
}

// Log 是按作品汇总要用的全部阅读：会话和历史。
type Log struct {
	loc      *time.Location
	sessions []Session
	reads    []Read
	timed    map[int]bool      // 有会话记录的日子，这些天的读完只看会话
	rereads  []bool            // 与 sessions 对应：这一次读完的那话以前已读完过
	first    map[int]time.Time // 每部（条目）最早读的时间
}

// NewLog 整理会话与历史。会话按开始时间排；同一话的第二次读完起算重读。
func NewLog(sessions []Session, reads []Read, loc *time.Location) *Log {
	l := &Log{loc: loc, sessions: slices.Clone(sessions), reads: reads, timed: map[int]bool{}, first: map[int]time.Time{}}
	slices.SortStableFunc(l.sessions, func(a, b Session) int { return a.Start.Compare(b.Start) })
	note := func(manga int, at time.Time) {
		if f, ok := l.first[manga]; !ok || at.Before(f) {
			l.first[manga] = at
		}
	}
	// 读完按读完的时刻先后算：先开始的一次也可能后读完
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

// WorkStat 是一部作品在一段时间里的阅读。Key 由调用方按条目归到作品得出。
type WorkStat struct {
	Key      int64
	Mangas   []int // 这段时间读过的条目，最近读的在前
	Duration time.Duration
	Chapters int // 读完的话，含重读
	Rereads  int // 其中重读的话
	Last     time.Time
	First    time.Time // 这部最早读的时间（不限这段）
	Timed    bool      // 这段时间有会话记录
}

// New 说这部是在 [from, to) 里开始读的。
func (w WorkStat) New(from, to time.Time) bool {
	return !w.First.IsZero() && !w.First.Before(from) && w.First.Before(to)
}

// Works 按作品汇总 [from, to) 里的阅读：时长按会话开始的时间算，读完按读完的时刻；
// 没有会话记录的日子退回按历史里最后阅读的时间数读完的话，和按天的统计一致。按最近读排。
func (l *Log) Works(from, to time.Time, keyOf func(manga int) int64) []WorkStat {
	in := func(t time.Time) bool { return !t.IsZero() && !t.Before(from) && t.Before(to) }
	byKey := map[int64]*WorkStat{}
	last := map[int64]map[int]time.Time{}
	// 作品最早读的时间看它所有的条目，不只是这段里读过的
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
