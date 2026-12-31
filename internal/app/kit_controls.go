package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// kitButtonVariant defines the button hierarchy shared across the app.
type kitButtonVariant uint8

const (
	btnGlass     kitButtonVariant = iota // Liquid Glass capsule for the default main interaction.
	btnPrimary                           // High-contrast solid primary action, with cover-derived or accent color.
	btnSecondary                         // Soft translucent fill for secondary or embedded form actions.
	btnGhost                             // Transparent until hover, for toolbar icons and light actions.
	btnDanger                            // Destructive action, such as delete or disconnect.
	btnLink                              // Inline text action with restrained hover feedback.
)

type kitButtonOpts struct {
	Variant    kitButtonVariant
	Size       kitSize
	Icon       *ui.SVG // Leading icon.
	TrailIcon  *ui.SVG // Trailing icon, such as an expand arrow.
	Lead       func()  // Draws the leading slot, 14 DIP square, in place of Icon; for one that changes without a rebuild.
	On         bool    // Active state tints glass and adds a selected fill to Secondary or Ghost.
	Toggle     bool    // Expose RoleToggleButton and Checked(On) for toggle controls; keep RoleButton for plain actions.
	Loading    bool    // Loading displays a spinner and disables clicks.
	Disabled   bool
	DisabledFn func() bool
	Tooltip    string
	Label      string        // Accessible label; defaults to the visible text.
	Text       func() string // Dynamic text replaces the supplied label when present.
	Accent     style.Color   // Custom Primary fill, such as a cover color; zero uses the theme accent.
	OnAccent   style.Color   // Custom Primary ink; zero uses the theme's inverse text color.
	Ink        style.Color   // Label and icon ink; zero follows the variant.
	Weight     int           // Label weight; zero follows the variant.
	QuietOff   bool          // A disabled Primary drops its solid fill instead of fading it into a gray block.
	Shrink     bool          // Allow shrinking and visual truncation while retaining the full accessible label. Default width follows the text.
	Pop        *popSource    // Receives the foreground while the popover hides the button.
}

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

	// Reduce the inset on an icon's side by 2 DIP to keep the contents optically centered.
	padL, padR := float32(16), float32(16)
	gap := float32(7)
	switch opts.Size {
	case sizeSM:
		padL, padR, gap = 14, 14, 6
	case sizeLG:
		padL, padR, gap = 20, 20, 8
	}
	if opts.Icon != nil || opts.Lead != nil || opts.Loading {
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

	row := style.Of(style.Height(h), style.Padding(0, padR, 0, padL), style.Gap(gap), style.Align(style.Center))
	b := ui.ButtonBase().Style(row, style.Radius(r), style.NoShrink(!opts.Shrink), ui.Animate(&kitColorTransition))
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
	if opts.Toggle {
		b.Role(ui.RoleToggleButton).Checked(opts.On)
	}
	if opts.Loading {
		b.Busy(true)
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

	if opts.Ink.A > 0 {
		fg = opts.Ink
	}
	if opts.Weight > 0 {
		weight = opts.Weight
	}
	if opts.QuietOff {
		b.Style(style.Disabled(style.Background(tk.SurfaceSubtle)))
	}

	hovered := ui.NewSignal(false)
	if opts.Icon != nil || opts.TrailIcon != nil {
		b.OnHover(hovered.Set)
	}
	content := func(hover func() bool) {
		if opts.Loading {
			spinnerColored(fg).Style(style.Width(iconSize), style.Height(iconSize), style.NoShrink(true))
		} else if opts.Lead != nil {
			opts.Lead()
		} else if opts.Icon != nil {
			op := float32(1)
			if opts.Variant == btnGhost && !opts.On && !off {
				op = 0.78
			}
			animIcon(opts.Icon, iconSize, iconAnimOpts{Hovered: hover, Color: fg, Opacity: op, Disabled: off || hover == nil})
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
			if opts.QuietOff {
				label.Style(style.TextColor(func() style.Color {
					if off || opts.DisabledFn != nil && opts.DisabledFn() {
						return tk.Ink
					}
					return fg
				}))
			}
			if opts.Shrink {
				label.Style(style.MinWidth(0), style.Shrink(1))
			}
		}
		if opts.TrailIcon != nil {
			animIcon(opts.TrailIcon, 14, iconAnimOpts{Hovered: hover, Color: fg, Opacity: 0.60, Disabled: off || hover == nil})
		}
	}
	b.Children(func() { content(hovered.Get) })
	if src := opts.Pop; src != nil {
		src.glyph = func() {
			ui.Row().Style(row, style.Width(glyphWidth(b))).Children(func() { content(nil) })
		}
	}
	return b
}

// primaryStateColor blends solid fills toward the canvas on hover and press: black lightens, white darkens, and cover colors soften.
// A fixed black or white blend could make the interaction invisible on the corresponding monochrome accent.
func primaryStateColor(bg, canvas s.Color, hover, press float32) s.Color {
	return bg.Mix(canvas, 0.12*hover+0.10*press)
}

// primaryFace supplies canvas blending, press squeeze, and a top-edge highlight in light mode for solid primary buttons.
// Resolve palette tokens against the current theme before Mix; their stored RGB would otherwise produce black hover and press fills.
// A theme change rebuilds the view, keeping this resolved fill in sync.
func primaryFace(b ui.Element, tk uiTokens, reduceMotion bool, bg style.Color, radius, squeeze float32) {
	solid := ui.Untrack(ui.Current().Theme).Resolve(bg)
	stateFill(b, bg, primaryStateColor(solid, tk.Canvas, 1, 0), primaryStateColor(solid, tk.Canvas, 1, 1))
	pressSqueeze(b, reduceMotion, squeeze)
	if !tk.Dark {
		b.DrawOver(func(p *ui.Painter, rect ui.Rect) { paintPrimarySheen(p, rect, radius) })
	}
}

// solidFace gives custom solid buttons, such as cover-tinted Start Reading or panel completion actions, the kitButton primary feedback.
func solidFace(b ui.Element, bg style.Color, radius float32) ui.Element {
	b.Style(ui.Animate(&kitColorTransition))
	primaryFace(b, kitTokens(), kitPrefs().ReduceMotion, bg, radius, 0.025)
	return b
}

// kitIconButton is a symmetric rounded icon button for toolbars and inline actions, with glass, ghost, secondary, and solid variants.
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
	if opts.Toggle {
		b.Role(ui.RoleToggleButton).Checked(opts.On)
	}
	if opts.Loading {
		b.Busy(true)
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
		if tk.HighContrast {
			// Reserve a 1 DIP border in idle state and only swap its color on hover to avoid toolbar layout shift.
			b.Style(style.BorderWidth(1), style.BorderColor(style.Transparent))
			if opts.On {
				b.Style(style.BorderColor(tk.Border))
			} else {
				b.Style(style.Hover(style.BorderColor(tk.Border)))
			}
		}
	}

	hovered := ui.NewSignal(false)
	b.OnHover(hovered.Set)
	content := func(hover func() bool) {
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
		animIcon(icon, iconSize, iconAnimOpts{Hovered: hover, Color: fg, Opacity: op, Disabled: off || hover == nil})
	}
	b.Children(func() { content(hovered.Get) })
	if src := opts.Pop; src != nil {
		src.glyph = func() { content(nil) }
	}
	return b
}

