package app

import (
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Run 启动应用，直到退出才返回。
func Run() {
	if upscale.IsWorkerArgs(os.Args[1:]) {
		os.Exit(upscale.RunWorker(os.Args[1:]))
	}
	if isComponentLabLaunch(os.Args[1:]) {
		runComponentLab()
		return
	}
	demo := os.Getenv("SUKIMI_DEMO") != ""
	if demo {
		dir, err := os.MkdirTemp("", "sukimi-demo-profile-")
		if err != nil {
			log.Fatalf("演示数据目录建不起来：%v", err)
		}
		defer os.RemoveAll(dir)
		mygo.App.SetPath(mygo.PathUserData, dir)
	}
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	var dial *connect.Dialer
	// 小组件点按经系统转来的链接：冷启动时可能先于窗口到，先排着，窗口建好后交给界面线程
	links := make(chan string, 8)
	mygo.App.OnOpenURL(func(u string) {
		select {
		case links <- u:
		default:
			log.Printf("链接排不上，丢掉一条")
		}
	})
	launch := func(dir string, cfg *config, keys backend.Keyring) {
		var win *mygo.Window
		a := newApp(cfg, keys, func(fn func()) { win.Update(act(fn)) })
		a.offlineRoot = offlineRoot(cfg, demo, dir)
		a.fpsHUD = fpsHUDEnabled()
		var reloadWidget func(kind string)
		if !demo {
			a.cacheRoot = cacheRoot()
			a.snaps = openSnaps(a.cacheRoot)
			a.dial = cfg.localDialer(dir)
			a.widgets, reloadWidget = openWidgets(dir)
		}
		dial = a.dial
		a.setAppearance = mygo.Theme.SetSource
		a.sysLangs = mygo.App.PreferredLanguages()
		// 窗口出来前先套用外观，避免闪一下系统默认颜色
		a.applyAppearance()
		win = mygo.NewWindow(chromeWindow(mygo.WindowOptions{
			Title:     windowTitle(locales.In(mygo.App.Locale()), demo),
			Width:     1100,
			Height:    720,
			MinWidth:  860, // 侧栏浮在左边占了 240，再窄书库的控件行就挤了
			MinHeight: 480,
			StateKey:  "main",
			Content:   ui.View(a.view),
			Hidden:    mygo.App.WasOpenedAtLogin(),
		}))
		mygo.App.OnLocaleChanged(func(tag string) {
			win.SetTitle(windowTitle(locales.In(tag), demo))
			win.Update(act(a.widgetsFeedback))
		})
		show := func() { win.Show(); win.Focus() }
		// 通知排着队一条条发：几部各发一条时先后不能乱；第一次发时系统可能要等用户允许，也别卡住界面
		notices := make(chan *mygo.Notification, 16)
		go func() {
			for n := range notices {
				if err := n.Show(); err != nil {
					log.Printf("通知发不出：%v", err)
				}
			}
		}()
		a.shell = shell{
			locale:       mygo.App.Locale,
			chosenLocale: mygo.App.ChosenLocale,
			setLocale:    mygo.App.SetLocale,
			openDataDir: func() error {
				if dir == "" {
					return catalogError(locales.Messages.SettingsDataDirUnavailable)
				}
				return mygo.Shell.OpenPath(dir)
			},
			reloadWidget:   reloadWidget,
			openPath:       mygo.Shell.OpenPath,
			show:           show,
			hide:           win.Hide,
			quit:           mygo.App.Quit,
			openAtLogin:    mygo.App.OpenAtLogin,
			setOpenAtLogin: mygo.App.SetOpenAtLogin,
			visible:        win.IsVisible,
			minimize:       win.Minimize,
			toggleMaximize: func() {
				if win.IsMaximized() {
					win.Unmaximize()
				} else {
					win.Maximize()
				}
			},
			close:         win.Close,
			maximized:     win.IsMaximized,
			keepAwake:     func() func() { return mygo.Power.KeepAwake(a.messages().AppKeepAwake(), true) },
			setFullScreen: win.SetFullScreen,
			fullScreen:    win.IsFullScreen,
			notify: func(id, title, body string, image []byte) {
				select {
				case notices <- mygo.NewNotification(mygo.NotificationOptions{ID: id, Title: title, Body: body, Image: image}):
				default:
					log.Printf("通知排不上，丢掉一条")
				}
			},
			focused: func() bool { return win.IsVisible() && win.IsFocused() },
		}
		a.shell.touchBar = openTouchBar(win)
		mygo.App.OnNotificationClick(func(id string) {
			win.Update(act(func() { a.noticeClicked(id) }))
		})
		win.OnClose(func(e *mygo.CloseEvent) {
			if !a.allowClose() {
				e.PreventDefault()
			}
		})
		mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
			if !a.readyToQuit() {
				e.PreventDefault()
			}
		})
		mygo.App.OnSecondInstance(func([]string, string) { show() })
		// macOS 点 Dock 图标：窗口关到后台后靠它找回来
		mygo.App.OnActivate(func(bool) { show() })
		leave := func() { win.Update(act(a.leaveWindow)) }
		back := func() { win.Update(act(a.backToWindow)) }
		win.OnHide(leave)
		win.OnMinimize(leave)
		win.OnShow(back)
		win.OnRestore(back)
		followMaximize(win)
		if iconID := a.cfg.appIcon(); iconID != buildIcon {
			if err := setWindowIcon(win, iconID); err != nil {
				log.Printf("窗口图标设不上：%v", err)
			}
		}
		if macUI {
			settings := func() { show(); win.Update(act(a.openSettingsCommand)) }
			mygo.App.SetMenu(macMenu(mygo.App.Locale(), settings))
			mygo.App.OnLocaleChanged(func(tag string) { mygo.App.SetMenu(macMenu(tag, settings)) })
		}
		// 入口在主线程给出、在主线程弹菜单时读，不用加锁
		var shortcuts []shortcut
		if macUI {
			a.shell.setShortcuts = func(s []shortcut) {
				shortcuts = s
				mygo.App.Dock.SetMenu(mygo.NewMenu(shortcutItems(s, win, a.openLink)))
			}
		}
		tray := addTray(a, win, show, a.cfg.appIcon(), func() []shortcut { return shortcuts })
		a.shell.setAppIcon = func(id string) error {
			return applyWindowAndTrayIcon(win, tray, id)
		}
		a.start()
		go func() {
			for u := range links {
				win.Update(act(func() { a.openURL(u) }))
			}
		}()
	}
	mygo.App.WhenReady(func() {
		dir, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			log.Printf("找不到数据目录，设置不会保存：%v", err)
		}
		cfg := &config{}
		var keys backend.Keyring = &backend.MemoryKeyring{}
		if dir != "" {
			cfg = loadConfig(dir)
			ring := backend.FileKeyring{Dir: filepath.Join(dir, "tokens")}
			adoptLegacyToken(filepath.Join(dir, "refresh-token"), ring, cfg)
			keys = ring
		}
		if demo {
			url, err := startDemo()
			if err != nil {
				log.Fatalf("演示服务端起不来：%v", err)
			}
			cfg, keys = &config{Server: url}, &backend.MemoryKeyring{}
		}
		prepareStorage(cfg, dir, func() { launch(dir, cfg, keys) })
	})
	err := mygo.App.Run()
	if dial != nil {
		stopLocal(dial)
	}
	if err != nil {
		log.Fatal(err)
	}
}

