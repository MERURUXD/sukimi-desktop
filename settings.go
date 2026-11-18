package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// appVersion 是界面上显示的版本，和 mygo.json 的 version 一致（version_test 核对）。
// mygo.App.Version 只在 mygo build / dev 打包后才有值，直接 go run 和测试里是空的。
const appVersion = "0.1.0"

// settingsW 是设置内容的最宽，再宽一行里名称和控件离得太远。
const settingsW = 640

type settingsTab struct {
	id, label, desc string
	group           string
	view            func(*app, *ui.Context)
	items           []string
}

const (
	tabGeneral = "general"
	tabServer  = "server"
)

var settingsTabs = []settingsTab{
	{id: tabGeneral, label: "通用", desc: "开机启动、关闭窗口、通知", group: "应用", view: (*app).generalSettings},
	{id: "look", label: "外观", desc: "主题、玻璃、动效", group: "应用", view: (*app).lookSettings},
	{id: "read", label: "阅读", desc: "阅读方式、显示、拼版与滤镜、快捷键", group: "应用", view: (*app).readSettings},
	{id: "library", label: "书库", desc: "分类、自动检查更新、标签、稍后再看", group: "内容与数据", view: (*app).librarySettings},
	{id: "downloads", label: "下载", desc: "离线阅读、服务端下载、图片转换", group: "内容与数据", view: (*app).downloadSettingsView},
	{id: "sources", label: "来源与扩展", desc: "扩展仓库、来源、Cloudflare 验证", group: "内容与数据", view: (*app).sourceSettings},
	{id: "backup", label: "备份", desc: ".tachibk 文件，和 Tachiyomi / Mihon 通用", group: "内容与数据", view: (*app).backupSettingsView},
	{id: "sync", label: "同步", desc: "SyncYomi、KOReader", group: "内容与数据", view: (*app).syncSettingsView},
	{id: "tracking", label: "追踪", desc: "服务端上登录的追踪网站", group: "内容与数据", view: (*app).trackingSettings},
	{id: tabServer, label: "服务端", desc: "地址、版本、登录", group: "服务端", view: (*app).serverSettings},
	{id: "about", label: "关于", desc: "版本、检查更新、开源许可", group: "服务端", view: (*app).aboutSettings},
}

func currentSettingsTab(id string) settingsTab {
	for _, t := range settingsTabs {
		if t.id == id {
			return t
		}
	}
	return settingsTabs[0]
}

func (a *app) leaveSettings() {
	a.section = a.settingsBack
	if a.section == "" || a.section == sectionSettings {
		a.section = sectionLib
	}
}

func (a *app) settingsHead(c *ui.Context) {
	// 右边留 10：切换按钮和主侧栏顶行那颗在同一个位置，进出设置不挪动
	ui.Row(c).Height(32).Gap(4).Padding(0, 10, 0, 8).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c.Key("返回")).Label("返回").Tooltip("返回（Esc、鼠标侧键）").Size(32, 32).Radius(16).Center().
			Children(func() { ui.Icon(c, iconBack).Size(18, 18) })
		if b.Hovered() {
			b.Background(rowHover)
		}
		b.OnClick(a.leaveSettings)
		ui.Text(c, "设置").FontSize(fontTitle).Bold()
		ui.Spacer(c)
		a.themeToggle(c)
	})
}

func (a *app) settingsNav(c *ui.Context, t *ui.Theme) {
	group := ""
	for _, tab := range settingsTabs {
		if tab.group != group {
			group = tab.group
			navGroup(c, t, group)
		}
		item := ui.SidebarItem(c, tab.id, nil, tab.label).Height(34).Padding(0, 10).Radius(itemR)
		if tab.id == a.settingsTab {
			item.Background(ui.Transparent).Children(func() { rowSlide(c, "设置导航", navSelected(t), itemR) })
		}
	}
	ui.Spacer(c)
	a.serverStatus(c, t, false)
}

