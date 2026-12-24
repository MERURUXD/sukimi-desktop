package app

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Ticket layout dimensions from the ticket branch of Continue.dc.html.
const (
	ticketThreeW = 1120 // The three-column variant needs room for the ticket, vertical other-works list, and stamp stub side by side.

	ticketStampW      = 228
	ticketStampH      = 300
	ticketStampRight  = 248 // Offset from the card's right edge to the stamp's left edge.
	ticketStampTop    = 22
	ticketStampInset  = 12
	ticketSmallStampW = 140
	ticketSmallStampH = 188
	ticketSmallInset  = 9
	ticketHoleR       = 4  // Perforation hole radius.
	ticketHoleGap     = 12 // Nominal hole spacing; distribute evenly after rounding the count for each edge.

	ticketPerfGap     = 20  // Perforation offset to the left of the stamp.
	ticketSmallPerfX  = 180 // Perforation position in the compact layout.
	ticketPerfInset   = 16  // Top and bottom inset for the perforation line.
	ticketPerfDotR    = 1.9 // Perforation dot size.
	ticketPerfDotStep = 10
	ticketNotchR      = 11 // Semicircular notches at the top and bottom of the card.

	ticketMarkD      = 104 // Postmark diameter.
	ticketMarkRing   = 6   // Inner ring inset.
	ticketMarkAngle  = -14
	ticketMarkDX     = -38 // Wide postmark offset overlaps the lower-left stamp corner.
	ticketMarkDY     = 182
	ticketSmallMarkX = 38 // The compact postmark sits in the blank stub below the small stamp.
	ticketSmallMarkY = 220

	ticketMainX       = 28
	ticketMainY       = 24
	ticketSmallMainX  = 200
	ticketAlsoW       = 300 // Width of the vertical other-works column.
	ticketAlsoGap     = 20  // Gap between other works and the perforation line.
	ticketAlsoMainGap = 60
	ticketAlsoRows    = homeReads - 1
	ticketAlsoThumbW  = 45
	ticketAlsoThumbH  = 60
	ticketFourCols    = 440 // Use four field columns at or above this ticket width.
	ticketTightW      = 180 // Below this compact width, omit the primary button icon so both buttons fit on one row.
	ticketBarH        = 28
	ticketToneStep    = 6   // Halftone dot spacing.
	ticketToneDotR    = 0.9 // Halftone dot radius.
	ticketToneTile    = 252 // Halftone tile width, a multiple of ticketToneStep for horizontal repetition.
)

func ticketTierFor(w float32) contTier {
	switch {
	case w >= ticketThreeW:
		return contThree
	case w >= 640:
		return contTwo
	}
	return contCompact
}

// ticketGeo positions the stamp (cover), perforation line, postmark, and text columns.
type ticketGeo struct {
	stamp        coverFrame
	perfX        float32
	markX, markY float32
	mainX, mainW float32
}

func ticketGeoFor(w float32, tier contTier) ticketGeo {
	if tier == contCompact {
		return ticketGeo{
			stamp: coverFrame{x: homeCardPad, y: homeCardPad, w: ticketSmallStampW, h: ticketSmallStampH, inset: ticketSmallInset},
			perfX: ticketSmallPerfX, markX: ticketSmallMarkX, markY: ticketSmallMarkY,
			mainX: ticketSmallMainX, mainW: w - ticketSmallMainX - homeCardPad,
		}
	}
	s := coverFrame{x: w - ticketStampRight, y: ticketStampTop, w: ticketStampW, h: ticketStampH, inset: ticketStampInset}
	g := ticketGeo{stamp: s, perfX: s.x - ticketPerfGap, markX: s.x + ticketMarkDX, markY: s.y + ticketMarkDY, mainX: ticketMainX}
	g.mainW = g.perfX - ticketMainX - ticketPerfGap
	if tier == contThree {
		g.mainW = g.alsoX() - ticketAlsoMainGap
	}
	return g
}

func (g ticketGeo) alsoX() float32 { return g.perfX - ticketAlsoGap - ticketAlsoW }

