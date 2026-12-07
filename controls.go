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
	return b.Background(style.Transparent).Material(g).Border(1, style.Transparent)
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
	c := ui.Current()
	tm := tabsMetricsFor(sz)
	need := 2*tm.inset + tm.gap*float32(max(len(labels)-1, 0))
	for _, s := range labels {
		// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
		w, _ := c.MeasureText(0, ui.Span{Text: s, Style: style.Of(style.FontSize(tm.fontSize), style.FontWeight(style.Weight(tm.fontWeight)))})
		need += w + 2*tm.padX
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
	tm := tabsMetricsFor(opts.Size)
	trackR := tm.height * 0.5
	segR := trackR - tm.inset

	t := c.Theme()
	tk := kitTokens()
	now := c.Now()
	reduceMotion := kitPrefs().ReduceMotion

	p := ui.SegmentedBase(selected)
	track := p.Track.Height(tm.height).Padding(tm.inset).Gap(tm.gap).Radius(trackR).AlignItems(style.Stretch).Background(style.Transparent)
	tb := track.LayoutBounds()
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	st := ui.Local(track, capsuleDragKey{}, func() capsuleDragState { return capsuleDragState{} })

	type segLayout struct {
		x, w       float32
		tx, ty, tw float32
		customText bool
		hover      float32
	}
	segs := make([]segLayout, len(labels))
	spans := make([]struct{ x, w float32 }, len(labels))

	var (
		pressedIdx      = -1
		anyFocusVisible bool
		heldIdx         = -1
		dragDX          float32
		canceled        bool
	)
	track.Children(func() {
		for i, s := range labels {
			// TODO(mygo 1.0): .Segment() takes no index in 1.0: the first call makes segment 0, the next segment 1, so call it in their order (it was i)
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			seg := p.Segment().Padding(0, tm.padX).Radius(segR)
			on := i == *selected
			sb := seg.LayoutBounds()
			if tb.W > 0 && sb.W > 0 {
				spans[i] = struct{ x, w float32 }{x: sb.X - tb.X, w: sb.W}
				segs[i].x, segs[i].w = sb.X-tb.X, sb.W
			}
			if dx, _, held := seg.Dragged(); held {
				heldIdx = i
				dragDX += dx
			}
			if seg.PressCanceled() {
				canceled = true
			}
			if seg.Pressed() {
				pressedIdx = i
			}
			if seg.FocusVisible() {
				anyFocusVisible = true
			}

			hoverTarget := float32(0)
			if seg.Hovered() {
				hoverTarget = 1
			}
			hov := hoverTarget
			if !reduceMotion {
				hov = seg.Animate("segHover", hoverTarget, 120*time.Millisecond)
			}
			segs[i].hover = hov

			// 首帧尚未拿到布局几何时，先由选中项自行铺底，避免首帧闪烁。
			if tb.W <= 0 || sb.W <= 0 {
				switch {
				case on && t.Dark:
					seg.Background(style.RGBA(255, 255, 255, 0.18))
				case on:
					seg.Background(style.Hex("#ffffff")).Shadow(0, 1, 3, 0, style.RGBA(0, 0, 0, 0.12))
				case !on && hov > 0.01:
					seg.Background(style.RGBA(128, 128, 128, 0.12*hov))
				}
			}

			// 保留真实 ui.Text 参与排版与无障碍树；当本段未截断且已取得段几何时，
			// 由 track.Draw 按同帧透镜边界做像素级空间切色，避免一帧滞后或整词变灰。
			// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
			measW, measH := c.MeasureText(0, ui.Span{Text: s, Style: style.Of(style.FontSize(tm.fontSize), style.FontWeight(style.Weight(tm.fontWeight)))})
			canSplitText := tb.W > 0 && sb.W > 0 && measW > 0 && measW <= sb.W-2*tm.padX+1.5
			if canSplitText {
				segs[i].tx = (sb.X - tb.X) + (sb.W-measW)*0.5
				segs[i].ty = (sb.Y - tb.Y) + (sb.H-measH)*0.5
				segs[i].tw = measW
				segs[i].customText = true
			}
			seg.Children(func() {
				// TODO(mygo 1.0): .FontWeight(tm.fontWeight) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontWeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				txtEl := ui.Text(s).Style(style.FontWeight(style.Weight(tm.fontWeight)), style.SingleLine(true))
				if opts.Size == sizeSM {
					// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
					txtEl.FontSize(fontSmall)
				} else {
					// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
					txtEl.FontSize(fontBody)
				}
				if canSplitText {
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					txtEl.TextColor(style.Transparent)
				} else {
					// 首帧或极窄截断（带省略号）时由 ui.Text 直接绘制，保证零闪烁与完整省略号。
					emph := float32(b2i(on))
					if st.lastW > 0 && spans[i].w > 0 {
						lo, hi := max(st.lastX, spans[i].x), min(st.lastX+st.lastW, spans[i].x+spans[i].w)
						emph = min(max((hi-lo)/spans[i].w, 0), 1)
					}
					baseInk := tk.InkSecondary.Mix(tk.Ink, 0.55*hov)
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					txtEl.TextColor(baseInk.Mix(tk.Ink, emph))
				}
			})
		}
	})
	if len(labels) == 0 || *selected < 0 || *selected >= len(labels) || tb.W <= 0 || spans[*selected].w <= 0 {
		track.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, fillColor(t), trackR)
		})
		return track
	}
	selSpan := spans[*selected]

	trackHeld := false
	if dx, _, held := track.Dragged(); held {
		trackHeld = true
		dragDX += dx
	}
	if track.PressCanceled() {
		canceled = true
	}
	anyHeld := heldIdx >= 0 || trackHeld
	px, py, _ := track.PointerPosition()

	minEdge, maxEdge := float32(math.Inf(1)), float32(math.Inf(-1))
	for _, sp := range spans {
		if sp.w <= 0 {
			continue
		}
		minEdge = min(minEdge, sp.x)
		maxEdge = max(maxEdge, sp.x+sp.w)
	}

	// 首次获得有效几何时对齐到当前选中项，不从 0 滑入。
	if !st.init {
		st.init = true
		st.prevSel = *selected
		st.lastTrackW = tb.W
		st.pillX, st.pillW = selSpan.x, selSpan.w
		st.lastX, st.lastW = selSpan.x, selSpan.w
		track.Jump("pillX", selSpan.x)
		track.Jump("pillW", selSpan.w)
		track.Jump("pillBud", 1)
	}

	// 窗口缩放或动态文案改变容器宽度时（非用户切换/拖动），静默对齐滑块位置，不误触透镜抬起。
	if !st.dragging && !st.traveling && *selected == st.prevSel && math.Abs(float64(tb.W-st.lastTrackW)) > 0.5 {
		track.Jump("pillX", selSpan.x)
		track.Jump("pillW", selSpan.w)
		track.Jump("pillStretch", 0)
	}
	st.lastTrackW = tb.W

	// 检测选中项变化：键盘方向键切换直接落位，指针点击则抬起透镜滑行。
	if *selected != st.prevSel {
		st.prevSel = *selected
		if reduceMotion || (anyFocusVisible && !anyHeld && !st.dragging) {
			track.Jump("pillX", selSpan.x)
			track.Jump("pillW", selSpan.w)
			track.Jump("pillStretch", 0)
			track.Jump("pillLift", 0)
			track.Jump("pillBud", 1)
			st.traveling = false
			st.landedAt = time.Time{}
		} else {
			st.traveling = true
			st.landedAt = time.Time{}
		}
	}

	switch {
	case anyHeld:
		if !st.dragging {
			st.dragging = true
			st.moved = false
			st.budding = false
			st.pressIdx = heldIdx
			if st.pressIdx < 0 {
				st.pressIdx = nearestSegIndex(spans, px)
			}
			st.pressTime = now
			st.startPX, st.startPY = px, py
			st.grabActive = st.pressIdx == *selected
			if st.grabActive && st.lastW > 0 {
				st.grabRatio = min(max((px-st.lastX)/st.lastW, 0.15), 0.85)
			} else {
				st.grabRatio = 0.5
			}
			st.dragTargetX, st.dragTargetW = selSpan.x, selSpan.w
			if st.grabActive {
				st.landedAt = time.Time{}
			}
		}
		st.lastLightPX, st.lastLightPY = px, py
		st.hasLightPos = true
		if math.Abs(float64(px-st.startPX)) >= float64(capsuleDragThreshold) || math.Abs(float64(dragDX)) >= 1.5 {
			st.moved = true
		}
		// 按住未选中段达到 100ms 或开始拖动时，在指针落点原地萌发清透玻璃镜片，同时淡出旧静息滑块。
		if !st.grabActive && !st.budding {
			elapsed := now.Sub(st.pressTime)
			if st.moved || (!reduceMotion && elapsed >= capsuleHoldDelay) {
				st.budding = true
				st.landedAt = time.Time{}
				anchorIdx := st.pressIdx
				if anchorIdx < 0 || anchorIdx >= len(spans) {
					anchorIdx = nearestSegIndex(spans, px)
				}
				if anchorIdx >= 0 && anchorIdx < len(spans) {
					sp := spans[anchorIdx]
					st.grabRatio = min(max((px-sp.x)/max(sp.w, 1), 0.2), 0.8)
					st.pillX, st.pillW = sp.x, sp.w
					st.dragTargetX, st.dragTargetW = sp.x, sp.w
					track.Jump("pillX", sp.x)
					track.Jump("pillW", sp.w)
					if !reduceMotion {
						track.Jump("pillBud", 0.01)
					}
				}
			} else if !reduceMotion {
				// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
				c.After(capsuleHoldDelay - elapsed)
			}
		}
	case st.dragging:
		wasMoved := st.moved
		wasBudding := st.budding
		wasGrabActive := st.grabActive
		releaseCenter := st.dragTargetX + st.dragTargetW*0.5
		if !wasMoved {
			releaseCenter = st.pillX + st.pillW*0.5
		}
		st.dragging = false
		st.moved = false
		st.budding = false
		st.grabActive = false
		switch {
		case !canceled && (wasMoved || wasBudding):
			if idx := nearestSegIndex(spans, releaseCenter); idx >= 0 && idx != *selected {
				*selected = idx
				st.prevSel = idx
				track.SetChanged()
				selSpan = spans[idx]
			}
			if !reduceMotion {
				st.traveling = true
			}
		case !canceled && wasGrabActive && !reduceMotion:
			// 原地按下选中段后松手：平滑落定并触发柔和收尾光。
			st.landedAt = now
			st.landPos = ui.Point{X: selSpan.x + selSpan.w*0.5, Y: tm.height * 0.5}
		case canceled && wasBudding:
			st.traveling = false
		}
	}

	var curX, curW, stretch, bud, velX float32
	bud = 1
	moving := false
	activeDrag := st.dragging && (st.moved || st.budding)

	if activeDrag {
		hoverIdx := nearestSegIndex(spans, px)
		if hoverIdx < 0 {
			hoverIdx = *selected
		}
		wantW := spans[hoverIdx].w
		if reduceMotion {
			curW = wantW
		} else {
			curW = track.Spring("pillW", wantW, capsuleSpring)
		}
		rawX := px - st.grabRatio*curW
		minX := minEdge
		maxX := max(maxEdge-curW, minEdge)
		var over, clampedX float32
		switch {
		case rawX < minX:
			over = rawX - minX
			clampedX = minX
		case rawX > maxX:
			over = rawX - maxX
			clampedX = maxX
		default:
			clampedX = rawX
		}
		// 与 clampedX 使用同一个 curW，保证松手中心与指针及当前可见镜片几何一致。
		st.dragTargetX, st.dragTargetW = clampedX, curW
		if reduceMotion {
			curX = clampedX
			stretch = 0
			bud = 1
		} else {
			curX = track.Spring("pillX", clampedX, capsuleDragSpring)
			stretch = track.Spring("pillStretch", rubberband(over, tm.stretchLimit), capsuleDragSpring)
			bud = track.Spring("pillBud", 1, capsulePressSpring)
			velX = track.Velocity("pillX")
		}
		st.pillX, st.pillW = curX, curW
	} else {
		targetX, targetW := selSpan.x, selSpan.w
		curX, curW = targetX, targetW
		if !reduceMotion {
			curX = track.Spring("pillX", targetX, capsuleSpring)
			curW = track.Spring("pillW", targetW, capsuleSpring)
			stretch = track.Spring("pillStretch", 0, capsuleSpring)
			bud = track.Spring("pillBud", 1, capsulePressSpring)
			velX = track.Velocity("pillX")

			closeX := float32(math.Abs(float64(curX-targetX))) <= max(targetW*0.08, 2.5)
			closeW := float32(math.Abs(float64(curW-targetW))) <= max(targetW*0.08, 2.5)
			closeS := float32(math.Abs(float64(stretch))) <= 0.35
			if st.traveling && closeX && closeW && closeS {
				st.traveling = false
				st.landedAt = now
				st.landPos = ui.Point{X: targetX + targetW*0.5, Y: tm.height * 0.5}
			}
			moving = st.traveling || !closeS
		} else {
			st.traveling = false
		}
	}
	st.lastX, st.lastW = curX, curW

	// 按下选中段、未选中段萌发/拖动或滑行中，透镜抬起。
	activePress := (st.dragging && (st.grabActive || st.budding)) || (pressedIdx == *selected && !st.dragging)
	var liftTarget float32
	if activePress || moving {
		liftTarget = 1
	}
	lift := liftTarget
	if !reduceMotion {
		lift = track.Spring("pillLift", liftTarget, capsulePressSpring)
	} else if !activePress {
		lift = 0
	}
	lift = min(max(lift, 0), 1.18)
	lift01 := min(max(lift, 0), 1)

	// 未选中段萌发镜片时，旧位置的静息底块平滑淡出。
	oldRestTarget := float32(1)
	if st.budding {
		oldRestTarget = 0
	}
	oldRestFade := oldRestTarget
	if !reduceMotion {
		oldRestFade = track.Animate("oldRest", oldRestTarget, 140*time.Millisecond)
	}

	// 落定柔光包络：快速柔和亮起后缓慢消散，直到完全归零前保持镜片图层活跃，避免收尾骤灭。
	var landGlow float32
	if !reduceMotion && !st.landedAt.IsZero() {
		dt := now.Sub(st.landedAt)
		if dt < capsuleLandFade {
			u := float32(dt) / float32(capsuleLandFade)
			rise := min(u/0.18, 1)
			rise = rise * rise * (3 - 2*rise)
			fall := float32(math.Pow(float64(1-u), 1.75))
			landGlow = rise * fall
			// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
			c.AnimationFrame()
		} else {
			st.landedAt = time.Time{}
		}
	}

	stretchU := min(float32(math.Abs(float64(stretch)))/tm.stretchLimit, 1)
	velPush := float32(0)
	if !reduceMotion {
		velPush = rubberband(float32(math.Abs(float64(velX)))/1800*tm.velStretch, tm.velStretch) * lift01
	}
	velSquash := velPush * 0.32
	budClamped := min(max(bud, 0), 1.12)

	// 静息底块与清透镜片共享同一套动态外形，保证材质过渡零双边重影。
	activePillRect := func(r ui.Rect, kind sliderLensKind) (tr, rect ui.Rect) {
		tr = stretchRect(r, stretch, tm.stretchLimit, tm.maxSquash)
		extraW := 0.25 * float32(math.Abs(float64(stretch)))
		x := r.X + curX
		if stretch > 0 {
			x += stretch - extraW
		} else if stretch < 0 {
			x += stretch
		}
		w := max(curW+extraW, 0)
		// 严格约束在形变后的滑槽内边距里，保证滑块不脱离滑槽。
		minPillX := tr.X + tm.inset
		maxPillX := max(tr.X+tr.W-tm.inset-w, minPillX)
		x = min(max(x, minPillX), maxPillX)
		base := ui.Rect{X: x, Y: tr.Y + tm.inset, W: w, H: max(tr.H-2*tm.inset, 0)}

		var dx, dy float32
		if kind == sliderLensSolid {
			dx = 1.5 * lift01
			dy = 0.8 * lift01
		} else {
			dx = (min(base.W*0.10, tm.swellWMax)+1.1*stretchU)*lift + velPush
			dy = max((min(base.H*0.28, tm.swellHMax)-1.0*stretchU)*lift-velSquash, 0)
		}
		rect = ui.Rect{
			X: base.X - dx,
			Y: base.Y - dy,
			W: max(base.W+2*dx, 0),
			H: max(base.H+2*dy, 0),
		}
		if budClamped < 0.999 {
			sc := 0.54 + 0.46*budClamped
			cx, cy := rect.X+rect.W*0.5, rect.Y+rect.H*0.5
			nw, nh := rect.W*sc, rect.H*sc
			rect = ui.Rect{X: cx - nw*0.5, Y: cy - nh*0.5, W: nw, H: nh}
		}
		return tr, rect
	}

	paintRestPill := func(p *ui.Painter, box ui.Rect, a float32) {
		if a <= 0.005 || box.W <= 0 || box.H <= 0 {
			return
		}
		rad := min(box.W, box.H) * 0.5
		if t.Dark {
			p.Fill(box, style.RGBA(255, 255, 255, 0.18*a), rad)
			if box.W > 2 && box.H > 2 {
				inner := ui.Rect{X: box.X + 0.5, Y: box.Y + 0.5, W: box.W - 1, H: box.H - 1}
				p.Border(inner, style.RGBA(255, 255, 255, 0.10*a), 1, max(rad-0.5, 0))
			}
			return
		}
		p.Shadow(box, rad, 0, 1, 3, 0, style.RGBA(0, 0, 0, 0.12*a))
		p.Fill(box, style.RGBA(255, 255, 255, a), rad)
		if box.W > 2 && box.H > 2 {
			inner := ui.Rect{X: box.X + 0.5, Y: box.Y + 0.5, W: box.W - 1, H: box.H - 1}
			p.Border(inner, style.RGBA(255, 255, 255, 0.55*a), 1, max(rad-0.5, 0))
		}
	}

	track.Draw(func(p *ui.Painter, r ui.Rect) {
		kind := sliderLensMode(p)
		tr, lensBox := activePillRect(r, kind)
		curTrackR := min(trackR, tr.H*0.5)
		p.Fill(tr, fillColor(t), curTrackR)
		if kitPainterPrefs(p).HighContrast {
			p.Border(tr, kitTokensFor(t, true).Border, 1, curTrackR)
		}

		// 未选中段悬停柔光底（随悬停量平滑浮现）。
		scaleX := float32(1)
		if r.W > 0 {
			scaleX = tr.W / r.W
		}
		hoverFade := 1 - lift01
		for i, sg := range segs {
			if i == *selected || sg.hover <= 0.01 || sg.w <= 0 || hoverFade <= 0.01 {
				continue
			}
			hx := tr.X + sg.x*scaleX
			hw := sg.w * scaleX
			hr := ui.Rect{X: hx, Y: tr.Y + tm.inset, W: hw, H: max(tr.H-2*tm.inset, 0)}
			p.Fill(hr, style.RGBA(128, 128, 128, 0.12*sg.hover*hoverFade), min(hr.W, hr.H)*0.5)
		}

		// 静息底块：萌发新镜片时旧位置平滑淡出，常规状态则与透镜共享同一轮廓并随光学抬起快速消融为清透镜片。
		if st.budding {
			if oldRestFade > 0.005 {
				oldBox := ui.Rect{
					X: tr.X + selSpan.x*scaleX,
					Y: tr.Y + tm.inset,
					W: selSpan.w * scaleX,
					H: max(tr.H-2*tm.inset, 0),
				}
				paintRestPill(p, oldBox, oldRestFade)
			}
			if kind == sliderLensSolid {
				paintRestPill(p, lensBox, min(max(budClamped, 0), 1))
			}
		} else {
			restA := float32(1)
			if kind != sliderLensSolid {
				frost := max(1-lift01*1.45, 0)
				restA = frost * frost
			}
			paintRestPill(p, lensBox, restA)
		}

		// 同帧空间切色文字：透镜边界处将标签切成两段颜色，零滞后、零双重叠画边晕。
		splitL, splitR := lensBox.X, lensBox.X+lensBox.W
		for i, sg := range segs {
			if !sg.customText {
				continue
			}
			tx := tr.X + sg.tx*scaleX
			ty := tr.Y + sg.ty + (tr.H-r.H)*0.5
			txL, txR := tx, tx+sg.tw
			inactiveInk := tk.InkSecondary.Mix(tk.Ink, 0.50*sg.hover*hoverFade)
			if st.budding && i == *selected {
				inactiveInk = inactiveInk.Mix(tk.Ink, oldRestFade)
			}
			activeInk := tk.Ink

			drawLabel := func(col style.Color) {
				p.RichText(tx, ty, 0, ui.Span{
					Text: labels[i],
					Style: style.Of(style.FontSize(tm.fontSize),
						style.FontWeight(style.Weight(
							tm.fontWeight)),
						style.TextColor(col)),
				})
			}

			switch {
			case splitR <= splitL || txR <= splitL || txL >= splitR:
				drawLabel(inactiveInk)
			case txL >= splitL && txR <= splitR:
				drawLabel(activeInk)
			default:
				if txL < splitL {
					p.Clip(ui.Rect{X: txL - 2, Y: tr.Y, W: max(splitL-(txL-2), 0), H: tr.H}, 0, func() {
						drawLabel(inactiveInk)
					})
				}
				p.Clip(ui.Rect{X: splitL, Y: tr.Y, W: max(splitR-splitL, 0), H: tr.H}, 0, func() {
					drawLabel(activeInk)
				})
				if txR > splitR {
					p.Clip(ui.Rect{X: splitR, Y: tr.Y, W: max((txR+2)-splitR, 0), H: tr.H}, 0, func() {
						drawLabel(inactiveInk)
					})
				}
			}
		}
	})

	track.DrawOver(func(p *ui.Painter, r ui.Rect) {
		kind := sliderLensMode(p)
		lensAlpha := max(lift01, landGlow)
		if lensAlpha <= 0.004 || kind == sliderLensSolid {
			return
		}
		_, lensBox := activePillRect(r, kind)

		// 连续交互光照：按拖时追随指针，飞行中随速度前导，落定时在目标中心柔和亮起并渐隐。
		peak := float32(0.36)
		if t.Dark {
			peak = 0.22
		}
		cx, cy := lensBox.X+lensBox.W*0.5, lensBox.Y+lensBox.H*0.5
		lightPos := ui.Point{X: cx, Y: cy}
		var lightStr, lightShiftX float32

		switch {
		case activePress && st.hasLightPos:
			lx := min(max(r.X+st.lastLightPX, lensBox.X), lensBox.X+lensBox.W)
			ly := min(max(r.Y+st.lastLightPY, lensBox.Y), lensBox.Y+lensBox.H)
			lightPos = ui.Point{X: lx, Y: ly}
			lightStr = peak * lift01
			if lensBox.W > 0 {
				lightShiftX = min(max((lx-cx)/(lensBox.W*0.5), -1), 1) * 0.75
			}
		case moving:
			lead := rubberband(velX/1200, 0.45)
			lightPos = ui.Point{X: cx + lead*lensBox.W*0.35, Y: cy}
			lightStr = peak * 0.65 * lift01
			lightShiftX = rubberband(velX/900, 0.8)
		}
		if landGlow > 0.004 {
			landStr := peak * 0.95 * landGlow
			if landStr > lightStr {
				lightPos = ui.Point{X: r.X + st.landPos.X, Y: r.Y + st.landPos.Y}
				lightStr = landStr
			}
		}
		lightRadius := min(max(max(lensBox.W, lensBox.H)*0.75, 28), 140)
		// 抬起/落定过渡期加入极轻背景微模糊，在静息底块与清透折射之间平滑衔接。
		transBlur := float32(0.75) * (1 - lift01) * lift01

		paintSliderLens(p, sliderLensParams{
			box:           lensBox,
			lift:          lift01,
			alpha:         lensAlpha,
			zoom:          0.10,
			rimRatio:      tm.rimRatio,
			rimMax:        tm.rimMax,
			shiftRatio:    0.88,
			dispersion:    0.16,
			blur:          transBlur,
			lightPos:      lightPos,
			lightRadius:   lightRadius,
			lightStrength: lightStr,
			lightShiftX:   lightShiftX,
		})
	})
	return track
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
	c := ui.Current()
	if width < widest-60 {
		return true
	}
	// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
	statusW, _ := c.MeasureText(0, ui.Span{Text: status, Style: style.Of(style.FontSize(fontBody), style.FontWeight(600))})
	selectW, _ := c.MeasureText(0, ui.Span{Text: selectAll, Style: style.FontSize(fontBody)})
	required := statusW + selectW + float32(2*(barPad-1)+18+32+barBtn+4+3*6)
	for _, label := range actions {
		labelW, _ := c.MeasureText(0, ui.Span{Text: label, Style: style.FontSize(fontBody)})
		required += labelW + 2*14 + 6 + 15 + 6
	}
	return width < required
}

