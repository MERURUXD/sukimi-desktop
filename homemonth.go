package main

import (
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
)

// 正文高 250、六行，每行只有 33：格子横排「日期 | 叠放小封面 | N 话」。
const (
	monthHeadH   = 20
	monthRows    = home.MonthCells / 7
	monthRowH    = (weekBodyH - monthHeadH - (monthRows-1)*weekColGap) / monthRows
	monthCoverW  = 18
	monthCoverH  = 24
	monthSpread  = 8
	monthCountAt = 96  // 每格到这么宽才写话数
	monthFanAt   = 64  // 再窄只叠一张、月外日期只写几号
	monthPartsAt = 150 // 话数后面带「· N 部」
	monthSideAt  = 1040
	monthSideW   = 300
	monthSideGap = 32
	monthTop     = 5
)

var monthWeekdays = [7]string{"周一", "周二", "周三", "周四", "周五", "周六", "周日"}

func (a *app) weekMonth(p *homePage) home.Month {
	w := &p.week
	key := weekLanesKey{rev: w.rev, start: home.WeekStart(a.now), hide: a.homeHideKey()}
	if key != w.monthKey {
		w.month = home.MonthOf(a.weekUps(p), a.now)
		w.monthKey = key
	}
	return w.month
}

// 已启用时即使本月无更新也画整张日历，避免刚加回时模块不可见。
func (a *app) monthBlock(p *homePage, w float32) (homeBlock, bool) {
	wk := &p.week
	b := homeBlock{meta: strconv.Itoa(int(a.now.Month())) + " 月"}
	if wk.err != "" {
		b.meta = ""
		b.action = func(c *ui.Context) { a.weekError(c, p, "重试本月更新") }
	}
	// 仅取了本周更新时（刚启用本月更新、月历数据尚未到达）先等加载，避免早期日子误显示为空
	if !wk.loaded || wk.start > home.MonthStart(a.now) {
		b.body = func(c *ui.Context) {
			if wk.err == "" {
				ui.Box(c).Grow(1).Center().Children(func() { ui.Spinner(c) })
			}
		}
		return b, true
	}
	mon := a.weekMonth(p)
	if wk.err == "" {
		b.meta = mon.Summary()
	}
	b.body = func(c *ui.Context) { a.monthGrid(c, p, mon, w) }
	return b, true
}

func (w *homeWeek) openMonthDay(mon home.Month) (int, bool) {
	if w.monthTray.IsZero() {
		return 0, false
	}
	for i, d := range mon.Days {
		if d.Date.Equal(w.monthTray) && len(d.Entries) > 0 {
			return i, true
		}
	}
	return 0, false
}

type monthGeom struct {
	calW, col float32
	side      bool
}

func monthGeomOf(w float32) monthGeom {
	g := monthGeom{calW: w, side: w >= monthSideAt}
	if g.side {
		g.calW = w - monthSideW - monthSideGap
	}
	g.col = (g.calW - 6*weekColGap) / 7
	return g
}

func (g monthGeom) cell(i int) ui.Rect {
	return ui.Rect{X: float32(i%7) * (g.col + weekColGap), Y: monthHeadH + float32(i/7)*(monthRowH+weekColGap), W: g.col, H: monthRowH}
}

func (a *app) monthGrid(c *ui.Context, p *homePage, mon home.Month, w float32) {
	t := c.Theme()
	g := monthGeomOf(w)
	open, isOpen := p.week.openMonthDay(mon)
	pressed := false
	body := ui.Box(c.Key("monthBody")).Height(weekBodyH).Label(strconv.Itoa(int(mon.Month)) + " 月的更新日历")
	body.Children(func() {
		for i, name := range monthWeekdays {
			ui.Text(c, name).Absolute().Left(g.cell(i).X + 6).Top(0).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		}
		for i, d := range mon.Days {
			if a.monthCell(c, p, d, g, i, isOpen && open == i) {
				pressed = true
			}
		}
		if g.side {
			a.monthSide(c, p, mon, g)
		}
		if !isOpen {
			return
		}
		d := mon.Days[open]
		a.weekPop(c, p, weekPopup{
			title: d.Name() + " · 更新", meta: home.UpdatesMeta(d.Entries), slot: "month:" + d.Date.Format("0102"),
			lane: home.LaneUpdates, kind: home.Updates, entries: d.Entries, owner: "month", anchor: g.cell(open),
		}, body, w, pressed)
	})
}

