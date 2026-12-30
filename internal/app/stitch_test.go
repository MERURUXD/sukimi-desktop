package app

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/seam"
	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func encodeImagePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode PNG: %v", err)
	}
	return buf.Bytes()
}

// syntheticSplitSpreadPNG creates two PNG halves of one continuous halftone/diagonal spread.
// Optional white margins on top/bottom and outer edges test unified auto-crop behavior.
func syntheticSplitSpreadPNG(t *testing.T, halfW, h, topMargin, outerRightMargin int, rtl bool) (first, second []byte) {
	t.Helper()
	fullW := halfW * 2
	full := image.NewRGBA(image.Rect(0, 0, fullW, h))
	for y := range h {
		for x := range fullW {
			if y < topMargin || y >= h-topMargin || x >= fullW-outerRightMargin {
				full.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
				continue
			}
			v := 115.0 + 85.0*math.Sin(float64(y)/18.0+float64(x)/40.0)
			if (x/2+y/2)%2 == 0 {
				v += 24
			} else {
				v -= 24
			}
			u := uint8(max(0, min(255, math.Round(v))))
			full.SetRGBA(x, y, color.RGBA{u, u, u, 255})
		}
	}
	left := image.NewRGBA(image.Rect(0, 0, halfW, h))
	right := image.NewRGBA(image.Rect(0, 0, halfW, h))
	for y := range h {
		for x := range halfW {
			left.SetRGBA(x, y, full.RGBAAt(x, y))
			right.SetRGBA(x, y, full.RGBAAt(halfW+x, y))
		}
	}
	if rtl {
		return encodeImagePNG(t, right), encodeImagePNG(t, left)
	}
	return encodeImagePNG(t, left), encodeImagePNG(t, right)
}

// syntheticDistinctPagePNG makes an ordinary manga page whose inner/outer borders do not match other pages.
func syntheticDistinctPagePNG(t *testing.T, w, h, seed int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			// White outer margin + distinct block pattern inside.
			if x < 12 || x >= w-12 || y < 12 || y >= h-12 {
				img.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
				continue
			}
			v := uint8(40 + ((seed*53 + y/20*37) % 170))
			img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	return encodeImagePNG(t, img)
}

func TestSpreadsStitchedKeepsSplitSpreadTogether(t *testing.T) {
	ps := make([]page, 6)
	for i := range ps {
		ps[i] = page{step: 0, num: i, orig: 0.7}
	}
	stitch := func(i int) bool { return i == 2 }

	// With offset=true, page 0 is alone; page 1 must also stand alone so (2, 3) stays intact.
	got := chapterSpreadsStitched(ps, true, true, stitch, 0)
	want := [][]int{{0}, {1}, {2, 3}, {4, 5}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("chapterSpreadsStitched = %v, want %v", got, want)
	}

	// Turning backward from [4, 5] lands on [2, 3], then [1], never splitting [2, 3].
	if prev := prevOfStitched(ps, true, true, stitch, []int{4, 5}); !slices.Equal(prev, []int{2, 3}) {
		t.Errorf("prevOf [4 5] = %v, want [2 3]", prev)
	}
	if prev := prevOfStitched(ps, true, true, stitch, []int{2, 3}); !slices.Equal(prev, []int{1}) {
		t.Errorf("prevOf [2 3] = %v, want [1]", prev)
	}

	// Provisional pin [1, 2] is invalidated once (2, 3) is confirmed stitched.
	if sp := pickSpreadStitched(ps, true, true, stitch, 2, []int{1, 2}); !slices.Equal(sp, []int{2, 3}) {
		t.Errorf("pickSpread(i=2, pin=[1 2]) = %v, want [2 3]", sp)
	}
	if sp := pickSpreadStitched(ps, true, true, stitch, 1, []int{1, 2}); !slices.Equal(sp, []int{1}) {
		t.Errorf("pickSpread(i=1, pin=[1 2]) = %v, want [1]", sp)
	}
	if sp := pickSpreadStitched(ps, true, true, stitch, 2, []int{2}); !slices.Equal(sp, []int{2, 3}) {
		t.Errorf("pickSpread(i=2, pin=[2]) = %v, want [2 3]", sp)
	}

	// Confirmed stitch at page 0 overrides offsetFirst so the opening spread is never split.
	stitch0 := func(i int) bool { return i == 0 }
	got0 := chapterSpreadsStitched(ps[:4], true, true, stitch0, 0)
	want0 := [][]int{{0, 1}, {2, 3}}
	if !slices.EqualFunc(got0, want0, slices.Equal) {
		t.Fatalf("chapterSpreadsStitched(stitch0) = %v, want %v", got0, want0)
	}

	// Edge case: two stitched spreads separated by a single narrow page -> [0,1], [2], [3,4].
	narrowMid := func(i int) bool { return i == 0 || i == 3 }
	gotMid := chapterSpreadsStitched(ps[:5], true, false, narrowMid, 0)
	wantMid := [][]int{{0, 1}, {2}, {3, 4}}
	if !slices.EqualFunc(gotMid, wantMid, slices.Equal) {
		t.Fatalf("two stitched spreads around one narrow page = %v, want %v", gotMid, wantMid)
	}
	if prev := prevOfStitched(ps[:5], true, false, narrowMid, []int{3, 4}); !slices.Equal(prev, []int{2}) {
		t.Errorf("prevOf [3 4] = %v, want [2]", prev)
	}
	if prev := prevOfStitched(ps[:5], true, false, narrowMid, []int{2}); !slices.Equal(prev, []int{0, 1}) {
		t.Errorf("prevOf [2] = %v, want [0 1]", prev)
	}

	// Edge case: earlier stitch adjusts parity, and a later odd-gap stitch still stays intact.
	ps9 := make([]page, 9)
	for i := range ps9 {
		ps9[i] = page{step: 0, num: i, orig: 0.7}
	}
	twoOdd := func(i int) bool { return i == 2 || i == 7 }
	gotOdd := chapterSpreadsStitched(ps9, true, true, twoOdd, 0)
	wantOdd := [][]int{{0}, {1}, {2, 3}, {4, 5}, {6}, {7, 8}}
	if !slices.EqualFunc(gotOdd, wantOdd, slices.Equal) {
		t.Fatalf("two odd-gap stitches = %v, want %v", gotOdd, wantOdd)
	}
}

func TestReaderStitchAutoPairsAndMergesCrop(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cacheRoot = t.TempDir()
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 6
	h.a.cfg.Reading = "rtl"
	h.a.cfg.ReaderDouble = true
	h.a.cfg.ReaderOffset = "on"
	h.a.cfg.ReaderStitch = true
	h.a.cfg.ReaderCrop = true

	const halfW, pageH = 160, 240
	// Asymmetric outer right white margin (24px) + top/bottom white margin (24px):
	// Route A crops the merged 320x240 spread once, keeping both halves aligned and inner seam untouched.
	s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 24, 24, true)
	h.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1
		case 3:
			return s2
		default:
			return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
		}
	}

	h.connect()
	h.openReader("虚构作品 1", "第 1 话")
	h.until("preload pages decoded and seam detected", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && r != nil && len(r.pages) == 6 && r.stitchedAt(2)
	})

	r := h.a.reader
	if got := r.spread(); !slices.Equal(got, []int{0}) {
		t.Fatalf("initial spread = %v, want [0]", got)
	}

	// Turn forward: page 1 must stand alone so split spread (2, 3) stays intact, and a toast explains why.
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Frame()
	if got := r.spread(); !slices.Equal(got, []int{1}) {
		t.Fatalf("spread after first turn = %v, want [1] (must not steal page 2 from stitched spread)", got)
	}
	wantToast := zh.ReaderStitchSoloBefore(3, 4)
	h.until("solo-before-stitch toast shown", func() bool { return h.tt.HasText(wantToast) })
	h.tt.Advance(crossStay + time.Second)
	h.until("stitch toast dismissed after crossStay", func() bool { return !h.tt.HasText(wantToast) })

	// Turn forward again: lands on stitched spread [2, 3] with merged bitmap ready.
	h.tt.Key(0, ui.KeyPageDown)
	h.until("merged stitched bitmap ready", func() bool {
		return r.readyStitched([]int{2, 3}) != nil
	})
	h.tt.Frame()

	if got := r.spread(); !slices.Equal(got, []int{2, 3}) {
		t.Fatalf("spread after second turn = %v, want [2 3]", got)
	}
	e := r.readyStitched([]int{2, 3})
	if e == nil || e.image == nil {
		t.Fatalf("expected ready stitched entry for [2 3]")
	}
	// Unified crop trims top/bottom (24px each -> ~192px + margin) and outer right (24px -> ~296px + margin).
	if e.w >= halfW*2-8 || e.h >= pageH-8 {
		t.Errorf("expected unified auto-crop to trim outer/top/bottom margins, got %dx%d from %dx%d", e.w, e.h, halfW*2, pageH)
	}
	if e.w <= halfW*2-48 || e.h <= pageH-72 {
		t.Errorf("unified auto-crop trimmed too aggressively: got %dx%d", e.w, e.h)
	}

	// Verify per-page hit testing aligns with the actual cropped seam (asymmetric right margin puts seam > 50% from left).
	b2, ok2 := r.pageBounds(r.key(r.pages[2]))
	b3, ok3 := r.pageBounds(r.key(r.pages[3]))
	if !ok2 || !ok3 {
		t.Fatalf("expected tracked bounds for both halves of stitched spread: ok2=%v ok3=%v", ok2, ok3)
	}
	if !(b3.X < b2.X) {
		t.Errorf("RTL stitched bounds should place page 3 left of page 2: b3=%+v b2=%+v", b3, b2)
	}
	if !(e.seamFrac > 0.52) {
		t.Errorf("expected asymmetric right crop to shift seamFrac > 0.52, got %.3f", e.seamFrac)
	}
	if ratio := b3.W / (b3.W + b2.W); math.Abs(float64(ratio-e.seamFrac)) > 0.02 {
		t.Errorf("left hit region ratio = %.3f, want ~%.3f", ratio, e.seamFrac)
	}
	// A click just right of 50% (between 50% and the actual ~54% seam) must still hit page 3, not page 2.
	midRight := b3.X + (b3.W+b2.W)*0.52
	if hit := r.pageAt(ui.Point{X: midRight, Y: b3.Y + b3.H/2}); hit != 3 {
		t.Errorf("hit at 52%% (left of actual seam %.1f%%) = page %d, want 3", e.seamFrac*100, hit)
	}
	if hit := r.pageAt(ui.Point{X: b3.X + b3.W/2, Y: b3.Y + b3.H/2}); hit != 3 {
		t.Errorf("hit left half = page %d, want 3", hit)
	}
	if hit := r.pageAt(ui.Point{X: b2.X + b2.W/2, Y: b2.Y + b2.H/2}); hit != 2 {
		t.Errorf("hit right half = page %d, want 2", hit)
	}

	// Turning backward returns to [1], never splitting [2, 3].
	h.a.turn(-1)
	h.tt.Frame()
	if got := r.spread(); !slices.Equal(got, []int{1}) {
		t.Errorf("spread after turning back = %v, want [1]", got)
	}
}

