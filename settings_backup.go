package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type backupView struct {
	ctrl    *backupController
	loading bool
	loaded  bool
	err     catalogError
	snap    backupSettingsSnapshot
	saving  string
	failed  string
	saveErr catalogError
	retry   func()

	creating bool
	notice   func(locales.Messages) string
	problem  catalogError

	checking  bool
	fetching  bool
	validated backend.ValidatedBackup
	// 校验过的备份在 path 的文件里，或从 Suwayomi 取来、在 data 里（carry 是一并读下的标记）
	path      string
	data      []byte
	carry     *suwayomiMarks
	sheet     bool
	opts      backend.RestoreOptions
	restoring bool
	status    backend.RestoreStatus
}

func (s *backupView) busy() bool {
	return s.creating || s.checking || s.fetching || s.restoring
}

// dropValidated 丢掉这次校验和要恢复的备份。
func (s *backupView) dropValidated() {
	s.validated, s.path, s.data, s.carry = nil, "", nil, nil
}

func (a *app) openBackupView() *backupView {
	if server, ok := a.conn.(backend.Backups); a.backupView == nil && ok {
		settings, _ := a.conn.(backend.BackupSettings)
		a.backupView = &backupView{ctrl: &backupController{client: server, settings: settings}}
		a.loadBackupView()
	}
	return a.backupView
}

func (a *app) loadBackupView() {
	s := a.backupView
	if s == nil || s.ctrl.settings == nil || s.loading || s.saving != "" {
		return
	}
	s.loading, s.err = true, nil
	ctx, ctrl := a.sessionCtx, s.ctrl
	a.later(func() func() {
		snap, err := ctrl.loadSettings(ctx)
		return func() {
			s.loading = false
			if err != nil {
				s.err = func(m locales.Messages) string {
					return m.SettingsErrorBackupSettingsLoad(backupErrorDetail(m, err))
				}
				return
			}
			s.snap, s.loaded = snap, true
		}
	})
}

func (a *app) saveBackupSettings(group settingsGroup, p backend.AutoBackupSettingsPatch) {
	s := a.backupView
	if s == nil || !s.loaded || s.saving != "" {
		return
	}
	s.saving, s.failed, s.saveErr = string(group), "", nil
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		got, err := ctrl.saveSettings(ctx, access, p)
		return func() {
			s.saving = ""
			if err != nil {
				s.failed = string(group)
				s.saveErr = func(m locales.Messages) string {
					return m.SettingsSaveFailed(backupErrorDetail(m, err))
				}
				s.retry = func() { a.saveBackupSettings(group, p) }
				return
			}
			s.snap.Settings = got
		}
	})
}

func (a *app) saveDialog() func(mygo.SaveDialogOptions) (string, error) {
	if a.shell.saveCover != nil {
		return a.shell.saveCover
	}
	return mygo.Dialog.Save
}

func (a *app) openDialog() func(mygo.OpenDialogOptions) ([]string, error) {
	if a.shell.openFile != nil {
		return a.shell.openFile
	}
	return mygo.Dialog.Open
}

func backupFileFilter(m locales.Messages) []mygo.FileFilter {
	return []mygo.FileFilter{{Name: m.SettingsBackupFileFilter(), Extensions: []string{"tachibk"}}}
}

