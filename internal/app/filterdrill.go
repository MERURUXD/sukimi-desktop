package app

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 书库筛选和图源筛选共用的紧凑面板：选项固定的条件直接铺在一级，选项多、随数据变的条件
// 只占一行、写着当前值，点进去在同一块面板里换成二级菜单，返回时反向退回。
// 两层交接时离开的一层走 Exit（不占位、不接输入，点不到正在离开的行），进来的一层走 Enter，
// 内容区的高度跟着过渡；中途再点，各自从当前位置接着走。

const (
	filterPanelW      float32 = 300
	filterBodyMaxH    float32 = 380
	filterBodyMaxHLow float32 = 320 // 窄或矮的窗口
	filterNarrowW     float32 = 560 // 窗口窄于此按窄窗口算
	filterPanelTop    float32 = 160 // 面板上方的顶栏与下方底栏、留白合计，内容区不高过窗口减去它
	filterCapH        float32 = 28  // 小标题与说明行
	filterGapH        float32 = 8
	filterHeadH       float32 = 44 // 二级的返回标题行

	filterDrillIn  float32 = 40 // 进来的一层从这么远滑入（进入时在右，退回时在左取 filterDrillOut）
	filterDrillOut float32 = 28
)

var (
	filterDrillMotion = ui.Animation{Duration: kitSpringFluid.Duration, Ease: kitEaseOut}
	// 离开的一层淡得比滑得快：滑到一半已看不见，不和进来的一层叠成两层字。
	filterDrillExit   = 110 * time.Millisecond
	filterDrillReduce = ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.Linear, NonMotion: true}
	// 单选点完停一下让勾出来再自动回一级。
	filterAutoBack = 170 * time.Millisecond
)

// filterLevel 是点进去的一层。
type filterLevel struct {
	key   string // 进入它的那一行，退回后焦点回到这一行
	title string
	dirty func() bool // 这一组有改动时标题行右边给「清除」；nil 表示不给
	clear func()
	body  func()
}

// filterDrill 记着面板当前点进了哪几层。每次打开面板新建一个，从一级开始。
type filterDrill struct {
	stack   []filterLevel
	dir     float32 // 1 进入，-1 退回：决定离开的一层往哪边走、进来的一层从哪边来
	depth   *ui.Signal[int]
	refocus string // 退回后要接回焦点的行
	cancel  func() // 等着的自动退回
}

func newFilterDrill() *filterDrill {
	return &filterDrill{depth: ui.NewSignal(0)}
}

func (d *filterDrill) stopAutoBack() {
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
}

func (d *filterDrill) push(l filterLevel) {
	d.stopAutoBack()
	d.dir, d.refocus = 1, ""
	d.stack = append(d.stack, l)
	d.depth.Set(len(d.stack))
}

func (d *filterDrill) pop() {
	d.stopAutoBack()
	if len(d.stack) == 0 {
		return
	}
	d.dir, d.refocus = -1, d.stack[len(d.stack)-1].key
	d.stack = d.stack[:len(d.stack)-1]
	d.depth.Set(len(d.stack))
}

// reset 不带动画地回到一级。
func (d *filterDrill) reset() {
	d.stopAutoBack()
	if len(d.stack) == 0 {
		return
	}
	d.stack, d.refocus = nil, ""
	d.depth.Set(0)
}

// popSoon 在单选点完后稍停再退回；这期间又点了别处（进出了别的层）就作罢。
func (d *filterDrill) popSoon() {
	d.stopAutoBack()
	n := len(d.stack)
	d.cancel = ui.Current().After(filterAutoBack, act(func() {
		d.cancel = nil
		if len(d.stack) == n {
			d.pop()
		}
	}))
}

// filterBodyMaxHeight 是内容区的最高高度，超出的在各层里滚动，标题行和底栏不动。
func filterBodyMaxHeight(win ui.Size) float32 {
	top := filterBodyMaxH
	if win.Width > 0 && win.Width < filterNarrowW {
		top = filterBodyMaxHLow
	}
	if win.Height > 0 {
		top = min(top, max(win.Height-filterPanelTop, 3*menuItemH))
	}
	return top
}

// filterPanelWidth 在窄窗口里收到窗口宽减去两边留白。
func filterPanelWidth(win ui.Size) float32 {
	if win.Width > 0 {
		return min(filterPanelW, max(win.Width-24, 200))
	}
	return filterPanelW
}

// filterPanelBox 给 popMorph 的面板定宽，随窗口缩放跟着变。
func filterPanelBox(p ui.Element, label string) {
	win := ui.Current().Size()
	p.Label(label).Style(style.Width(func() float32 { return filterPanelWidth(win.Get()) }))
}

