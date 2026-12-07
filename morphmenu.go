package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 开着的菜单按 key 记在 app.menus 里，退场动画放完才删，以便切开另一个菜单时上一个还能缩回。
type choiceMenu struct {
	open   bool
	motion popMotion
	hi     int          // 高亮项在筛出的项里的位置，-1 为无
	seen   bool         // 帧存活标记，按钮未绘制时由 sweepMenus 清理
	items  []menuChoice // 动作菜单点开时定下的项
	width  float32      // 动作菜单点开时按文字量出的宽
	// 搜索框的文字和高亮最后一次按它重置时的值
	query, matched string
	// 指针点开菜单的时刻和落点（相对按钮），键盘点开时为零值。
	pressAt        time.Time
	pressX, pressY float32
}

// 系统默认的连击时限与位移（mygo 的 DefaultDoubleClick 不导出）。
const (
	repeatClickTime = 500 * time.Millisecond
	repeatClickSlop = 5
)

// 面板盖住触发按钮，双击按钮的第二下会落在指针下那一项上。mygo 的连击计数换了元素就归零，
// 这里按开菜单那一下的时刻和落点认连击；认出后顺延时限，接着连点也不算。
func (m *choiceMenu) repeatsOpening(now time.Time, b ui.Element) bool {
	panic(unported("morphmenu.go:choiceMenu.repeatsOpening"))
}

// gap 为真时在项前留白（设计约定不用分隔线）。
type menuChoice struct {
	label  string
	icon   *ui.SVG // 若同菜单任一项有图标，其余项也保留图标占位以对齐文字
	danger bool
	on     bool
	gap    bool
	do     func()
}

const menuGap = 8

func (a *app) choiceMenu(key string, b ui.Element, at s.Anchor, label string, src popSource, items []menuChoice) {
	if m, _ := a.toggleMenu(key, b); m != nil {
		a.menuPanel(m, key, b, at, label, src, popMenuW, items)
	}
}

// actionMenu 让按钮上的动作菜单（右键菜单同款的项）从按钮水滴变形展开。
// items 只在点开时取一次：选中后状态当场改变，缩回途中的文字与图标不跟着翻。
func (a *app) actionMenu(key string, b ui.Element, at s.Anchor, label string, src popSource, items func() []menuItem) {
	m, opened := a.toggleMenu(key, b)
	if m == nil {
		return
	}
	if opened {
		list := items()
		m.items, m.width = menuChoices(list), menuWidth(list)
	}
	a.menuPanel(m, key, b, at, label, src, m.width, m.items)
}

// 分隔项转成下一项前的留白。
func menuChoices(items []menuItem) []menuChoice {
	out := make([]menuChoice, 0, len(items))
	gap := false
	for _, it := range items {
		if it.separator {
			gap = true
			continue
		}
		out = append(out, menuChoice{label: it.label, icon: it.icon, danger: it.danger, gap: gap, do: it.do})
		gap = false
	}
	return out
}

// toggleMenu 处理按钮点击的开合；返回该按钮的菜单（没开着也不在收起时为 nil）和本帧是否刚点开。
func (a *app) toggleMenu(key string, b ui.Element) (m *choiceMenu, opened bool) {
	panic(unported("morphmenu.go:app.toggleMenu"))
}

func (a *app) menuPanel(m *choiceMenu, key string, b ui.Element, at s.Anchor, label string, src popSource, width float32, items []menuChoice) {
	unported("morphmenu.go:app.menuPanel")
}

// 每帧末清理未绘制按钮对应的菜单，防止按钮重新出现时误保留或补播退场动画。
func (a *app) sweepMenus() {
	for k, m := range a.menus {
		if !m.seen {
			delete(a.menus, k)
		}
		m.seen = false
	}
}