// toggle 是全应用的开关：静息时滑块打开取 AccentText（避免暗色下与近白强调色糊在一起），
// 支持点击与水平拖动；按下、拖动或切换滑动中抬起拉长为玻璃镜片，拉到边缘时滑槽一起做有界弹性拉伸。
func toggle(on *bool) ui.Element {
	c := ui.Current()
	const stretchLimit = float32(5.5)
	t := c.Theme()
	// TODO(mygo 1.0): .Radius(t.Space(2.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	sw := ui.SwitchBase(on).Size(t.Space(9), t.Space(5)).Style(style.Radius(t.Space(2.5)), style.Background(style.Transparent))
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	st := ui.Local(sw, toggleDragKey{}, func() toggleDragState { return toggleDragState{} })
	// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
	dx, _, held := sw.Dragged()
	// TODO(mygo 1.0): PressCanceled is gone: .OnPointer's ui.PointerEvent with Kind ui.PointerCancel
	canceled := sw.PressCanceled()
	// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
	px, _, _ := sw.PointerPosition()
	bounds := sw.LayoutBounds()
	rtl := c.Direction() == ui.RightToLeft

	switch {
	case held:
		if !st.dragging {
			st.dragging = true
			st.moved = false
			st.startOn = *on
			st.startPX = px
			st.dragPos = float32(b2i(*on))
			st.rawOver = 0
		}
		if math.Abs(float64(px-st.startPX)) >= 3 || math.Abs(float64(dx)) >= 1 {
			st.moved = true
		}
		if st.moved {
			span := bounds.W - bounds.H
			if span <= 0 {
				span = t.Space(4)
			}
			delta := (px - st.startPX) / span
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
			st.rawOver = over
		}
	case st.dragging:
		wasMoved := st.moved
		want := st.dragPos >= 0.5
		startOn := st.startOn
		st.dragging = false
		st.moved = false
		st.rawOver = 0
		if !canceled && wasMoved && want != *on {
			*on = want
			if want != startOn {
				sw.SetChanged()
			}
		}
	}

	target := float32(b2i(*on))
	reduceMotion := kitPrefs().ReduceMotion
	var pos, stretch float32
	switch {
	case st.dragging && st.moved:
		// TODO(mygo 1.0): animations keyed on an element are gone: Jump, Velocity and Settled are methods of the *ui.Animated made once (see docs/ui/migration.md#animation)
		pos = sw.Jump("knob", st.dragPos)
		if !reduceMotion {
			stretch = sw.Jump("stretch", rubberband(st.rawOver, stretchLimit))
		}
	case reduceMotion:
		pos = target
	default:
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.Spring) or animate the element's style with ui.Animate(…)
		pos = sw.Spring("knob", target, toggleSpring)
		stretch = sw.Spring("stretch", 0, toggleSpring)
	}
	clamped := min(max(pos, 0), 1)
	moving := !reduceMotion && ((clamped > 0.02 && clamped < 0.98) || math.Abs(float64(stretch)) > 0.2)
	var liftTarget float32
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if sw.Pressed() || st.dragging || moving {
		liftTarget = 1
	}
	lift := liftTarget
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if !reduceMotion {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		lift = sw.Animate("lift", liftTarget, 120*time.Millisecond)
	} else if !sw.Pressed() && !st.dragging {
		lift = 0
	}
	off := t.Border.Mix(t.Text, 0.15)
	trackCol := off.Mix(t.Accent, clamped)
	knob := style.RGB(255, 255, 255).Mix(t.AccentText, clamped)
	stretchU := min(float32(math.Abs(float64(stretch)))/stretchLimit, 1)
	sw.Draw(func(p *ui.Painter, r ui.Rect) {
		tr := stretchRect(r, stretch, stretchLimit, 1.8)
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
		growW, growH := 7*lift, 4*lift
		if kind == sliderLensSolid {
			growW, growH = 3*lift, 0.5*lift
		}
		kw := d + growW + 2.5*stretchU
		kh := max(d+growH-1.2*stretchU, 4)
		k := ui.Rect{X: cx - kw/2, Y: cy - kh/2, W: kw, H: kh}
		rad := kh / 2
		solidA := float32(1)
		if kind != sliderLensSolid {
			solidA = 1 - lift
		}
		if solidA > 0.005 {
			p.Shadow(k, rad, 0, 1, 3, 0, style.RGBA(0, 0, 0, 0.25*solidA))
			// TODO(mygo 1.0): .Alpha is not in 1.0: see docs/ui/migration.md
			p.Fill(k, knob.Alpha(solidA), rad)
		}
		if lift > 0.004 && kind != sliderLensSolid {
			paintSliderLens(p, sliderLensParams{
				box:        k,
				lift:       lift,
				zoom:       0.10,
				rimRatio:   0.42,
				rimMax:     10,
				shiftRatio: 0.90,
				dispersion: 0.18,
			})
		}
	})
	return sw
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
	c := ui.Current()
	const stretchLimit = float32(7)
	t := c.Theme()
	kw, kh := t.Space(5), t.Space(4)
	// TODO(mygo 1.0): .Height(t.Space(5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .MinWidth(t.Space(20)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .PaddingX(kw / 2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.PaddingX(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	s := ui.SliderBase(value, lo, hi).Style(style.Height(t.Space(5)), style.MinWidth(t.Space(20)), style.Padding(0, kw/2, 0, kw/2)).FocusRing(false)
	frac := sliderFraction(*value, lo, hi)
	rtl := c.Direction() == ui.RightToLeft
	if rtl {
		frac = 1 - frac
	}
	reduceMotion := kitPrefs().ReduceMotion
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	pressed := s.Pressed()
	var heldTarget float32
	if pressed {
		heldTarget = 1
	}
	held := heldTarget
	if !reduceMotion {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		held = s.Animate("held", heldTarget, 140*time.Millisecond)
	}
	var stretch float32
	if !reduceMotion {
		if pressed {
			bounds := s.LayoutBounds()
			// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
			px, _, _ := s.PointerPosition()
			var over float32
			if bounds.W > kw {
				switch {
				case px < kw/2:
					over = px - kw/2
				case px > bounds.W-kw/2:
					over = px - (bounds.W - kw/2)
				}
			}
			// TODO(mygo 1.0): animations keyed on an element are gone: Jump, Velocity and Settled are methods of the *ui.Animated made once (see docs/ui/migration.md#animation)
			stretch = s.Jump("stretch", rubberband(over, stretchLimit))
		} else {
			// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.Spring) or animate the element's style with ui.Animate(…)
			stretch = s.Spring("stretch", 0, capsuleSpring)
		}
	}
	stretchU := min(float32(math.Abs(float64(stretch)))/stretchLimit, 1)
	fill := style.Palette.Accent
	s.Draw(func(p *ui.Painter, r ui.Rect) {
		h := t.Space(1.5)
		cy := r.Y + r.H/2
		rawTrack := ui.Rect{X: r.X, Y: cy - h/2, W: r.W, H: h}
		track := stretchRect(rawTrack, stretch, stretchLimit, 1.2)
		th := track.H
		x := track.X + kw/2 + max(track.W-kw, 0)*frac
		kind := sliderLensMode(p)

		p.Fill(track, style.Palette.Border, th/2)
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
			// TODO(mygo 1.0): .Alpha is not in 1.0: see docs/ui/migration.md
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
		if s.FocusVisible() {
			// TODO(mygo 1.0): p.FocusRing takes one radius in 1.0, not four: p.FocusRing(r, radius) (was [4]float32{rad, rad, rad, rad})
			p.FocusRing(k, [4]float32{rad, rad, rad, rad})
		}
	})
	return s
}
