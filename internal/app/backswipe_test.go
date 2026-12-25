package app

import (
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestBackSwipeRule(t *testing.T) {
	move := func(dx, dy float32) ui.ScrollEvent {
		return ui.ScrollEvent{DX: -dx, DY: -dy, Precise: true, Phase: ui.ScrollMoved} // dx is where the fingers go under natural scrolling.
	}
	for _, c := range []struct {
		name         string
		moves        []ui.ScrollEvent
		end          ui.ScrollPhase
		shows, backs bool
	}{
		{"far enough", []ui.ScrollEvent{move(30, 0), move(30, 5)}, ui.ScrollEnded, true, true},
		{"too short", []ui.ScrollEvent{move(30, 0), move(29, 0)}, ui.ScrollEnded, true, false},
		{"barely moved", []ui.ScrollEvent{move(4, 0)}, ui.ScrollEnded, false, false},
		{"too steep", []ui.ScrollEvent{move(80, 40)}, ui.ScrollEnded, false, false},
		{"forward", []ui.ScrollEvent{move(-90, 0)}, ui.ScrollEnded, false, false},
		{"returned", []ui.ScrollEvent{move(90, 0), move(-60, 0)}, ui.ScrollEnded, true, false},
		{"canceled", []ui.ScrollEvent{move(90, 0)}, ui.ScrollCanceled, true, false},
	} {
		var b backSwipe
		b.feed(ui.ScrollEvent{Phase: ui.ScrollBegan})
		for _, m := range c.moves {
			b.feed(m)
		}
		if got := b.progress() > 0; got != c.shows {
			t.Errorf("%s: shows the hint %v, want %v", c.name, got, c.shows)
		}
		if lifted, back := b.feed(ui.ScrollEvent{Phase: c.end}); !lifted || back != c.backs {
			t.Errorf("%s: lifted %v, back %v, want back %v", c.name, lifted, back, c.backs)
		}
	}
}

// The hint promises what MyGo does on lift, so an upgrade that changes its rule must change ours.
func TestBackSwipeMatchesMyGo(t *testing.T) {
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/egoist/mygo").Output()
	if err != nil {
		t.Skip("the MyGo source is unavailable:", err)
	}
	src, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "internal", "darwin", "swipe.go"))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]float64{"swipeDistance": backSwipeDistance, "swipeSlope": backSwipeSlope} {
		m := regexp.MustCompile(name + `\s*=\s*([\d.]+)`).FindSubmatch(src)
		if m == nil {
			t.Fatalf("MyGo no longer defines %s; check how it recognizes a swipe back", name)
		}
		if got, _ := strconv.ParseFloat(string(m[1]), 64); got != want {
			t.Errorf("MyGo's %s is %v, the hint uses %v", name, got, want)
		}
	}
}

func backSwipeHarness(t *testing.T) *harness {
	t.Helper()
	h := detailHarness(t, 6)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.a.shell.swipesBack = func() bool { return true }
	h.settle()
	return h
}

func (h *harness) wantHint(when string, shown, armed bool) {
	h.t.Helper()
	if s := h.a.backHinted; s.shown.Peek() != shown || s.armed.Peek() != armed {
		h.t.Fatalf("%s: hint shown %v armed %v, want %v %v", when, s.shown.Peek(), s.armed.Peek(), shown, armed)
	}
}

func TestBackHintFollowsSwipe(t *testing.T) {
	h := backSwipeHarness(t)
	h.fingers(0, 200, 5)
	h.wantHint("scrolling down", false, false)
	h.lift()
	h.fingers(-40, 0, 4)
	h.wantHint("partway", true, false)
	h.fingers(-40, 0, 4)
	h.wantHint("past the distance", true, true)
	h.fingers(50, 0, 4)
	h.wantHint("back under the distance", true, false)
	h.lift()
	h.tt.Advance(backHintOut + 100*time.Millisecond)
	h.wantHint("after letting go short", false, false)
	if h.a.shownDetail() == nil {
		t.Fatal("the hint itself went back")
	}

	h.fingers(-90, 0, 6)
	h.lift()
	h.tt.Key(0, ui.KeyBack) // What MyGo sends after the lift.
	if h.a.shownDetail() != nil {
		t.Fatal("the swipe did not go back")
	}
	h.wantHint("fading out filled", true, true)
	h.tt.Advance(backHintOut + 100*time.Millisecond)
	h.wantHint("after going back", false, false)

	h.settle()
	h.fingers(-90, 0, 6)
	h.wantHint("on a page with nothing to go back to", false, false)
	h.lift()
}