type recordingUpscaleRunner struct {
	mu      sync.Mutex
	sizes   [][2]int
	keys    []string
	scale   int
	returns map[string]int
}

func (r *recordingUpscaleRunner) RunBatch(_ context.Context, _ upscale.ModelID, items []upscale.BatchInput) (map[string]image.Image, error) {
	res := make(map[string]image.Image, len(items))
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.returns == nil {
		r.returns = make(map[string]int)
	}
	sc := max(1, r.scale)
	for _, it := range items {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(it.Data))
		if err != nil {
			return nil, err
		}
		r.sizes = append(r.sizes, [2]int{cfg.Width, cfg.Height})
		r.keys = append(r.keys, it.ID)
		r.returns[it.ID]++
		res[it.ID] = solidImage(cfg.Width*sc, cfg.Height*sc, color.RGBA{90, 140, 210, 255})
	}
	return res, nil
}

func TestReaderStitchUnifiedUpscaleRouteA(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cacheRoot = t.TempDir()
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 6
	h.a.cfg.Reading = "rtl"
	h.a.cfg.ReaderDouble = true
	h.a.cfg.ReaderOffset = "on"
	h.a.cfg.ReaderStitch = true
	h.a.cfg.ReaderEnhance = enhanceAI

	installFakeEngines(t, h.a, t.TempDir())
	runner := &recordingUpscaleRunner{scale: 2}
	h.a.upscale.runner = runner

	const halfW, pageH = 120, 180
	s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)
	h.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1
		case 3:
			return s2
		default:
			return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
		}
	}

	h.connect()
	h.openReader("虚构作品 1", "第 1 话")
	h.until("seam detected", func() bool {
		return h.a.reader != nil && h.a.reader.stitchedAt(2)
	})

	// Navigate to stitched spread [2, 3].
	h.a.turn(1) // [1]
	h.a.turn(1) // [2, 3]
	h.until("stitched spread upscaled as one image", func() bool {
		e := h.a.reader.stitchedEntryFor([]int{2, 3})
		return e != nil && e.upscaleDone && e.upscaled != nil
	})

	e := h.a.reader.stitchedEntryFor([]int{2, 3})
	uw, uh := e.upscaled.Size()
	if uw != halfW*4 || uh != pageH*2 {
		t.Fatalf("upscaled stitched size = %dx%d, want %dx%d", uw, uh, halfW*4, pageH*2)
	}

	// Verify the runner received the joined 240x180 input for the stitched key.
	runner.mu.Lock()
	sawJoined := slices.Contains(runner.sizes, [2]int{halfW * 2, pageH})
	callsBeforeRelook := runner.returns[e.upscaleKey]
	runner.mu.Unlock()
	if !sawJoined {
		t.Fatalf("expected upscale runner to receive joined %dx%d input, saw %v", halfW*2, pageH, runner.sizes)
	}
	if callsBeforeRelook != 1 {
		t.Fatalf("expected 1 inference call for stitched key, got %d", callsBeforeRelook)
	}

	// Reader upscale status reflects the stitched entry.
	if status := h.a.readerUpscaleStatus(zh); status != zh.ReaderUpscaleStatusDone(upscaleModelLabel(zh, e.upscaleDecision.Model)) {
		t.Errorf("readerUpscaleStatus = %q, want done status", status)
	}

	// Enabling a filter reprocesses the cached/unsaved upscaled output without triggering new inference.
	act(func() { h.a.setFilters(80, 0, false, false) })()
	h.until("stitched spread relooked with brightness filter", func() bool {
		cur := h.a.reader.stitchedEntryFor([]int{2, 3})
		return cur != nil && cur.upscaled != nil && cur.upscaleLook.bright == 80
	})
	runner.mu.Lock()
	callsAfterRelook := runner.returns[e.upscaleKey]
	runner.mu.Unlock()
	if callsAfterRelook != 1 {
		t.Errorf("filter change re-ran inference for stitched spread: calls=%d, want 1", callsAfterRelook)
	}

	// Turning stitching off clears merged entries and restores standard offset pairing.
	act(func() { h.a.setStitch(false) })()
	h.tt.Frame()
	if len(h.a.reader.stitched) != 0 {
		t.Errorf("expected stitched entries cleared when stitching disabled, got %d", len(h.a.reader.stitched))
	}
	if got := h.a.reader.spread(); !slices.Equal(got, []int{1, 2}) {
		t.Errorf("spread after disabling stitch at index 2 = %v, want [1 2]", got)
	}
}

func TestReaderStitchSettingInSettingsAndPanel(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(1200), float32(2400))
	act(func() { h.a.cfg.ReaderDouble = false; h.a.cfg.ReaderStitch = false })()
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })

	openSettingsTab(h, "read")
	why := zh.SettingsNeedsOn(zh.SettingsDoublePage())
	h.until("stitch setting shown", func() bool { return h.tt.HasText(zh.SettingsStitchSpreads()) })
	hoverRow(h, zh.SettingsStitchSpreads())
	h.tt.Advance(2 * time.Second)
	if !h.tt.HasText(why) {
		t.Fatalf("disabled stitch setting gave no reason on hover; UI: %q", h.tt.Texts())
	}

	act(func() { h.a.cfg.ReaderDouble = true })()
	h.tt.MoveTo(ui.Point{X: 0, Y: 0})
	h.tt.Advance(time.Second)
	hoverRow(h, zh.SettingsStitchSpreads())
	h.tt.Advance(2 * time.Second)
	if h.tt.HasText(why) {
		t.Errorf("stitch setting still reports double page disabled after enabling it")
	}
}

func TestReaderStitchLiveAsyncRepinShowsToast(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 6
	h.a.cfg.Reading = "rtl"
	h.a.cfg.ReaderDouble = true
	h.a.cfg.ReaderOffset = "on"
	h.a.cfg.ReaderStitch = true

	const halfW, pageH = 160, 240
	s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)
	releaseP3 := make(chan struct{})
	var releaseOnce sync.Once
	unlockP3 := func() { releaseOnce.Do(func() { close(releaseP3) }) }
	defer unlockP3()

	h.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1
		case 3:
			<-releaseP3
			return s2
		default:
			return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
		}
	}

	h.connect()
	h.openReader("虚构作品 1", "第 1 话")
	h.until("page 0..2 loaded while page 3 is held", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && r != nil && len(r.pages) == 6 &&
			r.pages[0].image != nil && r.pages[1].image != nil && r.pages[2].image != nil
	})

	// Turn to page 1 while page 3 is still in flight -> provisional spread [1, 2].
	h.a.turn(1)
	h.tt.Frame()
	r := h.a.reader
	if got := r.spread(); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("provisional spread before page 3 arrives = %v, want [1 2]", got)
	}

	// Release page 3: (2, 3) stitches -> visible spread shifts live from [1, 2] to [1] with a toast.
	unlockP3()
	h.until("live repin to [1] after page 3 stitches with page 2", func() bool {
		return slices.Equal(r.spread(), []int{1})
	})
	h.tt.Frame()

	want := zh.ReaderStitchAdjusted(3, 4)
	if !h.tt.HasText(want) {
		t.Fatalf("expected live repin toast %q, UI texts: %q", want, h.tt.Texts())
	}
	h.tt.Advance(crossStay + time.Second)
	if h.tt.HasText(want) {
		t.Errorf("live repin toast did not dismiss after crossStay")
	}
}

