package app

import (
	"image"
	"math"
	"slices"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// bookPose 是连接页左侧书页跟着表单摆出的姿态。
type bookPose uint8

const (
	bookIdle   bookPose = iota
	bookFocus           // 在输入框里：书页向表单张开
	bookBusy            // 连接中：一页页来回翻
	bookFailed          // 失败：合上、后两页褪色、整摞抖一下
)

// 舞台按设计稿的 460×600 取坐标。书页的场景单位是图标画板的单位，
// 画到屏上一个单位是 0.75 DIP，三页书约占 300×300。
const (
	bookStageW = 460
	bookStageH = 600
	bookUnit   = 0.75
	bookEyeAt  = 1400 // 相机到原点的距离，场景单位
)

var (
	bookPoseSpring = ui.Animation{Spring: ui.SpringOptions{Stiffness: 170, Damping: 17}}
	bookSlowSpring = ui.Animation{Spring: ui.SpringOptions{Stiffness: 60, Damping: 14}}
	bookDragHold   = ui.Animation{Spring: ui.SpringOptions{Stiffness: 260, Damping: 30}}
	bookDragBack   = ui.Animation{Spring: ui.SpringOptions{Stiffness: 40, Damping: 11}}
	bookRise       = ui.CubicBezier(0.22, 1, 0.36, 1)
)

// 三页的场景参数，从前往后。
var (
	bookPivot  = [2]float32{-92, -132}        // 翻动、倾斜都绕书脊下端这一点
	bookDepth  = [3]float32{16, 0, -16}       // 前后错开的距离
	bookDeal   = [3]float32{0.31, 0.18, 0.05} // 进场时后页先落下（秒）
	bookRiffle = [3]float32{0, 0.12, 0.24}    // 翻动的相位差（秒）
	// 聚焦时各页张开到的位置：x、y、z、绕 z、绕 y（度）
	bookOpen = [3][5]float32{{0, 0, 6, 0, 0}, {13, 5, 0, -3, -6}, {32, 8, -8, -7, -12}}
	// 不透明画法里各页随指针错开的幅度：x、y（DIP）和转角（度），前页最大
	bookParallax = [3][3]float32{{15, 10, 1.2}, {9, 6, 0.6}, {4, 3, 0}}
)

// bookMotion 是一个连接页里书页的全部动态。弹簧都是 ui.Animated，
// 随时间走的进场、漂浮、翻动和抖动在绘制时按 p.Now() 算。
type bookMotion struct {
	open, failed, fade, riff *ui.Animated
	hx, hy                   *ui.Animated // 指针在窗口里的位置，-1…1
	yaw, pitch               *ui.Animated // 拖动转的视角（度）

	pose       bookPose
	start      time.Time // 进场开始，第一次绘制时记
	shakeAt    time.Time
	shakeArmed bool
	dragFrom   ui.Point
	dragging   bool

	glass   *bookGlass
	repaint func()
}

// bookScene 是一帧里书页的姿态，玻璃和不透明画法共用。
type bookScene struct {
	pages     [3]bookPageAt
	lean      float32 // 整摞绕书脊转的角度（度，逆时针为正）
	float     float32 // 漂浮的高度，0…12
	shake     float32
	yaw       float32
	pitch     float32
	hx, hy    float32
	open, bad float32
	riffle    float32 // 第一页翻动的幅度，地上的影子跟着它
	since     float32 // 进场以来的秒数
}

type bookPageAt struct {
	x, y, z, rz, ry float32
	shown           float32 // 进场的进度，0…1
	fade            float32
}

func newBookMotion() *bookMotion {
	return &bookMotion{
		hx:    ui.NewAnimated(0, bookSlowSpring),
		hy:    ui.NewAnimated(0, bookSlowSpring),
		yaw:   ui.NewAnimated(0, bookDragBack),
		pitch: ui.NewAnimated(0, bookDragBack),
	}
}

// follow 让书页跟着 pose 换姿态。要在 stage 之后、pose 读到的元素都建好以后调用。
func (bm *bookMotion) follow(pose func() bookPose) {
	is := func(want bookPose) func() float32 { return func() float32 { return b2f(pose() == want) } }
	bm.open = ui.AnimateTo(is(bookFocus), bookPoseSpring)
	bm.failed = ui.AnimateTo(is(bookFailed), bookPoseSpring)
	bm.fade = ui.AnimateTo(is(bookFailed), bookSlowSpring)
	bm.riff = ui.AnimateTo(is(bookBusy), bookSlowSpring)
	ui.Effect(func() {
		p := pose()
		if p == bookFailed && bm.pose != bookFailed {
			bm.shakeArmed = true
		}
		bm.pose = p
		for _, v := range [...]*ui.Animated{bm.open, bm.failed, bm.fade, bm.riff, bm.hx, bm.hy, bm.yaw, bm.pitch} {
			v.Get()
		}
		bm.repaint()
	})
}

// point 记下指针在窗口里的位置；w、h 为零表示指针离开了窗口。
func (bm *bookMotion) point(x, y, w, h float32) {
	if w <= 0 || h <= 0 || kitPrefs().ReduceMotion {
		bm.hx.Set(0)
		bm.hy.Set(0)
		return
	}
	bm.hx.Set(clampf((x/w-0.5)*2, -1, 1))
	bm.hy.Set(clampf((y/h-0.5)*2, -1, 1))
}

func clampf(v, lo, hi float32) float32 { return max(lo, min(hi, v)) }

// drag 按住书页拖动时转视角，松手弹回。只有玻璃画法转得动。
func (bm *bookMotion) drag(ev ui.PointerEvent) {
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 || bm.glass == nil || !bm.glass.drawn {
			return
		}
		bm.dragging, bm.dragFrom = true, ev.Window
	case ui.PointerMove:
		if !bm.dragging {
			return
		}
		dx, dy := ev.Window.X-bm.dragFrom.X, ev.Window.Y-bm.dragFrom.Y
		bm.yaw.Animate(clampf(-dx*0.35, -75, 75), bookDragHold)
		bm.pitch.Animate(clampf(dy*0.25, -35, 35), bookDragHold)
	case ui.PointerRelease, ui.PointerCancel:
		if bm.dragging {
			bm.dragging = false
			bm.yaw.Animate(0, bookDragBack)
			bm.pitch.Animate(0, bookDragBack)
		}
	}
}

