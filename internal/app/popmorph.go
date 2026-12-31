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
	// clipOutX expands the settled popover clip horizontally beyond the panel edges so lifted capsuleTabs lenses are not cut off.
	clipOutX float32
	// press lets a menu's held press move the panel.
	press *menuPress
	// form gives the panel formGlass's cover.
	form bool
}

// popView holds the inputs for one morph frame.
type popView struct {
	f      morphFrame
	box, a ui.Rect // Panel and button bounds in window coordinates.
	ready  bool    // Both elements have been measured.
	slid   bool    // Slides out from the top bar.
	stale  bool    // Carried over from a replaced panel; the new button is not measured yet.
	rev    int     // Snapshot of glassRev so reactive materials repaint without rebuilding nodes.
}

type popLayerStage uint8

const (
	popLayerClosed popLayerStage = iota
	popLayerSlide
	popLayerReduceMotion
	popLayerSettled
	popLayerMorphing
)

type popLayerKey struct {
	stage    popLayerStage
	hasGlyph bool
	stale    bool // Rebuilds the glyph once its button is measured.
}

type popWakeSig struct {
	open         bool
	hasParent    bool
	hovered      bool
	reduceMotion bool
	glassStyle   glassStyle
	glassRev     int
	box          ui.Rect
	anchor       ui.Rect
}

func (v popView) slide() bool { return v.slid }

// covered reports whether the panel lies over any of its button.
func (v popView) covered() bool {
	return v.box.X < v.a.X+v.a.W && v.a.X < v.box.X+v.box.W && v.box.Y < v.a.Y+v.a.H && v.a.Y < v.box.Y+v.box.H
}

// popPane tracks an attached popover so a parent can find its nested panels while closing.
type popPane struct {
	window *ui.Context
	motion *popMotion
	open   *bool
	anchor ui.Element
	parent *popPane // Non-nil while closing with the parent.
}

var popPanes []*popPane

