package app

import (
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// labChartData gives each charts specimen an independent copy of Home state.
// Create fixtures for the day the lab opens and use a fixed random seed so the pattern stays reproducible.
type labChartData struct {
	day   int // Recreate the fixtures when the date changes so the final heatmap column remains anchored to today.
	year  int
	works []*manga

	statsYear  *homePage // One year of reading.
	statsFresh *homePage // Recent first reads only.
	week       *homePage // Data shared by Week and Month Updates.
	weekQuiet  *homePage // Week with no updates or reading.
	monthWait  *homePage // Month loading state.

	ratingIdx int // 0 for my rating, 1 for unrated, and 2 for no ratings yet.
	statsIdx  int // 0 for half width, 1 for full width, and 2 for widescreen.
	statsData int // 0 for a full year, 1 for a recent start.
	weekIdx   int // 0 for half width, 1 for full width, and 2 for empty.
	monthIdx  int // 0 for half width, 1 for full width, and 2 for loading.
}

// labChartWorks uses fictional titles and the lab's generated covers.
var labChartWorks = []struct {
	title string
	hue   float32
}{
	{"葬送的上下文", 214}, {"星屑食堂", 28}, {"雨夜邮差", 196}, {"钟楼之海", 168},
	{"白昼观测员", 48}, {"猫町物语", 330}, {"第七书房", 262}, {"逆光少年", 8},
}

const labChartBaseID = 990001

func (l *labState) charts() *labChartData {
	now := l.host.now
	if ch := l.chartData; ch != nil && ch.day == now.YearDay() && ch.year == now.Year() {
		return ch
	}
	ch := &labChartData{day: now.YearDay(), year: now.Year()}
	if old := l.chartData; old != nil {
		ch.ratingIdx, ch.statsIdx, ch.statsData, ch.weekIdx, ch.monthIdx = old.ratingIdx, old.statsIdx, old.statsData, old.weekIdx, old.monthIdx
	}
	a := l.host
	if a.strays == nil {
		a.strays = map[int]*manga{}
	}
	for i, w := range labChartWorks {
		m := &manga{id: labChartBaseID + i, title: w.title, hue: w.hue, sat: 0.6, tinted: true,
			image: l.sampleCovers[i%len(l.sampleCovers)], source: "Sukimi Lab", everRead: true}
		a.strays[m.id] = m
		ch.works = append(ch.works, m)
	}
	ch.statsYear = labStatsPage(now, ch.works, 371)
	ch.statsFresh = labStatsPage(now, ch.works, 4)
	ch.week = labWeekPage(now, ch.works, true)
	ch.weekQuiet = labWeekPage(now, ch.works, false)
	ch.monthWait = labWeekPage(now, ch.works, true)
	ch.monthWait.week.loaded = false
	l.chartData = ch
	return ch
}

func labDayAt(now time.Time, back int, hour, minute int) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d-back, hour, minute, 0, 0, now.Location())
}

// labStatsPage generates days of reading with different weekday and weekend rates, a break, and a recent daily streak.
// This gives the heatmap, streak, year bars, and most-read list representative data.
func labStatsPage(now time.Time, works []*manga, days int) *homePage {
	r := rand.New(rand.NewPCG(7, uint64(days)))
	p := &homePage{}
	st := &p.stats
	for back := days - 1; back >= 0; back-- {
		day := labDayAt(now, back, 0, 0)
		chance := 0.5
		switch {
		case back < 12:
			chance = 1
		case back >= 150 && back < 178:
			chance = 0.06
		case day.Weekday() == time.Saturday || day.Weekday() == time.Sunday:
			chance = 0.78
		}
		if r.Float64() >= chance {
			continue
		}
		n := 1 + r.IntN(4)
		if r.IntN(9) == 0 {
			n += 5 + r.IntN(6)
		}
		for i := range n {
			at := labDayAt(now, back, 9+r.IntN(13), r.IntN(60))
			if back == 0 {
				at = now.Add(-time.Duration(5+r.IntN(240)) * time.Minute)
			}
			// Favor the first few works to produce a meaningful ranking.
			pick := min(r.IntN(len(works)), r.IntN(len(works)))
			st.reads = append(st.reads, statRead{StatRead: home.StatRead{
				// Complete at least one chapter per day recently to sustain the streak.
				Manga: works[pick].id, At: at.Unix(), Read: r.IntN(10) < 8 || back < 12 && i == 0,
			}})
		}
	}
	st.loaded = true
	st.rev = 1
	st.enterAt = now
	return p
}