// stage 是画书页的元素，宽 bookStageW，场景在它里面垂直居中。
func (bm *bookMotion) stage() ui.Element {
	el := ui.Box().Draw(func(p *ui.Painter, r ui.Rect) { bm.paint(p, r) }).OnPointer(bm.drag)
	bm.repaint = el.Repaint
	return el
}

func (bm *bookMotion) scene(now time.Time, reduce bool) bookScene {
	if bm.start.IsZero() {
		bm.start = now
	}
	if bm.shakeArmed {
		bm.shakeArmed, bm.shakeAt = false, now
	}
	since := float32(now.Sub(bm.start).Seconds())
	if reduce {
		since = 60 // 减少动态效果时不进场，光晕和影子直接就位
	}
	sc := bookScene{
		open: bm.open.Peek(), bad: bm.failed.Peek(),
		hx: bm.hx.Peek(), hy: bm.hy.Peek(), since: since,
	}
	riff := bm.riff.Peek()
	if reduce {
		riff = 0
	} else {
		sc.float = 12 * float32(0.5-0.5*math.Cos(2*math.Pi*float64(since)/12))
		if !bm.shakeAt.IsZero() {
			if t := now.Sub(bm.shakeAt).Seconds(); t < 0.9 {
				sc.shake = float32(9 * math.Exp(-t*6) * math.Sin(t*38))
			}
		}
	}
	sc.lean = -5*sc.open + 3*sc.bad
	fade := bm.fade.Peek()
	clock := float64(now.UnixNano()%int64(time.Hour)) / 1e9
	for i := range sc.pages {
		k := float32(1)
		if !reduce {
			k = clampf(since-bookDeal[i], 0, 1)
		}
		e := 1 - float32(math.Pow(float64(1-k), 4))
		// 翻动：40% 处翻到最高，再慢慢落回
		ph := math.Mod(clock-float64(bookRiffle[i]), 1)
		var bb float64
		if ph < 0.4 {
			bb = math.Sin(ph / 0.4 * math.Pi / 2)
		} else {
			bb = math.Cos((ph - 0.4) / 0.6 * math.Pi / 2)
		}
		b := float32(bb*bb) * riff
		if i == 0 {
			sc.riffle = b
		}
		o := bookOpen[i]
		pg := bookPageAt{
			x:     o[0]*sc.open + 8*b - (1-e)*93,
			y:     o[1]*sc.open + 19*b - (1-e)*107,
			z:     bookDepth[i] + o[2]*sc.open + 12*b + (1-e)*30,
			rz:    o[3]*sc.open - 7*b + (1-e)*26,
			ry:    o[4] * sc.open,
			shown: e,
		}
		if i == 0 {
			pg.y -= 7 * sc.bad
		} else {
			pg.fade = fade
		}
		sc.pages[i] = pg
	}
	sc.yaw = sc.hx*14 + bm.yaw.Peek()
	sc.pitch = -sc.hy*8 + bm.pitch.Peek()
	return sc
}

