package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// 弹出面板的按钮变形动效：参考 FlClash（prism_ui，GPL-3.0）的做法与弹簧参数独立实现，未复用其代码。

const (
	morphOpenSecs  = 0.45 // 弹簧停稳后切换为常规面板的阈值
	morphCloseSecs = 0.5

	morphSeed      = 0.41 // 玻璃起点/终点圆占按钮短边的比例
	morphDropShare = 0.25 // 水滴沉入面板后的最终缩放与位移比例
	morphDropRoom  = 28 + 8
	morphCornerLag = 0.07
	morphCornerArc = 0.48
)

// 单位质量、初速度为 0 的阻尼弹簧响应，t 为秒。
type morphSpring struct{ stiffness, ratio float64 }

var (
	morphOpenSpring   = morphSpring{400, 0.754}
	morphCornerSpring = morphSpring{324, 0.75}
	morphDropSpring   = morphSpring{165, 0.8}
)

func (s morphSpring) at(t float32) float32 {
	if t <= 0 {
		return 0
	}
	w0 := math.Sqrt(s.stiffness)
	wd := w0 * math.Sqrt(1-s.ratio*s.ratio)
	d := s.ratio * w0
	x := float64(t)
	return float32(1 - math.Exp(-d*x)*(math.Cos(wd*x)+d/wd*math.Sin(wd*x)))
}

// 脉冲包络：在 peak 秒达到 1，sharp 控制尖锐度。
func riseAndFall(t, peak, sharp float32) float32 {
	if t <= 0 {
		return 0
	}
	x := float64(t / peak)
	return float32(math.Pow(x, float64(sharp)) * math.Exp(float64(sharp)*(1-x)))
}

var (
	morphEaseIn    = ui.CubicBezier(0.42, 0, 1, 1)
	morphEaseOut   = ui.CubicBezier(0, 0, 0.58, 1)
	morphEaseInOut = ui.CubicBezier(0.42, 0, 0.58, 1)
	morphGlyphEase = ui.CubicBezier(0.25, 0.1, 0.25, 1)
)

type popPhase uint8

const (
	popClosed popPhase = iota
	popOpening
	popClosing
)

type popMotion struct {
	phase popPhase
	start time.Time
	from  float32 // 关闭起始时已打开的秒数
	hover bool    // 点开瞬间的悬停状态，用于水滴延续玻璃高亮边
}

func (m *popMotion) since(now time.Time) float32 { return float32(now.Sub(m.start).Seconds()) }

func (m *popMotion) play(phase popPhase, at float32, now time.Time) {
	m.phase, m.start = phase, now.Add(-time.Duration(float64(at)*float64(time.Second)))
}

// 关到一半重开时按关闭进度倒推回开进秒数（形状会跳一下，故意与 prism 一致）；
// ReduceMotion 时直接切态，交由 Exit 淡出。
func (m *popMotion) follow(open, reduce bool, now time.Time) {
	switch {
	case open && m.phase != popOpening:
		at := float32(0)
		if m.phase == popClosing {
			at = m.from * (1 - clamp01(m.since(now)/morphCloseSecs))
		}
		if reduce {
			at = morphOpenSecs
		}
		m.play(popOpening, at, now)
	case !open && m.phase == popOpening:
		if reduce {
			m.phase = popClosed
			return
		}
		m.from = min(m.since(now), morphOpenSecs)
		m.play(popClosing, 0, now)
	case m.phase == popClosing && (reduce || m.since(now) >= morphCloseSecs):
		m.phase = popClosed
	}
}

const morphAlpha = "morph.alpha"

var (
	morphFadeIn  = ui.Animation{Duration: 220 * time.Millisecond, NonMotion: true}
	morphFadeOut = ui.Animation{Duration: 100 * time.Millisecond, NonMotion: true}
)

// glass 为真时 fill 为选中态染灰，否则为按钮当前底色（玻璃在前 0.1s 渐显）。
type popSource struct {
	glass bool
	fill  ui.Color
	glyph func()
}

// 匹配 liquidglass.go 中选中态 tint 按 0.88 透明度混入的视觉结果。
func glassTintFill(tint ui.Color) ui.Color {
	tint.A = uint8(float32(tint.A) * 0.88)
	return tint
}

type morphShape struct {
	glass  ui.Rect
	radius float32
	drop   ui.Rect
	open   float32 // 开时为当前进度；关时为中断时刻的打开进度
	back   float32 // 关时回缩进度（0 刚关，1 回到按钮）
}

