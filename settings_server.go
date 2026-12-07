package main

import (
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// serverConf 是设置 › 服务端里服务端本身的设置（Shiki）。不进快照：每次进这一栏重读，改的是读到的最新值。
type serverConf struct {
	loading, loaded, saving bool
	err                     error // 读取失败；没有权限时只说明仅管理员可改
	saveErr                 catalogError
	settings                backend.ServerSettings
}

func (a *app) loadServerConf() {
	f := a.serverConf
	server, ok := a.conn.(backend.ServerConfig)
	if f == nil || !ok || f.loading || f.saving {
		return
	}
	f.loading = true
	ctx := a.sessionCtx
	a.later(func() func() {
		v, err := server.ServerSettings(ctx)
		return func() {
			if a.serverConf != f {
				return
			}
			f.loading, f.err = false, err
			if err == nil {
				f.loaded, f.settings = true, v
			}
		}
	})
}

// saveServerConf 一次只改一项；调低缓存上限这类要等服务端清理的写入也在后台等，界面照常可用。
func (a *app) saveServerConf(p backend.ServerSettingsPatch) {
	f := a.serverConf
	server, ok := a.conn.(backend.ServerConfig)
	if f == nil || !ok || !f.loaded || f.loading || f.saving {
		return
	}
	f.saving, f.saveErr = true, nil
	ctx := a.sessionCtx
	a.later(func() func() {
		v, err := server.SetServerSettings(ctx, p)
		return func() {
			if a.serverConf != f {
				return
			}
			f.saving = false
			if err != nil {
				// 写失败（含超时）时服务端可能已经改了：重读，界面照服务端现状显示。不给「重试」，
				// 免得重发用户已经改掉或撤销的值；没存上的输入框草稿留着，可以再存。
				f.saveErr = func(m locales.Messages) string { return settingsSaveErrorMessage(m, err) }
				a.loadServerConf()
				return
			}
			f.settings = v
		}
	})
}

func (a *app) serverConfSettings() {
	unported("settings_server.go:app.serverConfSettings")
}
