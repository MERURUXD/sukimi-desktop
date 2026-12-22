package app

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The widget editor lays out cards at their real widths and scales them for previews, with style paging and size choices.
// Write layout changes immediately so the Home card updates with its preview.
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
	// Height outside the preview: header, style name and description, page dots, size choices, and their gaps.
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
		def := a.homeDefaults()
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
		ui.OnCleanup(func() { p.peek = false })
		ui.Overlay(func() {
			// Holding Peek fades the dim and panel together so the live Home layout shows; the selection and layout stay untouched.
			// The animated value jumps straight to its target when the system asks for less motion.
			shown := ui.AnimateTo(live(func() float32 { return pickAlpha(p.peek, 0, 1) }), popPeekTransition.Animation)
			dim := float32(0.14)
			if t.Dark {
				dim = 0.32
			}
			backdrop := ui.Box().Key("homeSheetBackdrop").Modal().Style(
				mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0),
			)
			backdrop.Children(func() {
				ui.Box().Key("homeSheetDim").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0),
					mygostyle.Background(func() mygostyle.Color { return mygostyle.RGBA(0, 0, 0, dim*shown.Get()) })).OnClick(close)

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
				panelGlass(panel)
				enter := popIn(panel, menuEnterScale, 0, menuExit)
				panel.Style(mygostyle.Opacity(func() float32 { return enter.Get() * shown.Get() }))
				// Bind arrows to the modal overlay because the arrow becomes disabled and loses focus at the end of the style list.
				panel.OverlayShortcut(0, ui.KeyEscape, close)
				panel.OverlayShortcut(0, ui.KeyLeft, func() { pick(curStyleIdx() - 1) })
				panel.OverlayShortcut(0, ui.KeyRight, func() { pick(curStyleIdx() + 1) })
				panel.Children(func() {
					ui.Row().Style(mygostyle.Height(ctrlH), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
						ui.Row().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(10), mygostyle.Align(mygostyle.Baseline)).Children(func() {
							ui.Text(homeModuleTitle(msgs, m.id)).Style(mygostyle.FontSize(fontHead), mygostyle.FontWeight(600), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
						})
						// Space only holds a button that takes clicks, so give it a click that does nothing.
						peek := msgs.HomePeekLayout()
						kitIconButton(peek, iconEye, kitButtonOpts{Variant: btnGhost, Tooltip: joinDot(peek, msgs.HomePeekLayoutHint())}).
							Key("homeSheetPeek").OnPress(act1(func(down bool) { p.peek = down })).OnClick(func() {})
						solidFace(ui.ButtonBase().Key("homeSheetDone").Label(msgs.HomeFinishWidget()).Style(mygostyle.Height(ctrlH), mygostyle.Padding(0, 18), mygostyle.Radius(ctrlR), mygostyle.NoShrink(true)), mygostyle.Palette.Accent, ctrlR).
							Children(func() {
								ui.Text(msgs.CommonDone()).Style(mygostyle.FontSize(fontBody), mygostyle.FontWeight(600), mygostyle.TextColor(mygostyle.Palette.AccentText), mygostyle.SingleLine(true))
							}).
							OnClick(close)
					})
					// Keep arrows, dots, and size choices mounted so keyboard focus survives state changes and arrow keys remain usable.
					at := live(curStyleIdx)
					span := live(func() home.Span { return a.homeSpan(m.id) })
					shape := live(func() [2]float32 {
						w := p.full
						if a.homeSpan(m.id) == home.Half {
							w = home.HalfW(p.full)
						}
						return [2]float32{w, homeSheetFit(winSize.Get(), w)}
					})
					ui.Row().Style(mygostyle.Height(func() float32 { return home.CardH * shape()[1] }), mygostyle.Align(mygostyle.Center)).Children(func() {
						a.homeSheetArrow("prevStyle", msgs.HomePrevStyle(), iconBack, func() bool { return at() > 0 }, func() { pick(at() - 1) })
						ui.Box().Style(mygostyle.Grow(1), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
							ui.Dynamic(func() {
								epoch.Get()
								sh := shape()
								a.homeSheetPreview(p, m, sh[0], sh[1])
							})
						})
						a.homeSheetArrow("nextStyle", msgs.HomeNextStyle(), iconChevronRight, func() bool { return at() < len(m.styles)-1 }, func() { pick(at() + 1) })
					})
					ui.Column().Style(mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
						ui.Text(func() string { return homeStyleName(msgs, m.styles[at()].id) }).Style(mygostyle.FontSize(fontTitle), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
						ui.Show(live(func() bool { _, ok := p.current(); return !ok }), func() {
							ui.Text(func() string { return homeStyleDescription(msgs, m.styles[at()].id) }).Style(mygostyle.FontSize(fontSmall), mygostyle.TextColor(mygostyle.Palette.TextMuted), mygostyle.SingleLine(true))
						})
						ui.Row().Style(mygostyle.Height(16), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Role(ui.RoleTabList).Label(msgs.HomeStyles()).Children(func() {
							for i, st := range m.styles {
								on := func() bool { return at() == i }
								ui.ButtonBase().Key("style:"+st.id).Role(ui.RoleTab).Label(joinDot(homeStyleName(msgs, st.id), homeStyleDescription(msgs, st.id))).Checked(on).
									Style(mygostyle.Width(homeSheetDotW), mygostyle.Height(homeSheetDotH), mygostyle.Radius(homeSheetDotH/2), mygostyle.Background(mygostyle.Palette.Text.Alpha(0.2)),
										mygostyle.When(on, mygostyle.Width(homeSheetDotOn), mygostyle.Background(mygostyle.Palette.Text))).
									OnClick(func() { pick(i) })
							}
						})
					})
					ui.Row().Style(mygostyle.Gap(12), mygostyle.Justify(mygostyle.Center)).Role(ui.RoleRadioGroup).Label(msgs.HomeSize()).Children(func() {
						for _, z := range []struct {
							span  home.Span
							label string
						}{{home.Half, msgs.HomeWidthHalf()}, {home.Full, msgs.HomeWidthFull()}} {
							a.homeSheetSize(m, z.span, z.label, func() bool { return span() == z.span })
						}
					})
				})
			})
		})
	})
}

