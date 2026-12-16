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
	reloadWidget     func(kind string) // 请系统重取某种桌面小组件的时间线；可在后台调用
	// 菜单栏图标（仅 macOS）：显示与否、是否画下载中的点
	showMenuBar, menuBarBusy func(bool)
	setShortcuts             func([]shortcut) // Dock 与菜单栏右键菜单的入口（仅 macOS）
	openPath                 func(string) error
	checkUpdate              func(context.Context) (clientUpdate, error)  // nil 时默认调用 checkClientUpdate
	saveCover                func(mygo.SaveDialogOptions) (string, error) // nil 时默认调用 mygo.Dialog.Save
	openFile                 func(mygo.OpenDialogOptions) ([]string, error)
	notify                   func(id, title, body string, image []byte) // image 为编码好的 PNG / JPEG，可为空
	// close 走窗口关闭流程，会触发 OnClose
	minimize, toggleMaximize, close func()
	maximized                       func() bool
	// 阅读时屏幕常亮，返回解除函数；nil 时不做
	keepAwake     func() (release func())
	setFullScreen func(bool)
	fullScreen    func() bool
	touchBar      touchBarHost // 没有 Touch Bar 时为 nil
}

func run(fn func()) {
	if fn != nil {
		fn()
	}
}

// 退出状态机：等待迁移与后台写入（最多等 quitWait）。
type quitState int

const (
	quitRunning quitState = iota
	quitFlushing
	quitDone
)

// 退出前等待待写操作的最大时长。
var quitWait = 2 * time.Second

func (a *app) readyToQuit() bool {
	a.leaveWindow()
	switch a.quitting {
	case quitDone:
		return true
	case quitFlushing:
		return false
	}
	if a.syncer != nil {
		a.syncer.Flush()
	}
	if a.reading.visit != nil {
		tick()
		a.endVisit(a.now)
	}
	a.widgetsBeforeQuit()
	if !a.quitPending() {
		a.quitting = quitDone
		a.persistOpenDetails()
		a.closeUpscale()
		return true
	}
	a.quitting = quitFlushing
	a.stopBatchForQuit()
	// 窗口先藏起来，看着就像已经退了
	run(a.shell.hide)
	// 迁移（含离线目录迁移）不设时限：半途退出比多等一会儿代价大，结束时自己收尾
	if !a.migrationActive() && !a.offlineMoving {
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

func (a *app) finishQuit() {
	// 缓存删除和迁移一样不设时限：做完时 cacheJob 的收尾会再来
	if a.quitting != quitFlushing || a.migrationActive() || a.offlineMoving || a.cacheJobsActive() {
		return
	}
	a.quitting = quitDone
	a.persistOpenDetails()
	a.closeUpscale()
	run(a.shell.quit)
}

func (a *app) writesPending() bool {
	return a.syncer != nil && a.syncer.Pending()
}

func (a *app) allowClose() bool {
	if a.quitting != quitRunning {
		return a.quitting == quitDone
	}
	if a.cfg.OnClose == "" {
		// 问着的时候再要关（Windows 会反复发 WM_CLOSE）沿用这一个，不换掉用户已经点了的选项
		if a.closeAsk == nil {
			a.closeAsk = &closeAsk{pick: "tray", open: true}
			touch()
		}
		return false
	}
	if closeActions[pick(closeActions, a.cfg.OnClose)].value == "quit" {
		return a.readyToQuit()
	}
	if a.syncer != nil {
		a.syncer.Flush()
	}
	run(a.shell.hide)
	return false
}