func (a *app) settingsView(c *ui.Context) {
	t, tab := c.Theme(), currentSettingsTab(a.settingsTab)
	ui.Scroll(c.Key("settings-" + tab.id)).Fill().Children(func() {
		ui.Column(c).Padding(shelfTop, shelfRight, 64, pageLeft).Children(func() {
			ui.Column(c).MaxWidth(settingsW).Children(func() {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Text(c, tab.label).FontSize(fontPage).Bold()
					if tab.view == nil {
						ui.Box(c).Height(22).Padding(0, 10).Radius(11).Center().Background(fillColor(t)).Children(func() {
							ui.Text(c, "还没做").FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
						})
					}
				})
				ui.Text(c, tab.desc).FontSize(fontBody).TextColor(t.TextMuted).Margin(6, 0, 0, 0)
				if tab.view != nil {
					// 切到这个分栏的第一帧：分栏进来时重读服务端，别处改过的能看到
					a.settingsFresh = a.settingsSeen != tab.id
					a.settingsSeen = tab.id
					tab.view(a, c)
					return
				}
				sectionHead(c, "之后放在这里", "", nil).Margin(30, 0, 6, 0)
				ui.Column(c).Gap(10).Children(func() {
					for _, it := range tab.items {
						ui.Row(c).Gap(10).Children(func() {
							ui.Text(c, "•").FontSize(fontBody)
							ui.Text(c, it).FontSize(fontBody).Wrap().Grow(1).MinWidth(0)
						})
					}
				})
				ui.Text(c, "还没做，之后补上").FontSize(fontSmall).TextColor(t.TextMuted).Margin(22, 0, 0, 0)
			})
		})
	})
}

func settingLine(c *ui.Context, left, control func()) ui.Element {
	return ui.Row(c).Wrap().GapX(24).GapY(10).AlignItems(ui.Center).MinHeight(52).Padding(8, 0).Children(func() {
		ui.Column(c).Grow(1).Basis(220).MinWidth(0).Gap(3).Children(left)
		if control != nil {
			control()
		}
	})
}

func settingRow(c *ui.Context, label, hint string, control func()) ui.Element {
	return settingLine(c, func() {
		settingName(c, label)
		if hint != "" { // 空的提示也占一行，名称就不和右边的控件居中了
			settingHint(c, hint)
		}
	}, control)
}

func settingName(c *ui.Context, s string) ui.Element {
	return ui.Text(c, s).FontSize(fontBody).FontWeight(500)
}

func settingHint(c *ui.Context, s string) ui.Element {
	return ui.Text(c, s).FontSize(fontSmall).TextColor(c.Theme().TextMuted).Wrap()
}

func (a *app) optionTabs(c *ui.Context, label string, opts []option, value *string, then func()) {
	i := pick(opts, *value)
	if capsuleTabs(c.Key(label), &i, labels(opts)...).Label(label).Shrink(0).Changed() {
		*value = opts[i].value
		a.saveConfig()
		if then != nil {
			then()
		}
	}
}

func (a *app) generalSettings(c *ui.Context) {
	sectionHead(c, "启动与关闭", "", nil).Margin(30, 0, 6, 0)
	settingRow(c, "开机时启动", "开机后在托盘里待命，不弹出窗口", func() {
		if ui.Switch(c.Key("开机时启动"), &a.atLogin).Label("开机时启动").Changed() {
			a.setAtLogin()
		}
	})
	settingRow(c, "关闭窗口时", "缩到托盘时 Sukimi 留在后台，托盘图标右键可以退出", func() {
		a.optionTabs(c, "关闭窗口时", closeActions, &a.cfg.OnClose, nil)
	})
	sectionHead(c, "通知", "", nil).Margin(30, 0, 6, 0)
	settingRow(c, "新章节提醒", "书库里出了新章节时发系统通知，超过 3 部合成一条，点开进「更新」；正在用 Sukimi 时不发", func() {
		on := a.cfg.chapterNotice()
		if ui.Switch(c.Key("新章节提醒"), &on).Label("新章节提醒").Changed() {
			a.cfg.setChapterNotice(on)
			a.saveConfig()
		}
	})
}

