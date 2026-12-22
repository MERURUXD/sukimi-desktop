package app

import (
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// popPeekTransition fades a peeking panel quickly in both directions so it reads as a temporary reveal, not a close.
var popPeekTransition = ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: kitEaseOut}, Opacity: true}

// popSource describes the appearance of the button that anchors the popover morph.
// For a glass trigger, tint is the gray selection wash (for example, the active filter or language badge).
// For a plain trigger such as a reader toolbar icon or Add button, tint is its base color.
type popSource struct {
	glass bool
	slide bool
	// hovered points to trigger hover state. MyGo 1.0 does not expose polling here, so record it with OnHover when building the button.
	hovered *bool
	tint    s.Color
	glyph   func()
	// reopen runs the regular trigger-click logic when clicked during closing. Nil means reopening only requires setting *open.
	reopen func()
	// peek, when set and true, fades the whole open panel out without closing it so the content underneath can be checked.
	// Input, scroll position and the open state stay as they are; the control that holds peek keeps the pointer captured.
	peek func() bool
	// modal traps Tab traversal inside the open popover and restores focus to focusAnchor (or anchor) when *open becomes false.
	modal       bool
	focusAnchor ui.Element
	onTab       func(back bool)
	// focusEnd returns the first (last == false) or last (last == true) focusable control inside a non-menu modal popover.
	focusEnd func(last bool) ui.Element
}

// popView holds the inputs for one morph frame.
type popView struct {
	f      morphFrame
	box, a ui.Rect // Panel and button bounds in window coordinates.
	ready  bool    // Both elements have been measured.
	slid   bool    // Slides out from the top bar.
}

func (v popView) slide() bool { return v.slid }

// popPane tracks an attached popover so a parent can find its nested panels while closing.
type popPane struct {
	window *ui.Context
	motion *popMotion
	open   *bool
	anchor ui.Element
	parent *popPane // Non-nil while closing with the parent.
}

var popPanes []*popPane

// dismissNested closes same-window popovers whose anchor centers fall inside the parent box so they fade with its content.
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

