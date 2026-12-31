package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type backupView struct {
	ctrl          *backupController
	loading       bool
	loaded        bool
	err           catalogError
	snap          backupSettingsSnapshot
	saving        string
	failed        string
	saveErr       catalogError
	saveSeq       uint64
	reloadPending bool

	creating bool
	notice   func(locales.Messages) string
	// bookmarkNote accompanies the completion notice when some per-account page bookmarks did not become the current user's.
	bookmarkNote       catalogError
	problem            catalogError
	backupOmissions    backend.WorkBackupOmissions
	previewFailed      bool
	loadingWorkPreview bool

	checking  bool
	fetching  bool
	validated backend.ValidatedBackup
	// Keep a local backup by path, or keep a fetched Suwayomi backup in data with its source marks in carry.
	path      string
	data      []byte
	carry     *suwayomiMarks
	sheet     bool
	opts      backend.RestoreOptions
	restoring bool
	status    backend.RestoreStatus
	// restoredAccount is the source account selected for bookmark adoption in the current restore, or nil if none was selected.
	restoredAccount *int
}

func (s *backupView) busy() bool {
	return s.creating || s.checking || s.fetching || s.restoring
}

func (s *backupView) reloading() bool {
	return (s.loading || s.reloadPending) && s.failed != ""
}

// restoreRunning includes waiting for existing page-bookmark writes, submitting the restore, and polling the job.
func (a *app) restoreRunning() bool {
	return a.backupView != nil && a.backupView.restoring
}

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
	if s == nil {
		return
	}
	a.loadWorkBackupPreview(s)
	a.loadBackupSettings()
}

func (a *app) loadBackupSettings() {
	s := a.backupView
	if s == nil || s.ctrl.settings == nil || s.loading || s.saving != "" {
		return
	}
	s.loading, s.err = true, nil
	ctx, ctrl, seq := a.sessionCtx, s.ctrl, s.saveSeq
	a.later(func() func() {
		snap, err := ctrl.loadSettings(ctx)
		return func() {
			if a.backupView != s {
				return
			}
			s.loading = false
			if s.saveSeq == seq {
				if err != nil {
					s.err = func(m locales.Messages) string {
						return m.SettingsErrorBackupSettingsLoad(backupErrorDetail(m, err))
					}
				} else {
					s.snap, s.loaded = snap, true
				}
			}
			if s.reloadPending {
				s.reloadPending = false
				a.loadBackupSettings()
			}
		}
	})
}

func (a *app) loadWorkBackupPreview(s *backupView) {
	preview, ok := s.ctrl.client.(backend.WorkBackupPreview)
	if !ok || s.loadingWorkPreview {
		return
	}
	s.loadingWorkPreview = true
	ctx := a.sessionCtx
	a.later(func() func() {
		omissions, err := preview.WorkBackupOmissions(ctx)
		return func() {
			if a.backupView != s {
				return
			}
			s.loadingWorkPreview = false
			s.previewFailed = err != nil
			if err == nil {
				s.backupOmissions = omissions
			}
		}
	})
}