func (a *app) monthCell(c *ui.Context, p *homePage, d home.MonthDay, g monthGeom, i int, open bool) bool {
	t := c.Theme()
	r := g.cell(i)
	narrow := g.col < monthFanAt
	pad, numW := float32(6), float32(30)
	if narrow {
		pad, numW = 4, 14
	}
	num := func() {
		s := d.Num()
		if narrow {
			s = strconv.Itoa(d.Date.Day())
		}
		n := ui.Text(c, s).MinWidth(numW).Shrink(0).FontSize(fontSmall).FontWeight(500).FontFeatures("tnum").SingleLine()
		switch {
		case d.Today:
			n.Bold()
		case d.InMonth && !d.Future:
			n.TextColor(t.TextMuted)
		default:
			n.TextColor(weekFaint(t))
		}
	}
	key := "mday:" + d.Date.Format("0102")
	if len(d.Entries) == 0 {
		cell := ui.Row(c.Key(key)).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).Padding(0, pad).AlignItems(ui.Center).Radius(coverR).Label(d.Label())
		if d.Today {
			cell.Background(weekToday(t))
		}
		cell.Children(num)
		return false
	}
	b := ui.ButtonBase(c.Key(key)).Label(d.Label()).Expanded(open).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).
		Row().Padding(0, pad).Gap(6).AlignItems(ui.Center).Radius(coverR)
	switch {
	case open:
		b.Background(weekSelected(t))
	case b.Hovered():
		b.Background(weekHover)
	case d.Today:
		b.Background(weekToday(t))
	}
	hover := b.Hovered()
	spread := lerp(monthSpread, monthSpread+4, b.Animate(weekFanKey{}, boolF(hover || b.Focused()), 220*time.Millisecond))
	// 设计稿按 64 一刀切，但 64–82 宽时三张叠放会伸出格子，所以再按格子里剩下的宽度减张数
	room := g.col - 2*pad - numW - 6 - monthCoverW
	n := min(weekStack, len(d.Entries), 1+int(max(room, 0)/(monthSpread+4)))
	if narrow {
		n = 1
	}
	b.Children(func() {
		num()
		ui.Box(c).Size(monthCoverW+float32(n-1)*spread, monthCoverH).Shrink(0).IgnoreInput(true).Children(func() {
			// 第一张在最上故倒序绘制；不用每张投影以免 CPU 过重，改以卡片底色描边区分层次
			for k := n - 1; k >= 0; k-- {
				m := a.weekManga(p, d.Entries[k].Manga)
				ui.Box(c).Absolute().Left(float32(k)*spread).Top(0).Size(monthCoverW, monthCoverH).Radius(miniR).Clip().
					Background(t.Surface).Border(1, homeCardColor(t)).Children(func() {
					if img := a.cover(m); img != nil {
						a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, hover)
					}
				})
			}
		})
		if g.col < monthCountAt {
			return
		}
		count := strconv.Itoa(d.Chapters()) + " 话"
		if g.col >= monthPartsAt && len(d.Entries) > 1 {
			count += " · " + strconv.Itoa(len(d.Entries)) + " 部"
		}
		ui.Text(c, count).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().MinWidth(0).Shrink(1)
	})
	b.OnClick(func() {
		if open {
			p.week.closeTray()
		} else {
			p.week.setMonthTray(d.Date)
		}
	})
	return b.PressedInside()
}

// 卡片够宽时日历右边放「这个月更新最多」：比例条按第一名算。
func (a *app) monthSide(c *ui.Context, p *homePage, mon home.Month, g monthGeom) {
	top := mon.Top(monthTop)
	if len(top) == 0 {
		return
	}
	t := c.Theme()
	most := float32(top[0].Chapters)
	ui.Column(c.Key("monthTop")).Absolute().Left(g.calW + monthSideGap).Top(0).Width(monthSideW).Gap(8).Label("这个月更新最多").Children(func() {
		ui.Text(c, "这个月更新最多").FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		for _, x := range top {
			m := a.weekManga(p, x.Manga)
			ui.Row(c).Height(38).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(27, 36).Shrink(0).Radius(miniR).Clip().Background(t.Surface).Children(func() {
					if img := a.cover(m); img != nil {
						a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, false)
					}
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
						ui.Text(c, m.title).FontSize(fontBody).FontWeight(600).SingleLine().Grow(1).MinWidth(0)
						ui.Text(c, strconv.Itoa(x.Chapters)+" 话").FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().Shrink(0)
					})
					k := float32(x.Chapters) / most
					ui.Row(c).Height(3).Radius(1.5).Clip().Background(trackColor(t)).Children(func() {
						ui.Box(c).Grow(k).Basis(0).Background(t.Text)
						ui.Box(c).Grow(1 - k).Basis(0)
					})
				})
			})
		}
	})
}
