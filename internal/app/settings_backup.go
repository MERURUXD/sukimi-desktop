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
	// bookmarkNote 跟在恢复完成的提示后面：备份里按账号存的页书签有没有成为自己的
	bookmarkNote       catalogError
	problem            catalogError
	backupOmissions    backend.WorkBackupOmissions
	previewFailed      bool
	loadingWorkPreview bool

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
	// restoredAccount 是正在进行的恢复认领页书签的 Suwayomi 账号号，nil 是没指定
	restoredAccount *int
}

func (s *backupView) busy() bool {
	return s.creating || s.checking || s.fetching || s.restoring
}

// restoreRunning：恢复备份已经发出、还没结束。
func (a *app) restoreRunning() bool {
	return a.backupView != nil && a.backupView.restoring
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
	if s == nil {
		return
	}
	a.loadWorkBackupPreview(s)
	if s.ctrl.settings == nil || s.loading || s.saving != "" {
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
	s.creating, s.notice, s.bookmarkNote, s.problem = true, nil, nil, nil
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
	s.checking, s.notice, s.bookmarkNote, s.problem = true, nil, nil, nil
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
	s.notice, s.bookmarkNote, s.restoredAccount = nil, nil, opts.SuwayomiAccount
	ctx, ctrl := a.sessionCtx, s.ctrl
	// restoring 已经挡住新的页书签修改；已经发出的等它们落了再恢复，免得晚于导入写进去、冲掉恢复来的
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
			if err != nil {
				a.restoreNotStarted(s, func(m locales.Messages) string { return m.SettingsRestoreNotStarted(backupErrorDetail(m, err)) })
				return
			}
			a.pollRestore(job, carry, 0)
		}
	})
}

func (a *app) restoreNotStarted(s *backupView, problem catalogError) {
	s.restoring, s.problem = false, problem
	if !a.backupTabShown() {
		a.fail(problem(a.messages()))
	}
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
			// 离开备份这一栏后才恢复完，栏里的结果看不到，用提示条说
			offPage := !a.backupTabShown()
			if err != nil {
				s.problem = func(m locales.Messages) string { return m.SettingsRestoreProgressFailed(backupErrorDetail(m, err)) }
				if !restoreJobLost(err) {
					// 一时读不到进度不等于恢复停了：仍算在恢复，页书签照旧不让改，隔一阵再问
					a.pollRestore(job, carry, min(max(2*delay, time.Second), restorePollMax))
					return
				}
				// 再也问不到这个任务了：不知道恢复写了什么，开着的页书签当恢复前的重取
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
			// 恢复可能写了页书签（失败时已恢复的部分也留着）：开着的详情、阅读器里那份是恢复前的，
			// 照它整份写回会冲掉恢复来的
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
				// 提示说恢复了的部分留在书库里，书库就得读出它们
				a.loadLibrary()
			}
		}
	})
}

// backupTabShown：设置里正显示着备份这一栏（不经 shownSettingsTab：那会让分栏表的初始化绕回自己）。
// restorePollMax 是读不到恢复进度时重问的最长间隔。
const restorePollMax = 30 * time.Second

// restoreJobLost：读进度的错误说明再也问不到这个恢复任务（会话换了、任务没了、回的结果读不懂），
// 重问没用；别的（网络、服务端一时出错）过一阵再问。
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

