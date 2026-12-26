package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func glassEdgeRow(hue, sat float32) {
	c := ui.Current()
	accent, on := coverAccent(&manga{hue: hue, sat: sat, tinted: true}, ui.Untrack(c.Theme))
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		readFace(ui.ButtonBase().Label("继续阅读").Style(style.Height(36), style.Padding(0, 18, 0, 16), style.Gap(8), style.Radius(18), style.Align(style.Center)), accent, 18).Children(func() {
			ui.Icon(iconPlay).Style(style.Width(13), style.Height(13), style.TextColor(on))
			ui.Text("继续阅读").Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(on))
		})
		kitIconButton("书架", iconVersions, kitButtonOpts{Variant: btnGlass})
		kitIconButton("更多操作", iconMore, kitButtonOpts{Variant: btnGlass})
		pill("筛选", iconFilter)
	})
}

// TestGlassEdgeShots exports dyed read buttons beside clear ones. Set SUKIMI_GLASS_EDGE_SHOTS to a directory to enable it.
func TestGlassEdgeShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_GLASS_EDGE_SHOTS")
	if dir == "" {
		t.Skip("Only exports screenshots when SUKIMI_GLASS_EDGE_SHOTS is set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sc := kitShotCase{w: 370, h: 190, body: func(*labState) {
		ui.Column().Style(style.Gap(14)).Children(func() {
			glassEdgeRow(20, 0.62)
			glassEdgeRow(225, 0.7)
			glassEdgeRow(150, 0.5)
		})
	}}
	for _, dark := range []bool{false, true} {
		tt, _ := newKitStage(t, sc, dark, 3)
		// A frame that changes nothing keeps the cheap glass of the settling frames, so repaint everything.
		setForTest(t, &glassShaderOnCPU, true)
		tt.Resize(float32(sc.w), float32(sc.h)+1)
		tt.Frame()
		out := tt.Image()
		setForTest(t, &glassShaderOnCPU, false)
		writePNG(t, filepath.Join(dir, "edge-"+pickString(dark, "dark", "light")+".png"), out)
	}
}

// TestGlassEdgeHoverVideo exports the pointer passing over the row, holding a button and leaving. It needs ffmpeg.
func TestGlassEdgeHoverVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_GLASS_EDGE_SHOTS")
	if dir == "" {
		t.Skip("Only exports previews when SUKIMI_GLASS_EDGE_SHOTS is set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sc := kitShotCase{w: 370, h: 92, body: func(*labState) { glassEdgeRow(225, 0.7) }}
	for _, dark := range []bool{false, true} {
		t.Run(pickString(dark, "dark", "light"), func(t *testing.T) {
			tmp := t.TempDir()
			tt, _ := newKitStage(t, sc, dark, 2)
			fullGlass(t)
			n := 0
			play := func(frames int) {
				for range frames {
					tt.Advance(16 * time.Millisecond) // Runs an extra frame, so each image is 32 ms.
					writePNG(t, filepath.Join(tmp, fmt.Sprintf("%04d.png", n)), tt.Image())
					n++
				}
			}
			tt.Resize(float32(sc.w), float32(sc.h)+2) // Repaint the settling frames' cheap glass.
			play(5)
			var at ui.Point
			for _, label := range []string{"继续阅读", "书架", "更多操作", "筛选"} {
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("could not find %q", label)
				}
				at = r.Center()
				tt.MoveTo(at)
				play(16)
			}
			tt.Press(at, 0)
			play(14)
			tt.Release(at)
			play(16)
			tt.MoveTo(ui.Point{X: 2, Y: 2})
			play(16)
			out, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "31.25",
				"-i", filepath.Join(tmp, "%04d.png"), "-c:v", "libx264", "-crf", "14", "-pix_fmt", "yuv420p",
				filepath.Join(dir, "hover-"+pickString(dark, "dark", "light")+".mp4")).CombinedOutput()
			if err != nil {
				t.Fatalf("ffmpeg: %v: %s", err, out)
			}
		})
	}
}