// labWeekPage creates updates from the earlier of the calendar's first cell and the start of the rolling week through today, plus a week of reads. Leave it empty when busy is false.
func labWeekPage(now time.Time, works []*manga, busy bool) *homePage {
	p := &homePage{}
	wk := &p.week
	wk.start = min(home.MonthStart(now), home.WeekStart(now))
	wk.want, wk.asOf = wk.start, home.WeekStart(now)
	wk.loaded, wk.monthSeen = true, true
	wk.rev = 1
	for _, m := range works {
		wk.work(m.id, m.title, "", m.source)
	}
	if !busy {
		return p
	}
	r := rand.New(rand.NewPCG(11, uint64(now.YearDay())))
	chapter := map[int]int{}
	for i, m := range works {
		chapter[m.id] = 40 + i*13
	}
	for t := time.Unix(wk.start, 0).In(now.Location()); !t.After(now); t = t.AddDate(0, 0, 1) {
		back := int(now.Sub(t).Hours() / 24)
		n := r.IntN(4)
		if t.Weekday() == time.Wednesday || t.Weekday() == time.Saturday {
			n += 2 + r.IntN(3)
		}
		for range n {
			m := works[r.IntN(len(works))]
			chapter[m.id]++
			at := labDayAt(now, back, 8+r.IntN(14), r.IntN(60))
			if back == 0 {
				at = now.Add(-time.Duration(10+r.IntN(300)) * time.Minute)
			}
			wk.ups = append(wk.ups, home.Update{
				Manga: m.id, Chapter: "第 " + strconv.Itoa(chapter[m.id]) + " 话", At: at.Unix(), Read: r.IntN(3) == 0,
			})
		}
	}
	for back := range home.WeekDays {
		for range r.IntN(3) {
			m := works[r.IntN(len(works))]
			pct := -1
			if r.IntN(4) > 0 {
				pct = 20 + r.IntN(81)
			}
			at := labDayAt(now, back, 20+r.IntN(3), r.IntN(60))
			if back == 0 {
				at = now.Add(-time.Duration(20+r.IntN(200)) * time.Minute)
			}
			wk.reads = append(wk.reads, home.WeekRead{
				Manga: m.id, Chapter: "第 " + strconv.Itoa(chapter[m.id]) + " 话", At: at.Unix(), Pct: pct,
			})
		}
	}
	wk.oldestRead = labDayAt(now, home.WeekDays, 0, 0).Unix()
	return p
}

// chartsPage renders Home charts and the Bangumi rating distribution using the same components as production,
// including the real card shell and width variants.
func (l *labState) chartsPage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	ch := l.charts()
	// Use a canvas-colored specimen shell so a solid Home card remains one surface level brighter.
	canvas := kitTokens().Canvas
	// Tabs call touch only; their contents must update locally because this page is outside the epoch-watching Dynamic.
	ui.Dynamic(func() {
		epoch.Get()
		l.chartsPageBody(c, m, ch, canvas)
	})
}

