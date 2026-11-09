package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// 按钮弹出的面板照 FlClash 的做法从按钮里长出来，面板盖在按钮上（右上角对齐）。
// FlClash 用的是 prism_ui（GPL-3.0），这里只照它的做法和它在 iOS 27 上量的弹簧参数自己写，没搬代码。
//
// 打开：面板的玻璃从按钮中心一颗小圆（按钮短边的 0.41）长出来，宽高一起放大、中心移向面板中心，
// 半路往面板那边多坠一下再弹回；圆角先是圆的，晚 70 毫秒才由另一根弹簧收成面板的圆角。
// 按钮本身变成一颗小水滴，带着图标往面板里沉、缩到四分之一，图标边走边糊掉。
// 关上：玻璃一路缩回按钮中心那颗小圆，同时那颗水滴从面板里长回按钮的大小，冲过原位一点再落回，
// 最后剩下的就是按钮本身。内容开时从小到大、由糊变清，关时 0.1 秒内糊掉。
// 水滴靠近玻璃边时，两块像 prism 那样粘成一整块玻璃（googlass.go）；沉进面板后只画面板（navGlass）。
// 水滴上还叠一层按钮的底色，开时褪掉、关时浓回来，最后就是按钮原样。

const (
	morphOpenSecs  = 0.45 // 开到这时弹簧已经停稳，直接换成面板本身
	morphCloseSecs = 0.5

	morphSeed      = 0.41 // 玻璃起点那颗小圆占按钮短边多少，关时也缩回这么大
	morphDropShare = 0.25 // 水滴最后缩到按钮的多少，往面板中心沉多远
	morphDropRoom  = 28 + 8
	morphCornerLag = 0.07 // 圆角比大小晚多少秒开始收
	morphCornerArc = 0.48 // 圆角起始时多出面板宽的多少
)

// morphSpring 是从 0 弹到 1 的弹簧（质量 1、起始速度 0），t 是秒。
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

// riseAndFall 在 peak 秒时到 1，前后都回到 0；sharp 越大越尖。用来做开关时往外多坠一下。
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

// popPhase 是弹出面板在开还是在关；开的动画放完就停在开着。
type popPhase uint8

const (
	popClosed popPhase = iota
	popOpening
	popClosing
)

// popMotion 是一个弹出面板的变形进度，存在应用状态里，跟开关放在一起。
type popMotion struct {
	phase popPhase
	start time.Time // 这一段从 0 秒放起的时刻
	from  float32   // 关的时候：开到第几秒被关的（开好了就是 morphOpenSecs）
	hover bool      // 点开那一刻按钮是否被悬停：玻璃按钮悬停时亮边更亮，水滴开头要接上它

}

func (m *popMotion) since(now time.Time) float32 { return float32(now.Sub(m.start).Seconds()) }

func (m *popMotion) play(phase popPhase, at float32, now time.Time) {
	m.phase, m.start = phase, now.Add(-time.Duration(float64(at)*float64(time.Second)))
}

// follow 让进度跟上开关。开到一半关：从那一刻的形状缩回去。关到一半又开：按关了多少倒退开的进度
// 接着开（形状会跳一下，prism 也是这样）。减少动画时不变形：打开直接开好，关上直接没有（面板交给 Exit 淡出）。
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

// 减少动画时内容的淡入淡出
const morphAlpha = "morph.alpha"

var (
	morphFadeIn  = ui.Animation{Duration: 220 * time.Millisecond, NonMotion: true}
	morphFadeOut = ui.Animation{Duration: 100 * time.Millisecond, NonMotion: true}
)

// popSource 是弹出面板所从出的按钮，变形时那颗水滴用它装成按钮的样子。
// glass 是按钮本身就是玻璃（glassButton）：水滴从头到尾都是同一块玻璃，fill 是选中时染的那层灰；
// 不是玻璃时 fill 是按钮此刻的底色（悬停时是悬停色），玻璃在前 0.1 秒里显出来。glyph 画按钮里的图标。
type popSource struct {
	glass bool
	fill  ui.Color
	glyph func()
}