func TestReaderStitchInFlightLoadExtractsEdges(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 6
	h.a.cfg.Reading = "rtl"
	h.a.cfg.ReaderDouble = true
	h.a.cfg.ReaderOffset = "on"
	h.a.cfg.ReaderStitch = false

	const halfW, pageH = 160, 240
	s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)
	p3Started := make(chan struct{})
	var startOnce sync.Once
	releaseP3 := make(chan struct{})
	var releaseOnce sync.Once
	unlockP3 := func() { releaseOnce.Do(func() { close(releaseP3) }) }
	defer unlockP3()

	h.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1
		case 3:
			startOnce.Do(func() { close(p3Started) })
			<-releaseP3
			return s2
		default:
			return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
		}
	}

	h.connect()
	h.openReader("虚构作品 1", "第 1 话")
	h.until("page 0..2 loaded while page 3 is in flight", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && r != nil && len(r.pages) == 6 &&
			r.pages[0].image != nil && r.pages[2].image != nil && r.pages[3].loading
	})
	<-p3Started

	// Enable stitching while page 3 is still loading with needEdges=false.
	act(func() { h.a.setStitch(true) })()
	h.until("page 2 edges extracted lazily", func() bool {
		return h.a.reader.pages[2].edges != nil
	})

	// Finishing the in-flight page 3 load must trigger edge extraction and detect the (2, 3) seam without another turn.
	unlockP3()
	h.until("in-flight page 3 extracted edges and detected stitch", func() bool {
		r := h.a.reader
		return r.pages[3].edges != nil && r.stitchedAt(2)
	})
}

func TestReaderStitchDirectionChangeWhileDoubleOffRefreshesSeams(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 6
	h.a.cfg.Reading = "rtl"
	h.a.cfg.ReaderDouble = true
	h.a.cfg.ReaderOffset = "off"
	h.a.cfg.ReaderStitch = true

	const halfW, pageH = 160, 240
	// Build an LTR spread at (2, 3) so it does not match under initial RTL mode.
	s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, false)
	h.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1
		case 3:
			return s2
		default:
			return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
		}
	}

	h.connect()
	h.openReader("虚构作品 1", "第 1 话")
	h.until("edges extracted in RTL mode", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && r != nil && len(r.pages) == 6 &&
			r.pages[2].edges != nil && r.pages[3].edges != nil
	})
	if h.a.reader.stitchedAt(2) {
		t.Fatalf("LTR spread should not match while in RTL mode")
	}

	// Leave double-page mode, switch direction to LTR, then re-enter double-page mode.
	act(func() { h.a.setDouble(false) })()
	act(func() { h.a.setMode("ltr") })()
	act(func() { h.a.setDouble(true) })()
	h.tt.Frame()

	if !h.a.reader.stitchedAt(2) {
		t.Fatalf("re-entering double-page mode after direction change did not refresh cached seams for LTR")
	}
}

type blockingStitchedRunner struct {
	mu      sync.Mutex
	started chan struct{}
	once    sync.Once
	block   bool
	blockW  int
	calls   int
}

func (r *blockingStitchedRunner) RunBatch(ctx context.Context, _ upscale.ModelID, items []upscale.BatchInput) (map[string]image.Image, error) {
	res := make(map[string]image.Image, len(items))
	for _, it := range items {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(it.Data))
		if err != nil {
			return nil, err
		}
		r.mu.Lock()
		r.calls++
		shouldBlock := r.block && cfg.Width == r.blockW
		r.mu.Unlock()
		if shouldBlock {
			r.once.Do(func() { close(r.started) })
			<-ctx.Done()
			return nil, ctx.Err()
		}
		res[it.ID] = solidImage(cfg.Width*2, cfg.Height*2, color.RGBA{80, 120, 200, 255})
	}
	return res, nil
}

func TestReaderStitchReschedulesUpscaleAfterLeavingDoublePage(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cacheRoot = t.TempDir()
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 6
	h.a.cfg.Reading = "rtl"
	h.a.cfg.ReaderDouble = true
	h.a.cfg.ReaderOffset = "on"
	h.a.cfg.ReaderStitch = true
	h.a.cfg.ReaderEnhance = enhanceAI

	const halfW, pageH = 120, 180
	installFakeEngines(t, h.a, t.TempDir())
	runner := &blockingStitchedRunner{started: make(chan struct{}), block: true, blockW: halfW * 2}
	h.a.upscale.runner = runner

	s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)
	h.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1
		case 3:
			return s2
		default:
			return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
		}
	}

	h.connect()
	h.openReader("虚构作品 1", "第 1 话")
	h.until("seam detected", func() bool {
		return h.a.reader != nil && h.a.reader.stitchedAt(2)
	})
	h.tt.Key(0, ui.KeyPageDown) // [1]
	h.tt.Key(0, ui.KeyPageDown) // [2, 3]
	h.until("stitched upscale job started in runner", func() bool {
		select {
		case <-runner.started:
			return true
		default:
			return false
		}
	})

	// Leaving double-page mode drops the stitched job from Scheduler.SetWindow and must clear upscalePending.
	act(func() { h.a.setDouble(false) })()
	h.tt.Frame()
	for _, e := range h.a.reader.stitched {
		if e.upscalePending {
			t.Fatalf("stitched entry still marked upscalePending after leaving double-page mode")
		}
	}

	// Re-entering double-page mode must reschedule and complete the stitched upscale instead of staying stuck.
	runner.mu.Lock()
	runner.block = false
	runner.mu.Unlock()
	act(func() { h.a.setDouble(true) })()
	h.until("stitched spread upscaled after returning to double-page mode", func() bool {
		e := h.a.reader.stitchedEntryFor([]int{2, 3})
		return e != nil && e.upscaleDone && e.upscaled != nil
	})
}

func bitmapBytes(b *ui.Bitmap) int {
	if b == nil {
		return 0
	}
	w, h := b.Size()
	return w * h * 4
}

func stitchedBitmapBytes(r *reader) (total, oppositeDir, oppositeBytes int) {
	if r == nil {
		return 0, 0, 0
	}
	rtl := r.stitchRTL()
	for sk, e := range r.stitched {
		if e == nil {
			continue
		}
		bytes := bitmapBytes(e.image) + bitmapBytes(e.upscaled)
		total += bytes
		if sk.rtl != rtl {
			oppositeDir++
			oppositeBytes += bytes
		}
	}
	return total, oppositeDir, oppositeBytes
}

