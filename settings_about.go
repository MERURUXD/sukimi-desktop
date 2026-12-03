package main

import (
	"context"
	"path/filepath"
	"strings"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/locales"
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

func (a *app) aboutSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	sectionHead(c, "Sukimi", m.SettingsAboutVersion(appVersion), nil).Margin(30, 0, 6, 0)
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
	settingRow(c, m.SettingsAboutUpdateCheck(), hint, func() {
		ui.Row(c).Gap(8).Shrink(0).AlignItems(ui.Center).Children(func() {
			if u != nil && u.done && u.result.State == clientUpdateAvailable && u.result.Page != "" {
				page := u.result.Page
				settingsSolidButton(c, "settings-client-download", m.SettingsActionDownload(), false, func() { c.Services().OpenURL(page) })
			}
			label := m.SettingsActionCheckUpdate()
			if u != nil && u.checking {
				label = m.SettingsAboutUpdateChecking()
			}
			b := settingsSoftButton(c, "settings-client-check", label)
			if u != nil && u.checking {
				b.Disabled(true)
			}
			b.OnClick(a.checkForUpdate)
		})
	})
	settingRow(c, m.SettingsDataDirectory(), "", func() {
		settingsSoftButton(c, "settings-data-directory", m.SettingsActionOpenFolder()).OnClick(a.openDataDirectory)
	})
	if a.cfg != nil && a.cfg.problem != "" {
		problemLine(c, m.SettingsConfigUnreadable(filepath.Base(a.cfg.problem)), nil)
	}
	// 内置 Shiki 的书库、插件与下载在另一处（%LOCALAPPDATA%），备份、迁移整机时容易漏掉
	if dir := a.dial.LocalDir(); dir != "" && a.cfg != nil && a.cfg.Server == connect.LocalAddr {
		settingRow(c, m.SettingsLocalShikiData(), m.SettingsLocalShikiDataHint(), func() {
			settingsSoftButton(c, "settings-local-shiki-directory", m.SettingsActionOpenFolder()).OnClick(func() {
				if a.shell.openPath != nil {
					a.shell.openPath(dir)
				}
			})
		})
	}
	settingRow(c, m.SettingsAboutLicensesTitle(), "", func() {
		settingsSoftButton(c, "settings-licenses-open", m.SettingsActionView()).OnClick(func() { a.licensesOpen = true })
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
	m := locales.In(c.Locale())
	openDialog(c, "licenses-sheet", &a.licensesOpen, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(620).MaxHeight(560).Padding(20, 20, 24, 24).Gap(8).Radius(sheetR)).Label(m.SettingsAboutLicensesTitle())
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.SettingsAboutLicensesTitle()).FontSize(fontTitle).Bold().Grow(1)
			close := glassButton(ui.ButtonBase(c.Key("settings-licenses-close")).Label(m.SettingsAboutLicensesCloseAria()).Size(30, 30).Radius(15).Center(), t, false).
				Children(func() { ui.Icon(c, iconClose).Size(12, 12) })
			if close.Clicked() {
				a.licensesOpen = false
			}
		})
		ui.Scroll(c).Grow(1).Shrink(1).Margin(6, 0, 0, 0).Children(func() {
			ui.Column(c).Gap(12).Children(func() {
				for _, p := range licenseParagraphs() {
					ui.Text(c, p).FontSize(fontSmall).LineHeight(18.0 / fontSmall).Wrap()
				}
			})
		})
	})
}
