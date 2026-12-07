package main

import (
	"math"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 也在读队列长度：整宽右侧展示其余 4 部书脊。
const homeReads = 5

// 继续阅读按卡片实际宽度分三档（PLAN.md「首页 › 继续阅读」）。
type contTier int

const (
	contCompact contTier = iota // 右上角小封面，进度块跨全宽
	contTwo                     // 也在读缩成按钮右边一排小封面
	contThree                   // 右侧展示大封面与其余作品立式书脊
)

func contTierFor(w float32) contTier {
	switch {
	case w >= 1000:
		return contThree
	case w >= 640:
		return contTwo
	}
	return contCompact
}

const (
	contPad           = 24
	contCoverW        = 222
	contCoverH        = 296
	contSmallCoverW   = 108
	contSmallCoverH   = 144
	contColGap        = 28
	contShelfGap      = 16
	contShelfHeadH    = 26
	contSpineGap      = 10
	contSpineMaxW     = 200
	contInfoMaxW      = 580
	contBookH         = 76
	contBookCompactH  = 68
	contTickH         = 8
	contTickCompactH  = 6
	contCompactTightW = 420
	contRowR          = 12
	contMiniW         = 24
	contMiniH         = 32
	contEmptyPad      = 28
	contBlurShrink    = 4
)

var (
	contSwapAnim    = ui.Animation{Duration: 240 * time.Millisecond, Ease: flightEase}
	contCoverAnim   = ui.Animation{Duration: 280 * time.Millisecond, Ease: flightEase}
	contColorAnim   = ui.Animation{Duration: 340 * time.Millisecond, Ease: flightEase, Oklab: true}
	contHoverSpring = webSpring(240*time.Millisecond, 0.14)
	contDeckSpring  = webSpring(420*time.Millisecond, 0.14)
	contProgSpring  = webSpring(360*time.Millisecond, 0.08)
	contFadeAnim    = ui.Animation{Duration: 180 * time.Millisecond, NonMotion: true}
)

type contProgress struct {
	started     bool
	notStarted  bool
	page, pages int
	unread      int
	filled      int // 已读页数（与总页数 pages 一一对应），0 表示不画分段进度条
}

// 页数未知、下一话还没开始时不画空刻度；不写总话数（多个汉化组时不可靠），只写还剩几话。
func progressOf(r homeRead) contProgress {
	t := r.Target
	switch {
	case !t.Started:
		return contProgress{notStarted: true, unread: r.unread}
	case t.Bar:
		page := min(max(0, t.Chapter.LastPage)+1, t.Chapter.Pages)
		return contProgress{started: true, page: page, pages: t.Chapter.Pages, unread: r.unread, filled: page}
	}
	return contProgress{started: true, page: t.Page, unread: r.unread}
}

// 卡片罩子、刻度槽、行底都按文字色取透明度，铺在背景上不发灰。
func contInk(t *ui.Theme, light, dark float32) style.Color {
	if t.Dark {
		return style.RGBA(255, 255, 255, dark)
	}
	return style.RGBA(0, 0, 0, light)
}

func contVeil(t *ui.Theme, a float32) style.Color {
	k := homeCardColor(t)
	k.A = uint8(a * 255)
	return k
}

// continueBlock 在没读过、在载入时也占着位置（卡片可以被移除，整页的报错在 homeNotice）。
func (a *app) continueBlock(p *homePage, w float32) (homeBlock, bool) {
	return homeBlock{body: func() {
		c := ui.Current()
		r, ok := p.current()
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case ok && a.homeStyleOf("continue", contStyles) == "ticket":
			a.contTicket(p, r, w)
		case ok:
			a.contCard(p, r, w)
		case !p.loaded || a.homeHidePending():
			// TODO(mygo 1.0): .Background(homeCardColor(c.Theme())) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(style.Grow(1), style.Radius(chromeR), style.Background(homeCardColor(c.Theme())), style.Align(style.Center), style.Justify(style.Center)).Children(func() { spinner() })
		default:
			a.contEmpty(p, w)
		}
	}}, true
}