// ticketSerial pads whole chapter numbers to three digits, keeps decimal text, and uses EX for unknown or nonpositive numbers.
func ticketSerial(n float64) string {
	if !(n > 0) || math.IsInf(n, 1) {
		return "EX"
	}
	// Work with decimal text directly because a server chapter number can exceed int range.
	whole, frac, _ := strings.Cut(strconv.FormatFloat(n, 'f', -1, 64), ".")
	for len(whole) < 3 {
		whole = "0" + whole
	}
	if frac != "" {
		return whole + "." + frac
	}
	return whole
}

// ticketPage is the one-based reading position; zero means not started. A zero pages count means the total is unknown.
func ticketPage(ch home.Chapter) (page, pages int) {
	if ch.LastReadAt > 0 {
		page = max(0, ch.LastPage) + 1
		if ch.Pages > 0 {
			page = min(page, ch.Pages)
		}
	}
	return page, ch.Pages
}

type ticketField struct{ k, v string }

func ticketFields(m locales.Messages, r homeRead, now int64) []ticketField {
	ch := r.Target.Chapter
	no := m.HomeTicketExtra()
	if ch.Number > 0 {
		no = m.HomeTicketNumber(strconv.FormatFloat(ch.Number, 'f', -1, 64))
	}
	page, pages := ticketPage(ch)
	of := "?"
	if pages > 0 {
		of = strconv.Itoa(pages)
	}
	return []ticketField{
		{m.HomeTicketChapter(), no},
		{m.HomeTicketPage(), strconv.Itoa(page) + " / " + of},
		{m.HomeTicketLastRead(), homeAgo(m, r.at, now)},
		{m.HomeTicketUnread(), m.HomeChapters(r.unread)},
	}
}

type barState uint8

const (
	barAhead barState = iota // Not yet read.
	barRead
	barHere // Current page.
)

// ticketBar represents one page in the barcode.
type ticketBar struct {
	x, w  float32
	state barState
}

// ticketBars makes width 1–3 and gap 2–3 deterministic from the seed and page index, so a work keeps the same pattern.
// Scale all bars together to fit width while keeping the current bar visible. When unstarted (page zero), mark the first bar current.
func ticketBars(seed, pages, page int, width float32) []ticketBar {
	if pages <= 0 {
		return nil
	}
	here := max(page, 1) - 1
	bars := make([]ticketBar, pages)
	var x float32
	for j := range bars {
		r := barNoise(seed, j)
		w, gap := float32(1), float32(2)
		switch {
		case r >= 0.8:
			w = 3
		case r >= 0.45:
			w = 2
		}
		if r > 0.6 {
			gap = 3
		}
		st := barAhead
		switch {
		case j == here:
			st = barHere
		case j < here:
			st = barRead
		}
		bars[j] = ticketBar{x: x, w: w, state: st}
		x += w + gap
	}
	if total := x - 2; width > 0 && total > width {
		k := width / total
		for j := range bars {
			bars[j].x *= k
			bars[j].w *= k
		}
	}
	return bars
}

// barNoise produces a deterministic splitmix64 pseudo-random value in [0, 1).
func barNoise(seed, j int) float64 {
	z := uint64(seed)*0x9e3779b97f4a7c15 + uint64(j+1)*0xbf58476d1ce4e5b9
	z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
	z = (z ^ z>>27) * 0x94d049bb133111eb
	z ^= z >> 31
	return float64(z>>11) / (1 << 53)
}

func stampPaperColor(t *ui.Theme) style.Color {
	if t.Dark {
		return style.Hex("#2c2c2c")
	}
	return style.Hex("#fbfbfb")
}

func ticketInk(t *ui.Theme) style.Color {
	if t.Dark {
		return style.RGBA(255, 255, 255, 0.7)
	}
	return style.RGBA(17, 17, 17, 0.62)
}

