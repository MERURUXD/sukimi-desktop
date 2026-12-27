package app

import (
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Export the reader's controls in each layout. Requires SUKIMI_READER_DOCK_SHOTS pointing to an output directory;
// SUKIMI_DEMO_DATA supplies page art. It uses only state shared with the older toolbar, so it also exports a baseline.
func TestReaderDockShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_READER_DOCK_SHOTS")
	if dir == "" {
		t.Skip("Runs only when exporting screenshots of the reader dock")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	useGlassStyle(t, glassRegular)
	h := dockDemo(t)
	r := h.a.reader

	shot := func(name string, w, ht float32, y float32) {
		t.Helper()
		h.tt.Resize(w, ht)
		for _, dark := range []bool{false, true} {
			h.tt.SetDark(dark)
			h.tt.Frame()
			act(func() { h.a.show(7) })() // A theme change remounts a strip, which loses its place.
			h.until("page image", func() bool { return r.pages[r.index].image != nil })
			h.settle()
			// Rest beside the page near the wanted edge, off every button.
			h.tt.MoveTo(ui.Point{X: 3, Y: ht / 2})
			h.tt.Advance(barIdle + time.Second)
			if y < 0 {
				y += ht
			}
			h.tt.MoveTo(ui.Point{X: 5, Y: y})
			h.tt.Advance(400 * time.Millisecond)
			mode := "light"
			if dark {
				mode = "dark"
			}
			f, err := os.Create(filepath.Join(dir, name+"-"+mode+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, h.tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
	}
	set := func(fn func()) { t.Helper(); act(fn)(); h.tt.Frame() }

	set(func() { h.a.show(7) })
	shot("paged-bottom", 1280, 860, -5)
	shot("paged-top", 1280, 860, 5)
	set(func() { h.a.setWorkMode("ltr"); h.a.setDouble(true); r.openChapterMenu() })
	shot("double-chapters", 1280, 860, -5)
	set(func() { r.pop = popNone; h.a.setWorkMode("strip") })
	set(func() { r.pop = popSettings })
	shot("strip-settings", 1280, 860, -5)
	set(func() { r.pop = popNone; h.a.setWorkMode("ltr"); h.a.setDouble(false) })
	shot("small-paged", 860, 480, -5)
	set(func() { r.pop = popSettings })
	shot("small-settings", 860, 480, -5)
	set(func() { r.openChapterMenu() })
	shot("small-chapters", 860, 480, -5)
	set(func() { r.pop = popNone })
	h.tt.SetLocale("en")
	shot("small-english", 860, 480, -5)
}

func dockDemo(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	if demo := os.Getenv("SUKIMI_DEMO_DATA"); demo != "" {
		if err := useDemoData(h.fake, demo); err != nil {
			t.Fatal(err)
		}
	}
	h.fake.Chapters, h.fake.Pages = 24, 21
	h.a.cfg.Reading = "rtl"
	h.connect()
	title := "虚构作品 1"
	if i := slices.IndexFunc(demoWorks, func(w demoWork) bool { return w.lib }); os.Getenv("SUKIMI_DEMO_DATA") != "" {
		title = demoWorks[i].title
	}
	h.until("work", func() bool { return h.tt.HasText(title) })
	h.click(title)
	h.until("details", func() bool { return h.a.detail != nil && !h.a.detail.loading && len(h.a.detail.chapters) > 2 })
	h.settle()
	act(func() { h.a.openChapter(h.a.detail, 1, "") })()
	h.until("reader", func() bool { return h.a.screen == screenReader && h.a.reader != nil && len(h.a.reader.pages) > 0 })
	return h
}

// SUKIMI_READER_DOCK_VIDEO names a directory to record each edge appearing and hiding, and both popovers rising from the dock. It needs ffmpeg.
func TestReaderDockVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_READER_DOCK_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_READER_DOCK_VIDEO to record the reader dock")
	}
	useGlassStyle(t, glassRegular)
	fullGlass(t)
	h := dockDemo(t)
	h.tt.Resize(1000, 700)
	act(func() { h.a.setWorkMode("ltr"); h.a.show(7) })()
	h.until("page image", func() bool { return h.a.reader.pages[7].image != nil })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 3, Y: 350})
	h.tt.Advance(10 * time.Second)
	frames, n := t.TempDir(), 0
	shoot := func(count int) {
		for range count {
			h.tt.Frame()
			h.tt.Frame() // Two 16 ms steps for each video frame.
			writePNG(t, filepath.Join(frames, fmt.Sprintf("%04d.png", n)), h.tt.Image())
			n++
		}
	}
	shoot(8)
	h.tt.MoveTo(ui.Point{X: 5, Y: 695})
	shoot(20)
	h.click(zh.ReaderChapters())
	shoot(24)
	h.tt.Key(0, ui.KeyEscape)
	shoot(16)
	h.click(zh.ReaderSettings())
	shoot(24)
	panelTab(h, zh.ReaderTabPicture())
	shoot(16)
	h.click(zh.ReaderSettings())
	shoot(16)
	h.tt.MoveTo(ui.Point{X: 5, Y: 5})
	shoot(int((barIdle + 700*time.Millisecond) / (32 * time.Millisecond))) // The dock hides while the pointer holds the top edge.
	out, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "31.25", "-i", filepath.Join(frames, "%04d.png"),
		"-c:v", "libx264", "-crf", "16", "-pix_fmt", "yuv420p", filepath.Join(dir, "reader-dock.mp4")).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
}

