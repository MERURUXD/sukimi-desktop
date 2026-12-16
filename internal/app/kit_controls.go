package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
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
	Variant    kitButtonVariant
	Size       kitSize
	Icon       *ui.SVG // 前置图标
	TrailIcon  *ui.SVG // 后置图标（如展开箭头）
	On         bool    // 选中/激活态（液态玻璃加选中染灰，Secondary/Ghost 加选中底）
	Loading    bool    // 加载态：显示旋转指示器并自动禁用点击
	Disabled   bool
	DisabledFn func() bool
	GlassInk   bool // 控件位于玻璃上、本身不是玻璃材质时，前景色仍跟随玻璃局部背景
	Tooltip    string
	Label      string        // 无障碍标签，留空时默认取按钮可见文案
	Text       func() string // 会变化的文案，非 nil 时代替参数里的文案
	Accent     style.Color   // btnPrimary 自定义实底色（如封面取色）；零值取主题强调色
	OnAccent   style.Color   // btnPrimary 自定义文字色；零值取主题反色
	Shrink     bool          // 放不下时跟着收窄、文字截断（读屏标签仍是全称）；默认按文字定宽
}

type (
	kitHoverKey struct{}
	kitPressKey struct{}
	kitCheckKey struct{}
)

func kitButton(text string, opts kitButtonOpts) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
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
		style.Align(style.Center), style.NoShrink(!opts.Shrink), ui.Animate(&kitColorTransition))
	switch {
	case opts.Label != "":
		b.Label(opts.Label)
	case opts.Text != nil:
		b.Label(opts.Text)
	default:
		b.Label(text)
	}
	switch {
	case opts.DisabledFn != nil:
		b.Disabled(opts.DisabledFn)
	case off:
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
	glassInk := opts.Variant == btnGlass || opts.GlassInk
	b.Children(func() {
		if opts.Loading {
			spinnerColored(fg).Style(style.Width(iconSize), style.Height(iconSize), style.NoShrink(true))
		} else if opts.Icon != nil {
			op := float32(1)
			if opts.Variant == btnGhost && !opts.On && !off {
				op = 0.78
			}
			controlGlyph(glassInk, opts.Icon, iconSize, iconAnimOpts{Hovered: hovered.Get, Color: fg, Opacity: op, Disabled: off})
		}
		var label ui.Element
		switch {
		case opts.Text != nil:
			label = ui.Text(opts.Text)
		case text != "":
			label = ui.Text(text)
		}
		if opts.Text != nil || text != "" {
			if glassInk {
				applyGlassInk(label)
			}
			label.Style(style.FontSize(fontBody), style.FontWeight(weight), style.TextColor(fg), style.SingleLine(true))
			if opts.Shrink {
				label.Style(style.MinWidth(0), style.Shrink(1))
			}
		}
		if opts.TrailIcon != nil {
			controlGlyph(glassInk, opts.TrailIcon, 14, iconAnimOpts{Hovered: hovered.Get, Color: fg, Opacity: 0.60, Disabled: off})
		}
	})
	return b
}

func controlGlyph(onGlass bool, icon *ui.SVG, size float32, opts iconAnimOpts) ui.Element {
	if onGlass {
		return glassGlyph(icon, size, opts)
	}
	return animIcon(icon, size, opts)
}

// primaryStateColor 让实底按钮悬停、按下时都往画布色靠：黑按钮提亮、白按钮压暗、封面色按钮变淡，
// 任何底色都看得出变化（往黑或往白混在单色强调色上会看不出来）。
func primaryStateColor(bg, canvas s.Color, hover, press float32) s.Color {
	return bg.Mix(canvas, 0.12*hover+0.10*press)
}

