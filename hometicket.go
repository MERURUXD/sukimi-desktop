package main

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 票据样式的尺寸（设计稿 Continue.dc.html 的 ticket 分支）。
const (
	ticketThreeW = 1120 // 三栏比常规宽：票面、竖排也在读、邮票存根要并排放下

	ticketStampW      = 228
	ticketStampH      = 300
	ticketStampRight  = 248 // 邮票左边离卡片右边
	ticketStampTop    = 22
	ticketStampInset  = 12
	ticketSmallStampW = 140
	ticketSmallStampH = 188
	ticketSmallInset  = 9
	ticketHoleR       = 4  // 齿孔半径
	ticketHoleGap     = 12 // 齿孔间距（按边长取整后均分）

	ticketPerfGap     = 20  // 齿孔线在邮票左边多远
	ticketSmallPerfX  = 180 // 紧凑档齿孔线
	ticketPerfInset   = 16  // 齿孔线上下留白
	ticketPerfDotR    = 1.9 // 齿孔线圆点
	ticketPerfDotStep = 10
	ticketNotchR      = 11 // 卡片上下边的半圆缺口

	ticketMarkD      = 104 // 邮戳直径
	ticketMarkRing   = 6   // 内圈缩进
	ticketMarkAngle  = -14
	ticketMarkDX     = -38 // 宽档邮戳相对邮票：压住左下角
	ticketMarkDY     = 182
	ticketSmallMarkX = 38 // 紧凑档邮戳盖在小邮票下面的存根空白上
	ticketSmallMarkY = 220

	ticketMainX       = 28
	ticketMainY       = 24
	ticketSmallMainX  = 200
	ticketAlsoW       = 300 // 竖排也在读一栏
	ticketAlsoGap     = 20  // 也在读与齿孔线
	ticketAlsoMainGap = 60
	ticketAlsoRows    = homeReads - 1
	ticketAlsoThumbW  = 45
	ticketAlsoThumbH  = 60
	ticketFourCols    = 440 // 票面宽到这么多，字段放四列
	ticketTightW      = 180 // 紧凑档票面窄于此时两颗按钮并排放不下，主按钮省掉图标
	ticketBarH        = 28
	ticketToneStep    = 6   // 网点间距
	ticketToneDotR    = 0.9 // 网点半径
	ticketToneTile    = 252 // 网点位图宽（ticketToneStep 的整倍数），横向平铺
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

// ticketGeo 是票据各块的位置：邮票（封面）、齿孔线、邮戳、票面文字列。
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

// ticketSerial 是票号：话号补三位，带小数的照写；解析不出话号（≤ 0）的当番外写 EX。
func ticketSerial(n float64) string {
	if n <= 0 {
		return "EX"
	}
	whole := int(n)
	s := strconv.Itoa(whole)
	for len(s) < 3 {
		s = "0" + s
	}
	if f := strconv.FormatFloat(n, 'f', -1, 64); float64(whole) != n {
		s += f[len(strconv.Itoa(whole)):]
	}
	return s
}

// ticketPage 是读到第几页（1 起），还没开始读是 0；pages 为 0 表示页数未知。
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
	barAhead barState = iota // 还没读到
	barRead
	barHere // 读到的这一页
)

// ticketBar 是条形码的一根竖条，一页一根。
type ticketBar struct {
	x, w  float32
	state barState
}

// ticketBars 排条形码：宽 1–3、间距 2–3，由 seed 和页序定，同一部作品每次一样；
// 排不下 width 时整体按比例压窄，读到的那一根始终露在里面。page 为 0（还没开始读）时第一根标成当前页。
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

// barNoise 是 [0, 1) 的确定伪随机数（splitmix64）。
func barNoise(seed, j int) float64 {
	z := uint64(seed)*0x9e3779b97f4a7c15 + uint64(j+1)*0xbf58476d1ce4e5b9
	z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
	z = (z ^ z>>27) * 0x94d049bb133111eb
	z ^= z >> 31
	return float64(z>>11) / (1 << 53)
}

