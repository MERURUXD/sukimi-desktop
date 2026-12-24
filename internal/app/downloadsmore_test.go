package app

import (
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// loneActionDownloads opens a queue whose only extra action is viewing the downloaded works.
func loneActionDownloads(t *testing.T) *harness {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetQueue([]apitest.Download{{Manga: 1, Chapter: 1001, State: "DOWNLOADING", Progress: 0.4}})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	h.tt.Advance(time.Second)
	return h
}

func TestDownloadsLoneActionOpensSideways(t *testing.T) {
	h := loneActionDownloads(t)
	view := zh.DownloadsViewDownloaded()
	more, toggle := h.rect(zh.DownloadsMore()), h.rect(zh.DownloadsPauseAll())
	if h.shows(view) {
		t.Fatal("the closed button exposes its action")
	}
	h.click(zh.DownloadsMore())
	h.tt.Advance(time.Second)
	if h.a.menu != nil || len(h.a.menus) != 0 {
		t.Fatal("a lone action opened a menu")
	}
	action, moved := h.rect(view), h.rect(zh.DownloadsPauseAll())
	if r := h.rect(zh.DownloadsMore()); r != more {
		t.Errorf("the button moved from %+v to %+v", more, r)
	}
	if action.Y != more.Y && action.Y != more.Y+1 || action.X+action.W > more.X+1 {
		t.Errorf("action %+v should be in line left of the button %+v", action, more)
	}
	if moved.W != toggle.W || moved.X+moved.W > action.X {
		t.Errorf("pause button %+v should stay whole, left of the action %+v", moved, action)
	}
	if !h.tt.Focused(view) {
		t.Error("opening should focus the action")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if h.shows(view) || !h.tt.Focused(zh.DownloadsMore()) || h.a.section != sectionDownload {
		t.Error("Escape should close the action and leave the focus on the button")
	}
	if r := h.rect(zh.DownloadsPauseAll()); r != toggle {
		t.Errorf("pause button ended at %+v, want %+v", r, toggle)
	}

	h.click(zh.DownloadsMore())
	h.click(zh.DownloadsMore())
	h.tt.Advance(time.Second)
	if h.shows(view) || h.a.section != sectionDownload {
		t.Error("a second press on the button should close the action")
	}
	h.click(zh.DownloadsMore())
	h.tt.Advance(time.Second)
	h.click(zh.DownloadsPauseAll())
	waitDownload(h, zh.DownloadsCommandStopSuccess())
	h.tt.Advance(time.Second)
	if h.shows(view) {
		t.Error("the action should close when the focus leaves it")
	}
	h.click(zh.DownloadsMore())
	h.tt.Advance(time.Second)
	h.click(view)
	h.until("library", func() bool { return h.a.section == sectionLib })
}

// A poll that adds actions must not swap the control under the pointer.
func TestDownloadsMoreKeepsFormWhileOpen(t *testing.T) {
	h := loneActionDownloads(t)
	h.click(zh.DownloadsMore())
	h.tt.Advance(time.Second)
	h.fake.SetQueue(apitest.FakeQueue(3))
	h.until("longer queue", func() bool { return len(h.a.downloads.queue) > 1 })
	h.tt.Advance(time.Second)
	if !h.shows(zh.DownloadsViewDownloaded()) || !h.tt.Focused(zh.DownloadsViewDownloaded()) {
		t.Fatal("a poll replaced the open action")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	polls := h.fake.Requests("Downloads")
	h.until("next poll", func() bool { return h.fake.Requests("Downloads") > polls+1 })
	h.click(zh.DownloadsMore())
	h.tt.Advance(time.Second)
	if m := h.a.menus["dlmore"]; m == nil || !m.open || !h.tt.HasText(zh.DownloadsRetryAllFailed()) {
		t.Fatal("several actions should open the morphing menu")
	}
	h.fake.SetQueue([]apitest.Download{{Manga: 1, Chapter: 1001, State: "DOWNLOADING"}})
	h.until("shorter queue", func() bool { return len(h.a.downloads.queue) == 1 })
	h.tt.Advance(time.Second)
	if m := h.a.menus["dlmore"]; m == nil || !m.open {
		t.Fatal("a poll closed the open menu")
	}
}

func TestDownloadsIslandMoreMorphs(t *testing.T) {
	h := downloadHarness(t)
	h.tt.Resize(1280, 420)
	h.tt.Advance(time.Second)
	h.a.downloads.list.ScrollTo(2, style.Start)
	h.until("floating bar", func() bool { return h.a.downloads.bar.stuck(&h.a.downloads.list) })
	h.tt.Advance(time.Second)
	var at ui.Rect
	for _, n := range h.tt.AccessAll() {
		if n.Name == zh.DownloadsMore() && n.Bounds.Y < 40 && n.Bounds.W == barBtn {
			at = n.Bounds
		}
	}
	h.tt.ClickAt(at.Center())
	h.tt.Advance(time.Second)
	if m := h.a.menus["dlmore-island"]; m == nil || !m.open || h.a.menu != nil {
		t.Fatalf("the floating bar's button at %+v should open the morphing menu", at)
	}
}

func TestDownloadsToggleNeedsPendingChapters(t *testing.T) {
	for _, tc := range []struct {
		name  string
		queue []apitest.Download
		off   bool
	}{
		{"empty", []apitest.Download{}, true},
		{"failed and finished", []apitest.Download{{Manga: 1, Chapter: 1001, State: "ERROR"}, {Manga: 2, Chapter: 2001, State: "FINISHED"}}, true},
		{"queued", []apitest.Download{{Manga: 1, Chapter: 1001, State: "QUEUED"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := downloadHarness(t)
			h.fake.SetQueue(tc.queue)
			h.until("queue", func() bool { return len(h.a.downloads.queue) == len(tc.queue) })
			h.settle()
			label := zh.DownloadsPauseAll()
			if !h.a.downloads.running {
				label = zh.DownloadsResumeAll()
			}
			n, ok := h.tt.AccessByRole(ui.RoleButton, label)
			if !ok || n.Disabled != tc.off {
				t.Fatalf("toggle found %v, disabled %v, want disabled %v", ok, n.Disabled, tc.off)
			}
			b := &browseBar{}
			h.a.downloadsTouchBar(b)
			if on := b.controls[barControlIndex(t, b, label)].Enabled; on == tc.off {
				t.Errorf("Touch Bar toggle enabled = %v", on)
			}
			if tc.off {
				h.tt.ClickAt(n.Bounds.Center())
				h.settle()
				if h.a.downloadBusy() || h.fake.Requests("StopDownloader")+h.fake.Requests("StartDownloader") != 0 {
					t.Error("a press with nothing pending sent a command")
				}
			}
		})
	}
}

func TestDownloadsLoneActionFitsNarrowWindow(t *testing.T) {
	h := loneActionDownloads(t)
	h.tt.SetLocale("en")
	h.tt.Resize(860, 700)
	h.tt.Advance(time.Second)
	m := locales.In("en")
	h.click(m.DownloadsMore())
	h.tt.Advance(time.Second)
	toggle, action := h.rect(m.DownloadsPauseAll()), h.rect(m.DownloadsViewDownloaded())
	if toggle.X < pageLeft || toggle.X+toggle.W > action.X || action.X+action.W > 860-shelfRight {
		t.Errorf("pause %+v and action %+v do not fit", toggle, action)
	}
}

// TestDownloadsMoreVideo records the toolbar at its real speed with one action, with several, and with an empty queue.
// Set SUKIMI_DOWNLOADS_VIDEO to a directory to enable it; it needs ffmpeg and shades glass on the CPU.
func TestDownloadsMoreVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_DOWNLOADS_VIDEO")
	if dir == "" {
		t.Skip("Only exports previews when SUKIMI_DOWNLOADS_VIDEO is set")
	}
	const width = 960
	strip := ui.Rect{X: pageLeft - 16, Y: 60, W: width - pageLeft + 16, H: 270}
	for _, dark := range []bool{true, false} {
		name := pickString(dark, "dark", "light")
		t.Run(name, func(t *testing.T) {
			useGlassStyle(t, glassRegular)
			h := loneActionDownloads(t)
			h.tt.Resize(width, 700)
			h.tt.SetScale(2)
			h.tt.SetDark(dark)
			setPrefs(h.tt, ui.Preferences{TextScale: 1})
			h.tt.Advance(time.Second)
			fullGlass(t)
			setForTest(t, &glassTestClips, []ui.Rect{strip})
			tmp, n := t.TempDir(), 0
			play := func(frames int) {
				for range frames {
					h.tt.Frame()
					f, err := os.Create(filepath.Join(tmp, fmt.Sprintf("%04d.png", n)))
					if err != nil {
						t.Fatal(err)
					}
					enc := png.Encoder{CompressionLevel: png.BestSpeed}
					if err := enc.Encode(f, cropDIP(h.tt, width, strip.X, strip.Y, strip.W, strip.H)); err != nil {
						t.Fatal(err)
					}
					f.Close()
					n++
				}
			}
			press := func(p ui.Point, frames int) {
				h.tt.MoveTo(p)
				h.tt.Press(p, 0)
				play(4)
				h.tt.Release(p)
				play(frames)
			}
			still := func(what string) {
				writePNG(t, filepath.Join(dir, "downloads-"+what+"-"+name+".png"), cropDIP(h.tt, width, strip.X, strip.Y, strip.W, strip.H))
			}
			more := h.rect(zh.DownloadsMore()).Center()
			play(25)
			press(more, 55)
			still("one-open")
			press(more, 45)
			h.fake.SetQueue(apitest.FakeQueue(3))
			h.until("longer queue", func() bool { return len(h.a.downloads.queue) > 1 })
			play(25)
			press(more, 55)
			still("many-open")
			h.tt.Key(0, ui.KeyEscape)
			play(45)
			h.fake.SetQueue([]apitest.Download{})
			h.until("empty queue", func() bool { return len(h.a.downloads.queue) == 0 })
			h.tt.MoveTo(ui.Point{X: 700, Y: 690})
			play(40)
			still("empty")
			cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "62.5", // Tester.Frame moves 16 ms.
				"-i", filepath.Join(tmp, "%04d.png"), "-c:v", "libx264", "-crf", "16", "-pix_fmt", "yuv420p", filepath.Join(dir, "downloads-more-"+name+".mp4"))
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg: %v: %s", err, b)
			}
		})
	}
}
