package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// syncView 是「同步」分栏的界面状态。读写都交给 syncSettingsController（每次写前复核权限）。
type syncView struct {
	ctrl     *syncSettingsController
	loading  bool
	loaded   bool
	err      string
	saving   string // 正在保存的那一组
	failed   string // 保存失败的那一组
	saveErr  string
	retry    func()
	snap     syncSettingsSnapshot
	starting bool // 点了立即同步，等服务端跑完
	polls    int
	prev     time.Time // 点同步前那一次的开始时间：读回来还是它，就是新的这次还没记上

	// KOReader 连接表单。密码是用户自己的 KOReader 密码，只在这块内存里，连上就清掉，不写盘不进日志
	koAddr, koUser, koPass string
	connecting             bool
	koErr                  string
}

func (a *app) openSyncView() *syncView {
	if a.syncView == nil && a.session != nil {
		ctrl := newSyncSettingsController(a.session)
		if a.syncBackend != nil {
			ctrl = newSyncSettingsControllerWithBackend(a.syncBackend)
		}
		a.syncView = &syncView{ctrl: ctrl}
		a.loadSyncView()
	}
	return a.syncView
}

func (a *app) loadSyncView() {
	s := a.syncView
	if s == nil || s.loading || s.saving != "" || s.connecting {
		return
	}
	s.loading, s.err = true, ""
	ctx, ctrl := a.sessionCtx, s.ctrl
	a.later(func() func() {
		snap, err := ctrl.Load(ctx)
		return func() {
			s.loading = false
			if err != nil {
				s.err = err.Error()
				return
			}
			s.snap, s.loaded = snap, true
		}
	})
}

func (a *app) saveSync(group string, p api.SyncSettingsPatch, key *string) {
	s := a.syncView
	if s == nil || !s.loaded || s.saving != "" {
		return
	}
	s.saving, s.failed, s.saveErr = group, "", ""
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		got, err := ctrl.Save(ctx, access, p, key)
		return func() {
			s.saving = ""
			if err != nil {
				s.failed, s.saveErr = group, "保存失败："+err.Error()
				s.retry = func() { a.saveSync(group, p, key) }
				return
			}
			s.snap.Settings = got
			if key != nil {
				// 存上了就把输入框清空：API Key 读不回来，留着反而像没存
				if d := a.settingTexts["sy-key"]; d != nil {
					d.text = ""
				}
			}
		}
	})
}

func (a *app) startSyncNow() {
	s := a.syncView
	if s == nil || s.starting {
		return
	}
	s.starting, s.failed, s.saveErr = true, "", ""
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		r, err := ctrl.StartSync(ctx, access)
		return func() {
			switch {
			case err != nil:
				s.starting = false
				s.failed, s.saveErr, s.retry = "SyncYomi", "没能开始同步："+err.Error(), a.startSyncNow
			case r == api.StartSyncDisabled:
				s.starting = false
				s.failed, s.saveErr, s.retry = "SyncYomi", "服务端说同步没有开启", nil
			default: // 开始了或本来就在同步：都去看进度
				s.polls, s.prev = 0, time.Time{}
				if st := s.snap.LastSyncStatus; st != nil {
					s.prev = st.StartDate
				}
				a.pollSync(0)
			}
		}
	})
}

// pollSync 隔一会儿读一次上次同步的状态，直到结束；最多看两分钟，之后让用户自己再点。
func (a *app) pollSync(delay time.Duration) {
	s := a.syncView
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		st, err := ctrl.RefreshLastSyncStatus(ctx, access)
		return func() {
			s.polls++
			fresh := err == nil && st != nil && !st.StartDate.Equal(s.prev)
			if fresh {
				s.snap.LastSyncStatus = st
			}
			if fresh && (st.State == api.SyncStateSuccess || st.State == api.SyncStateError) || s.polls >= 60 {
				s.starting = false
				return
			}
			a.pollSync(syncPollEvery)
		}
	})
}

func (a *app) connectKoSync() {
	s := a.syncView
	if s == nil || s.connecting {
		return
	}
	cred := api.KoSyncCredentials{ServerAddress: strings.TrimSpace(s.koAddr), Username: strings.TrimSpace(s.koUser), Password: s.koPass}
	if cred.ServerAddress == "" || cred.Username == "" || cred.Password == "" {
		s.koErr = "地址、用户名和密码都要填"
		return
	}
	s.connecting, s.koErr = true, ""
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		r, err := ctrl.ConnectKoSync(ctx, access, cred)
		return func() {
			s.connecting = false
			switch {
			case err != nil:
				s.koErr = "连接失败：" + err.Error()
			case !r.Status.IsLoggedIn:
				msg := r.FailureMessage
				if msg == "" {
					msg = "服务端没有连上"
				}
				s.koErr = "连接失败：" + msg
			default:
				s.snap.KoSyncStatus, s.koPass = r.Status, ""
			}
		}
	})
}

