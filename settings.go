package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// appVersion 是界面上显示的版本，和 mygo.json 的 version 一致（version_test 核对）。
// mygo.App.Version 只在 mygo build / dev 打包后才有值，直接 go run 和测试里是空的。
const appVersion = "0.1.0"

// settingsW 是设置内容的最宽，再宽一行里名称和控件离得太远。
const settingsW = 640

type settingsTab struct {
	id          string
	label, desc func(locales.Messages) string
	group       settingsNavGroup
	view        func(*app, *ui.Context)
	items       []string
}

type settingsNavGroup uint8

const (
	settingsAppGroup settingsNavGroup = iota + 1
	settingsDataGroup
	settingsServerGroup
)

func (group settingsNavGroup) label(m locales.Messages) string {
	switch group {
	case settingsDataGroup:
		return m.SettingsDataGroup()
	case settingsServerGroup:
		return m.SettingsServerGroup()
	default:
		return m.SettingsAppGroup()
	}
}

const (
	tabGeneral = "general"
	tabServer  = "server"
)

var settingsTabs = []settingsTab{
	{id: tabGeneral, label: locales.Messages.SettingsTabGeneral, desc: locales.Messages.SettingsGeneralDescription, group: settingsAppGroup, view: (*app).generalSettings},
	{id: "look", label: locales.Messages.SettingsTabLook, desc: locales.Messages.SettingsLookDescription, group: settingsAppGroup, view: (*app).lookSettings},
	{id: "read", label: locales.Messages.SettingsTabRead, desc: locales.Messages.SettingsReadingDescription, group: settingsAppGroup, view: (*app).readSettings},
	{id: "library", label: locales.Messages.SettingsTabLibrary, desc: locales.Messages.SettingsLibraryDescription, group: settingsDataGroup, view: (*app).librarySettings},
	{id: "downloads", label: locales.Messages.SettingsTabDownloads, desc: locales.Messages.SettingsDownloadsDescription, group: settingsDataGroup, view: (*app).downloadSettingsView},
	{id: "sources", label: locales.Messages.SettingsTabSources, desc: locales.Messages.SettingsSourcesDescription, group: settingsDataGroup, view: (*app).sourceSettings},
	{id: "backup", label: locales.Messages.SettingsTabBackup, desc: locales.Messages.SettingsTabBackupDescription, group: settingsDataGroup, view: (*app).backupSettingsView},
	{id: "sync", label: locales.Messages.SettingsTabSync, desc: locales.Messages.SettingsTabSyncDescription, group: settingsDataGroup, view: (*app).syncSettingsView},
	{id: "tracking", label: locales.Messages.SettingsTabTracking, desc: locales.Messages.SettingsTabTrackingDescription, group: settingsDataGroup, view: (*app).trackingSettings},
	{id: tabServer, label: locales.Messages.SettingsTabServer, desc: locales.Messages.SettingsServerDescription, group: settingsServerGroup, view: (*app).serverSettings},
	{id: "about", label: locales.Messages.SettingsTabAbout, desc: locales.Messages.SettingsAboutDescription, group: settingsServerGroup, view: (*app).aboutSettings},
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
	m := locales.In(c.Locale())
	// 右边留 10：切换按钮和主侧栏顶行那颗在同一个位置，进出设置不挪动
	ui.Row(c).Height(32).Gap(4).Padding(0, 10, 0, 8).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c.Key("settings-back")).Label(m.SettingsActionBack()).Tooltip(m.SettingsActionBackTooltip()).Size(32, 32).Radius(16).Center().
			Children(func() { ui.Icon(c, iconBack).Size(18, 18) })
		if b.Hovered() {
			b.Background(rowHover)
		}
		b.OnClick(a.leaveSettings)
		ui.Text(c, m.SettingsTitle()).FontSize(fontTitle).Bold()
		ui.Spacer(c)
		a.themeToggle(c)
	})
}

func (a *app) settingsNav(c *ui.Context, t *ui.Theme) {
	m := locales.In(c.Locale())
	var group settingsNavGroup
	for _, tab := range settingsTabs {
		if tab.group != group {
			group = tab.group
			navGroup(c, t, group.label(m))
		}
		item := ui.SidebarItem(c, tab.id, nil, tab.label(m)).Height(34).Padding(0, 12).Radius(itemR)
		if tab.id == a.settingsTab {
			item.Background(ui.Transparent).Children(func() { rowSlide(c, "settings-nav", navSelected(t), itemR) })
		}
	}
	ui.Spacer(c)
	a.serverStatus(c, t, false)
}

