package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readsession"
	"github.com/MERURUXD/sukimi-desktop/internal/readspeed"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type reloadGateReply struct {
	pages []string
	err   error
}

// reloadGateConn wraps a backend.Conn so tests can pause a specific chapter's
// ChapterPages reload request and control its returned page count or error.
// It also implements backend.ReadingSessions so tests can verify passive reload
// does not count as active reader input.
type reloadGateConn struct {
	backend.Conn

	mu       sync.Mutex
	targetCh int
	armed    bool
	started  chan struct{}
	release  chan struct{}
	reply    reloadGateReply
}

func installReloadGate(h *harness) *reloadGateConn {
	h.t.Helper()
	h.until("backend connected", func() bool { return h.a.conn != nil })
	gate := &reloadGateConn{Conn: h.a.conn}
	h.a.conn = gate
	return gate
}

func (g *reloadGateConn) RecordReading(context.Context, backend.ReadingSession) error { return nil }

func (g *reloadGateConn) arm(ch int, reply reloadGateReply) (started, release chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	started = make(chan struct{})
	release = make(chan struct{})
	g.targetCh = ch
	g.armed = true
	g.started = started
	g.release = release
	g.reply = reply
	return started, release
}

func (g *reloadGateConn) ChapterPages(ctx context.Context, chapter int) ([]string, error) {
	g.mu.Lock()
	intercept := g.armed && chapter == g.targetCh
	var started, release chan struct{}
	var reply reloadGateReply
	if intercept {
		g.armed = false
		started, release, reply = g.started, g.release, g.reply
	}
	g.mu.Unlock()
	if !intercept {
		return g.Conn.ChapterPages(ctx, chapter)
	}
	close(started)
	select {
	case <-release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if reply.err != nil {
		return nil, reply.err
	}
	if reply.pages != nil {
		return slices.Clone(reply.pages), nil
	}
	return g.Conn.ChapterPages(ctx, chapter)
}

func fakeChapterPaths(ch, n int) []string {
	out := make([]string, n)
	for i := range n {
		out[i] = fmt.Sprintf("/api/v1/manga/0/chapter/%d/page/%d", ch, i)
	}
	return out
}

func waitGate(t *testing.T, h *harness, ch <-chan struct{}, desc string) {
	t.Helper()
	h.until(desc, func() bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	})
}

func releaseOnce(t *testing.T, ch chan struct{}) func() {
	t.Helper()
	var once sync.Once
	fn := func() { once.Do(func() { close(ch) }) }
	t.Cleanup(fn)
	return fn
}