// adoptLegacyToken 把旧版只有一槽的令牌文件搬进上次连的那台服务端的槽里。
// 认不出是哪台（config.json 读不出、留了底）或搬不动时原样留着：恢复配置后下次启动还能搬。
func adoptLegacyToken(legacy string, ring backend.FileKeyring, cfg *config) {
	last := cfg.lastAccount()
	if cfg.Server == "" || last.Instance.ID == "" {
		return
	}
	old, err := os.Stat(legacy)
	if err != nil {
		return
	}
	if _, err := (backend.FileTokens{Path: legacy}).Load(); err != nil {
		// 解不开（损坏、从别的账号拷来）：不拿它盖掉槽里的，也不删
		return
	}
	dst := ring.Path(cfg.Server, last.Instance)
	if cur, err := os.Stat(dst); err == nil && !old.ModTime().After(cur.ModTime()) {
		// 槽里的更新（续期令牌一次一换，晚写的才有效）；旧版写的更晚时（退回旧版登录过）用旧版的
		os.Remove(legacy)
		return
	}
	if err := os.MkdirAll(ring.Dir, 0o700); err != nil {
		log.Printf("令牌目录建不了：%v", err)
		return
	}
	if err := os.Rename(legacy, dst); err != nil {
		log.Printf("旧令牌搬不过去：%v", err)
	}
}

