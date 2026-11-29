package main

import (
	"github.com/egoist/mygo/ui"
)

// popSource 描述弹出变形的起点按钮外观：
// glass 为真时表示触发按钮本身是玻璃按钮，tint 为其选中染灰（如过滤/语言角标选中态）；
// glass 为假时表示触发按钮是普通/裸按钮（如阅读器顶栏图标或添加按钮），tint 为按钮底色。
type popSource struct {
	glass bool
	slide bool
	tint  ui.Color
	glyph func()
}

type popParentState struct {
	closing bool
	reveal  float32
	blur    float32
	zoom    float32
	dx, dy  float32
	cardCX  float32
	cardCY  float32
}

var popMorphStack []popParentState

func runPopBody(st popParentState, body func()) {
	popMorphStack = append(popMorphStack, st)
	defer func() {
		popMorphStack = popMorphStack[:len(popMorphStack)-1]
	}()
	body()
}

// popMorph 统一接管弹出面板的玻璃表面、水滴融合形变、图标过渡、内容裁剪与外部关闭同步。
// panel 仅负责设置尺寸、AttachTo 定位、快捷键与无障碍标签。
func popMorph(c *ui.Context, anchor ui.Element, open *bool, m *popMotion, src popSource, radius float32, panel func(p ui.Element), body func()) {
	var par popParentState
	hasParent := len(popMorphStack) > 0
	if hasParent {
		par = popMorphStack[len(popMorphStack)-1]
	}
	if m.parentDismiss && !(hasParent && par.closing) {
		m.reset()
	}
	parentClosing := hasParent && par.closing
	if parentClosing {
		*open = false
		if m.closed() {
			return
		}
		m.parentDismiss = true
		if par.reveal <= 0.01 || m.lastFrame.ContentReveal <= 0.01 {
			m.reset()
			return
		}
	} else if !*open && m.closed() {
		return
	}
	now := c.Now()
	reduce := c.Preferences().ReduceMotion
	anchorHovered := anchor.Hovered()

	o := true
	// 按 motion 定键：不定键时 mygo 按浮层里的先后位置认面板，排在前面的浮层一删，后面的就丢状态、闪一帧。
	ui.PopoverBase(c.Key(m), anchor, &o, func(p ui.Element) {
		panel(p)
		if parentClosing {
			p.IgnoreInput(true)
			box, a := p.LayoutBounds(), anchor.Bounds()
			if box.W <= 0 || box.H <= 0 {
				m.reset()
				return
			}
			alpha := clamp01(par.reveal * m.lastFrame.ContentReveal)
			if alpha <= 0.01 {
				m.reset()
				return
			}
			if box.X < a.X+a.W && a.X < box.X+box.W && box.Y < a.Y+a.H && a.Y < box.Y+box.H {
				anchor.Opacity(0)
			}
			zoom := par.zoom
			if zoom <= 0.01 {
				zoom = 1
			}
			icx, icy := box.X+box.W*0.5, box.Y+box.H*0.5
			idx := par.dx + (icx-par.cardCX)*(zoom-1)
			idy := par.dy + (icy-par.cardCY)*(zoom-1)

			surf := ui.Box(c).Absolute().Left(0).Top(0).Size(box.W, box.H).IgnoreInput(true).
				TransformOrigin(0.5, 0.5).Scale(zoom, zoom).Translate(idx, idy).
				Material(morphSurface{
					Platter:     ui.Rect{W: box.W, H: box.H},
					PlatterR:    radius,
					StyleMix:    1,
					Alpha:       1,
					CardMinSide: min(box.W, box.H),
					Rev:         glassRev,
				})
			if alpha < 0.999 {
				surf.Opacity(alpha)
			}
			bd := ui.Column(c.Key("morph.body")).Shrink(1).MinHeight(0).ZIndex(1).
				ClipInset(0, 0, 0, 0, radius).Opacity(alpha).
				TransformOrigin(0.5, 0.5).Scale(zoom, zoom).Translate(idx, idy)
			bd.Children(func() {
				bl := ui.Column(c.Key("morph.blur")).Shrink(1).MinHeight(0)
				if par.blur > 0.1 {
					bl.Blur(par.blur)
				}
				bl.Children(func() {
					runPopBody(popParentState{
						closing: true,
						reveal:  alpha,
						blur:    par.blur,
						zoom:    zoom,
						dx:      idx,
						dy:      idy,
						cardCX:  icx,
						cardCY:  icy,
					}, body)
				})
			})
			c.AnimationFrame()
			return
		}
		p.IgnoreInput(!*open)
		box, a := p.LayoutBounds(), anchor.Bounds()

		// 所有分支保持 morph.body -> morph.blur -> body 树结构一致，防止状态切换丢失滚动位置与输入焦点。
		renderBody := func(styleBody func(bd ui.Element), blur float32, parSt popParentState) {
			bd := ui.Column(c.Key("morph.body")).Shrink(1).MinHeight(0).ZIndex(1)
			if styleBody != nil {
				styleBody(bd)
			}
			bd.Children(func() {
				bl := ui.Column(c.Key("morph.blur")).Shrink(1).MinHeight(0)
				if blur > 0.1 {
					bl.Blur(blur)
				}
				if reduce && !*open {
					if prev := m.lastFrame.CardRect; prev.W > 0 && prev.H > 0 {
						bl.Size(prev.W, prev.H)
					}
					return
				}
				bl.Children(func() {
					runPopBody(parSt, body)
				})
			})
		}

		// 首帧尚未排版出面板或锚点尺寸时先保持内容透明以完成度量，不隐藏原触发按钮。
		if box.W <= 0 || box.H <= 0 || a.W <= 0 || a.H <= 0 {
			m.update(now, morphConfig{
				Open:          *open,
				AnchorRect:    ui.Rect{W: a.W, H: a.H},
				AnchorRadius:  min(a.W, a.H) * 0.5,
				CardRadius:    radius,
				HasGlass:      src.glass,
				Slide:         src.slide,
				AnchorHovered: anchorHovered,
				ReduceMotion:  reduce,
			})
			if *open || !m.closed() {
				c.AnimationFrame()
			}
			renderBody(func(bd ui.Element) { bd.Opacity(0) }, 0, popParentState{closing: !*open})
			return
		}

		covered := box.X < a.X+a.W && a.X < box.X+box.W && box.Y < a.Y+a.H && a.Y < box.Y+box.H
		wasClosed := m.closed()
		frame := m.update(now, morphConfig{
			Open:            *open,
			AnchorRect:      ui.Rect{X: a.X - box.X, Y: a.Y - box.Y, W: a.W, H: a.H},
			AnchorRadius:    min(a.W, a.H) * 0.5,
			CardRect:        ui.Rect{W: box.W, H: box.H},
			CardRadius:      radius,
			HasGlass:        src.glass,
			ExternalTrigger: !covered,
			Slide:           src.slide,
			AnchorHovered:   anchorHovered,
			ReduceMotion:    reduce,
		})

		if frame.Phase == popClosed {
			if !wasClosed {
				c.AnimationFrame()
			}
			return
		}
		if !frame.Settled {
			c.AnimationFrame()
		}

		layer := func(at ui.Rect) ui.Element {
			return ui.Box(c).Absolute().Left(at.X).Top(at.Y).Size(at.W, at.H).IgnoreInput(true)
		}

		if src.slide {
			ox := clamp01((a.X + a.W*0.5 - box.X) / box.W)
			oy := float32(0)
			if a.Y+a.H*0.5 > box.Y+box.H*0.5 {
				oy = 1
			}
			switch {
			case frame.Settled:
				navGlass(layer(ui.Rect{W: box.W, H: box.H}).Radius(radius))
			case frame.GlassAlpha > 0.005:
				g := navGlass(layer(ui.Rect{W: box.W, H: box.H}).Radius(radius))
				if !frame.ReduceMotion && (frame.ContentZoom != 1 || frame.ContentDY != 0) {
					g.TransformOrigin(ox, oy).Scale(frame.ContentZoom, frame.ContentZoom).Translate(0, frame.ContentDY)
				}
				if frame.GlassAlpha < 0.999 {
					g.Opacity(frame.GlassAlpha)
				}
			}
			parClosing := !*open || frame.Phase == popClosing
			pivotX, pivotY := box.X+box.W*ox, box.Y+box.H*oy
			if frame.Settled {
				renderBody(func(bd ui.Element) {
					bd.ClipInset(0, 0, 0, 0, radius)
				}, 0, popParentState{
					closing: parClosing,
					reveal:  1,
					zoom:    1,
					cardCX:  pivotX,
					cardCY:  pivotY,
				})
			} else {
				renderBody(func(bd ui.Element) {
					bd.ClipInset(0, 0, 0, 0, radius)
					if !frame.ReduceMotion && (frame.ContentZoom != 1 || frame.ContentDY != 0) {
						bd.TransformOrigin(ox, oy).Scale(frame.ContentZoom, frame.ContentZoom).Translate(0, frame.ContentDY)
					}
					if frame.ContentReveal < 0.999 {
						bd.Opacity(frame.ContentReveal)
					}
				}, 0, popParentState{
					closing: parClosing,
					reveal:  frame.ContentReveal,
					zoom:    frame.ContentZoom,
					dy:      frame.ContentDY,
					cardCX:  pivotX,
					cardCY:  pivotY,
				})
			}
			return
		}

		// 仅当内嵌触发或玻璃触发按钮时在变形期（或 ReduceMotion 显影后）隐藏原按钮，并保持稳态覆盖时隐藏以防透出玻璃；
		// 外部裸触发器（如阅读器顶栏图标）全程保持原按钮可见，避免闪烁。
		hideAnchor := (frame.Settled && covered) ||
			((!frame.ExternalTrigger || src.glass) &&
				((!frame.ReduceMotion && !frame.Settled) || (frame.ReduceMotion && frame.ContentReveal > 0.05 && covered)))
		if hideAnchor {
			anchor.Opacity(0)
		}

		hasDrop := frame.Drop.W > 0.01 && frame.Drop.H > 0.01

		switch {
		case frame.ReduceMotion:
			if frame.GlassAlpha > 0.005 {
				g := navGlass(layer(ui.Rect{W: box.W, H: box.H}).Radius(radius))
				if frame.GlassAlpha < 0.999 {
					g.Opacity(frame.GlassAlpha)
				}
			}
		case frame.Settled:
			navGlass(layer(ui.Rect{W: box.W, H: box.H}).Radius(radius))
		default:
			if hideAnchor && !src.glass && src.tint.A > 0 && (1-frame.GlassAlpha) > 0.005 && hasDrop {
				layer(frame.Drop).Radius(frame.DropR).Background(src.tint).Opacity(1 - frame.GlassAlpha)
			}
			if frame.GlassAlpha > 0.005 && frame.Platter.W > 0.01 && frame.Platter.H > 0.01 {
				u := morphUnionBounds(frame.Platter, frame.Drop, frame.Merge, glassPad)
				if u.W > 0 && u.H > 0 {
					rel := func(r ui.Rect) ui.Rect {
						return ui.Rect{X: r.X - u.X, Y: r.Y - u.Y, W: r.W, H: r.H}
					}
					var dropRel ui.Rect
					var dropR float32
					if hasDrop {
						dropRel = rel(frame.Drop)
						dropR = frame.DropR
					}
					surf := layer(u).Material(morphSurface{
						Platter:            rel(frame.Platter),
						PlatterR:           frame.PlatterR,
						Drop:               dropRel,
						DropR:              dropR,
						Merge:              frame.Merge,
						StyleMix:           frame.StyleMix,
						Hover:              frame.HoverAlpha,
						Alpha:              1,
						DropTint:           src.tint,
						DropInteractive:    src.glass,
						PlatterInteractive: false,
						AnchorMinSide:      min(frame.AnchorRect.W, frame.AnchorRect.H),
						CardMinSide:        min(frame.CardRect.W, frame.CardRect.H),
						Rev:                glassRev,
					})
					if frame.GlassAlpha < 0.999 {
						surf.Opacity(frame.GlassAlpha)
					}
				}
			}
		}

		if !frame.ReduceMotion && !frame.Settled && src.glyph != nil {
			if (!frame.ExternalTrigger || src.glass) && frame.GlyphOpacity > 0.005 && frame.GlyphScaleX > 0.001 && frame.GlyphScaleY > 0.001 {
				icon := layer(centered(frame.GlyphCenter, a.W, a.H)).Center().
					TransformOrigin(0.5, 0.5).Scale(frame.GlyphScaleX, frame.GlyphScaleY).Opacity(frame.GlyphOpacity)
				if frame.GlyphBlur > 0.05 {
					icon.Blur(frame.GlyphBlur)
				}
				icon.Children(src.glyph)
			} else if frame.ExternalTrigger && !src.glass && hasDrop && frame.GlassAlpha > 0.005 {
				dropCov := clamp01(min(frame.Drop.W/a.W, frame.Drop.H/a.H))
				glyphAlpha := frame.GlassAlpha * dropCov
				if glyphAlpha > 0.005 {
					anchorCenter := ui.Point{
						X: frame.AnchorRect.X + frame.AnchorRect.W*0.5,
						Y: frame.AnchorRect.Y + frame.AnchorRect.H*0.5,
					}
					layer(centered(anchorCenter, a.W, a.H)).Center().Opacity(glyphAlpha).Children(src.glyph)
				}
			}
		}

		parClosing := !*open || frame.Phase == popClosing
		cardCX, cardCY := box.X+box.W*0.5, box.Y+box.H*0.5
		switch {
		case frame.ReduceMotion:
			renderBody(func(bd ui.Element) {
				bd.ClipInset(0, 0, 0, 0, radius)
				if frame.ContentReveal < 0.999 {
					bd.Opacity(frame.ContentReveal)
				}
			}, 0, popParentState{
				closing: parClosing,
				reveal:  frame.ContentReveal,
				zoom:    1,
				cardCX:  cardCX,
				cardCY:  cardCY,
			})
		case frame.Settled:
			renderBody(func(bd ui.Element) {
				bd.ClipInset(0, 0, 0, 0, radius)
			}, 0, popParentState{
				closing: parClosing,
				reveal:  1,
				zoom:    1,
				cardCX:  cardCX,
				cardCY:  cardCY,
			})
		case frame.ContentReveal <= 0.01 || frame.ContentZoom <= 0.01:
			renderBody(func(bd ui.Element) {
				bd.Opacity(0)
			}, 0, popParentState{
				closing: parClosing,
				reveal:  0,
				zoom:    frame.ContentZoom,
				cardCX:  cardCX,
				cardCY:  cardCY,
			})
		default:
			dx := frame.Platter.X + frame.Platter.W*0.5 - box.W*0.5
			dy := frame.Platter.Y + frame.Platter.H*0.5 - box.H*0.5
			var drop ui.Rect
			var dropR float32
			if hasDrop {
				drop = frame.Drop
				dropR = frame.DropR
			}
			renderBody(func(bd ui.Element) {
				// 组透明度在 morphMaskEffect 内部统一乘算，绝不在 morph.body 上同时使用 .Opacity()。
				bd.TransformOrigin(0.5, 0.5).Scale(frame.ContentZoom, frame.ContentZoom).Translate(dx, dy).
					Effect(morphMaskEffect{
						Platter:       frame.Platter,
						PlatterRadius: frame.PlatterR,
						Drop:          drop,
						DropRadius:    dropR,
						Merge:         frame.Merge,
						CardCenter:    ui.Point{X: box.W * 0.5, Y: box.H * 0.5},
						Zoom:          frame.ContentZoom,
						Alpha:         frame.ContentReveal,
					})
			}, frame.ContentBlur, popParentState{
				closing: parClosing,
				reveal:  frame.ContentReveal,
				blur:    frame.ContentBlur,
				zoom:    frame.ContentZoom,
				dx:      dx,
				dy:      dy,
				cardCX:  cardCX,
				cardCY:  cardCY,
			})
		}
	})

	if !parentClosing && !o && *open {
		*open = false
		c.AnimationFrame()
	}
}

func clamp01(v float32) float32 { return min(max(v, 0), 1) }

func centered(p ui.Point, w, h float32) ui.Rect {
	return ui.Rect{X: p.X - w/2, Y: p.Y - h/2, W: w, H: h}
}