func stampPaperColor(t *ui.Theme) ui.Color {
	if t.Dark {
		return ui.Hex("#2c2c2c")
	}
	return ui.Hex("#fbfbfb")
}

func ticketInk(t *ui.Theme) ui.Color {
	if t.Dark {
		return ui.RGBA(255, 255, 255, 0.7)
	}
	return ui.RGBA(17, 17, 17, 0.62)
}

// stampPaper 画邮票纸边：矩形减去一圈落在边上的圆（EvenOdd），齿孔在四角对齐、沿边均分。
func stampPaper(paper ui.Color) func(p *ui.Painter, r ui.Rect) {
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

// ticketNotch 是卡片上（y=0）或下（y=1）边齿孔线处的半圆缺口。
func ticketNotch(perfX, w, y float32) ui.RadialGradient {
	return ui.RadialGradient{Center: ui.Point{X: perfX / w, Y: y}, Radius: ticketNotchR,
		Stops: []ui.GradientStop{{Color: ui.Transparent, At: 0.96}, {Color: ui.RGB(0, 0, 0), At: 1}}}
}

// 罩子和常规反过来：票面一侧（左）浓，往齿孔线淡下去，邮票一侧露出封面色。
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

// toneTile 是一块白色网点位图，按主题染色后横向平铺，进程内只生成一次。
var toneTile = sync.OnceValue(func() *ui.Bitmap {
	const h = home.CardH
	img := image.NewRGBA(image.Rect(0, 0, ticketToneTile, h))
	for y := range h {
		for x := range ticketToneTile {
			dx := float64(x%ticketToneStep) + 0.5 - ticketToneStep/2
			dy := float64(y%ticketToneStep) + 0.5 - ticketToneStep/2
			// 0.9 实心、外沿 0.4 渐隐，同稿里的 radial-gradient
			a := min(max((1.3-math.Hypot(dx, dy))/0.4, 0), 1)
			v := uint8(a * 255)
			img.SetRGBA(x, y, color.RGBA{v, v, v, v})
		}
	}
	return ui.NewBitmap(img)
})

// ticketTone 铺一层网点，按 toneMask 从票面一侧渐隐（紧凑档从右边的票面渐隐）。
func ticketTone(c *ui.Context, tier contTier) {
	t := c.Theme()
	ink := ui.RGBA(0, 0, 0, 0.09)
	if t.Dark {
		ink = ui.RGBA(255, 255, 255, 0.1)
	}
	black := ui.RGB(0, 0, 0)
	mask := ui.LinearGradient{Angle: 100, Stops: []ui.GradientStop{
		{Color: black, At: 0}, {Color: black.Alpha(0.5), At: 0.3}, {Color: ui.Transparent, At: 0.52}}}
	if tier == contCompact {
		mask = ui.LinearGradient{Angle: 260, Stops: []ui.GradientStop{
			{Color: black, At: 0}, {Color: black.Alpha(0.45), At: 0.34}, {Color: ui.Transparent, At: 0.62}}}
	}
	bmp := toneTile()
	ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).IgnoreInput(true).MaskLinearGradient(mask).
		Draw(func(p *ui.Painter, r ui.Rect) {
			for x := float32(0); x < r.W; x += ticketToneTile {
				w := min(ticketToneTile, r.W-x)
				p.ImageRegion(bmp, ui.Rect{W: w, H: r.H}, ui.Rect{X: r.X + x, Y: r.Y, W: w, H: r.H}, ui.ImageOptions{Tint: ink})
			}
		})
}

