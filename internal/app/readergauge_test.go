package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func (h *harness) wantGauge(when, text string, limit bool) {
	h.t.Helper()
	if !h.tt.HasText(text) || h.a.reader.gauge.limit != limit {
		h.t.Fatalf("%s: want %q with limit %v, got limit %v and %q", when, text, limit, h.a.reader.gauge.limit, h.tt.Texts())
	}
}

func TestGaugeFollowsPagedZoom(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.tt.Pinch(swipeAt, 1)
	if r.gauge.on {
		t.Fatal("a pinch that changed nothing showed the zoom")
	}
	h.tt.Pinch(swipeAt, 1.5)
	h.wantGauge("after a pinch", zh.ReaderZoomPercent(150), false)
	h.tt.Pinch(swipeAt, 10)
	h.wantGauge("up to the limit", zh.ReaderZoomPercent(500), false)
	h.tt.Advance(gaugeStay / 2)
	h.tt.Pinch(swipeAt, 1.5)
	h.wantGauge("past the limit", zh.ReaderZoomPercent(500), true)
	h.tt.Advance(gaugeStay * 3 / 4)
	h.wantGauge("each step restarts the timer", zh.ReaderZoomPercent(500), true)
	h.tt.Advance(gaugeStay)
	if h.tt.HasText(zh.ReaderZoomPercent(500)) {
		t.Fatal("the zoom stayed after the pinch")
	}
	h.tt.Wheel(swipeAt, 0, 40, false, zoomMods())
	if !r.gauge.on {
		t.Error("the modifier wheel did not show the zoom")
	}
	h.tt.Advance(2 * gaugeStay)
	h.tt.Wheel(swipeAt, 0, 40, false, 0)
	if r.gauge.on {
		t.Error("a plain wheel showed the zoom")
	}
}

func TestGaugeFollowsStripWidth(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.Pinch(swipeAt, 1.2)
	h.wantGauge("after a pinch", zh.ReaderWidthPercent(60), false)
	h.tt.Pinch(swipeAt, 5)
	h.tt.Pinch(swipeAt, 1.2)
	h.wantGauge("past the widest", zh.ReaderWidthPercent(100), true)
	h.tt.Advance(2 * gaugeStay)
	if h.tt.HasText(zh.ReaderWidthPercent(100)) {
		t.Fatal("the width stayed after the pinch")
	}
}

// Each separate push against the limit bumps the readout once; one long pinch does not keep it shaking.
func TestGaugeBumpsOncePerPush(t *testing.T) {
	h, _ := swipeReader(t, "ltr")
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	width := func() float32 {
		t.Helper()
		b, ok := h.tt.Find(zh.ReaderZoomPercent(500))
		if !ok {
			t.Fatalf("the zoom is not shown: %q", h.tt.Texts())
		}
		return b.W
	}
	h.tt.Pinch(swipeAt, 10)
	h.tt.Advance(gaugeStay / 2)
	rest := width()
	push := func(when string, bumps bool) {
		t.Helper()
		h.tt.Pinch(swipeAt, 1.2)
		h.tt.Advance(80 * time.Millisecond)
		if got := width() > rest*1.03; got != bumps {
			t.Errorf("%s: bumped %v, want %v (width %v, at rest %v)", when, got, bumps, width(), rest)
		}
	}
	push("reaching the limit", true)
	for range 4 {
		h.tt.Advance(20 * time.Millisecond)
		h.tt.Pinch(swipeAt, 1.2)
	}
	h.tt.Advance(100 * time.Millisecond)
	push("still pinching", false)
	h.tt.Advance(gaugeRetry + 100*time.Millisecond)
	push("trying again", true)
	h.tt.Advance(3 * gaugeStay)
	push("after the readout left", true)
}

// The readout and app-wide notices share the bottom center, and notices draw above the reader.
func TestGaugeStaysClearOfNotices(t *testing.T) {
	h, _ := swipeReader(t, "ltr")
	const first, second = "虚构通知甲", "虚构通知乙"
	bounds := func(text string) ui.Rect {
		t.Helper()
		n, ok := h.tt.Find(text)
		if !ok {
			t.Fatalf("%q is not shown: %q", text, h.tt.Texts())
		}
		return n
	}
	clear := func(when string, notices ...string) {
		t.Helper()
		g := bounds(zh.ReaderZoomPercent(150))
		for _, n := range notices {
			if b := bounds(n); b.Y+b.H > g.Y+g.H/2-gaugeH/2 { // g is the text inside the readout's pill.
				t.Errorf("%s: notice %q at %v covers the zoom at %v", when, n, b, g)
			}
		}
	}
	h.a.sayFor(first, time.Minute)
	h.a.sayFor(second, time.Minute)
	h.tt.Advance(time.Second)
	h.tt.Pinch(swipeAt, 1.5)
	h.tt.Advance(gaugeStay * 3 / 4)
	clear("zooming under notices", first, second)
	h.tt.Advance(gaugeStay + time.Second)
	const high = 700 // The harness window.
	if b, want := bounds(second), high-max(h.a.bottomFloor(), 8)-12; b.Y+b.H != want {
		t.Errorf("after the zoom the notice ends at %v, want %v", b.Y+b.H, want)
	}
}

// SUKIMI_GAUGE_VIDEO names a directory to record pinching in to the limit and back out. It needs ffmpeg.
func TestGaugeVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_GAUGE_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_GAUGE_VIDEO to record the zoom readout")
	}
	useGlassStyle(t, glassRegular)
	fullGlass(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	work := "虚构作品 2"
	if useDemoData(h.fake, os.Getenv("SUKIMI_DEMO_DATA")) == nil {
		work = "超时空打工姬！"
	}
	h.a.cfg.Reading = "ltr"
	h.tt.Resize(900, 640)
	h.connect()
	h.openReader(work, "第 2 话")
	h.until("page image", func() bool {
		r := h.a.reader
		return r != nil && len(r.pages) > 0 && r.pages[r.index].image != nil
	})
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Advance(4 * time.Second)
	at := ui.Point{X: 450, Y: 300}
	frames, n := t.TempDir(), 0
	shoot := func(count int, scale float32) {
		for range count {
			if scale != 0 {
				h.tt.Pinch(at, scale)
			} else {
				h.tt.Frame()
			}
			h.tt.Frame() // Two 16 ms steps for each video frame.
			writePNG(t, filepath.Join(frames, fmt.Sprintf("%04d.png", n)), h.tt.Image())
			n++
		}
	}
	shoot(8, 0)
	shoot(22, 1.08)
	shoot(16, 0)
	shoot(22, 0.92)
	shoot(45, 0)
	out, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "31.25", "-i", filepath.Join(frames, "%04d.png"),
		"-c:v", "libx264", "-crf", "16", "-pix_fmt", "yuv420p", filepath.Join(dir, "zoom-readout.mp4")).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
}
