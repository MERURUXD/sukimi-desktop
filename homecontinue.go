package main

import (
	"math"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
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
func contInk(t *ui.Theme, light, dark float32) ui.Color {
	if t.Dark {
		return ui.RGBA(255, 255, 255, dark)
	}
	return ui.RGBA(0, 0, 0, light)
}

func contVeil(t *ui.Theme, a float32) ui.Color {
	k := homeCardColor(t)
	k.A = uint8(a * 255)
	return k
}

// continueBlock 在没读过、在载入时也占着位置（卡片可以被移除，整页的报错在 homeNotice）。
func (a *app) continueBlock(p *homePage, w float32) (homeBlock, bool) {
	return homeBlock{body: func(c *ui.Context) {
		r, ok := p.current()
		switch {
		case ok && a.homeStyleOf("continue", contStyles) == "ticket":
			a.contTicket(c, p, r, w)
		case ok:
			a.contCard(c, p, r, w)
		case !p.loaded || a.homeHidePending():
			ui.Column(c).Grow(1).Radius(chromeR).Background(homeCardColor(c.Theme())).Center().Children(func() { ui.Spinner(c) })
		default:
			a.contEmpty(c, p, w)
		}
	}}, true
}

func eyebrow(c *ui.Context, s string) ui.Element {
	return ui.Text(c, s).FontSize(fontSmall).FontWeight(600).LetterSpacing(1).TextColor(c.Theme().TextMuted).SingleLine()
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

func (a *app) contCard(c *ui.Context, p *homePage, r homeRead, w float32) {
	tier := contTierFor(w)
	others := max(len(p.reads)-1, 0)
	g := plainGeoFor(w, tier, others)
	m := a.homeManga(r)
	card := ui.Column(c.Key("contCard")).Grow(1).Radius(chromeR).Clip().Background(homeCardColor(c.Theme()))
	card.Children(func() {
		a.contAura(c, m, w, g.cover, tier)
		if tier == contThree && others > 0 {
			a.contInfo(c, p, r, m, g, tier)
			a.contShelfHead(c, p, g)
			a.contDeck(c, card, p, g)
			return
		}
		a.contCover(c, m, g.cover)
		if tier == contCompact {
			a.contCompact(c, p, r, m, w)
			return
		}
		a.contInfo(c, p, r, m, g, tier)
	})
}

func contAnimColor(c *ui.Context, e ui.Element, key any, target ui.Color) ui.Color {
	if c.Preferences().ReduceMotion {
		return target
	}
	return e.AnimateColor(key, target, contColorAnim)
}

func contAnimFade(c *ui.Context, e ui.Element, key any, target float32) float32 {
	if c.Preferences().ReduceMotion {
		return target
	}
	return e.AnimateTo(key, target, contFadeAnim)
}

func contAuraColors(m *manga, t *ui.Theme) (ui.Color, ui.Color) {
	if !m.tinted {
		return ui.Transparent, ui.Transparent
	}
	a1 := float32(pickAlpha(t.Dark, 0.30, 0.22))
	a2 := float32(pickAlpha(t.Dark, 0.16, 0.12))
	if m.palette.ok {
		rgbOf := func(rgb [3]float32, a float32) ui.Color {
			return ui.RGBA(uint8(rgb[0]*255+0.5), uint8(rgb[1]*255+0.5), uint8(rgb[2]*255+0.5), a)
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
func (a *app) contAura(c *ui.Context, m *manga, w float32, cov coverFrame, tier contTier) {
	bg := ui.Box(c.Key("contAura")).Absolute().Top(0).Left(0).Right(0).Bottom(0).ZIndex(-1).IgnoreInput(true)
	c1, c2 := contAuraColors(m, c.Theme())
	a1 := contAnimColor(c, bg, contAuraAKey{}, c1)
	a2 := contAnimColor(c, bg, contAuraBKey{}, c2)
	cx := (cov.x + cov.w/2) / max(w, 1)
	cy := (cov.y + cov.h/2) / home.CardH
	r1, r2 := float32(340), float32(260)
	if tier == contCompact {
		r1, r2 = 210, 160
	}
	bg.Children(func() {
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).RadialGradient(ui.RadialGradient{
			Center: ui.Point{X: cx, Y: cy}, Radius: r1, Oklab: true,
			Stops: []ui.GradientStop{{Color: a1, At: 0}, {Color: a1.Alpha(0), At: 1}},
		})
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).RadialGradient(ui.RadialGradient{
			Center: ui.Point{X: min(cx+0.12, 0.96), Y: min(cy+0.14, 0.92)}, Radius: r2, Oklab: true,
			Stops: []ui.GradientStop{{Color: a2, At: 0}, {Color: a2.Alpha(0), At: 1}},
		})
	})
}

// contBackdrop 铺放大、重度模糊的封面，封面身后（左边在 coverX）加一团泛光，最上面盖罩子 veil（票据样式使用）。
func (a *app) contBackdrop(c *ui.Context, m *manga, w, coverX float32, veil ui.LinearGradient) {
	t := c.Theme()
	const h = home.CardH
	// Absolute 默认压在兄弟之上，背景要垫到文字下面
	ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).ZIndex(-1).IgnoreInput(true).Background(homeCardColor(t)).Children(func() {
		if img := a.cover(m); img != nil {
			// 在 1/4 缩小盒中做模糊再放大，每帧模糊位图开销降到 1/16
			blurred := func(x, y, bw, bh, sigma, op float32) {
				sw, sh := bw/contBlurShrink, bh/contBlurShrink
				ui.Box(c).Absolute().Left(x+bw/2-sw/2).Top(y+bh/2-sh/2).Size(sw, sh).
					Transform(ui.Scaling(contBlurShrink, contBlurShrink)).Blur(sigma / contBlurShrink).Opacity(op).
					Children(func() { ui.Image(c, img).Fill().Fit(ui.Cover) })
			}
			blurred(-60, -60, w+120, h+120, 64, 1)
			// 封面身后的泛光，让封面附近颜色更浓
			blurred(coverX-56, -40, 340, 424, 56, 0.55)
		}
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).LinearGradient(ui.LinearGradient{Angle: 118, Stops: []ui.GradientStop{
			{Color: ui.RGBA(255, 255, 255, pickAlpha(t.Dark, 0.05, 0.22)), At: 0}, {Color: ui.RGBA(255, 255, 255, 0), At: 0.38}}})
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).LinearGradient(veil)
	})
}