// glassTintFill 是玻璃染色 tint 叠在玻璃上看起来的那层颜色：glass 按 tint 的透明度的 0.88 混进去。
func glassTintFill(tint ui.Color) ui.Color {
	tint.A = uint8(float32(tint.A) * 0.88)
	return tint
}

// morphShape 是某一刻的形状：面板的玻璃、它的圆角、带图标的水滴，以及开到多少（0 是按钮，1 是面板）。
type morphShape struct {
	glass  ui.Rect
	radius float32
	drop   ui.Rect
	open   float32 // 开的时候是开到多少；关的时候是被关那一刻开到多少
	back   float32 // 关的时候缩回去多少（0 是刚关，1 是回到按钮）
}

// dropGap 是水滴离玻璃边还有多远（在玻璃里面为正，伸出去为负）。
func (s morphShape) dropGap() float32 {
	d := s.drop
	dr := min(d.W, d.H) / 2
	if dr <= 0 {
		return float32(math.Inf(1))
	}
	// 胶囊两头的圆心，各量一次
	gap := float32(math.Inf(1))
	for _, p := range [2]ui.Point{{X: d.X + dr, Y: d.Y + dr}, {X: d.X + d.W - dr, Y: d.Y + d.H - dr}} {
		gap = min(gap, -sdRound(p, s.glass, s.radius)-dr)
	}
	return gap
}

// seedInside 是面板那块离水滴边还有多远（藏在水滴里为正，长出去为负）。只在开头和收尾面板比水滴小时
// 有意义：那时面板差不多是圆的，按圆算。
func (s morphShape) seedInside() float32 {
	d, g := s.drop, s.glass
	if d.W <= 0 || d.H <= 0 {
		return float32(math.Inf(-1))
	}
	dc, gc := center(d), center(g)
	far := float32(math.Hypot(float64(gc.X-dc.X), float64(gc.Y-dc.Y))) + max(g.W, g.H)/2
	return min(d.W, d.H)/2 - far
}

// sdRound 是 p 到圆角矩形边的有向距离（外面为正），跟 googlass.go 着色器里的 sdBox 一样。
func sdRound(p ui.Point, r ui.Rect, radius float32) float32 {
	hx, hy := r.W/2, r.H/2
	rd := min(radius, hx, hy)
	qx, qy := abs32(p.X-r.X-hx)-(hx-rd), abs32(p.Y-r.Y-hy)-(hy-rd)
	mx, my := max(qx, 0), max(qy, 0)
	return float32(math.Hypot(float64(mx), float64(my))) + min(max(qx, qy), 0) - rd
}

// morphGeom 是按钮和面板在面板自己坐标里的位置，算每一刻的形状用。
type morphGeom struct {
	anchor, card ui.Rect
	radius       float32 // 面板开好后的圆角
}

// beyond 是按钮比圆多出的长度：胶囊按钮收回时玻璃保留这段，回到按钮里还是胶囊。
func (g morphGeom) beyond() (w, h float32) {
	a := g.anchor
	return max(0, a.W-a.H), max(0, a.H-a.W)
}

