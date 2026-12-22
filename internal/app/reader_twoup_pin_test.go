package app

import (
	"slices"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// TestTwoUpResumeAsyncEarlierWidePageKeepsSpread verifies that resuming in two-up mode
// locks the initial spread so an earlier wide page finishing decoding asynchronously
// does not rewrite the visible spread or skip pages when turning backward.
func TestTwoUpResumeAsyncEarlierWidePageKeepsSpread(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 3, 6
	h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = "ltr", true, "off"

	portrait := pagePNG(t, 100, 160)
	wide := pagePNG(t, 160, 100)
	ch2 := apitest.ChapterID(1, 2)

	releaseP0 := make(chan struct{})
	var releaseOnce sync.Once
	unlockP0 := func() { releaseOnce.Do(func() { close(releaseP0) }) }
	defer unlockP0()

	h.fake.PageImage = func(ch, n int) []byte {
		if ch == ch2 && n == 0 {
			<-releaseP0
			return wide
		}
		return portrait
	}

	h.connect()
	zh := locales.In("zh-Hans")
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 2 话", zh.ReaderStatusAtPage(3)))
	h.until("resumed spread [2 3] decoded", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && r != nil && len(r.pages) >= 6 &&
			r.pages[2].image != nil && r.pages[3].image != nil
	})

	r := h.a.reader
	if got := r.spread(); !slices.Equal(got, []int{2, 3}) {
		t.Fatalf("initial spread = %v, want [2 3]", got)
	}
	if !slices.Equal(r.pin, []int{2, 3}) {
		t.Errorf("initial r.pin = %v, want [2 3]", r.pin)
	}

	unlockP0()
	h.until("earlier wide P0 decoded", func() bool {
		return r.pages[0].orig > wideAspect
	})
	h.tt.Frame()

	if got := r.spread(); !slices.Equal(got, []int{2, 3}) {
		t.Fatalf("spread after P0 wide decode = %v, want [2 3]", got)
	}
	if !slices.Equal(r.pin, []int{2, 3}) {
		t.Errorf("r.pin after P0 wide decode = %v, want [2 3]", r.pin)
	}

	h.tt.Key(0, ui.KeyPageUp)
	h.tt.Frame()
	if got := r.spread(); !slices.Equal(got, []int{1}) {
		t.Errorf("spread after KeyPageUp = %v, want [1] (must not skip P1)", got)
	}
	if r.index != 1 {
		t.Errorf("r.index after KeyPageUp = %d, want 1", r.index)
	}
}

// TestTwoUpJoinPrependLandingAndAsyncEarlierWidePage verifies that turning backward
// across a chapter boundary via joinPrepend lands on sp[0] with r.pin locked, resists
// earlier wide page decoding, and matches turning back into an already-loaded chapter.
func TestTwoUpJoinPrependLandingAndAsyncEarlierWidePage(t *testing.T) {
	t.Run("async earlier wide page does not drop P3", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 5
		h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = "rtl", true, "on"

		portrait := pagePNG(t, 100, 160)
		wide := pagePNG(t, 160, 100)
		ch1 := apitest.ChapterID(2, 1)

		releaseP1 := make(chan struct{})
		var releaseOnce sync.Once
		unlockP1 := func() { releaseOnce.Do(func() { close(releaseP1) }) }
		defer unlockP1()

		h.fake.PageImage = func(ch, n int) []byte {
			if ch == ch1 && n == 1 {
				<-releaseP1
				return wide
			}
			return portrait
		}

		h.connect()
		zh := locales.In("zh-Hans")
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("chapter 2 opened at P0", func() bool {
			return h.a.screen == screenReader && h.tt.HasText("1 / 5")
		})

		h.a.turn(-1)
		h.until("chapter 1 prepended and spread [3 4] decoded", func() bool {
			r := h.a.reader
			return r != nil && r.here().id == ch1 && len(r.pages) == 10 &&
				r.pages[3].image != nil && r.pages[4].image != nil
		})

		r := h.a.reader
		if r.index != 3 {
			t.Errorf("r.index after joinPrepend = %d, want 3 (sp[0])", r.index)
		}
		if !slices.Equal(r.pin, []int{3, 4}) {
			t.Errorf("r.pin after joinPrepend = %v, want [3 4]", r.pin)
		}
		if r.seek != 4 {
			t.Errorf("r.seek after joinPrepend = %v, want 4", r.seek)
		}
		if got := r.spread(); !slices.Equal(got, []int{3, 4}) {
			t.Fatalf("spread after joinPrepend = %v, want [3 4]", got)
		}

		unlockP1()
		h.until("earlier wide P1 decoded", func() bool {
			return r.pages[1].orig > wideAspect
		})
		h.tt.Frame()

		if got := r.spread(); !slices.Equal(got, []int{3, 4}) {
			t.Errorf("spread after P1 wide decode = %v, want [3 4]", got)
		}
		if !slices.Equal(r.pin, []int{3, 4}) {
			t.Errorf("r.pin after P1 wide decode = %v, want [3 4]", r.pin)
		}
	})

	t.Run("matches turning back into already-loaded chapter", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 5
		h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = "rtl", true, "on"

		portrait := pagePNG(t, 100, 160)
		h.fake.PageImage = func(int, int) []byte { return portrait }
		ch1 := apitest.ChapterID(2, 1)
		ch2 := apitest.ChapterID(2, 2)

		h.connect()
		zh := locales.In("zh-Hans")
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("chapter 2 opened at P0", func() bool {
			return h.a.screen == screenReader && h.tt.HasText("1 / 5")
		})

		h.a.turn(-1)
		h.until("chapter 1 prepended", func() bool {
			return h.a.reader != nil && h.a.reader.here().id == ch1
		})
		r := h.a.reader
		firstIndex, firstPin, firstSeek := r.index, slices.Clone(r.pin), r.seek

		h.a.turn(1)
		h.until("returned to chapter 2", func() bool { return r.here().id == ch2 })
		h.a.turn(-1)
		h.until("turned back into loaded chapter 1", func() bool { return r.here().id == ch1 })

		if firstIndex != r.index || !slices.Equal(firstPin, r.pin) || firstSeek != r.seek {
			t.Errorf("joinPrepend landed on (index=%d, pin=%v, seek=%v), but loaded turn(-1) landed on (index=%d, pin=%v, seek=%v)",
				firstIndex, firstPin, firstSeek, r.index, r.pin, r.seek)
		}
	})
}

