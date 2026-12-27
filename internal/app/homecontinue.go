package app

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Continue Reading shows up to five works; the widest layout can show four as spines.
const homeReads = 5

// Continue Reading chooses one of three layouts from the card's measured width.
type contTier int

const (
	contCompact contTier = iota // Small cover in the upper right; progress spans the full width.
	contTwo                     // A row of small covers next to the main button.
	contThree                   // Large cover with the remaining works shown as upright spines.
)

// contMessages returns the active window locale's messages when homePage is mounted, falling back to app messages.
func (a *app) contMessages(p *homePage) locales.Messages {
	if p != nil && p.locale != nil {
		return locales.In(p.locale())
	}
	return a.messages()
}

// contTwoThumbs returns how many two-column shelf thumbnails fit for card width w.
// contButtons uses explicit style.FontSize(fontBody), which mygo beta16 does not scale with Theme.TextScale.
func (a *app) contTwoThumbs(p *homePage, w float32, tier contTier, msgs locales.Messages) int {
	others := len(p.reads) - 1
	if tier != contTwo || others <= 0 {
		return 0
	}
	return min(others, contShelfMaxThumbs(plainGeoFor(w, tier, others).infoW, msgs, 1))
}

// contForm has the ticket crossfade: its perforated edge belongs to one width.
func (a *app) contForm(p *homePage, w float32) homeForm {
	if a.homeStyleOf("continue", contStyles) == "ticket" {
		return formOf(true, "ticket", ticketTierFor(w))
	}
	tier := contTierFor(w)
	thumbs := a.contTwoThumbs(p, w, tier, a.contMessages(p))
	return formOf(false, tier, " ", thumbs)
}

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
	contThumbW        = 40 // Wide enough to recognize covers in the two-column card.
	contThumbH        = 60
	contThumbGap      = 8
	contBarMaxW       = 420
	contEmptyPad      = 28
	contBlurShrink    = 4
)

var (
	contSwapAnim    = ui.Animation{Duration: 240 * time.Millisecond, Ease: flightEase}
	contCoverAnim   = ui.Animation{Duration: 280 * time.Millisecond, Ease: flightEase}
	contColorAnim   = ui.Animation{Duration: 340 * time.Millisecond, Ease: flightEase}
	contHoverSpring = webSpring(240*time.Millisecond, 0.14)
	contDeckSpring  = webSpring(420*time.Millisecond, 0.14)
	contProgSpring  = webSpring(360*time.Millisecond, 0.08)
)

type contProgress struct {
	started     bool
	notStarted  bool
	page, pages int
	unread      int
	filled      int // Completed pages out of pages; zero suppresses the segmented bar.
}

// Without a known page count or a started chapter, omit the ticks. Show unread chapters rather than a total that may count multiple releases of a chapter.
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

// Tints for the veil, tick track, and row background use transparent text color to avoid a muddy overlay.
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

// continueBlock keeps its slot while loading or empty. The card can still be removed; page-level errors are shown by homeNotice.
func (a *app) continueBlock(p *homePage, w float32) (homeBlock, bool) {
	return homeBlock{sig: func() string { return a.contSig(p, w) }, body: func() {
		r, ok := p.current()
		switch {
		case ok && a.homeStyleOf("continue", contStyles) == "ticket":
			a.contTicket(p, r, w)
		case ok:
			a.contCard(p, w)
		case !p.loaded || a.homeHidePending():
			ui.Column().Style(style.Grow(1), style.Radius(chromeR), kitSolidSurface(), style.Align(style.Center), style.Justify(style.Center)).Children(func() { spinner() })
		default:
			a.contEmpty(p, w)
		}
	}}, true
}

// contSig covers data captured when building the card. The plain layout tracks p.cur within the card, so its current work is not part of the signature.
func (a *app) contSig(p *homePage, w float32) string {
	msgs := a.contMessages(p)
	st := a.homeStyleOf("continue", contStyles)
	var b strings.Builder
	if st == "ticket" {
		fmt.Fprint(&b, w, st, p.loaded, p.anyRead, a.homeHidePending())
	} else {
		tier := contTierFor(w)
		thumbs := a.contTwoThumbs(p, w, tier, msgs)
		tight := tier == contCompact && w < contCompactTightW
		fmt.Fprint(&b, tier, thumbs, tight, st, p.loaded, p.anyRead, a.homeHidePending())
	}
	for _, r := range p.reads {
		m := a.homeManga(r)
		r.FirstUnread = nil // A new pointer on every refresh; Target holds what the card shows.
		fmt.Fprintf(&b, "|%p", m)
		fmt.Fprint(&b, r, homeAgo(msgs, r.at, a.now.Unix()), m.title, m.tinted, m.palette.ok, m.palette.colors, m.hue, m.sat, a.nsfwBlurred(m))
		if st == "ticket" {
			fmt.Fprint(&b, m.image != nil)
		}
	}
	if st == "ticket" {
		fmt.Fprint(&b, "|", p.cur, p.opening)
	}
	return b.String()
}