// ticketPerf 是齿孔线：一列底色圆点，像撕票的虚线。
func ticketPerf(c *ui.Context, perfX float32) {
	hole := c.Theme().Background
	ui.Box(c).Absolute().Left(perfX - ticketPerfDotR).Top(ticketPerfInset).Bottom(ticketPerfInset).Width(2 * ticketPerfDotR).IgnoreInput(true).
		Draw(func(p *ui.Painter, r ui.Rect) {
			cx := r.X + r.W/2
			for y := r.Y + ticketPerfDotStep/2; y+ticketPerfDotR <= r.Y+r.H; y += ticketPerfDotStep {
				p.Fill(ui.Rect{X: cx - ticketPerfDotR, Y: y - ticketPerfDotR, W: 2 * ticketPerfDotR, H: 2 * ticketPerfDotR}, hole, ticketPerfDotR)
			}
		})
}

// ticketMark 是邮戳：双圈，中间三行字转 −14°（圈是圆的，转不转一样）。
func (a *app) ticketMark(c *ui.Context, r homeRead, g ticketGeo) {
	ink := ticketInk(c.Theme())
	m := locales.In(c.Locale())
	page, pages := ticketPage(r.Target.Chapter)
	state, mid := m.HomeTicketRead(), strconv.Itoa(page)
	if page == 0 {
		state = m.HomeTicketUnread()
	}
	if pages > 0 {
		mid += "/" + strconv.Itoa(pages)
	}
	ui.Box(c).Absolute().Left(g.markX).Top(g.markY).Size(ticketMarkD, ticketMarkD).Radius(ticketMarkD/2).Border(2, ink).
		IgnoreInput(true).Opacity(0.9).Center().Children(func() {
		ui.Box(c).Absolute().Top(ticketMarkRing).Left(ticketMarkRing).Right(ticketMarkRing).Bottom(ticketMarkRing).
			Radius(ticketMarkD/2-ticketMarkRing).Border(1, ink)
		ui.Column(c).Gap(1).AlignItems(ui.Center).Transform(ui.Rotation(ticketMarkAngle)).Children(func() {
			ui.Text(c, state).FontSize(fontSmall).FontWeight(600).LetterSpacing(2).TextColor(ink).SingleLine()
			ui.Text(c, mid).FontSize(fontHead).FontWeight(800).FontFeatures("tnum").LineHeight(1.1).TextColor(ink).SingleLine()
			ui.Text(c, homeAgo(m, r.at, a.now.Unix())).FontSize(fontSmall).LetterSpacing(1).TextColor(ink).SingleLine()
		})
	})
}

// contTicket 是继续阅读的「票据」样式：左边票面，右边邮票存根（紧凑档邮票在左）。
func (a *app) contTicket(c *ui.Context, p *homePage, r homeRead, w float32) {
	tier := ticketTierFor(w)
	g := ticketGeoFor(w, tier)
	m := a.homeManga(r)
	t := c.Theme()
	// 上下缺口各用一层单个径向渐变的遮罩：多层 Masks 会生成整卡大小的遮罩位图，按小数像素滚动时每帧重画
	ui.Column(c).Grow(1).MaskRadialGradient(ticketNotch(g.perfX, w, 0)).Children(func() {
		ui.Column(c).Grow(1).Radius(chromeR).Clip().MaskRadialGradient(ticketNotch(g.perfX, w, 1)).Children(func() {
			a.contBackdrop(c, m, w, g.stamp.x, ticketVeil(t, w, g.perfX, tier))
			ticketTone(c, tier)
			ticketPerf(c, g.perfX)
			a.contCover(c, m, g.stamp)
			a.ticketMark(c, r, g)
			if tier == contCompact {
				a.ticketCompact(c, p, r, m, g)
				return
			}
			a.ticketMain(c, p, r, m, g, tier)
			if tier == contThree {
				a.ticketAlso(c, p, g)
			}
		})
	})
}

func ticketEyebrow(c *ui.Context, s string) ui.Element {
	return ui.Text(c, s).FontSize(fontSmall).FontWeight(600).LetterSpacing(2).TextColor(c.Theme().TextMuted).FontFeatures("tnum").SingleLine()
}