// coverFrame 是继续阅读封面的位置和样子；inset > 0 时画成邮票：纸色底、齿孔边，图片内缩 inset、不带圆角。
type coverFrame struct{ x, y, w, h, r, inset float32 }

func (a *app) contCover(c *ui.Context, m *manga, f coverFrame) {
	t := c.Theme()
	slot := "continue:" + strconv.Itoa(m.id)
	cover := ui.Box(c.Key("contCover")).Absolute()
	cover.Left(cover.AnimateTo(contCoverXKey{}, f.x, homeSlide)).Top(cover.AnimateTo(contCoverYKey{}, f.y, homeSlide))
	cover.Size(cover.AnimateTo(contCoverWKey{}, f.w, homeSlide), cover.AnimateTo(contCoverHKey{}, f.h, homeSlide))
	var lift float32
	if cover.Hovered() {
		lift = -4
	}
	cover.Transform(ui.Translation(0, cover.AnimateTo(contHoverYKey{}, lift, contHoverSpring)))
	art := func(e ui.Element) ui.Element {
		return e.Clip().Background(t.Surface).Children(func() {
			if img := a.cover(m); img != nil {
				artBox := ui.Box(c.Key("contArt:" + strconv.Itoa(m.id))).Fill()
				if !c.Preferences().ReduceMotion {
					artBox.Transition(ui.ElementTransition{Animation: &contCoverAnim, Enter: &ui.Motion{Scale: 1.04}, ExitDuration: -1, Colors: true})
				}
				artBox.Children(func() { a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, false) })
			} else if a.coverLoading(m) {
				a.coverShimmer(c, e)
			}
		})
	}
	// 飞行只换图片那一块，邮票的纸边留在原位
	pic := cover
	if f.inset > 0 {
		cover.Draw(stampPaper(stampPaperColor(t)))
		cover.Children(func() {
			pic = art(ui.Box(c).Absolute().Left(f.inset).Top(f.inset).Right(f.inset).Bottom(f.inset))
		})
	} else {
		art(cover.Radius(f.r))
	}
	from := pic.Bounds()
	a.flyingTo(m, false, slot, pic, coverShadow{})
	// 只给鼠标一个大点的目标，键盘和读屏走「详情」按钮
	cover.OnClick(func() { a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: from, r: f.r}) })
}

