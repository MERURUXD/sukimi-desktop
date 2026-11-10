package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// backupView 是「备份」分栏的界面状态：手动备份、从文件恢复，和服务端的自动备份设置。
type backupView struct {
	ctrl    *backupController
	loading bool
	loaded  bool
	err     string
	snap    backupSettingsSnapshot
	saving  string // 正在保存的那一组
	failed  string
	saveErr string
	retry   func()

	creating bool
	notice   string // 备份存好了、恢复完了这类一行字
	problem  string // 备份或恢复失败

	// 恢复：先校验文件，确认后才上传恢复。文件路径只在这次恢复里用
	checking  bool
	validated *api.ValidatedBackup
	path      string
	sheet     bool
	opts      api.RestoreOptions
	restoring bool
	status    api.RestoreStatus
}

func (a *app) openBackupView() *backupView {
	if a.backupView == nil && a.session != nil {
		a.backupView = &backupView{ctrl: newBackupController(a.session)}
		a.loadBackupView()
	}
	return a.backupView
}

func (a *app) loadBackupView() {
	s := a.backupView
	if s == nil || s.loading || s.saving != "" {
		return
	}
	s.loading, s.err = true, ""
	ctx, ctrl := a.sessionCtx, s.ctrl
	a.later(func() func() {
		snap, err := ctrl.loadSettings(ctx)
		return func() {
			s.loading = false
			if err != nil {
				s.err = "备份设置未能载入：" + err.Error()
				return
			}
			s.snap, s.loaded = snap, true
		}
	})
}