func (a *app) saveBackupSettings(group settingsGroup, p backend.AutoBackupSettingsPatch) {
	s := a.backupView
	if s == nil || !s.loaded || s.reloading() || s.saving != "" || s.err != nil {
		return
	}
	s.saveSeq++
	s.saving, s.failed, s.saveErr, s.reloadPending = string(group), "", nil, false
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		got, err := ctrl.saveSettings(ctx, access, p)
		return func() {
			if a.backupView != s {
				return
			}
			s.saving = ""
			if err != nil {
				s.failed = string(group)
				s.saveErr = func(m locales.Messages) string {
					return m.SettingsSaveFailed(backupErrorDetail(m, err))
				}
				if s.loading {
					s.reloadPending = true
				} else {
					a.loadBackupSettings()
				}
				return
			}
			s.snap.Settings = got
		}
	})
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
	s.creating, s.notice, s.bookmarkNote, s.problem = true, nil, nil, nil
	ctx, ctrl, dialog := a.sessionCtx, s.ctrl, a.saveDialog(saveKindBackup)
	done := func(notice func(locales.Messages) string, problem catalogError) func() {
		return func() { s.creating, s.notice, s.problem = false, notice, problem }
	}
	a.later(func() func() {
		path, err := dialog(mygo.SaveDialogOptions{
			Title: m.SettingsBackupSaveDialogTitle(), ButtonLabel: m.SettingsActionSave(), Filters: backupFileFilter(m),
			DefaultPath: "sukimi_" + time.Now().Format("2006-01-02") + ".tachibk",
		})
		switch {
		case ctx.Err() != nil:
			return done(nil, nil)
		case errors.Is(err, errFileDialogBusy):
			return done(nil, locales.Messages.CommonFileDialogBusy)
		case err != nil:
			return done(nil, locales.Messages.SettingsRestoreSaveDialogFailed)
		case path == "":
			return done(nil, nil)
		}

		f, err := os.CreateTemp(filepath.Dir(path), ".sukimi-backup-*.part")
		if err != nil {
			return done(nil, locales.Messages.SettingsBackupPathWriteFailed)
		}
		left, err := ctrl.createAndDownload(ctx, f)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			err = os.Rename(f.Name(), path)
		}
		if err != nil {
			os.Remove(f.Name())
			return done(nil, func(m locales.Messages) string { return m.SettingsBackupFailed(backupErrorDetail(m, err)) })
		}
		name := filepath.Base(path)
		return done(func(m locales.Messages) string {
			if left > 0 {
				return m.SettingsBackupSavedPartial(name, left)
			}
			return m.SettingsBackupSaved(name)
		}, nil)
	})
}

