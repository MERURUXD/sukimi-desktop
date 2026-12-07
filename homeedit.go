package main

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) homeLayout() home.Layout { return home.Normalize(a.cfg.Home, homeDefaults()) }

func (a *app) setHomeLayout(l home.Layout) {
	a.cfg.Home = l
	a.saveConfig()
}

// 收起周托盘，防止其遮挡卡片上的编辑控件。
func (p *homePage) toggleHomeEdit() {
	p.editing, p.adding, p.sheet = !p.editing, false, ""
	p.week.closeTray()
}

func (p *homePage) startHomeEdit() {
	if !p.editing {
		p.toggleHomeEdit()
	}
}

// 卡片换位、改宽时滑到新位置；减少动画时 AnimateTo 直接到位。
var homeSlide = webSpring(420*time.Millisecond, 0.12)

type (
	homeSlideX struct{}
	homeSlideY struct{}
	homeSlideW struct{}
)

func (a *app) homeTitle(p *homePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	row := ui.Row().Style(style.Height(ctrlH), style.Margin(0, 0, homeTitleGap, 0), style.Align(style.Center))
	p.ctrlY = row.Bounds().Y
	row.Children(func() {
		ui.Text(m.HomeHome()).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
	})
}

// homeBar 画在窗口拖动条之后才点得到；跟着标题行滚动，右边让出窗口按钮。
func (a *app) homeBar() {
	c := ui.Current()
	p := a.homePage
	if p == nil || p.ctrlY == 0 {
		return
	}
	t := c.Theme()
	m := locales.In(c.Locale())
	// TODO(mygo 1.0): .Top(p.ctrlY) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Key("homeBar").Style(style.Position(style.Absolute), style.Top(p.ctrlY), style.Right(capsRoom()), style.Height(ctrlH), style.Gap(10), style.Align(style.Center)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !p.editing {
			glassButton(ui.ButtonBase().Key("homeEdit").Label(m.HomeEdit()).Style(style.Height(ctrlH), style.Padding(0, 16), style.Radius(ctrlR)), t, false).
				Children(func() { ui.Text(m.HomeEdit()).Style(style.FontSize(fontBody), style.SingleLine(true)) }).
				OnClick(p.toggleHomeEdit)
			return
		}
		add := glassButton(ui.ButtonBase().Key("homeAdd").Label(m.HomeAddWidget()).Style(style.Height(ctrlH), style.Padding(0, 16, 0, 12), style.Gap(6), style.Radius(ctrlR)), t, false).
			Children(func() {
				ui.Icon(iconPlus).Size(14, 14)
				ui.Text(m.HomeAddWidget()).Style(style.FontSize(fontBody), style.SingleLine(true))
			})
		p.addAt = add.Bounds()
		add.OnClick(func() { p.adding = !p.adding })
		solidFace(ui.ButtonBase().Key("homeDone").Label(m.HomeFinishEditing()).Style(style.Height(ctrlH), style.Padding(0, 18), style.Radius(ctrlR)), style.Palette.Accent, ctrlR).
			Children(func() {
				ui.Text(m.CommonDone()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText), style.SingleLine(true))
			}).
			OnClick(p.toggleHomeEdit)
	})
	a.homeAddPanel(p)
	a.homeSheet(p)
}

