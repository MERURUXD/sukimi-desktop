package main

import (
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// appVersion 是界面上显示的版本，和 mygo.json 的 version 一致（version_test 核对）。
// mygo.App.Version 只在 mygo build / dev 打包后才有值，直接 go run 和测试里是空的。
const appVersion = "0.1.0"

type settingsTab struct {
	id    string
	label func(locales.Messages) string
	icon  *ui.SVG
	group settingsNavGroup
	view  func(*app, *ui.Context)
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
	settingsAppGroup     settingsNavGroup = iota + 1 // 本机的使用习惯
	settingsContentGroup                             // 书库里的内容从哪来、怎么存
	settingsServerGroup                              // 服务端连接与服务端上的数据
	settingsAboutGroup                               // 关于单独垫底，不带组名
)

func (group settingsNavGroup) label(m locales.Messages) string {
	switch group {
	case settingsContentGroup:
		return m.SettingsDataGroup()
	case settingsServerGroup:
		return m.SettingsServerGroup()
	case settingsAboutGroup:
		return ""
	default:
		return m.SettingsAppGroup()
	}
}

const (
	tabGeneral = "general"
	tabServer  = "server"
)

var settingsTabs = []settingsTab{
	{id: tabGeneral, label: locales.Messages.SettingsTabGeneral, icon: iconSettings, group: settingsAppGroup, view: (*app).generalSettings},
	{id: "look", label: locales.Messages.SettingsTabLook, icon: iconLabPalette, group: settingsAppGroup, view: (*app).lookSettings},
	{id: "read", label: locales.Messages.SettingsTabRead, icon: iconBookOpen, group: settingsAppGroup, view: (*app).readSettings},
	{id: "library", label: locales.Messages.SettingsTabLibrary, icon: iconLibrary, group: settingsContentGroup, view: (*app).librarySettings},
	{id: "downloads", label: locales.Messages.SettingsTabDownloads, icon: iconDownloads, group: settingsContentGroup, view: (*app).downloadSettingsView},
	{id: "sources", label: locales.Messages.SettingsTabSources, icon: iconGlobe, group: settingsContentGroup, view: (*app).sourceSettings},
	{id: "tracking", label: locales.Messages.SettingsTabTracking, icon: iconStar, group: settingsContentGroup, view: (*app).trackingSettings},
	{id: tabServer, label: locales.Messages.SettingsTabServer, icon: iconServer, group: settingsServerGroup, view: (*app).serverSettings},
	{id: "backup", label: locales.Messages.SettingsTabBackup, icon: iconArchive, group: settingsServerGroup, view: (*app).backupSettingsView,
		hidden: lacks[backend.Backups]},
	{id: "sync", label: locales.Messages.SettingsTabSync, icon: iconRefresh, group: settingsServerGroup, view: (*app).syncSettingsView,
		hidden: func(a *app) bool { return a.syncBackend == nil && lacks[backend.Sync](a) }},
	{id: "about", label: locales.Messages.SettingsTabAbout, icon: iconAbout, group: settingsAboutGroup, view: (*app).aboutSettings},
}

// settingsPage 是某一栏下的二级页：低频、成块的内容（参考表、长列表）从栏里移出，栏里只留一行链接。
type settingsPage struct {
	tab   string
	label func(locales.Messages) string
	view  func(*app, *ui.Context)
}

const (
	pageReaderKeys = "reader-keys"
	pageNSFWMarks  = "nsfw-marks"
)

var settingsPages = map[string]settingsPage{
	pageReaderKeys: {tab: "read", label: locales.Messages.SettingsReaderOperations, view: (*app).readerKeysPage},
	pageNSFWMarks:  {tab: "look", label: locales.Messages.SettingsNSFWMarks, view: (*app).nsfwMarksPage},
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

// shownSettingsPage 是当前栏下打开着的二级页；换了栏就作废。
func (a *app) shownSettingsPage() (settingsPage, bool) {
	p, ok := settingsPages[a.settingsPage]
	if !ok || p.tab != a.shownSettingsTab().id {
		return settingsPage{}, false
	}
	return p, true
}

func (a *app) openSettingsPage(id string) { a.settingsPage = id }

// settingsBackStep 是设置里的「返回」：二级页先回到所在的栏，栏里再退出设置。
func (a *app) settingsBackStep() {
	if _, ok := a.shownSettingsPage(); ok {
		a.settingsPage = ""
		return
	}
	a.leaveSettings()
}

func (a *app) leaveSettings() {
	a.settingsPage = ""
	a.section = a.settingsBack
	if a.section == "" || a.section == sectionSettings {
		a.section = sectionLib
	}
}

func (a *app) settingsHead(themeToggle bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	// 右边留 10：切换按钮和主侧栏顶行那颗在同一个位置，进出设置不挪动
	ui.Row().Style(style.Height(32), style.Gap(4), style.Padding(0, 10, 0, 8), style.Align(style.Center)).Children(func() {
		b := ui.ButtonBase().Key("settings-back").Label(m.SettingsActionBack()).Tooltip(m.SettingsActionBackTooltip()).Size(32, 32).Style(style.Radius(16), style.Align(style.Center), style.Justify(style.Center))
		b.Children(func() {
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			animIcon(iconBack, 18, iconAnimOpts{Hovered: b.Hovered()})
		})
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if b.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			b.Background(rowHover)
		}
		b.OnClick(a.leaveSettings)
		ui.Text(m.SettingsTitle()).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold))
		ui.Spacer()
		if themeToggle {
			a.themeToggle()
		}
	})
}