func eyebrow(s string) ui.Element {
	return ui.Text(s).Style(style.FontSize(fontSmall), style.FontWeight(600), style.LetterSpacing(1), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
}

type (
	contCoverXKey    struct{}
	contCoverYKey    struct{}
	contCoverWKey    struct{}
	contCoverHKey    struct{}
	contAuraAKey     struct{}
	contAuraBKey     struct{}
	contHoverYKey    struct{}
	contWashKey      struct{}
	contAccentKey    struct{}
	contOnAccentKey  struct{}
	contProgKey      struct{}
	contSpineOpKey   struct{}
	contCaptionOpKey struct{}
	contDeckStateKey struct{}
	contMiniLiftKey  struct{}
	contMiniOpKey    struct{}
)

type contDeckState struct {
	cur, prev, hover int
}

type plainGeo struct {
	pad    float32
	infoW  float32
	cover  coverFrame
	shelfX float32
	shelfW float32
}

func plainGeoFor(w float32, tier contTier, others int) plainGeo {
	switch tier {
	case contCompact:
		return plainGeo{
			pad:   homeCardPad,
			cover: coverFrame{x: max(homeCardPad, w-homeCardPad-contSmallCoverW), y: homeCardPad, w: contSmallCoverW, h: contSmallCoverH, r: coverR},
		}
	case contTwo:
		coverX := max(contPad, w-contPad-contCoverW)
		return plainGeo{
			pad:   contPad,
			infoW: max(coverX-contPad-24, 0),
			cover: coverFrame{x: coverX, y: contPad, w: contCoverW, h: contCoverH, r: coverR},
		}
	default:
		if others <= 0 {
			coverX := max(contPad, w-contPad-contCoverW)
			return plainGeo{
				pad:   contPad,
				infoW: min(max(coverX-contPad-32, 0), contInfoMaxW),
				cover: coverFrame{x: coverX, y: contPad, w: contCoverW, h: contCoverH, r: coverR},
			}
		}
		maxShelfW := float32(others)*contSpineMaxW + float32(others-1)*contSpineGap
		infoW := min(max(float32(math.Round(float64(w)*0.36)), 348), 480)
		rawShelfW := w - 2*contPad - infoW - contColGap - contCoverW - contShelfGap
		if rawShelfW > maxShelfW {
			shelfW := maxShelfW
			shelfX := w - contPad - shelfW
			coverX := shelfX - contShelfGap - contCoverW
			infoW = min(max(coverX-contPad-contColGap, 0), contInfoMaxW)
			return plainGeo{
				pad:    contPad,
				infoW:  infoW,
				cover:  coverFrame{x: coverX, y: contPad, w: contCoverW, h: contCoverH, r: coverR},
				shelfX: shelfX,
				shelfW: shelfW,
			}
		}
		coverX := contPad + infoW + contColGap
		shelfX := coverX + contCoverW + contShelfGap
		return plainGeo{
			pad:    contPad,
			infoW:  infoW,
			cover:  coverFrame{x: coverX, y: contPad, w: contCoverW, h: contCoverH, r: coverR},
			shelfX: shelfX,
			shelfW: max(w-contPad-shelfX, 0),
		}
	}
}

func (a *app) contCard(p *homePage, r homeRead, w float32) {
	c := ui.Current()
	tier := contTierFor(w)
	others := max(len(p.reads)-1, 0)
	g := plainGeoFor(w, tier, others)
	m := a.homeManga(r)
	// TODO(mygo 1.0): .Background(homeCardColor(c.Theme())) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	card := ui.Column().Key("contCard").Style(style.Grow(1), style.Radius(chromeR), style.Overflow(style.Clip), style.Background(homeCardColor(c.Theme())))
	card.Children(func() {
		a.contAura(m, w, g.cover, tier)
		if tier == contThree && others > 0 {
			a.contInfo(p, r, m, g, tier)
			a.contShelfHead(p, g)
			a.contDeck(card, p, g)
			return
		}
		a.contCover(m, g.cover)
		if tier == contCompact {
			a.contCompact(p, r, m, w)
			return
		}
		a.contInfo(p, r, m, g, tier)
	})
}

func contAnimColor(e ui.Element, key any, target style.Color) style.Color {
	c := ui.Current()
	if c.Preferences().ReduceMotion {
		return target
	}
	return e.AnimateColor(key, target, contColorAnim)
}

func contAnimFade(e ui.Element, key any, target float32) float32 {
	c := ui.Current()
	if c.Preferences().ReduceMotion {
		return target
	}
	return e.AnimateTo(key, target, contFadeAnim)
}

func contAuraColors(m *manga, t *ui.Theme) (style.Color, style.Color) {
	if !m.tinted {
		return style.Transparent, style.Transparent
	}
	a1 := float32(pickAlpha(t.Dark, 0.30, 0.22))
	a2 := float32(pickAlpha(t.Dark, 0.16, 0.12))
	if m.palette.ok {
		rgbOf := func(rgb [3]float32, a float32) style.Color {
			return style.RGBA(uint8(rgb[0]*255+0.5), uint8(rgb[1]*255+0.5), uint8(rgb[2]*255+0.5), a)
		}
		return rgbOf(m.palette.colors[2], a1), rgbOf(m.palette.colors[1], a2)
	}
	l := float32(pickAlpha(t.Dark, 0.56, 0.64))
	c1 := hsl(m.hue, min(m.sat+0.2, 0.85), l)
	c1.A = uint8(a1 * 255)
	c2 := hsl(float32(math.Mod(float64(m.hue)+28, 360)), min(m.sat+0.15, 0.8), l)
	c2.A = uint8(a2 * 255)
	return c1, c2
}

// contAura 在封面区身后铺两团收敛的封面色柔光，保持左侧文字区干净通透。
func (a *app) contAura(m *manga, w float32, cov coverFrame, tier contTier) {
	c := ui.Current()
	bg := ui.Box().Key("contAura").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.ZIndex(-1)).IgnoreInput(true)
	c1, c2 := contAuraColors(m, c.Theme())
	a1 := contAnimColor(bg, contAuraAKey{}, c1)
	a2 := contAnimColor(bg, contAuraBKey{}, c2)
	cx := (cov.x + cov.w/2) / max(w, 1)
	cy := (cov.y + cov.h/2) / home.CardH
	r1, r2 := float32(340), float32(260)
	if tier == contCompact {
		r1, r2 = 210, 160
	}
	bg.Children(func() {
		// TODO(mygo 1.0): .RadialGradient(ui.RadialGradient{Center: ui.Point{X: cx, Y: cy}, Radius: r1, Oklab: true, Stops: []ui.GradientStop{{Color: a1, At: 0}, {Color: a1.Alpha(0), At: 1}}}) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.RadialGradient(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), ui.GradientFill(ui.RadialGradient{
			Center: ui.Point{X: cx, Y: cy}, Radius: r1, Oklab: true,
			Stops: []ui.GradientStop{{Color: a1, At: 0}, {Color: a1.Alpha(0), At: 1}},
		}))
		// TODO(mygo 1.0): .RadialGradient(ui.RadialGradient{Center: ui.Point{X: min(cx+0.12, 0.96), Y: min(cy+0.14, 0.92)}, Radius: r2, Oklab: true, Stops: []ui.GradientStop{{Color: a2, At: 0}, {Color: a2.Alpha(0), At: 1}}}) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.RadialGradient(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), ui.GradientFill(ui.RadialGradient{
			Center: ui.Point{X: min(cx+0.12, 0.96), Y: min(cy+0.14, 0.92)}, Radius: r2, Oklab: true,
			Stops: []ui.GradientStop{{Color: a2, At: 0}, {Color: a2.Alpha(0), At: 1}},
		}))
	})
}