// primaryFace 是实底主按钮的整套状态外观：底色随悬停、按下往画布色靠，按下按 squeeze 微缩，浅色主题画顶沿高光。
// bg 可以是 style.Palette 里的颜色：那是主题令牌，Mix 会把它当黑色混，悬停、按下就成了一块黑，
// 所以先按当前主题解析成实色再算（主题变了整棵树会重建，与 tk 一样跟得上）。
func primaryFace(b ui.Element, tk uiTokens, reduceMotion bool, bg style.Color, radius, squeeze float32) {
	solid := ui.Untrack(ui.Current().Theme).Resolve(bg)
	stateFill(b, bg, primaryStateColor(solid, tk.Canvas, 1, 0), primaryStateColor(solid, tk.Canvas, 1, 1))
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
	t := ui.Untrack(c.Theme)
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
	switch {
	case opts.DisabledFn != nil:
		b.Disabled(opts.DisabledFn)
	case off:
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
		controlGlyph(opts.Variant == btnGlass || opts.GlassInk, icon, iconSize, iconAnimOpts{Hovered: hovered.Get, Color: fg, Opacity: op, Disabled: off})
	})
	return b
}

// glassIconButton 是浮层标题行里的独立图标操作；动效、玻璃自适应墨色和命中范围一起收敛在这里。
func glassIconButton(key, label string, icon *ui.SVG, size, iconSize float32) ui.Element {
	c := ui.Current()
	b := glassButton(ui.ButtonBase().Key(key).Label(label).Tooltip(label).Style(
		style.Width(size), style.Height(size), style.Radius(size/2),
		style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
	), ui.Untrack(c.Theme), false)
	hovered := ui.NewSignal(false)
	b.OnHover(hovered.Set)
	b.Children(func() {
		glassGlyph(icon, iconSize, iconAnimOpts{Hovered: hovered.Get})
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
	FillFn      func() s.Color
	Invalid     bool
	InvalidFn   func() bool
	Disabled    bool
	DisabledFn  func() bool
	Password    bool
}

// kitTextInput 是全应用唯一的文本输入框：无描边的填充胶囊（与搜索框同形），悬停加深、聚焦提亮并描边。
// 与 32 高按钮同排（设置行、面板里的「保存」「取消」）用 sizeSM，工具栏搜索与独立字段用默认 36。
// 返回外框与输入元素：外框管尺寸与位置，输入元素管 Ref、OnSubmit、AutoFocus 等行为。
func kitTextInput(value *string, opts kitInputOpts) (row ui.Element, input *ui.TextInputElement) {
	c := ui.Current()
	tk := kitTokens()
	prefs := kitPrefs()
	m := locales.In(c.Locale())
	h := opts.Size.height()
	r := h / 2
	if opts.Search {
		opts.Icon, opts.Clearable = iconSearch, true
	}
	sig := bridge(value)
	isDisabled := func() bool {
		if opts.DisabledFn != nil {
			return opts.DisabledFn()
		}
		return opts.Disabled
	}
	isInvalid := func() bool {
		if opts.InvalidFn != nil {
			return opts.InvalidFn()
		}
		return opts.Invalid
	}
	clearable := func() bool { return opts.Clearable && sig.Get() != "" && !isDisabled() }

	const clearPad = 6
	padL := float32(14)
	if opts.Icon != nil {
		padL = 12
	}

	rowHovered := ui.NewSignal(false)
	row = ui.Row().Style(
		s.Height(h), s.Gap(8), s.Radius(r), s.Align(s.Center),
		s.PaddingTop(0), s.PaddingBottom(0), s.PaddingLeft(padL),
		s.PaddingRight(func() float32 {
			if clearable() {
				return clearPad
			}
			return 14
		}),
	)
	row.OnHover(rowHovered.Set)
	if opts.Width > 0 {
		row.Style(s.Width(opts.Width), s.NoShrink(true))
	} else {
		row.Style(s.MinWidth(0))
	}

	row.Style(s.Dynamic(func() s.Attr {
		focused := row.FocusWithin()
		disabled := isDisabled()
		invalid := isInvalid()
		bg := tk.SurfaceSubtle
		if opts.FillFn != nil {
			if f := opts.FillFn(); f.A > 0 {
				bg = f
			}
		} else if opts.Fill.A > 0 {
			bg = opts.Fill
		}
		border := s.Transparent
		if tk.HighContrast {
			border = tk.Border
		}
		if !disabled && !focused && rowHovered.Get() {
			bg, border = bg.Mix(tk.SurfaceSelected, 0.5), tk.Border
		}
		if focused {
			bg, border = tk.SurfaceElevated, tk.BorderStrong
		}
		if invalid {
			border = tk.Danger
			if !focused {
				bg = tk.DangerWash
			}
		}
		op := float32(1)
		if disabled {
			op = 0.48
		}
		return s.Of(s.Background(bg), s.BorderWidth(1), s.BorderColor(border), s.Opacity(op))
	}))
	if !prefs.ReduceMotion {
		row.Style(ui.Animate(&kitColorTransition))
	}

	clear := act(func() {
		*value = ""
		sig.Set("")
		if opts.OnClear != nil {
			opts.OnClear()
		}
	})
	row.Children(func() {
		if opts.Icon != nil {
			animIcon(opts.Icon, 14, iconAnimOpts{
				Hovered:  rowHovered.Get,
				Active:   row.FocusWithin,
				Color:    tk.Ink,
				Opacity:  0.72,
				Disabled: opts.Disabled,
			})
		}
		in := ui.TextInput(sig)
		blockBrowseBar(in.Focused)
		if opts.Placeholder != "" {
			in.Placeholder(opts.Placeholder)
		}
		if opts.Password {
			in.Password(true)
		}
		in.Key("in")
		if opts.Label != "" {
			in.Label(opts.Label)
		}
		in.Disabled(isDisabled)
		in.Style(s.FontSize(fontBody), s.Grow(1), s.MinWidth(0), s.Padding(0), s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent))
		if opts.Search {
			in.OnKey(func(e ui.KeyEvent) bool {
				if e.Mods == 0 && e.Key == ui.KeyEscape && sig.Peek() != "" {
					clear()
					return true
				}
				return false
			})
		}
		input = in
		if opts.Unit != "" {
			ui.Text(opts.Unit).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.FontFeatures("tnum"), s.NoShrink(true))
		}
		ui.Show(clearable, func() {
			d := h - 2*clearPad
			clearHov := ui.NewSignal(false)
			b := ui.ButtonBase().Key("clear").Style(s.Width(d), s.Height(d), s.Radius(d/2), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Hover(s.Background(tk.SurfaceSelected)))
			b.OnHover(clearHov.Set)
			if opts.Search {
				b.Label(m.CommonClearSearch()).Tooltip(m.CommonClearSearchShortcut())
			} else {
				b.Label(m.CommonClear())
			}
			b.Children(func() {
				animIcon(iconClose, 10, iconAnimOpts{Hovered: clearHov.Get, Color: tk.InkSecondary})
			})
			b.OnClick(clear)
		})
	})
	return row, input
}

