package app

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
	ctrl           *syncSettingsController
	loading        bool
	loaded         bool
	err            error
	saving         string
	failed         string
	saveErr        catalogError
	saveSeq        uint64
	reloadPending  bool
	syncStartErr   catalogError
	syncStartRetry func()
	snap           syncSettingsSnapshot
	starting       bool
	polls          int
	prev           time.Time // Start time observed before Sync. A matching response still describes the old run, not the new one.

	// Keep the password only in memory until connected successfully, then clear it. Never persist or log it.
	koAddr, koUser, koPass string
	connecting             bool
	koErr                  catalogError
}

func (s *syncView) reloading() bool {
	return (s.loading || s.reloadPending) && s.failed != ""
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
	ctx, ctrl, seq := a.sessionCtx, s.ctrl, s.saveSeq
	a.later(func() func() {
		snap, err := ctrl.Load(ctx)
		return func() {
			if a.syncView != s {
				return
			}
			s.loading = false
			if s.saveSeq == seq {
				if err != nil {
					s.err = err
				} else {
					s.snap, s.loaded = snap, true
				}
			}
			if s.reloadPending {
				s.reloadPending = false
				a.loadSyncView()
			}
		}
	})
}

func (a *app) saveSync(group settingsGroup, p backend.SyncSettingsPatch, key *string) {
	s := a.syncView
	if s == nil || !s.loaded || s.reloading() || s.saving != "" || s.err != nil {
		return
	}
	s.saveSeq++
	s.saving, s.failed, s.saveErr, s.reloadPending = string(group), "", nil, false
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		got, err := ctrl.Save(ctx, access, p, key)
		return func() {
			if a.syncView != s {
				return
			}
			s.saving = ""
			if err != nil {
				s.failed = string(group)
				s.saveErr = func(m locales.Messages) string { return settingsSaveErrorMessage(m, err) }
				if s.connecting || s.loading {
					s.reloadPending = true
				} else {
					a.loadSyncView()
				}
				return
			}
			s.snap.Settings = got
			if key != nil {
				// Clear the key field on confirmed save. The API does not return the key, and retaining its text would look unsaved.
				if d := a.settingTexts["sy-key"]; d != nil {
					d.text = ""
				}
			}
		}
	})
}

func (a *app) startSyncNow() {
	s := a.syncView
	if s == nil || !s.loaded || s.reloading() || s.starting || s.err != nil {
		return
	}
	s.starting, s.syncStartErr, s.syncStartRetry = true, nil, nil
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		r, err := ctrl.StartSync(ctx, access)
		return func() {
			if a.syncView != s {
				return
			}
			switch {
			case err != nil:
				s.starting = false
				s.syncStartErr = func(m locales.Messages) string { return m.SettingsSyncStartingFailed(settingsErrorMessage(m, err)) }
				s.syncStartRetry = a.startSyncNow
			case r == backend.StartSyncDisabled:
				s.starting = false
				s.syncStartErr, s.syncStartRetry = locales.Messages.SettingsSyncNotEnabled, nil
			default: // Watch progress whether this request started a sync or one was already running.
				s.polls, s.prev = 0, time.Time{}
				if st := s.snap.LastSyncStatus; st != nil {
					s.prev = st.StartDate
				}
				a.pollSync(0)
			}
		}
	})
}