func TestReaderStitchTrimsStaleBitmaps(t *testing.T) {
	const halfW, pageH = 120, 180
	s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)

	t.Run("mode_and_direction_switch", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.a.cacheRoot = t.TempDir()
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 6
		h.a.cfg.Reading = "rtl"
		h.a.cfg.ReaderDouble = true
		h.a.cfg.ReaderOffset = "on"
		h.a.cfg.ReaderStitch = true
		h.a.cfg.ReaderEnhance = enhanceAI

		installFakeEngines(t, h.a, t.TempDir())
		h.a.upscale.runner = &recordingUpscaleRunner{scale: 2}

		h.fake.PageImage = func(_, n int) []byte {
			switch n {
			case 2:
				return s1
			case 3:
				return s2
			default:
				return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
			}
		}

		h.connect()
		h.openReader("虚构作品 1", "第 1 话")
		h.until("seam detected", func() bool {
			return h.a.reader != nil && h.a.reader.stitchedAt(2)
		})
		h.a.turn(1) // [1]
		h.a.turn(1) // [2, 3]
		h.until("stitched spread merged and upscaled", func() bool {
			e := h.a.reader.stitchedEntryFor([]int{2, 3})
			return e != nil && e.image != nil && e.upscaleDone && e.upscaled != nil
		})

		r := h.a.reader
		initBytes, _, _ := stitchedBitmapBytes(r)
		t.Logf("baseline stitched entries=%d bytes=%d", len(r.stitched), initBytes)
		if len(r.stitched) == 0 || initBytes == 0 {
			t.Fatalf("expected non-empty baseline stitched bitmaps, got entries=%d bytes=%d", len(r.stitched), initBytes)
		}

		// 1. Double-page -> single-page must drop all stitched entries and bitmaps.
		act(func() { h.a.setDouble(false) })()
		h.tt.Frame()
		singleBytes, _, _ := stitchedBitmapBytes(r)
		t.Logf("after double->single: entries=%d bytes=%d", len(r.stitched), singleBytes)
		if len(r.stitched) != 0 || singleBytes != 0 {
			t.Errorf("double->single retained stitched bitmaps: entries=%d bytes=%d, want 0/0", len(r.stitched), singleBytes)
		}

		// Re-enter double-page and rebuild stitched spread before testing double->strip.
		act(func() { h.a.setDouble(true) })()
		h.until("stitched spread rebuilt after re-entering double-page", func() bool {
			e := r.stitchedEntryFor([]int{2, 3})
			return e != nil && e.image != nil && e.upscaleDone && e.upscaled != nil
		})

		// 2. Double-page -> strip must drop all stitched entries and bitmaps.
		act(func() { h.a.setMode("strip") })()
		h.tt.Frame()
		stripBytes, _, _ := stitchedBitmapBytes(r)
		t.Logf("after double->strip: entries=%d bytes=%d", len(r.stitched), stripBytes)
		if len(r.stitched) != 0 || stripBytes != 0 {
			t.Errorf("double->strip retained stitched bitmaps: entries=%d bytes=%d, want 0/0", len(r.stitched), stripBytes)
		}

		// Return to RTL double-page and rebuild stitched spread before testing RTL->LTR.
		act(func() { h.a.setMode("rtl") })()
		h.until("stitched spread rebuilt in RTL double-page", func() bool {
			e := r.stitchedEntryFor([]int{2, 3})
			return e != nil && e.image != nil && e.upscaleDone && e.upscaled != nil
		})

		// 3. Double-page RTL -> LTR must drop opposite-direction stitched entries and bitmaps.
		act(func() { h.a.setMode("ltr") })()
		h.tt.Frame()
		ltrTotal, oppEntries, oppBytes := stitchedBitmapBytes(r)
		t.Logf("after RTL->LTR: entries=%d totalBytes=%d oppositeDirEntries=%d oppositeDirBytes=%d", len(r.stitched), ltrTotal, oppEntries, oppBytes)
		if oppEntries != 0 || oppBytes != 0 {
			t.Errorf("RTL->LTR retained opposite-direction stitched bitmaps: oppositeEntries=%d oppositeBytes=%d, want 0/0", oppEntries, oppBytes)
		}
	})

	t.Run("superseded_single_page_upscale", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.a.cacheRoot = t.TempDir()
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 6
		h.a.cfg.Reading = "rtl"
		h.a.cfg.ReaderDouble = true
		h.a.cfg.ReaderOffset = "on"
		h.a.cfg.ReaderStitch = true
		h.a.cfg.ReaderEnhance = enhanceAI

		installFakeEngines(t, h.a, t.TempDir())
		h.a.upscale.runner = &recordingUpscaleRunner{scale: 2}

		releaseP3 := make(chan struct{})
		var releaseOnce sync.Once
		unlockP3 := func() { releaseOnce.Do(func() { close(releaseP3) }) }
		defer unlockP3()

		h.fake.PageImage = func(_, n int) []byte {
			switch n {
			case 2:
				return s1
			case 3:
				<-releaseP3
				return s2
			default:
				return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
			}
		}

		h.connect()
		h.openReader("虚构作品 1", "第 1 话")
		h.until("page 2 loaded while page 3 is held", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && r != nil && len(r.pages) == 6 && r.pages[2].image != nil
		})

		// Move to provisional [1, 2] so page 2 completes single-page AI upscaling before page 3 arrives.
		h.a.turn(1)
		h.until("page 2 single-page upscale completed before partner arrives", func() bool {
			p2 := &h.a.reader.pages[2]
			return p2.upscaleDone && p2.upscaled != nil
		})
		r := h.a.reader
		p2BytesBefore := bitmapBytes(r.pages[2].upscaled)
		t.Logf("before partner arrives: p2.upscaled!=nil=%v p2UpscaledBytes=%d", r.pages[2].upscaled != nil, p2BytesBefore)

		// Release partner page 3; seam (2, 3) is confirmed and unified stitched upscale runs.
		unlockP3()
		h.until("stitched spread (2, 3) confirmed and upscaled", func() bool {
			if !r.stitchedAt(2) {
				return false
			}
			e := r.stitchedEntryFor([]int{2, 3})
			return e != nil && e.upscaleDone && e.upscaled != nil
		})

		p2BytesAfter := bitmapBytes(r.pages[2].upscaled)
		stitchedBytesAfter := bitmapBytes(r.stitchedEntryFor([]int{2, 3}).upscaled)
		t.Logf("after partner stitched upscale: p2.upscaled!=nil=%v p2UpscaledBytes=%d stitchedUpscaledBytes=%d",
			r.pages[2].upscaled != nil, p2BytesAfter, stitchedBytesAfter)
		if r.pages[2].upscaled != nil {
			t.Errorf("superseded single-page p2.upscaled still retained (%d bytes) after stitched spread upscaled", p2BytesAfter)
		}
		if r.pages[3].upscaled != nil {
			t.Errorf("superseded single-page p3.upscaled still retained (%d bytes) after stitched spread upscaled", bitmapBytes(r.pages[3].upscaled))
		}
	})
}

// TestReaderStitchShots exports Before/After offscreen reader captures when SUKIMI_STITCH_SHOTS is set.
func TestReaderStitchShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_STITCH_SHOTS")
	if dir == "" {
		t.Skip("run only when exporting stitch reader screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const halfW, pageH = 360, 520
	// Build a visually unmistakable synthetic spread: a large dark circle & diagonal stripes centered across the seam.
	full := image.NewRGBA(image.Rect(0, 0, halfW*2, pageH))
	cx, cy := float64(halfW), float64(pageH)/2
	for y := range pageH {
		for x := range halfW * 2 {
			dx, dy := float64(x)-cx, float64(y)-cy
			dist := math.Hypot(dx, dy)
			v := 228.0 - 20.0*math.Sin(float64(y)/24.0+float64(x)/48.0)
			if dist < 170 {
				v = 72.0 + 42.0*math.Cos(dist/14.0)
			}
			if math.Abs(dist-170) < 6 {
				v = 24
			}
			if (x/2+y/2)%2 == 0 {
				v += 10
			} else {
				v -= 10
			}
			u := uint8(max(0, min(255, math.Round(v))))
			full.SetRGBA(x, y, color.RGBA{u, u, u, 255})
		}
	}
	left := image.NewRGBA(image.Rect(0, 0, halfW, pageH))
	right := image.NewRGBA(image.Rect(0, 0, halfW, pageH))
	for y := range pageH {
		for x := range halfW {
			left.SetRGBA(x, y, full.RGBAAt(x, y))
			right.SetRGBA(x, y, full.RGBAAt(halfW+x, y))
		}
	}
	s1, s2 := encodeImagePNG(t, right), encodeImagePNG(t, left)
	other := func(seed int) []byte { return syntheticDistinctPagePNG(t, halfW, pageH, seed) }

	savePNG := func(h *harness, name string) {
		h.tt.Frame()
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	run := func(stitch bool) {
		h := newHarness(t, "NONE", nil, "")
		h.tt.Resize(1200, 800)
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 6
		h.a.cfg.Reading = "rtl"
		h.a.cfg.ReaderDouble = true
		h.a.cfg.ReaderOffset = "on"
		h.a.cfg.ReaderStitch = stitch
		h.fake.PageImage = func(_, n int) []byte {
			switch n {
			case 2:
				return s1
			case 3:
				return s2
			default:
				return other(n + 1)
			}
		}
		h.connect()
		h.openReader("虚构作品 1", "第 1 话")
		h.until("pages ready", func() bool {
			r := h.a.reader
			if h.a.screen != screenReader || r == nil || len(r.pages) != 6 {
				return false
			}
			if stitch {
				return r.stitchedAt(2)
			}
			return r.pages[0].image != nil && r.pages[1].image != nil && r.pages[2].image != nil
		})
		// Let reader entrance animation settle.
		h.tt.Advance(500 * time.Millisecond)
		h.tt.Key(0, ui.KeyPageDown)
		h.tt.Advance(350 * time.Millisecond)
		if !stitch {
			savePNG(h, "reader-before-split-broken")
			return
		}
		savePNG(h, "reader-after-solo-toast")
		h.tt.Key(0, ui.KeyPageDown)
		h.until("merged spread ready", func() bool { return h.a.reader.readyStitched([]int{2, 3}) != nil })
		h.tt.Advance(crossStay + time.Second)
		savePNG(h, "reader-after-stitched-spread")
	}
	run(false)
	run(true)
}

func TestReaderStitchMultiChapterEvictsEdges(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(1000, 2000)
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 15, 20
	h.a.cfg.Reading = "rtl"
	h.a.cfg.ReaderDouble = true
	h.a.cfg.ReaderOffset = "off"
	h.a.cfg.ReaderStitch = true
	h.a.cfg.ReaderPreload = 1

	const halfW, pageH = 120, 180
	s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)
	distinct := [4][]byte{
		syntheticDistinctPagePNG(t, halfW, pageH, 1),
		syntheticDistinctPagePNG(t, halfW, pageH, 2),
		syntheticDistinctPagePNG(t, halfW, pageH, 3),
		syntheticDistinctPagePNG(t, halfW, pageH, 4),
	}
	h.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1
		case 3:
			return s2
		default:
			return distinct[n%len(distinct)]
		}
	}

	h.connect()
	h.openReader("虚构作品 1", "第 1 话")
	h.until("chapter 1 opened and spread loaded", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && r != nil && len(r.pages) == 20 &&
			r.pages[0].image != nil && r.pages[1].image != nil
	})

	// Advance continuously across 10 chapters (until chapter 11 is active).
	const targetStep = 10
	for turns := 0; turns < 250; turns++ {
		r := h.a.reader
		if r.pages[r.index].step >= targetStep {
			break
		}
		if _, last := r.shownRange(); last >= len(r.pages)-1 {
			prevLen := len(r.pages)
			h.until("next chapter appended", func() bool {
				return len(r.pages) > prevLen
			})
		}
		h.a.turn(1)
		h.until("current spread decoded", func() bool {
			r := h.a.reader
			if r == nil || len(r.pages) == 0 {
				return false
			}
			first, last := r.shownRange()
			for i := first; i <= last; i++ {
				if r.pages[i].image == nil {
					return false
				}
			}
			return true
		})
	}

	// Wait for in-flight loads and edge extractions in the current window to settle.
	h.until("window settled", func() bool {
		r := h.a.reader
		if r == nil || h.a.inflight.Load() != 0 {
			return false
		}
		lo, hi := r.window()
		lo, hi = max(0, lo), min(hi, len(r.pages)-1)
		for i := lo; i <= hi; i++ {
			if r.pages[i].loading || r.pages[i].edgesLoading {
				return false
			}
		}
		return true
	})

	r := h.a.reader
	if got := r.pages[r.index].step; got < targetStep {
		t.Fatalf("advanced only to step %d, want >= %d", got, targetStep)
	}
	lo, hi := r.window()
	var pagesWithData, pagesWithBitmap, pagesWithEdges, outOfWindowEdges, edgesPayloadBytes int
	for i := range r.pages {
		p := &r.pages[i]
		if len(p.data) > 0 {
			pagesWithData++
		}
		if p.image != nil {
			pagesWithBitmap++
		}
		if p.edges != nil {
			pagesWithEdges++
			edgesPayloadBytes += 14 * p.edges.H
			if i < lo || i > hi {
				outOfWindowEdges++
			}
		}
	}
	t.Logf("multi-chapter metrics: totalPages=%d window=[%d,%d] pagesWithData=%d pagesWithBitmap=%d pagesWithEdges=%d outOfWindowEdges=%d edgesPayloadBytes=%d estEdges24KB=%dKB len(seams)=%d len(stitched)=%d",
		len(r.pages), lo, hi, pagesWithData, pagesWithBitmap, pagesWithEdges, outOfWindowEdges, edgesPayloadBytes, pagesWithEdges*24, len(r.seams), len(r.stitched))

	if outOfWindowEdges != 0 {
		t.Errorf("found %d pages outside window [%d,%d] still retaining page.edges (total pagesWithEdges=%d)",
			outOfWindowEdges, lo, hi, pagesWithEdges)
	}
	winSize := min(hi, len(r.pages)-1) - max(0, lo) + 1
	if pagesWithEdges > winSize {
		t.Errorf("pagesWithEdges = %d, want <= window size %d", pagesWithEdges, winSize)
	}

	act(func() { h.a.leaveReader() })()
	h.tt.Frame()
	if h.a.reader != nil {
		t.Errorf("expected h.a.reader == nil after leaveReader")
	}
}

