package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Controls on a glass panel carry no material of their own: the panel is the one glass layer,
// and what sits on it only says what can be done and how much it matters.

// sheetIconSide is the hit area of a title bar button.
const sheetIconSide = 30

// sheetIconButton is a title bar button with no fill until hovered.
func sheetIconButton(key, label string, icon *ui.SVG, iconSize float32) ui.Element {
	tk := kitTokens()
	b := ui.ButtonBase().Style(style.Width(sheetIconSide), style.Height(sheetIconSide), style.Radius(sheetIconSide/2),
		style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
	if !kitPrefs().ReduceMotion {
		b.Style(ui.Animate(&kitColorTransition))
	}
	if key != "" {
		b.Key(key)
	}
	stateFill(b, style.Transparent, tk.SurfaceHover, tk.SurfacePressed)
	pressSqueeze(b, kitPrefs().ReduceMotion, 0.04)
	if tk.HighContrast {
		b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
	}
	return headerIcon(b, label, icon, iconSize)
}

func sheetCloseButton(key, label string, close func()) ui.Element {
	return sheetIconButton(key, label, iconClose, 12).OnClick(close)
}

func sheetBackButton(key, label string, back func()) ui.Element {
	return sheetIconButton(key, label, iconBack, 14).OnClick(back)
}

// headerIcon names an icon-only button and gives it a tooltip for the pointer alone.
func headerIcon(b ui.Element, label string, icon *ui.SVG, iconSize float32) ui.Element {
	hovered := ui.NewSignal(false)
	b.Label(label)
	// A keyboard-focus tooltip on an auto-focused header button would take the first Escape press.
	// Label keeps the screen reader name.
	b.Tooltip(func() string {
		if hovered.Get() && !b.FocusVisible() {
			return label
		}
		return ""
	})
	b.OnHover(hovered.Set)
	b.Children(func() {
		animIcon(icon, iconSize, iconAnimOpts{Hovered: hovered.Get})
	})
	return b
}

// scrollEdge draws a hairline along the top of a sheet body once it has scrolled under the title bar.
func scrollEdge(view ui.Element) ui.Element {
	st := ui.NewScrollState()
	line := kitTokens().Border
	return view.TrackScroll(st).DrawOver(func(p *ui.Painter, r ui.Rect) {
		if st.Y() > 0.5 {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, line, 0)
		}
	})
}
