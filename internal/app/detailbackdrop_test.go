package app

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestBackdropEnterRevealGrowsFromHero(t *testing.T) {
	hero := ui.Rect{X: 240, Y: 100, W: coverW, H: coverH}
	box := ui.Rect{W: 1200, H: 800}
	start := backdropEnterReveal(hero, box, 0)
	mid := backdropEnterReveal(hero, box, 0.5)
	if start.radius <= 0 || mid.radius <= start.radius {
		t.Fatalf("背景没有从封面向外展开：start=%+v mid=%+v", start, mid)
	}
	if start.cx != hero.X+hero.W/2 || start.cy != hero.Y+hero.H/2 {
		t.Fatalf("展开中心不在大封面上：%+v", start)
	}
	if start.feather <= mid.feather {
		t.Fatalf("展开边缘没有逐渐收紧：start=%v mid=%v", start.feather, mid.feather)
	}
	if full := backdropEnterReveal(hero, box, 1); full != (flowReveal{}) {
		t.Fatalf("展开结束应完全落到全屏：%+v", full)
	}
}

func TestFlowShaderRevealAndFade(t *testing.T) {
	setForTest(t, &flowShaderOnCPU, true)
	pal := flowPalette{
		colors:  [4][3]float32{{0.2, 0.35, 0.45}, {0.65, 0.3, 0.25}, {0.25, 0.55, 0.4}, {0.6, 0.55, 0.2}},
		weights: [4]float32{0.25, 0.25, 0.25, 0.25},
		ok:      true,
	}
	draw := func(frame flowFrame) *image.RGBA {
		tt := ui.NewTester(func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#0b0b0d"))).Draw(func(p *ui.Painter, box ui.Rect) {
				paintFlowShader(p, box, pal, frame)
			})
		}, 200, 120)
		tt.Frame()
		return tt.Image()
	}

	revealed := draw(flowFrame{
		alpha:  0.6,
		reveal: flowReveal{cx: 100, cy: 60, radius: 18, feather: 8},
	})
	full := draw(flowFrame{alpha: 0.6})
	bg := color.RGBA{11, 11, 13, 255}
	if revealed.RGBAAt(4, 4) != bg {
		t.Fatal("小半径展开没有让外围透明")
	}
	if revealed.RGBAAt(100, 60) == bg {
		t.Fatal("展开中心没有保留流动背景")
	}
	if full.RGBAAt(4, 4) == bg {
		t.Fatal("完整背景没有铺满外围")
	}

	faded := draw(flowFrame{
		alpha: 0.6,
		fade: flowFade{
			on:    true,
			bg:    [3]float32{1, 1, 1},
			start: 0.05,
			end:   0.72,
		},
	})
	if top, bottom := faded.RGBAAt(100, 20), faded.RGBAAt(100, 115); bottom.R < 245 || bottom.R <= top.R {
		t.Fatalf("底部没有落到主题底色：top=%v bottom=%v", top, bottom)
	}
	k := float32((40.5/120.0 - 0.05) / 0.67)
	base, got := full.RGBAAt(100, 40), faded.RGBAAt(100, 40)
	for i, c := range [][2]uint8{{got.R, base.R}, {got.G, base.G}, {got.B, base.B}} {
		want := int(float32(c[1])*(1-k) + 255*k + 0.5)
		if d := int(c[0]) - want; d < -2 || d > 2 {
			t.Fatalf("渐变通道 %d 没有按叠加混合：got=%v full=%v want=%d k=%v", i, got, base, want, k)
		}
	}
}

func TestFlowCPUFrameRevealAndFade(t *testing.T) {
	pal := flowPalette{
		colors:  [4][3]float32{{0.2, 0.35, 0.45}, {0.65, 0.3, 0.25}, {0.25, 0.55, 0.4}, {0.6, 0.55, 0.2}},
		weights: [4]float32{0.25, 0.25, 0.25, 0.25},
		ok:      true,
	}
	img := image.NewRGBA(image.Rect(0, 0, flowCPUW, flowCPUH))
	paintFlowCPUFrame(img, pal, flowFrame{
		alpha:  0.6,
		reveal: flowReveal{cx: 320, cy: 60, radius: 18, feather: 8},
	}, 640.0/120.0, 640, 120)
	if img.RGBAAt(2, 2).A != 0 {
		t.Fatal("CPU 展开外围没有透明")
	}
	if img.RGBAAt(32, 20).A < 150 {
		t.Fatal("CPU 展开中心没有保留流动背景")
	}

	base := image.NewRGBA(image.Rect(0, 0, flowCPUW, flowCPUH))
	faded := image.NewRGBA(image.Rect(0, 0, flowCPUW, flowCPUH))
	baseFrame := flowFrame{time: 1.25, alpha: 0.6}
	paintFlowCPUFrame(base, pal, baseFrame, 2, flowCPUW, flowCPUH)
	baseFrame.fade = flowFade{
		on:    true,
		bg:    [3]float32{1, 1, 1},
		start: 0.05,
		end:   0.72,
	}
	paintFlowCPUFrame(faded, pal, baseFrame, 2, flowCPUW, flowCPUH)
	if bottom := faded.RGBAAt(20, flowCPUH-1); bottom.A != 255 || bottom.R < 250 {
		t.Fatalf("CPU 底部没有落到主题底色：%v", bottom)
	}
	row := 15
	k := float32((float32(row) + 0.5) / flowCPUH)
	k = (k - 0.05) / 0.67
	want := int(float32(base.RGBAAt(20, row).R)*(1-k) + 255*k + 0.5)
	if d := int(faded.RGBAAt(20, row).R) - want; d < -2 || d > 2 {
		t.Fatalf("CPU 渐变混合偏离：got=%v want=%d", faded.RGBAAt(20, row).R, want)
	}
}

