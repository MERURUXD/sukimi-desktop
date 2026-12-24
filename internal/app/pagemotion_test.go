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

func TestPageEnterOffset(t *testing.T) {
	for _, c := range []struct {
		from, to string
		y        float32
		ok       bool
	}{
		{"", sectionLib, 0, false},
		{sectionLib, sectionLib, 0, false},
		{sectionHome, sectionLib, pageDirectedOffset, true},
		{sectionDownload, sectionHome, -pageDirectedOffset, true},
		{sectionLib, sectionSettings, pageNeutralOffset, true},
		{sectionSearch, sectionLib, pageNeutralOffset, true},
	} {
		if y, ok := pageEnterOffset(c.from, c.to); y != c.y || ok != c.ok {
			t.Errorf("%q to %q: got (%v, %v), want (%v, %v)", c.from, c.to, y, ok, c.y, c.ok)
		}
	}
}

func TestPageFromSkipsDetailReturns(t *testing.T) {
	var f pageFrom
	if got := f.next(paneKey{section: sectionHome}); got != "" {
		t.Fatalf("first build: got %q", got)
	}
	if got := f.next(paneKey{section: sectionLib}); got != sectionHome {
		t.Fatalf("section switch: got %q", got)
	}
	f.next(paneKey{detail: &detail{}})
	if got := f.next(paneKey{section: sectionLib}); got != "" {
		t.Fatalf("back from detail: got %q, want no animation", got)
	}
}

func TestPageSwitchSettles(t *testing.T) {
	h := homeHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.connect()
	h.until("home", h.homeLoaded)
	h.settle()
	h.click(zh.NavLibrary())
	h.tt.Frame()
	if !h.tt.FrameRequested() {
		t.Fatal("switching section did not animate")
	}
	// The library loads its shelf as it opens, so allow it time beyond the 240 ms fade.
	for range 15 {
		h.drain("settle", func() bool { return true })
		h.tt.Advance(100 * time.Millisecond)
		h.tt.Frame()
	}
	if h.tt.FrameRequested() {
		t.Fatal("frames were still requested 1.5 s after the page switch")
	}
}

// SUKIMI_PAGE_VIDEO names a directory to record the page switch into, going
// down the sidebar and back up. Point SUKIMI_DEMO_DATA at the
// demo assets for real covers.
func TestPageMotionVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_PAGE_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_PAGE_VIDEO to record the page switch videos")
	}
	for _, dark := range []bool{false, true} {
		name := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(name, func(t *testing.T) {
			h := homeHarness(t)
			if err := useDemoData(h.fake, os.Getenv("SUKIMI_DEMO_DATA")); err != nil {
				t.Skip("demo assets are unavailable:", err)
			}
			h.tt.Resize(1280, 800)
			h.tt.SetDark(dark)
			setPrefs(h.tt, ui.Preferences{TextScale: 1})
			h.connect()
			h.until("home", h.homeLoaded)
			route := []string{zh.NavLibrary(), zh.NavHistory(), zh.NavStats(), zh.NavLibrary(), zh.NavHome()}
			// Visit every page first so the recording shows switches, not loading.
			// Covers decode on goroutines in real time, so give each page real time too.
			pump := func(steps int) {
				for range steps {
					h.drain("pump", func() bool { return true })
					h.tt.Advance(100 * time.Millisecond)
					time.Sleep(20 * time.Millisecond)
				}
			}
			for _, label := range route {
				h.click(label)
				pump(30)
			}
			h.tt.MoveTo(ui.Point{X: 1279, Y: 799})
			h.settle()

			frames := filepath.Join(t.TempDir(), "frames")
			if err := os.MkdirAll(frames, 0o755); err != nil {
				t.Fatal(err)
			}
			const fps = 30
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
			for _, label := range route {
				h.click(label)
				record(900 * time.Millisecond)
			}
			out := filepath.Join(dir, "page-switch-"+name+".mp4")
			cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", fmt.Sprint(fps),
				"-i", filepath.Join(frames, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "18", out)
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg: %v: %s", err, b)
			}
		})
	}
}

func TestSideFromAnimatesOnlyOnSwitch(t *testing.T) {
	var f sideFrom
	for i, c := range []struct{ settings, moved bool }{
		{false, false}, // first build
		{false, false}, // rebuild of the same list
		{true, true},
		{true, false},
		{false, true},
	} {
		if got := f.next(c.settings); got != c.moved {
			t.Errorf("step %d to settings=%v: moved %v, want %v", i, c.settings, got, c.moved)
		}
	}
}

// The settings list pushes in from the right and the main list pops back
// from the left, both landing where they rest.
func TestSidebarSettingsSlide(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.settle()
	x := func(label string) float32 {
		t.Helper()
		r, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("%q is not shown", label)
		}
		return r.X
	}
	restHome := x(zh.NavHome())
	h.click(zh.NavSettings())
	h.tt.Advance(60 * time.Millisecond)
	h.tt.Frame()
	mid := x(zh.SettingsActionBack())
	h.settle()
	if rest := x(zh.SettingsActionBack()); mid <= rest {
		t.Fatalf("Settings did not slide in from the right: %v mid-way, %v at rest", mid, rest)
	}
	h.click(zh.SettingsActionBack())
	h.tt.Advance(60 * time.Millisecond)
	h.tt.Frame()
	mid = x(zh.NavHome())
	h.settle()
	if rest := x(zh.NavHome()); mid >= rest || rest != restHome {
		t.Fatalf("the main list did not slide back from the left: %v mid-way, %v at rest, %v before", mid, rest, restHome)
	}
}

// SUKIMI_SIDE_VIDEO names a directory to record the sidebar going into
// Settings and back.
func TestSidebarSettingsVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_SIDE_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_SIDE_VIDEO to record the sidebar switch videos")
	}
	for _, dark := range []bool{false, true} {
		name := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.tt.Resize(1280, 800)
			h.tt.SetDark(dark)
			setPrefs(h.tt, ui.Preferences{TextScale: 1})
			h.connect()
			h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
			h.tt.MoveTo(ui.Point{X: 1279, Y: 799})
			h.settle()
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
			record(600 * time.Millisecond)
			for _, label := range []string{zh.NavSettings(), zh.SettingsActionBack(), zh.NavSettings(), zh.SettingsActionBack()} {
				h.click(label)
				h.tt.MoveTo(ui.Point{X: 1279, Y: 799})
				record(900 * time.Millisecond)
			}
			out := filepath.Join(dir, "sidebar-settings-"+name+".mp4")
			cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", fmt.Sprint(fps),
				"-i", filepath.Join(frames, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "18", out)
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg: %v: %s", err, b)
			}
		})
	}
}

func TestSettingsOffset(t *testing.T) {
	general, read, keys := settingsRoute{tab: tabGeneral}, settingsRoute{tab: "read"}, settingsRoute{tab: "read", page: pageReaderKeys}
	for _, tc := range []struct {
		from, to settingsRoute
		x, y     float32
	}{
		{settingsRoute{}, read, 0, 0}, {read, read, 0, 0}, {general, read, 0, sideSlideOffset}, {read, general, 0, -sideSlideOffset}, {read, keys, sideSlideOffset, 0}, {keys, read, -sideSlideOffset, 0}, {keys, general, 0, -sideSlideOffset},
	} {
		if x, y := settingsOffset(tc.from, tc.to); x != tc.x || y != tc.y {
			t.Errorf("%v -> %v offset (%v,%v), want (%v,%v)", tc.from, tc.to, x, y, tc.x, tc.y)
		}
	}
}