// moving 报告除了漂浮以外还有没有随时间走的动画。
func (bm *bookMotion) moving(sc bookScene, now time.Time) bool {
	return sc.since < 1.8 || bm.riff.Peek() > 0.001 || bm.pose == bookBusy ||
		(!bm.shakeAt.IsZero() && now.Sub(bm.shakeAt) < time.Second)
}

func (bm *bookMotion) paint(p *ui.Painter, r ui.Rect) {
	prefs := kitPainterPrefs(p)
	reduce := p.ReduceMotion() || prefs.ReduceMotion
	now := p.Now()
	sc := bm.scene(now, reduce)
	dark := p.Theme().Dark
	ox, oy := r.X+(r.W-bookStageW)/2, r.Y+(r.H-bookStageH)/2
	paintBookGlow(p, ox, oy, sc, dark)
	// 玻璃逐像素步进，只在 GPU 上画；减少透明度和高对比度退回不透明的页
	if (p.Accelerated() || bookGlassForced) && !prefs.ReduceTransparency && !prefs.HighContrast {
		if bm.glass == nil {
			bm.glass = &bookGlass{}
		}
		bm.glass.paint(p, ui.Rect{X: ox, Y: oy, W: bookStageW, H: bookStageH}, sc, dark)
	} else {
		if bm.glass != nil {
			bm.glass.drawn = false
		}
		paintBookFlat(p, ox, oy, sc, dark)
	}
	if reduce {
		return
	}
	if bm.moving(sc, now) {
		p.AnimationFrame()
	} else {
		// 只剩 12 秒一个来回的漂浮，30 帧就够顺
		p.AnimationFrameRate(30)
	}
}

func paintBookGlow(p *ui.Painter, ox, oy float32, sc bookScene, dark bool) {
	a := pickAlpha(dark, 0.13, 0.30) * easeOut(sc.since/1.6)
	if a <= 0 {
		return
	}
	glow := s.RGBA(247, 167, 155, a)
	cx, cy := ox+210-sc.hx*18, oy+320-sc.hy*12
	p.Transform(ui.Scaling(350.0/300, 1).Around(cx, cy), func() {
		p.FillRadialGradient(ui.Rect{X: cx - 300, Y: cy - 300, W: 600, H: 600}, ui.RadialGradient{
			Stops:  []ui.GradientStop{{Color: glow}, {Color: glow.Alpha(0), At: 1}},
			Center: ui.Point{X: 0.5, Y: 0.5},
			Radius: 300,
		}, 0)
	})
}

func easeOut(t float32) float32 {
	t = clampf(t, 0, 1)
	return 1 - (1-t)*(1-t)
}

// ---- 不透明画法 ----

