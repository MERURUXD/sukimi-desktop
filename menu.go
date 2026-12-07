package main

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 自绘在 Overlay 中以套用玻璃材质（mygo 自带 PopoverMenu 无法换材质）。
type popMenu struct {
	key        any // 触发行保持高亮的标识
	x, y       float32
	label      string
	items      []menuItem
	hi         int
	ox, oy     float32 // 缩放动画原点（窗口坐标）
	width      float32
	alignRight bool
}

// separator 仅占位留白，按设计约定不画分隔线。
type menuItem struct {
	label     string
	danger    bool
	separator bool
	icon      *ui.SVG // 若同菜单任一项有图标，其余项也保留图标占位以对齐文字
	do        func()
}

// 清除图标避免无图标菜单多出空白列。
func withoutIcons(items []menuItem) []menuItem {
	for i := range items {
		items[i].icon = nil
	}
	return items
}

// 右键菜单、选项菜单与阅读器换话菜单共用；比例照网页版 .opt 菜单（外 24、内边距 12、项 12）。
// 内边距须与外圆角同量级：内边距太小时外圆角只能跟着缩，菜单就显得局促。
const (
	menuR     = 24
	menuPad   = 12
	menuItemR = menuR - menuPad
	menuItemH = 36
	menuRowX  = 12 // 菜单项左右内边距与图标文字间距
	menuIconW = 15
	menuMaxH  = 360
	popMenuW  = 220
)

func (a *app) openMenuAt(e ui.Element, key any, label string, items []menuItem, byKey bool) {
	unported("menu.go:app.openMenuAt")
}

func (a *app) openMenuBelow(e ui.Element, key any, label string, items []menuItem) {
	b := e.Bounds()
	a.menu = &popMenu{key: key, x: b.X + b.W, y: b.Y + b.H + 4, alignRight: true, label: label, items: items,
		ox: b.X + b.W, oy: b.Y + b.H}
}

func (a *app) rowMenu(e ui.Element, key any, label string, items func() []menuItem) bool {
	panic(unported("menu.go:app.rowMenu"))
}

func (a *app) menuView(w, h float32) {
	unported("menu.go:app.menuView")
}

// menuWidth 取能放下最长一项的宽度，不小于 popMenuW。
func menuWidth(items []menuItem) float32 {
	panic(unported("menu.go:menuWidth"))
}

// 带图标菜单的图标列；icon 为 nil 时只占位；悬停或键盘高亮该项时播放图标动效。
func menuIcon(host ui.Element, icon *ui.SVG, fg style.Color, active bool) {
	unported("menu.go:menuIcon")
}

// 比 t.Danger 柔和，避免在玻璃底上过刺眼。
func dangerText(t *ui.Theme) style.Color {
	if t.Dark {
		return style.Hex("#f0a79c")
	}
	return style.Hex("#9a3a31")
}

// menuSearch 是要滚的菜单顶上的搜索框，菜单一开就聚焦，回车选高亮的项。同层的菜单项圆角一致。
func menuSearch(query *string, submit func()) {
	unported("menu.go:menuSearch")
}

func menuNoMatch(query string) {
	c := ui.Current()
	ui.Text(locales.In(c.Locale()).CommonNoMatch(strings.TrimSpace(query))).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Padding(8, menuRowX))
}

// menuMatches 按 query 筛菜单项，返回命中项的原下标，空 query 时全部。从词首命中的排前面
// （「8」先出 8、80～89，再出 18、28），各档内保持原顺序。
func menuMatches(n int, label func(int) string, query string) []int {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]int, 0, n)
	var later []int
	for i := range n {
		s := strings.ToLower(label(i))
		switch {
		case q == "" || wordPrefix(s, q):
			out = append(out, i)
		case strings.Contains(s, q):
			later = append(later, i)
		}
	}
	return append(out, later...)
}

// wordPrefix 判断 q 是否出现在 s 的词首。词按字符类分：数字连成一词、字母连成一词，
// 汉字与标点各自断开，所以「第12话」里的 12 也算词首。
func wordPrefix(s, q string) bool {
	first, _ := utf8.DecodeRuneInString(q)
	for from := 0; from < len(s); {
		j := strings.Index(s[from:], q)
		if j < 0 {
			return false
		}
		j += from
		if prev, _ := utf8.DecodeLastRuneInString(s[:j]); j == 0 || runeClass(prev) == 2 || runeClass(prev) != runeClass(first) {
			return true
		}
		_, size := utf8.DecodeRuneInString(s[j:])
		from = j + size
	}
	return false
}

func runeClass(r rune) int {
	switch {
	case unicode.IsDigit(r):
		return 0
	case unicode.IsLetter(r) && !unicode.Is(unicode.Han, r):
		return 1
	}
	return 2
}
