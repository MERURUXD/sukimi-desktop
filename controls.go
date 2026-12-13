package main

import (
	"math"
	"strings"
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
	tint := style.Transparent
	if on {
		tint = glassOnTint(t)
	}
	return tintedGlassButton(b, tint)
}

func tintedGlassButton(b ui.Element, tint style.Color) ui.Element {
	g := liquid{interactive: true, role: glassClear, tint: tint}
	return b.Material(g).Style(style.Background(style.Transparent), style.BorderWidth(1), style.BorderColor(style.Transparent))
}

// glassToggle 是选中态会变的 glassButton：材质跟着 on 换。
func glassToggle(b ui.Element, t *ui.Theme, on func() bool) ui.Element {
	ui.Effect(func() { glassButton(b, t, on()) })
	return b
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
	tabsCountGap = float32(5) // 名称与次级数量之间
)

// capsuleTabsOpts 配置分段选择器的尺寸体系。
type capsuleTabsOpts struct {
	Size kitSize
	// TrailingCount 把标签末尾的「 数字」画成次级数量（字号与颜色各弱一档）。
	// 完整标签仍是读屏文字，也是放不下时带省略号的显示。
	TrailingCount bool
	// Fill 让各段等分容器宽度（面板里一行只放这一个控件时），默认按文字宽。
	Fill bool
	// FitText 配合 Fill：各段先按文字宽，再平分剩下的宽，长的译文不会被等分挤出省略号。
	FitText bool
}

// splitTrailingCount 拆出标签末尾以空格隔开的数字（可带千分位），拆不出时 count 为空。
func splitTrailingCount(label string) (name, count string) {
	i := strings.LastIndexByte(label, ' ')
	if i <= 0 || i == len(label)-1 {
		return label, ""
	}
	tail := label[i+1:]
	digit := false
	for _, r := range tail {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r == ',' || r == '.' || r == '\u00a0' || r == '\u202f':
		default:
			return label, ""
		}
	}
	if !digit {
		return label, ""
	}
	return strings.TrimRight(label[:i], " "), tail
}

// tabsTrackColor 是分段控件的滑槽：比输入框底色淡，只托住滑块、不和页面抢层次。
func tabsTrackColor(t *ui.Theme) style.Color {
	if t.Dark {
		return style.RGBA(255, 255, 255, 0.055)
	}
	return style.RGBA(0, 0, 0, 0.045)
}

// tabsInk 是分段控件文字的四档颜色。深色下未选中名称压到 InkMuted，浅色保持接近正文才够 4.5:1；
// 数量比名称再弱一档，在滑槽底上仍不低于 4.5:1。
type tabsInk struct{ name, nameOn, count, countOn style.Color }

