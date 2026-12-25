package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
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

// tintedPagePNG creates a synthetic PNG page with a distinct solid fill and border
// so individual pages in a two-up spread are visually distinguishable in offscreen captures.
func tintedPagePNG(t *testing.T, w, h int, fill, border color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < 6 || x >= w-6 || y < 6 || y >= h-6 {
				img.SetRGBA(x, y, border)
			} else {
				img.SetRGBA(x, y, fill)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// maybeSaveTwoUpShot writes an offscreen PNG when SUKIMI_TWOUP_SHOT_DIR is set.
func maybeSaveTwoUpShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("SUKIMI_TWOUP_SHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("create shot %s: %v", name, err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode shot %s: %v", name, err)
	}
}

// TestTwoUpForwardSpreadAsyncWidePageRepinsFromAnchor verifies that when a forward-anchored
// two-up spread (pinEnd=false) is invalidated by its second page decoding as wide after an
// earlier page also decoded as wide, loadPage recomputes locally from r.index instead of
// falling back to global chapterSpreads and pulling an already-read page back on screen.
func TestTwoUpForwardSpreadAsyncWidePageRepinsFromAnchor(t *testing.T) {
	cases := []struct {
		name         string
		reading      string
		offset       string
		fwdKey       ui.Key
		backKey      ui.Key
		initSpread   []int
		turns        int
		targetSpread []int
		earlierWide  int
		secondWide   int
		wantAnchor   int
		wantBack     []int
		wantNext     []int
		captureShot  bool
	}{
		{
			name:         "ltr offset=off",
			reading:      "ltr",
			offset:       "off",
			fwdKey:       ui.KeyRight,
			backKey:      ui.KeyLeft,
			initSpread:   []int{0, 1},
			turns:        1,
			targetSpread: []int{2, 3},
			earlierWide:  0,
			secondWide:   3,
			wantAnchor:   2,
			wantBack:     []int{1},
			wantNext:     []int{3},
			captureShot:  true,
		},
		{
			name:         "rtl offset=off",
			reading:      "rtl",
			offset:       "off",
			fwdKey:       ui.KeyLeft,
			backKey:      ui.KeyRight,
			initSpread:   []int{0, 1},
			turns:        1,
			targetSpread: []int{2, 3},
			earlierWide:  0,
			secondWide:   3,
			wantAnchor:   2,
			wantBack:     []int{1},
			wantNext:     []int{3},
		},
		{
			name:         "ltr offset=on",
			reading:      "ltr",
			offset:       "on",
			fwdKey:       ui.KeyRight,
			backKey:      ui.KeyLeft,
			initSpread:   []int{0},
			turns:        2,
			targetSpread: []int{3, 4},
			earlierWide:  1,
			secondWide:   4,
			wantAnchor:   3,
			wantBack:     []int{2},
			wantNext:     []int{4},
		},
		{
			name:         "rtl offset=on",
			reading:      "rtl",
			offset:       "on",
			fwdKey:       ui.KeyLeft,
			backKey:      ui.KeyRight,
			initSpread:   []int{0},
			turns:        2,
			targetSpread: []int{3, 4},
			earlierWide:  1,
			secondWide:   4,
			wantAnchor:   3,
			wantBack:     []int{2},
			wantNext:     []int{4},
		},
	}

	pageColors := []color.RGBA{
		{R: 0x3b, G: 0x82, B: 0xf6, A: 0xff}, // P0 blue
		{R: 0xef, G: 0x44, B: 0x44, A: 0xff}, // P1 red (must not be pulled back)
		{R: 0x10, G: 0xb9, B: 0x81, A: 0xff}, // P2 green (anchor)
		{R: 0xf5, G: 0x9e, B: 0x0b, A: 0xff}, // P3 amber
		{R: 0x8b, G: 0x5c, B: 0xf6, A: 0xff}, // P4 purple
		{R: 0x64, G: 0x74, B: 0x8b, A: 0xff}, // P5 slate
	}
	border := color.RGBA{R: 0x11, G: 0x18, B: 0x27, A: 0xff}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 6
			h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = tc.reading, true, tc.offset

			portraits := make([][]byte, 6)
			wides := make([][]byte, 6)
			for i := range 6 {
				portraits[i] = tintedPagePNG(t, 120, 180, pageColors[i], border)
				wides[i] = tintedPagePNG(t, 240, 140, pageColors[i], border)
			}
			ch1 := apitest.ChapterID(2, 1)

			releaseEarlier := make(chan struct{})
			releaseSecond := make(chan struct{})
			var onceEarlier, onceSecond sync.Once
			unlockEarlier := func() { onceEarlier.Do(func() { close(releaseEarlier) }) }
			unlockSecond := func() { onceSecond.Do(func() { close(releaseSecond) }) }
			defer unlockEarlier()
			defer unlockSecond()

			h.fake.PageImage = func(ch, n int) []byte {
				if ch == ch1 && n == tc.earlierWide {
					<-releaseEarlier
					return wides[n]
				}
				if ch == ch1 && n == tc.secondWide {
					<-releaseSecond
					return wides[n]
				}
				if n >= 0 && n < len(portraits) {
					return portraits[n]
				}
				return portraits[0]
			}

			h.connect()
			zh := locales.In("zh-Hans")
			h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
			h.until("chapter 1 opened", func() bool {
				r := h.a.reader
				return h.a.screen == screenReader && r != nil && len(r.pages) >= 6
			})

			r := h.a.reader
			if got := r.spread(); !slices.Equal(got, tc.initSpread) {
				t.Fatalf("initial spread = %v, want %v", got, tc.initSpread)
			}

			// Normal forward page turns establish the forward-anchored spread with pinEnd=false.
			for range tc.turns {
				h.tt.Key(0, tc.fwdKey)
				h.tt.Frame()
			}
			h.until("anchor page decoded", func() bool {
				return r.pages[tc.wantAnchor].image != nil
			})
			if got := r.spread(); !slices.Equal(got, tc.targetSpread) {
				t.Fatalf("spread after forward turns = %v, want %v", got, tc.targetSpread)
			}
			if !slices.Equal(r.pin, tc.targetSpread) {
				t.Fatalf("r.pin after forward turns = %v, want %v", r.pin, tc.targetSpread)
			}
			if r.pinEnd {
				t.Fatalf("r.pinEnd after forward turns = true, want false")
			}

			// 1. Earlier page decodes as wide: pinned spread must remain stable.
			unlockEarlier()
			h.until("earlier wide page decoded", func() bool {
				return r.pages[tc.earlierWide].orig > wideAspect
			})
			h.tt.Frame()
			if got := r.spread(); !slices.Equal(got, tc.targetSpread) {
				t.Fatalf("spread after earlier P%d wide = %v, want %v", tc.earlierWide, got, tc.targetSpread)
			}

			// 2. Second page of current spread decodes as wide: must repin locally to [wantAnchor].
			unlockSecond()
			h.until("second wide page decoded", func() bool {
				return r.pages[tc.secondWide].orig > wideAspect
			})
			h.tt.Frame()

			if tc.captureShot {
				if name := os.Getenv("SUKIMI_TWOUP_SHOT_NAME"); name != "" {
					maybeSaveTwoUpShot(t, h.tt, name)
				}
			}

			wantSingle := []int{tc.wantAnchor}
			if got := r.spread(); !slices.Equal(got, wantSingle) {
				t.Fatalf("spread after P%d wide = %v, want %v", tc.secondWide, got, wantSingle)
			}
			if !slices.Equal(r.pin, wantSingle) {
				t.Errorf("r.pin after P%d wide = %v, want %v", tc.secondWide, r.pin, wantSingle)
			}
			if r.pinEnd {
				t.Errorf("r.pinEnd after P%d wide = true, want false", tc.secondWide)
			}
			if r.index != tc.wantAnchor {
				t.Errorf("r.index after P%d wide = %d, want %d", tc.secondWide, r.index, tc.wantAnchor)
			}
			if r.seek != float64(tc.wantAnchor+1) {
				t.Errorf("r.seek after P%d wide = %v, want %d", tc.secondWide, r.seek, tc.wantAnchor+1)
			}
			if r.tracked != (spot{num: tc.wantAnchor, end: false}) {
				t.Errorf("r.tracked = %+v, want {num:%d end:false}", r.tracked, tc.wantAnchor)
			}

			// Verify persisted chapter progress matches the anchor page.
			h.a.progress().Flush()
			h.until("progress flushed", func() bool {
				return h.fake.ChapterState(ch1).LastPage == tc.wantAnchor
			})

			// Verify subsequent backward turn does not skip the preceding page.
			h.tt.Key(0, tc.backKey)
			h.tt.Frame()
			if got := r.spread(); !slices.Equal(got, tc.wantBack) {
				t.Errorf("spread after backward turn = %v, want %v", got, tc.wantBack)
			}
			if r.index != tc.wantBack[0] {
				t.Errorf("r.index after backward turn = %d, want %d", r.index, tc.wantBack[0])
			}

			// Verify forward turns return to anchor and then advance to the wide second page.
			h.tt.Key(0, tc.fwdKey)
			h.tt.Frame()
			if got := r.spread(); !slices.Equal(got, wantSingle) {
				t.Errorf("spread after forward back to anchor = %v, want %v", got, wantSingle)
			}
			h.tt.Key(0, tc.fwdKey)
			h.tt.Frame()
			if got := r.spread(); !slices.Equal(got, tc.wantNext) {
				t.Errorf("spread after forward to wide page = %v, want %v", got, tc.wantNext)
			}
			if r.index != tc.wantNext[0] {
				t.Errorf("r.index after forward to wide page = %d, want %d", r.index, tc.wantNext[0])
			}
		})
	}
}

