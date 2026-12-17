package app

import (
	"log"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// openOffline 可在测试里换成会失败的实现。
var openOffline = offline.Open

// moveOfflineRoot 可在测试里换成跨卷搬（带 cleanup）的实现。
var moveOfflineRoot = offline.MoveRoot

// 离线阅读设置仅保存在本机配置，不提交服务端。
func (a *app) offlineSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.offlineRoot == "" {
		settingsSection(m.SettingsOfflineReading(), "", func() { settingsNote(m.SettingsOfflineNoDirectory()) })
		return
	}
	note := live(func() string {
		if st := a.offStore(); st != nil {
			return m.SettingsOfflineStored(st.Count(), sizeText(m, st.Usage())) + "\n" + m.SettingsOfflineExplanation()
		}
		return m.SettingsOfflineExplanation()
	})
	moving := live(func() bool { return a.offlineMoving })
	locked := live(func() bool {
		return a.offlineMoving || a.offlineOrphans.busy || a.storage.checking || a.cfg.StoragePlan != nil
	})
	settingsLiveSection(m.SettingsOfflineReading(), note, moving, func() {
		settingsShow(live(func() bool { return a.offlineOpenErr != nil && a.offStore() == nil && !a.offlineMoving }), func() {
			settingsProblem(m.OfflineStoreOpenFailed(offlineErrorText(m, a.offlineOpenErr)), func() {
				a.reopenOffline(a.cfg.lastAccount(), false)
			})
		})
		settingRowLive(m.SettingsOfflineLocation(), live(func() string { return a.offlineRoot }), func() {
			ui.Row().Key("offline-dir").Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				softButton(m.SettingsActionOpenFolder()).Disabled(moving).OnClick(act(func() {
					if err := a.openOfflineDir(); err != nil {
						a.fail(settingsErrorMessage(m, err))
					}
				}))
				softButton(m.SettingsOfflineChange()).Disabled(locked).OnClick(act(func() {
					if err := a.pickOfflineDir(); err != nil {
						a.fail(settingsErrorMessage(m, err))
					}
				}))
			})
		})
		settingRowLive(m.SettingsStorageAllOffline(), live(func() string {
			path := filepath.Join(a.offlineRoot, "offline")
			return a.storage.hint(m, path)
		}), nil)
		limit := func() string {
			if gb := a.cfg.OfflineLimitGB; gb > 0 {
				return strconv.Itoa(gb)
			}
			return strconv.Itoa(offlineDefaultGB)
		}
		a.settingTextLive("offline-limit", m.SettingsOfflineLimit(), m.SettingsOfflineLimitHint(), limit,
			textOpts{number: true, unit: "GB"}, func(v string) error {
				n, err := strconv.Atoi(v)
				if err != nil || n < 1 {
					return localizedSettingError(m.SettingsOfflineLimitError())
				}
				a.cfg.OfflineLimitGB = n
				a.saveConfig()
				return nil
			})
		settingSwitchKey("settings-offline-delete-after-read", m.SettingsOfflineDeleteAfterRead(), m.SettingsOfflineDeleteAfterReadHint(),
			live(func() bool { return a.cfg.OfflineExpireDays > 0 }), nil, func(v bool) {
				if v {
					a.cfg.OfflineExpireDays = 7
				} else {
					a.cfg.OfflineExpireDays = 0
				}
				a.saveConfig()
				a.offlineExpire()
			})
		settingsShow(live(func() bool { return a.cfg.OfflineExpireDays > 0 }), func() {
			settingsSub(func() {
				days := func() string { return strconv.Itoa(a.cfg.OfflineExpireDays) }
				a.settingTextLive("offline-days", m.SettingsOfflineDeleteAfterDays(), "", days, textOpts{number: true, unit: m.SettingsDayUnit()}, func(v string) error {
					n, err := strconv.Atoi(v)
					if err != nil || n < 1 {
						return localizedSettingError(m.SettingsOfflineDaysError())
					}
					a.cfg.OfflineExpireDays = n
					a.saveConfig()
					a.offlineExpire()
					return nil
				})
			})
		})
	})
	a.offlineOrphanRows()
}

// offlineOrphans 是同一地址换了后端后再也打不开的离线目录（offline.Orphans），打开设置页时重数。
type offlineOrphans struct {
	busy    bool
	items   []offline.Orphan
	confirm *backend.Account // 等确认删除的那个
}

// loadOfflineOrphans 在后台数。只在连着时数：要知道这个地址现在是哪台。
// 不走 later：换了会话也要放开 busy，不然「更改…」一直不能点；结果对不上现在的位置、地址或服务端就不要。
func (a *app) loadOfflineOrphans() {
	o := &a.offlineOrphans
	root, addr, server := a.activeOfflineRoot(), a.cfg.Server, a.info.Instance
	if o.busy || a.conn == nil || root == "" {
		return
	}
	o.busy = true
	go func() {
		items, err := offline.Orphans(root, addr, server)
		if err != nil {
			log.Printf("有离线目录数不出来：%v", err)
		}
		a.post(func() {
			o.busy = false
			if a.conn != nil && a.activeOfflineRoot() == root && a.cfg.Server == addr && a.info.Instance == server {
				o.items, o.confirm = items, nil
			}
		})
	}()
}

