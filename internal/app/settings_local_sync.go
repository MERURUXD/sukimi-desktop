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
	syncSaveFailed
	syncReady
	syncForgetFailed
	syncPreviewing
	syncPreviewFailed
	syncPreviewed
	syncConsent
	syncRunning
	syncDone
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
	progress   string
	cancel     context.CancelFunc
	autoWrite  bool // An automatic sync setting is being stored.
	autoErr    bool
}

func (s *localSyncView) storing() bool { return s.phase == syncLoading || s.phase == syncLoadFailed }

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

func (a *app) previewLocalSync(s *localSyncView) {
	if s.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(a.sessionCtx)
	s.phase, s.cancel = syncPreviewing, cancel
	a.later(func() func() {
		coverage, err := s.host.PreviewSyncYomi(ctx)
		return func() {
			defer cancel()
			s.cancel = nil
			switch {
			case ctx.Err() != nil:
				s.phase = syncCanceled
			case err != nil:
				s.phase = syncPreviewFailed
			default:
				s.coverage, s.phase = coverage, syncPreviewed
			}
		}
	})
}

func (a *app) runLocalSync(s *localSyncView, phase localSyncPhase) {
	r := a.syncRunner()
	if s != a.localSync || r == nil || s.phase != phase || (phase != syncPreviewed && phase != syncConsent) {
		return
	}
	confirm := phase == syncConsent
	started := a.syncRound(r, s.connection, confirm, true, func(stage string) { s.progress = stage }, func(err error, canceled bool) {
		s.cancel = nil
		switch {
		case err == nil:
			s.phase = syncDone
		case canceled:
			s.phase = syncCanceled
		case errors.Is(err, connect.ErrSyncYomiConsent) && !confirm:
			s.phase = syncConsent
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
	if a.localSync == nil {
		a.localSync = &localSyncView{host: a.dial.LocalSync()}
		a.loadLocalSync(a.localSync)
	}
	s, r := a.localSync, a.syncRunner()
	m := locales.In(ui.Current().Locale())
	type view struct {
		phase localSyncPhase
		bg    bool // An automatic round owns the runner.
	}
	settingsSection(m.SettingsSyncYomiTitle(), m.SettingsSyncYomiManual(), func() {
		ui.DynamicOn(live(func() view { return view{s.phase, r != nil && r.running && !r.manual} }), func(v view) {
			phase := v.phase
			switch phase {
			case syncLoading:
				settingsLoading()
				return
			case syncLoadFailed:
				settingsProblem(m.SettingsSyncYomiStorage(), func() { a.loadLocalSync(s) })
				return
			case syncEdit, syncInvalid, syncSaveFailed:
				if phase == syncInvalid {
					settingsProblem(m.SettingsSyncYomiInvalid(), nil)
				}
				if phase == syncSaveFailed {
					settingsProblem(m.SettingsSyncYomiStorage(), nil)
				}
				settingsTile().Style(style.Gap(8)).Children(func() {
					save := func() { a.storeLocalSync(s, false) }
					row, _ := kitTextInput(&s.connection.URL, kitInputOpts{Size: sizeSM, Label: m.SettingsSyncServerAddress(), Placeholder: "https://"})
					row.Key("local-sync-url")
					row, in := kitTextInput(&s.connection.Token, kitInputOpts{Size: sizeSM, Label: "API Key", Placeholder: "API Key", Password: true})
					row.Key("local-sync-token")
					in.OnSubmit(act(save))
					settingsSolidButton("local-sync-save", m.SettingsSyncYomiSave(), false, save)
				})
				return
			}
			settingRow(m.SettingsSyncServerAddress(), s.connection.URL, func() {
				if s.cancel != nil {
					softButton(m.CommonCancel()).OnClick(act(s.cancel))
				} else if phase == syncPreviewed || phase == syncConsent {
					softButton(m.CommonCancel()).OnClick(act(func() { s.phase = syncReady }))
				} else {
					softButton(m.SettingsSyncYomiForget()).OnClick(act(func() { a.storeLocalSync(s, true) }))
				}
			})
			switch phase {
			case syncPreviewing:
				settingsLoading()
				return
			case syncRunning:
				ui.DynamicOn(live(func() string { return s.progress }), func(stage string) {
					msg := m.SettingsSyncSyncing()
					switch stage {
					case "probe":
						msg = m.SettingsSyncYomiProbe()
					case "prepare":
						msg = m.SettingsSyncYomiPrepare()
					case "merge":
						msg = m.SettingsSyncMerging()
					case "apply":
						msg = m.SettingsSyncRestoring()
					}
					settingsNote(msg)
				})
				return
			case syncPreviewed, syncConsent:
				c := s.coverage
				settingsNote(m.SettingsSyncYomiCoverage(c.Manga, c.Skipped, c.Categories))
				if v.bg {
					settingsNote(m.SettingsSyncYomiBackground())
				} else if phase == syncConsent {
					settingsNote(m.SettingsSyncYomiConsent(s.connection.URL))
					settingsSolidButton("local-sync-confirm", m.SettingsSyncYomiConfirm(), false, func() { a.runLocalSync(s, syncConsent) })
				} else {
					settingsSolidButton("local-sync-start", m.SettingsSyncNow(), false, func() { a.runLocalSync(s, syncPreviewed) })
				}
				return
			case syncForgetFailed:
				settingsProblem(m.SettingsSyncYomiStorage(), nil)
			case syncPreviewFailed:
				settingsProblem(m.SettingsSyncYomiPreviewFailed(), nil)
			case syncFailed:
				settingsProblem(m.SettingsSyncYomiFailed(), nil)
			case syncDone:
				settingsNote(m.SettingsSyncYomiDone())
			case syncCanceled:
				settingsNote(m.SettingsSyncYomiCanceled())
			}
			settingsSolidButton("local-sync-preview", m.SettingsSyncYomiPreview(), false, func() { a.previewLocalSync(s) })
		})
	})
	if r != nil {
		a.autoSyncSettings(s, r)
	}
}

func (a *app) autoSyncSettings(s *localSyncView, r *autoSync) {
	m := locales.In(ui.Current().Locale())
	ui.DynamicOn(live(func() string { return r.conn.URL }), func(host string) {
		if host == "" {
			return
		}
		settingsSection(m.SettingsSyncYomiAutoTitle(), "", func() {
			ui.Show(live(func() bool { return s.autoErr }), func() { settingsProblem(m.SettingsSyncYomiStorage(), nil) })
			settingSwitchKey("local-sync-auto", m.SettingsSyncYomiAuto(), m.SettingsSyncYomiAutoHint(host),
				live(func() bool { return r.conn.Auto }), live(func() bool { return s.autoWrite || s.storing() }),
				func(on bool) { a.setAutoSync(s, on, r.conn.Minutes) })
			ui.Show(live(func() bool { return r.conn.Auto }), func() {
				a.settingTextLive("local-sync-interval", m.SettingsSyncAutoInterval(), m.SettingsSyncYomiIntervalHint(),
					func() string { return strconv.Itoa(r.conn.interval()) }, textOpts{number: true, unit: m.SettingsMinutesUnit()},
					func(v string) error {
						n, err := strconv.Atoi(v)
						if err != nil || n < 1 || n > syncMaxMinutes {
							return catalogError(func(m locales.Messages) string { return m.SettingsSyncYomiIntervalRange() })
						}
						a.setAutoSync(s, true, n)
						return nil
					})
				type status struct {
					text    string
					problem bool
				}
				locale := ui.Current().Locale()
				ui.DynamicOn(live(func() status {
					switch {
					case r.paused:
						return status{m.SettingsSyncYomiAutoPaused(), true}
					case r.running:
						return status{m.SettingsSyncYomiBackground(), false}
					case r.failed:
						return status{m.SettingsSyncYomiAutoRetry(), true}
					case !r.lastOK.IsZero():
						return status{m.SettingsSyncLastSuccess(syncClock(locale, r.lastOK)), false}
					}
					return status{m.SettingsSyncNever(), false}
				}), func(st status) {
					if st.problem {
						settingsProblem(st.text, nil)
					} else {
						settingsNote(st.text)
					}
				})
			})
		})
	})
}
