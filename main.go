package main

import (
	"errors"
	"log"
	"os"
	"path/filepath"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	// 已经开着一个：把它的窗口叫出来，这个直接退
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.WhenReady(func() {
		dir, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			log.Printf("找不到数据目录，设置不会保存：%v", err)
		}
		cfg := &config{}
		var store api.TokenStore = &api.MemoryTokens{}
		if dir != "" {
			cfg = loadConfig(dir)
			store = api.FileTokens{Path: filepath.Join(dir, "refresh-token")}
		}
		title := "Sukimi"
		if os.Getenv("SUKIMI_DEMO") != "" {
			url, err := startDemo()
			if err != nil {
				log.Fatalf("演示服务端起不来：%v", err)
			}
			// 演示用内存里的设置和令牌，不碰真实数据
			cfg, store, title = &config{Server: url}, &api.MemoryTokens{}, "Sukimi（演示）"
		}
		var win *mygo.Window
		a := newApp(cfg, store, func(fn func()) { win.Update(fn) })
		a.offlineRoot = offlineRoot(cfg, os.Getenv("SUKIMI_DEMO") != "")
		a.setAppearance = mygo.Theme.SetSource
		a.sysLangs = mygo.App.PreferredLanguages()
		// 窗口出来前就用存下的外观，免得先闪一下系统的颜色
		a.applyAppearance()
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:     title,
			Width:     1100,
			Height:    720,
			MinWidth:  860, // 侧栏浮在左边占了 240，再窄书库的控件行就挤了
			MinHeight: 480,
			// 下次打开时回到上次的位置和大小
			StateKey: "main",
			Content:  ui.View(a.view),
			// 标题栏和窗口按钮都自己画（chrome.go），整个窗口就是内容
			TitleBarStyle:     mygo.TitleBarHidden,
			HideWindowButtons: true,
			// 开机自己启动时只待在托盘里
			Hidden: mygo.App.WasOpenedAtLogin(),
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
			openDataDir: func() error {
				if dir == "" {
					return errors.New("找不到数据目录")
				}
				return mygo.Shell.OpenPath(dir)
			},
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
			close:     win.Close,
			maximized: win.IsMaximized,
			notify: func(id, title, body string) {
				select {
				case notices <- mygo.NewNotification(mygo.NotificationOptions{ID: id, Title: title, Body: body}):
				default:
					log.Printf("通知排不上，丢掉一条")
				}
			},
			focused: func() bool { return win.IsVisible() && win.IsFocused() },
		}
		mygo.App.OnNotificationClick(func(id string) {
			// 自己发的通知都把窗口叫出来，新章节的再进「更新」
			show()
			win.Update(func() { a.noticeClicked(id) })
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
		// 藏到托盘、最小化算离开，重新出现算回来：离开够久就提示期间更新了的特别关心
		leave := func() { win.Update(a.leaveWindow) }
		back := func() { win.Update(a.backToWindow) }
		win.OnHide(leave)
		win.OnMinimize(leave)
		win.OnShow(back)
		win.OnRestore(back)
		addTray(show)
		a.start()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// offlineRoot 是离线副本的保存位置：设置里改过用改的，否则 %LOCALAPPDATA%\Sukimi；
// 和设置、令牌所在的数据目录（%APPDATA%）分开，不跟着漫游。演示放在临时目录，不碰真的。
func offlineRoot(cfg *config, demo bool) string {
	if demo {
		return filepath.Join(os.TempDir(), "sukimi-demo")
	}
	if cfg.OfflineDir != "" {
		return cfg.OfflineDir
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		log.Printf("找不到本机缓存目录，离线阅读用不了：%v", err)
		return ""
	}
	return filepath.Join(dir, "Sukimi")
}

// addTray 加托盘图标：左键打开窗口，右键出菜单。加不上只记日志，程序照常用。
func addTray(show func()) {
	icon, err := trayIcon()
	if err != nil {
		log.Printf("托盘图标读不出：%v", err)
	}
	tray, err := mygo.NewTray(mygo.TrayOptions{ID: "main", Icon: icon, ToolTip: "Sukimi"})
	if err != nil {
		log.Printf("托盘图标加不上：%v", err)
		return
	}
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{Label: "打开 Sukimi", Click: func(*mygo.MenuItem, *mygo.Window) { show() }},
		mygo.Separator(),
		{Label: "退出", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	})
	tray.OnClick(show)
	// 菜单只在弹出时装上：一直挂着的话左键也会被菜单吃掉
	tray.OnRightClick(func() {
		tray.SetMenu(menu)
		defer tray.SetMenu(nil)
		tray.PopUpMenu()
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { tray.Destroy() })
}