func TestReaderStitchLateAsyncEdgesIgnoredOutsideWindow(t *testing.T) {
	t.Run("ensureWindowEdges", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 14
		h.a.cfg.Reading = "rtl"
		h.a.cfg.ReaderDouble = true
		h.a.cfg.ReaderOffset = "off"
		h.a.cfg.ReaderStitch = false
		h.a.cfg.ReaderPreload = 1

		const halfW, pageH = 120, 180
		s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)
		other := syntheticDistinctPagePNG(t, halfW, pageH, 7)
		h.fake.PageImage = func(_, n int) []byte {
			switch n {
			case 0:
				return s1
			case 1:
				return s2
			default:
				return other
			}
		}

		h.connect()
		h.openReader("虚构作品 1", "第 1 话")
		h.until("initial window bytes loaded without edges", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && r != nil && len(r.pages) == 14 &&
				len(r.pages[0].data) > 0 && len(r.pages[1].data) > 0 && h.a.inflight.Load() == 0
		})

		r := h.a.reader
		// Enable stitching to schedule ensureWindowEdges for page 0..hi, then move page 0 outside window before callbacks run.
		act(func() { h.a.setStitch(true) })()
		if !r.pages[0].edgesLoading {
			t.Fatalf("expected page 0 edgesLoading=true after enabling stitch")
		}
		for turns := 0; turns < 5; turns++ {
			h.a.turn(1)
		}
		h.until("late ensureWindowEdges callbacks drained", func() bool {
			return h.a.inflight.Load() == 0
		})

		lo, hi := r.window()
		if lo <= 0 {
			t.Fatalf("expected page 0 outside window [%d,%d]", lo, hi)
		}
		if r.pages[0].edgesLoading {
			t.Errorf("page 0 edgesLoading remained true after out-of-window callback")
		}
		if r.pages[0].edges != nil {
			t.Errorf("page 0 retained edges after late ensureWindowEdges callback outside window [%d,%d]", lo, hi)
		}

		// Turning back to page 0 must re-extract edges and stitch (0, 1) since edgesLoading was reset.
		for r.index > 0 {
			h.a.turn(-1)
		}
		h.until("page 0..1 edges rebuilt and stitched on re-entry", func() bool {
			return r.pages[0].edges != nil && r.pages[1].edges != nil && r.stitchedAt(0)
		})
	})

	t.Run("loadPage", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 14
		h.a.cfg.Reading = "rtl"
		h.a.cfg.ReaderDouble = true
		h.a.cfg.ReaderOffset = "off"
		h.a.cfg.ReaderStitch = true
		h.a.cfg.ReaderPreload = 1

		const halfW, pageH = 120, 180
		other := syntheticDistinctPagePNG(t, halfW, pageH, 9)
		p3Started := make(chan struct{})
		var startOnce sync.Once
		releaseP3 := make(chan struct{})
		var releaseOnce sync.Once
		unlockP3 := func() { releaseOnce.Do(func() { close(releaseP3) }) }
		defer unlockP3()

		h.fake.PageImage = func(_, n int) []byte {
			if n == 3 {
				startOnce.Do(func() { close(p3Started) })
				<-releaseP3
			}
			return other
		}

		h.connect()
		h.openReader("虚构作品 1", "第 1 话")
		h.until("only page 3 load remains in flight", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && r != nil && len(r.pages) == 14 &&
				r.pages[3].loading && h.a.inflight.Load() == 1
		})
		<-p3Started

		// Release page 3 so its loadPage callback is posted, then shift the active spread so page 3 is outside r.window()
		// before the UI callback runs (without canceling ctx, simulating a callback racing a spread shift).
		unlockP3()
		deadline := time.Now().Add(5 * time.Second)
		for {
			h.mu.Lock()
			queued := len(h.pending)
			h.mu.Unlock()
			if queued > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for page 3 loadPage callback to enqueue")
			}
			time.Sleep(time.Millisecond)
		}

		r := h.a.reader
		r.index = 10
		r.pin = []int{10, 11}
		h.until("late loadPage callback drained", func() bool {
			return !r.pages[3].loading && h.a.inflight.Load() == 0
		})

		lo, hi := r.window()
		if 3 >= lo && 3 <= hi {
			t.Fatalf("expected page 3 outside window [%d,%d]", lo, hi)
		}
		if r.pages[3].data != nil {
			t.Errorf("page 3 retained data outside window [%d,%d]", lo, hi)
		}
		if r.pages[3].edges != nil {
			t.Errorf("page 3 retained edges after late loadPage callback outside window [%d,%d]", lo, hi)
		}
	})
}

func TestReaderStitchBackNavAndDirectionSwitchRebuildsEdges(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 14
	h.a.cfg.Reading = "rtl"
	h.a.cfg.ReaderDouble = true
	h.a.cfg.ReaderOffset = "off"
	h.a.cfg.ReaderStitch = true
	h.a.cfg.ReaderPreload = 1

	const halfW, pageH = 120, 180
	rtl1, rtl2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)
	ltr1, ltr2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, false)
	other := syntheticDistinctPagePNG(t, halfW, pageH, 11)
	h.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 0:
			return rtl1
		case 1:
			return rtl2
		case 2:
			return ltr1
		case 3:
			return ltr2
		default:
			return other
		}
	}

	h.connect()
	h.openReader("虚构作品 1", "第 1 话")
	h.until("RTL spread (0,1) stitched and (2,3) evaluated", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && r != nil && len(r.pages) == 14 &&
			r.stitchedAt(0) && r.pages[2].edges != nil && r.pages[3].edges != nil
	})
	r := h.a.reader
	if r.stitchedAt(2) {
		t.Fatalf("LTR spread (2,3) should not stitch while in RTL mode")
	}

	// Move forward until pages 0..3 are outside r.window().
	for {
		lo, _ := r.window()
		if lo > 3 {
			break
		}
		h.a.turn(1)
	}
	h.until("distant pages settled", func() bool { return h.a.inflight.Load() == 0 })

	for i := 0; i <= 3; i++ {
		if r.pages[i].edges != nil {
			t.Errorf("page %d still has edges after leaving window", i)
		}
	}
	// Confirmed RTL seam for (0,1) remains cached in r.seams even after edges are evicted.
	if !r.stitchedAt(0) {
		t.Errorf("expected cached RTL seam for (0,1) to remain in r.seams after edge eviction")
	}

	// Turn back to (0,1): edges rebuild on demand and merged stitched bitmap is ready.
	for r.index > 0 {
		h.a.turn(-1)
	}
	h.until("RTL spread (0,1) rebuilt after turning back", func() bool {
		return r.pages[0].edges != nil && r.pages[1].edges != nil && r.readyStitched([]int{0, 1}) != nil
	})
	if got := r.spread(); !slices.Equal(got, []int{0, 1}) {
		t.Errorf("spread after turning back to (0,1) = %v, want [0 1]", got)
	}

	// Advance away again so pages 0..3 are evicted, switch reading direction to LTR, then turn back to (2,3).
	for {
		lo, _ := r.window()
		if lo > 3 {
			break
		}
		h.a.turn(1)
	}
	h.until("evicted again before direction switch", func() bool { return h.a.inflight.Load() == 0 })
	act(func() { h.a.setMode("ltr") })()
	for r.index > 2 {
		h.a.turn(-1)
	}
	h.until("LTR spread (2,3) rebuilt and stitched after direction switch", func() bool {
		return r.pages[2].edges != nil && r.pages[3].edges != nil &&
			r.stitchedAt(2) && r.readyStitched([]int{2, 3}) != nil
	})
	if r.stitchedAt(0) {
		t.Errorf("RTL spread (0,1) should not stitch while in LTR mode")
	}
}

