package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// mirrorPad holds the farthest sample (21 DIP) of mirrorAt in regular.kage, as a multiple of 8 DIP to keep the downsampling grid.
const mirrorPad = 32

// mirrorsNeighbors tells whether a shape shows colorful neighbors in its edge. Over a known ground there is no backdrop to
// find them in, and reading one only for this would split the GPU pass again (see onFlat).
func (sh glassShape) mirrorsNeighbors() bool { return !sh.dye && !sh.lens && sh.ground.A != 255 }

// readFace is the look of a cover-colored read button: dyed glass, or a solid fill where glass is off.
func readFace(b ui.Element, accent style.Color, radius float32) ui.Element {
	prefs := kitPrefs()
	if glassStyleNow != glassRegular || prefs.HighContrast || prefs.ReduceTransparency {
		return solidFace(b, accent, radius)
	}
	elasticButton(b)
	tint := ui.Untrack(ui.Current().Theme).Resolve(accent)
	g := liquid{interactive: true, role: glassClear, tint: tint, dye: true, ground: flatGround}
	return b.Material(g).Style(style.Background(style.Transparent))
}