func (a *app) contInfo(c *ui.Context, p *homePage, r homeRead, m *manga, g plainGeo, tier contTier) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	ui.Column(c).Absolute().Left(g.pad).Top(g.pad).Bottom(g.pad).Width(g.infoW).Justify(ui.SpaceBetween).Children(func() {
		head := ui.Column(c.Key("contHead:" + strconv.Itoa(m.id))).MinWidth(0)
		if !c.Preferences().ReduceMotion {
			head.Transition(ui.ElementTransition{Animation: &contSwapAnim, Enter: &ui.Motion{Y: 6}, ExitDuration: -1, Colors: true})
		}
		head.Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
				eyebrow(c, msgs.HomeContinueRead(homeAgo(msgs, r.at, a.now.Unix())))
				ui.Spacer(c)
				ui.Text(c, msgs.HomeUnreadChapters(r.unread)).FontSize(fontSmall).FontWeight(500).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().Shrink(0)
			})
			ui.Text(c, m.title).FontSize(fontPage).FontWeight(800).SingleLine().MinWidth(0).Margin(8, 0, 0, 0)
			if meta := joinDot(r.author, r.sourceName, homeMangaStatus(msgs, r.status)); meta != "" {
				ui.Text(c, meta).FontSize(fontBody).TextColor(t.TextMuted).SingleLine().MinWidth(0).Margin(6, 0, 0, 0)
			}
		})
		a.contBookmark(c, r, m, false)
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			a.contButtons(c, p, r, m, false)
			if tier == contTwo && len(p.reads) > 1 {
				a.contMinis(c, p)
			}
		})
	})
}

