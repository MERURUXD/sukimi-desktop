// Package widgetcenter 让主程序请 macOS 桌面小组件重取时间线（WidgetKit 的 WidgetCenter），实现在 swift/。
// 其余平台没有实现，NewCenter 返回 errors.ErrUnsupported。
package widgetcenter

// Center 是系统的小组件中心。
//
//mygo:native
type Center interface {
	// Reload 请 kind 这一种小组件重取时间线；何时重取由系统按额度安排。
	Reload(kind string) error
}