func eyebrow(s string) ui.Element {
	return ui.Text(s).Style(style.FontSize(fontSmall), style.FontWeight(600), style.LetterSpacing(1), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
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

func (a *app) contCard(p *homePage, w float32) {
	gliding := a.homeGliding(p, "continue")
	if p.contCovers == nil || !gliding {
		p.contCovers = &contCovers{}
	}
	covers := p.contCovers
	covers.gliding = func() bool { return a.homeGliding(p, "continue") }
	tier := contTierFor(w)
	// Only the compact card's heading looks different.
	covers.refit = gliding && (tier == contCompact) != (covers.tier == contCompact)
	covers.tier = tier
	others := max(len(p.reads)-1, 0)
	liveW := a.cardInnerW(p, "continue", w)
	geo := func() plainGeo { return plainGeoFor(liveW(), tier, others) }
	card := ui.Column().Key("contCard").Style(style.Grow(1), style.Radius(chromeR), style.Overflow(style.Clip), kitSolidSurface())
	// Rebuild the work-specific content by key, but keep the spine stack mounted so a spine can fly into the lead slot.
	swapped := func(build func(r homeRead, m *manga)) {
		ui.DynamicOn(live(func() int {
			r, _ := p.current()
			return r.Manga
		}), func(int) {
			if r, ok := p.current(); ok {
				build(r, a.homeManga(r))
			}
		})
	}
	card.Children(func() {
		swapped(func(_ homeRead, m *manga) { a.contAura(p, m, func() coverFrame { return geo().cover }, tier) })
		if tier == contThree && others > 0 {
			swapped(func(r homeRead, m *manga) {
				a.contInfo(covers, p, r, m, geo, tier)
				covers.appear(a.contShelfHead(p, geo))
			})
			a.contDeck(covers, p, geo)
			return
		}
		swapped(func(r homeRead, m *manga) {
			a.contCoverLive(covers, m, func() coverFrame { return geo().cover })
			if tier == contCompact {
				a.contCompact(covers, p, r, m, w)
				return
			}
			a.contInfo(covers, p, r, m, geo, tier)
		})
	})
}

// contShadeSlot identifies a cover-tinted region. Each view build takes one color function per slot.
type contShadeSlot uint8

const (
	contShadeAuraA contShadeSlot = iota
	contShadeAuraB
	contShadeBar
	contShadeButton
	contShadeButtonText
)

// contShade interpolates a region's color between its endpoints as k advances from 0 to 1.
type contShade struct {
	from, to style.Color
	k        *ui.Animated
	dark     bool
}

func (s *contShade) at(k float32) style.Color {
	if k >= 1 {
		return s.to
	}
	return s.from.MixOklab(s.to, k)
}

// contColor stores a region's cover tint on the page so it survives card rebuilds.
// Work switches and late palette results blend from the previous rendered tint. Unchanged colors, theme changes, and reduced motion apply immediately.
// MyGo mounts the new view before unmounting the old one. A cleanup that still owns its slot clears it so a later mount starts fresh.
func (p *homePage) contColor(slot contShadeSlot, target style.Color) func() style.Color {
	c := ui.Current()
	sh := &contShade{from: target, to: target, dark: ui.Untrack(c.Theme).Dark}
	if was := p.contShades[slot]; was != nil && was.dark == sh.dark && !ui.Untrack(c.Preferences).ReduceMotion {
		sh.from = was.at(was.k.Peek())
	}
	if sh.from == target {
		sh.k = ui.NewAnimated(1, contColorAnim)
	} else {
		sh.k = ui.NewAnimated(0, contColorAnim)
		sh.k.Set(1)
	}
	if p.contShades == nil {
		p.contShades = map[contShadeSlot]*contShade{}
	}
	p.contShades[slot] = sh
	ui.OnCleanup(func() {
		if p.contShades[slot] == sh {
			delete(p.contShades, slot)
		}
	})
	return func() style.Color { return sh.at(sh.k.Get()) }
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

// contGlow is where the glow behind the cover shows, in the card's units.
type contGlow struct{ x, y, r1, r2 float32 }

func (g contGlow) to(b contGlow, k float32) contGlow {
	return contGlow{lerp(g.x, b.x, k), lerp(g.y, b.y, k), lerp(g.r1, b.r1, k), lerp(g.r2, b.r2, k)}
}

// contAura keeps the cover-tinted glow behind the cover and away from the left-hand text.
func (a *app) contAura(p *homePage, m *manga, cov func() coverFrame, tier contTier) {
	c := ui.Current()
	bg := ui.Box().Key("contAura").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.ZIndex(-1)).IgnoreInput(true)
	t1, t2 := contAuraColors(m, ui.Untrack(c.Theme))
	a1, a2 := p.contColor(contShadeAuraA, t1), p.contColor(contShadeAuraB, t2)
	glowAt := func(f coverFrame) contGlow {
		g := contGlow{f.x + f.w/2, f.y + f.h/2, 340, 260}
		if tier == contCompact {
			g.r1, g.r2 = 210, 160
		}
		return g
	}
	at := glowAt(ui.Untrack(cov))
	from, k := at, ui.NewAnimated(1, sideFold)
	gliding := a.homeGliding(p, "continue")
	if gliding && p.contGlow.r1 > 0 {
		from = p.contGlow
		k.Jump(0)
		k.Set(1)
	}
	ui.Watch(k.Get, func(float32, float32) { bg.Repaint() })
	if !gliding && p.cardW["continue"] != nil {
		ui.Watch(cov, func(coverFrame, coverFrame) { bg.Repaint() })
	}
	glow := func(pt *ui.Painter, r ui.Rect, at ui.Point, radius float32, col style.Color) {
		pt.FillRadialGradient(r, ui.RadialGradient{
			Center: at, Radius: radius, Oklab: true,
			Stops: []ui.GradientStop{{Color: col, At: 0}, {Color: col.Alpha(0), At: 1}},
		}, 0)
	}
	bg.Draw(func(pt *ui.Painter, r ui.Rect) {
		curAt := glowAt(ui.Untrack(cov))
		g := from.to(curAt, k.Peek())
		p.contGlow = g
		cx, cy := g.x/max(r.W, 1), g.y/max(r.H, 1)
		glow(pt, r, ui.Point{X: cx, Y: cy}, g.r1, ui.Untrack(a1))
		glow(pt, r, ui.Point{X: min(cx+0.12, 0.96), Y: min(cy+0.14, 0.92)}, g.r2, ui.Untrack(a2))
	})
	repaint := func(style.Color, style.Color) { bg.Repaint() }
	ui.Watch(a1, repaint)
	ui.Watch(a2, repaint)
}

// contBackdrop layers an enlarged blurred cover, a second blurred cover positioned relative to coverX, and the ticket variant's veil.
func (a *app) contBackdrop(m *manga, w, coverX float32, veil ui.LinearGradient) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	const h = home.CardH
	ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.ZIndex(-1), style.Background(homeCardColor(t))).IgnoreInput(true).Children(func() {
		if img := a.cover(m); img != nil {
			blurred := func(x, y, bw, bh, sigma, op float32) {
				sw, sh := bw/contBlurShrink, bh/contBlurShrink
				ui.Box().Style(
					style.Position(style.Absolute), style.Left(x+bw/2-sw/2), style.Top(y+bh/2-sh/2),
					style.Width(sw), style.Height(sh), style.Opacity(op),
					style.Pose(style.Transform{Scale: contBlurShrink}), style.Blur(sigma/contBlurShrink),
				).Children(func() {
					ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
				})
			}
			blurred(-60, -60, w+120, h+120, 64, 1)
			blurred(coverX-56, -40, 340, 424, 56, 0.55)
		}
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), ui.GradientFill(ui.LinearGradient{Angle: 118, Stops: []ui.GradientStop{
			{Color: style.RGBA(255, 255, 255, pickAlpha(t.Dark, 0.05, 0.22)), At: 0}, {Color: style.RGBA(255, 255, 255, 0), At: 0.38}}}))
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), ui.GradientFill(veil))
	})
}

