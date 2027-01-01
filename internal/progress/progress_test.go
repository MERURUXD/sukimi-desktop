package progress

import (
	"slices"
	"sync"
	"testing"
	"time"
)

func TestAt(t *testing.T) {
	var s Syncer
	cases := []struct {
		name string
		c    Chapter
		page int
		end  bool
		want Write
		ok   bool
	}{
		{"停在记着的那页", Chapter{Page: 3}, 3, false, Write{}, false},
		{"翻到别的页", Chapter{Page: 3}, 4, false, Write{Page: 4}, true},
		{"读到最后一页", Chapter{Page: 3}, 9, true, Write{Page: 9, Read: true}, true},
		{"停在记着的最后一页也要标已读", Chapter{Page: 9}, 9, true, Write{Page: 9, Read: true}, true},
		{"已读的不再标", Chapter{Page: 2, Read: true}, 9, true, Write{Page: 9}, true},
		{"已读的往回翻只改页码", Chapter{Page: 9, Read: true}, 4, false, Write{Page: 4}, true},
	}
	for _, c := range cases {
		got, ok := s.At(7, c.c, c.page, c.end)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: got %+v %v, want %+v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestOnLeave(t *testing.T) {
	if w, ok := OnLeave(Chapter{Page: 2}, true, 9); !ok || w != (Write{Page: 9, Read: true}) {
		t.Errorf("Advancing to the next chapter should mark the current chapter as finished: %+v %v", w, ok)
	}
	if w, ok := OnLeave(Chapter{Page: 2, Read: true}, true, 9); !ok || w != (Write{Page: 9}) {
		t.Errorf("Advancing from an already read chapter should update only the page number: %+v %v", w, ok)
	}
	if _, ok := OnLeave(Chapter{Page: 2}, false, 9); ok {
		t.Error("Going back to the previous chapter should not write progress")
	}
}

type rig struct {
	t      *testing.T
	s      *Syncer
	mu     sync.Mutex
	posts  []func()
	timers []func()
	saved  []Write
	done   []Write
	gate   chan struct{} // A nonnil blocker pauses the write.
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t}
	r.s = &Syncer{
		Delay: 600 * time.Millisecond,
		Save: func(w Write) (any, error) {
			if r.gate != nil {
				<-r.gate
			}
			r.mu.Lock()
			r.saved = append(r.saved, w)
			r.mu.Unlock()
			return nil, nil
		},
		Post: func(fn func()) {
			r.mu.Lock()
			r.posts = append(r.posts, fn)
			r.mu.Unlock()
		},
		Done: func(w Write, _ any, err error) { r.done = append(r.done, w) },
		After: func(d time.Duration, fn func()) func() {
			if d != 600*time.Millisecond {
				t.Errorf("Unexpected wait duration: %v", d)
			}
			r.timers = append(r.timers, fn)
			return func() {}
		},
	}
	return r
}

func (r *rig) fire() {
	ts := r.timers
	r.timers = nil
	for _, fn := range ts {
		fn()
	}
}

func (r *rig) settle(n int) {
	r.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(r.done) < n {
		if time.Now().After(deadline) {
			r.t.Fatalf("Completed %d writes, want %d", len(r.done), n)
		}
		r.mu.Lock()
		ps := r.posts
		r.posts = nil
		r.mu.Unlock()
		for _, fn := range ps {
			fn()
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSyncerWritesOnlyTheLastPageAfterDelay(t *testing.T) {
	r := newRig(t)
	for p := 1; p <= 4; p++ {
		r.s.Set(Write{Chapter: 7, Page: p})
	}
	if len(r.saved) != 0 || len(r.posts) != 0 {
		t.Fatal("A write started before the delay elapsed")
	}
	r.fire()
	r.settle(1)
	if !slices.Equal(r.saved, []Write{{Chapter: 7, Page: 4}}) {
		t.Errorf("After turning several pages, only the last page should be written: %+v", r.saved)
	}
}

func TestSyncerClearDropsPending(t *testing.T) {
	r := newRig(t)
	r.s.Set(Write{Chapter: 7, Page: 2})
	r.s.Clear(7)
	r.fire()
	r.s.Flush()
	if r.s.Pending() {
		t.Error("A pending write remained after clearing")
	}
	time.Sleep(10 * time.Millisecond)
	if len(r.saved) != 0 {
		t.Errorf("Cleared progress was written anyway: %+v", r.saved)
	}
}

func TestSyncerFlushesOtherChapterFirst(t *testing.T) {
	r := newRig(t)
	r.s.Set(Write{Chapter: 7, Page: 2})
	r.s.Set(Write{Chapter: 8, Page: 0})
	r.settle(1)
	if !slices.Equal(r.saved, []Write{{Chapter: 7, Page: 2}}) {
		t.Errorf("Switching chapters should immediately write progress for the previous chapter: %+v", r.saved)
	}
	r.fire()
	r.settle(2)
	if r.saved[1] != (Write{Chapter: 8, Page: 0}) {
		t.Errorf("Unexpected second write: %+v", r.saved[1])
	}
}

func TestSyncerResendKeepsOtherTurnCancelable(t *testing.T) {
	r := newRig(t)
	r.s.Set(Write{Chapter: 8, Page: 9, Read: true})
	retry := Write{Chapter: 7, Page: 3, At: 100, Verify: true}
	if !r.s.Resend(retry) {
		t.Fatal("retry was not submitted")
	}
	r.settle(1)
	if !r.s.Pending() || len(r.s.Queued()) != 0 {
		t.Fatal("retry flushed or discarded the other chapter's turn")
	}
	r.s.Drop(8)
	r.fire()
	if r.s.Pending() || !slices.Equal(r.done, []Write{retry}) {
		t.Fatalf("retry submitted a canceled turn: %+v", r.done)
	}
}

func TestSyncerResendKeepsNewerTurn(t *testing.T) {
	r := newRig(t)
	newer := Write{Chapter: 7, Page: 2, At: 200, Verify: true}
	r.s.Set(newer)
	if r.s.Resend(Write{Chapter: 7, Page: 9, Read: true, At: 100}) || len(r.s.Queued()) != 0 {
		t.Fatal("retry submitted a stale page or flushed the newer turn")
	}
	r.fire()
	r.settle(1)
	newer.Read = true
	if !slices.Equal(r.done, []Write{newer}) {
		t.Fatalf("saved %+v, want %+v", r.done, newer)
	}
}

func TestSyncerResendKeepsNewerSubmittedWrites(t *testing.T) {
	r := newRig(t)
	first := Write{Chapter: 7, Page: 2, At: 200}
	next := Write{Chapter: 8, Page: 4, At: 300, Verify: true}
	r.s.Set(first)
	r.s.Flush()
	r.s.Set(next)
	r.s.Flush()
	// The first completion is still waiting for the UI. The second write
	// is queued behind it and can still inherit a finish.
	if r.s.Resend(Write{Chapter: 7, Page: 5, At: 100}) ||
		r.s.Resend(Write{Chapter: 8, Page: 9, Read: true, At: 100}) {
		t.Fatal("retry superseded a newer submitted write")
	}
	r.settle(2)
	next.Read = true
	if r.s.Pending() || !slices.Equal(r.done, []Write{first, next}) {
		t.Fatalf("saved %+v, want %+v followed by %+v", r.done, first, next)
	}
}

func TestSyncerWritesOneAtATimeInOrder(t *testing.T) {
	r := newRig(t)
	r.gate = make(chan struct{})
	r.s.Set(Write{Chapter: 7, Page: 1})
	r.s.Flush() // Send the first write and block it on the server.
	r.s.Set(Write{Chapter: 7, Page: 5, Read: true})
	r.s.Flush()
	r.s.Set(Write{Chapter: 7, Page: 2})
	r.s.Flush() // Merge into the queued write for the same chapter, using the latest page while preserving the read flag.
	r.s.Set(Write{Chapter: 8, Page: 3})
	r.s.Flush()
	for range 3 {
		r.gate <- struct{}{}
		r.settle(len(r.done) + 1)
	}
	want := []Write{{Chapter: 7, Page: 1}, {Chapter: 7, Page: 2, Read: true}, {Chapter: 8, Page: 3}}
	if !slices.Equal(r.saved, want) {
		t.Errorf("server received %+v, want %+v", r.saved, want)
	}
	if r.s.Pending() {
		t.Error("The syncer reported pending writes after all writes completed")
	}
}

func TestSyncerStaleTimerDoesNothing(t *testing.T) {
	r := newRig(t)
	r.s.Set(Write{Chapter: 7, Page: 1})
	stale := r.timers[0]
	r.s.Flush()
	r.settle(1)
	stale() // The timer expires for the write that already completed.
	r.s.Set(Write{Chapter: 7, Page: 2})
	stale()
	time.Sleep(10 * time.Millisecond)
	if len(r.saved) != 1 {
		t.Errorf("A stale timer triggered another write: %+v", r.saved)
	}
}

// A failed write superseded by a queued write for the same chapter contributes only its read flag. Do not change sent writes or writes for other chapters.
func TestSyncerAbsorbFoldsReadIntoLaterWrite(t *testing.T) {
	r := newRig(t)
	r.gate = make(chan struct{})
	r.s.Set(Write{Chapter: 8, Page: 1})
	r.s.Flush() // An in-flight write is blocked on the server.
	r.s.Set(Write{Chapter: 7, Page: 1})
	r.s.Flush()
	r.s.Set(Write{Chapter: 7, Page: 2})
	if !r.s.Absorb(Write{Chapter: 7, Page: 9, Read: true}) {
		t.Fatal("Chapter 7 has an unsent write, so the failed write should be considered stale")
	}
	if r.s.Absorb(Write{Chapter: 8, Page: 0, Read: true}) || r.s.Absorb(Write{Chapter: 9, Page: 3}) {
		t.Error("With only an in-flight write or no write, the failed write should not be considered stale")
	}
	r.fire()
	for range 2 {
		r.gate <- struct{}{}
		r.settle(len(r.done) + 1)
	}
	want := []Write{{Chapter: 8, Page: 1}, {Chapter: 7, Page: 2, Read: true}}
	if !slices.Equal(r.saved, want) {
		t.Errorf("server received %+v, want %+v", r.saved, want)
	}
}

func TestSyncerSetPreservesPendingRead(t *testing.T) {
	r := newRig(t)
	r.s.Set(Write{Chapter: 42, Page: 19, Read: true})
	r.s.Set(Write{Chapter: 42, Page: 18, Read: false})
	r.fire()
	r.settle(1)
	want := []Write{{Chapter: 42, Page: 18, Read: true}}
	if !slices.Equal(r.saved, want) {
		t.Errorf("server received %+v, want %+v", r.saved, want)
	}
}

func TestSyncerAbsorbPreservesReadAcrossSetAndClear(t *testing.T) {
	t.Run("Set after Absorb keeps Read", func(t *testing.T) {
		r := newRig(t)
		r.gate = make(chan struct{})
		r.s.Set(Write{Chapter: 99, Page: 1})
		r.s.Flush() // Block an in-flight write on the server.

		r.s.Set(Write{Chapter: 42, Page: 18, Read: false})
		if !r.s.Absorb(Write{Chapter: 42, Page: 19, Read: true}) {
			t.Fatal("Chapter 42 has a pending write, so Absorb should return true")
		}
		r.s.Set(Write{Chapter: 42, Page: 17, Read: false})
		r.s.Flush()

		for range 2 {
			r.gate <- struct{}{}
			r.settle(len(r.done) + 1)
		}
		want := []Write{{Chapter: 99, Page: 1}, {Chapter: 42, Page: 17, Read: true}}
		if !slices.Equal(r.saved, want) {
			t.Errorf("server received %+v, want %+v", r.saved, want)
		}
	})

	t.Run("Clear after Absorb keeps Read and debounce timer", func(t *testing.T) {
		r := newRig(t)
		r.s.Set(Write{Chapter: 42, Page: 18, Read: false})
		if !r.s.Absorb(Write{Chapter: 42, Page: 19, Read: true}) {
			t.Fatal("Chapter 42 has a pending write, so Absorb should return true")
		}
		r.s.Clear(42)
		if !r.s.Pending() {
			t.Fatal("Pending() should remain true after Clear on an absorbed Read write")
		}
		// Firing the existing debounce timer should flush the preserved Read write.
		r.fire()
		r.settle(1)
		want := []Write{{Chapter: 42, Page: 18, Read: true}}
		if !slices.Equal(r.saved, want) {
			t.Errorf("server received %+v, want %+v", r.saved, want)
		}
	})

	t.Run("Clear after Absorb and same-chapter Set keeps Read", func(t *testing.T) {
		r := newRig(t)
		r.s.Set(Write{Chapter: 42, Page: 18, Read: false})
		if !r.s.Absorb(Write{Chapter: 42, Page: 19, Read: true}) {
			t.Fatal("Chapter 42 has a pending write, so Absorb should return true")
		}
		r.s.Set(Write{Chapter: 42, Page: 17, Read: false})
		r.s.Clear(42)
		if !r.s.Pending() {
			t.Fatal("Pending() should remain true after Set and Clear on an absorbed Read write")
		}
		r.fire()
		r.settle(1)
		want := []Write{{Chapter: 42, Page: 17, Read: true}}
		if !slices.Equal(r.saved, want) {
			t.Errorf("server received %+v, want %+v", r.saved, want)
		}
	})

	t.Run("Clear after Absorb unread write drops pending", func(t *testing.T) {
		r := newRig(t)
		r.s.Set(Write{Chapter: 42, Page: 18, Read: false})
		if !r.s.Absorb(Write{Chapter: 42, Page: 19, Read: false}) {
			t.Fatal("Chapter 42 has a pending write, so Absorb should return true")
		}
		r.s.Clear(42)
		r.fire()
		r.s.Flush()
		if r.s.Pending() {
			t.Fatal("Clear should drop pending write when absorbed write did not carry Read: true")
		}
		if len(r.saved) != 0 {
			t.Errorf("Cleared write was sent anyway: %+v", r.saved)
		}
	})
}

func TestSyncerClearPreservesPendingReadAndCrossChapterFlush(t *testing.T) {
	r := newRig(t)
	r.s.Set(Write{Chapter: 42, Page: 19, Read: true})
	r.s.Clear(42)
	if !r.s.Pending() {
		t.Fatal("Clear should preserve a pending Read write")
	}
	r.fire()
	r.settle(1)
	if !slices.Equal(r.saved, []Write{{Chapter: 42, Page: 19, Read: true}}) {
		t.Errorf("server received %+v, want chapter 42 with Read: true", r.saved)
	}

	// Switching chapters flushes chapter 42 with Read: true and does not leak Read
	// to chapter 43, so Clear(43) drops chapter 43's unread write.
	r.s.Set(Write{Chapter: 42, Page: 19, Read: true})
	r.s.Set(Write{Chapter: 43, Page: 0, Read: false})
	r.settle(2)
	if r.saved[1] != (Write{Chapter: 42, Page: 19, Read: true}) {
		t.Errorf("Switching chapters should flush chapter 42 with Read: true: %+v", r.saved)
	}
	r.s.Clear(43)
	r.fire()
	r.s.Flush()
	if r.s.Pending() {
		t.Error("Pending unread write for chapter 43 should have been cleared")
	}
	if len(r.saved) != 2 {
		t.Errorf("Cleared unread write for chapter 43 was sent anyway: %+v", r.saved)
	}
}

func TestSyncerDropDiscardsPendingReadAndUnread(t *testing.T) {
	t.Run("Drop discards pending Read from Set", func(t *testing.T) {
		r := newRig(t)
		r.s.Set(Write{Chapter: 42, Page: 19, Read: true})
		r.s.Drop(42)
		r.fire()
		r.s.Flush()
		if r.s.Pending() {
			t.Fatal("Drop should unconditionally discard a pending Read write")
		}
		if len(r.saved) != 0 {
			t.Errorf("Dropped Read write was sent anyway: %+v", r.saved)
		}
	})

	t.Run("Drop discards pending Read from Absorb", func(t *testing.T) {
		r := newRig(t)
		r.s.Set(Write{Chapter: 42, Page: 18, Read: false})
		if !r.s.Absorb(Write{Chapter: 42, Page: 19, Read: true}) {
			t.Fatal("Chapter 42 has a pending write, so Absorb should return true")
		}
		r.s.Drop(42)
		r.fire()
		r.s.Flush()
		if r.s.Pending() {
			t.Fatal("Drop should unconditionally discard an absorbed Read write")
		}
		if len(r.saved) != 0 {
			t.Errorf("Dropped absorbed Read write was sent anyway: %+v", r.saved)
		}
	})

	t.Run("Drop discards unread write and ignores other chapters", func(t *testing.T) {
		r := newRig(t)
		r.s.Set(Write{Chapter: 42, Page: 5, Read: false})
		r.s.Drop(99)
		if !r.s.Pending() {
			t.Fatal("Drop for a different chapter should leave pending write intact")
		}
		r.s.Drop(42)
		r.fire()
		r.s.Flush()
		if r.s.Pending() {
			t.Fatal("Drop should discard unread pending write for matching chapter")
		}
		if len(r.saved) != 0 {
			t.Errorf("Dropped unread write was sent anyway: %+v", r.saved)
		}
	})
}

func TestUnsentMergesInFlightAndPendingPerChapter(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	s := &Syncer{
		Delay: time.Hour,
		Save:  func(Write) (any, error) { <-release; return nil, nil },
		Post:  func(func()) {},
	}
	if got := s.Unsent(); len(got) != 0 {
		t.Fatalf("Unsent on an idle syncer = %+v", got)
	}
	s.Set(Write{Chapter: 1, Page: 4, Read: true})
	s.Flush()
	s.Set(Write{Chapter: 1, Page: 2})
	s.Set(Write{Chapter: 2, Page: 1})
	want := []Write{{Chapter: 1, Page: 2, Read: true}, {Chapter: 2, Page: 1}}
	if got := s.Unsent(); !slices.Equal(got, want) {
		t.Fatalf("Unsent = %+v, want %+v", got, want)
	}
}

func TestQueuedKeepsDebounceAndLatestVerification(t *testing.T) {
	r := newRig(t)
	r.gate = make(chan struct{})
	r.s.Set(Write{Chapter: 1, Page: 3, Read: true})
	r.s.Flush()
	r.s.Set(Write{Chapter: 1, Page: 1})
	r.s.Flush()
	r.s.Set(Write{Chapter: 1, Page: 2, Verify: true})
	r.s.Flush()
	r.s.Set(Write{Chapter: 2, Page: 5})
	got := r.s.Queued()
	r.s.Clear(2)
	close(r.gate)
	r.settle(2)
	if want := (Write{Chapter: 1, Page: 2, Read: true, Verify: true}); len(got) != 1 || got[0] != want {
		t.Fatalf("queued progress = %+v, want %+v", got, want)
	}
	if r.s.Pending() || len(r.done) != 2 || !r.done[1].Verify {
		t.Fatalf("taking a snapshot flushed a tentative turn or lost verification: %+v", r.done)
	}
}

func TestAtTracksLastQueuedPositionPerChapter(t *testing.T) {
	r := newRig(t)
	r.gate = make(chan struct{})
	defer close(r.gate)
	r.s.Set(Write{Chapter: 7, Page: 1})
	r.s.Flush()
	r.s.Set(Write{Chapter: 8, Page: 5})
	r.s.Flush()
	if w, ok := r.s.At(7, Chapter{}, 0, false); !ok || w.Page != 0 {
		t.Fatal("in-flight move hid a return to the original page")
	}
	r.s.Set(Write{Chapter: 7, Page: 2, Read: true})
	r.s.Flush()
	if _, ok := r.s.At(7, Chapter{}, 2, false); ok {
		t.Fatal("queued destination should not be sent twice")
	}
	if _, ok := r.s.At(7, Chapter{}, 1, false); !ok {
		t.Fatal("only the first queued write was considered")
	}
	if _, ok := r.s.At(9, Chapter{}, 0, false); ok {
		t.Fatal("writes for other chapters affected an unchanged page")
	}
	r.s.Set(Write{Chapter: 7, Page: 0})
	r.s.Flush()
	for range 3 {
		r.gate <- struct{}{}
		r.settle(len(r.done) + 1)
	}
	if w := r.done[2]; w.Chapter != 7 || w.Page != 0 || !w.Read {
		t.Fatalf("queued finish lost during reversal: %+v", w)
	}
}