// kitRadioRow 是全应用统一的单选行，支持 rowSlide 共享底色滑入与弹簧内点动效。
func kitRadioRow[T comparable](key string, group *T, value T, label, hint string, off bool) ui.Element {
	tk := kitTokens()
	prefs := kitPrefs()
	sig := bridge(group)
	on := func() bool { return sig.Get() == value }
	padY := float32(0)
	if hint != "" {
		padY = 8
	}
	row := ui.RadioBase(sig, value).Key(key).Label(label).Disabled(off).Style(
		s.MinHeight(44), s.Padding(padY, rowPadX), s.Gap(12), s.Radius(rowR), s.Align(s.Center),
		s.Hover(s.Background(tk.SurfaceHover)),
		s.Checked(s.Background(s.Transparent)),
		ui.Animate(&kitColorTransition),
	)
	dot := ui.NewAnimated(float32(b2i(ui.Untrack(on))), ui.Animation{Spring: kitSpringSnappy})
	ui.Watch(on, func(v, _ bool) {
		target := float32(b2i(v))
		if prefs.ReduceMotion {
			dot.Jump(target)
		} else {
			dot.Set(target)
		}
	})

	row.Children(func() {
		ui.Show(on, func() {
			rowSlide(group, tk.SurfaceSubtle, rowR)
		})
		ui.Box().Style(s.Width(18), s.Height(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1.5), s.NoShrink(true),
			s.BorderColor(func() s.Color {
				if on() {
					return tk.Ink
				}
				return tk.BorderStrong
			})).Children(func() {
			ui.Box().Style(
				s.Width(8), s.Height(8), s.Radius(4), s.Background(tk.Ink),
				s.Scale(func() float32 { return max(dot.Get(), 0) }),
				s.Opacity(func() float32 { return min(max(dot.Get()*1.4, 0), 1) }),
			)
		})
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(label).Style(s.FontSize(fontBody), s.SingleLine(true), s.Dynamic(func() s.Attr {
				if on() {
					return s.FontWeight(600)
				}
				return s.FontWeight(500)
			}))
			if hint != "" {
				ui.Text(hint).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
			}
		})
	})
	return row
}

