package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// kitTone defines semantic colors for badges, status dots, and inline feedback.
type kitTone uint8

const (
	toneNeutral kitTone = iota
	toneAccent
	toneSuccess
	toneWarning
	toneDanger
	toneGlass
)

// kitBadge renders compact capsule labels for counts, status, and versions.
func kitBadge(text string, tone kitTone) ui.Element {
	tk := kitTokens()
	box := ui.Box().Style(s.Height(22), s.Padding(0, 8), s.Radius(11), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
	fg := tk.InkSecondary
	switch tone {
	case toneAccent:
		box.Style(s.Background(tk.Accent))
		fg = tk.InkOnAccent
	case toneSuccess:
		box.Style(s.Background(tk.SuccessWash))
		fg = tk.Success
	case toneWarning:
		box.Style(s.Background(tk.WarningWash))
		fg = tk.Warning
	case toneDanger:
		box.Style(s.Background(tk.DangerWash))
		fg = tk.Danger
	case toneGlass:
		navGlass(box)
		fg = tk.Ink
	default:
		box.Style(s.Background(tk.SurfaceSubtle))
		if tk.HighContrast {
			box.Style(s.BorderWidth(1), s.BorderColor(tk.Border))
		}
	}
	return box.Children(func() {
		ui.Text(text).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(fg), s.FontFeatures("tnum"), s.SingleLine(true))
	})
}

// kitStatusDot draws a status marker and optional text for states such as online, offline, and syncing.
func kitStatusDot(label string, tone kitTone) ui.Element {
	tk := kitTokens()
	col := tk.InkMuted
	switch tone {
	case toneSuccess:
		col = tk.Success
	case toneWarning:
		col = tk.Warning
	case toneDanger:
		col = tk.Danger
	case toneAccent:
		col = tk.Ink
	}
	return ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.Background(col), s.NoShrink(true))
		if label != "" {
			ui.Text(label).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.SingleLine(true))
		}
	})
}

// kitKeycap uses an 8-DIP corner radius and a 1-DIP optical border to distinguish shortcuts from badges.
func kitKeycap(label string) ui.Element {
	tk := kitTokens()
	return ui.Box().Style(s.Height(24), s.MinWidth(24), s.Padding(0, 8), s.Radius(radiusSM), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Background(tk.SurfaceSubtle), s.BorderWidth(1), s.BorderColor(tk.Hairline)).
		Children(func() {
			ui.Text(label).Style(s.FontSize(fontSmall), s.FontWeight(500), s.TextColor(tk.Ink), s.FontFeatures("tnum"), s.SingleLine(true))
		})
}

type kitCardKind uint8

const (
	cardSurface kitCardKind = iota // Primary solid card with an optical border token.
	cardGlass                      // Floating Liquid Glass panel.
	cardSubtle                     // Light translucent neutral surface for use inside a card or over a moving backdrop.
)

type kitCardOpts struct {
	Kind    kitCardKind
	Radius  float32
	Padding float32
	Gap     float32
}

// kitSolidSurface returns the standard solid card fill, adding a 1-DIP border in high-contrast mode.
func kitSolidSurface() s.Attr {
	return kitSolidSurfaceEdges(1, 1, 1, 1)
}

// kitSolidSurfaceEdges returns the standard solid card fill and, in high-contrast mode, a per-edge border.
func kitSolidSurfaceEdges(top, right, bottom, left float32) s.Attr {
	tk := kitTokens()
	if !tk.HighContrast || (top <= 0 && right <= 0 && bottom <= 0 && left <= 0) {
		return s.Background(tk.Surface)
	}
	return s.Of(s.Background(tk.Surface), s.BorderWidth(top, right, bottom, left), s.BorderColor(tk.Border))
}

// kitCard centralizes card radii, insets, and surface hierarchy.
// Like Home, separate the card from the canvas by a brighter fill and surrounding space, without a border except in high-contrast mode.
func kitCard(opts kitCardOpts, body func()) ui.Element {
	tk := kitTokens()
	rad := opts.Radius
	if rad <= 0 {
		rad = radiusLG
	}
	pad := opts.Padding
	if pad <= 0 {
		pad = space5
	}
	gap := opts.Gap
	if gap <= 0 {
		gap = space3
	}
	col := ui.Column().Style(s.Padding(pad), s.Gap(gap), s.Radius(rad))
	switch opts.Kind {
	case cardGlass:
		panelGlass(col)
	case cardSubtle:
		col.Style(s.Background(tk.SurfaceSubtle))
		if tk.HighContrast {
			col.Style(s.BorderWidth(1), s.BorderColor(tk.Border))
		}
	default:
		col.Style(kitSolidSurface())
	}
	return col.Children(body)
}

// kitProgressBar treats values from 0 to 1 as determinate and negative values as indeterminate shimmer.
func kitProgressBar(value float32, height float32) ui.Element {
	return kitProgressBarImpl(value, nil, height)
}