// paintBookFlat 把三页画成不透明的矢量页：投影、页面、一道随指针移动的高光，地上一团影子。
func paintBookFlat(p *ui.Painter, ox, oy float32, sc bookScene, dark bool) {
	shadow, shadowA := s.RGB(90, 45, 38), float32(0.22)
	if dark {
		shadow, shadowA = s.RGB(0, 0, 0), 0.55
	}
	paintBookFloor(p, ox, oy, sc, shadow, shadowA)
	// 画板到舞台：三页书放在 (78, 146) 起的 300×300 里
	art := ui.Scaling(bookUnit, bookUnit).Then(ui.Translation(ox+78, oy+146))
	px, py := ox+78+(200+bookPivot[0])*bookUnit, oy+146+(200-bookPivot[1])*bookUnit
	blurs := bookShadows()
	for i := 2; i >= 0; i-- {
		pg := sc.pages[i]
		if pg.shown <= 0.001 {
			continue
		}
		par := bookParallax[i]
		// 场景里 y 朝上、逆时针为正，屏上反过来
		m := art.Then(ui.Rotation(-pg.rz).Around(px, py)).
			Then(ui.Translation(pg.x*bookUnit, -pg.y*bookUnit)).
			Then(ui.Rotation(sc.hx*par[2]).Around(px, py)).
			Then(ui.Translation(sc.hx*par[0], sc.hy*par[1])).
			Then(ui.Rotation(-sc.lean).Around(px, py)).
			Then(ui.Translation(sc.shake*bookUnit, -sc.float*bookUnit))
		drop := m.Then(ui.Translation(-sc.hx*6, 16-sc.hy*4))
		p.Transform(drop, func() {
			pad := float32(bookShadowPad)
			p.ImageRegion(blurs[i], ui.Rect{}, ui.Rect{X: -pad, Y: -pad, W: bookArt + 2*pad, H: bookArt + 2*pad},
				ui.ImageOptions{Tint: shadow.Alpha(shadowA * pg.shown)})
		})
		p.Transform(m, func() {
			path := bookPath(i)
			col := bookFade(bookPages[i].color, pg.fade)
			p.FillPath(path, col.Alpha(pg.shown))
			if i == 0 && !dark {
				p.StrokePath(path, 2, s.RGBA(0, 0, 0, 0.10*pg.shown))
			}
			if i < 2 {
				sheen := pickAlpha(i == 0, 0.75, 0.28) * pickAlpha(dark, 0.45, 1) * (1 - sc.bad) * pg.shown
				if sheen > 0.005 {
					hi := s.RGBA(255, 255, 255, sheen)
					p.ClipPath(path, func() {
						p.FillGradient(ui.Rect{X: -60 + sc.hx*70, Y: -60 + sc.hy*40, W: 520, H: 520}, ui.LinearGradient{
							Angle: 135,
							Stops: []ui.GradientStop{{Color: hi.Alpha(0), At: 0.38}, {Color: hi, At: 0.5}, {Color: hi.Alpha(0), At: 0.62}},
						}, 0)
					})
				}
			}
		})
	}
}

// paintBookFloor 是书下面地上的一团影子：漂起来时变小变淡，张开时向右拉长，合上时收紧。
func paintBookFloor(p *ui.Painter, ox, oy float32, sc bookScene, shadow s.Color, shadowA float32) {
	in := easeOut((sc.since - 0.4) / 1.2)
	if in <= 0 {
		return
	}
	up := sc.float / 12
	sx := (1 - 0.12*up) * (1 + 0.16*sc.open) * (1 - 0.08*sc.bad) * (1 - 0.1*sc.riffle)
	sy := (1 - 0.16*up) * (1 - 0.1*sc.bad) * (1 - 0.16*sc.riffle)
	a := in * (1 - 0.32*up) * (1 - 0.28*sc.riffle)
	cx := ox + 233 + sc.hx*7 + 12*sc.open + sc.shake*bookUnit
	cy := oy + 452 + sc.hy*2
	c := shadow.Alpha(shadowA * a)
	p.Transform(ui.Scaling(sx, sy*28/230).Around(cx, cy), func() {
		p.FillRadialGradient(ui.Rect{X: cx - 115, Y: cy - 115, W: 230, H: 230}, ui.RadialGradient{
			Stops:  []ui.GradientStop{{Color: c}, {Color: c.Alpha(0), At: 1}},
			Center: ui.Point{X: 0.5, Y: 0.5},
			Radius: 115,
		}, 0)
		// 正下方压得更实的一小团
		p.FillRadialGradient(ui.Rect{X: cx - 80, Y: cy - 54, W: 106, H: 106}, ui.RadialGradient{
			Stops:  []ui.GradientStop{{Color: shadow.Alpha(shadowA * a * 0.9)}, {Color: c.Alpha(0), At: 1}},
			Center: ui.Point{X: 0.5, Y: 0.5},
			Radius: 53,
		}, 0)
	})
}

// bookFade 把不透明色褪到接近灰并略压暗，k 为 0 时不变。
func bookFade(c s.Color, k float32) s.Color {
	if k <= 0 {
		return c
	}
	k *= 0.8
	l := 0.2126*float32(c.R) + 0.7152*float32(c.G) + 0.0722*float32(c.B)
	mix := func(v uint8) uint8 {
		return uint8(clampf((float32(v)+(l-float32(v))*k)*(1-0.1*k/0.8), 0, 255))
	}
	return s.RGB(mix(c.R), mix(c.G), mix(c.B))
}

// 投影的位图：页面轮廓糊开后的灰度，四周留出糊开的余量（画板单位）。
const (
	bookShadowPad = 40
	bookShadowRes = 120 // 位图边长（像素），覆盖画板加余量
)

