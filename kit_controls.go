package main

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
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
	Label     string  // 无障碍标签，留空时默认取按钮可见文案
	Accent    s.Color // btnPrimary 自定义实底色（如封面取色）；零值取主题强调色
	OnAccent  s.Color // btnPrimary 自定义文字色；零值取主题反色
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

	a11y := opts.Label
	if a11y == "" {
		a11y = text
	}
	// TODO(mygo 1.0): .Height(h) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Radius(r) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := ui.ButtonBase().Label(a11y).Style(s.Height(h), s.Padding(0, padR, 0, padL), s.Gap(gap), s.Radius(r), s.Align(s.Center), s.NoShrink(true)).Disabled(off)
	if opts.Tooltip != "" {
		b.Tooltip(opts.Tooltip)
	}

	hoverTarget, pressTarget := float32(0), float32(0)
	if !off {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if b.Hovered() {
			hoverTarget = 1
		}
		// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
		if b.Pressed() {
			pressTarget = 1
		}
	}
	hover, press := hoverTarget, pressTarget
	if !prefs.ReduceMotion {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		hover = b.Animate(kitHoverKey{}, hoverTarget, 130*time.Millisecond)
		press = b.Animate(kitPressKey{}, pressTarget, 90*time.Millisecond)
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
		primaryFace(b, tk, prefs.ReduceMotion, bg, r, hover, press, 0.025)
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		b.TextColor(fg)
	case btnSecondary:
		bg := tk.SurfaceSubtle
		if opts.On {
			bg = tk.SurfaceSelected
		}
		if hover > 0 {
			bg = bg.Mix(tk.SurfaceSelected, 0.65*hover)
		}
		if press > 0 {
			bg = bg.Mix(tk.SurfacePressed, 0.8*press)
		}
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(bg).TextColor(fg)
		if tk.HighContrast {
			// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
			b.Border(1, tk.Border)
		}
		if !prefs.ReduceMotion && press > 0.004 {
			sc := 1 - 0.02*press
			// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
			// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
			b.TransformOrigin(0.5, 0.5).Scale(sc, sc)
		}
	case btnGhost:
		bg := s.Transparent
		if opts.On {
			bg = tk.SurfaceSelected
		}
		if hover > 0 {
			bg = bg.Mix(tk.SurfaceHover, hover)
		}
		if press > 0 {
			bg = bg.Mix(tk.SurfacePressed, press)
		}
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(bg).TextColor(fg)
		if prefs.HighContrast && (hover > 0.1 || opts.On) {
			// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
			b.Border(1, tk.Border)
		}
	case btnDanger:
		weight = 600
		fg = tk.Danger
		bg := tk.DangerWash
		if hover > 0 {
			bg = bg.Mix(tk.Danger, 0.14*hover)
		}
		if press > 0 {
			bg = bg.Mix(tk.Danger, 0.22*press)
		}
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(bg).TextColor(fg)
		if tk.HighContrast {
			// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
			b.Border(1, tk.DangerBorder)
		}
		if !prefs.ReduceMotion && press > 0.004 {
			sc := 1 - 0.02*press
			b.TransformOrigin(0.5, 0.5).Scale(sc, sc)
		}
	case btnLink:
		weight = 600
		bg := s.Transparent
		if hover > 0 {
			bg = tk.SurfaceHover.Alpha(hover)
		}
		if press > 0 {
			bg = tk.SurfacePressed.Alpha(press)
		}
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(bg).TextColor(fg)
	}

	b.Children(func() {
		if opts.Loading {
			spinnerColored(fg).Size(iconSize, iconSize).Style(s.NoShrink(true))
		} else if opts.Icon != nil {
			op := float32(1)
			if opts.Variant == btnGhost && !opts.On && !off {
				op = 0.78 + 0.22*hover
			}
			// TODO(mygo 1.0): animIcon no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			animIcon(opts.Icon, iconSize, iconAnimOpts{
				Hovered:  b.Hovered(),
				Color:    fg,
				Opacity:  op,
				Disabled: off,
			})
		}
		if text != "" {
			// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(text).Style(s.FontSize(fontBody), s.FontWeight(s.Weight(weight)), s.TextColor(fg), s.SingleLine(true))
		}
		if opts.TrailIcon != nil {
			// TODO(mygo 1.0): animIcon no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			animIcon(opts.TrailIcon, 14, iconAnimOpts{
				Hovered:  b.Hovered(),
				Color:    fg,
				Opacity:  0.60 + 0.25*hover,
				Disabled: off,
			})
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
func primaryFace(b ui.Element, tk uiTokens, reduceMotion bool, bg s.Color, radius, hover, press, squeeze float32) {
	b.Background(primaryStateColor(bg, tk.Canvas, hover, press))
	if !reduceMotion && press > 0.004 {
		sc := 1 - squeeze*press
		b.TransformOrigin(0.5, 0.5).Scale(sc, sc)
	}
	if !tk.Dark {
		b.DrawOver(func(p *ui.Painter, rect ui.Rect) { paintPrimarySheen(p, rect, radius) })
	}
}