// 添加小组件面板：列出移除了的模块，加回的放在最后。
func (a *app) homeAddPanel(p *homePage) {
	c := ui.Current()
	if !p.editing || !p.adding {
		p.adding = false
		return
	}
	t := c.Theme()
	m := locales.In(c.Locale())
	def := homeDefaults()
	hidden := a.homeLayout().Hidden
	close := func() { p.adding = false }
	ui.Overlay(func() {
		dim := style.RGBA(0, 0, 0, 0.14)
		if t.Dark {
			dim = style.RGBA(0, 0, 0, 0.32)
		}
		shade := ui.Box().Key("homeAddDim").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Background(dim)).OnClick(close)
		top := max(p.addAt.Y+p.addAt.H+8, edge)
		// TODO(mygo 1.0): .Top(top) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		panel := ui.Column().Key("homeAddPanel").Style(style.Position(style.Absolute), style.Top(top), style.Right(capsRoom()), style.Width(homeAddW), style.Padding(menuPad-1), style.Gap(6), style.Radius(menuR)).Label(m.HomeAddWidget())
		// 窗口矮、移除的模块多时列表滚动，免得下面的按钮伸出窗口点不到
		if winH := shade.LayoutBounds().H; winH > 0 {
			// TODO(mygo 1.0): .MaxHeight is an attribute now: put s.MaxHeight(…) in the element's Style, given a signal or a function of the state
			panel.MaxHeight(max(winH-top-edge, 160))
		}
		// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
		navGlass(panel).Focus()
		// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
		popIn(panel.TransformOrigin(1, 0), menuEnterScale, 0, menuExit)
		panel.OnShortcut(0, ui.KeyEscape, close)
		panel.Children(func() {
			// TODO(mygo 1.0): .TextColor(kitTokens().InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.HomeAddWidget()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.LetterSpacing(1), style.TextColor(kitTokens().InkSecondary), style.Padding(0, 8, 4, 8), style.NoShrink(true))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(hidden) == 0 {
				ui.Text(m.HomeAllWidgetsAdded()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Padding(8))
			}
			ui.ScrollView().Key("homeAddList").Style(style.Shrink(1), style.MinHeight(0)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, id := range hidden {
					module := homeModuleByID(id)
					title := homeModuleTitle(m, id)
					ui.Row().Key("add:"+id).Style(style.Padding(8), style.Gap(12), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text(title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
							// TODO(mygo 1.0): .TextColor(kitTokens().InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(homeEmptyHintText(m, module.id)).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary), style.SingleLine(true), style.MinWidth(0))
						})
						solidFace(ui.ButtonBase().Key("add").Label(m.HomeAddWidgetTitle(title)).Size(28, 28).Style(style.Radius(14), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)), style.Palette.Text, 14).
							Children(func() { ui.Icon(iconPlus).Size(12, 12).Style(style.TextColor(style.Palette.Background)) }).
							OnClick(func() { a.setHomeLayout(home.Restore(a.cfg.Home, def, id)) })
					})
				}
			})
			reset := ui.ButtonBase().Key("homeReset").Label(m.HomeResetLayout()).Style(style.Height(32), style.Padding(0, 8), style.Radius(menuItemR), style.Margin(4, 0, 0, 0), style.AlignSelf(style.Start), style.NoShrink(true)).
				Children(func() {
					ui.Text(m.HomeResetLayout()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				})
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if reset.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				reset.Background(rowHover)
			}
			reset.OnClick(func() { a.setHomeLayout(home.Layout{}); close() })
		})
	})
}

const homeAddW = 360 // 圆角、内边距与菜单同一组常量

// 拖动的手感照设计稿：移动超过 homeSlop 才算拖，平时长按 homeHoldFor 拎起。
const (
	homeSlop      = 5
	homeHoldFor   = 450 * time.Millisecond
	homeBeat      = 150 * time.Millisecond // 抖动每半拍
	homeJiggle    = 0.6                    // 抖动的位移，约等于设计稿 ±0.3° 时半宽卡片边缘的摆幅
	homeLiftScale = 1.03
	homeLiftFade  = 0.06
)

var (
	homeLift     = webSpring(200*time.Millisecond, 0.12)
	homeSlotMove = webSpring(300*time.Millisecond, 0.12)
	homeWobble   = ui.Animation{Duration: homeBeat, Ease: ui.EaseInOut}
)

type homeSlideH struct{}

type homeGesture int

const (
	homeIdle   homeGesture = iota
	homeArmed              // 按住了卡片：平时等长按，编辑模式里等移动过 homeSlop
	homeLifted             // 拎着卡片跟手
	homeSpent              // 这次按压作废了（没按够就移动、Esc 放回），等松手
	homeSizing             // 拖右下角把手改宽
)

