package main

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/i18n"
)

type syncView struct {
	ctrl     *syncSettingsController
	loading  bool
	loaded   bool
	err      error
	saving   string
	failed   string
	saveErr  catalogError
	retry    func()
	snap     syncSettingsSnapshot
	starting bool
	polls    int
	prev     time.Time // 点同步前那一次的开始时间：读回来还是它，就是新的这次还没记上

	// 密码仅暂存于内存，连接成功后立即清空，不写盘不进日志
	koAddr, koUser, koPass string
	connecting             bool
	koErr                  catalogError
}

func (a *app) openSyncView() *syncView {
	server, ok := a.conn.(backend.Sync)
	if a.syncBackend != nil {
		server, ok = a.syncBackend, a.conn != nil
	}
	if a.syncView == nil && ok {
		a.syncView = &syncView{ctrl: &syncSettingsController{server: server}}
		a.loadSyncView()
	}
	return a.syncView
}

func (a *app) loadSyncView() {
	s := a.syncView
	if s == nil || s.loading || s.saving != "" || s.connecting {
		return
	}
	s.loading, s.err = true, nil
	ctx, ctrl := a.sessionCtx, s.ctrl
	a.later(func() func() {
		snap, err := ctrl.Load(ctx)
		return func() {
			s.loading = false
			if err != nil {
				s.err = err
				return
			}
			s.snap, s.loaded = snap, true
		}
	})
}

func (a *app) saveSync(group settingsGroup, p backend.SyncSettingsPatch, key *string) {
	s := a.syncView
	if s == nil || !s.loaded || s.saving != "" {
		return
	}
	s.saving, s.failed, s.saveErr = string(group), "", nil
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		got, err := ctrl.Save(ctx, access, p, key)
		return func() {
			s.saving = ""
			if err != nil {
				s.failed = string(group)
				s.saveErr = func(m locales.Messages) string { return settingsSaveErrorMessage(m, err) }
				s.retry = func() { a.saveSync(group, p, key) }
				return
			}
			s.snap.Settings = got
			if key != nil {
				// 存上了就把输入框清空：API Key 读不回来，留着反而像没存
				if d := a.settingTexts["sy-key"]; d != nil {
					d.text = ""
				}
			}
		}
	})
}

func (a *app) startSyncNow() {
	s := a.syncView
	if s == nil || s.starting {
		return
	}
	s.starting, s.failed, s.saveErr = true, "", nil
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		r, err := ctrl.StartSync(ctx, access)
		return func() {
			switch {
			case err != nil:
				s.starting = false
				s.failed, s.retry = string(settingsGroupSyncYomi), a.startSyncNow
				s.saveErr = func(m locales.Messages) string { return m.SettingsSyncStartingFailed(settingsErrorMessage(m, err)) }
			case r == backend.StartSyncDisabled:
				s.starting = false
				s.failed, s.saveErr, s.retry = string(settingsGroupSyncYomi), locales.Messages.SettingsSyncNotEnabled, nil
			default: // 开始了或本来就在同步：都去看进度
				s.polls, s.prev = 0, time.Time{}
				if st := s.snap.LastSyncStatus; st != nil {
					s.prev = st.StartDate
				}
				a.pollSync(0)
			}
		}
	})
}

// 最多轮询约两分钟（60 次），超时停止以免服务端未更新时无限等待。
func (a *app) pollSync(delay time.Duration) {
	s := a.syncView
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		st, err := ctrl.RefreshLastSyncStatus(ctx, access)
		return func() {
			s.polls++
			fresh := err == nil && st != nil && !st.StartDate.Equal(s.prev)
			if fresh {
				s.snap.LastSyncStatus = st
			}
			if fresh && (st.State == backend.SyncStateSuccess || st.State == backend.SyncStateError) || s.polls >= 60 {
				s.starting = false
				if fresh && st.State == backend.SyncStateSuccess {
					// 同步改了书库与阅读进度
					a.loadLibrary()
					a.homeStale()
				}
				return
			}
			a.pollSync(syncPollEvery)
		}
	})
}

func (a *app) connectKoSync() {
	s := a.syncView
	if s == nil || s.connecting {
		return
	}
	cred := backend.KoSyncCredentials{ServerAddress: strings.TrimSpace(s.koAddr), Username: strings.TrimSpace(s.koUser), Password: s.koPass}
	if cred.ServerAddress == "" || cred.Username == "" || cred.Password == "" {
		s.koErr = locales.Messages.SettingsKOFieldsRequired
		return
	}
	s.connecting, s.koErr = true, nil
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		r, err := ctrl.ConnectKoSync(ctx, access, cred)
		return func() {
			s.connecting = false
			switch {
			case err != nil:
				s.koErr = func(m locales.Messages) string { return m.SettingsKOConnectFailed(settingsErrorMessage(m, err)) }
			case !r.Status.IsLoggedIn:
				s.koErr = func(m locales.Messages) string { return m.SettingsKOConnectFailed(m.SettingsKOServerNotConnected()) }
			default:
				s.snap.KoSyncStatus, s.koPass = r.Status, ""
			}
		}
	})
}

func (a *app) disconnectKoSync() {
	s := a.syncView
	if s == nil || s.connecting {
		return
	}
	s.connecting, s.koErr = true, nil
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		st, err := ctrl.DisconnectKoSync(ctx, access)
		return func() {
			s.connecting = false
			if err != nil {
				s.koErr = func(m locales.Messages) string { return m.SettingsKODisconnectFailed(settingsErrorMessage(m, err)) }
				return
			}
			s.snap.KoSyncStatus = st
		}
	})
}

// 测试会调短此轮询间隔，故设为变量。
var syncPollEvery = 2 * time.Second

var isoMinutesPattern = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)

// 仅解析整天/整小时/整分钟（及 60 倍数秒）的 ISO 8601 时长，其余原样回显。
func isoMinutes(s string) (int, bool) {
	m := isoMinutesPattern.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
	if n(4)%60 != 0 {
		return 0, false
	}
	return n(1)*1440 + n(2)*60 + n(3) + n(4)/60, true
}

func syncStateText(locale string, m locales.Messages, st *backend.SyncStatus) string {
	if st == nil {
		return m.SettingsSyncNever()
	}
	when := st.StartDate
	if st.EndDate != nil {
		when = *st.EndDate
	}
	at := when.Local().Format("01-02 15:04")
	if locale != "" && i18n.Base(locale) != "zh" {
		at = i18n.FormatDate(locale, when.Local(), i18n.DateOptions{Skeleton: "MMMdjm"})
	}
	switch st.State {
	case backend.SyncStateSuccess:
		return m.SettingsSyncLastSuccess(at)
	case backend.SyncStateError:
		return m.SettingsSyncLastFailed(m.SettingsSyncRetryFailure())
	case backend.SyncStateCreatingBackup:
		return m.SettingsSyncBackingUp()
	case backend.SyncStateDownloading:
		return m.SettingsSyncDownloading()
	case backend.SyncStateMerging:
		return m.SettingsSyncMerging()
	case backend.SyncStateUploading:
		return m.SettingsSyncUploading()
	case backend.SyncStateRestoring:
		return m.SettingsSyncRestoring()
	}
	return m.SettingsSyncStarting()
}

func (a *app) syncSettingsView() {
	unported("settings_sync.go:app.syncSettingsView")
}

func (a *app) koSyncSettings(s *syncView, section func(settingsGroup, string, func()), busy bool) {
	unported("settings_sync.go:app.koSyncSettings")
}
