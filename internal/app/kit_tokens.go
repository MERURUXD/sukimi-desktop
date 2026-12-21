package app

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Sukimi UI Kit tokens share the app's color hierarchy, corner geometry, control sizes, spacing scale, and motion curves.
// The design baseline uses a monochrome canvas, cover-derived hues, Liquid Glass layers, and concentric corners.

const (
	space1 float32 = 4
	space2 float32 = 8
	space3 float32 = 12
	space4 float32 = 16
	space5 float32 = 20
	space6 float32 = 24
	space8 float32 = 32
)

const (
	radiusXS   float32 = miniR   // 4 DIP for mini covers and micro-labels.
	radiusSM   float32 = 8       // 8 DIP for keycaps and small containers.
	radiusMD   float32 = rowR    // 12 DIP for rows, cover tiles, and sidebar items.
	radiusLG   float32 = chromeR // 20 DIP for floating sidebars and standard cards.
	radiusXL   float32 = sheetR  // 24 DIP for modal panels and pop-up menus.
	radiusPill float32 = 999     // Fully rounded capsule.
)

type kitSize uint8

const (
	sizeMD kitSize = iota // Standard 36 DIP, matching toolbar button ctrlH.
	sizeSM                // Compact 32 DIP for settings and forms.
	sizeLG                // Comfortable 44 DIP, matching the main floating bar's barH.
)

func (s kitSize) height() float32 {
	switch s {
	case sizeSM:
		return 32
	case sizeLG:
		return barH
	default:
		return ctrlH
	}
}

func (s kitSize) radius() float32 {
	return s.height() / 2
}

// Shared timing curves and springs keep micro-interactions quick with gently damped physical motion.
var (
	kitEaseOut   = ui.CubicBezier(0.22, 1, 0.36, 1)
	kitEaseInOut = ui.CubicBezier(0.4, 0, 0.2, 1)

	kitColorTransition = ui.Transition{Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: kitEaseOut}, Colors: true}
	kitFastTransition  = ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond, Ease: kitEaseOut}, Colors: true}

	kitSpringSnappy = ui.SpringOptions{Duration: 200 * time.Millisecond, Bounce: 0.10}
	kitSpringFluid  = ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.12}
	kitSpringSettle = ui.SpringOptions{Duration: 220 * time.Millisecond}
)

// uiTokens resolves semantic visual values for the active theme and high-contrast preference.
type uiTokens struct {
	Dark         bool
	HighContrast bool

	Canvas          style.Color // Window canvas.
	Surface         style.Color // Primary solid card, matching homeCardColor.
	SurfaceElevated style.Color // Secondary raised panel.
	SurfaceSubtle   style.Color // Translucent neutral surface that avoids muddying cover-driven gradients.
	SurfaceHover    style.Color // Soft hover fill.
	SurfacePressed  style.Color // Denser pressed fill.
	SurfaceSelected style.Color // Selected fill.

	Hairline     style.Color // 1-DIP optical edge for card and input contours.
	Border       style.Color // Structural divider and control border.
	BorderStrong style.Color // Focus or accent border.

	Ink          style.Color // Primary text ink.
	InkSecondary style.Color // Secondary explanatory ink, at least 4.5:1.
	InkMuted     style.Color // Muted auxiliary ink.
	InkOnAccent  style.Color // Inverse text on solid primary actions.

	Accent style.Color

	Danger       style.Color
	DangerWash   style.Color
	DangerBorder style.Color

	Success     style.Color
	SuccessWash style.Color

	Warning     style.Color
	WarningWash style.Color

	Scrim       style.Color
	ShadowColor style.Color
}

func kitTokens() uiTokens {
	c := ui.Current()
	// Read theme and preferences again when themeScope rebuilds; direct view-body reads would otherwise retain untracked window values.
	return kitTokensFor(ui.Untrack(c.Theme), kitPrefs().HighContrast)
}