// homeDrag 是一次按在卡片或把手上的操作，坐标都在网格里。
type homeDrag struct {
	gesture    homeGesture
	id         string
	since      time.Time
	x0, y0     float32 // 按下处
	px, py     float32 // 指针现在
	offX, offY float32 // 按下处离卡片左上角
	w0         float32 // 改宽前的宽度
	moved      bool    // 把手拖动过：松手按吸到的那档改宽，不算单击
	at         int     // 拎着时的落点，见 home.DropAt
	front      string  // 最后放下的那张，落位途中仍压在别的上面
}

func (d *homeDrag) width(full float32) float32 {
	return min(max(d.w0+d.px-d.x0, home.HalfW(full)), full)
}

// end 结束这次按压，只留下 front。
func (d *homeDrag) end() { *d = homeDrag{front: d.front} }

func (a *app) homeGrid(p *homePage, cards []homeCard, h float32) {
	c := ui.Current()
	t := c.Theme()
	grid := ui.Box().Key("homeGrid")
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	d := ui.Local(grid, "drag", func() homeDrag { return homeDrag{} })
	full := grid.LayoutBounds().W
	if d.gesture == homeSizing && !p.editing {
		// 改宽只在编辑模式里收尾（homeEditChrome）；途中 Esc 等退出了编辑就作废，免得松手后还跟着指针改宽
		// TODO(mygo 1.0): .end is not in 1.0: see docs/ui/migration.md
		d.end()
	}
	if d.gesture != homeIdle {
		// 只在按着时读：读了指针，指针每动一下都要重建视图
		// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
		d.px, d.py, _ = grid.PointerPosition()
	}
	p.shown = p.shown[:0]
	for _, k := range cards {
		p.shown = append(p.shown, k.mod.id)
	}
	cards, h = a.homeLive(d, cards, h, full)
	// 抖动按固定节拍换向，只在换向时重建视图，两拍之间的过渡只重画。
	// 设计稿是旋转 ±0.3°，但旋转会带着封面的圆角裁剪一起转，D3D11 上每帧在 CPU 上重生成遮罩
	// （1280×2000 全部卡片露出时整帧 2.1 → 10.0 ms），所以改成斜向小幅位移。
	var jiggle float32
	if p.editing && !c.Preferences().ReduceMotion {
		beat := c.Now().UnixNano() / int64(homeBeat)
		jiggle = homeJiggle
		if beat%2 == 1 {
			jiggle = -homeJiggle
		}
		// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
		c.After(time.Duration((beat+1)*int64(homeBeat) - c.Now().UnixNano()))
	}
	// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
	grid.Height(grid.AnimateTo(homeSlideH{}, h, homeSlide)).Children(func() {
		for _, k := range cards {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.gesture == homeLifted && k.mod.id == d.id {
				// TODO(mygo 1.0): .Background(homeSlotColor(t)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				slot := ui.Box().Key("homeSlot").Style(style.Position(style.Absolute), style.Height(home.CardH), style.Radius(chromeR), style.Background(homeSlotColor(t)))
				// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
				slot.Left(slot.AnimateTo(homeSlideX{}, k.cell.X, homeSlotMove)).
					Top(slot.AnimateTo(homeSlideY{}, k.cell.Y, homeSlotMove)).
					Width(slot.AnimateTo(homeSlideW{}, k.cell.W, homeSlotMove))
			}
		}
		for i, k := range cards {
			// 相邻卡片反相
			j := jiggle
			if i%2 == 1 {
				j = -jiggle
			}
			a.homeCardView(p, d, grid, k, i, len(cards), full, j)
		}
	})
}

func homeSlotColor(t *ui.Theme) style.Color {
	if t.Dark {
		return style.RGBA(255, 255, 255, 0.06)
	}
	return style.RGBA(0, 0, 0, 0.05)
}