func (a *app) lookSettings(c *ui.Context) {
	a.languageSetting(c)
	sectionHead(c, "主题", "", nil).Margin(30, 0, 6, 0)
	settingRow(c, "外观", "跟随系统时随 Windows 的深浅色一起切换，标题栏也跟着变", func() {
		// 不走 optionTabs：过渡要从这颗分段控件的位置扩散开
		dark, reduce := c.Theme().Dark, c.Preferences().ReduceMotion
		i := pick(appearances, a.cfg.Appearance)
		tabs := capsuleTabs(c.Key("外观"), &i, labels(appearances)...).Label("外观").Shrink(0)
		if tabs.Changed() {
			at := tabs.Bounds()
			// 在设置里选了，侧栏按钮临时换的那一下就作废（再选「跟随系统」是真的回到跟系统）
			a.cfg.Appearance, a.themeOverride = appearances[i].value, ""
			a.saveConfig()
			a.beginShift(dark, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2})
			a.applyAppearance()
		}
	})
	a.glassSettings(c)
	sectionHead(c, "动效", "", nil).Margin(30, 0, 6, 0)
	settingRow(c, "详情页流动背景", "封面取色的背景缓慢流动；窗口不在前台或滚出视野时停下", func() {
		on := a.cfg.flowBackdrop()
		if ui.Switch(c.Key("详情页流动背景"), &on).Label("详情页流动背景").Changed() {
			a.cfg.setFlowBackdrop(on)
			a.saveConfig()
		}
	})
	settingRow(c, "减少动画", "跟随 Windows「设置 › 辅助功能 › 视觉效果 › 动画效果」，关掉后过渡和流动背景都停下", func() {
		ui.Text(c, "跟随系统").FontSize(fontSmall).TextColor(c.Theme().TextMuted)
	})
	a.nsfwSettings(c)
}

// readerKeys 是阅读器里的操作，照 reader.go 实际接的输入列，没接的不写。
var readerKeys = []struct {
	name string
	keys []string
}{
	{"分页里翻页", []string{"← →", "Page Up / Page Down", "空格", "滚轮", "点击分区"}},
	{"长条里翻页", []string{"↑ ↓", "Page Up / Page Down", "空格", "点击分区"}},
	{"往回翻", []string{"Shift + 空格"}},
	{"上一话 / 下一话", []string{"[ ]"}},
	{"分页、长条互换", []string{"M"}},
	{"切换缩放适配", []string{"Z"}},
	{"切换翻页方向", []string{"D"}},
	{"全屏", []string{"F"}},
	{"本页书签（双页时页码小的一页）", []string{"B"}},
	{"双页时页码大的一页书签", []string{"Shift + B"}},
	{"缩放（翻页后恢复整页）", []string{"Ctrl + 滚轮", "双指捏合"}},
	{"长条里调宽度", []string{"Ctrl + 滚轮", "双指捏合"}},
	{"放大后移动", []string{"拖动", "滚轮"}},
	{"退出阅读器", []string{"Esc"}},
}