func (a *app) settingsNav(t *ui.Theme) {
	c := ui.Current()
	m := locales.In(c.Locale())
	var group settingsNavGroup
	focused := a.mainNav.Focused()
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, tab := range settingsTabs {
		if !tab.shown(a) {
			continue
		}
		if tab.group != group {
			if group != 0 && tab.group.label(m) == "" {
				ui.Box().Style(style.Height(12))
			}
			group = tab.group
			if s := group.label(m); s != "" {
				navGroup(t, s)
			}
		}
		// 图标同主侧栏：绝对定位画在左内边距里，文字从图标右边起
		item := ui.SidebarItem(tab.id, nil, tab.label(m)).Style(style.Height(34), style.Padding(0, 12, 0, 12+navGlyphSize+navGlyphGap), style.Radius(itemR))
		on := tab.id == a.shownSettingsTab().id
		if on {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			item.Background(style.Transparent)
		}
		// TODO(mygo 1.0): this handler changes a.settingsPage, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		item.OnClick(func() {
			a.settingsPage = ""
		})
		icon := tab.icon
		item.Children(func() {
			// TODO(mygo 1.0): animIcon no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			animIcon(icon, navGlyphSize, iconAnimOpts{Hovered: item.Hovered(), Active: on, Color: navGlyphColor(t, on && focused)}).
				Style(style.Position(style.Absolute), style.Left(12), style.Top((34-navGlyphSize)/2))
			if on {
				rowSlide("settings-nav", navSelected(t), itemR)
			}
		})
	}
	ui.Spacer()
	a.serverStatus(t, false)
}

func (a *app) settingsView() {
	c := ui.Current()
	m := locales.In(c.Locale())
	tab := a.shownSettingsTab()
	page, sub := a.shownSettingsPage()
	key, title, view := tab.id, tab.label(m), tab.view
	if sub {
		key, title, view = tab.id+"/"+a.settingsPage, page.label(m), page.view
	}
	ui.ScrollView().Key("settings-"+key).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().Style(style.Padding(shelfTop, shelfRight, 64, pageLeft)).Children(func() {
			settingsTitle(title, tab.label(m), sub, func() { a.settingsPage = "" })
			settingsColumn(func() {
				// 切到这个分栏的第一帧：分栏进来时重读服务端，别处改过的能看到
				a.settingsFresh = a.settingsSeen != key
				a.settingsSeen = key
				view(a)
			})
		})
	})
}

// settingsTitle 是一栏的大标题；二级页在标题左边带返回所在栏的按钮，读屏与悬停说出回到哪一栏。
func settingsTitle(title, parent string, sub bool, back func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		if sub {
			b := glassButton(ui.ButtonBase().Key("settings-page-back").Label(m.SettingsBackTo(parent)).Tooltip(m.SettingsBackTo(parent)).
				Size(ctrlH, ctrlH).Style(style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center)), c.Theme(), false)
			b.Children(func() {
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				animIcon(iconBack, 18, iconAnimOpts{Hovered: b.Hovered()})
			}).OnClick(back)
		}
		ui.Text(title).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.MinWidth(0))
	})
}