func (a *app) contCompact(c *ui.Context, p *homePage, r homeRead, m *manga, w float32) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	ui.Column(c).Grow(1).Padding(homeCardPad).Justify(ui.SpaceBetween).MinWidth(0).Children(func() {
		head := ui.Column(c.Key("contHead:"+strconv.Itoa(m.id))).Height(contSmallCoverH).Padding(0, contSmallCoverW+16, 0, 0).MinWidth(0)
		if !c.Preferences().ReduceMotion {
			head.Transition(ui.ElementTransition{Animation: &contSwapAnim, Enter: &ui.Motion{Y: 6}, ExitDuration: -1, Colors: true})
		}
		head.Children(func() {
			eyebrow(c, msgs.HomeContinueRead(homeAgo(msgs, r.at, a.now.Unix()))).Margin(2, 0, 0, 0)
			ui.Text(c, m.title).FontSize(fontHead).Bold().Wrap().MaxLines(2).MinWidth(0).Margin(6, 0, 0, 0)
			if meta := joinDot(r.author, homeMangaStatus(msgs, r.status)); meta != "" {
				ui.Text(c, meta).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0).Margin(4, 0, 0, 0)
			}
			ui.Box(c).Grow(1)
			ui.Text(c, msgs.HomeUnreadChapters(r.unread)).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().MinWidth(0)
		})
		a.contBookmark(c, r, m, true)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			a.contButtons(c, p, r, m, w < contCompactTightW)
			if len(p.reads) > 1 {
				a.contMinis(c, p)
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
func (a *app) contChapter(c *ui.Context, r homeRead, m *manga, big bool, pill string) ui.Element {
	t := c.Theme()
	accent, _ := coverAccent(m, t)
	row := ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0)
	if big {
		row.Gap(10)
	}
	return row.Children(func() {
		if pill != "" {
			wash := accent
			wash.A = uint8(pickAlpha(t.Dark, 0.2, 0.14) * 255)
			ui.Row(c).Height(22).Padding(0, 9).Radius(11).Center().Shrink(0).Background(wash).Children(func() {
				ui.Text(c, pill).FontSize(fontSmall).FontWeight(600).TextColor(accent).SingleLine()
			})
		}
		name := ui.Text(c, r.Target.Chapter.Name).FontSize(fontBody).FontWeight(500).SingleLine().MinWidth(0)
		if big {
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
func (a *app) contBookmark(c *ui.Context, r homeRead, m *manga, compact bool) ui.Element {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	accent, _ := coverAccent(m, t)
	g := progressOf(r)
	h, padV, padH := float32(contBookH), float32(12), float32(16)
	if compact {
		h, padV, padH = contBookCompactH, 10, 12
	}
	box := ui.Column(c.Key("contBookmark")).Height(h).Padding(padV, padH).Radius(rowR).Justify(ui.Center).Shrink(0)
	box.Background(contAnimColor(c, box, contWashKey{}, coverWash(m, t)))
	return box.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
				if pill := nextPill(msgs, r); pill != "" {
					wash := accent
					wash.A = uint8(pickAlpha(t.Dark, 0.22, 0.14) * 255)
					ui.Row(c).Height(20).Padding(0, 8).Radius(10).Center().Shrink(0).Background(wash).Children(func() {
						ui.Text(c, pill).FontSize(fontSmall).FontWeight(600).TextColor(accent).SingleLine()
					})
				}
				ch := ui.Text(c, r.Target.Chapter.Name).FontSize(fontTitle).FontWeight(600).SingleLine().MinWidth(0)
				if compact {
					ch.FontSize(fontBody)
				}
			})
			switch {
			case g.pages > 0:
				ui.Text(c, msgs.HomePageCount(g.page, g.pages)).FontSize(fontBody).FontWeight(600).FontFeatures("tnum").SingleLine().Shrink(0)
			case g.notStarted:
				ui.Text(c, msgs.HomeNotStarted()).FontSize(fontSmall).FontWeight(600).TextColor(accent).SingleLine().Shrink(0)
			}
		})

		subMargin := float32(10)
		if compact {
			subMargin = 8
		}
		switch {
		case g.filled > 0:
			barH := float32(contTickH)
			if compact {
				barH = contTickCompactH
			}
			ui.Row(c).Margin(subMargin, 0, 0, 0).Gap(8).AlignItems(ui.Center).Children(func() {
				bar := ui.Box(c.Key("contSegBar")).Grow(1).Height(barH).Label(msgs.HomeReadPageOf(g.page, g.pages))
				frac := bar.AnimateTo(contProgKey{}, float32(g.page)/float32(g.pages), contProgSpring)
				barAccent := contAnimColor(c, bar, contAccentKey{}, accent)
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
				ui.Text(c, strconv.Itoa(pct)+"%").FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().Shrink(0)
			})
		case g.started:
			ui.Text(c, msgs.HomePageAndUnknown(g.page)).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().MinWidth(0).Margin(subMargin, 0, 0, 0)
		default:
			ui.Text(c, msgs.HomeChapterNotStarted()).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0).Margin(subMargin, 0, 0, 0)
		}
	})
}

// contButtons 是「继续阅读」主按钮和「详情」，常规与票据共用；tight 时主按钮省掉播放图标。
func (a *app) contButtons(c *ui.Context, p *homePage, r homeRead, m *manga, tight bool) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	accent, on := coverAccent(m, t)
	ch := r.Target.Chapter
	next := "other"
	if r.Target.Next {
		next = "next"
	}
	label := msgs.HomeContinueAction(next, m.title, ch.Name)
	goOn := ui.ButtonBase(c.Key("continue")).Label(label).Height(ctrlH).Padding(0, 18, 0, 16).Gap(8).Radius(ctrlR).Shrink(0)
	animAccent := contAnimColor(c, goOn, contAccentKey{}, accent)
	animOn := contAnimColor(c, goOn, contOnAccentKey{}, on)
	goOn.Background(animAccent).Children(func() {
		if !tight {
			animIcon(c, iconPlay, 14, iconAnimOpts{Hovered: goOn.Hovered(), Color: animOn})
		}
		ui.Text(c, msgs.CommonContinueReading()).FontSize(fontBody).FontWeight(600).TextColor(animOn).SingleLine()
	})
	goOn.OnClick(func() { a.homeContinue(p, r) })
	a.entryAt(entryKey(entryHome, m.id), goOn, ctrlR)
	glassButton(ui.ButtonBase(c.Key("detail")).Label(msgs.HomeMangaDetails(m.title)).Height(ctrlH).Padding(0, 14).Radius(ctrlR).Shrink(0), t, false).
		Children(func() { ui.Text(c, msgs.HomeDetails()).FontSize(fontBody).SingleLine() }).
		OnClick(func() { a.openDetailFrom(m, sectionHome) })
	if p.readsCut {
		note := msgs.HomeContinueWindow(strconv.Itoa(backend.RecentReadsLimit))
		ui.Text(c, note).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0).Tooltip(note)
	}
}

