package main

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
	if !(n > 0) || math.IsInf(n, 1) {
		return "EX"
	}
	// 直接切十进制文本：话号来自服务端，可能超出 int 范围
	whole, frac, _ := strings.Cut(strconv.FormatFloat(n, 'f', -1, 64), ".")
	for len(whole) < 3 {
		whole = "0" + whole
	}
	if frac != "" {
		return whole + "." + frac
	}
	return whole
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

// stampPaper 画邮票纸边：矩形减去一圈落在边上的圆（EvenOdd），齿孔在四角对齐、沿边均分。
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

// ticketNotch 是卡片上（y=0）或下（y=1）边齿孔线处的半圆缺口。
func ticketNotch(perfX, w, y float32) ui.RadialGradient {
	return ui.RadialGradient{Center: ui.Point{X: perfX / w, Y: y}, Radius: ticketNotchR,
		Stops: []ui.GradientStop{{Color: style.Transparent, At: 0.96}, {Color: style.RGB(0, 0, 0), At: 1}}}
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
func ticketTone(tier contTier) {
	c := ui.Current()
	t := c.Theme()
	ink := style.RGBA(0, 0, 0, 0.09)
	if t.Dark {
		ink = style.RGBA(255, 255, 255, 0.1)
	}
	black := style.RGB(0, 0, 0)
	// TODO(mygo 1.0): .Alpha is not in 1.0: see docs/ui/migration.md
	mask := ui.LinearGradient{Angle: 100, Stops: []ui.GradientStop{
		{Color: black, At: 0}, {Color: black.Alpha(0.5), At: 0.3}, {Color: style.Transparent, At: 0.52}}}
	if tier == contCompact {
		mask = ui.LinearGradient{Angle: 260, Stops: []ui.GradientStop{
			{Color: black, At: 0}, {Color: black.Alpha(0.45), At: 0.34}, {Color: style.Transparent, At: 0.62}}}
	}
	bmp := toneTile()
	// TODO(mygo 1.0): masks are el.Mask(ui.Mask{Image: ui.LinearGradient{…}}) in 1.0
	ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).IgnoreInput(true).MaskLinearGradient(mask).
		Draw(func(p *ui.Painter, r ui.Rect) {
			for x := float32(0); x < r.W; x += ticketToneTile {
				w := min(ticketToneTile, r.W-x)
				p.ImageRegion(bmp, ui.Rect{W: w, H: r.H}, ui.Rect{X: r.X + x, Y: r.Y, W: w, H: r.H}, ui.ImageOptions{Tint: ink})
			}
		})
}

// ticketPerf 是齿孔线：一列底色圆点，像撕票的虚线。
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

// ticketMark 是邮戳：双圈，中间三行字转 −14°（圈是圆的，转不转一样）。
func (a *app) ticketMark(r homeRead, g ticketGeo) {
	c := ui.Current()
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
	// TODO(mygo 1.0): .Left(g.markX) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Top(g.markY) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(style.Position(style.Absolute), style.Left(g.markX), style.Top(g.markY), style.Radius(ticketMarkD/2), style.BorderWidth(2), style.BorderColor(ink), style.Opacity(0.9), style.Align(style.Center), style.Justify(style.Center)).Size(ticketMarkD, ticketMarkD).
		IgnoreInput(true).Children(func() {
		// TODO(mygo 1.0): .Border(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Position(style.Absolute), style.Top(ticketMarkRing), style.Left(ticketMarkRing), style.Right(ticketMarkRing), style.Bottom(ticketMarkRing), style.Radius(ticketMarkD/2-ticketMarkRing), style.BorderWidth(1), style.BorderColor(ink))
		// TODO(mygo 1.0): an element's transform is attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate, s.Skew…, or s.Pose(s.Transform{…}), or ui.Transforms([]s.Transform{…}) in the order given); painting takes a ui.Matrix (p.Transform)
		ui.Column().Style(style.Gap(1), style.Align(style.Center)).Transform(ui.Rotation(ticketMarkAngle)).Children(func() {
			// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(state).Style(style.FontSize(fontSmall), style.FontWeight(600), style.LetterSpacing(2), style.TextColor(ink), style.SingleLine(true))
			// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(mid).Style(style.FontSize(fontHead), style.FontWeight(800), style.FontFeatures("tnum"), style.LineHeight(1.1), style.TextColor(ink), style.SingleLine(true))
			// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(homeAgo(m, r.at, a.now.Unix())).Style(style.FontSize(fontSmall), style.LetterSpacing(1), style.TextColor(ink), style.SingleLine(true))
		})
	})
}

// contTicket 是继续阅读的「票据」样式：左边票面，右边邮票存根（紧凑档邮票在左）。
func (a *app) contTicket(p *homePage, r homeRead, w float32) {
	c := ui.Current()
	tier := ticketTierFor(w)
	g := ticketGeoFor(w, tier)
	m := a.homeManga(r)
	t := c.Theme()
	// 上下缺口各用一层单个径向渐变的遮罩：多层 Masks 会生成整卡大小的遮罩位图，按小数像素滚动时每帧重画
	// TODO(mygo 1.0): masks are el.Mask(ui.Mask{Image: ui.RadialGradient{…}}) in 1.0
	ui.Column().Style(style.Grow(1)).MaskRadialGradient(ticketNotch(g.perfX, w, 0)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Radius(chromeR), style.Overflow(style.Clip)).MaskRadialGradient(ticketNotch(g.perfX, w, 1)).Children(func() {
			a.contBackdrop(m, w, g.stamp.x, ticketVeil(t, w, g.perfX, tier))
			ticketTone(tier)
			ticketPerf(g.perfX)
			a.contCover(m, g.stamp)
			a.ticketMark(r, g)
			if tier == contCompact {
				a.ticketCompact(p, r, m, g)
				return
			}
			a.ticketMain(p, r, m, g, tier)
			if tier == contThree {
				a.ticketAlso(p, g)
			}
		})
	})
}