// SUKIMI_READER_PREVIEW_MEDIA names a directory for screenshots of the page preview.
func TestReaderPreviewShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_READER_PREVIEW_MEDIA")
	if dir == "" {
		t.Skip("set SUKIMI_READER_PREVIEW_MEDIA to export the page preview")
	}
	useGlassStyle(t, glassRegular)
	h := dockDemo(t)
	r := h.a.reader
	shot := func(name string, w, ht float32, page int) {
		t.Helper()
		h.tt.Resize(w, ht)
		for _, mode := range []string{"light", "dark"} {
			h.tt.SetDark(mode == "dark")
			h.tt.Frame()
			previewGo(h, 7)
			at := pointAtPage(h, page)
			h.tt.MoveTo(at)
			if name == "english" {
				h.tt.SetLocale("en") // This rebuilds the dock under a resting pointer.
				h.tt.Frame()
				p := at
				h.tt.MoveTo(ui.Point{X: p.X, Y: 200})
				h.tt.MoveTo(p)
			}
			h.tt.Frame()
			h.until("thumbnail", func() bool { return !r.preview.busy })
			h.tt.Advance(400 * time.Millisecond)
			writePNG(t, filepath.Join(dir, name+"-"+mode+".png"), h.tt.Image())
			h.tt.SetLocale("zh-CN")
		}
	}
	shot("loaded", 1280, 860, 8)
	shot("number", 1280, 860, 18)
	shot("edge", 860, 480, 6)
	shot("english", 860, 480, 9)
}

// TestReaderPreviewVideo records the pointer sweeping the progress into SUKIMI_READER_PREVIEW_MEDIA. It needs ffmpeg.
func TestReaderPreviewVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_READER_PREVIEW_MEDIA")
	if dir == "" {
		t.Skip("set SUKIMI_READER_PREVIEW_MEDIA to record the page preview")
	}
	useGlassStyle(t, glassRegular)
	fullGlass(t)
	h := dockDemo(t)
	r := h.a.reader
	h.tt.Resize(800, 560)
	h.tt.Frame()
	previewGo(h, 7)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	frames, n := t.TempDir(), 0
	shoot := func(count int) {
		for range count {
			h.tt.Frame()
			h.until("thumbnail", func() bool { return !r.preview.busy })
			h.tt.Frame() // Two 16 ms steps for each video frame.
			writePNG(t, filepath.Join(frames, fmt.Sprintf("%04d.png", n)), h.tt.Image())
			n++
		}
	}
	shoot(6)
	for _, p := range []int{4, 5, 6, 7, 8, 9, 10, 11} {
		h.tt.MoveTo(pointAtPage(h, p))
		shoot(7)
	}
	h.tt.MoveTo(ui.Point{X: 5, Y: 555})
	shoot(10)
	out, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "31.25", "-i", filepath.Join(frames, "%04d.png"),
		"-c:v", "libx264", "-crf", "16", "-pix_fmt", "yuv420p", filepath.Join(dir, "page-preview.mp4")).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
}