// coverFrame defines the cover geometry. A positive inset uses a stamp-paper surround with perforated edges and a square-cornered, inset image.
type coverFrame struct{ x, y, w, h, r, inset float32 }

// Scope matches to a single card build. A resize rebuilds the card, so only
// switching works within it can move a thumbnail to the lead position, and the
// sidebar taking the card to another form, which hands them on.
type contCovers struct {
	lead    ui.Element
	radius  float32
	gliding func() bool
	tier    contTier
	refit   bool    // The card comes from, or goes to, the compact form.
	infoW   float32 // The width the text beside the cover shows with, or 0.
}

// handed reports whether the card is taking over from its other form.
func (covers *contCovers) handed() bool { return covers.gliding != nil && covers.gliding() }

// motion is how the parts of the card move: with the sidebar if it brought them here.
func (covers *contCovers) motion(rest ui.Animation) ui.Animation {
	if covers.handed() {
		return sideFold
	}
	return rest
}

// appear fades in what the card's other form does not have.
func (covers *contCovers) appear(e ui.Element) {
	if covers.handed() {
		fadeIn(e, sideFold)
	}
}

type contMatch struct {
	card *contCovers
	id   int
}

// contPart is a part of the card that the next form has too.
type contPart struct {
	card *contCovers
	name string
	id   int
}

// moves takes a part of the card to its place in the next form.
func (covers *contCovers) moves(part string, m *manga) style.Attr {
	// Naming nothing would animate all that paints, so name what no part uses.
	return ui.Animate(&ui.Transition{Match: contPart{covers, part, m.id}, ClipInset: true, Animation: sideFold})
}

func (covers *contCovers) art(id int, radius float32) ui.Element {
	box := ui.Box().IgnoreInput(true).Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(radius), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
	if !kitPrefs().ReduceMotion {
		box.Style(ui.Animate(&ui.Transition{Match: contMatch{covers, id}, Position: true, Size: true, ScaleContent: true, Animation: covers.motion(webSpring(380*time.Millisecond, 0.06))}))
	}
	return box
}

func (a *app) contCover(covers *contCovers, m *manga, f coverFrame) {
	a.contCoverLive(covers, m, func() coverFrame { return f })
}