// Stop after 60 polls (about two minutes) rather than wait forever for the server to report the new run.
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
			if a.syncView != s {
				return
			}
			s.polls++
			fresh := err == nil && st != nil && !st.StartDate.Equal(s.prev)
			if fresh {
				s.snap.LastSyncStatus = st
			}
			if fresh && (st.State == backend.SyncStateSuccess || st.State == backend.SyncStateError) || s.polls >= 60 {
				s.starting = false
				if fresh && st.State == backend.SyncStateSuccess {
					// Sync changed library and reading progress data.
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
	if s == nil || !s.loaded || s.connecting || s.err != nil {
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
			if a.syncView != s {
				return
			}
			s.connecting = false
			switch {
			case err != nil:
				s.koErr = func(m locales.Messages) string { return m.SettingsKOConnectFailed(settingsErrorMessage(m, err)) }
			case !r.Status.IsLoggedIn:
				s.koErr = func(m locales.Messages) string { return m.SettingsKOConnectFailed(m.SettingsKOServerNotConnected()) }
			default:
				s.snap.KoSyncStatus, s.koPass = r.Status, ""
			}
			if s.reloadPending {
				s.reloadPending = false
				a.loadSyncView()
			}
		}
	})
}

func (a *app) disconnectKoSync() {
	s := a.syncView
	if s == nil || !s.loaded || s.connecting || s.err != nil {
		return
	}
	s.connecting, s.koErr = true, nil
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		st, err := ctrl.DisconnectKoSync(ctx, access)
		return func() {
			if a.syncView != s {
				return
			}
			s.connecting = false
			if err != nil {
				s.koErr = func(m locales.Messages) string { return m.SettingsKODisconnectFailed(settingsErrorMessage(m, err)) }
			} else {
				s.snap.KoSyncStatus = st
			}
			if s.reloadPending {
				s.reloadPending = false
				a.loadSyncView()
			}
		}
	})
}

// Keep the interval adjustable so tests can shorten it.
var syncPollEvery = 2 * time.Second

var isoMinutesPattern = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)

// Parse only whole days, hours, or minutes (including seconds divisible by 60) in ISO 8601; show all other values unchanged.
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
	at := syncClock(locale, when)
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

func syncClock(locale string, when time.Time) string {
	if locale != "" && i18n.Base(locale) != "zh" {
		return i18n.FormatDate(locale, when.Local(), i18n.DateOptions{Skeleton: "MMMdjm"})
	}
	return when.Local().Format("01-02 15:04")
}

