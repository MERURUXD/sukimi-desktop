package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestNextToRead(t *testing.T) {
	ch := func(id int, read bool, lastPage int, at int64) chapter {
		return chapter{id: id, read: read, lastPage: lastPage, lastReadAt: at}
	}
	cases := []struct {
		name     string
		chapters []chapter
		lastRead int
		want     int
		verb     string
	}{
		{"没有章节", nil, 0, -1, ""},
		{"从没读过", []chapter{ch(1, false, 0, 0), ch(2, false, 0, 0)}, 1, 0, "开始阅读"},
		{"服务端给了最近阅读但没读过", []chapter{ch(1, false, 0, 0), ch(2, false, 0, 0)}, 2, 0, "开始阅读"},
		{"读到一半", []chapter{ch(1, true, 0, 5), ch(2, false, 3, 9)}, 2, 1, "继续阅读"},
		{"读完一话接下一话", []chapter{ch(1, true, 0, 5), ch(2, false, 0, 0), ch(3, false, 0, 0)}, 1, 1, "继续阅读"},
		{"上次读的后面都读完了，回到第一话未读", []chapter{ch(1, false, 0, 0), ch(2, true, 0, 5)}, 2, 0, "继续阅读"},
		{"手动标过已读", []chapter{ch(1, true, 0, 0), ch(2, false, 0, 0)}, 0, 1, "继续阅读"},
		{"全读完", []chapter{ch(1, true, 0, 5), ch(2, true, 0, 6)}, 2, 0, "重新阅读"},
	}
	for _, c := range cases {
		if i, verb := nextToRead(c.chapters, c.lastRead); i != c.want || verb != c.verb {
			t.Errorf("%s：得到 %d %q，应为 %d %q", c.name, i, verb, c.want, c.verb)
		}
	}
}

// 头部高度固定：书名、简介长短不同，按钮和章节标题的位置都不变。
func TestDetailHeaderHeightIsFixed(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	where := func() (button, head float32) {
		h.tt.Frame()
		h.tt.Frame()
		b, ok1 := h.tt.Find("在书库")
		c, ok2 := h.tt.Find("筛选章节")
		if !ok1 || !ok2 {
			t.Fatalf("找不到按钮或章节标题；界面文字 %q", h.tt.Texts())
		}
		return b.Y, c.Y
	}
	b0, c0 := where()
	d := h.a.detail
	d.m.title = "短"
	d.desc = "一句话。"
	b1, c1 := where()
	d.m.title = strings.Repeat("很长很长的书名", 12)
	d.desc = strings.Repeat("很长的简介，", 200)
	b2, c2 := where()
	if b0 != b1 || b1 != b2 || c0 != c1 || c1 != c2 {
		t.Errorf("头部高度跟着内容变了：按钮 %v %v %v，章节标题 %v %v %v", b0, b1, b2, c0, c1, c2)
	}
}

// 书库底部「最近在读」条上的继续阅读：不停在详情页，章节一到就打开该读的那话
func TestNowReadingResumes(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	var m *manga
	for _, x := range h.a.mangas {
		if x.read > 0 && (m == nil || x.read > m.read) {
			m = x
		}
	}
	if m == nil {
		t.Fatal("假书库里没有读过的作品")
	}
	h.click("继续阅读 " + m.title)
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	if h.a.detail == nil || h.a.detail.m != m {
		t.Errorf("打开的不是最近在读的那部")
	}
}