// popMorph owns the popover surface, drop morph, icon handoff, and content clipping.
// Build it once: *open remains the source of truth. The frame loop drives the engine and rebuilds stateless decorative layers,
// while content with scroll and focus state is built once and follows frames through style bindings.
func popMorph(anchor ui.Element, open *bool, m *popMotion, src popSource, radius float32, place func() ui.Placement, panel func(p ui.Element), body func()) {
	ui.Show(live(func() bool { return *open || !m.closed() }), func() {
		ui.AttachTo(anchor, place(), func(p ui.Element) {
			panel(p)
			pane := &popPane{window: ui.Current(), motion: m, open: open, anchor: anchor}
			popPanes = append(popPanes, pane)
			ui.OnCleanup(func() { popPanes = slices.DeleteFunc(popPanes, func(o *popPane) bool { return o == pane }) })
			fade := ui.NewSignal(float32(1))
			if peek := src.peek; peek != nil {
				p.Style(s.Opacity(func() float32 {
					if peek() {
						return 0
					}
					return fade.Get()
				}))
				if !kitPrefs().ReduceMotion {
					p.Style(ui.Animate(&popPeekTransition))
				}
			} else {
				p.Style(s.Opacity(fade.Get))
			}
			var tabbing, tabBack, needInitialFocus bool
			p.OnPressOutside(act(func() {
				tabbing = false
				needInitialFocus = false
				*open = false
			}))
			// Popover shortcuts handle Escape before an underlying dialog. Unregister them while closing so the next Escape is not swallowed.
			ui.Show(live(func() bool { return *open }), func() {
				guard := ui.Box().AccessHidden(true).Style(s.Position(s.Absolute)).OverlayShortcut(0, ui.KeyEscape, act(func() {
					tabbing = false
					needInitialFocus = false
					*open = false
				}))
				if src.modal && src.onTab != nil {
					guard.OverlayShortcut(0, ui.KeyTab, func() {
						src.onTab(false)
					})
					guard.OverlayShortcut(ui.Shift, ui.KeyTab, func() {
						src.onTab(true)
					})
				}
			})
			var (
				keyFocus    bool
				openedByKey bool
				focusEdge   func(last bool) bool
			)
			if src.modal {
				restoreTarget := func() ui.Element {
					if src.focusAnchor.Valid() {
						return src.focusAnchor
					}
					return anchor
				}
				focusEdge = func(last bool) bool {
					if src.focusEnd == nil {
						return false
					}
					if el := src.focusEnd(last); el.Valid() {
						el.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
						return true
					}
					return false
				}
				if src.onTab == nil {
					enterByKey := func() bool {
						t := restoreTarget()
						return t.Valid() && t.FocusVisible()
					}
					openedByKey = *open && enterByKey()
					p.OnKey(func(k ui.KeyEvent) bool {
						if k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 {
							tabbing = true
							tabBack = k.Mods&ui.Shift != 0
							keyFocus = true
						} else {
							tabbing = false
						}
						return false
					})
					p.OnKeyUp(func(k ui.KeyEvent) bool {
						if k.Key == ui.KeyTab {
							tabbing = false
						}
						return false
					})
					p.OnFocusLeave(func() {
						if *open && tabbing {
							back := tabBack
							tabbing = false
							focusEdge(back)
						}
					})
				}
				ui.Watch(live(func() bool { return *open }), func(now, was bool) {
					if now && !was && src.onTab == nil {
						t := restoreTarget()
						keyFocus = t.Valid() && t.FocusVisible()
						if keyFocus && !p.FocusWithin() {
							if !focusEdge(false) {
								needInitialFocus = true
							}
						}
						return
					}
					if was && !now {
						tabbing = false
						needInitialFocus = false
						shouldRestore := src.onTab != nil || keyFocus
						keyFocus = false
						if shouldRestore && p.FocusWithin() {
							if t := restoreTarget(); t.Valid() {
								t.Focus(ui.FocusOptions{PreventScroll: true})
							}
						}
					}
				})
			}

			view := ui.NewSignalFunc(popView{}, nil)
			ui.Dynamic(func() { popLayers(view.Get(), src, radius) })
			content := ui.Column().IgnoreInput(live(func() bool { return !*open })).Style(s.Shrink(1), s.MinHeight(0), s.ZIndex(1),
				s.Dynamic(func() s.Attr { return popBodyStyle(view.Get(), radius) }))
			content.Children(func() {
				// In reduced-motion mode, close by fading an empty panel: remove content but retain its dimensions.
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
			if openedByKey {
				keyFocus = true
				needInitialFocus = true
				if src.focusEnd != nil {
					if el := src.focusEnd(false); el.Valid() {
						el.AutoFocus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
					}
				}
			}
			ui.Effect(func() { content.Effect(popBodyMask(view.Get())) })
			// The closing panel still covers the trigger, and the entire popover rectangle captures pointer input even when its contents ignore it.
			// Make the content ignore input and put an invisible click target over the button area to reopen it.
			reopen := src.reopen
			if reopen == nil {
				reopen = act(func() { *open = true })
			}
			ui.Show(live(func() bool { return !*open }), func() {
				box, a := p.LayoutBounds(), anchor.Bounds()
				if box.X >= a.X+a.W || a.X >= box.X+box.W || box.Y >= a.Y+a.H || a.Y >= box.Y+box.H {
					return // If the button isn't covered, it already receives clicks.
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
				if needInitialFocus {
					if !*open || p.FocusWithin() {
						needInitialFocus = false
					} else if focusEdge != nil && focusEdge(false) {
						needInitialFocus = false
					}
				}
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
				// Close with the parent. Remove the child when the parent finishes closing or reopens mid-close.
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
					touch() // Closing finished; let the Show above remove the panel.
					return false
				}
				return !ready || !f.Settled
			})
			// Wake the frame loop when open state changes. It runs before layout and misses same-frame growth, so layout sizes the full-panel layer.
			ui.Effect(func() {
				epoch.Get()
				loop.Start()
			})
			ui.OnCleanup(func() { hide(false) })
		})
	})
}

// Hide the original inset or glass trigger during the morph (or after it appears with ReduceMotion), and keep it hidden while covered to prevent bleed-through.
// Keep a bare external trigger (such as the reader toolbar icon) visible throughout to avoid flicker.
func popHidesAnchor(f morphFrame, src popSource, covered bool) bool {
	return (f.Settled && covered) ||
		((!f.ExternalTrigger || src.glass) &&
			((!f.ReduceMotion && !f.Settled) || (f.ReduceMotion && f.ContentReveal > 0.05 && covered)))
}

func popLayer(at ui.Rect, radius float32) ui.Element {
	return ui.Box().Style(s.Position(s.Absolute), s.Left(at.X), s.Top(at.Y), s.Width(at.W), s.Height(at.H), s.Radius(radius)).IgnoreInput(true)
}

// popWhole fills the panel and is sized by layout. The frame loop precedes layout and misses growth after settling (such as expanded tags).
// Using the last measured frame size would let content protrude past the glass.
func popWhole(radius float32) ui.Element {
	return ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.Radius(radius)).IgnoreInput(true)
}

// popLayers builds the glass surface and proxy button for one frame.
func popLayers(v popView, src popSource, radius float32) {
	f, box, a := v.f, v.box, v.a
	if !v.ready || f.Phase == popClosed {
		return
	}
	if src.slide {
		if f.Settled {
			panelGlass(popWhole(radius))
			return
		}
		if f.GlassAlpha > 0.005 {
			g := panelGlass(popWhole(radius))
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
			g := panelGlass(popWhole(radius))
			if f.GlassAlpha < 0.999 {
				g.Style(s.Opacity(f.GlassAlpha))
			}
		}
	case f.Settled:
		panelGlass(popWhole(radius))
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

// popMasking identifies frames in which the morph may mask the content to the fused panel-and-drop contour. Apply group alpha in the mask, not again on the content.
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

// glyphRect places the proxy near p, snapping its offset from the original button center to whole layout units.
// Near the end of closing, the drop can be a fraction of a layout unit from the anchor;
// snapping avoids shifting otherwise identical text during the handoff.
func glyphRect(p ui.Point, anchor ui.Rect) ui.Rect {
	dx := float32(math.Round(float64(p.X - (anchor.X + anchor.W/2))))
	dy := float32(math.Round(float64(p.Y - (anchor.Y + anchor.H/2))))
	return ui.Rect{X: anchor.X + dx, Y: anchor.Y + dy, W: anchor.W, H: anchor.H}
}
