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
	// 封面铺满整块，吸顶工具条浮在上面：看玻璃在真实封面上的折射、悬停与菜单展开
	ui.Box().Key("compose-covers").Style(s.Height(260), s.Radius(coverR), s.Overflow(s.Clip)).Children(func() {
		ui.Row().Style(s.Gap(12)).Children(func() {
			for i := range 7 {
				ui.Box().Size(195, 260).Style(s.Radius(coverR), s.Overflow(s.Clip), s.NoShrink(true)).Children(func() {
					ui.Image(l.sampleCovers[i%len(l.sampleCovers)]).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			}
		})
		bar := ui.Row().Key("compose-bar").Style(s.Position(s.Absolute), s.Top(12), s.Left(12), s.Height(barH), s.Padding(barPad-1), s.Gap(6), s.Radius(capsR), s.Align(s.Center))
		navGlass(bar).Children(func() {
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
			capsuleTabs(&l.navBarTab, l.copy("全部", "全部书库", "全部收藏与连载书库作品", "All"),
				l.copy("追更", "每周追更", "正在追更连载的关注列表", "Following"), l.copy("稍后", "稍后再看", "标记为稍后再看的作品", "Later"))
			ui.Box().Style(s.Width(8))
			sort := l.copy("排序方式", "排序方式", "书库作品的排序方式", "Sort")
			l.host.pickButton("compose-sort", sort, l.copy("最近更新", "最近更新", "按最近一话的更新时间", "Updated"), l.forceDisabled, []menuChoice{
				{label: l.copy("最近更新", "最近更新", "按最近一话的更新时间", "Updated"), on: true, do: func() {}},
				{label: l.copy("最近阅读", "最近阅读", "按最近一次阅读的时间", "Read"), do: func() {}},
				{label: l.copy("标题", "标题", "按作品标题的拼音顺序", "Title"), do: func() {}},
			})
			// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
			iconPill(l.copy("筛选", "筛选", "筛选书库作品", "Filter"), iconFilter).Children(func() { countDot("3") })
			// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
			iconPill(l.copy("多选", "多选", "进入多选模式", "Select"), iconMulti)
		})
	})
}

func (l *labState) composeDetail() {
	c := ui.Current()
	t := c.Theme()
	tk := kitTokens()
	// 取色走业务同一条路：作品主色 → coverAccent
	accent, on := coverAccent(&manga{hue: 214, sat: 0.62, tinted: true}, t)
	ui.Row().Style(s.Gap(24), s.Align(s.End)).Children(func() {
		ui.Box().Size(150, 200).Style(s.Radius(coverR), s.Overflow(s.Clip), s.NoShrink(true)).Children(func() {
			ui.Image(l.sampleCovers[0]).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
			ui.Text(l.copy("葬送的上下文", "葬送的上下文 · Sōsō no Context", "葬送的上下文：在上下文溢出之前记住每一个人的超长标题测试", "Funeral of the Context")).
				Style(s.FontSize(fontHead), s.FontWeight(600))
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(l.copy("上下文书房", "上下文书房 · 连载中", "上下文书房 · 连载中 · 每周三更新 · 全彩版", "Context Studio")).
				Style(s.FontSize(fontBody), s.TextColor(tk.InkMuted), s.SingleLine(true))
			ui.Row().Style(s.Gap(6), s.Wrap(true), s.Margin(6, 0, 0, 0)).Children(func() {
				for _, g := range []string{l.copy("奇幻", "奇幻", "奇幻冒险", "Fantasy"), l.copy("冒险", "冒险", "旅途冒险", "Adventure"), l.copy("剧情", "剧情", "群像剧情", "Drama")} {
					// TODO(mygo 1.0): chip no longer takes a context: give the key to the element it makes with .Key
					chip(g, false)
				}
			})
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Margin(14, 0, 0, 0)).Children(func() {
				verb := l.copy("开始阅读", "继续阅读", "从上次读到的地方继续阅读", "Read")
				ch := l.copy("第 12 话", "第 12 话 · 魂眠之地", "第 12 话 · 魂眠之地（上）与勇者一行的旧日回忆", "Ch. 12")
				read := ui.ButtonBase().Key("compose-read").Label(verb+" "+ch).Style(s.Height(36), s.Padding(0, 18, 0, 16), s.Gap(8), s.Radius(18)).Disabled(l.forceDisabled).
					Children(func() {
						// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Icon(iconPlay).Size(13, 13).Style(s.TextColor(on))
						// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(verb).Style(s.FontSize(fontBody), s.FontWeight(600), s.TextColor(on))
						// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(ch).Style(s.FontSize(fontBody), s.TextColor(on), s.Opacity(0.7), s.SingleLine(true), s.MaxWidth(220))
					}).OnClick(func() { l.logEvent("Read") })
				solidFace(read, accent, 18)
				// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
				iconPill(l.copy("已在书库", "已在书库", "已在书库中", "In library"), iconLibraryCheck)
				// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
				iconPill(l.copy("稍后再看", "稍后再看", "加入稍后再看", "Later"), iconClockPlus)
				// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
				iconPill(l.copy("更多", "更多操作", "更多操作", "More"), iconMore)
			})
		})
	})
}
