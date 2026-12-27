package app

import (
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Export 60 fps videos of opening and closing the reader, in full and turned back on the way. Fictional data only:
//
//	SUKIMI_READER_VIDEO=/tmp/reader go run ./internal/tools/record -run '^TestReaderMotionVideo$'
func TestReaderMotionVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_READER_VIDEO")
	if dir == "" {
		t.Skip("run only when exporting reader motion videos")
	}
	details := func(entry string) func(t *testing.T) (*harness, func()) {
		return func(t *testing.T) (*harness, func()) {
			h := motionHarness(t)
			return h, func() { h.click(entry) }
		}
	}
	row := details(zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	hero := details(zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 3 话"))
	home := func(t *testing.T) (*harness, func()) {
		h := homeHarness(t)
		h.fake.Chapters, h.fake.Pages = 3, 3
		h.onlyShelves()
		h.connect()
		h.until("Home", h.homeLoaded)
		h.settle()
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		return h, func() {
			r, _ := h.a.homePage.current()
			act(func() { h.a.homeContinue(h.a.homePage, r) })()
		}
	}
	bookmark := func(t *testing.T) (*harness, func()) {
		b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
		b.openBookmarks()
		b.motionOn()
		return b.harness, func() {
			b.click(b.label("雾港灯塔", 4, 7))
			b.tt.Advance(flightDuration + 200*time.Millisecond)
			b.click(zh.GalleryReadHere())
		}
	}
	for _, c := range []struct {
		name  string
		setup func(t *testing.T) (*harness, func())
		dark  bool
	}{
		{"row-dark", row, true}, {"row-light", row, false}, {"hero-dark", hero, true}, {"hero-light", hero, false},
		{"home-dark", home, true}, {"home-light", home, false}, {"bookmark-dark", bookmark, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, enter := c.setup(t)
			h.tt.SetDark(c.dark)
			h.tt.Advance(time.Second)
			frames := filepath.Join(dir, "frames-"+c.name)
			if err := os.MkdirAll(frames, 0o755); err != nil {
				t.Fatal(err)
			}
			n := 0
			rec := func(count int) {
				for range count {
					f, err := os.Create(filepath.Join(frames, fmt.Sprintf("%04d.png", n)))
					if err != nil {
						t.Fatal(err)
					}
					if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, h.tt.Image()); err != nil {
						t.Fatal(err)
					}
					f.Close()
					n++
					h.tt.Advance(time.Second / 60)
				}
			}
			open := func() {
				enter()
				h.expanding()
				h.until("first page image", func() bool { return h.a.reader.pages[h.a.reader.index].image != nil })
			}
			shut := func() { h.tt.Key(0, ui.KeyEscape) }
			for _, held := range []int{70, 9} { // in full, then closed on the way in
				rec(12)
				open()
				t.Logf("open at frame %d", n)
				rec(held)
				shut()
				t.Logf("close at frame %d", n)
				rec(45)
			}
			// Opened again on the way out.
			open()
			rec(60)
			shut()
			rec(10)
			t.Logf("reopen at frame %d", n)
			open()
			rec(60)
			out := filepath.Join(dir, c.name+".mp4")
			if b, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "60",
				"-i", filepath.Join(frames, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p",
				"-vf", "pad=ceil(iw/2)*2:ceil(ih/2)*2", "-crf", "18", out).CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg: %v: %s", err, b)
			}
		})
	}
}
