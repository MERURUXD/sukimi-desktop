package main

import "github.com/egoist/mygo/ui"

// 开着的菜单按 key 记在 app.menus 里，退场动画放完才删，以便切开另一个菜单时上一个还能缩回。
type choiceMenu struct {
	open   bool
	motion popMotion
	hi     int  // 高亮项索引，-1 为无
	seen   bool // 帧存活标记，按钮未绘制时由 sweepMenus 清理
}

// gap 为真时在项前留白（设计约定不用分隔线）。
type menuChoice struct {
	label string
	on    bool
	gap   bool
	do    func()
}

const menuGap = 8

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
		ui.Scroll(c).Shrink(1).Children(func() {
			ui.Column(c).Padding(menuPad - 1).Children(func() {
				// 先建出所有项、读完悬停再上底色：边建边改 hi，指针折返那一帧新旧两项会同时亮着，底色瞬移。
				rows := make([]ui.Element, len(items))
				for i, it := range items {
					if it.gap {
						ui.Box(c).Height(menuGap)
					}
					rows[i] = ui.ButtonBase(c.Key(i)).Label(it.label).Checked(it.on).Height(menuItemH).Padding(0, menuRowX).Gap(menuRowX).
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
	if !m.open && m.motion.closed() {
		delete(a.menus, key)
	}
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