var (
	bookShadowOnce sync.Once
	bookShadowBmp  [3]*ui.Bitmap
)

func bookShadows() [3]*ui.Bitmap {
	bookShadowOnce.Do(func() {
		for i := range bookShadowBmp {
			bookShadowBmp[i] = ui.NewBitmap(blurredPage(i))
		}
	})
	return bookShadowBmp
}

// blurredPage 把页面轮廓画到带余量的小图上，三遍盒式模糊近似 σ≈13 单位的高斯。
func blurredPage(page int) *image.RGBA {
	n := bookShadowRes
	inner := int(math.Round(float64(n) * bookArt / (bookArt + 2*bookShadowPad)))
	off := (n - inner) / 2
	cov := bookCoverage(page, inner)
	a := make([]float32, n*n)
	for y := range inner {
		for x := range inner {
			a[(y+off)*n+x+off] = float32(cov[y*inner+x])
		}
	}
	unit := float64(bookArt+2*bookShadowPad) / float64(n)
	r := max(1, int(math.Round(13/unit*math.Sqrt(3)/1.73)))
	tmp := slices.Clone(a)
	for range 3 {
		boxBlur(a, tmp, n, r, 1, n)
		boxBlur(tmp, a, n, r, n, 1)
	}
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for i, v := range a {
		b := uint8(clampf(v*255, 0, 255))
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = b, b, b, b
	}
	return img
}

// boxBlur 沿一个方向做半径 r 的均值模糊：step 是沿该方向相邻像素的下标差，lane 是相邻两行的下标差。
func boxBlur(src, dst []float32, n, r, step, lane int) {
	w := float32(2*r + 1)
	for l := range n {
		base := l * lane
		var sum float32
		at := func(i int) float32 {
			if i < 0 || i >= n {
				return 0
			}
			return src[base+i*step]
		}
		for i := -r; i <= r; i++ {
			sum += at(i)
		}
		for i := range n {
			dst[base+i*step] = sum / w
			sum += at(i+r+1) - at(i-r)
		}
	}
}

// ---- 玻璃画法 ----

// bookGlass 把着色器画进一张低一些分辨率的画布，参数没变的帧直接贴上一帧的图。
type bookGlass struct {
	cv    *ui.Canvas
	key   []float32
	vals  *shader.Values
	drawn bool
}

// bookGlassForced 让录屏走玻璃画法：录制器在 GPU 上出帧，却不报告 Accelerated。
var bookGlassForced = false

// bookGlassRes 是画布相对屏幕像素的分辨率：玻璃边缘本就柔，四分之三看不出差别，省近一半像素。
const bookGlassRes = 0.75

func (g *bookGlass) paint(p *ui.Painter, box ui.Rect, sc bookScene, dark bool) {
	scale := min(p.Scale(), 2) * bookGlassRes
	w, h := int(math.Round(float64(box.W*scale))), int(math.Round(float64(box.H*scale)))
	if g.vals == nil {
		g.vals = bookGlassShader.NewValues()
	}
	if cw, ch := 0, 0; g.cv != nil {
		cw, ch = g.cv.Size()
		if cw != w || ch != h {
			g.cv = nil
		}
	}
	if g.cv == nil {
		g.cv, g.key = ui.NewCanvas(w, h), nil
	}
	bg := p.Theme().Resolve(s.Palette.Background)
	key := bookGlassKey(sc, dark, bg)
	if !slices.Equal(key, g.key) {
		g.key = key
		g.setUniforms(sc, dark, bg)
		far, near := bookSDF()
		g.cv.Draw(p, func(cp *ui.Painter) {
			bookGlassShader.Draw(cp, ui.Rect{W: float32(w), H: float32(h)}, shader.Options{Values: g.vals, Images: [4]*ui.Bitmap{far, near}})
		})
	}
	p.Image(g.cv.Bitmap(), box, ui.FillBox)
	g.drawn = true
}

func bookGlassKey(sc bookScene, dark bool, bg s.Color) []float32 {
	k := []float32{sc.lean, sc.float, sc.shake, sc.yaw, sc.pitch, b2f(dark), float32(bg.R), float32(bg.G), float32(bg.B)}
	for _, pg := range sc.pages {
		k = append(k, pg.x, pg.y, pg.z, pg.rz, pg.ry, pg.shown, pg.fade)
	}
	return k
}

