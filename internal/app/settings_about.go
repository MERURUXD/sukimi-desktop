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

// Check GitHub for updates only after the user presses the button.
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
	// Keep current app icon, name, and version outside groups and align them with the row text.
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
			ui.Text(a.aboutVersion(m)).Style(style.FontSize(fontBody), style.TextColor(t.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
		})
	})
	if a.updatesSupported() {
		a.devUpdateSettings(m)
	}
	settingsShow(live(func() bool { return !a.devUpdates() }), func() { a.stableUpdateRow(m) })
	settingsSection("", "", func() {
		if a.cfg != nil && a.cfg.problem != "" {
			settingsProblem(m.SettingsConfigUnreadable(filepath.Base(a.cfg.problem)), nil)
		}
		settingRow(m.SettingsDataDirectory(), "", func() {
			softButton(m.SettingsActionOpenFolder()).Key("settings-data-directory").OnClick(act(a.openDataDirectory))
		})
		// Embedded Shiki's library, extensions, and downloads use a separate location (%LOCALAPPDATA%), which a full-machine backup or move should include.
		settingsShow(live(func() bool { return a.dial.LocalDir() != "" && a.cfg != nil && a.cfg.Server == connect.LocalAddr }), func() {
			settingRow(m.SettingsLocalShikiData(), m.SettingsLocalShikiDataHint(), func() {
				softButton(m.SettingsActionOpenFolder()).Key("settings-local-shiki-directory").OnClick(act(a.openLocalShikiDirectory))
			})
		})
	})
	settingsSection("", "", func() {
		settingsLink("settings-licenses-open", m.SettingsAboutLicensesTitle(), "", "", func() { a.licensesOpen = true })
	})
	a.licensesSheet()
}

func (a *app) openLocalShikiDirectory() {
	if a.shell.openPath == nil {
		a.fail(a.messages().SettingsDataDirUnavailable())
		return
	}
	a.openDirectory(a.dial.LocalDir(), "", func(m locales.Messages, err error) string {
		return m.SettingsDataDirOpenFailed(errorDetail(m, err))
	})
}

// licenseParagraphs splits on blank lines and renders one Text per paragraph rather than a single 57 KB control.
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
			glassIconButton("settings-licenses-close", m.SettingsAboutLicensesCloseAria(), iconClose, 30, 12).
				OnClick(act(func() { a.licensesOpen = false }))
		})
		ui.ScrollView().Style(style.Grow(1), style.Shrink(1), barLane(6, 20)).Children(func() {
			ui.Column().Style(style.Gap(12)).Children(func() {
				for _, p := range licenseParagraphs() {
					ui.Text(p).Style(style.FontSize(fontSmall), style.LineHeight(18.0/fontSmall))
				}
			})
		})
	})
}

// updateHint is the result displayed below Check for Updates.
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

// updatePage is the page with a new release download, or empty when none is available.
func (a *app) updatePage() string {
	if u := a.clientUpdate; u != nil && u.done && u.result.State == clientUpdateAvailable {
		return u.result.Page
	}
	return ""
}

// stableUpdateRow checks the Stable release page on request, for builds without in-app Dev updates.
func (a *app) stableUpdateRow(m locales.Messages) {
	c := ui.Current()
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
}

// devUpdateSettings lists the in-app updater: channel, check, download with progress, restart, and background checks.
func (a *app) devUpdateSettings(m locales.Messages) {
	settingsSection("", "", func() {
		opts := [][2]string{{updateChannelDev, m.SettingsUpdateChannelDev()}, {updateChannelOff, m.SettingsUpdateChannelOff()}}
		a.settingPickLive("update-channel", m.SettingsUpdateChannel(), m.SettingsUpdateChannelHint(),
			func() [][2]string { return opts }, live(func() string { return a.cfg.updateChannel() }),
			live(func() bool { u := a.updater(); return u.phase == updDownloading || u.phase == updReady }), a.setUpdateChannel)
		settingsShow(live(a.devUpdates), func() {
			// One row carries the state, the download progress and the release notes, so the group does not grow extra rows mid-download.
			settingLine(func() {
				settingName(m.SettingsAboutUpdateCheck())
				settingsShow(live(func() bool { return a.devUpdateHint(m) != "" }), func() {
					settingHint(live(func() string { return a.devUpdateHint(m) }))
				})
				settingsShow(live(func() bool { return a.updater().phase == updDownloading }), func() {
					ui.Row().Style(style.Width(style.Fill), style.Margin(6, 0, 2, 0)).Children(func() {
						kitProgressBarLive(live(a.devUpdateProgress), 4)
					})
				})
				settingsShow(live(func() bool { return a.devUpdateNotes() != "" && a.updater().phase != updDownloading }), func() {
					ui.Text(live(a.devUpdateNotes)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Margin(4, 0, 0, 0))
				})
			}, func() {
				ui.Row().Style(style.Gap(8), style.NoShrink(true), style.Align(style.Center)).Children(func() {
					phase := live(func() selfUpdatePhase { return a.updater().phase })
					ui.Show(live(func() bool { return phase() == updAvailable }), func() {
						settingsSolidButton("settings-update-download", m.SettingsActionDownloadUpdate(), false, a.installDevUpdate)
					})
					ui.Show(live(func() bool { return phase() == updDownloading }), func() {
						softButton(m.CommonCancel()).Key("settings-update-cancel").OnClick(act(a.cancelDevUpdate))
					})
					ui.Show(live(func() bool { return phase() == updReady }), func() {
						settingsSolidButton("settings-update-restart", m.SettingsActionRestartUpdate(), false, a.restartToUpdate)
					})
					ui.Show(live(func() bool { return phase() == updFailed }), func() {
						softButton(m.CommonRetry()).Key("settings-update-retry").OnClick(act(a.retryDevUpdate))
					})
					ui.Show(live(func() bool { p := phase(); return p != updDownloading && p != updReady && p != updFailed }), func() {
						checking := live(func() bool { return phase() == updChecking })
						kitButton("", kitButtonOpts{Variant: btnGlass, Size: sizeSM, Text: func() string {
							if checking() {
								return m.SettingsAboutUpdateChecking()
							}
							return m.SettingsActionCheckUpdate()
						}}).Key("settings-update-check").Disabled(checking).OnClick(act(func() { a.checkDevUpdate(false) }))
					})
				})
			})
			settingSwitchKey("settings-update-auto", m.SettingsUpdateAutoCheck(), m.SettingsUpdateAutoCheckHint(),
				live(func() bool { return a.cfg.updateAutoCheck() }), nil, a.setUpdateAutoCheck)
		})
	})
}
