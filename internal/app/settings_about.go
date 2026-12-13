package app

import (
	"context"
	"path/filepath"
	"strings"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/MERURUXD/sukimi-desktop/resources"
	"github.com/egoist/mygo/style"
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
	t := ui.Untrack(c.Theme)
	// 应用的身份：当前图标、名称与版本，不放进分组；左缘与行内文字对齐
	ui.Row().Style(style.Gap(16), style.Align(style.Center), style.Padding(settingsGroupGap, settingsRowPadX, 0, settingsRowPadX)).Children(func() {
		icon := ""
		if a.cfg != nil {
			icon = a.cfg.appIcon()
		}
		if bmp := appIconPreview(icon); bmp != nil {
			ui.Image(bmp).Fit(ui.Contain).Style(style.Width(64), style.Height(64), style.NoShrink(true))
		}
		ui.Column().Style(style.Gap(2), style.MinWidth(0)).Children(func() {
			ui.Text("Sukimi").Style(style.FontSize(fontHead), style.FontWeight(600), style.SingleLine(true))
			ui.Text(m.SettingsAboutVersion(appVersion)).Style(style.FontSize(fontBody), style.TextColor(t.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
		})
	})
	settingsSection("", "", func() {
		settingRowLive(m.SettingsAboutUpdateCheck(), live(func() string { return a.updateHint(m) }), func() {
			ui.Row().Style(style.Gap(8), style.NoShrink(true), style.Align(style.Center)).Children(func() {
				ui.Show(live(func() bool { return a.updatePage() != "" }), func() {
					settingsSolidButton("settings-client-download", m.SettingsActionDownload(), false, func() { c.OpenURL(a.updatePage()) })
				})
				checking := live(func() bool { return a.clientUpdate != nil && a.clientUpdate.checking })
				kitButton("", kitButtonOpts{Variant: btnGlass, Size: sizeSM, Text: func() string {
					if checking() {
						return m.SettingsAboutUpdateChecking()
					}
					return m.SettingsActionCheckUpdate()
				}}).Key("settings-client-check").Disabled(checking).OnClick(act(a.checkForUpdate))
			})
		})
	})
	settingsSection("", "", func() {
		if a.cfg != nil && a.cfg.problem != "" {
			settingsProblem(m.SettingsConfigUnreadable(filepath.Base(a.cfg.problem)), nil)
		}
		settingRow(m.SettingsDataDirectory(), "", func() {
			softButton(m.SettingsActionOpenFolder()).Key("settings-data-directory").OnClick(act(a.openDataDirectory))
		})
		// 内置 Shiki 的书库、插件与下载在另一处（%LOCALAPPDATA%），备份、迁移整机时容易漏掉
		settingsShow(live(func() bool { return a.dial.LocalDir() != "" && a.cfg != nil && a.cfg.Server == connect.LocalAddr }), func() {
			settingRow(m.SettingsLocalShikiData(), m.SettingsLocalShikiDataHint(), func() {
				softButton(m.SettingsActionOpenFolder()).Key("settings-local-shiki-directory").OnClick(act(func() {
					if a.shell.openPath != nil {
						a.shell.openPath(a.dial.LocalDir())
					}
				}))
			})
		})
	})
	settingsSection("", "", func() {
		settingsLink("settings-licenses-open", m.SettingsAboutLicensesTitle(), "", "", func() { a.licensesOpen = true })
	})
	a.licensesSheet()
}

// licenseParagraphs 把许可文本按空行切段，一段一个 Text，不把 57KB 塞进同一个 Text。
var licenseParagraphs = sync.OnceValue(func() []string {
	var out []string
	for _, p := range strings.Split(strings.ReplaceAll(resources.ThirdPartyLicenses, "\r\n", "\n"), "\n\n") {
		if p = strings.TrimRight(p, "\n "); strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out
})

func (a *app) licensesSheet() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	openDialog(&a.licensesOpen, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		panelGlass(panel.Style(style.Width(620), style.MaxHeight(560), style.Padding(20, 20, 24, 24), style.Gap(8), style.Radius(sheetR))).
			Label(m.SettingsAboutLicensesTitle())
		ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Text(m.SettingsAboutLicensesTitle()).Style(style.FontSize(fontTitle), style.FontWeight(700), style.Grow(1))
			glassButton(ui.ButtonBase().Key("settings-licenses-close").Label(m.SettingsAboutLicensesCloseAria()).
				Style(style.Width(30), style.Height(30), style.Radius(15), style.Align(style.Center), style.Justify(style.Center)), t, false).
				OnClick(act(func() { a.licensesOpen = false })).
				Children(func() { ui.Icon(iconClose).Style(style.Width(12), style.Height(12)) })
		})
		ui.ScrollView().Style(style.Grow(1), style.Shrink(1), style.Margin(6, 0, 0, 0)).Children(func() {
			ui.Column().Style(style.Gap(12)).Children(func() {
				for _, p := range licenseParagraphs() {
					ui.Text(p).Style(style.FontSize(fontSmall), style.LineHeight(18.0/fontSmall))
				}
			})
		})
	})
}

// updateHint 是「检查更新」那一行下面的结果。
func (a *app) updateHint(m locales.Messages) string {
	u := a.clientUpdate
	switch {
	case u == nil:
	case u.checking:
		return m.SettingsAboutUpdateChecking()
	case u.err != nil:
		return m.SettingsAboutUpdateError(settingsErrorMessage(m, u.err))
	case u.result.State == clientUpdateUnpublished:
		return m.SettingsAboutUpdateUnpublished()
	case u.result.State == clientUpdateCurrent:
		return m.SettingsAboutUpdateCurrent()
	case u.result.State == clientUpdateAvailable:
		return m.SettingsAboutUpdateAvailable(strings.TrimPrefix(u.result.Latest, "v"))
	}
	return ""
}

// updatePage 是可下载的新版本页面，没有时为空。
func (a *app) updatePage() string {
	if u := a.clientUpdate; u != nil && u.done && u.result.State == clientUpdateAvailable {
		return u.result.Page
	}
	return ""
}