func ticketEyebrow(s string) ui.Element {
	return ui.Text(s).Style(style.FontSize(fontSmall), style.FontWeight(600), style.LetterSpacing(2), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
}

func (a *app) ticketMain(p *homePage, r homeRead, m *manga, g ticketGeo, tier contTier) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	fields := ticketFields(msgs, r, a.now.Unix())
	if g.mainW < ticketFourCols {
		fields = fields[:2]
	}
	// TODO(mygo 1.0): .Left(g.mainX) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Width(g.mainW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
			a.contButtons(p, r, m, false)
			if tier == contTwo {
				a.ticketMinis(p, true)
			}
		})
	})
}

func (a *app) ticketCompact(p *homePage, r homeRead, m *manga, g ticketGeo) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	// TODO(mygo 1.0): .Left(g.mainX) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Width(g.mainW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(p.reads) > 1 {
			ui.Row().Style(style.Margin(0, 0, 10, 0)).Children(func() { a.ticketMinis(p, false) })
		}
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() { a.contButtons(p, r, m, g.mainW < ticketTightW) })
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

// ticketBarcode 每页一根竖条；页数未知不画，只留空位让按钮不跳。
func (a *app) ticketBarcode(r homeRead, m *manga, w float32) {
	c := ui.Current()
	t := c.Theme()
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

// ticketMinis 是另外几部的小封面（不含当前这部），点了切过去。
func (a *app) ticketMinis(p *homePage, right bool) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	cur := p.cur % len(p.reads)
	row := ui.Row().Style(style.Height(ctrlH), style.Gap(6), style.Align(style.Center)).Label(msgs.HomeAlsoReading())
	if right {
		// TODO(mygo 1.0): .Justify is an attribute now: put s.Justify(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
		row.Grow(1).Justify(style.End)
	}
	row.Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, x := range p.reads {
			if i == cur {
				continue
			}
			m := a.homeManga(x)
			b := ui.ButtonBase().Key("mini:"+strconv.Itoa(m.id)).Label(msgs.HomeSwitchManga(m.title)).Tooltip(m.title).
				Size(contMiniW, contMiniH).Style(style.Radius(miniR), style.Overflow(style.Clip), style.NoShrink(true), style.Background(style.Palette.Surface))
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if b.Hovered() {
				// TODO(mygo 1.0): an element's transform is attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate, s.Skew…, or s.Pose(s.Transform{…}), or ui.Transforms([]s.Transform{…}) in the order given); painting takes a ui.Matrix (p.Transform)
				b.Transform(ui.Translation(0, -2))
			}
			b.Children(func() { a.contThumb(b, m) })
			b.OnClick(func() { p.cur = i })
		}
	})
}

// ticketAlso 是三栏时竖排的「也在读」：另外最多四部，每行带票号。
func (a *app) ticketAlso(p *homePage, g ticketGeo) {
	c := ui.Current()
	t := c.Theme()
	msgs := locales.In(c.Locale())
	cur := p.cur % len(p.reads)
	now := a.now.Unix()
	// TODO(mygo 1.0): .Left(g.alsoX()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Position(style.Absolute), style.Left(g.alsoX()), style.Top(homeCardPad), style.Gap(10), style.Align(style.Stretch)).Size(ticketAlsoW, home.CardH-2*homeCardPad).Label(msgs.HomeAlsoReading()).Children(func() {
		ui.Column().Style(style.Padding(6, 0, 0, 0), style.Gap(4), style.NoShrink(true)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, ch := range msgs.HomeTicketAlsoReadingVertical() {
				ui.Text(string(ch)).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
			}
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(8)).Children(func() {
			n := 0
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, x := range p.reads {
				if i == cur || n == ticketAlsoRows {
					continue
				}
				n++
				m := a.homeManga(x)
				row := ui.ButtonBase().Key("queue:"+strconv.Itoa(m.id)).Label(msgs.HomeSwitchManga(m.title)).Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Padding(0, 10, 0, 6), style.Gap(12), style.Radius(contRowR), style.Align(style.Center))
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if row.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					row.Background(contInk(t, 0.035, 0.07))
				}
				row.Children(func() {
					thumb := ui.Box().Size(ticketAlsoThumbW, ticketAlsoThumbH).Style(style.Radius(miniR), style.Overflow(style.Clip), style.NoShrink(true), style.Background(style.Palette.Surface))
					thumb.Children(func() { a.contThumb(thumb, m) })
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Text(m.title).Style(style.FontSize(fontBody), style.FontWeight(500), style.TextColor(style.Palette.Text), style.SingleLine(true), style.MinWidth(0))
						ui.Text(homeAlsoReadingProgress(msgs, x, now)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
					})
					ui.Text("No."+ticketSerial(x.Target.Chapter.Number)).Style(style.FontSize(fontSmall), style.LetterSpacing(1), style.FontFeatures("tnum"), style.TextColor(style.Palette.
						TextMuted), style.SingleLine(true), style.NoShrink(true))
				})
				row.OnClick(func() { p.cur = i })
			}
			for ; n < ticketAlsoRows; n++ {
				ui.Box().Style(style.Grow(1), style.Basis(0))
			}
		})
	})
}