func (a *app) contCoverLive(covers *contCovers, m *manga, frame func() coverFrame) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	f := ui.Untrack(frame)
	slot := "continue:" + strconv.Itoa(m.id)
	cover := ui.Box().Key("contCover").Focusable().Role(ui.RoleButton).Label(locales.In(c.Locale()).HomeMangaDetails(m.title)).Style(
		style.Position(style.Absolute),
		style.Left(func() float32 { return frame().x }), style.Top(func() float32 { return frame().y }),
		style.Width(func() float32 { return frame().w }), style.Height(func() float32 { return frame().h }),
		style.Hover(style.Y(-4)), ui.Animate(&ui.Transition{Animation: contHoverSpring, Pose: true}),
	)
	art := func(e ui.Element) ui.Element {
		e.Style(style.Overflow(style.Clip), style.Background(style.Palette.Surface))
		return e.Children(func() {
			ui.DynamicOn(live(func() bool { return a.cover(m) != nil }), func(bool) {
				if img := a.cover(m); img != nil {
					artBox := ui.Box().Key("contArt:"+strconv.Itoa(m.id)).Style(style.Width(style.Fill), style.Height(style.Fill))
					if f.inset > 0 && !ui.Untrack(c.Preferences).ReduceMotion {
						artBox.Style(style.Enter(style.Scale(1.04), style.Opacity(0)), ui.Animate(&ui.Transition{Animation: contCoverAnim, Pose: true, Opacity: true, ExitDuration: -1}))
					}
					artBox.Children(func() {
						a.nsfwImage(ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill)), m, false)
					})
				} else if a.coverLoading(m) {
					a.coverShimmer(e)
				}
			})
		})
	}
	pic := cover
	if f.inset > 0 {
		cover.Draw(stampPaper(stampPaperColor(t)))
		cover.Children(func() {
			pic = art(ui.Box().Style(style.Position(style.Absolute), style.Left(f.inset), style.Top(f.inset), style.Right(f.inset), style.Bottom(f.inset)))
		})
	} else {
		cover.Style(style.Radius(f.r), style.ZIndex(2)).Children(func() { pic = art(covers.art(m.id, f.r)) })
	}
	covers.lead, covers.radius = pic, f.r
	a.flyingTo(m, false, slot, pic, nil)
	a.registerFocusTarget(detailFocusKey(sectionHome, slot), detailFocusGroup(sectionHome), cover)
	cover.OnClick(act(func() {
		a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: pic.Bounds(), r: f.r})
	}))
}

func (a *app) contInfo(covers *contCovers, p *homePage, r homeRead, m *manga, geo func() plainGeo, tier contTier) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	g := ui.Untrack(geo)
	// What is at the end of the line stays beside the cover as that moves.
	infoW := func() float32 {
		covers.infoW = geo().infoW
		return covers.infoW
	}
	if from := covers.infoW; from > 0 && covers.handed() {
		k := ui.NewAnimated(0, sideFold)
		k.Set(1)
		infoW = func() float32 {
			covers.infoW = lerp(from, g.infoW, k.Get())
			return covers.infoW
		}
	}
	covers.infoW = ui.Untrack(infoW)
	ui.Column().Style(style.Position(style.Absolute), style.Left(g.pad), style.Top(g.pad), style.Bottom(g.pad), style.Width(func() float32 { return geo().infoW }), style.Justify(style.SpaceBetween)).Children(func() {
		head := ui.Column().Key("contHead:" + strconv.Itoa(m.id)).Style(style.MinWidth(0))
		if covers.refit {
			fadeIn(head, contSwapAnim)
		} else if !ui.Untrack(c.Preferences).ReduceMotion {
			head.Style(style.Enter(style.Y(6), style.Opacity(0)), ui.Animate(&ui.Transition{Animation: contSwapAnim, Pose: true, Opacity: true, ExitDuration: -1}))
		}
		head.Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Baseline), style.Width(infoW)).Children(func() {
				eyebrow(msgs.HomeContinueRead(homeAgo(msgs, r.at, a.now.Unix())))
				ui.Spacer()
				ui.Text(msgs.HomeUnreadChapters(r.unread)).Style(style.FontSize(fontSmall), style.FontWeight(500), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			})
			ui.Text(m.title).Style(style.FontSize(fontPage), style.FontWeight(800), style.SingleLine(true), style.MinWidth(0), style.Margin(8, 0, 0, 0))
			if meta := joinDot(r.author, r.sourceName, homeMangaStatus(msgs, r.status)); meta != "" {
				ui.Text(meta).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0), style.Margin(6, 0, 0, 0))
			}
		})
		// The spines' form has all this at the same places. The compact one does not, so there it moves.
		mark := a.contBookmark(p, r, m, false)
		buttons := ui.Row().Style(style.Gap(10), style.Align(style.End)).Children(func() { a.contButtons(covers, p, r, m, false) })
		if tier == contTwo {
			mark.Style(covers.moves("bookmark", m))
			buttons.Style(covers.moves("buttons", m))
			if len(p.reads) > 1 {
				// contButtons sets explicit style.FontSize(fontBody), unscaled by Theme.TextScale in mygo beta16.
				if maxThumbs := contShelfMaxThumbs(g.infoW, msgs, 1); maxThumbs > 0 {
					// Out of the flow: taller than the buttons, it would push the bookmark up.
					a.contShelfRow(covers, p, maxThumbs).Style(style.Position(style.Absolute), style.Right(0), style.Bottom(0))
				}
			}
		}
	})
}