func (a *app) saveBackupSettings(group string, p api.AutoBackupSettingsPatch) {
	s := a.backupView
	if s == nil || !s.loaded || s.saving != "" {
		return
	}
	s.saving, s.failed, s.saveErr = group, "", ""
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		got, err := ctrl.saveSettings(ctx, access, p)
		return func() {
			s.saving = ""
			if err != nil {
				s.failed, s.saveErr = group, "保存失败："+err.Error()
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

var backupFilter = []mygo.FileFilter{{Name: "Tachiyomi 备份", Extensions: []string{"tachibk"}}}

// createBackup 先问存到哪，再让服务端生成、下载到那个文件。下到一半失败就删掉半截的文件。
func (a *app) createBackup() {
	s := a.backupView
	if s == nil || s.creating || s.checking || s.restoring {
		return
	}
	s.creating, s.notice, s.problem = true, "", ""
	ctx, ctrl, dialog := a.sessionCtx, s.ctrl, a.saveDialog()
	a.later(func() func() {
		path, err := dialog(mygo.SaveDialogOptions{
			Title: "备份存到电脑", ButtonLabel: "保存", Filters: backupFilter,
			DefaultPath: "sukimi_" + time.Now().Format("2006-01-02") + ".tachibk",
		})
		if err != nil {
			return func() { s.creating, s.problem = false, "保存对话框打开失败，请重试" }
		}
		if path == "" {
			return func() { s.creating = false }
		}
		tmp := path + ".part"
		f, err := os.Create(tmp)
		if err != nil {
			return func() { s.creating, s.problem = false, "这个位置写不进去，换个文件夹试试" }
		}
		_, err = ctrl.createAndDownload(ctx, f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(tmp, path)
		}
		if err != nil {
			os.Remove(tmp)
			return func() { s.creating, s.problem = false, "备份失败："+err.Error() }
		}
		name := filepath.Base(path)
		return func() { s.creating, s.notice = false, "已存为「"+name+"」" }
	})
}

// pickRestoreFile 选文件并让服务端先校验：看缺哪些图源、追踪，确认面板里列出来。
func (a *app) pickRestoreFile() {
	s := a.backupView
	if s == nil || s.creating || s.checking || s.restoring {
		return
	}
	s.checking, s.notice, s.problem = true, "", ""
	ctx, ctrl, dialog := a.sessionCtx, s.ctrl, a.openDialog()
	a.later(func() func() {
		paths, err := dialog(mygo.OpenDialogOptions{Title: "选择备份文件", ButtonLabel: "选择", Filters: backupFilter})
		if err != nil {
			return func() { s.checking, s.problem = false, "打开对话框失败，请重试" }
		}
		if len(paths) == 0 {
			return func() { s.checking = false }
		}
		path := paths[0]
		f, err := os.Open(path)
		if err != nil {
			return func() { s.checking, s.problem = false, "这个文件打不开" }
		}
		v, err := ctrl.validate(ctx, f, filepath.Base(path))
		f.Close()
		return func() {
			s.checking = false
			if err != nil {
				s.problem = "备份文件没通过检查：" + err.Error()
				return
			}
			s.validated, s.path, s.sheet, s.opts = &v, path, true, api.RestoreOptions{}
		}
	})
}

func (a *app) startRestore() {
	s := a.backupView
	if s == nil || s.validated == nil || s.restoring {
		return
	}
	v, path, opts := *s.validated, s.path, s.opts
	if !s.snap.Access.CanManageGlobal {
		opts.IncludeServerSettings = false
	}
	s.sheet, s.restoring, s.problem, s.status = false, true, "", api.RestoreStatus{}
	ctx, ctrl := a.sessionCtx, s.ctrl
	a.later(func() func() {
		f, err := os.Open(path)
		if err != nil {
			return func() { s.restoring, s.problem = false, "备份文件打不开了，可能被移走" }
		}
		job, err := ctrl.restore(ctx, v, f, ctrl.confirm(v, opts))
		f.Close()
		return func() {
			s.validated, s.path = nil, ""
			if err != nil {
				s.restoring, s.problem = false, "恢复没开始："+err.Error()
				return
			}
			a.pollRestore(job, 0)
		}
	})
}

// pollRestore 每秒读一次恢复进度，直到成功或失败；成功后重读书库。
func (a *app) pollRestore(job api.RestoreJob, delay time.Duration) {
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
				s.restoring, s.problem = false, "读不到恢复进度："+err.Error()+"（服务端那边可能还在恢复）"
				return
			}
			s.status = st
			if !st.Terminal() {
				a.pollRestore(job, time.Second)
				return
			}
			s.restoring = false
			if st.Succeeded() {
				s.notice = "恢复完成"
				a.loadLibrary()
			} else {
				s.problem = "恢复失败，书库里已恢复的部分保留着"
			}
		}
	})
}

func restoreStep(st api.RestoreStatus) (string, float32) {
	pct := float32(0)
	if st.TotalManga > 0 {
		pct = float32(st.MangaProgress) / float32(st.TotalManga)
	}
	switch st.State {
	case api.RestoreCategories:
		return "正在恢复分类", 0
	case api.RestoreManga:
		return "正在恢复漫画 " + strconv.Itoa(st.MangaProgress) + " / " + strconv.Itoa(st.TotalManga) + " 部", pct
	case api.RestoreMeta:
		return "正在恢复阅读进度", 1
	case api.RestoreSettings, api.RestoreUserSettings:
		return "正在恢复设置", 1
	}
	return "正在准备", 0
}

