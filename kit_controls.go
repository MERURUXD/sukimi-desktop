package main

import (
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// kitButtonVariant 定义全应用统一的按钮层级。
type kitButtonVariant uint8

const (
	btnGlass     kitButtonVariant = iota // 液态玻璃胶囊（默认主交互样式）
	btnPrimary                           // 高对比实底主操作（支持封面取色或单色强调）
	btnSecondary                         // 轻柔半透明填充，适合次要动作与表单内嵌
	btnGhost                             // 透明底，悬停浮现柔光胶囊（工具栏图标、轻动作）
	btnDanger                            // 语义危险操作（确认删除、断开等）
	btnLink                              // 行内文字操作，带克制悬停反馈
)

type kitButtonOpts struct {
	Variant   kitButtonVariant
	Size      kitSize
	Icon      *ui.SVG // 前置图标
	TrailIcon *ui.SVG // 后置图标（如展开箭头）
	On        bool    // 选中/激活态（液态玻璃加选中染灰，Secondary/Ghost 加选中底）
	Loading   bool    // 加载态：显示旋转指示器并自动禁用点击
	Disabled  bool
	Tooltip   string
	Label     string        // 无障碍标签，留空时默认取按钮可见文案
	Text      func() string // 会变化的文案，非 nil 时代替参数里的文案
	Accent    style.Color   // btnPrimary 自定义实底色（如封面取色）；零值取主题强调色
	OnAccent  style.Color   // btnPrimary 自定义文字色；零值取主题反色
}

type (
	kitHoverKey struct{}
	kitPressKey struct{}
	kitCheckKey struct{}
)

func kitButton(text string, opts kitButtonOpts) ui.Element {
	c := ui.Current()
	t := c.Theme()
	tk := kitTokens()
	prefs := kitPrefs()
	off := opts.Disabled || opts.Loading

	h := opts.Size.height()
	r := opts.Size.radius()
	iconSize := float32(14)
	if opts.Size == sizeLG {
		iconSize = 16
	}

	// 光学内边距：有前置图标时左端收紧 2 DIP，有后置图标时右端收紧 2 DIP，避免视觉偏心。
	padL, padR := float32(16), float32(16)
	gap := float32(7)
	switch opts.Size {
	case sizeSM:
		padL, padR, gap = 14, 14, 6
	case sizeLG:
		padL, padR, gap = 20, 20, 8
	}
	if opts.Icon != nil || opts.Loading {
		padL -= 2
	}
	if opts.TrailIcon != nil {
		padR -= 3
	}
	if opts.Variant == btnLink {
		h = 28
		r = 14
		padL, padR, gap = 8, 8, 5
	}

	b := ui.ButtonBase().Style(style.Height(h), style.Padding(0, padR, 0, padL), style.Gap(gap), style.Radius(r),
		style.Align(style.Center), style.NoShrink(true), ui.Animate(&kitColorTransition))
	switch {
	case opts.Label != "":
		b.Label(opts.Label)
	case opts.Text != nil:
		b.Label(opts.Text)
	default:
		b.Label(text)
	}
	if off {
		b.Disabled(true)
	}
	if opts.Tooltip != "" {
		b.Tooltip(opts.Tooltip)
	}

	fg := tk.Ink
	weight := 500
	switch opts.Variant {
	case btnGlass:
		glassButton(b, t, opts.On)
		if opts.Size == sizeSM && opts.Icon == nil && opts.TrailIcon == nil {
			weight = 400
		}
	case btnPrimary:
		weight = 600
		bg := tk.Accent
		fg = tk.InkOnAccent
		if opts.Accent.A > 0 {
			bg = opts.Accent
			if opts.OnAccent.A > 0 {
				fg = opts.OnAccent
			}
		}
		primaryFace(b, tk, prefs.ReduceMotion, bg, r, 0.025)
		b.Style(style.TextColor(fg))
	case btnSecondary:
		bg := tk.SurfaceSubtle
		if opts.On {
			bg = tk.SurfaceSelected
		}
		hover := bg.Mix(tk.SurfaceSelected, 0.65)
		stateFill(b, bg, hover, hover.Mix(tk.SurfacePressed, 0.8))
		b.Style(style.TextColor(fg))
		if tk.HighContrast {
			b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
		}
		pressSqueeze(b, prefs.ReduceMotion, 0.02)
	case btnGhost:
		bg := style.Transparent
		if opts.On {
			bg = tk.SurfaceSelected
		}
		stateFill(b, bg, tk.SurfaceHover, tk.SurfacePressed)
		b.Style(style.TextColor(fg))
		if prefs.HighContrast {
			edge := []style.Attr{style.BorderWidth(1), style.BorderColor(tk.Border)}
			if opts.On {
				b.Style(edge...)
			} else {
				b.Style(style.Hover(edge...))
			}
		}
	case btnDanger:
		weight = 600
		fg = tk.Danger
		bg := tk.DangerWash
		stateFill(b, bg, bg.Mix(tk.Danger, 0.14), bg.Mix(tk.Danger, 0.22))
		b.Style(style.TextColor(fg))
		if tk.HighContrast {
			b.Style(style.BorderWidth(1), style.BorderColor(tk.DangerBorder))
		}
		pressSqueeze(b, prefs.ReduceMotion, 0.02)
	case btnLink:
		weight = 600
		stateFill(b, style.Transparent, tk.SurfaceHover, tk.SurfacePressed)
		b.Style(style.TextColor(fg))
	}

	hovered := ui.NewSignal(false)
	if opts.Icon != nil || opts.TrailIcon != nil {
		b.OnHover(hovered.Set)
	}
	b.Children(func() {
		if opts.Loading {
			spinnerColored(fg).Style(style.Width(iconSize), style.Height(iconSize), style.NoShrink(true))
		} else if opts.Icon != nil {
			op := float32(1)
			if opts.Variant == btnGhost && !opts.On && !off {
				op = 0.78
			}
			animIcon(opts.Icon, iconSize, iconAnimOpts{Hovered: hovered.Get, Color: fg, Opacity: op, Disabled: off})
		}
		var label ui.Element
		switch {
		case opts.Text != nil:
			label = ui.Text(opts.Text)
		case text != "":
			label = ui.Text(text)
		}
		if opts.Text != nil || text != "" {
			label.Style(style.FontSize(fontBody), style.FontWeight(weight), style.TextColor(fg), style.SingleLine(true))
		}
		if opts.TrailIcon != nil {
			animIcon(opts.TrailIcon, 14, iconAnimOpts{Hovered: hovered.Get, Color: fg, Opacity: 0.60, Disabled: off})
		}
	})
	return b
}

// primaryStateColor 让实底按钮悬停、按下时都往画布色靠：黑按钮提亮、白按钮压暗、封面色按钮变淡，
// 任何底色都看得出变化（往黑或往白混在单色强调色上会看不出来）。
func primaryStateColor(bg, canvas s.Color, hover, press float32) s.Color {
	return bg.Mix(canvas, 0.12*hover+0.10*press)
}

// primaryFace 是实底主按钮的整套状态外观：底色随悬停、按下往画布色靠，按下按 squeeze 微缩，浅色主题画顶沿高光。
func primaryFace(b ui.Element, tk uiTokens, reduceMotion bool, bg style.Color, radius, squeeze float32) {
	stateFill(b, bg, primaryStateColor(bg, tk.Canvas, 1, 0), primaryStateColor(bg, tk.Canvas, 1, 1))
	pressSqueeze(b, reduceMotion, squeeze)
	if !tk.Dark {
		b.DrawOver(func(p *ui.Painter, rect ui.Rect) { paintPrimarySheen(p, rect, radius) })
	}
}

// solidFace 让业务里手写的实底按钮（封面色「开始阅读」、面板的「完成」「应用」等）与 kitButton 主按钮反馈一致。
func solidFace(b ui.Element, bg style.Color, radius float32) ui.Element {
	b.Style(ui.Animate(&kitColorTransition))
	primaryFace(b, kitTokens(), kitPrefs().ReduceMotion, bg, radius, 0.025)
	return b
}

// kitIconButton 是圆角对称的图标按钮，支持玻璃、幽灵、次级、实底四种材质，用于工具栏与行内操作。
func kitIconButton(label string, icon *ui.SVG, opts kitButtonOpts) ui.Element {
	c := ui.Current()
	t := c.Theme()
	tk := kitTokens()
	prefs := kitPrefs()
	off := opts.Disabled || opts.Loading

	sz := opts.Size.height()
	if opts.Variant == btnGhost && opts.Size == sizeSM {
		sz = 30
	}
	r := sz / 2
	iconSize := float32(15)
	if sz <= 32 {
		iconSize = 14
	}
	tip := opts.Tooltip
	if tip == "" {
		tip = label
	}
	b := ui.ButtonBase().Label(label).Tooltip(tip).Style(style.Width(sz), style.Height(sz), style.Radius(r),
		style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), ui.Animate(&kitColorTransition))
	if off {
		b.Disabled(true)
	}

	fg := tk.Ink
	switch opts.Variant {
	case btnGlass:
		glassButton(b, t, opts.On)
	case btnPrimary:
		bg := tk.Accent
		fg = tk.InkOnAccent
		if opts.Accent.A > 0 {
			bg = opts.Accent
			if opts.OnAccent.A > 0 {
				fg = opts.OnAccent
			}
		}
		primaryFace(b, tk, prefs.ReduceMotion, bg, r, 0.04)
		b.Style(style.TextColor(fg))
	case btnSecondary:
		bg := tk.SurfaceSubtle
		if opts.On {
			bg = tk.SurfaceSelected
		}
		hover := bg.Mix(tk.SurfaceSelected, 0.6)
		stateFill(b, bg, hover, hover)
		b.Style(style.TextColor(fg))
		if tk.HighContrast {
			b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
		}
	case btnDanger:
		fg = tk.Danger
		bg := tk.DangerWash
		hover := bg.Mix(tk.Danger, 0.16)
		stateFill(b, bg, hover, hover)
		b.Style(style.TextColor(fg))
		if tk.HighContrast {
			b.Style(style.BorderWidth(1), style.BorderColor(tk.DangerBorder))
		}
	default: // btnGhost
		bg := style.Transparent
		if opts.On {
			bg = tk.SurfaceSelected
		}
		stateFill(b, bg, tk.SurfaceHover, tk.SurfacePressed)
		b.Style(style.TextColor(fg))
	}

	hovered := ui.NewSignal(false)
	b.OnHover(hovered.Set)
	b.Children(func() {
		if opts.Loading {
			spinnerColored(fg).Style(style.Width(iconSize), style.Height(iconSize))
			return
		}
		op := float32(1)
		if opts.Variant == btnGhost && !opts.On {
			op = 0.74
			if off {
				op = 0.28
			}
		}
		animIcon(icon, iconSize, iconAnimOpts{Hovered: hovered.Get, Color: fg, Opacity: op, Disabled: off})
	})
	return b
}