// solidFace 让业务里手写的实底按钮（封面色「开始阅读」、面板的「完成」「应用」等）与 kitButton 主按钮反馈一致。
// 须在 Disabled 之后调用：禁用时 Hovered / Pressed 恒为假，只上底色。
func solidFace(b ui.Element, bg s.Color, radius float32) ui.Element {
	reduce := kitPrefs().ReduceMotion
	hover, press := float32(b2i(b.Hovered())), float32(b2i(b.Pressed()))
	if !reduce {
		hover = b.Animate(kitHoverKey{}, hover, 130*time.Millisecond)
		press = b.Animate(kitPressKey{}, press, 90*time.Millisecond)
	}
	primaryFace(b, kitTokens(), reduce, bg, radius, hover, press, 0.025)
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
	// TODO(mygo 1.0): .Radius(r) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := ui.ButtonBase().Label(label).Tooltip(tip).Size(sz, sz).Style(s.Radius(r), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Disabled(off)

	hoverTarget, pressTarget := float32(0), float32(0)
	if !off {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if b.Hovered() {
			hoverTarget = 1
		}
		// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
		if b.Pressed() {
			pressTarget = 1
		}
	}
	hover, press := hoverTarget, pressTarget
	if !prefs.ReduceMotion {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		hover = b.Animate(kitHoverKey{}, hoverTarget, 120*time.Millisecond)
		press = b.Animate(kitPressKey{}, pressTarget, 90*time.Millisecond)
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
		primaryFace(b, tk, prefs.ReduceMotion, bg, r, hover, press, 0.04)
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		b.TextColor(fg)
	case btnSecondary:
		bg := tk.SurfaceSubtle
		if opts.On {
			bg = tk.SurfaceSelected
		}
		if hover > 0 {
			bg = bg.Mix(tk.SurfaceSelected, 0.6*hover)
		}
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(bg).TextColor(fg)
		if tk.HighContrast {
			// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
			b.Border(1, tk.Border)
		}
	case btnDanger:
		fg = tk.Danger
		bg := tk.DangerWash
		if hover > 0 {
			bg = bg.Mix(tk.Danger, 0.16*hover)
		}
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(bg).TextColor(fg)
		if tk.HighContrast {
			// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
			b.Border(1, tk.DangerBorder)
		}
	default: // btnGhost
		bg := s.Transparent
		if opts.On {
			bg = tk.SurfaceSelected
		}
		if hover > 0 {
			bg = bg.Mix(tk.SurfaceHover, hover)
		}
		if press > 0 {
			bg = bg.Mix(tk.SurfacePressed, press)
		}
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(bg).TextColor(fg)
	}

	b.Children(func() {
		if opts.Loading {
			spinnerColored(fg).Size(iconSize, iconSize)
			return
		}
		op := float32(1)
		if opts.Variant == btnGhost && !opts.On {
			if off {
				op = 0.28
			} else {
				op = 0.74 + 0.26*hover
			}
		}
		// TODO(mygo 1.0): animIcon no longer takes a context: give the key to the element it makes with .Key
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		animIcon(icon, iconSize, iconAnimOpts{
			Hovered:  b.Hovered(),
			Color:    fg,
			Opacity:  op,
			Disabled: off,
		})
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
	c := ui.Current()
	tk := kitTokens()
	prefs := kitPrefs()
	m := locales.In(c.Locale())
	h := opts.Size.height()
	r := h / 2
	if opts.Search {
		opts.Icon, opts.Clearable = iconSearch, true
	}
	clearable := opts.Clearable && *value != "" && !opts.Disabled
	// 清除按钮与外框同心：圆角 = 外框圆角 − 右内距
	const clearPad = 6
	padL, padR := float32(14), float32(14)
	if opts.Icon != nil {
		padL = 12
	}
	if clearable {
		padR = clearPad
	}

	// TODO(mygo 1.0): .Height(h) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Radius(r) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	row = ui.Row().Style(s.Height(h), s.Padding(0, padR, 0, padL), s.Gap(8), s.Radius(r), s.Align(s.Center))
	// 不默认 Grow：放在纵向列里会被撑高；横排里要占满由调用方加 Grow(1)
	if opts.Width > 0 {
		row.Width(opts.Width).Shrink(0)
	} else {
		row.MinWidth(0)
	}

	focused := row.FocusWithin()
	bg := tk.SurfaceSubtle
	if opts.Fill.A > 0 {
		bg = opts.Fill
	}
	border := s.Transparent
	if tk.HighContrast {
		border = tk.Border
	}
	// 浅色底上填充色只差一档看不出，悬停另描一圈中灰边
	if !opts.Disabled && !focused && row.Hovered() {
		bg, border = bg.Mix(tk.SurfaceSelected, 0.5), tk.Border
	}
	if focused {
		bg, border = tk.SurfaceElevated, tk.BorderStrong
	}
	if opts.Invalid {
		border = tk.Danger
		if !focused {
			bg = tk.DangerWash
		}
	}
	// 静止也留 1 DIP 透明描边，聚焦描边出现时文字不跳
	row.Background(bg).Border(1, border)
	if !prefs.ReduceMotion {
		row.Transition(kitColorTransition)
	}
	if opts.Disabled {
		row.Style(ui.LiveOpacity(0.48))
	}

	clear := func() {
		*value = ""
		if opts.OnClear != nil {
			opts.OnClear()
		}
	}
	row.Children(func() {
		if opts.Icon != nil {
			op := float32(0.6)
			if focused {
				op = 0.88
			}
			// TODO(mygo 1.0): animIcon no longer takes a context: give the key to the element it makes with .Key
			animIcon(opts.Icon, 14, iconAnimOpts{
				Hovered:  row.Hovered(),
				Active:   focused,
				Color:    tk.Ink,
				Opacity:  op,
				Disabled: opts.Disabled,
			})
		}
		in := ui.TextInput(value).Key("in").Style(s.FontSize(fontBody), s.Grow(1), s.MinWidth(0), s.Padding(0), s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent)).
			Disabled(opts.Disabled)
		if opts.Label != "" {
			in.Label(opts.Label)
		}
		if opts.Placeholder != "" {
			in.Placeholder(opts.Placeholder)
		}
		if opts.Password {
			in.Password()
		}
		if opts.Search && *value != "" {
			in.OnShortcut(0, ui.KeyEscape, clear)
		}
		input = in
		if opts.Unit != "" {
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(opts.Unit).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.FontFeatures("tnum"), s.NoShrink(true))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if clearable {
			d := h - 2*clearPad
			// TODO(mygo 1.0): .Radius(d / 2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			b := ui.ButtonBase().Key("clear").Size(d, d).Style(s.Radius(d/2), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
			if opts.Search {
				b.Label(m.CommonClearSearch()).Tooltip(m.CommonClearSearchShortcut())
			} else {
				b.Label(m.CommonClear())
			}
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if b.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(tk.SurfaceSelected)
			}
			b.Children(func() {
				// TODO(mygo 1.0): animIcon no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				animIcon(iconClose, 10, iconAnimOpts{Hovered: b.Hovered(), Color: tk.InkSecondary})
			})
			b.OnClick(clear)
		}
	})
	return row, input
}

