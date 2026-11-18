package main

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 编辑小组件面板：卡片按真实宽度排好再缩小当预览，左右翻样式、下面选大小，改动直接存进布局，
// 首页上的卡片跟着变。
const (
	homeSheetW        = 720
	homeSheetPad      = 20
	homeSheetGap      = 16
	homeSheetR        = 24
	homeSheetArrow    = 32
	homeSheetArrowGap = 12
	homeSheetSizeW    = 120
	homeSheetSizeH    = 64
	homeSheetSizeR    = 14
	homeSheetDotH     = 8
	homeSheetDotW     = 8
	homeSheetDotOn    = 20
	// 预览以外的高度：标题行、样式名和说明、圆点、大小两格，加上它们之间的间距
	homeSheetChrome   = ctrlH + 3*homeSheetGap + 64 + homeSheetSizeH + homeSheetPad + 24
	homeSheetMinScale = 0.3
)

type (
	homeSheetScale struct{}
	homeSheetWidth struct{}
)

func (p *homePage) openSheet(id string) {
	p.sheet, p.adding = id, false
	p.week.closeTray()
}

func (a *app) homeSheet(c *ui.Context, p *homePage) {
	if p.sheet == "" {
		return
	}
	m := homeModuleByID(p.sheet)
	if len(m.styles) < 2 || !slices.Contains(a.homeLayout().Visible(), m.id) {
		p.sheet = ""
		return
	}
	t := c.Theme()
	msgs := locales.In(c.Locale())
	def := homeDefaults()
	close := func() { p.sheet = "" }
	style := a.homeStyleOf(m.id, m.styles)
	at := slices.IndexFunc(m.styles, func(s homeStyle) bool { return s.id == style })
	pick := func(i int) {
		if i >= 0 && i < len(m.styles) {
			a.setHomeLayout(home.SetStyle(a.cfg.Home, def, m.id, m.styles[i].id))
		}
	}
	span := a.homeSpan(m.id)
	w := p.full
	if span == home.Half {
		w = home.HalfW(p.full)
	}
	ui.Overlay(c, func() {
		dim := ui.RGBA(0, 0, 0, 0.14)
		if t.Dark {
			dim = ui.RGBA(0, 0, 0, 0.32)
		}
		shade := ui.Box(c.Key("homeSheetDim")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(dim).OnClick(close)
		win := shade.LayoutBounds()
		pw := float32(homeSheetW)
		if win.W > 0 {
			pw = min(pw, win.W-2*edge)
		}
		// 按真实宽度排版再缩小：面板里放得下，窗口矮时再缩，但不小于 homeSheetMinScale
		s := min(1, (pw-2*homeSheetPad-2*(homeSheetArrow+homeSheetArrowGap))/max(w, 1))
		if win.H > 0 {
			s = min(s, (win.H-2*edge-homeSheetChrome)/home.CardH)
		}
		s = max(s, homeSheetMinScale)
		panel := ui.Column(c.Key("homeSheet")).Absolute().Width(pw).Padding(homeSheetPad - 1).Gap(homeSheetGap).Radius(homeSheetR).
			Role(ui.RoleDialog).Label(msgs.HomeEditWidgetDialog(homeModuleTitle(msgs, m.id)))
		if ph := panel.LayoutBounds().H; win.W > 0 {
			panel.Left((win.W - pw) / 2).Top(max(edge, (win.H-ph)/2))
		}
		sa := panel.AnimateTo(homeSheetScale{}, s, homeSlide)
		wa := panel.AnimateTo(homeSheetWidth{}, w, homeSlide)
		navGlass(panel).Focus()
		popIn(c, panel, menuEnterScale, 0, menuExit)
		panel.OnShortcut(0, ui.KeyEscape, close)
		panel.OnShortcut(0, ui.KeyLeft, func() { pick(at - 1) })
		panel.OnShortcut(0, ui.KeyRight, func() { pick(at + 1) })
		panel.Children(func() {
			ui.Row(c).Height(ctrlH).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Grow(1).MinWidth(0).Gap(10).AlignItems(ui.Baseline).Children(func() {
					ui.Text(c, homeModuleTitle(msgs, m.id)).FontSize(fontHead).FontWeight(600).SingleLine().Shrink(0)
					ui.Text(c, msgs.HomeEditWidgetDescription()).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0)
				})
				ui.ButtonBase(c.Key("homeSheetDone")).Label(msgs.HomeFinishWidget()).Height(ctrlH).Padding(0, 18).Radius(ctrlR).Background(t.Accent).Shrink(0).
					Children(func() {
						ui.Text(c, msgs.CommonDone()).FontSize(fontBody).FontWeight(600).TextColor(t.AccentText).SingleLine()
					}).
					OnClick(close)
			})
			ui.Row(c).Height(home.CardH * sa).AlignItems(ui.Center).Children(func() {
				a.homeSheetArrow(c, "prevStyle", msgs.HomePrevStyle(), iconBack, at > 0, func() { pick(at - 1) })
				ui.Box(c).Grow(1).Center().Children(func() { a.homeSheetPreview(c, p, m, wa, sa) })
				a.homeSheetArrow(c, "nextStyle", msgs.HomeNextStyle(), iconChevronRight, at < len(m.styles)-1, func() { pick(at + 1) })
			})
			ui.Column(c).Gap(8).AlignItems(ui.Center).Children(func() {
				styleName := homeStyleName(msgs, m.styles[at].id)
				ui.Text(c, styleName).FontSize(fontTitle).FontWeight(600).SingleLine()
				ui.Text(c, homeStyleDescription(msgs, m.styles[at].id)).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
				ui.Row(c).Height(16).Gap(8).AlignItems(ui.Center).Role(ui.RoleTabList).Label(msgs.HomeStyles()).Children(func() {
					for i, st := range m.styles {
						dot := ui.ButtonBase(c.Key("style:" + st.id)).Role(ui.RoleTab).Label(homeStyleName(msgs, st.id)).Selected(i == at).Height(homeSheetDotH).Radius(homeSheetDotH / 2)
						dw := float32(homeSheetDotW)
						bg := t.Text.Alpha(0.2)
						if i == at {
							dw, bg = homeSheetDotOn, t.Text
						}
						dot.Width(dot.AnimateTo(homeSheetWidth{}, dw, homeSlide)).Background(bg).OnClick(func() { pick(i) })
					}
				})
			})
			ui.Row(c).Gap(12).Justify(ui.Center).Role(ui.RoleRadioGroup).Label(msgs.HomeSize()).Children(func() {
				for _, z := range []struct {
					span  home.Span
					label string
				}{{home.Half, msgs.HomeWidthHalf()}, {home.Full, msgs.HomeWidthFull()}} {
					a.homeSheetSize(c, m, z.span, z.label, span == z.span)
				}
			})
		})
	})
}

