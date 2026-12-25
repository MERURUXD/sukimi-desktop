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
func (a *app) saveServerConf(p backend.ServerSettingsPatch) {
	f := a.serverConf
	server, ok := a.conn.(backend.ServerConfig)
	if f == nil || !ok || !f.loaded || f.loading || f.saving || f.err != nil {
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
				// A failed write or timeout may still have changed the server. Reread its state and do not offer to retry the old write;
				// that could replay a value the user changed or withdrew. Keep an unsaved input draft available for explicit resubmission.
				f.saveErr = func(m locales.Messages) string { return settingsSaveErrorMessage(m, err) }
				a.loadServerConf()
				return
			}
			f.settings = v
		}
	})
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
	type scKey struct {
		loaded     bool
		loading    bool
		saving     bool
		hasErr     bool
		forbidden  bool
		hasSaveErr bool
		settings   backend.ServerSettings
		backups    int
	}
	ui.DynamicOn(live(func() scKey {
		backups := 0
		if b := a.serverBackups; b != nil {
			backups = b.rev
		}
		return scKey{
			loaded:     f.loaded,
			loading:    f.loading,
			saving:     f.saving,
			hasErr:     f.err != nil,
			forbidden:  errors.Is(f.err, backend.ErrForbidden),
			hasSaveErr: f.saveErr != nil,
			settings:   f.settings,
			backups:    backups,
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
		off := f.saving || f.loading || f.err != nil
		offFn := live(func() bool { return f.saving || f.loading || f.err != nil })
		busyFn := live(func() bool { return f.saving || f.loading })
		v := f.settings
		pick := func(key, label, hint string, opts [][2]string, value int, set func(*backend.ServerSettingsPatch, *int)) {
			s := strconv.Itoa(value)
			if !hasOption(opts, s) {
				opts = append(opts, [2]string{s, s})
			}
			a.settingPick(key, label, hint, opts, s, off, func(k string) {
				n, _ := strconv.Atoi(k)
				var p backend.ServerSettingsPatch
				set(&p, &n)
				a.saveServerConf(p)
			})
		}
		count := func(key string, label func(locales.Messages) string, hint, unit string, value int, set func(*backend.ServerSettingsPatch, *int)) {
			a.settingText(key, label(m), hint, strconv.Itoa(value), textOpts{number: true, unit: unit, off: off}, func(s string) error {
				n, err := parseCount(s, label)
				if err != nil {
					return err
				}
				var p backend.ServerSettingsPatch
				set(&p, &n)
				a.saveServerConf(p)
				return nil
			})
		}
		var oneToTen [][2]string
		for n := 1; n <= 10; n++ {
			oneToTen = append(oneToTen, [2]string{strconv.Itoa(n), strconv.Itoa(n)})
		}

		settingsBusySection(m.SettingsServerSection(), m.SettingsSharedReadOnly(), busyFn, func() {
			if f.err != nil {
				settingsProblem(settingsErrorMessage(m, f.err), a.loadServerConf)
			}
			if f.saveErr != nil {
				saveProblem(f.saveErr(m), nil)
			}
			pick("server-library-update", m.SettingsServerLibraryUpdate(), "", settingsUpdateIntervals(m), v.LibraryUpdateHours,
				func(p *backend.ServerSettingsPatch, n *int) { p.LibraryUpdateHours = n })
			pick("server-sources-at-once", m.SettingsMaxSources(), m.SettingsMaxSourcesHint(), oneToTen, v.UpdateSourcesAtOnce,
				func(p *backend.ServerSettingsPatch, n *int) { p.UpdateSourcesAtOnce = n })
		})
		settingsSection("", "", func() {
			pick("server-downloads-at-once", m.SettingsServerDownloadsAtOnce(), m.SettingsServerDownloadsAtOnceHint(), oneToTen, v.DownloadsAtOnce,
				func(p *backend.ServerSettingsPatch, n *int) { p.DownloadsAtOnce = n })
			count("server-downloads-cap", locales.Messages.SettingsServerDownloadsCap, m.SettingsServerDownloadsCapHint(), m.SettingsMegabyteUnit(), v.DownloadsMaxMiB,
				func(p *backend.ServerSettingsPatch, n *int) { p.DownloadsMaxMiB = n })
			count("server-image-cache", locales.Messages.SettingsServerImageCache, m.SettingsServerImageCacheHint(), m.SettingsMegabyteUnit(), v.ImageCacheMiB,
				func(p *backend.ServerSettingsPatch, n *int) { p.ImageCacheMiB = n })
		})
		settingsSection("", "", func() {
			a.settingText("server-proxy", m.SettingsServerProxy(), m.SettingsServerProxyHint(), v.Proxy,
				textOpts{wide: true, placeholder: m.SettingsServerProxyNone(), off: off}, func(s string) error {
					a.saveServerConf(backend.ServerSettingsPatch{Proxy: &s})
					return nil
				})
			settingSwitchKey("server-fake-ip", m.SettingsServerFakeIP(), m.SettingsServerFakeIPHint(),
				live(func() bool { return f.settings.PluginFakeIP }), offFn, func(on bool) {
					a.saveServerConf(backend.ServerSettingsPatch{PluginFakeIP: &on})
				})
		})
		settingsSection("", "", func() {
			pick("server-backup", m.SettingsServerBackup(), m.SettingsServerBackupHint(), settingsUpdateIntervals(m), v.BackupHours,
				func(p *backend.ServerSettingsPatch, n *int) { p.BackupHours = n })
			if v.BackupHours > 0 {
				settingsSub(func() {
					count("server-backup-keep", locales.Messages.SettingsServerBackupKeep, "", "", v.BackupKeep,
						func(p *backend.ServerSettingsPatch, n *int) { p.BackupKeep = n })
				})
			}
			a.serverBackupRows(m, v.BackupHours > 0)
		})
	})
}