func (a *app) pickRestoreFile() {
	m := a.messages()
	s := a.backupView
	if s == nil || s.busy() {
		return
	}
	s.checking, s.notice, s.bookmarkNote, s.problem = true, nil, nil, nil
	ctx, ctrl, dialog := a.sessionCtx, s.ctrl, a.openDialog()
	a.later(func() func() {
		paths, err := dialog(mygo.OpenDialogOptions{Title: m.SettingsChooseBackup(), ButtonLabel: m.SettingsRestoreSelectButton(), Filters: backupFileFilter(m)})
		if errors.Is(err, errFileDialogBusy) {
			return func() { s.checking, s.problem = false, locales.Messages.CommonFileDialogBusy }
		}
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
	s.notice, s.bookmarkNote, s.restoredAccount = nil, nil, opts.SuwayomiAccount
	ctx, ctrl := a.sessionCtx, s.ctrl
	// restoring already blocks new page-bookmark edits. Wait for existing writes to return before submitting so they cannot overwrite imported bookmarks.
	a.afterPageWrites(func() { a.submitRestore(ctx, s, ctrl, v, path, data, carry, opts) })
}

func (a *app) submitRestore(ctx context.Context, s *backupView, ctrl *backupController, v backend.ValidatedBackup, path string, data []byte, carry *suwayomiMarks, opts backend.RestoreOptions) {
	a.later(func() func() {
		var job backend.RestoreJob
		var err error
		if data != nil {
			job, err = ctrl.restore(ctx, v, bytes.NewReader(data), ctrl.confirm(v, opts))
		} else {
			f, openErr := os.Open(path)
			if openErr != nil {
				return func() { a.restoreNotStarted(s, locales.Messages.SettingsRestoreMoved) }
			}
			job, err = ctrl.restore(ctx, v, f, ctrl.confirm(v, opts))
			f.Close()
		}
		return func() {
			s.dropValidated()
			if errors.Is(err, backend.ErrBackupRestoreUnconfirmed) || errors.Is(err, backend.ErrBackupRestoreResult) {
				a.restoreUnconfirmed(s)
				return
			}
			if err != nil {
				a.restoreNotStarted(s, func(m locales.Messages) string { return m.SettingsRestoreNotStarted(backupErrorDetail(m, err)) })
				return
			}
			a.pollRestore(job, carry, 0)
		}
	})
}

// Without a confirmed job, even a completed import could belong to another client.
func (a *app) restoreUnconfirmed(s *backupView) {
	a.restoreNotStarted(s, locales.Messages.SettingsRestoreUnconfirmed)
	a.blockPageMarkEdits()
	a.loadLibrary()
}

func (a *app) restoreNotStarted(s *backupView, problem catalogError) {
	s.restoring, s.problem = false, problem
	if !a.backupTabShown() {
		a.fail(problem(a.messages()))
	}
}

// pollRestore waits for the restore to finish. If it succeeds and carry is set, migrate the marks fetched from Suwayomi separately.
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
			// Report the result in a toast when the backup tab is no longer visible.
			offPage := !a.backupTabShown()
			if errors.Is(err, backend.ErrBackupRestoreUnconfirmed) {
				a.restoreUnconfirmed(s)
				return
			}
			if err != nil {
				s.problem = func(m locales.Messages) string { return m.SettingsRestoreProgressFailed(backupErrorDetail(m, err)) }
				if !restoreJobLost(err) {
					// A transient status failure does not establish that the job stopped. Keep edits blocked and poll again with backoff.
					a.pollRestore(job, carry, min(max(2*delay, time.Second), restorePollMax))
					return
				}
				// Stop polling without assuming what the job wrote. Release the restore-specific edit block, invalidate page bookmarks, and reload the library.
				s.restoring = false
				a.distrustAllPageMarks()
				if offPage {
					a.fail(s.problem(a.messages()))
				}
				a.loadLibrary()
				return
			}
			s.problem, s.status = nil, st
			if !st.Terminal() {
				a.pollRestore(job, carry, time.Second)
				return
			}
			s.restoring = false
			// Even a failed restore may have changed page bookmarks. Treat loaded bookmarks and earlier responses as stale
			// so a later replacement of the whole list cannot overwrite the imported copies.
			a.distrustAllPageMarks()
			if st.Succeeded() {
				s.notice = locales.Messages.SettingsRestoreComplete
				if n := st.Failed; n > 0 {
					s.notice = func(m locales.Messages) string { return m.SettingsRestoreCompletePartial(n) }
				}
				s.bookmarkNote = restoreBookmarkNote(st, s.restoredAccount)
				if offPage {
					if st.Failed > 0 {
						a.fail(s.notice(a.messages()))
					} else {
						a.say(s.notice(a.messages()))
					}
					if note := s.bookmarkNote; note != nil {
						a.say(note(a.messages()))
					}
				}
				a.loadLibrary()
				if carry != nil {
					a.carryMarks(carry)
				}
			} else {
				s.problem = locales.Messages.SettingsRestoreFailedKeep
				if offPage {
					a.fail(s.problem(a.messages()))
				}
				// Refresh the library because a failed job can still leave partially restored entries.
				a.loadLibrary()
			}
		}
	})
}

// Keep backupTabShown independent of shownSettingsTab to avoid recursive tab initialization.
// restorePollMax caps the retry interval when restore status cannot be read.
const restorePollMax = 30 * time.Second

// restoreJobLost reports errors that make polling this job pointless: a lost session or job, or an unreadable result or unsupported status.
// Retry other failures, such as temporary network or server errors.
func restoreJobLost(err error) bool {
	for _, lost := range []error{backend.ErrBackupSessionChanged, backend.ErrBackupNoSession, backend.ErrNotFound,
		backend.ErrBackupRestoreResult, backend.ErrBackupRestoreState} {
		if errors.Is(err, lost) {
			return true
		}
	}
	return false
}

func (a *app) backupTabShown() bool {
	return a.section == sectionSettings && a.settingsTab == "backup"
}