func (a *app) syncSettingsView() {
	if a.hasLocalSync() {
		a.localSyncSettings()
		return
	}
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.settingsFresh && a.syncView != nil {
		a.loadSyncView()
	}
	s := a.openSyncView()
	if s == nil {
		return
	}
	type syncKey struct {
		loaded        bool
		reloading     bool
		hasErr        bool
		saving        string
		failed        string
		hasStartErr   bool
		hasStartRetry bool
		syEnabled     bool
		syHost        string
		syInterval    string
		koLoggedIn    bool
		koDoc         backend.KoreaderSyncChecksumMethod
		koFwd         backend.KoreaderSyncConflictStrategy
		koBack        backend.KoreaderSyncConflictStrategy
		koTol         float64
	}
	ui.DynamicOn(live(func() syncKey {
		sy := s.snap.Settings.SyncYomi
		k := s.snap.Settings.KOReader
		return syncKey{
			loaded:        s.loaded,
			reloading:     s.reloading(),
			hasErr:        s.err != nil,
			saving:        s.saving,
			failed:        s.failed,
			hasStartErr:   s.syncStartErr != nil,
			hasStartRetry: s.syncStartRetry != nil,
			syEnabled:     sy.Enabled,
			syHost:        sy.Host,
			syInterval:    sy.Interval,
			koLoggedIn:    s.snap.KoSyncStatus.IsLoggedIn,
			koDoc:         k.ChecksumMethod,
			koFwd:         k.StrategyForward,
			koBack:        k.StrategyBackward,
			koTol:         k.PercentageTolerance,
		}
	}), func(_ syncKey) {
		if !s.loaded {
			settingsSection(m.SettingsSyncYomiTitle(), "", func() {
				if s.err != nil {
					settingsProblem(settingsErrorMessage(m, s.err), a.loadSyncView)
				} else {
					settingsLoading()
				}
			})
			return
		}
		section := func(group settingsGroup, tip *settingTip, body func()) {
			settingsBusySectionTip(settingsGroupTitle(m, group), tip, live(func() bool { return s.saving == string(group) || (s.reloading() && s.failed == string(group)) }), func() {
				if group == settingsGroupSyncYomi && s.err != nil {
					settingsProblem(settingsErrorMessage(m, s.err), a.loadSyncView)
				}
				if s.failed == string(group) && s.saveErr != nil {
					saveProblem(s.saveErr(m), nil)
				}
				if group == settingsGroupSyncYomi && s.syncStartErr != nil {
					saveProblem(s.syncStartErr(m), s.syncStartRetry)
				}
				body()
			})
		}
		busy := s.reloading() || s.saving != "" || s.err != nil
		busyFn := live(func() bool { return s.reloading() || s.saving != "" || s.err != nil })

		sy := s.snap.Settings.SyncYomi
		syncTitle := settingsGroupSyncYomi
		needsSync := needsOn(m, sy.Enabled, m.SettingsSyncEnable())
		needsSyncFn := live(func() string { return needsOn(m, s.snap.Settings.SyncYomi.Enabled, m.SettingsSyncEnable()) })
		section(syncTitle, nil, func() {
			settingSwitchKey("settings-sync-enabled", m.SettingsSyncEnable(), "",
				live(func() bool { return s.snap.Settings.SyncYomi.Enabled }), busyFn, func(v bool) {
					a.saveSync(syncTitle, backend.SyncSettingsPatch{SyncYomiEnabled: &v}, nil)
				})
			settingsSub(func() {
				a.settingText("sy-host", m.SettingsSyncServerAddress(), "", sy.Host, textOpts{wide: true, placeholder: "https://", off: busy, why: needsSync}, func(v string) error {
					a.saveSync(syncTitle, backend.SyncSettingsPatch{SyncYomiHost: &v}, nil)
					return nil
				})
				a.settingText("sy-key", m.SettingsSyncAPIKey(), m.SettingsSyncAPIKeyHint(), "", textOpts{password: true, placeholder: "••••••••", off: busy, why: needsSync}, func(v string) error {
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
					n, err := parseCount(v, locales.Messages.SettingsSyncAutoInterval)
					if err != nil {
						return err
					}
					iso := fmt.Sprintf("PT%dM", n)
					a.saveSync(syncTitle, backend.SyncSettingsPatch{SyncInterval: &iso}, nil)
					return nil
				})
			})
		})
		settingsSection("", "", func() {
			for _, r := range []struct {
				key   string
				label string
				get   func() bool
				patch func(*backend.SyncSettingsPatch, *bool)
			}{
				{"settings-sync-manga", m.SettingsSyncManga(), func() bool { return s.snap.Settings.SyncYomi.Data.Manga }, func(p *backend.SyncSettingsPatch, v *bool) { p.SyncDataManga = v }},
				{"settings-sync-chapters", m.SettingsSyncChapters(), func() bool { return s.snap.Settings.SyncYomi.Data.Chapters }, func(p *backend.SyncSettingsPatch, v *bool) { p.SyncDataChapters = v }},
				{"settings-sync-history", m.SettingsSyncHistory(), func() bool { return s.snap.Settings.SyncYomi.Data.History }, func(p *backend.SyncSettingsPatch, v *bool) { p.SyncDataHistory = v }},
				{"settings-sync-categories", m.SettingsSyncCategories(), func() bool { return s.snap.Settings.SyncYomi.Data.Categories }, func(p *backend.SyncSettingsPatch, v *bool) { p.SyncDataCategories = v }},
				{"settings-sync-tracking", m.SettingsSyncTracking(), func() bool { return s.snap.Settings.SyncYomi.Data.Tracking }, func(p *backend.SyncSettingsPatch, v *bool) { p.SyncDataTracking = v }},
			} {
				r := r
				settingSwitchWhy(r.key, r.label, "", live(r.get), busyFn, needsSyncFn, func(nv bool) {
					var p backend.SyncSettingsPatch
					r.patch(&p, &nv)
					a.saveSync(syncTitle, p, nil)
				})
			}
			settingRowLive(m.SettingsSyncNow(), live(func() string {
				if s.starting {
					return m.SettingsSyncSyncing()
				}
				if !s.snap.Settings.SyncYomi.Enabled {
					return m.SettingsSyncDisabled()
				}
				return syncStateText(c.Locale(), m, s.snap.LastSyncStatus)
			}), func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					ui.Show(live(func() bool { return s.starting }), func() {
						spinner().Style(style.Width(14), style.Height(14), style.Opacity(0.7))
					})
					// The title already says what syncs now, so the button keeps one short word and the hint reports progress.
					settingsTextButtonEnd(m.SettingsTabSync()).Label(m.SettingsSyncNow()).Disabled(live(func() bool {
						return s.reloading() || s.saving != "" || !s.snap.Settings.SyncYomi.Enabled || s.starting || s.err != nil
					})).
						OnClick(act(a.startSyncNow))
				})
			})
		})

		a.koSyncSettings(s, section, busy)
	})
}