// contBackdrop 铺放大、重度模糊的封面，封面身后（左边在 coverX）加一团泛光，最上面盖罩子 veil（票据样式使用）。
func (a *app) contBackdrop(m *manga, w, coverX float32, veil ui.LinearGradient) {
	c := ui.Current()
	t := c.Theme()
	const h = home.CardH
	// Absolute 默认压在兄弟之上，背景要垫到文字下面
	ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.ZIndex(-1), style.Background(homeCardColor(t))).IgnoreInput(true).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if img := a.cover(m); img != nil {
			// 在 1/4 缩小盒中做模糊再放大，每帧模糊位图开销降到 1/16
			blurred := func(x, y, bw, bh, sigma, op float32) {
				sw, sh := bw/contBlurShrink, bh/contBlurShrink
				// TODO(mygo 1.0): an element's transform is attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate, s.Skew…, or s.Pose(s.Transform{…}), or ui.Transforms([]s.Transform{…}) in the order given); painting takes a ui.Matrix (p.Transform)
				ui.Box().Style(style.Position(style.Absolute), style.Left(x+bw/2-sw/2), style.Top(y+bh/2-sh/2), style.Opacity(op)).Size(sw, sh).
					Transform(ui.Scaling(contBlurShrink, contBlurShrink)).Blur(sigma / contBlurShrink).
					Children(func() { ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill)) })
			}
			blurred(-60, -60, w+120, h+120, 64, 1)
			// 封面身后的泛光，让封面附近颜色更浓
			blurred(coverX-56, -40, 340, 424, 56, 0.55)
		}
		// TODO(mygo 1.0): .LinearGradient(ui.LinearGradient{Angle: 118, Stops: []ui.GradientStop{{Color: style.RGBA(255, 255, 255, pickAlpha(t.Dark, 0.05, 0.22)), At: 0}, {Color: style.RGBA(255, 255, 255, 0), At: 0.38}}}) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.LinearGradient(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), ui.GradientFill(ui.LinearGradient{Angle: 118, Stops: []ui.GradientStop{
			{Color: style.RGBA(255, 255, 255, pickAlpha(t.Dark, 0.05, 0.22)), At: 0}, {Color: style.RGBA(255, 255, 255, 0), At: 0.38}}}))
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), ui.GradientFill(veil))
	})
}

// coverFrame 是继续阅读封面的位置和样子；inset > 0 时画成邮票：纸色底、齿孔边，图片内缩 inset、不带圆角。
type coverFrame struct{ x, y, w, h, r, inset float32 }