// kitRadioRow 是全应用统一的单选行，支持 rowSlide 共享底色滑入与弹簧内点动效。
func kitRadioRow[T comparable](key string, group *T, value T, label, hint string, off bool) ui.Element {
	tk := kitTokens()
	prefs := kitPrefs()
	on := *group == value
	row := ui.RadioBase(group, value).Key(key).Label(label).Style(s.MinHeight(44), s.Padding(0, rowPadX), s.Gap(12), s.Radius(rowR), s.Align(s.Center)).Disabled(off)
	if hint != "" {
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		row.Padding(8, rowPadX)
	}

	hoverTarget := float32(0)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if !off && !on && row.Hovered() {
		hoverTarget = 1
	}
	hover := hoverTarget
	dotTarget := float32(b2i(on))
	dot := dotTarget
	if !prefs.ReduceMotion {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		hover = row.Animate(kitHoverKey{}, hoverTarget, 120*time.Millisecond)
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.Spring) or animate the element's style with ui.Animate(…)
		dot = row.Spring(kitCheckKey{}, dotTarget, kitSpringSnappy)
	}
	if !on && hover > 0.01 {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(tk.SurfaceHover.Alpha(hover))
	}

	row.Children(func() {
		if on {
			rowSlide(group, tk.SurfaceSubtle, rowR)
		}
		ring := tk.BorderStrong
		if on {
			ring = tk.Ink
		}
		// TODO(mygo 1.0): .Border(ring) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Size(18, 18).Style(s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1.5), s.BorderColor(ring), s.NoShrink(true)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if dot > 0.02 {
				// TODO(mygo 1.0): .Background(tk.Ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				d := ui.Box().Size(8, 8).Style(s.Radius(4), s.Background(tk.Ink))
				if dot < 0.995 {
					// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
					// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
					d.TransformOrigin(0.5, 0.5).Scale(dot, dot).Style(ui.LiveOpacity(min(dot*1.4, 1)))
				}
			}
		})
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			weight := 500
			if on {
				weight = 600
			}
			ui.Text(label).Style(s.FontSize(fontBody), s.FontWeight(s.Weight(weight)), s.SingleLine(true))
			if hint != "" {
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(hint).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
			}
		})
	})
	return row
}

