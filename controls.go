package main

import (
	"math"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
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
func sectionHead(c *ui.Context, title, meta string, right func()) ui.Element {
	t := c.Theme()
	return ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).Label(locales.In(c.Locale()).CommonSectionGroup(title)).FontSize(fontHead).FontWeight(600).SingleLine().Shrink(0)
		if meta != "" {
			ui.Text(c, meta).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().MinWidth(0)
		}
		if right != nil {
			ui.Spacer(c)
			right()
		}
	})
}

func countDot(c *ui.Context, s string) {
	t := c.Theme()
	ui.Box(c).Absolute().Top(-3).Right(-3).MinWidth(16).Height(16).Padding(0, 4).Radius(8).Center().Background(t.Text).
		Children(func() { ui.Text(c, s).FontSize(fontSmall).FontWeight(600).TextColor(t.Background) })
}

// 半透明灰底，避免铺在封面取色背景上发脏。
func fillColor(t *ui.Theme) ui.Color {
	return ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.22, 0.12))
}

func glassButton(b ui.Element, t *ui.Theme, on bool) ui.Element {
	g := liquid{interactive: true}
	if on {
		g.tint = glassOnTint(t)
	}
	return b.Background(ui.Transparent).Material(g).Border(1, ui.Transparent)
}

func glassOnTint(t *ui.Theme) ui.Color { return navSelected(t) }

func trackColor(t *ui.Theme) ui.Color {
	return ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.3, 0.2))
}

// tabsInset 是分段控件滑块离滑槽的距离；滑块圆角 = ctrlR − tabsInset，与滑槽同心。
const tabsInset = 4

var (
	capsuleSpring = ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.12}
	toggleSpring  = ui.SpringOptions{Duration: 200 * time.Millisecond, Bounce: 0.10}
)

type capsuleDragKey struct{}

