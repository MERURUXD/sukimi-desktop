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
type syncConnection struct{ URL, Token string }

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
}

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
			}
		}
	})
}

func (a *app) storeLocalSync(s *localSyncView, forget bool) {
	if s != a.localSync || s.phase == syncLoading || s.phase == syncLoadFailed || s.cancel != nil {
		return
	}
	c := syncConnection{strings.TrimSpace(s.connection.URL), strings.TrimSpace(s.connection.Token)}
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
	if s != a.localSync || s.phase != phase || (phase != syncPreviewed && phase != syncConsent) {
		return
	}
	cfg := connect.SyncYomiConfig{URL: s.connection.URL, Token: s.connection.Token, Confirm: phase == syncConsent}
	ctx, cancel := context.WithCancel(a.sessionCtx)
	s.phase, s.progress, s.cancel = syncRunning, "", cancel
	a.later(func() func() {
		err := s.host.SyncYomi(ctx, cfg, func(stage string) {
			a.post(func() {
				if ctx.Err() == nil {
					s.progress = stage
				}
			})
		})
		return func() {
			defer cancel()
			s.cancel = nil
			switch {
			case err == nil:
				s.phase = syncDone
				a.loadLibrary()
			case ctx.Err() != nil || errors.Is(err, context.Canceled):
				s.phase = syncCanceled
			case errors.Is(err, connect.ErrSyncYomiConsent) && !cfg.Confirm:
				s.phase = syncConsent
			default:
				s.phase = syncFailed
			}
		}
	})
}

func (a *app) localSyncSettings() {
	if a.localSync == nil {
		a.localSync = &localSyncView{host: a.dial.LocalSync()}
		a.loadLocalSync(a.localSync)
	}
	s := a.localSync
	m := locales.In(ui.Current().Locale())
	settingsSection(m.SettingsSyncYomiTitle(), m.SettingsSyncYomiManual(), func() {
		ui.DynamicOn(live(func() localSyncPhase { return s.phase }), func(phase localSyncPhase) {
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
				if phase == syncConsent {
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
}