// A new swipe during the fade takes the hint over; the earlier timer must not remove it.
func TestBackHintSurvivesQuickRetry(t *testing.T) {
	h := backSwipeHarness(t)
	h.fingers(-40, 0, 4)
	h.lift()
	h.tt.Advance(100 * time.Millisecond)
	h.fingers(-40, 0, 4)
	h.tt.Advance(backHintOut + 200*time.Millisecond)
	h.wantHint("holding the second swipe", true, false)
	h.end(ui.ScrollCanceled)
	h.tt.Advance(backHintOut + 100*time.Millisecond)
	h.wantHint("after canceling", false, false)
}

func TestBackHintNeedsSystemGesture(t *testing.T) {
	h := backSwipeHarness(t)
	for name, f := range map[string]func() bool{"gesture off": func() bool { return false }, "no such gesture": nil} {
		h.a.shell.swipesBack = f
		h.fingers(-90, 0, 6)
		h.wantHint(name, false, false)
		h.lift()
	}
}

func TestStripSwipeLeavesReader(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.a.shell.swipesBack = func() bool { return true }
	r := h.a.reader
	h.until("first image", func() bool { return r.pages[0].image != nil && h.a.motion == nil })

	h.fingers(0, 120, 5)
	h.wantHint("scrolling", false, false)
	h.lift()
	h.fingers(-90, 0, 6)
	h.wantHint("swiping back", true, true)
	h.end(ui.ScrollCanceled)
	h.tt.Advance(backHintOut + 100*time.Millisecond)

	// An open settings panel keeps the reader where it is.
	act(func() { r.pop = popSettings })()
	h.fingers(-90, 0, 6)
	h.wantHint("with a panel open", false, false)
	h.lift()
	h.tt.Key(0, ui.KeyBack)
	if h.a.motion != nil || h.a.screen != screenReader {
		t.Fatal("the swipe left the reader from under a panel")
	}
	act(func() { r.pop = popNone })()

	h.fingers(-90, 0, 6)
	h.lift()
	h.tt.Key(0, ui.KeyBack)
	h.until("details", func() bool { return h.a.screen == screenMain && h.a.motion == nil })
}

// Pulling down at the end of the last chapter opens completion, and scrolling up there returns. A sideways swipe does neither, and leaves from both.
func TestStripSwipeAtTheEnd(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 3 话")
	h.a.shell.swipesBack = func() bool { return true }
	r := h.a.reader
	h.stripToEnd()
	h.until("pull-down hint at the end", func() bool { return h.tt.HasText(zh.ReaderEndPull()) })
	h.stripToEnd()
	h.fingers(-90, 20, 6)
	h.wantHint("at the end", true, true)
	if r.pull.Peek() != 0 {
		t.Error("a sideways swipe pulled the end")
	}
	h.end(ui.ScrollCanceled)
	h.tt.Advance(backHintOut + 100*time.Millisecond)
	for range 20 {
		if r.end == nil {
			h.tt.Scroll(swipeAt, 0, 60)
		}
	}
	h.until("completion screen", func() bool { return h.tt.HasText(zh.ReaderEndSeries()) })
	h.fingers(-90, -20, 6)
	h.wantHint("on the completion screen", true, true)
	if r.end == nil {
		t.Fatal("a sideways swipe returned to the last page")
	}
	h.lift()
	h.tt.Key(0, ui.KeyBack)
	h.until("details", func() bool { return h.a.screen == screenMain })
}

func TestPagedReaderIgnoresBackKey(t *testing.T) {
	h, _ := swipeReader(t, "ltr")
	h.a.shell.swipesBack = func() bool { return true }
	h.fingers(-90, 0, 6)
	h.wantHint("turning a page", false, false)
	h.lift()
	h.tt.Key(0, ui.KeyBack)
	if h.a.motion != nil && h.a.motion.exit {
		t.Fatal("going back left the paged reader")
	}
}