// hasOpenPopPane reports whether any popMorph popover in win is open.
// Panes playing their closing animation (*open == false) are excluded so navigation resumes immediately.
func hasOpenPopPane(win *ui.Context) bool {
	if win == nil {
		return false
	}
	for _, pane := range popPanes {
		if pane.window == win && pane.open != nil && *pane.open {
			return true
		}
	}
	return false
}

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
	ui.Show(popPlaceable(anchor, m, live(func() bool { return *open || !m.closed() })), func() {
		ui.OnCleanup(pinButton(anchor))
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
						// Focus is refused while the content still ignores input, as when reopening mid-close. Report it so the frame loop retries.
						return p.FocusWithin()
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

			// Start from the frame the replaced panel last drew, so a rebuilt trigger does not blink the menu.
			resumed := !m.closed() && m.shown.ready
			if !resumed {
				m.shown = popView{}
			}
			start := m.shown
			start.stale = resumed
			view := ui.NewSignal(start)
			if src.press != nil {
				src.press.mount(p, func() float32 { return clamp01(view.Get().f.ContentReveal) })
			}
			ui.DynamicOn(func() popLayerKey { return popLayerKeyFor(view.Get(), src) }, func(k popLayerKey) {
				popLayers(k, view, src, radius)
			})
			content := ui.Column().IgnoreInput(live(func() bool { return !*open })).Style(s.Shrink(1), s.MinHeight(0), s.ZIndex(1),
				s.Dynamic(func() s.Attr { return popBodyStyle(view.Get(), radius, src.clipOutX) }))
			content.Children(func() {
				// In reduced-motion mode, close by fading an empty panel: remove content but retain its dimensions.
				dropped := live(func() bool { return kitPrefs().ReduceMotion && !*open })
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
			if resumed {
				hide(!src.slide && popHidesAnchor(start.f, src, start.covered()))
			}
			var (
				hasWakeSig  bool
				lastWakeSig popWakeSig
				settled     bool
			)
			wakeSig := func(box, a ui.Rect, reduceMotion bool) popWakeSig {
				return popWakeSig{
					open:         *open,
					hasParent:    pane.parent != nil,
					hovered:      src.hovered != nil && *src.hovered,
					reduceMotion: reduceMotion,
					glassStyle:   glassStyleNow,
					glassRev:     glassRev,
					box:          box,
					anchor:       a,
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
				reduceMotion := kitPrefs().ReduceMotion
				lastWakeSig = wakeSig(box, a, reduceMotion)
				hasWakeSig = true
				ready := box.W > 0 && box.H > 0 && a.W > 0 && a.H > 0
				if resumed && !ready {
					resumed = false // Layout follows this frame; hold the carried-over view until then.
					return true
				}
				resumed = false
				next := popView{box: box, a: a, ready: ready, slid: src.slide}
				covered := next.covered()
				cfg := morphConfig{
					Open:              *open,
					AnchorRect:        ui.Rect{W: a.W, H: a.H},
					AnchorRadius:      min(a.W, a.H) * 0.5,
					CardRadius:        radius,
					HasGlass:          src.glass,
					Slide:             src.slide,
					KeepExternalHover: glassStyleNow == glassRegular,
					AnchorHovered:     src.hovered != nil && *src.hovered,
					ReduceMotion:      reduceMotion,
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
						settled = false
						fade.Set(min(reveal, 1))
						return true
					} else {
						settled = false
						m.resetToClosed(cfg)
						touch()
						return false
					}
				}
				f := m.update(frame.Now, cfg)
				if !*open && ready {
					pane.dismissNested(box)
				}
				next.f, next.rev = f, glassRev
				view.Set(next)
				if ready {
					m.shown, m.buttonH = next, a.H
				}
				hide(ready && !src.slide && f.Phase != popClosed && popHidesAnchor(f, src, covered))
				if f.Phase == popClosed {
					settled = false
					touch() // Closing finished; let the Show above remove the panel.
					return false
				}
				settled = ready && f.Settled && !needInitialFocus
				return !ready || !f.Settled
			})
			// Wake the frame loop only when popover inputs change or motion has not yet settled.
			// The loop runs before layout and misses same-frame growth, so layout sizes the full-panel layer.
			ui.Effect(func() {
				epoch.Get()
				sig := wakeSig(p.LayoutBounds(), anchor.Bounds(), kitPrefs().ReduceMotion)
				if !hasWakeSig || sig != lastWakeSig || !settled || needInitialFocus {
					lastWakeSig = sig
					hasWakeSig = true
					loop.Start()
				}
			})
			ui.OnCleanup(func() { hide(false) })
		})
	})
}

// popPlaceable holds back a panel opened along with a brand-new button until layout gives the button the height that placement needs.
func popPlaceable(anchor ui.Element, m *popMotion, shown func() bool) func() bool {
	measured := func() bool {
		m.sawButton(anchor)
		return m.buttonH > 0
	}
	laid := ui.NewSignal(false)
	ui.Show(shown, func() {
		if measured() {
			return
		}
		ui.OnFrame(func(ui.Frame) bool {
			if !measured() {
				return true
			}
			laid.Set(true)
			return false
		}).Start()
	})
	return func() bool { return shown() && (measured() || laid.Get()) }
}

// Hide the original inset or glass trigger during the morph (or after it appears with ReduceMotion), and keep it hidden while covered to prevent bleed-through.
// Keep a bare external trigger (such as the reader toolbar icon) visible throughout to avoid flicker.
func popHidesAnchor(f morphFrame, src popSource, covered bool) bool {
	return (f.Settled && covered) ||
		((!f.ExternalTrigger || src.glass) &&
			((!f.ReduceMotion && !f.Settled) || (f.ReduceMotion && f.ContentReveal > 0.05 && covered)))
}

// popWhole fills the panel and is sized by layout. The frame loop precedes layout and misses growth after settling (such as expanded tags).
// Using the last measured frame size would let content protrude past the glass.
func popWhole(radius float32) ui.Element {
	return ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.Radius(radius)).IgnoreInput(true)
}

func popLayerKeyFor(v popView, src popSource) popLayerKey {
	f := v.f
	if !v.ready || f.Phase == popClosed {
		return popLayerKey{stage: popLayerClosed}
	}
	if src.slide {
		return popLayerKey{stage: popLayerSlide}
	}
	switch {
	case f.ReduceMotion:
		return popLayerKey{stage: popLayerReduceMotion}
	case f.Settled:
		return popLayerKey{stage: popLayerSettled}
	default:
		return popLayerKey{stage: popLayerMorphing, hasGlyph: src.glyph != nil, stale: v.stale}
	}
}

