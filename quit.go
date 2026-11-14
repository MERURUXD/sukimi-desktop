package main

import (
	"context"

	"github.com/egoist/mygo"
	"time"
)

// shell 是要碰到系统的操作：窗口显隐、退出程序、开机启动、系统通知。正式运行时接 mygo，测试里换成假的；
// 没接上的（nil）什么都不做。
type shell struct {
	show, hide, quit func()
	visible          func() bool
	focused          func() bool // 窗口在前台、人正看着
	openAtLogin      func() bool
	setOpenAtLogin   func(bool) error
	openDataDir      func() error
	openPath         func(string) error                           // 在资源管理器里打开一个文件夹
	checkUpdate      func(context.Context) (clientUpdate, error)  // nil 时用 checkClientUpdate；测试换成假的
	saveCover        func(mygo.SaveDialogOptions) (string, error) // 存文件对话框，nil 时用 mygo.Dialog.Save
	openFile         func(mygo.OpenDialogOptions) ([]string, error)
	notify           func(id, title, body string)
	// 自绘的窗口按钮用；close 和点系统的关闭一样，会经过 OnClose（缩到托盘或退出）
	minimize, toggleMaximize, close func()
	maximized                       func() bool
}

func run(fn func()) {
	if fn != nil {
		fn()
	}
}

// quitState 是退出的进度：迁移完成后，再等其他待写操作，最多等 quitWait。
type quitState int

const (
	quitRunning  quitState = iota
	quitFlushing           // 等进度写完，写完或超时后再真的退出
	quitDone               // 可以退了，之后的关窗口、退出都放行
)

// quitWait 是退出前最多等进度写多久；测试里调短。
var quitWait = 2 * time.Second

// readyToQuit 在程序要退出时调用，返回假就先不退：进度写完或超时后由 finishQuit 再退一次。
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
	if !a.quitPending() {
		a.quitting = quitDone
		return true
	}
	a.quitting = quitFlushing
	// 窗口先藏起来，看着就像已经退了
	run(a.shell.hide)
	if !a.migrationActive() {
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

// finishQuit：进度写完了或等够了，真的退出（会再经过 readyToQuit，这次放行）。
func (a *app) finishQuit() {
	if a.quitting != quitFlushing || a.migrationActive() {
		return
	}
	a.quitting = quitDone
	run(a.shell.quit)
}

// writesPending：还有进度没写完。换会话后旧的写入作废，不算。
func (a *app) writesPending() bool {
	return a.syncer != nil && a.syncer.Pending()
}

// allowClose 在点窗口关闭时调用：按设置缩到托盘（先把进度写出去），或者退出。
func (a *app) allowClose() bool {
	if a.quitting != quitRunning {
		return a.quitting == quitDone
	}
	if a.cfg.OnClose == "" {
		// 还没问过：先问一次，窗口这次不关
		a.closeAsk = &closeAsk{pick: "tray", open: true}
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
