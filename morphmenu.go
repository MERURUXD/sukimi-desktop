package main

import "github.com/egoist/mygo/ui"

// choiceMenu 是从玻璃按钮里长出来的选项菜单（书库排序、设置里的下拉），变形跟筛选面板同一套 popMorph，
// 照 prism 的 PopupMenu：菜单盖在按钮上、上边对齐，按钮连字带图标缩成水滴沉进去，选了再缩回按钮。
// 开着的记在 app.menus 里，按 key 分；关的动画放完才删，换一个开时上一个还能缩回去。
type choiceMenu struct {
	open   bool
	motion popMotion
	hi     int  // 悬停或方向键所在的那一项，-1 是还没有
	seen   bool // 这一帧画过；按钮这一帧没画（换了页、关了所在的面板、按钮被藏起来）就不留，见 sweepMenus
}

// menuChoice 是选项菜单里的一项；gap 为真时它前面空一段（设计约定不用分隔线）。
type menuChoice struct {
	label string
	on    bool
	gap   bool
	do    func()
}

// menuGap 是两组选项之间空出的高度，跟右键菜单的分隔一样。
const menuGap = 8

// choiceMenu 接在按钮 b 后面调用：点按钮开关菜单，菜单的项每帧由 items 给。src 是按钮的样子（水滴装成它），
// at 是菜单和按钮对齐的角（AnchorTopEnd 或 AnchorTopStart，按钮靠哪边用哪个）。菜单至少和按钮一样宽。
func (a *app) choiceMenu(c *ui.Context, key string, b ui.Element, at ui.Anchor, label string, src popSource, items []menuChoice) {
	m := a.menus[key]
	if b.Clicked() {
		if m == nil {
			m = &choiceMenu{}
			if a.menus == nil {
				a.menus = map[string]*choiceMenu{}
			}
			a.menus[key] = m
		}
		m.open, m.hi = !m.open, -1
		a.menu = nil
	}
	if m == nil {
		return
	}
	m.seen = true
	choose := func(it menuChoice) {
		m.open = false
		if it.do != nil {
			it.do()
		}
	}
	step := func(d int) {
		if len(items) == 0 {
			return
		}
		if m.hi < 0 {
			m.hi = len(items)
			if d > 0 {
				m.hi = -1
			}
		}
		m.hi = ((m.hi+d)%len(items) + len(items)) % len(items)
	}
	// 选项多到要滚时底色不滑：滚动时悬停的项一直在换，滑着的底会拖在后面（阅读器换话菜单也是这样）
	tall := float32(2 * menuPad)
	for _, it := range items {
		tall += menuItemH
		if it.gap {
			tall += menuGap
		}
	}
	slide := tall <= menuMaxH
	popMorph(c, b, &m.open, &m.motion, src, menuR, func(p ui.Element) {
		p.AttachTo(b, at, at).Width(max(popMenuW, b.Bounds().W)).MaxHeight(menuMaxH).Label(label).AutoFocus()
		p.OnShortcut(0, ui.KeyDown, func() { step(1) })
		p.OnShortcut(0, ui.KeyUp, func() { step(-1) })
		p.OnShortcut(0, ui.KeyEnter, func() {
			if m.hi >= 0 && m.hi < len(items) {
				choose(items[m.hi])
			}
		})
	}, func() {
		// 评分这类选项多的放不下时在菜单里滚
		ui.Scroll(c).Shrink(1).Children(func() {
			ui.Column(c).Padding(menuPad - 1).Children(func() {
				// 先建出所有项、读完悬停再上底色：边建边改 hi，指针折返那一帧新旧两项会同时亮着，底色瞬移。
				rows := make([]ui.Element, len(items))
				for i, it := range items {
					if it.gap {
						ui.Box(c).Height(menuGap)
					}
					rows[i] = ui.ButtonBase(c.Key(i)).Label(it.label).Checked(it.on).Height(menuItemH).Padding(0, 10).Gap(10).
						Radius(menuItemR).AlignItems(ui.Center)
					if rows[i].Hovered() {
						m.hi = i
					}
				}
				for i, it := range items {
					item := rows[i]
					fill := ui.RGBA(128, 128, 128, 0.16)
					if m.hi == i && !slide {
						item.Background(fill)
					}
					item.OnClick(func() { choose(it) }).Children(func() {
						if m.hi == i && slide {
							rowSlide(c, m, fill, menuItemR)
						}
						name := ui.Text(c, it.label).FontSize(fontBody).SingleLine().Grow(1).MinWidth(0)
						if it.on {
							name.FontWeight(600)
							ui.Icon(c, iconCheck).Size(13, 13).Shrink(0)
						}
					})
				}
			})
		})
	})
	if !m.open && m.motion.phase == popClosed {
		delete(a.menus, key)
	}
}

// sweepMenus 在每帧画完后调用：这一帧按钮没画的菜单直接丢掉，免得按钮再出现时菜单自己开着或补放关的动画。
func (a *app) sweepMenus() {
	for k, m := range a.menus {
		if !m.seen {
			delete(a.menus, k)
		}
		m.seen = false
	}
}
