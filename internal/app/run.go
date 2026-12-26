package app

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync/atomic"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Run starts the app and returns when it exits.
func Run() {
	if upscale.IsWorkerArgs(os.Args[1:]) {
		os.Exit(upscale.RunWorker(os.Args[1:]))
	}
	limitHeapGrowth()
	if isComponentLabLaunch(os.Args[1:]) {
		runComponentLab()
		return
	}
	demo := os.Getenv("SUKIMI_DEMO") != ""
	if demo {
		dir, err := os.MkdirTemp("", "sukimi-demo-profile-")
		if err != nil {
			log.Fatalf("Could not create the demo data directory: %v", err)
		}
		defer os.RemoveAll(dir)
		mygo.App.SetPath(mygo.PathUserData, dir)
	}
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	var (
		active *app
		dial   *connect.Dialer
	)
	// A system widget URL can arrive before the window on cold start. Queue it and deliver it on the UI thread after window creation.
	links := make(chan string, 8)
	mygo.App.OnOpenURL(func(u string) {
		select {
		case links <- u:
		default:
			log.Printf("Could not queue a link; dropping it")
		}
	})
	launch := func(dir string, cfg *config, keys backend.Keyring) {
		var win *mygo.Window
		a := newApp(cfg, keys, func(fn func()) { win.Update(act(fn)) })
		a.postCover = func(fn func()) { win.Update(actCovers(fn)) }
		a.offlineRoot = offlineRoot(cfg, demo, dir)
		a.releaseMemory = memoryReleaser(releaseDelay, debug.FreeOSMemory)
		a.fpsHUD = fpsHUDEnabled()
		var reloadWidget func(kind string)
		if !demo {
			a.cacheRoot = cacheRoot()
			a.snaps = openSnaps(a.cacheRoot)
			a.dial = cfg.localDialer(dir)
			a.widgets, reloadWidget = openWidgets(dir)
		}
		active = a
		dial = a.dial
		a.setAppearance = mygo.Theme.SetSource
		a.sysLangs = mygo.App.PreferredLanguages()
		// Apply appearance before showing the window to avoid a flash of the system default.
		a.applyAppearance()
		openedAtLogin := mygo.App.WasOpenedAtLogin()
		win = mygo.NewWindow(chromeWindow(mygo.WindowOptions{
			Title:     windowTitle(locales.In(mygo.App.Locale()), demo),
			Width:     1100,
			Height:    720,
			MinWidth:  860, // The floating sidebar needs 240 units on the left. Narrower windows would crowd the library controls.
			MinHeight: 480,
			StateKey:  "main",
			Content:   ui.View(a.view),
			Hidden:    openedAtLogin,
		}))
		if windowsUI {
			sanitizeWindowsStartupFullScreen(win, openedAtLogin)
			watchWindowsBounds(win)
		}
		// Track main-window availability on the UI thread so dialogParent can be read safely from background goroutines.
		var dialogParentVisible atomic.Bool
		dialogParentVisible.Store(!openedAtLogin)
		mygo.App.OnLocaleChanged(func(tag string) {
			win.SetTitle(windowTitle(locales.In(tag), demo))
			win.Update(act(a.widgetsFeedback))
		})
		show := func() {
			if a.quitting != quitRunning {
				return
			}
			if win.IsMinimized() {
				win.Restore()
			}
			win.Show()
			win.Focus()
		}
		// Deliver notices in queue order. First delivery can wait for OS permission, so keep it off the UI thread.
		notices := make(chan *mygo.Notification, 16)
		go func() {
			for n := range notices {
				if err := n.Show(); err != nil {
					log.Printf("Could not send the notification: %v", err)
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
			updates:        mygoFeed{},
			relaunch:       func() { mygo.App.Relaunch() },
			rolledBack:     mygo.Updater.RolledBack,
			version:        mygo.App.Version,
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
					log.Printf("Could not queue a notification; dropping it")
				}
			},
			focused: func() bool { return win.IsVisible() && win.IsFocused() },
			dialogParent: func() *mygo.Window {
				if win == nil || !dialogParentVisible.Load() {
					return nil
				}
				return win
			},
			openFile:  mygo.Dialog.Open,
			saveCover: mygo.Dialog.Save,
		}
		a.shell.touchBar = openTouchBar(win)
		if macUI {
			a.shell.swipesBack = systemSwipesBack
			lights := win.NativeHandle()
			a.shell.windowLights = func(alpha float32) { setWindowLights(lights, alpha) }
			a.syncWindowLights() // The view was built before there was a shell.
		}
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
		// Clicking the Dock icon on macOS recalls a window that was closed to the background.
		mygo.App.OnActivate(func(bool) { show() })
		leave := func() { win.Update(act(a.leaveWindow)) }
		back := func() { win.Update(act(a.backToWindow)) }
		win.OnHide(func() { dialogParentVisible.Store(false); leave() })
		win.OnMinimize(leave)
		win.OnShow(func() { dialogParentVisible.Store(true); back() })
		win.OnRestore(func() { dialogParentVisible.Store(true); back() })
		offPower := []func(){
			mygo.Power.OnSuspend(func() { win.Update(act(a.onSystemSuspend)) }),
			mygo.Power.OnResume(func() { win.Update(act(a.onSystemResume)) }),
			mygo.Power.OnLockScreen(func() { win.Update(act(a.onScreenLock)) }),
			mygo.Power.OnUnlockScreen(func() { win.Update(act(a.onScreenUnlock)) }),
		}
		win.OnClosed(func() {
			dialogParentVisible.Store(false)
			for _, off := range offPower {
				off()
			}
			offPower = nil
		})
		followMaximize(win)
		followFullScreen(win, a)
		if iconID := a.cfg.appIcon(); iconID != buildIcon {
			if err := setWindowIcon(win, iconID); err != nil {
				log.Printf("Could not set the window icon: %v", err)
			}
		}
		if macUI {
			settings := func() { show(); win.Update(act(a.openSettingsCommand)) }
			mygo.App.SetMenu(macMenu(mygo.App.Locale(), settings))
			mygo.App.OnLocaleChanged(func(tag string) { mygo.App.SetMenu(macMenu(tag, settings)) })
		}
		// Build entries and open the menu on the main thread, so access requires no lock.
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
		a.startUpdates()
		go func() {
			for u := range links {
				win.Update(act(func() { a.openURL(u) }))
			}
		}()
	}
	mygo.App.WhenReady(func() {
		dir, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			log.Printf("Could not locate the data directory; settings will not be saved: %v", err)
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
				log.Fatalf("Could not start the demo server: %v", err)
			}
			cfg, keys = &config{Server: url}, &backend.MemoryKeyring{}
		}
		prepareStorage(cfg, dir, func() { launch(dir, cfg, keys) })
	})
	err := mygo.App.Run()
	shutdownAfterRun(active, dial)
	if err != nil {
		log.Fatal(err)
	}
}

