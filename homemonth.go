package main

import (
	"strconv"
	"time"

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
	wk := &p.week
	m := a.messages()
	b := homeBlock{meta: homeMonthHeading(m, a.now)}
	if wk.err != nil {
		b.meta = ""
		b.action = func() { a.weekError(p, m.HomeRetryMonth()) }
	}
	// 仅取了本周更新时（刚启用本月更新、月历数据尚未到达）先等加载，避免早期日子误显示为空
	if !wk.loaded || wk.start > home.MonthStart(a.now) {
		b.body = func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if wk.err == nil {
				ui.Box().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() { spinner() })
			}
		}
		return b, true
	}
	mon := a.weekMonth(p)
	if wk.err == nil {
		b.meta = homeMonthSummary(m, mon, a.now)
	}
	b.body = func() { a.monthGrid(p, mon, w) }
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
	c := ui.Current()
	t := c.Theme()
	m := locales.In(c.Locale())
	r := g.cell(i)
	narrow := g.col < monthFanAt
	pad, numW := float32(6), float32(30)
	if narrow {
		pad, numW = 4, 14
	}
	num := func() {
		s := homeDateShort(m, d.Date)
		if d.InMonth {
			s = strconv.Itoa(d.Date.Day())
		}
		if narrow {
			s = strconv.Itoa(d.Date.Day())
		}
		n := ui.Text(s).Style(style.MinWidth(numW), style.NoShrink(true), style.FontSize(fontSmall), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true))
		tk := kitTokens()
		switch {
		case d.Today:
			// TODO(mygo 1.0): .Bold is an attribute now: put s.Bold(…) in the element's Style, given a signal or a function of the state
			n.Bold()
		case d.InMonth && !d.Future:
			if tk.HighContrast {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				n.TextColor(tk.InkSecondary)
			} else {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				n.TextColor(style.Palette.TextMuted)
			}
		default:
			if tk.HighContrast {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				n.TextColor(tk.InkMuted)
			} else {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				n.TextColor(weekFaint(t))
			}
		}
	}
	key := "mday:" + d.Date.Format("0102")
	label := homeMonthDayLabel(m, d)
	if len(d.Entries) == 0 {
		// TODO(mygo 1.0): .Left(r.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Top(r.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		cell := ui.Row().Key(key).Style(style.Position(style.Absolute), style.Left(r.X), style.Top(r.Y), style.Padding(0, pad), style.Align(style.Center), style.Radius(coverR)).Size(r.W, r.H).Label(label)
		if d.Today {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			cell.Background(weekToday(t))
		}
		cell.Children(num)
		return false
	}
	// TODO(mygo 1.0): .Left(r.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Top(r.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := ui.ButtonBase().Key(key).Label(label).Expanded(open).Style(style.Position(style.Absolute), style.Left(r.X), style.Top(r.Y), style.Direction(style.Horizontal), style.Padding(0, pad), style.Gap(6), style.Align(style.Center), style.Radius(coverR)).Size(r.W, r.H)

	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case open:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(weekSelected(t))
	case b.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(weekHover)
	case d.Today:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(weekToday(t))
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	hover := b.Hovered()
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
	spread := lerp(monthSpread, monthSpread+4, b.Animate(weekFanKey{}, boolF(hover || b.Focused()), 220*time.Millisecond))
	// 设计稿按 64 一刀切，但 64–82 宽时三张叠放会伸出格子，所以再按格子里剩下的宽度减张数
	room := g.col - 2*pad - numW - 6 - monthCoverW
	n := min(weekStack, len(d.Entries), 1+int(max(room, 0)/(monthSpread+4)))
	if narrow {
		n = 1
	}
	b.Children(func() {
		num()
		ui.Box().Size(monthCoverW+float32(n-1)*spread, monthCoverH).Style(style.NoShrink(true)).IgnoreInput(true).Children(func() {
			// 第一张在最上故倒序绘制；不用每张投影以免 CPU 过重，改以卡片底色描边区分层次
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for k := n - 1; k >= 0; k-- {
				m := a.weekManga(p, d.Entries[k].Manga)
				// TODO(mygo 1.0): .Left(float32(k) * spread) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				box := ui.Box().Style(style.Position(style.Absolute), style.Left(float32(k)*spread), style.Top(0), style.Radius(miniR), style.Overflow(style.Clip), style.Background(style.Palette.
					Surface), style.BorderWidth(1), style.BorderColor(homeCardColor(t))).Size(monthCoverW, monthCoverH)

				box.Children(func() { a.coverArt(box, m, hover) })
			}
		})
		if g.col < monthCountAt {
			return
		}
		count := m.HomeChapters(d.Chapters())
		if g.col >= monthPartsAt && len(d.Entries) > 1 {
			count += " · " + m.HomeWorks(len(d.Entries))
		}
		ui.Text(count).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
	})
	b.OnClick(func() {
		if open {
			p.week.closeTray()
		} else {
			p.week.setMonthTray(d.Date)
		}
	})
	// TODO(mygo 1.0): PressedInside() is gone: run the code in .OnPressInside(func() { … })
	return b.PressedInside()
}

// 卡片够宽时日历右边放「这个月更新最多」：比例条按第一名算。
func (a *app) monthSide(p *homePage, mon home.Month, g monthGeom) {
	c := ui.Current()
	top := mon.Top(monthTop)
	if len(top) == 0 {
		return
	}
	t := c.Theme()
	msgs := locales.In(c.Locale())
	most := float32(top[0].Chapters)
	// TODO(mygo 1.0): .Left(g.calW + monthSideGap) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("monthTop").Style(style.Position(style.Absolute), style.Left(g.calW+monthSideGap), style.Top(0), style.Width(monthSideW), style.Gap(8)).Label(msgs.HomeMonthUpdatedMost()).Children(func() {
		ui.Text(msgs.HomeMonthUpdatedMost()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		for _, x := range top {
			m := a.weekManga(p, x.Manga)
			ui.Row().Style(style.Height(38), style.Gap(10), style.Align(style.Center)).Children(func() {
				box := ui.Box().Size(27, 36).Style(style.NoShrink(true), style.Radius(miniR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
				box.Children(func() { a.coverArt(box, m, false) })
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
						ui.Text(m.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
						ui.Text(msgs.HomeChapters(x.Chapters)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
					})
					k := float32(x.Chapters) / most
					ui.Row().Style(style.Height(3), style.Radius(1.5), style.Overflow(style.Clip), style.Background(trackColor(t))).Children(func() {
						// TODO(mygo 1.0): .Grow(k) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(style.Grow(k), style.Basis(0), style.Background(style.Palette.Text))
						// TODO(mygo 1.0): .Grow(1 - k) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(style.Grow(1-k), style.Basis(0))
					})
				})
			})
		}
	})
}
