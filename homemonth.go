package main

import (
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
)

// 本月更新（设计稿 HomeDash 这一周的月视图 monthCells，拆成了单独的模块）：本月的更新日历，6 行 × 7 天，
// 每天叠最多三张迷你封面和几话；点有更新的那天，在那一行下面弹出和周视图一样的托盘。规则在 internal/home/month.go。
const (
	monthCellH  = 84 // 一格最矮，窄窗口 74
	monthCellHN = 74
	monthRowGap = 4
	monthCoverW = 21
	monthCoverH = 28
	monthCoverX = 12 // 后一张往右错开多少
)

var monthWeekdays = [7]string{"周一", "周二", "周三", "周四", "周五", "周六", "周日"}

// weekMonth 是月历；数据和日子都没变时用上次排好的。
func (a *app) weekMonth(p *homePage) home.Month {
	w := &p.week
	key := weekLanesKey{rev: w.rev, start: home.WeekStart(a.now)}
	if key != w.monthKey {
		w.month = home.MonthOf(w.ups, a.now)
		w.monthKey = key
	}
	return w.month
}

// monthBlock 是本月更新那一块。没加回首页时不画；加回了就一直显示（没有更新也画空的日历），
// 免得用户刚加回来却看不到它在哪。
func (a *app) monthBlock(p *homePage, w float32) (homeBlock, bool) {
	wk := &p.week
	var b homeBlock
	// 取的还只是这一周（刚加回本月更新、月历那些天还在路上）时不画日历：更早的日子会显得没有更新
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

// openMonthDay 是月历里展开着的那一格；数据刷新后那天没了更新，就当收起。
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
		// 同周视图：托盘和下面几行放进网格的同一格，盖在它们上面；在最后一行下面展开时把下面的模块推开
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

// monthCell 是月历的一格：左上角几号，下面叠最多三张迷你封面和「N 话」。没有更新的那天不是按钮。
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
			// 第一张在最上面，所以从后往前画。设计稿每张带投影，这里同周视图不画（CPU 上太贵），
			// 改描一圈底色的边，叠在一起也分得出是几张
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
