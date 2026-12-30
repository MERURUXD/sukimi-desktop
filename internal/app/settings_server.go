package app

import (
	"errors"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// serverConf holds Shiki server settings. Do not snapshot them; read current server state on each visit before editing.
type serverConf struct {
	loading, loaded, saving bool
	err                     error // Read error; a permission failure only explains that changes require an admin.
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
	if !errors.Is(f.err, backend.ErrForbidden) {
		f.err = nil
	}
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

// saveServerConf writes one setting at a time. Wait in the background for writes that can trigger cleanup, such as lowering the cache limit.
// done may be nil. The result is false, and done is never called, when no write can start now.
func (a *app) saveServerConf(p backend.ServerSettingsPatch, done func(ok bool)) bool {
	f := a.serverConf
	server, ok := a.conn.(backend.ServerConfig)
	if f == nil || !ok || !f.loaded || f.loading || f.saving || f.err != nil {
		return false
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
			if err == nil {
				f.settings = v
			}
			if done != nil {
				defer done(err == nil)
			}
			if err != nil {
				// A failed write or timeout may still have changed the server. Reread its state and do not offer to retry the old write;
				// that could replay a value the user changed or withdrew. Keep an unsaved input draft available for explicit resubmission.
				f.saveErr = func(m locales.Messages) string { return settingsSaveErrorMessage(m, err) }
				a.loadServerConf()
			}
		}
	})
	return true
}

