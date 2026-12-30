package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type localSyncPhase int

const (
	syncLoading localSyncPhase = iota
	syncLoadFailed
	syncEdit
	syncInvalid
	syncNoKey
	syncSaveFailed
	// Phases from here on have a saved connection.
	syncReady
	syncForgetFailed
	syncRunning
	syncConsent
	syncCanceled
	syncFailed
)

// A key cannot be reused by editing the destination. Replace the whole
// protected record, and never persist the host's one-shot consent flag.
// Auto and Minutes ride along so forgetting the connection also stops it.
type syncConnection struct {
	URL, Token string
	Auto       bool `json:",omitempty"`
	Minutes    int  `json:",omitempty"`
}

func (c syncConnection) valid() bool {
	u, err := url.Parse(c.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(c.URL, "?#") || strings.HasSuffix(u.Host, ":") || strings.TrimSpace(c.Token) == "" || strings.ContainsAny(c.Token, "\r\n") {
		return false
	}
	if p := u.Port(); p != "" {
		port, err := strconv.ParseUint(p, 10, 16)
		if err != nil || port == 0 {
			return false
		}
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	return u.Scheme == "https" || u.Scheme == "http" && (strings.EqualFold(u.Hostname(), "localhost") || ip.IsLoopback())
}

type localSyncView struct {
	host       connect.LocalSync
	store      backend.TokenStore
	connection syncConnection
	phase      localSyncPhase
	coverage   connect.SyncYomiCoverage
	covered    bool // coverage belongs to the pending consent.
	progress   string
	cancel     context.CancelFunc
	autoWrite  bool // An automatic sync setting is being stored.
	autoErr    bool
}

func (s *localSyncView) storing() bool { return s.phase == syncLoading || s.phase == syncLoadFailed }

func (s *localSyncView) connected() bool { return s.phase >= syncReady }

func (a *app) hasLocalSync() bool {
	return a.conn != nil && a.cfg != nil && a.cfg.Server == connect.LocalAddr && a.account.Kind == backend.Shiki && a.account.Resolved() && a.account.Instance == a.info.Instance && a.dial.LocalSync() != nil
}

func syncSlot(keys backend.Keyring, account backend.Account) backend.TokenStore {
	return keys.For("syncyomi://local/"+strconv.Itoa(account.User), account.Instance)
}

func (a *app) loadLocalSync(s *localSyncView) {
	s.phase = syncLoading
	keys, account := a.keys, a.account
	a.later(func() func() {
		store := syncSlot(keys, account)
		raw, err := backend.LoadSecret(store)
		var saved syncConnection
		phase := syncLoadFailed
		if errors.Is(err, backend.ErrNoToken) {
			phase = syncEdit
		} else if err == nil && json.Unmarshal([]byte(raw), &saved) == nil && saved.valid() {
			phase = syncReady
		}
		return func() {
			s.store, s.phase = store, phase
			if phase == syncReady {
				s.connection = saved
				// The runner's startup read may have failed, for example on a
				// locked keychain. Hand it the record this retry recovered.
				if r := a.syncAuto; r != nil && !r.loaded {
					a.syncSaved(r, saved, true)
				}
			}
		}
	})
}

func (a *app) storeLocalSync(s *localSyncView, forget bool) {
	if s != a.localSync || s.phase == syncLoading || s.phase == syncLoadFailed || s.cancel != nil || s.autoWrite {
		return
	}
	c := syncConnection{URL: strings.TrimSpace(s.connection.URL), Token: strings.TrimSpace(s.connection.Token)}
	if !forget && c.Token == "" {
		s.phase = syncNoKey
		return
	}
	if !forget && !c.valid() {
		s.phase = syncInvalid
		return
	}
	s.phase = syncLoading
	a.later(func() func() {
		var err error
		if forget {
			err = s.store.Clear()
		} else {
			data, _ := json.Marshal(c)
			err = s.store.Save(string(data))
		}
		return func() {
			switch {
			case forget && err != nil:
				s.phase = syncForgetFailed
			case err != nil:
				s.phase = syncSaveFailed
			case forget:
				s.connection = syncConnection{}
				s.phase = syncEdit
			default:
				s.connection = c
				s.phase = syncReady
			}
			if r := a.syncAuto; err == nil && r != nil {
				a.syncSaved(r, s.connection, false)
			}
		}
	})
}

// consentCoverage counts what the pending consent would send. It only reads
// the local library and never contacts the destination.
func (a *app) consentCoverage(s *localSyncView) {
	s.covered = false
	ctx := a.sessionCtx
	a.later(func() func() {
		coverage, err := s.host.PreviewSyncYomi(ctx)
		return func() {
			if err == nil && s.phase == syncConsent {
				s.coverage, s.covered = coverage, true
			}
		}
	})
}

// runLocalSync starts a manual round. Only the consent step sends consent;
// a round the host refuses for lack of it asks the user first.
func (a *app) runLocalSync(s *localSyncView, confirm bool) {
	r := a.syncRunner()
	if s != a.localSync || r == nil || !s.connected() || s.cancel != nil || s.autoWrite || confirm != (s.phase == syncConsent) {
		return
	}
	started := a.syncRound(r, s.connection, confirm, true, func(stage string) { s.progress = stage }, func(err error, canceled bool) {
		s.cancel = nil
		switch {
		case err == nil:
			s.phase = syncReady
		case canceled:
			s.phase = syncCanceled
		case errors.Is(err, connect.ErrSyncYomiConsent) && !confirm:
			s.phase = syncConsent
			a.consentCoverage(s)
		default:
			s.phase = syncFailed
		}
	})
	if started {
		s.phase, s.progress, s.cancel = syncRunning, "", r.cancel
	}
}

// setAutoSync stores the automatic sync choice with the connection record.
func (a *app) setAutoSync(s *localSyncView, auto bool, minutes int) {
	r := a.syncRunner()
	// Storing or forgetting the connection rewrites the same record. A save
	// racing a clear could restore a forgotten key.
	if s != a.localSync || r == nil || s.autoWrite || s.storing() || s.store == nil || r.conn.URL == "" {
		return
	}
	c := r.conn
	c.Auto, c.Minutes = auto, minutes
	s.autoWrite, s.autoErr = true, false
	store := s.store
	a.later(func() func() {
		data, _ := json.Marshal(c)
		err := store.Save(string(data))
		return func() {
			s.autoWrite = false
			if err != nil {
				s.autoErr = true
				return
			}
			s.connection.Auto, s.connection.Minutes = c.Auto, c.Minutes
			if a.syncAuto == r {
				a.syncSaved(r, c, auto && !r.conn.Auto)
			}
		}
	})
}

func (a *app) localSyncSettings() {
	r := a.syncRunner()
	if r == nil {
		return
	}
	if a.localSync == nil {
		a.localSync = &localSyncView{host: a.dial.LocalSync()}
		a.loadLocalSync(a.localSync)
	}
	s := a.localSync
	m := locales.In(ui.Current().Locale())
	settingsSectionTip(m.SettingsSyncYomiTitle(), staticTip("syncyomi-scope", m.SettingsSyncYomiScope()), func() {
		ui.DynamicOn(live(func() localSyncPhase { return s.phase }), func(phase localSyncPhase) {
			switch phase {
			case syncLoading:
				settingsLoading()
			case syncLoadFailed:
				settingsProblem(m.SettingsSyncYomiStorage(), func() { a.loadLocalSync(s) })
			case syncEdit, syncInvalid, syncNoKey, syncSaveFailed:
				a.localSyncForm(s, phase)
			default:
				a.localSyncConnected(s, r, phase)
			}
		})
		settingsShow(live(func() bool { return s.connected() && r.conn.URL != "" }), func() { a.autoSyncSettings(s, r) })
	})
}

func (a *app) localSyncForm(s *localSyncView, phase localSyncPhase) {
	m := locales.In(ui.Current().Locale())
	switch phase {
	case syncInvalid:
		settingsProblem(m.SettingsSyncYomiInvalid(), nil)
	case syncNoKey:
		settingsProblem(m.SettingsSyncYomiNoKey(), nil)
	case syncSaveFailed:
		settingsProblem(m.SettingsSyncYomiStorage(), nil)
	}
	settingsTile().Style(style.Gap(8)).Children(func() {
		save := func() { a.storeLocalSync(s, false) }
		row, _ := kitTextInput(&s.connection.URL, kitInputOpts{Size: sizeSM, Label: m.SettingsSyncServerAddress(), Placeholder: "https://"})
		row.Key("local-sync-url")
		row, in := kitTextInput(&s.connection.Token, kitInputOpts{Size: sizeSM, Label: m.SettingsSyncAPIKey(), Placeholder: m.SettingsSyncAPIKey(), Password: true})
		row.Key("local-sync-token")
		in.OnSubmit(act(save))
		ui.Row().Style(style.Justify(style.End)).Children(func() {
			settingsSolidButton("local-sync-save", m.SettingsSyncYomiSave(), false, save)
		})
	})
}

// localSyncConnected shows the saved destination, one status row shared by
// manual and automatic rounds, and the consent step when the host asks.
func (a *app) localSyncConnected(s *localSyncView, r *autoSync, phase localSyncPhase) {
	c := ui.Current()
	m := locales.In(c.Locale())
	locale := c.Locale()
	// Problems lead the group. The status row keeps the last success.
	ui.DynamicOn(live(func() string {
		switch {
		case s.phase == syncFailed:
			return m.SettingsSyncYomiFailed()
		case s.phase == syncForgetFailed || s.autoErr:
			return m.SettingsSyncYomiStorage()
		case r.paused && s.phase != syncConsent:
			return m.SettingsSyncYomiAutoPaused()
		case r.failed && r.auto() && !r.running:
			return m.SettingsSyncYomiAutoRetry()
		}
		return ""
	}), func(msg string) {
		if msg != "" {
			settingsProblem(msg, nil)
		}
	})
	busy := live(func() bool { return r.running || s.autoWrite })
	settingRow(m.SettingsSyncServerAddress(), s.connection.URL, func() {
		settingsTextButtonEnd(m.SettingsSyncYomiForget()).Disabled(busy).
			OnClick(act(func() { a.storeLocalSync(s, true) }))
	})
	settingRowLive(m.SettingsSyncNow(), live(func() string {
		switch {
		case s.cancel != nil:
			switch s.progress {
			case "probe":
				return m.SettingsSyncYomiProbe()
			case "prepare":
				return m.SettingsSyncYomiPrepare()
			case "merge":
				return m.SettingsSyncMerging()
			case "apply":
				return m.SettingsSyncRestoring()
			}
			return m.SettingsSyncSyncing()
		case r.running:
			return m.SettingsSyncYomiBackground()
		case s.phase == syncCanceled:
			return m.SettingsSyncYomiCanceled()
		case !r.lastOK.IsZero():
			return m.SettingsSyncLastSuccess(syncClock(locale, r.lastOK))
		}
		return m.SettingsSyncNever()
	}), func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Show(live(func() bool { return r.running }), func() {
				spinner().Style(style.Width(14), style.Height(14), style.Opacity(0.7))
			})
			// One button for both, so the keyboard focus stays as a sync starts and ends. Only Cancel is filled.
			canceling := live(func() bool { return s.cancel != nil })
			settingsTextButtonLive(live(func() string {
				if canceling() {
					return m.CommonCancel()
				}
				return m.SettingsTabSync()
			}), canceling).Key("local-sync-now").
				Label(live(func() string {
					if canceling() {
						return m.CommonCancel()
					}
					return m.SettingsSyncNow()
				})).
				Disabled(live(func() bool { return s.cancel == nil && (r.running || s.autoWrite || s.phase == syncConsent) })).
				OnClick(act(func() {
					if s.cancel != nil {
						s.cancel()
						return
					}
					a.runLocalSync(s, false)
				}))
		})
	})
	if phase != syncConsent {
		return
	}
	settingLine(func() {
		settingName(m.SettingsSyncYomiConsent(syncHostName(s.connection.URL)))
		settingHint(m.SettingsSyncYomiConsentHint())
		settingsShow(live(func() bool { return s.covered }), func() {
			settingHint(live(func() string {
				return m.SettingsSyncYomiCoverage(s.coverage.Manga, s.coverage.Skipped, s.coverage.Categories)
			}))
		})
	}, func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			settingsQuietButton(m.CommonCancel()).OnClick(act(func() { s.phase = syncReady }))
			settingsSolidButton("local-sync-confirm", m.SettingsSyncYomiConfirm(), false, func() { a.runLocalSync(s, true) })
		})
	})
}

func syncHostName(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

func (a *app) autoSyncSettings(s *localSyncView, r *autoSync) {
	m := locales.In(ui.Current().Locale())
	settingSwitchTip("local-sync-auto", m.SettingsSyncYomiAuto(), staticTip("local-sync-auto", m.SettingsSyncYomiAutoHint()),
		live(func() bool { return r.conn.Auto }), live(func() bool { return s.autoWrite || s.storing() }),
		func(on bool) { a.setAutoSync(s, on, r.conn.Minutes) })
	settingsSub(func() {
		settingsShow(live(func() bool { return r.conn.Auto }), func() {
			a.settingTextLive("local-sync-interval", m.SettingsSyncYomiInterval(), m.SettingsSyncYomiIntervalHint(),
				func() string { return strconv.Itoa(r.conn.interval()) }, textOpts{number: true, unit: m.SettingsMinutesUnit()},
				func(v string) error {
					n, err := strconv.Atoi(v)
					if err != nil || n < 1 || n > syncMaxMinutes {
						return catalogError(func(m locales.Messages) string { return m.SettingsSyncYomiIntervalRange() })
					}
					a.setAutoSync(s, true, n)
					return nil
				})
		})
	})
}
