package main

import (
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
)

const (
	monthCellH  = 84
	monthCellHN = 74
	monthRowGap = 4
	monthCoverW = 21
	monthCoverH = 28
	monthCoverX = 12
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

// 已启用时即使本月无更新也显示空日历，避免刚加回时模块不可见。
func (a *app) monthBlock(p *homePage, w float32) (homeBlock, bool) {
	wk := &p.week
	var b homeBlock
	// 仅取了本周更新时（刚启用本月更新、月历数据尚未到达）先等加载，避免早期日子误显示为空
	if !wk.loaded || wk.start > home.MonthStart(a.now) {
		b.meta = strconv.Itoa(int(a.now.Month())) + " 月"
		b.body = func(c *ui.Context) {
			if wk.err != "" {
				a.weekError(c, p, "重试本月更新")
				return
			}
			ui.Box(c).Height(320).Center().Children(func() { ui.Spinner(c) })
		}
		return b, true
	}
	mon := a.weekMonth(p)
	b.meta = mon.Summary()
	b.body = func(c *ui.Context) {
		if wk.err != "" {
			a.weekError(c, p, "重试本月更新")
		}
		a.monthGrid(c, p, mon, w)
	}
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

func (a *app) monthGrid(c *ui.Context, p *homePage, mon home.Month, w float32) {
	t := c.Theme()
	open, isOpen := p.week.openMonthDay(mon)
	row := func(r int) {
		ui.Row(c.Key("mrow:"+strconv.Itoa(r))).Gap(weekColGap).Margin(0, 0, monthRowGap, 0).AlignItems(ui.Stretch).Children(func() {
			for i := r * 7; i < r*7+7; i++ {
				a.monthCell(c, p, mon.Days[i], isOpen && open == i)
			}
		})
	}
	const rows = home.MonthCells / 7
	ui.Column(c).Label(strconv.Itoa(int(mon.Month)) + " 月的更新日历").Children(func() {
		ui.Row(c).Gap(weekColGap).Children(func() {
			for _, name := range monthWeekdays {
				ui.Box(c).Grow(1).Basis(0).MinWidth(0).Padding(0, 8, 8, 8).Children(func() {
					ui.Text(c, name).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
				})
			}
		})
		last := rows - 1
		if isOpen {
			last = open / 7
		}
		for r := 0; r <= last; r++ {
			row(r)
		}
		if !isOpen {
			return
		}
		// 托盘与后续行置于同一 Grid 单元格，以覆盖后续行并在末行展开时推开下方模块
		d := mon.Days[open]
		ui.Grid(c).Columns(1).Children(func() {
			ui.Column(c).RowStart(1).ColumnStart(1).Children(func() {
				for r := last + 1; r < rows; r++ {
					row(r)
				}
			})
			a.dayTray(c, p, dayTray{
				title: d.Name() + " · 更新", meta: home.UpdatesMeta(d.Entries), slot: "month:" + d.Date.Format("0102"),
				lane: home.LaneUpdates, kind: home.Updates, entries: d.Entries,
			}, w, 0)
		})
	})
}

func (a *app) monthCell(c *ui.Context, p *homePage, d home.MonthDay, open bool) {
	t := c.Theme()
	minH := float32(monthCellH)
	if !p.wide {
		minH = monthCellHN
	}
	num := func() {
		n := ui.Text(c, d.Num()).FontSize(fontSmall).FontFeatures("tnum").SingleLine()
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
		cell := ui.Column(c.Key(key)).Grow(1).Basis(0).MinWidth(0).MinHeight(minH).Padding(8).Radius(coverR).Label(d.Label())
		if d.Today {
			cell.Background(weekToday(t))
		}
		cell.Children(num)
		return
	}
	b := ui.ButtonBase(c.Key(key)).Label(d.Label()).Expanded(open).Column().Grow(1).Basis(0).MinWidth(0).MinHeight(minH).
		Padding(8).Gap(6).Radius(coverR).AlignItems(ui.Start)
	switch {
	case open:
		b.Background(weekSelected(t))
	case b.Hovered():
		b.Background(ui.RGBA(128, 128, 128, 0.12))
	case d.Today:
		b.Background(weekToday(t))
	}
	hover := b.Hovered()
	b.Children(func() {
		num()
		n := min(weekStack, len(d.Entries))
		ui.Box(c).Size(monthCoverW+float32(n-1)*monthCoverX, monthCoverH).IgnoreInput(true).Children(func() {
			// 第一张在最上故倒序绘制；不用每张投影以免 CPU 过重，改以背景色描边区分层次
			for k := n - 1; k >= 0; k-- {
				m := a.weekManga(p, d.Entries[k].Manga)
				ui.Box(c).Absolute().Left(float32(k)*monthCoverX).Top(0).Size(monthCoverW, monthCoverH).Radius(miniR).Clip().
					Background(t.Surface).Border(1, t.Background).Children(func() {
					if img := a.cover(m); img != nil {
						a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, hover)
					}
				})
			}
		})
		ui.Text(c, strconv.Itoa(d.Chapters())+" 话").FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
	})
	b.OnClick(func() {
		if open {
			p.week.monthTray = time.Time{}
		} else {
			p.week.monthTray = d.Date
		}
	})
}