// wideSplitPNG generates a 180x90 synthetic wide spread with distinct left (blue)
// and right (amber) halves so offscreen comparisons clearly show which half is displayed.
func wideSplitPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 180, 90))
	left := color.RGBA{R: 58, G: 112, B: 184, A: 255}
	right := color.RGBA{R: 214, G: 132, B: 46, A: 255}
	seam := color.RGBA{R: 28, G: 28, B: 32, A: 255}
	mark := color.RGBA{R: 248, G: 248, B: 248, A: 255}
	for y := range 90 {
		for x := range 180 {
			c := left
			if x >= 90 {
				c = right
			}
			if x >= 88 && x <= 91 {
				c = seam
			}
			if y >= 25 && y <= 65 && ((x >= 30 && x <= 60) || (x >= 120 && x <= 150)) {
				c = mark
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func saveReloadShot(t *testing.T, path string, img image.Image) {
	t.Helper()
	if path == "" {
		return
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create shot %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode shot %s: %v", path, err)
	}
}

func markReadingVisitIdle(t *testing.T, h *harness) *readsession.Visit {
	t.Helper()
	r := h.a.reader
	p := r.pages[r.index]
	past := time.Now().Add(-5 * time.Minute)
	v := readsession.Start(readspeed.SessionID(readerMode(r)), r.stepOf(p).id, p.total, past, true)
	v.Show(p.num, past)
	h.a.reading.visit = v
	h.a.reading.reported = time.Now()
	if !v.Idle(time.Now()) {
		t.Fatalf("expected seeded reading visit to be idle")
	}
	return v
}

func assertNearFloat32(t *testing.T, name string, got, want float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > 0.01 {
		t.Errorf("%s = %.3f, want %.3f", name, got, want)
	}
}

// TestReloadChapterPreservesOtherChapterSplitHalfZoomAndPan reproduces an in-flight
// chapter 1 reload finishing after the user turned into chapter 2's second half of a
// split wide page and zoomed/panned. Chapter 2 must keep its real page identity,
// half=1, zoom, pan, idle reading-session state, and backward navigation target.
func TestReloadChapterPreservesOtherChapterSplitHalfZoomAndPan(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 3, 3, 2
	h.a.cfg.Reading = "ltr"
	h.a.cfg.ReaderSplit = true
	h.a.cfg.ReaderAutoNext = "on"

	wide := wideSplitPNG(t)
	h.fake.PageImage = func(ch, n int) []byte { return wide }

	h.connect()
	gate := installReloadGate(h)

	h.openReader("虚构作品 3", "第 1 话")
	ch1 := apitest.ChapterID(3, 1)
	ch2 := apitest.ChapterID(3, 2)
	h.until("chapter 1 and prefetched chapter 2 wide pages decoded", func() bool {
		r := h.a.reader
		if h.a.screen != screenReader || r == nil || r.here().id != ch1 || len(r.pages) < 4 {
			return false
		}
		for i := range 3 {
			if r.pages[i].image == nil || r.pages[i].orig <= wideAspect {
				return false
			}
		}
		return true
	})

	started, release := gate.arm(ch1, reloadGateReply{})
	unlock := releaseOnce(t, release)

	h.post(act(func() { h.a.reloadChapter() }))
	waitGate(t, h, started, "chapter 1 reload ChapterPages")

	for range 5 {
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
	}
	h.until("chapter 2 page 1 second half decoded", func() bool {
		r := h.a.reader
		return r != nil && r.here().id == ch2 && r.pages[r.index].num == 0 &&
			r.half == 1 && r.pages[r.index].image != nil && r.pages[r.index].orig > wideAspect
	})

	r := h.a.reader
	h.post(act(func() {
		r.zoomTo(r.viewW*0.25, r.viewH*0.25, 2.0)
	}))
	h.until("zoom applied", func() bool { return r.zoom >= 1.99 })
	h.tt.Frame()

	wantKey := r.key(r.pages[r.index])
	wantZoom, wantPanX, wantPanY := r.zoom, r.panX, r.panY
	if wantZoom < 1.99 || (wantPanX == 0 && wantPanY == 0) {
		t.Fatalf("expected non-default zoom/pan before reload completes: zoom=%.2f pan=(%.2f,%.2f)", wantZoom, wantPanX, wantPanY)
	}

	// Seed an idle reading visit so we can verify passive reload does not count as active input.
	visit := markReadingVisitIdle(t, h)

	unlock()
	h.until("chapter 1 reload finished", func() bool { return r.activeReload == nil })
	h.tt.Frame()

	if shot := os.Getenv("SUKIMI_RELOAD_SHOT"); shot != "" {
		saveReloadShot(t, shot, h.tt.Image())
	}

	if got := r.key(r.pages[r.index]); got != wantKey {
		t.Errorf("page identity changed after reload: got %v, want %v", got, wantKey)
	}
	if r.half != 1 {
		t.Errorf("r.half = %d, want 1", r.half)
	}
	assertNearFloat32(t, "r.zoom", r.zoom, wantZoom)
	assertNearFloat32(t, "r.panX", r.panX, wantPanX)
	assertNearFloat32(t, "r.panY", r.panY, wantPanY)
	if !visit.Idle(time.Now()) {
		t.Errorf("passive reload must not count as active reader input (visit became active)")
	}
	if r.ended[r.here()] || h.fake.ChapterState(ch2).Read {
		t.Errorf("passive reload falsely marked chapter 2 ended/read: ended=%v read=%v", r.ended[r.here()], h.fake.ChapterState(ch2).Read)
	}

	h.tt.Key(0, ui.KeyLeft)
	h.tt.Frame()
	if r.here().id != ch2 || r.pages[r.index].num != 0 || r.half != 0 {
		t.Errorf("after KeyLeft got (ch=%d num=%d half=%d), want (ch=%d num=0 half=0)",
			r.here().id, r.pages[r.index].num, r.half, ch2)
	}
}

type reloadDeltaCase struct {
	name      string
	twoUp     bool
	beforeCur bool // true: reload ch1 while reading ch2; false: reload ch2 while reading ch1
	newPages  int  // initial chapter page count is 4
}

func runReloadDeltaCases(t *testing.T, cases []reloadDeltaCase) {
	t.Helper()
	portrait := pagePNG(t, 100, 160)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 3, 4
			h.a.cfg.Reading = "ltr"
			h.a.cfg.ReaderDouble = c.twoUp
			h.a.cfg.ReaderOffset = "off"
			h.a.cfg.ReaderSplit = false
			h.a.cfg.ReaderAutoNext = "on"
			h.fake.PageImage = func(ch, n int) []byte { return portrait }

			h.connect()
			gate := installReloadGate(h)

			ch1 := apitest.ChapterID(2, 1)
			ch2 := apitest.ChapterID(2, 2)
			zh := locales.In("zh-Hans")
			h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
			h.until("ch1 and prefetched ch2 loaded", func() bool {
				r := h.a.reader
				return h.a.screen == screenReader && r != nil && len(r.pages) >= 8 && r.pages[0].image != nil
			})
			r := h.a.reader

			reloadCh := ch1
			if !c.beforeCur {
				// Enter chapter 2 first so we can start reloading chapter 2, then turn back to chapter 1.
				h.post(act(func() { h.a.show(4) }))
				h.until("on ch2", func() bool { return r.here().id == ch2 && r.pages[r.index].image != nil })
				reloadCh = ch2
			}

			started, release := gate.arm(reloadCh, reloadGateReply{pages: fakeChapterPaths(reloadCh, c.newPages)})
			unlock := releaseOnce(t, release)
			h.post(act(func() { h.a.reloadChapter() }))
			waitGate(t, h, started, "reload ChapterPages")

			if c.beforeCur {
				// Move forward into chapter 2 (pages [4..7]).
				h.post(act(func() { h.a.show(4) }))
				h.until("moved to ch2", func() bool { return r.here().id == ch2 && r.pages[r.index].image != nil })
			} else {
				// Move backward into chapter 1 (pages [0..3]).
				h.post(act(func() { h.a.show(0) }))
				h.until("moved back to ch1", func() bool { return r.here().id == ch1 && r.pages[r.index].image != nil })
			}
			h.tt.Frame()

			h.post(act(func() { r.zoomTo(r.viewW*0.3, r.viewH*0.3, 1.8) }))
			h.until("zoom applied", func() bool { return r.zoom >= 1.79 })
			h.tt.Frame()

			delta := c.newPages - 4
			oldIndex := r.index
			oldPin := slices.Clone(r.pin)
			wantKey := r.key(r.pages[r.index])
			wantZoom, wantPanX, wantPanY := r.zoom, r.panX, r.panY

			visit := markReadingVisitIdle(t, h)

			unlock()
			h.until("reload completed", func() bool { return r.activeReload == nil })
			h.tt.Frame()

			wantIndex := oldIndex
			if c.beforeCur {
				wantIndex += delta
			}
			if r.index != wantIndex {
				t.Errorf("r.index = %d, want %d", r.index, wantIndex)
			}
			if got := r.key(r.pages[r.index]); got != wantKey {
				t.Errorf("page identity = %v, want %v", got, wantKey)
			}
			if c.twoUp {
				wantPin := slices.Clone(oldPin)
				if c.beforeCur {
					for i := range wantPin {
						wantPin[i] += delta
					}
				}
				if !slices.Equal(r.pin, wantPin) {
					t.Errorf("r.pin = %v, want %v", r.pin, wantPin)
				}
				if got := r.spread(); !slices.Equal(got, wantPin) {
					t.Errorf("r.spread() = %v, want %v", got, wantPin)
				}
			}
			assertNearFloat32(t, "r.zoom", r.zoom, wantZoom)
			assertNearFloat32(t, "r.panX", r.panX, wantPanX)
			assertNearFloat32(t, "r.panY", r.panY, wantPanY)
			if !visit.Idle(time.Now()) {
				t.Errorf("passive reload counted as active input")
			}
		})
	}
}

