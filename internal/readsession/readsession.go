// Package readsession 记进入某一话读的一次：什么时候开始、在前台读了多久、哪些页进过画面、读没读到最后。
//
// 计时只在窗口在前台时走（Resume / Pause），并且每次有操作（Touch、See）后最多再算 Idle：
// 人走开了，表停在最后一次操作的 Idle 之后。停表超过 Split 以后又有操作，这一次就算结束了（Stale），
// 接着读的算新的一次，不把隔了半天的阅读记到开始那天。
//
// 方法都不是并发安全的，在界面线程上调用；时间由调用方给，测试不必等真时间。
package readsession

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const (
	// Idle 是没有任何操作时表还走多久。
	Idle = 5 * time.Minute
	// Split 是停表多久以后再读算新的一次。
	Split = 30 * time.Minute
	// MaxActive 是一次最多记的时长（服务端的上限）。
	MaxActive = 24 * time.Hour
	// MaxPages 是页号和页数的上限（服务端的上限），超出的页不记，页数当不知道。
	MaxPages = 10000
	// MaxRanges 是一次上报最多带的页段数（服务端的上限）。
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
	mark    time.Time // 时长算到了这一刻
	input   time.Time // 最后一次操作
	counted time.Time // 最后一刻算进了时长的时间；Stale 按它判断
}

// NewID 是一次阅读的编号：128 位随机数的十六进制，合服务端要求的字符和长度。
func NewID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Start 开始读 chapter 的一次，窗口此刻在前台时 running 为真。pageCount 不知道时给 0。
func Start(id string, chapter, pageCount int, now time.Time, running bool) *Visit {
	if pageCount < 1 || pageCount > MaxPages {
		pageCount = 0
	}
	// 服务端按毫秒存时刻和时长：开始时刻对齐到毫秒，结束减开始才不会因为舍掉的零头比时长短
	now = now.Truncate(time.Millisecond)
	return &Visit{id: id, chapter: chapter, pageCount: pageCount, started: now, running: running, mark: now, input: now, counted: now}
}

func (v *Visit) ID() string     { return v.id }
func (v *Visit) Chapter() int   { return v.chapter }
func (v *Visit) PageCount() int { return v.pageCount }

// advance 把时长算到 now：在前台时，只算最后一次操作后 Idle 以内的部分。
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

// Touch 记一次操作（翻页、滚动、移动指针、按键）。
func (v *Visit) Touch(now time.Time) {
	v.advance(now)
	if now.After(v.input) {
		v.input = now
	}
	if v.running && now.After(v.counted) {
		v.counted = now
	}
}

// Pause 在窗口切到后台、最小化或被挡住时调用。
func (v *Visit) Pause(now time.Time) {
	v.advance(now)
	v.running = false
}

// Resume 在窗口回到前台时调用，回来就当有了操作。
func (v *Visit) Resume(now time.Time) {
	v.advance(now)
	v.running = true
	v.Touch(now)
}

// Idle 是离最后一次操作已经过了 Idle：停手了，再往后不算时长。
func (v *Visit) Idle(now time.Time) bool { return !now.Before(v.input.Add(Idle)) }

// Continue 让这一次接着 prev 读：最后一次操作沿用 prev 的，没人动时自己换到下一话不把空闲往后推。
func (v *Visit) Continue(prev *Visit) {
	if prev.input.Before(v.input) {
		v.input = prev.input
	}
}

// Stale 是从上一次算进时长到 now 已经超过 Split：这一次算结束了，接着读要开新的一次。
// 要在 Touch、See、Complete、Resume 之前问，它们会把这一刻算成在读。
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

// See 记一次操作，并记 page（从 0 起）进了画面。
func (v *Visit) See(page int, now time.Time) {
	v.Touch(now)
	v.Show(page, now)
}

// Show 记 page（从 0 起）进了画面，不算一次操作：图载完、排版定下来这类不是人动的变化用它，
// 不会把停手后的空闲往后推。页号超出页数或上限的不记。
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

// Complete 记一次操作，并记看到了这一话的最后一页。
func (v *Visit) Complete(now time.Time) {
	v.Touch(now)
	v.ReachEnd(now)
}

// ReachEnd 记看到了这一话的最后一页，不算一次操作；一次只记最早的那一回。
func (v *Visit) ReachEnd(now time.Time) {
	v.advance(now)
	if v.completed.IsZero() {
		v.completed = now
	}
}

// Report 是到 now 为止的累计，end 为真时带上结束时刻。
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
		// 跳着看的段太多时只报前面的，服务端按并集合并，少记几页比整次被拒好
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

// addPage 把 page 并进从小到大、不相邻的页段里。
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
	// rs[i] 是第一段 End >= page 的；page 已在其中，或紧挨着它的两端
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
