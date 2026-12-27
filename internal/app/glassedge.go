package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// mirrorPad holds the farthest sample (13 DIP) of mirrorAt in regular.kage, as a multiple of 8 DIP to keep the downsampling grid.
const mirrorPad = 32

// mirrorsNeighbors tells whether a shape shows colorful neighbors in its edge. Over a known ground there is no backdrop to
// find them in, and reading one only for this would split the GPU pass again (see onFlat).
func (sh glassShape) mirrorsNeighbors() bool { return !sh.dye && !sh.lens && sh.ground.A != 255 }

// readFace is the look of a cover-colored read button: dyed glass, or a solid fill where glass is off.
func readFace(b ui.Element, accent style.Color, radius float32) ui.Element {
	return readFaceLive(b, accent, nil, radius)
}

// readFaceLive is readFace for a fill on its way to accent, as when the card moves to another work.
func readFaceLive(b ui.Element, accent style.Color, fill func() style.Color, radius float32) ui.Element {
	prefs := kitPrefs()
	if glassStyleNow != glassRegular || prefs.HighContrast || prefs.ReduceTransparency {
		solidFace(b, accent, radius)
		if fill != nil {
			b.Style(style.Background(fill))
		}
		return b
	}
	elasticButton(b)
	theme, ground := ui.Untrack(ui.Current().Theme), flatGround
	dye := func(c style.Color) {
		b.Material(liquid{interactive: true, role: glassClear, tint: theme.Resolve(c), dye: true, ground: ground})
	}
	if fill == nil {
		dye(accent)
	} else {
		ui.Effect(func() { dye(fill()) })
	}
	return b.Style(style.Background(style.Transparent))
}
