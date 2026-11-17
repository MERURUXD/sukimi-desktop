package main

import (
	"math"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
)

// 也在读队列长度：三栏时右栏正好排五行。
const homeReads = 5

// 继续阅读按卡片实际宽度分三档（PLAN.md「首页 › 继续阅读」）。
type contTier int

const (
	contCompact contTier = iota // 左上角小封面
	contTwo                     // 也在读缩成按钮右边一排小封面
	contThree                   // 右栏列出也在读完整队列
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
	contCoverW      = 228
	contCoverH      = 304
	contSmallCoverW = 96
	contSmallCoverH = 128
	contSmallCoverR = 8
	contInfoX       = homeCardPad + contCoverW + 28
	contColGap      = 32
	contProgressW   = 520
	contProgressH   = 44
	contTicks       = 20
	contRowR        = 12
	contMiniW       = 24
	contMiniH       = 32
	contEmptyPad    = 28
	contBlurShrink  = 4
)

// 也在读一栏随卡宽放宽，宽屏下不至于空出一大片。
func contQueueW(w float32) float32 {
	return min(max(float32(math.Round(float64(w)*0.26)), 300), 400)
}

type contProgress struct {
	left, right string
	notStarted  bool
	filled      int // 刻度填几格，0 表示不画刻度
	label       string
}

// 页数未知、下一话还没开始时不画空刻度；不写总话数（多个汉化组时不可靠），只写还剩几话。
func progressOf(r homeRead) contProgress {
	t := r.Target
	rest := "还剩 " + strconv.Itoa(r.unread) + " 话未读"
	switch {
	case t.Chapter.LastReadAt <= 0:
		return contProgress{left: "尚未开始", right: rest, notStarted: true, label: "这一话还没开始读"}
	case t.Bar:
		page := min(max(0, t.Chapter.LastPage)+1, t.Chapter.Pages)
		return contProgress{left: rest, right: t.Page, filled: max(1, int(math.Round(float64(t.Pct*contTicks)))),
			label: "读到第 " + strconv.Itoa(page) + " 页，共 " + strconv.Itoa(t.Chapter.Pages) + " 页"}
	}
	return contProgress{left: t.Page + " · 页数未知", right: rest, label: t.Page}
}

// 卡片罩子、刻度槽、行底都按文字色取透明度，铺在模糊封面上不发灰。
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
	contCoverWKey struct{}
	contCoverHKey struct{}
)

func (a *app) contCard(c *ui.Context, p *homePage, r homeRead, w float32) {
	tier := contTierFor(w)
	m := a.homeManga(r)
	ui.Column(c).Grow(1).Radius(chromeR).Clip().Children(func() {
		a.contBackdrop(c, m, w, tier)
		a.contCover(c, m, tier)
		if tier == contCompact {
			a.contCompact(c, p, r, m)
			return
		}
		ui.Row(c).Grow(1).Padding(homeCardPad, homeCardPad, homeCardPad, contInfoX).Gap(contColGap).AlignItems(ui.Stretch).Children(func() {
			a.contInfo(c, p, r, m, tier)
			if tier == contThree {
				a.contQueue(c, p, m, contQueueW(w))
			}
		})
	})
}

// contBackdrop 铺放大、重度模糊的封面，再从封面一侧往右加厚罩子。
func (a *app) contBackdrop(c *ui.Context, m *manga, w float32, tier contTier) {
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
			blurred(homeCardPad-56, -40, 340, 424, 56, 0.55)
		}
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).LinearGradient(ui.LinearGradient{Angle: 118, Stops: []ui.GradientStop{
			{Color: ui.RGBA(255, 255, 255, pickAlpha(t.Dark, 0.05, 0.22)), At: 0}, {Color: ui.RGBA(255, 255, 255, 0), At: 0.38}}})
		veil := ui.LinearGradient{Angle: 135, Stops: []ui.GradientStop{
			{Color: contVeil(t, 0.62), At: 0}, {Color: contVeil(t, 0.82), At: 0.45}, {Color: contVeil(t, 0.9), At: 1}}}
		if tier != contCompact && w > 0 {
			// 按像素而不按百分比加厚：宽屏下右栏照样看得清
			q := contQueueW(w)
			at := func(px float32) float32 { return min(px/w, 1) }
			veil = ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
				{Color: contVeil(t, 0.3), At: 0}, {Color: contVeil(t, 0.66), At: at(260)},
				{Color: contVeil(t, 0.76), At: at(max(400, w-q-80))}, {Color: contVeil(t, 0.9), At: at(max(500, w-q))}}}
		}
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).LinearGradient(veil)
	})
}