// TestReloadChapterSinglePageCountDelta verifies single-page index, zoom, and pan
// preservation when a reloaded chapter is before or after the current chapter.
func TestReloadChapterSinglePageCountDelta(t *testing.T) {
	runReloadDeltaCases(t, []reloadDeltaCase{
		{name: "before/grow", beforeCur: true, newPages: 6},
		{name: "before/shrink", beforeCur: true, newPages: 2},
		{name: "before/same", beforeCur: true, newPages: 4},
		{name: "after/grow", beforeCur: false, newPages: 6},
		{name: "after/shrink", beforeCur: false, newPages: 2},
		{name: "after/same", beforeCur: false, newPages: 4},
	})
}

// TestReloadChapterTwoUpPinCountDelta verifies two-up index, pinned spread, zoom,
// and pan preservation across page count changes in another chapter.
func TestReloadChapterTwoUpPinCountDelta(t *testing.T) {
	runReloadDeltaCases(t, []reloadDeltaCase{
		{name: "before/grow", twoUp: true, beforeCur: true, newPages: 6},
		{name: "before/shrink", twoUp: true, beforeCur: true, newPages: 2},
		{name: "after/shrink", twoUp: true, beforeCur: false, newPages: 2},
	})
}

// TestReloadChapterStripPreservesPositionAndLastVisible verifies strip-mode index,
// lastVisible shifting/clamping, scroll realignment, and passive progress tracking.
func TestReloadChapterStripPreservesPositionAndLastVisible(t *testing.T) {
	tall := pagePNG(t, 400, 1000)

	for _, tc := range []struct {
		name     string
		newPages int
	}{
		{name: "before/grow", newPages: 5},
		{name: "before/shrink", newPages: 2},
		{name: "before/same", newPages: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 3, 3, 3
			h.a.cfg.Reading = "strip"
			h.a.cfg.ReaderAutoNext = "on"
			h.fake.PageImage = func(ch, n int) []byte { return tall }

			h.connect()
			gate := installReloadGate(h)

			ch1 := apitest.ChapterID(3, 1)
			ch2 := apitest.ChapterID(3, 2)
			h.openReader("虚构作品 3", "第 1 话")
			h.until("strip ch1 and ch2 loaded", func() bool {
				r := h.a.reader
				return h.a.screen == screenReader && r != nil && len(r.pages) >= 6 && r.pages[0].image != nil
			})
			r := h.a.reader

			started, release := gate.arm(ch1, reloadGateReply{pages: fakeChapterPaths(ch1, tc.newPages)})
			unlock := releaseOnce(t, release)
			h.post(act(func() { h.a.reloadChapter() }))
			waitGate(t, h, started, "strip ch1 reload")

			// Jump into chapter 2 page 0 (index 3) and let strip layout settle.
			h.post(act(func() { h.a.show(3) }))
			h.until("strip on ch2 page 0", func() bool {
				return r.here().id == ch2 && r.pages[r.index].num == 0 && r.pages[r.index].image != nil
			})
			h.tt.Frame()
			h.post(act(func() { r.scrolled = false }))

			delta := tc.newPages - 3
			oldIndex, oldLast := r.index, r.lastVisible
			wantKey := r.key(r.pages[r.index])

			unlock()
			h.until("strip reload done", func() bool { return r.activeReload == nil })
			h.tt.Frame()
			h.tt.Frame()

			if got := r.key(r.pages[r.index]); got != wantKey {
				t.Errorf("strip page identity = %v, want %v (index=%d)", got, wantKey, r.index)
			}
			if r.index != oldIndex+delta {
				t.Errorf("strip r.index = %d, want %d", r.index, oldIndex+delta)
			}
			if r.lastVisible < r.index || r.lastVisible >= len(r.pages) {
				t.Errorf("strip r.lastVisible = %d out of range [%d, %d)", r.lastVisible, r.index, len(r.pages))
			}
			if oldLast >= 3 && r.lastVisible < oldLast+delta {
				t.Errorf("strip r.lastVisible = %d, expected at least %d", r.lastVisible, oldLast+delta)
			}
			if r.scrolled {
				t.Errorf("passive strip reload must not set r.scrolled = true")
			}
			if r.ended[r.here()] || h.fake.ChapterState(ch2).Read {
				t.Errorf("passive strip reload falsely marked ch2 ended/read")
			}
		})
	}

	t.Run("after/shrink clamps and shifts lastVisible", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 3, 3, 4
		h.a.cfg.Reading = "strip"
		h.a.cfg.ReaderAutoNext = "on"
		h.fake.PageImage = func(ch, n int) []byte { return tall }

		h.connect()
		gate := installReloadGate(h)

		ch1 := apitest.ChapterID(3, 1)
		ch2 := apitest.ChapterID(3, 2)
		ch3 := apitest.ChapterID(3, 3)
		h.openReader("虚构作品 3", "第 1 话")
		h.until("strip ch1+ch2 loaded", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && r != nil && len(r.pages) >= 8
		})
		r := h.a.reader
		// Append ch3 as well so we have [ch1(0..3), ch2(4..7), ch3(8..11)].
		h.post(act(func() { h.a.show(4) }))
		h.until("strip ch3 appended", func() bool { return r.here().id == ch2 && len(r.pages) >= 12 })

		// Case 1: lastVisible inside reloaded ch2 [4..7], ch2 shrinks 4 -> 2 (new ch2 is [4..5]).
		started, release := gate.arm(ch2, reloadGateReply{pages: fakeChapterPaths(ch2, 2)})
		unlock := releaseOnce(t, release)
		h.post(act(func() { h.a.reloadChapter() }))
		waitGate(t, h, started, "strip ch2 reload (inside lastVisible)")

		h.post(act(func() { h.a.show(2) }))
		h.until("strip moved back to ch1 page 2", func() bool { return r.here().id == ch1 && r.index == 2 })
		h.tt.Frame()
		h.tt.Frame()
		r.lastVisible = 7
		r.scrolled = false

		unlock()
		h.until("ch2 shrink reload finished", func() bool { return r.activeReload == nil })

		if r.here().id != ch1 || r.index != 2 {
			t.Fatalf("r.index = %d (ch=%d), want 2 (ch=%d)", r.index, r.here().id, ch1)
		}
		if r.lastVisible > 5 || r.lastVisible < r.index {
			t.Errorf("r.lastVisible = %d, want within [%d, 5] (clamped to shrunk ch2)", r.lastVisible, r.index)
		}
		if r.scrolled {
			t.Errorf("passive reload set r.scrolled = true")
		}

		// Case 2: lastVisible beyond reloaded ch2 [4..5] (pointing at ch3 index 7), ch2 shrinks 2 -> 1.
		h.post(act(func() { h.a.show(4) }))
		h.until("strip moved to ch2 for second reload", func() bool { return r.here().id == ch2 && r.index == 4 })
		started2, release2 := gate.arm(ch2, reloadGateReply{pages: fakeChapterPaths(ch2, 1)})
		unlock2 := releaseOnce(t, release2)
		h.post(act(func() { h.a.reloadChapter() }))
		waitGate(t, h, started2, "strip ch2 reload (beyond lastVisible)")

		h.post(act(func() { h.a.show(1) }))
		h.until("strip moved back to ch1 page 1", func() bool { return r.here().id == ch1 && r.index == 1 })
		h.tt.Frame()
		h.tt.Frame()
		var gotLastAfter int
		var gotKeyAfter pageKey
		r.lastVisible = 7 // ch3 page 1 (ch1=[0..3], ch2=[4..5], ch3=[6..9])

		unlock2()
		h.until("second ch2 shrink reload finished", func() bool {
			if r.activeReload == nil {
				gotLastAfter = r.lastVisible
				if gotLastAfter >= 0 && gotLastAfter < len(r.pages) {
					gotKeyAfter = r.key(r.pages[gotLastAfter])
				}
				return true
			}
			return false
		})

		if r.index != 1 {
			t.Errorf("r.index = %d, want 1", r.index)
		}
		// Immediately after callback (before layout sync), lastVisible shifted 7 -> 6 (ch3 page 1);
		// if layout sync already ran on the same frame, lastVisible is still within valid bounds.
		if gotLastAfter != 6 && (gotLastAfter < r.index || gotLastAfter >= len(r.pages)) {
			t.Errorf("r.lastVisible = %d (key=%v), want 6 (ch=%d num=1)", gotLastAfter, gotKeyAfter, ch3)
		}
		if gotLastAfter == 6 && gotKeyAfter != (pageKey{ch3, 1}) {
			t.Errorf("shifted lastVisible key = %v, want {%d 1}", gotKeyAfter, ch3)
		}
	})
}

