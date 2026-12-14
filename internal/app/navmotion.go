package app

import (
	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 侧栏图标的动效：由 Kubai Line 图标与阻尼弹簧动效引擎统一驱动。
// 指针移上去或选中（含方向键换栏）时播一段贴合含义的动作，播完精准回归静止态。
// 静止态与 SidebarItem 自带图标逐像素相同。

const (
	navGlyphSize = 16 // 和 SidebarItem 自带图标一样大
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

// navGlyph 在 SidebarItem 的 Children 里画动效图标，取代它自带的图标（建项时传 nil）。
// 图标绝对定位在 (x, y)，不占行内位置，所以项里的文字和角标不跟着动。
func navGlyph(t *ui.Theme, item ui.Element, m *navMotion, x, y float32, on, focused bool) {
	navGlyphLive(t, nil, m, x, y, func() bool { return on }, func() bool { return focused })
}

func navGlyphLive(t *ui.Theme, hovered func() bool, m *navMotion, x, y float32, on, focused func() bool) {
	animIcon(m.whole, navGlyphSize, iconAnimOpts{
		Hovered: hovered,
		Active:  on,
		// 颜色含窗口是否在前台；构建时读一次，SetWindowActive 之后会对不上自带图标。
		ColorOf: func() s.Color {
			return navGlyphColor(t, ui.Untrack(on) && ui.Untrack(focused))
		},
	}).Style(s.Position(s.Absolute), s.Left(x), s.Top(y))
}

// navGlyphColor 照 mygo SidebarItem 自带图标取色：选中且侧栏有焦点时用 AccentText，
// 否则用强调色，窗口不在前台时淡成 InactiveAccent（主题没设时照 mygo 的算法推出来）。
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
