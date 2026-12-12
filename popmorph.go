package main

import (
	"math"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// popSource 描述弹出变形的起点按钮外观：
// glass 为真时表示触发按钮本身是玻璃按钮，tint 为其选中染灰（如过滤/语言角标选中态）；
// glass 为假时表示触发按钮是普通/裸按钮（如阅读器顶栏图标或添加按钮），tint 为按钮底色。
type popSource struct {
	glass bool
	slide bool
	// hovered 指向触发按钮的悬停状态（1.0 不能轮询，按钮建立时用 OnHover 记下）。
	hovered *bool
	tint    s.Color
	glyph   func()
	// reopen 是收起途中再点按钮时走的打开逻辑，和按钮的点击一致；空表示打开只需置 *open。
	reopen func()
}

// popView 是形变一帧画面的全部输入。
type popView struct {
	f      morphFrame
	box, a ui.Rect // 面板与按钮在窗口里的位置
	ready  bool    // 两者都量出了尺寸
	slid   bool    // 顶栏滑出式
}

func (v popView) slide() bool { return v.slid }

// popPane 是一个挂着的弹出面板，供父面板收起时找到嵌在里面的子面板。
type popPane struct {
	window *ui.Context
	motion *popMotion
	open   *bool
	anchor ui.Element
	parent *popPane // 非空表示正跟着父面板收起
}

var popPanes []*popPane

// dismissNested 关掉锚点落在 box（父面板）里的子面板，让它们随父面板的内容淡出。
func (pane *popPane) dismissNested(box ui.Rect) {
	for _, child := range popPanes {
		if child == pane || child.parent != nil || child.window != pane.window || !child.anchor.Valid() {
			continue
		}
		a := child.anchor.Bounds()
		x, y := a.X+a.W*0.5, a.Y+a.H*0.5
		if a.W > 0 && x >= box.X && x <= box.X+box.W && y >= box.Y && y <= box.Y+box.H {
			child.parent = pane
			*child.open = false
			touch()
		}
	}
}

// popMorph 统一接管弹出面板的玻璃表面、水滴融合形变、图标过渡与内容裁剪。
// 调用处只建一次：开合仍由 *open 决定；帧循环推进引擎，无状态的装饰图层按帧重建，
// 带滚动与焦点的内容只建一次、靠样式绑定跟帧。
func popMorph(anchor ui.Element, open *bool, m *popMotion, src popSource, radius float32, place func() ui.Placement, panel func(p ui.Element), body func()) {
	ui.Show(live(func() bool { return *open || !m.closed() }), func() {
		ui.AttachTo(anchor, place(), func(p ui.Element) {
			panel(p)
			pane := &popPane{window: ui.Current(), motion: m, open: open, anchor: anchor}
			popPanes = append(popPanes, pane)
			ui.OnCleanup(func() { popPanes = slices.DeleteFunc(popPanes, func(o *popPane) bool { return o == pane }) })
			fade := ui.NewSignal(float32(1))
			p.Style(s.Opacity(fade.Get))
			p.OnPressOutside(act(func() { *open = false }))
			// 浮层快捷键先于下层对话框的 Esc（窗口快捷键排在它后面）；收起途中不挂，免得多吃一次 Esc。
			ui.Show(live(func() bool { return *open }), func() {
				ui.Box().AccessHidden(true).Style(s.Position(s.Absolute)).OverlayShortcut(0, ui.KeyEscape, act(func() { *open = false }))
			})

			view := ui.NewSignalFunc(popView{}, nil)
			ui.Dynamic(func() { popLayers(view.Get(), src, radius) })
			content := ui.Column().IgnoreInput(live(func() bool { return !*open })).Style(s.Shrink(1), s.MinHeight(0), s.ZIndex(1),
				s.Dynamic(func() s.Attr { return popBodyStyle(view.Get(), radius) }))
			content.Children(func() {
				// 减少动画时收起只淡出空面板：内容撤掉、尺寸留着。
				reduce := kitPrefs().ReduceMotion
				dropped := live(func() bool { return reduce && !*open })
				ui.Column().Style(s.Shrink(1), s.MinHeight(0),
					s.Dynamic(func() s.Attr { return s.Blur(popBodyBlur(view.Get())) }),
					s.Dynamic(func() s.Attr {
						if card := p.LayoutBounds(); dropped() && card.W > 0 && card.H > 0 {
							return s.Of(s.Width(card.W), s.Height(card.H))
						}
						return s.Of()
					})).Children(func() {
					ui.Show(func() bool { return !dropped() }, body)
				})
			})
			ui.Effect(func() { content.Effect(popBodyMask(view.Get())) })
			// 收起中的面板仍盖着触发按钮，而浮层面板整个矩形都拦指针（忽略输入也一样）：
			// 内容忽略输入，按钮那一块由一个看不见的接收块代它重新打开。
			reopen := src.reopen
			if reopen == nil {
				reopen = act(func() { *open = true })
			}
			ui.Show(live(func() bool { return !*open }), func() {
				box, a := p.LayoutBounds(), anchor.Bounds()
				if box.X >= a.X+a.W || a.X >= box.X+box.W || box.Y >= a.Y+a.H || a.Y >= box.Y+box.H {
					return // 没盖住按钮，点击本来就到得了它
				}
				ui.Box().AccessHidden(true).Style(
					s.Position(s.Absolute), s.Left(a.X-box.X), s.Top(a.Y-box.Y), s.Width(a.W), s.Height(a.H), s.ZIndex(2),
				).OnClick(reopen)
			})

			hidden := false
			hide := func(v bool) {
				if v != hidden {
					hidden = v
					anchor.Style(s.Opacity(pickAlpha(v, 0, 1)))
				}
			}
			loop := ui.OnFrame(func(frame ui.Frame) bool {
				box, a := p.LayoutBounds(), anchor.Bounds()
				ready := box.W > 0 && box.H > 0 && a.W > 0 && a.H > 0
				covered := box.X < a.X+a.W && a.X < box.X+box.W && box.Y < a.Y+a.H && a.Y < box.Y+box.H
				cfg := morphConfig{
					Open:              *open,
					AnchorRect:        ui.Rect{W: a.W, H: a.H},
					AnchorRadius:      min(a.W, a.H) * 0.5,
					CardRadius:        radius,
					HasGlass:          src.glass,
					Slide:             src.slide,
					KeepExternalHover: glassStyleNow == glassRegular,
					AnchorHovered:     src.hovered != nil && *src.hovered,
					ReduceMotion:      kitPrefs().ReduceMotion,
				}
				if ready {
					cfg.AnchorRect.X, cfg.AnchorRect.Y = a.X-box.X, a.Y-box.Y
					cfg.CardRect = ui.Rect{W: box.W, H: box.H}
					cfg.ExternalTrigger = !covered
				}
				// 跟随父面板收起；父面板收完或中途重开，子面板都直接撤掉
				if parent := pane.parent; parent != nil {
					if *open {
						pane.parent = nil
						fade.Set(1)
					} else if reveal := parent.motion.lastFrame.ContentReveal; !*parent.open && reveal > 0.01 && !parent.motion.closed() {
						fade.Set(min(reveal, 1))
						return true
					} else {
						m.resetToClosed(cfg)
						touch()
						return false
					}
				}
				f := m.update(frame.Now, cfg)
				if !*open && ready {
					pane.dismissNested(box)
				}
				view.Set(popView{f: f, box: box, a: a, ready: ready, slid: src.slide})
				hide(ready && !src.slide && f.Phase != popClosed && popHidesAnchor(f, src, covered))
				if f.Phase == popClosed {
					touch() // 收完了：让上面的 Show 撤掉面板
					return false
				}
				return !ready || !f.Settled
			})
			// 开合改变后让停下的帧循环再走起来。它先于布局跑，看不到同一帧里内容变高，铺满面板的层因此由布局撑开。
			ui.Effect(func() {
				epoch.Get()
				loop.Start()
			})
			ui.OnCleanup(func() { hide(false) })
		})
	})
}

// 仅当内嵌触发或玻璃触发按钮时在变形期（或 ReduceMotion 显影后）隐藏原按钮，并保持稳态覆盖时隐藏以防透出玻璃；
// 外部裸触发器（如阅读器顶栏图标）全程保持原按钮可见，避免闪烁。
func popHidesAnchor(f morphFrame, src popSource, covered bool) bool {
	return (f.Settled && covered) ||
		((!f.ExternalTrigger || src.glass) &&
			((!f.ReduceMotion && !f.Settled) || (f.ReduceMotion && f.ContentReveal > 0.05 && covered)))
}

func popLayer(at ui.Rect, radius float32) ui.Element {
	return ui.Box().Style(s.Position(s.Absolute), s.Left(at.X), s.Top(at.Y), s.Width(at.W), s.Height(at.H), s.Radius(radius)).IgnoreInput(true)
}

// popWhole 是铺满面板的一层，尺寸跟布局走：帧循环先于布局跑，停下后面板变高（如展开标签）它看不到，
// 照它量的尺寸画会让内容溢出玻璃。
func popWhole(radius float32) ui.Element {
	return ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.Radius(radius)).IgnoreInput(true)
}

