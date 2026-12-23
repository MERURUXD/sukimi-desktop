package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestControlMotionVideo exports real-time previews of the segmented control and the switch.
// Set SUKIMI_CONTROL_VIDEO to a directory to enable it; it needs ffmpeg and shades glass on the CPU.
func TestControlMotionVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_CONTROL_VIDEO")
	if dir == "" {
		t.Skip("Only exports previews when SUKIMI_CONTROL_VIDEO is set")
	}
	useGlassStyle(t, glassRegular)
	sc := kitShotCase{w: 720, h: 96, body: func(l *labState) {
		ui.Row().Style(style.Gap(28), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Width(250)).Children(func() {
				capsuleTabsWith(&l.seg4, capsuleTabsOpts{Fill: true}, "日", "周", "月")
			})
			capsuleTabsWith(&l.seg3, capsuleTabsOpts{TrailingCount: true}, "全部 45", "未读 12", "离线")
			toggle(func() bool { return l.toggleB }, func(v bool) { l.toggleB = v }).Label("开关乙")
		})
	}}
	for _, dark := range []bool{false, true} {
		name := "controls-" + pickString(dark, "dark", "light")
		tmp := t.TempDir()
		tt, _ := newKitStage(t, sc, dark, 2)
		fullGlass(t) // The stage turns the shader off.
		at := func(label string) ui.Point {
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("could not find %q", label)
			}
			return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		}
		n := 0
		play := func(frames int) {
			for range frames {
				tt.Frame() // One refresh per video frame: Advance runs an extra one and would play the preview at double speed.
				writePNG(t, filepath.Join(tmp, fmt.Sprintf("%04d.png", n)), tt.Image())
				n++
			}
		}
		click := func(label string) {
			tt.MoveTo(at(label))
			tt.Press(at(label), 0)
			play(5)
			tt.Release(at(label))
			play(60)
		}
		drag := func(from, to ui.Point) {
			tt.MoveTo(from)
			tt.Press(from, 0)
			play(30)
			for i := range 45 {
				f := float32(i+1) / 45
				tt.MoveTo(ui.Point{X: from.X + (to.X-from.X)*f, Y: from.Y})
				play(1)
			}
			play(24)
			tt.Release(to)
			play(60)
		}
		hold := func(p ui.Point) {
			tt.MoveTo(p)
			tt.Press(p, 0)
			play(42)
			tt.Release(p)
			play(60)
		}
		play(18)
		click("周")
		click("日")
		drag(at("日"), at("月"))
		click("离线")
		drag(at("离线"), at("全部 45"))
		click("开关乙")
		hold(at("开关乙"))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "62.5", // Tester.Frame moves 16 ms.
			"-i", filepath.Join(tmp, "%04d.png"), "-c:v", "libx264", "-crf", "14", "-pix_fmt", "yuv420p", filepath.Join(dir, name+".mp4"))
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %s: %v: %s", name, err, b)
		}
	}
}
