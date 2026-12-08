package main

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

// labChartData 是「数据与图表」页的示例数据：每个展示块一份独立的首页状态，
// 切换样例互不影响。数据按打开 Lab 当天生成，随机数种子固定，每次形状一致。
type labChartData struct {
	day   int // 生成时的 YearDay，跨日后重建，热力图最后一列始终对齐今天
	year  int
	works []*manga

	statsYear  *homePage // 读了一整年
	statsFresh *homePage // 刚开始记录，只有最近几天
	week       *homePage // 这一周、本月更新共用
	weekQuiet  *homePage // 这一周没有更新也没读
	monthWait  *homePage // 月历数据还没到

	ratingIdx int // 0 有我的评分、1 未评分、2 暂无评分
	statsIdx  int // 0 半宽、1 整宽、2 宽屏
	statsData int // 0 一整年、1 刚开始
	weekIdx   int // 0 半宽、1 整宽、2 空
	monthIdx  int // 0 半宽、1 整宽、2 加载中
}

// labChartWorks 是示例作品：标题虚构，封面用 Lab 程序画的那批。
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

// labStatsPage 造 days 天的阅读记录：平日、周末疏密不同，中间有一段停读，最近十来天天天读，
// 热力图、连续阅读、年度柱和「读得最多」都有东西可看。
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
			// 偏向前几部，「读得最多」才有高低
			pick := min(r.IntN(len(works)), r.IntN(len(works)))
			st.reads = append(st.reads, statRead{StatRead: home.StatRead{
				// 最近十来天每天至少读完一话，连续阅读才接得上
				Manga: works[pick].id, At: at.Unix(), Read: r.IntN(10) < 8 || back < 12 && i == 0,
			}})
		}
	}
	st.loaded = true
	st.rev = 1
	st.enterAt = now
	return p
}

// labWeekPage 造从月初（或七天前，取更早的）到今天的更新与最近一周的阅读；busy 为 false 时一条都没有。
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

// chartsPage 展示首页小组件里的图表和详情页的 Bangumi 评分分布：调用的都是业务里的同一批函数，
// 套着真实的卡片外壳与宽度分档，改了组件这里跟着变。
func (l *labState) chartsPage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	ch := l.charts()
	// 首页卡片是实底，外壳用画布色，卡片才像在首页里一样比底色亮一档
	canvas := kitTokens().Canvas
	l.labSpecimen(m.LabChartsRating(), "bgmRating · ratingMeta", func() {
		ui.Row().Children(func() {
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
			capsuleTabs(&ch.ratingIdx, m.LabChartsRatingMine(), m.LabChartsRatingPublic(), m.LabChartsRatingNone())
		})
		l.chartsRating(ch)
	})
	l.labSpecimenOn(canvas, m.LabChartsStats(), "statsBlock · heatMap · statsTop · homeCardFace", func() {
		ui.Row().Style(style.Gap(12), style.Wrap(true), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
			capsuleTabs(&ch.statsIdx, m.LabChartsHalf(), m.LabChartsFull(), m.LabChartsWide())
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
			capsuleTabs(&ch.statsData, m.LabChartsYear(), m.LabChartsFresh())
			// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
			softButton(m.LabChartsReplay()).OnClick(func() {
				ch.statsYear.stats.enterAt = c.Now()
				ch.statsFresh.stats.enterAt = c.Now()
				l.logEvent(m.LabChartsReplay())
			})
		})
		p := ch.statsYear
		if ch.statsData == 1 {
			p = ch.statsFresh
		}
		l.labHomeCard("stats", p, ch.statsIdx, false)
	})
	l.labSpecimenOn(canvas, m.LabChartsWeek(), "weekBlock · weekBarChart · weekLanes · homeCardFace", func() {
		ui.Row().Children(func() {
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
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
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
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

// chartsRating 把评分分布放在详情页侧栏的宽度里看。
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
	// 「更多」会打开挂在详情页上的 Bangumi 信息面板，Lab 没有详情页，所以整块不接指针。
	ui.Column().Key("chart-rating").Style(style.Width(asideW)).IgnoreInput(true).Children(func() {
		l.host.bgmRating(&detail{m: ch.works[0]}, trackView{subject: s, bgmRecord: mine})
	})
	// TODO(mygo 1.0): .TextColor(kitTokens().InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(locales.In(c.Locale()).LabChartsRatingInertHint()).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkMuted))
}

// labHomeCard 用首页的卡片外壳画一张小组件：宽度按首页网格的半宽、整宽算；宽屏固定 1360，放进横向滚动里看最宽一档的排法。
func (l *labState) labHomeCard(id string, p *homePage, width int, inert bool) {
	c := ui.Current()
	wrap := ui.Column().Key("chart-wrap-" + id).Style(style.Width(style.Fill))
	avail := wrap.LayoutBounds().W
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
		// TODO(mygo 1.0): .Width(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		frame := ui.Column().Key("chart-card-"+id).Style(style.Width(w), style.Height(home.CardH), style.Radius(chromeR), style.NoShrink(true)).
			Role(ui.RoleGroup).Label(homeModuleTitle(locales.In(c.Locale()), id))
		homeCardFrame(frame, mod, ui.Untrack(c.Theme))
		frame.Children(func() {
			if ok {
				homeCardFace(mod, b, inert)
			}
		})
	}
	wrap.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if w > avail {
			ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill)).Key("chart-scroll-" + id).Children(card)
		} else {
			card()
		}
	})
}

// 这一周、本月更新里的封面会打开详情，Lab 没连服务端，卡片内容跟首页编辑模式一样不接指针。
func (l *labState) chartsInertNote() {
	c := ui.Current()
	// TODO(mygo 1.0): .TextColor(kitTokens().InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(locales.In(c.Locale()).LabChartsInertHint()).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkMuted))
}
