package main

import (
	"math"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	coverR = 12
	rowR   = 12
	miniR  = 4
	sheetR = 24
	// rowPadX 是列表行左右内边距：行内小封面圆角 miniR = rowR − rowPadX 同心；
	// 弹出面板左右内边距 12 + rowPadX 就是面板里所有文字的左缘，标题、说明与行文字对齐。
	// 行贴着正文左缘、只让悬停底往外伸时，外边距用 −rowPadX。
	rowPadX = 8
)

// 全应用字号仅限这五档常量（由 TestTypographyRules 静态检查约束）。
const (
	fontSmall = 12
	fontBody  = 14
	fontTitle = 16
	fontHead  = 20
	fontPage  = 30
)

// 统一页面分组标题（TestTypographyRules 禁止其他实现），间距由调用方设置。
func sectionHead(title, meta string, right func()) ui.Element {
	c := ui.Current()
	return ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Text(title).Label(locales.In(c.Locale()).CommonSectionGroup(title)).Style(style.FontSize(fontHead), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
		if meta != "" {
			ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if right != nil {
			ui.Spacer()
			right()
		}
	})
}

func countDot(s string) {
	ui.Box().Style(style.Position(style.Absolute), style.Top(-3), style.Right(-3), style.MinWidth(16), style.Height(16), style.Padding(0, 4), style.Radius(8), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Palette.Text)).
		Children(func() {
			ui.Text(s).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.Background))
		})
}

// 半透明灰底，避免铺在封面取色背景上发脏。
func fillColor(t *ui.Theme) style.Color {
	return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.22, 0.12))
}

func glassButton(b ui.Element, t *ui.Theme, on bool) ui.Element {
	g := liquid{interactive: true}
	if on {
		g.tint = glassOnTint(t)
	}
	return b.Material(g).Style(style.Background(style.Transparent), style.BorderWidth(1), style.BorderColor(style.Transparent))
}

func glassOnTint(t *ui.Theme) style.Color { return navSelected(t) }

func trackColor(t *ui.Theme) style.Color {
	return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.3, 0.2))
}

// tabsInset 是默认中号分段控件滑块离滑槽的距离；滑块圆角 = ctrlR − tabsInset，与滑槽同心。
// tabsLensRoom 是裁剪/横向滚动容器需为分段控件预留的周边余量，容纳抬起膨胀的镜片、边缘拉扯与浮影。
const (
	tabsInset    = 4
	tabsLensRoom = float32(16)
)

// capsuleTabsOpts 配置分段选择器的尺寸体系。
type capsuleTabsOpts struct {
	Size kitSize
}

type tabsMetrics struct {
	height       float32 // 滑槽高度（DIP）
	inset        float32 // 滑块离滑槽内边距（DIP），保证圆角同心
	gap          float32 // 段间距（DIP）
	padX         float32 // 每段左右内边距（DIP）
	fontSize     float32 // 字号常量（fontSmall / fontBody）
	fontWeight   int     // 固定字重，避免切换时文字跳宽
	swellWMax    float32 // 抬起横向外扩上限（DIP）
	swellHMax    float32 // 抬起纵向外扩上限（DIP）
	stretchLimit float32 // 边缘弹性拉扯上限（DIP）
	maxSquash    float32 // 边缘拉扯时滑槽最大纵向压扁（DIP）
	velStretch   float32 // 速度耦合动态拉伸上限（DIP）
	rimRatio     float32 // 折射边宽占短边比例
	rimMax       float32 // 折射边宽上限（DIP）
}

func tabsMetricsFor(sz kitSize) tabsMetrics {
	switch sz {
	case sizeSM:
		return tabsMetrics{
			height:       sizeSM.height(),
			inset:        3,
			gap:          2,
			padX:         10,
			fontSize:     fontSmall,
			fontWeight:   500,
			swellWMax:    3.5,
			swellHMax:    3.5,
			stretchLimit: 5.5,
			maxSquash:    1.6,
			velStretch:   2.5,
			rimRatio:     0.38,
			rimMax:       11,
		}
	case sizeLG:
		return tabsMetrics{
			height:       sizeLG.height(),
			inset:        4,
			gap:          3,
			padX:         16,
			fontSize:     fontBody,
			fontWeight:   600,
			swellWMax:    5.5,
			swellHMax:    5.2,
			stretchLimit: 8.5,
			maxSquash:    2.4,
			velStretch:   4.5,
			rimRatio:     0.36,
			rimMax:       16,
		}
	default:
		return tabsMetrics{
			height:       ctrlH,
			inset:        tabsInset,
			gap:          2,
			padX:         12,
			fontSize:     fontBody,
			fontWeight:   500,
			swellWMax:    4.5,
			swellHMax:    4.2,
			stretchLimit: 7.0,
			maxSquash:    2.0,
			velStretch:   3.5,
			rimRatio:     0.36,
			rimMax:       14,
		}
	}
}