func (a *app) koSyncSettings(s *syncView, section func(settingsGroup, *settingTip, func()), busy bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	title := settingsGroupKOReader
	ko := s.snap.KoSyncStatus
	var tip *settingTip
	if !ko.IsLoggedIn {
		tip = staticTip("ko-sync", m.SettingsKOIntro())
	}
	connFn := live(func() bool { return s.reloading() || s.connecting || s.err != nil })
	section(title, tip, func() {
		if ko.IsLoggedIn {
			who, addr := m.SettingsKOConnected(), ""
			if ko.Username != nil {
				who = m.SettingsConnected(*ko.Username)
			}
			if ko.ServerAddress != nil {
				addr = *ko.ServerAddress
			}
			settingRow(who, addr, func() {
				settingsQuietButton(m.SettingsDisconnect()).Disabled(connFn).OnClick(act(a.disconnectKoSync))
			})
		} else {
			settingsTile().Style(style.Gap(8)).Children(func() {
				field := func(key, label, ph string, v *string, password bool) {
					row, in := kitTextInput(v, kitInputOpts{Size: sizeSM, Label: label, Placeholder: ph, Password: password, DisabledFn: connFn})
					row.Key(key)
					in.OnSubmit(act(a.connectKoSync))
				}
				field("ko-addr", m.SettingsKOAddress(), m.SettingsKOAddressPlaceholder(), &s.koAddr, false)
				ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
					ui.Column().Style(style.Grow(1), style.Basis(160), style.MinWidth(0)).Children(func() { field("ko-user", m.SettingsKOUsername(), m.SettingsKOUsernamePlaceholder(), &s.koUser, false) })
					ui.Column().Style(style.Grow(1), style.Basis(160), style.MinWidth(0)).Children(func() { field("ko-pass", m.SettingsKOPassword(), m.SettingsKOPasswordPlaceholder(), &s.koPass, true) })
					settingsSolidButtonLive("settings-ko-connect", live(func() string {
						if s.connecting {
							return m.SettingsConnecting()
						}
						return m.SettingsConnect()
					}), live(func() bool {
						return connFn() || strings.TrimSpace(s.koAddr) == "" || strings.TrimSpace(s.koUser) == "" || s.koPass == ""
					}), a.connectKoSync)
				})
			})
		}
		ui.DynamicOn(live(func() string {
			if s.koErr == nil {
				return ""
			}
			return s.koErr(m)
		}), func(msg string) {
			if msg != "" {
				settingsProblem(msg, nil)
			}
		})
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
					return catalogError(locales.Messages.SettingsKOToleranceError)
				}
				save(backend.SyncSettingsPatch{KoreaderSyncPercentageTolerance: &f})
				return nil
			})
	})
}