// kitInputOpts 配置统一胶囊文本输入框。
type kitInputOpts struct {
	Placeholder string
	Label       string
	Size        kitSize
	Width       float32
	Icon        *ui.SVG
	Unit        string
	Clearable   bool
	Search      bool    // 搜索框：放大镜图标、可清除、Esc 清空，清除按钮用「清除搜索」
	OnClear     func()  // 清除时另做的事（如撤销搜索结果）；留空则只清空文字
	Fill        s.Color // 静止底色；留空用 SurfaceSubtle（侧栏当前分区的搜索框用选中色）
	Invalid     bool
	Disabled    bool
	Password    bool
}

// kitTextInput 是全应用唯一的文本输入框：无描边的填充胶囊（与搜索框同形），悬停加深、聚焦提亮并描边。
// 与 32 高按钮同排（设置行、面板里的「保存」「取消」）用 sizeSM，工具栏搜索与独立字段用默认 36。
// 返回外框与输入元素：外框管尺寸与位置，输入元素管 Bind、OnSubmit、AutoFocus 等行为。
func kitTextInput(value *string, opts kitInputOpts) (row ui.Element, input ui.Element) {
	panic(unported("kit_controls.go:kitTextInput"))
}

// kitRadioRow 是全应用统一的单选行，支持 rowSlide 共享底色滑入与弹簧内点动效。
func kitRadioRow[T comparable](key string, group *T, value T, label, hint string, off bool) ui.Element {
	panic(unported("kit_controls.go:kitRadioRow"))
}

// kitCheckRow 是升级版勾选框行：6 DIP 柔和圆角方框（与 12 DIP 行圆角同心协调）、
// 弹簧勾选缩放入场、平滑悬停/按下柔光底，并保持与 checkRow 一致的调用语义。
func kitCheckRow(key, label, hint string, on, off bool, extra func()) ui.Element {
	panic(unported("kit_controls.go:kitCheckRow"))
}

// stateFill 给按钮挂静息、悬停、按下三档底色。
func stateFill(b ui.Element, idle, hover, press style.Color) {
	b.Style(style.Background(idle), style.Hover(style.Background(hover)), style.Pressed(style.Background(press)))
}

// pressSqueeze 按下微缩。
func pressSqueeze(b ui.Element, reduceMotion bool, by float32) {
	if !reduceMotion {
		b.Style(style.Pressed(style.Scale(1 - by)))
	}
}