func kitProgressBarLive(value func() float32, height float32) ui.Element {
	return kitProgressBarImpl(ui.Untrack(value), value, height)
}

func kitProgressBarImpl(initV float32, liveV func() float32, height float32) ui.Element {
	tk := kitTokens()
	prefs := kitPrefs()
	if height <= 0 {
		height = 6
	}
	r := height / 2
	bar := ui.Box().Style(s.Height(height), s.Radius(r), s.Grow(1), s.MinWidth(40))
	if initV < 0 && liveV == nil {
		var phase *ui.Animated
		if !prefs.ReduceMotion {
			phase = ui.Loop(1400*time.Millisecond, ui.Linear)
			ui.Effect(func() { phase.Get(); bar.Repaint() })
		}
		bar.Draw(func(p *ui.Painter, rect ui.Rect) {
			ph := float32(0.5)
			if phase != nil {
				ph = phase.Peek()
			}
			paintShimmer(p, rect, r, ph, tk.Dark, prefs.ReduceMotion)
		})
		return bar
	}
	cur := ui.NewAnimated(min(max(initV, 0), 1), ui.Animation{Spring: kitSpringFluid})
	if liveV != nil {
		ui.Watch(liveV, func(v, _ float32) {
			target := min(max(v, 0), 1)
			if prefs.ReduceMotion {
				cur.Jump(target)
			} else {
				cur.Set(target)
			}
		})
		ui.Effect(func() { cur.Get(); bar.Repaint() })
	}
	bar.Draw(func(p *ui.Painter, rect ui.Rect) {
		rad := min(r, rect.H*0.5)
		p.Fill(rect, trackColor(p.Theme()), rad)
		if tk.HighContrast {
			p.Border(rect, tk.Border, 1, rad)
		}
		v := min(max(cur.Peek(), 0), 1)
		if v > 0.002 {
			w := max(rect.W*v, rect.H)
			w = min(w, rect.W)
			p.Fill(ui.Rect{X: rect.X, Y: rect.Y, W: w, H: rect.H}, tk.Accent, rad)
		}
	})
	return bar
}

// kitSkeleton uses a diagonal GPU sweep, falling back to a neutral static fill when motion is reduced.
func kitSkeleton(w, h, radius float32) ui.Element {
	tk := kitTokens()
	prefs := kitPrefs()
	if radius <= 0 {
		radius = min(radiusSM, h/2)
	}
	el := ui.Box().Style(s.Height(h), s.Radius(radius))
	if w > 0 {
		el.Style(s.Width(w), s.NoShrink(true))
	} else {
		el.Style(s.Grow(1), s.MinWidth(0))
	}
	var phase *ui.Animated
	if !prefs.ReduceMotion {
		phase = ui.Loop(1600*time.Millisecond, ui.Linear)
		ui.Effect(func() { phase.Get(); el.Repaint() })
	}
	el.Draw(func(p *ui.Painter, rect ui.Rect) {
		ph := float32(0.5)
		if phase != nil {
			ph = phase.Peek()
		}
		paintShimmer(p, rect, radius, ph, tk.Dark, prefs.ReduceMotion)
	})
	return el
}

// kitListRow standardizes interactive rows with 12-DIP corners, soft hover motion, and leading media and trailing information slots.
func kitListRow(title, subtitle string, leading func(), trailing func()) ui.Element {
	tk := kitTokens()
	row := ui.ButtonBase().Label(title).Style(s.MinHeight(52), s.Padding(8, 12), s.Gap(12), s.Radius(rowR), s.Align(s.Center), ui.Animate(&kitColorTransition))
	stateFill(row, s.Transparent, tk.SurfaceHover, tk.SurfacePressed)
	return row.Children(func() {
		if leading != nil {
			leading()
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(fontBody), s.FontWeight(500), s.SingleLine(true))
			if subtitle != "" {
				ui.Text(subtitle).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.SingleLine(true))
			}
		})
		if trailing != nil {
			trailing()
		}
	})
}

// kitBanner displays inline neutral, success, warning, or danger feedback.
func kitBanner(title, body string, tone kitTone, action func()) ui.Element {
	tk := kitTokens()
	bg, fg := tk.SurfaceSubtle, tk.Ink
	switch tone {
	case toneSuccess:
		bg, fg = tk.SuccessWash, tk.Success
	case toneWarning:
		bg, fg = tk.WarningWash, tk.Warning
	case toneDanger:
		bg, fg = tk.DangerWash, tk.Danger
	}
	row := ui.Row().Style(s.Padding(12, 16), s.Gap(12), s.Radius(rowR), s.Align(s.Center), s.Background(bg))
	if tk.HighContrast {
		row.Style(s.BorderWidth(1), s.BorderColor(fg.Alpha(0.6)))
	}
	return row.Children(func() {
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(fg), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(fontBody), s.FontWeight(600), s.TextColor(fg))
			if body != "" {
				ui.Text(body).Style(s.FontSize(fontSmall), s.TextColor(tk.InkSecondary))
			}
		})
		if action != nil {
			action()
		}
	})
}
