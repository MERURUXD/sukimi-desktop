package main

import (
	"errors"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

func settingsCloseOptions(m locales.Messages) []option {
	return []option{
		{value: "tray", label: m.SettingsCloseToTray()},
		{value: "quit", label: m.SettingsCloseQuit()},
	}
}

func settingsAppearanceLabels(m locales.Messages) []string {
	return []string{m.SettingsAppearanceSystem(), m.SettingsAppearanceLight(), m.SettingsAppearanceDark()}
}

func settingsUpdateIntervalLabel(m locales.Messages, value string) string {
	switch value {
	case "0":
		return m.SettingsDisabledLabel()
	case "24":
		return m.SettingsDaily()
	case "168":
		return m.SettingsUpdateWeekly()
	case "48", "72":
		n, _ := strconv.Atoi(value)
		return m.SettingsUpdateEveryDays(n / 24)
	default:
		n, _ := strconv.ParseFloat(value, 64)
		if n == float64(int(n)) {
			return m.SettingsUpdateEveryHours(int(n))
		}
		return m.SettingsUpdateEveryHoursDecimal(strconv.FormatFloat(n, 'f', -1, 64))
	}
}

func settingsConversionFormatLabel(m locales.Messages, mime string) string {
	switch mime {
	case "image/png":
		return "PNG"
	case "image/jpeg":
		return "JPEG"
	case "image/webp":
		return "WebP"
	case "image/avif":
		return "AVIF"
	case "image/heif":
		return "HEIF"
	case "image/gif":
		return "GIF"
	case "default":
		return m.SettingsConversionOtherFormats()
	default:
		return strings.TrimPrefix(mime, "image/")
	}
}

func settingsReaderKeyName(m locales.Messages, name string) string {
	switch name {
	case "分页里翻页":
		return m.SettingsKeyPagedTurn()
	case "长条里翻页":
		return m.SettingsKeyStripTurn()
	case "往回翻":
		return m.SettingsKeyBack()
	case "上一话 / 下一话":
		return m.SettingsKeyChapter()
	case "分页、长条互换":
		return m.SettingsKeyMode()
	case "切换缩放适配":
		return m.SettingsKeyFit()
	case "切换翻页方向":
		return m.SettingsKeyDirection()
	case "全屏":
		return m.SettingsKeyFullscreen()
	case "本页书签（双页时页码小的一页）":
		return m.SettingsKeyBookmarkSmall()
	case "双页时页码大的一页书签":
		return m.SettingsKeyBookmarkLarge()
	case "缩放（翻页后恢复整页）":
		return m.SettingsKeyZoom()
	case "长条里调宽度":
		return m.SettingsKeyStripWidth()
	case "放大后移动":
		return m.SettingsKeyPan()
	case "退出阅读器":
		return m.SettingsKeyExitReader()
	default:
		return name
	}
}

func settingsReaderKeyChip(m locales.Messages, key string) string {
	switch key {
	case "空格":
		return m.SettingsKeySpace()
	case "滚轮":
		return m.SettingsKeyWheel()
	case "点击分区":
		return m.SettingsKeyTapZones()
	case "双指捏合":
		return m.SettingsKeyPinch()
	case "拖动":
		return m.SettingsKeyDrag()
	default:
		return key
	}
}

func settingsKoreaderStrategies(m locales.Messages) [][2]string {
	return [][2]string{
		{string(api.KoreaderConflictPrompt), m.SettingsKOStrategyPrompt()},
		{string(api.KoreaderConflictKeepLocal), m.SettingsKOStrategyLocal()},
		{string(api.KoreaderConflictKeepRemote), m.SettingsKOStrategyRemote()},
		{string(api.KoreaderConflictDisabled), m.SettingsKOStrategyDisabled()},
	}
}

func settingsGlassParamText(m locales.Messages, id string) (label, hint string) {
	switch id {
	case "tint":
		return m.SettingsGlassTint(), m.SettingsGlassTintHint()
	case "background-plain":
		return m.SettingsGlassBackgroundPlain(), m.SettingsGlassBackgroundPlainHint()
	case "background-busy":
		return m.SettingsGlassBackgroundBusy(), m.SettingsGlassBackgroundBusyHint()
	case "blur":
		return m.SettingsGlassBlur(), ""
	case "saturation":
		return m.SettingsGlassSaturation(), m.SettingsGlassSaturationHint()
	case "brightness":
		return m.SettingsGlassBrightness(), ""
	case "rim":
		return m.SettingsGlassRim(), m.SettingsGlassRimHint()
	case "edge-strength":
		return m.SettingsGlassEdgeStrength(), ""
	case "dispersion":
		return m.SettingsGlassDispersion(), m.SettingsGlassDispersionHint()
	case "hairline":
		return m.SettingsGlassHairline(), ""
	default:
		return id, ""
	}
}

type settingsGroup string

const (
	settingsGroupServerDownloads settingsGroup = "server-downloads"
	settingsGroupAutoDownload    settingsGroup = "auto-download"
	settingsGroupConvertDownload settingsGroup = "convert-download"
	settingsGroupConvertRead     settingsGroup = "convert-read"
	settingsGroupAutoCheck       settingsGroup = "auto-check"
	settingsGroupCheck           settingsGroup = "check"
	settingsGroupSources         settingsGroup = "sources"
	settingsGroupFlareSolverr    settingsGroup = "flare-solverr"
	settingsGroupAutomaticBackup settingsGroup = "automatic-backup"
	settingsGroupBackupIncludes  settingsGroup = "backup-includes"
	settingsGroupSyncYomi        settingsGroup = "sync-yomi"
	settingsGroupKOReader        settingsGroup = "koreader"
)

func settingsGroupTitle(m locales.Messages, group settingsGroup) string {
	switch group {
	case settingsGroupServerDownloads:
		return m.SettingsServerDownloads()
	case settingsGroupAutoDownload:
		return m.SettingsAutoDownloadChapters()
	case settingsGroupConvertDownload:
		return m.SettingsConvertOnDownload()
	case settingsGroupConvertRead:
		return m.SettingsConvertOnRead()
	case settingsGroupAutoCheck:
		return m.SettingsAutoCheckUpdates()
	case settingsGroupCheck:
		return m.SettingsCheckingSection()
	case settingsGroupSources:
		return m.SettingsSourceSection()
	case settingsGroupFlareSolverr:
		return m.SettingsCloudflare()
	case settingsGroupAutomaticBackup:
		return m.SettingsAutomaticBackup()
	case settingsGroupBackupIncludes:
		return m.SettingsBackupIncludes()
	case settingsGroupSyncYomi:
		return m.SettingsSyncYomiTitle()
	case settingsGroupKOReader:
		return m.SettingsKOReader()
	default:
		return string(group)
	}
}

type settingsErrorKey uint8

const (
	settingsErrUnspecified settingsErrorKey = iota
	settingsErrCount
	settingsErrClientHTTP
	settingsErrClientVersion
	settingsErrClientEndpoint
	settingsErrClientUnreachable
	settingsErrClientRead
	settingsErrClientIncomplete
	settingsErrClientRelease
	settingsErrSyncAccess
	settingsErrSyncLoad
	settingsErrSyncKOLoad
	settingsErrSyncLastLoad
	settingsErrSyncEmpty
	settingsErrSyncInvalid
	settingsErrSyncKOIncomplete
	settingsErrSyncAccessBeforeSave
	settingsErrSyncAccountChanged
	settingsErrLibraryMissing
	settingsErrLibraryNoConnection
	settingsErrLibraryAccess
	settingsErrLibraryLoad
	settingsErrLibraryGlobalMissing
	settingsErrLibraryPermission
	settingsErrLibraryGlobalSave
	settingsErrLibraryPersonalMissing
	settingsErrLibraryPersonalSave
	settingsErrLibraryInvalid
	settingsErrAccessRecheck
	settingsErrAccountChanged
	settingsErrDownloadBusy
	settingsErrDownloadPersonalLoad
	settingsErrDownloadGlobalLoad
	settingsErrDownloadAccessLoad
	settingsErrDownloadGlobalMissing
	settingsErrDownloadPathInvalid
	settingsErrDownloadPersonalMissing
	settingsErrDownloadLimitInvalid
	settingsErrDownloadNoRetry
	settingsErrDownloadAccess
	settingsErrDownloadAccessChanged
	settingsErrDownloadSaveUnconfirmed
	settingsErrDownloadConversionCheck
	settingsErrDownloadReadCheck
	settingsErrDownloadCustomHeaders
	settingsErrDownloadRulesChanged
	settingsErrDownloadDuplicate
	settingsErrDownloadSource
	settingsErrDownloadTarget
	settingsErrDownloadQuality
	settingsErrOfflineOpen
	settingsErrOfflineSaveActive
)

type settingError struct {
	key      settingsErrorKey
	args     []string
	fallback string
}

func newSettingError(key settingsErrorKey, fallback string, args ...string) *settingError {
	return &settingError{key: key, args: args, fallback: fallback}
}

func localizedSettingError(text string) error { return &settingError{fallback: text} }

func (e *settingError) Error() string { return e.fallback }

func settingsErrorMessage(m locales.Messages, err error) string {
	if err == nil {
		return ""
	}
	var e *settingError
	if !errors.As(err, &e) {
		return err.Error()
	}
	switch e.key {
	case settingsErrCount:
		return m.SettingsErrorCount(e.args[0])
	case settingsErrClientHTTP:
		return m.SettingsErrorClientHTTP(e.args[0])
	case settingsErrClientVersion:
		return m.SettingsErrorClientVersion()
	case settingsErrClientEndpoint:
		return m.SettingsErrorClientEndpoint()
	case settingsErrClientUnreachable:
		return m.SettingsErrorClientUnreachable()
	case settingsErrClientRead:
		return m.SettingsErrorClientRead()
	case settingsErrClientIncomplete:
		return m.SettingsErrorClientIncomplete()
	case settingsErrClientRelease:
		return m.SettingsErrorClientRelease()
	case settingsErrSyncAccess:
		return m.SettingsErrorSyncAccess()
	case settingsErrSyncLoad:
		return m.SettingsErrorSyncLoad()
	case settingsErrSyncKOLoad:
		return m.SettingsErrorSyncKOLoad()
	case settingsErrSyncLastLoad:
		return m.SettingsErrorSyncLastLoad()
	case settingsErrSyncEmpty:
		return m.SettingsErrorSyncEmpty()
	case settingsErrSyncInvalid:
		return m.SettingsErrorSyncInvalid()
	case settingsErrSyncKOIncomplete:
		return m.SettingsErrorSyncKOIncomplete()
	case settingsErrSyncAccessBeforeSave:
		return m.SettingsErrorSyncAccessBeforeSave()
	case settingsErrSyncAccountChanged:
		return m.SettingsErrorSyncAccountChanged()
	case settingsErrLibraryMissing:
		return m.SettingsErrorLibraryMissing()
	case settingsErrLibraryNoConnection:
		return m.SettingsErrorLibraryNoConnection()
	case settingsErrLibraryAccess:
		return m.SettingsErrorLibraryAccess()
	case settingsErrLibraryLoad:
		return m.SettingsErrorLibraryLoad()
	case settingsErrLibraryGlobalMissing:
		return m.SettingsErrorLibraryGlobalMissing()
	case settingsErrLibraryPermission:
		return m.SettingsErrorLibraryPermission()
	case settingsErrLibraryGlobalSave:
		return m.SettingsErrorLibraryGlobalSave()
	case settingsErrLibraryPersonalMissing:
		return m.SettingsErrorLibraryPersonalMissing()
	case settingsErrLibraryPersonalSave:
		return m.SettingsErrorLibraryPersonalSave()
	case settingsErrLibraryInvalid:
		return m.SettingsErrorLibraryInvalid()
	case settingsErrAccessRecheck:
		return m.SettingsErrorAccessRecheck()
	case settingsErrAccountChanged:
		return m.SettingsErrorAccountChanged()
	case settingsErrDownloadBusy:
		return m.SettingsErrorDownloadBusy()
	case settingsErrDownloadPersonalLoad:
		return m.SettingsErrorDownloadPersonalLoad()
	case settingsErrDownloadGlobalLoad:
		return m.SettingsErrorDownloadGlobalLoad()
	case settingsErrDownloadAccessLoad:
		return m.SettingsErrorDownloadAccessLoad()
	case settingsErrDownloadGlobalMissing:
		return m.SettingsErrorDownloadGlobalMissing()
	case settingsErrDownloadPathInvalid:
		return m.SettingsErrorDownloadPathInvalid()
	case settingsErrDownloadPersonalMissing:
		return m.SettingsErrorDownloadPersonalMissing()
	case settingsErrDownloadLimitInvalid:
		return m.SettingsErrorDownloadLimitInvalid()
	case settingsErrDownloadNoRetry:
		return m.SettingsErrorDownloadNoRetry()
	case settingsErrDownloadAccess:
		return m.SettingsErrorDownloadAccess()
	case settingsErrDownloadAccessChanged:
		return m.SettingsErrorDownloadAccessChanged()
	case settingsErrDownloadSaveUnconfirmed:
		return m.SettingsErrorDownloadSaveUnconfirmed()
	case settingsErrDownloadConversionCheck:
		return m.SettingsErrorDownloadConversionCheck()
	case settingsErrDownloadReadCheck:
		return m.SettingsErrorDownloadReadCheck()
	case settingsErrDownloadCustomHeaders:
		return m.SettingsErrorDownloadCustomHeaders()
	case settingsErrDownloadRulesChanged:
		return m.SettingsErrorDownloadRulesChanged()
	case settingsErrDownloadDuplicate:
		return m.SettingsErrorDownloadDuplicate()
	case settingsErrDownloadSource:
		return m.SettingsErrorDownloadSource()
	case settingsErrDownloadTarget:
		return m.SettingsErrorDownloadTarget()
	case settingsErrDownloadQuality:
		return m.SettingsErrorDownloadQuality()
	case settingsErrOfflineOpen:
		return m.SettingsOfflineOpenUnavailable()
	case settingsErrOfflineSaveActive:
		return m.SettingsOfflineSaveInProgress()
	default:
		return e.fallback
	}
}

func settingsSaveErrorMessage(m locales.Messages, err error) string {
	var e *settingError
	if errors.As(err, &e) {
		return settingsErrorMessage(m, err)
	}
	return m.SettingsSaveFailed(err.Error())
}