func TestPrepareStitchedSpreadsLateCallbackRechecksWindowAndState(t *testing.T) {
	const halfW, pageH = 120, 180
	s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)
	other := syntheticDistinctPagePNG(t, halfW, pageH, 13)

	newTestReaderApp := func() (*app, *reader, chan func(), stitchKey) {
		postCh := make(chan func(), 16)
		cfg := &config{
			Reading:       "rtl",
			ReaderDouble:  true,
			ReaderOffset:  "off",
			ReaderStitch:  true,
			ReaderPreload: 3,
		}
		a := &app{
			cfg:  cfg,
			post: func(fn func()) { postCh <- fn },
		}
		pages := make([]page, 10)
		for i := range pages {
			data := other
			if i == 0 {
				data = s1
			} else if i == 1 {
				data = s2
			}
			pages[i] = page{
				step:   0,
				num:    i,
				data:   data,
				width:  halfW,
				aspect: float32(halfW) / float32(pageH),
				orig:   float32(halfW) / float32(pageH),
			}
		}
		r := &reader{
			cfg:     a.cfg,
			mode:    "rtl",
			twoUp:   true,
			preload: a.cfg.ReaderPreload,
			path:    []step{{id: 1}},
			pages:   pages,
			index:   0,
			pin:     []int{0, 1},
			look:    pageLook{bright: 100},
			seams: map[seamKey]seam.Result{
				{ch: 1, num: 0, rtl: true}: {Match: true, Score: 1},
			},
		}
		a.reader = r
		sk := stitchKey{ch: 1, num1: 0, num2: 1, rtl: true}
		return a, r, postCh, sk
	}

	waitPost := func(t *testing.T, postCh chan func()) func() {
		t.Helper()
		select {
		case fn := <-postCh:
			return fn
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for prepareStitchedSpreads callback")
			return nil
		}
	}

	t.Run("out_of_decode_window_inside_window_and_reenter", func(t *testing.T) {
		a, r, postCh, sk := newTestReaderApp()
		a.prepareStitchedSpreads()
		e := r.stitched[sk]
		if e == nil || !e.loading {
			t.Fatalf("expected stitched entry to be loading after dispatch, got %+v", e)
		}
		cb := waitPost(t, postCh)

		// Slide spread (0,1) out of decodeWindow() while keeping it inside window(), then trimBitmaps().
		r.index = 4
		r.pin = []int{4, 5}
		lo, hi := r.window()
		dlo, dhi := r.decodeWindow()
		if 1 < lo || 0 > hi {
			t.Fatalf("expected spread (0,1) inside window [%d,%d]", lo, hi)
		}
		if !(1 < dlo || 0 > dhi) {
			t.Fatalf("expected spread (0,1) outside decodeWindow [%d,%d]", dlo, dhi)
		}
		r.trimBitmaps()
		if r.stitched[sk] != e {
			t.Fatalf("expected trimBitmaps to retain in-window stitched entry %+v", sk)
		}

		// Flush the late callback: must drop the out-of-window bitmap and reset loading.
		cb()
		if e.loading {
			t.Errorf("e.loading remained true after out-of-decodeWindow callback")
		}
		if e.image != nil {
			t.Errorf("late callback wrote out-of-decodeWindow bitmap (%dx%d) back into r.stitched", e.w, e.h)
		}
		if a.inflight.Load() != 0 {
			t.Errorf("inflight = %d, want 0", a.inflight.Load())
		}

		// Returning to spread (0,1) must re-trigger stitching and load e.image normally.
		r.index = 0
		r.pin = []int{0, 1}
		a.prepareStitchedSpreads()
		if !e.loading {
			t.Fatalf("expected re-entering decodeWindow to restart stitching")
		}
		waitPost(t, postCh)()
		if e.loading {
			t.Errorf("e.loading remained true after in-window callback")
		}
		if e.image == nil || e.w != halfW*2 || e.h != pageH {
			t.Errorf("expected in-window stitched bitmap %dx%d, got image=%v (%dx%d)", halfW*2, pageH, e.image != nil, e.w, e.h)
		}
	})

	t.Run("stitching_disabled_before_callback", func(t *testing.T) {
		a, r, postCh, sk := newTestReaderApp()
		a.prepareStitchedSpreads()
		e := r.stitched[sk]
		cb := waitPost(t, postCh)

		r.cfg.ReaderStitch = false
		cb()
		if e.loading {
			t.Errorf("e.loading remained true after stitching disabled")
		}
		if e.image != nil {
			t.Errorf("late callback wrote bitmap after stitching disabled")
		}
		if _, ok := r.stitched[sk]; ok {
			t.Errorf("expected stale stitched entry to be deleted after stitching disabled")
		}
	})

	t.Run("direction_switched_before_callback", func(t *testing.T) {
		a, r, postCh, sk := newTestReaderApp()
		a.prepareStitchedSpreads()
		e := r.stitched[sk]
		cb := waitPost(t, postCh)

		r.mode = "ltr"
		cb()
		if e.loading {
			t.Errorf("e.loading remained true after direction switch")
		}
		if e.image != nil {
			t.Errorf("late callback wrote bitmap after direction switch")
		}
		if _, ok := r.stitched[sk]; ok {
			t.Errorf("expected stale stitched entry to be deleted after direction switch")
		}
	})

	t.Run("seam_unpaired_before_callback", func(t *testing.T) {
		a, r, postCh, sk := newTestReaderApp()
		a.prepareStitchedSpreads()
		e := r.stitched[sk]
		cb := waitPost(t, postCh)

		r.seams[seamKey{ch: 1, num: 0, rtl: true}] = seam.Result{Match: false}
		cb()
		if e.loading {
			t.Errorf("e.loading remained true after seam unpaired")
		}
		if e.image != nil {
			t.Errorf("late callback wrote bitmap after seam unpaired")
		}
		if _, ok := r.stitched[sk]; ok {
			t.Errorf("expected stale stitched entry to be deleted after seam unpaired")
		}
	})

	t.Run("look_changed_while_out_of_decode_window", func(t *testing.T) {
		a, r, postCh, sk := newTestReaderApp()
		a.prepareStitchedSpreads()
		e := r.stitched[sk]
		cb := waitPost(t, postCh)

		// Add another stitched spread inside the new decodeWindow() so an unnecessary
		// a.prepareStitchedSpreads() call from the out-of-window callback is observable.
		r.seams[seamKey{ch: 1, num: 6, rtl: true}] = seam.Result{Match: true, Score: 1}
		r.index = 4
		r.pin = []int{4, 5}
		r.trimBitmaps()
		r.look = pageLook{bright: 80}

		cb()
		if e.loading {
			t.Errorf("e.loading remained true when look changed out of decodeWindow")
		}
		if e.image != nil {
			t.Errorf("late callback wrote bitmap when look changed out of decodeWindow")
		}
		if a.inflight.Load() != 0 {
			t.Errorf("expected no redundant re-dispatch for out-of-window look change, inflight = %d", a.inflight.Load())
		}
		if len(postCh) != 0 {
			t.Errorf("expected no queued re-dispatch callback, got %d", len(postCh))
		}

		// Re-entering decodeWindow() must stitch (0,1) with the updated r.look.
		delete(r.seams, seamKey{ch: 1, num: 6, rtl: true})
		r.index = 0
		r.pin = []int{0, 1}
		a.prepareStitchedSpreads()
		waitPost(t, postCh)()
		if e.loading || e.image == nil || e.look != r.look {
			t.Errorf("re-entry after look change failed: loading=%v image=%v look=%+v want=%+v", e.loading, e.image != nil, e.look, r.look)
		}
	})
}