func (a *app) contCover(m *manga, f coverFrame) {
	c := ui.Current()
	t := c.Theme()
	slot := "continue:" + strconv.Itoa(m.id)
	cover := ui.Box().Key("contCover").Style(style.Position(style.Absolute))
	// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
	cover.Left(cover.AnimateTo(contCoverXKey{}, f.x, homeSlide)).Top(cover.AnimateTo(contCoverYKey{}, f.y, homeSlide))
	cover.Size(cover.AnimateTo(contCoverWKey{}, f.w, homeSlide), cover.AnimateTo(contCoverHKey{}, f.h, homeSlide))
	var lift float32
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if cover.Hovered() {
		lift = -4
	}
	// TODO(mygo 1.0): an element's transform is attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate, s.Skew…, or s.Pose(s.Transform{…}), or ui.Transforms([]s.Transform{…}) in the order given); painting takes a ui.Matrix (p.Transform)
	cover.Transform(ui.Translation(0, cover.AnimateTo(contHoverYKey{}, lift, contHoverSpring)))
	art := func(e ui.Element) ui.Element {
		return e.Clip().Background(style.Palette.Surface).Children(func() {
			if img := a.cover(m); img != nil {
				artBox := ui.Box().Key("contArt:"+strconv.Itoa(m.id)).Style(style.Width(style.Fill), style.Height(style.Fill))
				if !c.Preferences().ReduceMotion {
					// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
					// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
					// TODO(mygo 1.0): ui.Motion is gone: an element enters and exits with the attributes s.Enter(…) and s.Exit(…), animated by ui.Animate(…) (see docs/ui/migration.md#animation)
					artBox.Transition(ui.ElementTransition{Animation: &contCoverAnim, Enter: &ui.Motion{Scale: 1.04}, ExitDuration: -1, Colors: true})
				}
				artBox.Children(func() {
					a.nsfwImage(ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill)), m, false)
				})
			} else if a.coverLoading(m) {
				a.coverShimmer(e)
			}
		})
	}
	// 飞行只换图片那一块，邮票的纸边留在原位
	pic := cover
	if f.inset > 0 {
		cover.Draw(stampPaper(stampPaperColor(t)))
		cover.Children(func() {
			// TODO(mygo 1.0): .Left(f.inset) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Top(f.inset) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Right(f.inset) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Right(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Bottom(f.inset) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Bottom(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			pic = art(ui.Box().Style(style.Position(style.Absolute), style.Left(f.inset), style.Top(f.inset), style.Right(f.inset), style.Bottom(f.inset)))
		})
	} else {
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		art(cover.Radius(f.r))
	}
	from := pic.Bounds()
	a.flyingTo(m, false, slot, pic, coverShadow{})
	// 只给鼠标一个大点的目标，键盘和读屏走「详情」按钮
	cover.OnClick(func() { a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: from, r: f.r}) })
}

func (a *app) contInfo(p *homePage, r homeRead, m *manga, g plainGeo, tier contTier) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	// TODO(mygo 1.0): .Left(g.pad) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Top(g.pad) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Bottom(g.pad) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Bottom(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Width(g.infoW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Position(style.Absolute), style.Left(g.pad), style.Top(g.pad), style.Bottom(g.pad), style.Width(g.infoW), style.Justify(style.SpaceBetween)).Children(func() {
		head := ui.Column().Key("contHead:" + strconv.Itoa(m.id)).Style(style.MinWidth(0))
		if !c.Preferences().ReduceMotion {
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
			// TODO(mygo 1.0): ui.Motion is gone: an element enters and exits with the attributes s.Enter(…) and s.Exit(…), animated by ui.Animate(…) (see docs/ui/migration.md#animation)
			head.Transition(ui.ElementTransition{Animation: &contSwapAnim, Enter: &ui.Motion{Y: 6}, ExitDuration: -1, Colors: true})
		}
		head.Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
				eyebrow(msgs.HomeContinueRead(homeAgo(msgs, r.at, a.now.Unix())))
				ui.Spacer()
				ui.Text(msgs.HomeUnreadChapters(r.unread)).Style(style.FontSize(fontSmall), style.FontWeight(500), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			})
			ui.Text(m.title).Style(style.FontSize(fontPage), style.FontWeight(800), style.SingleLine(true), style.MinWidth(0), style.Margin(8, 0, 0, 0))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if meta := joinDot(r.author, r.sourceName, homeMangaStatus(msgs, r.status)); meta != "" {
				ui.Text(meta).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0), style.Margin(6, 0, 0, 0))
			}
		})
		a.contBookmark(r, m, false)
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			a.contButtons(p, r, m, false)
			if tier == contTwo && len(p.reads) > 1 {
				a.contMinis(p)
			}
		})
	})
}

func (a *app) contCompact(p *homePage, r homeRead, m *manga, w float32) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	ui.Column().Style(style.Grow(1), style.Padding(homeCardPad), style.Justify(style.SpaceBetween), style.MinWidth(0)).Children(func() {
		head := ui.Column().Key("contHead:"+strconv.Itoa(m.id)).Style(style.Height(contSmallCoverH), style.Padding(0, contSmallCoverW+16, 0, 0), style.MinWidth(0))
		if !c.Preferences().ReduceMotion {
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
			// TODO(mygo 1.0): ui.Motion is gone: an element enters and exits with the attributes s.Enter(…) and s.Exit(…), animated by ui.Animate(…) (see docs/ui/migration.md#animation)
			head.Transition(ui.ElementTransition{Animation: &contSwapAnim, Enter: &ui.Motion{Y: 6}, ExitDuration: -1, Colors: true})
		}
		head.Children(func() {
			eyebrow(msgs.HomeContinueRead(homeAgo(msgs, r.at, a.now.Unix()))).Style(style.Margin(2, 0, 0, 0))
			ui.Text(m.title).Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.MaxLines(2), style.MinWidth(0), style.Margin(6, 0, 0, 0))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if meta := joinDot(r.author, homeMangaStatus(msgs, r.status)); meta != "" {
				ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0), style.Margin(4, 0, 0, 0))
			}
			ui.Box().Style(style.Grow(1))
			ui.Text(msgs.HomeUnreadChapters(r.unread)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
		})
		a.contBookmark(r, m, true)
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			a.contButtons(p, r, m, w < contCompactTightW)
			if len(p.reads) > 1 {
				a.contMinis(p)
			}
		})
	})
}