// stampPaper subtracts edge circles from a rectangle using EvenOdd; distribute perforations evenly and meet at the corners.
func stampPaper(paper style.Color) func(p *ui.Painter, r ui.Rect) {
	return func(p *ui.Painter, r ui.Rect) {
		var path ui.Path
		path.MoveTo(r.X, r.Y)
		path.LineTo(r.X+r.W, r.Y)
		path.LineTo(r.X+r.W, r.Y+r.H)
		path.LineTo(r.X, r.Y+r.H)
		path.Close()
		nx := max(1, int(math.Round(float64(r.W/ticketHoleGap))))
		ny := max(1, int(math.Round(float64(r.H/ticketHoleGap))))
		for i := 0; i <= nx; i++ {
			x := r.X + r.W*float32(i)/float32(nx)
			path.Circle(x, r.Y, ticketHoleR)
			path.Circle(x, r.Y+r.H, ticketHoleR)
		}
		for i := 1; i < ny; i++ {
			y := r.Y + r.H*float32(i)/float32(ny)
			path.Circle(r.X, y, ticketHoleR)
			path.Circle(r.X+r.W, y, ticketHoleR)
		}
		path.FillRule(ui.EvenOdd)
		p.Clip(r, 0, func() { p.FillPath(&path, paper) })
	}
}

// ticketNotch cuts a semicircle at the perforation line on the top (y=0) or bottom (y=1) edge.
func ticketNotch(perfX, w, y float32) ui.RadialGradient {
	return ui.RadialGradient{Center: ui.Point{X: perfX / w, Y: y}, Radius: ticketNotchR,
		Stops: []ui.GradientStop{{Color: style.Transparent, At: 0.96}, {Color: style.RGB(0, 0, 0), At: 1}}}
}

// Reverse the plain-card veil: stronger on the left ticket face, fading toward the perforation so the stamp side retains cover color.
func ticketVeil(t *ui.Theme, w, perfX float32, tier contTier) ui.LinearGradient {
	at := func(px float32) float32 { return min(max(px/w, 0), 1) }
	if tier == contCompact {
		return ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
			{Color: contVeil(t, 0), At: 0}, {Color: contVeil(t, 0.1), At: at(perfX - 20)},
			{Color: contVeil(t, 0.76), At: at(perfX + 40)}, {Color: contVeil(t, 0.86), At: 1}}}
	}
	return ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
		{Color: contVeil(t, 0.82), At: 0}, {Color: contVeil(t, 0.7), At: at(perfX * 0.5)},
		{Color: contVeil(t, 0.3), At: at(perfX - 40)}, {Color: contVeil(t, 0), At: at(perfX + 20)}}}
}

// toneTile is a white halftone bitmap generated once per process, tinted by theme and tiled horizontally.
var toneTile = sync.OnceValue(func() *ui.Bitmap {
	const h = home.CardH
	img := image.NewRGBA(image.Rect(0, 0, ticketToneTile, h))
	for y := range h {
		for x := range ticketToneTile {
			dx := float64(x%ticketToneStep) + 0.5 - ticketToneStep/2
			dy := float64(y%ticketToneStep) + 0.5 - ticketToneStep/2
			// Match the design's radial gradient with a solid 0.9 core and a 0.4 fading rim.
			a := min(max((1.3-math.Hypot(dx, dy))/0.4, 0), 1)
			v := uint8(a * 255)
			img.SetRGBA(x, y, color.RGBA{v, v, v, v})
		}
	}
	return ui.NewBitmap(img)
})

// ticketTone fades the halftone away from the ticket face through toneMask. The ticket face is on the right in compact mode.
func ticketTone(tier contTier) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	ink := style.RGBA(0, 0, 0, 0.09)
	if t.Dark {
		ink = style.RGBA(255, 255, 255, 0.1)
	}
	black := style.RGB(0, 0, 0)
	mask := ui.LinearGradient{Angle: 100, Stops: []ui.GradientStop{
		{Color: black, At: 0}, {Color: black.Alpha(0.5), At: 0.3}, {Color: style.Transparent, At: 0.52}}}
	if tier == contCompact {
		mask = ui.LinearGradient{Angle: 260, Stops: []ui.GradientStop{
			{Color: black, At: 0}, {Color: black.Alpha(0.45), At: 0.34}, {Color: style.Transparent, At: 0.62}}}
	}
	bmp := toneTile()
	ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).IgnoreInput(true).
		Mask(ui.Mask{Image: mask}).
		Draw(func(p *ui.Painter, r ui.Rect) {
			for x := float32(0); x < r.W; x += ticketToneTile {
				w := min(ticketToneTile, r.W-x)
				p.ImageRegion(bmp, ui.Rect{W: w, H: r.H}, ui.Rect{X: r.X + x, Y: r.Y, W: w, H: r.H}, ui.ImageOptions{Tint: ink})
			}
		})
}