// shutdownAfterRun ensures the active session context is canceled before shutting down embedded Shiki,
// even when the event loop exits without running finishQuit.
func shutdownAfterRun(a *app, dial *connect.Dialer) {
	a.stopSession()
	if dial != nil {
		stopLocal(dial)
	}
}

// adoptLegacyToken moves the old single-slot token into the slot for the last connected server.
// Leave the old token untouched if config cannot identify the server or migration fails. A later launch can retry after restoring config.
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
		// If decryption fails, including after corruption or copying from another account, neither overwrite the destination nor delete the old file.
		return
	}
	dst := ring.Path(cfg.Server, last.Instance)
	if cur, err := os.Stat(dst); err == nil && !old.ModTime().After(cur.ModTime()) {
		// Prefer the most recent token because refresh rotates it. The legacy file can be newer if the user signed in after downgrading.
		os.Remove(legacy)
		return
	}
	if err := os.MkdirAll(ring.Dir, 0o700); err != nil {
		log.Printf("Could not create the token directory: %v", err)
		return
	}
	if err := os.Rename(legacy, dst); err != nil {
		log.Printf("Could not migrate the old tokens: %v", err)
	}
}

// localShikiDir stores embedded Shiki data. Downloads and image files can be large, so Windows keeps them in local
// %LOCALAPPDATA%, not roaming data. This path is beside the cover cache but is not removed by cache cleanup.
func localShikiDir(userData string) string {
	if runtime.GOOS == "windows" {
		dir, err := os.UserCacheDir()
		if err == nil {
			return filepath.Join(dir, "Sukimi", "Shiki")
		}
		log.Printf("Could not locate the local cache directory; using the user data directory for embedded Shiki: %v", err)
	}
	if userData == "" {
		return ""
	}
	return filepath.Join(userData, "Shiki")
}

