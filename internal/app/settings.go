package app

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
	id       string
	label    func(locales.Messages) string
	navLabel func(locales.Messages) string // 侧栏较窄，必要时单独给短标题
	icon     *ui.SVG
	group    settingsNavGroup
	view     func(*app)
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
	{id: "storage", label: locales.Messages.SettingsTabStorage, icon: iconArchive, group: settingsContentGroup, view: (*app).storageSettings},
	{id: "downloads", label: locales.Messages.SettingsTabDownloads, icon: iconDownloads, group: settingsContentGroup, view: (*app).downloadSettingsView},
	{id: "sources", label: locales.Messages.SettingsTabSources, navLabel: locales.Messages.SettingsNavSources, icon: iconGlobe, group: settingsContentGroup, view: (*app).sourceSettings},
	{id: "tracking", label: locales.Messages.SettingsTabTracking, icon: iconStar, group: settingsContentGroup, view: (*app).trackingSettings},
	{id: tabServer, label: locales.Messages.SettingsTabServer, navLabel: locales.Messages.SettingsNavServer, icon: iconServer, group: settingsServerGroup, view: (*app).serverSettings},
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
	view  func(*app)
}

const (
	pageShikiStorage   = "storage-shiki"
	pageOfflineStorage = "storage-offline"
	pageImageStorage   = "storage-images"
	pageAIStorage      = "storage-ai"
	pageReaderKeys     = "reader-keys"
	pageNSFWMarks      = "nsfw-marks"
)

var settingsPages = map[string]settingsPage{
	pageShikiStorage:   {tab: "storage", label: locales.Messages.SettingsLocalShikiData, view: (*app).storageSettings},
	pageOfflineStorage: {tab: "storage", label: locales.Messages.SettingsOfflineReading, view: (*app).storageSettings},
	pageImageStorage:   {tab: "storage", label: locales.Messages.SettingsStorageImages, view: (*app).storageSettings},
	pageAIStorage:      {tab: "storage", label: locales.Messages.SettingsStorageAI, view: (*app).storageSettings},
	pageReaderKeys:     {tab: "read", label: locales.Messages.SettingsReaderOperations, view: (*app).readerKeysPage},
	pageNSFWMarks:      {tab: "look", label: locales.Messages.SettingsNSFWMarks, view: (*app).nsfwMarksPage},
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
		hov := ui.NewSignal(false)
		b := ui.ButtonBase().Key("settings-back").Label(m.SettingsActionBack()).Tooltip(m.SettingsActionBackTooltip()).Style(
			style.Width(32), style.Height(32), style.Radius(16),
			style.Align(style.Center), style.Justify(style.Center),
			style.Hover(style.Background(rowHover)),
		)
		b.OnHover(hov.Set)
		b.Children(func() {
			animIcon(iconBack, 18, iconAnimOpts{Hovered: hov.Get})
		})
		b.OnClick(act(a.leaveSettings))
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
	for _, tab := range settingsTabs {
		tab := tab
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
		on := live(func() bool { return tab.id == a.shownSettingsTab().id })
		hov := ui.NewSignal(false)
		label := tab.label(m)
		if tab.navLabel != nil {
			label = tab.navLabel(m)
		}
		item := ui.SidebarItem(tab.id, nil, label).Style(
			style.Height(34), style.Padding(0, 12, 0, 12+navGlyphSize+navGlyphGap), style.Radius(itemR),
			style.Checked(style.Background(style.Transparent)),
		)
		item.OnHover(hov.Set)
		item.OnClick(act(func() {
			a.settingsTab = tab.id
			a.settingsPage = ""
		}))
		icon := tab.icon
		item.Children(func() {
			animIcon(icon, navGlyphSize, iconAnimOpts{
				Hovered: hov.Get,
				Active:  on,
				Color:   navGlyphColor(t, false),
			}).Style(style.Position(style.Absolute), style.Left(12), style.Top((34-navGlyphSize)/2))
			ui.Show(on, func() {
				rowSlide("settings-nav", navSelected(t), itemR)
			})
		})
	}
	ui.Spacer()
	a.serverStatus(t, false)
}