// view 画内容区：当前一层，连同正在离开的一层。root 是一级的内容。
func (d *filterDrill) view(root func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	win := c.Size()
	reduce := kitPrefs().ReduceMotion
	layerMotion := ui.Transition{Animation: filterDrillMotion, Pose: true, Opacity: true, ExitDuration: filterDrillExit}
	if reduce {
		layerMotion = ui.Transition{Animation: filterDrillReduce, Opacity: true}
	}
	box := ui.Column().Key("filter-drill").Style(
		style.Shrink(1), style.MinHeight(0), style.Overflow(style.Clip),
		style.MaxHeight(func() float32 { return filterBodyMaxHeight(win.Get()) }),
		ui.Animate(&ui.Transition{Animation: filterDrillMotion, Height: true}),
	)
	// 离开时才知道往哪边走：进入时一级往左让，退回时二级往右退。
	box.ChildExit(style.Dynamic(func() style.Attr {
		if reduce {
			return style.Opacity(0)
		}
		x := -filterDrillOut
		if d.dir < 0 {
			x = filterDrillIn
		}
		return style.Of(style.Opacity(0), style.X(x))
	}))
	box.Children(func() {
		ui.DynamicOn(d.depth.Get, func(n int) {
			from := filterDrillIn
			if d.dir < 0 {
				from = -filterDrillOut
			}
			enter := style.Enter(style.Opacity(0), style.X(from))
			if reduce {
				enter = style.Enter(style.Opacity(0))
			}
			layer := ui.Column().Key(n).Style(
				style.Shrink(1), style.MinHeight(0),
				enter, style.Exit(style.Opacity(0)), ui.Animate(&layerMotion),
			)
			layer.Children(func() {
				if n == 0 {
					filterScroll(root)
					return
				}
				lv := d.stack[n-1]
				parent := ""
				if n > 1 {
					parent = d.stack[n-2].title
				}
				// 浮层快捷键排在面板自己的 Esc 后面登记，先拿到键：在二级按 Esc 或 ← 退一层，在一级按 Esc 关面板。
				// 输入框拿着焦点时先收到 ←，照常移光标。
				layer.OverlayShortcut(0, ui.KeyEscape, act(d.pop))
				layer.OverlayShortcut(0, ui.KeyLeft, act(d.pop))
				filterLevelHead(m, lv, parent, act(d.pop))
				filterScroll(lv.body)
			})
		})
	})
}

func filterScroll(body func()) {
	ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Padding(8)).Children(body)
	})
}