// ticketPerf draws a row of background-color dots to suggest a tear line.
func ticketPerf(perfX float32) {
	hole := style.Palette.Background
	ui.Box().Style(style.Position(style.Absolute), style.Left(perfX-ticketPerfDotR), style.Top(ticketPerfInset), style.Bottom(ticketPerfInset), style.Width(2*ticketPerfDotR)).IgnoreInput(true).
		Draw(func(p *ui.Painter, r ui.Rect) {
			cx := r.X + r.W/2
			for y := r.Y + ticketPerfDotStep/2; y+ticketPerfDotR <= r.Y+r.H; y += ticketPerfDotStep {
				p.Fill(ui.Rect{X: cx - ticketPerfDotR, Y: y - ticketPerfDotR, W: 2 * ticketPerfDotR, H: 2 * ticketPerfDotR}, hole, ticketPerfDotR)
			}
		})
}

// ticketMark draws a double-ring postmark and rotates its three text lines by -14 degrees; the circular rings need no rotation.
func (a *app) ticketMark(r homeRead, g ticketGeo) {
	c := ui.Current()
	ink := ticketInk(ui.Untrack(c.Theme))
	m := locales.In(c.Locale())
	page, pages := ticketPage(r.Target.Chapter)
	state, mid := m.HomeTicketRead(), strconv.Itoa(page)
	if page == 0 {
		state = m.HomeTicketUnread()
	}
	if pages > 0 {
		mid += "/" + strconv.Itoa(pages)
	}
	ui.Box().Style(
		style.Position(style.Absolute), style.Left(g.markX), style.Top(g.markY),
		style.Width(ticketMarkD), style.Height(ticketMarkD), style.Radius(ticketMarkD/2),
		style.BorderWidth(2), style.BorderColor(ink), style.Align(style.Center), style.Justify(style.Center),
	).IgnoreInput(true).Children(func() {
		ui.Box().Style(style.Position(style.Absolute), style.Top(ticketMarkRing), style.Left(ticketMarkRing), style.Right(ticketMarkRing), style.Bottom(ticketMarkRing), style.Radius(ticketMarkD/2-ticketMarkRing), style.BorderWidth(1), style.BorderColor(ink))
		ui.Column().Style(style.Gap(1), style.Align(style.Center), style.Rotate(ticketMarkAngle)).Children(func() {
			ui.Text(state).Style(style.FontSize(fontSmall), style.FontWeight(600), style.LetterSpacing(2), style.TextColor(ink), style.SingleLine(true))
			ui.Text(mid).Style(style.FontSize(fontHead), style.FontWeight(800), style.FontFeatures("tnum"), style.LineHeight(1.1), style.TextColor(ink), style.SingleLine(true))
			ui.Text(homeAgo(m, r.at, a.now.Unix())).Style(style.FontSize(fontSmall), style.LetterSpacing(1), style.TextColor(ink), style.SingleLine(true))
		})
	})
}

// contTicket lays out the ticket face on the left and stamp stub on the right, moving the stamp to the left in compact mode.
func (a *app) contTicket(p *homePage, r homeRead, w float32) {
	c := ui.Current()
	tier := ticketTierFor(w)
	g := ticketGeoFor(w, tier)
	m := a.homeManga(r)
	t := ui.Untrack(c.Theme)
	ui.Column().Style(style.Grow(1)).Mask(ui.Mask{Image: ticketNotch(g.perfX, w, 0)}).Children(func() {
		ui.Column().Style(style.Grow(1), style.Radius(chromeR), style.Overflow(style.Clip)).Mask(ui.Mask{Image: ticketNotch(g.perfX, w, 1)}).Children(func() {
			a.contBackdrop(m, w, g.stamp.x, ticketVeil(t, w, g.perfX, tier))
			ticketTone(tier)
			ticketPerf(g.perfX)
			covers := &contCovers{}
			a.contCover(covers, m, g.stamp)
			a.ticketMark(r, g)
			if tier == contCompact {
				a.ticketCompact(covers, p, r, m, g)
				return
			}
			a.ticketMain(covers, p, r, m, g, tier)
			if tier == contThree {
				a.ticketAlso(p, g)
			}
		})
	})
}

