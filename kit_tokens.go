package main

import (
	"time"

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

	Canvas          ui.Color // 窗口画布底色
	Surface         ui.Color // 一级实底卡片（同 homeCardColor）
	SurfaceElevated ui.Color // 二级抬升面板
	SurfaceSubtle   ui.Color // 透明中性底，铺在封面流光底上不发脏
	SurfaceHover    ui.Color // 悬停柔光底
	SurfacePressed  ui.Color // 按下压实底
	SurfaceSelected ui.Color // 选中态高亮底

	Hairline     ui.Color // 1 DIP 光学细边，强化卡片与输入轮廓
	Border       ui.Color // 结构分隔与控件边框
	BorderStrong ui.Color // 聚焦或强调边框

	Ink          ui.Color // 主正文色
	InkSecondary ui.Color // 次级说明色（保证 ≥ 4.5:1）
	InkMuted     ui.Color // 弱化辅助色
	InkOnAccent  ui.Color // 实底主按钮上的反色文字

	Accent        ui.Color
	AccentHover   ui.Color
	AccentPressed ui.Color

	Danger       ui.Color
	DangerWash   ui.Color
	DangerBorder ui.Color

	Success     ui.Color
	SuccessWash ui.Color

	Warning     ui.Color
	WarningWash ui.Color

	Scrim       ui.Color
	ShadowColor ui.Color
}

func kitTokens(c *ui.Context) uiTokens {
	return kitTokensFor(c.Theme(), kitPrefs(c).HighContrast)
}

func kitTokensFor(t *ui.Theme, highContrast bool) uiTokens {
	if t.Dark {
		tk := uiTokens{
			Dark:            true,
			HighContrast:    highContrast,
			Canvas:          t.Background,
			Surface:         homeCardColor(t),
			SurfaceElevated: ui.Hex("#28282c"),
			SurfaceSubtle:   fillColor(t),
			SurfaceHover:    ui.RGBA(255, 255, 255, 0.08),
			SurfacePressed:  ui.RGBA(255, 255, 255, 0.14),
			SurfaceSelected: navSelected(t),
			Hairline:        ui.RGBA(255, 255, 255, 0.08),
			Border:          ui.RGBA(255, 255, 255, 0.14),
			BorderStrong:    ui.RGBA(255, 255, 255, 0.28),
			Ink:             t.Text,
			InkSecondary:    ui.Hex("#c4c4cc"),
			InkMuted:        t.TextMuted,
			InkOnAccent:     t.AccentText,
			Accent:          t.Accent,
			AccentHover:     t.AccentHover,
			AccentPressed:   t.AccentPressed,
			Danger:          errText(t),
			DangerWash:      ui.RGBA(240, 118, 102, 0.16),
			DangerBorder:    ui.RGBA(240, 118, 102, 0.34),
			Success:         ui.Hex("#4ade80"),
			SuccessWash:     ui.RGBA(74, 222, 128, 0.16),
			Warning:         ui.Hex("#fbbf24"),
			WarningWash:     ui.RGBA(251, 191, 36, 0.16),
			Scrim:           ui.RGBA(0, 0, 0, 0.38),
			ShadowColor:     ui.RGBA(0, 0, 0, 0.34),
		}
		if highContrast {
			tk.Hairline = ui.RGBA(255, 255, 255, 0.24)
			tk.Border = ui.RGBA(255, 255, 255, 0.42)
			tk.BorderStrong = ui.RGBA(255, 255, 255, 0.72)
			tk.InkMuted = ui.Hex("#d4d4dc")
		}
		return tk
	}
	tk := uiTokens{
		Dark:            false,
		HighContrast:    highContrast,
		Canvas:          t.Background,
		Surface:         homeCardColor(t),
		SurfaceElevated: ui.Hex("#ffffff"),
		SurfaceSubtle:   fillColor(t),
		SurfaceHover:    ui.RGBA(0, 0, 0, 0.055),
		SurfacePressed:  ui.RGBA(0, 0, 0, 0.105),
		SurfaceSelected: navSelected(t),
		Hairline:        ui.RGBA(0, 0, 0, 0.065),
		Border:          ui.RGBA(0, 0, 0, 0.13),
		BorderStrong:    ui.RGBA(0, 0, 0, 0.28),
		Ink:             t.Text,
		InkSecondary:    ui.Hex("#52525b"),
		InkMuted:        t.TextMuted,
		InkOnAccent:     t.AccentText,
		Accent:          t.Accent,
		AccentHover:     t.AccentHover,
		AccentPressed:   t.AccentPressed,
		Danger:          errText(t),
		DangerWash:      ui.RGBA(179, 38, 30, 0.10),
		DangerBorder:    ui.RGBA(179, 38, 30, 0.28),
		Success:         ui.Hex("#15803d"),
		SuccessWash:     ui.RGBA(21, 128, 61, 0.11),
		Warning:         ui.Hex("#b45309"),
		WarningWash:     ui.RGBA(180, 83, 9, 0.12),
		Scrim:           ui.RGBA(0, 0, 0, 0.18),
		ShadowColor:     ui.RGBA(0, 0, 0, 0.12),
	}
	if highContrast {
		tk.Hairline = ui.RGBA(0, 0, 0, 0.22)
		tk.Border = ui.RGBA(0, 0, 0, 0.40)
		tk.BorderStrong = ui.RGBA(0, 0, 0, 0.72)
		tk.InkMuted = ui.Hex("#3f3f46")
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

func kitPrefs(c *ui.Context) ui.Preferences {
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