func tabsInkFor(tk uiTokens) tabsInk {
	if tk.Dark {
		return tabsInk{name: tk.InkMuted, nameOn: tk.Ink, count: tk.InkMuted.Mix(tk.Canvas, 0.12), countOn: tk.InkSecondary}
	}
	return tabsInk{name: tk.InkSecondary.Mix(tk.Ink, 0.25), nameOn: tk.Ink, count: tk.InkSecondary, countOn: tk.InkSecondary}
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
			inset:        2,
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
	tm := tabsMetricsFor(sz)
	attr := style.Of(style.FontSize(tm.fontSize), style.FontWeight(style.Weight(tm.fontWeight)))
	need := 2*tm.inset + tm.gap*float32(max(len(labels)-1, 0))
	for _, s := range labels {
		need += shapeText(s, attr, 0).Width + 2*tm.padX
	}
	return need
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
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk := kitTokens()
	reduce := kitPrefs().ReduceMotion
	tm := tabsMetricsFor(opts.Size)
	trackR := tm.height / 2
	segR := max(trackR-tm.inset, 2)

	sig := bridge(selected)
	parts := ui.SegmentedBase(sig)
	track := parts.Group.Style(
		style.Height(tm.height), style.Padding(tm.inset), style.Gap(tm.gap),
		style.Radius(trackR), style.Align(style.Stretch), style.NoShrink(true),
	)
	bridgeOnChange(track, selected, sig)

	segEls := make([]ui.Element, len(labels))
	segHov := make([]*ui.Animated, len(labels))
	textAttr := style.Of(style.FontSize(tm.fontSize), style.FontWeight(style.Weight(tm.fontWeight)))
	countAttr := style.Of(style.FontSize(fontSmall), style.FontWeight(style.Weight(tm.fontWeight)))
	ink := tabsInkFor(tk)
	// 放得下的标签由轨道按镜片边缘切色画出，元素里的文字透明；放不下的由元素画（带省略号）。
	type tabText struct {
		name, count string
		w           float32 // 名称、间距与数量合起来的宽
	}
	shaped := make([]tabText, len(labels))
	split := make([]*ui.Signal[bool], len(labels))
	for i, lbl := range labels {
		name, count := lbl, ""
		if opts.TrailingCount {
			name, count = splitTrailingCount(lbl)
		}
		ly := shapeText(name, textAttr, 0)
		shaped[i] = tabText{name: name, count: count, w: ly.Width}
		if count != "" {
			shaped[i].w += tabsCountGap + shapeText(count, countAttr, 0).Width
		}
		split[i] = ui.NewSignal(false)
		segHov[i] = ui.NewAnimated(0, ui.Animation{Duration: 120 * time.Millisecond})
	}

	pillX := ui.NewAnimated(0, ui.Animation{Spring: capsuleSpring})
	pillW := ui.NewAnimated(0, ui.Animation{Spring: capsuleSpring})
	stretch := ui.NewAnimated(0, ui.Animation{Spring: capsuleSpring})
	lift := ui.NewAnimated(0, ui.Animation{Spring: capsulePressSpring})
	held := ui.NewSignal(false)
	initDone := false

	spansOf := func() ([]struct{ x, w float32 }, ui.Rect) {
		tb := track.LayoutBounds()
		out := make([]struct{ x, w float32 }, len(segEls))
		if tb.W <= 0 {
			return out, tb
		}
		for i, el := range segEls {
			sb := el.LayoutBounds()
			if sb.W > 0 {
				out[i] = struct{ x, w float32 }{x: sb.X - tb.X, w: sb.W}
			}
		}
		return out, tb
	}

	syncPill := func(jump bool) {
		spans, tb := spansOf()
		idx := sig.Peek()
		if tb.W <= 0 || idx < 0 || idx >= len(spans) || spans[idx].w <= 0 {
			return
		}
		sp := spans[idx]
		if jump || reduce || !initDone {
			initDone = true
			pillX.Jump(sp.x)
			pillW.Jump(sp.w)
			stretch.Jump(0)
			return
		}
		pillX.Set(sp.x)
		pillW.Set(sp.w)
		stretch.Set(0)
	}

	var dragging, moved bool
	var startPX, grabRatio float32
	var dragTargetX, dragTargetW float32

	handlePointer := func(e ui.PointerEvent) {
		spans, tb := spansOf()
		if tb.W <= 0 || len(spans) == 0 {
			return
		}
		minEdge, maxEdge := float32(math.Inf(1)), float32(math.Inf(-1))
		for _, sp := range spans {
			if sp.w > 0 {
				minEdge = min(minEdge, sp.x)
				maxEdge = max(maxEdge, sp.x+sp.w)
			}
		}
		switch e.Kind {
		case ui.PointerPress:
			if e.Button != 0 {
				return
			}
			dragging, moved = true, false
			startPX = e.X
			idx := sig.Peek()
			curX, curW := pillX.Peek(), pillW.Peek()
			if curW <= 0 && idx >= 0 && idx < len(spans) {
				curX, curW = spans[idx].x, spans[idx].w
			}
			if curW > 0 {
				grabRatio = min(max((e.X-curX)/curW, 0.15), 0.85)
			} else {
				grabRatio = 0.5
			}
			dragTargetX, dragTargetW = curX, curW
			held.Set(true)
		case ui.PointerMove:
			if !dragging {
				return
			}
			if math.Abs(float64(e.X-startPX)) >= float64(capsuleDragThreshold) {
				moved = true
			}
			if !moved {
				return
			}
			hoverIdx := nearestSegIndex(spans, e.X)
			if hoverIdx < 0 {
				hoverIdx = sig.Peek()
			}
			wantW := spans[hoverIdx].w
			if reduce {
				pillW.Jump(wantW)
			} else {
				pillW.Set(wantW)
			}
			curW := pillW.Peek()
			if curW <= 0 {
				curW = wantW
			}
			rawX := e.X - grabRatio*curW
			minX, maxX := minEdge, max(maxEdge-curW, minEdge)
			var over, clampedX float32
			switch {
			case rawX < minX:
				over, clampedX = rawX-minX, minX
			case rawX > maxX:
				over, clampedX = rawX-maxX, maxX
			default:
				clampedX = rawX
			}
			dragTargetX, dragTargetW = clampedX, curW
			pillX.Jump(clampedX)
			if !reduce {
				stretch.Jump(rubberband(over, tm.stretchLimit))
			}
		case ui.PointerRelease, ui.PointerCancel:
			wasDrag, wasMoved := dragging, moved
			dragging, moved = false, false
			held.Set(false)
			if !wasDrag {
				return
			}
			if wasMoved && e.Kind != ui.PointerCancel {
				if idx := nearestSegIndex(spans, dragTargetX+dragTargetW*0.5); idx >= 0 && idx != sig.Peek() {
					*selected = idx
					sig.Set(idx)
					track.SetChanged()
					touch()
				}
			}
			syncPill(false)
		}
	}

	track.OnPointer(handlePointer)

	track.Children(func() {
		for i, lbl := range labels {
			i, lbl := i, lbl
			// 轨道被允许收缩时段跟着收，字按省略号截断
			seg := parts.Segment().Style(style.Padding(0, tm.padX), style.Radius(segR), style.Align(style.Center), style.Justify(style.Center), style.MinWidth(0), style.Shrink(1))
			switch {
			case opts.Fill && opts.FitText:
				seg.Style(style.Grow(1), style.Basis(style.Auto))
			case opts.Fill:
				seg.Style(style.Grow(1), style.Basis(0))
			}
			segEls[i] = seg
			seg.OnHover(func(in bool) {
				target := float32(b2i(in))
				if reduce {
					segHov[i].Jump(target)
				} else {
					segHov[i].Set(target)
				}
			})
			seg.OnPointer(func(e ui.PointerEvent) {
				tb := track.LayoutBounds()
				sb := seg.LayoutBounds()
				e.X += sb.X - tb.X
				e.Y += sb.Y - tb.Y
				handlePointer(e)
			})
			seg.Children(func() {
				fs := float32(fontBody)
				if opts.Size == sizeSM {
					fs = fontSmall
				}
				ui.Text(lbl).Style(
					style.FontSize(fs), style.FontWeight(style.Weight(tm.fontWeight)), style.SingleLine(true), style.MinWidth(0),
					style.TextColor(func() style.Color {
						if split[i].Get() {
							return style.Transparent
						}
						if sig.Get() == i {
							return tk.Ink
						}
						return ink.name.Mix(tk.Ink, 0.55*segHov[i].Get())
					}),
				)
			})
		}
	})

	trackSize := track.Size()
	ui.Watch(trackSize.Get, func(sz, _ ui.Size) {
		if sz.Width > 0 {
			spans, _ := spansOf()
			for i, sp := range spans {
				split[i].Set(sp.w > 0 && shaped[i].w <= sp.w-2*tm.padX+1.5)
			}
		}
		if sz.Width > 0 && !dragging {
			syncPill(true)
		}
	})
	// 方向键换段立即落位；点按仍走弹簧。OnKey 比分段控件自己的按键处理先跑。
	keyJump := false
	track.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd:
			keyJump = true
		}
		return false
	})
	ui.Watch(sig.Get, func(_, _ int) {
		jump := keyJump
		keyJump = false
		if !dragging {
			syncPill(jump)
		}
	})
	ui.Watch(func() float32 {
		moving := !reduce && (!pillX.Settled() || !pillW.Settled() || math.Abs(float64(stretch.Get())) > 0.35)
		return float32(b2i(held.Get() || moving))
	}, func(target, _ float32) {
		if reduce {
			lift.Jump(target)
		} else {
			lift.Set(target)
		}
	})
	ui.Effect(func() {
		sig.Get()
		trackSize.Get()
		pillX.Get()
		pillW.Get()
		stretch.Get()
		lift.Get()
		for i, h := range segHov {
			h.Get()
			split[i].Get()
		}
		track.Repaint()
	})

	paintRestPill := func(p *ui.Painter, box ui.Rect, a float32) {
		if a <= 0.005 || box.W <= 0 || box.H <= 0 {
			return
		}
		rad := min(box.W, box.H) * 0.5
		if t.Dark {
			// 只靠填充托起滑块：描边或顶沿高光在胶囊上都像多出一条线。
			p.Fill(box, style.RGBA(255, 255, 255, 0.13*a), rad)
			return
		}
		p.Shadow(box, rad, 0, 1, 2, 0, style.RGBA(0, 0, 0, 0.07*a))
		p.Fill(box, style.RGBA(255, 255, 255, a), rad)
		p.Border(box, style.RGBA(0, 0, 0, 0.05*a), 1, rad)
	}

	track.Draw(func(p *ui.Painter, r ui.Rect) {
		spans, tb := spansOf()
		idx := sig.Peek()
		stVal := stretch.Peek()
		tr := stretchRect(r, stVal, tm.stretchLimit, tm.maxSquash)
		curTrackR := min(trackR, tr.H*0.5)
		p.Fill(tr, tabsTrackColor(t), curTrackR)
		if kitPainterPrefs(p).HighContrast {
			p.Border(tr, kitTokensFor(t, true).Border, 1, curTrackR)
		}
		if len(labels) == 0 || idx < 0 || idx >= len(spans) || tb.W <= 0 || spans[idx].w <= 0 {
			return
		}
		curX, curW := pillX.Peek(), pillW.Peek()
		if !initDone || curW <= 0 {
			curX, curW = spans[idx].x, spans[idx].w
		}
		up := min(max(lift.Peek(), 0), 1.18)
		up01 := min(max(up, 0), 1)
		stretchU := min(float32(math.Abs(float64(stVal)))/tm.stretchLimit, 1)

		scaleX := float32(1)
		if r.W > 0 {
			scaleX = tr.W / r.W
		}
		hoverFade := 1 - up01
		for i, sp := range spans {
			hv := segHov[i].Peek()
			if i == idx || hv <= 0.01 || sp.w <= 0 || hoverFade <= 0.01 {
				continue
			}
			hr := ui.Rect{X: tr.X + sp.x*scaleX, Y: tr.Y + tm.inset, W: sp.w * scaleX, H: max(tr.H-2*tm.inset, 0)}
			p.Fill(hr, style.RGBA(128, 128, 128, 0.12*hv*hoverFade), min(hr.W, hr.H)*0.5)
		}

		extraW := 0.25 * float32(math.Abs(float64(stVal)))
		x := r.X + curX
		if stVal > 0 {
			x += stVal - extraW
		} else if stVal < 0 {
			x += stVal
		}
		w := max(curW+extraW, 0)
		minPillX := tr.X + tm.inset
		maxPillX := max(tr.X+tr.W-tm.inset-w, minPillX)
		x = min(max(x, minPillX), maxPillX)
		base := ui.Rect{X: x, Y: tr.Y + tm.inset, W: w, H: max(tr.H-2*tm.inset, 0)}

		kind := sliderLensMode(p)
		var dx, dy float32
		if kind == sliderLensSolid {
			dx, dy = 1.5*up01, 0.8*up01
		} else {
			dx = (min(base.W*0.10, tm.swellWMax) + 1.1*stretchU) * up
			dy = max((min(base.H*0.28, tm.swellHMax)-1.0*stretchU)*up, 0)
		}
		lensBox := ui.Rect{X: base.X - dx, Y: base.Y - dy, W: max(base.W+2*dx, 0), H: max(base.H+2*dy, 0)}
		if kind != sliderLensRegular {
			restA := float32(1)
			if kind != sliderLensSolid {
				frost := max(1-up01*1.45, 0)
				restA = frost * frost
			}
			paintRestPill(p, lensBox, restA)
		}

		splitL, splitR := lensBox.X, lensBox.X+lensBox.W
		for i, sp := range spans {
			if !split[i].Peek() {
				continue
			}
			tx := tr.X + (sp.x+(sp.w-shaped[i].w)*0.5)*scaleX
			hv := 0.50 * segHov[i].Peek() * hoverFade
			// 每段文字按镜片左右边界切成三截：镜片下用选中色，两侧用未选中色。
			paintSplit := func(draw func(style.Color), x, w float32, off, on style.Color) {
				part := func(from, to float32, col style.Color) {
					if to > from {
						p.Clip(ui.Rect{X: from, Y: tr.Y, W: to - from, H: tr.H}, 0, func() { draw(col) })
					}
				}
				left, right := x-2, x+w+2
				part(left, min(right, splitL), off)
				part(max(left, splitL), min(right, splitR), on)
				part(max(left, splitR), right, off)
			}
			nameLy := p.ShapeText(shaped[i].name, textAttr, 0)
			ty := tr.Y + (tr.H-nameLy.Height)*0.5
			paintSplit(func(col style.Color) { p.Text(nameLy, tx, ty, col) }, tx, nameLy.Width, ink.name.Mix(tk.Ink, hv), ink.nameOn)
			if shaped[i].count != "" {
				countLy := p.ShapeText(shaped[i].count, countAttr, 0)
				cy := ty
				if len(nameLy.Lines) > 0 && len(countLy.Lines) > 0 {
					cy += nameLy.Lines[0].Baseline - countLy.Lines[0].Baseline
				}
				cx := tx + nameLy.Width + tabsCountGap
				paintSplit(func(col style.Color) { p.Text(countLy, cx, cy, col) }, cx, countLy.Width, ink.count.Mix(ink.countOn, hv), ink.countOn)
			}
		}
		if kind == sliderLensRegular {
			// 连同文字采样，静止时保持原始字形，抬起时放大镜片内的笔画。
			paintRegularTabsLens(p, lensBox, up01)
		} else if up01 > 0.004 && kind != sliderLensSolid {
			paintSliderLens(p, sliderLensParams{
				box:        lensBox,
				lift:       up01,
				zoom:       0.10,
				rimRatio:   tm.rimRatio,
				rimMax:     tm.rimMax,
				shiftRatio: 0.88,
				dispersion: 0.16,
				blur:       0.75 * (1 - up01) * up01,
			})
		}
	})
	return track
}

