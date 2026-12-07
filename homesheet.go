package main

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 编辑小组件面板：卡片按真实宽度排好再缩小当预览，左右翻样式、下面选大小，改动直接存进布局，
// 首页上的卡片跟着变。
const (
	homeSheetW        = 720
	homeSheetPad      = 20
	homeSheetGap      = 16
	homeSheetArrow    = 32
	homeSheetArrowGap = 12
	homeSheetSizeW    = 120
	homeSheetSizeH    = 64
	homeSheetSizeR    = 16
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

func (a *app) homeSheet(p *homePage) {
	c := ui.Current()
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
	ui.Overlay(func() {
		dim := mygostyle.RGBA(0, 0, 0, 0.14)
		if t.Dark {
			dim = mygostyle.RGBA(0, 0, 0, 0.32)
		}
		shade := ui.Box().Key("homeSheetDim").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.Background(dim)).OnClick(close)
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
		panel := ui.Column().Key("homeSheet").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Width(pw), mygostyle.Padding(homeSheetPad-1), mygostyle.Gap(homeSheetGap), mygostyle.Radius(sheetR)).
			Role(ui.RoleDialog).Label(msgs.HomeEditWidgetDialog(homeModuleTitle(msgs, m.id)))
		if ph := panel.LayoutBounds().H; win.W > 0 {
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
			panel.Left((win.W - pw) / 2).Top(max(edge, (win.H-ph)/2))
		}
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		sa := panel.AnimateTo(homeSheetScale{}, s, homeSlide)
		wa := panel.AnimateTo(homeSheetWidth{}, w, homeSlide)
		// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
		navGlass(panel).Focus()
		popIn(panel, menuEnterScale, 0, menuExit)
		panel.OnShortcut(0, ui.KeyEscape, close)
		panel.OnShortcut(0, ui.KeyLeft, func() { pick(at - 1) })
		panel.OnShortcut(0, ui.KeyRight, func() { pick(at + 1) })
		panel.Children(func() {
			ui.Row().Style(mygostyle.Height(ctrlH), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
				ui.Row().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(10), mygostyle.Align(mygostyle.Baseline)).Children(func() {
					ui.Text(homeModuleTitle(msgs, m.id)).Style(mygostyle.FontSize(fontHead), mygostyle.FontWeight(600), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
				})
				solidFace(ui.ButtonBase().Key("homeSheetDone").Label(msgs.HomeFinishWidget()).Style(mygostyle.Height(ctrlH), mygostyle.Padding(0, 18), mygostyle.Radius(ctrlR), mygostyle.NoShrink(true)), mygostyle.Palette.Accent, ctrlR).
					Children(func() {
						ui.Text(msgs.CommonDone()).Style(mygostyle.FontSize(fontBody), mygostyle.FontWeight(600), mygostyle.TextColor(mygostyle.Palette.AccentText), mygostyle.SingleLine(true))
					}).
					OnClick(close)
			})
			// TODO(mygo 1.0): .Height(home.CardH * sa) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(mygostyle.Height(home.CardH*sa), mygostyle.Align(mygostyle.Center)).Children(func() {
				a.homeSheetArrow("prevStyle", msgs.HomePrevStyle(), iconBack, at > 0, func() { pick(at - 1) })
				ui.Box().Style(mygostyle.Grow(1), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() { a.homeSheetPreview(p, m, wa, sa) })
				a.homeSheetArrow("nextStyle", msgs.HomeNextStyle(), iconChevronRight, at < len(m.styles)-1, func() { pick(at + 1) })
			})
			ui.Column().Style(mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
				styleName := homeStyleName(msgs, m.styles[at].id)
				ui.Text(styleName).Style(mygostyle.FontSize(fontTitle), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
				ui.Text(homeStyleDescription(msgs, m.styles[at].id)).Style(mygostyle.FontSize(fontSmall), mygostyle.TextColor(mygostyle.Palette.TextMuted), mygostyle.SingleLine(true))
				ui.Row().Style(mygostyle.Height(16), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Role(ui.RoleTabList).Label(msgs.HomeStyles()).Children(func() {
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for i, st := range m.styles {
						dot := ui.ButtonBase().Key("style:"+st.id).Role(ui.RoleTab).Label(homeStyleName(msgs, st.id)).Selected(i == at).Style(mygostyle.Height(homeSheetDotH), mygostyle.Radius(homeSheetDotH/2))
						dw := float32(homeSheetDotW)
						bg := mygostyle.Palette.Text.Alpha(0.2)
						if i == at {
							dw, bg = homeSheetDotOn, mygostyle.Palette.Text
						}
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
						dot.Width(dot.AnimateTo(homeSheetWidth{}, dw, homeSlide)).Background(bg).OnClick(func() { pick(i) })
					}
				})
			})
			ui.Row().Style(mygostyle.Gap(12), mygostyle.Justify(mygostyle.Center)).Role(ui.RoleRadioGroup).Label(msgs.HomeSize()).Children(func() {
				for _, z := range []struct {
					span  home.Span
					label string
				}{{home.Half, msgs.HomeWidthHalf()}, {home.Full, msgs.HomeWidthFull()}} {
					a.homeSheetSize(m, z.span, z.label, span == z.span)
				}
			})
		})
	})
}