// SUKIMI_STRIP_VIDEO names a directory to record a swipe out of the strip reader. It needs ffmpeg.
func TestStripSwipeVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_STRIP_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_STRIP_VIDEO to record leaving the strip reader")
	}
	useGlassStyle(t, glassRegular)
	fullGlass(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	work := "虚构作品 2"
	if useDemoData(h.fake, os.Getenv("SUKIMI_DEMO_DATA")) == nil {
		work = "超时空打工姬！"
	}
	h.a.cfg.Reading = "strip"
	h.a.shell.swipesBack = func() bool { return true }
	h.tt.Resize(900, 640)
	h.connect()
	h.openReader(work, "第 2 话")
	h.until("page image", func() bool {
		r := h.a.reader
		return r != nil && len(r.pages) > 0 && r.pages[r.index].image != nil
	})
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Advance(4 * time.Second)
	h.tt.MoveTo(swipeAt)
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
			h.drain("frame", func() bool { return true })
			writePNG(t, filepath.Join(frames, fmt.Sprintf("%04d.png", n)), h.tt.Image())
			n++
		}
	}
	shoot(6, 0)
	shoot(8, -5)
	shoot(5, 0)
	h.end(ui.ScrollCanceled)
	shoot(14, 0)
	shoot(12, -7)
	shoot(7, 0)
	h.lift()
	h.tt.Key(0, ui.KeyBack)
	shoot(30, 0)
	out, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "31.25", "-i", filepath.Join(frames, "%04d.png"),
		"-c:v", "libx264", "-crf", "16", "-pix_fmt", "yuv420p", filepath.Join(dir, "strip-leave.mp4")).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
}

// SUKIMI_BACK_VIDEO names a directory to record a swipe let go short, one that returns, and one that goes back.
// Set SUKIMI_DEMO_DATA to the demo assets for real covers.
func TestBackHintVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_BACK_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_BACK_VIDEO to record the swipe back videos")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dark := range []bool{false, true} {
		name := pickString(dark, "dark", "light")
		t.Run(name, func(t *testing.T) {
			useGlassStyle(t, glassRegular)
			fullGlass(t)
			h := newHarness(t, "NONE", nil, "")
			h.fake.Chapters = 12
			target := "虚构作品 1"
			if useDemoData(h.fake, os.Getenv("SUKIMI_DEMO_DATA")) == nil {
				target = "超时空打工姬！"
			}
			h.tt.Resize(1180, 760)
			h.tt.SetDark(dark)
			h.connect()
			h.until("library", func() bool { return len(h.a.mangas) > 0 && h.a.mangas[0].image != nil })
			h.a.shell.swipesBack = func() bool { return true }
			h.click(target)
			h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
			setPrefs(h.tt, ui.Preferences{TextScale: 1})
			for range 20 {
				h.drain("pump", func() bool { return true })
				h.tt.Advance(100 * time.Millisecond)
				time.Sleep(20 * time.Millisecond)
			}
			frames, n := t.TempDir(), 0
			shoot := func() {
				f, err := os.Create(filepath.Join(frames, fmt.Sprintf("%04d.png", n)))
				if err != nil {
					t.Fatal(err)
				}
				if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, h.tt.Image()); err != nil {
					t.Fatal(err)
				}
				f.Close()
				n++
				h.drain("frame", func() bool { return true })
			}
			rest := func(count int) {
				for range count {
					h.tt.Frame()
					shoot()
				}
			}
			swipe := func(dx float32, count int) {
				for range count {
					h.fingers(dx/float32(count), 0, 1)
					shoot()
				}
			}
			h.tt.MoveTo(swipeAt)
			rest(25)
			swipe(-42, 16)
			rest(12)
			h.lift()
			rest(40)
			swipe(-85, 24)
			rest(12)
			swipe(55, 16)
			rest(10)
			h.lift()
			rest(40)
			swipe(-85, 20)
			rest(12)
			h.lift()
			h.tt.Key(0, ui.KeyBack)
			rest(70)
			out := filepath.Join(dir, "swipe-back-"+name+".mp4")
			cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "62.5", // Tester.Frame moves 16 ms.
				"-i", filepath.Join(frames, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "16", out)
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg: %v: %s", err, b)
			}
		})
	}
}
