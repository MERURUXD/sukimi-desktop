package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// kitTone 表示徽章、状态点与反馈条的语义色阶。
type kitTone uint8

const (
	toneNeutral kitTone = iota
	toneAccent
	toneSuccess
	toneWarning
	toneDanger
	toneGlass
)

// kitBadge 渲染紧凑的语义胶囊徽章（用于计数、状态标签、版本标识等）。
func kitBadge(text string, tone kitTone) ui.Element {
	tk := kitTokens()
	box := ui.Box().Style(s.Height(22), s.Padding(0, 8), s.Radius(11), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
	fg := tk.InkSecondary
	switch tone {
	case toneAccent:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		box.Background(tk.Accent)
		fg = tk.InkOnAccent
	case toneSuccess:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		box.Background(tk.SuccessWash)
		fg = tk.Success
	case toneWarning:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		box.Background(tk.WarningWash)
		fg = tk.Warning
	case toneDanger:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		box.Background(tk.DangerWash)
		fg = tk.Danger
	case toneGlass:
		// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
		box.Material(liquid{}).Border(1, s.Transparent)
		fg = tk.Ink
	default:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		box.Background(tk.SurfaceSubtle)
		if tk.HighContrast {
			// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
			box.Border(1, tk.Border)
		}
	}
	return box.Children(func() {
		// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(text).Style(s.FontSize(fontSmall), s.FontWeight(600), s.TextColor(fg), s.FontFeatures("tnum"), s.SingleLine(true))
	})
}

// kitStatusDot 渲染状态圆点与可选说明文字（如在线/离线/同步中）。
func kitStatusDot(label string, tone kitTone) ui.Element {
	tk := kitTokens()
	col := tk.InkMuted
	switch tone {
	case toneSuccess:
		col = tk.Success
	case toneWarning:
		col = tk.Warning
	case toneDanger:
		col = tk.Danger
	case toneAccent:
		col = tk.Ink
	}
	return ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		// TODO(mygo 1.0): .Background(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Size(7, 7).Style(s.Radius(3.5), s.Background(col), s.NoShrink(true))
		if label != "" {
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.SingleLine(true))
		}
	})
}

// kitKeycap 渲染快捷键键帽：8 DIP 柔和圆角 + 1 DIP 光学细边，区别于普通胶囊徽章。
func kitKeycap(label string) ui.Element {
	tk := kitTokens()
	// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(tk.Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Box().Style(s.Height(24), s.MinWidth(24), s.Padding(0, 8), s.Radius(radiusSM), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Background(tk.SurfaceSubtle), s.BorderWidth(1), s.BorderColor(tk.Hairline)).
		Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.Ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(s.FontSize(fontSmall), s.FontWeight(500), s.TextColor(tk.Ink), s.FontFeatures("tnum"), s.SingleLine(true))
		})
}

type kitCardKind uint8

const (
	cardSurface kitCardKind = iota // 一级实底卡片 + 光学细边
	cardGlass                      // 液态玻璃浮板
	cardSubtle                     // 轻透中性底卡片（适合嵌在卡片或流光底上）
)

type kitCardOpts struct {
	Kind    kitCardKind
	Radius  float32
	Padding float32
	Gap     float32
}

// kitCard 是统一的内容容器卡片，提供一致的圆角、内边距与表面层次。
// 同首页模块卡片，只靠比底色亮一档与留白和周围分开，不描边（高对比度除外）。
func kitCard(opts kitCardOpts, body func()) ui.Element {
	tk := kitTokens()
	rad := opts.Radius
	if rad <= 0 {
		rad = radiusLG
	}
	pad := opts.Padding
	if pad <= 0 {
		pad = space5
	}
	gap := opts.Gap
	if gap <= 0 {
		gap = space3
	}
	// TODO(mygo 1.0): .Padding(pad) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Gap(gap) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Radius(rad) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	col := ui.Column().Style(s.Padding(pad), s.Gap(gap), s.Radius(rad))
	switch opts.Kind {
	case cardGlass:
		navGlass(col)
	case cardSubtle:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		col.Background(tk.SurfaceSubtle)
	default:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		col.Background(tk.Surface)
	}
	if opts.Kind != cardGlass && tk.HighContrast {
		// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
		col.Border(1, tk.Border)
	}
	return col.Children(body)
}

type kitProgressKey struct{}