// restoreBookmarkNote explains why per-account page bookmarks were not adopted:
// either the selected account was absent or the job reported unclaimed accounts.
func restoreBookmarkNote(st backend.RestoreStatus, account *int) catalogError {
	switch {
	case st.MetaAccountMissing && account != nil:
		id := strconv.Itoa(*account)
		return func(m locales.Messages) string { return m.SettingsRestoreBookmarksAccountMissing(id) }
	case len(st.UnclaimedMetaAccounts) > 0:
		n := len(st.UnclaimedMetaAccounts)
		return func(m locales.Messages) string { return m.SettingsRestoreBookmarksUnclaimed(n) }
	}
	return nil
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
	c := ui.Current()
	m := locales.In(c.Locale())
	t := ui.Untrack(c.Theme)
	if a.settingsFresh && a.backupView != nil {
		a.loadBackupView()
	}
	s := a.openBackupView()
	if s == nil {
		return
	}
	busyFn := live(func() bool { return s.busy() })

	settingsBusySection(m.SettingsBackupAndRestore(), "", live(func() bool { return s.creating || s.checking }), func() {
		ui.DynamicOn(live(func() string {
			if s.problem == nil {
				return ""
			}
			return s.problem(m)
		}), func(msg string) {
			if msg != "" {
				settingsProblem(msg, nil)
			}
		})
		backupNowTip := liveTip("backup-now", func() []string {
			epoch.Get()
			lines := []string{m.SettingsBackupNowHint()}
			if s.previewFailed {
				lines = append(lines, m.SettingsBackupWorkPreviewUnavailable())
				return lines
			}
			if count := s.backupOmissions.Groups; count > 0 {
				lines = append(lines, m.SettingsBackupWorksOmitted(count))
			}
			if count := s.backupOmissions.MarkedWorks; count > 0 {
				lines = append(lines, m.SettingsBackupWorkMarksOmitted(count))
			}
			return lines
		}, func() bool {
			epoch.Get()
			return s.previewFailed || s.backupOmissions.Groups > 0 || s.backupOmissions.MarkedWorks > 0
		})
		settingRowWith(m.SettingsBackupNow(), "", settingOpts{tip: backupNowTip}, func() {
			settingsQuietButtonLive(live(func() string {
				if s.creating {
					return m.SettingsBackupGenerating()
				}
				return m.SettingsBackupDownload()
			}), m.SettingsBackupGenerating(), m.SettingsBackupDownload()).Disabled(live(func() bool { return busyFn() || s.loadingWorkPreview })).OnClick(act(a.createBackup))
		})
		ui.Show(live(func() bool { return s.restoring }), func() {
			settingLine(func() {
				ui.Text(live(func() string {
					label, _ := restoreStep(m, s.status)
					return label
				})).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
				hint := m.SettingsRestoreContinueHint()
				if a.cfg.Server == connect.LocalAddr { // Embedded Shiki stops when Sukimi exits.
					hint = m.SettingsRestoreContinueLocalHint()
				}
				settingHint(hint)
			}, func() {
				ui.Box().Style(style.Width(180), style.Height(4), style.Radius(2), style.Background(fillColor(t)), style.NoShrink(true)).Children(func() {
					ui.Box().Style(
						style.Height(4), style.Radius(2), style.Background(style.Palette.Text),
						style.Width(live(func() float32 {
							_, pct := restoreStep(m, s.status)
							return 180 * pct
						})),
					)
				})
			})
		}, func() {
			settingRow(m.SettingsRestoreFromFile(), "", func() {
				settingsQuietButtonLive(live(func() string {
					if s.checking {
						return m.SettingsChecking()
					}
					return m.SettingsChooseBackup()
				}), m.SettingsChecking(), m.SettingsChooseBackup()).Disabled(busyFn).OnClick(act(a.pickRestoreFile))
			})
		})
		ui.DynamicOn(live(func() string {
			if s.problem != nil || s.notice == nil {
				return ""
			}
			return s.notice(m)
		}), func(msg string) {
			if msg != "" {
				settingsNote(msg)
			}
		})
		ui.DynamicOn(live(func() string {
			if s.problem != nil || s.notice == nil || s.bookmarkNote == nil {
				return ""
			}
			return s.bookmarkNote(m)
		}), func(msg string) {
			if msg != "" {
				settingsNote(msg)
			}
		})
	})
	a.restoreSheet(s)
	a.suwayomiImportSettings(s)

	if s.ctrl.settings == nil {
		return
	}
	type autoBkKey struct {
		loaded    bool
		reloading bool
		hasErr    bool
		saving    string
		canManage bool
		interval  int
		tm        string
		ttl       int
		path      string
		failed    string
	}
	ui.DynamicOn(live(func() autoBkKey {
		return autoBkKey{
			loaded:    s.loaded,
			reloading: s.reloading(),
			hasErr:    s.err != nil,
			saving:    s.saving,
			canManage: s.snap.Access.CanManageGlobal,
			interval:  s.snap.Settings.Interval,
			tm:        s.snap.Settings.Time,
			ttl:       s.snap.Settings.TTL,
			path:      s.snap.Settings.Path,
			failed:    s.failed,
		}
	}), func(_ autoBkKey) {
		if !s.loaded {
			settingsSection(m.SettingsAutomaticBackup(), "", func() {
				if s.err != nil {
					settingsProblem(s.err(m), a.loadBackupSettings)
				} else {
					settingsLoading()
				}
			})
			return
		}
		acc := s.snap.Access
		section := func(group settingsGroup, body func()) {
			settingsBusySection(settingsGroupTitle(m, group), sharedNote(m, acc.Legacy, acc.CanManageGlobal), live(func() bool { return s.saving == string(group) || (s.reloading() && s.failed == string(group)) }), func() {
				if group == settingsGroupAutomaticBackup && s.err != nil {
					settingsProblem(s.err(m), a.loadBackupSettings)
				}
				if s.failed == string(group) && s.saveErr != nil {
					saveProblem(s.saveErr(m), nil)
				}
				body()
			})
		}
		autoBackup := settingsGroupAutomaticBackup
		if !acc.CanManageGlobal {
			section(autoBackup, func() {}) // Leave only the description for accounts that cannot manage global settings.
			return
		}
		g := s.snap.Settings
		off := s.reloading() || s.saving != "" || s.err != nil
		offFn := live(func() bool { return s.reloading() || s.saving != "" || s.err != nil })
		var needsInterval string
		if g.Interval == 0 {
			needsInterval = m.SettingsNeedsBackupInterval()
		}
		save := func(group settingsGroup, p backend.AutoBackupSettingsPatch) error {
			a.saveBackupSettings(group, p)
			return nil
		}
		section(autoBackup, func() {
			a.settingText("bk-interval", m.SettingsBackupInterval(), m.SettingsBackupIntervalHint(), strconv.Itoa(g.Interval), textOpts{number: true, unit: m.SettingsDayUnit(), off: off}, func(v string) error {
				n, err := parseCount(v, locales.Messages.SettingsBackupInterval)
				if err != nil {
					return err
				}
				return save(autoBackup, backend.AutoBackupSettingsPatch{BackupInterval: &n})
			})
			settingsSub(func() {
				a.settingText("bk-time", m.SettingsBackupTime(), m.SettingsBackupTimeHint(), g.Time, textOpts{number: true, off: off, why: needsInterval}, func(v string) error {
					if _, err := time.Parse("15:04", v); err != nil {
						return catalogError(locales.Messages.SettingsBackupTimeError)
					}
					return save(autoBackup, backend.AutoBackupSettingsPatch{BackupTime: &v})
				})
				a.settingText("bk-ttl", m.SettingsBackupRetention(), m.SettingsBackupRetentionHint(), strconv.Itoa(g.TTL), textOpts{number: true, unit: m.SettingsDayUnit(), off: off, why: needsInterval}, func(v string) error {
					n, err := parseCount(v, locales.Messages.SettingsBackupRetention)
					if err != nil {
						return err
					}
					return save(autoBackup, backend.AutoBackupSettingsPatch{BackupTTL: &n})
				})
			})
			a.settingText("bk-path", m.SettingsBackupDirectory(), "", g.Path, textOpts{wide: true, placeholder: m.SettingsDefault(), off: off, tip: staticTip("bk-path", m.SettingsBackupDirectoryHint())}, func(v string) error {
				if strings.ContainsRune(v, 0) {
					return catalogError(locales.Messages.SettingsBackupPathInvalid)
				}
				return save(autoBackup, backend.AutoBackupSettingsPatch{BackupPath: &v})
			})
		})

		inc := settingsGroupBackupIncludes
		type item struct {
			label, hint string
			get         func() bool
			patch       func(*backend.AutoBackupSettingsPatch, *bool)
		}
		items := []item{
			{m.SettingsManga(), "", func() bool { return s.snap.Settings.IncludeManga }, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeManga = v }},
			{m.SettingsCategories(), "", func() bool { return s.snap.Settings.IncludeCategories }, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeCategories = v }},
			{m.SettingsChaptersProgress(), "", func() bool { return s.snap.Settings.IncludeChapters }, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeChapters = v }},
			{m.SettingsReadingHistory(), "", func() bool { return s.snap.Settings.IncludeHistory }, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeHistory = v }},
			{m.SettingsRestoreTracking(), "", func() bool { return s.snap.Settings.IncludeTracking }, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeTracking = v }},
			{m.SettingsClientData(), m.SettingsClientDataHint(), func() bool { return s.snap.Settings.IncludeClientData }, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeClientData = v }},
			{m.SettingsServerSection(), "", func() bool { return s.snap.Settings.IncludeServerSettings }, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeServerSettings = v }},
		}
		if g.IncludeUserSettings != nil { // Legacy servers do not expose this option.
			items = append(items, item{m.SettingsUserSettings(), "", func() bool {
				return s.snap.Settings.IncludeUserSettings != nil && *s.snap.Settings.IncludeUserSettings
			}, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeUserSettings = v }})
		}
		section(inc, func() {
			for i, it := range items {
				it := it
				var tip *settingTip
				if it.hint != "" {
					tip = staticTip("backup-include-"+strconv.Itoa(i), it.hint)
				}
				settingSwitchTip("settings-backup-include-"+strconv.Itoa(i), it.label, tip, live(it.get), offFn, func(nv bool) {
					var p backend.AutoBackupSettingsPatch
					it.patch(&p, &nv)
					save(inc, p)
				})
			}
		})
	})
}

