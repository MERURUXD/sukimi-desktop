package main

import (
	"bytes"
	"os"
	"path/filepath"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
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

func (a *app) backupSettingsView() {
	unported("settings_backup.go:app.backupSettingsView")
}

func (a *app) restoreSheet(s *backupView) {
	unported("settings_backup.go:app.restoreSheet")
}
