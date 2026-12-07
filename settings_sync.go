package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.settingsFresh && a.syncView != nil {
		a.loadSyncView()
	}
	s := a.openSyncView()
	if s == nil {
		return
	}
	if s.err != nil || !s.loaded {
		settingsSection(m.SettingsSyncYomiTitle(), "", func() {
			if s.err != nil {
				settingsProblem(settingsErrorMessage(m, s.err), a.loadSyncView)
			} else {
				settingsLoading()
			}
		})
		return
	}
	section := func(group settingsGroup, note string, body func()) {
		settingsBusySection(settingsGroupTitle(m, group), note, s.saving == string(group), func() {
			if s.failed == string(group) {
				saveProblem(s.saveErr(m), s.retry)
			}
			body()
		})
	}
	busy := s.saving != ""

	sy := s.snap.Settings.SyncYomi
	syncTitle := settingsGroupSyncYomi
	needsSync := needsOn(m, sy.Enabled, m.SettingsSyncEnable())
	section(syncTitle, "", func() {
		if settingSwitchKey("settings-sync-enabled", m.SettingsSyncEnable(), "", sy.Enabled, busy) {
			v := !sy.Enabled
			a.saveSync(syncTitle, backend.SyncSettingsPatch{SyncYomiEnabled: &v}, nil)
		}
		settingsSub(func() {
			a.settingText("sy-host", m.SettingsSyncServerAddress(), "", sy.Host, textOpts{wide: true, placeholder: "https://", off: busy, why: needsSync}, func(v string) error {
				a.saveSync(syncTitle, backend.SyncSettingsPatch{SyncYomiHost: &v}, nil)
				return nil
			})
			a.settingText("sy-key", "API Key", m.SettingsSyncAPIKeyHint(), "", textOpts{password: true, placeholder: "••••••••", off: busy, why: needsSync}, func(v string) error {
				if v == "" {
					return nil
				}
				a.saveSync(syncTitle, backend.SyncSettingsPatch{}, &v)
				return nil
			})
			minutes, ok := isoMinutes(sy.Interval)
			shown := strconv.Itoa(minutes)
			if !ok {
				shown = sy.Interval
			}
			a.settingText("sy-interval", m.SettingsSyncAutoInterval(), m.SettingsSyncAutoIntervalHint(), shown, textOpts{number: true, unit: m.SettingsMinutesUnit(), off: busy, why: needsSync}, func(v string) error {
				n, err := parseCount(m, v, m.SettingsSyncAutoInterval())
				if err != nil {
					return err
				}
				iso := fmt.Sprintf("PT%dM", n)
				a.saveSync(syncTitle, backend.SyncSettingsPatch{SyncInterval: &iso}, nil)
				return nil
			})
		})
	})
	d := sy.Data
	settingsSection("", "", func() {
		for _, r := range []struct {
			key   string
			label string
			v     bool
			patch func(*backend.SyncSettingsPatch, *bool)
		}{
			{"settings-sync-manga", m.SettingsSyncManga(), d.Manga, func(p *backend.SyncSettingsPatch, v *bool) { p.SyncDataManga = v }},
			{"settings-sync-chapters", m.SettingsSyncChapters(), d.Chapters, func(p *backend.SyncSettingsPatch, v *bool) { p.SyncDataChapters = v }},
			{"settings-sync-history", m.SettingsSyncHistory(), d.History, func(p *backend.SyncSettingsPatch, v *bool) { p.SyncDataHistory = v }},
			{"settings-sync-categories", m.SettingsSyncCategories(), d.Categories, func(p *backend.SyncSettingsPatch, v *bool) { p.SyncDataCategories = v }},
			{"settings-sync-tracking", m.SettingsSyncTracking(), d.Tracking, func(p *backend.SyncSettingsPatch, v *bool) { p.SyncDataTracking = v }},
		} {
			if settingSwitchWhy(r.key, r.label, "", r.v, busy, needsSync) {
				nv := !r.v
				var p backend.SyncSettingsPatch
				r.patch(&p, &nv)
				a.saveSync(syncTitle, p, nil)
			}
		}
		hint := syncStateText(c.Locale(), m, s.snap.LastSyncStatus)
		if !sy.Enabled {
			hint = m.SettingsSyncDisabled()
		}
		off := busy || !sy.Enabled
		settingRow(m.SettingsSyncNow(), hint, func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if s.starting {
					spinner().Size(14, 14).Style(style.Opacity(0.7))
				}
				label := m.SettingsSyncNow()
				if s.starting {
					label = m.SettingsSyncSyncing()
				}
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				b := softButton(label)
				b.Disabled(off || s.starting)
				if off {
					// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
					b.Style(ui.LiveOpacity(0.45))
				}
				b.OnClick(a.startSyncNow)
			})
		})
	})

	a.koSyncSettings(s, section, busy)
}