// restoreBookmarkNote 说备份里按账号存的页书签没有成为自己的：没选账号而备份里有好几个，
// 或选了的账号在备份里没有。都不是就没什么要说。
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
		settingRow(m.SettingsBackupNow(), m.SettingsBackupNowHint(), func() {
			softButtonLive(live(func() string {
				if s.creating {
					return m.SettingsBackupGenerating()
				}
				return m.SettingsBackupDownload()
			})).Disabled(live(func() bool { return busyFn() || s.loadingWorkPreview })).OnClick(act(a.createBackup))
		})
		ui.Dynamic(func() {
			epoch.Get()
			if s.previewFailed {
				settingsNote(m.SettingsBackupWorkPreviewUnavailable())
				return
			}
			if count := s.backupOmissions.Groups; count > 0 {
				settingsNote(m.SettingsBackupWorksOmitted(count))
			}
			if count := s.backupOmissions.MarkedWorks; count > 0 {
				settingsNote(m.SettingsBackupWorkMarksOmitted(count))
			}
		})
		ui.Show(live(func() bool { return s.restoring }), func() {
			settingLine(func() {
				ui.Text(live(func() string {
					label, _ := restoreStep(m, s.status)
					return label
				})).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
				hint := m.SettingsRestoreContinueHint()
				if a.cfg.Server == connect.LocalAddr { // 内置 Shiki 随 Sukimi 退出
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
				softButtonLive(live(func() string {
					if s.checking {
						return m.SettingsChecking()
					}
					return m.SettingsChooseBackup()
				})).Disabled(busyFn).OnClick(act(a.pickRestoreFile))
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
		if s.err != nil || !s.loaded {
			settingsSection(m.SettingsAutomaticBackup(), "", func() {
				if s.err != nil {
					settingsProblem(s.err(m), a.loadBackupView)
				} else {
					settingsLoading()
				}
			})
			return
		}
		acc := s.snap.Access
		section := func(group settingsGroup, body func()) {
			settingsBusySection(settingsGroupTitle(m, group), sharedNote(m, acc.Legacy, acc.CanManageGlobal), live(func() bool { return s.saving == string(group) }), func() {
				if s.failed == string(group) && s.saveErr != nil {
					saveProblem(s.saveErr(m), s.retry)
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
		offFn := live(func() bool { return s.saving != "" })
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
			a.settingText("bk-path", m.SettingsBackupDirectory(), m.SettingsBackupDirectoryHint(), g.Path, textOpts{wide: true, placeholder: m.SettingsDefault(), off: off}, func(v string) error {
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
		if g.IncludeUserSettings != nil { // 旧服务端没有账号，也就没有这一项
			items = append(items, item{m.SettingsUserSettings(), "", func() bool {
				return s.snap.Settings.IncludeUserSettings != nil && *s.snap.Settings.IncludeUserSettings
			}, func(p *backend.AutoBackupSettingsPatch, v *bool) { p.IncludeUserSettings = v }})
		}
		section(inc, func() {
			for i, it := range items {
				it := it
				settingSwitchKey("settings-backup-include-"+strconv.Itoa(i), it.label, it.hint, live(it.get), offFn, func(nv bool) {
					var p backend.AutoBackupSettingsPatch
					it.patch(&p, &nv)
					save(inc, p)
				})
			}
		})
	})
}

// missingSourcesMaxH 是恢复面板里缺失源列表的最大高度：三行标签。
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
			panelGlass(panel.Style(style.Width(480), style.MaxHeight(560), style.Padding(20), style.Gap(8), style.Radius(sheetR))).Label(m.SettingsRestoreSheetTitle())
			ui.Text(m.SettingsRestorePrompt(v.Name())).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold))
			settingHint(m.SettingsRestoreMergeHint())
			if miss := v.MissingSources(); len(miss) > 0 {
				ui.Text(m.SettingsMissingSources(len(miss))).Style(style.FontSize(fontBody), style.Margin(8, 0, 0, 0))
				// 缺的源可能很多：限高可滚，窗口矮时下面的账号选择和按钮仍在面板里
				ui.ScrollView().Style(style.MaxHeight(missingSourcesMaxH), style.Shrink(1), style.MinHeight(0)).Children(func() {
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
			// 好几个 Suwayomi 账号的页书签在一份文件里：不选就哪个都不会成为自己的。
			// 从 Suwayomi 直接取的备份已经知道是哪个账号，不用选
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
			// 勾选只是这次恢复的选项，点「开始恢复」才用上；勾选框贴着正文左边，悬停底往外伸
			ui.Column().Style(style.Margin(4, -rowPadX, 0, -rowPadX)).Children(func() {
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
			ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Margin(12, 0, 0, 0)).Children(func() {
				softButton(m.CommonCancel()).OnClick(act(func() {
					s.sheet = false
					s.dropValidated()
				}))
				// 备份设置权限还在载入时不让开始：载入前「恢复服务端设置」只能是关着的
				settingsSolidButtonLive("settings-restore-start", func() string { return m.SettingsRestoreStart() },
					live(func() bool { return s.ctrl.settings != nil && s.loading }), a.startRestore)
			})
		})
		ui.OnCleanup(func() {
			if !s.sheet && !s.restoring { // Esc 或点外面关掉：丢掉这次校验
				s.dropValidated()
			}
		})
	})
}
