package app

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// High contrast turns glass solid, as the systems do: what is behind a panel must not show in it.
func TestHighContrastPaintsGlassSolid(t *testing.T) {
	useGlassStyle(t, glassRegular)
	shapes := map[string]ui.Material{
		"panel": liquid{role: glassPanel},
		"menu":  morphSurface{role: glassPanel, Platter: ui.Rect{W: 80, H: 48}, PlatterR: 16, Alpha: 1, StyleMix: 1},
	}
	for name, material := range shapes {
		paint := func(stripes bool) []uint8 {
			img := ui.NewTesterWith(func() {
				ui.Box().Style(style.Width(120), style.Height(80), style.Background(style.Palette.Background)).Children(func() {
					if stripes {
						ui.Box().Style(style.Position(style.Absolute), style.Left(40), style.Width(20), style.Height(80), style.Background(style.RGB(255, 0, 0)))
					}
					ui.Box().Style(style.Position(style.Absolute), style.Left(20), style.Top(16), style.Width(80), style.Height(48), style.Radius(16)).Material(material)
				})
			}, 120, 80, ui.TesterOptions{Preferences: ui.Preferences{HighContrast: true}}).Image()
			c := img.RGBAAt(50, 40)
			return []uint8{c.R, c.G, c.B}
		}
		if plain, over := paint(false), paint(true); string(plain) != string(over) {
			t.Errorf("%s: what is behind shows through: %v over the page, %v over a red stripe", name, plain, over)
		}
	}
}
