package app

import (
	"bytes"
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

func TestDetailFocusOpacityStaysSubtle(t *testing.T) {
	if opacity := detailFocusOpacityAt(0); opacity != 1 {
		t.Fatalf("开始帧应保持来源页原样：%v", opacity)
	}
	if opacity := detailFocusOpacityAt(1); opacity != 0 {
		t.Fatalf("结束帧应完全露出目标页：%v", opacity)
	}

	prev := detailFocusOpacityAt(0)
	for i := 1; i <= 100; i++ {
		opacity := detailFocusOpacityAt(float32(i) / 100)
		if opacity > prev+0.0001 {
			t.Fatalf("透明度没有单调下降：%v -> %v", prev, opacity)
		}
		prev = opacity
	}

	mid := detailFocusOpacityAt(0.5)
	if mid < 0.05 || mid > 0.3 {
		t.Fatalf("中途应已基本完成交叉淡化：opacity=%v", mid)
	}
}

func TestDetailFocusProgressIsDirectionIndependent(t *testing.T) {
	start := time.Unix(100, 0)
	enter := &detailFocusTransition{start: start}
	exit := &detailFocusTransition{start: start}
	for i := 0; i <= 10; i++ {
		now := start.Add(time.Duration(i) * detailFocusDuration / 10)
		if a, b := enter.progress(now), exit.progress(now); a != b {
			t.Fatalf("进入与退出使用的时间曲线不同：%v != %v", a, b)
		}
	}
}

func TestDetailBackdropFadesWithOriginalEntry(t *testing.T) {
	start := time.Unix(100, 0)
	if got := detailBackdropEntryAlpha(start, start, false); got != 0 {
		t.Fatalf("详情背景应从透明开始：%v", got)
	}
	mid := detailBackdropEntryAlpha(start, start.Add(riseDuration/2), false)
	if mid <= 0 || mid >= 1 {
		t.Fatalf("详情背景应在原入场时长内淡入：%v", mid)
	}
	if got := detailBackdropEntryAlpha(start, start.Add(riseDuration), false); got != 1 {
		t.Fatalf("详情背景入场结束后应完全显示：%v", got)
	}
	if got := detailBackdropEntryAlpha(start, start, true); got != 1 {
		t.Fatalf("减少动画时详情背景应直接显示：%v", got)
	}
}

func TestDetailFlowFadeCoversFullHeight(t *testing.T) {
	fade := detailFlowFade(&ui.Theme{Background: style.Hex("#efefef")})
	if fade.end != 1 {
		t.Fatalf("背景应在容器底部才完全落到主题色：end=%v", fade.end)
	}
	at := func(y float32) float32 {
		return clamp01((y - fade.start) / max(fade.end-fade.start, 0.0001))
	}
	if k := at(0.75); k <= 0 || k >= 1 {
		t.Fatalf("视口 75%% 处应仍在渐隐：%v", k)
	}
	if k := at(1); k != 1 {
		t.Fatalf("容器底部应完全落到主题色：%v", k)
	}
}

func TestFlowShaderFade(t *testing.T) {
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

	full := draw(flowFrame{alpha: 0.6})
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

func TestFlowCPUFrameFade(t *testing.T) {
	pal := flowPalette{
		colors:  [4][3]float32{{0.2, 0.35, 0.45}, {0.65, 0.3, 0.25}, {0.25, 0.55, 0.4}, {0.6, 0.55, 0.2}},
		weights: [4]float32{0.25, 0.25, 0.25, 0.25},
		ok:      true,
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

func focusHarness(t *testing.T, motion bool) *harness {
	t.Helper()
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
	h.tt.Resize(1280, 800)
	h.connect()
	h.until("封面调色盘", func() bool {
		return len(h.a.mangas) > 0 && h.a.mangas[0].image != nil && h.a.mangas[0].palette.ok
	})
	if motion {
		h.motionOn()
	}
	h.tt.Frame()
	h.settle()
	return h
}

func TestDetailFocusOpeningRunsWithCoverFlight(t *testing.T) {
	heavyTest(t)
	h := focusHarness(t, true)
	before := h.tt.Image()

	h.click("虚构作品 1")
	h.tt.Frame()
	h.tt.Frame()
	x := h.a.detailFocus
	if x == nil || x.phase != detailFocusFade {
		t.Fatalf("打开详情没有开始来源页失焦：%+v", x)
	}
	if h.a.flight == nil || !h.a.flight.toDetail {
		t.Fatal("打开详情没有同时起飞封面")
	}
	if h.a.detail == nil || h.a.detail.opened.IsZero() {
		t.Fatal("进入淡出没有安排详情内容入场")
	}
	if got, want := h.a.detail.opened, x.start.Add(detailFocusContentDelay); !got.Equal(want) {
		t.Fatalf("详情内容入场被截图层盖住：opened=%v want=%v", got, want)
	}

	h.tt.Advance(120 * time.Millisecond)
	if h.a.detailFocus == nil {
		t.Fatal("进入淡出过早结束")
	}
	if bytes.Equal(before.Pix, h.tt.Image().Pix) {
		t.Fatal("进入淡出期间画面没有变化")
	}
	h.tt.Advance(300 * time.Millisecond)
	if h.a.detailFocus != nil {
		t.Fatal("进入淡出超时未结束")
	}
}

func TestDetailFocusClosingRunsWithCoverFlight(t *testing.T) {
	heavyTest(t)
	h := focusHarness(t, true)
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	before := h.tt.Image()

	act(h.a.closeDetail)()
	h.tt.Frame()
	h.tt.Frame()
	x := h.a.detailFocus
	if x == nil || x.phase != detailFocusFade {
		t.Fatalf("关闭详情没有开始详情页失焦：%+v", x)
	}
	if h.a.detail != nil {
		t.Fatal("关闭详情后逻辑页没有切回来源栏")
	}
	if h.a.flight == nil || h.a.flight.toDetail {
		t.Fatal("关闭详情没有同时起飞封面")
	}

	h.tt.Advance(120 * time.Millisecond)
	if h.a.detailFocus == nil {
		t.Fatal("退出淡出过早结束")
	}
	if bytes.Equal(before.Pix, h.tt.Image().Pix) {
		t.Fatal("退出淡出期间画面没有变化")
	}
	h.tt.Advance(300 * time.Millisecond)
	if h.a.detailFocus != nil {
		t.Fatal("退出淡出超时未结束")
	}
}

func TestDetailFocusSkipsReduceMotion(t *testing.T) {
	h := focusHarness(t, false)
	h.click("虚构作品 1")
	if h.a.detailFocus != nil {
		t.Fatal("减少动画时仍播放进入淡出")
	}
	if h.a.detail == nil {
		t.Fatal("减少动画时没有直接打开详情")
	}
	h.settle()
	act(h.a.closeDetail)()
	h.tt.Frame()
	if h.a.detailFocus != nil {
		t.Fatal("减少动画时仍播放退出淡出")
	}
	if h.a.detail != nil {
		t.Fatal("减少动画时关闭详情没有立即切换")
	}
}

func TestDetailFocusStopsWhenReduceMotionTurnsOn(t *testing.T) {
	heavyTest(t)
	h := focusHarness(t, true)
	h.click("虚构作品 1")
	if h.a.detailFocus == nil {
		t.Fatal("打开详情没有开始来源页失焦")
	}
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	if h.a.detailFocus != nil {
		t.Fatal("切到减少动画后进入淡出没有立即取消")
	}
	if h.a.detail == nil {
		t.Fatal("取消进入淡出时详情没有保留")
	}
}

// 动画逐帧自查：SUKIMI_UI_ARTIFACTS=目录 go test ./internal/app -run DetailFocusTransitionVisual
func TestDetailFocusTransitionVisual(t *testing.T) {
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("只在导出界面截图时运行")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h := focusHarness(t, true)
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

	h.click("虚构作品 1")
	h.tt.Frame()
	h.tt.Frame()
	save("detail-focus-enter-000")
	for _, step := range []struct {
		after time.Duration
		name  string
	}{
		{80 * time.Millisecond, "detail-focus-enter-080"},
		{80 * time.Millisecond, "detail-focus-enter-160"},
		{80 * time.Millisecond, "detail-focus-enter-240"},
		{80 * time.Millisecond, "detail-focus-enter-320"},
	} {
		h.tt.Advance(step.after)
		save(step.name)
	}
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	save("detail-focus-open")

	act(h.a.closeDetail)()
	h.tt.Frame()
	h.tt.Frame()
	save("detail-focus-exit-000")
	for _, step := range []struct {
		after time.Duration
		name  string
	}{
		{80 * time.Millisecond, "detail-focus-exit-080"},
		{80 * time.Millisecond, "detail-focus-exit-160"},
		{80 * time.Millisecond, "detail-focus-exit-240"},
		{80 * time.Millisecond, "detail-focus-exit-320"},
	} {
		h.tt.Advance(step.after)
		save(step.name)
	}
}
