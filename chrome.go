package main

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// 窗口骨架（设计约定的方案 C）：标题栏自绘，侧栏和窗口按钮是浮在内容上的玻璃。
// 尺寸集中在这里，各页引用。
const (
	edge     = 12                  // 浮层离窗口边
	sideW    = 216                 // 侧栏宽
	sideRoom = edge + sideW        // 侧栏连同左边的空，内容从这之后开始
	pageLeft = sideRoom + 24       // 各页内容的左边距
	barH     = 52                  // 顶上浮层条的高：窗口按钮框、吸顶条、详情页的返回都是这个高，上下边才齐
	barBtn   = 42                  // 条里的按钮：条高 52 减去上下各 5 的内边距
	barPad   = (barH - barBtn) / 2 // 条里按钮离条边的空，圆角同心：条圆角 26 = 按钮 21 + 5
	capsW    = 3*barBtn + 2*barPad // 窗口按钮胶囊宽
	capsRoom = 14 + capsW + 12     // 顶上一行右边让给窗口按钮的宽度
	dragH    = edge + barH         // 顶上能拖动窗口的高度，和窗口按钮胶囊的底边齐
	chromeR  = 18                  // 侧栏圆角
	itemR    = chromeR - 8         // 侧栏选中项：侧栏内边距 8，圆角同心
	capsR    = barH / 2            // 浮层条的圆角：高的一半
)

var (
	iconMinimize = lucide(`<path d="M5 12h14"/>`)
	iconMaximize = lucide(`<rect width="14" height="14" x="5" y="5" rx="2"/>`)
	iconRestore  = lucide(`<rect width="11" height="11" x="8" y="8" rx="2"/><path d="M5 15V7a2 2 0 0 1 2-2h8"/>`)
	iconClose    = lucide(`<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`)
)

// navGlass 给导航层的浮层（侧栏、窗口按钮、返回、吸顶条）铺 mygo 的玻璃，加设计稿的亮边和阴影。
// 玻璃边上一像素的高光在浅色模式的白底上是一圈灰线，用一圈接近白的边盖住（边画在玻璃上面）；
// 深色模式下是很淡的亮边。large 是侧栏这种大块面板，Clarity 0.5 让底下的封面色透得更多。
func navGlass(e ui.Element, t *ui.Theme, large bool) ui.Element {
	g := glass.Glass{}
	if large {
		g.Clarity = 0.5
	}
	return glassShadow(e.Material(g).Border(1, glassEdge(t)), t)
}

// glassEdge 是导航层玻璃那一圈亮边的颜色，弹出面板变形时自画的玻璃（googlass.go）也用它。
func glassEdge(t *ui.Theme) ui.Color { return ui.RGBA(255, 255, 255, pickAlpha(t.Dark, 0.09, 0.8)) }

// glassShadow 是导航层玻璃的阴影。
func glassShadow(e ui.Element, t *ui.Theme) ui.Element {
	return e.Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, pickAlpha(t.Dark, 0.3, 0.1)))
}

// windowChrome 画在每个界面的最上层：顶上一条拖窗口的地方和右上角的窗口按钮。
// 拖动条盖在内容上，所以顶上 dragH 以内不放要点的东西，非放不可的（如详情页的返回）画在它之后。
func (a *app) windowChrome(c *ui.Context) {
	a.dragStrip(c)
	a.windowButtons(c)
}

func (a *app) dragStrip(c *ui.Context) {
	ui.Box(c).Absolute().Top(0).Left(0).Right(capsRoom).Height(dragH).DragWindow()
}

// windowButtons 是自绘的最小化、最大化、关闭，装在玻璃胶囊里。
// 最大化按钮标了 MaximizeButton，Windows 11 悬停时照样弹出贴靠布局；关闭走 Window.Close，和点系统的关闭一样会问 OnClose。
func (a *app) windowButtons(c *ui.Context) ui.Element {
	t := c.Theme()
	// 玻璃的 1 像素边算在尺寸里，内边距少 1，胶囊整个才正好 barH 高、capsW 宽
	caps := ui.Row(c).Absolute().Top(edge).Right(14).Padding(barPad - 1).Radius(capsR)
	return navGlass(caps, t, false).Children(func() {
		button := func(label string, icon *ui.SVG, do func()) ui.Element {
			return ui.ButtonBase(c.Key(label)).Label(label).Tooltip(label).Size(barBtn, barBtn).Radius(barBtn / 2).Center().
				Children(func() { ui.Icon(c, icon).Size(14, 14) }).OnClick(func() { run(do) })
		}
		button("最小化", iconMinimize, a.shell.minimize)
		icon, label := iconMaximize, "最大化"
		if a.shell.maximized != nil && a.shell.maximized() {
			icon, label = iconRestore, "还原"
		}
		button(label, icon, a.shell.toggleMaximize).MaximizeButton()
		if close := button("关闭", iconClose, a.shell.close); close.Hovered() {
			// 和系统的关闭按钮一样悬停变红
			close.Background(ui.Hex("#c42b1c")).TextColor(ui.Hex("#ffffff"))
		}
	})
}
