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
			ui.Text(c, addr+" · "+a.info.Version).TextColor(t.TextMuted).SingleLine().Grow(1)
			ui.Button(c, "更换服务端").OnClick(a.changeServer)
			if a.info.Auth == api.AuthLogin {
				ui.Button(c, "退出登录").OnClick(a.signOut)
			}
		})
		a.optionRow(c, "阅读方式", readingModes, &a.cfg.Reading, nil)
		a.optionRow(c, "外观", appearances, &a.cfg.Appearance, a.applyAppearance)
		// 托盘在后面一步才做，选项先存着
		a.optionRow(c, "关闭窗口时", closeActions, &a.cfg.OnClose, nil)
		ui.Text(c, "托盘做好后生效，现在关闭窗口仍会直接退出").FontSize(12).TextColor(t.TextMuted).Padding(0, 0, 0, settingLabelWidth+12)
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