func nextPill(m locales.Messages, r homeRead) string {
	if r.Target.Next {
		return m.HomeNextChapter()
	}
	return ""
}

// contChapter 是章节名一行，pill 不空时前面加一颗封面色胶囊（票据样式使用）。
func (a *app) contChapter(r homeRead, m *manga, big bool, pill string) ui.Element {
	c := ui.Current()
	t := c.Theme()
	accent, _ := coverAccent(m, t)
	row := ui.Row().Style(style.Gap(8), style.Align(style.Center), style.MinWidth(0))
	if big {
		// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
		row.Gap(10)
	}
	return row.Children(func() {
		if pill != "" {
			wash := accent
			wash.A = uint8(pickAlpha(t.Dark, 0.2, 0.14) * 255)
			// TODO(mygo 1.0): .Background(wash) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(style.Height(22), style.Padding(0, 9), style.Radius(11), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(wash)).Children(func() {
				// TODO(mygo 1.0): .TextColor(accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(pill).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(accent), style.SingleLine(true))
			})
		}
		name := ui.Text(r.Target.Chapter.Name).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
		if big {
			// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
			name.FontSize(fontHead)
		}
	})
}

// contSegGeom 按总页数自适应间距与圆角，使有多少页就画多少段且不挤压溢出。
func contSegGeom(w float32, pages int, compact bool) (gap, segW, radius float32) {
	if w <= 0 || pages <= 0 {
		return 0, 0, 0
	}
	if pages == 1 {
		return 0, w, 2
	}
	step := w / float32(pages)
	switch {
	case step >= 10:
		gap, radius = 3, 2
		if compact {
			gap = 2
		}
	case step >= 6:
		gap, radius = 2, 1.5
	case step >= 3.5:
		gap, radius = 1.5, 1
	case step >= 2:
		gap, radius = 1, 0.5
	default:
		gap, radius = min(0.5, step*0.25), 0
	}
	segW = (w - gap*float32(pages-1)) / float32(pages)
	return gap, segW, radius
}

// contBookmark 把章节名、页数和按实际页数分段的进度条收进定高淡封面色书签块，切换状态不让按钮跳动。
func (a *app) contBookmark(r homeRead, m *manga, compact bool) ui.Element {
	c := ui.Current()
	t := c.Theme()
	msgs := locales.In(c.Locale())
	accent, _ := coverAccent(m, t)
	g := progressOf(r)
	h, padV, padH := float32(contBookH), float32(12), float32(16)
	if compact {
		h, padV, padH = contBookCompactH, 10, 12
	}
	box := ui.Column().Key("contBookmark").Style(style.Height(h), style.Padding(padV, padH), style.Radius(rowR), style.Justify(style.Center), style.NoShrink(true))
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	box.Background(contAnimColor(box, contWashKey{}, coverWash(m, t)))
	return box.Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if pill := nextPill(msgs, r); pill != "" {
					wash := accent
					wash.A = uint8(pickAlpha(t.Dark, 0.22, 0.14) * 255)
					// TODO(mygo 1.0): .Background(wash) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Row().Style(style.Height(20), style.Padding(0, 8), style.Radius(10), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(wash)).Children(func() {
						// TODO(mygo 1.0): .TextColor(accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(pill).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(accent), style.SingleLine(true))
					})
				}
				ch := ui.Text(r.Target.Chapter.Name).Style(style.FontSize(fontTitle), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0))
				if compact {
					// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
					ch.FontSize(fontBody)
				}
			})
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case g.pages > 0:
				ui.Text(msgs.HomePageCount(g.page, g.pages)).Style(style.FontSize(fontBody), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			case g.notStarted:
				// TODO(mygo 1.0): .TextColor(accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(msgs.HomeNotStarted()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(accent), style.SingleLine(true), style.NoShrink(true))
			}
		})

		subMargin := float32(10)
		if compact {
			subMargin = 8
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case g.filled > 0:
			barH := float32(contTickH)
			if compact {
				barH = contTickCompactH
			}
			ui.Row().Style(style.Margin(subMargin, 0, 0, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
				bar := ui.Box().Key("contSegBar").Style(style.Grow(1), style.Height(barH)).Label(msgs.HomeReadPageOf(g.page, g.pages))
				// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
				frac := bar.AnimateTo(contProgKey{}, float32(g.page)/float32(g.pages), contProgSpring)
				barAccent := contAnimColor(bar, contAccentKey{}, accent)
				track := contInk(t, 0.12, 0.16)
				pages := g.pages
				bar.Draw(func(p *ui.Painter, rc ui.Rect) {
					gap, segW, radius := contSegGeom(rc.W, pages, compact)
					if segW <= 0 {
						return
					}
					lit := frac * float32(pages)
					for i := range pages {
						k := track.Mix(barAccent, min(max(lit-float32(i), 0), 1))
						p.Fill(ui.Rect{X: rc.X + float32(i)*(segW+gap), Y: rc.Y, W: segW, H: rc.H}, k, radius)
					}
				})
				pct := int(math.Round(float64(r.Target.Pct * 100)))
				ui.Text(strconv.Itoa(pct)+"%").Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			})
		case g.started:
			ui.Text(msgs.HomePageAndUnknown(g.page)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0), style.Margin(subMargin, 0, 0, 0))
		default:
			ui.Text(msgs.HomeChapterNotStarted()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0), style.Margin(subMargin, 0, 0, 0))
		}
	})
}