// filterLevelHead 是二级顶上的一行：返回、标题，这一组改过时右边给「清除」，只清这一组。
func filterLevelHead(m locales.Messages, lv filterLevel, parent string, back func()) {
	ui.Row().Style(style.Height(filterHeadH), style.NoShrink(true), style.Padding(8, 10, 0, 8), style.Gap(2), style.Align(style.Center)).Children(func() {
		label := m.FilterBackTo(parent)
		if parent == "" {
			label = m.FilterBack()
		}
		kitIconButton(label, iconBack, kitButtonOpts{Variant: btnGhost, Size: sizeSM}).Key("back").AutoFocus(ui.FocusOptions{PreventScroll: true}).OnClick(back)
		ui.Text(lv.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		if lv.dirty != nil {
			ui.Show(live(lv.dirty), func() {
				kitButton(m.CommonClear(), kitButtonOpts{Variant: btnGhost, Size: sizeSM, Label: m.FilterClearGroup(lv.title)}).Key("clear").OnClick(act(lv.clear))
			})
		}
	})
}

// filterCaption 是一级里一组控件上的小标题，也用作说明行。
func filterCaption(text string) ui.Element {
	return glassText(text).Style(style.Height(filterCapH), style.Padding(0, menuRowX), style.FontSize(fontSmall),
		style.TextColor(func() style.Color { return kitTokens().InkSecondary }), style.SingleLine(true), style.Align(style.Center))
}

func filterGap() { ui.Box().Style(style.Height(filterGapH), style.NoShrink(true)) }

// filterInset 包住分段控件、输入框和胶囊组，和行的文字左边对齐。
func filterInset(body func()) {
	ui.Column().Style(style.Padding(4, 4, filterGapH-4), style.Gap(6)).Children(body)
}

// filterRowBase 是菜单项同款的 36 高行，悬停淡底。
func filterRowBase(key any, label func() string) (ui.Element, *ui.Signal[bool]) {
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Style(
		style.Height(menuItemH), style.Padding(0, menuRowX), style.Gap(10), style.Radius(menuItemR),
		style.Align(style.Center), style.NoShrink(true), ui.Animate(&kitColorTransition),
		style.Background(func() style.Color {
			if hov.Get() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	b.OnHover(hov.Set)
	return b, hov
}

// filterNavRow 是点进二级的一行：左边名字，右边当前值，最右小箭头。改过的值墨色加粗，没改的灰色。
// value 返回要显示的值和它是否改过。Enter 或 → 打开。
func (d *filterDrill) navRow(key, name string, read func() (string, bool), lv func() filterLevel) {
	m := locales.In(ui.Current().Locale())
	value := func() (string, bool) { epoch.Get(); return read() }
	open := act(func() {
		l := lv()
		l.key = key
		d.push(l)
	})
	b, hov := filterRowBase("nav"+key, func() string {
		v, _ := value()
		return m.FilterOpenRow(name, v)
	})
	b.OnClick(open)
	b.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyRight && k.Mods == 0 {
			open()
			return true
		}
		return false
	})
	if d.refocus == key {
		d.refocus = ""
		b.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	b.Children(func() {
		ui.Text(name).Style(style.FontSize(fontBody), style.SingleLine(true), style.NoShrink(true))
		ui.Text(func() string { v, _ := value(); return v }).Style(
			style.FontSize(fontBody), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0), style.TextAlign(style.End),
			style.FontWeight(func() style.Weight {
				if _, on := value(); on {
					return 600
				}
				return 400
			}),
			style.TextColor(func() style.Color {
				if _, on := value(); on {
					return style.Palette.Text
				}
				return style.Palette.TextMuted
			}),
		)
		animIcon(iconChevron, 14, iconAnimOpts{Hovered: hov.Get, Opacity: 0.5})
	})
}

// filterRadioRow 是单选的一行：选中的加粗带勾。
func filterRadioRow(key any, label string, on func() bool, pick func()) ui.Element {
	b, _ := filterRowBase(key, func() string { return label })
	b.Checked(on).OnClick(act(pick))
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0),
			style.FontWeight(func() style.Weight {
				if on() {
					return 600
				}
				return 400
			}))
		ui.Show(on, func() {
			ui.Icon(iconCheck).Style(style.Width(13), style.Height(13), style.NoShrink(true))
		})
	})
	return b
}

// filterTriRow 是多选或三态的一行：左边勾选框，选中墨色实底带勾，排除警示色带减号；右边弱化的数量。
func filterTriRow(key any, label, count string, state func() chipState, spoken func() string, cycle func()) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	tk := kitTokens()
	b, _ := filterRowBase(key, spoken)
	b.Checked(func() bool { return state().selected() }).OnClick(act(cycle))
	excluded := func() bool { return state() == chipExcluded }
	b.Children(func() {
		ui.Box().Style(style.Width(16), style.Height(16), style.NoShrink(true), style.Radius(5), style.BorderWidth(1.5),
			style.Align(style.Center), style.Justify(style.Center), ui.Animate(&kitColorTransition),
			style.BorderColor(func() style.Color {
				switch {
				case state().selected():
					return tk.Ink
				case excluded():
					return excludeColor(t)
				}
				return style.Palette.TextMuted
			}),
			style.Background(func() style.Color {
				switch {
				case state().selected():
					return tk.Ink
				case excluded():
					return excludeColor(t)
				}
				return style.Transparent
			}),
		).Children(func() {
			ui.DynamicOn(state, func(st chipState) {
				switch {
				case st.selected():
					ui.Icon(iconCheck).Style(style.Width(11), style.Height(11), style.TextColor(tk.Canvas))
				case st == chipExcluded:
					ui.Icon(iconMinus).Style(style.Width(11), style.Height(11), style.TextColor(tk.Canvas))
				}
			})
		})
		ui.Text(label).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0),
			style.TextColor(func() style.Color {
				if excluded() {
					return excludeColor(t)
				}
				return style.Palette.Text
			}))
		if count != "" {
			ui.Text(count).Style(style.FontSize(fontSmall), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true),
				style.TextColor(func() style.Color { return kitTokens().InkSecondary }))
		}
	})
	return b
}

// filterHint 是二级底下的弱化说明。
func filterHint(text string) {
	filterCaption(text).Style(style.Wrap(true), style.SingleLine(false), style.Height(style.Auto), style.MinHeight(filterCapH))
}

// filterSearch 是二级顶上的查找框；选项超过 tagFold 个才给。
func filterSearch(query *string, label string) {
	ui.Column().Style(style.Padding(4, 4, 4)).Children(func() {
		kitTextInput(query, kitInputOpts{Search: true, Size: sizeSM, Label: label, Placeholder: label})
	})
}