func (a *app) settingsView(c *ui.Context) {
	m := locales.In(c.Locale())
	t, tab := c.Theme(), currentSettingsTab(a.settingsTab)
	label, desc := tab.label(m), tab.desc(m)
	ui.Scroll(c.Key("settings-" + tab.id)).Fill().Children(func() {
		ui.Column(c).Padding(shelfTop, shelfRight, 64, pageLeft).Children(func() {
			ui.Column(c).MaxWidth(settingsW).Children(func() {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Text(c, label).FontSize(fontPage).Bold()
					if tab.view == nil {
						ui.Box(c).Height(22).Padding(0, 10).Radius(11).Center().Background(fillColor(t)).Children(func() {
							ui.Text(c, m.SettingsTodoBadge()).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
						})
					}
				})
				ui.Text(c, desc).FontSize(fontBody).TextColor(t.TextMuted).Margin(6, 0, 0, 0)
				if tab.view != nil {
					// 切到这个分栏的第一帧：分栏进来时重读服务端，别处改过的能看到
					a.settingsFresh = a.settingsSeen != tab.id
					a.settingsSeen = tab.id
					tab.view(a, c)
					return
				}
				sectionHead(c, m.SettingsTodoSection(), "", nil).Margin(30, 0, 6, 0)
				ui.Column(c).Gap(10).Children(func() {
					for _, it := range tab.items {
						ui.Text(c, "• "+it).FontSize(fontBody).Wrap()
					}
				})
				ui.Text(c, m.SettingsTodoTail()).FontSize(fontSmall).TextColor(t.TextMuted).Margin(22, 0, 0, 0)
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

func (a *app) optionTabs(c *ui.Context, key, label string, opts []option, value *string, then func()) {
	i := pick(opts, *value)
	if capsuleTabs(c.Key(key), &i, labels(opts)...).Label(label).Shrink(0).Changed() {
		*value = opts[i].value
		a.saveConfig()
		if then != nil {
			then()
		}
	}
}

// 立即生效的几选一，选项少且短时用分段控件；放不下时 settingLine 会把它换到名称下面。
func (a *app) settingTabs(c *ui.Context, key, label, hint string, opts []option, value string, set func(string)) {
	settingRow(c, label, hint, func() {
		i := pick(opts, value)
		if capsuleTabs(c.Key(key), &i, labels(opts)...).Label(label).Shrink(0).Changed() {
			set(opts[i].value)
		}
	})
}

func (a *app) generalSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	sectionHead(c, m.SettingsGeneralStartup(), "", nil).Margin(30, 0, 6, 0)
	settingRow(c, m.SettingsStartAtLogin(), m.SettingsStartAtLoginHint(), func() {
		if ui.Switch(c.Key("settings-start-at-login"), &a.atLogin).Label(m.SettingsStartAtLogin()).Changed() {
			a.setAtLogin()
		}
	})
	settingRow(c, m.SettingsChangeWindowClose(), m.SettingsCloseWindowHint(), func() {
		a.optionTabs(c, "settings-close-window", m.SettingsChangeWindowClose(), settingsCloseOptions(m), &a.cfg.OnClose, nil)
	})
	sectionHead(c, m.SettingsNotifications(), "", nil).Margin(30, 0, 6, 0)
	settingRow(c, m.SettingsNewChapterNotice(), m.SettingsNewChapterNoticeHint(), func() {
		on := a.cfg.chapterNotice()
		if ui.Switch(c.Key("settings-chapter-notice"), &on).Label(m.SettingsNewChapterNotice()).Changed() {
			a.cfg.setChapterNotice(on)
			a.saveConfig()
		}
	})
}

func (a *app) lookSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	a.languageSetting(c)
	sectionHead(c, m.SettingsTheme(), "", nil).Margin(30, 0, 6, 0)
	settingRow(c, m.SettingsAppearance(), m.SettingsAppearanceHint(), func() {
		// 不走 optionTabs：过渡要从这颗分段控件的位置扩散开
		dark, reduce := c.Theme().Dark, c.Preferences().ReduceMotion
		i := pick(appearances, a.cfg.Appearance)
		tabs := capsuleTabs(c.Key("settings-appearance"), &i, settingsAppearanceLabels(m)...).Label(m.SettingsAppearance()).Shrink(0)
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
	sectionHead(c, m.SettingsMotion(), "", nil).Margin(30, 0, 6, 0)
	settingRow(c, m.SettingsFlowBackdrop(), m.SettingsFlowBackdropHint(), func() {
		on := a.cfg.flowBackdrop()
		if ui.Switch(c.Key("settings-flow-backdrop"), &on).Label(m.SettingsFlowBackdrop()).Changed() {
			a.cfg.setFlowBackdrop(on)
			a.saveConfig()
		}
	})
	settingRow(c, m.SettingsReduceMotion(), m.SettingsReduceMotionHint(), func() {
		ui.Text(c, m.SettingsFollowSystem()).FontSize(fontSmall).TextColor(c.Theme().TextMuted)
	})
	a.nsfwSettings(c)
}

type shortcutText func(locales.Messages) string

func shortcutKey(key string) shortcutText {
	return func(locales.Messages) string { return key }
}

func shortcutPageKeys(m locales.Messages) string {
	return m.SettingsKeyPageUp() + " / " + m.SettingsKeyPageDown()
}
func shortcutShiftSpace(m locales.Messages) string { return "Shift + " + m.SettingsKeySpace() }
func shortcutCtrlWheel(m locales.Messages) string  { return "Ctrl + " + m.SettingsKeyWheel() }

var readerKeys = []struct {
	name shortcutText
	keys []shortcutText
}{
	{locales.Messages.SettingsKeyPagedTurn, []shortcutText{shortcutKey("← →"), shortcutPageKeys, locales.Messages.SettingsKeySpace, locales.Messages.SettingsKeyWheel, locales.Messages.SettingsKeyTapZones}},
	{locales.Messages.SettingsKeyStripTurn, []shortcutText{shortcutKey("↑ ↓"), shortcutPageKeys, locales.Messages.SettingsKeySpace, locales.Messages.SettingsKeyTapZones}},
	{locales.Messages.SettingsKeyBack, []shortcutText{shortcutShiftSpace}},
	{locales.Messages.SettingsKeyChapter, []shortcutText{shortcutKey("[ ]")}},
	{locales.Messages.SettingsKeyMode, []shortcutText{shortcutKey("M")}},
	{locales.Messages.SettingsKeyFit, []shortcutText{shortcutKey("Z")}},
	{locales.Messages.SettingsKeyDirection, []shortcutText{shortcutKey("D")}},
	{locales.Messages.SettingsKeyFullscreen, []shortcutText{shortcutKey("F")}},
	{locales.Messages.SettingsKeyBookmarkSmall, []shortcutText{shortcutKey("B")}},
	{locales.Messages.SettingsKeyBookmarkLarge, []shortcutText{shortcutKey("Shift + B")}},
	{locales.Messages.SettingsKeyZoom, []shortcutText{shortcutCtrlWheel, locales.Messages.SettingsKeyPinch}},
	{locales.Messages.SettingsKeyStripWidth, []shortcutText{shortcutCtrlWheel, locales.Messages.SettingsKeyPinch}},
	{locales.Messages.SettingsKeyPan, []shortcutText{locales.Messages.SettingsKeyDrag, locales.Messages.SettingsKeyWheel}},
	{locales.Messages.SettingsKeyExitReader, []shortcutText{shortcutKey("Esc")}},
}

func (a *app) readSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	t := c.Theme()
	strip := a.cfg.reading() == "strip"
	sectionHead(c, m.SettingsReadingModeSection(), "", nil).Margin(30, 0, 6, 0)
	settingRow(c, m.SettingsReadingMode(), m.SettingsReadingModeHint(), func() {
		i := 0
		if strip {
			i = 1
		}
		if capsuleTabs(c.Key("settings-reading-mode"), &i, m.SettingsReadingModePaged(), m.SettingsReadingModeStrip()).Label(m.SettingsReadingMode()).Shrink(0).Changed() {
			mode := a.cfg.pagedDir()
			if i == 1 {
				mode = "strip"
			}
			a.cfg.setReading(mode)
			a.saveConfig()
		}
	})
	hint := m.SettingsPageDirectionHint()
	if strip {
		hint = m.SettingsPageDirectionHintStrip()
	}
	dirs := []option{{"rtl", m.SettingsRightToLeft()}, {"ltr", m.SettingsLeftToRight()}}
	row := settingRow(c, m.SettingsPageDirection(), hint, func() {
		i := pick(dirs, a.cfg.pagedDir())
		if capsuleTabs(c.Key("settings-page-direction"), &i, labels(dirs)...).Label(m.SettingsPageDirection()).Shrink(0).Disabled(strip).Changed() && !strip {
			a.cfg.setReading(dirs[i].value)
			a.saveConfig()
		}
	})
	if strip {
		row.Opacity(0.45)
	}
	a.settingTabs(c, "settings-reader-fit", m.SettingsReaderFit(), m.SettingsReaderFitHint(), readerFitOptions(m), a.cfg.readerFit(), a.setFit)
	if settingSwitchKey(c, "settings-remember-layout", m.SettingsRememberLayout(), m.SettingsRememberLayoutHint(), a.cfg.rememberLayout(), false) {
		a.setRemember(!a.cfg.rememberLayout())
	}
	if settingSwitchKey(c, "settings-reader-per-device", m.SettingsPerDevice(), m.SettingsPerDeviceHint(), a.cfg.ReaderPerDevice, !a.cfg.rememberLayout()) {
		a.setPerDevice(!a.cfg.ReaderPerDevice)
	}
	a.layoutIndexRow(c)
	a.settingTabs(c, "settings-reader-background", m.SettingsReadingBackground(), m.SettingsReadingBackgroundHint(), readerBgOptions(m), a.cfg.readerBg(), a.setReaderBg)
	a.settingTabs(c, "settings-tap-zones", m.SettingsTapZones(), readerTapHint(m, a.cfg.readerTap()), readerTapOptions(m), a.cfg.readerTap(), a.setTapZones)
	preloads := make([][2]string, 0, preloadMax)
	for n := preloadMin; n <= preloadMax; n++ {
		preloads = append(preloads, [2]string{strconv.Itoa(n), m.SettingsPreloadPages(n)})
	}
	a.settingPick(c, "settings-preload", m.SettingsPreload(), m.SettingsPreloadHint(), preloads, strconv.Itoa(a.cfg.readerPreload()), false,
		func(v string) {
			n, _ := strconv.Atoi(v)
			a.setPreload(n)
		})
	if settingSwitchKey(c, "settings-auto-next", m.SettingsAutoNext(), m.SettingsAutoNextHint(), a.cfg.autoNext(), false) {
		a.setAutoNext(!a.cfg.autoNext())
	}
	if settingSwitchKey(c, "settings-keep-awake", m.SettingsKeepAwake(), m.SettingsKeepAwakeHint(), a.cfg.keepAwake(), false) {
		a.setKeepAwake(!a.cfg.keepAwake())
	}
	sectionHead(c, m.SettingsImposition(), "", nil).Margin(30, 0, 6, 0)
	cf := a.cfg
	if settingSwitchKey(c, "settings-reader-double", m.SettingsDoublePage(), m.SettingsDoublePageHint(), cf.ReaderDouble, false) {
		a.setDouble(!cf.ReaderDouble)
	}
	if settingSwitchKey(c, "settings-reader-first-page", m.SettingsFirstPageAlone(), m.SettingsFirstPageAloneHint(), cf.offsetFirst(), !cf.ReaderDouble) {
		a.setOffsetFirst(!cf.offsetFirst())
	}
	if settingSwitchKey(c, "settings-reader-gap", m.SettingsPageGap(), m.SettingsPageGapHint(), cf.ReaderGap, false) {
		a.setGap(!cf.ReaderGap)
	}
	if settingSwitchKey(c, "settings-reader-crop", m.SettingsCrop(), m.SettingsCropHint(), cf.ReaderCrop, false) {
		a.setCrop(!cf.ReaderCrop)
	}
	if settingSwitchKey(c, "settings-reader-split", m.SettingsSplitWide(), m.SettingsSplitWideHint(), cf.ReaderSplit, false) {
		a.setSplit(!cf.ReaderSplit)
	}
	percents := func(lo, hi int) [][2]string {
		var out [][2]string
		for v := hi; v >= lo; v -= 10 {
			out = append(out, [2]string{strconv.Itoa(v), fmt.Sprintf("%d%%", v)})
		}
		return out
	}
	a.settingPick(c, "settings-filter-brightness", m.SettingsFilterBrightness(), m.SettingsBrightnessHint(), percents(30, 100), strconv.Itoa(cf.bright()), false, func(v string) {
		n, _ := strconv.Atoi(v)
		a.setFilters(n, cf.ReaderWarm, cf.ReaderGray, cf.ReaderInvert)
	}, m.SettingsFilterBrightnessPicker())
	a.settingPick(c, "settings-filter-warmth", m.SettingsFilterWarmth(), m.SettingsWarmthHint(), percents(0, 60), strconv.Itoa(cf.ReaderWarm), false, func(v string) {
		n, _ := strconv.Atoi(v)
		a.setFilters(cf.bright(), n, cf.ReaderGray, cf.ReaderInvert)
	}, m.SettingsFilterWarmthPicker())
	if settingSwitchKey(c, "settings-filter-grayscale", m.SettingsGrayscale(), "", cf.ReaderGray, false) {
		a.setFilters(cf.bright(), cf.ReaderWarm, !cf.ReaderGray, cf.ReaderInvert)
	}
	if settingSwitchKey(c, "settings-filter-invert", m.SettingsInvert(), "", cf.ReaderInvert, false) {
		a.setFilters(cf.bright(), cf.ReaderWarm, cf.ReaderGray, !cf.ReaderInvert)
	}
	sectionHead(c, m.SettingsReaderOperations(), "", nil).Margin(30, 0, 6, 0)
	note := m.SettingsReaderNoteLTR()
	switch a.cfg.reading() {
	case "rtl":
		note = m.SettingsReaderNoteRTL()
	case "strip":
		note = m.SettingsReaderNoteStrip()
	}
	ui.Text(c, note).FontSize(fontSmall).TextColor(t.TextMuted).Margin(0, 0, 6, 0)
	for _, k := range readerKeys {
		name := k.name(m)
		ui.Row(c).Wrap().GapX(24).GapY(8).AlignItems(ui.Center).MinHeight(40).Children(func() {
			ui.Text(c, name).FontSize(fontBody).Grow(1).Basis(140).MinWidth(0)
			ui.Row(c).Wrap().Gap(6).Children(func() {
				for _, key := range k.keys {
					label := key(m)
					ui.Box(c).Height(24).Padding(0, 10).Radius(12).Center().Background(fillColor(t)).Children(func() {
						ui.Text(c, label).FontSize(fontSmall).SingleLine()
					})
				}
			})
		})
	}
}

func (a *app) serverSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	t := c.Theme()
	sectionHead(c, m.SettingsServerCurrent(), "", nil).Margin(30, 0, 6, 0)
	settingRow(c, m.SettingsServerAddress(), serverHost(a.server), func() {
		settingsSoftButton(c, "settings-change-server", m.SettingsServerChange()).OnClick(a.changeServer)
	})
	settingLine(c, func() {
		settingName(c, m.SettingsServerVersion())
		version := a.info.Version
		_, known := api.ServerTooOld(version)
		if !known {
			version += m.SettingsServerVersionUnknown()
		}
		hint := settingHint(c, strings.TrimSpace(a.info.Name+" "+version))
		if !known {
			hint.TextColor(t.Danger)
		}
	}, nil)
	login := a.info.Auth == api.AuthLogin
	auth := m.SettingsServerNoAuth()
	if login {
		auth = m.SettingsServerLogin()
	}
	settingRow(c, m.SettingsServerAuth(), auth, nil)
	settingRow(c, m.SettingsServerLive(), m.SettingsServerLiveHint(), func() {
		dot, state := t.TextMuted, m.SettingsServerDisconnected()
		if a.live {
			dot, state = t.Success, m.SettingsServerConnected()
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dot)
			ui.Text(c, state).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
	})
	if login {
		sectionHead(c, m.SettingsServerAccount(), "", nil).Margin(30, 0, 6, 0)
		settingRow(c, m.SettingsServerSignOut(), m.SettingsServerSignOutHint(), func() {
			if !a.askOut {
				settingsSoftButton(c, "settings-sign-out", m.SettingsServerSignOut()).OnClick(func() { a.askOut = true })
				return
			}
			ui.Row(c).Gap(8).Children(func() {
				settingsSoftButton(c, "settings-sign-out-cancel", m.CommonCancel()).OnClick(func() { a.askOut = false })
				ok := ui.ButtonBase(c.Key("settings-sign-out-confirm")).Label(m.SettingsServerConfirmSignOut()).Height(32).Padding(0, 16).Radius(16).
					Background(t.Text).TextColor(t.Background).Children(func() {
					ui.Text(c, m.SettingsServerConfirmSignOut()).FontSize(fontBody).FontWeight(600).SingleLine()
				})
				ok.OnClick(func() {
					a.askOut = false
					a.signOut()
				})
			})
		})
	}
	sectionHead(c, m.SettingsServerSection(), "", nil).Margin(30, 0, 6, 0)
	ui.Text(c, m.SettingsServerSectionPlaceholder()).
		FontSize(fontBody).LineHeight(20.0 / fontBody).TextColor(t.TextMuted).Wrap()
}

func (a *app) openDataDirectory() {
	if a.shell.openDataDir == nil {
		a.message = a.messages().SettingsDataDirUnavailable()
		return
	}
	open := a.shell.openDataDir
	a.later(func() func() {
		err := open()
		return func() {
			if err != nil {
				a.message = a.messages().SettingsDataDirOpenFailed(errorDetail(a.messages(), err))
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
	a.atLoginErr = a.shell.setOpenAtLogin(a.atLogin)
	if a.atLoginErr != nil {
		a.message = ""
	}
	if a.shell.openAtLogin != nil {
		a.atLogin = a.shell.openAtLogin()
	}
}