func (a *app) readSettings(c *ui.Context) {
	t := c.Theme()
	strip := a.cfg.reading() == "strip"
	sectionHead(c, "阅读方式", "", nil).Margin(30, 0, 6, 0)
	settingRow(c, "阅读方式", "打开作品时的默认；按作品记住时，阅读器里改的只记到那部作品", func() {
		i := 0
		if strip {
			i = 1
		}
		if capsuleTabs(c.Key("阅读方式"), &i, "分页", "长条").Label("阅读方式").Shrink(0).Changed() {
			mode := a.cfg.pagedDir()
			if i == 1 {
				mode = "strip"
			}
			a.cfg.setReading(mode)
			a.saveConfig()
		}
	})
	hint := "日漫多是右到左；右到左时 ← 和点左边是下一页"
	if strip {
		hint = "长条从上往下读，没有翻页方向"
	}
	dirs := []option{{"rtl", "右到左"}, {"ltr", "左到右"}}
	row := settingRow(c, "翻页方向", hint, func() {
		i := pick(dirs, a.cfg.pagedDir())
		if capsuleTabs(c.Key("翻页方向"), &i, labels(dirs)...).Label("翻页方向").Shrink(0).Disabled(strip).Changed() && !strip {
			a.cfg.setReading(dirs[i].value)
			a.saveConfig()
		}
	})
	if strip {
		row.Opacity(0.45)
	}
	a.settingPick(c, "缩放适配", "缩放适配", "分页时页面怎么放进窗口；比窗口大时滚轮先移动画面", pairs(readerFits), a.cfg.readerFit(), false, a.setFit)
	if settingSwitch(c, "按作品记住阅读方式", "阅读器里改的阅读方式、方向、拼版和缩放存进那部作品，网页版和别的设备也认；关着时改的是这里的默认", a.cfg.rememberLayout(), false) {
		a.setRemember(!a.cfg.rememberLayout())
	}
	if settingSwitch(c, "只对这台电脑生效", "按作品的设置分开记：电脑上改的只对电脑生效，没改过的作品沿用通用设置", a.cfg.ReaderPerDevice, !a.cfg.rememberLayout()) {
		a.setPerDevice(!a.cfg.ReaderPerDevice)
	}
	a.layoutIndexRow(c)
	a.settingPick(c, "阅读背景", "背景", "页面四周的底色", pairs(readerBgs), a.cfg.readerBg(), false, a.setReaderBg)
	a.settingPick(c, "点击分区", "点击分区", tapHint(a.cfg.readerTap()), pairs(readerTaps), a.cfg.readerTap(), false, a.setTapZones)
	preloads := make([][2]string, 0, preloadMax)
	for n := preloadMin; n <= preloadMax; n++ {
		preloads = append(preloads, [2]string{strconv.Itoa(n), fmt.Sprintf("%d 页", n)})
	}
	a.settingPick(c, "预加载页数", "预加载页数", "往后先取几页，多了更顺、更占流量", preloads, strconv.Itoa(a.cfg.readerPreload()), false,
		func(v string) {
			n, _ := strconv.Atoi(v)
			a.setPreload(n)
		})
	if settingSwitch(c, "读完自动进下一话", "关了就停在末页，按 ] 或点「下一话」进下一话", a.cfg.autoNext(), false) {
		a.setAutoNext(!a.cfg.autoNext())
	}
	if settingSwitch(c, "阅读时屏幕常亮", "看漫画时不熄屏、不睡眠", a.cfg.keepAwake(), false) {
		a.setKeepAwake(!a.cfg.keepAwake())
	}
	sectionHead(c, "拼版与页面处理", "", nil).Margin(30, 0, 6, 0)
	cf := a.cfg
	if settingSwitch(c, "双页", "分页时两页并排，跨页大图独占一屏", cf.ReaderDouble, false) {
		a.setDouble(!cf.ReaderDouble)
	}
	if settingSwitch(c, "双页时首页单独显示", "封面单独一屏，后面的页才对得上跨页", cf.offsetFirst(), !cf.ReaderDouble) {
		a.setOffsetFirst(!cf.offsetFirst())
	}
	if settingSwitch(c, "长条页间留缝", "关着是无缝长条，适合条漫", cf.ReaderGap, false) {
		a.setGap(!cf.ReaderGap)
	}
	if settingSwitch(c, "自动裁掉白边", "裁掉页面四周的白边或黑边；无缝长条不裁", cf.ReaderCrop, false) {
		a.setCrop(!cf.ReaderCrop)
	}
	if settingSwitch(c, "宽页拆成两半", "跨页大图按阅读方向分两次显示；双页和无缝长条不拆", cf.ReaderSplit, false) {
		a.setSplit(!cf.ReaderSplit)
	}
	percents := func(lo, hi int) [][2]string {
		var out [][2]string
		for v := hi; v >= lo; v -= 10 {
			out = append(out, [2]string{strconv.Itoa(v), fmt.Sprintf("%d%%", v)})
		}
		return out
	}
	a.settingPick(c, "滤镜亮度", "亮度", "调暗页面，晚上看不刺眼", percents(30, 100), strconv.Itoa(cf.bright()), false, func(v string) {
		n, _ := strconv.Atoi(v)
		a.setFilters(n, cf.ReaderWarm, cf.ReaderGray, cf.ReaderInvert)
	})
	a.settingPick(c, "滤镜暖色", "暖色", "往黄褐偏，护眼", percents(0, 60), strconv.Itoa(cf.ReaderWarm), false, func(v string) {
		n, _ := strconv.Atoi(v)
		a.setFilters(cf.bright(), n, cf.ReaderGray, cf.ReaderInvert)
	})
	if settingSwitch(c, "灰度", "", cf.ReaderGray, false) {
		a.setFilters(cf.bright(), cf.ReaderWarm, !cf.ReaderGray, cf.ReaderInvert)
	}
	if settingSwitch(c, "反色", "", cf.ReaderInvert, false) {
		a.setFilters(cf.bright(), cf.ReaderWarm, cf.ReaderGray, !cf.ReaderInvert)
	}
	sectionHead(c, "操作", "", nil).Margin(30, 0, 6, 0)
	note := "← 是上一页，→ 是下一页"
	switch a.cfg.reading() {
	case "rtl":
		note = "现在是右到左：← 是下一页，→ 是上一页"
	case "strip":
		note = "现在是长条：↓ 是下一页，↑ 是上一页"
	}
	ui.Text(c, note).FontSize(fontSmall).TextColor(t.TextMuted).Margin(0, 0, 6, 0)
	for _, k := range readerKeys {
		ui.Row(c).Wrap().GapX(24).GapY(8).AlignItems(ui.Center).MinHeight(40).Children(func() {
			ui.Text(c, k.name).FontSize(fontBody).Grow(1).Basis(140).MinWidth(0)
			ui.Row(c).Wrap().Gap(6).Children(func() {
				for _, key := range k.keys {
					ui.Box(c).Height(24).Padding(0, 10).Radius(12).Center().Background(fillColor(t)).Children(func() {
						ui.Text(c, key).FontSize(fontSmall).SingleLine()
					})
				}
			})
		})
	}
}

