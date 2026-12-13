// Package bridge 是验证 Touch Bar 与 MyGo 集成边界的实验模块：界面与触摸在 Swift，状态在 Go。
//
// 生成文件用 go tool mygo generate 更新。
package bridge

import (
	"io"

	"github.com/egoist/mygo"
)

// Event 是 Touch Bar 上发生的事。
type Event struct {
	// Kind 是 button、preview、commit、cancel 或 simulated。
	Kind string
	Page int
	// At 是发出时刻（毫秒），与 Bar.Uptime 同一时钟。
	At float64
}

// State 是系统侧看到的状态。
type State struct {
	// Attached 表示窗口的 touchBar 仍是挂上去的那一套。
	Attached bool
	// Visible 是 NSTouchBar.isVisible。
	Visible bool
	// HostWidth 是承载实验项的 Touch Bar 窗口宽度；0 表示项没有显示。
	HostWidth      float64
	FirstResponder string
	// ResponderBar 表示第一响应者自己也给了一套栏。
	ResponderBar bool
}

// Bar 是挂在 MyGo 窗口上的实验 Touch Bar。
//
//mygo:native
//mygo:mainthread
type Bar interface {
	// Attach 给 win 挂栏，关闭返回值即撤下。onEvent 在主线程收事件。
	Attach(win *mygo.Window, onEvent func(Event)) io.Closer
	// SetPage 推送 Go 侧的当前页。
	SetPage(page int)
	// SetPixels 把 Go 画好的 RGBA 像素铺成整条；传空切回控件。
	SetPixels(pixels []byte, width, height int)
	// Simulate 像触摸回调那样连发 n 个事件，用来量回调往返。
	Simulate(n int)
	// Uptime 是系统启动以来的毫秒数。
	Uptime() float64
	// State 读当前状态。
	State(win *mygo.Window) State
}
