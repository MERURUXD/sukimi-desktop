package app

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 菜单栏面板（macOS）：点菜单栏图标弹出的系统 Popover，汇总最近阅读、下载与本周新章节，入口都经 openLink。
// 面板与主窗口同在主线程、读同一份 app 字段，epoch 一变两边一起刷新；材质用系统 Popover 自带的，不画玻璃。

const (
	mbW      = 320
	mbMaxH   = 560
	mbReads  = 3
	mbCoverW = 32
	mbCoverH = 48
	mbRowPad = 6
	mbMiniR  = menuItemR - mbRowPad
)

// mbOpened 应面板弹出：首页数据没有或过期就取，下载队列回到活跃间隔。
func (a *app) mbOpened() {
	a.mbOpen = true
	if a.conn == nil {
		return
	}
	a.freshenHome()
	a.openDownloads()
}

func (a *app) mbClosed() { a.mbOpen = false }

// menuBarFeedback 每次状态变化对一次菜单栏图标：下载器在跑、队列里还有没下完的才画点。
// 新章节不画：读者多半常年有没读的，点一直亮着就不再传达什么。
func (a *app) menuBarFeedback() {
	q := a.downloads
	busy := a.conn != nil && q != nil && q.running && q.pending() > 0
	if busy == a.mbBusy {
		return
	}
	a.mbBusy = busy
	if a.shell.menuBarBusy != nil {
		a.shell.menuBarBusy(busy)
	}
}

// setMenuBarIcon 应设置里的开关与用户按住 ⌘ 把图标拖出菜单栏（系统回报不可见）。
// Dock 图标一直在，关掉菜单栏图标、窗口关到后台后仍能从 Dock 叫回窗口。
func (a *app) setMenuBarIcon(on bool) {
	if a.cfg.menuBarIcon() == on {
		return
	}
	a.cfg.setMenuBarIcon(on)
	a.saveConfig()
	if a.shell.showMenuBar != nil {
		a.shell.showMenuBar(on)
	}
}

// freshenHome 让首页数据跟上而不经 openHome（那里要读首页模块表）：还没有就建，过期了就重取。
func (a *app) freshenHome() {
	switch p := a.homePage; {
	case p == nil:
		a.newHomePage(false)
	case p.stale && !p.loading && !p.week.loading:
		a.loadHome(p)
	}
}

func (a *app) mbStatus(m locales.Messages) string {
	switch {
	case a.screen == screenOffline:
		return m.MenuBarOfflineShelf()
	case a.conn == nil || a.screen == screenLogin:
		return m.MenuBarSignedOut()
	case a.outage:
		return m.MenuBarDisconnected()
	}
	return serverHost(m, a.server)
}

func (a *app) mbReadList() []homeRead {
	p := a.homePage
	if p == nil || a.conn == nil {
		return nil
	}
	return p.reads[:min(len(p.reads), mbReads)]
}

// mbNewChapters 数首页「这一周」里还没读的新章节，口径同首页（最近 7 天）。
func (a *app) mbNewChapters() int {
	p := a.homePage
	if p == nil || a.conn == nil {
		return 0
	}
	since, n := home.WeekStart(a.now), 0
	for _, u := range p.week.ups {
		if !u.Read && u.At >= since {
			n++
		}
	}
	return n
}

// mbDownload 是队列里还没下完的话数与正在下的那一话的进度（没有在下的为 -1）。
// 面板在应用外显示，不列作品名，免得绕过 NSFW 的隐藏与模糊。
func (a *app) mbDownload() (left int, progress float32) {
	q := a.downloads
	if q == nil || a.conn == nil {
		return 0, -1
	}
	for _, d := range q.queue {
		if d.state == backend.DownloadDownloading {
			return q.pending(), float32(d.progress)
		}
	}
	return q.pending(), -1
}

// shortcut 是 Dock 菜单与菜单栏右键菜单里的一项入口，label 为空是分隔。
type shortcut struct {
	label string
	link  deepLink
}

