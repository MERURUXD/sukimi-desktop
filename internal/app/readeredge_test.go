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

// lastPageWithoutNext rests on the first chapter's last page as if the next chapter had not been prefetched.
func lastPageWithoutNext(t *testing.T, mode string) (*harness, *reader) {
	t.Helper()
	h, r := swipeReader(t, mode)
	act(func() { h.a.show(2) })()
	h.until("next chapter prefetched", func() bool { return len(r.path) > 1 && len(r.fetching) == 0 })
	act(func() { r.path, r.pages = r.path[:1], r.pages[:3] })()
	h.tt.Advance(swipeSettle)
	if r.index != 2 || !r.seesEnd() {
		t.Fatalf("not resting on the last page: %d", r.index)
	}
	return h, r
}

// edgeNames counts the chapter's name, which other parts of the page can show too.
func (h *harness) edgeNames(name string) (n int) {
	for _, s := range h.tt.Texts() {
		if s == name {
			n++
		}
	}
	return n
}

func (h *harness) wantEdge(when string, armed bool, texts ...string) {
	h.t.Helper()
	e, ok := h.a.reader.edgeHintNow()
	if !ok || h.a.reader.edgeArmed(e) != armed {
		h.t.Fatalf("%s: hint %v armed %v, want armed %v", when, ok, h.a.reader.edgeArmed(e), armed)
	}
	for _, s := range texts {
		if !h.tt.HasText(s) {
			h.t.Fatalf("%s: %q is not shown: %q", when, s, h.tt.Texts())
		}
	}
}

func TestEdgeHintNamesNextChapter(t *testing.T) {
	for mode, dir := range map[string]float32{"ltr": 1, "rtl": -1} {
		t.Run(mode, func(t *testing.T) {
			h, r := lastPageWithoutNext(t, mode)
			before := h.edgeNames("第 2 话")
			h.fingers(100*dir, 0, 5)
			h.wantEdge(mode+" partway", false, "第 2 话")
			if h.edgeNames("第 2 话") <= before {
				t.Fatal("the hint is not shown")
			}
			h.fingers(r.stride(false)*swipeCommit*dir, 0, 5)
			h.wantEdge(mode+" far enough", true)
			h.fingers(-150*dir, 0, 5)
			h.wantEdge(mode+" returned", false)
			h.tt.Advance(swipeSample * 2)
			h.lift()
			h.tt.Advance(time.Second)
			if h.edgeNames("第 2 话") > before || r.here().id != r.path[0].id {
				t.Errorf("%s: the hint stayed or the chapter changed after returning", mode)
			}
		})
	}
}

// With auto-advance off the first swipe only offers to continue, so the hint must not promise more. The second one goes on.
func TestEdgeHintWithoutAutoNext(t *testing.T) {
	h, r := lastPageWithoutNext(t, "ltr")
	act(func() { h.a.cfg.ReaderAutoNext, r.cfg.ReaderAutoNext = "off", "off" })()
	h.fingers(r.stride(false)*0.5, 0, 5)
	h.wantEdge("first swipe", false, "第 2 话")
	h.lift()
	h.tt.Advance(time.Second)
	if r.cross.kind != crossHeld {
		t.Fatalf("the swipe did not offer to continue: %v", r.cross.kind)
	}
	h.fingers(r.stride(false)*0.5, 0, 5)
	h.wantEdge("second swipe", true)
	h.end(ui.ScrollCanceled)
}

func TestEdgeHintAtFirstPage(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(-r.stride(false)*0.5, 0, 5)
	h.wantEdge("before the first chapter", false, zh.ReaderFirstChapter())
	h.lift()
	h.tt.Advance(time.Second)
	if h.tt.HasText(zh.ReaderFirstChapter()) {
		t.Error("the hint stayed after letting go")
	}
	h.fingers(100, 0, 5)
	if _, ok := r.edgeHintNow(); ok {
		t.Error("a hint covers the neighboring page")
	}
	h.lift()
}

func TestEdgeHintNamesPreviousChapter(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 2 话")
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	r := h.a.reader
	h.until("page image", func() bool { return r.pages[r.index].image != nil })
	act(func() { h.a.show(0) })()
	h.fingers(-r.stride(false)*0.5, 0, 5)
	h.wantEdge("before this chapter", true, "第 1 话")
	h.end(ui.ScrollCanceled)
}

func TestEdgeHintVertical(t *testing.T) {
	h, r := lastPageWithoutNext(t, "ltr")
	act(func() { h.a.setSwipeVertical(true) })()
	h.fingers(0, r.stride(true)*0.6, 5)
	if e, ok := r.edgeHintNow(); !ok || !e.vertical || e.side != -1 {
		t.Fatalf("no hint below the last page: %+v", e)
	}
	h.wantEdge("below the last page", true, "第 2 话")
	h.end(ui.ScrollCanceled)
	h.tt.Advance(time.Second)
}

// SUKIMI_EDGE_VIDEO names a directory to record a swipe past the first page and past the last one. It needs ffmpeg.
func TestEdgeHintVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_EDGE_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_EDGE_VIDEO to record the chapter edge hint")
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
	h.openReader(work, "第 1 话")
	h.until("page image", func() bool {
		r := h.a.reader
		return r != nil && len(r.pages) > 0 && r.pages[r.index].image != nil
	})
	r := h.a.reader
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	act(func() { r.resume.kind = resumeNone; h.a.show(0) })()
	h.tt.Advance(4 * time.Second)
	frames, n := t.TempDir(), 0
	shoot := func(count int, dx float32) {
		for range count {
			if dx != 0 {
				h.fingers(dx, 0, 2) // Two 16 ms steps for each video frame.
			} else {
				h.tt.Frame()
				h.tt.Frame()
			}
			writePNG(t, filepath.Join(frames, fmt.Sprintf("%04d.png", n)), h.tt.Image())
			n++
		}
	}
	shoot(6, 0)
	shoot(14, -26)
	shoot(8, 0)
	h.end(ui.ScrollCanceled)
	shoot(16, 0)
	last := len(r.pages) - 1
	for i, p := range r.pages {
		if p.step != r.pages[0].step {
			last = i - 1
			break
		}
	}
	act(func() { h.a.show(last) })()
	h.until("last page image", func() bool { return r.pages[last].image != nil && len(r.path) > 1 })
	act(func() { r.path, r.pages = r.path[:1], r.pages[:last+1] })()
	h.tt.Advance(4 * time.Second)
	shoot(6, 0)
	shoot(14, 26)
	shoot(10, 0)
	h.lift()
	h.until("next chapter", func() bool { return r.here().id != r.path[0].id })
	shoot(30, 0)
	out, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "31.25", "-i", filepath.Join(frames, "%04d.png"),
		"-c:v", "libx264", "-crf", "16", "-pix_fmt", "yuv420p", filepath.Join(dir, "chapter-edge.mp4")).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
}
