package main

import (
	"math"
	"strconv"
	"time"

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
	panic(unported("homecontinue.go:app.continueBlock"))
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
	panic(unported("homecontinue.go:contAnimColor"))
}

func contAnimFade(e ui.Element, key any, target float32) float32 {
	panic(unported("homecontinue.go:contAnimFade"))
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
	unported("homecontinue.go:app.contBackdrop")
}

// coverFrame 是继续阅读封面的位置和样子；inset > 0 时画成邮票：纸色底、齿孔边，图片内缩 inset、不带圆角。
type coverFrame struct{ x, y, w, h, r, inset float32 }

func (a *app) contCover(m *manga, f coverFrame) {
	unported("homecontinue.go:app.contCover")
}

func (a *app) contInfo(p *homePage, r homeRead, m *manga, g plainGeo, tier contTier) {
	unported("homecontinue.go:app.contInfo")
}

func (a *app) contCompact(p *homePage, r homeRead, m *manga, w float32) {
	unported("homecontinue.go:app.contCompact")
}

func nextPill(m locales.Messages, r homeRead) string {
	if r.Target.Next {
		return m.HomeNextChapter()
	}
	return ""
}

// contChapter 是章节名一行，pill 不空时前面加一颗封面色胶囊（票据样式使用）。
func (a *app) contChapter(r homeRead, m *manga, big bool, pill string) ui.Element {
	panic(unported("homecontinue.go:app.contChapter"))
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
	panic(unported("homecontinue.go:app.contBookmark"))
}

// contButtons 是「继续阅读」主按钮和「详情」，常规与票据共用；tight 时主按钮省掉播放图标。
func (a *app) contButtons(p *homePage, r homeRead, m *manga, tight bool) {
	unported("homecontinue.go:app.contButtons")
}

// 也在读缩成一排小封面靠右（不含当前这部），悬停微抬。
func (a *app) contMinis(p *homePage) {
	unported("homecontinue.go:app.contMinis")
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
	unported("homecontinue.go:app.contDeck")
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
	unported("homecontinue.go:app.contEmpty")
}