// shortcutsFeedback 在最近阅读、账号或界面语言变了时重算 Dock 与菜单栏右键菜单的入口：
// 最近读的几部（点按续读），再是更新、下载、设置。打开与退出由系统（Dock）或托盘菜单自己加。
func (a *app) shortcutsFeedback(lang string) {
	if a.shell.setShortcuts == nil {
		return
	}
	// 同首页：NSFW 标记或隐藏开关变了按新口径重挑（首页没打开时没人替这两个菜单做）
	a.syncHomeHide()
	reads, acct := a.mbReadList(), linkAccount(a.account)
	key := lang + "|" + acct + "|" + mbReadsKey(reads)
	if key == a.shortcutsKey {
		return
	}
	a.shortcutsKey = key
	m := locales.In(lang)
	var out []shortcut
	for _, r := range reads {
		out = append(out, shortcut{r.title, deepLink{kind: deepRead, manga: r.Manga, chapter: r.Target.Chapter.ID, back: sectionHome, acct: acct}})
	}
	if len(out) > 0 {
		out = append(out, shortcut{})
	}
	out = append(out,
		shortcut{m.NavUpdates(), deepLink{kind: deepUpdates, back: sectionHome}},
		shortcut{m.NavDownloads(), deepLink{kind: deepDownloads, back: sectionHome}},
		shortcut{m.NavSettings(), deepLink{kind: deepSettings, back: sectionHome}},
	)
	a.shell.setShortcuts(out)
}

func (a *app) menuBarView(closeBar func()) {
	c := ui.Current()
	ui.Watch(func() bool { return c.Preferences().HighContrast }, func(hc, _ bool) {
		light, dark := *appTheme(false, hc), *appTheme(true, hc)
		c.SetThemes(&light, &dark)
	})
	c.Root().Style(style.Background(style.Transparent))
	a.syncHomeHide()
	ui.Watch(epoch.Get, func(_, _ int) { a.syncHomeHide() })
	m := locales.In(c.Locale())
	goTo := func(l deepLink) func() {
		return func() {
			closeBar()
			a.openLink(l)
		}
	}
	muted := style.Of(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
	ui.Column().Style(style.Width(mbW), style.Padding(menuPad), style.Gap(2)).Children(func() {
		ui.Row().Style(style.Padding(4, menuRowX, 8, menuRowX), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text("Sukimi").Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1))
			ui.Text(live(func() string { return a.mbStatus(m) })).Style(muted)
		})

		mbHead(m.MenuBarRecent())
		ui.DynamicOn(live(func() string { return mbReadsKey(a.mbReadList()) }), func(string) {
			reads := ui.Untrack(a.mbReadList)
			if len(reads) == 0 {
				ui.Text(m.MenuBarNoReads()).Style(muted, style.Padding(4, menuRowX, 8, menuRowX))
				return
			}
			acct := ui.Untrack(func() string { return linkAccount(a.account) })
			for _, r := range reads {
				a.mbReadRow(r, goTo(deepLink{kind: deepRead, manga: r.Manga, chapter: r.Target.Chapter.ID, back: sectionHome, acct: acct}))
			}
		})

		ui.Show(live(func() bool { left, _ := a.mbDownload(); return left > 0 }), func() {
			mbRow(goTo(deepLink{kind: deepDownloads, back: sectionHome}), func() {
				ui.Column().Style(style.Grow(1), style.Gap(6), style.MinWidth(0)).Children(func() {
					ui.Text(live(func() string { left, _ := a.mbDownload(); return m.MenuBarDownloading(left) })).Style(style.FontSize(fontBody))
					ui.Show(live(func() bool { _, p := a.mbDownload(); return p >= 0 }), func() {
						mbTrack(live(func() float32 { _, p := a.mbDownload(); return p }))
					})
				})
			}).Label(live(func() string { left, _ := a.mbDownload(); return m.MenuBarDownloading(left) }))
		})
		ui.Show(live(func() bool { return a.mbNewChapters() > 0 }), func() {
			text := live(func() string { return m.MenuBarNewChapters(a.mbNewChapters()) })
			mbRow(goTo(deepLink{kind: deepUpdates, back: sectionHome}), func() {
				ui.Text(text).Style(style.FontSize(fontBody), style.Grow(1))
			}).Label(text)
		})

		ui.Box().Style(style.Height(menuPad))
		mbAction(m.AppTrayOpen(), func() {
			closeBar()
			run(a.shell.show)
		})
		checking := live(func() bool { return a.job != nil && a.job.running })
		ui.Show(live(func() bool { return a.conn != nil && a.screen != screenLogin }), func() {
			label := live(func() string {
				if checking() {
					return m.MenuBarChecking()
				}
				return m.UpdatesCheck()
			})
			mbRow(func() {
				if !checking() {
					a.checkUpdates()
				}
			}, func() { ui.Text(label).Style(style.FontSize(fontBody), style.Grow(1)) }).Label(label).Disabled(checking)
		})
		mbAction(m.NavSettings(), goTo(deepLink{kind: deepSettings, back: sectionHome}))
		mbAction(m.AppTrayQuit(), func() {
			closeBar()
			run(a.shell.quit)
		})
	})
}