// popLayers mounts the phase-keyed glass surface and proxy button, updating per-frame geometry and materials reactively.
func popLayers(k popLayerKey, view *ui.Signal[popView], src popSource, radius float32) {
	switch k.stage {
	case popLayerClosed:
		return
	case popLayerSlide:
		panelGlass(popWhole(radius)).MaterialFunc(func() ui.Material {
			v := view.Get()
			if !v.f.Settled && v.f.GlassAlpha <= 0.005 {
				return nil
			}
			return liquid{role: glassPanel, rev: v.rev, form: src.form}
		}).Style(s.Dynamic(func() s.Attr {
			v := view.Get()
			f := v.f
			if f.Settled {
				return s.Of(s.Origin(0.5, 0.5), s.Pose(s.Transform{Scale: 1, Y: 0}), s.Opacity(1))
			}
			if f.GlassAlpha <= 0.005 {
				return s.Of(s.Origin(0.5, 0.5), s.Pose(s.Transform{Scale: 1, Y: 0}), s.Opacity(0))
			}
			ox, oy, scale, dy := float32(0.5), float32(0.5), float32(1), float32(0)
			if !f.ReduceMotion && (f.ContentZoom != 1 || f.ContentDY != 0) {
				ox, oy = popSlideOrigin(v)
				scale, dy = f.ContentZoom, f.ContentDY
			}
			alpha := float32(1)
			if f.GlassAlpha < 0.999 {
				alpha = f.GlassAlpha
			}
			return s.Of(s.Origin(ox, oy), s.Pose(s.Transform{Scale: scale, Y: dy}), s.Opacity(alpha))
		}))
	case popLayerReduceMotion:
		panelGlass(popWhole(radius)).MaterialFunc(func() ui.Material {
			v := view.Get()
			if v.f.GlassAlpha <= 0.005 {
				return nil
			}
			return liquid{role: glassPanel, rev: v.rev, form: src.form}
		}).Style(s.Opacity(func() float32 {
			f := view.Get().f
			if f.GlassAlpha <= 0.005 {
				return 0
			}
			if f.GlassAlpha < 0.999 {
				return f.GlassAlpha
			}
			return 1
		}))
	case popLayerSettled:
		panelGlass(popWhole(radius)).MaterialFunc(func() ui.Material {
			return liquid{role: glassPanel, rev: view.Get().rev, form: src.form}
		})
	case popLayerMorphing:
		if !src.glass && src.tint.A > 0 {
			ui.Box().IgnoreInput(true).Style(
				s.Position(s.Absolute),
				s.Background(src.tint),
				s.Dynamic(func() s.Attr {
					v := view.Get()
					f := v.f
					hasDrop := f.Drop.W > 0.01 && f.Drop.H > 0.01
					hideAnchor := popHidesAnchor(f, src, v.covered())
					if hideAnchor && (1-f.GlassAlpha) > 0.005 && hasDrop {
						return s.Of(s.Left(f.Drop.X), s.Top(f.Drop.Y), s.Width(f.Drop.W), s.Height(f.Drop.H), s.Radius(f.DropR), s.Opacity(1-f.GlassAlpha))
					}
					return s.Of(s.Left(0), s.Top(0), s.Width(0), s.Height(0), s.Radius(0), s.Opacity(0))
				}),
			)
		}
		ui.Box().IgnoreInput(true).Style(
			s.Position(s.Absolute),
			s.Radius(0),
			s.Dynamic(func() s.Attr {
				f := view.Get().f
				if f.GlassAlpha > 0.005 && f.Platter.W > 0.01 && f.Platter.H > 0.01 {
					if u := morphUnionBounds(f.Platter, f.Drop, f.Merge, glassPad); u.W > 0 && u.H > 0 {
						alpha := float32(1)
						if f.GlassAlpha < 0.999 {
							alpha = f.GlassAlpha
						}
						return s.Of(s.Left(u.X), s.Top(u.Y), s.Width(u.W), s.Height(u.H), s.Opacity(alpha))
					}
				}
				return s.Of(s.Left(0), s.Top(0), s.Width(0), s.Height(0), s.Opacity(0))
			}),
		).MaterialFunc(func() ui.Material {
			v := view.Get()
			f := v.f
			if f.GlassAlpha <= 0.005 || f.Platter.W <= 0.01 || f.Platter.H <= 0.01 {
				return nil
			}
			u := morphUnionBounds(f.Platter, f.Drop, f.Merge, glassPad)
			if u.W <= 0 || u.H <= 0 {
				return nil
			}
			rel := func(r ui.Rect) ui.Rect { return ui.Rect{X: r.X - u.X, Y: r.Y - u.Y, W: r.W, H: r.H} }
			var dropRel ui.Rect
			var dropR float32
			if f.Drop.W > 0.01 && f.Drop.H > 0.01 {
				dropRel, dropR = rel(f.Drop), f.DropR
			}
			return morphSurface{
				role:               glassPanel,
				form:               src.form,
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
				Rev:                v.rev,
			}
		})
		if k.hasGlyph {
			ui.Box().IgnoreInput(true).AccessHidden(true).Style(
				s.Position(s.Absolute),
				s.Radius(0),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Origin(0.5, 0.5),
				s.Dynamic(func() s.Attr {
					v := view.Get()
					f, box, a := v.f, v.box, v.a
					hasDrop := f.Drop.W > 0.01 && f.Drop.H > 0.01
					if (!f.ExternalTrigger || src.glass) && f.GlyphOpacity > 0.005 && f.GlyphScaleX > 0.001 && f.GlyphScaleY > 0.001 {
						r := glyphRect(f.GlyphCenter, ui.Rect{X: a.X - box.X, Y: a.Y - box.Y, W: a.W, H: a.H})
						blur := float32(0)
						if f.GlyphBlur > 0.05 {
							blur = f.GlyphBlur
						}
						return s.Of(
							s.Left(r.X), s.Top(r.Y), s.Width(r.W), s.Height(r.H),
							s.Pose(s.Transform{ScaleX: f.GlyphScaleX, ScaleY: f.GlyphScaleY}),
							s.Opacity(f.GlyphOpacity), s.Blur(blur),
						)
					}
					if f.ExternalTrigger && !src.glass && hasDrop && f.GlassAlpha > 0.005 && a.W > 0 && a.H > 0 {
						if alpha := f.GlassAlpha * clamp01(min(f.Drop.W/a.W, f.Drop.H/a.H)); alpha > 0.005 {
							center := ui.Point{X: f.AnchorRect.X + f.AnchorRect.W*0.5, Y: f.AnchorRect.Y + f.AnchorRect.H*0.5}
							r := centered(center, a.W, a.H)
							return s.Of(
								s.Left(r.X), s.Top(r.Y), s.Width(r.W), s.Height(r.H),
								s.Pose(s.Transform{ScaleX: 1, ScaleY: 1}),
								s.Opacity(alpha), s.Blur(0),
							)
						}
					}
					return s.Of(
						s.Left(0), s.Top(0), s.Width(0), s.Height(0),
						s.Pose(s.Transform{ScaleX: 1, ScaleY: 1}),
						s.Opacity(0), s.Blur(0),
					)
				}),
			).Children(func() {
				// Caller glyph builders (such as pickButtonAtLive) may read live() inside nested Children().
				// Hosting src.glyph in a narrow Dynamic keeps those reads tracked without subscribing to per-frame view updates.
				ui.Dynamic(src.glyph)
			})
		}
	}
}

// glyphWidth is the width of the glyph standing in for button b. A button rebuilt during its morph has none until layout; its proxy box does.
func glyphWidth(b ui.Element) s.Length {
	if w := b.LayoutBounds().W; w > 0 {
		return s.Px(w)
	}
	return s.Fill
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

func popBodyStyle(v popView, radius, clipOutX float32) s.Attr {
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
	if f.Settled && clipOutX > 0 {
		clip = s.ClipInset(s.Inset{Left: -clipOutX, Right: -clipOutX, Radius: radius})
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