// kitProgressBar 渲染进度条：value ∈ [0,1] 为确定进度（带平滑弹簧过渡），value < 0 为 GPU 扫光不确定进度。
func kitProgressBar(value float32, height float32) ui.Element {
	tk := kitTokens()
	prefs := kitPrefs()
	if height <= 0 {
		height = 6
	}
	r := height / 2
	bar := ui.Box().Style(s.Height(height), s.Radius(r), s.Grow(1), s.MinWidth(40))
	if value < 0 {
		phase := float32(0.5)
		if !prefs.ReduceMotion {
			// TODO(mygo 1.0): animations keyed on an element are gone: ui.Loop(period, ease), made once (see docs/ui/migration.md#animation)
			phase = bar.Loop(kitProgressKey{}, 1400*time.Millisecond, ui.Linear)
		}
		bar.Draw(func(p *ui.Painter, rect ui.Rect) {
			paintShimmer(p, rect, r, phase, tk.Dark, prefs.ReduceMotion)
		})
		return bar
	}
	target := min(max(value, 0), 1)
	cur := target
	if !prefs.ReduceMotion {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.Spring) or animate the element's style with ui.Animate(…)
		cur = bar.Spring(kitProgressKey{}, target, kitSpringFluid)
		cur = min(max(cur, 0), 1)
	}
	bar.Draw(func(p *ui.Painter, rect ui.Rect) {
		rad := min(r, rect.H*0.5)
		p.Fill(rect, trackColor(p.Theme()), rad)
		if tk.HighContrast {
			p.Border(rect, tk.Border, 1, rad)
		}
		if cur > 0.002 {
			w := max(rect.W*cur, rect.H)
			w = min(w, rect.W)
			p.Fill(ui.Rect{X: rect.X, Y: rect.Y, W: w, H: rect.H}, tk.Accent, rad)
		}
	})
	return bar
}

type kitSkeletonKey struct{}

// kitSkeleton 渲染 GPU 斜向扫光骨架占位块（减少动态时静默展示中性基底）。
func kitSkeleton(w, h, radius float32) ui.Element {
	tk := kitTokens()
	prefs := kitPrefs()
	if radius <= 0 {
		radius = min(radiusSM, h/2)
	}
	el := ui.Box().Style(s.Height(h), s.Radius(radius))
	if w > 0 {
		// TODO(mygo 1.0): .Shrink is an attribute now: put s.Shrink(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		el.Width(w).Shrink(0)
	} else {
		// TODO(mygo 1.0): .MinWidth is an attribute now: put s.MinWidth(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
		el.Grow(1).MinWidth(0)
	}
	phase := float32(0.5)
	if !prefs.ReduceMotion {
		// TODO(mygo 1.0): animations keyed on an element are gone: ui.Loop(period, ease), made once (see docs/ui/migration.md#animation)
		phase = el.Loop(kitSkeletonKey{}, 1600*time.Millisecond, ui.Linear)
	}
	el.Draw(func(p *ui.Painter, rect ui.Rect) {
		paintShimmer(p, rect, radius, phase, tk.Dark, prefs.ReduceMotion)
	})
	return el
}

// kitListRow 渲染标准交互式列表行：统一 12 DIP 圆角、柔和悬停过渡、前置媒体/图标槽与尾部信息槽。
func kitListRow(title, subtitle string, leading func(), trailing func()) ui.Element {
	tk := kitTokens()
	prefs := kitPrefs()
	row := ui.ButtonBase().Label(title).Style(s.MinHeight(52), s.Padding(8, 12), s.Gap(12), s.Radius(rowR), s.Align(s.Center))
	hoverTarget, pressTarget := float32(0), float32(0)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if row.Hovered() {
		hoverTarget = 1
	}
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if row.Pressed() {
		pressTarget = 1
	}
	hover, press := hoverTarget, pressTarget
	if !prefs.ReduceMotion {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		hover = row.Animate(kitHoverKey{}, hoverTarget, 120*time.Millisecond)
		press = row.Animate(kitPressKey{}, pressTarget, 90*time.Millisecond)
	}
	if press > 0.01 {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(tk.SurfacePressed.Alpha(press))
	} else if hover > 0.01 {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(tk.SurfaceHover.Alpha(hover))
	}
	return row.Children(func() {
		if leading != nil {
			leading()
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(fontBody), s.FontWeight(500), s.SingleLine(true))
			if subtitle != "" {
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(subtitle).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.SingleLine(true))
			}
		})
		if trailing != nil {
			trailing()
		}
	})
}

// kitBanner 渲染行内提示横幅（支持中性、成功、警告、危险四种语义）。
func kitBanner(title, body string, tone kitTone, action func()) ui.Element {
	tk := kitTokens()
	bg, fg := tk.SurfaceSubtle, tk.Ink
	switch tone {
	case toneSuccess:
		bg, fg = tk.SuccessWash, tk.Success
	case toneWarning:
		bg, fg = tk.WarningWash, tk.Warning
	case toneDanger:
		bg, fg = tk.DangerWash, tk.Danger
	}
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	row := ui.Row().Style(s.Padding(12, 16), s.Gap(12), s.Radius(rowR), s.Align(s.Center), s.Background(bg))
	if tk.HighContrast {
		// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
		row.Border(1, fg.Alpha(0.6))
	}
	return row.Children(func() {
		// TODO(mygo 1.0): .Background(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Size(8, 8).Style(s.Radius(4), s.Background(fg), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(title).Style(s.FontSize(fontBody), s.FontWeight(600), s.TextColor(fg))
			if body != "" {
				// TODO(mygo 1.0): .TextColor(tk.InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(body).Style(s.FontSize(fontSmall), s.TextColor(tk.InkSecondary))
			}
		})
		if action != nil {
			action()
		}
	})
}