func (a *app) generalSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.hasLanguagePicker() {
		settingsSection("", "", func() { a.languageSetting() })
	}
	settingsSection(m.SettingsGeneralStartup(), "", func() {
		startName := forOS(m.SettingsStartAtLoginMac(), m.SettingsStartAtLogin())
		settingRow(startName, forOS(m.SettingsStartAtLoginHintMac(), m.SettingsStartAtLoginHint()), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if toggle(&a.atLogin).Label(startName).Changed() {
				a.setAtLogin()
			}
		})
		if a.atLoginErr != nil {
			settingsProblem(m.SettingsStartAtLoginFailed(errorDetail(m, a.atLoginErr)), nil)
		}
		a.settingPick("settings-close-window", m.SettingsChangeWindowClose(), "", pairs(settingsCloseOptions(m)), closeActions[pick(closeActions, a.cfg.OnClose)].value, false, func(v string) {
			a.cfg.OnClose = v
			a.saveConfig()
		})
	})
	settingsSection(m.SettingsNotifications(), "", func() {
		settingRow(m.SettingsNewChapterNotice(), m.SettingsNewChapterNoticeHint(), func() {
			on := a.cfg.chapterNotice()
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if toggle(&on).Label(m.SettingsNewChapterNotice()).Changed() {
				a.cfg.setChapterNotice(on)
				a.saveConfig()
			}
		})
		settingsSub(func() {
			if settingSwitchWhy("settings-notice-favorites", m.SettingsNoticeFavorites(), m.SettingsNoticeFavoritesHint(), a.cfg.NoticeFavorites, false,
				needsOn(m, a.cfg.chapterNotice(), m.SettingsNewChapterNotice())) {
				a.cfg.NoticeFavorites = !a.cfg.NoticeFavorites
				a.saveConfig()
			}
		})
	})
}

func (a *app) lookSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	dark, reduce := c.Theme().Dark, c.Preferences().ReduceMotion
	settingsSection(m.SettingsTheme(), "", func() {
		// 选项的回调在下一次输入时才跑，那时 at 已是这次构建的按钮位置；过渡从按钮中心扩散开
		var at ui.Rect
		at = a.settingPick("settings-appearance", m.SettingsAppearance(), "", settingsAppearanceOptions(m), appearances[pick(appearances, a.cfg.Appearance)].value, false, func(v string) {
			// 在设置里选了，侧栏按钮临时换的那一下就作废（再选「跟随系统」是真的回到跟系统）
			a.cfg.Appearance, a.themeOverride = v, ""
			a.saveConfig()
			a.beginShift(dark, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2})
			a.applyAppearance()
		}).Bounds()
		a.appIconSetting()
	})
	a.glassSettings()
	settingsSection(m.SettingsMotion(), "", func() {
		settingRow(m.SettingsFlowBackdrop(), "", func() {
			on := a.cfg.flowBackdrop()
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if toggle(&on).Label(m.SettingsFlowBackdrop()).Changed() {
				a.cfg.setFlowBackdrop(on)
				a.saveConfig()
			}
		})
		settingRow(m.SettingsReduceMotion(), forOS(m.SettingsReduceMotionHintMac(), m.SettingsReduceMotionHint()), func() {
			// TODO(mygo 1.0): .TextColor(kitTokens().InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.SettingsFollowSystem()).Style(style.FontSize(fontBody), style.TextColor(kitTokens().InkSecondary))
		})
	})
	a.nsfwSettings()
}

type shortcutText func(locales.Messages) string

func shortcutKey(key string) shortcutText {
	return func(locales.Messages) string { return key }
}

func shortcutPageKeys(m locales.Messages) string {
	return m.SettingsKeyPageUp() + " / " + m.SettingsKeyPageDown()
}
func shortcutShiftSpace(m locales.Messages) string { return "Shift + " + m.SettingsKeySpace() }
func shortcutCtrlWheel(m locales.Messages) string {
	return zoomKeyName() + " + " + m.SettingsKeyWheel()
}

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