func TestReaderDockShowsStitchedIndicator(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.a.cacheRoot = t.TempDir()
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 6
	h.a.cfg.Reading = "rtl"
	h.a.cfg.ReaderDouble = true
	h.a.cfg.ReaderOffset = "on"
	h.a.cfg.ReaderStitch = true

	const halfW, pageH = 160, 240
	s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)
	h.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1
		case 3:
			return s2
		default:
			return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
		}
	}

	h.connect()
	h.openReader("虚构作品 1", "第 1 话")
	h.until("seam detected", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && r != nil && len(r.pages) == 6 && r.stitchedAt(2)
	})
	h.tt.Resize(1200, 700)
	revealDock(h)

	r := h.a.reader
	findStatus := func(wantPage string) ui.AccessInfo {
		t.Helper()
		n, ok := findDockAccessNode(h.tt.AccessAll(), func(a ui.AccessInfo) bool {
			return a.Role == ui.RoleStatus && strings.Contains(a.Name, wantPage)
		})
		if !ok {
			t.Fatalf("dockCounter status node containing %q not found", wantPage)
		}
		return n
	}
	findSeg := func(label string) ui.AccessInfo {
		t.Helper()
		n, ok := findDockAccessNode(h.tt.AccessAll(), func(a ui.AccessInfo) bool {
			return a.Role == ui.RoleButton && a.Name == label
		})
		if !ok {
			t.Fatalf("progress segment %q not found", label)
		}
		return n
	}

	// Unstitched initial spread [0]: no stitched indicator in dockCounter.
	before := findStatus("1 / 6")
	if strings.Contains(before.Name, zh.ReaderStitchJoined()) {
		t.Errorf("unstitched dockCounter Name=%q should not contain %q", before.Name, zh.ReaderStitchJoined())
	}
	if before.Description != "" {
		t.Errorf("unstitched dockCounter Description=%q, want empty", before.Description)
	}

	// Check segment descriptions while on page 0.
	if d := findSeg(zh.ReaderJumpToPage(1)).Description; d != "" {
		t.Errorf("unstitched segment 1 Description=%q, want empty", d)
	}
	if d := findSeg(zh.ReaderJumpToPage(3)).Description; d != zh.ReaderStitchJoined() {
		t.Errorf("stitched segment 3 Description=%q, want %q", d, zh.ReaderStitchJoined())
	}
	if d := findSeg(zh.ReaderJumpToPage(4)).Description; d != zh.ReaderStitchJoined() {
		t.Errorf("stitched segment 4 Description=%q, want %q", d, zh.ReaderStitchJoined())
	}

	// Navigate to stitched spread [2, 3].
	act(func() { h.a.show(2) })()
	h.until("stitched spread ready", func() bool {
		return slices.Equal(r.spread(), []int{2, 3}) && r.readyStitched([]int{2, 3}) != nil
	})
	h.tt.Frame()
	revealDock(h)

	after := findStatus("3-4 / 6")
	if !strings.Contains(after.Name, zh.ReaderStitchJoined()) {
		t.Errorf("stitched dockCounter Name=%q should contain %q", after.Name, zh.ReaderStitchJoined())
	}
	if !strings.Contains(after.Description, zh.ReaderStitchMerged(3, 4)) {
		t.Errorf("stitched dockCounter Description=%q should contain %q", after.Description, zh.ReaderStitchMerged(3, 4))
	}
	if !h.tt.HasText(zh.ReaderStitchJoined()) {
		t.Errorf("expected visible text %q in dock; texts=%q", zh.ReaderStitchJoined(), h.tt.Texts())
	}

	// Check pixel fusion across the 3 DIP gap between stitched segments 3 and 4 vs unstitched segments 1 and 2.
	checkGapFused := func(label string, pA, pB int) {
		t.Helper()
		bA, okA := h.tt.Find(zh.ReaderJumpToPage(pA))
		bB, okB := h.tt.Find(zh.ReaderJumpToPage(pB))
		if !okA || !okB {
			t.Fatalf("%s: segments %d/%d not found", label, pA, pB)
		}
		img := h.tt.Image()
		// Midpoint X between the two segments (works for both RTL and LTR).
		midX := int(math.Round(float64(bA.X+bA.W+bB.X) / 2.0))
		if bB.X < bA.X {
			midX = int(math.Round(float64(bB.X+bB.W+bA.X) / 2.0))
		}
		segMidX := int(math.Round(float64(bA.X + bA.W/2)))
		midY := int(math.Round(float64(bA.Y + bA.H/2)))
		colorDist := func(c1, c2 color.RGBA) int {
			dr := int(c1.R) - int(c2.R)
			dg := int(c1.G) - int(c2.G)
			db := int(c1.B) - int(c2.B)
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			return dr + dg + db
		}
		cSeg := color.RGBAModel.Convert(img.At(segMidX, midY)).(color.RGBA)
		cGap := color.RGBAModel.Convert(img.At(midX, midY)).(color.RGBA)
		if dist := colorDist(cSeg, cGap); dist > 12 {
			t.Errorf("%s: gap pixel at (%d,%d)=%v differs from segment pixel (%d,%d)=%v (dist=%d); stitched pair may not be fused",
				label, midX, midY, cGap, segMidX, midY, cSeg, dist)
		}
		// Unstitched gap between pages 1 and 2 must remain visibly distinct from page 3's fused bar.
		if p1, ok1 := h.tt.Find(zh.ReaderJumpToPage(1)); ok1 {
			if p2, ok2 := h.tt.Find(zh.ReaderJumpToPage(2)); ok2 {
				uMidX := int(math.Round(float64(p1.X+p1.W+p2.X) / 2.0))
				if p2.X < p1.X {
					uMidX = int(math.Round(float64(p2.X+p2.W+p1.X) / 2.0))
				}
				cUnstitchedGap := color.RGBAModel.Convert(img.At(uMidX, midY)).(color.RGBA)
				if colorDist(cGap, cUnstitchedGap) < 20 {
					t.Errorf("%s: stitched gap %v is not visually distinct from unstitched gap %v", label, cGap, cUnstitchedGap)
				}
			}
		}
	}
	checkGapFused("rtl", 3, 4)

	// Optional screenshot capture for visual inspection.
	if shotDir := os.Getenv("SUKIMI_STITCH_DOCK_SHOTS"); shotDir != "" {
		if err := os.MkdirAll(shotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		saveShot := func(name string) {
			f, err := os.Create(filepath.Join(shotDir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, h.tt.Image()); err != nil {
				t.Fatal(err)
			}
		}
		h.tt.SetDark(false)
		h.tt.Frame()
		revealDock(h)
		saveShot("rtl-light-1200")
		h.tt.SetDark(true)
		h.tt.Frame()
		revealDock(h)
		saveShot("rtl-dark-1200")
		h.tt.SetDark(false)
		h.tt.Resize(860, 480)
		h.tt.Frame()
		revealDock(h)
		saveShot("rtl-light-860")
		h.tt.SetLocale("en")
		h.tt.Frame()
		h.tt.MoveTo(ui.Point{X: 430, Y: h.a.reader.viewH - 5})
		h.tt.Advance(300 * time.Millisecond)
		saveShot("rtl-en-860")
		h.tt.SetLocale("zh-Hans")
		h.tt.Resize(1200, 700)
	}

	// Verify narrow window (860x480) and English locale render cleanly without losing the indicator.
	h.tt.Resize(860, 480)
	h.tt.SetLocale("en")
	h.tt.Frame()
	h.tt.MoveTo(ui.Point{X: 430, Y: 200})
	h.tt.Advance(barIdle + time.Second)
	h.tt.MoveTo(ui.Point{X: 430, Y: h.a.reader.viewH - 5})
	h.tt.Advance(300 * time.Millisecond)
	if !h.tt.HasText("Reader settings") || h.tt.HasText("Back") {
		t.Fatalf("only English dock should be shown; visible text: %q", h.tt.Texts())
	}
	en := findStatus("3-4 / 6")
	if !strings.Contains(en.Name, "Stitched") {
		t.Errorf("en dockCounter Name=%q should contain %q", en.Name, "Stitched")
	}
	if !h.tt.HasText("Stitched") {
		t.Errorf("expected visible text %q in English dock", "Stitched")
	}
	h.tt.SetLocale("zh-Hans")
	h.tt.Resize(1200, 700)

	// Switch to LTR with LTR-oriented split spread and verify gap fusion in LTR order as well.
	s1L, s2L := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, false)
	h.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1L
		case 3:
			return s2L
		default:
			return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
		}
	}
	act(func() {
		h.a.setMode("ltr")
		r.dropChapterSeams(r.stepOf(r.pages[0]).id)
		r.pages[2].data, r.pages[3].data = s1L, s2L
		r.pages[2].edges, r.pages[3].edges = nil, nil
		r.pages[2].reload++
		r.pages[3].reload++
		h.a.ensureWindowEdges()
	})()
	h.until("LTR seam detected", func() bool {
		return r.stitchedAt(2) && slices.Equal(r.spread(), []int{2, 3})
	})
	h.tt.Frame()
	revealDock(h)
	checkGapFused("ltr", 3, 4)

	// Slider mode (> segMax pages): dockCounter still announces stitched status.
	h2 := newHarness(t, "NONE", nil, "")
	h2.a.cacheRoot = t.TempDir()
	h2.fake.Mangas, h2.fake.Chapters, h2.fake.Pages = 1, 1, segMax+4
	h2.a.cfg.Reading = "rtl"
	h2.a.cfg.ReaderDouble = true
	h2.a.cfg.ReaderOffset = "on"
	h2.a.cfg.ReaderStitch = true
	h2.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1
		case 3:
			return s2
		default:
			return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
		}
	}
	h2.connect()
	h2.openReader("虚构作品 1", "第 1 话")
	h2.until("slider chapter seam detected", func() bool {
		r2 := h2.a.reader
		return h2.a.screen == screenReader && r2 != nil && len(r2.pages) == segMax+4 && r2.stitchedAt(2)
	})
	h2.tt.Resize(1200, 700)
	act(func() { h2.a.show(2) })()
	h2.until("slider stitched spread active", func() bool {
		return slices.Equal(h2.a.reader.spread(), []int{2, 3})
	})
	revealDock(h2)
	nSlider, ok := findDockAccessNode(h2.tt.AccessAll(), func(a ui.AccessInfo) bool {
		return a.Role == ui.RoleStatus && strings.Contains(a.Name, "3-4 /")
	})
	if !ok {
		t.Fatalf("slider-mode dockCounter status node not found")
	}
	if !strings.Contains(nSlider.Name, zh.ReaderStitchJoined()) {
		t.Errorf("slider-mode dockCounter Name=%q should contain %q", nSlider.Name, zh.ReaderStitchJoined())
	}
}

