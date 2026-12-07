package main

import (
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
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
	panic(unported("homemonth.go:app.monthBlock"))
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

func (a *app) monthGrid(p *homePage, mon home.Month, w float32) {
	c := ui.Current()
	m := locales.In(c.Locale())
	g := monthGeomOf(w)
	open, isOpen := p.week.openMonthDay(mon)
	pressed := false
	monthDate := mon.Days[0].Date
	for _, day := range mon.Days {
		if day.InMonth {
			monthDate = day.Date
			break
		}
	}
	body := ui.Box().Key("monthBody").Style(style.Height(weekBodyH)).Label(m.HomeMonthCalendarAria(int(monthDate.Month())))
	body.Children(func() {
		for i := range home.WeekDays {
			// TODO(mygo 1.0): .Left(g.cell(i).X + 6) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.HomeWeekdayShort(mon.Days[i].Date)).Style(style.Position(style.Absolute), style.Left(g.cell(i).X+6), style.Top(0), style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
		for i, d := range mon.Days {
			if a.monthCell(p, d, g, i, isOpen && open == i) {
				pressed = true
			}
		}
		if g.side {
			a.monthSide(p, mon, g)
		}
		if !isOpen {
			return
		}
		d := mon.Days[open]
		a.weekPop(p, weekPopup{
			title: m.HomeWeekPopupTitle(homeDateLong(m, d.Date), m.HomeLaneUpdates()), meta: homeUpdatesMeta(m, d.Entries),
			slot: "month:" + d.Date.Format("0102"),
			lane: home.LaneUpdates, kind: home.Updates, entries: d.Entries, owner: "month", anchor: g.cell(open),
		}, body, w, pressed)
	})
}

func (a *app) monthCell(p *homePage, d home.MonthDay, g monthGeom, i int, open bool) bool {
	panic(unported("homemonth.go:app.monthCell"))
}

// 卡片够宽时日历右边放「这个月更新最多」：比例条按第一名算。
func (a *app) monthSide(p *homePage, mon home.Month, g monthGeom) {
	unported("homemonth.go:app.monthSide")
}