func TestDetailBackdropExitRunsWithCoverFlight(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	quad := makeTestPNG(t, func(x, y int) color.RGBA {
		switch {
		case x < 32 && y < 48:
			return color.RGBA{230, 65, 80, 255}
		case x >= 32 && y < 48:
			return color.RGBA{30, 185, 175, 255}
		case x < 32 && y >= 48:
			return color.RGBA{55, 75, 210, 255}
		default:
			return color.RGBA{240, 185, 45, 255}
		}
	})
	h.fake.CoverImage = func(int) []byte { return quad }
	h.connect()
	h.until("带调色盘的封面", func() bool {
		return len(h.a.mangas) > 0 && h.a.mangas[0].image != nil && h.a.mangas[0].palette.ok
	})
	h.motionOn()
	h.tt.Resize(1280, 800)
	h.tt.Frame()
	h.settle()
	clean := h.tt.Image().RGBAAt(900, 600)
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()

	start := h.tt.Image().RGBAAt(900, 100)
	act(h.a.closeDetail)()
	h.tt.Frame()
	if h.a.detailExit == nil {
		t.Fatal("关闭详情没有开始背景退场")
	}
	if h.a.flight == nil {
		t.Fatal("关闭详情没有同时起飞封面")
	}
	h.tt.Advance(250 * time.Millisecond)
	h.tt.Frame()
	if h.a.detailExit == nil {
		t.Fatal("背景退场过早结束")
	}
	mid := h.tt.Image().RGBAAt(900, 100)
	if mid == start {
		t.Fatal("背景退场期间画面没有变化")
	}
	if got := h.tt.Image().RGBAAt(900, 600); got != clean {
		t.Fatalf("退场背景没有收回到封面周围：clean=%v got=%v", clean, got)
	}
	h.tt.Advance(300 * time.Millisecond)
	h.tt.Frame()
	if h.a.detailExit != nil {
		t.Fatalf("背景退场超时未结束：started=%v now=%v elapsed=%v progress=%v",
			h.a.detailExit.started, testerNow(h.tt), testerNow(h.tt).Sub(h.a.detailExit.started),
			h.a.detailExit.progress(testerNow(h.tt)))
	}
}

func TestDetailBackdropExitSkipsReduceMotion(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	if !h.a.reduceMotion {
		t.Fatal("测试没有以「减少动画」运行")
	}
	act(h.a.closeDetail)()
	h.tt.Frame()
	if h.a.detailExit != nil {
		t.Fatal("减少动画时仍播放背景退场")
	}
}

func TestDetailBackdropExitStopsWhenReduceMotionTurnsOn(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.connect()
	h.until("封面", func() bool {
		return len(h.a.mangas) > 0 && h.a.mangas[0].image != nil
	})
	h.motionOn()
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()

	act(h.a.closeDetail)()
	h.tt.Frame()
	if h.a.detailExit == nil {
		t.Fatal("关闭详情没有开始背景退场")
	}
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	if h.a.detailExit != nil {
		t.Fatal("切到减少动画后背景退场没有立即取消")
	}
}

// 动画逐帧自查：SUKIMI_UI_ARTIFACTS=目录 go test ./internal/app -run DetailBackdropTransitionVisual
func TestDetailBackdropTransitionVisual(t *testing.T) {
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("只在导出界面截图时运行")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	_ = useDemoData(h.fake, demoDataDir)
	h.tt.Resize(1280, 800)
	h.connect()
	h.until("封面", func() bool {
		return len(h.a.mangas) > 0 && h.a.mangas[0].image != nil && h.a.mangas[0].palette.ok
	})
	h.motionOn()

	save := func(name string) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	m := h.a.mangas[0]
	act(func() { h.a.openDetail(m) })()
	h.tt.Frame()
	save("detail-enter-000")
	h.tt.Advance(120 * time.Millisecond)
	save("detail-enter-120")
	h.tt.Advance(160 * time.Millisecond)
	save("detail-enter-280")
	h.tt.Advance(360 * time.Millisecond)
	save("detail-enter-640")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()

	act(h.a.closeDetail)()
	h.tt.Frame()
	save("detail-exit-000")
	h.tt.Advance(100 * time.Millisecond)
	save("detail-exit-100")
	h.tt.Advance(140 * time.Millisecond)
	save("detail-exit-240")
	h.tt.Advance(220 * time.Millisecond)
	save("detail-exit-460")
}