type capsuleDragState struct {
	dragging   bool
	moved      bool
	grabActive bool
	startPX    float32
	grabRatio  float32
	pillX      float32
	pillW      float32
	lastX      float32
	lastW      float32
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
// 支持点击切换与水平拖动滑块：切换、按下或拖动时滑块抬起为玻璃镜片滑过文字
// （风格跟随应用当前材质设置），拉到边缘时底部滑槽与镜片一起做有界弹性拉伸，松手回弹。
func capsuleTabs(c *ui.Context, selected *int, labels ...string) ui.Element {
	const (
		stretchLimit = float32(7)
		inset        = float32(tabsInset)
	)
	t := c.Theme()
	tk := kitTokens(c)
	p := ui.SegmentedBase(c, selected, len(labels))
	track := p.Track.Height(ctrlH).Padding(inset).Gap(2).Radius(ctrlR).AlignItems(ui.Stretch).Background(ui.Transparent)
	tb := track.LayoutBounds()
	st := ui.Local(track, capsuleDragKey{}, func() capsuleDragState { return capsuleDragState{} })
	spans := make([]struct{ x, w float32 }, len(labels))
	var (
		anyPressed bool
		heldIdx    = -1
		dragDX     float32
		canceled   bool
	)
	track.Children(func() {
		for i, s := range labels {
			seg := p.Segment(i).Padding(0, 12).Radius(ctrlR - inset)
			on := i == *selected
			sb := seg.LayoutBounds()
			if tb.W > 0 && sb.W > 0 {
				spans[i] = struct{ x, w float32 }{x: sb.X - tb.X, w: sb.W}
			}
			if dx, _, held := seg.Dragged(); held {
				heldIdx = i
				dragDX += dx
			}
			if seg.PressCanceled() {
				canceled = true
			}
			if seg.Pressed() {
				anyPressed = true
			}
			// 首帧尚未拿到布局几何时，先由选中项自行铺底，避免首帧闪烁。
			switch {
			case on && (tb.W <= 0 || sb.W <= 0) && t.Dark:
				seg.Background(ui.RGBA(255, 255, 255, 0.18))
			case on && (tb.W <= 0 || sb.W <= 0):
				seg.Background(ui.Hex("#ffffff")).Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.12))
			case !on && seg.Hovered():
				seg.Background(ui.RGBA(128, 128, 128, 0.12))
			}
			// 字重固定（换字重会先于滑块跳变，西文还会改段宽）；选中靠滑块与字色，字色随上一帧滑块盖住本段的比例过渡。
			emph := float32(b2i(on))
			if st.lastW > 0 && spans[i].w > 0 {
				lo, hi := max(st.lastX, spans[i].x), min(st.lastX+st.lastW, spans[i].x+spans[i].w)
				emph = min(max((hi-lo)/spans[i].w, 0), 1)
			}
			seg.Children(func() {
				ui.Text(c, s).FontSize(fontBody).FontWeight(500).TextColor(tk.InkSecondary.Mix(tk.Ink, emph)).SingleLine()
			})
		}
	})
	if len(labels) == 0 || *selected < 0 || *selected >= len(labels) || tb.W <= 0 || spans[*selected].w <= 0 {
		track.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, fillColor(t), ctrlR)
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
	px, _, _ := track.PointerPosition()

	minEdge, maxEdge := float32(math.Inf(1)), float32(math.Inf(-1))
	for _, sp := range spans {
		if sp.w <= 0 {
			continue
		}
		minEdge = min(minEdge, sp.x)
		maxEdge = max(maxEdge, sp.x+sp.w)
	}

	reduceMotion := kitPrefs(c).ReduceMotion
	var curX, curW, stretch float32
	moving := false

	switch {
	case anyHeld:
		if !st.dragging {
			st.dragging = true
			st.moved = false
			st.startPX = px
			st.grabActive = heldIdx == *selected
			if st.grabActive && st.lastW > 0 {
				st.grabRatio = min(max((px-st.lastX)/st.lastW, 0.15), 0.85)
			} else {
				st.grabRatio = 0.5
			}
		}
		if math.Abs(float64(px-st.startPX)) >= 3 || math.Abs(float64(dragDX)) >= 1 {
			st.moved = true
		}
	case st.dragging:
		wasMoved := st.moved
		pillCenter := st.pillX + st.pillW*0.5
		st.dragging = false
		st.moved = false
		if !canceled && wasMoved {
			if idx := nearestSegIndex(spans, pillCenter); idx >= 0 && idx != *selected {
				*selected = idx
				track.SetChanged()
				selSpan = spans[idx]
			}
		}
	}

	if st.dragging && st.moved {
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
		var over float32
		switch {
		case rawX < minX:
			over = rawX - minX
			curX = minX
		case rawX > maxX:
			over = rawX - maxX
			curX = maxX
		default:
			curX = rawX
		}
		if !reduceMotion {
			stretch = track.Jump("pillStretch", rubberband(over, stretchLimit))
		}
		curX = track.Jump("pillX", curX)
		st.pillX, st.pillW = curX, curW
	} else {
		targetX, targetW := selSpan.x, selSpan.w
		curX, curW = targetX, targetW
		if !reduceMotion {
			curX = track.Spring("pillX", targetX, capsuleSpring)
			curW = track.Spring("pillW", targetW, capsuleSpring)
			stretch = track.Spring("pillStretch", 0, capsuleSpring)
			moving = math.Abs(float64(curX-targetX)) > 0.75 ||
				math.Abs(float64(curW-targetW)) > 0.75 ||
				math.Abs(float64(stretch)) > 0.25
		}
	}
	st.lastX, st.lastW = curX, curW

	var liftTarget float32
	if anyPressed || st.dragging || moving {
		liftTarget = 1
	}
	lift := liftTarget
	if !reduceMotion {
		lift = track.Animate("pillLift", liftTarget, 120*time.Millisecond)
	} else if !anyPressed && !st.dragging {
		lift = 0
	}

	stretchU := min(float32(math.Abs(float64(stretch)))/stretchLimit, 1)
	pillRect := func(r ui.Rect) ui.Rect {
		tr := stretchRect(r, stretch, stretchLimit, 2.0)
		extraW := 0.25 * float32(math.Abs(float64(stretch)))
		x := r.X + curX
		if stretch > 0 {
			x += stretch - extraW
		} else if stretch < 0 {
			x += stretch
		}
		w := max(curW+extraW, 0)
		// 严格约束在形变后的滑槽内边距里，保证滑块不脱离滑槽。
		minPillX := tr.X + inset
		maxPillX := max(tr.X+tr.W-inset-w, minPillX)
		x = min(max(x, minPillX), maxPillX)
		return ui.Rect{X: x, Y: tr.Y + inset, W: w, H: max(tr.H-2*inset, 0)}
	}

	track.Draw(func(p *ui.Painter, r ui.Rect) {
		tr := stretchRect(r, stretch, stretchLimit, 2.0)
		trackR := min(ctrlR, tr.H*0.5)
		p.Fill(tr, fillColor(t), trackR)
		if kitPainterPrefs(p).HighContrast {
			p.Stroke(tr, kitTokensFor(t, true).Border, trackR, 1)
		}

		restA := float32(1)
		if sliderLensMode(p) != sliderLensSolid {
			restA = 1 - lift
		}
		if restA <= 0.005 {
			return
		}
		pill := pillRect(r)
		if pill.W <= 0 || pill.H <= 0 {
			return
		}
		rad := min(pill.W, pill.H) * 0.5
		if t.Dark {
			p.Fill(pill, ui.RGBA(255, 255, 255, 0.18*restA), rad)
			return
		}
		p.Shadow(pill, rad, 0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.12*restA))
		p.Fill(pill, ui.RGBA(255, 255, 255, restA), rad)
	})
	track.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if lift <= 0.004 || sliderLensMode(p) == sliderLensSolid {
			return
		}
		pill := pillRect(r)
		dx := (4 + 1.2*stretchU) * lift
		dy := max(3.5-1.2*stretchU, 1.5) * lift
		lensBox := ui.Rect{
			X: pill.X - dx,
			Y: pill.Y - dy,
			W: pill.W + 2*dx,
			H: pill.H + 2*dy,
		}
		paintSliderLens(p, sliderLensParams{
			box:        lensBox,
			lift:       lift,
			zoom:       0.08,
			rimRatio:   0.36,
			rimMax:     14,
			shiftRatio: 0.85,
			dispersion: 0.18,
		})
	})
	return track
}