// 水滴到玻璃边缘的有向距离（内部为正，伸出为负）。
func (s morphShape) dropGap() float32 {
	d := s.drop
	dr := min(d.W, d.H) / 2
	if dr <= 0 {
		return float32(math.Inf(1))
	}
	gap := float32(math.Inf(1))
	for _, p := range [2]ui.Point{{X: d.X + dr, Y: d.Y + dr}, {X: d.X + d.W - dr, Y: d.Y + d.H - dr}} {
		gap = min(gap, -sdRound(p, s.glass, s.radius)-dr)
	}
	return gap
}

// 面板到水滴边缘的有向距离（藏在水滴内为正）；按圆近似，仅在起止面板小于水滴时有效。
func (s morphShape) seedInside() float32 {
	d, g := s.drop, s.glass
	if d.W <= 0 || d.H <= 0 {
		return float32(math.Inf(-1))
	}
	dc, gc := center(d), center(g)
	far := float32(math.Hypot(float64(gc.X-dc.X), float64(gc.Y-dc.Y))) + max(g.W, g.H)/2
	return min(d.W, d.H)/2 - far
}

// 圆角矩形 SDF（外部为正），需与 liquidglass.go 着色器的 sdBox 保持一致。
func sdRound(p ui.Point, r ui.Rect, radius float32) float32 {
	hx, hy := r.W/2, r.H/2
	rd := min(radius, hx, hy)
	qx, qy := abs32(p.X-r.X-hx)-(hx-rd), abs32(p.Y-r.Y-hy)-(hy-rd)
	mx, my := max(qx, 0), max(qy, 0)
	return float32(math.Hypot(float64(mx), float64(my))) + min(max(qx, qy), 0) - rd
}

// 面板局部坐标下的按钮与面板几何区域。
type morphGeom struct {
	anchor, card ui.Rect
	radius       float32
}

// 按钮相对正圆多出的宽高，使胶囊按钮收回时玻璃保留胶囊形状而非退化成圆。
func (g morphGeom) beyond() (w, h float32) {
	a := g.anchor
	return max(0, a.W-a.H), max(0, a.H-a.W)
}

func (g morphGeom) opening(t float32) morphShape {
	a, card := g.anchor, g.card
	home, mid := center(a), center(card)
	p := morphOpenSpring.at(t)
	scale := lerp(morphSeed*min(a.W, a.H)/card.W, 1, p)
	height := lerp(card.W, card.H, p)
	to := mid.Y - home.Y
	dip := sign32(to) * (min(1, abs32(to)/30)*23 + 0.124*abs32(to)) * riseAndFall(t, 0.098, 3.3)
	bw, bh := g.beyond()
	rest := 1 - clamp01(p)
	glass := centered(ui.Point{X: lerp(home.X, mid.X, p), Y: lerp(home.Y, mid.Y, p) + dip},
		max(0, card.W*scale+bw*rest), max(0, height*scale+bh*rest))
	corners := g.radius + card.W*morphCornerArc*(1-morphCornerSpring.at(t-morphCornerLag))
	radius := min(max(0, min(height/2, corners)*scale), min(glass.W, glass.H)/2)

	// 限制水滴沉入终点，避免戳出面板边缘
	room := max(a.W, a.H)*morphDropShare/2 + morphDropRoom
	sunk := ui.Point{X: lerp(home.X, mid.X, morphDropShare), Y: lerp(home.Y, mid.Y, morphDropShare)}
	target := mid
	if card.W > 2*room && card.H > 2*room {
		target = ui.Point{X: min(max(sunk.X, room), card.W-room), Y: min(max(sunk.Y, room), card.H-room)}
	}
	k := lerp(1, morphDropShare, p)
	drop := centered(ui.Point{X: lerp(home.X, target.X, p), Y: lerp(home.Y, target.Y, p)}, a.W*k, a.H*k)
	return morphShape{glass: glass, radius: radius, drop: drop, open: p}
}

