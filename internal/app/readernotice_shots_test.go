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

// SUKIMI_READER_NOTICE_MEDIA names a directory for screenshots of a notice beside the top controls and a recording of
// notices replacing one another. It needs ffmpeg, and uses only state shared with older versions, so it also exports a baseline.
func TestReaderNoticeMedia(t *testing.T) {
	dir := os.Getenv("SUKIMI_READER_NOTICE_MEDIA")
	if dir == "" {
		t.Skip("set SUKIMI_READER_NOTICE_MEDIA to record the reader's notices")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	useGlassStyle(t, glassRegular)
	fullGlass(t)
	h := dockDemo(t)
	r := h.a.reader
	h.tt.Resize(900, 480)
	act(func() { h.a.setWorkMode("ltr"); h.a.show(len(r.pages) - 1) })()
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	rest := ui.Point{X: 3, Y: 240}
	h.tt.MoveTo(rest)
	from := r.here()
	h.until("last page", func() bool { return r.pages[r.index].image != nil })
	h.settle()
	turn := func(n int) { act(func() { h.a.turn(n) })() }
	turn(1)
	h.until("next chapter", func() bool { return r.here() != from && r.pages[r.index].image != nil })
	turn(-1)
	h.until("back", func() bool { return r.here() == from })
	h.settle()
	h.tt.Advance(barIdle + crossStay)

	frames, n := t.TempDir(), 0
	shoot := func(d time.Duration) {
		for range int(d / (32 * time.Millisecond)) {
			h.tt.Frame()
			h.tt.Frame() // Two 16 ms steps for each video frame.
			writePNG(t, filepath.Join(frames, fmt.Sprintf("%04d.png", n)), h.tt.Image())
			n++
		}
	}
	shoot(200 * time.Millisecond)
	turn(1)
	shoot(1100 * time.Millisecond)
	writePNG(t, filepath.Join(dir, "controls-hidden.png"), h.tt.Image())
	turn(-1)
	shoot(900 * time.Millisecond)
	turn(1)
	shoot(900 * time.Millisecond)
	h.tt.MoveTo(ui.Point{X: 5, Y: 5})
	shoot(700 * time.Millisecond)
	writePNG(t, filepath.Join(dir, "controls-shown.png"), h.tt.Image())
	turn(-1)
	shoot(900 * time.Millisecond)
	turn(1)
	shoot(3 * time.Second)
	out, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "31.25", "-i", filepath.Join(frames, "%04d.png"),
		"-c:v", "libx264", "-crf", "16", "-pix_fmt", "yuv420p", filepath.Join(dir, "reader-notice.mp4")).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
}