// popLayers 建一帧的玻璃表面与按钮替身。
func popLayers(v popView, src popSource, radius float32) {
	f, box, a := v.f, v.box, v.a
	if !v.ready || f.Phase == popClosed {
		return
	}
	if src.slide {
		if f.Settled {
			navGlassFor(popWhole(radius), glassPanel)
			return
		}
		if f.GlassAlpha > 0.005 {
			g := navGlassFor(popWhole(radius), glassPanel)
			if !f.ReduceMotion && (f.ContentZoom != 1 || f.ContentDY != 0) {
				ox, oy := popSlideOrigin(v)
				g.Style(s.Origin(ox, oy), s.Pose(s.Transform{Scale: f.ContentZoom, Y: f.ContentDY}))
			}
			if f.GlassAlpha < 0.999 {
				g.Style(s.Opacity(f.GlassAlpha))
			}
		}
		return
	}

	hasDrop := f.Drop.W > 0.01 && f.Drop.H > 0.01
	hideAnchor := popHidesAnchor(f, src, box.X < a.X+a.W && a.X < box.X+box.W && box.Y < a.Y+a.H && a.Y < box.Y+box.H)
	switch {
	case f.ReduceMotion:
		if f.GlassAlpha > 0.005 {
			g := navGlassFor(popWhole(radius), glassPanel)
			if f.GlassAlpha < 0.999 {
				g.Style(s.Opacity(f.GlassAlpha))
			}
		}
	case f.Settled:
		navGlassFor(popWhole(radius), glassPanel)
	default:
		if hideAnchor && !src.glass && src.tint.A > 0 && (1-f.GlassAlpha) > 0.005 && hasDrop {
			popLayer(f.Drop, f.DropR).Style(s.Background(src.tint), s.Opacity(1-f.GlassAlpha))
		}
		if f.GlassAlpha > 0.005 && f.Platter.W > 0.01 && f.Platter.H > 0.01 {
			if u := morphUnionBounds(f.Platter, f.Drop, f.Merge, glassPad); u.W > 0 && u.H > 0 {
				rel := func(r ui.Rect) ui.Rect { return ui.Rect{X: r.X - u.X, Y: r.Y - u.Y, W: r.W, H: r.H} }
				var dropRel ui.Rect
				var dropR float32
				if hasDrop {
					dropRel, dropR = rel(f.Drop), f.DropR
				}
				surf := popLayer(u, 0).Material(morphSurface{
					role:               glassPanel,
					Platter:            rel(f.Platter),
					PlatterR:           f.PlatterR,
					Drop:               dropRel,
					DropR:              dropR,
					Merge:              f.Merge,
					StyleMix:           f.StyleMix,
					Hover:              f.HoverAlpha,
					Alpha:              1,
					DropTint:           src.tint,
					DropInteractive:    src.glass,
					ExternalTrigger:    f.ExternalTrigger,
					PlatterInteractive: false,
					AnchorMinSide:      min(f.AnchorRect.W, f.AnchorRect.H),
					CardMinSide:        min(f.CardRect.W, f.CardRect.H),
					Rev:                glassRev,
				})
				if f.GlassAlpha < 0.999 {
					surf.Style(s.Opacity(f.GlassAlpha))
				}
			}
		}
	}

	if f.ReduceMotion || f.Settled || src.glyph == nil {
		return
	}
	if (!f.ExternalTrigger || src.glass) && f.GlyphOpacity > 0.005 && f.GlyphScaleX > 0.001 && f.GlyphScaleY > 0.001 {
		icon := popLayer(glyphRect(f.GlyphCenter, ui.Rect{X: a.X - box.X, Y: a.Y - box.Y, W: a.W, H: a.H}), 0).Style(
			s.Align(s.Center), s.Justify(s.Center), s.Origin(0.5, 0.5),
			s.Pose(s.Transform{ScaleX: f.GlyphScaleX, ScaleY: f.GlyphScaleY}), s.Opacity(f.GlyphOpacity))
		if f.GlyphBlur > 0.05 {
			icon.Style(s.Blur(f.GlyphBlur))
		}
		icon.Children(src.glyph)
	} else if f.ExternalTrigger && !src.glass && hasDrop && f.GlassAlpha > 0.005 {
		if alpha := f.GlassAlpha * clamp01(min(f.Drop.W/a.W, f.Drop.H/a.H)); alpha > 0.005 {
			center := ui.Point{X: f.AnchorRect.X + f.AnchorRect.W*0.5, Y: f.AnchorRect.Y + f.AnchorRect.H*0.5}
			popLayer(centered(center, a.W, a.H), 0).Style(s.Align(s.Center), s.Justify(s.Center), s.Opacity(alpha)).Children(src.glyph)
		}
	}
}