func (a *app) createBackup() {
	m := a.messages()
	s := a.backupView
	if s == nil || s.busy() {
		return
	}
	s.creating, s.notice, s.problem = true, nil, nil
	ctx, ctrl, dialog := a.sessionCtx, s.ctrl, a.saveDialog()
	a.later(func() func() {
		path, err := dialog(mygo.SaveDialogOptions{
			Title: m.SettingsBackupSaveDialogTitle(), ButtonLabel: m.SettingsActionSave(), Filters: backupFileFilter(m),
			DefaultPath: "sukimi_" + time.Now().Format("2006-01-02") + ".tachibk",
		})
		if err != nil {
			return func() { s.creating, s.problem = false, locales.Messages.SettingsRestoreSaveDialogFailed }
		}
		if path == "" {
			return func() { s.creating = false }
		}
		tmp := path + ".part"
		f, err := os.Create(tmp)
		if err != nil {
			return func() { s.creating, s.problem = false, locales.Messages.SettingsBackupPathWriteFailed }
		}
		left, err := ctrl.createAndDownload(ctx, f)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			err = os.Rename(tmp, path)
		}
		if err != nil {
			os.Remove(tmp)
			return func() {
				s.creating = false
				s.problem = func(m locales.Messages) string { return m.SettingsBackupFailed(backupErrorDetail(m, err)) }
			}
		}
		name := filepath.Base(path)
		return func() {
			s.creating = false
			s.notice = func(m locales.Messages) string {
				if left > 0 {
					return m.SettingsBackupSavedPartial(name, left)
				}
				return m.SettingsBackupSaved(name)
			}
		}
	})
}

func (a *app) pickRestoreFile() {
	m := a.messages()
	s := a.backupView
	if s == nil || s.busy() {
		return
	}
	s.checking, s.notice, s.problem = true, nil, nil
	ctx, ctrl, dialog := a.sessionCtx, s.ctrl, a.openDialog()
	a.later(func() func() {
		paths, err := dialog(mygo.OpenDialogOptions{Title: m.SettingsChooseBackup(), ButtonLabel: m.SettingsRestoreSelectButton(), Filters: backupFileFilter(m)})
		if err != nil {
			return func() { s.checking, s.problem = false, locales.Messages.SettingsRestoreOpenDialogFailed }
		}
		if len(paths) == 0 {
			return func() { s.checking = false }
		}
		path := paths[0]
		f, err := os.Open(path)
		if err != nil {
			return func() { s.checking, s.problem = false, locales.Messages.SettingsRestoreUnopenable }
		}
		v, err := ctrl.validate(ctx, f, filepath.Base(path))
		f.Close()
		return func() {
			s.checking = false
			if err != nil {
				s.problem = func(m locales.Messages) string { return m.SettingsBackupUnreadable(backupErrorDetail(m, err)) }
				return
			}
			s.validated, s.path, s.data, s.carry, s.sheet, s.opts = v, path, nil, nil, true, backend.RestoreOptions{}
		}
	})
}

func (a *app) startRestore() {
	s := a.backupView
	if s == nil || s.validated == nil || s.restoring {
		return
	}
	v, path, data, carry, opts := s.validated, s.path, s.data, s.carry, s.opts
	if !s.snap.Access.CanManageGlobal {
		opts.IncludeServerSettings = false
	}
	s.sheet, s.restoring, s.problem, s.status = false, true, nil, backend.RestoreStatus{}
	ctx, ctrl := a.sessionCtx, s.ctrl
	a.later(func() func() {
		var job backend.RestoreJob
		var err error
		if data != nil {
			job, err = ctrl.restore(ctx, v, bytes.NewReader(data), ctrl.confirm(v, opts))
		} else {
			f, openErr := os.Open(path)
			if openErr != nil {
				return func() { s.restoring, s.problem = false, locales.Messages.SettingsRestoreMoved }
			}
			job, err = ctrl.restore(ctx, v, f, ctrl.confirm(v, opts))
			f.Close()
		}
		return func() {
			s.dropValidated()
			if err != nil {
				s.restoring = false
				s.problem = func(m locales.Messages) string { return m.SettingsRestoreNotStarted(backupErrorDetail(m, err)) }
				return
			}
			a.pollRestore(job, carry, 0)
		}
	})
}

