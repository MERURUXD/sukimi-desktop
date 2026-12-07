package main

import (
	"runtime"

	s "github.com/egoist/mygo/style"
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
func onBack(fn func()) {
	unported("chrome.go:onBack")
}

// navGlass 用于弹出面板、浮动菜单、模态 Sheet、吸顶条与阅读器浮条：接入拐角平滑与轻量双模糊（零远距外扩）；
// 不加阴影（弹出面板变形时阴影跟不上形状），边缘光由着色器绘制；1 DIP 透明边用于占位保持排版尺寸一致。
func navGlass(e ui.Element) ui.Element {
	return e.Material(liquid{role: glassRoleSurface}).Style(s.BorderWidth(1), s.BorderColor(s.Transparent))
}

// sidebarGlass 用于主侧栏等大面积常驻玻璃：接入实机定型的浅/深色双模糊与轮廓锚定三环外部环境反射（受设置开关控制）。
func sidebarGlass(e ui.Element) ui.Element {
	return e.Material(liquid{role: glassRoleAmbient}).Style(s.BorderWidth(1), s.BorderColor(s.Transparent))
}

// 拖动条盖在内容上，顶上 dragH 内需交互的控件（如详情页返回）必须在 windowChrome 之后绘制。
func (a *app) windowChrome() {
	a.dragStrip()
	a.windowButtons()
}

func (a *app) dragStrip() {
	// TODO(mygo 1.0): .Right(capsRoom()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Right(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Key("dragStrip").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(capsRoom()), s.Height(dragH)).DragWindow()
}

// MaximizeButton 使 Win11 悬停仍能弹出贴靠布局。
func (a *app) windowButtons() ui.Element {
	panic(unported("chrome.go:app.windowButtons"))
}