func (a *app) discardOfflineOrphan(owner backend.Account) {
	o := &a.offlineOrphans
	root, addr := a.activeOfflineRoot(), a.cfg.Server
	if o.busy || a.conn == nil || root == "" {
		return
	}
	o.busy = true
	go func() {
		err := offline.Discard(root, owner, addr)
		a.post(func() {
			o.busy = false
			if err != nil {
				m := a.messages()
				a.fail(m.SettingsOfflineOrphanDeleteFailed(errorDetail(m, err)))
			}
			a.loadOfflineOrphans()
		})
	}()
}

func (a *app) offlineOrphanRows() {
	c := ui.Current()
	o := &a.offlineOrphans
	if a.settingsFresh {
		a.loadOfflineOrphans()
	}
	if a.conn == nil {
		return
	}
	m := locales.In(c.Locale())

	// 目录是后台数完才到的，确认删除也会改这一列：设置页本身不跟 epoch 重建。
	// 没有残留时不留空组，数完再出现。
	ui.Dynamic(func() {
		epoch.Get()
		if len(o.items) == 0 {
			return
		}
		settingsSection("", "", func() {
			kinds := map[backend.Kind]int{}
			for _, x := range o.items {
				kinds[x.Owner.Kind]++
			}
			off := o.busy || a.offlineMoving
			for _, x := range o.items {
				title := m.SettingsOfflineOrphan(backendName(x.Owner.Kind))
				if kinds[x.Owner.Kind] > 1 && x.Owner.User > 0 {
					title = m.SettingsOfflineOrphanAccount(backendName(x.Owner.Kind), strconv.Itoa(x.Owner.User))
				}
				var facts []string
				if x.Chapters > 0 {
					facts = append(facts, m.SettingsOfflineStored(x.Chapters, sizeText(m, x.Bytes)))
				}
				if x.Pending > 0 {
					facts = append(facts, m.SettingsOfflineOrphanPending(x.Pending))
				}
				owner := x.Owner
				settingsTile().Label(title).Children(func() {
					ui.Row().Style(s.MinHeight(settingsRowMinH-2*settingsRowPadY), s.Gap(8), s.Align(s.Center)).Children(func() {
						if o.confirm != nil && *o.confirm == owner {
							rowText(m.SettingsOfflineOrphanPrompt(), m.SettingsOfflineOrphanPromptHint(), s.Palette.TextMuted)
							softButton(m.CommonCancel()).Disabled(off).OnClick(act(func() { o.confirm = nil }))
							settingsSolidButton("settings-offline-orphan-delete", m.SettingsDelete(), off, func() { a.discardOfflineOrphan(owner) })
							return
						}
						ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(3)).Children(func() {
							settingName(title)
							settingHint(strings.Join(facts, " · "))
							settingHint(m.SettingsOfflineOrphanHint())
						})
						softButton(m.SettingsDelete()).Disabled(off || o.confirm != nil).OnClick(act(func() { o.confirm = &owner }))
					})
				})
			}
		})
	})
}

func backendName(k backend.Kind) string {
	if k == backend.Shiki {
		return "Shiki"
	}
	return "Suwayomi"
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
	root, addr := a.offlineRoot, a.cfg.Server
	if !owner.Resolved() || root == "" {
		return
	}
	go func() {
		st, err := openOffline(root, owner, addr)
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
			// 登录若赶在副本接回来之前进了主界面，那时没有副本可回放，待回传的进度和阅读会话在这里补发
			a.syncOffline()
			a.loadReading()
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
	local, plugins := a.dial.LocalDir(), a.upscalePluginRoot()
	a.offlineMoving, a.off = true, nil
	// 不走 later：换会话也得把搬完的结果记下来，不然配置还指着旧位置
	go func() {
		var cleanup func() error
		var err error
		if insideStorage(to, local) || insideStorage(to, plugins) {
			err = offline.ErrMoveTargetBlocked
		} else {
			cleanup, err = moveOfflineRoot(from, to)
		}
		a.post(func() {
			a.offlineMoving = false
			m := a.messages()
			if err != nil {
				a.fail(m.SettingsOfflineMoveFailed(offlineErrorText(m, err)))
			} else {
				// 文件已搬走：清单打不开也要改指新目录
				a.offlineRoot, a.cfg.OfflineDir = to, to
				a.refreshStorageIfShown()
				// 配置没存上时下次启动还指着旧位置：旧目录得留着，不然离线副本和没回传的进度在那边全没了
				saved := a.saveConfig()
				if cleanup != nil && !saved {
					log.Printf("设置没存上，旧的离线目录先留着")
				} else if cleanup != nil {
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