// 预览按卡片真实宽度 w 排版，整块缩放 s；不接指针，只看。
func (a *app) homeSheetPreview(p *homePage, m homeModule, w, s float32) {
	c := ui.Current()
	inner := w
	if !m.bare {
		inner -= 2 * homeCardPad
	}
	b, ok := m.block(a, p, max(inner, 0))
	if !ok {
		b = homeBlock{body: homeEmptyBody(m)}
		m.bare = false
	}
	ui.Box().Key("homeSheetPreview").Size(w*s, home.CardH*s).Style(mygostyle.Radius(chromeR*s), mygostyle.Overflow(mygostyle.Clip)).IgnoreInput(true).Children(func() {
		// TODO(mygo 1.0): an element's transform is attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate, s.Skew…, or s.Pose(s.Transform{…}), or ui.Transforms([]s.Transform{…}) in the order given); painting takes a ui.Matrix (p.Transform)
		// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
		face := ui.Column().Key("face").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Top(0), mygostyle.Radius(chromeR)).Size(w, home.CardH).
			TransformOrigin(0, 0).Transform(ui.Scaling(s, s))
		homeCardFrame(face, m, c.Theme())
		face.Children(func() { homeCardFace(m, b, true) })
	})
}

func (a *app) homeSheetArrow(key, label string, icon *ui.SVG, on bool, do func()) {
	// TODO(mygo 1.0): .Background(mygostyle.Palette.Text.Alpha(0.06)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := ui.ButtonBase().Key(key).Label(label).Size(homeSheetArrow, homeSheetArrow).Style(mygostyle.Radius(homeSheetArrow/2), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.NoShrink(true), mygostyle.Background(mygostyle.Palette.
		Text.Alpha(0.06))).Disabled(!on)
	if !on {
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		b.Style(ui.LiveOpacity(0.4))
	}
	b.Children(func() {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		animIcon(icon, 14, iconAnimOpts{Hovered: b.Hovered(), Disabled: !on})
	}).OnClick(do)
}

func (a *app) homeSheetSize(m homeModule, span home.Span, label string, on bool) {
	c := ui.Current()
	t := c.Theme()
	ink := func(al float32) mygostyle.Color { return mygostyle.Palette.Text.Alpha(al) }
	key := "size:half"
	if span == home.Full {
		key = "size:full"
	}
	b := ui.ButtonBase().Key(key).Role(ui.RoleRadio).Label(label).Selected(on).
		Size(homeSheetSizeW, homeSheetSizeH).Style(mygostyle.Radius(homeSheetSizeR), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center))
	switch {
	case on && t.Dark:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(mygostyle.RGBA(255, 255, 255, 0.16))
	case on:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(mygostyle.RGB(255, 255, 255))
	default:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(ink(0.05))
	}
	b.OnClick(func() { a.setHomeLayout(home.SetSpan(a.cfg.Home, homeDefaults(), m.id, span)) })
	b.Children(func() {
		fill := ink(0.35)
		if on {
			fill = mygostyle.Palette.Text
		}
		ui.Column().Style(mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Row().Style(mygostyle.Gap(3)).Children(func() {
				if span == home.Half {
					// TODO(mygo 1.0): .Background(fill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Size(22, 18).Style(mygostyle.Radius(4), mygostyle.Background(fill))
					// TODO(mygo 1.0): .Background(ink(0.12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Size(22, 18).Style(mygostyle.Radius(4), mygostyle.Background(ink(0.12)))
				} else {
					// TODO(mygo 1.0): .Background(fill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Size(47, 18).Style(mygostyle.Radius(4), mygostyle.Background(fill))
				}
			})
			ui.Text(label).Style(mygostyle.FontSize(fontSmall), mygostyle.FontWeight(600), mygostyle.TextColor(mygostyle.Palette.Text), mygostyle.SingleLine(true))
		})
	})
}