// capsuleTabsWidth 估算指定尺寸分段控件的理想宽度，供空间受限面板决定是否降级折行。
func capsuleTabsWidth(sz kitSize, labels []string) float32 {
	panic(unported("controls.go:capsuleTabsWidth"))
}

const (
	capsuleHoldDelay     = 100 * time.Millisecond // 按住未选中段达到此时长后在指针处原地萌发玻璃镜片
	capsuleDragThreshold = float32(4)             // 水平拖动超过此距离进入跟手拖动
	capsuleLandFade      = 360 * time.Millisecond // 落定柔光平滑淡出时长
)

var (
	capsuleSpring      = ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.20}
	capsuleDragSpring  = ui.SpringOptions{Duration: 80 * time.Millisecond, Bounce: 0}
	capsulePressSpring = ui.SpringOptions{Duration: 240 * time.Millisecond, Bounce: 0.26}
	toggleSpring       = ui.SpringOptions{Duration: 200 * time.Millisecond, Bounce: 0.10}
)

type capsuleDragKey struct{}

type capsuleDragState struct {
	init        bool
	prevSel     int
	lastTrackW  float32
	dragging    bool
	moved       bool
	grabActive  bool
	budding     bool
	pressIdx    int
	pressTime   time.Time
	startPX     float32
	startPY     float32
	grabRatio   float32
	dragTargetX float32
	dragTargetW float32
	pillX       float32
	pillW       float32
	lastX       float32
	lastW       float32
	traveling   bool
	landedAt    time.Time
	landPos     ui.Point
	lastLightPX float32
	lastLightPY float32
	hasLightPos bool
}

type toggleDragKey struct{}

type toggleDragState struct {
	dragging bool
	moved    bool
	startOn  bool
	startPX  float32
	dragPos  float32
	rawOver  float32 // 拖动超出开关两端的像素量（DIP）
}

// rubberband 把超出边缘的拖移量渐近压进 (-limit, +limit)，初段柔和跟手、远端严格受限不会飞出轨道。
func rubberband(over, limit float32) float32 {
	if over == 0 || limit <= 0 {
		return 0
	}
	sign := float32(1)
	if over < 0 {
		sign = -1
		over = -over
	}
	return sign * (limit * over / (over + limit/0.38))
}

// stretchRect 按边缘拉伸量 stretch（负向左、正向右，上限 limit）让滑槽做守体积弹性形变：
// 被拉一端外伸 stretch，另一端轻微跟动，同时纵向微微压扁，贴近苹果液态玻璃的边缘拉扯手感。
func stretchRect(r ui.Rect, stretch, limit, maxSquash float32) ui.Rect {
	if stretch == 0 || limit <= 0 {
		return r
	}
	u := min(float32(math.Abs(float64(stretch)))/limit, 1)
	sq := maxSquash * u
	out := r
	if stretch > 0 {
		out.X += 0.16 * stretch
		out.W += 0.84 * stretch
	} else {
		out.X += stretch
		out.W -= 0.84 * stretch
	}
	out.Y += sq * 0.5
	out.H = max(out.H-sq, 2)
	return out
}

func nearestSegIndex(spans []struct{ x, w float32 }, x float32) int {
	best, bestDist := -1, float32(math.Inf(1))
	for i, sp := range spans {
		if sp.w <= 0 {
			continue
		}
		if x >= sp.x && x <= sp.x+sp.w {
			return i
		}
		d := float32(math.Abs(float64(x - (sp.x + sp.w*0.5))))
		if d < bestDist {
			bestDist, best = d, i
		}
	}
	return best
}

