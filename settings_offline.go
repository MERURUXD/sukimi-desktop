package main

import (
	"errors"
	"path/filepath"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// offlineSettings 是设置 › 下载里「离线阅读」那一组：保存位置、占用上限、读完后自动删除。都只存在本机配置里。
func (a *app) offlineSettings(c *ui.Context) {
	st := a.offStore()
	meta := ""
	if st != nil {
		meta = "本机存了 " + strconv.Itoa(st.Count()) + " 话 · " + sizeText(st.Usage())
	}
	sectionHead(c, "离线阅读", meta, nil).Margin(30, 0, 6, 0)
	if a.offlineRoot == "" {
		settingHint(c, "找不到能放离线副本的位置，离线阅读用不了")
		return
	}
	settingHint(c, "在作品详情里右键一话，或多选后点「存到本机」，整话存到这台电脑；之后读这一话不用连服务端")
	moving := a.offlineMoving
	settingRow(c, "保存位置", a.offlineRoot, func() {
		ui.Row(c.Key("offline-dir")).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			if moving {
				ui.Spinner(c).Size(16, 16)
			}
			softButton(c, "打开文件夹").Disabled(moving).OnClick(func() {
				if err := a.openOfflineDir(); err != nil {
					c.Toast(err.Error())
				}
			})
			softButton(c, "更改…").Disabled(moving).OnClick(func() {
				if err := a.pickOfflineDir(); err != nil {
					c.Toast(err.Error())
				}
			})
		})
	})
	gb := a.cfg.OfflineLimitGB
	if gb <= 0 {
		gb = offlineDefaultGB
	}
	a.settingText(c, "offline-limit", "占用上限", "超过时先删最早读完的；读完的删光了还超，就不再存新的", strconv.Itoa(gb),
		textOpts{number: true, unit: "GB"}, func(v string) error {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return &settingError{"上限要填 1 以上的整数"}
			}
			a.cfg.OfflineLimitGB = n
			a.saveConfig()
			return nil
		})
	days := a.cfg.OfflineExpireDays
	if settingSwitch(c, "读完后自动删除", "读完过几天删掉本机副本，服务端上的不动", days > 0, false) {
		if days > 0 {
			a.cfg.OfflineExpireDays = 0
		} else {
			a.cfg.OfflineExpireDays = 7
		}
		a.saveConfig()
		a.offlineExpire()
	}
	if days > 0 {
		a.settingText(c, "offline-days", "读完几天后删", "", strconv.Itoa(days), textOpts{number: true, unit: "天"}, func(v string) error {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return &settingError{"天数要填 1 以上的整数"}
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
		return errors.New("打不开文件夹")
	}
	return a.shell.openPath(a.offlineRoot)
}

// pickOfflineDir 让用户选新的保存位置，把已经存的搬过去。正在存的时候不给改：搬到一半会写进旧位置。
func (a *app) pickOfflineDir() error {
	if o := a.off; o != nil && len(o.jobs) > 0 {
		return errors.New("还有章节正在存到本机，存完再改位置")
	}
	picked, err := a.openDialog()(mygo.OpenDialogOptions{Title: "选离线副本的保存位置", DefaultPath: a.offlineRoot, Directory: true})
	if err != nil {
		return err
	}
	if len(picked) == 0 || filepath.Clean(picked[0]) == filepath.Clean(a.offlineRoot) {
		return nil
	}
	from, to := a.offlineRoot, filepath.Clean(picked[0])
	a.offlineMoving = true
	server := a.cfg.Server
	// 不走 later：换会话也得把搬完的结果记下来，不然配置还指着旧位置
	go func() {
		err := offline.MoveRoot(from, to)
		var st *offline.Store
		if err == nil && server != "" {
			st, _ = offline.Open(to, server)
		}
		a.post(func() {
			a.offlineMoving = false
			if err != nil {
				a.message = "离线副本没搬过去：" + err.Error()
				return
			}
			a.offlineRoot, a.cfg.OfflineDir = to, to
			a.saveConfig()
			if a.off != nil && st != nil && a.cfg.Server == server {
				a.off.store = st
			}
		})
	}()
	return nil
}