func (a *app) contCompact(covers *contCovers, p *homePage, r homeRead, m *manga, w float32) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	ui.Column().Style(style.Grow(1), style.Padding(homeCardPad), style.Justify(style.SpaceBetween), style.MinWidth(0)).Children(func() {
		head := ui.Column().Key("contHead:"+strconv.Itoa(m.id)).Style(style.Height(contSmallCoverH), style.Padding(0, contSmallCoverW+16, 0, 0), style.MinWidth(0))
		if covers.refit {
			fadeIn(head, contSwapAnim)
		} else if !ui.Untrack(c.Preferences).ReduceMotion {
			head.Style(style.Enter(style.Y(6), style.Opacity(0)), ui.Animate(&ui.Transition{Animation: contSwapAnim, Pose: true, Opacity: true, ExitDuration: -1}))
		}
		covers.infoW = 0
		head.Children(func() {
			eyebrow(msgs.HomeContinueRead(homeAgo(msgs, r.at, a.now.Unix()))).Style(style.Margin(2, 0, 0, 0))
			ui.Text(m.title).Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.MaxLines(2), style.MinWidth(0), style.Margin(6, 0, 0, 0))
			if meta := joinDot(r.author, homeMangaStatus(msgs, r.status)); meta != "" {
				ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0), style.Margin(4, 0, 0, 0))
			}
			ui.Box().Style(style.Grow(1))
			ui.Text(msgs.HomeUnreadChapters(r.unread)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
		})
		a.contBookmark(p, r, m, true).Style(covers.moves("bookmark", m))
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true), covers.moves("buttons", m)).Children(func() {
				a.contButtons(covers, p, r, m, w < contCompactTightW)
			})
			if len(p.reads) > 1 {
				a.contMinis(covers, p)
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

// contChapter adds a cover-tinted pill before the chapter title only when pill is set by the ticket style.
func (a *app) contChapter(r homeRead, m *manga, big bool, pill string) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	accent, _ := coverAccent(m, t)
	gap := float32(8)
	if big {
		gap = 10
	}
	row := ui.Row().Style(style.Gap(gap), style.Align(style.Center), style.MinWidth(0))
	return row.Children(func() {
		if pill != "" {
			wash := accent
			wash.A = uint8(pickAlpha(t.Dark, 0.2, 0.14) * 255)
			ui.Row().Style(style.Height(22), style.Padding(0, 9), style.Radius(11), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(wash)).Children(func() {
				ui.Text(pill).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(accent), style.SingleLine(true))
			})
		}
		fs := float32(fontBody)
		if big {
			fs = fontHead
		}
		ui.Text(r.Target.Chapter.Name).Style(style.FontSize(fs), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
	})
}

// contSegGeom scales the gaps and corners to fit exactly one segment per page.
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

// contBookmark keeps the chapter, page position, and per-page ticks at a fixed height so state changes do not shift the primary button.
func (a *app) contBookmark(p *homePage, r homeRead, m *manga, compact bool) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	accent, _ := coverAccent(m, t)
	g := progressOf(r)
	h, barMax := float32(contBookH), float32(contBarMaxW)
	if compact {
		h, barMax = contBookCompactH, 0
	}
	box := ui.Column().Key("contBookmark").Style(style.Height(h), style.Justify(style.Center), style.Gap(10), style.NoShrink(true), style.MinWidth(0))
	return box.Children(func() {
		ui.Row().Style(style.Gap(10), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			if pill := nextPill(msgs, r); pill != "" {
				wash := accent
				wash.A = uint8(pickAlpha(t.Dark, 0.22, 0.14) * 255)
				ui.Row().Style(style.Height(20), style.Padding(0, 8), style.Radius(10), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(wash)).Children(func() {
					ui.Text(pill).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(accent), style.SingleLine(true))
				})
			}
			fs := float32(fontTitle)
			if compact {
				fs = fontBody
			}
			ui.Text(r.Target.Chapter.Name).Style(style.FontSize(fs), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
			var where string
			switch {
			case g.pages > 0:
				where = msgs.HomeReadPageOf(g.page, g.pages)
			case g.started:
				where = msgs.HomePageAndUnknown(g.page)
			default:
				where = msgs.HomeNotStarted()
			}
			ui.Text(where).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
		})
		if g.filled <= 0 || g.pages <= 0 {
			return
		}
		tickH := float32(contTickH)
		if compact {
			tickH = contTickCompactH
		}
		track := contInk(t, 0.1, 0.12)
		bar := ui.Box().Key("contSegBar").Label(msgs.HomeReadPageOf(g.page, g.pages)).Style(style.Height(tickH), style.NoShrink(true))
		if barMax > 0 {
			bar.Style(style.MaxWidth(barMax))
		}
		// Animate from the previous work's progress using page-owned state, which survives the keyed card rebuild.
		frac := ui.NewAnimated(p.contFrac, contProgSpring)
		p.contFrac = float32(g.page) / float32(g.pages)
		if p.contFracSet && !ui.Untrack(c.Preferences).ReduceMotion {
			frac.Set(p.contFrac)
		} else {
			frac.Jump(p.contFrac)
		}
		p.contFracSet = true
		ink := p.contColor(contShadeBar, accent)
		ui.Watch(frac.Get, func(float32, float32) { bar.Repaint() })
		ui.Watch(ink, func(style.Color, style.Color) { bar.Repaint() })
		pages := g.pages
		bar.Draw(func(pt *ui.Painter, rc ui.Rect) {
			gap, segW, rad := contSegGeom(rc.W, pages, compact)
			lit := frac.Peek() * float32(pages)
			lc := ui.Untrack(ink)
			for i := range pages {
				col := track
				if float32(i)+0.5 < lit {
					col = lc
				}
				pt.Fill(ui.Rect{X: rc.X + float32(i)*(segW+gap), Y: rc.Y, W: segW, H: rc.H}, col, rad)
			}
		})
	})
}

