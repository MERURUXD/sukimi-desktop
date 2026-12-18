package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The menu gives animated icons the style.Palette.Text token, so their strokes must be light in the dark theme.
func TestLineFrameResolvesThemeToken(t *testing.T) {
	ent := lookupLineIcon(iconRefresh)
	m := lineicon.NewMotion(ent.icon, ent.stroke, ent.variant)
	raw := lineicon.RenderSVG(ent.icon, lineicon.RenderOptions{Stroke: ent.stroke, Variant: ent.variant}, m.Evaluate(m.Duration()/2, false))
	svg, err := ui.ParseSVG(raw)
	if err != nil {
		t.Fatal(err)
	}
	img := lineFrameImage(svg, 48, 48, style.Palette.Text, darkTheme)
	inked := 0
	for i := 0; i < len(img.Pix); i += 4 {
		a := int(img.Pix[i+3])
		if a < 200 {
			continue
		}
		inked++
		if lum := int(img.Pix[i]) * 255 / a; lum < 128 {
			t.Fatalf("Icon stroke is dark in a dark theme (R=%d); theme token color was not resolved", lum)
		}
	}
	if inked == 0 {
		t.Fatal("Animation frame did not render a stroke")
	}
}
