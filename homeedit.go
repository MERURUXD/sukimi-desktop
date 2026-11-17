package main

import (
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
)

func (a *app) homeLayout() home.Layout { return home.Normalize(a.cfg.Home, homeDefaults()) }

func (a *app) setHomeLayout(l home.Layout) {
	a.cfg.Home = l
	a.saveConfig()
}

// 收起周托盘，防止其遮挡卡片上的编辑控件。
func (p *homePage) toggleHomeEdit() {
	p.editing, p.adding = !p.editing, false
	p.week.closeTray()
}

// 卡片换位、改宽时滑到新位置；减少动画时 AnimateTo 直接到位。
var homeSlide = webSpring(420*time.Millisecond, 0.12)

type (
	homeSlideX struct{}
	homeSlideY struct{}
	homeSlideW struct{}
)

func (a *app) homeTitle(c *ui.Context, p *homePage) {
	row := ui.Row(c).Height(ctrlH).Margin(0, 0, homeTitleGap, 0).AlignItems(ui.Center)
	p.ctrlY = row.Bounds().Y
	row.Children(func() { ui.Text(c, "首页").FontSize(fontPage).Bold().SingleLine() })
}

// homeBar 画在窗口拖动条之后才点得到；跟着标题行滚动，右边让出窗口按钮。
func (a *app) homeBar(c *ui.Context) {
	p := a.homePage
	if p == nil || p.ctrlY == 0 {
		return
	}
	t := c.Theme()
	ui.Row(c.Key("homeBar")).Absolute().Top(p.ctrlY).Right(capsRoom).Height(ctrlH).Gap(10).AlignItems(ui.Center).Children(func() {
		if !p.editing {
			glassButton(ui.ButtonBase(c.Key("homeEdit")).Label("编辑首页").Height(ctrlH).Padding(0, 16).Radius(ctrlR), t, false).
				Children(func() { ui.Text(c, "编辑首页").FontSize(fontBody).SingleLine() }).
				OnClick(p.toggleHomeEdit)
			return
		}
		add := glassButton(ui.ButtonBase(c.Key("homeAdd")).Label("添加小组件").Height(ctrlH).Padding(0, 16, 0, 12).Gap(6).Radius(ctrlR), t, false).
			Children(func() {
				ui.Icon(c, iconPlus).Size(14, 14)
				ui.Text(c, "添加小组件").FontSize(fontBody).SingleLine()
			})
		p.addAt = add.Bounds()
		add.OnClick(func() { p.adding = !p.adding })
		ui.ButtonBase(c.Key("homeDone")).Label("完成编辑首页").Height(ctrlH).Padding(0, 18).Radius(ctrlR).Background(t.Accent).
			Children(func() { ui.Text(c, "完成").FontSize(fontBody).FontWeight(600).TextColor(t.AccentText).SingleLine() }).
			OnClick(p.toggleHomeEdit)
	})
	a.homeAddPanel(c, p)
}