// TestTwoUpJoinPrependWideLastOrPairedPageKeepsLastPage verifies that when turning
// backward into a newly prepended chapter whose last page or paired penultimate page
// turns out to be landscape after decoding, the landing spread moves to include the
// chapter's last page rather than dropping it.
func TestTwoUpJoinPrependWideLastOrPairedPageKeepsLastPage(t *testing.T) {
	cases := []struct {
		name      string
		widePage  int
		readyPage int
	}{
		{name: "wide last page P4", widePage: 4, readyPage: 3},
		{name: "wide paired penultimate page P3", widePage: 3, readyPage: 4},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 5
			h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = "rtl", true, "on"

			portrait := pagePNG(t, 100, 160)
			wide := pagePNG(t, 160, 100)
			ch1 := apitest.ChapterID(2, 1)
			ch2 := apitest.ChapterID(2, 2)

			releaseWide := make(chan struct{})
			var releaseOnce sync.Once
			unlockWide := func() { releaseOnce.Do(func() { close(releaseWide) }) }
			defer unlockWide()

			h.fake.PageImage = func(ch, n int) []byte {
				if ch == ch1 && n == tc.widePage {
					<-releaseWide
					return wide
				}
				return portrait
			}

			h.connect()
			zh := locales.In("zh-Hans")
			h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
			h.until("chapter 2 opened at P0", func() bool {
				return h.a.screen == screenReader && h.tt.HasText("1 / 5")
			})

			h.a.turn(-1)
			h.until("chapter 1 prepended with paired page decoded", func() bool {
				r := h.a.reader
				return r != nil && r.here().id == ch1 && len(r.pages) == 10 &&
					r.pages[tc.readyPage].image != nil
			})

			r := h.a.reader
			if got := r.spread(); !slices.Equal(got, []int{3, 4}) {
				t.Fatalf("provisional spread before wide decode = %v, want [3 4]", got)
			}

			unlockWide()
			h.until("wide page decoded", func() bool {
				return r.pages[tc.widePage].orig > wideAspect
			})
			h.tt.Frame()

			if got := r.spread(); !slices.Equal(got, []int{4}) {
				t.Errorf("spread after wide P%d decode = %v, want [4]", tc.widePage, got)
			}
			if !slices.Equal(r.pin, []int{4}) {
				t.Errorf("r.pin after wide P%d decode = %v, want [4]", tc.widePage, r.pin)
			}
			if r.index != 4 {
				t.Errorf("r.index after wide P%d decode = %d, want 4", tc.widePage, r.index)
			}
			if r.seek != 5 {
				t.Errorf("r.seek after wide P%d decode = %v, want 5", tc.widePage, r.seek)
			}
			if !r.atEnd() {
				t.Errorf("r.atEnd() after wide P%d decode = false, want true", tc.widePage)
			}
			if r.turned {
				t.Errorf("r.turned after wide P%d decode = true, want false", tc.widePage)
			}

			// Turning forward into chapter 2 and back into chapter 1 must land identically.
			h.a.turn(1)
			h.until("returned to chapter 2", func() bool { return r.here().id == ch2 })
			h.a.turn(-1)
			h.until("turned back into loaded chapter 1", func() bool { return r.here().id == ch1 })
			if r.index != 4 || !slices.Equal(r.pin, []int{4}) || r.seek != 5 || !r.atEnd() {
				t.Errorf("loaded turn(-1) landed on (index=%d, pin=%v, seek=%v, atEnd=%v), want (4, [4], 5, true)",
					r.index, r.pin, r.seek, r.atEnd())
			}
		})
	}
}