// contButtons 是「继续阅读」主按钮和「详情」，常规与票据共用；tight 时主按钮省掉播放图标。
func (a *app) contButtons(p *homePage, r homeRead, m *manga, tight bool) {
	c := ui.Current()
	t := c.Theme()
	msgs := locales.In(c.Locale())
	accent, on := coverAccent(m, t)
	ch := r.Target.Chapter
	next := "other"
	if r.Target.Next {
		next = "next"
	}
	label := msgs.HomeContinueAction(next, m.title, ch.Name)
	goOn := ui.ButtonBase().Key("continue").Label(label).Style(style.Height(ctrlH), style.Padding(0, 18, 0, 16), style.Gap(8), style.Radius(ctrlR), style.NoShrink(true))
	animAccent := contAnimColor(goOn, contAccentKey{}, accent)
	animOn := contAnimColor(goOn, contOnAccentKey{}, on)
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	goOn.Background(animAccent).Children(func() {
		if !tight {
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			animIcon(iconPlay, 14, iconAnimOpts{Hovered: goOn.Hovered(), Color: animOn})
		}
		// TODO(mygo 1.0): .TextColor(animOn) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(msgs.CommonContinueReading()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(animOn), style.SingleLine(true))
	})
	goOn.OnClick(func() { a.homeContinue(p, r) })
	a.entryAt(entryKey(entryHome, m.id), goOn, ctrlR)
	glassButton(ui.ButtonBase().Key("detail").Label(msgs.HomeMangaDetails(m.title)).Style(style.Height(ctrlH), style.Padding(0, 14), style.Radius(ctrlR), style.NoShrink(true)), t, false).
		Children(func() { ui.Text(msgs.HomeDetails()).Style(style.FontSize(fontBody), style.SingleLine(true)) }).
		OnClick(func() { a.openDetailFrom(m, sectionHome) })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if p.readsCut {
		note := msgs.HomeContinueWindow(strconv.Itoa(backend.RecentReadsLimit))
		ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Shrink(1), style.MinWidth(0)).Tooltip(note)
	}
}

// 也在读缩成一排小封面靠右（不含当前这部），悬停微抬。
func (a *app) contMinis(p *homePage) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	cur := p.cur % len(p.reads)
	ui.Row().Style(style.Height(ctrlH), style.Gap(6), style.Align(style.End), style.Grow(1), style.NoShrink(true), style.Justify(style.End)).Label(msgs.HomeAlsoReading()).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, x := range p.reads {
			if i == cur {
				continue
			}
			m := a.homeManga(x)
			b := ui.ButtonBase().Key("mini:"+strconv.Itoa(m.id)).Label(msgs.HomeSwitchManga(m.title)).Tooltip(m.title).
				Size(contMiniW, contMiniH).Style(style.Radius(miniR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
			var lift float32
			op := float32(0.78)
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if b.Hovered() {
				lift, op = -3, 1
			}
			// TODO(mygo 1.0): an element's transform is attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate, s.Skew…, or s.Pose(s.Transform{…}), or ui.Transforms([]s.Transform{…}) in the order given); painting takes a ui.Matrix (p.Transform)
			// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
			b.Transform(ui.Translation(0, b.AnimateTo(contMiniLiftKey{}, lift, contHoverSpring)))
			// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
			b.Style(ui.LiveOpacity(contAnimFade(b, contMiniOpKey{}, op)))
			b.Children(func() { a.contThumb(b, m) })
			b.OnClick(func() { p.cur = i })
		}
	})
}

func (a *app) contThumb(box ui.Element, m *manga) {
	a.coverArt(box, m, false)
}

func contSpineRects(g plainGeo, otherIDs []int, hoverID int) map[int]ui.Rect {
	n := len(otherIDs)
	if n == 0 {
		return nil
	}
	spineY := g.pad + contShelfHeadH
	spineH := max(home.CardH-g.pad-spineY, 0)
	avail := max(g.shelfW-contSpineGap*float32(n-1), 0)
	hoverIdx := -1
	for i, id := range otherIDs {
		if id == hoverID {
			hoverIdx = i
			break
		}
	}
	out := make(map[int]ui.Rect, n)
	x := g.shelfX
	if n == 1 || hoverIdx < 0 || avail/float32(n) >= contSpineMaxW-0.5 {
		sw := min(avail/float32(n), contSpineMaxW)
		for _, id := range otherIDs {
			out[id] = ui.Rect{X: x, Y: spineY, W: sw, H: spineH}
			x += sw + contSpineGap
		}
		return out
	}
	hw := min(avail*1.32/(float32(n-1)+1.32), contSpineMaxW)
	ow := (avail - hw) / float32(n-1)
	for i, id := range otherIDs {
		sw := ow
		if i == hoverIdx {
			sw = hw
		}
		out[id] = ui.Rect{X: x, Y: spineY, W: sw, H: spineH}
		x += sw + contSpineGap
	}
	return out
}

