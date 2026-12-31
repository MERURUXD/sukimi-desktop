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

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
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

func TestDownloadsMoreMorphs(t *testing.T) {
	h := loneActionDownloads(t)
	view := zh.DownloadsViewDownloaded()
	more := h.rect(zh.DownloadsMore())
	h.click(zh.DownloadsMore())
	h.tt.Advance(time.Second)
	if m := h.a.menus["dlmore"]; m == nil || !m.open || h.a.menu != nil {
		t.Fatal("the button should open the morphing menu")
	}
	n, ok := h.tt.AccessByRole(ui.RoleMenuItem, view)
	if !ok || n.Bounds.H != menuItemH || n.Bounds.X > more.X || n.Bounds.Y < more.Y || n.Bounds.Y > more.Y+more.H {
		t.Fatalf("item found %v at %+v, want a full menu row over the button %+v", ok, n.Bounds, more)
	}
	// A poll must not close the menu or change it under the pointer.
	h.fake.SetQueue(apitest.FakeQueue(3))
	h.until("longer queue", func() bool { return len(h.a.downloads.queue) > 1 })
	h.tt.Advance(time.Second)
	if m := h.a.menus["dlmore"]; m == nil || !m.open || len(m.items) != 1 {
		t.Fatal("a poll changed the open menu")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if len(h.a.menus) != 0 || h.a.section != sectionDownload || !h.tt.Focused(zh.DownloadsMore()) {
		t.Fatal("Escape should close the menu and return the focus to the button")
	}
	h.click(zh.DownloadsMore())
	h.tt.Advance(time.Second)
	items := h.a.menus["dlmore"].items
	if len(items) != 3 || items[0].danger || !items[2].danger {
		t.Fatalf("destructive actions should come last: %+v", items)
	}
	h.click(view)
	h.until("library", func() bool { return h.a.section == sectionLib })
}

func TestDownloadsMoreSurvivesIdleQueue(t *testing.T) {
	h := loneActionDownloads(t)
	h.tt.Resize(860, 720)
	h.settle()
	before := h.rect(zh.DownloadsMore())
	h.click(zh.DownloadsMore())
	h.tt.Advance(time.Second)
	menu := h.a.menus["dlmore"]
	if menu == nil || !menu.open {
		t.Fatal("queue menu not open")
	}
	h.fake.SetQueue([]apitest.Download{})
	h.a.loadDownloads()
	h.until("queue removed", func() bool { return h.a.downloads.loaded && len(h.a.downloads.queue) == 0 && !h.a.downloads.loading })
	h.settle()
	if h.a.menus["dlmore"] != menu || !menu.open || h.hasNamed(zh.DownloadsPauseAll()) || h.hasNamed(zh.DownloadsResumeAll()) {
		t.Fatalf("losing the queue should leave the current menu in place: %v", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if after := h.rect(zh.DownloadsMore()); after != before || !h.tt.Focused(zh.DownloadsMore()) {
		t.Fatalf("lost the original button after refresh: %v -> %v", before, after)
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

func TestDownloadsMoreBulkConfirmInPlaceAndRepeatClickGuard(t *testing.T) {
	h := downloadHarness(t)
	q := apitest.FakeQueue(3)
	q[5].State = "FINISHED"
	h.fake.SetQueue(q)
	h.until("completed chapters", func() bool { return h.a.downloads.counts()[backend.DownloadFinished] == 1 })

	// 1. Clear queued confirms in place without closing the menu or showing a confirmation toast.
	h.click(zh.DownloadsMore())
	h.tt.Advance(time.Second)
	h.click(zh.DownloadsClearQueued(3))
	h.tt.Frame()
	if m := h.a.menus["dlmore"]; m == nil || !m.open {
		t.Fatalf("clearing queued closed the dlmore menu: %+v", m)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleMenuItem, zh.DownloadsConfirmRemove(3)); !ok {
		t.Fatalf("confirm item %q not shown in place; visible text: %q", zh.DownloadsConfirmRemove(3), h.tt.Texts())
	}
	if h.tt.HasText(zh.DownloadsConfirmAgain(zh.DownloadsConfirmRemove(3))) {
		t.Fatalf("unexpected confirmation toast shown: %q", h.tt.Texts())
	}
	if len(h.fake.DownloadQueue()) != 6 {
		t.Fatal("first click executed clear queued before confirmation")
	}

	// Rapid repeat click (< repeatClickTime) is ignored and keeps the menu open.
	h.tt.Advance(100 * time.Millisecond)
	h.click(zh.DownloadsConfirmRemove(3))
	h.tt.Frame()
	if m := h.a.menus["dlmore"]; m == nil || !m.open {
		t.Fatalf("rapid repeat click closed the dlmore menu: %+v", m)
	}
	if len(h.fake.DownloadQueue()) != 6 {
		t.Fatal("rapid repeat click executed clear queued")
	}

	// After repeatClickTime, clicking confirms, executes, and closes the menu.
	h.tt.Advance(repeatClickTime)
	h.click(zh.DownloadsConfirmRemove(3))
	waitDownload(h, zh.DownloadsCommandRemoveSuccess())
	if m := h.a.menus["dlmore"]; m != nil && m.open {
		t.Fatal("confirmed clear queued did not close the dlmore menu")
	}
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1001, 1002, 3002}) {
		t.Fatalf("unexpected queue after clear queued: %v", queueIDs(h.fake.DownloadQueue()))
	}

	// 2. Delete finished also confirms in place and guards rapid repeat clicks.
	h.tt.Advance(time.Second)
	h.click(zh.DownloadsMore())
	h.tt.Advance(time.Second)
	h.click(zh.DownloadsDeleteFinished())
	h.tt.Frame()
	if m := h.a.menus["dlmore"]; m == nil || !m.open {
		t.Fatalf("deleting finished closed the dlmore menu: %+v", m)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleMenuItem, zh.DownloadsConfirmDelete(1)); !ok {
		t.Fatalf("confirm item %q not shown in place; visible text: %q", zh.DownloadsConfirmDelete(1), h.tt.Texts())
	}
	if h.tt.HasText(zh.DownloadsConfirmAgain(zh.DownloadsConfirmDelete(1))) {
		t.Fatalf("unexpected confirmation toast shown: %q", h.tt.Texts())
	}
	h.tt.Advance(100 * time.Millisecond)
	h.click(zh.DownloadsConfirmDelete(1))
	h.tt.Frame()
	if m := h.a.menus["dlmore"]; m == nil || !m.open || len(h.fake.DownloadQueue()) != 3 {
		t.Fatal("rapid repeat click executed delete finished")
	}
	h.tt.Advance(repeatClickTime)
	h.click(zh.DownloadsConfirmDelete(1))
	waitDownload(h, zh.DownloadsCommandDeleteSuccess())
	if m := h.a.menus["dlmore"]; m != nil && m.open {
		t.Fatal("confirmed delete finished did not close the dlmore menu")
	}
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1001, 1002}) {
		t.Fatalf("unexpected queue after delete finished: %v", queueIDs(h.fake.DownloadQueue()))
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
			if len(tc.queue) == 0 {
				if ok || !h.hasNamed(zh.DownloadsMore()) {
					t.Fatalf("only the overflow menu should remain when idle, found toggle=%v", ok)
				}
			} else if !ok || n.Disabled != tc.off {
				t.Fatalf("toggle found %v, disabled %v, want disabled %v", ok, n.Disabled, tc.off)
			}
			b := &browseBar{}
			h.a.downloadsTouchBar(b)
			if on := b.controls[barControlIndex(t, b, label)].Enabled; on == tc.off {
				t.Errorf("Touch Bar toggle enabled = %v", on)
			}
			if tc.off && ok {
				h.tt.ClickAt(n.Bounds.Center())
				h.settle()
				if h.a.downloadBusy() || h.fake.Requests("StopDownloader")+h.fake.Requests("StartDownloader") != 0 {
					t.Error("a press with nothing pending sent a command")
				}
			}
		})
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
			h.tt.Key(0, ui.KeyEscape)
			play(45)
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
