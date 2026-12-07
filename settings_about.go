package main

import (
	"context"
	"path/filepath"
	"strings"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 仅在用户点击按钮时才向 GitHub 检查更新，不自动请求。
type aboutUpdate struct {
	checking bool
	done     bool
	err      error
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
	u.checking, u.err = true, nil
	check := a.shell.checkUpdate
	if check == nil {
		check = checkClientUpdate
	}
	a.later(func() func() {
		r, err := check(context.Background())
		return func() {
			u.checking, u.done = false, err == nil
			if err != nil {
				u.err = err
				return
			}
			u.result = r
		}
	})
}

func (a *app) aboutSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())

	// 应用的身份：当前图标、名称与版本，不放进分组；左缘与行内文字对齐
	ui.Row().Style(s.Gap(16), s.Align(s.Center), s.Padding(settingsGroupGap, settingsRowPadX, 0, settingsRowPadX)).Children(func() {
		icon := ""
		if a.cfg != nil {
			icon = a.cfg.appIcon()
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if bmp := appIconPreview(icon); bmp != nil {
			ui.Image(bmp).Fit(ui.Contain).Size(64, 64).Style(s.NoShrink(true))
		}
		ui.Column().Style(s.Gap(2), s.MinWidth(0)).Children(func() {
			ui.Text("Sukimi").Style(s.FontSize(fontHead), s.FontWeight(600), s.SingleLine(true))
			ui.Text(m.SettingsAboutVersion(appVersion)).Style(s.FontSize(fontBody), s.TextColor(s.Palette.TextMuted), s.FontFeatures("tnum"), s.SingleLine(true))
		})
	})
	u := a.clientUpdate
	hint := ""
	switch {
	case u == nil:
	case u.checking:
		hint = m.SettingsAboutUpdateChecking()
	case u.err != nil:
		hint = m.SettingsAboutUpdateError(settingsErrorMessage(m, u.err))
	case u.result.State == clientUpdateUnpublished:
		hint = m.SettingsAboutUpdateUnpublished()
	case u.result.State == clientUpdateCurrent:
		hint = m.SettingsAboutUpdateCurrent()
	case u.result.State == clientUpdateAvailable:
		hint = m.SettingsAboutUpdateAvailable(strings.TrimPrefix(u.result.Latest, "v"))
	}
	settingsSection("", "", func() {
		settingRow(m.SettingsAboutUpdateCheck(), hint, func() {
			ui.Row().Style(s.Gap(8), s.NoShrink(true), s.Align(s.Center)).Children(func() {
				if u != nil && u.done && u.result.State == clientUpdateAvailable && u.result.Page != "" {
					page := u.result.Page
					settingsSolidButton("settings-client-download", m.SettingsActionDownload(), false, func() {
						// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
						c.Services().OpenURL(page)
					})
				}
				label := m.SettingsActionCheckUpdate()
				if u != nil && u.checking {
					label = m.SettingsAboutUpdateChecking()
				}
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				b := softButton(label)
				if u != nil && u.checking {
					b.Disabled(true)
				}
				b.OnClick(a.checkForUpdate)
			})
		})
	})
	settingsSection("", "", func() {
		if a.cfg != nil && a.cfg.problem != "" {
			settingsProblem(m.SettingsConfigUnreadable(filepath.Base(a.cfg.problem)), nil)
		}
		settingRow(m.SettingsDataDirectory(), "", func() {
			// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
			softButton(m.SettingsActionOpenFolder()).OnClick(a.openDataDirectory)
		})
		// 内置 Shiki 的书库、插件与下载在另一处（%LOCALAPPDATA%），备份、迁移整机时容易漏掉
		if dir := a.dial.LocalDir(); dir != "" && a.cfg != nil && a.cfg.Server == connect.LocalAddr {
			settingRow(m.SettingsLocalShikiData(), m.SettingsLocalShikiDataHint(), func() {
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				softButton(m.SettingsActionOpenFolder()).OnClick(func() {
					if a.shell.openPath != nil {
						a.shell.openPath(dir)
					}
				})
			})
		}
	})
	settingsSection("", "", func() {
		settingsLink("settings-licenses-open", m.SettingsAboutLicensesTitle(), "", "", func() { a.licensesOpen = true })
	})
	a.licensesSheet()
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

func (a *app) licensesSheet() {
	c := ui.Current()
	if !a.licensesOpen {
		return
	}
	t := c.Theme()
	m := locales.In(c.Locale())
	openDialog("licenses-sheet", &a.licensesOpen, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Width(620).MaxHeight(560).Padding(20, 20, 24, 24).Gap(8).Radius(sheetR)).Label(m.SettingsAboutLicensesTitle())
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Text(m.SettingsAboutLicensesTitle()).Style(s.FontSize(fontTitle), s.FontWeight(s.Bold), s.Grow(1))
			close := glassButton(ui.ButtonBase().Key("settings-licenses-close").Label(m.SettingsAboutLicensesCloseAria()).Size(30, 30).Style(s.Radius(15), s.Align(s.Center), s.Justify(s.Center)), t, false).
				Children(func() { ui.Icon(iconClose).Size(12, 12) })
			// TODO(mygo 1.0): this handler changes a.licensesOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			close.OnClick(func() {
				a.licensesOpen = false
			})
		})
		ui.ScrollView().Style(s.Grow(1), s.Shrink(1), s.Margin(6, 0, 0, 0)).Children(func() {
			ui.Column().Style(s.Gap(12)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, p := range licenseParagraphs() {
					ui.Text(p).Style(s.FontSize(fontSmall), s.LineHeight(18.0/fontSmall))
				}
			})
		})
	})
}
