package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

const (
	edge     = 12
	sideW    = 216
	sideRoom = edge + sideW
	pageLeft = sideRoom + 24
	barH     = 44 // 顶层浮条统一高度，与窗口按钮胶囊对齐
	barBtn   = 36
	barPad   = (barH - barBtn) / 2 // 同心圆角内边距
	ctrlH    = barBtn              // 与条内按钮等高，吸顶后可直接收进顶条
	ctrlR    = ctrlH / 2
	capsW    = 3*barBtn + 2*barPad
	capsRoom = 14 + capsW + 12
	dragH    = edge + barH
	chromeR  = 20
	navInset = 8 // 侧栏项离侧栏边缘的距离（含玻璃 1 DIP 透明边）
	itemR    = chromeR - navInset
	capsR    = barH / 2
)

var (
	iconMinimize = lucide(`<path d="M5 12h14"/>`)
	iconMaximize = lucide(`<rect width="14" height="14" x="5" y="5" rx="2"/>`)
	iconRestore  = lucide(`<rect width="11" height="11" x="8" y="8" rx="2"/><path d="M5 15V7a2 2 0 0 1 2-2h8"/>`)
	iconClose    = lucide(`<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`)
)

// navGlass 用于弹出面板、浮动菜单、模态 Sheet、吸顶条与阅读器浮条：接入拐角平滑与轻量双模糊（零远距外扩）；
// 不加阴影（弹出面板变形时阴影跟不上形状），边缘光由着色器绘制；1 DIP 透明边用于占位保持排版尺寸一致。
func navGlass(e ui.Element) ui.Element {
	return e.Material(liquid{role: glassRoleSurface}).Border(1, ui.Transparent)
}

// sidebarGlass 用于主侧栏等大面积常驻玻璃：接入实机定型的浅/深色双模糊与轮廓锚定三环外部环境反射（受设置开关控制）。
func sidebarGlass(e ui.Element) ui.Element {
	return e.Material(liquid{role: glassRoleAmbient}).Border(1, ui.Transparent)
}

// 拖动条盖在内容上，顶上 dragH 内需交互的控件（如详情页返回）必须在 windowChrome 之后绘制。
func (a *app) windowChrome(c *ui.Context) {
	a.dragStrip(c)
	a.windowButtons(c)
}

func (a *app) dragStrip(c *ui.Context) {
	ui.Box(c.Key("dragStrip")).Absolute().Top(0).Left(0).Right(capsRoom).Height(dragH).DragWindow()
}

// MaximizeButton 使 Win11 悬停仍能弹出贴靠布局。
func (a *app) windowButtons(c *ui.Context) ui.Element {
	// 玻璃的 1 像素边算在尺寸里，内边距少 1，胶囊整个才正好 barH 高、capsW 宽；窗口按钮胶囊保持利落晶透。
	caps := ui.Row(c.Key("windowButtons")).Absolute().Top(edge).Right(14).Padding(barPad - 1).Radius(capsR)
	return caps.Material(liquid{}).Border(1, ui.Transparent).Children(func() {
		button := func(label string, icon *ui.SVG, do func()) ui.Element {
			return ui.ButtonBase(c).Label(label).Tooltip(label).Size(barBtn, barBtn).Radius(barBtn / 2).Center().
				Children(func() { ui.Icon(c, icon).Size(14, 14) }).OnClick(func() { run(do) })
		}
		button(locales.In(c.Locale()).ChromeMinimize(), iconMinimize, a.shell.minimize)
		icon, label := iconMaximize, locales.In(c.Locale()).ChromeMaximize()
		if a.shell.maximized != nil && a.shell.maximized() {
			icon, label = iconRestore, locales.In(c.Locale()).ChromeRestore()
		}
		button(label, icon, a.shell.toggleMaximize).MaximizeButton()
		if close := button(locales.In(c.Locale()).ChromeClose(), iconClose, a.shell.close); close.Hovered() {
			close.Background(ui.Hex("#c42b1c")).TextColor(ui.Hex("#ffffff"))
		}
	})
}
