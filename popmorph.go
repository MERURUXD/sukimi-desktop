package main

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// popSource 描述弹出变形的起点按钮外观：
// glass 为真时表示触发按钮本身是玻璃按钮，tint 为其选中染灰（如过滤/语言角标选中态）；
// glass 为假时表示触发按钮是普通/裸按钮（如阅读器顶栏图标或添加按钮），tint 为按钮底色。
type popSource struct {
	glass bool
	slide bool
	tint  s.Color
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
func popMorph(anchor ui.Element, open *bool, m *popMotion, src popSource, radius float32, panel func(p ui.Element), body func()) {
	c := ui.Current()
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
		if par.reveal <= 0.01 || (m.lastFrame.GlassAlpha <= 0.01 && m.lastFrame.ContentReveal <= 0.01) {
			m.reset()
			return
		}
	} else if !*open && m.closed() {
		return
	}
	now := c.Now()
	reduce := kitPrefs().ReduceMotion
	anchorHovered := anchor.Hovered()

	o := true
	// 按 motion 定键：不定键时 mygo 按浮层里的先后位置认面板，排在前面的浮层一删，后面的就丢状态、闪一帧。
	// TODO(mygo 1.0): ui.PopoverBase takes a signal in 1.0, not a pointer: keep o in a *ui.Signal and pass it
	ui.PopoverBase(anchor, &o, func(p ui.Element) {
		panel(p)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if parentClosing {
			p.IgnoreInput(true)
			box, a := p.LayoutBounds(), anchor.Bounds()
			prev := m.lastFrame
			if box.W <= 0 || box.H <= 0 || prev.Platter.W <= 0.01 || prev.Platter.H <= 0.01 {
				m.reset()
				return
			}
			glassAlpha := clamp01(par.reveal * prev.GlassAlpha)
			contentAlpha := clamp01(par.reveal * prev.ContentReveal)
			if glassAlpha <= 0.01 && contentAlpha <= 0.01 {
				m.reset()
				return
			}
			covered := box.X < a.X+a.W && a.X < box.X+box.W && box.Y < a.Y+a.H && a.Y < box.Y+box.H
			hideAnchor := (prev.Settled && covered) ||
				((!prev.ExternalTrigger || src.glass) &&
					((!prev.ReduceMotion && !prev.Settled) || (prev.ReduceMotion && prev.ContentReveal > 0.05 && covered)))
			if hideAnchor {
				anchor.Style(ui.LiveOpacity(0))
			}

			pZoom := par.zoom
			if pZoom <= 0.01 {
				pZoom = 1
			}
			mapPoint := func(pt ui.Point) ui.Point {
				wx, wy := box.X+pt.X, box.Y+pt.Y
				nx := par.cardCX + par.dx + (wx-par.cardCX)*pZoom
				ny := par.cardCY + par.dy + (wy-par.cardCY)*pZoom
				return ui.Point{X: nx - box.X, Y: ny - box.Y}
			}
			mapRect := func(r ui.Rect) ui.Rect {
				tl := mapPoint(ui.Point{X: r.X, Y: r.Y})
				return ui.Rect{X: tl.X, Y: tl.Y, W: r.W * pZoom, H: r.H * pZoom}
			}
			layer := func(at ui.Rect) ui.Element {
				// TODO(mygo 1.0): .Left(at.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Top(at.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				return ui.Box().Style(s.Position(s.Absolute), s.Left(at.X), s.Top(at.Y)).Size(at.W, at.H).IgnoreInput(true)
			}

			platter := mapRect(prev.Platter)
			platterR := prev.PlatterR * pZoom
			hasDrop := !prev.Settled && !prev.ReduceMotion && prev.Drop.W > 0.01 && prev.Drop.H > 0.01
			var drop ui.Rect
			var dropR, merge float32
			if hasDrop {
				drop = mapRect(prev.Drop)
				dropR = prev.DropR * pZoom
				merge = prev.Merge * pZoom
			}

			if glassAlpha > 0.005 {
				switch {
				case prev.ReduceMotion || prev.Settled:
					g := navGlass(layer(platter).Radius(platterR))
					if glassAlpha < 0.999 {
						// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
						g.Style(ui.LiveOpacity(glassAlpha))
					}
				default:
					if hideAnchor && !src.glass && src.tint.A > 0 && hasDrop {
						if tintAlpha := clamp01((1 - prev.GlassAlpha) * par.reveal); tintAlpha > 0.005 {
							layer(drop).Radius(dropR).Background(src.tint).Style(ui.LiveOpacity(tintAlpha))
						}
					}
					if u := morphUnionBounds(platter, drop, merge, glassPad); u.W > 0 && u.H > 0 {
						rel := func(r ui.Rect) ui.Rect {
							return ui.Rect{X: r.X - u.X, Y: r.Y - u.Y, W: r.W, H: r.H}
						}
						var dropRel ui.Rect
						if hasDrop {
							dropRel = rel(drop)
						}
						surf := layer(u).Material(morphSurface{
							Platter:            rel(platter),
							PlatterR:           platterR,
							Drop:               dropRel,
							DropR:              dropR,
							Merge:              merge,
							StyleMix:           prev.StyleMix,
							Hover:              prev.HoverAlpha * par.reveal,
							Alpha:              1,
							DropTint:           src.tint,
							DropInteractive:    src.glass,
							PlatterInteractive: false,
							AnchorMinSide:      min(prev.AnchorRect.W, prev.AnchorRect.H) * pZoom,
							CardMinSide:        min(prev.CardRect.W, prev.CardRect.H) * pZoom,
							Rev:                glassRev,
							Role:               glassRoleSurface,
						})
						if glassAlpha < 0.999 {
							surf.Style(ui.LiveOpacity(glassAlpha))
						}
					}
				}
			}

			if !prev.ReduceMotion && !prev.Settled && src.glyph != nil {
				if glyphOp := clamp01(prev.GlyphOpacity * par.reveal); (!prev.ExternalTrigger || src.glass) && glyphOp > 0.005 && prev.GlyphScaleX > 0.001 && prev.GlyphScaleY > 0.001 {
					gc := mapPoint(prev.GlyphCenter)
					icon := layer(centered(gc, a.W, a.H)).Center().
						TransformOrigin(0.5, 0.5).Scale(prev.GlyphScaleX*pZoom, prev.GlyphScaleY*pZoom).Style(ui.LiveOpacity(glyphOp))
					if prev.GlyphBlur > 0.05 {
						icon.Blur(prev.GlyphBlur)
					}
					icon.Children(src.glyph)
				} else if prev.ExternalTrigger && !src.glass && hasDrop && glassAlpha > 0.005 {
					dropCov := clamp01(min(prev.Drop.W/a.W, prev.Drop.H/a.H))
					if glyphAlpha := glassAlpha * dropCov; glyphAlpha > 0.005 {
						ac := mapPoint(ui.Point{
							X: prev.AnchorRect.X + prev.AnchorRect.W*0.5,
							Y: prev.AnchorRect.Y + prev.AnchorRect.H*0.5,
						})
						layer(centered(ac, a.W, a.H)).Center().TransformOrigin(0.5, 0.5).Scale(pZoom, pZoom).Style(ui.LiveOpacity(glyphAlpha)).Children(src.glyph)
					}
				}
			}

			blur := par.blur
			if !prev.Settled && !prev.ReduceMotion && prev.ContentBlur > 0.05 {
				blur = float32(math.Hypot(float64(prev.ContentBlur), float64(par.blur)))
			}
			childZoom := pZoom
			if !prev.Settled && !prev.ReduceMotion {
				childZoom = prev.ContentZoom * pZoom
			}
			bdDX := platter.X + platter.W*0.5 - box.W*0.5
			bdDY := platter.Y + platter.H*0.5 - box.H*0.5

			bd := ui.Column().Key("morph.body").Style(s.Shrink(1), s.MinHeight(0), s.ZIndex(1))
			switch {
			case contentAlpha <= 0.01 || childZoom <= 0.01:
				// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
				bd.Style(ui.LiveOpacity(0))
				blur = 0
			case prev.Settled || prev.ReduceMotion:
				// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
				// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
				// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): ClipInset is an attribute now: s.ClipInset(s.Inset{Top, Right, Bottom, Left})
				bd.ClipInset(0, 0, 0, 0, radius).Style(ui.LiveOpacity(contentAlpha)).
					TransformOrigin(0.5, 0.5).Scale(pZoom, pZoom).Translate(bdDX, bdDY)
			default:
				bd.TransformOrigin(0.5, 0.5).Scale(childZoom, childZoom).Translate(bdDX, bdDY).
					Effect(morphMaskEffect{
						Platter:       platter,
						PlatterRadius: platterR,
						Drop:          drop,
						DropRadius:    dropR,
						Merge:         merge,
						CardCenter:    ui.Point{X: box.W * 0.5, Y: box.H * 0.5},
						Zoom:          childZoom,
						Alpha:         contentAlpha,
					})
			}
			bd.Children(func() {
				bl := ui.Column().Key("morph.blur").Style(s.Shrink(1), s.MinHeight(0))
				if blur > 0.1 {
					bl.Blur(blur)
				}
				bl.Children(func() {
					runPopBody(popParentState{
						closing: true,
						reveal:  contentAlpha,
						blur:    blur,
						zoom:    childZoom,
						dx:      bdDX,
						dy:      bdDY,
						cardCX:  box.X + box.W*0.5,
						cardCY:  box.Y + box.H*0.5,
					}, body)
				})
			})
			// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
			c.AnimationFrame()
			return
		}
		p.IgnoreInput(!*open)
		box, a := p.LayoutBounds(), anchor.Bounds()

		// 所有分支保持 morph.body -> morph.blur -> body 树结构一致，防止状态切换丢失滚动位置与输入焦点。
		renderBody := func(styleBody func(bd ui.Element), blur float32, parSt popParentState) {
			bd := ui.Column().Key("morph.body").Style(s.Shrink(1), s.MinHeight(0), s.ZIndex(1))
			if styleBody != nil {
				styleBody(bd)
			}
			bd.Children(func() {
				bl := ui.Column().Key("morph.blur").Style(s.Shrink(1), s.MinHeight(0))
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
			renderBody(func(bd ui.Element) { bd.Style(ui.LiveOpacity(0)) }, 0, popParentState{closing: !*open})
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
			// TODO(mygo 1.0): .Left(at.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Top(at.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			return ui.Box().Style(s.Position(s.Absolute), s.Left(at.X), s.Top(at.Y)).Size(at.W, at.H).IgnoreInput(true)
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
					// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
					g.Style(ui.LiveOpacity(frame.GlassAlpha))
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
						bd.Style(ui.LiveOpacity(frame.ContentReveal))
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
			anchor.Style(ui.LiveOpacity(0))
		}

		hasDrop := frame.Drop.W > 0.01 && frame.Drop.H > 0.01

		switch {
		case frame.ReduceMotion:
			if frame.GlassAlpha > 0.005 {
				g := navGlass(layer(ui.Rect{W: box.W, H: box.H}).Radius(radius))
				if frame.GlassAlpha < 0.999 {
					// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
					g.Style(ui.LiveOpacity(frame.GlassAlpha))
				}
			}
		case frame.Settled:
			navGlass(layer(ui.Rect{W: box.W, H: box.H}).Radius(radius))
		default:
			if hideAnchor && !src.glass && src.tint.A > 0 && (1-frame.GlassAlpha) > 0.005 && hasDrop {
				layer(frame.Drop).Radius(frame.DropR).Background(src.tint).Style(ui.LiveOpacity(1 - frame.GlassAlpha))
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
						Role:               glassRoleSurface,
					})
					if frame.GlassAlpha < 0.999 {
						surf.Style(ui.LiveOpacity(frame.GlassAlpha))
					}
				}
			}
		}

		if !frame.ReduceMotion && !frame.Settled && src.glyph != nil {
			if (!frame.ExternalTrigger || src.glass) && frame.GlyphOpacity > 0.005 && frame.GlyphScaleX > 0.001 && frame.GlyphScaleY > 0.001 {
				icon := layer(glyphRect(frame.GlyphCenter, ui.Rect{X: a.X - box.X, Y: a.Y - box.Y, W: a.W, H: a.H})).Center().
					TransformOrigin(0.5, 0.5).Scale(frame.GlyphScaleX, frame.GlyphScaleY).Style(ui.LiveOpacity(frame.GlyphOpacity))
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
					layer(centered(anchorCenter, a.W, a.H)).Center().Style(ui.LiveOpacity(glyphAlpha)).Children(src.glyph)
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
					bd.Style(ui.LiveOpacity(frame.ContentReveal))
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
				bd.Style(ui.LiveOpacity(0))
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
	}).Key(m)

	if !parentClosing && !o && *open {
		*open = false
		c.AnimationFrame()
	}
}

func clamp01(v float32) float32 { return min(max(v, 0), 1) }

func centered(p ui.Point, w, h float32) ui.Rect {
	return ui.Rect{X: p.X - w/2, Y: p.Y - h/2, W: w, H: h}
}

// glyphRect 把按钮替身放到中心 p 处，但相对按钮的位移取整像素。
// 替身复刻按钮内容，文字按整像素落位；收起末尾水滴中心离按钮只差零点几像素时，
// 不取整的替身会落到相邻一行，交还按钮那一帧文字就会跳一像素。
func glyphRect(p ui.Point, anchor ui.Rect) ui.Rect {
	dx := float32(math.Round(float64(p.X - (anchor.X + anchor.W/2))))
	dy := float32(math.Round(float64(p.Y - (anchor.Y + anchor.H/2))))
	return ui.Rect{X: anchor.X + dx, Y: anchor.Y + dy, W: anchor.W, H: anchor.H}
}
