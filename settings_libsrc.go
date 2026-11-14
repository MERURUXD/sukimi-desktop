package main

import (
	"context"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// libSrcSettings 是「书库」分栏的自动检查更新和「来源与扩展」分栏的来源、Cloudflare 两组。
// 读写都交给 LibrarySourceSettingsController（它自己串行、复核权限），这里只管界面上的状态。
type libSrcSettings struct {
	ctrl     *LibrarySourceSettingsController
	loading  bool
	loaded   bool
	err      string
	saving   string // 正在保存哪一组，空是没在保存
	saveErr  string
	failed   string // 失败的那一组，重试时用
	retry    func()
	restart  bool // 改了内置浏览器内核，服务端重启后才生效
	access   api.LibrarySourceSettingsAccess
	settings api.LibrarySourceSettingsSnapshot
}

func (a *app) openLibSrc() *libSrcSettings {
	if a.libSrc == nil && a.session != nil {
		a.libSrc = &libSrcSettings{ctrl: NewLibrarySourceSettingsController(a.session)}
		a.loadLibSrc()
	}
	return a.libSrc
}

func (a *app) loadLibSrc() {
	s := a.libSrc
	if s == nil || s.loading || s.saving != "" {
		return
	}
	s.loading, s.err = true, ""
	ctx, ctrl := a.sessionCtx, s.ctrl
	a.later(func() func() {
		err := ctrl.Load(ctx)
		access, _ := ctrl.Access()
		settings, ok := ctrl.Settings()
		return func() {
			s.loading = false
			if err != nil {
				s.err = err.Error()
				return
			}
			s.loaded, s.access, s.settings = ok, access, settings
		}
	})
}

func (a *app) saveLibSrc(group string, do func(context.Context, *LibrarySourceSettingsController) (LibrarySourceSettingsSaveResult, error)) {
	s := a.libSrc
	if s == nil || !s.loaded || s.saving != "" {
		return
	}
	s.saving, s.saveErr, s.failed = group, "", ""
	ctx, ctrl := a.sessionCtx, s.ctrl
	a.later(func() func() {
		r, err := do(ctx, ctrl)
		return func() {
			s.saving = ""
			if err != nil {
				s.saveErr, s.failed = "保存失败："+err.Error(), group
				s.retry = func() { a.saveLibSrc(group, do) }
				return
			}
			s.settings = r.Settings
			s.restart = s.restart || r.KCEFRestartRequired
		}
	})
}

func (a *app) saveLibSrcGlobal(group string, p api.GlobalLibrarySourceSettingsPatch) {
	a.saveLibSrc(group, func(ctx context.Context, c *LibrarySourceSettingsController) (LibrarySourceSettingsSaveResult, error) {
		return c.SaveGlobal(ctx, p)
	})
}

func (a *app) saveLibSrcPersonal(group string, p api.PersonalLibraryUpdateSettingsPatch) {
	a.saveLibSrc(group, func(ctx context.Context, c *LibrarySourceSettingsController) (LibrarySourceSettingsSaveResult, error) {
		return c.SavePersonal(ctx, p)
	})
}

// libSrcHead 是一组的标题、共用或个人的说明和这一组的保存结果。
func (a *app) libSrcHead(c *ui.Context, s *libSrcSettings, title string, shared bool) {
	sectionHead(c, title, "", spinRight(c, s.saving == title)).Margin(30, 0, 6, 0)
	if shared {
		sharedNote(c, s.access.Legacy, s.access.CanManageGlobal)
	} else {
		personalNote(c, s.access.Legacy)
	}
	if s.failed == title {
		saveProblem(c, s.saveErr, s.retry)
	}
}

// libSrcLoading 没载入时画转圈或错误；载入了返回 true。
func libSrcLoading(c *ui.Context, s *libSrcSettings, reload func()) bool {
	if s == nil {
		return false
	}
	if s.err != "" {
		problemLine(c, s.err, reload)
		return false
	}
	if !s.loaded {
		ui.Spinner(c).Margin(12, 0)
		return false
	}
	return true
}

var updateIntervals = [][2]string{{"0", "关闭"}, {"6", "每 6 小时"}, {"12", "每 12 小时"}, {"24", "每天"}, {"48", "每 2 天"}, {"72", "每 3 天"}, {"168", "每周"}}

// libraryUpdateSettings 接在「书库」分栏的分类管理下面。
func (a *app) libraryUpdateSettings(c *ui.Context) {
	if a.settingsFresh && a.libSrc != nil {
		a.loadLibSrc()
	}
	s := a.openLibSrc()
	if s != nil && !s.loaded {
		sectionHead(c, "自动检查更新", "", nil).Margin(30, 0, 6, 0)
	}
	if !libSrcLoading(c, s, a.loadLibSrc) {
		return
	}
	busy := s.saving != ""
	a.libSrcHead(c, s, "自动检查更新", true)
	if g := s.settings.Global; g != nil {
		v := strconv.FormatFloat(g.UpdateInterval, 'f', -1, 64)
		opts := updateIntervals
		if !hasOption(opts, v) {
			opts = append(append([][2]string{}, opts...), [2]string{v, "每 " + v + " 小时"})
		}
		a.settingPick(c, "freq", "检查频率", "服务端定时检查书库的新章节", opts, v, busy || !s.access.CanManageGlobal, func(k string) {
			h, _ := strconv.ParseFloat(k, 64)
			a.saveLibSrcGlobal("自动检查更新", api.GlobalLibrarySourceSettingsPatch{UpdateInterval: &h})
		})
	}
	p := s.settings.Personal
	if p == nil {
		return
	}
	a.libSrcHead(c, s, "检查时", false)
	sw := func(label, hint string, v bool, patch func(*api.PersonalLibraryUpdateSettingsPatch, *bool)) {
		if settingSwitch(c, label, hint, v, busy) {
			nv := !v
			var pp api.PersonalLibraryUpdateSettingsPatch
			patch(&pp, &nv)
			a.saveLibSrcPersonal("检查时", pp)
		}
	}
	sw("跳过有未读章节的漫画", "", p.ExcludeUnreadChapters, func(pp *api.PersonalLibraryUpdateSettingsPatch, v *bool) { pp.ExcludeUnreadChapters = v })
	sw("跳过还没开始读的漫画", "", p.ExcludeNotStarted, func(pp *api.PersonalLibraryUpdateSettingsPatch, v *bool) { pp.ExcludeNotStarted = v })
	sw("跳过已完结的漫画", "", p.ExcludeCompleted, func(pp *api.PersonalLibraryUpdateSettingsPatch, v *bool) { pp.ExcludeCompleted = v })
	sw("同时刷新漫画信息", "简介、作者和封面，检查会更慢", p.UpdateMangas, func(pp *api.PersonalLibraryUpdateSettingsPatch, v *bool) { pp.UpdateMangas = v })
}

func hasOption(opts [][2]string, v string) bool {
	for _, o := range opts {
		if o[0] == v {
			return true
		}
	}
	return false
}

// sourceServerSettings 接在「来源与扩展」分栏的扩展仓库下面。
func (a *app) sourceServerSettings(c *ui.Context) {
	if a.settingsFresh && a.libSrc != nil {
		a.loadLibSrc()
	}
	s := a.openLibSrc()
	if s != nil && !s.loaded {
		sectionHead(c, "来源", "", nil).Margin(30, 0, 6, 0)
	}
	if !libSrcLoading(c, s, a.loadLibSrc) {
		return
	}
	a.libSrcHead(c, s, "来源", true)
	g := s.settings.Global
	if g == nil {
		return // 普通账号读不到共用设置，只留说明
	}
	off := s.saving != "" || !s.access.CanManageGlobal
	save := func(group string, p api.GlobalLibrarySourceSettingsPatch) error {
		a.saveLibSrcGlobal(group, p)
		return nil
	}
	a.settingText(c, "par", "同时请求的来源数", "检查更新和下载时最多同时向几个来源发请求；调高更快，但更容易被限流",
		strconv.Itoa(g.MaxSourcesInParallel), textOpts{number: true, off: off}, func(v string) error {
			n, err := parseCount(v, "来源数")
			if err != nil || n == 0 {
				return &settingError{"来源数要填正整数"}
			}
			return save("来源", api.GlobalLibrarySourceSettingsPatch{MaxSourcesInParallel: &n})
		})
	a.settingText(c, "localpath", "本地漫画目录", "「本地」来源从这个文件夹读漫画，留空用数据目录下的 local",
		g.LocalSourcePath, textOpts{wide: true, placeholder: "默认", off: off}, func(v string) error {
			return save("来源", api.GlobalLibrarySourceSettingsPatch{LocalSourcePath: &v})
		})
	if settingSwitch(c, "内置浏览器内核（KCEF）", "部分来源登录或过验证时要用", g.KCEFEnabled, off) {
		v := !g.KCEFEnabled
		save("来源", api.GlobalLibrarySourceSettingsPatch{KCEFEnabled: &v})
	}
	if s.restart {
		settingHint(c, "内置浏览器内核的改动要等服务端重启后才生效")
	}

	const flare = "Cloudflare 验证（FlareSolverr）"
	a.libSrcHead(c, s, flare, true)
	f := g.FlareSolverr
	if settingSwitch(c, "使用 FlareSolverr", "来源报 Cloudflare 验证错误时再开；要另外运行 FlareSolverr 服务", f.Enabled, off) {
		v := !f.Enabled
		save(flare, api.GlobalLibrarySourceSettingsPatch{FlareSolverrSettingsPatch: api.FlareSolverrSettingsPatch{Enabled: &v}})
	}
	if !f.Enabled {
		return
	}
	fp := func(p api.FlareSolverrSettingsPatch) error {
		return save(flare, api.GlobalLibrarySourceSettingsPatch{FlareSolverrSettingsPatch: p})
	}
	a.settingText(c, "flare-url", "FlareSolverr 地址", "", f.URL, textOpts{wide: true, off: off}, func(v string) error {
		if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
			return &settingError{"地址要以 http:// 或 https:// 开头"}
		}
		return fp(api.FlareSolverrSettingsPatch{URL: &v})
	})
	a.settingText(c, "flare-timeout", "超时", "", strconv.Itoa(f.Timeout), textOpts{number: true, unit: "秒", off: off}, func(v string) error {
		n, err := parseCount(v, "超时")
		if err != nil {
			return err
		}
		return fp(api.FlareSolverrSettingsPatch{Timeout: &n})
	})
	a.settingText(c, "flare-session", "会话名称", "", f.SessionName, textOpts{off: off}, func(v string) error {
		return fp(api.FlareSolverrSettingsPatch{SessionName: &v})
	})
	a.settingText(c, "flare-ttl", "会话保留", "", strconv.Itoa(f.SessionTTL), textOpts{number: true, unit: "分钟", off: off}, func(v string) error {
		n, err := parseCount(v, "会话保留")
		if err != nil {
			return err
		}
		return fp(api.FlareSolverrSettingsPatch{SessionTTL: &n})
	})
	if settingSwitch(c, "直接用 FlareSolverr 的返回内容", "验证后请求仍然失败时，退回用 FlareSolverr 拿到的页面", f.ResponseFallback, off) {
		v := !f.ResponseFallback
		fp(api.FlareSolverrSettingsPatch{ResponseFallback: &v})
	}
}

func (a *app) librarySettings(c *ui.Context) {
	a.categorySettings(c)
	a.libraryUpdateSettings(c)
	a.tagManager(c)
}

func (a *app) sourceSettings(c *ui.Context) {
	a.extensionSettings(c)
	a.sourceServerSettings(c)
}