// homeLive 按拖动中的样子重排：拎着时按落点排，改宽时按松手会吸到的那档排。
func (a *app) homeLive(d *homeDrag, cards []homeCard, h, full float32) ([]homeCard, float32) {
	if d.gesture != homeLifted && d.gesture != homeSizing {
		return cards, h
	}
	ids := make([]string, len(cards))
	byID := map[string]homeCard{}
	for i, k := range cards {
		ids[i] = k.mod.id
		byID[k.mod.id] = k
	}
	me, ok := byID[d.id]
	if !ok {
		d.end()
		return cards, h
	}
	l, def := a.homeLayout(), homeDefaults()
	span := func(id string) home.Span { return l.SpanOf(def, id) }
	if d.gesture == homeLifted {
		d.at = home.DropAt(ids, d.id, span, full, d.px-d.offX+me.cell.W/2, d.py-d.offY+home.CardH/2)
		ids = slices.Insert(slices.DeleteFunc(ids, func(id string) bool { return id == d.id }), d.at, d.id)
	} else {
		snap := home.SnapSpan(d.width(full), full, span(d.id))
		span = func(id string) home.Span {
			if id == d.id {
				return snap
			}
			return l.SpanOf(def, id)
		}
	}
	cells, h := home.Place(ids, span, full)
	out := make([]homeCard, len(cells))
	for i, cell := range cells {
		k := byID[cell.ID]
		k.cell = cell
		out[i] = k
	}
	return out, h
}

// homeBlockAt 按改宽时跟手的宽度重排卡片内容。
func (a *app) homeBlockAt(p *homePage, k homeCard, w float32) homeBlock {
	if k.empty {
		return k.block
	}
	if !k.mod.bare {
		w -= 2 * homeCardPad
	}
	if b, ok := k.mod.block(a, p, max(w, 0)); ok {
		return b
	}
	return k.block
}

func (a *app) homeCardView(p *homePage, d *homeDrag, grid ui.Element, k homeCard, i, n int, full, jiggle float32) {
	c := ui.Current()
	t := c.Theme()
	msgs := locales.In(c.Locale())
	m := k.mod
	mine := d.id == m.id
	lifted := mine && d.gesture == homeLifted
	sizing := mine && d.gesture == homeSizing
	w0 := k.cell.W
	if sizing {
		k.cell.W = d.width(full)
		k.block = a.homeBlockAt(p, k, k.cell.W)
	}
	card := ui.Column().Key("card:"+m.id).Style(style.Position(style.Absolute), style.Height(home.CardH), style.Radius(chromeR)).Role(ui.RoleGroup).Label(homeModuleTitle(msgs, m.id)).Focusable()
	var x, y, w float32
	if lifted {
		// 跟手不带过渡；Jump 记着速度，松手后弹簧顺着这股劲落进占位
		// TODO(mygo 1.0): animations keyed on an element are gone: Jump, Velocity and Settled are methods of the *ui.Animated made once (see docs/ui/migration.md#animation)
		x, y = card.Jump(homeSlideX{}, d.px-d.offX), card.Jump(homeSlideY{}, d.py-d.offY)
	} else {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		x, y = card.AnimateTo(homeSlideX{}, k.cell.X, homeSlide), card.AnimateTo(homeSlideY{}, k.cell.Y, homeSlide)
	}
	if sizing {
		w = card.Jump(homeSlideW{}, k.cell.W)
	} else {
		w = card.AnimateTo(homeSlideW{}, k.cell.W, homeSlide)
	}
	// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
	card.Left(x).Top(y).Width(w)
	a.homeHold(p, d, grid, card, m.id, x, y)
	pose, motion := style.Transform{}, homeWobble
	switch {
	case lifted:
		// TODO(mygo 1.0): style.Transform has no Fade: fade with s.Opacity(1 - fade) (Fade homeLiftFade was left out)
		pose, motion = style.Transform{Scale: homeLiftScale}, homeLift
	case !sizing:
		pose.X, pose.Y = jiggle, -jiggle
	}
	// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
	card.AnimatePose(pose, motion)
	homeCardFrame(card, m, t)
	switch {
	case lifted:
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .ZIndex is an attribute now: put s.ZIndex(…) in the element's Style, given a signal or a function of the state
		card.ZIndex(3).Cursor(style.CursorGrabbing)
	case sizing || p.editing && d.front == m.id:
		// TODO(mygo 1.0): .ZIndex is an attribute now: put s.ZIndex(…) in the element's Style, given a signal or a function of the state
		card.ZIndex(2)
	case p.week.raises(m.id):
		// 浮层伸出卡片压在后面的卡片上：卡片互为兄弟，提层即可
		// TODO(mygo 1.0): .ZIndex is an attribute now: put s.ZIndex(…) in the element's Style, given a signal or a function of the state
		card.ZIndex(1)
	}
	if p.editing && !lifted {
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		card.Cursor(style.CursorGrab)
	}
	a.rowMenu(card, "card:"+m.id, msgs.HomeModuleActionsQuoted(homeModuleTitle(msgs, m.id)), func() []menuItem { return a.homeCardMenu(p, m, i, n) })
	card.OnShortcut(moveMods(), ui.KeyLeft, func() { a.homeMove(m.id, -1) })
	card.OnShortcut(moveMods(), ui.KeyRight, func() { a.homeMove(m.id, 1) })
	card.Children(func() {
		// 编辑模式里内容不接指针，按在卡片哪里都是拖卡片
		homeCardFace(m, k.block, p.editing)
		if p.editing && !lifted {
			a.homeEditChrome(d, grid, m, w0, full)
		}
	})
}

