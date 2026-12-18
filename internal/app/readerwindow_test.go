package app

import (
	"image"
	"sync"
	"testing"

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