// 表单与对话框里的勾选框行：委托给 Sukimi UI Kit 的 kitCheckRow，保持 6 DIP 柔角方框与弹簧勾选动效。
func checkRow(key, label, hint string, on, off func() bool, onToggle func(), extra func()) ui.Element {
	return kitCheckRow(key, label, hint, on, off, onToggle, extra)
}

func pill(label string, icon *ui.SVG) ui.Element {
	return kitButton(label, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Icon: icon})
}

func softButton(label string) ui.Element {
	return kitButton(label, kitButtonOpts{Variant: btnGlass, Size: sizeSM})
}

func softButtonLive(label func() string) ui.Element {
	return kitButton("", kitButtonOpts{Variant: btnGlass, Size: sizeSM, Text: label})
}

func iconPill(label string, icon *ui.SVG) ui.Element {
	return kitIconButton(label, icon, kitButtonOpts{Variant: btnGlass, Size: sizeMD})
}

func pickBarNeedsCompact(width, widest float32, status, selectAll string, actions []string) bool {
	if width < widest-60 {
		return true
	}
	statusW := shapeText(status, style.Of(style.FontSize(fontBody), style.FontWeight(600)), 0).Width
	bodyAttr := style.Of(style.FontSize(fontBody))
	selectW := shapeText(selectAll, bodyAttr, 0).Width
	required := statusW + selectW + float32(2*(barPad-1)+18+32+barBtn+4+3*6)
	for _, label := range actions {
		required += shapeText(label, bodyAttr, 0).Width + 2*14 + 6 + 15 + 6
	}
	return width < required
}