func TestReaderPreviewShowsStitchedSpread(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.a.cacheRoot = ""
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 1, 1, 6
	h.a.cfg.Reading = "rtl"
	h.a.cfg.ReaderDouble = true
	h.a.cfg.ReaderOffset = "on"
	h.a.cfg.ReaderStitch = true

	const halfW, pageH = 160, 240
	s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)
	h.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1
		case 3:
			return s2
		default:
			return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
		}
	}

	h.connect()
	h.openReader("虚构作品 1", "第 1 话")
	r := h.a.reader
	h.until("seam detected and window loaded", func() bool {
		r = h.a.reader
		if h.a.screen != screenReader || r == nil || len(r.pages) != 6 || !r.stitchedAt(2) {
			return false
		}
		for i := range r.pages {
			if r.pages[i].data == nil || r.pages[i].loading {
				return false
			}
		}
		return true
	})
	h.tt.Resize(1200, 700)
	h.tt.Frame()
	revealDock(h)

	en := locales.In("en")
	zhCap := joinDot(zh.ReaderPageRange(3, 4), zh.ReaderStitchJoined())
	enCap := joinDot(en.ReaderPageRange(3, 4), en.ReaderStitchJoined())

	// 1. RTL stitched pair: hovering either half yields the same wide thumbnail and stitched caption, with no fetches.
	beforeReq := h.fake.ImageRequests()
	h.tt.MoveTo(pointAtPage(h, 2))
	h.until("RTL stitched preview thumb from page 3", func() bool { return previewThumb(h, 2) != nil })
	rtlThumb := previewThumb(h, 2)
	if w, ht := rtlThumb.Size(); w <= ht {
		t.Fatalf("RTL stitched preview thumb should be landscape (spread), got %dx%d", w, ht)
	}
	if !h.tt.HasText(zhCap) {
		t.Errorf("expected stitched preview caption %q; texts=%q", zhCap, h.tt.Texts())
	}
	if slices.Contains(h.tt.Texts(), zh.ReaderPage(3)) || slices.Contains(h.tt.Texts(), zh.ReaderPage(4)) {
		t.Errorf("expected no single-page preview caption for stitched pair; texts=%q", h.tt.Texts())
	}

	h.tt.MoveTo(pointAtPage(h, 3))
	h.tt.Frame()
	if got := previewThumb(h, 3); got != rtlThumb {
		t.Fatalf("hovering second half of stitched pair should reuse identical thumbnail: got %p, want %p", got, rtlThumb)
	}
	if !h.tt.HasText(zhCap) {
		t.Errorf("expected stitched preview caption %q on page 4 hover; texts=%q", zhCap, h.tt.Texts())
	}
	if n := h.fake.ImageRequests() - beforeReq; n != 0 {
		t.Errorf("hovering stitched pair requested %d images, want 0", n)
	}

	// English locale caption.
	p2 := pointAtPage(h, 2)
	h.tt.SetLocale("en")
	h.tt.Frame()
	h.tt.MoveTo(ui.Point{X: 430, Y: h.a.reader.viewH - 5})
	h.tt.Advance(300 * time.Millisecond)
	h.tt.MoveTo(p2)
	h.tt.Frame()
	if !h.tt.HasText(enCap) {
		t.Errorf("expected English stitched preview caption %q; texts=%q", enCap, h.tt.Texts())
	}
	h.tt.SetLocale("zh-Hans")
	h.tt.Frame()
	revealDock(h)

	// Unstitched page 1 shows portrait thumbnail and single-page caption.
	h.tt.MoveTo(pointAtPage(h, 0))
	h.until("unstitched page 1 preview thumb", func() bool { return previewThumb(h, 0) != nil })
	if w, ht := previewThumb(h, 0).Size(); w >= ht {
		t.Errorf("unstitched page 1 preview thumb should be portrait, got %dx%d", w, ht)
	}
	if !slices.Contains(h.tt.Texts(), zh.ReaderPage(1)) {
		t.Errorf("expected single-page preview caption %q; texts=%q", zh.ReaderPage(1), h.tt.Texts())
	}

	// 2. LTR stitched pair: switching direction builds and caches a fresh spread thumbnail.
	s1L, s2L := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, false)
	h.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1L
		case 3:
			return s2L
		default:
			return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
		}
	}
	act(func() {
		h.a.setMode("ltr")
		r.dropChapterSeams(r.stepOf(r.pages[0]).id)
		r.pages[2].data, r.pages[3].data = s1L, s2L
		r.pages[2].edges, r.pages[3].edges = nil, nil
		r.pages[2].reload++
		r.pages[3].reload++
		h.a.ensureWindowEdges()
	})()
	h.until("LTR seam detected", func() bool { return r.stitchedAt(2) })
	h.tt.Frame()
	revealDock(h)
	h.tt.MoveTo(pointAtPage(h, 2))
	h.until("LTR stitched preview thumb", func() bool { return previewThumb(h, 2) != nil })
	ltrThumb := previewThumb(h, 2)
	if w, ht := ltrThumb.Size(); w <= ht {
		t.Fatalf("LTR stitched preview thumb should be landscape, got %dx%d", w, ht)
	}
	if ltrThumb == rtlThumb {
		t.Error("expected LTR stitched preview to build a distinct thumbnail from RTL")
	}
	if got := previewThumb(h, 3); got != ltrThumb {
		t.Errorf("hovering LTR second half should reuse identical thumbnail: got %p, want %p", got, ltrThumb)
	}
	if !h.tt.HasText(zhCap) {
		t.Errorf("expected LTR stitched preview caption %q; texts=%q", zhCap, h.tt.Texts())
	}

	// 3. Keyboard focus on stitched segment shows stitched caption and thumbnail.
	h.tt.MoveTo(ui.Point{X: 430, Y: 200})
	h.tt.Frame()
	for range 12 {
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		if h.tt.Focused(zh.ReaderJumpToPage(1)) {
			break
		}
	}
	if !h.tt.Focused(zh.ReaderJumpToPage(1)) {
		t.Fatalf("Tab did not focus %q", zh.ReaderJumpToPage(1))
	}
	for range 2 {
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
	}
	if !h.tt.Focused(zh.ReaderJumpToPage(3)) {
		t.Fatalf("ArrowRight did not focus %q", zh.ReaderJumpToPage(3))
	}
	if !h.tt.HasText(zhCap) {
		t.Errorf("keyboard focus on stitched segment: expected caption %q; texts=%q", zhCap, h.tt.Texts())
	}
	if previewThumb(h, 2) == nil {
		t.Error("keyboard focus on stitched segment: expected cached thumbnail")
	}

	// 4. Disabling ReaderStitch reverts preview to single-page portrait thumbnail and caption.
	act(func() {
		r.cfg.ReaderStitch = false
		h.a.syncReaderStitch()
	})()
	h.tt.Frame()
	h.tt.MoveTo(pointAtPage(h, 2))
	h.until("single-page preview thumb after stitch off", func() bool { return previewThumb(h, 2) != nil })
	if w, ht := previewThumb(h, 2).Size(); w >= ht {
		t.Errorf("after disabling stitch, page 3 preview thumb should be portrait, got %dx%d", w, ht)
	}
	if !slices.Contains(h.tt.Texts(), zh.ReaderPage(3)) {
		t.Errorf("after disabling stitch, expected caption %q; texts=%q", zh.ReaderPage(3), h.tt.Texts())
	}

	// 5. Missing local bytes for one half: no network fetch, no thumbnail, stitched caption still shown.
	h2 := newHarness(t, "NONE", nil, "")
	h2.a.cacheRoot = ""
	h2.fake.Mangas, h2.fake.Chapters, h2.fake.Pages = 1, 1, 6
	h2.a.cfg.Reading = "rtl"
	h2.a.cfg.ReaderDouble = true
	h2.a.cfg.ReaderOffset = "on"
	h2.a.cfg.ReaderStitch = true
	h2.fake.PageImage = func(_, n int) []byte {
		switch n {
		case 2:
			return s1
		case 3:
			return s2
		default:
			return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
		}
	}
	h2.connect()
	h2.openReader("虚构作品 1", "第 1 话")
	var r2 *reader
	h2.until("second harness seam detected and preload finished", func() bool {
		r2 = h2.a.reader
		if h2.a.screen != screenReader || r2 == nil || len(r2.pages) != 6 || !r2.stitchedAt(2) {
			return false
		}
		lo, hi := r2.window()
		for i := max(0, lo); i <= min(hi, len(r2.pages)-1); i++ {
			if r2.pages[i].data == nil || r2.pages[i].loading {
				return false
			}
		}
		return true
	})
	h2.tt.Resize(1200, 700)
	act(func() {
		r2.pages[3].data = nil
		r2.preview.thumbs = nil
		r2.preview.recent = nil
	})()
	beforeMissingReq := h2.fake.ImageRequests()
	revealDock(h2)
	h2.tt.MoveTo(pointAtPage(h2, 2))
	h2.tt.Frame()
	h2.until("missing-half preview attempt finished", func() bool { return !r2.preview.busy })
	h2.tt.Advance(200 * time.Millisecond)
	if n := h2.fake.ImageRequests() - beforeMissingReq; n != 0 {
		t.Errorf("preview with missing half requested %d images, want 0", n)
	}
	if previewThumb(h2, 2) != nil {
		t.Error("expected nil thumbnail when one stitched half is missing locally")
	}
	if !h2.tt.HasText(zhCap) {
		t.Errorf("expected stitched caption %q even without local thumbnail; texts=%q", zhCap, h2.tt.Texts())
	}
}