// pollRestore 等恢复结束；carry 不为 nil 时恢复的是 Suwayomi 的备份，成功后接着搬标记。
func (a *app) pollRestore(job backend.RestoreJob, carry *suwayomiMarks, delay time.Duration) {
	s := a.backupView
	ctx, ctrl := a.sessionCtx, s.ctrl
	a.later(func() func() {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		st, err := ctrl.status(ctx, job)
		return func() {
			if err != nil {
				s.restoring = false
				s.problem = func(m locales.Messages) string { return m.SettingsRestoreProgressFailed(backupErrorDetail(m, err)) }
				return
			}
			s.status = st
			if !st.Terminal() {
				a.pollRestore(job, carry, time.Second)
				return
			}
			s.restoring = false
			if st.Succeeded() {
				s.notice = locales.Messages.SettingsRestoreComplete
				if n := st.Failed; n > 0 {
					s.notice = func(m locales.Messages) string { return m.SettingsRestoreCompletePartial(n) }
				}
				a.loadLibrary()
				if carry != nil {
					a.carryMarks(carry)
				}
			} else {
				s.problem = locales.Messages.SettingsRestoreFailedKeep
				// 提示说恢复了的部分留在书库里，书库就得读出它们
				a.loadLibrary()
			}
		}
	})
}

func restoreStep(m locales.Messages, st backend.RestoreStatus) (string, float32) {
	pct := float32(0)
	if st.TotalManga > 0 {
		pct = float32(st.MangaProgress) / float32(st.TotalManga)
	}
	switch st.State {
	case backend.RestoreCategories:
		return m.SettingsRestoreRestoringCategories(), 0
	case backend.RestoreManga:
		return m.SettingsRestoreRestoringManga(st.MangaProgress, st.TotalManga), pct
	case backend.RestoreMeta:
		return m.SettingsRestoreRestoringProgress(), 1
	case backend.RestoreSettings, backend.RestoreUserSettings:
		return m.SettingsRestoreRestoringSettings(), 1
	}
	return m.SettingsRestorePreparing(), 0
}