func (a *app) backupSettingsView(c *ui.Context) {
	t := c.Theme()
	if a.settingsFresh && a.backupView != nil {
		a.loadBackupView()
	}
	s := a.openBackupView()
	if s == nil {
		return
	}
	busy := s.creating || s.checking || s.restoring

	sectionHead(c, "备份与恢复", "", spinRight(c, s.creating || s.checking)).Margin(30, 0, 6, 0)
	createLabel := "备份并下载"
	if s.creating {
		createLabel = "正在生成…"
	}
	settingRow(c, "立即备份", "包含书库、分类、阅读进度、历史、追踪和设置；生成后选个位置保存", func() {
		b := softButton(c, createLabel)
		b.Disabled(busy)
		b.OnClick(a.createBackup)
	})
	if s.restoring {
		label, pct := restoreStep(s.status)
		settingLine(c, func() {
			settingName(c, label)
			settingHint(c, "恢复时可以继续用；关掉窗口不影响服务端那边")
		}, func() {
			ui.Box(c).Width(180).Height(4).Radius(2).Background(fillColor(t)).Shrink(0).Children(func() {
				ui.Box(c).Width(180 * pct).Height(4).Radius(2).Background(t.Text)
			})
		})
	} else {
		label := "选择备份文件"
		if s.checking {
			label = "正在检查…"
		}
		settingRow(c, "从文件恢复", "开始前先检查备份里缺哪些扩展", func() {
			b := softButton(c, label)
			b.Disabled(busy)
			b.OnClick(a.pickRestoreFile)
		})
	}
	if s.problem != "" {
		problemLine(c, s.problem, nil)
	} else if s.notice != "" {
		settingHint(c, s.notice)
	}
	a.restoreSheet(c, s)

	if s.err != "" {
		sectionHead(c, "自动备份", "", nil).Margin(30, 0, 6, 0)
		problemLine(c, s.err, a.loadBackupView)
		return
	}
	if !s.loaded {
		sectionHead(c, "自动备份", "", nil).Margin(30, 0, 6, 0)
		ui.Spinner(c).Margin(12, 0)
		return
	}
	acc := s.snap.Access
	head := func(title string) {
		sectionHead(c, title, "", spinRight(c, s.saving == title)).Margin(30, 0, 6, 0)
		sharedNote(c, acc.Legacy, acc.CanManageGlobal)
		if s.failed == title {
			saveProblem(c, s.saveErr, s.retry)
		}
	}
	head("自动备份")
	if !acc.CanManageGlobal {
		return // 普通账号读不到自动备份设置
	}
	g := s.snap.Settings
	off := s.saving != ""
	save := func(group string, p api.AutoBackupSettingsPatch) error {
		a.saveBackupSettings(group, p)
		return nil
	}
	a.settingText(c, "bk-interval", "备份间隔", "0 为关闭", strconv.Itoa(g.Interval), textOpts{number: true, unit: "天", off: off}, func(v string) error {
		n, err := parseCount(v, "间隔")
		if err != nil {
			return err
		}
		return save("自动备份", api.AutoBackupSettingsPatch{BackupInterval: &n})
	})
	a.settingText(c, "bk-time", "备份时间", "按服务端所在的时区，如 03:00", g.Time, textOpts{number: true, off: off || g.Interval == 0}, func(v string) error {
		if _, err := time.Parse("15:04", v); err != nil {
			return &settingError{"时间要写成 03:00 这样"}
		}
		return save("自动备份", api.AutoBackupSettingsPatch{BackupTime: &v})
	})
	a.settingText(c, "bk-ttl", "保留时间", "0 为永久保留", strconv.Itoa(g.TTL), textOpts{number: true, unit: "天", off: off || g.Interval == 0}, func(v string) error {
		n, err := parseCount(v, "保留时间")
		if err != nil {
			return err
		}
		return save("自动备份", api.AutoBackupSettingsPatch{BackupTTL: &n})
	})
	a.settingText(c, "bk-path", "备份目录", "服务端电脑上的路径，留空用数据目录下的 backups", g.Path, textOpts{wide: true, placeholder: "默认", off: off}, func(v string) error {
		if strings.ContainsRune(v, 0) {
			return &settingError{"路径里有无效字符"}
		}
		return save("自动备份", api.AutoBackupSettingsPatch{BackupPath: &v})
	})

	const inc = "自动备份包含"
	head(inc)
	type item struct {
		label, hint string
		v           bool
		patch       func(*api.AutoBackupSettingsPatch, *bool)
	}
	items := []item{
		{"漫画", "", g.IncludeManga, func(p *api.AutoBackupSettingsPatch, v *bool) { p.IncludeManga = v }},
		{"分类", "", g.IncludeCategories, func(p *api.AutoBackupSettingsPatch, v *bool) { p.IncludeCategories = v }},
		{"章节和阅读进度", "", g.IncludeChapters, func(p *api.AutoBackupSettingsPatch, v *bool) { p.IncludeChapters = v }},
		{"阅读历史", "", g.IncludeHistory, func(p *api.AutoBackupSettingsPatch, v *bool) { p.IncludeHistory = v }},
		{"追踪", "", g.IncludeTracking, func(p *api.AutoBackupSettingsPatch, v *bool) { p.IncludeTracking = v }},
		{"客户端数据", "各个前端存在服务端上的偏好", g.IncludeClientData, func(p *api.AutoBackupSettingsPatch, v *bool) { p.IncludeClientData = v }},
		{"服务端设置", "", g.IncludeServerSettings, func(p *api.AutoBackupSettingsPatch, v *bool) { p.IncludeServerSettings = v }},
	}
	if g.IncludeUserSettings != nil { // 旧服务端没有账号，也就没有这一项
		items = append(items, item{"各账号的个人设置", "不包含的话，恢复后这些会回到默认值", *g.IncludeUserSettings,
			func(p *api.AutoBackupSettingsPatch, v *bool) { p.IncludeUserSettings = v }})
	}
	for _, it := range items {
		if settingSwitch(c, it.label, it.hint, it.v, off) {
			nv := !it.v
			var p api.AutoBackupSettingsPatch
			it.patch(&p, &nv)
			save(inc, p)
		}
	}
}