// missingSourcesMaxH caps the missing-source list at three rows of labels.
const missingSourcesMaxH = 26*3 + 6*2

func (a *app) restoreSheet(s *backupView) {
	c := ui.Current()
	ui.Show(live(func() bool { return s.sheet && s.validated != nil }), func() {
		t := ui.Untrack(c.Theme)
		m := locales.In(c.Locale())
		v := s.validated
		if v == nil {
			return
		}
		openDialog(&s.sheet, func(backdrop, panel ui.Element) {
			sheetEnter(backdrop, panel, sheetDim(t))
			formGlass(panel.Style(style.Width(480), style.MaxHeight(sheetMaxHeightFunc(c.Size(), 560, 280)), style.Padding(20), style.Gap(8), style.Radius(sheetR))).Label(m.SettingsRestoreSheetTitle())
			ui.Text(m.SettingsRestorePrompt(v.Name())).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold))
			settingHint(m.SettingsRestoreMergeHint())
			// Only the middle scrolls, so the actions stay reachable in the smallest window. The lane
			// extends both ways to hold the check rows' hover fill and the scrollbar.
			ui.ScrollView().Key("restore-body").Style(style.Shrink(1), style.MinHeight(0), barLane(0, 20),
				style.Margin(0, -20, 0, -rowPadX), style.Padding(0, 20, 0, rowPadX)).Children(func() {
				ui.Column().Style(style.Gap(8)).Children(func() {
					if miss := v.MissingSources(); len(miss) > 0 {
						ui.Text(m.SettingsMissingSources(len(miss))).Style(style.FontSize(fontBody), style.Margin(8, 0, 0, 0))
						// Cap a long source list so the account picker and options stay near the top.
						// Keep the scroll view focusable with focusRoom clearance so keyboard users can
						// scroll clipped sources without clipping the focus ring against restore-body.
						ui.ScrollView().Key("restore-missing-sources").Focusable().Role(ui.RoleRegion).Label(m.SettingsMissingSourcesList(len(miss))).
							Style(style.MaxHeight(missingSourcesMaxH), style.Shrink(1), style.MinHeight(0), style.Radius(rowR), barLane(0, 20-focusRoom)).Children(func() {
							ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
								for _, ms := range miss {
									name := ms.Name
									if name == "" {
										name = ms.ID
									}
									ui.Box().Style(style.Height(26), style.Padding(0, 10), style.Radius(13), style.Align(style.Center), style.Justify(style.Center), style.Background(fillColor(t))).Children(func() {
										ui.Text(name).Style(style.FontSize(fontSmall), style.SingleLine(true))
									})
								}
							})
						})
					}
					if miss := v.MissingTrackers(); len(miss) > 0 {
						names := make([]string, len(miss))
						for i, ms := range miss {
							names[i] = ms.Name
						}
						settingHint(m.SettingsMissingTrackers(strings.Join(names, ", ")))
					}
					// If the backup lists several Suwayomi accounts, leaving the account blank keeps their page bookmarks unclaimed.
					// When fetching directly from Suwayomi, the source account is already known.
					if accounts := v.MetaAccounts(); len(accounts) > 1 && s.carry == nil {
						opts := [][2]string{{"", m.SettingsRestoreBookmarkAccountNone()}}
						for _, id := range accounts {
							opts = append(opts, [2]string{strconv.Itoa(id), m.SettingsRestoreBookmarkAccountOption(strconv.Itoa(id))})
						}
						settingsBare(func() {
							a.settingPickLive("restore-meta-account", m.SettingsRestoreBookmarkAccount(), m.SettingsRestoreBookmarkAccountHint(),
								func() [][2]string { return opts },
								live(func() string {
									if id := s.opts.SuwayomiAccount; id != nil {
										return strconv.Itoa(*id)
									}
									return ""
								}),
								func() bool { return false },
								act1(func(v string) {
									s.opts.SuwayomiAccount = nil
									if id, err := strconv.Atoi(v); err == nil {
										s.opts.SuwayomiAccount = &id
									}
								}))
						})
					}
					acc := s.snap.Access
					// These checkboxes apply only to this restore. Align them with the body text and extend the hover background into the padding.
					ui.Column().Style(style.Margin(4, -rowPadX, 0, -rowPadX)).Children(func() {
						// Marks fetched directly from Suwayomi never replace existing ones, so the choice would not hold there.
						if p, ok := v.(backend.BackupPreference); ok && p.CanPreferBackup() && s.carry == nil {
							checkRow("settings-restore-prefer-backup", m.SettingsRestorePreferBackup(), m.SettingsRestorePreferBackupHint(),
								live(func() bool { return s.opts.PreferBackup }),
								nil,
								act(func() { s.opts.PreferBackup = !s.opts.PreferBackup }), nil)
						}
						if s.ctrl.settings == nil {
							return
						}
						hint := m.SettingsRestoreServerSettingsHint()
						if !acc.CanManageGlobal {
							hint = m.SettingsSharedReadOnly()
						}
						server := checkRow("settings-restore-server-settings", m.SettingsRestoreServerSettings(), hint,
							live(func() bool { return s.opts.IncludeServerSettings }),
							func() bool { return !acc.CanManageGlobal },
							act(func() {
								if acc.CanManageGlobal {
									s.opts.IncludeServerSettings = !s.opts.IncludeServerSettings
								}
							}), nil)
						if !acc.CanManageGlobal {
							server.Style(style.Opacity(0.45))
						}
						if !acc.Legacy {
							checkRow("settings-restore-personal-settings", m.SettingsRestorePersonalSettings(), m.SettingsRestorePersonalSettingsHint(),
								live(func() bool { return s.opts.IncludeUserSettings }),
								nil,
								act(func() { s.opts.IncludeUserSettings = !s.opts.IncludeUserSettings }), nil)
						}
					})
				})
			})
			ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Margin(12, 0, 0, 0), style.NoShrink(true)).Children(func() {
				settingsQuietButton(m.CommonCancel()).OnClick(act(func() {
					s.sheet = false
					s.dropValidated()
				}))
				// For backends that support backup settings, wait for settings and permissions before enabling Start Restore.
				settingsSolidButtonLive("settings-restore-start", func() string { return m.SettingsRestoreStart() },
					live(func() bool { return s.ctrl.settings != nil && s.loading }), a.startRestore)
			})
		})
		ui.OnCleanup(func() {
			if !s.sheet && !s.restoring { // If dismissed without starting a restore, discard this validation.
				s.dropValidated()
			}
		})
	})
}