func (a *app) backupSettingsView(c *ui.Context) {
	m := locales.In(c.Locale())
	t := c.Theme()
	if a.settingsFresh && a.backupView != nil {
		a.loadBackupView()
	}
	s := a.openBackupView()
	if s == nil {
		return
	}
	busy := s.busy()

	settingsBusySection(c, m.SettingsBackupAndRestore(), "", s.creating || s.checking, func() {
		if s.problem != nil {
			settingsProblem(c, s.problem(m), nil)
		}
		createLabel := m.SettingsBackupDownload()
		if s.creating {
			createLabel = m.SettingsBackupGenerating()
		}
		settingRow(c, m.SettingsBackupNow(), m.SettingsBackupNowHint(), func() {
			b := softButton(c.Key("settings-backup-create"), createLabel)
			b.Disabled(busy)
			b.OnClick(a.createBackup)
		})
		if s.restoring {
			label, pct := restoreStep(m, s.status)
			settingLine(c, func() {
				settingName(c, label)
				hint := m.SettingsRestoreContinueHint()
				if a.cfg.Server == connect.LocalAddr { // 内置 Shiki 随 Sukimi 退出
					hint = m.SettingsRestoreContinueLocalHint()
				}
				settingHint(c, hint)
			}, func() {
				ui.Box(c).Width(180).Height(4).Radius(2).Background(fillColor(t)).Shrink(0).Children(func() {
					ui.Box(c).Width(180 * pct).Height(4).Radius(2).Background(t.Text)
				})
			})
		} else {
			label := m.SettingsChooseBackup()
			if s.checking {
				label = m.SettingsChecking()
			}
			settingRow(c, m.SettingsRestoreFromFile(), "", func() {
				b := softButton(c.Key("settings-backup-restore-file"), label)
				b.Disabled(busy)
				b.OnClick(a.pickRestoreFile)
			})
		}
		if s.problem == nil && s.notice != nil {
			settingsNote(c, s.notice(m))
		}
	})
	a.restoreSheet(c, s)
	a.suwayomiImportSettings(c, s)

	if s.ctrl.settings == nil {
		return
	}
	if s.err != nil || !s.loaded {
		settingsSection(c, m.SettingsAutomaticBackup(), "", func() {
			if s.err != nil {
				settingsProblem(c, s.err(m), a.loadBackupView)
			} else {
				settingsLoading(c)
			}
		})
		return
	}
	acc := s.snap.Access
	section := func(group settingsGroup, body func()) {
		settingsBusySection(c, settingsGroupTitle(m, group), sharedNote(m, acc.Legacy, acc.CanManageGlobal), s.saving == string(group), func() {
			if s.failed == string(group) && s.saveErr != nil {
				saveProblem(c, s.saveErr(m), s.retry)
			}
			body()
		})
	}
	autoBackup := settingsGroupAutomaticBackup
	if !acc.CanManageGlobal {
		section(autoBackup, func() {}) // 普通账号读不到自动备份设置，只留说明
		return
	}
	g := s.snap.Settings
	off := s.saving != ""
	var needsInterval string
	if g.Interval == 0 {
		needsInterval = m.SettingsNeedsBackupInterval()
	}
	save := func(group settingsGroup, p backend.AutoBackupSettingsPatch) error {
		a.saveBackupSettings(group, p)
		return nil
	}
	section(autoBackup, func() {
		a.settingText(c, "bk-interval", m.SettingsBackupInterval(), m.SettingsBackupIntervalHint(), strconv.Itoa(g.Interval), textOpts{number: true, unit: m.SettingsDayUnit(), off: off}, func(v string) error {
			n, err := parseCount(m, v, m.SettingsBackupInterval())
			if err != nil {
				return err
			}
			return save(autoBackup, backend.AutoBackupSettingsPatch{BackupInterval: &n})
		})
		a.settingText(c, "bk-time", m.SettingsBackupTime(), m.SettingsBackupTimeHint(), g.Time, textOpts{number: true, off: off, why: needsInterval}, func(v string) error {
			if _, err := time.Parse("15:04", v); err != nil {
				return localizedSettingError(m.SettingsBackupTimeError())
			}
			return save(autoBackup, backend.AutoBackupSettingsPatch{BackupTime: &v})
		})
		a.settingText(c, "bk-ttl", m.SettingsBackupRetention(), m.SettingsBackupRetentionHint(), strconv.Itoa(g.TTL), textOpts{number: true, unit: m.SettingsDayUnit(), off: off, why: needsInterval}, func(v string) error {
			n, err := parseCount(m, v, m.SettingsBackupRetention())
			if err != nil {
				return err
			}
			return save(autoBackup, backend.AutoBackupSettingsPatch{BackupTTL: &n})
		})
		a.settingText(c, "bk-path", m.SettingsBackupDirectory(), m.SettingsBackupDirectoryHint(), g.Path, textOpts{wide: true, placeholder: m.SettingsDefault(), off: off}, func(v string) error {
			if strings.ContainsRune(v, 0) {
				return localizedSettingError(m.SettingsBackupPathInvalid())
			}
			return save(autoBackup, backend.AutoBackupSettingsPatch{BackupPath: &v})
		})
	})

	inc := settingsGroupBackupIncludes
	type item struct {
		label, hint string
		v           bool
		patch       func(*backend.AutoBackupSettingsPatch, *bool)
	}
	items := []item{
		{m.SettingsManga(), "", g.IncludeManga, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeManga = v }},
		{m.SettingsCategories(), "", g.IncludeCategories, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeCategories = v }},
		{m.SettingsChaptersProgress(), "", g.IncludeChapters, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeChapters = v }},
		{m.SettingsReadingHistory(), "", g.IncludeHistory, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeHistory = v }},
		{m.SettingsRestoreTracking(), "", g.IncludeTracking, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeTracking = v }},
		{m.SettingsClientData(), m.SettingsClientDataHint(), g.IncludeClientData, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeClientData = v }},
		{m.SettingsServerSection(), "", g.IncludeServerSettings, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeServerSettings = v }},
	}
	if g.IncludeUserSettings != nil { // 旧服务端没有账号，也就没有这一项
		items = append(items, item{m.SettingsUserSettings(), "", *g.IncludeUserSettings,
			func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeUserSettings = v }})
	}
	section(inc, func() {
		for i, it := range items {
			if settingSwitchKey(c, "settings-backup-include-"+strconv.Itoa(i), it.label, it.hint, it.v, off) {
				nv := !it.v
				var p backend.AutoBackupSettingsPatch
				it.patch(&p, &nv)
				save(inc, p)
			}
		}
	})
}