func (a *app) disconnectKoSync() {
	s := a.syncView
	if s == nil || s.connecting {
		return
	}
	s.connecting, s.koErr = true, ""
	ctx, ctrl, access := a.sessionCtx, s.ctrl, s.snap.Access
	a.later(func() func() {
		st, err := ctrl.DisconnectKoSync(ctx, access)
		return func() {
			s.connecting = false
			if err != nil {
				s.koErr = "断开失败：" + err.Error()
				return
			}
			s.snap.KoSyncStatus = st
		}
	})
}

// syncPollEvery 是立即同步后多久读一次进度；测试调短。
var syncPollEvery = 2 * time.Second

var isoMinutesPattern = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)

// isoMinutes 把服务端的 ISO 8601 时长（PT1H、P1D）换成分钟；带小数或秒数不整的认不出，原样显示。
func isoMinutes(s string) (int, bool) {
	m := isoMinutesPattern.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
	if n(4)%60 != 0 {
		return 0, false
	}
	return n(1)*1440 + n(2)*60 + n(3) + n(4)/60, true
}

var koStrategies = [][2]string{
	{string(api.KoreaderConflictPrompt), "询问"},
	{string(api.KoreaderConflictKeepLocal), "保留本地进度"},
	{string(api.KoreaderConflictKeepRemote), "用 KOReader 的进度"},
	{string(api.KoreaderConflictDisabled), "不处理"},
}

func syncStateText(st *api.SyncStatus) string {
	if st == nil {
		return "还没同步过"
	}
	when := st.StartDate
	if st.EndDate != nil {
		when = *st.EndDate
	}
	at := when.Local().Format("01-02 15:04")
	switch st.State {
	case api.SyncStateSuccess:
		return "上次同步：成功 · " + at
	case api.SyncStateError:
		if st.FailureMessage != "" {
			return "上次同步失败：" + st.FailureMessage
		}
		return "上次同步失败 · " + at
	case api.SyncStateCreatingBackup:
		return "正在备份"
	case api.SyncStateDownloading:
		return "正在下载"
	case api.SyncStateMerging:
		return "正在合并"
	case api.SyncStateUploading:
		return "正在上传"
	case api.SyncStateRestoring:
		return "正在写回书库"
	}
	return "已开始"
}

func (a *app) syncSettingsView(c *ui.Context) {
	if a.settingsFresh && a.syncView != nil {
		a.loadSyncView()
	}
	s := a.openSyncView()
	if s == nil {
		return
	}
	if s.err != "" {
		sectionHead(c, "SyncYomi", "", nil).Margin(30, 0, 6, 0)
		problemLine(c, s.err, a.loadSyncView)
		return
	}
	if !s.loaded {
		sectionHead(c, "SyncYomi", "", nil).Margin(30, 0, 6, 0)
		ui.Spinner(c).Margin(12, 0)
		return
	}
	head := func(title string) {
		sectionHead(c, title, "", spinRight(c, s.saving == title)).Margin(30, 0, 6, 0)
		personalNote(c, s.snap.Access.Legacy)
		if s.failed == title {
			saveProblem(c, s.saveErr, s.retry)
		}
	}
	busy := s.saving != ""

	sy := s.snap.Settings.SyncYomi
	head("SyncYomi")
	if settingSwitch(c, "启用 SyncYomi", "通过自建的 SyncYomi 和 Mihon 等设备同步", sy.Enabled, busy) {
		v := !sy.Enabled
		a.saveSync("SyncYomi", api.SyncSettingsPatch{SyncYomiEnabled: &v}, nil)
	}
	off := busy || !sy.Enabled
	a.settingText(c, "sy-host", "服务地址", "", sy.Host, textOpts{wide: true, placeholder: "https://", off: off}, func(v string) error {
		a.saveSync("SyncYomi", api.SyncSettingsPatch{SyncYomiHost: &v}, nil)
		return nil
	})
	// API Key 读不回来：输入框总是空的，填了新的才替换
	a.settingText(c, "sy-key", "API Key", "读不回来；填新的会替换，留空不改", "", textOpts{password: true, placeholder: "••••••••", off: off}, func(v string) error {
		if v == "" {
			return nil
		}
		a.saveSync("SyncYomi", api.SyncSettingsPatch{}, &v)
		return nil
	})
	minutes, ok := isoMinutes(sy.Interval)
	shown := strconv.Itoa(minutes)
	if !ok {
		shown = sy.Interval
	}
	a.settingText(c, "sy-interval", "自动同步间隔", "0 为只手动同步", shown, textOpts{number: true, unit: "分钟", off: off}, func(v string) error {
		n, err := parseCount(v, "间隔")
		if err != nil {
			return err
		}
		iso := fmt.Sprintf("PT%dM", n)
		a.saveSync("SyncYomi", api.SyncSettingsPatch{SyncInterval: &iso}, nil)
		return nil
	})
	d := sy.Data
	for _, r := range []struct {
		label string
		v     bool
		patch func(*api.SyncSettingsPatch, *bool)
	}{
		{"同步漫画", d.Manga, func(p *api.SyncSettingsPatch, v *bool) { p.SyncDataManga = v }},
		{"同步章节和进度", d.Chapters, func(p *api.SyncSettingsPatch, v *bool) { p.SyncDataChapters = v }},
		{"同步阅读历史", d.History, func(p *api.SyncSettingsPatch, v *bool) { p.SyncDataHistory = v }},
		{"同步分类", d.Categories, func(p *api.SyncSettingsPatch, v *bool) { p.SyncDataCategories = v }},
		{"同步追踪", d.Tracking, func(p *api.SyncSettingsPatch, v *bool) { p.SyncDataTracking = v }},
	} {
		if settingSwitch(c, r.label, "", r.v, off) {
			nv := !r.v
			var p api.SyncSettingsPatch
			r.patch(&p, &nv)
			a.saveSync("SyncYomi", p, nil)
		}
	}
	hint := syncStateText(s.snap.LastSyncStatus)
	if !sy.Enabled {
		hint = "同步没有开启"
	}
	settingRow(c, "立即同步", hint, func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			if s.starting {
				ui.Spinner(c).Size(14, 14).Opacity(0.7)
			}
			label := "立即同步"
			if s.starting {
				label = "正在同步…"
			}
			b := softButton(c, label)
			b.Disabled(off || s.starting)
			if off {
				b.Opacity(0.45)
			}
			b.OnClick(a.startSyncNow)
		})
	})

	a.koSyncSettings(c, s, head, busy)
}