func (a *app) contCover(c *ui.Context, m *manga, tier contTier) {
	t := c.Theme()
	w, h, r := float32(contCoverW), float32(contCoverH), float32(coverR)
	if tier == contCompact {
		w, h, r = contSmallCoverW, contSmallCoverH, contSmallCoverR
	}
	slot := "continue:" + strconv.Itoa(m.id)
	cover := ui.Box(c.Key("contCover")).Absolute().Left(homeCardPad).Top(homeCardPad).Radius(r).Clip().Background(t.Surface)
	cover.Size(cover.AnimateTo(contCoverWKey{}, w, homeSlide), cover.AnimateTo(contCoverHKey{}, h, homeSlide))
	hover := cover.Hovered()
	if hover {
		cover.Transform(ui.Translation(0, -3))
	}
	cover.Children(func() {
		if img := a.cover(m); img != nil {
			a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, false)
		}
	})
	from := cover.Bounds()
	a.flyingTo(m, false, slot, cover)
	// 只给鼠标一个大点的目标，键盘和读屏走「详情」按钮
	cover.OnClick(func() { a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: from, r: r}) })
}

func (a *app) contInfo(c *ui.Context, p *homePage, r homeRead, m *manga, tier contTier) {
	t := c.Theme()
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
		eyebrow(c, "继续阅读 · "+home.Ago(r.at, a.now.Unix())+"读过").Margin(4, 0, 0, 0)
		ui.Text(c, m.title).FontSize(fontPage).FontWeight(800).SingleLine().MinWidth(0).Margin(8, 0, 0, 0)
		if meta := joinDot(r.author, r.sourceName, r.status); meta != "" {
			ui.Text(c, meta).FontSize(fontBody).TextColor(t.TextMuted).SingleLine().MinWidth(0).Margin(6, 0, 0, 0)
		}
		a.contChapter(c, r, m, true).Margin(20, 0, 0, 0)
		ui.Box(c).Grow(1)
		a.contProgress(c, r, m).MaxWidth(contProgressW)
		a.contActions(c, p, r, m, tier == contTwo)
	})
}

func (a *app) contCompact(c *ui.Context, p *homePage, r homeRead, m *manga) {
	t := c.Theme()
	ui.Column(c).Grow(1).Padding(homeCardPad).MinWidth(0).Children(func() {
		ui.Column(c).Height(contSmallCoverH).Padding(0, 0, 0, contSmallCoverW+16).MinWidth(0).Children(func() {
			eyebrow(c, "继续阅读 · "+home.Ago(r.at, a.now.Unix())+"读过").Margin(2, 0, 0, 0)
			ui.Text(c, m.title).FontSize(fontHead).Bold().SingleLine().MinWidth(0).Margin(6, 0, 0, 0)
			if meta := joinDot(r.author, r.status); meta != "" {
				ui.Text(c, meta).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0).Margin(2, 0, 0, 0)
			}
			ui.Box(c).Grow(1)
			a.contChapter(c, r, m, false)
		})
		ui.Box(c).Grow(1)
		a.contProgress(c, r, m)
		a.contActions(c, p, r, m, true)
	})
}