func (a *app) serverSettings(c *ui.Context) {
	t := c.Theme()
	sectionHead(c, "当前服务端", "", nil).Margin(30, 0, 6, 0)
	settingRow(c, "地址", serverHost(a.server), func() {
		softButton(c, "更换服务端").OnClick(a.changeServer)
	})
	settingLine(c, func() {
		settingName(c, "版本")
		version := a.info.Version
		_, known := api.ServerTooOld(version)
		if !known {
			version += "（认不出版本号，可能不兼容）"
		}
		hint := settingHint(c, strings.TrimSpace(a.info.Name+" "+version))
		if !known {
			hint.TextColor(t.Danger)
		}
	}, nil)
	login := a.info.Auth == api.AuthLogin
	auth := "无需登录：这台服务端不要账号密码"
	if login {
		auth = "需要登录（UI_LOGIN）"
	}
	settingRow(c, "登录方式", auth, nil)
	settingRow(c, "实时推送", "检查更新的进度由服务端推过来，断了会自己重连", func() {
		dot, state := t.TextMuted, "未连接"
		if a.live {
			dot, state = t.Success, "已连接"
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dot)
			ui.Text(c, state).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
	})
	if login {
		sectionHead(c, "账号", "", nil).Margin(30, 0, 6, 0)
		settingRow(c, "退出登录", "删掉这台电脑上保存的登录凭据，下次打开要重新登录", func() {
			if !a.askOut {
				softButton(c, "退出登录").OnClick(func() { a.askOut = true })
				return
			}
			ui.Row(c).Gap(8).Children(func() {
				softButton(c, "取消").OnClick(func() { a.askOut = false })
				ok := ui.ButtonBase(c.Key("确定退出")).Label("确定退出").Height(32).Padding(0, 16).Radius(16).
					Background(t.Text).TextColor(t.Background).Children(func() {
					ui.Text(c, "确定退出").FontSize(fontBody).FontWeight(600).SingleLine()
				})
				ok.OnClick(func() {
					a.askOut = false
					a.signOut()
				})
			})
		})
	}
	sectionHead(c, "服务端设置", "", nil).Margin(30, 0, 6, 0)
	ui.Text(c, "网络、代理、登录方式、日志等服务端自己的设置之后补上。改了对所有连这台服务端的人生效，改之前会再确认一次。").
		FontSize(fontBody).LineHeight(20.0 / fontBody).TextColor(t.TextMuted).Wrap()
}

func (a *app) openDataDirectory() {
	if a.shell.openDataDir == nil {
		a.message = "数据目录不可用"
		return
	}
	open := a.shell.openDataDir
	a.later(func() func() {
		err := open()
		return func() {
			if err != nil {
				a.message = "数据目录打开失败：" + err.Error()
			} else {
				a.message = ""
			}
		}
	})
}

func (a *app) applyAppearance() {
	if a.themeOverride != "" && a.followsSystem() {
		a.setAppearance(mygo.ThemeSource(a.themeOverride))
		return
	}
	a.setAppearance(mygo.ThemeSource(appearances[pick(appearances, a.cfg.Appearance)].value))
}

// 不存进配置：用户可能在任务管理器里关掉，以系统的为准。
func (a *app) setAtLogin() {
	if a.shell.setOpenAtLogin == nil {
		return
	}
	if err := a.shell.setOpenAtLogin(a.atLogin); err != nil {
		a.message = "开机启动没设上：" + err.Error()
	} else if strings.HasPrefix(a.message, "开机启动没设上") {
		a.message = ""
	}
	if a.shell.openAtLogin != nil {
		a.atLogin = a.shell.openAtLogin()
	}
}
