package app

import (
	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Sidebar icons share Kubai Line spring animations.
// Play a contextual motion on hover or selection, including keyboard navigation, then return precisely to the resting state.
// The resting image matches the built-in SidebarItem icon pixel for pixel.

const (
	navGlyphSize = 16 // Match the built-in SidebarItem icon size.
	navGlyphGap  = 12
)

type navMotion struct {
	whole  *ui.SVG
	icon   *lineicon.Icon
	motion *lineicon.Motion
}

func makeNavMotion(svg *ui.SVG) *navMotion {
	ent := lookupLineIcon(svg)
	return &navMotion{
		whole:  svg,
		icon:   ent.icon,
		motion: ent.motion,
	}
}

var (
	motionHome      = makeNavMotion(iconHome)
	motionLibrary   = makeNavMotion(iconLibrary)
	motionUpdates   = makeNavMotion(iconUpdates)
	motionHistory   = makeNavMotion(iconHistory)
	motionStats     = makeNavMotion(iconStats)
	motionBrowse    = makeNavMotion(iconBrowse)
	motionDownloads = makeNavMotion(iconDownloads)
	motionSettings  = makeNavMotion(iconSettings)
)

// navGlyph replaces SidebarItem's built-in icon inside Children; omit the icon argument when creating the item.
// Position the glyph at (x, y) without taking layout space so text and badges do not move.
func navGlyph(t *ui.Theme, item ui.Element, m *navMotion, x, y float32, on, focused bool) {
	navGlyphLive(t, nil, m, x, y, func() bool { return on }, func() bool { return focused })
}

func navGlyphLive(t *ui.Theme, hovered func() bool, m *navMotion, x, y float32, on, focused func() bool) ui.Element {
	return animIcon(m.whole, navGlyphSize, iconAnimOpts{
		Hovered: hovered,
		Active:  on,
		// Ink depends on window activation. A value captured at build would diverge from the native icon after SetWindowActive.
		ColorOf: func() s.Color {
			return navGlyphColor(t, ui.Untrack(on) && ui.Untrack(focused))
		},
	}).Style(s.Position(s.Absolute), s.Left(x), s.Top(y))
}

// navGlyphColor matches MyGo's SidebarItem: use AccentText when selected and the sidebar has focus;
// otherwise use accent, dimmed to InactiveAccent in inactive windows or derived as MyGo does when unspecified.
func navGlyphColor(t *ui.Theme, chosenFocused bool) s.Color {
	c := ui.Current()
	if chosenFocused {
		return t.AccentText
	}
	if t.InactiveAccent == t.Accent || ui.Untrack(c.WindowActive().Get) {
		return t.Accent
	}
	if t.InactiveAccent != s.Transparent {
		return t.InactiveAccent
	}
	far := s.RGB(0, 0, 0)
	if l := 0.2126*float32(t.AccentText.R) + 0.7152*float32(t.AccentText.G) + 0.7152*float32(t.AccentText.B) + 0.5; uint8(l) <= 127 {
		far = s.RGB(255, 255, 255)
	}
	return t.AccentText.Mix(far, 0.55)
}