func mbReadsKey(reads []homeRead) string {
	var b []byte
	for _, r := range reads {
		pr := progressOf(r)
		b = strconv.AppendInt(b, int64(r.Manga), 10)
		for _, n := range []int{r.Target.Chapter.ID, pr.page, pr.pages} {
			b = append(b, ',')
			b = strconv.AppendInt(b, int64(n), 10)
		}
		b = append(b, ';')
		b = append(b, r.title...)
		b = append(b, ';')
	}
	return string(b)
}

func (a *app) mbReadRow(r homeRead, open func()) {
	m := a.homeManga(r)
	pr := progressOf(r)
	sub := r.Target.Chapter.Name
	if pr.pages > 0 {
		sub = joinDot(sub, strconv.Itoa(pr.page)+" / "+strconv.Itoa(pr.pages))
	}
	mbRow(open, func() {
		box := ui.Box().Style(style.Width(mbCoverW), style.Height(mbCoverH), style.Radius(mbMiniR), style.Overflow(style.Clip),
			style.NoShrink(true), style.Background(style.RGBA(128, 128, 128, 0.16)))
		box.Children(func() { a.coverArt(box, m, false) })
		ui.Column().Style(style.Grow(1), style.Gap(2), style.MinWidth(0)).Children(func() {
			ui.Text(r.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0))
			ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"),
				style.SingleLine(true), style.MinWidth(0))
		})
	}).Label(joinDot(r.title, sub))
}

func mbHead(text string) {
	ui.Text(text).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted),
		style.Padding(4, menuRowX))
}

func mbAction(label string, do func()) {
	mbRow(do, func() { ui.Text(label).Style(style.FontSize(fontBody), style.Grow(1)) }).Label(label)
}

// mbRow 是面板里可点的一行，悬停染灰同右键菜单的项。
func mbRow(do func(), body func()) ui.Element {
	hov := ui.NewSignal(false)
	row := ui.ButtonBase().Style(
		style.Padding(mbRowPad, menuRowX), style.Gap(menuRowX), style.Radius(menuItemR),
		style.Align(style.Center), style.Justify(style.Start),
		style.Background(func() style.Color {
			if hov.Get() {
				return style.RGBA(128, 128, 128, 0.16)
			}
			return style.Transparent
		}),
	)
	row.OnHover(hov.Set)
	row.OnClick(act(do))
	row.Children(body)
	return row
}

func mbTrack(frac func() float32) {
	ui.Box().Style(style.Height(4), style.Radius(2), style.Background(style.RGBA(128, 128, 128, 0.24))).Children(func() {
		ui.Box().Style(style.Height(style.Fill), style.Radius(2), style.Background(style.Palette.Accent),
			style.Width(func() style.Length { return style.Percent(100 * clamp01(frac())) }))
	})
}
