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
)

// Export 60 fps previews of each strip cell growing into its sheet and going
// back, then of a close during entry. Fictional data only.
func TestDetailPanelMotionVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_PANEL_VIDEO")
	if dir == "" {
		t.Skip("run only when exporting detail panel motion videos")
	}
	if os.Getenv("SUKIMI_PANEL_VIDEO_GLASS") != "" { // the real shaders take seconds a frame on the CPU
		setForTest(t, &glassShaderOnCPU, true)
		setForTest(t, &flowShaderOnCPU, true)
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) { recordDetailPanels(t, dir, theme) })
	}
}

func recordDetailPanels(t *testing.T, dir, theme string) {
	h, d, now := openTestDetail(t, 6)
	h.until("initial covers loaded", h.coversLoaded)
	img := makeSeaCoverImage()
	h.tt.SetDark(theme == "dark")
	h.tt.SetLocale("zh-Hans")
	h.tt.Resize(1100, 760)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	act(func() {
		seedDetailShotData(h.a, d, now, img, ui.NewBitmap(img), false)
		d.list.jump(0, style.Start)
	})()
	h.settle()
	h.tt.Advance(time.Second)

	frames := filepath.Join(dir, "frames-"+theme)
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
			if err := png.Encode(f, h.tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
			n++
			h.tt.Advance(time.Second / 60)
		}
	}
	fc, cu, tc := h.a.buildForecastCell(d, zh), h.a.buildCatchUpCell(d, zh), h.a.buildTimelineCell(d, zh)
	for _, name := range []string{
		stripCellAria(zh, fc.label, fc.value, fc.sub),
		zh.DetailCatchUpButtonAria(formatEstShort(zh, cu.dur), cu.unread),
		stripCellAria(zh, zh.DetailTimelineLabel(), tc.value, tc.sub),
		zh.DetailForecastAccessible(zh.DetailBookmarksLabel(), zh.DetailBookmarksCount(len(h.a.detailPageBookmarks(d)))),
	} {
		for _, open := range []int{66, 7} { // in full, then closed on the way in
			t.Logf("%s %q open=%d from frame %d", theme, name, open, n)
			rec(12)
			h.click(name)
			rec(open)
			h.tt.Key(0, ui.KeyEscape)
			rec(30)
		}
	}
	out := filepath.Join(dir, "panels-"+theme+".mp4")
	if b, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "60",
		"-i", filepath.Join(frames, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p",
		"-vf", "pad=ceil(iw/2)*2:ceil(ih/2)*2", "-crf", "18", out).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, b)
	}
}
