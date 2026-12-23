package app

import (
	"image"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Preload by spread in two-page mode: keep the configured number ahead and avoid refetching the two previous spreads. Bitmaps stay only near the current spread.
func TestDoublePagePreloadCountsScreens(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 20
	img := marginPNG(t, 60, 90, image.Rect(5, 5, 55, 85))
	var mu sync.Mutex
	got := map[int]int{} // Count downloads per page of chapter 1.
	var chapter int
	h.fake.PageImage = func(ch, n int) []byte {
		mu.Lock()
		defer mu.Unlock()
		if chapter == 0 {
			chapter = ch
		}
		if ch == chapter {
			got[n]++
		}
		return img
	}
	h.a.cfg.Reading, h.a.cfg.ReaderDouble = "ltr", true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	// Ready means every page in range has source bytes and every page in the bitmap range also has its bitmap.
	settled := func() bool {
		lo, hi := r.window()
		dlo, dhi := r.decodeWindow()
		for i := max(0, lo); i <= min(hi, len(r.pages)-1); i++ {
			p := r.pages[i]
			if p.loading || p.data == nil || i >= dlo && i <= dhi && p.image == nil {
				return false
			}
		}
		return true
	}
	turn := func(key ui.Key, counter string) {
		h.tt.Key(0, key)
		h.until(counter, func() bool { return h.tt.HasText(counter) && settled() })
	}
	h.until("opening pages loaded", settled)
	for _, counter := range []string{"2-3 / 20", "4-5 / 20", "6-7 / 20", "8-9 / 20"} {
		turn(ui.KeyPageDown, counter)
	}
	// The current spread is indices 7 and 8: three ahead reach 14 and two behind reach 3.
	for i, p := range r.pages[:20] {
		if wantData := i >= 3 && i <= 14; (p.data != nil) != wantData {
			t.Errorf("index %d, original image retained: got %v, want %v", i, p.data != nil, wantData)
		}
		if wantImage := i >= 5 && i <= 12; (p.image != nil) != wantImage {
			t.Errorf("index %d, bitmap retained: got %v, want %v", i, p.image != nil, wantImage)
		}
	}
	turn(ui.KeyPageUp, "6-7 / 20")
	turn(ui.KeyPageUp, "4-5 / 20")
	mu.Lock()
	defer mu.Unlock()
	for i := 3; i <= 10; i++ {
		if got[i] != 1 {
			t.Errorf("index %d was downloaded %d times", i, got[i])
		}
	}
}

// Large pages shrink the bitmap windows to their byte budgets, but one screen on each side always stays for the next turn.
func TestDecodeWindowsFitByteBudgets(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, 20
	h.a.cfg.Reading, h.a.cfg.ReaderPreload = "ltr", preloadMax
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	h.a.show(10)
	loaded := func() bool {
		lo, hi := r.window()
		for i := lo; i <= min(hi, len(r.pages)-1); i++ {
			if p := r.pages[i]; p.loading || p.data == nil {
				return false
			}
		}
		return r.pages[8].image != nil && r.pages[14].image != nil
	}
	h.until("bitmaps around page 11", loaded)
	for _, c := range []struct {
		name             string
		width            float32 // Pages are 2:3, so one takes 6*width*width bytes.
		lo, hi, ulo, uhi int
		double           bool
	}{
		{name: "small", width: 60, lo: 8, hi: 14, ulo: 8, uhi: 14},
		{name: "1200 px", width: 1200, lo: 8, hi: 14, ulo: 9, uhi: 12},
		{name: "2000 px", width: 2000, lo: 9, hi: 13, ulo: 9, uhi: 11},
		{name: "4000 px", width: 4000, lo: 9, hi: 11, ulo: 9, uhi: 11},
		{name: "4000 px spreads", width: 4000, lo: 7, hi: 12, ulo: 7, uhi: 12, double: true},
	} {
		if r.twoUp != c.double {
			r.twoUp = c.double
			h.a.reflow()
		}
		for i := range r.pages {
			r.pages[i].width, r.pages[i].aspect, r.pages[i].orig = c.width, 2.0/3, 2.0/3
		}
		if lo, hi := r.decodeWindow(); lo != c.lo || hi != c.hi {
			t.Errorf("%s: decode window %d..%d, want %d..%d", c.name, lo, hi, c.lo, c.hi)
		}
		if lo, hi := r.upscaleWindow(); lo != c.ulo || hi != c.uhi {
			t.Errorf("%s: upscale window %d..%d, want %d..%d", c.name, lo, hi, c.ulo, c.uhi)
		}
		// Only the current page's size is known: assume its neighbors match.
		if !c.double {
			for i := range r.pages {
				if i != 10 {
					r.pages[i].width, r.pages[i].aspect = 0, 0
				}
			}
			if lo, hi := r.decodeWindow(); lo != c.lo || hi != c.hi {
				t.Errorf("%s: decode window with unknown neighbors %d..%d, want %d..%d", c.name, lo, hi, c.lo, c.hi)
			}
		}
	}
}

// Moving among large pages drops the bitmaps outside the shrunken window and keeps their original bytes for a quick decode.
func TestLargePagesReleaseBitmapsOutsideBudget(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, 20
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	h.a.show(5)
	h.until("bitmaps around page 6", func() bool {
		for i := 3; i <= 8; i++ {
			if r.pages[i].image == nil || r.pages[i].loading {
				return false
			}
		}
		return true
	})
	for i := range r.pages {
		r.pages[i].width, r.pages[i].aspect = 4000, 2.0/3
	}
	h.a.readerSettled()
	for i := 3; i <= 8; i++ {
		p := r.pages[i]
		if want := i >= 4 && i <= 6; (p.image != nil) != want {
			t.Errorf("index %d, bitmap retained: got %v, want %v", i, p.image != nil, want)
		}
		if p.data == nil {
			t.Errorf("index %d lost its original bytes", i)
		}
	}
}

// A page arriving late can shrink the window around bitmaps that fit before its dimensions were known.
func TestLateDimensionsReleaseBitmapsOutsideBudget(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, 20
	small := marginPNG(t, 60, 90, image.Rect(5, 5, 55, 85))
	late := marginPNG(t, 1000, 1500, image.Rect(5, 5, 995, 1495))
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	h.fake.PageImage = func(_, n int) []byte {
		if n == 1 {
			<-gate
			return late
		}
		return small
	}
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	h.until("pages 1, 3 and 4 before page 2", func() bool {
		return r.pages[0].image != nil && r.pages[2].image != nil && r.pages[3].image != nil
	})
	// Page 3 nearly fills the budget by itself, so it fits only while page 2 is assumed to be small.
	r.pages[2].width, r.pages[2].aspect = 4000, 2.0/3
	if lo, hi := r.decodeWindow(); r.pages[1].width != 0 || lo > 0 || hi < 2 {
		t.Fatalf("before page 2 arrives: decode window %d..%d, page 2 width %v", lo, hi, r.pages[1].width)
	}
	release()
	h.until("page 2", func() bool { return r.pages[1].image != nil })
	for i := range 4 {
		p := r.pages[i]
		if want := i <= 1; (p.image != nil) != want {
			t.Errorf("index %d, bitmap retained: got %v, want %v", i, p.image != nil, want)
		}
		if p.data == nil {
			t.Errorf("index %d lost its original bytes", i)
		}
	}
}

// Outside the current spread, load at most loadLimit pages at a time and fill each freed slot.
func TestReaderLimitsConcurrentPageLoads(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, 20
	img := marginPNG(t, 60, 90, image.Rect(5, 5, 55, 85))
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	h.fake.PageImage = func(int, int) []byte {
		<-gate
		return img
	}
	h.a.cfg.Reading, h.a.cfg.ReaderPreload = "ltr", preloadMax
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	loading := func() (n int) {
		for _, p := range r.pages {
			if p.loading {
				n++
			}
		}
		return n
	}
	if n := loading(); n != loadLimit || !r.pages[0].loading {
		t.Fatalf("Loading %d pages at once (limit %d), current page loading=%v", n, loadLimit, r.pages[0].loading)
	}
	// After a far jump, launch current-page work promptly even while old requests occupy the prefetch slots.
	h.a.show(15)
	if !r.pages[15].loading {
		t.Fatal("The current page did not load immediately after jumping")
	}
	release()
	h.until("all pages in the retention window loaded", func() bool {
		lo, hi := r.window()
		for i := max(0, lo); i <= min(hi, len(r.pages)-1); i++ {
			if r.pages[i].data == nil {
				return false
			}
		}
		return true
	})
}

// Jumping across a chapter cancels in-flight page loads outside the retention window,
// keeps concurrency within loadLimit so target prefetch can start, and resets loading
// state so returning to a canceled page reloads cleanly.
func TestReaderJumpCancelsOutOfWindowLoadsAndRecovers(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, 70
	img := marginPNG(t, 60, 90, image.Rect(5, 5, 55, 85))
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	h.fake.PageImage = func(int, int) []byte {
		select {
		case <-gate:
		case <-time.After(10 * time.Second):
		}
		return img
	}
	h.a.cfg.Reading, h.a.cfg.ReaderPreload = "ltr", preloadMax
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && len(h.a.reader.pages) == 70 })
	r := h.a.reader

	countLoading := func() (n int) {
		for _, p := range r.pages {
			if p.loading {
				n++
			}
		}
		return n
	}

	peakLoading := countLoading()
	peakLoads := len(r.loads)
	if peakLoading != loadLimit || !r.pages[0].loading {
		t.Fatalf("initial loading=%d (limit %d), page 0 loading=%v", peakLoading, loadLimit, r.pages[0].loading)
	}

	jumps := []int{6, 12, 18, 24, 30, 36, 42, 48, 54, 65}
	for _, target := range jumps {
		h.a.show(target)
		if n := countLoading(); n > peakLoading {
			peakLoading = n
		}
		if n := len(r.loads); n > peakLoads {
			peakLoads = n
		}
	}

	lo, hi := r.window()
	outLoading, outLoads := 0, 0
	for i, p := range r.pages {
		if i < lo || i > hi {
			if p.loading {
				outLoading++
			}
			if _, ok := r.loads[r.key(p)]; ok {
				outLoads++
			}
		}
	}
	prefetchStarted := 0
	for i := 66; i <= 69; i++ {
		if r.pages[i].loading {
			prefetchStarted++
		}
	}

	t.Logf("after %d far jumps (limit=%d): peakLoading=%d peakLoads=%d outOfWindowLoading=%d outOfWindowLoads=%d targetPrefetch66_69=%d/4",
		len(jumps), loadLimit, peakLoading, peakLoads, outLoading, outLoads, prefetchStarted)

	if peakLoading > loadLimit {
		t.Errorf("peak loading pages = %d, want <= %d", peakLoading, loadLimit)
	}
	if peakLoads > loadLimit {
		t.Errorf("peak tracked r.loads = %d, want <= %d", peakLoads, loadLimit)
	}
	if outLoading != 0 || outLoads != 0 {
		t.Errorf("out-of-window loads not canceled: loading=%d r.loads=%d (window [%d, %d])", outLoading, outLoads, lo, hi)
	}
	if prefetchStarted != 4 {
		t.Errorf("target prefetch pages 66..69 started = %d, want 4", prefetchStarted)
	}
	if !t.Failed() {
		h.until("canceled out-of-window fetches exit", func() bool {
			return h.a.inflight.Load() <= loadLimit
		})
	}

	// Immediately jump back to page 0 (which was canceled while in flight) and verify it reloads cleanly.
	h.a.show(0)
	if !r.pages[0].loading || r.loads[r.key(r.pages[0])] == nil {
		t.Fatalf("returning to canceled page 0 did not start a fresh load: loading=%v tracked=%v",
			r.pages[0].loading, r.loads[r.key(r.pages[0])] != nil)
	}
	release()
	h.until("revisited page 0 loaded", func() bool {
		p := r.pages[0]
		return !p.loading && p.data != nil && p.image != nil && p.err == nil
	})
}