// kitCheckRow 是升级版勾选框行：6 DIP 柔和圆角方框（与 12 DIP 行圆角同心协调）、
// 弹簧勾选缩放入场、平滑悬停/按下柔光底，并保持与 checkRow 一致的调用语义。
func kitCheckRow(key, label, hint string, on, off bool, extra func()) ui.Element {
	tk := kitTokens()
	prefs := kitPrefs()
	v := on
	// TODO(mygo 1.0): ui.CheckboxBase takes a signal in 1.0, not a pointer: keep v in a *ui.Signal and pass it
	row := ui.CheckboxBase(&v).Key(key).Label(label).Style(s.MinHeight(44), s.Padding(0, rowPadX), s.Gap(12), s.Radius(rowR), s.Align(s.Center)).Disabled(off)
	if hint != "" {
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		row.Padding(8, rowPadX)
	}

	hoverTarget, pressTarget := float32(0), float32(0)
	if !off {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if row.Hovered() {
			hoverTarget = 1
		}
		// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
		if row.Pressed() {
			pressTarget = 1
		}
	}
	hover, press := hoverTarget, pressTarget
	checkTarget := float32(b2i(on))
	check := checkTarget
	if !prefs.ReduceMotion {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		hover = row.Animate(kitHoverKey{}, hoverTarget, 120*time.Millisecond)
		press = row.Animate(kitPressKey{}, pressTarget, 90*time.Millisecond)
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.Spring) or animate the element's style with ui.Animate(…)
		check = row.Spring(kitCheckKey{}, checkTarget, kitSpringSnappy)
	}
	if press > 0.01 {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(tk.SurfacePressed.Alpha(press))
	} else if hover > 0.01 {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(tk.SurfaceHover.Alpha(hover))
	}

	return row.Children(func() {
		box := ui.Box().Size(20, 20).Style(s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if check > 0.02 {
			fillA := min(max(check, 0), 1)
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			box.Background(tk.Accent.Alpha(fillA)).TextColor(tk.InkOnAccent)
			if fillA < 0.98 {
				// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
				box.Border(1.5, tk.BorderStrong.Mix(tk.Accent, fillA))
			}
			box.Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.InkOnAccent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ic := ui.Icon(iconCheck).Size(12, 12).Style(s.TextColor(tk.InkOnAccent))
				if check < 0.995 {
					sc := 0.65 + 0.35*min(max(check, 0), 1.08)
					// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
					// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
					ic.TransformOrigin(0.5, 0.5).Scale(sc, sc).Style(ui.LiveOpacity(fillA))
				}
			})
		} else {
			border := tk.BorderStrong
			if hover > 0 {
				border = border.Mix(tk.Ink, 0.35*hover)
			}
			// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
			box.Border(1.5, border)
		}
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