func (g *bookGlass) setUniforms(sc bookScene, dark bool, bg s.Color) {
	const d2r = math.Pi / 180
	rl := rotZ(float64(sc.lean) * d2r)
	var rt, org, col [27]float32
	vis, fade := [3]float32{}, [3]float32{}
	pl := [3]float32{bookPivot[0], bookPivot[1], 0}
	for i, pg := range sc.pages {
		rp := mul3(rotZ(float64(pg.rz)*d2r), rotY(float64(pg.ry)*d2r))
		r := mul3(rl, rp)
		copy(rt[i*9:], r[:])
		rpl := mulv(rp, pl)
		in := mulv(rl, [3]float32{pg.x - rpl[0], pg.y - rpl[1], pg.z - rpl[2]})
		org[i*3] = pl[0] + in[0] + sc.shake
		org[i*3+1] = pl[1] + in[1] + sc.float
		org[i*3+2] = pl[2] + in[2]
		c := bookPages[i].color
		col[i*3], col[i*3+1], col[i*3+2] = srgbToLinear(c.R), srgbToLinear(c.G), srgbToLinear(c.B)
		vis[i], fade[i] = pg.shown, pg.fade
	}
	body, amb := [3]float32{0.6, 0.4, 0.5}, float32(0.6)
	if dark {
		// 深色背景透过玻璃几乎是黑的，照搬浅色的透明度书页会发灰发闷；
		// 深色下页身更实、底光更亮，颜色靠书页自己撑起来
		body, amb = [3]float32{0.8, 0.82, 0.84}, 0.88
	}
	yaw, pit := float64(sc.yaw)*d2r, float64(sc.pitch)*d2r
	eye := [3]float32{
		float32(bookEyeAt * math.Sin(yaw) * math.Cos(pit)),
		float32(bookEyeAt * math.Sin(pit)),
		float32(bookEyeAt * math.Cos(yaw) * math.Cos(pit)),
	}
	fw := [3]float32{-eye[0] / bookEyeAt, -eye[1] / bookEyeAt, -eye[2] / bookEyeAt}
	l := float32(math.Hypot(float64(fw[2]), float64(fw[0])))
	if l == 0 {
		l = 1
	}
	right := [3]float32{-fw[2] / l, 0, fw[0] / l}
	up := [3]float32{right[1]*fw[2] - right[2]*fw[1], right[2]*fw[0] - right[0]*fw[2], right[0]*fw[1] - right[1]*fw[0]}
	g.vals.Vec3(uBookEye, eye[0], eye[1], eye[2]).
		Floats(uBookCam, right[0], right[1], right[2], up[0], up[1], up[2], fw[0], fw[1], fw[2]).
		Float(uBookFocal, 1.75).
		Floats(uBookRT, rt[:]...).
		Floats(uBookOrg, org[:9]...).
		Floats(uBookCol, col[:9]...).
		Floats(uBookBody, body[:]...).
		Floats(uBookVis, vis[:]...).
		Floats(uBookDes, fade[:]...).
		Vec3(uBookBg, srgbToLinear(bg.R), srgbToLinear(bg.G), srgbToLinear(bg.B)).
		Float(uBookDark, b2f(dark)).
		Float(uBookAmb, amb)
}

func srgbToLinear(v uint8) float32 { return float32(math.Pow(float64(v)/255, 2.2)) }

// 3×3 矩阵按行存。传给着色器时按列读，正好是转置，即从世界到页面的逆旋转。
type bookMat [9]float32

func rotZ(a float64) bookMat {
	c, s := float32(math.Cos(a)), float32(math.Sin(a))
	return bookMat{c, -s, 0, s, c, 0, 0, 0, 1}
}

func rotY(a float64) bookMat {
	c, s := float32(math.Cos(a)), float32(math.Sin(a))
	return bookMat{c, 0, s, 0, 1, 0, -s, 0, c}
}

func mul3(a, b bookMat) bookMat {
	var r bookMat
	for i := range 3 {
		for j := range 3 {
			r[i*3+j] = a[i*3]*b[j] + a[i*3+1]*b[3+j] + a[i*3+2]*b[6+j]
		}
	}
	return r
}

func mulv(a bookMat, v [3]float32) [3]float32 {
	return [3]float32{a[0]*v[0] + a[1]*v[1] + a[2]*v[2], a[3]*v[0] + a[4]*v[1] + a[5]*v[2], a[6]*v[0] + a[7]*v[1] + a[8]*v[2]}
}
