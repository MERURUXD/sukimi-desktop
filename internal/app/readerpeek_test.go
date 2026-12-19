package app

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Holding the eye button in the reader settings panel hides only the panel: the page underneath shows,
// the tab, values and open state stay, and releasing over the page does not turn it.
func TestReaderSettingsPeekRevealsPageWithoutClosing(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("first page loaded", func() bool { return h.a.reader.pages[0].image != nil })
	r := h.a.reader

	h.click(zh.ReaderSettings())
	h.until("settings panel open", func() bool { return r.pop == popSettings && r.setMotion.phase == popOpen })
	panelTab(h, zh.ReaderTabPicture())
	panelClick(h, zh.ReaderAutoCrop())
	h.until("auto crop on", func() bool { return h.a.rc().ReaderCrop })
	h.settle()
	index, tab := r.index, h.a.readerTab

	row, ok := h.tt.Find(zh.ReaderAutoCrop())
	if !ok {
		t.Fatalf("Auto crop row missing; visible text %q", h.tt.Texts())
	}
	probe := ui.Point{X: row.X + 40, Y: row.Y + row.H/2}
	opened := h.tt.Image()

	btn, ok := h.tt.Find(zh.ReaderPeekPage())
	if !ok {
		t.Fatalf("Peek button missing; visible text %q", h.tt.Texts())
	}
	at := ui.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2}
	h.tt.Press(at, 0)
	h.settle()
	if !r.peek || r.pop != popSettings {
		t.Fatalf("Holding the peek button should keep the panel open and peeking: peek=%v pop=%v", r.peek, r.pop)
	}
	peeking := h.tt.Image()

	// Release over the page's turn area: the press stays with the button, so the page must not turn.
	h.tt.Release(ui.Point{X: 40, Y: probe.Y})
	h.settle()
	if r.peek || r.pop != popSettings || h.a.readerTab != tab || r.index != index || !h.a.rc().ReaderCrop {
		t.Fatalf("Releasing should restore the same panel: peek=%v pop=%v tab=%d/%d index=%d/%d crop=%v",
			r.peek, r.pop, h.a.readerTab, tab, r.index, index, h.a.rc().ReaderCrop)
	}
	restored := h.tt.Image()

	// Space held on the focused button peeks too.
	if err := h.tt.Focus(zh.ReaderPeekPage()); err != nil {
		t.Fatal(err)
	}
	h.tt.KeyPress(0, ui.KeySpace)
	h.tt.Frame()
	if !r.peek {
		t.Fatal("Holding Space on the peek button should peek")
	}
	h.tt.KeyRelease(0, ui.KeySpace)
	h.tt.Frame()
	if r.peek || r.pop != popSettings || r.index != index {
		t.Fatalf("Releasing Space should end the peek in place: peek=%v pop=%v index=%d/%d", r.peek, r.pop, r.index, index)
	}

	// Escape while holding closes the panel and clears the peek, so the next open is not hidden.
	h.tt.Press(at, 0)
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.until("panel closed", func() bool { return r.pop == popNone && r.setMotion.closed() })
	h.tt.Release(at)
	h.settle()
	if r.peek {
		t.Fatal("Closing the panel during a peek left peek set")
	}
	if r.index != index {
		t.Fatalf("Page turned while peeking or closing: index %d, want %d", r.index, index)
	}
	closed := h.tt.Image()

	s := h.a.scale
	px := func(img *image.RGBA) [3]int {
		c := img.RGBAAt(int(probe.X*s), int(probe.Y*s))
		return [3]int{int(c.R), int(c.G), int(c.B)}
	}
	diff := func(a, b [3]int) int {
		d := 0
		for i := range a {
			d = max(d, a[i]-b[i], b[i]-a[i])
		}
		return d
	}
	if d := diff(px(opened), px(closed)); d < 8 {
		t.Fatalf("Probe point should be covered by the panel when open (difference %d)", d)
	}
	if d := diff(px(peeking), px(closed)); d > 3 {
		t.Errorf("While peeking the probe point should show the page: peek %v, page %v", px(peeking), px(closed))
	}
	if d := diff(px(restored), px(opened)); d > 3 {
		t.Errorf("After release the panel should look as before: restored %v, opened %v", px(restored), px(opened))
	}
}

// SUKIMI_PEEK_VIDEO names a directory to record holding the settings panel's peek button and letting go, single and double page.
// TestHomeSheetPeekVideo records the widget editor's into the same directory.
func TestReaderSettingsPeekVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_PEEK_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_PEEK_VIDEO to record the reader settings peek video")
	}
	for _, double := range []bool{false, true} {
		name := map[bool]string{false: "single", true: "double"}[double]
		t.Run(name, func(t *testing.T) {
			h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
			h.tt.Resize(1280, 800)
			h.until("first page loaded", func() bool { return h.a.reader.pages[0].image != nil })
			if double {
				h.post(act(func() { h.a.setDouble(true) }))
				h.until("double page", func() bool { return h.a.reader.twoUp })
			}
			h.click(zh.ReaderSettings())
			h.until("settings panel open", func() bool { return h.a.reader.setMotion.phase == popOpen })
			panelTab(h, zh.ReaderTabPicture())
			panelClick(h, zh.ReaderAutoCrop())
			h.settle()
			btn, ok := h.tt.Find(zh.ReaderPeekPage())
			if !ok {
				t.Fatal("peek button missing")
			}
			at := ui.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2}
			h.tt.MoveTo(at)
			h.settle()
			recordPeek(t, h, at, filepath.Join(dir, "reader-peek-"+name+".mp4"))
		})
	}
}

// recordPeek records holding and releasing the peek button at twice at 60 fps and encodes the frames to out with ffmpeg.
func recordPeek(t *testing.T, h *harness, at ui.Point, out string) {
	t.Helper()
	frames := filepath.Join(t.TempDir(), "frames")
	if err := os.MkdirAll(frames, 0o755); err != nil {
		t.Fatal(err)
	}
	const fps = 60
	n := 0
	record := func(d time.Duration) {
		for range int(d * fps / time.Second) {
			f, err := os.Create(filepath.Join(frames, fmt.Sprintf("%04d.png", n)))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, h.tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
			n++
			h.drain("frame", func() bool { return true })
			h.tt.Advance(time.Second / fps)
		}
	}
	record(700 * time.Millisecond)
	for range 2 {
		h.tt.Press(at, 0)
		record(1200 * time.Millisecond)
		h.tt.Release(at)
		record(900 * time.Millisecond)
	}
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", fmt.Sprint(fps),
		"-i", filepath.Join(frames, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "18", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, b)
	}
}