// tallStripBandedPNG generates a tall synthetic page with distinct vertical color bands
// (blue top band with white stripe, amber mid-upper band with dark/white bar, teal mid-lower,
// plum bottom) so intra-page scroll offsets are unmistakable in offscreen comparisons.
func tallStripBandedPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	blue := color.RGBA{R: 52, G: 112, B: 196, A: 255}
	amber := color.RGBA{R: 222, G: 146, B: 46, A: 255}
	teal := color.RGBA{R: 46, G: 154, B: 116, A: 255}
	plum := color.RGBA{R: 112, G: 76, B: 142, A: 255}
	white := color.RGBA{R: 248, G: 248, B: 248, A: 255}
	dark := color.RGBA{R: 32, G: 36, B: 44, A: 255}
	for y := range h {
		frac := float64(y) / float64(h)
		var rowCol color.RGBA
		switch {
		case frac < 0.12:
			rowCol = blue
		case frac < 0.42:
			rowCol = amber
		case frac < 0.72:
			rowCol = teal
		default:
			rowCol = plum
		}
		for x := range w {
			c := rowCol
			// Top marker inside blue band (only visible when offset == 0).
			if frac >= 0.03 && frac < 0.07 && x >= w/6 && x < w*5/6 {
				c = white
			}
			// Mid-page marker inside amber band (visible when scrolled +240 DIP).
			if frac >= 0.18 && frac < 0.24 && x >= w/8 && x < w*7/8 {
				c = dark
				if frac >= 0.195 && frac < 0.225 && x >= w/4 && x < w*3/4 {
					c = white
				}
			}
			// Band separator hairlines.
			if y < 6 || y >= h-6 {
				c = dark
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestReloadChapterStripPreservesIntraPageScrollOffset verifies that reloading an earlier
// chapter in strip mode preserves the user's exact intra-page scroll offset across page count
// increases (delta > 0), decreases (delta < 0), unchanged counts (delta == 0), and earlier
// chapter height/placeholder changes, without faking active input or false completion.
func TestReloadChapterStripPreservesIntraPageScrollOffset(t *testing.T) {
	tall := tallStripBandedPNG(t, 400, 1600)
	shorter := tallStripBandedPNG(t, 400, 800)

	for _, tc := range []struct {
		name             string
		newPages         int
		shrinkCh1Height  bool
		captureShotOnEnv bool
	}{
		{name: "before/grow", newPages: 5, captureShotOnEnv: true},
		{name: "before/shrink", newPages: 2},
		{name: "before/same", newPages: 3},
		{name: "before/same_height_change", newPages: 3, shrinkCh1Height: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 3, 3, 3
			h.a.cfg.Reading = "strip"
			h.a.cfg.ReaderAutoNext = "on"

			var ch1Reloaded sync.Mutex
			useShortCh1 := false
			ch1 := apitest.ChapterID(3, 1)
			ch2 := apitest.ChapterID(3, 2)
			h.fake.PageImage = func(ch, n int) []byte {
				ch1Reloaded.Lock()
				short := useShortCh1
				ch1Reloaded.Unlock()
				if ch == ch1 && short {
					return shorter
				}
				return tall
			}

			h.connect()
			gate := installReloadGate(h)

			h.openReader("虚构作品 3", "第 1 话")
			h.until("strip ch1 and ch2 loaded", func() bool {
				r := h.a.reader
				return h.a.screen == screenReader && r != nil && len(r.pages) >= 6 &&
					r.pages[0].image != nil && r.pages[3].image != nil
			})
			r := h.a.reader

			// Arm chapter 1 reload and hold it in flight.
			started, release := gate.arm(ch1, reloadGateReply{pages: fakeChapterPaths(ch1, tc.newPages)})
			unlock := releaseOnce(t, release)
			h.post(act(func() { h.a.reloadChapter() }))
			waitGate(t, h, started, "strip ch1 reload")

			// Jump to chapter 2 page 1 (index 3) and settle at its top edge.
			h.post(act(func() { h.a.show(3) }))
			h.until("strip settled at ch2 page 1 top", func() bool {
				first, last := r.list.Visible()
				// The shorter images can still be taller than placeholders.
				// Measure the original heights before testing that they shrink.
				return r.here().id == ch2 && r.index == 3 && first == 3 && last >= 3 &&
					r.pages[3].image != nil && r.list.state().Y() > 0 &&
					(!tc.shrinkCh1Height || r.pages[1].aspect > 0 && r.pages[2].aspect > 0)
			})
			h.tt.Frame()
			h.tt.Frame()
			beforeStartY := r.list.state().Y()

			// Execute a real user scroll of +240 DIP inside chapter 2 page 1.
			h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 240)
			h.tt.Frame()
			h.tt.Frame()

			beforeY := r.list.state().Y()
			beforeOffset := beforeY - beforeStartY
			if math.Abs(float64(beforeOffset-240)) > 2 {
				t.Fatalf("pre-reload intra-page offset = %.2f (startY=%.2f currentY=%.2f), want ~240",
					beforeOffset, beforeStartY, beforeY)
			}

			// Reset passive-boundary probes before releasing the background reload.
			r.scrolled = false
			visit := markReadingVisitIdle(t, h)

			oldIndex := r.index
			wantKey := r.key(r.pages[r.index])
			delta := tc.newPages - 3

			if tc.shrinkCh1Height {
				ch1Reloaded.Lock()
				useShortCh1 = true
				ch1Reloaded.Unlock()
			}

			unlock()
			h.until("strip reload completed and inflight drained", func() bool {
				return r.activeReload == nil && h.a.inflight.Load() == 0
			})
			h.tt.Frame()
			h.tt.Frame()

			if tc.captureShotOnEnv {
				saveReloadShot(t, os.Getenv("SUKIMI_RELOAD_STRIP_SHOT"), h.tt.Image())
			}

			afterY := r.list.state().Y()
			first, last := r.list.Visible()

			if got := r.key(r.pages[r.index]); got != wantKey {
				t.Errorf("strip page identity = %v, want %v (index=%d)", got, wantKey, r.index)
			}
			if r.index != oldIndex+delta {
				t.Errorf("strip r.index = %d, want %d", r.index, oldIndex+delta)
			}
			if first != r.index || last < first {
				t.Errorf("strip Visible() = (%d, %d), want first=%d", first, last, r.index)
			}
			if r.scrolled {
				t.Errorf("passive strip reload must not set r.scrolled = true")
			}
			if !visit.Idle(time.Now()) {
				t.Errorf("passive strip reload must not count as active reading input")
			}
			if r.ended[r.here()] || h.fake.ChapterState(ch2).Read {
				t.Errorf("passive strip reload falsely marked ch2 ended/read")
			}

			// Probe the exact top Y of the same logical page after reload to measure intra-page offset.
			r.list.ScrollTo(r.index, style.Start)
			h.tt.Frame()
			h.tt.Frame()
			afterStartY := r.list.state().Y()
			afterOffset := afterY - afterStartY

			if math.Abs(float64(afterOffset-beforeOffset)) > 2 {
				t.Errorf("intra-page scroll offset = %.2f (afterStartY=%.2f afterY=%.2f), want ~%.2f",
					afterOffset, afterStartY, afterY, beforeOffset)
			}
			if tc.shrinkCh1Height && afterStartY >= beforeStartY {
				t.Errorf("expected ch1 height shrink to reduce ch2 startY: before=%.2f after=%.2f",
					beforeStartY, afterStartY)
			}
		})
	}
}

// TestReloadChapterSameChapterAndLifecycle covers the control case (cur.step == at)
// plus error, stale chapter (lo < 0), and closed-reader lifecycle paths.
func TestReloadChapterSameChapterAndLifecycle(t *testing.T) {
	wide := wideSplitPNG(t)

	t.Run("same chapter still calls show and resets view", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 3
		h.a.cfg.Reading = "ltr"
		h.a.cfg.ReaderSplit = true
		h.fake.PageImage = func(ch, n int) []byte { return wide }

		h.connect()
		gate := installReloadGate(h)

		ch1 := apitest.ChapterID(2, 1)
		zh := locales.In("zh-Hans")
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("ch1 decoded", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && r != nil && r.pages[0].image != nil && r.pages[0].orig > wideAspect
		})
		r := h.a.reader
		// Move to page 2 (index 2, last page) second half and zoom in.
		h.post(act(func() {
			h.a.showSpread(2, nil, 1)
			r.zoomTo(r.viewW*0.3, r.viewH*0.3, 2.0)
		}))
		h.tt.Frame()

		// Reload with fewer pages (3 -> 2): cur.num=2 clamps to 1, a.show resets half=0 and zoom=1.
		started, release := gate.arm(ch1, reloadGateReply{pages: fakeChapterPaths(ch1, 2)})
		unlock := releaseOnce(t, release)
		h.post(act(func() { h.a.reloadChapter() }))
		waitGate(t, h, started, "same-chapter reload")
		unlock()

		h.until("same-chapter reload completed and re-decoded", func() bool {
			return r.activeReload == nil && r.index == 1 && r.pages[1].image != nil
		})
		if r.half != 0 {
			t.Errorf("same-chapter reload r.half = %d, want 0", r.half)
		}
		assertNearFloat32(t, "same-chapter reload r.zoom", r.zoom, 1.0)
	})

	t.Run("failed reload sets notice and preserves other chapter state", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 2
		h.a.cfg.Reading = "ltr"
		h.a.cfg.ReaderSplit = true
		h.a.cfg.ReaderAutoNext = "on"
		h.fake.PageImage = func(ch, n int) []byte { return wide }

		h.connect()
		gate := installReloadGate(h)

		ch1 := apitest.ChapterID(2, 1)
		ch2 := apitest.ChapterID(2, 2)
		zh := locales.In("zh-Hans")
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("ch1+ch2 loaded", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && r != nil && len(r.pages) >= 4 && r.pages[0].image != nil
		})
		r := h.a.reader

		started, release := gate.arm(ch1, reloadGateReply{err: errors.New("upstream timeout")})
		unlock := releaseOnce(t, release)
		h.post(act(func() { h.a.reloadChapter() }))
		waitGate(t, h, started, "failing ch1 reload")

		h.post(act(func() {
			h.a.showSpread(2, nil, 1)
			r.zoomTo(r.viewW*0.25, r.viewH*0.25, 2.0)
		}))
		h.tt.Frame()

		unlock()
		h.until("failed reload finished", func() bool { return r.activeReload == nil })

		if r.notice == nil {
			t.Errorf("expected reload failure notice to be set")
		}
		if r.here().id != ch2 || r.half != 1 {
			t.Errorf("got (ch=%d half=%d), want (ch=%d half=1)", r.here().id, r.half, ch2)
		}
		assertNearFloat32(t, "r.zoom", r.zoom, 2.0)
	})

	t.Run("stale reload after goChapter (lo < 0) preserves new chapter", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 3, 2
		h.a.cfg.Reading = "ltr"
		h.a.cfg.ReaderSplit = true
		h.fake.PageImage = func(ch, n int) []byte { return wide }

		h.connect()
		gate := installReloadGate(h)

		ch1 := apitest.ChapterID(2, 1)
		ch3 := apitest.ChapterID(2, 3)
		zh := locales.In("zh-Hans")
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("ch1 loaded", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && r != nil && r.pages[0].image != nil
		})
		r := h.a.reader

		started, release := gate.arm(ch1, reloadGateReply{pages: fakeChapterPaths(ch1, 5)})
		unlock := releaseOnce(t, release)
		h.post(act(func() { h.a.reloadChapter() }))
		waitGate(t, h, started, "stale ch1 reload")

		h.post(act(func() { h.a.goChapter(step{r.d, ch3}) }))
		h.until("jumped to ch3", func() bool { return r.here().id == ch3 && r.pages[0].image != nil })
		h.post(act(func() {
			h.a.showSpread(0, nil, 1)
			r.zoomTo(r.viewW*0.25, r.viewH*0.25, 2.0)
		}))
		h.tt.Frame()

		unlock()
		h.until("stale reload cleared", func() bool { return r.activeReload == nil })

		if r.here().id != ch3 || r.half != 1 {
			t.Errorf("got (ch=%d half=%d), want (ch=%d half=1)", r.here().id, r.half, ch3)
		}
		assertNearFloat32(t, "r.zoom", r.zoom, 2.0)
	})

	t.Run("exited reader ignores late reload completion", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 2, 2
		h.fake.PageImage = func(ch, n int) []byte { return wide }

		h.connect()
		gate := installReloadGate(h)

		ch1 := apitest.ChapterID(2, 1)
		zh := locales.In("zh-Hans")
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("ch1 loaded", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && r != nil && r.pages[0].image != nil
		})

		started, release := gate.arm(ch1, reloadGateReply{pages: fakeChapterPaths(ch1, 4)})
		unlock := releaseOnce(t, release)
		h.post(act(func() { h.a.reloadChapter() }))
		waitGate(t, h, started, "reload before exit")

		h.post(act(func() { h.a.closeReader() }))
		h.until("reader closed", func() bool { return h.a.reader == nil && h.a.screen == screenMain })

		unlock()
		h.tt.Frame()
		if h.a.reader != nil {
			t.Errorf("late reload reopened closed reader")
		}
	})
}