func (a *app) readSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	strip := a.cfg.reading() == "strip"
	cf := a.cfg
	settingsSection(m.SettingsReadingModeSection(), "", func() {
		modes := [][2]string{{"paged", m.SettingsReadingModePaged()}, {"strip", m.SettingsReadingModeStrip()}}
		mode := "paged"
		if strip {
			mode = "strip"
		}
		a.settingPick("settings-reading-mode", m.SettingsReadingMode(), "", modes, mode, false, func(v string) {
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
		a.settingPick("settings-page-direction", m.SettingsPageDirection(), hint, dirs, a.cfg.pagedDir(), strip, func(v string) {
			a.cfg.setReading(v)
			a.saveConfig()
		})
		a.settingPick("settings-reader-fit", m.SettingsReaderFit(), m.SettingsReaderFitHint(), pairs(readerFitOptions(m)), a.cfg.readerFit(), false, a.setFit)
		a.settingPick("settings-reader-background", m.SettingsReadingBackground(), "", pairs(readerBgOptions(m)), a.cfg.readerBg(), false, a.setReaderBg)
		a.settingPick("settings-tap-zones", m.SettingsTapZones(), "", pairs(readerTapOptions(m)), a.cfg.readerTap(), false, a.setTapZones)
	})
	settingsSection("", "", func() {
		if settingSwitchKey("settings-remember-layout", m.SettingsRememberLayout(), m.SettingsRememberLayoutHint(), a.cfg.rememberLayout(), false) {
			a.setRemember(!a.cfg.rememberLayout())
		}
		settingsSub(func() {
			if settingSwitchWhy("settings-reader-per-device", m.SettingsPerDevice(), "", a.cfg.ReaderPerDevice, false,
				needsOn(m, a.cfg.rememberLayout(), m.SettingsRememberLayout())) {
				a.setPerDevice(!a.cfg.ReaderPerDevice)
			}
		})
		a.layoutIndexRow()
	})
	settingsSection("", "", func() {
		// 双页时这个数按屏计（见 reader.perScreen），单位跟着默认阅读方式走
		double := a.cfg.ReaderDouble && !strip
		label := m.SettingsPreload()
		if double {
			label = m.SettingsPreloadScreenCount()
		}
		settingRow(label, "", func() { a.preloadStepper(double) })
		if settingSwitchKey("settings-auto-next", m.SettingsAutoNext(), "", a.cfg.autoNext(), false) {
			a.setAutoNext(!a.cfg.autoNext())
		}
		if settingSwitchKey("settings-keep-awake", m.SettingsKeepAwake(), "", a.cfg.keepAwake(), false) {
			a.setKeepAwake(!a.cfg.keepAwake())
		}
		a.pageCacheRow()
	})
	settingsSection(m.SettingsImposition(), "", func() {
		if settingSwitchKey("settings-reader-double", m.SettingsDoublePage(), "", cf.ReaderDouble, false) {
			a.setDouble(!cf.ReaderDouble)
		}
		settingsSub(func() {
			if settingSwitchWhy("settings-reader-first-page", m.SettingsFirstPageAlone(), "", cf.offsetFirst(), false, needsOn(m, cf.ReaderDouble, m.SettingsDoublePage())) {
				a.setOffsetFirst(!cf.offsetFirst())
			}
		})
		if settingSwitchKey("settings-reader-gap", m.SettingsPageGap(), "", cf.ReaderGap, false) {
			a.setGap(!cf.ReaderGap)
		}
		if settingSwitchKey("settings-reader-crop", m.SettingsCrop(), m.SettingsCropHint(), cf.ReaderCrop, false) {
			a.setCrop(!cf.ReaderCrop)
		}
		if settingSwitchKey("settings-reader-split", m.SettingsSplitWide(), m.SettingsSplitWideHint(), cf.ReaderSplit, false) {
			a.setSplit(!cf.ReaderSplit)
		}
	})
	settingsSection("", "", func() {
		a.settingPick("settings-reader-enhance", m.SettingsReaderEnhance(), m.SettingsReaderEnhanceHint(),
			pairs(readerEnhanceOptionsFor(m, a.upscaleInstalled(), cf.readerEnhance())), cf.readerEnhance(), false, a.setEnhance)
		settingsSub(func() {
			if settingSwitchWhy("settings-reader-sharpen", m.SettingsReaderSharpen(), m.SettingsReaderSharpenHint(), cf.readerSharpen(), false,
				needsOn(m, cf.readerEnhance() != enhanceOff, m.SettingsReaderEnhance())) {
				a.setSharpen(!cf.readerSharpen())
			}
		})
		bright, warm := float64(cf.bright()), float64(cf.ReaderWarm)
		settingRow(m.SettingsFilterBrightness(), "", func() {
			percentSlider(m.SettingsFilterBrightness(), &bright, 30, 100, func() { a.setFilters(int(bright), cf.ReaderWarm, cf.ReaderGray, cf.ReaderInvert) })
		})
		settingRow(m.SettingsFilterWarmth(), "", func() {
			percentSlider(m.SettingsFilterWarmth(), &warm, 0, 60, func() { a.setFilters(cf.bright(), int(warm), cf.ReaderGray, cf.ReaderInvert) })
		})
		if settingSwitchKey("settings-filter-grayscale", m.SettingsGrayscale(), "", cf.ReaderGray, false) {
			a.setFilters(cf.bright(), cf.ReaderWarm, !cf.ReaderGray, cf.ReaderInvert)
		}
		if settingSwitchKey("settings-filter-invert", m.SettingsInvert(), "", cf.ReaderInvert, false) {
			a.setFilters(cf.bright(), cf.ReaderWarm, cf.ReaderGray, !cf.ReaderInvert)
		}
	})
	a.upscaleSettings()
	settingsSection("", "", func() {
		settingsLink("settings-reader-keys", m.SettingsReaderOperations(), "", "", func() { a.openSettingsPage(pageReaderKeys) })
	})
}

// readerKeysPage 是阅读器的快捷键与手势一览：只读的参考表，随默认翻页方向说明方向键。
func (a *app) readerKeysPage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	note := m.SettingsReaderNoteLTR()
	switch a.cfg.reading() {
	case "rtl":
		note = m.SettingsReaderNoteRTL()
	case "strip":
		note = m.SettingsReaderNoteStrip()
	}
	settingsSection("", note, func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, k := range readerKeys {
			name := k.name(m)
			settingLine(func() { settingName(name) }, func() {
				ui.Row().Style(style.Wrap(true), style.Gap(6), style.Shrink(1)).Children(func() {
					for _, key := range k.keys {
						kitKeycap(key(m))
					}
				})
			})
		}
	})
}

