package main

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Sukimi UI Kit 设计令牌：收敛全应用的色阶、圆角几何、控件尺寸、间距标尺与动效曲线。
// 遵循「单色画布 + 封面驱动色相 + 液态玻璃层次 + 同心圆角几何」的视觉基线。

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
	radiusXS   float32 = miniR   // 4：迷你封面、微标签
	radiusSM   float32 = 8       // 8：按键胶囊、小块容器
	radiusMD   float32 = rowR    // 12：列表行、封面卡片、侧栏项
	radiusLG   float32 = chromeR // 20：侧栏浮板、标准卡片
	radiusXL   float32 = sheetR  // 24：模态面板、弹出菜单
	radiusPill float32 = 999     // 全圆角胶囊
)

type kitSize uint8

const (
	sizeMD kitSize = iota // 默认 36 DIP，与顶栏按钮 ctrlH 等高
	sizeSM                // 紧凑 32 DIP，用于设置行与表单
	sizeLG                // 宽松 44 DIP，与主浮条 barH 等高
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

// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
// 统一动效曲线与弹簧基线：微交互利落克制，物理弹性保留温和阻尼。
var (
	kitEaseOut   = ui.CubicBezier(0.22, 1, 0.36, 1)
	kitEaseInOut = ui.CubicBezier(0.4, 0, 0.2, 1)

	kitColorTransition = ui.ElementTransition{
		Duration: 150 * time.Millisecond,
		Ease:     kitEaseOut,
		Colors:   true,
	}
	kitFastTransition = ui.ElementTransition{
		Duration: 110 * time.Millisecond,
		Ease:     kitEaseOut,
		Colors:   true,
	}

	kitSpringSnappy = ui.SpringOptions{Duration: 200 * time.Millisecond, Bounce: 0.10}
	kitSpringFluid  = ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.12}
	kitSpringSettle = ui.SpringOptions{Duration: 220 * time.Millisecond}
)

// uiTokens 是按当前主题与高对比度偏好解析出的语义视觉令牌。
type uiTokens struct {
	Dark         bool
	HighContrast bool

	Canvas          style.Color // 窗口画布底色
	Surface         style.Color // 一级实底卡片（同 homeCardColor）
	SurfaceElevated style.Color // 二级抬升面板
	SurfaceSubtle   style.Color // 透明中性底，铺在封面流光底上不发脏
	SurfaceHover    style.Color // 悬停柔光底
	SurfacePressed  style.Color // 按下压实底
	SurfaceSelected style.Color // 选中态高亮底

	Hairline     style.Color // 1 DIP 光学细边，强化卡片与输入轮廓
	Border       style.Color // 结构分隔与控件边框
	BorderStrong style.Color // 聚焦或强调边框

	Ink          style.Color // 主正文色
	InkSecondary style.Color // 次级说明色（保证 ≥ 4.5:1）
	InkMuted     style.Color // 弱化辅助色
	InkOnAccent  style.Color // 实底主按钮上的反色文字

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
	return kitTokensFor(c.Theme(), kitPrefs().HighContrast)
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
			InkMuted:        t.TextMuted,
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
		InkMuted:        t.TextMuted,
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

// kitPrefsOverride 供 Component Lab 与测试在桌面窗口中实时预览无障碍设置；
// 正常应用运行时保持零值，完全透明地透传系统偏好。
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
}

func kitPrefs() ui.Preferences {
	c := ui.Current()
	p := c.Preferences()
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
