package main

import (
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
	panic(unported("kit_surfaces.go:kitBadge"))
}

// kitStatusDot 渲染状态圆点与可选说明文字（如在线/离线/同步中）。
func kitStatusDot(label string, tone kitTone) ui.Element {
	panic(unported("kit_surfaces.go:kitStatusDot"))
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
	panic(unported("kit_surfaces.go:kitCard"))
}

type kitProgressKey struct{}

// kitProgressBar 渲染进度条：value ∈ [0,1] 为确定进度（带平滑弹簧过渡），value < 0 为 GPU 扫光不确定进度。
func kitProgressBar(value float32, height float32) ui.Element {
	panic(unported("kit_surfaces.go:kitProgressBar"))
}

type kitSkeletonKey struct{}

// kitSkeleton 渲染 GPU 斜向扫光骨架占位块（减少动态时静默展示中性基底）。
func kitSkeleton(w, h, radius float32) ui.Element {
	panic(unported("kit_surfaces.go:kitSkeleton"))
}

// kitListRow 渲染标准交互式列表行：统一 12 DIP 圆角、柔和悬停过渡、前置媒体/图标槽与尾部信息槽。
func kitListRow(title, subtitle string, leading func(), trailing func()) ui.Element {
	panic(unported("kit_surfaces.go:kitListRow"))
}

// kitBanner 渲染行内提示横幅（支持中性、成功、警告、危险四种语义）。
func kitBanner(title, body string, tone kitTone, action func()) ui.Element {
	panic(unported("kit_surfaces.go:kitBanner"))
}