func (a *app) restoreSheet(c *ui.Context, s *backupView) {
	if !s.sheet || s.validated == nil {
		return
	}
	t := c.Theme()
	m := locales.In(c.Locale())
	v := s.validated
	openDialog(c, "backup-sheet", &s.sheet, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(480).MaxHeight(560).Padding(20).Gap(8).Radius(sheetR)).Label(m.SettingsRestoreSheetTitle())
		ui.Text(c, m.SettingsRestorePrompt(v.Name())).FontSize(fontTitle).Bold().Wrap()
		settingHint(c, m.SettingsRestoreMergeHint())
		if miss := v.MissingSources(); len(miss) > 0 {
			ui.Text(c, m.SettingsMissingSources(len(miss))).FontSize(fontBody).Wrap().Margin(8, 0, 0, 0)
			ui.Row(c).Wrap().Gap(6).Children(func() {
				for _, m := range miss {
					name := m.Name
					if name == "" {
						name = m.ID
					}
					ui.Box(c).Height(26).Padding(0, 10).Radius(13).Center().Background(fillColor(t)).Children(func() {
						ui.Text(c, name).FontSize(fontSmall).SingleLine()
					})
				}
			})
		}
		if miss := v.MissingTrackers(); len(miss) > 0 {
			names := make([]string, len(miss))
			for i, m := range miss {
				names[i] = m.Name
			}
			settingHint(c, m.SettingsMissingTrackers(strings.Join(names, ", ")))
		}
		acc := s.snap.Access
		// 勾选只是这次恢复的选项，点「开始恢复」才用上；勾选框贴着正文左边，悬停底往外伸
		ui.Column(c).Margin(4, -rowPadX, 0, -rowPadX).Children(func() {
			if s.ctrl.settings == nil {
				return
			}
			hint := m.SettingsRestoreServerSettingsHint()
			if !acc.CanManageGlobal {
				hint = m.SettingsSharedReadOnly()
			}
			server := checkRow(c, "settings-restore-server-settings", m.SettingsRestoreServerSettings(), hint, s.opts.IncludeServerSettings, !acc.CanManageGlobal, nil)
			if !acc.CanManageGlobal {
				server.Opacity(0.45)
			}
			if server.Clicked() && acc.CanManageGlobal {
				s.opts.IncludeServerSettings = !s.opts.IncludeServerSettings
			}
			if !acc.Legacy && checkRow(c, "settings-restore-personal-settings", m.SettingsRestorePersonalSettings(), m.SettingsRestorePersonalSettingsHint(), s.opts.IncludeUserSettings, false, nil).Clicked() {
				s.opts.IncludeUserSettings = !s.opts.IncludeUserSettings
			}
		})
		ui.Row(c).Gap(8).Justify(ui.End).Margin(12, 0, 0, 0).Children(func() {
			softButton(c.Key("settings-restore-cancel"), m.CommonCancel()).OnClick(func() {
				s.sheet = false
				s.dropValidated()
			})
			// 备份设置权限还在载入时不让开始：载入前「恢复服务端设置」只能是关着的
			settingsSolidButton(c, "settings-restore-start", m.SettingsRestoreStart(), s.ctrl.settings != nil && s.loading, a.startRestore)
		})
	})
	if !s.sheet && !s.restoring { // Esc 或点外面关掉：丢掉这次校验
		s.dropValidated()
	}
}
