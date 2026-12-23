package app

import (
	"reflect"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Six rows fit the 250-high body, leaving only 33 per cell. Lay out date, overlapping cover thumbnails, and chapter count horizontally.
const (
	monthHeadH   = 20
	monthRows    = home.MonthCells / 7
	monthRowH    = (weekBodyH - monthHeadH - (monthRows-1)*weekColGap) / monthRows
	monthCoverW  = 18
	monthCoverH  = 24
	monthSpread  = 8
	monthCountAt = 96  // Show the chapter count only when the cell reaches this width.
	monthFanAt   = 64  // Below the narrower threshold, show one cover at most and only the day number on dates outside the month.
	monthPartsAt = 150 // Add the number of distinct titles after the chapter count.
	monthSideAt  = 1040
	monthSideW   = 300
	monthSideGap = 32
	monthTop     = 5
)

func (a *app) weekMonth(p *homePage) home.Month {
	w := &p.week
	key := weekLanesKey{rev: w.rev, start: home.WeekStart(a.now), hide: a.homeHideKey()}
	if key != w.monthKey {
		month := home.MonthByWork(a.weekUps(p), a.now, a.personalRepresentative)
		if !reflect.DeepEqual(month, w.month) {
			w.month = month
			w.monthRev++
		}
		w.monthKey = key
	}
	return w.month
}

// When enabled, show the full calendar even with no updates, so adding it back does not leave an invisible widget.
func (a *app) monthBlock(p *homePage, w float32) (homeBlock, bool) {
	wk := &p.week
	m := a.messages()
	b := homeBlock{meta: homeMonthHeading(m, a.now)}
	if wk.err != nil {
		b.meta = ""
		b.action = func() { a.weekError(p, m.HomeRetryMonth()) }
	}
	if !wk.loaded || wk.start > home.MonthStart(a.now) {
		b.sig = func() string { return a.monthSig(p, nil, w) }
		b.body = func() {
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
	b.sig = func() string { return a.monthSig(p, &mon, w) }
	b.body = func() { a.monthGrid(p, mon, w) }
	return b, true
}

// monthSig takes no month while the calendar is loading.
func (a *app) monthSig(p *homePage, mon *home.Month, w float32) string {
	wk := &p.week
	var g homeSig
	g.add(w, mon != nil)
	if wk.err != nil {
		g.add(homeWeekErrorMessage(a.messages(), wk.err))
	}
	if mon == nil {
		return g.String()
	}
	g.add(wk.monthRev)
	for _, d := range mon.Days {
		for _, e := range d.Entries[:min(weekStack, len(d.Entries))] {
			g.add(a.weekManga(p, e.Manga))
		}
	}
	if monthGeomOf(w).side {
		for _, x := range mon.Top(monthTop) {
			g.manga(a.weekManga(p, x.Manga))
		}
	}
	if i, ok := wk.openMonthDay(*mon); ok {
		// A window resize can move or shrink the open tray.
		g.add(i, wk.popSlot, wk.popUp, wk.popH)
		for _, e := range mon.Days[i].Entries {
			g.manga(a.weekManga(p, e.Manga))
		}
	}
	return g.String()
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
	p.week.popBody = body
	body.Children(func() {
		for i := range home.WeekDays {
			ui.Text(m.HomeWeekdayShort(mon.Days[i].Date)).Style(style.Position(style.Absolute), style.Left(g.cell(i).X+6), style.Top(0), style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
		for i, d := range mon.Days {
			if a.monthCell(p, d, g, i, isOpen && open == i, body, w) {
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
			slot: monthSlot(d.Date),
			lane: home.LaneUpdates, kind: home.Updates, entries: d.Entries, owner: "month", anchor: g.cell(open),
		}, body, w, pressed)
	})
}

func monthSlot(day time.Time) string { return "month:" + day.Format("0102") }

// body and bodyW are the calendar body and its width, used by placePop when a popup opens.
func (a *app) monthCell(p *homePage, d home.MonthDay, g monthGeom, i int, open bool, body ui.Element, bodyW float32) bool {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	r := g.cell(i)
	narrow := g.col < monthFanAt
	pad, numW := float32(6), float32(30)
	if narrow {
		pad, numW = 4, 14
	}
	num := func() {
		s := homeDateShort(m, d.Date)
		if d.InMonth || narrow {
			s = strconv.Itoa(d.Date.Day())
		}
		n := ui.Text(s).Style(style.MinWidth(numW), style.NoShrink(true), style.FontSize(fontSmall), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true))
		tk := kitTokens()
		switch {
		case d.Today:
			n.Style(style.FontWeight(style.Bold))
		case d.InMonth && !d.Future:
			if tk.HighContrast {
				n.Style(style.TextColor(tk.InkSecondary))
			} else {
				n.Style(style.TextColor(style.Palette.TextMuted))
			}
		default:
			if tk.HighContrast {
				n.Style(style.TextColor(tk.InkMuted))
			} else {
				n.Style(style.TextColor(weekFaint(t)))
			}
		}
	}
	key := "mday:" + d.Date.Format("0102")
	label := homeMonthDayLabel(m, d)
	if len(d.Entries) == 0 {
		cell := ui.Row().Key(key).Style(
			style.Position(style.Absolute), style.Left(r.X), style.Top(r.Y),
			style.Width(r.W), style.Height(r.H),
			style.Padding(0, pad), style.Align(style.Center), style.Radius(coverR),
		).Label(label)
		if d.Today {
			cell.Style(style.Background(weekToday(t)))
		}
		cell.Children(num)
		return false
	}
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Expanded(open).Style(
		style.Position(style.Absolute), style.Left(r.X), style.Top(r.Y),
		style.Width(r.W), style.Height(r.H),
		style.Direction(style.Horizontal), style.Padding(0, pad), style.Gap(6), style.Align(style.Center), style.Radius(coverR),
	)
	b.OnHover(hov.Set)
	bg := style.Transparent
	if open || d.Today {
		bg = weekToday(t)
	}
	b.Style(style.Background(bg), style.Hover(style.Background(rowHover)))

	fanAnim := ui.NewAnimated(0, ui.Animation{Duration: 220 * time.Millisecond})
	ui.Watch(func() bool { return hov.Get() || b.Focused() }, func(on, _ bool) {
		if on {
			fanAnim.Set(1)
		} else {
			fanAnim.Set(0)
		}
	})
	spread := func() float32 { return lerp(monthSpread, monthSpread+4, fanAnim.Get()) }
	// Three covers would overflow cells of width 64–82 despite the design threshold. Reduce the stack to fit the remaining cell width.
	room := g.col - 2*pad - numW - 6 - monthCoverW
	n := min(weekStack, len(d.Entries), 1+int(max(room, 0)/(monthSpread+4)))
	if narrow {
		n = 1
	}
	b.Children(func() {
		num()
		ui.Box().Style(
			style.Height(monthCoverH), style.NoShrink(true),
			style.Width(func() float32 { return monthCoverW + float32(n-1)*spread() }),
		).IgnoreInput(true).Children(func() {
			// Draw back to front so the first cover stays above the others. Outline with the card background instead of adding a CPU-costly shadow to each.
			for k := n - 1; k >= 0; k-- {
				k := k
				mg := a.weekManga(p, d.Entries[k].Manga)
				box := ui.Box().Style(
					style.Position(style.Absolute),
					style.Left(func() float32 { return float32(k) * spread() }),
					style.Top(0), style.Width(monthCoverW), style.Height(monthCoverH),
					style.Radius(miniR), style.Overflow(style.Clip),
					style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(homeCardColor(t)),
				)
				box.Children(func() { a.coverArtLive(box, mg, hov.Get, "") })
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
	b.OnClick(act(func() {
		if open {
			p.week.closeTray()
		} else {
			p.week.setMonthTray(d.Date)
			_, need := popNeed(bodyW, d.Entries)
			p.week.placePop(monthSlot(d.Date), body, p.viewport, g.cell(i), need)
		}
	}))
	return false
}

// In a wide card, show the month's most updated titles beside the calendar, with bars scaled to the top count.
func (a *app) monthSide(p *homePage, mon home.Month, g monthGeom) {
	c := ui.Current()
	top := mon.Top(monthTop)
	if len(top) == 0 {
		return
	}
	t := ui.Untrack(c.Theme)
	msgs := locales.In(c.Locale())
	most := float32(top[0].Chapters)
	ui.Column().Key("monthTop").Style(style.Position(style.Absolute), style.Left(g.calW+monthSideGap), style.Top(0), style.Width(monthSideW), style.Gap(8)).Label(msgs.HomeMonthUpdatedMost()).Children(func() {
		ui.Text(msgs.HomeMonthUpdatedMost()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		for _, x := range top {
			mg := a.weekManga(p, x.Manga)
			ui.Row().Style(style.Height(38), style.Gap(10), style.Align(style.Center)).Children(func() {
				box := ui.Box().Style(style.Width(27), style.Height(36), style.NoShrink(true), style.Radius(miniR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
				box.Children(func() { a.coverArt(box, mg, false) })
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
						ui.Text(mg.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
						ui.Text(msgs.HomeChapters(x.Chapters)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
					})
					k := float32(x.Chapters) / most
					ui.Row().Style(style.Height(3), style.Radius(1.5), style.Overflow(style.Clip), style.Background(trackColor(t))).Children(func() {
						ui.Box().Style(style.Grow(k), style.Basis(0), style.Background(style.Palette.Text))
						ui.Box().Style(style.Grow(1-k), style.Basis(0))
					})
				})
			})
		}
	})
}