func popSlideOrigin(v popView) (float32, float32) {
	ox := clamp01((v.a.X + v.a.W*0.5 - v.box.X) / v.box.W)
	oy := float32(0)
	if v.a.Y+v.a.H*0.5 > v.box.Y+v.box.H*0.5 {
		oy = 1
	}
	return ox, oy
}

// popMasking 表示内容正裁在水滴轮廓里（组透明度在遮罩里统一乘算，不在内容元素上另设）。
func popMasking(v popView) bool {
	f := v.f
	return v.ready && f.Phase != popClosed && !f.ReduceMotion && !f.Settled &&
		f.ContentReveal > 0.01 && f.ContentZoom > 0.01 && f.Platter.W > 0
}

func popBodyStyle(v popView, radius float32) s.Attr {
	f := v.f
	clip := s.ClipInset(s.Inset{Radius: radius})
	var ox, oy, zoom, dx, dy, opacity float32 = 0.5, 0.5, 1, 0, 0, 1
	switch {
	case !v.ready || f.Phase == popClosed:
		opacity = 0
	case v.slide():
		ox, oy = popSlideOrigin(v)
		if !f.ReduceMotion {
			zoom, dy = f.ContentZoom, f.ContentDY
		}
		opacity = clamp01(f.ContentReveal)
	case f.ReduceMotion:
		opacity = clamp01(f.ContentReveal)
	case f.Settled:
	case popMasking(v):
		clip = s.Attr{}
		zoom = f.ContentZoom
		dx = f.Platter.X + f.Platter.W*0.5 - v.box.W*0.5
		dy = f.Platter.Y + f.Platter.H*0.5 - v.box.H*0.5
	default:
		opacity = 0
	}
	if zoom == 0 {
		zoom = 1
	}
	return s.Of(clip, s.Origin(ox, oy), s.Pose(s.Transform{Scale: zoom, X: dx, Y: dy}), s.Opacity(opacity))
}

func popBodyBlur(v popView) float32 {
	if popMasking(v) && !v.slide() && v.f.ContentBlur > 0.1 {
		return v.f.ContentBlur
	}
	return 0
}

func popBodyMask(v popView) ui.ElementEffect {
	if !popMasking(v) || v.slide() {
		return nil
	}
	f := v.f
	var drop ui.Rect
	var dropR float32
	if f.Drop.W > 0.01 && f.Drop.H > 0.01 {
		drop, dropR = f.Drop, f.DropR
	}
	return morphMaskEffect{
		Platter:       f.Platter,
		PlatterRadius: f.PlatterR,
		Drop:          drop,
		DropRadius:    dropR,
		Merge:         f.Merge,
		CardCenter:    ui.Point{X: v.box.W * 0.5, Y: v.box.H * 0.5},
		Zoom:          f.ContentZoom,
		Alpha:         f.ContentReveal,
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
