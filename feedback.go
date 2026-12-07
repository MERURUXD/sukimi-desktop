package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 操作结果的提示分两处：
//   - 某次操作的结果（成功、被挡下、失败）用窗口底部的提示条，say / fail；
//     后台任务晚到的结果也走这里，不挂在某一页上。
//   - 页面自身的数据状态（载入失败、刷新失败仍显示旧数据）留在页面标题下，见 loadstate.go 的 pageProblem。
//
// 失败提示留得久些，鼠标停在上面时计时暂停。窗口藏起来时到的提示留在队里，
// 等窗口再显示才开始计时，藏在托盘时到的结果回来还看得到。
const (
	toastError = "error"
	failLife   = 10 * time.Second
)

// say 提示一次操作的结果，几秒后自动收起。
func (a *app) say(text string) { a.sayFor(text, 0) }

// sayFor 是指定显示多久的 say，0 为默认的几秒。
func (a *app) sayFor(text string, life time.Duration) {
	a.toast(ui.Toast{ID: text, Title: text, Timeout: life})
}

// fail 报告一次操作失败，带关闭钮。
func (a *app) fail(text string) {
	a.toast(ui.Toast{ID: text, Title: text, Type: toastError, Timeout: failLife})
}

// toast 先排队：后台回调没有 Context，下一帧由 toastView 交给窗口。
func (a *app) toast(t ui.Toast) {
	if t.Title != "" {
		a.toasts = append(a.toasts, t)
	}
}

// raiseFloor 登记窗口底部浮条（多选操作条等）离底边的高度，提示条叠在它们上面。
func (a *app) raiseFloor(top float32) {
	a.floor = max(a.floor, top)
}

const toastFade = 200 * time.Millisecond

// toastView 给全应用的提示条换上玻璃胶囊外观，在内容区居中。每帧调用一次，放在各屏的界面之后。
func (a *app) toastView() {
	unported("feedback.go:app.toastView")
}