// Offline copies can contain unsynced progress. Avoid purgeable locations: macOS can remove files from ~/Library/Caches,
// so use the app data directory. On Windows use %LOCALAPPDATA%\Sukimi, separate from configuration and tokens in %APPDATA%,
// to avoid roaming synchronization of offline copies.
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
		log.Printf("Could not locate the local cache directory; offline reading is unavailable: %v", err)
		return ""
	}
	return filepath.Join(dir, "Sukimi")
}

// Cover cache and library snapshots stay in %LOCALAPPDATA%\Sukimi, regardless of a custom offline copy location.
func cacheRoot() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		log.Printf("Could not locate the local cache directory; covers will not be cached on disk: %v", err)
		return ""
	}
	return filepath.Join(dir, "Sukimi")
}

// addTray creates the tray icon (menu bar on macOS). Build context menus when shown, with macOS shortcuts first and Open and Quit afterward.
func addTray(a *app, win *mygo.Window, show func(), iconID string, shortcuts func() []shortcut) *mygo.Tray {
	tray, err := mygo.NewTray(trayOptions(iconID))
	if err != nil {
		log.Printf("Could not add the system tray icon: %v", err)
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
	// Left-click opens the macOS panel or brings the window forward on other systems.
	click, hidePanel := show, func() {}
	if macUI {
		click, hidePanel = menuBarToggle(a, win, tray)
	}
	if macUI {
		a.shell.showMenuBar = tray.SetVisible
		a.shell.hideMenuBar = hidePanel
		a.shell.menuBarBusy = func(busy bool) {
			if err := tray.SetIcon(menuBarIcon(busy), true); err != nil {
				log.Printf("Could not change the menu bar icon: %v", err)
			}
		}
		tray.SetVisible(a.cfg.menuBarIcon())
		tray.OnVisibleChange(func(visible bool) { win.Update(act(func() { a.setMenuBarIcon(visible) })) })
	}
	tray.OnClick(click)
	// Install the menu only while opening it, since a permanently attached menu would consume left clicks as well.
	tray.OnRightClick(func() {
		hidePanel()
		tray.SetMenu(menu())
		defer tray.SetMenu(nil)
		tray.PopUpMenu()
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { tray.Destroy() })
	return tray
}

// followMaximize refreshes window controls when native actions maximize or restore the window, such as a title-bar double-click, snap, or Win+Up.
// Icon, tooltip, and accessible label read maximized() on demand; native state changes do not notify the view themselves.
func followMaximize(win *mygo.Window) {
	refresh := func() { win.Update(touch) }
	win.OnMaximize(refresh)
	win.OnUnmaximize(refresh)
}

// followFullScreen keeps fullscreen UI and reader fullscreen ownership in sync with native transitions.
func followFullScreen(win *mygo.Window, a *app) {
	win.OnEnterFullScreen(func() { win.Update(touch) })
	win.OnLeaveFullScreen(func() { win.Update(act(a.onLeaveFullScreen)) })
}

type startupFullScreenWindow interface {
	IsFullScreen() bool
	SetFullScreen(bool)
	Show()
}

// sanitizeWindowsStartupFullScreen exits residual fullscreen restored from window-state.json on Windows.
// Because mygo enters restored fullscreen before showing the window (saving SW_HIDE), exiting fullscreen
// on a normal launch must explicitly Show() the window so it does not disappear. Silent login launches
// keep the window hidden until recalled from the tray.
func sanitizeWindowsStartupFullScreen(win startupFullScreenWindow, openedAtLogin bool) bool {
	if win == nil || !win.IsFullScreen() {
		return false
	}
	win.SetFullScreen(false)
	if !openedAtLogin {
		win.Show()
	}
	return true
}
