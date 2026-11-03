package main

import (
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const settingLabelWidth = 110

func (a *app) settingsView(c *ui.Context) {
	t := c.Theme()
	ui.Text(c, "设置").FontSize(20).Bold()
	ui.Column(c).Gap(20).Padding(8, 0).Children(func() {
		settingRow(c, "服务端", func() {
			addr := strings.TrimPrefix(strings.TrimPrefix(a.server, "https://"), "http://")
			version := a.info.Version
			if _, known := api.ServerTooOld(version); !known {
				version += "（认不出版本号，可能不兼容）"
			}
			ui.Text(c, addr+" · "+version).TextColor(t.TextMuted).SingleLine().Grow(1)
			ui.Button(c, "更换服务端").OnClick(a.changeServer)
			if a.info.Auth == api.AuthLogin {
				ui.Button(c, "退出登录").OnClick(a.signOut)
			}
		})
		a.optionRow(c, "阅读方式", readingModes, &a.cfg.Reading, nil)
		a.optionRow(c, "外观", appearances, &a.cfg.Appearance, a.applyAppearance)
		a.optionRow(c, "关闭窗口时", closeActions, &a.cfg.OnClose, nil)
		settingRow(c, "开机时启动", func() {
			if ui.Switch(c, &a.atLogin).Label("开机时启动").Changed() {
				a.setAtLogin()
			}
		})
	})
}

func settingRow(c *ui.Context, label string, body func()) {
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).Width(settingLabelWidth)
		body()
	})
}

// optionRow 把一组选项画成分段按钮；选了就存进配置，再调 then（可为 nil）。
func (a *app) optionRow(c *ui.Context, label string, opts []option, value *string, then func()) {
	settingRow(c, label, func() {
		i := pick(opts, *value)
		if ui.Segmented(c.Key(label), &i, labels(opts)...).Label(label).Changed() {
			*value = opts[i].value
			a.saveConfig()
			if then != nil {
				then()
			}
		}
	})
}

// applyAppearance 让整个程序（含标题栏）跟着「外观」设置走。
func (a *app) applyAppearance() {
	a.setAppearance(mygo.ThemeSource(appearances[pick(appearances, a.cfg.Appearance)].value))
}

// setAtLogin 按开关改系统的开机启动项。不存进配置：用户可能在任务管理器里关掉，以系统的为准。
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
