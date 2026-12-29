package app

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// noticeSpan measures what differs from the plain background: the capsule's left edge and width.
func noticeSpan(img *image.RGBA) (left, width int) {
	bg := img.RGBAAt(0, 0)
	lo, hi := img.Bounds().Dx(), -1
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			if colorGap(bg, img.RGBAAt(x, y)) > 12 {
				lo, hi = min(lo, x), max(hi, x)
			}
		}
	}
	return lo, max(0, hi-lo+1)
}

// A notice replacing another resizes one capsule instead of cutting to the new size or closing and reopening,
// whichever kind of notice either is.
func TestReaderNoticeReplacementResizes(t *testing.T) {
	short := func(a *app) { a.cross(crossing{kind: crossLoading, list: true}) }
	long := func(a *app) { a.cross(crossing{kind: crossUnsure}) }
	stitch := func(a *app) {
		a.reader.cross = crossing{}
		a.showStitchToast(stitchToastSoloBefore, 3, 4)
	}
	for _, c := range []struct {
		name     string
		from, to func(*app)
	}{
		{"grow", short, long},
		{"shrink", long, short},
		{"other kind", short, stitch},
	} {
		t.Run(c.name, func(t *testing.T) {
			resetEpoch()
			a := &app{screen: screenReader, reader: &reader{mode: "ltr"}}
			tt := ui.NewTester(func() {
				a.readerNotice(func() bool { return false }, ui.NewSignal(float32(barH)))
			}, 900, 120)
			defer tt.Close()
			setPrefs(tt, ui.Preferences{TextScale: 1})
			act(func() { c.from(a) })()
			tt.Advance(1200 * time.Millisecond)
			_, before := noticeSpan(tt.Image())
			act(func() { c.to(a) })()
			var widths []int
			for range 50 {
				tt.Frame()
				_, w := noticeSpan(tt.Image())
				widths = append(widths, w)
			}
			after := widths[len(widths)-1]
			if d := after - before; d > -30 && d < 30 {
				t.Fatalf("the two notices are too alike to tell: %d and %d wide", before, after)
			}
			lo, hi := min(before, after), max(before, after)
			between := 0
			for _, w := range widths {
				if w < lo-3 || w > hi+3 {
					t.Fatalf("the capsule left the range %d to %d while changing: %v", lo, hi, widths)
				}
				if w > lo+6 && w < hi-6 {
					between++
				}
			}
			if between < 4 {
				t.Errorf("the capsule cut from %d to %d: %v", before, after, widths)
			}
		})
	}
}

// heldNotice stops at the last page of Chapter 1 with Continue Reading offered and the controls hidden.
func heldNotice(t *testing.T) (h *harness, label string) {
	t.Helper()
	h = readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.a.cfg.ReaderAutoNext = "off"
	label = zh.ReaderCrossContinue("第 2 话")
	h.pageDown(3)
	h.until("continue reading offered", func() bool { return h.tt.HasText(label) })
	h.tt.MoveTo(ui.Point{X: 3, Y: 400})
	h.tt.Advance(barIdle + time.Second)
	return h, label
}

func (h *harness) noticeY(t *testing.T, label string) float32 {
	t.Helper()
	b, ok := h.tt.Find(label)
	if !ok {
		t.Fatalf("no notice %q; UI: %q", label, h.tt.Texts())
	}
	return b.Y
}

// With room beside Back the notice stays put as the top controls appear, and its button works there.
func TestReaderNoticeStaysBesideTopControls(t *testing.T) {
	h, label := heldNotice(t)
	hidden := h.noticeY(t, label)
	h.tt.MoveTo(ui.Point{X: 5, Y: 5})
	h.tt.Advance(time.Second)
	if !h.hasNamed(zh.ReaderBack()) {
		t.Fatal("the top controls did not appear")
	}
	if y := h.noticeY(t, label); y != hidden {
		t.Errorf("the notice moved from y=%v to y=%v with nothing in its way", hidden, y)
	}
	h.click(label)
	h.until("continued from beside the top controls", func() bool { return h.reading("第 2 话", 1) })
}

// A message beside Back that reaches the notice moves it below the controls, and it returns once clear.
func TestReaderNoticeYieldsToWideTopControls(t *testing.T) {
	h, label := heldNotice(t)
	hidden := h.noticeY(t, label)
	act(func() {
		h.a.reader.notice = func(locales.Messages) string { return strings.Repeat("虚构提示", 20) }
	})()
	h.tt.MoveTo(ui.Point{X: 5, Y: 5})
	h.tt.Advance(time.Second)
	if y := h.noticeY(t, label); y < hidden+barH/2 {
		t.Errorf("the notice stayed at y=%v, under the wide top controls", y)
	}
	act(func() { h.a.reader.notice = nil })()
	h.tt.Advance(time.Second)
	if y := h.noticeY(t, label); y != hidden {
		t.Errorf("the notice is at y=%v after the message went, want %v", y, hidden)
	}
}