// homeCardFrame 给卡片套实底和内边距；bare 的卡片（继续阅读）自己画底。
func homeCardFrame(card ui.Element, m homeModule, t *ui.Theme) {
	if !m.bare {
		card.Padding(homeCardPad).Gap(homeHeadGap).Background(homeCardColor(t))
	}
}

// homeCardFace 是卡片里的标题行和正文；inert 时内容不接指针。
func homeCardFace(m homeModule, b homeBlock, inert bool) {
	c := ui.Current()
	if !m.bare {
		msgs := locales.In(c.Locale())
		var right func()
		if b.action != nil {
			right = func() { b.action() }
		}
		sectionHead(homeModuleTitle(msgs, m.id), b.meta, right).Style(style.MinHeight(ctrlH), style.NoShrink(true)).IgnoreInput(inert)
	}
	ui.Column().Style(style.Grow(1), style.MinHeight(0)).IgnoreInput(inert).Children(func() { b.body() })
}

// homeHold 跟着卡片上的按压走：平时长按拎起并进编辑，编辑模式里拖过 homeSlop 拎起；
// 松手按落点换位，系统收走按压或按 Esc 就放回原位。平时按在卡片里的按钮、封面上的按压
// 归它们自己，不算在卡片上。x、y 是卡片这一帧在网格里的位置。
func (a *app) homeHold(p *homePage, d *homeDrag, grid, card ui.Element, id string, x, y float32) {
	c := ui.Current()
	b, held := card.PressedButton()
	held = held && b == 0
	card.Dragged() // 按着时指针一动就出帧
	if d.gesture == homeIdle {
		if held {
			gx, gy, _ := grid.PointerPosition()
			*d = homeDrag{gesture: homeArmed, id: id, since: c.Now(), x0: gx, y0: gy, px: gx, py: gy, offX: gx - x, offY: gy - y, front: d.front}
			if !p.editing {
				// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
				c.After(homeHoldFor)
			}
		}
		return
	}
	if d.id != id || d.gesture == homeSizing {
		return
	}
	if !held {
		if d.gesture == homeLifted && !card.PressCanceled() {
			a.setHomeLayout(home.MoveTo(a.cfg.Home, homeDefaults(), id, d.at))
		}
		// 编辑模式里点一下（没拖）有样式可选的卡片，打开编辑小组件面板
		if d.gesture == homeArmed && p.editing && !card.PressCanceled() && len(homeModuleByID(id).styles) > 1 {
			p.openSheet(id)
		}
		if d.gesture == homeLifted || d.gesture == homeSpent {
			d.front = id
		}
		d.end()
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		c.Invalidate()
		return
	}
	switch d.gesture {
	case homeArmed:
		far := math.Hypot(float64(d.px-d.x0), float64(d.py-d.y0)) > homeSlop
		long := c.Now().Sub(d.since)
		switch {
		case p.editing && far:
			d.gesture = homeLifted
			c.Invalidate()
		case p.editing:
		case far:
			d.gesture = homeSpent // 没按够就移动是普通操作，不拎
		case long >= homeHoldFor:
			p.startHomeEdit()
			d.gesture = homeLifted
			c.Invalidate()
		default:
			// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
			c.After(homeHoldFor - long)
		}
	case homeLifted:
		card.OnShortcut(0, ui.KeyEscape, func() { d.gesture = homeSpent })
	}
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

// homeStyleOf 是模块 id 现在的样式 id；存的不在它的样式表 styles 里（旧版本或手改的配置）时按默认。
func (a *app) homeStyleOf(id string, styles []homeStyle) string {
	s := a.cfg.Home.Style[id] // 不走 homeLayout：它按模块表归一，模块表又引用到这里，成了初始化环
	if slices.ContainsFunc(styles, func(x homeStyle) bool { return x.id == s }) {
		return s
	}
	return ""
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
	msgs := a.messages()
	def := homeDefaults()
	size := msgs.HomeMakeFull()
	if a.homeSpan(m.id) == home.Full {
		size = msgs.HomeMakeHalf()
	}
	var items []menuItem
	if len(m.styles) > 1 {
		items = append(items, menuItem{label: msgs.HomeEditWidget(), do: func() { p.openSheet(m.id) }})
	}
	items = append(items, menuItem{label: size, do: func() { a.toggleHomeSpan(m.id) }})
	if i > 0 {
		items = append(items, menuItem{label: msgs.HomeMoveEarlier(), do: func() { a.homeMove(m.id, -1) }})
	}
	if i < n-1 {
		items = append(items, menuItem{label: msgs.HomeMoveLater(), do: func() { a.homeMove(m.id, 1) }})
	}
	if !p.editing {
		items = append(items, menuItem{label: msgs.HomeEdit(), do: p.toggleHomeEdit})
	}
	return append(items, menuItem{separator: true},
		menuItem{label: msgs.HomeRemoveFromHome(), danger: true, do: func() { a.setHomeLayout(home.Hide(a.cfg.Home, def, m.id)) }})
}

const (
	homeRemoveD  = 26
	homeRemoveAt = -9
	homeHandleD  = 40
)

// 编辑模式里卡片左上角的移除钮和右下角的改宽把手，都压在卡片内容上。w0 是卡片改宽前的宽度。
func (a *app) homeEditChrome(d *homeDrag, grid ui.Element, m homeModule, w0, full float32) {
	c := ui.Current()
	t := c.Theme()
	msgs := locales.In(c.Locale())
	title := homeModuleTitle(msgs, m.id)
	def := homeDefaults()
	rm := ui.ButtonBase().Key("homeRemove").Label(msgs.HomeRemoveModule(title)).Tooltip(msgs.HomeRemoveFromHome()).
		Style(style.Position(style.Absolute), style.Left(homeRemoveAt), style.Top(homeRemoveAt), style.Radius(homeRemoveD/2), style.Align(style.Center), style.Justify(style.Center), style.ZIndex(2)).Size(homeRemoveD, homeRemoveD)
	navGlass(rm).Children(func() { ui.Icon(iconMinus).Size(12, 12) }).
		OnClick(func() { a.setHomeLayout(home.Hide(a.cfg.Home, def, m.id)) })
	span := a.homeSpan(m.id)
	next := msgs.HomeWidthFull()
	if span == home.Full {
		next = msgs.HomeWidthHalf()
	}
	ink, glow := style.RGBA(17, 17, 17, 0.82), style.RGBA(255, 255, 255, 0.9)
	if t.Dark {
		ink, glow = style.RGBA(255, 255, 255, 0.9), style.RGBA(0, 0, 0, 0.5)
	}
	handle := ui.ButtonBase().Key("homeResize").Label(msgs.HomeResizeModule(title, next)).Tooltip(msgs.HomeResizeTooltip(next)).
		Style(style.Position(style.Absolute), style.Right(0), style.Bottom(0), style.ZIndex(2), style.Cursor(style.CursorResizeEW)).Size(homeHandleD, homeHandleD).
		Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, g := range iconResizeGlow {
				ui.Icon(g).Size(homeHandleD, homeHandleD).Style(style.TextColor(glow), style.Position(style.Absolute), style.Left(0), style.Top(0))
			}
			ui.Icon(iconResizeHandle).Size(homeHandleD, homeHandleD).Style(style.TextColor(ink), style.Position(style.Absolute), style.Left(0), style.Top(0))
		})
	// 钉在原地的 Draggable：拖过了就不算单击，单击和拖动由松手时一并定夺
	handle.Draggable(nil, ui.DraggableOptions{Axis: ui.Horizontal, Bounds: &ui.Rect{}, Rigid: true})
	// TODO(mygo 1.0): PressedButton is gone: read Button of .OnPointer's ui.PointerEvent
	b, held := handle.PressedButton()
	held = held && b == 0
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case held && d.gesture == homeIdle:
		gx, gy, _ := grid.PointerPosition()
		*d = homeDrag{gesture: homeSizing, id: m.id, x0: gx, y0: gy, px: gx, py: gy, w0: w0, front: d.front}
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		c.Invalidate()
	case d.gesture != homeSizing || d.id != m.id:
	case held:
		// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
		d.moved = d.moved || handle.Dragging()
		snap := msgs.HomeWidthHalf()
		if home.SnapSpan(d.width(full), full, span) == home.Full {
			snap = msgs.HomeWidthFull()
		}
		// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
		chip := ui.Box().Key("homeSnap").Style(style.Position(style.Absolute), style.Right(homeSnapRight), style.Bottom(homeSnapBottom), style.Height(homeSnapH), style.Padding(0, 10), style.Radius(homeSnapH/2), style.Align(style.Center), style.Justify(style.Center), style.ZIndex(2)).TransformOrigin(1, 0.5).AccessHidden(true)
		navGlass(chip).Children(func() { ui.Text(snap).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true)) })
		popIn(chip, homeSnapFrom, 0, menuExit)
	default:
		if d.moved {
			a.setHomeLayout(home.SetSpan(a.cfg.Home, def, m.id, home.SnapSpan(d.width(full), full, span)))
		}
		d.end()
		c.Invalidate()
	}
	handle.OnShortcut(0, ui.KeyLeft, func() { a.setHomeLayout(home.SetSpan(a.cfg.Home, def, m.id, home.Half)) })
	handle.OnShortcut(0, ui.KeyRight, func() { a.setHomeLayout(home.SetSpan(a.cfg.Home, def, m.id, home.Full)) })
	handle.OnClick(func() { a.toggleHomeSpan(m.id) })
}

// 吸附提示在把手左边
const (
	homeSnapRight  = homeHandleD + 4
	homeSnapBottom = 10
	homeSnapH      = 26
	homeSnapFrom   = 0.8
)

func homeEmptyBody(m homeModule) func(c *ui.Context) {
	return func() {
		c := ui.Current()
		msgs := locales.In(c.Locale())
		ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
			ui.Text(msgs.HomeNoContent()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Text(homeEmptyHintText(msgs, m.id)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
		})
	}
}

var (
	// 顺着卡片右下圆角的一道弧，40 见方
	iconResizeHandle = resizeArc(4.5, 1)
	// 弧外一圈淡光晕，深浅底上都看得清；用加粗的半透明描边叠出来，不用模糊滤镜
	iconResizeGlow = []*ui.SVG{resizeArc(10.5, 0.3), resizeArc(7.5, 0.5)}
)

func resizeArc(width, opacity float64) *ui.SVG {
	return ui.MustParseSVG(fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40" fill="none" stroke="currentColor" stroke-width="%g" stroke-opacity="%g" stroke-linecap="round"><path d="M33 13 V20 A13 13 0 0 1 20 33 H13"/></svg>`, width, opacity))
}