// quietButton is the filled secondary action of a card or a sheet: cancel, close, retry, add.
func quietButton(label string, size kitSize) ui.Element {
	return kitButton(label, kitButtonOpts{Variant: btnSecondary, Size: size})
}

// textButton is a low-priority action of a card or a sheet, such as refresh or undo. It has no fill until hovered.
func textButton(label string, o kitButtonOpts) ui.Element {
	o.Variant, o.Weight = btnLink, 500
	b := kitButton(label, o)
	pressSqueeze(b, kitPrefs().ReduceMotion, 0.02)
	if tk := kitTokens(); tk.HighContrast {
		b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
	}
	return b
}

// kitInputOpts configures the shared capsule text input.
type kitInputOpts struct {
	Placeholder string
	Label       string
	Size        kitSize
	Width       float32
	Icon        *ui.SVG
	Unit        string
	Clearable   bool
	Search      bool    // Search mode adds a magnifier, clear action, Escape to clear, and an accessible clear-search label.
	OnClear     func()  // Optional side effect on clear, such as resetting search results; otherwise only clear the text.
	Fill        s.Color // Resting fill defaults to SurfaceSubtle. Sidebar search can use the section's selected color.
	FillFn      func() s.Color
	Invalid     bool
	InvalidFn   func() bool
	Disabled    bool
	DisabledFn  func() bool
	Password    bool
	Bare        bool   // No surface or glyph: searchReveal draws them around the input.
	OnEscape    func() // Runs on Escape when not consumed by Search clearing.
}

// kitTextInput is the shared borderless capsule input: darken the fill on hover and brighten and outline it on focus.
// Use sizeSM beside 32-DIP form and panel buttons; toolbar search and standalone inputs use the default 36-DIP height.
// Returns the outer frame for layout and the input for Ref, OnSubmit, AutoFocus, and similar behavior.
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
	if opts.Bare {
		opts.Icon, padL = nil, ctrlH-2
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

	if !opts.Bare {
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
		if opts.Search || opts.OnEscape != nil {
			in.OnKey(func(e ui.KeyEvent) bool {
				if e.Mods != 0 || e.Key != ui.KeyEscape {
					return false
				}
				if in.Composing() {
					// Desktop IME backends filter Escape before KeyPressed reaches ui;
					// if a KeyPressed still arrives while composing, consume it here so
					// it does not clear drafts or leak to overlay/global Escape handlers.
					return true
				}
				if opts.Search && sig.Peek() != "" {
					clear()
					return true
				}
				if opts.OnEscape != nil {
					opts.OnEscape()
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
			if opts.Bare {
				b.KeepFocus() // Losing the focus would close the field around it.
			}
			if opts.Search {
				b.Label(m.CommonClearSearch()).Tooltip(m.CommonClearSearchShortcut())
			} else {
				b.Label(m.CommonClear())
			}
			b.Children(func() {
				animIcon(iconClear, 10, iconAnimOpts{Hovered: clearHov.Get, Color: tk.InkSecondary})
			})
			b.OnClick(clear)
		})
	})
	return row, input
}

// kitRadioRow uses the shared rowSlide selection fill and a spring-animated dot.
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

// kitCheckRow uses a 6-DIP checkbox radius concentric with the 12-DIP row corners,
// with a spring checkmark and soft hover and press fills.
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

// stateFill sets resting, hover, and pressed button fills.
func stateFill(b ui.Element, idle, hover, press style.Color) {
	b.Style(style.Background(idle), style.Hover(style.Background(hover)), style.Pressed(style.Background(press)))
}

// pressSqueeze applies a small scale reduction while pressed.
func pressSqueeze(b ui.Element, reduceMotion bool, by float32) {
	if !reduceMotion {
		b.Style(style.Pressed(style.Scale(1 - by)))
	}
}