func ticketEyebrow(s string) ui.Element {
	return ui.Text(s).Style(style.FontSize(fontSmall), style.FontWeight(600), style.LetterSpacing(2), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
}

func (a *app) ticketMain(covers *contCovers, p *homePage, r homeRead, m *manga, g ticketGeo, tier contTier) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	fields := ticketFields(msgs, r, a.now.Unix())
	if g.mainW < ticketFourCols {
		fields = fields[:2]
	}
	ui.Column().Style(style.Position(style.Absolute), style.Left(g.mainX), style.Top(ticketMainY), style.Bottom(ticketMainY), style.Width(g.mainW)).Children(func() {
		ui.Row().Style(style.Gap(12), style.Align(style.Baseline)).Children(func() {
			ticketEyebrow(msgs.HomeTicketEyebrow())
			ui.Spacer()
			ticketEyebrow("No." + ticketSerial(r.Target.Chapter.Number))
		})
		ui.Row().Style(style.Gap(12), style.Align(style.Baseline), style.MinWidth(0), style.Margin(12, 0, 0, 0)).Children(func() {
			ui.Text(m.title).Style(style.FontSize(fontPage), style.FontWeight(800), style.SingleLine(true), style.MinWidth(0))
			if r.author != "" {
				ui.Text(r.author).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
			}
		})
		a.contChapter(r, m, true, ticketLead(msgs, r)).Style(style.Margin(12, 0, 0, 0))
		ticketFieldGrid(fields, 16).Style(style.Margin(24, 0, 0, 0))
		ui.Box().Style(style.Grow(1))
		a.ticketBarcode(r, m, g.mainW)
		ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Margin(14, 0, 0, 0)).Children(func() {
			a.contButtons(covers, p, r, m, false)
			if tier == contTwo {
				a.ticketMinis(p, true)
			}
		})
	})
}

func (a *app) ticketCompact(covers *contCovers, p *homePage, r homeRead, m *manga, g ticketGeo) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	ui.Column().Style(style.Position(style.Absolute), style.Left(g.mainX), style.Top(ticketMainY), style.Bottom(ticketMainY), style.Width(g.mainW)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
			ticketEyebrow(msgs.CommonContinueReading())
			ui.Spacer()
			ticketEyebrow("No." + ticketSerial(r.Target.Chapter.Number))
		})
		ui.Text(m.title).Style(style.FontSize(fontHead), style.FontWeight(800), style.SingleLine(true), style.MinWidth(0), style.Margin(8, 0, 0, 0))
		a.contChapter(r, m, false, ticketLead(msgs, r)).Style(style.Margin(8, 0, 0, 0))
		ticketFieldGrid(ticketFields(msgs, r, a.now.Unix())[:2], 12).Style(style.Margin(16, 0, 0, 0))
		ui.Box().Style(style.Grow(1))
		if len(p.reads) > 1 {
			ui.Row().Style(style.Margin(0, 0, 10, 0)).Children(func() { a.ticketMinis(p, false) })
		}
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() { a.contButtons(covers, p, r, m, g.mainW < ticketTightW) })
	})
}

func ticketLead(m locales.Messages, r homeRead) string {
	if r.Target.Next {
		return m.HomeNextChapter()
	}
	return m.HomeTicketReading()
}

func ticketFieldGrid(fields []ticketField, gap float32) ui.Element {
	return ui.Row().Style(style.Gap(gap)).Children(func() {
		for _, f := range fields {
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Text(f.k).Style(style.FontSize(fontSmall), style.LetterSpacing(1), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				ui.Text(f.v).Style(style.FontSize(fontHead), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
			})
		}
	})
}

