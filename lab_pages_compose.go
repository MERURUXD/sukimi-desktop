package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// composePage 把真实业务里的控件按真实排法组合起来看：单个控件好看不等于放在一起协调，
// 尺寸、材质与留白的问题多在组合里才显出来。场景全用业务里的同一批函数，改了组件这里跟着变。
func (l *labState) composePage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	l.labSpecimen(m.LabComposeSettings(), "settingRow · toggle · pickButton · kitTextInput · slider · checkRow", func() {
		l.composeSettings()
	})
	l.labSpecimen(m.LabComposeToolbar(), "navGlass · capsuleTabs · choiceMenu · iconPill", func() {
		l.composeToolbar()
	})
	l.labSpecimen(m.LabComposeDetail(), "solidFace · coverAccent · iconPill · chip", func() {
		l.composeDetail()
	})
}

func (l *labState) composeSettings() {
	a := l.host
	ui.Column().Style(s.MaxWidth(680)).Children(func() {
		settingsSection(l.copy("启动", "启动与托盘", "启动、托盘与窗口关闭时的行为", "Startup"), "", func() {
			if settingSwitch(l.copy("开机时启动", "开机时自动启动", "登录 Windows 后自动启动并在系统托盘里静默运行", "Launch at login"),
				l.copy("登录 Windows 后在托盘里运行", "登录 Windows 后在系统托盘里运行", "登录 Windows 后在系统托盘里运行，不打开主窗口，也不抢占焦点", "Runs in the tray after you sign in"),
				l.toggleA, l.forceDisabled) {
				l.toggleA = !l.toggleA
			}
			closeLabel := l.copy("关闭窗口时", "关闭主窗口时", "点击主窗口右上角的关闭按钮时", "When closing the window")
			a.settingPick("close", closeLabel, "", [][2]string{
				{"tray", l.copy("最小化到托盘", "最小化到系统托盘", "最小化到系统托盘并继续检查更新", "Minimize to tray")},
				{"quit", l.copy("退出 Sukimi", "完全退出 Sukimi", "完全退出 Sukimi 并停止后台检查", "Quit Sukimi")},
			}, l.dialogChoice, l.forceDisabled, func(v string) { l.dialogChoice = v })
			a.settingText("port", l.copy("本机端口", "本机服务端口", "内置服务端在本机监听的端口号", "Local port"),
				l.copy("0 表示自动选择", "0 表示启动时自动选择空闲端口", "0 表示启动时自动选择空闲端口；改动后需重启内置服务端", "0 picks a free port"),
				"4567", textOpts{number: true, off: l.forceDisabled}, func(string) error { return nil })
		})
		settingsSection(l.copy("阅读", "阅读器", "阅读器的显示与翻页", "Reading"), "", func() {
			brightness := l.copy("页面亮度", "页面显示亮度", "阅读器里漫画页面的显示亮度", "Page brightness")
			settingRow(brightness, l.copy("仅影响阅读器", "仅影响阅读器里的页面", "仅影响阅读器里的漫画页面，不影响界面其余部分", "Reader only"), func() {
				// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
				slider(&l.sliderBright, 30, 100).Label(brightness).Style(s.Width(200)).Disabled(l.forceDisabled)
			})
			// 设置页几选一一律用下拉，分段控件只留给切视图和筛选
			modes := [][2]string{{"0", l.copy("单页", "单页", "单页显示", "Single")}, {"1", l.copy("双页", "双页", "双页并排", "Spread")}, {"2", l.copy("条漫", "条漫", "纵向条漫", "Strip")}}
			a.settingPick("mode", l.copy("翻页方式", "默认翻页方式", "新打开作品时默认使用的翻页方式", "Page mode"), "", modes,
				modes[min(max(l.seg4, 0), 2)][0], l.forceDisabled, func(v string) { l.seg4 = int(v[0] - '0') })
			settingRow(l.copy("清理缓存", "清理页图缓存", "清理本机保存的页图缓存", "Clear cache"),
				l.copy("将删除本机的页图缓存，不影响离线副本", "将删除本机保存的页图缓存，不影响离线副本", "将删除本机保存的全部页图缓存，下次阅读时重新下载，不影响离线副本", "Removes cached pages; offline copies stay"), func() {
					ui.Row().Style(s.Gap(8)).Children(func() {
						// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
						softButton(l.copy("撤销", "撤销", "撤销", "Undo"))
						settingsSolidButton("clear", l.copy("清理", "清理", "清理", "Clear"), l.forceDisabled, func() { l.logEvent("Clear cache") })
					})
				})
		})
		// 点确认才生效的勾选只出现在对话框里：画在实底组外，贴着正文左缘、悬停底往外伸
		checkRow("keep", l.copy("保留阅读页书签与进度", "清理时保留书签与进度", "清理缓存时保留阅读页书签与阅读进度", "Keep bookmarks and progress"), "", l.checkC, l.forceDisabled, nil).
			Style(s.Margin(12, -rowPadX, 0, -rowPadX)).OnClick(func() { l.checkC = !l.checkC })
	})
}

func (l *labState) composeToolbar() {
	unported("lab_pages_compose.go:labState.composeToolbar")
}

func (l *labState) composeDetail() {
	unported("lab_pages_compose.go:labState.composeDetail")
}
