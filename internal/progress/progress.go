// Package progress 决定阅读进度什么时候写、写成什么，并按顺序写给服务端。
// 规则照网页版（src/features/reader/progress.ts、progressSync.ts）：
//   - 翻页后等 Delay（0.6 秒）再写，连翻几页只写最后一页；
//   - 读到一话最后一页标为已读，没读完时不带已读，免得把已读的话改回未读；
//   - 换话、离开阅读器时立刻写；往后换话等于这一话读完了；
//   - 打开一话已读的，还没翻页就不写，免得把上次的页码盖成第 1 页。
//
// 和网页版不同的是写入不并发：一次只发一个，后面的排队，同一话的合并，
// 晚到的旧结果就不会盖掉新的，也用不着网页版那样事后纠正。
package progress

import (
	"time"
)

type Chapter struct {
	Page int // 从 0 起
	Read bool
}

// Read 为 false 时不发送已读字段。
type Write struct {
	Chapter int
	Page    int
	Read    bool
}

func At(c Chapter, page int, end bool) (Write, bool) {
	if page == c.Page && !end {
		return Write{}, false
	}
	return Write{Page: page, Read: end && !c.Read}, true
}

func OnLeave(c Chapter, forward bool, last int) (Write, bool) {
	if !forward {
		return Write{}, false
	}
	return Write{Page: last, Read: !c.Read}, true
}

// Syncer 按顺序把进度写给服务端。除 Save 外的方法和回调都在界面线程上跑。
type Syncer struct {
	Delay time.Duration
	// Save 在后台 goroutine 里写一次，result 原样交给 Done。
	Save func(Write) (result any, err error)
	Post func(func())
	Done func(w Write, result any, err error)
	// After 零值时默认使用 time.AfterFunc 并经 Post 回到界面线程。
	After func(d time.Duration, fn func()) (cancel func())

	pending *Write
	cancel  func()
	gen     int     // 用于使 Set / Flush 前的过期计时回调失效
	queue   []Write // queue[0] 为在途请求
	writing bool
}

func (s *Syncer) Set(w Write) {
	if s.pending != nil && s.pending.Chapter != w.Chapter {
		s.Flush()
	}
	s.stopTimer()
	s.pending = &w
	gen := s.gen
	s.cancel = s.after(s.Delay, func() {
		if gen == s.gen {
			s.Flush()
		}
	})
}

func (s *Syncer) Clear(chapter int) {
	if s.pending != nil && s.pending.Chapter == chapter {
		s.stopTimer()
		s.pending = nil
	}
}

// Absorb 处理没写成的 w（在 Done 里调）：这一话之后又记了写入、还没发出（排着的或在等的）时 w 已经过时，它的已读
// 并过去（只增不减），返回真；没有就返回假，w 仍是这一话最新的进度。在途的不改。
func (s *Syncer) Absorb(w Write) bool {
	found := false
	if p := s.pending; p != nil && p.Chapter == w.Chapter {
		p.Read, found = p.Read || w.Read, true
	}
	for i := range s.queue {
		if q := &s.queue[i]; q.Chapter == w.Chapter && !(s.writing && i == 0) {
			q.Read, found = q.Read || w.Read, true
		}
	}
	return found
}

func (s *Syncer) Flush() {
	s.stopTimer()
	if s.pending == nil {
		return
	}
	w := *s.pending
	s.pending = nil
	s.enqueue(w)
}

func (s *Syncer) Pending() bool { return s.pending != nil || len(s.queue) > 0 }

func (s *Syncer) stopTimer() {
	s.gen++
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}

func (s *Syncer) after(d time.Duration, fn func()) func() {
	if s.After != nil {
		return s.After(d, fn)
	}
	t := time.AfterFunc(d, func() { s.Post(fn) })
	return func() { t.Stop() }
}

func (s *Syncer) enqueue(w Write) {
	start := 0
	if s.writing {
		start = 1 // 正在写的那个不能改
	}
	for i := start; i < len(s.queue); i++ {
		if q := &s.queue[i]; q.Chapter == w.Chapter {
			q.Page, q.Read = w.Page, q.Read || w.Read
			return
		}
	}
	s.queue = append(s.queue, w)
	s.next()
}

func (s *Syncer) next() {
	if s.writing || len(s.queue) == 0 {
		return
	}
	s.writing = true
	w := s.queue[0]
	go func() {
		res, err := s.Save(w)
		s.Post(func() {
			s.writing = false
			s.queue = s.queue[1:]
			if s.Done != nil {
				s.Done(w, res, err)
			}
			s.next()
		})
	}()
}