// ticketBarcode draws one bar per page. Unknown totals reserve empty space so the buttons do not jump.
func (a *app) ticketBarcode(r homeRead, m *manga, w float32) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	page, pages := ticketPage(r.Target.Chapter)
	box := ui.Box().Style(style.Height(ticketBarH), style.NoShrink(true))
	bars := ticketBars(m.id, pages, page, w)
	if len(bars) == 0 {
		return
	}
	accent, _ := coverAccent(m, t)
	on, off := style.RGBA(17, 17, 17, 0.86), style.RGBA(17, 17, 17, 0.18)
	if t.Dark {
		on, off = style.RGBA(255, 255, 255, 0.88), style.RGBA(255, 255, 255, 0.2)
	}
	label := msgs.HomeChapterNotStarted()
	if page > 0 {
		label = msgs.HomeReadPageOf(page, pages)
	}
	box.Label(label).Draw(func(p *ui.Painter, rc ui.Rect) {
		for _, b := range bars {
			k := off
			switch b.state {
			case barRead:
				k = on
			case barHere:
				k = accent
			}
			p.Fill(ui.Rect{X: rc.X + b.x, Y: rc.Y, W: b.w, H: rc.H}, k, 0)
		}
	})
}

// ticketMinis shows selectable covers for the other works, excluding the current one.
func (a *app) ticketMinis(p *homePage, right bool) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	cur := p.cur % len(p.reads)
	row := ui.Row().Style(style.Height(ctrlH), style.Gap(6), style.Align(style.Center)).Label(msgs.HomeAlsoReading())
	if right {
		row.Style(style.Grow(1), style.Justify(style.End))
	}
	row.Children(func() {
		for i, x := range p.reads {
			if i == cur {
				continue
			}
			i := i
			m := a.homeManga(x)
			b := ui.ButtonBase().Key("mini:"+strconv.Itoa(m.id)).Label(msgs.HomeSwitchManga(m.title)).Tooltip(m.title).Style(
				style.Width(contMiniW), style.Height(contMiniH), style.Radius(miniR),
				style.Overflow(style.Clip), style.NoShrink(true), style.Background(style.Palette.Surface),
				style.Hover(style.Y(-2)),
			)
			b.Children(func() { a.contThumb(b, m) })
			b.OnClick(act(func() { p.cur = i }))
		}
	})
}

// ticketAlso lists up to four other works vertically in the three-column layout, each with its serial.
func (a *app) ticketAlso(p *homePage, g ticketGeo) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	cur := p.cur % len(p.reads)
	now := a.now.Unix()
	ui.Row().Style(style.Position(style.Absolute), style.Left(g.alsoX()), style.Top(homeCardPad), style.Width(ticketAlsoW), style.Height(home.CardH-2*homeCardPad), style.Gap(10), style.Align(style.Stretch)).Label(msgs.HomeAlsoReading()).Children(func() {
		ui.Column().Style(style.Padding(6, 0, 0, 0), style.Gap(4), style.NoShrink(true)).Children(func() {
			for _, ch := range msgs.HomeTicketAlsoReadingVertical() {
				ui.Text(string(ch)).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
			}
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(8)).Children(func() {
			n := 0
			for i, x := range p.reads {
				if i == cur || n == ticketAlsoRows {
					continue
				}
				i, x := i, x
				n++
				m := a.homeManga(x)
				row := ui.ButtonBase().Key("queue:"+strconv.Itoa(m.id)).Label(msgs.HomeSwitchManga(m.title)).Style(
					style.Grow(1), style.Basis(0), style.MinHeight(0), style.Padding(0, 10, 0, 6),
					style.Gap(12), style.Radius(contRowR), style.Align(style.Center),
					style.Hover(style.Background(contInk(t, 0.035, 0.07))),
				)
				row.Children(func() {
					thumb := ui.Box().Style(style.Width(ticketAlsoThumbW), style.Height(ticketAlsoThumbH), style.Radius(miniR), style.Overflow(style.Clip), style.NoShrink(true), style.Background(style.Palette.Surface))
					thumb.Children(func() { a.contThumb(thumb, m) })
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Text(m.title).Style(style.FontSize(fontBody), style.FontWeight(500), style.TextColor(style.Palette.Text), style.SingleLine(true), style.MinWidth(0))
						ui.Text(homeAlsoReadingProgress(msgs, x, now)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
					})
					ui.Text("No."+ticketSerial(x.Target.Chapter.Number)).Style(style.FontSize(fontSmall), style.LetterSpacing(1), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
				})
				row.OnClick(act(func() { p.cur = i }))
			}
			for ; n < ticketAlsoRows; n++ {
				ui.Box().Style(style.Grow(1), style.Basis(0))
			}
		})
	})
}
