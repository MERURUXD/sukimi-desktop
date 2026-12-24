package app

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The macOS status-item popover shows recent reads, downloads, and new chapters this week. Open destinations through openLink.
// It shares app state and the UI thread with the main window; epoch refreshes both. Use the native popover material rather than custom glass.

const (
	mbW      = 320
	mbMaxH   = 560
	mbReads  = 3
	mbCoverW = 32
	mbCoverH = 48
	mbRowPad = 6
	mbMiniR  = menuItemR - mbRowPad
)

// mbOpened refreshes missing or stale Home data and returns queue polling to its active interval.
func (a *app) mbOpened() {
	if a.quitting != quitRunning {
		return
	}
	a.mbOpen = true
	if a.conn == nil {
		return
	}
	a.freshenHome()
	a.openDownloads()
}

func (a *app) mbClosed() { a.mbOpen = false }

// menuBarFeedback shows a dot only while the downloader is running and has unfinished chapters.
// Do not badge unread chapters: a permanent unread indicator would convey little.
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

// setMenuBarIcon responds to the preference and the system reporting that a Command-drag removed the status item.
// The Dock icon remains available to bring back the window even after hiding the status item and closing the window to the background.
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

// freshenHome creates or refreshes Home data without openHome, which consults the widget registry.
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

// mbNewChapters counts unread new chapters by the same rolling seven-day rule as the Home Week widget.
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

// mbDownload returns unfinished chapter count and progress for the active chapter, or -1 if idle.
// The popover sits outside the main window; omit titles to avoid bypassing NSFW hide and blur policy.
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

// shortcut is a Dock or status-item context-menu entry. An empty label is a separator.
type shortcut struct {
	label string
	link  deepLink
}

// shortcutsFeedback rebuilds quick entries when recent reading, account, or locale changes.
// Recent works resume reading, followed by updates, downloads, and settings. The system Dock or tray supplies open and quit.
func (a *app) shortcutsFeedback(lang string) {
	if a.shell.setShortcuts == nil {
		return
	}
	// Recompute the selection when NSFW marks or hiding change even if Home is not mounted.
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
	ui.Watch(live(func() bool {
		_ = c.Preferences()
		return kitPrefs().HighContrast
	}), func(hc, _ bool) {
		light, dark := *appTheme(false, hc), *appTheme(true, hc)
		c.SetThemes(&light, &dark)
	})
	c.Root().Style(style.Background(style.Transparent))
	a.syncHomeHide()
	ui.Watch(epoch.Get, func(_, _ int) {
		if a.syncHomeHide() {
			touch()
		}
	})
	m := locales.In(c.Locale())
	goTo := func(l deepLink) func() {
		return func() {
			closeBar()
			a.openLink(l)
		}
	}
	muted := style.Of(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
	ui.Column().Role(ui.RoleGroup).Label("Sukimi").Style(style.Width(mbW), style.Padding(menuPad), style.Gap(2)).Children(func() {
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
			ui.Column().Role(ui.RoleMenu).Label(m.MenuBarRecent()).Style(style.Gap(2)).Children(func() {
				for _, r := range reads {
					a.mbReadRow(r, goTo(deepLink{kind: deepRead, manga: r.Manga, chapter: r.Target.Chapter.ID, back: sectionHome, acct: acct}))
				}
			})
		})

		ui.Show(live(func() bool { left, _ := a.mbDownload(); return left > 0 }), func() {
			dlLabel := live(func() string { left, _ := a.mbDownload(); return m.MenuBarDownloading(left) })
			hasProg := live(func() bool { _, p := a.mbDownload(); return p >= 0 })
			ui.Box().Children(func() {
				ui.Column().Role(ui.RoleMenu).Label(dlLabel).Children(func() {
					mbRow(goTo(deepLink{kind: deepDownloads, back: sectionHome}), func() {
						ui.Column().Style(style.Grow(1), style.Gap(6), style.MinWidth(0)).Children(func() {
							ui.Text(dlLabel).Style(style.FontSize(fontBody))
							ui.Show(hasProg, func() {
								// Reserve the exact 4-DIP track height; render RoleProgress as a sibling outside presentational RoleMenuItem.
								ui.Box().Style(style.Height(4))
							})
						})
					}).Label(dlLabel)
				})
				ui.Show(hasProg, func() {
					mbTrack(dlLabel, live(func() float32 { _, p := a.mbDownload(); return p })).IgnoreInput(true).Style(
						style.Position(style.Absolute), style.Left(menuRowX), style.Right(menuRowX), style.Bottom(mbRowPad),
					)
				})
			})
		})
		ui.Show(live(func() bool { return a.mbNewChapters() > 0 }), func() {
			text := live(func() string { return m.MenuBarNewChapters(a.mbNewChapters()) })
			ui.Column().Role(ui.RoleMenu).Label(text).Children(func() {
				mbRow(goTo(deepLink{kind: deepUpdates, back: sectionHome}), func() {
					ui.Text(text).Style(style.FontSize(fontBody), style.Grow(1))
				}).Label(text)
			})
		})

		ui.Box().Style(style.Height(menuPad))
		ui.Column().Role(ui.RoleMenu).Label("Sukimi").Style(style.Gap(2)).Children(func() {
			mbAction(m.AppTrayOpen(), func() {
				closeBar()
				if a.quitting == quitRunning {
					run(a.shell.show)
				}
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
	ui.Text(text).Role(ui.RoleHeading).Level(2).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted),
		style.Padding(4, menuRowX))
}

func mbAction(label string, do func()) {
	mbRow(do, func() { ui.Text(label).Style(style.FontSize(fontBody), style.Grow(1)) }).Label(label)
}

// mbRow draws a clickable popover row with the context menu's muted hover fill.
func mbRow(do func(), body func()) ui.Element {
	hov := ui.NewSignal(false)
	row := ui.ButtonBase().Role(ui.RoleMenuItem).Style(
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

func mbTrack(label func() string, frac func() float32) ui.Element {
	return ui.Box().Role(ui.RoleProgress).Label(label).Range(0, 1, func() float64 { return float64(clamp01(frac())) }).
		Style(style.Height(4), style.Radius(2), style.Background(style.RGBA(128, 128, 128, 0.24))).Children(func() {
		ui.Box().Style(style.Height(style.Fill), style.Radius(2), style.Background(style.Palette.Accent),
			style.Width(func() style.Length { return style.Percent(100 * clamp01(frac())) }))
	})
}