// kitCheckRow 是升级版勾选框行：6 DIP 柔和圆角方框（与 12 DIP 行圆角同心协调）、
// 弹簧勾选缩放入场、平滑悬停/按下柔光底。
func kitCheckRow(key, label, hint string, on, off func() bool, onToggle func(), extra func()) ui.Element {
	tk := kitTokens()
	prefs := kitPrefs()
	if off == nil {
		off = func() bool { return false }
	}
	sig := ui.NewSignal(ui.Untrack(on))
	ui.Watch(on, func(v, _ bool) { sig.Set(v) })
	padY := float32(0)
	if hint != "" {
		padY = 8
	}
	rowHov := ui.NewSignal(false)
	row := ui.CheckboxBase(sig).Key(key).Label(label).Disabled(off).Style(
		s.MinHeight(44), s.Padding(padY, rowPadX), s.Gap(12), s.Radius(rowR), s.Align(s.Center),
		ui.Animate(&kitColorTransition),
	)
	stateFill(row, s.Transparent, tk.SurfaceHover, tk.SurfacePressed)
	row.OnHover(rowHov.Set)
	if onToggle != nil {
		row.OnClick(act(func() {
			if !ui.Untrack(off) {
				onToggle()
			}
		}))
	}

	check := ui.NewAnimated(float32(b2i(ui.Untrack(on))), ui.Animation{Spring: kitSpringSnappy})
	ui.Watch(on, func(v, _ bool) {
		target := float32(b2i(v))
		if prefs.ReduceMotion {
			check.Jump(target)
		} else {
			check.Set(target)
		}
	})

	return row.Children(func() {
		ui.Box().Style(s.Width(20), s.Height(20), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Dynamic(func() s.Attr {
			c := check.Get()
			if c > 0.02 {
				fillA := min(max(c, 0), 1)
				if fillA < 0.98 {
					return s.Of(s.Background(tk.Accent.Alpha(fillA)), s.TextColor(tk.InkOnAccent), s.BorderWidth(1.5), s.BorderColor(tk.BorderStrong.Mix(tk.Accent, fillA)))
				}
				return s.Of(s.Background(tk.Accent.Alpha(fillA)), s.TextColor(tk.InkOnAccent), s.BorderWidth(0))
			}
			border := tk.BorderStrong
			if rowHov.Get() && !off() {
				border = border.Mix(tk.Ink, 0.35)
			}
			return s.Of(s.Background(s.Transparent), s.BorderWidth(1.5), s.BorderColor(border))
		})).Children(func() {
			ui.Icon(iconCheck).Style(
				s.Width(12), s.Height(12), s.TextColor(tk.InkOnAccent),
				s.Scale(func() float32 {
					c := check.Get()
					if c <= 0.02 {
						return 0
					}
					return 0.65 + 0.35*min(max(c, 0), 1.08)
				}),
				s.Opacity(func() float32 {
					c := check.Get()
					if c <= 0.02 {
						return 0
					}
					return min(max(c, 0), 1)
				}),
			)
		})
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(label).Style(s.FontSize(fontBody), s.FontWeight(500))
			if hint != "" {
				settingHint(hint)
			}
		})
		if extra != nil {
			extra()
		}
	})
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