func (a *app) ticketMain(c *ui.Context, p *homePage, r homeRead, m *manga, g ticketGeo, tier contTier) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	fields := ticketFields(msgs, r, a.now.Unix())
	if g.mainW < ticketFourCols {
		fields = fields[:2]
	}
	ui.Column(c).Absolute().Left(g.mainX).Top(ticketMainY).Bottom(ticketMainY).Width(g.mainW).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Baseline).Children(func() {
			ticketEyebrow(c, msgs.HomeTicketEyebrow())
			ui.Spacer(c)
			ticketEyebrow(c, "No."+ticketSerial(r.Target.Chapter.Number))
		})
		ui.Row(c).Gap(12).AlignItems(ui.Baseline).MinWidth(0).Margin(12, 0, 0, 0).Children(func() {
			ui.Text(c, m.title).FontSize(fontPage).FontWeight(800).SingleLine().MinWidth(0)
			if r.author != "" {
				ui.Text(c, r.author).FontSize(fontBody).TextColor(t.TextMuted).SingleLine().Shrink(0)
			}
		})
		a.contChapter(c, r, m, true, ticketLead(msgs, r)).Margin(12, 0, 0, 0)
		ticketFieldGrid(c, fields, 16).Margin(24, 0, 0, 0)
		ui.Box(c).Grow(1)
		a.ticketBarcode(c, r, m, g.mainW)
		ui.Row(c).Gap(10).AlignItems(ui.Center).Margin(14, 0, 0, 0).Children(func() {
			a.contButtons(c, p, r, m, false)
			if tier == contTwo {
				a.ticketMinis(c, p, true)
			}
		})
	})
}

func (a *app) ticketCompact(c *ui.Context, p *homePage, r homeRead, m *manga, g ticketGeo) {
	msgs := locales.In(c.Locale())
	ui.Column(c).Absolute().Left(g.mainX).Top(ticketMainY).Bottom(ticketMainY).Width(g.mainW).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
			ticketEyebrow(c, msgs.CommonContinueReading())
			ui.Spacer(c)
			ticketEyebrow(c, "No."+ticketSerial(r.Target.Chapter.Number))
		})
		ui.Text(c, m.title).FontSize(fontHead).FontWeight(800).SingleLine().MinWidth(0).Margin(8, 0, 0, 0)
		a.contChapter(c, r, m, false, ticketLead(msgs, r)).Margin(8, 0, 0, 0)
		ticketFieldGrid(c, ticketFields(msgs, r, a.now.Unix())[:2], 12).Margin(16, 0, 0, 0)
		ui.Box(c).Grow(1)
		if len(p.reads) > 1 {
			ui.Row(c).Margin(0, 0, 10, 0).Children(func() { a.ticketMinis(c, p, false) })
		}
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() { a.contButtons(c, p, r, m, g.mainW < ticketTightW) })
	})
}

func ticketLead(m locales.Messages, r homeRead) string {
	if r.Target.Next {
		return m.HomeNextChapter()
	}
	return m.HomeTicketReading()
}

func ticketFieldGrid(c *ui.Context, fields []ticketField, gap float32) ui.Element {
	t := c.Theme()
	return ui.Row(c).Gap(gap).Children(func() {
		for _, f := range fields {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c, f.k).FontSize(fontSmall).LetterSpacing(1).TextColor(t.TextMuted).SingleLine()
				ui.Text(c, f.v).FontSize(fontHead).FontWeight(600).FontFeatures("tnum").SingleLine().MinWidth(0)
			})
		}
	})
}