// TestTwoUpForwardSpreadAsyncWideControls covers reverse decode order (P3 before P0),
// anchor-page wide decode (P2 after P0), and single-page release controls for forward
// two-up spreads.
func TestTwoUpForwardSpreadAsyncWideControls(t *testing.T) {
	t.Run("reverse order P3 then P0", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 6
		h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = "ltr", true, "off"

		portrait := pagePNG(t, 100, 160)
		wide := pagePNG(t, 160, 100)
		ch1 := apitest.ChapterID(2, 1)

		releaseP0, releaseP3 := make(chan struct{}), make(chan struct{})
		var onceP0, onceP3 sync.Once
		unlockP0 := func() { onceP0.Do(func() { close(releaseP0) }) }
		unlockP3 := func() { onceP3.Do(func() { close(releaseP3) }) }
		defer unlockP0()
		defer unlockP3()

		h.fake.PageImage = func(ch, n int) []byte {
			if ch == ch1 && n == 0 {
				<-releaseP0
				return wide
			}
			if ch == ch1 && n == 3 {
				<-releaseP3
				return wide
			}
			return portrait
		}

		h.connect()
		zh := locales.In("zh-Hans")
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("chapter 1 opened", func() bool { return h.a.screen == screenReader && h.a.reader != nil })

		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		r := h.a.reader
		h.until("P2 decoded", func() bool { return r.pages[2].image != nil })

		unlockP3()
		h.until("P3 wide decoded", func() bool { return r.pages[3].orig > wideAspect })
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{2}) || !slices.Equal(r.pin, []int{2}) || r.index != 2 {
			t.Fatalf("after P3 wide: spread=%v pin=%v index=%d, want [2] [2] 2", got, r.pin, r.index)
		}

		unlockP0()
		h.until("P0 wide decoded", func() bool { return r.pages[0].orig > wideAspect })
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{2}) || !slices.Equal(r.pin, []int{2}) || r.index != 2 {
			t.Fatalf("after P0 wide: spread=%v pin=%v index=%d, want [2] [2] 2", got, r.pin, r.index)
		}

		h.tt.Key(0, ui.KeyLeft)
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{1}) {
			t.Errorf("backward turn = %v, want [1]", got)
		}
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{3}) {
			t.Errorf("forward turn to P3 = %v, want [3]", got)
		}
	})

	t.Run("anchor P2 wide after earlier P0 wide", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 6
		h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = "ltr", true, "off"

		portrait := pagePNG(t, 100, 160)
		wide := pagePNG(t, 160, 100)
		ch1 := apitest.ChapterID(2, 1)

		releaseP0, releaseP2 := make(chan struct{}), make(chan struct{})
		var onceP0, onceP2 sync.Once
		unlockP0 := func() { onceP0.Do(func() { close(releaseP0) }) }
		unlockP2 := func() { onceP2.Do(func() { close(releaseP2) }) }
		defer unlockP0()
		defer unlockP2()

		h.fake.PageImage = func(ch, n int) []byte {
			if ch == ch1 && n == 0 {
				<-releaseP0
				return wide
			}
			if ch == ch1 && n == 2 {
				<-releaseP2
				return wide
			}
			return portrait
		}

		h.connect()
		zh := locales.In("zh-Hans")
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("chapter 1 opened", func() bool { return h.a.screen == screenReader && h.a.reader != nil })

		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		r := h.a.reader
		h.until("P3 decoded", func() bool { return r.pages[3].image != nil })

		unlockP0()
		h.until("P0 wide decoded", func() bool { return r.pages[0].orig > wideAspect })
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{2, 3}) {
			t.Fatalf("after P0 wide: spread=%v, want [2 3]", got)
		}

		unlockP2()
		h.until("P2 wide decoded", func() bool { return r.pages[2].orig > wideAspect })
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{2}) || !slices.Equal(r.pin, []int{2}) || r.index != 2 {
			t.Fatalf("after P2 wide: spread=%v pin=%v index=%d, want [2] [2] 2", got, r.pin, r.index)
		}

		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{3, 4}) {
			t.Errorf("forward turn after wide P2 = %v, want [3 4]", got)
		}
		h.tt.Key(0, ui.KeyLeft)
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{2}) {
			t.Errorf("backward turn to wide P2 = %v, want [2]", got)
		}
		h.tt.Key(0, ui.KeyLeft)
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{1}) {
			t.Errorf("backward turn to P1 = %v, want [1]", got)
		}
	})

	t.Run("only P0 wide keeps pinned [2 3]", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 6
		h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = "ltr", true, "off"

		portrait := pagePNG(t, 100, 160)
		wide := pagePNG(t, 160, 100)
		ch1 := apitest.ChapterID(2, 1)

		releaseP0 := make(chan struct{})
		var onceP0 sync.Once
		unlockP0 := func() { onceP0.Do(func() { close(releaseP0) }) }
		defer unlockP0()

		h.fake.PageImage = func(ch, n int) []byte {
			if ch == ch1 && n == 0 {
				<-releaseP0
				return wide
			}
			return portrait
		}

		h.connect()
		zh := locales.In("zh-Hans")
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("chapter 1 opened", func() bool { return h.a.screen == screenReader && h.a.reader != nil })

		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		r := h.a.reader
		h.until("P2 and P3 decoded", func() bool { return r.pages[2].image != nil && r.pages[3].image != nil })

		unlockP0()
		h.until("P0 wide decoded", func() bool { return r.pages[0].orig > wideAspect })
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{2, 3}) || !slices.Equal(r.pin, []int{2, 3}) || r.index != 2 {
			t.Fatalf("after only P0 wide: spread=%v pin=%v index=%d, want [2 3] [2 3] 2", got, r.pin, r.index)
		}
	})

	t.Run("only P3 wide splits to [2]", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 6
		h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = "ltr", true, "off"

		portrait := pagePNG(t, 100, 160)
		wide := pagePNG(t, 160, 100)
		ch1 := apitest.ChapterID(2, 1)

		releaseP3 := make(chan struct{})
		var onceP3 sync.Once
		unlockP3 := func() { onceP3.Do(func() { close(releaseP3) }) }
		defer unlockP3()

		h.fake.PageImage = func(ch, n int) []byte {
			if ch == ch1 && n == 3 {
				<-releaseP3
				return wide
			}
			return portrait
		}

		h.connect()
		zh := locales.In("zh-Hans")
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("chapter 1 opened", func() bool { return h.a.screen == screenReader && h.a.reader != nil })

		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		r := h.a.reader
		h.until("P2 decoded", func() bool { return r.pages[2].image != nil })

		unlockP3()
		h.until("P3 wide decoded", func() bool { return r.pages[3].orig > wideAspect })
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{2}) || !slices.Equal(r.pin, []int{2}) || r.index != 2 {
			t.Fatalf("after only P3 wide: spread=%v pin=%v index=%d, want [2] [2] 2", got, r.pin, r.index)
		}

		h.tt.Key(0, ui.KeyLeft)
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{0, 1}) {
			t.Errorf("backward turn with portrait P0 = %v, want [0 1]", got)
		}
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{3}) {
			t.Errorf("forward turn to wide P3 = %v, want [3]", got)
		}
	})
}