func (a *app) koSyncSettings(c *ui.Context, s *syncView, head func(string), busy bool) {
	const title = "KOReader 同步"
	head(title)
	ko := s.snap.KoSyncStatus
	if ko.IsLoggedIn {
		who, addr := "已连接", ""
		if ko.Username != nil {
			who = "已连接：" + *ko.Username
		}
		if ko.ServerAddress != nil {
			addr = *ko.ServerAddress
		}
		settingRow(c, who, addr, func() {
			b := softButton(c, "断开")
			b.Disabled(s.connecting)
			b.OnClick(a.disconnectKoSync)
		})
	} else {
		settingHint(c, "填 KOReader 同步服务的地址和账号；密码只用来连接，Sukimi 不保存")
		ui.Column(c).Gap(8).Margin(10, 0, 4, 0).Children(func() {
			field := func(key, label, ph string, v *string, password bool) {
				in := ui.TextInput(c.Key(key), v).Label(label).Placeholder(ph).Height(34).Radius(17).FontSize(fontBody).
					Disabled(s.connecting).OnSubmit(a.connectKoSync)
				if password {
					in.Password()
				}
			}
			field("ko-addr", "KOReader 同步地址", "同步服务地址，如 https://sync.example.com", &s.koAddr, false)
			ui.Row(c).Gap(8).Children(func() {
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { field("ko-user", "KOReader 用户名", "用户名", &s.koUser, false) })
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { field("ko-pass", "KOReader 密码", "密码", &s.koPass, true) })
				label := "连接"
				if s.connecting {
					label = "正在连接…"
				}
				solidButton(c, label, s.connecting, a.connectKoSync)
			})
		})
	}
	if s.koErr != "" {
		problemLine(c, s.koErr, nil)
	}

	k := s.snap.Settings.KOReader
	save := func(p api.SyncSettingsPatch) { a.saveSync(title, p, nil) }
	settingRow(c, "文档识别方式", "KOReader 判断是不是同一话的依据", func() {
		sel := 0
		if k.ChecksumMethod == api.KoreaderChecksumFilename {
			sel = 1
		}
		if capsuleTabs(c.Key("ko-doc"), &sel, "文件内容", "文件名").Label("文档识别方式").Shrink(0).Disabled(busy).Changed() && !busy {
			m := api.KoreaderChecksumBinary
			if sel == 1 {
				m = api.KoreaderChecksumFilename
			}
			save(api.SyncSettingsPatch{KoreaderSyncChecksumMethod: &m})
		}
	})
	a.settingPick(c, "ko-fwd", "KOReader 的进度更新时", "", koStrategies, string(k.StrategyForward), busy, func(v string) {
		st := api.KoreaderSyncConflictStrategy(v)
		save(api.SyncSettingsPatch{KoreaderSyncStrategyForward: &st})
	})
	a.settingPick(c, "ko-back", "KOReader 的进度更旧时", "", koStrategies, string(k.StrategyBackward), busy, func(v string) {
		st := api.KoreaderSyncConflictStrategy(v)
		save(api.SyncSettingsPatch{KoreaderSyncStrategyBackward: &st})
	})
	a.settingText(c, "ko-tol", "进度差异容忍度", "进度差小于这个比例（0–1）算一致", strconv.FormatFloat(k.PercentageTolerance, 'f', -1, 64),
		textOpts{number: true, off: busy}, func(v string) error {
			f, err := strconv.ParseFloat(v, 64)
			if err != nil || f < 0 || f > 1 {
				return &settingError{"容忍度要填 0 到 1 之间的小数"}
			}
			save(api.SyncSettingsPatch{KoreaderSyncPercentageTolerance: &f})
			return nil
		})
}