// 表单与对话框里的勾选框行：委托给 Sukimi UI Kit 的 kitCheckRow，保持 6 DIP 柔角方框与弹簧勾选动效。
func checkRow(c *ui.Context, key, label, hint string, on, off bool, extra func()) ui.Element {
	return kitCheckRow(c, key, label, hint, on, off, extra)
}

func pill(c *ui.Context, label string, icon *ui.SVG) ui.Element {
	return kitButton(c, label, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Icon: icon})
}

func softButton(c *ui.Context, label string) ui.Element {
	return kitButton(c, label, kitButtonOpts{Variant: btnGlass, Size: sizeSM})
}

func iconPill(c *ui.Context, label string, icon *ui.SVG) ui.Element {
	return kitIconButton(c, label, icon, kitButtonOpts{Variant: btnGlass, Size: sizeMD})
}

func pickBarNeedsCompact(c *ui.Context, width, widest float32, status, selectAll string, actions []string) bool {
	if width < widest-60 {
		return true
	}
	statusW, _ := c.MeasureText(0, ui.Span{Text: status, Size: fontBody, Weight: 600})
	selectW, _ := c.MeasureText(0, ui.Span{Text: selectAll, Size: fontBody})
	required := statusW + selectW + float32(2*(barPad-1)+18+32+barBtn+4+3*6)
	for _, label := range actions {
		labelW, _ := c.MeasureText(0, ui.Span{Text: label, Size: fontBody})
		required += labelW + 2*14 + 6 + 15 + 6
	}
	return width < required
}