func (a *app) settingsView() {
	c := ui.Current()
	m := locales.In(c.Locale())
	type route struct {
		tab, page string
	}
	ui.DynamicOn(live(func() route {
		tab := a.shownSettingsTab()
		_, sub := a.shownSettingsPage()
		p := ""
		if sub {
			p = a.settingsPage
		}
		return route{tab: tab.id, page: p}
	}), func(r route) {
		tab := a.shownSettingsTab()
		page, sub := a.shownSettingsPage()
		key, title, view := tab.id, tab.label(m), tab.view
		if sub {
			key, title, view = tab.id+"/"+a.settingsPage, page.label(m), page.view
		}
		ui.ScrollView().Key("settings-"+key).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Column().Style(style.Padding(shelfTop, shelfRight, 64, pageLeft)).Children(func() {
				settingsTitle(title, tab.label(m), sub, act(func() { a.settingsPage = "" }))
				settingsColumn(func() {
					a.settingsFresh = a.settingsSeen != key
					a.settingsSeen = key
					view(a)
				})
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
			hov := ui.NewSignal(false)
			b := glassButton(ui.ButtonBase().Key("settings-page-back").Label(m.SettingsBackTo(parent)).Tooltip(m.SettingsBackTo(parent)).Style(
				style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center),
			), ui.Untrack(c.Theme), false)
			b.OnHover(hov.Set)
			b.Children(func() {
				glassGlyph(iconBack, 18, iconAnimOpts{Hovered: hov.Get})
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
	if a.shell.touchBar != nil {
		settingsSection("", "", func() {
			a.settingPickLive("settings-browse-touchbar", m.TouchBarBrowseSetting(), m.TouchBarSharedHint(),
				func() [][2]string { return pairs(readerTouchBarOptions(m)) },
				live(a.cfg.browseTouchBar), nil, a.setBrowseTouchBar)
		})
	}
	settingsSection(m.SettingsGeneralStartup(), "", func() {
		startName := forOS(m.SettingsStartAtLoginMac(), m.SettingsStartAtLogin())
		settingSwitchKey("settings-at-login", startName, forOS(m.SettingsStartAtLoginHintMac(), m.SettingsStartAtLoginHint()),
			live(func() bool { return a.atLogin }), nil, func(v bool) {
				a.atLogin = v
				a.setAtLogin()
			})
		settingsShow(live(func() bool { return a.atLoginErr != nil }), func() {
			settingsProblem(m.SettingsStartAtLoginFailed(errorDetail(m, a.atLoginErr)), nil)
		})
		if a.shell.showMenuBar != nil {
			settingSwitchKey("settings-menu-bar-icon", m.SettingsMenuBarIcon(), m.SettingsMenuBarIconHint(),
				live(a.cfg.menuBarIcon), nil, a.setMenuBarIcon)
		}
		a.settingPickLive("settings-close-window", m.SettingsChangeWindowClose(), "",
			func() [][2]string { return pairs(settingsCloseOptions(m)) },
			live(func() string { return closeActions[pick(closeActions, a.cfg.OnClose)].value }),
			nil, func(v string) {
				a.cfg.OnClose = v
				a.saveConfig()
			})
	})
	settingsSection(m.SettingsNotifications(), "", func() {
		settingSwitchKey("settings-chapter-notice", m.SettingsNewChapterNotice(), m.SettingsNewChapterNoticeHint(),
			live(func() bool { return a.cfg.chapterNotice() }), nil, func(v bool) {
				a.cfg.setChapterNotice(v)
				a.saveConfig()
			})
		settingsSub(func() {
			settingSwitchWhy("settings-notice-favorites", m.SettingsNoticeFavorites(), "",
				live(func() bool { return a.cfg.NoticeFavorites }), nil,
				live(func() string { return needsOn(m, a.cfg.chapterNotice(), m.SettingsNewChapterNotice()) }),
				func(v bool) {
					a.cfg.NoticeFavorites = v
					a.saveConfig()
				})
		})
	})
}

func (a *app) lookSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	dark, reduce := ui.Untrack(c.Theme).Dark, kitPrefs().ReduceMotion
	settingsSection(m.SettingsTheme(), "", func() {
		var pickBtn ui.Element
		pickBtn = a.settingPickLive("settings-appearance", m.SettingsAppearance(), "",
			func() [][2]string { return settingsAppearanceOptions(m) },
			live(func() string { return appearances[pick(appearances, a.cfg.Appearance)].value }),
			nil, func(v string) {
				a.cfg.Appearance, a.themeOverride = v, ""
				a.saveConfig()
				at := pickBtn.Bounds()
				a.beginShift(dark, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2}, a.applyAppearance)
			})
		a.appIconSetting()
	})
	a.glassSettings()
	settingsSection(m.SettingsMotion(), "", func() {
		settingSwitchKey("settings-flow-backdrop", m.SettingsFlowBackdrop(), "",
			live(func() bool { return a.cfg.flowBackdrop() }), nil, func(v bool) {
				a.cfg.setFlowBackdrop(v)
				a.saveConfig()
			})
		settingRow(m.SettingsReduceMotion(), forOS(m.SettingsReduceMotionHintMac(), m.SettingsReduceMotionHint()), func() {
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
	cf := a.cfg
	isStrip := live(func() bool { return a.cfg.reading() == "strip" })
	settingsSection(m.SettingsReadingModeSection(), "", func() {
		modes := [][2]string{{"paged", m.SettingsReadingModePaged()}, {"strip", m.SettingsReadingModeStrip()}}
		a.settingPickLive("settings-reading-mode", m.SettingsReadingMode(), "",
			func() [][2]string { return modes },
			live(func() string {
				if a.cfg.reading() == "strip" {
					return "strip"
				}
				return "paged"
			}), nil, func(v string) {
				if v == "paged" {
					v = a.cfg.pagedDir()
				}
				a.cfg.setReading(v)
				a.saveConfig()
			})
		dirs := [][2]string{{"rtl", m.SettingsRightToLeft()}, {"ltr", m.SettingsLeftToRight()}}
		a.settingPickHinted("settings-page-direction", m.SettingsPageDirection(), live(func() string {
			if isStrip() {
				return m.SettingsPageDirectionHintStrip()
			}
			return ""
		}),
			func() [][2]string { return dirs },
			live(func() string { return a.cfg.pagedDir() }),
			isStrip, func(v string) {
				a.cfg.setReading(v)
				a.saveConfig()
			})
		a.settingPickLive("settings-reader-fit", m.SettingsReaderFit(), m.SettingsReaderFitHint(),
			func() [][2]string { return pairs(readerFitOptions(m)) },
			live(func() string { return a.cfg.readerFit() }), nil, a.setFit)
		a.settingPickLive("settings-reader-background", m.SettingsReadingBackground(), "",
			func() [][2]string { return pairs(readerBgOptions(m)) },
			live(func() string { return a.cfg.readerBg() }), nil, a.setReaderBg)
		a.settingPickLive("settings-tap-zones", m.SettingsTapZones(), "",
			func() [][2]string { return pairs(readerTapOptions(m)) },
			live(func() string { return a.cfg.readerTap() }), nil, a.setTapZones)
	})
	settingsSection("", "", func() {
		settingSwitchKey("settings-remember-layout", m.SettingsRememberLayout(), m.SettingsRememberLayoutHint(),
			live(func() bool { return a.cfg.rememberLayout() }), nil, a.setRemember)
		settingsSub(func() {
			settingSwitchWhy("settings-reader-per-device", m.SettingsPerDevice(), "",
				live(func() bool { return a.cfg.ReaderPerDevice }), nil,
				live(func() string { return needsOn(m, a.cfg.rememberLayout(), m.SettingsRememberLayout()) }),
				a.setPerDevice)
		})
		a.layoutIndexRow()
	})
	settingsSection("", "", func() {
		// 双页时这个数按屏计（见 reader.perScreen），单位跟着默认阅读方式走
		double := live(func() bool { return a.cfg.ReaderDouble && a.cfg.reading() != "strip" })
		settingLine(func() {
			settingName(func() string {
				if double() {
					return m.SettingsPreloadScreenCount()
				}
				return m.SettingsPreload()
			})
		}, func() { a.preloadStepper(double) })
		settingSwitchKey("settings-auto-next", m.SettingsAutoNext(), "", live(func() bool { return a.cfg.autoNext() }), nil, a.setAutoNext)
		settingSwitchKey("settings-keep-awake", m.SettingsKeepAwake(), "", live(func() bool { return a.cfg.keepAwake() }), nil, a.setKeepAwake)
		settingSwitchKey("settings-swipe-vertical", m.SettingsSwipeVertical(), m.SettingsSwipeVerticalHint(), live(func() bool { return a.cfg.swipeVertical() }), nil, a.setSwipeVertical)
		a.pageCacheRow()
	})
	settingsSection(m.SettingsImposition(), "", func() {
		settingSwitchKey("settings-reader-double", m.SettingsDoublePage(), "", live(func() bool { return cf.ReaderDouble }), nil, a.setDouble)
		settingsSub(func() {
			settingSwitchWhy("settings-reader-first-page", m.SettingsFirstPageAlone(), "",
				live(func() bool { return cf.offsetFirst() }), nil,
				live(func() string { return needsOn(m, cf.ReaderDouble, m.SettingsDoublePage()) }),
				a.setOffsetFirst)
		})
		settingSwitchKey("settings-reader-gap", m.SettingsPageGap(), "", live(func() bool { return cf.ReaderGap }), nil, a.setGap)
		settingSwitchKey("settings-reader-crop", m.SettingsCrop(), m.SettingsCropHint(), live(func() bool { return cf.ReaderCrop }), nil, a.setCrop)
		settingSwitchKey("settings-reader-split", m.SettingsSplitWide(), m.SettingsSplitWideHint(), live(func() bool { return cf.ReaderSplit }), nil, a.setSplit)
	})
	settingsSection("", "", func() {
		a.settingPickHinted("settings-reader-enhance", m.SettingsReaderEnhance(), live(func() string { return a.readerEnhanceHint(m) }),
			func() [][2]string { return pairs(readerEnhanceOptionsFor(m, a.upscaleInstalled(), cf.readerEnhance())) },
			live(func() string { return cf.readerEnhance() }), nil, a.setEnhance)
		settingsSub(func() {
			settingSwitchWhy("settings-reader-sharpen", m.SettingsReaderSharpen(), m.SettingsReaderSharpenHint(),
				live(func() bool { return cf.readerSharpen() }), nil,
				live(func() string { return needsOn(m, cf.readerEnhance() != enhanceOff, m.SettingsReaderEnhance()) }),
				a.setSharpen)
		})
		bright, warm := float64(cf.bright()), float64(cf.ReaderWarm)
		settingRow(m.SettingsFilterBrightness(), "", func() {
			percentSlider(m.SettingsFilterBrightness(), &bright, 30, 100, nil, func() { a.setFilters(int(bright), cf.ReaderWarm, cf.ReaderGray, cf.ReaderInvert) })
		})
		settingRow(m.SettingsFilterWarmth(), "", func() {
			percentSlider(m.SettingsFilterWarmth(), &warm, 0, 60, nil, func() { a.setFilters(cf.bright(), int(warm), cf.ReaderGray, cf.ReaderInvert) })
		})
		settingSwitchKey("settings-filter-grayscale", m.SettingsGrayscale(), "", live(func() bool { return cf.ReaderGray }), nil, func(v bool) {
			a.setFilters(cf.bright(), cf.ReaderWarm, v, cf.ReaderInvert)
		})
		settingSwitchKey("settings-filter-invert", m.SettingsInvert(), "", live(func() bool { return cf.ReaderInvert }), nil, func(v bool) {
			a.setFilters(cf.bright(), cf.ReaderWarm, cf.ReaderGray, v)
		})
	})
	a.upscaleSettings()
	settingsSection("", "", func() {
		settingsLink("settings-reader-keys", m.SettingsReaderOperations(), "", "", act(func() { a.openSettingsPage(pageReaderKeys) }))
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
	t := ui.Untrack(c.Theme)
	login := a.info.Auth == backend.AuthLogin
	settingsSection(m.SettingsServerCurrent(), "", func() {
		settingRow(m.SettingsServerAddress(), serverHost(m, a.server), func() {
			softButton(m.SettingsServerChange()).OnClick(act(a.changeServer))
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
				hint.Style(style.TextColor(errText(t)))
			}
		}, nil)
		auth := m.SettingsServerNoAuth()
		if login {
			auth = m.SettingsServerLogin()
		}
		settingRow(m.SettingsServerAuth(), auth, nil)
		settingRow(m.SettingsServerLive(), "", func() {
			ui.DynamicOn(live(func() bool { return a.live }), func(on bool) {
				tone, state := toneNeutral, m.SettingsServerDisconnected()
				if on {
					tone, state = toneSuccess, m.SettingsServerConnected()
				}
				kitStatusDot(state, tone)
			})
		})
	})
	if login {
		settingsSection(m.SettingsServerAccount(), "", func() {
			a.changePasswordRow()
			settingRow(m.SettingsSignedIn(), "", func() {
				ui.Show(live(func() bool { return !a.askOut }), func() {
					softButton(m.SettingsServerSignOut()).OnClick(act(func() { a.askOut = true }))
				})
				ui.Show(live(func() bool { return a.askOut }), func() {
					ui.Row().Style(style.Gap(8)).Children(func() {
						softButton(m.CommonCancel()).OnClick(act(func() { a.askOut = false }))
						kitButton(m.SettingsServerConfirmSignOut(), kitButtonOpts{
							Variant: btnPrimary,
							Size:    sizeSM,
						}).Style(style.Padding(0, 16)).OnClick(act(func() {
							a.askOut = false
							a.signOut()
						}))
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