func (a *app) koSyncSettings(s *syncView, section func(settingsGroup, string, func()), busy bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	title := settingsGroupKOReader
	ko := s.snap.KoSyncStatus
	note := ""
	if !ko.IsLoggedIn {
		note = m.SettingsKOIntro()
	}
	section(title, note, func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ko.IsLoggedIn {
			who, addr := m.SettingsKOConnected(), ""
			if ko.Username != nil {
				who = m.SettingsConnected(*ko.Username)
			}
			if ko.ServerAddress != nil {
				addr = *ko.ServerAddress
			}
			settingRow(who, addr, func() {
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				b := softButton(m.SettingsDisconnect())
				b.Disabled(s.connecting)
				b.OnClick(a.disconnectKoSync)
			})
		} else {
			settingsTile().Style(style.Gap(8)).Children(func() {
				field := func(key, label, ph string, v *string, password bool) {
					// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
					_, in := kitTextInput(v, kitInputOpts{Size: sizeSM, Label: label, Placeholder: ph, Password: password, Disabled: s.connecting})
					in.OnSubmit(a.connectKoSync)
				}
				field("ko-addr", m.SettingsKOAddress(), m.SettingsKOAddressPlaceholder(), &s.koAddr, false)
				ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
					ui.Column().Style(style.Grow(1), style.Basis(160), style.MinWidth(0)).Children(func() { field("ko-user", m.SettingsKOUsername(), m.SettingsKOUsernamePlaceholder(), &s.koUser, false) })
					ui.Column().Style(style.Grow(1), style.Basis(160), style.MinWidth(0)).Children(func() { field("ko-pass", m.SettingsKOPassword(), m.SettingsKOPasswordPlaceholder(), &s.koPass, true) })
					label := m.SettingsConnect()
					if s.connecting {
						label = m.SettingsConnecting()
					}
					settingsSolidButton("settings-ko-connect", label, s.connecting, a.connectKoSync)
				})
			})
		}
		if s.koErr != nil {
			settingsProblem(s.koErr(m), nil)
		}
	})

	k := s.snap.Settings.KOReader
	save := func(p backend.SyncSettingsPatch) { a.saveSync(title, p, nil) }
	docs := [][2]string{{string(backend.KoreaderChecksumBinary), m.SettingsKOFileContent()}, {string(backend.KoreaderChecksumFilename), m.SettingsKOFilename()}}
	doc := backend.KoreaderChecksumBinary
	if k.ChecksumMethod == backend.KoreaderChecksumFilename {
		doc = backend.KoreaderChecksumFilename
	}
	settingsSection("", "", func() {
		a.settingPick("ko-doc", m.SettingsKODocumentMatch(), "", docs, string(doc), busy, func(v string) {
			cm := backend.KoreaderSyncChecksumMethod(v)
			save(backend.SyncSettingsPatch{KoreaderSyncChecksumMethod: &cm})
		})
		a.settingPick("ko-fwd", m.SettingsKOForward(), "", settingsKoreaderStrategies(m), string(k.StrategyForward), busy, func(v string) {
			st := backend.KoreaderSyncConflictStrategy(v)
			save(backend.SyncSettingsPatch{KoreaderSyncStrategyForward: &st})
		})
		a.settingPick("ko-back", m.SettingsKOBackward(), "", settingsKoreaderStrategies(m), string(k.StrategyBackward), busy, func(v string) {
			st := backend.KoreaderSyncConflictStrategy(v)
			save(backend.SyncSettingsPatch{KoreaderSyncStrategyBackward: &st})
		})
		a.settingText("ko-tol", m.SettingsKOTolerance(), m.SettingsKOToleranceHint(), strconv.FormatFloat(k.PercentageTolerance, 'f', -1, 64),
			textOpts{number: true, off: busy}, func(v string) error {
				f, err := strconv.ParseFloat(v, 64)
				if err != nil || f < 0 || f > 1 {
					return localizedSettingError(m.SettingsKOToleranceError())
				}
				save(backend.SyncSettingsPatch{KoreaderSyncPercentageTolerance: &f})
				return nil
			})
	})
}