// mygo 自带 Segmented 圆角随主题固定，故用 SegmentedBase 自绘胶囊分段控件。
// 支持点击切换、水平拖动、未选中段长按原地萌发玻璃镜片与边缘弹性拉伸：
// 透镜的形状（膨胀、速度拉伸、边缘橡皮筋）、材质（静息态与折射态统一轮廓）、
// 文字（按透镜边界同帧空间切色）与光照（指针追光、方向性倒角高光、落定柔光）连续同步。
func capsuleTabs(selected *int, labels ...string) ui.Element {
	return capsuleTabsWith(selected, capsuleTabsOpts{}, labels...)
}

func capsuleTabsWith(selected *int, opts capsuleTabsOpts, labels ...string) ui.Element {
	panic(unported("controls.go:capsuleTabsWith"))
}

// 表单与对话框里的勾选框行：委托给 Sukimi UI Kit 的 kitCheckRow，保持 6 DIP 柔角方框与弹簧勾选动效。
func checkRow(key, label, hint string, on, off bool, extra func()) ui.Element {
	return kitCheckRow(key, label, hint, on, off, extra)
}

func pill(label string, icon *ui.SVG) ui.Element {
	return kitButton(label, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Icon: icon})
}

func softButton(label string) ui.Element {
	return kitButton(label, kitButtonOpts{Variant: btnGlass, Size: sizeSM})
}

func iconPill(label string, icon *ui.SVG) ui.Element {
	return kitIconButton(label, icon, kitButtonOpts{Variant: btnGlass, Size: sizeMD})
}

func pickBarNeedsCompact(width, widest float32, status, selectAll string, actions []string) bool {
	panic(unported("controls.go:pickBarNeedsCompact"))
}

