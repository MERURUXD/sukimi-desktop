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

// Chapter 是服务端记着的一话的状态。
type Chapter struct {
	Page int // lastPageRead，从 0 起
	Read bool
}

// Write 是一次要写的进度。Read 为假时不发已读字段。
type Write struct {
	Chapter int // 章节 id
	Page    int
	Read    bool
}

// At 是翻到第 page 页（end 表示读到了这一话的结尾）后要写的进度；
// 停在服务端记着的那一页又没读完时不用写，返回 false。
func At(c Chapter, page int, end bool) (Write, bool) {
	if page == c.Page && !end {
		return Write{}, false
	}
	// 已读的话不再标一次，只更新页码
	return Write{Page: page, Read: end && !c.Read}, true
}

// OnLeave 是从一话换到另一话时补写的进度：往后换（forward）等于这一话读完了，停在最后一页 last。
// 往前换不补写，沿用翻页时记下的进度。
func OnLeave(c Chapter, forward bool, last int) (Write, bool) {
	if !forward {
		return Write{}, false
	}
	return Write{Page: last, Read: !c.Read}, true
}

// Syncer 按顺序把进度写给服务端。除 Save 外的方法和回调都在界面线程上跑。
type Syncer struct {
	Delay time.Duration
	// Save 在后台 goroutine 里写一次，result 原样交给 Done（服务端回的数据）。
	Save func(Write) (result any, err error)
	// Post 把后台的结果送回界面线程。
	Post func(func())
	// Done 在每次写完后调用（在界面线程上），err 为 nil 表示写上了。
	Done func(w Write, result any, err error)
	// After 在 d 之后调用 fn，返回取消的函数；默认用 time.AfterFunc，回调经 Post 回到界面线程。
	After func(d time.Duration, fn func()) (cancel func())

	pending *Write // 等着计时到点的
	cancel  func()
	gen     int     // 计时器到点时对得上才写，Set / Flush 都会换掉
	queue   []Write // 排着队的；queue[0] 是正在写的
	writing bool
}

// Set 记下要写的进度，Delay 后写；到点前再 Set 就换成新的。上一个是别的话的先马上写掉。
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

// Clear 丢掉还没写的 chapter 那一话的进度（翻回了服务端记着的那页，不用写了）。
func (s *Syncer) Clear(chapter int) {
	if s.pending != nil && s.pending.Chapter == chapter {
		s.stopTimer()
		s.pending = nil
	}
}

// Flush 马上写还没写的进度（换话、离开阅读器时）。
func (s *Syncer) Flush() {
	s.stopTimer()
	if s.pending == nil {
		return
	}
	w := *s.pending
	s.pending = nil
	s.enqueue(w)
}

// Pending 报告还有没写完的进度。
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

// enqueue 排进队；排着还没发的同一话合并成一个：页码取新的，标过已读就留着已读。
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