func (a *app) contChapter(c *ui.Context, r homeRead, m *manga, big bool) ui.Element {
	t := c.Theme()
	accent, _ := coverAccent(m, t)
	row := ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0)
	if big {
		row.Gap(10)
	}
	return row.Children(func() {
		if r.Target.Next {
			wash := accent
			wash.A = uint8(pickAlpha(t.Dark, 0.2, 0.14) * 255)
			ui.Row(c).Height(22).Padding(0, 9).Radius(11).Center().Shrink(0).Background(wash).Children(func() {
				ui.Text(c, "下一话").FontSize(fontSmall).FontWeight(600).TextColor(accent).SingleLine()
			})
		}
		name := ui.Text(c, r.Target.Chapter.Name).FontSize(fontBody).FontWeight(500).SingleLine().MinWidth(0)
		if big {
			name.FontSize(fontHead)
		}
	})
}

// 进度槽固定高，有没有刻度都不让下面的按钮跳动。
func (a *app) contProgress(c *ui.Context, r homeRead, m *manga) ui.Element {
	t := c.Theme()
	accent, _ := coverAccent(m, t)
	g := progressOf(r)
	return ui.Column(c).Height(contProgressH).Shrink(0).Children(func() {
		ui.Box(c).Grow(1)
		ui.Row(c).Gap(12).AlignItems(ui.Baseline).Children(func() {
			left := ui.Text(c, g.left).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().MinWidth(0)
			if g.notStarted {
				left.FontWeight(600).TextColor(accent)
			}
			ui.Spacer(c)
			ui.Text(c, g.right).FontSize(fontBody).FontWeight(600).FontFeatures("tnum").SingleLine().Shrink(0)
		})
		if g.filled == 0 {
			return
		}
		track := contInk(t, 0.11, 0.16)
		ui.Row(c).Height(12).Gap(3).Margin(10, 0, 0, 0).Label(g.label).Children(func() {
			for i := range contTicks {
				k := track
				if i < g.filled {
					k = accent
				}
				ui.Box(c).Grow(1).Basis(0).Height(12).Radius(1.5).Background(k)
			}
		})
	})
}

func (a *app) contActions(c *ui.Context, p *homePage, r homeRead, m *manga, minis bool) {
	t := c.Theme()
	accent, on := coverAccent(m, t)
	ch := r.Target.Chapter
	ui.Row(c).Gap(10).Margin(24, 0, 0, 0).AlignItems(ui.Center).Children(func() {
		label := "继续阅读《" + m.title + "》"
		if r.Target.Next {
			label += "下一话，"
		}
		label += ch.Name
		goOn := ui.ButtonBase(c.Key("continue")).Label(label).Height(ctrlH).Padding(0, 18, 0, 16).Gap(8).Radius(ctrlR).Shrink(0).Background(accent).
			Children(func() {
				ui.Icon(c, iconPlay).Size(14, 14).TextColor(on)
				ui.Text(c, "继续阅读").FontSize(fontBody).FontWeight(600).TextColor(on).SingleLine()
			})
		goOn.OnClick(func() { a.homeContinue(p, r) })
		a.entryAt(entryKey(entryHome, m.id), goOn, ctrlR)
		glassButton(ui.ButtonBase(c.Key("detail")).Label("《"+m.title+"》的详情").Height(ctrlH).Padding(0, 14).Radius(ctrlR).Shrink(0), t, false).
			Children(func() { ui.Text(c, "详情").FontSize(fontBody).SingleLine() }).
			OnClick(func() { a.openDetailFrom(m, sectionHome) })
		if minis && len(p.reads) > 1 {
			a.contMinis(c, p)
		}
	})
}

// 也在读缩成一排小封面靠右：当前这部抬高，其余半透明。不用 Spacer，免得多算一道间距，最窄的 380 半宽放不下 5 部。
func (a *app) contMinis(c *ui.Context, p *homePage) {
	cur := p.cur % len(p.reads)
	ui.Row(c).Height(ctrlH).Gap(6).AlignItems(ui.End).Grow(1).Shrink(0).Justify(ui.End).Label("也在读").Children(func() {
		for i, x := range p.reads {
			m := a.homeManga(x)
			b := ui.ButtonBase(c.Key("mini:"+strconv.Itoa(m.id))).Label("切换到《"+m.title+"》").Tooltip(m.title).
				Size(contMiniW, contMiniH).Radius(miniR).Clip().Background(c.Theme().Surface).Selected(i == cur)
			if i == cur {
				b.Transform(ui.Translation(0, -4))
			} else if !b.Hovered() {
				b.Opacity(0.5)
			}
			b.Children(func() { a.contThumb(c, m) })
			b.OnClick(func() { p.cur = i })
		}
	})
}

