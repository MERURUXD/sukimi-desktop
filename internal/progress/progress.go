// Package progress decides what reader progress to send and in what order.
// It follows the web reader (src/features/reader/progress.ts and progressSync.ts):
//
//   - Delay writes after page turns (usually 600 ms) and keep the latest page.
//   - Mark the last page as read; omit read status for unfinished chapters so
//     previously read chapters stay read.
//   - Flush on chapter changes and when leaving the reader. Moving forward
//     marks the chapter being left as finished.
//   - Opening a read chapter without turning a page does not overwrite its
//     saved page with the first page.
//
// Unlike the web reader, only one write is in flight. Later writes queue and
// can merge by chapter, so a late result cannot overtake a newer write.
package progress

import (
	"slices"
	"time"
)

type Chapter struct {
	Page int // zero-based
	Read bool
}

// Write omits the read field when Read is false.
type Write struct {
	Manga   int // Owner of Chapter, needed only to resend a failed write.
	Chapter int
	Page    int
	Read    bool
	At      int64 // Reading time in Unix seconds for a resent write; zero means the time it is saved.
	Verify  bool  // The reader opened from a device copy without confirming server progress.
}

// At compares the reader position with the last write that will reach the
// server. A debounced write can still be cleared, but queued writes cannot.
func (s *Syncer) At(chapter int, c Chapter, page int, end bool) (Write, bool) {
	for _, w := range slices.Backward(s.queue) {
		if w.Chapter == chapter {
			c.Page = w.Page
			break
		}
	}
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

// Syncer sends writes in order. Use its methods on the UI thread. Save runs in
// a worker goroutine; Post dispatches completions, including Done, to the UI.
type Syncer struct {
	Delay time.Duration
	// Save runs one write in the background; Done receives its result unchanged.
	Save func(Write) (result any, err error)
	Post func(func())
	Done func(w Write, result any, err error)
	// With a nil After, time.AfterFunc schedules the callback and Post dispatches it to the UI.
	After func(d time.Duration, fn func()) (cancel func())

	pending *Write
	cancel  func()
	gen     int     // invalidates stale timer callbacks after Set or Flush
	queue   []Write // queue[0] is the in-flight write while writing is true
	writing bool
}

func (s *Syncer) Set(w Write) {
	if s.pending != nil {
		if s.pending.Chapter != w.Chapter {
			s.Flush()
		} else if s.pending.Read {
			w.Read = true
		}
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

// Clear drops an unread pending write for chapter. A pending Read write is
// kept so routine page-sync cancellations do not discard a recorded finish.
func (s *Syncer) Clear(chapter int) {
	if s.pending != nil && s.pending.Chapter == chapter && !s.pending.Read {
		s.Drop(chapter)
	}
}

// Drop unconditionally discards any pending write for chapter, including one
// carrying Read: true, and stops its debounce timer.
func (s *Syncer) Drop(chapter int) {
	if s.pending != nil && s.pending.Chapter == chapter {
		s.stopTimer()
		s.pending = nil
	}
}

// Absorb handles a failed write w from Done. If newer writes for that chapter
// are still unsent, it merges the read flag into them and returns true. With
// no newer unsent write, w remains current and Absorb returns false. An in-flight
// write is never modified.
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

// Resend submits a failed write without flushing a cancelable page turn.
// A newer turn for the same chapter takes precedence. Only an unsent turn
// can still inherit the failed write's completion flag.
func (s *Syncer) Resend(w Write) bool {
	if s.Absorb(w) || s.writing && s.queue[0].Chapter == w.Chapter {
		return false
	}
	s.enqueue(w)
	return true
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

// Unsent returns the latest write per chapter that has not completed, including
// the one in flight, and stops the debounce timer. Use it when abandoning the
// syncer: its remaining completions no longer say what was lost.
func (s *Syncer) Unsent() []Write {
	s.Flush()
	return s.Queued()
}

// Queued snapshots writes that can no longer be cancelled, including the
// in-flight write. It leaves any debounced page turn alone.
func (s *Syncer) Queued() []Write {
	// enqueue already coalesced every chapter except the in-flight one.
	out := slices.Clone(s.queue)
	for i := 1; i < len(out); i++ {
		if out[i].Chapter == out[0].Chapter {
			out[i].Read = out[i].Read || out[0].Read
			out[0] = out[i]
			return slices.Delete(out, i, i+1)
		}
	}
	return out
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
		start = 1 // do not change the write already in flight
	}
	for i := start; i < len(s.queue); i++ {
		if q := &s.queue[i]; q.Chapter == w.Chapter {
			w.Read = q.Read || w.Read
			*q = w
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
