package main

import (
	"context"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// screen 是窗口当前显示的界面。
type screen int

const (
	screenConnect screen = iota // 填服务端地址；连接中或连接失败也停在这里
	screenLogin
	screenMain // 带侧栏的主界面，显示哪一栏看 section
	screenReader
)

// 侧栏的几栏
const (
	sectionLib    = "library"
	sectionUpdate = "updates"
)

type app struct {
	// post 把后台 goroutine 的结果送回界面线程：正式运行时是 Window.Update，测试里由测试排队执行。
	post  func(func())
	store api.TokenStore
	cfg   *config

	screen  screen
	server  string
	busy    bool
	message string // 当前界面的提示或错误

	info    api.ServerInfo
	session *api.Session
	// gen 在换会话、退出时加一；后台任务带着发起时的 gen，回来时对不上就丢弃结果
	gen        int
	sessionCtx context.Context
	stop       context.CancelFunc

	username, password string

	section string
	covers  []cover
	grid    ui.GridState
	live    bool
	job     *api.LibraryUpdateStatusLibraryUpdateStatusChangedUpdaterUpdatesJobsInfoUpdaterJobsInfoType

	reader *reader
}

func newApp(cfg *config, store api.TokenStore, post func(func())) *app {
	a := &app{post: post, store: store, cfg: cfg, server: cfg.Server, section: sectionLib}
	a.grid.Key = func(i int) any { return a.covers[i].id }
	a.resetSession()
	return a
}

// start 在窗口建好后调用：存过地址就直接连。
func (a *app) start() {
	if a.server != "" {
		a.connect()
	}
}

// later 在后台跑 fn，结果经 post 送回；期间换了会话就丢弃。
func (a *app) later(fn func() func()) {
	gen := a.gen
	go func() {
		apply := fn()
		a.post(func() {
			if gen == a.gen && apply != nil {
				apply()
			}
		})
	}()
}

// resetSession 停掉上一个会话的后台任务（封面下载、订阅），清空它的数据。
func (a *app) resetSession() {
	if a.stop != nil {
		a.stop()
	}
	a.gen++
	a.sessionCtx, a.stop = context.WithCancel(context.Background())
	a.covers, a.reader, a.job, a.live, a.busy = nil, nil, nil, false, false
}

func (a *app) enterMain() {
	a.screen, a.section, a.message = screenMain, sectionLib, ""
	a.loadLibrary()
	a.subscribe()
}

// 设计约定：强调色深色模式用白、浅色模式用墨，不用 mygo 默认的蓝。
var (
	lightTheme = monochrome(ui.LightTheme())
	darkTheme  = monochrome(ui.DarkTheme())
)

func monochrome(t *ui.Theme) *ui.Theme {
	if t.Dark {
		t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = ui.Hex("#f5f5f5"), ui.Hex("#ffffff"), ui.Hex("#d4d4d4"), ui.Hex("#171717")
	} else {
		t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = ui.Hex("#171717"), ui.Hex("#262626"), ui.Hex("#000000"), ui.Hex("#ffffff")
	}
	t.Focus = t.Accent
	return t
}

func (a *app) view(c *ui.Context) {
	if c.Theme().Dark {
		c.SetTheme(darkTheme)
	} else {
		c.SetTheme(lightTheme)
	}
	switch a.screen {
	case screenConnect:
		a.connectView(c)
	case screenLogin:
		a.loginView(c)
	case screenMain:
		a.mainView(c)
	case screenReader:
		a.readerView(c)
	}
}

// mainView 是侧栏加右边当前那一栏。
func (a *app) mainView(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Fill().Background(t.Background).Children(func() {
		ui.Column(c).Width(200).FillHeight().Padding(12, 8).Gap(8).Background(t.Surface).Children(func() {
			ui.Text(c, "Sukimi").Bold().Padding(4, 8)
			ui.Sidebar(c, &a.section, func() {
				ui.SidebarItem(c, sectionLib, nil, "书库")
				ui.SidebarItem(c, sectionUpdate, nil, "更新")
			}).Grow(1)
			status := "实时推送未连接"
			if a.live {
				status = "实时推送已连接"
			}
			ui.Text(c, status).FontSize(12).TextColor(t.TextMuted).Padding(0, 8)
			if a.info.Auth == api.AuthLogin {
				ui.Button(c, "退出登录").OnClick(a.signOut)
			}
		})
		ui.Column(c).Grow(1).FillHeight().Padding(16).Gap(12).Children(func() {
			if a.message != "" {
				ui.Text(c, a.message).TextColor(t.Danger).Wrap()
			}
			if a.section == sectionUpdate {
				a.updatesView(c)
				return
			}
			a.libraryView(c)
		})
	})
}