func (a *app) contThumb(c *ui.Context, m *manga) {
	if img := a.cover(m); img != nil {
		a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, false)
	}
}

// 也在读完整队列，当前这部留在原位高亮，五行等高（不足五部时下面空着）。
func (a *app) contQueue(c *ui.Context, p *homePage, cur *manga, w float32) {
	t := c.Theme()
	accent, _ := coverAccent(cur, t)
	at := p.cur % len(p.reads)
	now := a.now.Unix()
	ui.Column(c).Width(w).Shrink(0).Gap(8).Label("也在读").Children(func() {
		ui.Row(c).Padding(4, 8, 0, 8).AlignItems(ui.Baseline).Children(func() {
			eyebrow(c, "也在读")
			ui.Spacer(c)
			ui.Text(c, strconv.Itoa(at+1)+" / "+strconv.Itoa(len(p.reads))).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
		})
		ui.Column(c).Grow(1).MinHeight(0).Gap(4).Children(func() {
			for i := range homeReads {
				if i >= len(p.reads) {
					ui.Box(c).Grow(1).Basis(0)
					continue
				}
				x := p.reads[i]
				m := a.homeManga(x)
				lead := "读到"
				if x.Target.Next {
					lead = "下一话 "
				}
				row := ui.ButtonBase(c.Key("queue:"+strconv.Itoa(m.id))).Label("切换到《"+m.title+"》").Grow(1).Basis(0).MinHeight(0).
					Padding(0, 10, 0, 8).Gap(12).Radius(contRowR).AlignItems(ui.Center).Selected(i == at)
				switch {
				case i == at:
					row.Background(contInk(t, 0.06, 0.11))
				case row.Hovered():
					row.Background(contInk(t, 0.035, 0.07))
				}
				row.Children(func() {
					ui.Box(c).Size(33, 44).Radius(miniR).Clip().Shrink(0).Background(t.Surface).Children(func() { a.contThumb(c, m) })
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						// 选中的按钮默认换选中字色，这里只靠行底和圆点高亮
						ui.Text(c, m.title).FontSize(fontBody).FontWeight(600).TextColor(t.Text).SingleLine().MinWidth(0)
						ui.Text(c, lead+x.Target.Chapter.Name+" · "+home.Ago(x.at, now)).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0)
					})
					if i == at {
						ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(accent)
					}
				})
				row.OnClick(func() { p.cur = i })
			}
		})
	})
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
	title, hint := "还没开始读", "在书库里挑一部开始读，读到一半的会出现在这里"
	if p.anyRead {
		title, hint = "最近的都读完了", "两周内读过、还没读完的会出现在这里"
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
		eyebrow(c, "继续阅读")
		ui.Text(c, title).FontSize(fontPage).Bold().SingleLine()
		ui.Text(c, hint).FontSize(fontBody).LineHeight(1.6).TextColor(t.TextMuted).Wrap().MaxWidth(max(textW, 0))
		ui.Box(c).Grow(1)
		ui.Row(c).Gap(10).Children(func() {
			ui.ButtonBase(c.Key("toLibrary")).Label("去书库").Height(ctrlH).Padding(0, 18).Radius(ctrlR).Background(t.Accent).
				Children(func() { ui.Text(c, "去书库").FontSize(fontBody).FontWeight(600).TextColor(t.AccentText) }).
				OnClick(func() { a.section = sectionLib })
			glassButton(ui.ButtonBase(c.Key("toBrowse")).Label("浏览图源").Height(ctrlH).Padding(0, 14).Radius(ctrlR), t, false).
				Children(func() { ui.Text(c, "浏览图源").FontSize(fontBody).SingleLine() }).
				OnClick(func() { a.section = sectionBrowse })
		})
	})
}