// toggle 是全应用的开关：静息时滑块打开取 AccentText（避免暗色下与近白强调色糊在一起），
// 支持点击与水平拖动；按下、拖动或切换滑动中抬起拉长为玻璃镜片，拉到边缘时滑槽一起做有界弹性拉伸。
// on 读当前值，set 只在用户改动时调用。
func toggle(on func() bool, set func(bool)) ui.Element {
	const stretchLimit = float32(5.5)
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	rtl := ui.Untrack(c.Direction) == ui.RightToLeft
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
	ui.Watch(func() float32 {
		pos, s := knob.Get(), stretch.Get()
		moving := !reduce && ((pos > 0.02 && pos < 0.98) || math.Abs(float64(s)) > 0.2)
		return float32(b2i(held.Get() || moving))
	}, func(target, _ float32) {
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
func slider(value *float64, lo, hi float64, opts ...ui.SliderOptions) ui.Element {
	const stretchLimit = float32(7)
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	rtl := ui.Untrack(c.Direction) == ui.RightToLeft
	reduce := kitPrefs().ReduceMotion
	kw, kh := t.Space(5), t.Space(4)

	sig := bridge(value)
	sl := ui.SliderBase(sig, lo, hi, opts...).FocusRing(false).Style(
		style.Height(t.Space(5)), style.MinWidth(t.Space(20)), style.Padding(0, kw/2, 0, kw/2),
	)
	bridgeOnChange(sl, value, sig)
	heldAnim := ui.NewAnimated(0, ui.Animation{Duration: 140 * time.Millisecond})
	stretch := ui.NewAnimated(0, ui.Animation{Spring: capsuleSpring})
	pressed := ui.NewSignal(false)

	sl.OnPress(func(down bool) {
		pressed.Set(down)
		target := float32(b2i(down))
		if reduce {
			heldAnim.Jump(target)
		} else {
			heldAnim.Set(target)
		}
		if !down {
			if reduce {
				stretch.Jump(0)
			} else {
				stretch.Set(0)
			}
		}
	})
	sl.OnPointer(func(e ui.PointerEvent) {
		if reduce {
			return
		}
		switch e.Kind {
		case ui.PointerPress, ui.PointerMove:
			if !pressed.Peek() {
				return
			}
			b := sl.LayoutBounds()
			var over float32
			if b.W > kw {
				switch {
				case e.X < kw/2:
					over = e.X - kw/2
				case e.X > b.W-kw/2:
					over = e.X - (b.W - kw/2)
				}
			}
			stretch.Jump(rubberband(over, stretchLimit))
		case ui.PointerRelease, ui.PointerCancel:
			stretch.Set(0)
		}
	})
	ui.Effect(func() {
		sig.Get()
		heldAnim.Get()
		stretch.Get()
		sl.FocusVisible()
		sl.Repaint()
	})

	fill := t.Accent
	sl.Draw(func(p *ui.Painter, r ui.Rect) {
		frac := sliderFraction(sig.Peek(), lo, hi)
		if rtl {
			frac = 1 - frac
		}
		held := heldAnim.Peek()
		stVal := stretch.Peek()
		stretchU := min(float32(math.Abs(float64(stVal)))/stretchLimit, 1)

		h := t.Space(1.5)
		cy := r.Y + r.H/2
		rawTrack := ui.Rect{X: r.X, Y: cy - h/2, W: r.W, H: h}
		track := stretchRect(rawTrack, stVal, stretchLimit, 1.2)
		th := track.H
		x := track.X + kw/2 + max(track.W-kw, 0)*frac
		kind := sliderLensMode(p)

		p.Fill(track, t.Border, th/2)
		if kitPainterPrefs(p).HighContrast {
			p.Border(track, kitTokensFor(t, true).BorderStrong, 1, th/2)
		}
		if rtl {
			p.Fill(ui.Rect{X: x, Y: track.Y, W: max(track.X+track.W-x, 0), H: th}, fill, th/2)
		} else {
			p.Fill(ui.Rect{X: track.X, Y: track.Y, W: max(x-track.X, 0), H: th}, fill, th/2)
		}

		grow := 1 + 0.35*held
		if kind == sliderLensSolid {
			grow = 1 + 0.12*held
		}
		knobW := kw*grow + 3.0*stretchU
		knobH := max(kh*grow-1.4*stretchU, 6)
		k := ui.Rect{X: x - knobW/2, Y: cy - knobH/2, W: knobW, H: knobH}
		rad := k.H / 2
		face := style.RGB(255, 255, 255)
		if t.Dark {
			face = style.RGB(224, 225, 225)
		}
		solidA := float32(1)
		if kind != sliderLensSolid {
			solidA = 1 - held
		}
		if solidA > 0.005 {
			p.Shadow(k, rad, 0, 0.5, 1, 0, style.RGBA(0, 0, 0, 0.08*solidA))
			p.Shadow(k, rad, 0, 1.5, 7, 0, style.RGBA(0, 0, 0, 0.10*solidA))
			p.Fill(k, face.Alpha(solidA), rad)
		}
		if held > 0.004 && kind != sliderLensSolid {
			paintSliderLens(p, sliderLensParams{
				box:        k,
				lift:       held,
				zoom:       0.12,
				rimRatio:   0.42,
				rimMax:     12,
				shiftRatio: 0.90,
				dispersion: 0.18,
			})
		}
		if sl.FocusVisible() {
			p.FocusRing(k, rad)
		}
	})
	return sl
}
