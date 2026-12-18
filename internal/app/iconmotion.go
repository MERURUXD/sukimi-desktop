package app

import (
	"image"
	"image/color"
	"math"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Shared animated renderer for Kubai Line icons:
// At rest, use p.Icon or p.Image and the MyGo texture atlas to match ui.Icon without a separate animation path.
// After hover, selection, focus, or manual replay, drive playback through p.AnimationFrame() in the Draw callback.
// Playback does not rebuild layout or views. Rasterize at current device scale into a reused ui.Bitmap.
// Release that temporary bitmap when playback settles. ReduceMotion stops playback and restores the static icon immediately.

type iconAnimKey struct{}

type iconAnimState struct {
	hovered, active bool
	playSeq         uint64

	pending  bool // Capture the start time on the next draw.
	running  bool
	stopping bool
	startAt  time.Time
	stopAtMS float64 // Zero means the cycle's stop point has not been calculated.

	// Hold this bitmap only during playback; clear it after settling.
	bmp *ui.Bitmap
}

// iconAnimOpts configures animation triggers and presentation.
type iconAnimOpts struct {
	Hovered func() bool   // Read the host's hover signal; nil disables hover-triggered playback.
	Active  func() bool   // Play once when changing from inactive to active, such as keyboard navigation or menu highlight.
	PlaySeq func() uint64 // Increment the external replay counter to request a new playback.
	// PlayOnMount also animates icons already hovered or active when the control appears.
	PlayOnMount bool
	Color       style.Color        // Icon ink defaults to the theme's text color.
	ColorOf     func() style.Color // When present, read the color each frame so the sidebar can dim with window activation.
	Bg          style.Color        // Background for duotone or filled mixing; zero uses the theme canvas/background.
	Opacity     float32            // Additional opacity, with zero meaning 1.
	Disabled    bool               // Disabled icons ignore hover animation.
	Stroke      float64            // Stroke width, with zero meaning 2.
	Variant     lineicon.Variant   // Empty variant uses the registry default.
}

// animIcon draws a registered Kubai Line icon with hover animation in the current layout.
// Unregistered SVGs fall back to the standard ui.Icon.
func animIcon(icon *ui.SVG, size float32, opts iconAnimOpts) ui.Element {
	ent := lookupLineIcon(icon)
	if ent == nil {
		el := ui.Icon(icon).Style(style.Width(size), style.Height(size), style.NoShrink(true))
		if opts.Color.A > 0 {
			el.Style(style.TextColor(opts.Color))
		}
		if opts.Opacity > 0 {
			el.Style(style.Opacity(opts.Opacity))
		}
		return el
	}
	v := opts.Variant
	if v == "" {
		v = ent.variant
	}
	s := opts.Stroke
	if s <= 0 {
		s = ent.stroke
	}
	return animLineIcon(ent.icon, size, s, v, opts)
}

// animLineIcon draws a lineicon.Icon with explicit stroke width and variant for configurable lab previews.
func animLineIcon(ic *lineicon.Icon, size float32, stroke float64, variant lineicon.Variant, opts iconAnimOpts) ui.Element {
	c := ui.Current()
	stroke = lineicon.NormalizeStroke(stroke)
	variant = lineicon.NormalizeVariant(variant)
	motion := lineicon.NewMotion(ic, stroke, variant)

	box := ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true))
	reduce := kitPrefs().ReduceMotion
	st := &iconAnimState{}

	if !reduce && motion.HasEffects() && !opts.Disabled {
		first := true
		ui.Effect(func() {
			hovered := opts.Hovered != nil && opts.Hovered()
			active := opts.Active != nil && opts.Active()
			var seq uint64
			if opts.PlaySeq != nil {
				seq = opts.PlaySeq()
			}
			wantPlay := false
			switch {
			case first:
				first = false
				wantPlay = opts.PlayOnMount && (hovered || active)
			case seq != st.playSeq:
				wantPlay = true
			case hovered && !st.hovered:
				wantPlay = true
			case active && !st.active && !st.running:
				// Trigger selection playback only when idle so a click following a hover does not replay twice.
				wantPlay = true
			}
			switch {
			case wantPlay && st.running && motion.Loops() && hovered:
				// Keep a hovered looping animation running without interruption.
				st.stopping = false
			case wantPlay:
				st.running, st.pending = true, true
				// A loop triggered without hover plays only one cycle.
				st.stopping = motion.Loops() && !hovered
				st.stopAtMS = 0
				if st.stopping {
					st.stopAtMS = max(motion.Duration(), 1)
				}
			case st.running && motion.Loops() && !hovered && !st.stopping:
				// Finish the current cycle after pointer exit, then stop requesting frames.
				st.stopping, st.stopAtMS = true, 0
			}
			st.hovered, st.active, st.playSeq = hovered, active, seq
			box.Repaint()
		})
	}

	col := opts.Color
	if col.A == 0 {
		col = ui.Untrack(c.Theme).Text
	}
	if opts.Opacity > 0 && opts.Opacity < 1 {
		box.Style(style.Opacity(opts.Opacity))
	}
	bg := opts.Bg
	if bg.A == 0 {
		bg = ui.Untrack(c.Theme).Background
	}

	multiColor := variant == lineicon.VariantLineDuo || variant == lineicon.VariantSolidTint
	var renderColors lineicon.RenderColors
	if multiColor {
		// Palette tokens carry zero RGB. Resolve them against the current theme before mixing colors.
		th := ui.Untrack(c.Theme)
		renderColors = linePaletteFor(th.Resolve(col), th.Resolve(bg))
	}
	staticSVG := cachedLineSVG(ic, stroke, variant, renderColors)
	renderOpts := lineicon.RenderOptions{
		Stroke:  stroke,
		Variant: variant,
		Colors:  renderColors,
	}

	return box.Draw(func(p *ui.Painter, r ui.Rect) {
		col := col
		if opts.ColorOf != nil {
			col = opts.ColorOf()
		}
		if r.W <= 0 || r.H <= 0 || col.A == 0 {
			return
		}
		// Reduce Motion can be enabled after mount; immediately draw the resting icon in that frame.
		if kitPainterPrefs(p).ReduceMotion {
			st.running, st.stopping, st.pending = false, false, false
			st.bmp = nil
		} else if st.running {
			if st.pending {
				st.pending, st.startAt = false, p.Now()
			}
			elapsed := max(0, float64(p.Now().Sub(st.startAt).Microseconds())/1000.0)
			span := motion.Duration()
			finished := false
			if motion.Loops() {
				if st.stopping && st.stopAtMS == 0 {
					st.stopAtMS = math.Ceil(max(elapsed, 1)/max(span, 1)) * max(span, 1)
				}
				finished = st.stopping && elapsed >= st.stopAtMS-8
			} else {
				finished = elapsed >= span
			}
			if !finished {
				poses := motion.Evaluate(elapsed, false)
				raw := lineicon.RenderSVG(ic, renderOpts, poses)
				if animSVG, err := ui.ParseSVG(raw); err == nil {
					scale := max(p.Scale(), 1)
					pxW := max(1, int(math.Round(float64(r.W*scale))))
					pxH := max(1, int(math.Round(float64(r.H*scale))))
					img := lineFrameImage(animSVG, pxW, pxH, col, p.Theme())
					if st.bmp == nil {
						st.bmp = ui.NewBitmap(img)
					} else {
						st.bmp.Update(img)
					}
					p.ImageRegion(st.bmp, ui.Rect{}, r, ui.ImageOptions{})
					p.RepaintNext()
					return
				}
			}
			st.running, st.stopping = false, false
			st.bmp = nil
		}

		// Draw the precompiled SVG through the GPU atlas at rest to preserve pixel alignment.
		if multiColor {
			p.Image(staticSVG, r, ui.Contain)
		} else {
			p.Icon(staticSVG, r, col)
		}
	})
}

// lineFrameImage rasterizes an animation frame without p.Icon. Resolve palette tokens against the current theme first
// or their unset RGB values produce black strokes.
func lineFrameImage(svg *ui.SVG, w, h int, col style.Color, th *ui.Theme) *image.RGBA {
	col = th.Resolve(col)
	return svg.Image(w, h, color.NRGBA{R: col.R, G: col.G, B: col.B, A: col.A})
}