// toggle 是全应用的开关：静息时滑块打开取 AccentText（避免暗色下与近白强调色糊在一起），
// 支持点击与水平拖动；按下、拖动或切换滑动中抬起拉长为玻璃镜片，拉到边缘时滑槽一起做有界弹性拉伸。
func toggle(c *ui.Context, on *bool) ui.Element {
	const stretchLimit = float32(5.5)
	t := c.Theme()
	sw := ui.SwitchBase(c, on).Size(t.Space(9), t.Space(5)).Radius(t.Space(2.5)).Background(ui.Transparent)
	st := ui.Local(sw, toggleDragKey{}, func() toggleDragState { return toggleDragState{} })
	dx, _, held := sw.Dragged()
	canceled := sw.PressCanceled()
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
	reduceMotion := kitPrefs(c).ReduceMotion
	var pos, stretch float32
	switch {
	case st.dragging && st.moved:
		pos = sw.Jump("knob", st.dragPos)
		if !reduceMotion {
			stretch = sw.Jump("stretch", rubberband(st.rawOver, stretchLimit))
		}
	case reduceMotion:
		pos = target
	default:
		pos = sw.Spring("knob", target, toggleSpring)
		stretch = sw.Spring("stretch", 0, toggleSpring)
	}
	clamped := min(max(pos, 0), 1)
	moving := !reduceMotion && ((clamped > 0.02 && clamped < 0.98) || math.Abs(float64(stretch)) > 0.2)
	var liftTarget float32
	if sw.Pressed() || st.dragging || moving {
		liftTarget = 1
	}
	lift := liftTarget
	if !reduceMotion {
		lift = sw.Animate("lift", liftTarget, 120*time.Millisecond)
	} else if !sw.Pressed() && !st.dragging {
		lift = 0
	}
	off := t.Border.Mix(t.Text, 0.15)
	trackCol := off.Mix(t.Accent, clamped)
	knob := ui.RGB(255, 255, 255).Mix(t.AccentText, clamped)
	stretchU := min(float32(math.Abs(float64(stretch)))/stretchLimit, 1)
	sw.Draw(func(p *ui.Painter, r ui.Rect) {
		tr := stretchRect(r, stretch, stretchLimit, 1.8)
		p.Fill(tr, trackCol, tr.H*0.5)
		if kitPainterPrefs(p).HighContrast {
			p.Stroke(tr, kitTokensFor(t, true).Border, tr.H*0.5, 1)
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
			p.Shadow(k, rad, 0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.25*solidA))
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
func slider(c *ui.Context, value *float64, lo, hi float64) ui.Element {
	const stretchLimit = float32(7)
	t := c.Theme()
	kw, kh := t.Space(5), t.Space(4)
	s := ui.SliderBase(c, value, lo, hi).Height(t.Space(5)).MinWidth(t.Space(20)).PaddingX(kw / 2).FocusRing(false)
	frac := sliderFraction(*value, lo, hi)
	rtl := c.Direction() == ui.RightToLeft
	if rtl {
		frac = 1 - frac
	}
	reduceMotion := kitPrefs(c).ReduceMotion
	pressed := s.Pressed()
	var heldTarget float32
	if pressed {
		heldTarget = 1
	}
	held := heldTarget
	if !reduceMotion {
		held = s.Animate("held", heldTarget, 140*time.Millisecond)
	}
	var stretch float32
	if !reduceMotion {
		if pressed {
			bounds := s.LayoutBounds()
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
			stretch = s.Jump("stretch", rubberband(over, stretchLimit))
		} else {
			stretch = s.Spring("stretch", 0, capsuleSpring)
		}
	}
	stretchU := min(float32(math.Abs(float64(stretch)))/stretchLimit, 1)
	fill := t.Accent
	s.Draw(func(p *ui.Painter, r ui.Rect) {
		h := t.Space(1.5)
		cy := r.Y + r.H/2
		rawTrack := ui.Rect{X: r.X, Y: cy - h/2, W: r.W, H: h}
		track := stretchRect(rawTrack, stretch, stretchLimit, 1.2)
		th := track.H
		x := track.X + kw/2 + max(track.W-kw, 0)*frac
		kind := sliderLensMode(p)

		p.Fill(track, t.Border, th/2)
		if kitPainterPrefs(p).HighContrast {
			p.Stroke(track, kitTokensFor(t, true).BorderStrong, th/2, 1)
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
		face := ui.RGB(255, 255, 255)
		if t.Dark {
			face = ui.RGB(224, 225, 225)
		}
		solidA := float32(1)
		if kind != sliderLensSolid {
			solidA = 1 - held
		}
		if solidA > 0.005 {
			p.Shadow(k, rad, 0, 0.5, 1, 0, ui.RGBA(0, 0, 0, 0.08*solidA))
			p.Shadow(k, rad, 0, 1.5, 7, 0, ui.RGBA(0, 0, 0, 0.10*solidA))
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
			p.FocusRing(k, [4]float32{rad, rad, rad, rad})
		}
	})
	return s
}