// ticketBarcode 每页一根竖条；页数未知不画，只留空位让按钮不跳。
func (a *app) ticketBarcode(c *ui.Context, r homeRead, m *manga, w float32) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	page, pages := ticketPage(r.Target.Chapter)
	box := ui.Box(c).Height(ticketBarH).Shrink(0)
	bars := ticketBars(m.id, pages, page, w)
	if len(bars) == 0 {
		return
	}
	accent, _ := coverAccent(m, t)
	on, off := ui.RGBA(17, 17, 17, 0.86), ui.RGBA(17, 17, 17, 0.18)
	if t.Dark {
		on, off = ui.RGBA(255, 255, 255, 0.88), ui.RGBA(255, 255, 255, 0.2)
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

// ticketMinis 是另外几部的小封面（不含当前这部），点了切过去。
func (a *app) ticketMinis(c *ui.Context, p *homePage, right bool) {
	msgs := locales.In(c.Locale())
	cur := p.cur % len(p.reads)
	row := ui.Row(c).Height(ctrlH).Gap(6).AlignItems(ui.Center).Label(msgs.HomeAlsoReading())
	if right {
		row.Grow(1).Justify(ui.End)
	}
	row.Children(func() {
		for i, x := range p.reads {
			if i == cur {
				continue
			}
			m := a.homeManga(x)
			b := ui.ButtonBase(c.Key("mini:"+strconv.Itoa(m.id))).Label(msgs.HomeSwitchManga(m.title)).Tooltip(m.title).
				Size(contMiniW, contMiniH).Radius(miniR).Clip().Shrink(0).Background(c.Theme().Surface)
			if b.Hovered() {
				b.Transform(ui.Translation(0, -2))
			}
			b.Children(func() { a.contThumb(c, m) })
			b.OnClick(func() { p.cur = i })
		}
	})
}

// ticketAlso 是三栏时竖排的「也在读」：另外最多四部，每行带票号。
func (a *app) ticketAlso(c *ui.Context, p *homePage, g ticketGeo) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	cur := p.cur % len(p.reads)
	now := a.now.Unix()
	ui.Row(c).Absolute().Left(g.alsoX()).Top(homeCardPad).Size(ticketAlsoW, home.CardH-2*homeCardPad).Gap(10).AlignItems(ui.Stretch).Label(msgs.HomeAlsoReading()).Children(func() {
		ui.Column(c).Padding(6, 0, 0, 0).Gap(4).Shrink(0).Children(func() {
			for _, ch := range msgs.HomeTicketAlsoReadingVertical() {
				ui.Text(c, string(ch)).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted)
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
			n := 0
			for i, x := range p.reads {
				if i == cur || n == ticketAlsoRows {
					continue
				}
				n++
				m := a.homeManga(x)
				lead := msgs.HomeReadLead()
				if x.Target.Next {
					lead = msgs.HomeNextChapterLead()
				}
				row := ui.ButtonBase(c.Key("queue:"+strconv.Itoa(m.id))).Label(msgs.HomeSwitchManga(m.title)).Grow(1).Basis(0).MinHeight(0).
					Padding(0, 10, 0, 6).Gap(12).Radius(contRowR).AlignItems(ui.Center)
				if row.Hovered() {
					row.Background(contInk(t, 0.035, 0.07))
				}
				row.Children(func() {
					ui.Box(c).Size(ticketAlsoThumbW, ticketAlsoThumbH).Radius(miniR).Clip().Shrink(0).Background(t.Surface).
						Children(func() { a.contThumb(c, m) })
					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Text(c, m.title).FontSize(fontBody).FontWeight(500).TextColor(t.Text).SingleLine().MinWidth(0)
						ui.Text(c, lead+x.Target.Chapter.Name+" · "+homeAgo(msgs, x.at, now)).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0)
					})
					ui.Text(c, "No."+ticketSerial(x.Target.Chapter.Number)).FontSize(fontSmall).LetterSpacing(1).FontFeatures("tnum").
						TextColor(t.TextMuted).SingleLine().Shrink(0)
				})
				row.OnClick(func() { p.cur = i })
			}
			for ; n < ticketAlsoRows; n++ {
				ui.Box(c).Grow(1).Basis(0)
			}
		})
	})
}
