package main

import (
	"log"
	"path/filepath"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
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
	if err := a.offlineOpenErr; err != nil && st == nil && !moving {
		problemLine(c, m.OfflineStoreOpenFailed(offlineErrorText(m, err)), func() {
			a.reopenOffline(a.cfg.lastAccount(), false)
		})
	}
	settingRow(c, m.SettingsOfflineLocation(), a.offlineRoot, func() {
		ui.Row(c.Key("offline-dir")).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			if moving {
				ui.Spinner(c).Size(16, 16)
			}
			softButton(c.Key("settings-offline-open"), m.SettingsActionOpenFolder()).Disabled(moving).OnClick(func() {
				if err := a.openOfflineDir(); err != nil {
					a.fail(settingsErrorMessage(m, err))
				}
			})
			softButton(c.Key("settings-offline-change"), m.SettingsOfflineChange()).Disabled(moving).OnClick(func() {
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

// reopenOffline 在迁移结束后把本机副本接回来：连着时是会话现在的账号（迁移中可能换过），
// 离线书架上是迁移前书架的账号。moved 时打不开要单独提示，没搬成时与启动时打不开一样只当没有。
func (a *app) reopenOffline(shelfOwner backend.Account, moved bool) {
	owner := shelfOwner
	if a.conn != nil {
		owner = a.account
	}
	root := a.offlineRoot
	if !owner.Resolved() || root == "" {
		return
	}
	go func() {
		st, err := openOffline(root, owner)
		a.post(func() {
			if a.offlineMoving || a.offlineRoot != root || a.off != nil || (a.conn != nil && a.account != owner) {
				return
			}
			if err != nil {
				if moved {
					a.offlineOpenErr = err
					m := a.messages()
					a.fail(m.SettingsOfflineMoveOpenedFailed(offlineErrorText(m, err)))
				} else {
					a.noteOfflineOpen(err)
				}
				return
			}
			a.off, a.offlineOpenErr = &offlineState{store: st}, nil
			// 登录若赶在副本接回来之前进了主界面，那时没有副本可回放，待回传的进度在这里补发
			a.syncOffline()
		})
	}()
}

// activeOfflineRoot 是此刻能打开本机副本的位置；迁移中为空，等迁完由 reopenOffline 打开。
func (a *app) activeOfflineRoot() string {
	if a.offlineMoving {
		return ""
	}
	return a.offlineRoot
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
	// 迁移期间卸下本机副本：读写都不碰正在搬的目录，连接、登录也不在这时打开它（见 activeOfflineRoot）
	owner := a.offlineOwner()
	a.offlineMoving, a.off = true, nil
	// 不走 later：换会话也得把搬完的结果记下来，不然配置还指着旧位置
	go func() {
		cleanup, err := offline.MoveRoot(from, to)
		a.post(func() {
			a.offlineMoving = false
			m := a.messages()
			if err != nil {
				a.fail(m.SettingsOfflineMoveFailed(offlineErrorText(m, err)))
			} else {
				// 文件已搬走：清单打不开也要改指新目录
				a.offlineRoot, a.cfg.OfflineDir = to, to
				a.saveConfig()
				if cleanup != nil {
					go func() {
						if err := cleanup(); err != nil {
							log.Printf("旧的离线目录没删干净：%v", err)
						}
					}()
				}
			}
			a.reopenOffline(owner, err == nil)
			a.finishMigrationQuit()
		})
	}()
	return nil
}