// TestTwoUpCurrentSpreadWidePageSplitsAndPins verifies that when a page inside the
// currently pinned two-up spread decodes as wide, the spread still splits to a single
// page and syncs r.pin so subsequent earlier wide pages cannot drift it.
func TestTwoUpCurrentSpreadWidePageSplitsAndPins(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 3, 6
	h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = "ltr", true, "off"

	portrait := pagePNG(t, 100, 160)
	wide := pagePNG(t, 160, 100)
	ch2 := apitest.ChapterID(1, 2)

	releaseP3 := make(chan struct{})
	releaseP0 := make(chan struct{})
	var onceP3, onceP0 sync.Once
	unlockP3 := func() { onceP3.Do(func() { close(releaseP3) }) }
	unlockP0 := func() { onceP0.Do(func() { close(releaseP0) }) }
	defer unlockP3()
	defer unlockP0()

	h.fake.PageImage = func(ch, n int) []byte {
		if ch == ch2 && n == 3 {
			<-releaseP3
			return wide
		}
		if ch == ch2 && n == 0 {
			<-releaseP0
			return wide
		}
		return portrait
	}

	h.connect()
	zh := locales.In("zh-Hans")
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 2 话", zh.ReaderStatusAtPage(3)))
	h.until("P2 decoded while P3 still loading", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && r != nil && len(r.pages) >= 6 && r.pages[2].image != nil
	})

	r := h.a.reader
	if got := r.spread(); !slices.Equal(got, []int{2, 3}) {
		t.Fatalf("initial spread = %v, want [2 3]", got)
	}

	unlockP3()
	h.until("P3 decoded as wide", func() bool {
		return r.pages[3].orig > wideAspect
	})
	h.tt.Frame()

	if r.index != 2 {
		t.Errorf("r.index after P3 wide split = %d, want 2", r.index)
	}
	if got := r.spread(); !slices.Equal(got, []int{2}) {
		t.Fatalf("spread after P3 wide split = %v, want [2]", got)
	}
	if !slices.Equal(r.pin, []int{2}) {
		t.Errorf("r.pin after P3 wide split = %v, want [2]", r.pin)
	}

	unlockP0()
	h.until("P0 decoded as wide", func() bool {
		return r.pages[0].orig > wideAspect
	})
	h.tt.Frame()

	if got := r.spread(); !slices.Equal(got, []int{2}) {
		t.Errorf("spread after P0 wide decode = %v, want [2]", got)
	}
	if !slices.Equal(r.pin, []int{2}) {
		t.Errorf("r.pin after P0 wide decode = %v, want [2]", r.pin)
	}
}

// TestTwoUpToggleOffsetAndDoubleRepinsSpread verifies that toggling offsetFirst or
// twoUp recomputes and pins the new spread (or clears r.pin in single-page mode).
func TestTwoUpToggleOffsetAndDoubleRepinsSpread(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 6
	h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = "ltr", true, "on"

	portrait := pagePNG(t, 100, 160)
	h.fake.PageImage = func(int, int) []byte { return portrait }

	h.connect()
	zh := locales.In("zh-Hans")
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("chapter 1 opened", func() bool {
		return h.a.screen == screenReader && h.tt.HasText("1 / 6")
	})

	h.tt.Key(0, ui.KeyPageDown)
	h.until("pages 2-3 shown", func() bool { return h.tt.HasText("2-3 / 6") })
	r := h.a.reader
	if !slices.Equal(r.pin, []int{1, 2}) {
		t.Fatalf("r.pin before toggle = %v, want [1 2]", r.pin)
	}

	// Turning offsetFirst off recomputes and pins [0 1] around r.index=1.
	h.a.editPrefs(func(c *config) { c.ReaderOffset = "off" }, "offset")
	h.tt.Frame()
	if got := r.spread(); !slices.Equal(got, []int{0, 1}) {
		t.Errorf("spread after offsetFirst=off = %v, want [0 1]", got)
	}
	if !slices.Equal(r.pin, []int{0, 1}) {
		t.Errorf("r.pin after offsetFirst=off = %v, want [0 1]", r.pin)
	}

	// Switching to single-page mode clears r.pin.
	h.a.editPrefs(func(c *config) { c.ReaderDouble = false }, "double")
	h.tt.Frame()
	if r.pin != nil {
		t.Errorf("r.pin in single-page mode = %v, want nil", r.pin)
	}
	if got := r.spread(); !slices.Equal(got, []int{1}) {
		t.Errorf("spread in single-page mode = %v, want [1]", got)
	}

	// Switching back to two-up mode immediately locks the recomputed spread.
	h.a.editPrefs(func(c *config) { c.ReaderDouble = true }, "double")
	h.tt.Frame()
	if got := r.spread(); !slices.Equal(got, []int{0, 1}) {
		t.Errorf("spread after re-enabling twoUp = %v, want [0 1]", got)
	}
	if !slices.Equal(r.pin, []int{0, 1}) {
		t.Errorf("r.pin after re-enabling twoUp = %v, want [0 1]", r.pin)
	}
}