func (g morphGeom) closing(t, from float32) morphShape {
	a, card := g.anchor, g.card
	home := center(a)
	start := morphShape{glass: card, radius: g.radius, open: 1,
		drop: centered(ui.Point{X: lerp(home.X, card.X+card.W/2, morphDropShare), Y: lerp(home.Y, card.Y+card.H/2, morphDropShare)},
			a.W*morphDropShare, a.H*morphDropShare)}
	if from < morphOpenSecs {
		start = g.opening(from)
	}
	f, fd := start.glass, start.drop
	// 末尾 0.1s 收敛弹簧余振，保证水滴与按钮精准对齐切换
	ringing := 1 - morphEaseIn(clamp01((t-0.4)/0.1))
	p := 1 + (morphDropSpring.at(t)-1)*ringing
	to := center(f).Y - home.Y
	away := sign32(to)
	dip := min(0.21*abs32(to), 22) * riseAndFall(t, 0.072, 2.4)
	lift := min(0.25*abs32(to), 19) * riseAndFall(t, 0.176, 4.9)
	scale := lerp(1, morphSeed*min(a.W, a.H)/max(f.W, f.H), p)
	bw, bh := g.beyond()
	in := clamp01(p)
	glass := centered(ui.Point{X: lerp(center(f).X, home.X, p), Y: lerp(center(f).Y, home.Y, p) + away*dip*ringing},
		max(0, f.W*scale+bw*in), max(0, lerp(f.H, f.W, p)*scale+bh*in))
	radius := min(max(0, lerp(start.radius, f.W/2, p)*scale), min(glass.W, glass.H)/2)
	drop := centered(ui.Point{X: lerp(center(fd).X, home.X, p), Y: lerp(center(fd).Y, home.Y, p) - away*lift*ringing},
		lerp(fd.W, a.W, p), lerp(fd.H, a.H, p))
	return morphShape{glass: glass, radius: radius, drop: drop, open: start.open, back: in}
}

