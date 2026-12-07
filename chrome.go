package main

import (
	"runtime"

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
	dragH    = edge + barH
	chromeR  = 20
	navInset = 8 // 侧栏项离侧栏边缘的距离（含玻璃 1 DIP 透明边）
	itemR    = chromeR - navInset
	capsR    = barH / 2
)

// capsRoom 是右上角要给窗口按钮胶囊留出的宽度；macOS 上没有胶囊，只留边距。
func capsRoom() float32 {
	if macUI {
		return 14
	}
	return 14 + capsW + 12
}

// 返回的键盘快捷键同 mygo 的路由：macOS 是 ⌘[（Option+← 在文本框里按词移动），其他系统是 Alt+←。
var backMods, backKey, backKeyName = func() (ui.Modifiers, ui.Key, string) {
	if runtime.GOOS == "darwin" {
		return ui.Super, ui.KeyBracketLeft, "⌘["
	}
	return ui.Alt, ui.KeyLeft, "Alt+←"
}()

// onBack 在窗口一级登记返回：鼠标侧键与返回快捷键。
func onBack(c *ui.Context, fn func()) {
	c.OnShortcut(0, ui.KeyBack, fn)
	c.OnShortcut(backMods, backKey, fn)
}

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
	ui.Box(c.Key("dragStrip")).Absolute().Top(0).Left(0).Right(capsRoom()).Height(dragH).DragWindow()
}

// MaximizeButton 使 Win11 悬停仍能弹出贴靠布局。
func (a *app) windowButtons(c *ui.Context) ui.Element {
	if macUI {
		return ui.Element{}
	}
	// 玻璃的 1 像素边算在尺寸里，内边距少 1，胶囊整个才正好 barH 高、capsW 宽；窗口按钮胶囊保持利落晶透。
	caps := ui.Row(c.Key("windowButtons")).Absolute().Top(edge).Right(14).Padding(barPad - 1).Radius(capsR)
	return caps.Material(liquid{}).Border(1, ui.Transparent).Children(func() {
		button := func(label string, icon *ui.SVG, fg ui.Color, do func()) ui.Element {
			b := ui.ButtonBase(c).Label(label).Tooltip(label).Size(barBtn, barBtn).Radius(barBtn / 2).Center()
			b.Children(func() { animIcon(c, icon, 14, iconAnimOpts{Hovered: b.Hovered(), Color: fg}) }).OnClick(func() { run(do) })
			return b
		}
		button(locales.In(c.Locale()).ChromeMinimize(), iconMinimize, ui.Color{}, a.shell.minimize)
		icon, label := iconMaximize, locales.In(c.Locale()).ChromeMaximize()
		if a.shell.maximized != nil && a.shell.maximized() {
			icon, label = iconRestore, locales.In(c.Locale()).ChromeRestore()
		}
		button(label, icon, ui.Color{}, a.shell.toggleMaximize).MaximizeButton()
		closeBtn := ui.ButtonBase(c).Label(locales.In(c.Locale()).ChromeClose()).Tooltip(locales.In(c.Locale()).ChromeClose()).
			Size(barBtn, barBtn).Radius(barBtn / 2).Center()
		closeFg := ui.Color{}
		if closeBtn.Hovered() {
			closeFg = ui.Hex("#ffffff")
			closeBtn.Background(ui.Hex("#c42b1c")).TextColor(closeFg)
		}
		closeBtn.Children(func() { animIcon(c, iconClose, 14, iconAnimOpts{Hovered: closeBtn.Hovered(), Color: closeFg}) }).
			OnClick(func() { run(a.shell.close) })
	})
}
