package main

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
)

// 编辑首页（同设计稿）：入口在页面最底下，进去后模块垫一层淡底，标题行出现前移、后移、藏起，
// 藏起的排在底下能加回，另有「恢复默认」。每一步都马上存进本机配置；编辑状态本身不存。

// homeLayout 是按配置排好的布局：坏值、旧值都排得出（home.Normalize）。
func (a *app) homeLayout() home.Layout { return home.Normalize(a.cfg.Home, homeModuleIDs()) }

func (a *app) setHomeLayout(l home.Layout) {
	a.cfg.Home = l
	a.saveConfig()
}

// toggleHomeEdit 进出编辑；进去时收起这一周的托盘，免得它盖着模块的按钮。
func (p *homePage) toggleHomeEdit() {
	p.editing = !p.editing
	p.week.closeTray()
}

// 淡底比模块大一圈（上 12、左右 16、下 18），画成垫在底下的绝对定位块，模块本身的大小、位置不动
const (
	homeFillTop, homeFillSide, homeFillBottom = 12, 16, 18
	homeFillR                                 = 20
)

var homeFillFade = ui.Animation{Duration: 250 * time.Millisecond}

// homeEditFill 是编辑时垫在模块底下的淡底，进出编辑时淡入淡出；减少动画时直接出现、直接消失。
func homeEditFill(c *ui.Context, on bool) {
	t := c.Theme()
	target := ui.Transparent
	if on {
		target = ui.RGBA(0, 0, 0, 0.05)
		if t.Dark {
			target = ui.RGBA(255, 255, 255, 0.08)
		}
	}
	fill := ui.Box(c).Absolute().Top(-homeFillTop).Left(-homeFillSide).Right(-homeFillSide).Bottom(-homeFillBottom).
		Radius(homeFillR).IgnoreInput(true)
	if !c.Preferences().ReduceMotion {
		target = fill.AnimateColor(homeFillKey{}, target, homeFillFade)
	}
	fill.Background(target)
}

type homeFillKey struct{}

func homeEmptyBody(c *ui.Context) {
	ui.Text(c, "现在没有内容，有了才会出现在首页").FontSize(fontBody).TextColor(c.Theme().TextMuted).SingleLine().MinWidth(0)
}

// homeEditHint 是编辑时模块区上面的一行说明，和第一行模块挨得比平时近（同设计稿：上 48、下 -28）。
func homeEditHint(c *ui.Context) {
	ui.Text(c, "正在编辑首页：用箭头调顺序，眼睛图标先藏起来。半宽、整宽是每个模块定好的。").
		FontSize(fontBody).TextColor(c.Theme().TextMuted).Wrap().Margin(48, 0, homeEditHintPull-homeRowGap, 0)
}

const homeEditHintPull = 28 // 说明和第一行模块之间

// homeEditButtons 是编辑时模块标题行右边的前移、后移、藏起。挪动只在没藏的模块里对调，头一个不能前移、最后一个不能后移。
func (a *app) homeEditButtons(c *ui.Context, m homeModule) {
	ids := homeModuleIDs()
	v := a.homeLayout().Visible()
	ui.Row(c).Gap(2).Shrink(0).Children(func() {
		homeEditIcon(c, "editUp", "「"+m.title+"」往前挪", iconUp, len(v) > 0 && v[0] == m.id, func() {
			a.setHomeLayout(home.Move(a.cfg.Home, ids, m.id, -1))
		})
		homeEditIcon(c, "editDown", "「"+m.title+"」往后挪", iconDown, len(v) > 0 && v[len(v)-1] == m.id, func() {
			a.setHomeLayout(home.Move(a.cfg.Home, ids, m.id, 1))
		})
		homeEditIcon(c, "editHide", "藏起「"+m.title+"」", iconEyeOff, false, func() {
			a.setHomeLayout(home.Hide(a.cfg.Home, ids, m.id))
		})
	})
}

// homeEditIcon 是只有图标的透明圆按钮，悬停铺一层灰，同「也在读」的箭头；用不了的淡到三成。
func homeEditIcon(c *ui.Context, key, label string, icon *ui.SVG, off bool, do func()) {
	b := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(label).Size(ctrlH, ctrlH).Radius(ctrlR).Center().Disabled(off)
	if b.Hovered() && !off {
		b.Background(ui.RGBA(128, 128, 128, 0.2))
	}
	b.Children(func() {
		i := ui.Icon(c, icon).Size(16, 16)
		if off {
			i.Opacity(0.3)
		}
	})
	b.OnClick(do)
}

// homeHiddenRow 是编辑时藏起来的那排：点一个加回来，接在没藏的最后。
func (a *app) homeHiddenRow(c *ui.Context, hidden []string) {
	t := c.Theme()
	ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Padding(48, shelfRight, 0, pageLeft).Children(func() {
		ui.Text(c, "藏起来的").FontSize(fontBody).TextColor(t.TextMuted).SingleLine().Margin(0, 4, 0, 0)
		for _, id := range hidden {
			m := homeModuleByID(id)
			label := "把「" + m.title + "」加回首页"
			glassButton(ui.ButtonBase(c.Key("restore:"+id)).Label(label).Height(ctrlH).Padding(0, 14, 0, 12).Gap(6).Radius(ctrlR), t, false).
				Children(func() {
					ui.Icon(c, iconPlus).Size(14, 14)
					ui.Text(c, m.title).FontSize(fontBody).SingleLine()
				}).OnClick(func() { a.setHomeLayout(home.Restore(a.cfg.Home, homeModuleIDs(), id)) })
		}
	})
}

// homeEditBar 是页面最底下居中的「编辑首页」；编辑时换成主按钮「完成」，左边多一个「恢复默认」。
// 模块全藏起来时它还在，总能回来。
func (a *app) homeEditBar(c *ui.Context, p *homePage) {
	t := c.Theme()
	ui.Row(c).Gap(10).Justify(ui.Center).Padding(56, shelfRight, 72, pageLeft).Children(func() {
		if p.editing {
			glassButton(ui.ButtonBase(c.Key("homeReset")).Label("恢复默认").Height(ctrlH).Padding(0, 14).Radius(ctrlR), t, false).
				Children(func() { ui.Text(c, "恢复默认").FontSize(fontBody).SingleLine() }).
				OnClick(func() { a.setHomeLayout(home.Layout{}) })
		}
		b := ui.ButtonBase(c.Key("homeEdit")).Height(ctrlH).Gap(6).Radius(ctrlR)
		text := "编辑首页"
		var ink ui.Color
		if p.editing {
			text, ink = "完成", t.AccentText
			b.Label("完成编辑首页").Padding(0, 18).Background(t.Accent)
		} else {
			ink = t.Text
			glassButton(b.Label("编辑首页").Padding(0, 14), t, false)
		}
		b.Children(func() {
			ui.Icon(c, iconPencil).Size(14, 14).TextColor(ink)
			w := ui.Text(c, text).FontSize(fontBody).TextColor(ink).SingleLine()
			if p.editing {
				w.FontWeight(600)
			}
		}).OnClick(p.toggleHomeEdit)
	})
}