// homeSheetFit scales a card of width w to fit between the window's preview arrows,
// with vertical room for the remaining panel and without upscaling.
func homeSheetFit(win ui.Size, w float32) float32 {
	pw := float32(homeSheetW)
	if win.Width > 0 {
		pw = min(pw, win.Width-2*edge)
	}
	sc := min(1, (pw-2*homeSheetPad-2*(homeSheetArrow+homeSheetArrowGap))/max(w, 1))
	if win.Height > 0 {
		sc = min(sc, (win.Height-2*edge-homeSheetChrome)/home.CardH)
	}
	return max(sc, homeSheetMinScale)
}

// Lay out at the real card width and scale the whole preview. It does not accept pointer input.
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
			// Set the origin in Transform. Pose resets omitted fields, including a separately specified Origin,
			// which would scale the preview from its center and shift it down-right into clipping.
			mygostyle.Pose(mygostyle.Transform{Scale: sc, OriginX: mygostyle.Frac(0), OriginY: mygostyle.Frac(0)}),
		)
		homeCardFrame(face, m, ui.Untrack(c.Theme))
		face.Children(func() { homeCardFace(m, b, true) })
	})
}

func (a *app) homeSheetArrow(key, label string, icon *ui.SVG, on func() bool, do func()) {
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Disabled(func() bool { return !on() }).Style(
		mygostyle.Width(homeSheetArrow), mygostyle.Height(homeSheetArrow),
		mygostyle.Radius(homeSheetArrow/2), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
		mygostyle.NoShrink(true), mygostyle.Background(mygostyle.Palette.Text.Alpha(0.06)),
		mygostyle.Disabled(mygostyle.Opacity(0.4)),
	)
	b.OnHover(hov.Set)
	b.Children(func() {
		ui.DynamicOn(on, func(on bool) {
			animIcon(icon, 14, iconAnimOpts{Hovered: hov.Get, Disabled: !on})
		})
	}).OnClick(act(do))
}

func (a *app) homeSheetSize(m homeModule, span home.Span, label string, on func() bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	ink := func(al float32) mygostyle.Color { return mygostyle.Palette.Text.Alpha(al) }
	key := "size:half"
	if span == home.Full {
		key = "size:full"
	}
	selected := mygostyle.RGB(255, 255, 255)
	if t.Dark {
		selected = mygostyle.RGBA(255, 255, 255, 0.16)
	}
	// Use Checked rather than Selected: Selected's accent fill would override the custom When fill.
	b := ui.ButtonBase().Key(key).Role(ui.RoleRadio).Label(label).Checked(on).Style(
		mygostyle.Width(homeSheetSizeW), mygostyle.Height(homeSheetSizeH),
		mygostyle.Radius(homeSheetSizeR), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
		mygostyle.Background(ink(0.05)), mygostyle.When(on, mygostyle.Background(selected)),
	)
	b.OnClick(act(func() { a.setHomeLayout(home.SetSpan(a.cfg.Home, a.homeDefaults(), m.id, span)) }))
	b.Children(func() {
		box := func(w float32) {
			ui.Box().Style(mygostyle.Width(w), mygostyle.Height(18), mygostyle.Radius(4), mygostyle.Background(ink(0.35)), mygostyle.When(on, mygostyle.Background(mygostyle.Palette.Text)))
		}
		ui.Column().Style(mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Row().Style(mygostyle.Gap(3)).Children(func() {
				if span == home.Half {
					box(22)
					ui.Box().Style(mygostyle.Width(22), mygostyle.Height(18), mygostyle.Radius(4), mygostyle.Background(ink(0.12)))
				} else {
					box(47)
				}
			})
			ui.Text(label).Style(mygostyle.FontSize(fontSmall), mygostyle.FontWeight(600), mygostyle.TextColor(mygostyle.Palette.Text), mygostyle.SingleLine(true))
		})
	})
}