// 添加小组件面板：列出移除了的模块，加回的放在最后。
func (a *app) homeAddPanel(c *ui.Context, p *homePage) {
	if !p.editing || !p.adding {
		p.adding = false
		return
	}
	t := c.Theme()
	def := homeDefaults()
	hidden := a.homeLayout().Hidden
	close := func() { p.adding = false }
	ui.Overlay(c, func() {
		dim := ui.RGBA(0, 0, 0, 0.14)
		if t.Dark {
			dim = ui.RGBA(0, 0, 0, 0.32)
		}
		shade := ui.Box(c.Key("homeAddDim")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(dim).OnClick(close)
		top := max(p.addAt.Y+p.addAt.H+8, edge)
		panel := ui.Column(c.Key("homeAddPanel")).Absolute().Top(top).Right(capsRoom).Width(homeAddW).
			Padding(16 - 1).Gap(6).Radius(homeAddR).Label("添加小组件")
		// 窗口矮、移除的模块多时列表滚动，免得下面的按钮伸出窗口点不到
		if winH := shade.LayoutBounds().H; winH > 0 {
			panel.MaxHeight(max(winH-top-edge, 160))
		}
		navGlass(panel).Focus()
		popIn(c, panel.TransformOrigin(1, 0), menuEnterScale, 0, menuExit)
		panel.OnShortcut(0, ui.KeyEscape, close)
		panel.Children(func() {
			ui.Text(c, "添加小组件").FontSize(fontSmall).FontWeight(600).LetterSpacing(1).TextColor(t.TextMuted).Padding(0, 8, 4, 8).Shrink(0)
			if len(hidden) == 0 {
				ui.Text(c, "所有小组件都在首页上了").FontSize(fontBody).TextColor(t.TextMuted).Padding(8)
			}
			ui.Scroll(c.Key("homeAddList")).Shrink(1).MinHeight(0).Children(func() {
				for _, id := range hidden {
					m := homeModuleByID(id)
					ui.Row(c.Key("add:" + id)).Padding(8).Gap(12).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, m.title).FontSize(fontBody).FontWeight(600).SingleLine()
							ui.Text(c, homeEmptyHint[id]).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0)
						})
						ui.ButtonBase(c.Key("add")).Label("添加「"+m.title+"」").Size(28, 28).Radius(14).Center().Shrink(0).Background(t.Text).
							Children(func() { ui.Icon(c, iconPlus).Size(12, 12).TextColor(t.Background) }).
							OnClick(func() { a.setHomeLayout(home.Restore(a.cfg.Home, def, id)) })
					})
				}
			})
			reset := ui.ButtonBase(c.Key("homeReset")).Label("恢复默认排列").Height(32).Padding(0, 8).Radius(8).Margin(4, 0, 0, 0).AlignSelf(ui.Start).Shrink(0).
				Children(func() { ui.Text(c, "恢复默认排列").FontSize(fontBody).TextColor(t.TextMuted).SingleLine() })
			if reset.Hovered() {
				reset.Background(rowHover)
			}
			reset.OnClick(func() { a.setHomeLayout(home.Layout{}); close() })
		})
	})
}

const (
	homeAddW = 360
	homeAddR = 20
)

func (a *app) homeGrid(c *ui.Context, p *homePage, cards []homeCard, h float32) {
	p.shown = p.shown[:0]
	for _, k := range cards {
		p.shown = append(p.shown, k.mod.id)
	}
	ui.Box(c.Key("homeGrid")).Height(h).Children(func() {
		for i, k := range cards {
			a.homeCardView(c, p, k, i, len(cards))
		}
	})
}

func (a *app) homeCardView(c *ui.Context, p *homePage, k homeCard, i, n int) {
	t := c.Theme()
	m := k.mod
	card := ui.Column(c.Key("card:" + m.id)).Absolute().Height(home.CardH).Radius(chromeR).Role(ui.RoleGroup).Label(m.title).Focusable()
	card.Left(card.AnimateTo(homeSlideX{}, k.cell.X, homeSlide)).
		Top(card.AnimateTo(homeSlideY{}, k.cell.Y, homeSlide)).
		Width(card.AnimateTo(homeSlideW{}, k.cell.W, homeSlide))
	if !m.bare {
		card.Padding(homeCardPad).Gap(homeHeadGap).Background(homeCardColor(t))
	}
	if p.week.trayOpen() && (m.id == "week" || m.id == "month") {
		// 浮层伸出卡片压在后面的卡片上：卡片互为兄弟，提层即可
		card.ZIndex(1)
	}
	a.rowMenu(card, "card:"+m.id, "「"+m.title+"」的操作", func() []menuItem { return a.homeCardMenu(p, m, i, n) })
	card.OnShortcut(ui.Ctrl, ui.KeyLeft, func() { a.homeMove(m.id, -1) })
	card.OnShortcut(ui.Ctrl, ui.KeyRight, func() { a.homeMove(m.id, 1) })
	card.Children(func() {
		if !m.bare {
			var right func()
			if k.block.action != nil {
				right = func() { k.block.action(c) }
			}
			sectionHead(c, m.title, k.block.meta, right).MinHeight(ctrlH).Shrink(0)
		}
		ui.Column(c).Grow(1).MinHeight(0).Children(func() { k.block.body(c) })
		if p.editing {
			a.homeEditChrome(c, m)
		}
	})
}

// homeMove 和屏幕上相邻的那张卡换位：编辑模式外空模块不画，按布局顺序挪会跟看不见的空模块对调。
func (a *app) homeMove(id string, d int) {
	shown := a.homePage.shown
	i := slices.Index(shown, id)
	if i < 0 || i+d < 0 || i+d >= len(shown) {
		return
	}
	at := slices.Index(a.homeLayout().Visible(), shown[i+d])
	a.setHomeLayout(home.MoveTo(a.cfg.Home, homeDefaults(), id, at))
}

