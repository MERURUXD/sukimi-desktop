package main

import (
	"context"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

// aboutUpdate 是「关于」里检查客户端更新的状态。只在点了按钮时才去问 GitHub。
type aboutUpdate struct {
	checking bool
	done     bool
	err      string
	result   clientUpdate
}

func (a *app) checkForUpdate() {
	u := a.clientUpdate
	if u == nil {
		u = &aboutUpdate{}
		a.clientUpdate = u
	}
	if u.checking {
		return
	}
	u.checking, u.err = true, ""
	check := a.shell.checkUpdate
	if check == nil {
		check = checkClientUpdate
	}
	a.later(func() func() {
		r, err := check(context.Background())
		return func() {
			u.checking, u.done = false, err == nil
			if err != nil {
				u.err = err.Error()
				return
			}
			u.result = r
		}
	})
}

func (a *app) aboutSettings(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Gap(12).AlignItems(ui.Baseline).Padding(26, 0, 0, 0).Children(func() {
		ui.Text(c, "Sukimi").FontSize(24).Bold()
		ui.Text(c, "版本 "+appVersion).FontSize(13).TextColor(t.TextMuted).FontFeatures("tnum")
	})
	u := a.clientUpdate
	hint := "从 GitHub Releases 查有没有新版本"
	switch {
	case u == nil:
	case u.checking:
		hint = "正在检查…"
	case u.err != "":
		hint = "没查到：" + u.err
	case u.result.State == clientUpdateUnpublished:
		hint = "还没有发布过正式版本"
	case u.result.State == clientUpdateCurrent:
		hint = "已经是最新版本"
	case u.result.State == clientUpdateAvailable:
		hint = "有新版本 " + strings.TrimPrefix(u.result.Latest, "v") + "，到发布页下载安装包"
	}
	settingRow(c, "检查更新", hint, func() {
		ui.Row(c).Gap(8).Shrink(0).AlignItems(ui.Center).Children(func() {
			if u != nil && u.done && u.result.State == clientUpdateAvailable && u.result.Page != "" {
				page := u.result.Page
				solidButton(c, "去下载", false, func() { c.Services().OpenURL(page) })
			}
			label := "检查更新"
			if u != nil && u.checking {
				label = "正在检查…"
			}
			b := softButton(c, label)
			if u != nil && u.checking {
				b.Disabled(true)
			}
			b.OnClick(a.checkForUpdate)
		})
	})
	settingRow(c, "数据目录", "设置和加密后的登录凭据存在这里", func() {
		softButton(c, "打开文件夹").OnClick(a.openDataDirectory)
	})
	settingRow(c, "开源许可", "Sukimi 用到的开源组件（mygo、Lucide 图标等）和它们的许可", func() {
		softButton(c, "查看").OnClick(func() { a.licensesOpen = true })
	})
	a.licensesSheet(c)
}

// licenseParagraphs 把许可文本按空行切段，一段一个 Text，不把 57KB 塞进同一个 Text。
var licenseParagraphs = sync.OnceValue(func() []string {
	var out []string
	for _, p := range strings.Split(strings.ReplaceAll(thirdPartyLicenses, "\r\n", "\n"), "\n\n") {
		if p = strings.TrimRight(p, "\n "); strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out
})

func (a *app) licensesSheet(c *ui.Context) {
	if !a.licensesOpen {
		return
	}
	t := c.Theme()
	ui.DialogBase(c, &a.licensesOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, pickAlpha(t.Dark, 0.35, 0.18)))
		navGlass(panel.Width(620).MaxHeight(560).Padding(20, 20, 24, 24).Gap(8).Radius(sheetR), t, true).Label("开源许可")
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "开源许可").FontSize(18).Bold().Grow(1)
			close := ui.ButtonBase(c).Label("关闭开源许可").Size(30, 30).Radius(15).Center().Background(fillColor(t)).
				Children(func() { ui.Icon(c, iconClose).Size(12, 12) })
			if close.Clicked() {
				a.licensesOpen = false
			}
		})
		ui.Text(c, "下面是打包进 Sukimi 的开源组件和它们的许可原文。").FontSize(12).TextColor(t.TextMuted).Wrap()
		ui.Scroll(c).Grow(1).Shrink(1).Margin(6, 0, 0, 0).Children(func() {
			ui.Column(c).Gap(12).Children(func() {
				for _, p := range licenseParagraphs() {
					ui.Text(c, p).FontSize(12).LineHeight(18.0 / 12).Wrap()
				}
			})
		})
	})
}