// In the tight layout, omit the primary button's icon to make room for the other covers.
func (a *app) contButtons(covers *contCovers, p *homePage, r homeRead, m *manga, tight bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	accent, on := coverAccent(m, t)
	ch := r.Target.Chapter
	next := "other"
	if r.Target.Next {
		next = "next"
	}
	label := msgs.HomeContinueAction(next, m.title, ch.Name)
	hov := ui.NewSignal(false)
	fill, ink := p.contColor(contShadeButton, accent), p.contColor(contShadeButtonText, on)
	goOn := ui.ButtonBase().Key("continue").Label(label).Style(
		style.Height(ctrlH), style.Padding(0, 18, 0, 16), style.Gap(8), style.Radius(ctrlR),
		style.NoShrink(true),
	)
	readFaceLive(goOn, accent, fill, ctrlR)
	goOn.OnHover(hov.Set)
	goOn.Children(func() {
		if !tight {
			icon := animIcon(iconPlay, 14, iconAnimOpts{Hovered: hov.Get, Color: on, ColorOf: func() style.Color { return ui.Untrack(ink) }})
			ui.Watch(ink, func(style.Color, style.Color) { icon.Repaint() })
		}
		ui.Text(msgs.CommonContinueReading()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(ink), style.SingleLine(true))
	}).OnClick(act(func() { a.homeContinue(p, r) }))
	a.entryAt(entryKey(entryHome, m.id), goOn, ctrlR)
	glassButton(ui.ButtonBase().Key("detail").Label(msgs.HomeMangaDetails(m.title)).Style(style.Height(ctrlH), style.Padding(0, 14), style.Radius(ctrlR), style.NoShrink(true)), t, false).
		Children(func() { ui.Text(msgs.HomeDetails()).Style(style.FontSize(fontBody), style.SingleLine(true)) }).
		OnClick(act(func() {
			a.openDetailFromCover(m, sectionHome, feedFlight{slot: "continue:" + strconv.Itoa(m.id), from: covers.lead.Bounds(), r: covers.radius})
		}))
}

// Show the other works as a right-aligned row of miniature covers that lift on hover.
func (a *app) contMinis(covers *contCovers, p *homePage) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	cur := p.cur % len(p.reads)
	ui.Row().Style(style.Height(ctrlH), style.Gap(6), style.Align(style.End), style.Grow(1), style.NoShrink(true), style.Justify(style.End)).Label(msgs.HomeAlsoReading()).Children(func() {
		for i, x := range p.reads {
			if i == cur {
				continue
			}
			i := i
			m := a.homeManga(x)
			b := ui.ButtonBase().Key("mini:"+strconv.Itoa(m.id)).Label(msgs.HomeSwitchManga(m.title)).Tooltip(m.title).Style(
				style.Width(contMiniW), style.Height(contMiniH), style.Radius(miniR), style.Opacity(0.78),
				style.Hover(style.Y(-3), style.Opacity(1)),
				ui.Animate(&ui.Transition{Animation: contHoverSpring, Pose: true, Opacity: true}),
			)
			b.Children(func() { a.contMovingThumb(covers, m) })
			b.OnClick(act(func() { p.cur = i }))
		}
	})
}

type contShelfBtnKey struct {
	cont, detail string
	scale        float32
}

var contShelfBtnCache sync.Map

// contShelfMaxThumbs returns how many two-column thumbnails fit beside the action buttons within infoW.
func contShelfMaxThumbs(infoW float32, msgs locales.Messages, textScale float32) int {
	if textScale <= 0 {
		textScale = 1
	}
	key := contShelfBtnKey{cont: msgs.CommonContinueReading(), detail: msgs.HomeDetails(), scale: textScale}
	var widths [2]float32
	if v, ok := contShelfBtnCache.Load(key); ok {
		widths = v.([2]float32)
	} else {
		contTextW := shapeText(key.cont, style.Of(style.FontSize(fontBody), style.FontWeight(600)), 0).Width * textScale
		detailTextW := shapeText(key.detail, style.Of(style.FontSize(fontBody)), 0).Width * textScale
		widths = [2]float32{
			float32(16+14+8+18) + float32(math.Ceil(float64(contTextW))),
			float32(14+14+2) + float32(math.Ceil(float64(detailTextW))),
		}
		contShelfBtnCache.Store(key, widths)
	}
	// Reserve both buttons, the 10px row gaps before Details and before the shelf, and a 4px rounding buffer.
	avail := infoW - widths[0] - 10 - widths[1] - 10 - 4
	if avail < contThumbW {
		return 0
	}
	n := 1 + int((avail-contThumbW)/(contThumbW+contThumbGap))
	return min(n, homeReads-1)
}