func makeTestPNG(t *testing.T, fill func(x, y int) color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 96))
	for y := range 96 {
		for x := range 64 {
			img.SetRGBA(x, y, fill(x, y))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// 封面四色提取：明暗差至少 0.3，最亮颜色不超过 0.72，权重归一；全透明图不报错且标记未取到。
func TestCoverPalette(t *testing.T) {
	// 偏白单色封面：应该补出 4 色、限制最大亮度、并拉开明暗差
	whiteImg := image.NewRGBA(image.Rect(0, 0, 48, 48))
	for y := range 48 {
		for x := range 48 {
			whiteImg.SetRGBA(x, y, color.RGBA{250, 248, 245, 255})
		}
	}
	pal := coverPalette(whiteImg)
	if !pal.ok {
		t.Fatal("偏白单色封面没取到四色调色盘")
	}
	var sum float32
	for i := range 4 {
		sum += pal.weights[i]
		l := flowLuma([3]float64{float64(pal.colors[i][0]), float64(pal.colors[i][1]), float64(pal.colors[i][2])})
		if i < 3 && l > maxFlowLuma+0.02 {
			t.Errorf("第 %d 色亮度 %v 超过上限 %v", i, l, maxFlowLuma)
		}
	}
	if sum < 0.99 || sum > 1.01 {
		t.Errorf("权重和应接近 1，得到 %v", sum)
	}
	l0 := flowLuma([3]float64{float64(pal.colors[0][0]), float64(pal.colors[0][1]), float64(pal.colors[0][2])})
	l3 := flowLuma([3]float64{float64(pal.colors[3][0]), float64(pal.colors[3][1]), float64(pal.colors[3][2])})
	if l3-l0 < 0.29 {
		t.Errorf("首尾亮度差太小：%v（%v → %v）", l3-l0, l0, l3)
	}

	// 四块鲜艳颜色的封面
	quadImg := image.NewRGBA(image.Rect(0, 0, 48, 48))
	quads := [4]color.RGBA{
		{220, 60, 70, 255},
		{35, 175, 165, 255},
		{45, 70, 190, 255},
		{235, 185, 45, 255},
	}
	for y := range 48 {
		for x := range 48 {
			q := 0
			if x >= 24 {
				q += 1
			}
			if y >= 24 {
				q += 2
			}
			quadImg.SetRGBA(x, y, quads[q])
		}
	}
	qpal := coverPalette(quadImg)
	if !qpal.ok {
		t.Fatal("四色封面没取到调色盘")
	}
	for i := range 3 {
		la := flowLuma([3]float64{float64(qpal.colors[i][0]), float64(qpal.colors[i][1]), float64(qpal.colors[i][2])})
		lb := flowLuma([3]float64{float64(qpal.colors[i+1][0]), float64(qpal.colors[i+1][1]), float64(qpal.colors[i+1][2])})
		if la > lb+1e-4 {
			t.Errorf("四色调色盘未按亮度升序排列：[%d]=%v > [%d]=%v", i, la, i+1, lb)
		}
	}

	// 全透明图片
	empty := image.NewRGBA(image.Rect(0, 0, 16, 16))
	if coverPalette(empty).ok {
		t.Error("全透明图不应该取到四色调色盘")
	}
}

func backdropSignature(img *image.RGBA) [12]uint32 {
	// 采样详情页右上方与左侧背景区域的平均颜色（避开文字与大封面），检验流动背景画面是否变化
	var sig [12]uint32
	rects := [4]image.Rectangle{
		image.Rect(580, 60, 660, 120),
		image.Rect(780, 80, 880, 160),
		image.Rect(680, 140, 760, 220),
		image.Rect(880, 180, 960, 260),
	}
	for i, r := range rects {
		var sr, sg, sb uint32
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				c := img.RGBAAt(x, y)
				sr += uint32(c.R)
				sg += uint32(c.G)
				sb += uint32(c.B)
			}
		}
		sig[i*3+0], sig[i*3+1], sig[i*3+2] = sr, sg, sb
	}
	return sig
}