func kitTokensFor(t *ui.Theme, highContrast bool) uiTokens {
	if t.Dark {
		tk := uiTokens{
			Dark:            true,
			HighContrast:    highContrast,
			Canvas:          t.Background,
			Surface:         homeCardColor(t),
			SurfaceElevated: style.Hex("#28282c"),
			SurfaceSubtle:   fillColor(t),
			SurfaceHover:    surfaceHover(true),
			SurfacePressed:  style.RGBA(255, 255, 255, 0.14),
			SurfaceSelected: navSelected(t),
			Hairline:        style.RGBA(255, 255, 255, 0.08),
			Border:          style.RGBA(255, 255, 255, 0.14),
			BorderStrong:    style.RGBA(255, 255, 255, 0.28),
			Ink:             t.Text,
			InkSecondary:    style.Hex("#c4c4cc"),
			InkMuted:        style.Hex("#b0b0ba"),
			InkOnAccent:     t.AccentText,
			Accent:          t.Accent,
			Danger:          errText(t),
			DangerWash:      style.RGBA(240, 118, 102, 0.16),
			DangerBorder:    style.RGBA(240, 118, 102, 0.34),
			Success:         style.Hex("#4ade80"),
			SuccessWash:     style.RGBA(74, 222, 128, 0.16),
			Warning:         style.Hex("#fbbf24"),
			WarningWash:     style.RGBA(251, 191, 36, 0.16),
			Scrim:           style.RGBA(0, 0, 0, 0.38),
			ShadowColor:     style.RGBA(0, 0, 0, 0.34),
		}
		if highContrast {
			tk.Hairline = style.RGBA(255, 255, 255, 0.24)
			tk.Border = style.RGBA(255, 255, 255, 0.42)
			tk.BorderStrong = style.RGBA(255, 255, 255, 0.72)
			tk.InkMuted = style.Hex("#d4d4dc")
		}
		return tk
	}
	tk := uiTokens{
		Dark:            false,
		HighContrast:    highContrast,
		Canvas:          t.Background,
		Surface:         homeCardColor(t),
		SurfaceElevated: style.Hex("#ffffff"),
		SurfaceSubtle:   fillColor(t),
		SurfaceHover:    surfaceHover(false),
		SurfacePressed:  style.RGBA(0, 0, 0, 0.105),
		SurfaceSelected: navSelected(t),
		Hairline:        style.RGBA(0, 0, 0, 0.065),
		Border:          style.RGBA(0, 0, 0, 0.13),
		BorderStrong:    style.RGBA(0, 0, 0, 0.28),
		Ink:             t.Text,
		InkSecondary:    style.Hex("#52525b"),
		InkMuted:        style.Hex("#5c5c66"),
		InkOnAccent:     t.AccentText,
		Accent:          t.Accent,
		Danger:          errText(t),
		DangerWash:      style.RGBA(179, 38, 30, 0.10),
		DangerBorder:    style.RGBA(179, 38, 30, 0.28),
		Success:         style.Hex("#15803d"),
		SuccessWash:     style.RGBA(21, 128, 61, 0.11),
		Warning:         style.Hex("#b45309"),
		WarningWash:     style.RGBA(180, 83, 9, 0.12),
		Scrim:           style.RGBA(0, 0, 0, 0.18),
		ShadowColor:     style.RGBA(0, 0, 0, 0.12),
	}
	if highContrast {
		tk.Hairline = style.RGBA(0, 0, 0, 0.22)
		tk.Border = style.RGBA(0, 0, 0, 0.40)
		tk.BorderStrong = style.RGBA(0, 0, 0, 0.72)
		tk.InkMuted = style.Hex("#3f3f46")
	}
	return tk
}

// kitPrefsOverride lets the lab and tests preview accessibility preferences live in a desktop window.
// Leave it zero in normal app use to pass through system preferences.
type kitPrefsOverride struct {
	Active             bool
	ReduceMotion       bool
	ReduceTransparency bool
	HighContrast       bool
}

var kitPrefsPreview kitPrefsOverride

func setKitPrefsOverride(o kitPrefsOverride) {
	if kitPrefsPreview == o {
		return
	}
	kitPrefsPreview = o
	glassRev++
	touch()
}

func kitPrefs() ui.Preferences {
	c := ui.Current()
	p := ui.Untrack(c.Preferences)
	if kitPrefsPreview.Active {
		p.ReduceMotion = p.ReduceMotion || kitPrefsPreview.ReduceMotion
		p.ReduceTransparency = p.ReduceTransparency || kitPrefsPreview.ReduceTransparency
		p.HighContrast = p.HighContrast || kitPrefsPreview.HighContrast
	}
	return p
}

func kitPainterPrefs(p *ui.Painter) ui.Preferences {
	pref := p.Preferences()
	if kitPrefsPreview.Active {
		pref.ReduceMotion = pref.ReduceMotion || kitPrefsPreview.ReduceMotion
		pref.ReduceTransparency = pref.ReduceTransparency || kitPrefsPreview.ReduceTransparency
		pref.HighContrast = pref.HighContrast || kitPrefsPreview.HighContrast
	}
	return pref
}