func (l *labState) chartsPageBody(c *ui.Context, m locales.Messages, ch *labChartData, canvas style.Color) {
	l.labSpecimen(m.LabChartsRating(), "bgmRating · bgmDistribution · ratingMeta", func() {
		ui.Row().Children(func() {
			capsuleTabs(&ch.ratingIdx, m.LabChartsRatingMine(), m.LabChartsRatingPublic(), m.LabChartsRatingNone())
		})
		l.chartsRating(ch)
	})
	l.labSpecimenOn(canvas, m.LabChartsStats(), "statsBlock · heatMap · statsTop · homeCardFace", func() {
		ui.Row().Style(style.Gap(12), style.Wrap(true), style.Align(style.Center)).Children(func() {
			capsuleTabs(&ch.statsIdx, m.LabChartsHalf(), m.LabChartsFull(), m.LabChartsWide())
			capsuleTabs(&ch.statsData, m.LabChartsYear(), m.LabChartsFresh())
			softButton(m.LabChartsReplay()).OnClick(act(func() {
				ch.statsYear.stats.enterAt = c.Now()
				ch.statsFresh.stats.enterAt = c.Now()
				l.logEvent(m.LabChartsReplay())
			}))
		})
		p := ch.statsYear
		if ch.statsData == 1 {
			p = ch.statsFresh
		}
		l.labHomeCard("stats", p, ch.statsIdx, false)
	})
	l.labSpecimenOn(canvas, m.LabChartsWeek(), "weekBlock · weekBarChart · weekLanes · homeCardFace", func() {
		ui.Row().Children(func() {
			capsuleTabs(&ch.weekIdx, m.LabChartsHalf(), m.LabChartsFull(), m.LabChartsEmpty())
		})
		p, w := ch.week, ch.weekIdx
		if ch.weekIdx == 2 {
			p, w = ch.weekQuiet, 1
		}
		l.labHomeCard("week", p, w, true)
		l.chartsInertNote()
	})
	l.labSpecimenOn(canvas, m.LabChartsMonth(), "monthBlock · monthGrid · monthSide · homeCardFace", func() {
		ui.Row().Children(func() {
			capsuleTabs(&ch.monthIdx, m.LabChartsHalf(), m.LabChartsFull(), m.LabChartsLoading())
		})
		p, w := ch.week, ch.monthIdx
		if ch.monthIdx == 2 {
			p, w = ch.monthWait, 1
		}
		l.labHomeCard("month", p, w, true)
		l.chartsInertNote()
	})
}

// chartsRating previews the distribution at details-sidebar width.
func (l *labState) chartsRating(ch *labChartData) {
	c := ui.Current()
	s := &bangumi.Subject{ID: 1, Name: "Sōsō no Context", NameCN: ch.works[0].title}
	var mine *backend.Track
	switch ch.ratingIdx {
	case 0, 1:
		s.Rating = bangumi.Rating{Score: 8.4, Rank: 128, Total: 12850,
			Counts: [10]int{12, 8, 15, 40, 120, 610, 2100, 4300, 3900, 1745}}
		if ch.ratingIdx == 0 {
			mine = &backend.Track{Score: 7}
		}
	}
	// The More action needs a host detail for the Bangumi panel. The lab has none, so ignore pointer input on this specimen.
	ui.Column().Key("chart-rating").Style(style.Width(asideW)).IgnoreInput(true).Children(func() {
		d, v := &detail{m: ch.works[0]}, trackView{subject: s, bgmRecord: mine}
		l.host.bgmRating(d, v, style.Palette.TextMuted)
		l.host.bgmDistribution(d, v, style.Palette.TextMuted)
	})
	ui.Text(locales.In(c.Locale()).LabChartsRatingInertHint()).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkMuted))
}

// labHomeCard uses actual half and full Home widths; the 1360-DIP wide variant can be inspected in a horizontal scroller.
func (l *labState) labHomeCard(id string, p *homePage, width int, inert bool) {
	c := ui.Current()
	wrap := ui.Column().Key("chart-wrap-" + id).Style(style.Width(style.Fill))
	sz := wrap.Size()
	wrap.Children(func() {
		// Only scroll when the wide variant exceeds measured container width; the outer epoch rebuild supplies the selected tab variant.
		ui.Dynamic(func() {
			avail := sz.Get().Width
			if avail <= 0 {
				avail = 880
			}
			w := avail
			switch width {
			case 0:
				w = home.HalfW(avail)
			case 2:
				w = 1360
			}
			mod := homeModuleByID(id)
			inner := w
			if !mod.bare {
				inner -= 2 * homeCardPad
			}
			b, ok := mod.block(l.host, p, max(inner, 0))
			card := func() {
				frame := ui.Column().Key("chart-card-"+id).Style(style.Width(w), style.Height(home.CardH), style.Radius(chromeR), style.NoShrink(true)).
					Role(ui.RoleGroup).Label(homeModuleTitle(locales.In(c.Locale()), id))
				homeCardFrame(frame, mod, ui.Untrack(c.Theme))
				frame.Children(func() {
					if ok {
						homeCardFace(mod, b, inert)
					}
				})
			}
			if w > avail {
				ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill)).Key("chart-scroll-" + id).Children(card)
			} else {
				card()
			}
		})
	})
}

// Week and Month covers navigate to details in production. With no connected server, make lab card content inert as in Home editing.
func (l *labState) chartsInertNote() {
	c := ui.Current()
	ui.Text(locales.In(c.Locale()).LabChartsInertHint()).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkMuted))
}