// 预览按卡片真实宽度 w 排版，整块缩放 s；不接指针，只看。
func (a *app) homeSheetPreview(c *ui.Context, p *homePage, m homeModule, w, s float32) {
	inner := w
	if !m.bare {
		inner -= 2 * homeCardPad
	}
	b, ok := m.block(a, p, max(inner, 0))
	if !ok {
		b = homeBlock{body: homeEmptyBody(m)}
		m.bare = false
	}
	ui.Box(c.Key("homeSheetPreview")).Size(w*s, home.CardH*s).Radius(chromeR * s).Clip().IgnoreInput(true).Children(func() {
		face := ui.Column(c.Key("face")).Absolute().Left(0).Top(0).Size(w, home.CardH).Radius(chromeR).
			TransformOrigin(0, 0).Transform(ui.Scaling(s, s))
		homeCardFrame(face, m, c.Theme())
		face.Children(func() { homeCardFace(c, m, b, true) })
	})
}

func (a *app) homeSheetArrow(c *ui.Context, key, label string, icon *ui.SVG, on bool, do func()) {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(key)).Label(label).Size(homeSheetArrow, homeSheetArrow).Radius(homeSheetArrow / 2).Center().Shrink(0).
		Background(t.Text.Alpha(0.06)).Disabled(!on)
	if !on {
		b.Opacity(0.4)
	}
	b.Children(func() { ui.Icon(c, icon).Size(14, 14) }).OnClick(do)
}

func (a *app) homeSheetSize(c *ui.Context, m homeModule, span home.Span, label string, on bool) {
	t := c.Theme()
	ink := func(al float32) ui.Color { return t.Text.Alpha(al) }
	key := "size:half"
	if span == home.Full {
		key = "size:full"
	}
	b := ui.ButtonBase(c.Key(key)).Role(ui.RoleRadio).Label(label).Selected(on).
		Size(homeSheetSizeW, homeSheetSizeH).Radius(homeSheetSizeR).Center()
	switch {
	case on && t.Dark:
		b.Background(ui.RGBA(255, 255, 255, 0.16))
	case on:
		b.Background(ui.RGB(255, 255, 255))
	default:
		b.Background(ink(0.05))
	}
	b.OnClick(func() { a.setHomeLayout(home.SetSpan(a.cfg.Home, homeDefaults(), m.id, span)) })
	b.Children(func() {
		fill := ink(0.35)
		if on {
			fill = t.Text
		}
		ui.Column(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Gap(3).Children(func() {
				if span == home.Half {
					ui.Box(c).Size(22, 18).Radius(4).Background(fill)
					ui.Box(c).Size(22, 18).Radius(4).Background(ink(0.12))
				} else {
					ui.Box(c).Size(47, 18).Radius(4).Background(fill)
				}
			})
			ui.Text(c, label).FontSize(fontSmall).FontWeight(600).TextColor(t.Text).SingleLine()
		})
	})
}
