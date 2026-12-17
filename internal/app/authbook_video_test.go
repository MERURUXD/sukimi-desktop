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

// SUKIMI_AUTH_VIDEO 指定目录时，在 GPU 上录连接页的玻璃书页：进场、指针扫过、连接中、失败、改输入、拖动转视角。
// 每一帧都按时刻把状态整套重设一遍：录制器可能先试建后面的帧，状态不能从上一帧带过来。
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
		a.dial = connect.NewDialer(t.TempDir()) // 正式运行有内置 Shiki 的数据目录，连接页才列出这一项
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
		// 指针绕着窗口转一圈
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
