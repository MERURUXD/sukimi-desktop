package main

import (
	"path/filepath"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// openOffline 可在测试里换成会失败的实现。
var openOffline = offline.Open

// 离线阅读设置仅保存在本机配置，不提交服务端。
func (a *app) offlineSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	st := a.offStore()
	meta := ""
	if st != nil {
		meta = m.SettingsOfflineStored(st.Count(), sizeText(m, st.Usage()))
	}
	sectionHead(c, m.SettingsOfflineReading(), meta, nil).Margin(30, 0, 6, 0)
	if a.offlineRoot == "" {
		settingHint(c, m.SettingsOfflineNoDirectory())
		return
	}
	settingHint(c, m.SettingsOfflineExplanation())
	moving := a.offlineMoving
	settingRow(c, m.SettingsOfflineLocation(), a.offlineRoot, func() {
		ui.Row(c.Key("offline-dir")).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			if moving {
				ui.Spinner(c).Size(16, 16)
			}
			settingsSoftButton(c, "settings-offline-open", m.SettingsActionOpenFolder()).Disabled(moving).OnClick(func() {
				if err := a.openOfflineDir(); err != nil {
					a.fail(settingsErrorMessage(m, err))
				}
			})
			settingsSoftButton(c, "settings-offline-change", m.SettingsOfflineChange()).Disabled(moving).OnClick(func() {
				if err := a.pickOfflineDir(); err != nil {
					a.fail(settingsErrorMessage(m, err))
				}
			})
		})
	})
	gb := a.cfg.OfflineLimitGB
	if gb <= 0 {
		gb = offlineDefaultGB
	}
	a.settingText(c, "offline-limit", m.SettingsOfflineLimit(), m.SettingsOfflineLimitHint(), strconv.Itoa(gb),
		textOpts{number: true, unit: "GB"}, func(v string) error {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return localizedSettingError(m.SettingsOfflineLimitError())
			}
			a.cfg.OfflineLimitGB = n
			a.saveConfig()
			return nil
		})
	days := a.cfg.OfflineExpireDays
	if settingSwitchKey(c, "settings-offline-delete-after-read", m.SettingsOfflineDeleteAfterRead(), m.SettingsOfflineDeleteAfterReadHint(), days > 0, false) {
		if days > 0 {
			a.cfg.OfflineExpireDays = 0
		} else {
			a.cfg.OfflineExpireDays = 7
		}
		a.saveConfig()
		a.offlineExpire()
	}
	if days > 0 {
		a.settingText(c, "offline-days", m.SettingsOfflineDeleteAfterDays(), "", strconv.Itoa(days), textOpts{number: true, unit: m.SettingsDayUnit()}, func(v string) error {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return localizedSettingError(m.SettingsOfflineDaysError())
			}
			a.cfg.OfflineExpireDays = n
			a.saveConfig()
			a.offlineExpire()
			return nil
		})
	}
}

func (a *app) openOfflineDir() error {
	if a.shell.openPath == nil {
		return newSettingError(settingsErrOfflineOpen, "打不开文件夹")
	}
	return a.shell.openPath(a.offlineRoot)
}

// 正在下载离线副本时禁止更改目录，避免迁移过程中继续写入旧位置。
func (a *app) pickOfflineDir() error {
	if o := a.off; o != nil && len(o.jobs) > 0 {
		return newSettingError(settingsErrOfflineSaveActive, "还有章节正在存到本机，存完再改位置")
	}
	picked, err := a.openDialog()(mygo.OpenDialogOptions{Title: a.messages().SettingsOfflinePickTitle(), DefaultPath: a.offlineRoot, Directory: true})
	if err != nil {
		return err
	}
	if len(picked) == 0 || filepath.Clean(picked[0]) == filepath.Clean(a.offlineRoot) {
		return nil
	}
	from, to := a.offlineRoot, filepath.Clean(picked[0])
	a.offlineMoving = true
	owner := a.offlineOwner()
	// 不走 later：换会话也得把搬完的结果记下来，不然配置还指着旧位置
	go func() {
		err := offline.MoveRoot(from, to)
		var st *offline.Store
		var openErr error
		if err == nil && owner.Resolved() {
			st, openErr = openOffline(to, owner)
		}
		a.post(func() {
			a.offlineMoving = false
			m := a.messages()
			if err != nil {
				a.fail(m.SettingsOfflineMoveFailed(offlineErrorText(m, err)))
				return
			}
			// 文件已搬走：清单打不开也要改指新目录
			a.offlineRoot, a.cfg.OfflineDir = to, to
			a.saveConfig()
			if a.offlineOwner() != owner {
				return
			}
			if openErr != nil {
				// 与启动时打不开一样当作没有本机副本：a.off 非空即有可用的 store，各处「存到本机」只看它
				a.off = nil
				a.fail(m.SettingsOfflineMoveOpenedFailed(offlineErrorText(m, openErr)))
			} else if st != nil {
				// 上一次移动后打不开、a.off 已置空时，这次打开成功要把本机副本接回来
				if a.off == nil {
					a.off = &offlineState{}
				}
				a.off.store = st
			}
		})
	}()
	return nil
}
