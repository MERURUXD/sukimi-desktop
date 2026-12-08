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
	winSize := c.Size()
	ui.DynamicOn(live(func() string {
		if p.sheet == "" {
			return ""
		}
		m := homeModuleByID(p.sheet)
		if len(m.styles) < 2 || !slices.Contains(a.homeLayout().Visible(), m.id) {
			p.sheet = ""
			return ""
		}
		return m.id
	}), func(id string) {
		if id == "" {
			return
		}
		m := homeModuleByID(id)
		t := ui.Untrack(c.Theme)
		msgs := locales.In(c.Locale())
		def := homeDefaults()
		close := act(func() { p.sheet = "" })
		curStyleIdx := func() int {
			st := a.homeStyleOf(m.id, m.styles)
			return max(0, slices.IndexFunc(m.styles, func(s homeStyle) bool { return s.id == st }))
		}
		pick := act1(func(i int) {
			if i >= 0 && i < len(m.styles) {
				a.setHomeLayout(home.SetStyle(a.cfg.Home, def, m.id, m.styles[i].id))
			}
		})
		ui.Overlay(func() {
			dim := mygostyle.RGBA(0, 0, 0, 0.14)
			if t.Dark {
				dim = mygostyle.RGBA(0, 0, 0, 0.32)
			}
			ui.Box().Key("homeSheetDim").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.Background(dim)).OnClick(close)

			win := ui.Untrack(winSize.Get)
			pw := float32(homeSheetW)
			if win.Width > 0 {
				pw = min(pw, win.Width-2*edge)
			}
			panel := ui.Column().Key("homeSheet").Style(
				mygostyle.Position(mygostyle.Absolute), mygostyle.Width(pw), mygostyle.Padding(homeSheetPad-1),
				mygostyle.Gap(homeSheetGap), mygostyle.Radius(sheetR),
			).Role(ui.RoleDialog).Label(msgs.HomeEditWidgetDialog(homeModuleTitle(msgs, m.id)))
			panelSize := panel.Size()
			panel.Style(mygostyle.Dynamic(func() mygostyle.Attr {
				w := winSize.Get()
				ps := panelSize.Get()
				if w.Width <= 0 {
					return mygostyle.Attr{}
				}
				cw := min(float32(homeSheetW), w.Width-2*edge)
				top := max(float32(edge), (w.Height-ps.Height)/2)
				return mygostyle.Of(mygostyle.Width(cw), mygostyle.Left((w.Width-cw)/2), mygostyle.Top(top))
			}))
			navGlass(panel).AutoFocus()
			popIn(panel, menuEnterScale, 0, menuExit)
			panel.OnShortcut(0, ui.KeyEscape, close)
			panel.OnShortcut(0, ui.KeyLeft, func() { pick(curStyleIdx() - 1) })
			panel.OnShortcut(0, ui.KeyRight, func() { pick(curStyleIdx() + 1) })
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
				ui.Dynamic(func() {
					epoch.Get()
					win := winSize.Get()
					curPw := float32(homeSheetW)
					if win.Width > 0 {
						curPw = min(curPw, win.Width-2*edge)
					}
					at := curStyleIdx()
					span := a.homeSpan(m.id)
					w := p.full
					if span == home.Half {
						w = home.HalfW(p.full)
					}
					sc := min(1, (curPw-2*homeSheetPad-2*(homeSheetArrow+homeSheetArrowGap))/max(w, 1))
					if win.Height > 0 {
						sc = min(sc, (win.Height-2*edge-homeSheetChrome)/home.CardH)
					}
					sc = max(sc, homeSheetMinScale)

					ui.Row().Style(mygostyle.Height(home.CardH*sc), mygostyle.Align(mygostyle.Center)).Children(func() {
						a.homeSheetArrow("prevStyle", msgs.HomePrevStyle(), iconBack, at > 0, func() { pick(at - 1) })
						ui.Box().Style(mygostyle.Grow(1), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() { a.homeSheetPreview(p, m, w, sc) })
						a.homeSheetArrow("nextStyle", msgs.HomeNextStyle(), iconChevronRight, at < len(m.styles)-1, func() { pick(at + 1) })
					})
					ui.Column().Style(mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
						styleName := homeStyleName(msgs, m.styles[at].id)
						ui.Text(styleName).Style(mygostyle.FontSize(fontTitle), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
						ui.Text(homeStyleDescription(msgs, m.styles[at].id)).Style(mygostyle.FontSize(fontSmall), mygostyle.TextColor(mygostyle.Palette.TextMuted), mygostyle.SingleLine(true))
						ui.Row().Style(mygostyle.Height(16), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Role(ui.RoleTabList).Label(msgs.HomeStyles()).Children(func() {
							for i, st := range m.styles {
								i := i
								dw := float32(homeSheetDotW)
								bg := mygostyle.Palette.Text.Alpha(0.2)
								if i == at {
									dw, bg = homeSheetDotOn, mygostyle.Palette.Text
								}
								ui.ButtonBase().Key("style:"+st.id).Role(ui.RoleTab).Label(homeStyleName(msgs, st.id)).Selected(i == at).
									Style(mygostyle.Width(dw), mygostyle.Height(homeSheetDotH), mygostyle.Radius(homeSheetDotH/2), mygostyle.Background(bg)).
									OnClick(func() { pick(i) })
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
		})
	})
}

// 预览按卡片真实宽度 w 排版，整块缩放 s；不接指针，只看。
func (a *app) homeSheetPreview(p *homePage, m homeModule, w, sc float32) {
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
	ui.Box().Key("homeSheetPreview").Style(mygostyle.Width(w*sc), mygostyle.Height(home.CardH*sc), mygostyle.Radius(chromeR*sc), mygostyle.Overflow(mygostyle.Clip)).IgnoreInput(true).Children(func() {
		face := ui.Column().Key("face").Style(
			mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Top(0),
			mygostyle.Width(w), mygostyle.Height(home.CardH), mygostyle.Radius(chromeR),
			mygostyle.Origin(0, 0), mygostyle.Pose(mygostyle.Transform{Scale: sc}),
		)
		homeCardFrame(face, m, ui.Untrack(c.Theme))
		face.Children(func() { homeCardFace(m, b, true) })
	})
}

func (a *app) homeSheetArrow(key, label string, icon *ui.SVG, on bool, do func()) {
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Disabled(!on).Style(
		mygostyle.Width(homeSheetArrow), mygostyle.Height(homeSheetArrow),
		mygostyle.Radius(homeSheetArrow/2), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
		mygostyle.NoShrink(true), mygostyle.Background(mygostyle.Palette.Text.Alpha(0.06)),
		mygostyle.Disabled(mygostyle.Opacity(0.4)),
	)
	b.OnHover(hov.Set)
	b.Children(func() {
		animIcon(icon, 14, iconAnimOpts{Hovered: hov.Get, Disabled: !on})
	}).OnClick(act(do))
}

func (a *app) homeSheetSize(m homeModule, span home.Span, label string, on bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	ink := func(al float32) mygostyle.Color { return mygostyle.Palette.Text.Alpha(al) }
	key := "size:half"
	if span == home.Full {
		key = "size:full"
	}
	bg := ink(0.05)
	switch {
	case on && t.Dark:
		bg = mygostyle.RGBA(255, 255, 255, 0.16)
	case on:
		bg = mygostyle.RGB(255, 255, 255)
	}
	b := ui.ButtonBase().Key(key).Role(ui.RoleRadio).Label(label).Selected(on).Style(
		mygostyle.Width(homeSheetSizeW), mygostyle.Height(homeSheetSizeH),
		mygostyle.Radius(homeSheetSizeR), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
		mygostyle.Background(bg),
	)
	b.OnClick(act(func() { a.setHomeLayout(home.SetSpan(a.cfg.Home, homeDefaults(), m.id, span)) }))
	b.Children(func() {
		fill := ink(0.35)
		if on {
			fill = mygostyle.Palette.Text
		}
		ui.Column().Style(mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Row().Style(mygostyle.Gap(3)).Children(func() {
				if span == home.Half {
					ui.Box().Style(mygostyle.Width(22), mygostyle.Height(18), mygostyle.Radius(4), mygostyle.Background(fill))
					ui.Box().Style(mygostyle.Width(22), mygostyle.Height(18), mygostyle.Radius(4), mygostyle.Background(ink(0.12)))
				} else {
					ui.Box().Style(mygostyle.Width(47), mygostyle.Height(18), mygostyle.Radius(4), mygostyle.Background(fill))
				}
			})
			ui.Text(label).Style(mygostyle.FontSize(fontSmall), mygostyle.FontWeight(600), mygostyle.TextColor(mygostyle.Palette.Text), mygostyle.SingleLine(true))
		})
	})
}