// opening 是开到第 t 秒的形状。
func (g morphGeom) opening(t float32) morphShape {
	a, card := g.anchor, g.card
	home, mid := center(a), center(card)
	p := morphOpenSpring.at(t)
	scale := lerp(morphSeed*min(a.W, a.H)/card.W, 1, p)
	// 高从和宽一样（圆）走到面板的高，所以前段是圆的，后段才成面板的比例
	height := lerp(card.W, card.H, p)
	to := mid.Y - home.Y
	dip := sign32(to) * (min(1, abs32(to)/30)*23 + 0.124*abs32(to)) * riseAndFall(t, 0.098, 3.3)
	bw, bh := g.beyond()
	rest := 1 - clamp01(p)
	glass := centered(ui.Point{X: lerp(home.X, mid.X, p), Y: lerp(home.Y, mid.Y, p) + dip},
		max(0, card.W*scale+bw*rest), max(0, height*scale+bh*rest))
	corners := g.radius + card.W*morphCornerArc*(1-morphCornerSpring.at(t-morphCornerLag))
	radius := min(max(0, min(height/2, corners)*scale), min(glass.W, glass.H)/2)

	// 水滴往面板中心沉四分之一的路，但离面板边留出地方，不戳到玻璃外面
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

// closing 是关到第 t 秒的形状，from 是开到第几秒被关的。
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
	// 弹簧到最后还在微微晃，最后 0.1 秒把晃收掉，水滴正好落在按钮上、换回按钮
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

// popMorph 是从 anchor 里长出来的弹出面板，开关跟 PopoverBase 一样看 *open，点外面、按 Esc 也会关；
// m 记着变形进度。radius 是面板打开后的圆角。panel 只定面板的大小、位置（AttachTo 盖在按钮上）和
// 无障碍名字，玻璃由这里画；body 画内容。
func popMorph(c *ui.Context, anchor ui.Element, open *bool, m *popMotion, src popSource, radius float32, panel func(p ui.Element), body func()) {
	t := c.Theme()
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
		// 内容前面的玻璃、水滴每帧数目不同，内容层要靠 Key 认出是同一个，滚动位置之类才不丢。
		// 玻璃和水滴是绝对定位的，默认画在排版里的内容上面，内容要抬一层
		content := func() ui.Element { return ui.Column(c.Key("morph.body")).Shrink(1).MinHeight(0).ZIndex(1) }
		// 面板第一帧还没排版，不知道要长成多大；这一帧按钮还原样显示，面板先不露，等排好再从头开
		if box.W <= 0 || box.H <= 0 {
			if m.phase == popOpening && !reduce {
				m.play(popOpening, 0, now)
			}
			content().Opacity(0).Children(body)
			return
		}
		// 变形时按钮由水滴代替，先藏起来；长好（或只淡入淡出）后面板盖着按钮才藏，
		// 像阅读器顶栏那样面板在按钮下面的，按钮照常显示
		covered := box.X < a.X+a.W && a.X < box.X+box.W && box.Y < a.Y+a.H && a.Y < box.Y+box.H
		if covered || !reduce && !settled {
			anchor.Opacity(0)
		}
		if reduce {
			p.Transition(ui.ElementTransition{Exit: &ui.Motion{Opacity: 0}, ExitDuration: 150 * time.Millisecond})
			navGlass(ui.Box(c).Absolute().Left(0).Top(0).Size(box.W, box.H).Radius(radius), t, true).Opacity(alpha)
			content().ClipInset(0, 0, 0, 0, radius).Opacity(alpha).Children(body)
			return
		}
		card := ui.Rect{W: box.W, H: box.H}
		if settled {
			navGlass(ui.Box(c).Absolute().Left(0).Top(0).Size(card.W, card.H).Radius(radius), t, true)
			content().ClipInset(0, 0, 0, 0, radius).Children(body)
			return
		}
		g := morphGeom{anchor: ui.Rect{X: a.X - box.X, Y: a.Y - box.Y, W: a.W, H: a.H}, card: card, radius: radius}
		layer := func(at ui.Rect) ui.Element {
			return ui.Box(c).Absolute().Left(at.X).Top(at.Y).Size(at.W, at.H).IgnoreInput(true)
		}

		var s morphShape
		// glassOn 是玻璃显出来多少，fill 是水滴上按钮底色的浓度，face 是图标的浓度，
		// reveal 是内容的浓度，soft 是内容糊多少
		// hover 是水滴还带着按钮悬停时的亮多少
		var glassOn, fill, face, faceBlur, reveal, soft, hover float32
		var zoom float32
		// merge 是粘连的平滑半径（着色器里 smin 的 k）：两块边相距 k 以内就开始往一起鼓，
		// 鼓出来最多 k/4；56 让坠开的玻璃和水滴一路连着
		merge := float32(56)
		var clip bool
		// 按钮不是玻璃：玻璃在前 0.1 秒里显出来，开头那帧还是按钮原样；是玻璃就一直在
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
			// 刚关时先连起来，水滴回到按钮里后再断开
			merge *= min(1, at/0.05) * (1 - absorbed)
			glassOn = bare(m.from)
			if !src.glass {
				// 水滴回到按钮里，玻璃褪掉，剩下按钮的底色
				glassOn = min(glassOn, 1-absorbed)
			}
			// 水滴缩回到哪就有多像按钮
			fill = s.back
			face = lerp(0.2, 1, morphGlyphEase(clamp01(at/0.47)))
			reveal = clamp01(s.open) * (1 - morphEaseOut(clamp01(at/0.1)))
			soft = 8 * (1 - reveal)
			zoom = min(s.glass.W/card.W, s.glass.H/card.H)
		}
		// 水滴沉进面板里就不粘了（prism 也是水滴在里面时只画面板）：越往里粘得越少，
		// 沉进 16 以上只剩面板，形状连续地变回去，不跳
		near := clamp01(1 - s.dropGap()/16)
		merge *= near
		// 粘连会让边挨得近的两块整体往外鼓（最多 merge/4）：刚开时面板那颗小圆还藏在水滴（按钮）里，
		// 两块的边贴得很近，按钮会一下胀一圈。藏在里面时不粘，长出水滴 16 以上才粘满
		merge *= clamp01(-s.seedInside() / 16)

		switch {
		case glassOn <= 0.01 || s.glass.W <= 0 || s.glass.H <= 0:
		case merge <= 0 && s.dropGap() >= 0:
			// 只剩面板那块：用面板本身的玻璃（材质一样），省得每帧跑自写的着色器
			navGlass(layer(s.glass).Radius(s.radius), t, true).Opacity(glassOn)
		default:
			// 玻璃和水滴粘成一整块（googlass.go），阴影各画各的。按钮是玻璃时水滴就是按钮，带按钮的阴影，
			// 沉进面板就收掉；面板那块比水滴小时藏在水滴里，阴影也先不出，免得开头那帧比按钮深
			shadow := float32(1)
			if src.glass {
				dr := min(s.drop.W, s.drop.H)
				glassShadow(layer(s.drop).Radius(dr/2), t).Opacity(glassOn * near)
				shadow = clamp01((min(s.glass.W, s.glass.H) - dr) / 16)
			}
			glassShadow(layer(s.glass).Radius(s.radius), t).Opacity(glassOn * shadow)
			u := gooBounds(s.glass, s.drop, merge)
			rel := func(r ui.Rect) ui.Rect { return ui.Rect{X: r.X - u.X, Y: r.Y - u.Y, W: r.W, H: r.H} }
			layer(u).Opacity(glassOn).Material(gooGlass{
				platter: rel(s.glass), platterR: s.radius,
				drop: rel(s.drop), dropR: min(s.drop.W, s.drop.H) / 2,
				merge: merge, edge: glassEdge(t), hover: hover,
			})
		}
		if fill > 0.01 {
			layer(s.drop).Radius(min(s.drop.W, s.drop.H) / 2).Background(src.fill).Opacity(fill)
		}
		// 图标画在水滴里，跟着水滴缩放
		if face > 0.01 && s.drop.W > 0 && s.drop.H > 0 {
			icon := layer(centered(center(s.drop), g.anchor.W, g.anchor.H)).Center().
				TransformOrigin(0.5, 0.5).Scale(s.drop.W/g.anchor.W, s.drop.H/g.anchor.H).Opacity(face)
			if faceBlur > 0.05 {
				icon.Blur(faceBlur)
			}
			icon.Children(src.glyph)
		}

		// 内容绕面板中心按玻璃的大小缩放、跟着玻璃的中心走；开的时候按玻璃的形状裁
		bd := content()
		if reveal <= 0.01 || zoom <= 0.01 {
			bd.Opacity(0).Children(body)
			return
		}
		mid, gc := center(card), center(s.glass)
		dx, dy := gc.X-mid.X, gc.Y-mid.Y
		bd.TransformOrigin(0.5, 0.5).Scale(zoom, zoom).Translate(dx, dy).Opacity(reveal)
		if clip {
			// 裁剪按内容自己没变换前的坐标算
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