func (a *app) serverConfSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	if _, ok := a.conn.(backend.ServerConfig); !ok {
		return // Only Shiki exposes server settings here. Omit the group on other backends.
	}
	if a.serverConf == nil {
		a.serverConf = &serverConf{}
		a.loadServerConf()
		a.checkServerBackups()
	} else if a.settingsFresh {
		a.loadServerConf()
		a.checkServerBackups()
	}
	f := a.serverConf
	// Rows follow their values live. Rebuilding them on every save would take the focus and swallow a click in progress.
	type scKey struct {
		loaded    bool
		forbidden bool
		hasErr    bool
		backingUp bool
		backups   int
	}
	ui.DynamicOn(live(func() scKey {
		backups := 0
		if b := a.serverBackups; b != nil {
			backups = b.rev
		}
		return scKey{
			loaded:    f.loaded,
			forbidden: errors.Is(f.err, backend.ErrForbidden),
			hasErr:    f.err != nil,
			backingUp: f.settings.BackupHours > 0,
			backups:   backups,
		}
	}), func(_ scKey) {
		if errors.Is(f.err, backend.ErrForbidden) || !f.loaded {
			settingsSection(m.SettingsServerSection(), m.SettingsSharedReadOnly(), func() {
				switch {
				case errors.Is(f.err, backend.ErrForbidden):
				case f.err != nil:
					settingsProblem(settingsErrorMessage(m, f.err), a.loadServerConf)
				default:
					settingsLoading()
				}
			})
			return
		}
		offFn := live(func() bool { return f.saving || f.loading || f.err != nil })
		busyFn := live(func() bool { return f.saving || f.loading })
		pick := func(key, label string, tip *settingTip, value func() int, set func(*backend.ServerSettingsPatch, *int)) {
			current := func() string { return strconv.Itoa(value()) }
			a.settingPickTip(key, label, tip, func() [][2]string {
				opts, v := settingsUpdateIntervals(m), current()
				if !hasOption(opts, v) {
					opts = append(opts, [2]string{v, settingsUpdateIntervalLabel(m, v)})
				}
				return opts
			}, live(current), offFn, func(k string) {
				n, _ := strconv.Atoi(k)
				var p backend.ServerSettingsPatch
				set(&p, &n)
				a.saveServerConf(p, nil)
			})
		}
		oneToTen := func(key, label string, tip *settingTip, value func() int, set func(*backend.ServerSettingsPatch, *int)) {
			a.settingStepper(key, label, "", settingStepOpts{
				min: 1, max: 10, value: value, off: func() bool { return f.err != nil }, tip: tip,
				save: func(n int, done func(bool)) bool {
					var p backend.ServerSettingsPatch
					set(&p, &n)
					return a.saveServerConf(p, done)
				},
			})
		}
		count := func(key string, label func(locales.Messages) string, hint string, tip *settingTip, unit string, value func() int, set func(*backend.ServerSettingsPatch, *int)) {
			a.settingTextLive(key, label(m), hint, func() string { return strconv.Itoa(value()) }, textOpts{number: true, unit: unit, offFn: offFn, tip: tip}, func(s string) error {
				n, err := parseCount(s, label)
				if err != nil {
					return err
				}
				var p backend.ServerSettingsPatch
				set(&p, &n)
				a.saveServerConf(p, nil)
				return nil
			})
		}

		settingsBusySection(m.SettingsServerSection(), m.SettingsSharedReadOnly(), busyFn, func() {
			if f.err != nil {
				settingsProblem(settingsErrorMessage(m, f.err), a.loadServerConf)
			}
			ui.DynamicOn(live(func() string {
				if f.saveErr == nil {
					return ""
				}
				return f.saveErr(m)
			}), func(msg string) { saveProblem(msg, nil) })
			pick("server-library-update", m.SettingsServerLibraryUpdate(), nil, func() int { return f.settings.LibraryUpdateHours },
				func(p *backend.ServerSettingsPatch, n *int) { p.LibraryUpdateHours = n })
			oneToTen("server-sources-at-once", m.SettingsMaxSources(), nil, func() int { return f.settings.UpdateSourcesAtOnce },
				func(p *backend.ServerSettingsPatch, n *int) { p.UpdateSourcesAtOnce = n })
		})
		settingsSection("", "", func() {
			oneToTen("server-downloads-at-once", m.SettingsServerDownloadsAtOnce(), staticTip("server-downloads-at-once", m.SettingsServerDownloadsAtOnceHint()), func() int { return f.settings.DownloadsAtOnce },
				func(p *backend.ServerSettingsPatch, n *int) { p.DownloadsAtOnce = n })
			count("server-downloads-cap", locales.Messages.SettingsServerDownloadsCap, "", staticTip("server-downloads-cap", m.SettingsServerDownloadsCapHint()), m.SettingsMegabyteUnit(), func() int { return f.settings.DownloadsMaxMiB },
				func(p *backend.ServerSettingsPatch, n *int) { p.DownloadsMaxMiB = n })
			count("server-image-cache", locales.Messages.SettingsServerImageCache, m.SettingsServerImageCacheHint(), nil, m.SettingsMegabyteUnit(), func() int { return f.settings.ImageCacheMiB },
				func(p *backend.ServerSettingsPatch, n *int) { p.ImageCacheMiB = n })
		})
		settingsSection("", "", func() {
			a.settingTextLive("server-proxy", m.SettingsServerProxy(), "", func() string { return f.settings.Proxy },
				textOpts{wide: true, placeholder: m.SettingsServerProxyNone(), offFn: offFn, tip: staticTip("server-proxy", m.SettingsServerProxyHint())}, func(s string) error {
					a.saveServerConf(backend.ServerSettingsPatch{Proxy: &s}, nil)
					return nil
				})
			settingSwitchTip("server-fake-ip", m.SettingsServerFakeIP(), staticTip("server-fake-ip", m.SettingsServerFakeIPHint()),
				live(func() bool { return f.settings.PluginFakeIP }), offFn, func(on bool) {
					a.saveServerConf(backend.ServerSettingsPatch{PluginFakeIP: &on}, nil)
				})
		})
		settingsSection("", "", func() {
			pick("server-backup", m.SettingsServerBackup(), staticTip("server-backup", m.SettingsServerBackupHint()), func() int { return f.settings.BackupHours },
				func(p *backend.ServerSettingsPatch, n *int) { p.BackupHours = n })
			if f.settings.BackupHours > 0 {
				settingsSub(func() {
					count("server-backup-keep", locales.Messages.SettingsServerBackupKeep, "", nil, "", func() int { return f.settings.BackupKeep },
						func(p *backend.ServerSettingsPatch, n *int) { p.BackupKeep = n })
				})
			}
			a.serverBackupRows(m, f.settings.BackupHours > 0)
		})
	})
}