// 也在读缩成一排小封面靠右（不含当前这部），悬停微抬。
func (a *app) contMinis(c *ui.Context, p *homePage) {
	msgs := locales.In(c.Locale())
	cur := p.cur % len(p.reads)
	ui.Row(c).Height(ctrlH).Gap(6).AlignItems(ui.End).Grow(1).Shrink(0).Justify(ui.End).Label(msgs.HomeAlsoReading()).Children(func() {
		for i, x := range p.reads {
			if i == cur {
				continue
			}
			m := a.homeManga(x)
			b := ui.ButtonBase(c.Key("mini:"+strconv.Itoa(m.id))).Label(msgs.HomeSwitchManga(m.title)).Tooltip(m.title).
				Size(contMiniW, contMiniH).Radius(miniR).Clip().Background(c.Theme().Surface)
			var lift float32
			op := float32(0.78)
			if b.Hovered() {
				lift, op = -3, 1
			}
			b.Transform(ui.Translation(0, b.AnimateTo(contMiniLiftKey{}, lift, contHoverSpring)))
			b.Opacity(contAnimFade(c, b, contMiniOpKey{}, op))
			b.Children(func() { a.contThumb(c, b, m) })
			b.OnClick(func() { p.cur = i })
		}
	})
}

func (a *app) contThumb(c *ui.Context, box ui.Element, m *manga) {
	a.coverArt(c, box, m, false)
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

func (a *app) contShelfHead(c *ui.Context, p *homePage, g plainGeo) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	at := p.cur % len(p.reads)
	ui.Row(c).Absolute().Left(g.shelfX).Top(g.pad).Width(g.shelfW).AlignItems(ui.Baseline).Label(msgs.HomeAlsoReading()).Children(func() {
		eyebrow(c, msgs.HomeAlsoReading())
		ui.Spacer(c)
		ui.Text(c, strconv.Itoa(at+1)+" / "+strconv.Itoa(len(p.reads))).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
	})
}