// contShelfRow places recognizable covers beside the button in the two-column layout. An unread dot and a hover title supplement each cover.
func (a *app) contShelfRow(covers *contCovers, p *homePage, maxThumbs int) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	cur := p.cur % len(p.reads)
	return ui.Column().Style(style.Gap(6), style.Align(style.End), style.MinWidth(0)).Label(msgs.HomeAlsoReading()).Children(func() {
		covers.appear(ui.Text(msgs.HomeAlsoReading()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)))
		ui.Row().Style(style.Gap(contThumbGap)).Children(func() {
			shown := 0
			for i, x := range p.reads {
				if i == cur {
					continue
				}
				if shown >= maxThumbs {
					break
				}
				shown++
				i := i
				m := a.homeManga(x)
				tip := m.title
				if x.unread > 0 {
					tip = joinDot(m.title, msgs.HomeUnreadChapters(x.unread))
				}
				slot := ui.Box().Key("thumb:"+strconv.Itoa(m.id)).Style(
					style.Width(contThumbW), style.Height(contThumbH), style.NoShrink(true),
					style.Hover(style.Y(-4)), ui.Animate(&ui.Transition{Animation: contHoverSpring, Pose: true}),
				)
				slot.Children(func() {
					b := ui.ButtonBase().Key("mini").Label(msgs.HomeSwitchManga(m.title)).Tooltip(tip).Style(
						style.Width(style.Fill), style.Height(style.Fill), style.Radius(miniR),
					)
					b.Children(func() { a.contMovingThumb(covers, m) })
					b.OnClick(act(func() { p.cur = i }))
					if x.unread > 0 {
						dot := ui.Box().Style(
							style.Position(style.Absolute), style.Top(-4), style.Right(-4), style.Width(12), style.Height(12), style.Radius(6),
							style.Background(homeCardColor(t)), style.Align(style.Center), style.Justify(style.Center),
						).IgnoreInput(true).Children(func() {
							ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(style.Palette.Text))
						})
						if covers.handed() {
							// It sits still where the cover is only going.
							fadeIn(dot, ui.Animation{Duration: 200 * time.Millisecond, Delay: 360 * time.Millisecond, Ease: flightEase})
						}
					}
				})
			}
		})
	})
}

func (a *app) contMovingThumb(covers *contCovers, m *manga) {
	box := covers.art(m.id, miniR)
	box.Children(func() { a.contThumb(box, m) })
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

func (a *app) contShelfHead(p *homePage, geo func() plainGeo) ui.Element {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	at := p.cur % len(p.reads)
	pad := ui.Untrack(geo).pad
	return ui.Row().Style(style.Position(style.Absolute), style.Left(func() float32 { return geo().shelfX }), style.Top(pad), style.Width(func() float32 { return geo().shelfW }), style.Align(style.Baseline)).Label(msgs.HomeAlsoReading()).Children(func() {
		eyebrow(msgs.HomeAlsoReading())
		ui.Spacer()
		ui.Text(strconv.Itoa(at+1)+" / "+strconv.Itoa(len(p.reads))).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
	})
}

// contDeck positions the lead cover and the other works' spines together so a selected spine can animate into the lead slot.
func (a *app) contDeck(covers *contCovers, p *homePage, geo func() plainGeo) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	motion := !ui.Untrack(c.Preferences).ReduceMotion
	hover := ui.NewSignal(0)
	ids := make([]int, len(p.reads))
	for i, x := range p.reads {
		ids[i] = a.homeManga(x).id
	}
	at := live(func() int { return p.cur % len(ids) })
	// Keep the outgoing lead cover above the spine stack until it returns to its slot.
	shown, prev := -1, -1
	prevHero := func() int {
		if i := at(); i != shown {
			shown, prev = i, shown
		}
		return prev
	}
	for i, x := range p.reads {
		m := a.homeManga(x)
		hero := func() bool { return at() == i }
		hov := ui.NewSignal(false)
		rect := func() ui.Rect {
			g := geo()
			cur := at()
			if cur == i {
				return ui.Rect{X: g.cover.x, Y: g.cover.y, W: g.cover.w, H: g.cover.h}
			}
			others := make([]int, 0, len(ids)-1)
			for j, id := range ids {
				if j != cur {
					others = append(others, id)
				}
			}
			h := hover.Get()
			if h == ids[cur] {
				h = 0
			}
			return contSpineRects(g, others, h)[m.id]
		}
		slot := "continue:" + strconv.Itoa(m.id)
		item := ui.Box().Key("contDeck:"+strconv.Itoa(m.id)).Style(
			style.Position(style.Absolute), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
			style.Left(func() float32 { return rect().X }), style.Top(func() float32 { return rect().Y }),
			style.Width(func() float32 { return rect().W }), style.Height(func() float32 { return rect().H }),
			style.ZIndex(func() int {
				before := prevHero()
				switch {
				case hero():
					return 3
				case before == i:
					return 2
				}
				return 1
			}),
			style.Opacity(func() float32 {
				if hero() || hov.Get() {
					return 1
				}
				return pickAlpha(t.Dark, 0.90, 0.94)
			}),
			style.Hover(style.Y(-4)),
		)
		if motion {
			item.Style(style.Dynamic(func() style.Attr {
				if a.sidePose != nil {
					a.sidePose.Get()
				}
				if a.sideMoving() && !covers.handed() {
					return ui.Animate(&ui.Transition{Match: contMatch{covers, m.id}, Animation: contDeckSpring, Pose: true, Opacity: true})
				}
				return ui.Animate(&ui.Transition{Match: contMatch{covers, m.id}, Animation: covers.motion(contDeckSpring), Position: true, Size: true, Pose: true, Opacity: true})
			}))
		}
		item.OnHover(func(in bool) {
			hov.Set(in)
			if in {
				hover.Set(m.id)
			} else if hover.Peek() == m.id {
				hover.Set(0)
			}
		})
		item.Children(func() {
			a.coverArt(item, m, false)
			ui.Show(hero, func() {
				covers.lead, covers.radius = item, coverR
				btn := ui.ButtonBase().Key("heroBtn").FocusRingOffset(-focusRingW).Style(
					style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Radius(coverR),
				).Label(msgs.HomeMangaDetails(m.title)).OnClick(act(func() {
					if p.cur%len(ids) == i {
						a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: item.Bounds(), r: coverR})
					}
				}))
				a.registerFocusTarget(detailFocusKey(sectionHome, slot), detailFocusGroup(sectionHome), btn)
			})
			ui.Show(func() bool { return !hero() }, func() {
				cap := ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).IgnoreInput(true)
				if motion {
					cap.Style(style.Enter(style.Opacity(0)), style.Exit(style.Opacity(0)), ui.Animate(&ui.Transition{Animation: contDeckSpring, Opacity: true}))
				}
				cap.Children(func() { contSpineCaption(m, x) })
				ui.ButtonBase().Key("spineBtn").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).
					Label(msgs.HomeSwitchManga(m.title)).Tooltip(m.title).
					OnClick(act(func() { p.cur = i }))
			})
		})
		a.flyingTo(m, false, slot, item, nil)
	}
}