// 详情页流动背景：开启时随时间缓慢变化；窗口失焦、隐藏、滚出视野、系统减少动画或关闭设置开关时立即停下，恢复时不跳帧。
func TestDetailBackdropFlowsAndPauses(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 40
	quadPNG := makeTestPNG(t, func(x, y int) color.RGBA {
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
	h.fake.CoverImage = func(int) []byte { return quadPNG }
	h.connect()
	h.until("书库与封面", func() bool { return len(h.a.mangas) > 0 && h.a.mangas[0].image != nil })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()

	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.tt.Advance(600 * time.Millisecond)

	// 1. 正常情况下随时间流动，背景像素发生改变
	t0 := h.a.detail.flowTime
	sig0 := backdropSignature(h.tt.Image())
	h.tt.Advance(1500 * time.Millisecond)
	t1 := h.a.detail.flowTime
	sig1 := backdropSignature(h.tt.Image())
	if t1 <= t0 {
		t.Fatalf("流动背景时间未推进：%v → %v", t0, t1)
	}
	if sig1 == sig0 {
		t.Fatalf("流动背景推进 %v 秒后背景采样没有变化：%v", t1-t0, sig1)
	}

	// 2. 窗口不在前台时停下，回到前台后从停下的地方接着走，不跳帧
	h.tt.SetWindowActive(false)
	h.tt.Frame()
	tPause := h.a.detail.flowTime
	sigPause := backdropSignature(h.tt.Image())
	h.tt.Advance(1200 * time.Millisecond)
	if h.a.detail.flowTime != tPause || backdropSignature(h.tt.Image()) != sigPause {
		t.Fatalf("窗口失焦后背景还在动：%v → %v", tPause, h.a.detail.flowTime)
	}
	h.tt.SetWindowActive(true)
	h.tt.Frame()
	if h.a.detail.flowTime != tPause {
		t.Fatalf("窗口回到前台第一帧发生跳变：%v → %v", tPause, h.a.detail.flowTime)
	}
	h.tt.Advance(800 * time.Millisecond)
	if h.a.detail.flowTime <= tPause {
		t.Fatalf("窗口回到前台后没有恢复流动：%v", h.a.detail.flowTime)
	}

	// 3. 窗口隐藏时停下
	h.tt.SetWindowHidden(true)
	h.tt.Frame()
	tHide := h.a.detail.flowTime
	h.tt.Advance(1200 * time.Millisecond)
	if h.a.detail.flowTime != tHide {
		t.Fatalf("窗口隐藏后背景还在动：%v → %v", tHide, h.a.detail.flowTime)
	}
	h.tt.SetWindowHidden(false)
	h.tt.Frame()
	h.tt.Advance(600 * time.Millisecond)
	if h.a.detail.flowTime <= tHide {
		t.Fatalf("窗口恢复显示后没有继续流动：%v", h.a.detail.flowTime)
	}

	// 4. 背景随页面一起上移，滚出视野时停下，滚回顶部后恢复流动
	h.tt.Wheel(600, 400, 0, 1400)
	h.tt.Advance(time.Second)
	h.until("背景滚出视野", func() bool {
		return h.a.detail.scroll.Y >= 720
	})
	scrolledImg := h.tt.Image()
	bgPix := scrolledImg.RGBAAt(2, 200)
	// 左边缘 x=2 在侧栏左侧空白外，没有列表行遮挡，背景滚走后应露出纯底色
	if topLeft := scrolledImg.RGBAAt(2, 80); topLeft != bgPix {
		t.Fatalf("下滑后顶部左缘未露出干净底色：%v vs %v", topLeft, bgPix)
	}
	if sigScroll := backdropSignature(scrolledImg); sigScroll == sig1 {
		t.Fatalf("下滑后背景仍停留在顶部采样区域：%v", sigScroll)
	}
	tScroll := h.a.detail.flowTime
	h.tt.Advance(1200 * time.Millisecond)
	if h.a.detail.flowTime != tScroll {
		t.Fatalf("背景滚出视野后还在动：%v → %v", tScroll, h.a.detail.flowTime)
	}
	h.tt.Wheel(600, 400, 0, -2000)
	h.tt.Advance(time.Second)
	h.until("滚回顶部", func() bool {
		return h.a.detail.scroll.Y == 0
	})
	tBack := h.a.detail.flowTime
	h.tt.Advance(600 * time.Millisecond)
	if h.a.detail.flowTime <= tBack {
		t.Fatalf("滚回顶部后没有恢复流动：%v → %v", tBack, h.a.detail.flowTime)
	}
	if backImg := h.tt.Image(); backImg.RGBAAt(2, 80) == bgPix {
		t.Fatalf("滚回顶部后背景没有回到顶部：%v", backImg.RGBAAt(2, 80))
	}

	// 5. 系统开启减少动画时停下
	h.tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.tt.Frame()
	tReduced := h.a.detail.flowTime
	h.tt.Advance(1200 * time.Millisecond)
	if h.a.detail.flowTime != tReduced {
		t.Fatalf("减少动画时背景还在动：%v → %v", tReduced, h.a.detail.flowTime)
	}
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.tt.Frame()

	// 6. 设置 › 外观 开关关闭后持久化并停止流动，再打开恢复流动
	h.openSettings("外观")
	if h.tt.HasText("（还没做）") {
		t.Errorf("外观页仍留有「（还没做）」文案")
	}
	h.clickSettingControl("详情页流动背景")
	if h.a.cfg.flowBackdrop() {
		t.Fatal("点关闭后配置仍为开启")
	}
	if reloaded := loadConfig(filepath.Dir(h.a.cfg.path)); reloaded.flowBackdrop() {
		t.Error("关闭详情页流动背景后未写入配置")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情页", func() bool { return h.a.section == sectionLib && h.a.detail != nil })
	tOff := h.a.detail.flowTime
	sigOff := backdropSignature(h.tt.Image())
	h.tt.Advance(1200 * time.Millisecond)
	if h.a.detail.flowTime != tOff || backdropSignature(h.tt.Image()) != sigOff {
		t.Fatalf("关闭设置开关后背景还在动：%v → %v", tOff, h.a.detail.flowTime)
	}

	h.openSettings("外观")
	h.clickSettingControl("详情页流动背景")
	if !h.a.cfg.flowBackdrop() {
		t.Fatal("重新打开后配置仍为关闭")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("再次回到详情页", func() bool { return h.a.section == sectionLib && h.a.detail != nil })
	h.tt.Advance(600 * time.Millisecond)
	if h.a.detail.flowTime <= tOff {
		t.Fatalf("重新打开开关后流动背景没有恢复：%v → %v", tOff, h.a.detail.flowTime)
	}
}

// Kage 着色器路径（flowShader）在不同时刻下可正常绘制且画面随时间推进。
func TestDetailFlowShaderOnCPU(t *testing.T) {
	flowShaderOnCPU = true
	defer func() { flowShaderOnCPU = false }()

	pal := flowPalette{
		colors:  [4][3]float32{{0.15, 0.2, 0.45}, {0.7, 0.25, 0.3}, {0.2, 0.65, 0.6}, {0.72, 0.68, 0.25}},
		weights: [4]float32{0.25, 0.25, 0.25, 0.25},
		ok:      true,
	}
	render := func(ft float32) *image.RGBA {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).Fill().Background(ui.Hex("#0b0b0d")).Draw(func(p *ui.Painter, box ui.Rect) {
				paintFlowShader(p, box, pal, ft, 0.6)
			})
		}, 120, 80)
		tt.Frame()
		return tt.Image()
	}
	a, b := render(0), render(2.5)
	var diff int
	for i := range a.Pix {
		d := int(a.Pix[i]) - int(b.Pix[i])
		if d < 0 {
			d = -d
		}
		if d > 4 {
			diff++
		}
	}
	if diff == 0 {
		t.Error("flowShader 在不同时刻输出的图像完全相同")
	}
}

// 详情页流动背景与设置开关截图自查：SUKIMI_UI_ARTIFACTS=目录 go test -run DetailBackdropVisual
func TestDetailBackdropVisual(t *testing.T) {
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("只在导出界面截图时运行")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	defer func() { flowShaderOnCPU = false }()

	h := newHarness(t, "NONE", nil, "")
	target := "虚构作品 1"
	if err := useDemoData(h.fake, demoDataDir); err == nil {
		target = "超时空打工姬！"
	}
	h.tt.SetSize(1280, 800)
	h.connect()
	h.until("封面", func() bool { return len(h.a.mangas) > 0 && h.a.mangas[0].image != nil })
	h.click(target)
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.tt.Advance(600 * time.Millisecond)

	save := func(name string, withShader bool) {
		if withShader {
			flowShaderOnCPU = true
			h.tt.Advance(40 * time.Millisecond)
			defer func() { flowShaderOnCPU = false }()
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	h.tt.SetDark(true)
	h.tt.Frame()
	save("detail-flow-dark-t0", true)
	h.tt.Advance(4 * time.Second)
	save("detail-flow-dark-t1", true)

	h.tt.Wheel(600, 400, 0, 420)
	h.tt.Advance(time.Second)
	save("detail-flow-dark-scrolled", true)
	h.tt.Wheel(600, 400, 0, -600)
	h.tt.Advance(time.Second)

	h.tt.SetDark(false)
	h.tt.Frame()
	save("detail-flow-light-t1", true)

	h.openSettings("外观")
	h.tt.Advance(300 * time.Millisecond)
	save("settings-look-flow-switch", false)
}