func (a *app) serverSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := c.Theme()
	login := a.info.Auth == backend.AuthLogin
	settingsSection(m.SettingsServerCurrent(), "", func() {
		settingRow(m.SettingsServerAddress(), serverHost(m, a.server), func() {
			// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
			softButton(m.SettingsServerChange()).OnClick(a.changeServer)
		})
		settingLine(func() {
			settingName(m.SettingsServerVersion())
			version := a.info.Version
			known := version != "" && !a.info.VersionUnknown
			if !known {
				version += m.SettingsServerVersionUnknown()
			}
			hint := settingHint(strings.TrimSpace(a.info.Name + " " + version))
			if !known {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				hint.TextColor(errText(t))
			}
		}, nil)
		auth := m.SettingsServerNoAuth()
		if login {
			auth = m.SettingsServerLogin()
		}
		settingRow(m.SettingsServerAuth(), auth, nil)
		settingRow(m.SettingsServerLive(), "", func() {
			tone, state := toneNeutral, m.SettingsServerDisconnected()
			if a.live {
				tone, state = toneSuccess, m.SettingsServerConnected()
			}
			kitStatusDot(state, tone)
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if login {
		settingsSection(m.SettingsServerAccount(), "", func() {
			a.changePasswordRow()
			settingRow(m.SettingsSignedIn(), "", func() {
				if !a.askOut {
					// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
					softButton(m.SettingsServerSignOut()).OnClick(func() { a.askOut = true })
					return
				}
				ui.Row().Style(style.Gap(8)).Children(func() {
					// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
					softButton(m.CommonCancel()).OnClick(func() { a.askOut = false })
					// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
					kitButton(m.SettingsServerConfirmSignOut(), kitButtonOpts{
						Variant: btnPrimary,
						Size:    sizeSM,
					}).Style(style.Padding(0, 16)).OnClick(func() {
						a.askOut = false
						a.signOut()
					})
				})
			})
		})
	}
	a.usersSection()
	a.serverConfSettings()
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