// localShikiDir 是内置 Shiki 的数据目录。它的下载与图片缓存可能很大，Windows 上放本机的
// %LOCALAPPDATA%（与封面缓存同处，但不是缓存，清缓存不碰它），不放漫游的用户数据目录。
func localShikiDir(userData string) string {
	if runtime.GOOS == "windows" {
		dir, err := os.UserCacheDir()
		if err == nil {
			return filepath.Join(dir, "Sukimi", "Shiki")
		}
		log.Printf("找不到本机缓存目录，内置 Shiki 的数据改放在用户数据目录：%v", err)
	}
	if userData == "" {
		return ""
	}
	return filepath.Join(userData, "Shiki")
}

// 离线副本里有还没回传的进度，默认位置不能是系统会清的地方。macOS 的 ~/Library/Caches 在磁盘紧张时
// 会被清掉，所以放应用数据目录；Windows 放 %LOCALAPPDATA%\Sukimi，与 %APPDATA% 的配置、令牌分开，
// 避免离线副本随漫游同步。
func offlineRoot(cfg *config, demo bool, userData string) string {
	if demo {
		return filepath.Join(os.TempDir(), "sukimi-demo")
	}
	if cfg.OfflineDir != "" {
		return cfg.OfflineDir
	}
	if runtime.GOOS == "darwin" {
		return userData
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		log.Printf("找不到本机缓存目录，离线阅读用不了：%v", err)
		return ""
	}
	return filepath.Join(dir, "Sukimi")
}

// 封面缓存和书库快照固定放在 %LOCALAPPDATA%\Sukimi，不跟着用户改的离线副本位置走。
func cacheRoot() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		log.Printf("找不到本机缓存目录，封面不存到本机：%v", err)
		return ""
	}
	return filepath.Join(dir, "Sukimi")
}

// addTray 加托盘（macOS 菜单栏）图标。右键菜单每次弹出时现建：前面是 shortcuts 给的入口（只有 macOS 有），后面是打开与退出。
func addTray(a *app, win *mygo.Window, show func(), iconID string, shortcuts func() []shortcut) *mygo.Tray {
	tray, err := mygo.NewTray(trayOptions(iconID))
	if err != nil {
		log.Printf("托盘图标加不上：%v", err)
		return nil
	}
	menu := func() *mygo.Menu {
		m := locales.In(mygo.App.Locale())
		items := shortcutItems(shortcuts(), win, a.openLink)
		if len(items) > 0 {
			items = append(items, mygo.Separator())
		}
		return mygo.NewMenu(append(items,
			&mygo.MenuItem{Label: m.AppTrayOpen(), Click: func(*mygo.MenuItem, *mygo.Window) { show() }},
			mygo.Separator(),
			&mygo.MenuItem{Label: m.AppTrayQuit(), Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
		))
	}
	// 左键：macOS 弹菜单栏面板，其他系统叫出窗口
	click, hidePanel := show, func() {}
	if macUI {
		click, hidePanel = menuBarToggle(a, win, tray)
	}
	if macUI {
		a.shell.showMenuBar = tray.SetVisible
		a.shell.menuBarBusy = func(busy bool) {
			if err := tray.SetIcon(menuBarIcon(busy), true); err != nil {
				log.Printf("菜单栏图标换不了：%v", err)
			}
		}
		tray.SetVisible(a.cfg.menuBarIcon())
		tray.OnVisibleChange(func(visible bool) { win.Update(act(func() { a.setMenuBarIcon(visible) })) })
	}
	tray.OnClick(click)
	// 菜单只在弹出时装上：一直挂着的话左键也会被菜单吃掉
	tray.OnRightClick(func() {
		hidePanel()
		tray.SetMenu(menu())
		defer tray.SetMenu(nil)
		tray.PopUpMenu()
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { tray.Destroy() })
	return tray
}

// followMaximize 在系统侧最大化或还原（双击标题栏、拖到屏幕顶端、Win+↑）后刷新窗口按钮：
// 按钮的图标、提示与读屏标签按 maximized() 现读，原生状态变了不会自己通知界面。
func followMaximize(win *mygo.Window) {
	refresh := func() { win.Update(touch) }
	win.OnMaximize(refresh)
	win.OnUnmaximize(refresh)
}