// contDeck 把主封面与「也在读」书脊收进同一套定位层，点右侧书脊时飞入中间主位，原主封飞回书脊。
func (a *app) contDeck(c *ui.Context, card ui.Element, p *homePage, g plainGeo) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	at := p.cur % len(p.reads)
	curID := a.homeManga(p.reads[at]).id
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
	for i, x := range p.reads {
		m := a.homeManga(x)
		isHero := i == at
		tx, ty, tw, th := g.cover.x, g.cover.y, g.cover.w, g.cover.h
		if !isHero {
			rc := rects[m.id]
			tx, ty, tw, th = rc.X, rc.Y, rc.W, rc.H
		}
		item := ui.Box(c.Key("contDeck:" + strconv.Itoa(m.id))).Absolute()
		ax := item.AnimateTo(contCoverXKey{}, tx, contDeckSpring)
		ay := item.AnimateTo(contCoverYKey{}, ty, contDeckSpring)
		aw := item.AnimateTo(contCoverWKey{}, tw, contDeckSpring)
		ah := item.AnimateTo(contCoverHKey{}, th, contDeckSpring)
		item.Left(ax).Top(ay).Size(aw, ah).Radius(coverR).Clip().Background(t.Surface)
		switch {
		case isHero:
			item.ZIndex(3)
		case m.id == st.prev:
			item.ZIndex(2)
		default:
			item.ZIndex(1)
		}
		hovered := item.Hovered()
		var btnHovered bool
		targetCap := float32(1)
		if isHero {
			targetCap = 0
		}
		capOp := contAnimFade(c, item, contCaptionOpKey{}, targetCap)
		item.Children(func() {
			a.contThumb(c, item, m)
			if capOp > 0.01 {
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Opacity(capOp).IgnoreInput(true).Children(func() {
					ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height(136).LinearGradient(ui.LinearGradient{
						Angle: 180,
						Stops: []ui.GradientStop{
							{Color: ui.Transparent, At: 0},
							{Color: ui.RGBA(0, 0, 0, 0.42), At: 0.45},
							{Color: ui.RGBA(0, 0, 0, 0.86), At: 1},
						},
					})
					ui.Column(c).Absolute().Left(0).Right(0).Bottom(0).Padding(8).Gap(2).Children(func() {
						ui.Text(c, m.title).FontSize(fontSmall).FontWeight(600).TextColor(ui.RGB(255, 255, 255)).Wrap().MaxLines(2).MinWidth(0)
						ui.Text(c, x.Target.Chapter.Name).FontSize(fontSmall).TextColor(ui.RGBA(255, 255, 255, 0.78)).SingleLine().MinWidth(0)
						if x.Target.Bar {
							ui.Row(c).Height(3).Radius(1.5).Clip().Margin(4, 0, 0, 0).Background(ui.RGBA(255, 255, 255, 0.25)).Children(func() {
								ui.Box(c).Grow(max(x.Target.Pct, 0.05)).Basis(0).Background(ui.RGBA(255, 255, 255, 0.92))
								ui.Box(c).Grow(max(1-x.Target.Pct, 0)).Basis(0)
							})
						}
					})
				})
			}
			if !isHero {
				btn := ui.ButtonBase(c.Key("spineBtn")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
					Label(msgs.HomeSwitchManga(m.title)).Tooltip(m.title)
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
		item.Transform(ui.Translation(0, item.AnimateTo(contHoverYKey{}, lift, contHoverSpring)))
		targetOp := float32(1)
		if !isHero && !hovered {
			targetOp = float32(pickAlpha(t.Dark, 0.90, 0.94))
		}
		item.Opacity(contAnimFade(c, item, contSpineOpKey{}, targetOp))
		if isHero {
			slot := "continue:" + strconv.Itoa(m.id)
			from := item.Bounds()
			a.flyingTo(m, false, slot, item, coverShadow{})
			item.OnClick(func() { a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: from, r: coverR}) })
		}
	}
	if nextHover != st.hover {
		st.hover = nextHover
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
func (a *app) contEmpty(c *ui.Context, p *homePage, w float32) {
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
	ui.Column(c).Grow(1).Radius(chromeR).Background(homeCardColor(t)).Padding(contEmptyPad).Gap(8).Children(func() {
		ui.Box(c).Absolute().Right(right).Top((home.CardH-gh)/2).Size(gw, gh).IgnoreInput(true).Children(func() {
			ghost := contInk(t, 0.04, 0.05)
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(coverR).Background(ghost).
				Transform(ui.Rotation(-7).Then(ui.Translation(-0.46*gw, 0)))
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(coverR).Background(ghost).
				Transform(ui.Rotation(7).Then(ui.Translation(0.46*gw, 0)))
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(coverR).Background(contInk(t, 0.07, 0.08))
		})
		eyebrow(c, msgs.CommonContinueReading())
		ui.Text(c, title).FontSize(fontPage).Bold().SingleLine()
		ui.Text(c, hint).FontSize(fontBody).LineHeight(1.6).TextColor(t.TextMuted).Wrap().MaxWidth(max(textW, 0))
		ui.Box(c).Grow(1)
		ui.Row(c).Gap(10).Children(func() {
			solidFace(c, ui.ButtonBase(c.Key("toLibrary")).Label(msgs.HomeGoLibrary()).Height(ctrlH).Padding(0, 18).Radius(ctrlR), t.Accent, ctrlR).
				Children(func() { ui.Text(c, msgs.HomeGoLibrary()).FontSize(fontBody).FontWeight(600).TextColor(t.AccentText) }).
				OnClick(func() { a.goTo(sectionLib) })
			glassButton(ui.ButtonBase(c.Key("toBrowse")).Label(msgs.HomeBrowseSources()).Height(ctrlH).Padding(0, 14).Radius(ctrlR), t, false).
				Children(func() { ui.Text(c, msgs.HomeBrowseSources()).FontSize(fontBody).SingleLine() }).
				OnClick(func() { a.goTo(sectionBrowse) })
		})
	})
}