// panel 仅负责设置尺寸、AttachTo 定位与无障碍标签，玻璃与进出场动效由 popMorph 统一绘制。
func popMorph(c *ui.Context, anchor ui.Element, open *bool, m *popMotion, src popSource, radius float32, panel func(p ui.Element), body func()) {
	now := c.Now()
	reduce := c.Preferences().ReduceMotion
	fade, target := morphFadeOut, float32(0)
	if *open {
		fade, target = morphFadeIn, 1
	}
	alpha := anchor.AnimateTo(morphAlpha, target, fade)
	was := m.phase
	m.follow(*open, reduce, now)
	if m.phase == popOpening && was != popOpening {
		m.hover = anchor.Hovered()
	}
	if m.phase == popClosed {
		return
	}
	at := m.since(now)
	settled := m.phase == popOpening && at >= morphOpenSecs
	if !reduce && !settled {
		c.AnimationFrame()
	}
	o := true
	ui.PopoverBase(c, anchor, &o, func(p ui.Element) {
		panel(p)
		p.IgnoreInput(!*open)
		box, a := p.LayoutBounds(), anchor.Bounds()
		// 玻璃/水滴层数每帧不同，内容层需固定 Key 以保持滚动等状态；ZIndex(1) 确保流式内容不被绝对定位玻璃盖住
		content := func() ui.Element { return ui.Column(c.Key("morph.body")).Shrink(1).MinHeight(0).ZIndex(1) }
		// 首帧尚未排版出面板尺寸，先保持隐藏并在排版后从 0 秒起播变形
		if box.W <= 0 || box.H <= 0 {
			if m.phase == popOpening && !reduce {
				m.play(popOpening, 0, now)
			}
			content().Opacity(0).Children(body)
			return
		}
		// 仅当面板覆盖按钮或处于变形期时隐藏原按钮；如阅读器顶栏面板位于按钮下方则不隐藏
		covered := box.X < a.X+a.W && a.X < box.X+box.W && box.Y < a.Y+a.H && a.Y < box.Y+box.H
		if covered || !reduce && !settled {
			anchor.Opacity(0)
		}
		if reduce {
			p.Transition(ui.ElementTransition{Exit: &ui.Motion{Opacity: 0}, ExitDuration: 150 * time.Millisecond})
			navGlass(ui.Box(c).Absolute().Left(0).Top(0).Size(box.W, box.H).Radius(radius)).Opacity(alpha)
			content().ClipInset(0, 0, 0, 0, radius).Opacity(alpha).Children(body)
			return
		}
		card := ui.Rect{W: box.W, H: box.H}
		if settled {
			navGlass(ui.Box(c).Absolute().Left(0).Top(0).Size(card.W, card.H).Radius(radius))
			content().ClipInset(0, 0, 0, 0, radius).Children(body)
			return
		}
		g := morphGeom{anchor: ui.Rect{X: a.X - box.X, Y: a.Y - box.Y, W: a.W, H: a.H}, card: card, radius: radius}
		layer := func(at ui.Rect) ui.Element {
			return ui.Box(c).Absolute().Left(at.X).Top(at.Y).Size(at.W, at.H).IgnoreInput(true)
		}

		var s morphShape
		var glassOn, fill, face, faceBlur, reveal, soft, hover float32
		var zoom float32
		// smin 平滑半径 k 会使邻近边外鼓最多 k/4；56 足以让分离的玻璃与水滴持续粘连
		merge := float32(56)
		var clip bool
		bare := func(t float32) float32 {
			if src.glass {
				return 1
			}
			return min(1, t/0.1)
		}
		if m.phase == popOpening {
			s = g.opening(at)
			done := clamp01(s.open)
			glassOn, fill = bare(at), 1-done
			if src.glass && m.hover {
				hover = 1 - done
			}
			under := min(1, done/0.25)
			face, faceBlur = 1-under, 4*under
			reveal, clip = done, true
			bump := 1.9 * riseAndFall(at, 0.069, 2.1)
			soft = float32(math.Hypot(float64(4*(1-done)), float64(bump)))
			zoom = s.glass.W / card.W
		} else {
			s = g.closing(at, m.from)
			absorbed := morphEaseInOut(clamp01((at/morphCloseSecs - 0.6) / 0.3))
			merge *= min(1, at/0.05) * (1 - absorbed)
			glassOn = bare(m.from)
			if !src.glass {
				glassOn = min(glassOn, 1-absorbed)
			}
			fill = s.back
			face = lerp(0.2, 1, morphGlyphEase(clamp01(at/0.47)))
			reveal = clamp01(s.open) * (1 - morphEaseOut(clamp01(at/0.1)))
			soft = 8 * (1 - reveal)
			zoom = min(s.glass.W/card.W, s.glass.H/card.H)
		}
		// 水滴完全沉入面板后衰减粘连以平滑过渡到单面板；初开时面板小圆仍藏在按钮内，未长出前同样抑制粘连防止按钮外鼓
		near := clamp01(1 - s.dropGap()/16)
		merge *= near
		merge *= clamp01(-s.seedInside() / 16)

		switch {
		case glassOn <= 0.01 || s.glass.W <= 0 || s.glass.H <= 0:
		case merge <= 0 && s.dropGap() >= 0:
			// 仅剩面板时切回 navGlass，省去水滴粘连计算与 CPU 降级时的分块绘制
			navGlass(layer(s.glass).Radius(s.radius)).Opacity(glassOn)
		default:
			u := gooBounds(s.glass, s.drop, merge)
			rel := func(r ui.Rect) ui.Rect { return ui.Rect{X: r.X - u.X, Y: r.Y - u.Y, W: r.W, H: r.H} }
			layer(u).Opacity(glassOn).Material(gooGlass{
				platter: rel(s.glass), platterR: s.radius,
				drop: rel(s.drop), dropR: min(s.drop.W, s.drop.H) / 2,
				merge: merge, hover: hover, rev: glassRev,
			})
		}
		if fill > 0.01 {
			layer(s.drop).Radius(min(s.drop.W, s.drop.H) / 2).Background(src.fill).Opacity(fill)
		}
		if face > 0.01 && s.drop.W > 0 && s.drop.H > 0 {
			icon := layer(centered(center(s.drop), g.anchor.W, g.anchor.H)).Center().
				TransformOrigin(0.5, 0.5).Scale(s.drop.W/g.anchor.W, s.drop.H/g.anchor.H).Opacity(face)
			if faceBlur > 0.05 {
				icon.Blur(faceBlur)
			}
			icon.Children(src.glyph)
		}

		bd := content()
		if reveal <= 0.01 || zoom <= 0.01 {
			bd.Opacity(0).Children(body)
			return
		}
		mid, gc := center(card), center(s.glass)
		dx, dy := gc.X-mid.X, gc.Y-mid.Y
		bd.TransformOrigin(0.5, 0.5).Scale(zoom, zoom).Translate(dx, dy).Opacity(reveal)
		if clip {
			// ClipInset 按内容变换前的局部坐标计算
			in := func(edge, middle, by float32) float32 { return middle + (edge-middle-by)/zoom }
			bd.ClipInset(in(s.glass.Y, mid.Y, dy), card.W-in(s.glass.X+s.glass.W, mid.X, dx),
				card.H-in(s.glass.Y+s.glass.H, mid.Y, dy), in(s.glass.X, mid.X, dx), s.radius/zoom)
		}
		if soft > 0.1 {
			bd.Blur(soft)
		}
		bd.Children(body)
	})
	if !o && *open {
		*open = false
	}
}

func clamp01(v float32) float32 { return min(max(v, 0), 1) }

func abs32(v float32) float32 { return max(v, -v) }

func sign32(v float32) float32 {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}

func center(r ui.Rect) ui.Point { return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2} }

func centered(p ui.Point, w, h float32) ui.Rect {
	return ui.Rect{X: p.X - w/2, Y: p.Y - h/2, W: w, H: h}
}