// contSpineCaption overlays the title, chapter, and progress on the lower part of a spine.
func contSpineCaption(m *manga, x homeRead) {
	ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(136),
		ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
			{Color: style.Transparent, At: 0},
			{Color: style.RGBA(0, 0, 0, 0.42), At: 0.45},
			{Color: style.RGBA(0, 0, 0, 0.86), At: 1},
		}}))
	ui.Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Padding(8), style.Gap(2)).Children(func() {
		ui.Text(m.title).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.RGB(255, 255, 255)), style.MaxLines(2), style.MinWidth(0))
		ui.Text(x.Target.Chapter.Name).Style(style.FontSize(fontSmall), style.TextColor(style.RGBA(255, 255, 255, 0.78)), style.SingleLine(true), style.MinWidth(0))
		if x.Target.Bar {
			ui.Row().Style(style.Height(3), style.Radius(1.5), style.Overflow(style.Clip), style.Margin(4, 0, 0, 0), style.Background(style.RGBA(255, 255, 255, 0.25))).Children(func() {
				ui.Box().Style(style.Grow(max(float32(x.Target.Pct), 0.05)), style.Basis(0), style.Background(style.RGBA(255, 255, 255, 0.92)))
				ui.Box().Style(style.Grow(max(1-float32(x.Target.Pct), 0)), style.Basis(0))
			})
		}
	})
}

func (a *app) homeContinue(p *homePage, r homeRead) {
	if p.opening != 0 {
		return
	}
	p.opening, p.editing = r.Target.Chapter.ID, false
	m := a.homeManga(r)
	from, done := entryKey(entryHome, m.id), func() { p.opening = 0 }
	// The server's next chapter is specific to this source. For a multi-source work, resolve the next chapter using the reading session's path first.
	if r.Target.Next && a.multiWork(r.Manga) {
		a.resumeAlone(m, r.Chapter.ID, r.Target.Chapter.ID, from, done)
		return
	}
	a.readChapterByID(m, r.Target.Chapter.ID, from, done)
}

// Use a solid card and three blank covers as the empty state, without relying on cover data.
func (a *app) contEmpty(p *homePage, w float32) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	title := msgs.HomeStartTitle()
	if p.anyRead {
		title = msgs.HomeCaughtUpTitle()
	}
	compact := contTierFor(w) == contCompact
	liveW := a.cardInnerW(p, "continue", w)
	gw, gh, right := float32(150), float32(200), float32(100)
	if compact {
		gw, gh, right = 84, 112, 32
	}
	textW := func() float32 {
		cw := liveW()
		if compact {
			return max(cw-2*contEmptyPad-140, 0)
		}
		return max(min(460, cw-2*contEmptyPad-260), 0)
	}
	ui.Column().Style(style.Grow(1), style.Radius(chromeR), kitSolidSurface(), style.Padding(contEmptyPad), style.Gap(8)).Children(func() {
		ui.Box().Style(style.Position(style.Absolute), style.Right(right), style.Top((home.CardH-gh)/2), style.Width(gw), style.Height(gh)).IgnoreInput(true).Children(func() {
			ghost := contInk(t, 0.04, 0.05)
			ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Radius(coverR), style.Background(ghost),
				style.Pose(style.Transform{X: -0.46 * gw, Rotate: -7}))
			ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Radius(coverR), style.Background(ghost),
				style.Pose(style.Transform{X: 0.46 * gw, Rotate: 7}))
			ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Radius(coverR), style.Background(contInk(t, 0.07, 0.08)))
		})
		eyebrow(msgs.CommonContinueReading())
		ui.Text(title).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.Wrap(true), style.MaxWidth(textW))
		ui.Box().Style(style.Grow(1))
		ui.Row().Style(style.Gap(10)).Children(func() {
			solidFace(ui.ButtonBase().Key("toLibrary").Label(msgs.HomeGoLibrary()).Style(style.Height(ctrlH), style.Padding(0, 18), style.Radius(ctrlR)), style.Palette.Accent, ctrlR).
				Children(func() {
					ui.Text(msgs.HomeGoLibrary()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
				}).
				OnClick(act(func() { a.goTo(sectionLib) }))
			glassButton(ui.ButtonBase().Key("toBrowse").Label(msgs.HomeBrowseSources()).Style(style.Height(ctrlH), style.Padding(0, 14), style.Radius(ctrlR)), t, false).
				Children(func() { ui.Text(msgs.HomeBrowseSources()).Style(style.FontSize(fontBody), style.SingleLine(true)) }).
				OnClick(act(func() { a.goTo(sectionBrowse) }))
		})
	})
}
