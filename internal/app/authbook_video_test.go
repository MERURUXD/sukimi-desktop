package app

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/plugins/render"
	"github.com/egoist/mygo/ui"
)

// With SUKIMI_AUTH_VIDEO set, record entry, pointer sweep, connection, failure, input changes, and drag rotation on the GPU.
// Reconstruct the entire state from the timestamp because the recorder may probe later frames first.
func TestAuthBookGlassVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_AUTH_VIDEO")
	if dir == "" {
		t.Skip("Set SUKIMI_AUTH_VIDEO to export the video")
	}
	setForTest(t, &bookGlassForced, true)
	for _, dark := range []bool{false, true} {
		epoch = ui.NewSignal(0)
		a := newApp(loadConfig(t.TempDir()), &backend.MemoryTokens{}, func(func()) {})
		a.offlineRoot = t.TempDir()
		a.dial = connect.NewDialer(t.TempDir()) // The connection page shows built-in Shiki when its data directory is configured, as in production.
		t.Cleanup(func() { stopApp(a) })
		const fps = 30
		comp := render.Composition{
			Width: 1800, Height: 1200, Scale: 2, FPS: fps, Frames: 15 * fps, Dark: dark,
			View: func(f render.Frame) {
				a.view()
				ui.Effect(func() { scriptAuthBook(a, f.Seconds()) })
			},
		}
		name := map[bool]string{false: "light", true: "dark"}[dark]
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		err := render.Video(ctx, comp, filepath.Join(dir, "auth-glass-"+name+".mp4"), render.Options{Renderer: render.GPU, Workers: 1})
		cancel()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func scriptAuthBook(a *app, sec float64) {
	b := a.authBook
	if b == nil {
		return
	}
	a.busy = sec >= 5.5 && sec < 8
	a.authProblem, a.authEdited = nil, sec >= 10
	if sec >= 8 && sec < 11 {
		a.authProblem = locales.Messages.AuthAddressRequired
	}
	if sec >= 2.5 && sec < 5.5 {
		// Sweep the pointer around the window once.
		th := (sec - 2.5) / 3 * 2 * math.Pi
		b.point(float32(450+380*math.Cos(th)), float32(300+240*math.Sin(th)), 900, 600)
	} else {
		b.point(0, 0, 0, 0)
	}
	switch drag := sec >= 11.2 && sec < 12.8; {
	case drag:
		b.dragging = true
		b.yaw.Animate(-55, bookDragHold)
		b.pitch.Animate(14, bookDragHold)
	case b.dragging:
		b.dragging = false
		b.yaw.Animate(0, bookDragBack)
		b.pitch.Animate(0, bookDragBack)
	}
	touch()
}