// toggle 是全应用的开关：静息时滑块打开取 AccentText（避免暗色下与近白强调色糊在一起），
// 支持点击与水平拖动；按下、拖动或切换滑动中抬起拉长为玻璃镜片，拉到边缘时滑槽一起做有界弹性拉伸。
// on 读当前值，set 只在用户改动时调用。
func toggle(on func() bool, set func(bool)) ui.Element {
	const stretchLimit = float32(5.5)
	c := ui.Current()
	t := c.Theme()
	rtl := c.Direction() == ui.RightToLeft
	reduce := kitPrefs().ReduceMotion

	sw := ui.ButtonBase().Role(ui.RoleSwitch).Checked(on).Style(style.Width(t.Space(9)), style.Height(t.Space(5)),
		style.Radius(t.Space(2.5)), style.Background(style.Transparent), style.NoShrink(true))
	knob := ui.NewAnimated(float32(b2i(ui.Untrack(on))), ui.Animation{Spring: toggleSpring})
	stretch := ui.NewAnimated(0, ui.Animation{Spring: toggleSpring})
	lift := ui.NewAnimated(0, ui.Animation{Duration: 120 * time.Millisecond})
	held := ui.NewSignal(false)
	st := &toggleDragState{}
	// dropped 是拖到开关范围内松手时要落的值：引擎在松手回调之后还会触发点击。
	var dropped *bool

	rest := func() {
		target := float32(b2i(ui.Untrack(on)))
		if reduce {
			knob.Jump(target)
			stretch.Jump(0)
			return
		}
		knob.Set(target)
		stretch.Set(0)
	}
	commit := func(v bool) {
		if v != ui.Untrack(on) {
			set(v)
			touch()
		}
		rest()
	}
	sw.OnPress(held.Set)
	sw.OnClick(func() {
		if dropped != nil {
			v := *dropped
			dropped = nil
			commit(v)
			return
		}
		commit(!ui.Untrack(on))
	})
	sw.OnPointer(func(e ui.PointerEvent) {
		b := sw.LayoutBounds()
		switch e.Kind {
		case ui.PointerPress:
			dropped = nil
			if e.Button != 0 {
				return
			}
			v := ui.Untrack(on)
			*st = toggleDragState{dragging: true, startOn: v, startPX: e.X, dragPos: float32(b2i(v))}
		case ui.PointerMove:
			if !st.dragging {
				return
			}
			if math.Abs(float64(e.X-st.startPX)) >= 3 {
				st.moved = true
			}
			if !st.moved {
				return
			}
			span := b.W - b.H
			if span <= 0 {
				span = t.Space(4)
			}
			delta := (e.X - st.startPX) / span
			if rtl {
				delta = -delta
			}
			raw := float32(b2i(st.startOn)) + delta
			st.dragPos = min(max(raw, 0), 1)
			var over float32
			if raw < 0 {
				over = raw * span
			} else if raw > 1 {
				over = (raw - 1) * span
			}
			if rtl {
				over = -over
			}
			knob.Jump(st.dragPos)
			if !reduce {
				stretch.Jump(rubberband(over, stretchLimit))
			}
		case ui.PointerRelease, ui.PointerCancel:
			moved, want := st.dragging && st.moved, st.dragPos >= 0.5
			*st = toggleDragState{}
			if !moved {
				return
			}
			switch {
			case e.Kind == ui.PointerCancel:
				rest()
			case e.X >= 0 && e.X < b.W && e.Y >= 0 && e.Y < b.H:
				dropped = &want
			default:
				commit(want)
			}
		}
	})
	// 值被别处改了（保存失败回滚、另一端同步）时滑块跟过去。
	ui.Watch(on, func(bool, bool) {
		if !st.dragging {
			rest()
		}
	})
	ui.Effect(func() {
		pos, s := knob.Get(), stretch.Get()
		moving := !reduce && ((pos > 0.02 && pos < 0.98) || math.Abs(float64(s)) > 0.2)
		target := float32(b2i(held.Get() || moving))
		if reduce {
			lift.Jump(target)
		} else {
			lift.Set(target)
		}
	})
	ui.Effect(func() {
		on()
		knob.Get()
		stretch.Get()
		lift.Get()
		sw.Repaint()
	})

	off := t.Border.Mix(t.Text, 0.15)
	return sw.Draw(func(p *ui.Painter, r ui.Rect) {
		clamped := min(max(knob.Peek(), 0), 1)
		pull, up := stretch.Peek(), lift.Peek()
		trackCol := off.Mix(t.Accent, clamped)
		knobCol := style.RGB(255, 255, 255).Mix(t.AccentText, clamped)
		stretchU := min(float32(math.Abs(float64(pull)))/stretchLimit, 1)
		tr := stretchRect(r, pull, stretchLimit, 1.8)
		p.Fill(tr, trackCol, tr.H*0.5)
		if kitPainterPrefs(p).HighContrast {
			p.Border(tr, kitTokensFor(t, true).Border, 1, tr.H*0.5)
		}

		in := t.Space(0.5)
		d := max(tr.H-2*in, 4)
		at := clamped
		if rtl {
			at = 1 - at
		}
		cx := tr.X + in + d/2 + at*max(tr.W-tr.H, 0)
		cy := tr.Y + tr.H/2
		kind := sliderLensMode(p)
		growW, growH := 7*up, 4*up
		if kind == sliderLensSolid {
			growW, growH = 3*up, 0.5*up
		}
		kw := d + growW + 2.5*stretchU
		kh := max(d+growH-1.2*stretchU, 4)
		k := ui.Rect{X: cx - kw/2, Y: cy - kh/2, W: kw, H: kh}
		rad := kh / 2
		solidA := float32(1)
		if kind != sliderLensSolid {
			solidA = 1 - up
		}
		if solidA > 0.005 {
			p.Shadow(k, rad, 0, 1, 3, 0, style.RGBA(0, 0, 0, 0.25*solidA))
			p.Fill(k, knobCol.Alpha(solidA), rad)
		}
		if up > 0.004 && kind != sliderLensSolid {
			paintSliderLens(p, sliderLensParams{
				box:        k,
				lift:       up,
				zoom:       0.10,
				rimRatio:   0.42,
				rimMax:     10,
				shiftRatio: 0.90,
				dispersion: 0.18,
			})
		}
	})
}

func sliderFraction(v, lo, hi float64) float32 {
	if hi <= lo {
		return 0
	}
	return float32(max(0, min(1, (v-lo)/(hi-lo))))
}

// slider 是全应用的数值滑条：按下拖动时滑块抬起放大为玻璃镜片折射轨道，
// 拉到两端极限时滑槽与滑块一起做有界弹性拉伸，松手回弹。
func slider(value *float64, lo, hi float64) ui.Element {
	panic(unported("controls.go:slider"))
}
