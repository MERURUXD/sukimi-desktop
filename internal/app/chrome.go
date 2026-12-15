package app

import (
	"runtime"

	"github.com/MERURUXD/sukimi-desktop/locales"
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
	cb := act(fn)
	ui.Shortcut(0, ui.KeyBack, cb)
	ui.Shortcut(backMods, backKey, cb)
}

// navGlass 不加阴影（弹出面板变形时阴影跟不上形状），边缘光由着色器绘制；
// 1 DIP 透明边用于占位，保持排版尺寸一致。它包裹的都是容器（菜单、浮岛、胶囊），
// 而不是可交互控件：容器拿到焦点时（AutoFocus）不画焦点环，环只落在里面的控件上。
func navGlass(e ui.Element) ui.Element {
	return navGlassFor(e, glassClear)
}

// 文字密集的浮层即使很窄也需要扩散底图，避免下层内容穿透。
func panelGlass(e ui.Element) ui.Element {
	return navGlassFor(e, glassPanel)
}

func navGlassFor(e ui.Element, role glassRole) ui.Element {
	return e.Material(liquid{role: role}).Style(s.BorderWidth(1), s.BorderColor(s.Transparent)).FocusRing(false)
}

// sidebarGlass 是主侧栏的玻璃：同 navGlass，设置开着「外部环境反射」时再叠加反射层。
func sidebarGlass(e ui.Element) ui.Element {
	return navGlassFor(e, glassAmbient)
}

// 拖动条盖在内容上，顶上 dragH 内需交互的控件（如详情页返回）必须在 windowChrome 之后绘制。
func (a *app) windowChrome() {
	a.dragStrip()
	a.windowButtons()
}

func (a *app) dragStrip() {
	ui.Box().Key("dragStrip").DragWindow().Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(capsRoom()),
		s.Height(live(func() s.Length {
			if a.section == sectionSettings && a.settingsPage != "" {
				return s.Px(shelfTop)
			}
			return s.Px(dragH)
		})),
	)
}

// MaximizeButton 使 Win11 悬停仍能弹出贴靠布局。
func (a *app) windowButtons() ui.Element {
	var caps ui.Element
	// macUI 在测试里会在视图建好后翻转；跟 epoch 走，touch 之后才拆得掉自绘胶囊。
	ui.Show(live(func() bool { return !macUI }), func() {
		caps = a.windowButtonCaps(ui.Current())
	})
	return caps
}

func (a *app) windowButtonCaps(c *ui.Context) ui.Element {
	m := locales.In(c.Locale())
	// 玻璃的 1 像素边算在尺寸里，内边距少 1，胶囊整个才正好 barH 高、capsW 宽
	caps := ui.Row().Key("windowButtons").Style(s.Position(s.Absolute), s.Top(edge), s.Right(14), s.Padding(barPad-1), s.Radius(capsR))
	return navGlass(caps).Children(func() {
		button := func(label string, icon *ui.SVG, do func()) ui.Element {
			hov := ui.NewSignal(false)
			b := ui.ButtonBase().Label(label).Tooltip(label).Style(
				s.Width(barBtn), s.Height(barBtn), s.Radius(barBtn/2),
				s.Align(s.Center), s.Justify(s.Center),
				s.Hover(s.Background(rowHover)),
			)
			b.OnHover(hov.Set)
			b.OnClick(act(func() { run(do) }))
			return b.Children(func() {
				glassGlyph(icon, 14, iconAnimOpts{Hovered: hov.Get})
			})
		}
		button(m.ChromeMinimize(), iconMinimize, a.shell.minimize)
		maxHov := ui.NewSignal(false)
		maxLabel := live(func() string {
			if a.shell.maximized != nil && a.shell.maximized() {
				return m.ChromeRestore()
			}
			return m.ChromeMaximize()
		})
		maxBtn := ui.ButtonBase().Label(maxLabel).Tooltip(maxLabel).MaximizeButton().Style(
			s.Width(barBtn), s.Height(barBtn), s.Radius(barBtn/2),
			s.Align(s.Center), s.Justify(s.Center),
			s.Hover(s.Background(rowHover)),
		)
		maxBtn.OnHover(maxHov.Set)
		maxBtn.OnClick(act(func() { run(a.shell.toggleMaximize) }))
		maxBtn.Children(func() {
			ui.Show(live(func() bool { return a.shell.maximized != nil && a.shell.maximized() }), func() {
				glassGlyph(iconRestore, 14, iconAnimOpts{Hovered: maxHov.Get})
			})
			ui.Show(live(func() bool { return a.shell.maximized == nil || !a.shell.maximized() }), func() {
				glassGlyph(iconMaximize, 14, iconAnimOpts{Hovered: maxHov.Get})
			})
		})

		closeHov := ui.NewSignal(false)
		closeBtn := ui.ButtonBase().Label(m.ChromeClose()).Tooltip(m.ChromeClose()).Style(
			s.Width(barBtn), s.Height(barBtn), s.Radius(barBtn/2),
			s.Align(s.Center), s.Justify(s.Center),
			s.Hover(s.Background(s.Hex("#c42b1c")), s.TextColor(s.Hex("#ffffff"))),
		)
		closeBtn.OnHover(closeHov.Set)
		closeBtn.OnClick(act(func() { run(a.shell.close) }))
		closeBtn.Children(func() {
			ui.Show(closeHov.Get, func() {
				animIcon(iconClose, 14, iconAnimOpts{Hovered: closeHov.Get, Color: s.Hex("#ffffff")})
			})
			ui.Show(func() bool { return !closeHov.Get() }, func() {
				glassGlyph(iconClose, 14, iconAnimOpts{Hovered: closeHov.Get})
			})
		})
	})
}