func (a *app) contShelfHead(p *homePage, g plainGeo) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	at := p.cur % len(p.reads)
	// TODO(mygo 1.0): .Left(g.shelfX) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Top(g.pad) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Width(g.shelfW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Position(style.Absolute), style.Left(g.shelfX), style.Top(g.pad), style.Width(g.shelfW), style.Align(style.Baseline)).Label(msgs.HomeAlsoReading()).Children(func() {
		eyebrow(msgs.HomeAlsoReading())
		ui.Spacer()
		ui.Text(strconv.Itoa(at+1)+" / "+strconv.Itoa(len(p.reads))).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
	})
}

// contDeck 把主封面与「也在读」书脊收进同一套定位层，点右侧书脊时飞入中间主位，原主封飞回书脊。
func (a *app) contDeck(card ui.Element, p *homePage, g plainGeo) {
	c := ui.Current()
	t := c.Theme()
	msgs := locales.In(c.Locale())
	at := p.cur % len(p.reads)
	curID := a.homeManga(p.reads[at]).id
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	st := ui.Local(card, contDeckStateKey{}, func() contDeckState { return contDeckState{} })
	if st.cur != 0 && st.cur != curID {
		st.prev = st.cur
	}
	st.cur = curID
	if st.hover == curID {
		st.hover = 0
	}
	otherIDs := make([]int, 0, len(p.reads)-1)
	for i, x := range p.reads {
		if i != at {
			otherIDs = append(otherIDs, a.homeManga(x).id)
		}
	}
	rects := contSpineRects(g, otherIDs, st.hover)
	nextHover := 0
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for i, x := range p.reads {
		m := a.homeManga(x)
		isHero := i == at
		tx, ty, tw, th := g.cover.x, g.cover.y, g.cover.w, g.cover.h
		if !isHero {
			rc := rects[m.id]
			tx, ty, tw, th = rc.X, rc.Y, rc.W, rc.H
		}
		item := ui.Box().Key("contDeck:" + strconv.Itoa(m.id)).Style(style.Position(style.Absolute))
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		ax := item.AnimateTo(contCoverXKey{}, tx, contDeckSpring)
		ay := item.AnimateTo(contCoverYKey{}, ty, contDeckSpring)
		aw := item.AnimateTo(contCoverWKey{}, tw, contDeckSpring)
		ah := item.AnimateTo(contCoverHKey{}, th, contDeckSpring)
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Clip is an attribute now: put s.Clip(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
		item.Left(ax).Top(ay).Size(aw, ah).Radius(coverR).Clip().Background(style.Palette.Surface)
		switch {
		case isHero:
			// TODO(mygo 1.0): .ZIndex is an attribute now: put s.ZIndex(…) in the element's Style, given a signal or a function of the state
			item.ZIndex(3)
		case m.id == st.prev:
			// TODO(mygo 1.0): .ZIndex is an attribute now: put s.ZIndex(…) in the element's Style, given a signal or a function of the state
			item.ZIndex(2)
		default:
			// TODO(mygo 1.0): .ZIndex is an attribute now: put s.ZIndex(…) in the element's Style, given a signal or a function of the state
			item.ZIndex(1)
		}
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		hovered := item.Hovered()
		var btnHovered bool
		targetCap := float32(1)
		if isHero {
			targetCap = 0
		}
		capOp := contAnimFade(item, contCaptionOpKey{}, targetCap)
		item.Children(func() {
			a.contThumb(item, m)
			if capOp > 0.01 {
				// TODO(mygo 1.0): .Opacity(capOp) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Opacity(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Opacity(capOp)).IgnoreInput(true).Children(func() {
					ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(136), ui.GradientFill(ui.LinearGradient{
						Angle: 180,
						Stops: []ui.GradientStop{
							{Color: style.Transparent, At: 0},
							{Color: style.RGBA(0, 0, 0, 0.42), At: 0.45},
							{Color: style.RGBA(0, 0, 0, 0.86), At: 1},
						},
					}))
					ui.Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Padding(8), style.Gap(2)).Children(func() {
						ui.Text(m.title).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.RGB(255, 255, 255)), style.MaxLines(2), style.MinWidth(0))
						ui.Text(x.Target.Chapter.Name).Style(style.FontSize(fontSmall), style.TextColor(style.RGBA(255, 255, 255, 0.78)), style.SingleLine(true), style.MinWidth(0))
						if x.Target.Bar {
							ui.Row().Style(style.Height(3), style.Radius(1.5), style.Overflow(style.Clip), style.Margin(4, 0, 0, 0), style.Background(style.RGBA(255, 255, 255, 0.25))).Children(func() {
								// TODO(mygo 1.0): .Grow(max(x.Target.Pct, 0.05)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Box().Style(style.Grow(max(x.Target.Pct, 0.05)), style.Basis(0), style.Background(style.RGBA(255, 255, 255, 0.92)))
								// TODO(mygo 1.0): .Grow(max(1-x.Target.Pct, 0)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Box().Style(style.Grow(max(1-x.Target.Pct, 0)), style.Basis(0))
							})
						}
					})
				})
			}
			if !isHero {
				btn := ui.ButtonBase().Key("spineBtn").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).
					Label(msgs.HomeSwitchManga(m.title)).Tooltip(m.title)
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				btnHovered = btn.Hovered()
				btn.OnClick(func() { p.cur = i })
			}
		})
		hovered = hovered || btnHovered
		if !isHero && hovered {
			nextHover = m.id
		}
		var lift float32
		if hovered {
			lift = -4
		}
		// TODO(mygo 1.0): an element's transform is attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate, s.Skew…, or s.Pose(s.Transform{…}), or ui.Transforms([]s.Transform{…}) in the order given); painting takes a ui.Matrix (p.Transform)
		item.Transform(ui.Translation(0, item.AnimateTo(contHoverYKey{}, lift, contHoverSpring)))
		targetOp := float32(1)
		if !isHero && !hovered {
			targetOp = float32(pickAlpha(t.Dark, 0.90, 0.94))
		}
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		item.Style(ui.LiveOpacity(contAnimFade(item, contSpineOpKey{}, targetOp)))
		if isHero {
			slot := "continue:" + strconv.Itoa(m.id)
			from := item.Bounds()
			a.flyingTo(m, false, slot, item, coverShadow{})
			item.OnClick(func() { a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: from, r: coverR}) })
		}
	}
	if nextHover != st.hover {
		st.hover = nextHover
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		c.Invalidate()
	}
}