// restoreSheet 是选了备份文件后的确认面板：缺哪些图源和追踪、要不要连设置一起恢复。
func (a *app) restoreSheet(c *ui.Context, s *backupView) {
	if !s.sheet || s.validated == nil {
		return
	}
	t := c.Theme()
	v := s.validated
	ui.DialogBase(c, &s.sheet, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(480).MaxHeight(560).Padding(20).Gap(8).Radius(sheetR), t, true).Label("从备份恢复")
		ui.Text(c, "从「"+v.Name()+"」恢复？").FontSize(fontTitle).Bold().Wrap()
		settingHint(c, "备份里的漫画、分类、章节进度会合并进当前书库，已有的不会删掉。恢复时可以继续用。")
		if miss := v.MissingSources(); len(miss) > 0 {
			ui.Text(c, "缺 "+strconv.Itoa(len(miss))+" 个图源的扩展，这些漫画能恢复，装上扩展才能读：").FontSize(fontBody).Wrap().Margin(8, 0, 0, 0)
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
			settingHint(c, "没登录的追踪网站："+strings.Join(names, "、"))
		}
		acc := a.backupView.snap.Access
		if settingSwitch(c, "同时恢复服务端设置", "用备份里的值覆盖当前服务端设置，包括用的网页界面", s.opts.IncludeServerSettings, !acc.CanManageGlobal) {
			s.opts.IncludeServerSettings = !s.opts.IncludeServerSettings
		}
		if !acc.Legacy && settingSwitch(c, "同时恢复我的个人设置", "覆盖当前账号的同步、自动下载等设置", s.opts.IncludeUserSettings, false) {
			s.opts.IncludeUserSettings = !s.opts.IncludeUserSettings
		}
		ui.Row(c).Gap(8).Justify(ui.End).Margin(12, 0, 0, 0).Children(func() {
			softButton(c, "取消").OnClick(func() { s.sheet, s.validated, s.path = false, nil, "" })
			solidButton(c, "开始恢复", false, a.startRestore)
		})
	})
	if !s.sheet && !s.restoring { // Esc 或点外面关掉：丢掉这次校验
		s.validated, s.path = nil, ""
	}
}
