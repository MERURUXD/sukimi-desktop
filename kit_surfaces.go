package main

import (
	"time"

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
func kitBadge(c *ui.Context, text string, tone kitTone) ui.Element {
	tk := kitTokens(c)
	box := ui.Box(c).Height(22).Padding(0, 8).Radius(11).Center().Shrink(0)
	fg := tk.InkSecondary
	switch tone {
	case toneAccent:
		box.Background(tk.Accent)
		fg = tk.InkOnAccent
	case toneSuccess:
		box.Background(tk.SuccessWash)
		fg = tk.Success
	case toneWarning:
		box.Background(tk.WarningWash)
		fg = tk.Warning
	case toneDanger:
		box.Background(tk.DangerWash)
		fg = tk.Danger
	case toneGlass:
		box.Material(liquid{}).Border(1, ui.Transparent)
		fg = tk.Ink
	default:
		box.Background(tk.SurfaceSubtle)
		if tk.HighContrast {
			box.Border(1, tk.Border)
		}
	}
	return box.Children(func() {
		ui.Text(c, text).FontSize(fontSmall).FontWeight(600).TextColor(fg).FontFeatures("tnum").SingleLine()
	})
}

// kitStatusDot 渲染状态圆点与可选说明文字（如在线/离线/同步中）。
func kitStatusDot(c *ui.Context, label string, tone kitTone) ui.Element {
	tk := kitTokens(c)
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
	return ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Box(c).Size(7, 7).Radius(3.5).Background(col).Shrink(0)
		if label != "" {
			ui.Text(c, label).FontSize(fontSmall).TextColor(tk.InkMuted).SingleLine()
		}
	})
}

// kitKeycap 渲染快捷键键帽：8 DIP 柔和圆角 + 1 DIP 光学细边，区别于普通胶囊徽章。
func kitKeycap(c *ui.Context, label string) ui.Element {
	tk := kitTokens(c)
	return ui.Box(c).Height(24).MinWidth(24).Padding(0, 8).Radius(radiusSM).Center().Shrink(0).
		Background(tk.SurfaceSubtle).Border(1, tk.Hairline).
		Children(func() {
			ui.Text(c, label).FontSize(fontSmall).FontWeight(500).TextColor(tk.Ink).FontFeatures("tnum").SingleLine()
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
func kitCard(c *ui.Context, opts kitCardOpts, body func()) ui.Element {
	tk := kitTokens(c)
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
	col := ui.Column(c).Padding(pad).Gap(gap).Radius(rad)
	switch opts.Kind {
	case cardGlass:
		navGlass(col)
	case cardSubtle:
		col.Background(tk.SurfaceSubtle)
	default:
		col.Background(tk.Surface)
	}
	if opts.Kind != cardGlass && tk.HighContrast {
		col.Border(1, tk.Border)
	}
	return col.Children(body)
}

type kitProgressKey struct{}

// kitProgressBar 渲染进度条：value ∈ [0,1] 为确定进度（带平滑弹簧过渡），value < 0 为 GPU 扫光不确定进度。
func kitProgressBar(c *ui.Context, value float32, height float32) ui.Element {
	tk := kitTokens(c)
	prefs := kitPrefs(c)
	if height <= 0 {
		height = 6
	}
	r := height / 2
	bar := ui.Box(c).Height(height).Radius(r).Grow(1).MinWidth(40)
	if value < 0 {
		phase := float32(0.5)
		if !prefs.ReduceMotion {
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
		cur = bar.Spring(kitProgressKey{}, target, kitSpringFluid)
		cur = min(max(cur, 0), 1)
	}
	bar.Draw(func(p *ui.Painter, rect ui.Rect) {
		rad := min(r, rect.H*0.5)
		p.Fill(rect, trackColor(p.Theme()), rad)
		if tk.HighContrast {
			p.Stroke(rect, tk.Border, rad, 1)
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
func kitSkeleton(c *ui.Context, w, h, radius float32) ui.Element {
	tk := kitTokens(c)
	prefs := kitPrefs(c)
	if radius <= 0 {
		radius = min(radiusSM, h/2)
	}
	el := ui.Box(c).Height(h).Radius(radius)
	if w > 0 {
		el.Width(w).Shrink(0)
	} else {
		el.Grow(1).MinWidth(0)
	}
	phase := float32(0.5)
	if !prefs.ReduceMotion {
		phase = el.Loop(kitSkeletonKey{}, 1600*time.Millisecond, ui.Linear)
	}
	el.Draw(func(p *ui.Painter, rect ui.Rect) {
		paintShimmer(p, rect, radius, phase, tk.Dark, prefs.ReduceMotion)
	})
	return el
}

// kitListRow 渲染标准交互式列表行：统一 12 DIP 圆角、柔和悬停过渡、前置媒体/图标槽与尾部信息槽。
func kitListRow(c *ui.Context, title, subtitle string, leading func(), trailing func()) ui.Element {
	tk := kitTokens(c)
	prefs := kitPrefs(c)
	row := ui.ButtonBase(c).Label(title).MinHeight(52).Padding(8, 12).Gap(12).Radius(rowR).AlignItems(ui.Center)
	hoverTarget, pressTarget := float32(0), float32(0)
	if row.Hovered() {
		hoverTarget = 1
	}
	if row.Pressed() {
		pressTarget = 1
	}
	hover, press := hoverTarget, pressTarget
	if !prefs.ReduceMotion {
		hover = row.Animate(kitHoverKey{}, hoverTarget, 120*time.Millisecond)
		press = row.Animate(kitPressKey{}, pressTarget, 90*time.Millisecond)
	}
	if press > 0.01 {
		row.Background(tk.SurfacePressed.Alpha(press))
	} else if hover > 0.01 {
		row.Background(tk.SurfaceHover.Alpha(hover))
	}
	return row.Children(func() {
		if leading != nil {
			leading()
		}
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(fontBody).FontWeight(500).SingleLine()
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(fontSmall).TextColor(tk.InkMuted).SingleLine()
			}
		})
		if trailing != nil {
			trailing()
		}
	})
}

// kitBanner 渲染行内提示横幅（支持中性、成功、警告、危险四种语义）。
func kitBanner(c *ui.Context, title, body string, tone kitTone, action func()) ui.Element {
	tk := kitTokens(c)
	bg, fg := tk.SurfaceSubtle, tk.Ink
	switch tone {
	case toneSuccess:
		bg, fg = tk.SuccessWash, tk.Success
	case toneWarning:
		bg, fg = tk.WarningWash, tk.Warning
	case toneDanger:
		bg, fg = tk.DangerWash, tk.Danger
	}
	row := ui.Row(c).Padding(12, 16).Gap(12).Radius(rowR).AlignItems(ui.Center).Background(bg)
	if tk.HighContrast {
		row.Border(1, fg.Alpha(0.6))
	}
	return row.Children(func() {
		ui.Box(c).Size(8, 8).Radius(4).Background(fg).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(fontBody).FontWeight(600).TextColor(fg).Wrap()
			if body != "" {
				ui.Text(c, body).FontSize(fontSmall).TextColor(tk.InkSecondary).Wrap()
			}
		})
		if action != nil {
			action()
		}
	})
}