func (a *app) homeContinue(p *homePage, r homeRead) {
	if p.opening != 0 {
		return
	}
	p.opening, p.editing = r.Target.Chapter.ID, false
	m := a.homeManga(r)
	a.readChapterByID(m, r.Target.Chapter.ID, entryKey(entryHome, m.id), func() { p.opening = 0 })
}

// 没读过时是实底卡片，右边叠三张空封面示意。
func (a *app) contEmpty(p *homePage, w float32) {
	c := ui.Current()
	t := c.Theme()
	msgs := locales.In(c.Locale())
	title, hint := msgs.HomeStartTitle(), msgs.HomeStartHint()
	if p.anyRead {
		title, hint = msgs.HomeCaughtUpTitle(), msgs.HomeCaughtUpHint()
	}
	gw, gh, right, textW := float32(150), float32(200), float32(100), min(460, w-2*contEmptyPad-260)
	if contTierFor(w) == contCompact {
		gw, gh, right, textW = 84, 112, 32, w-2*contEmptyPad-140
	}
	ui.Column().Style(style.Grow(1), style.Radius(chromeR), style.Background(homeCardColor(t)), style.Padding(contEmptyPad), style.Gap(8)).Children(func() {
		// TODO(mygo 1.0): .Top((home.CardH - gh) / 2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Position(style.Absolute), style.Right(right), style.Top((home.CardH-gh)/2)).Size(gw, gh).IgnoreInput(true).Children(func() {
			ghost := contInk(t, 0.04, 0.05)
			// TODO(mygo 1.0): .Background(ghost) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): an element's transform is attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate, s.Skew…, or s.Pose(s.Transform{…}), or ui.Transforms([]s.Transform{…}) in the order given); painting takes a ui.Matrix (p.Transform)
			ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Radius(coverR), style.Background(ghost)).
				Transform(ui.Rotation(-7).Then(ui.Translation(-0.46*gw, 0)))
			// TODO(mygo 1.0): .Background(ghost) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Radius(coverR), style.Background(ghost)).
				Transform(ui.Rotation(7).Then(ui.Translation(0.46*gw, 0)))
			// TODO(mygo 1.0): .Background(contInk(t, 0.07, 0.08)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Radius(coverR), style.Background(contInk(t, 0.07, 0.08)))
		})
		eyebrow(msgs.CommonContinueReading())
		ui.Text(title).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
		// TODO(mygo 1.0): .MaxWidth(max(textW, 0)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(hint).Style(style.FontSize(fontBody), style.LineHeight(1.6), style.TextColor(style.Palette.TextMuted), style.MaxWidth(max(textW, 0)))
		ui.Box().Style(style.Grow(1))
		ui.Row().Style(style.Gap(10)).Children(func() {
			solidFace(ui.ButtonBase().Key("toLibrary").Label(msgs.HomeGoLibrary()).Style(style.Height(ctrlH), style.Padding(0, 18), style.Radius(ctrlR)), style.Palette.Accent, ctrlR).
				Children(func() {
					ui.Text(msgs.HomeGoLibrary()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
				}).
				OnClick(func() { a.goTo(sectionLib) })
			glassButton(ui.ButtonBase().Key("toBrowse").Label(msgs.HomeBrowseSources()).Style(style.Height(ctrlH), style.Padding(0, 14), style.Radius(ctrlR)), t, false).
				Children(func() { ui.Text(msgs.HomeBrowseSources()).Style(style.FontSize(fontBody), style.SingleLine(true)) }).
				OnClick(func() { a.goTo(sectionBrowse) })
		})
	})
}