func (a *app) homeSpan(id string) home.Span { return a.homeLayout().SpanOf(homeDefaults(), id) }

func (a *app) toggleHomeSpan(id string) {
	s := home.Full
	if a.homeSpan(id) == home.Full {
		s = home.Half
	}
	a.setHomeLayout(home.SetSpan(a.cfg.Home, homeDefaults(), id, s))
}

func (a *app) homeCardMenu(p *homePage, m homeModule, i, n int) []menuItem {
	def := homeDefaults()
	size := "改成整宽"
	if a.homeSpan(m.id) == home.Full {
		size = "改成半宽"
	}
	items := []menuItem{{label: size, do: func() { a.toggleHomeSpan(m.id) }}}
	if i > 0 {
		items = append(items, menuItem{label: "往前挪", do: func() { a.homeMove(m.id, -1) }})
	}
	if i < n-1 {
		items = append(items, menuItem{label: "往后挪", do: func() { a.homeMove(m.id, 1) }})
	}
	if !p.editing {
		items = append(items, menuItem{label: "编辑首页", do: p.toggleHomeEdit})
	}
	return append(items, menuItem{separator: true},
		menuItem{label: "从首页移除", danger: true, do: func() { a.setHomeLayout(home.Hide(a.cfg.Home, def, m.id)) }})
}

const (
	homeRemoveD  = 26
	homeRemoveAt = -9
	homeHandleD  = 40
)

// 编辑模式里卡片左上角的移除钮和右下角的改宽把手，都压在卡片内容上。
func (a *app) homeEditChrome(c *ui.Context, m homeModule) {
	t := c.Theme()
	def := homeDefaults()
	rm := ui.ButtonBase(c.Key("homeRemove")).Label("从首页移除「"+m.title+"」").Tooltip("从首页移除").
		Absolute().Left(homeRemoveAt).Top(homeRemoveAt).Size(homeRemoveD, homeRemoveD).Radius(homeRemoveD / 2).Center().ZIndex(2)
	navGlass(rm).Children(func() { ui.Icon(c, iconMinus).Size(12, 12) }).
		OnClick(func() { a.setHomeLayout(home.Hide(a.cfg.Home, def, m.id)) })
	next := "整宽"
	if a.homeSpan(m.id) == home.Full {
		next = "半宽"
	}
	handle := ui.ButtonBase(c.Key("homeResize")).Label("「"+m.title+"」改成"+next).Tooltip("改成"+next).
		Absolute().Right(0).Bottom(0).Size(homeHandleD, homeHandleD).ZIndex(2).
		Children(func() { ui.Icon(c, iconResizeHandle).Size(homeHandleD, homeHandleD).TextColor(t.TextMuted) })
	handle.OnShortcut(0, ui.KeyLeft, func() { a.setHomeLayout(home.SetSpan(a.cfg.Home, def, m.id, home.Half)) })
	handle.OnShortcut(0, ui.KeyRight, func() { a.setHomeLayout(home.SetSpan(a.cfg.Home, def, m.id, home.Full)) })
	handle.OnClick(func() { a.toggleHomeSpan(m.id) })
}

// 每个模块平时什么时候会有东西，编辑模式里空卡片照写。
var homeEmptyHint = map[string]string{
	"continue":  "读到一半的作品会出现在这里",
	"week":      "这七天有新章节或阅读记录时才有",
	"month":     "这个月有更新时才有",
	"stats":     "读完章节后才有",
	"stale":     "读到一半、两周没打开的作品",
	"later":     "加进稍后再看的作品",
	"random":    "书库里还没开始读的作品",
	"downloads": "有没下完的任务时才出现在首页",
}

func homeEmptyBody(m homeModule) func(c *ui.Context) {
	return func(c *ui.Context) {
		t := c.Theme()
		ui.Column(c).Grow(1).Center().Gap(6).Children(func() {
			ui.Text(c, "现在没有内容").FontSize(fontBody).FontWeight(600).SingleLine()
			ui.Text(c, homeEmptyHint[m.id]).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0)
		})
	}
}

var (
	iconMinus = lucide(`<path d="M5 12h14"/>`)
	// 顺着卡片右下圆角的一道弧，40 见方
	iconResizeHandle = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40" fill="none" stroke="currentColor" stroke-width="4.5" stroke-linecap="round"><path d="M33 13 V20 A13 13 0 0 1 20 33 H13"/></svg>`))
)
