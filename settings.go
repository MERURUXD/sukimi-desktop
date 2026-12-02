package main

import (
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// appVersion 是界面上显示的版本，和 mygo.json 的 version 一致（version_test 核对）。
// mygo.App.Version 只在 mygo build / dev 打包后才有值，直接 go run 和测试里是空的。
const appVersion = "0.1.0"

type settingsTab struct {
	id    string
	label func(locales.Messages) string
	group settingsNavGroup
	view  func(*app, *ui.Context)
	items []string
	// hidden 为真时不列这一栏：连着的服务端没有这项功能。
	hidden func(*app) bool
}

// lacks 是已经连上、服务端却没有这个可选接口；没连上时照常列出，界面同以前一样。
func lacks[T any](a *app) bool {
	if a.conn == nil {
		return false
	}
	_, ok := a.conn.(T)
	return !ok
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
	{id: tabGeneral, label: locales.Messages.SettingsTabGeneral, group: settingsAppGroup, view: (*app).generalSettings},
	{id: "look", label: locales.Messages.SettingsTabLook, group: settingsAppGroup, view: (*app).lookSettings},
	{id: "read", label: locales.Messages.SettingsTabRead, group: settingsAppGroup, view: (*app).readSettings},
	{id: "library", label: locales.Messages.SettingsTabLibrary, group: settingsDataGroup, view: (*app).librarySettings},
	{id: "downloads", label: locales.Messages.SettingsTabDownloads, group: settingsDataGroup, view: (*app).downloadSettingsView},
	{id: "sources", label: locales.Messages.SettingsTabSources, group: settingsDataGroup, view: (*app).sourceSettings},
	{id: "backup", label: locales.Messages.SettingsTabBackup, group: settingsDataGroup, view: (*app).backupSettingsView,
		hidden: lacks[backend.Backups]},
	{id: "sync", label: locales.Messages.SettingsTabSync, group: settingsDataGroup, view: (*app).syncSettingsView,
		hidden: func(a *app) bool { return a.syncBackend == nil && lacks[backend.Sync](a) }},
	{id: "tracking", label: locales.Messages.SettingsTabTracking, group: settingsDataGroup, view: (*app).trackingSettings},
	{id: tabServer, label: locales.Messages.SettingsTabServer, group: settingsServerGroup, view: (*app).serverSettings},
	{id: "about", label: locales.Messages.SettingsTabAbout, group: settingsServerGroup, view: (*app).aboutSettings},
}

func currentSettingsTab(id string) settingsTab {
	for _, t := range settingsTabs {
		if t.id == id {
			return t
		}
	}
	return settingsTabs[0]
}

func (t settingsTab) shown(a *app) bool { return t.hidden == nil || !t.hidden(a) }

// shownSettingsTab 是要显示的分栏：记着的那一栏在这台服务端上不列时回到第一栏。
func (a *app) shownSettingsTab() settingsTab {
	if t := currentSettingsTab(a.settingsTab); t.shown(a) {
		return t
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
		if !tab.shown(a) {
			continue
		}
		if tab.group != group {
			group = tab.group
			navGroup(c, t, group.label(m))
		}
		item := ui.SidebarItem(c, tab.id, nil, tab.label(m)).Height(34).Padding(0, 12).Radius(itemR)
		if tab.id == a.shownSettingsTab().id {
			item.Background(ui.Transparent).Children(func() { rowSlide(c, "settings-nav", navSelected(t), itemR) })
		}
	}
	ui.Spacer(c)
	a.serverStatus(c, t, false)
}

func (a *app) settingsView(c *ui.Context) {
	m := locales.In(c.Locale())
	t, tab := c.Theme(), a.shownSettingsTab()
	label := tab.label(m)
	ui.Scroll(c.Key("settings-" + tab.id)).Fill().Children(func() {
		ui.Column(c).Padding(shelfTop, shelfRight, 64, pageLeft).Children(func() {
			ui.Column(c).Children(func() {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Text(c, label).FontSize(fontPage).Bold()
					if tab.view == nil {
						ui.Box(c).Height(22).Padding(0, 10).Radius(11).Center().Background(fillColor(t)).Children(func() {
							ui.Text(c, m.SettingsTodoBadge()).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
						})
					}
				})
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

func (a *app) generalSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	sectionHead(c, m.SettingsGeneralStartup(), "", nil).Margin(30, 0, 6, 0)
	settingRow(c, m.SettingsStartAtLogin(), m.SettingsStartAtLoginHint(), func() {
		if toggle(c.Key("settings-start-at-login"), &a.atLogin).Label(m.SettingsStartAtLogin()).Changed() {
			a.setAtLogin()
		}
	})
	if a.atLoginErr != nil {
		problemLine(c, m.SettingsStartAtLoginFailed(errorDetail(m, a.atLoginErr)), nil)
	}
	a.settingPick(c, "settings-close-window", m.SettingsChangeWindowClose(), "", pairs(settingsCloseOptions(m)), closeActions[pick(closeActions, a.cfg.OnClose)].value, false, func(v string) {
		a.cfg.OnClose = v
		a.saveConfig()
	})
	sectionHead(c, m.SettingsNotifications(), "", nil).Margin(30, 0, 6, 0)
	settingRow(c, m.SettingsNewChapterNotice(), m.SettingsNewChapterNoticeHint(), func() {
		on := a.cfg.chapterNotice()
		if toggle(c.Key("settings-chapter-notice"), &on).Label(m.SettingsNewChapterNotice()).Changed() {
			a.cfg.setChapterNotice(on)
			a.saveConfig()
		}
	})
	if settingSwitchKey(c, "settings-notice-favorites", m.SettingsNoticeFavorites(), m.SettingsNoticeFavoritesHint(), a.cfg.NoticeFavorites, !a.cfg.chapterNotice()) {
		a.cfg.NoticeFavorites = !a.cfg.NoticeFavorites
		a.saveConfig()
	}
}

func (a *app) lookSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	a.languageSetting(c)
	sectionHead(c, m.SettingsTheme(), "", nil).Margin(30, 0, 6, 0)
	dark, reduce := c.Theme().Dark, c.Preferences().ReduceMotion
	// 选项的回调在下一次输入时才跑，那时 at 已是这次构建的按钮位置；过渡从按钮中心扩散开
	var at ui.Rect
	at = a.settingPick(c, "settings-appearance", m.SettingsAppearance(), "", settingsAppearanceOptions(m), appearances[pick(appearances, a.cfg.Appearance)].value, false, func(v string) {
		// 在设置里选了，侧栏按钮临时换的那一下就作废（再选「跟随系统」是真的回到跟系统）
		a.cfg.Appearance, a.themeOverride = v, ""
		a.saveConfig()
		a.beginShift(dark, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2})
		a.applyAppearance()
	}).Bounds()
	a.appIconSetting(c)
	a.glassSettings(c)
	sectionHead(c, m.SettingsMotion(), "", nil).Margin(30, 0, 6, 0)
	settingRow(c, m.SettingsFlowBackdrop(), "", func() {
		on := a.cfg.flowBackdrop()
		if toggle(c.Key("settings-flow-backdrop"), &on).Label(m.SettingsFlowBackdrop()).Changed() {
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
	{locales.Messages.SettingsKeyCompareOriginal, []shortcutText{locales.Messages.SettingsKeyHoldO}},
	{locales.Messages.SettingsKeyExitReader, []shortcutText{shortcutKey("Esc")}},
}

func (a *app) readSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	t := c.Theme()
	strip := a.cfg.reading() == "strip"
	sectionHead(c, m.SettingsReadingModeSection(), "", nil).Margin(30, 0, 6, 0)
	modes := [][2]string{{"paged", m.SettingsReadingModePaged()}, {"strip", m.SettingsReadingModeStrip()}}
	mode := "paged"
	if strip {
		mode = "strip"
	}
	a.settingPick(c, "settings-reading-mode", m.SettingsReadingMode(), "", modes, mode, false, func(v string) {
		if v == "paged" {
			v = a.cfg.pagedDir()
		}
		a.cfg.setReading(v)
		a.saveConfig()
	})
	hint := ""
	if strip {
		hint = m.SettingsPageDirectionHintStrip()
	}
	dirs := [][2]string{{"rtl", m.SettingsRightToLeft()}, {"ltr", m.SettingsLeftToRight()}}
	a.settingPick(c, "settings-page-direction", m.SettingsPageDirection(), hint, dirs, a.cfg.pagedDir(), strip, func(v string) {
		a.cfg.setReading(v)
		a.saveConfig()
	})
	a.settingPick(c, "settings-reader-fit", m.SettingsReaderFit(), m.SettingsReaderFitHint(), pairs(readerFitOptions(m)), a.cfg.readerFit(), false, a.setFit)
	if settingSwitchKey(c, "settings-remember-layout", m.SettingsRememberLayout(), m.SettingsRememberLayoutHint(), a.cfg.rememberLayout(), false) {
		a.setRemember(!a.cfg.rememberLayout())
	}
	if settingSwitchKey(c, "settings-reader-per-device", m.SettingsPerDevice(), "", a.cfg.ReaderPerDevice, !a.cfg.rememberLayout()) {
		a.setPerDevice(!a.cfg.ReaderPerDevice)
	}
	a.layoutIndexRow(c)
	a.settingPick(c, "settings-reader-background", m.SettingsReadingBackground(), "", pairs(readerBgOptions(m)), a.cfg.readerBg(), false, a.setReaderBg)
	a.settingPick(c, "settings-tap-zones", m.SettingsTapZones(), "", pairs(readerTapOptions(m)), a.cfg.readerTap(), false, a.setTapZones)
	// 双页时这个数按屏计（见 reader.perScreen），单位跟着默认阅读方式走
	double := a.cfg.ReaderDouble && !strip
	label := m.SettingsPreload()
	if double {
		label = m.SettingsPreloadScreenCount()
	}
	settingRow(c, label, "", func() { a.preloadStepper(c, double) })
	if settingSwitchKey(c, "settings-auto-next", m.SettingsAutoNext(), "", a.cfg.autoNext(), false) {
		a.setAutoNext(!a.cfg.autoNext())
	}
	if settingSwitchKey(c, "settings-keep-awake", m.SettingsKeepAwake(), "", a.cfg.keepAwake(), false) {
		a.setKeepAwake(!a.cfg.keepAwake())
	}
	a.pageCacheRow(c)
	sectionHead(c, m.SettingsImposition(), "", nil).Margin(30, 0, 6, 0)
	cf := a.cfg
	if settingSwitchKey(c, "settings-reader-double", m.SettingsDoublePage(), "", cf.ReaderDouble, false) {
		a.setDouble(!cf.ReaderDouble)
	}
	if settingSwitchKey(c, "settings-reader-first-page", m.SettingsFirstPageAlone(), "", cf.offsetFirst(), !cf.ReaderDouble) {
		a.setOffsetFirst(!cf.offsetFirst())
	}
	if settingSwitchKey(c, "settings-reader-gap", m.SettingsPageGap(), "", cf.ReaderGap, false) {
		a.setGap(!cf.ReaderGap)
	}
	if settingSwitchKey(c, "settings-reader-crop", m.SettingsCrop(), m.SettingsCropHint(), cf.ReaderCrop, false) {
		a.setCrop(!cf.ReaderCrop)
	}
	if settingSwitchKey(c, "settings-reader-split", m.SettingsSplitWide(), m.SettingsSplitWideHint(), cf.ReaderSplit, false) {
		a.setSplit(!cf.ReaderSplit)
	}
	a.settingPick(c, "settings-reader-enhance", m.SettingsReaderEnhance(), m.SettingsReaderEnhanceHint(),
		pairs(readerEnhanceOptionsFor(m, a.upscaleInstalled(), cf.readerEnhance())), cf.readerEnhance(), false, a.setEnhance)
	if settingSwitchKey(c, "settings-reader-sharpen", m.SettingsReaderSharpen(), m.SettingsReaderSharpenHint(), cf.readerSharpen(), cf.readerEnhance() == enhanceOff) {
		a.setSharpen(!cf.readerSharpen())
	}
	bright, warm := float64(cf.bright()), float64(cf.ReaderWarm)
	settingRow(c, m.SettingsFilterBrightness(), "", func() {
		percentSlider(c, m.SettingsFilterBrightness(), &bright, 30, 100, func() { a.setFilters(int(bright), cf.ReaderWarm, cf.ReaderGray, cf.ReaderInvert) })
	})
	settingRow(c, m.SettingsFilterWarmth(), "", func() {
		percentSlider(c, m.SettingsFilterWarmth(), &warm, 0, 60, func() { a.setFilters(cf.bright(), int(warm), cf.ReaderGray, cf.ReaderInvert) })
	})
	if settingSwitchKey(c, "settings-filter-grayscale", m.SettingsGrayscale(), "", cf.ReaderGray, false) {
		a.setFilters(cf.bright(), cf.ReaderWarm, !cf.ReaderGray, cf.ReaderInvert)
	}
	if settingSwitchKey(c, "settings-filter-invert", m.SettingsInvert(), "", cf.ReaderInvert, false) {
		a.setFilters(cf.bright(), cf.ReaderWarm, cf.ReaderGray, !cf.ReaderInvert)
	}
	a.upscaleSettings(c)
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
	settingRow(c, m.SettingsServerAddress(), serverHost(m, a.server), func() {
		settingsSoftButton(c, "settings-change-server", m.SettingsServerChange()).OnClick(a.changeServer)
	})
	settingLine(c, func() {
		settingName(c, m.SettingsServerVersion())
		version := a.info.Version
		known := version != "" && !a.info.VersionUnknown
		if !known {
			version += m.SettingsServerVersionUnknown()
		}
		hint := settingHint(c, strings.TrimSpace(a.info.Name+" "+version))
		if !known {
			hint.TextColor(errText(t))
		}
	}, nil)
	login := a.info.Auth == backend.AuthLogin
	auth := m.SettingsServerNoAuth()
	if login {
		auth = m.SettingsServerLogin()
	}
	settingRow(c, m.SettingsServerAuth(), auth, nil)
	settingRow(c, m.SettingsServerLive(), "", func() {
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
		settingRow(c, m.SettingsServerSignOut(), "", func() {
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
	a.marksImportSettings(c)
	sectionHead(c, m.SettingsServerSection(), "", nil).Margin(30, 0, 6, 0)
	ui.Text(c, m.SettingsServerSectionPlaceholder()).
		FontSize(fontBody).LineHeight(20.0 / fontBody).TextColor(t.TextMuted).Wrap()
}

func (a *app) openDataDirectory() {
	if a.shell.openDataDir == nil {
		a.fail(a.messages().SettingsDataDirUnavailable())
		return
	}
	open := a.shell.openDataDir
	a.later(func() func() {
		err := open()
		return func() {
			if err != nil {
				a.fail(a.messages().SettingsDataDirOpenFailed(errorDetail(a.messages(), err)))
			} else {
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
	if a.shell.openAtLogin != nil {
		a.atLogin = a.shell.openAtLogin()
	}
}
