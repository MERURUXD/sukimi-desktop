package app

import (
	"context"

	"github.com/egoist/mygo"
	"time"
)

type shell struct {
	locale           func() string
	chosenLocale     func() string
	setLocale        func(string)
	setAppIcon       func(string) error
	show, hide, quit func()
	visible          func() bool
	focused          func() bool
	openAtLogin      func() bool
	setOpenAtLogin   func(bool) error
	openDataDir      func() error
	reloadWidget     func(kind string) // Request a timeline reload for one desktop widget kind; safe to call in the background.
	// macOS menu-bar icon visibility, popover dismissal, and download-indicator dot.
	showMenuBar, menuBarBusy func(bool)
	hideMenuBar              func()
	setShortcuts             func([]shortcut) // Entry points for macOS Dock and menu-bar context menus.
	openPath                 func(string) error
	checkUpdate              func(context.Context) (clientUpdate, error)  // Default to checkClientUpdate when nil.
	updates                  updateFeed                                   // In-app updates; nil in tests and builds without updates.
	relaunch                 func()                                       // Quit through the normal flush, then start the installed update.
	rolledBack               func() string                                // The version MyGo put back after a failed first start, reported once.
	version                  func() string                                // The packaged version; empty under go run and tests.
	saveCover                func(mygo.SaveDialogOptions) (string, error) // Default to mygo.Dialog.Save when nil.
	openFile                 func(mygo.OpenDialogOptions) ([]string, error)
	dialogParent             func() *mygo.Window                        // Returns the active main window when safe to attach a native dialog.
	notify                   func(id, title, body string, image []byte) // image contains encoded PNG or JPEG data and may be empty.
	// close uses the window-close path and triggers OnClose.
	minimize, toggleMaximize, close func()
	maximized                       func() bool
	// Keep the screen awake while reading and return a release callback; nil disables the integration.
	keepAwake     func() (release func())
	setFullScreen func(bool)
	fullScreen    func() bool
	windowLights  func(alpha float32) // Fades the macOS window buttons; nil elsewhere.
	touchBar      touchBarHost        // Nil when no Touch Bar is available.
	swipesBack    func() bool         // Whether a two-finger swipe goes back now; nil where the platform has no such gesture.
}

func run(fn func()) {
	if fn != nil {
		fn()
	}
}

// Quit state machine: wait for migrations and background writes, with quitWait bounding the ordinary write wait.
type quitState int

const (
	quitRunning quitState = iota
	quitFlushing
	quitDone
)

// Maximum pre-quit wait for ordinary pending writes.
var quitWait = 2 * time.Second

func (a *app) readyToQuit() bool {
	a.leaveWindow()
	switch a.quitting {
	case quitDone:
		return true
	case quitFlushing:
		run(a.shell.hide)
		run(a.shell.hideMenuBar)
		return false
	}
	// Release reader-owned fullscreen before exiting or hiding so mygo does not persist fullScreen: true.
	a.leaveFullScreen()
	a.cancelStorageScan()
	if a.syncer != nil {
		a.syncer.Flush()
	}
	if a.reading.visit != nil {
		tick()
		a.endVisit(a.now)
	}
	a.widgetsBeforeQuit()
	// An update download stops at quit; an install that is still signing hides its bundle, so it cannot be swapped in half done.
	a.stopUpdates()
	if !a.quitPending() {
		a.quitting = quitDone
		a.persistOpenDetails()
		a.stopSession()
		a.closeUpscale()
		return true
	}
	a.quitting = quitFlushing
	a.quitWaiting.Store(true)
	a.stopBatchForQuit()
	if a.reader != nil {
		a.reader.stopLoads()
	}
	// Hide the window and any open menu-bar popover immediately, before background shutdown completes.
	a.mbClosed()
	run(a.shell.hide)
	run(a.shell.hideMenuBar)
	if !a.quitPending() {
		// Pending disk-cache work finished while entering quitFlushing before quitWaiting became visible.
		if a.post != nil {
			a.post(a.finishImageCacheQuit)
		} else {
			a.finishImageCacheQuit()
		}
		return false
	}
	// Do not time out an active migration, including offline folder moves and background cleanup. Interrupting it costs more than waiting, and completion resumes shutdown.
	if !a.migrationActive() && !a.offlineMoving && !a.offlineCleaning {
		a.scheduleQuitDeadline()
	}
	return false
}

func (a *app) scheduleQuitDeadline() {
	time.AfterFunc(quitWait, func() { a.post(a.finishQuit) })
}

func (a *app) finishMigrationQuit() {
	if a.quitting != quitFlushing {
		return
	}
	if a.quitPending() {
		a.scheduleQuitDeadline()
		return
	}
	a.finishQuit()
}

func (a *app) finishImageCacheQuit() {
	if a.quitting == quitFlushing && !a.quitPending() {
		a.finishQuit()
	}
}

func (a *app) finishQuit() {
	// Cache removal also has no timeout; cacheJob resumes shutdown on completion.
	// An update install also has no timeout: its signing step may wait on a keychain prompt, and its completion resumes shutdown.
	if a.quitting != quitFlushing || a.migrationActive() || a.offlineMoving || a.offlineCleaning || a.cacheJobsActive() || a.updateBusy() {
		return
	}
	a.quitting = quitDone
	a.quitWaiting.Store(false)
	a.persistOpenDetails()
	a.keepUnsentProgress()
	a.stopSession()
	a.closeUpscale()
	// MyGo drops a Relaunch whose quit was deferred for the flush, so ask again now that quitting is done.
	if a.relaunchOnQuit && a.shell.relaunch != nil {
		a.shell.relaunch()
		return
	}
	run(a.shell.quit)
}

func (a *app) writesPending() bool {
	return a.syncer != nil && a.syncer.Pending() || a.unsaved.sending || a.unsaved.pendingResend
}

func (a *app) allowClose() bool {
	if a.quitting != quitRunning {
		if a.quitting == quitFlushing {
			run(a.shell.hide)
			run(a.shell.hideMenuBar)
		}
		return a.quitting == quitDone
	}
	if a.cfg.OnClose == "" {
		// Repeated window-close requests (such as Windows WM_CLOSE) reuse the prompt, preserving the user's selected options.
		if a.closeAsk == nil {
			a.closeAsk = &closeAsk{pick: "tray", open: true}
			touch()
		}
		run(a.shell.show)
		return false
	}
	if closeActions[pick(closeActions, a.cfg.OnClose)].value == "quit" {
		return a.readyToQuit()
	}
	if a.syncer != nil {
		a.syncer.Flush()
	}
	if !macUI {
		// On Windows, Hide() only calls SW_HIDE without leaving fullscreen, so a later tray quit would persist fullScreen: true.
		a.leaveFullScreen()
	}
	run(a.shell.hide)
	return false
}
