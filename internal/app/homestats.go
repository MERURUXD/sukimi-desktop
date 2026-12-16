package app

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 服务端仅记录每话最后一次阅读时间（规则见 internal/home/stats.go）。
// 卡片正文高度固定：数字行 46 + 热力图（月份 16 + 6 + 7 行格子）152 + 图例 16，间距 18，共 250。
const (
	heatCell     = 16
	heatGap      = 3
	heatStep     = heatCell + heatGap
	heatR        = 4
	heatLegend   = 12
	heatLabelW   = 16
	heatLabelX   = heatLabelW + 8
	heatMonthH   = 16
	heatTop      = heatMonthH + 6
	heatH        = heatTop + 7*heatStep - heatGap
	statsGap     = 18
	statsFigH    = 46
	statsFigGap  = 16
	statsSideMin = 272
	statsSideGap = 24
	heatTipW     = 220
	heatTipLift  = 10
	heatGrowTo   = 1.45
	statsChipH   = 18
	statsCoverW  = 15
	statsCoverH  = 20
)

var heatAlpha = [5]float32{0.07, 0.22, 0.4, 0.62, 0.9}

// 入场：格子逐列浮现，数字和小图形从 0 长到终值；动效参数对齐设计稿。
const (
	enterColStep = 14 * time.Millisecond
	enterCellIn  = 320 * time.Millisecond
	enterCellPop = 420 * time.Millisecond
	enterRollAt  = 120 * time.Millisecond
	enterRoll    = 900 * time.Millisecond
)

var (
	heatHoverGrow = webSpring(180*time.Millisecond, 0.12)
	heatTipSlide  = webSpring(220*time.Millisecond, 0.08)
	heatTipFade   = ui.Animation{Duration: 160 * time.Millisecond, Ease: flightEase}
)

// 分页大小，测试可调小以验证翻页。
var statsPage = 1000

type homeStats struct {
	reads   []statRead
	gen     int // 关联 homePage.gen，首页重取时跟随重取
	seq     int
	loaded  bool
	loading bool
	err     error
	rev     int
	sum     home.Stats
	sumKey  statsKey
	// sumReads 是上次汇总用的、已按作品换成代表成员的记录；sumLibrary 是那时的书库修订号。
	// 书库修订号只变了（多半只是存了阅读进度）而合并结果没变时，不重算一年的汇总
	sumReads   []home.StatRead
	sumSources []int
	sumLibrary int
	enterAt    time.Time // 第一次取到的时刻；重取不重播入场
}

// 移出历史的记录汇总时才筛掉。
type statRead struct {
	home.StatRead
	hiddenAt int64
}

type statsKey struct {
	rev int
	day int
	// marks 是标记修订号：多来源作品的成员换了，按作品合并的结果也要重算
	marks int
}

func (a *app) homeShows(id string) bool { return !slices.Contains(a.homeLayout().Hidden, id) }

func (a *app) homeLazy(p *homePage) {
	if (a.homeShows("stats") || a.widgets != nil) && p.stats.gen != p.gen {
		a.loadStats(p)
	}
	if a.homeWantsQueue() {
		a.watchQueue()
	}
}

func (a *app) loadStats(p *homePage) {
	st := &p.stats
	st.seq++
	st.gen, st.loading = p.gen, true
	seq, since := st.seq, home.StatsSince(a.now)
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		var reads []statRead
		var err error
		for cursor := ""; ; {
			var page backend.Page[backend.Read]
			page, err = s.History(ctx, backend.ReadsQuery{Cursor: cursor, Limit: statsPage, Since: since})
			if err != nil {
				break
			}
			for _, n := range page.Items {
				x := statRead{home.StatRead{Manga: n.Manga.ID, At: n.Chapter.LastReadAt, Read: n.Chapter.Read}, n.Chapter.HiddenAt}
				reads = append(reads, x)
			}
			if page.Next == "" {
				break
			}
			if len(page.Items) == 0 {
				err = errStatsIncomplete
				break
			}
			cursor = page.Next
		}
		return func() {
			defer a.finishTrackingQuit() // 退出时等着这次取完（「阅读统计」要用）
			if seq != st.seq {
				return
			}
			st.loading = false
			if err != nil {
				st.err = err
				return
			}
			if !st.loaded {
				st.enterAt = a.now
			}
			st.reads, st.loaded, st.err = reads, true, nil
			st.rev++
			a.saveHomeStats(reads)
			a.writeStatsWidget(p)
			a.loadStatWorks(p, seq)
		}
	})
}

var errStatsIncomplete = errors.New("reading stats are incomplete")

// 统计里的作品多半在书库；不在的（浏览时读过没收藏的）另取书名和封面，暂存 strays。
func (a *app) loadStatWorks(p *homePage, seq int) {
	st := &p.stats
	var ids []int
	for _, r := range st.reads {
		if a.statManga(r.Manga) == nil && !slices.Contains(ids, r.Manga) {
			ids = append(ids, r.Manga)
		}
	}
	if len(ids) == 0 {
		return
	}
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		found, err := s.MangaSummaries(ctx, ids)
		return func() {
			if err != nil || seq != st.seq {
				return
			}
			for _, n := range found {
				a.laterRef(libraryManga(n))
			}
			a.startCoverWorkers()
			a.writeStatsWidget(p) // 「读得最多」可能是刚取到书名的
		}
	})
}

// 不经 mangaRef，免得为没取到的作品建出没有书名的 stray。
func (a *app) statManga(id int) *manga {
	if m := a.mangaByID(id); m != nil {
		return m
	}
	if m := a.strays[id]; m != nil && m.title != "" {
		return m
	}
	return nil
}

// 最多 n 部能在首页露出的作品，跳过没取到的和要隐藏的。sources[id] 是作品 id 在这段时间里读过的来源。
// reps 是各项对应的汇总里的作品（代表成员）编号：露出的来源可能是同一作品里的另一个。
func (a *app) statWorks(ids []int, sources func(id int) []int, n int) (out []*manga, reps []int) {
	for _, id := range ids {
		if len(out) == n {
			break
		}
		if m := a.statShown(id, sources(id), func(m *manga) bool { return !a.homeHidden(m) }); m != nil {
			out, reps = append(out, m), append(reps, id)
		}
	}
	return out, reps
}

func (a *app) homeStatsSum(p *homePage) home.Stats {
	st := &p.stats
	key := statsKey{st.rev, a.now.Year()*1000 + a.now.YearDay(), a.marks.rev}
	if key == st.sumKey && a.libraryRev == st.sumLibrary {
		return st.sum
	}
	reads := make([]home.StatRead, 0, len(st.reads))
	// 多来源作品按作品算一部（同阅读统计页的 statsWorkKey，没有个人分组时看书库的作品卡），
	// 用一个成员代表：优先在书库里的（书名封面一定在手上），再取最近读的
	// sources 是各条实际读的来源：代表成员要隐藏时，只换成这段时间里真读过的来源露出
	var sources []int
	latest := map[int64]home.StatRead{}
	for _, r := range st.reads {
		if home.Visible(r.At, r.hiddenAt) {
			reads, sources = append(reads, r.StatRead), append(sources, r.Manga)
			k := a.statsWorkKey(r.Manga)
			if l, ok := latest[k]; !ok || a.statRepBetter(r.StatRead, l) {
				latest[k] = r.StatRead
			}
		}
	}
	for i := range reads {
		reads[i].Manga = latest[a.statsWorkKey(reads[i].Manga)].Manga
	}
	st.sumLibrary = a.libraryRev
	// 书库只是别处变了（存进度、下载状态等），分组与代表成员都没动：汇总照旧
	if key == st.sumKey && slices.Equal(reads, st.sumReads) && slices.Equal(sources, st.sumSources) {
		return st.sum
	}
	st.sum, st.sumKey, st.sumReads, st.sumSources = home.SummarizeSources(reads, sources, a.now), key, reads, sources
	return st.sum
}

// statShown 是作品 id（代表成员）此刻能露出的那个来源，只在 sources（这段时间里读过的来源，
// 近的在前）里挑：代表也读过时先用代表；取不到书名或按 shown 要隐藏的跳过，都不行为 nil。
// 不换成这段时间没读过的来源，免得隐藏的来源上的阅读借别的来源露出来。
func (a *app) statShown(id int, sources []int, shown func(*manga) bool) *manga {
	cands := sources
	if slices.Contains(sources, id) {
		cands = append([]int{id}, slices.DeleteFunc(slices.Clone(sources), func(c int) bool { return c == id })...)
	}
	for _, c := range cands {
		if m := a.statManga(c); m != nil && shown(m) {
			return m
		}
	}
	return nil
}

// countSources 把读得最多、某天读完的作品各自读过的来源按作品编号排好，给 statWorks 用。
func countSources(ws []home.WorkCount) func(int) []int {
	m := make(map[int][]int, len(ws))
	for _, w := range ws {
		m[w.Manga] = w.Sources
	}
	return func(id int) []int { return m[id] }
}

// statRepBetter 判断 r 是否比 l 更适合代表同一部作品：在书库里的优先，
// 不在书库的要另取书名封面，取不到时整部作品就露不出来；同样在不在书库时取最近读的。
func (a *app) statRepBetter(r, l home.StatRead) bool {
	if in := a.mangaByID(r.Manga) != nil; in != (a.mangaByID(l.Manga) != nil) {
		return in
	}
	return r.At > l.At || r.At == l.At && r.Manga < l.Manga
}

func (a *app) statsBlock(p *homePage, w float32) (homeBlock, bool) {
	st := &p.stats
	m := a.messages()
	meta := m.HomeStatsBasis()
	if !st.loaded || !a.homeStatsSum(p).Any {
		if st.err == nil {
			return homeBlock{}, false
		}
		return homeBlock{meta: meta, body: func() {
			ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() { a.statsError(p) })
		}}, true
	}
	b := homeBlock{meta: meta, body: func() { a.statsView(p, w) }}
	if st.err != nil {
		b.action = func() { a.statsError(p) }
	}
	return b, true
}

func (a *app) statsError(p *homePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Gap(10), style.Align(style.Center), style.MinWidth(0), style.Shrink(1)).Children(func() {
		cardProblem(homeStatsErrorMessage(m, p.stats.err), m.HomeRetryStats(), func() { a.loadStats(p) })
	})
}

// 数字项按卡片外宽留：每项连小图形约 110 宽。
func statsFigures(cardW float32) int {
	switch {
	case cardW < 480:
		return 3
	case cardW < 760:
		return 4
	case cardW < 1000:
		return 5
	}
	return 6
}

// 格子大小由卡片高度定死，宽度只决定显示最近几周。
func heatWeeks(inner float32) int {
	return max(1, min(home.HeatWeeks, int((inner-heatLabelX+heatGap)/heatStep)))
}

func heatWidth(weeks int) float32 { return float32(weeks*heatStep - heatGap) }

// 满一年后右边空出够宽，才放「近 30 天读得最多」。
func statsSide(inner float32) bool {
	return heatWeeks(inner) == home.HeatWeeks && inner-heatLabelX-heatWidth(home.HeatWeeks) >= statsSideMin
}

type statFigure struct {
	rank  int // 卡片窄时按 rank 从小到大留，显示仍按固定顺序
	label string
	n     int
	unit  string
	aria  string
	mini  func(k float32)
	chip  string
}

type statsInk struct {
	cell   [5]style.Color
	muted  style.Color
	track  style.Color
	soft   style.Color
	faint  style.Color
	strong style.Color
	card   style.Color
}

func statsColors(t *ui.Theme) statsInk {
	k := statsInk{
		muted:  t.TextMuted,
		track:  weekInk(t, 0.08, 0.06),
		soft:   weekInk(t, 0.32, 0.32),
		faint:  weekInk(t, 0.1, 0.1),
		strong: weekInk(t, 0.9, 0.9),
		card:   homeCardColor(t),
	}
	for i, x := range heatAlpha {
		k.cell[i] = weekInk(t, x, x)
	}
	return k
}

// 入场进度：0 到 1，减少动画或已播完时为 1。
func statsRoll(c *ui.Context, at time.Time) float32 {
	if at.IsZero() || c.Preferences().ReduceMotion {
		return 1
	}
	x := float32(c.Now().Sub(at)-enterRollAt) / float32(enterRoll)
	if x >= 1 {
		return 1
	}
	return statsEase(clamp01(x))
}

func statsEase(x float32) float32 { return 1 - (1-x)*(1-x)*(1-x) }

func statsRolled(n int, k float32) int { return int(statsRound(float32(n) * k)) }

func statsRound(x float32) float32 { return float32(math.Round(float64(x))) }

func (a *app) statsView(p *homePage, w float32) {
	c := ui.Current()
	at := p.stats.enterAt
	roll := ui.NewSignal(statsRoll(c, at))
	if ui.Untrack(roll.Get) < 1 {
		ui.OnFrame(func(ui.Frame) bool {
			v := statsRoll(c, at)
			roll.Set(v)
			return v < 1
		})
	}
	// 入场滚动期间逐帧重建，播完即停
	ui.Dynamic(func() { a.statsBody(p, w, roll.Get()) })
}

func (a *app) statsBody(p *homePage, w, k float32) {
	c := ui.Current()
	s := a.homeStatsSum(p)
	ink := statsColors(ui.Untrack(c.Theme))
	m := locales.In(c.Locale())
	weeks := heatWeeks(w)
	from := (home.HeatWeeks - weeks) * 7
	span := m.HomeStatsRangeWeeks(weeks)
	if weeks == home.HeatWeeks {
		span = m.HomeStatsRangeYear()
	}
	ui.Column().Style(style.Gap(statsGap)).Children(func() {
		a.statsFigureRow(s, k, ink, statsFigures(w+2*homeCardPad))
		ui.Row().Style(style.Height(heatH)).Children(func() {
			heatDayLabels(s, ink)
			a.heatMap(p, &s, weeks, ink, span)
			if statsSide(w) {
				a.statsTop(s, k, ink)
			}
		})
		ui.Row().Style(style.Height(heatMonthH), style.Width(heatLabelX+heatWidth(weeks)), style.Shrink(1), style.Padding(0, 0, 0, heatLabelX), style.Gap(4), style.Align(style.Center)).Children(func() {
			ui.Text(m.HomeStatsRangeRead(span, statsRolled(s.Done(from), k))).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			ui.Text(m.HomeStatsLess()).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.Margin(0, 2, 0, 0))
			for _, x := range ink.cell {
				ui.Box().Style(style.Width(heatLegend), style.Height(heatLegend), style.Radius(heatR), style.NoShrink(true), style.Background(x))
			}
			ui.Text(m.HomeStatsMore()).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.Margin(0, 0, 0, 2))
		})
	})
}

func (a *app) statsFigureRow(s home.Stats, k float32, ink statsInk, count int) {
	c := ui.Current()
	m := locales.In(c.Locale())
	week := s.Heat[(home.HeatWeeks-1)*7:]
	monthDate := time.Date(s.First.Year(), s.Month, 1, 12, 0, 0, 0, s.First.Location())
	month := m.HomeStatsMonthDone(int(monthDate.Month()))
	delta := s.MonthDone - s.PrevSame
	figs := []statFigure{
		{rank: 1, label: m.HomeStatsWeekDone(), n: s.WeekDone, unit: homeStatsChapterUnit(m, s.WeekDone),
			aria: m.HomeStatsWeekDoneAria(s.WeekDone), mini: func(k float32) { weekBars(week, s.Today%7, k, ink) }},
		{rank: 4, label: m.HomeStatsWeekRead(), n: len(s.WeekWorks), unit: homeStatsWorkUnit(m, len(s.WeekWorks)),
			aria: m.HomeStatsWeekReadAria(len(s.WeekWorks)), mini: func(k float32) { a.weekCovers(s.WeekWorks, s.WeekSources, k, ink) }},
		{rank: 2, label: m.HomeStatsStreak(), n: s.Streak, unit: homeStatsDayUnit(m, s.Streak),
			aria: m.HomeStatsStreakAria(s.Streak), mini: func(k float32) { streakDots(s.Heat[max(0, s.Today-6):s.Today+1], k, ink) }},
		{rank: 3, label: month, n: s.MonthDone, unit: homeStatsChapterUnit(m, s.MonthDone), chip: homeStatsMonthChip(m, delta),
			aria: homeStatsMonthAria(m, month, s.MonthDone, delta)},
		{rank: 5, label: m.HomeStatsLongest(), n: s.Longest, unit: homeStatsDayUnit(m, s.Longest)},
		{rank: 6, label: m.HomeStatsYearDone(), n: s.YearDone, unit: homeStatsChapterUnit(m, s.YearDone),
			aria: m.HomeStatsYearDoneAria(s.YearDone), mini: func(k float32) { yearBars(s.YearMonths[:s.Month], k, ink) }},
	}
	if s.Longest > 0 {
		endDate := s.Day(s.LongestEnd)
		end := homeMonthShort(m, endDate)
		figs[4].chip, figs[4].aria = end, m.HomeStatsLongestAria(s.Longest, end)
	} else {
		figs[4].aria = m.HomeStatsLongestEmptyAria(s.Longest)
	}
	ui.Row().Style(style.Height(statsFigH), style.Gap(statsFigGap)).Children(func() {
		for _, f := range figs {
			if f.rank > count {
				continue
			}
			statFigureView(f, k, ink)
		}
	})
}

func statFigureView(f statFigure, k float32, ink statsInk) {
	ui.Column().Key("fig:"+strconv.Itoa(f.rank)).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(4), style.Overflow(style.Clip)).Label(f.aria).Children(func() {
		ui.Text(f.label).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true))
		ui.Row().Style(style.Height(26), style.Gap(8), style.Align(style.End)).Children(func() {
			ui.Row().Style(style.Gap(3), style.Align(style.Baseline), style.NoShrink(true)).Children(func() {
				ui.Box().Children(func() {
					ui.Text(strconv.Itoa(f.n)).Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.SingleLine(true), style.Opacity(0))
					ui.Text(strconv.Itoa(statsRolled(f.n, k))).Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.SingleLine(true), style.Position(style.Absolute), style.Left(0), style.Top(0))
				})
				ui.Text(f.unit).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true))
			})
			switch {
			case f.chip != "":
				ui.Box().Style(style.Height(statsChipH), style.Padding(0, 7), style.Radius(statsChipH/2), style.Margin(0, 0, 4, 0), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(ink.track), style.Opacity(k)).
					Children(func() {
						ui.Text(f.chip).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true))
					})
			case f.mini != nil:
				f.mini(k)
			}
		})
	})
}

const (
	miniBarW   = 5
	miniBarGap = 2
	miniBarH   = 22
	miniDot    = 5
	miniDotGap = 3
	monthBarW  = 4
)

// 周一到周日的小柱，今天加深，还没到的几天画成矮灰条。
func weekBars(week []int, today int, k float32, ink statsInk) {
	top := 1
	for _, n := range week {
		top = max(top, n)
	}
	ui.Box().Style(style.Width(7*miniBarW+6*miniBarGap), style.Height(miniBarH), style.Margin(0, 0, 3, 0), style.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
		for i, n := range week {
			h, col := float32(3), ink.soft
			switch {
			case n < 0:
				col = ink.faint
			default:
				h = max(3, statsRound(float32(n)/float32(top)*miniBarH*k))
				if i == today {
					col = ink.strong
				}
			}
			pt.Fill(ui.Rect{X: r.X + float32(i*(miniBarW+miniBarGap)), Y: r.Y + r.H - h, W: miniBarW, H: h}, col, 2)
		}
	})
}

func yearBars(months []int, k float32, ink statsInk) {
	top := 1
	for _, n := range months {
		top = max(top, n)
	}
	n := len(months)
	ui.Box().Style(style.Width(float32(n*monthBarW+(n-1)*miniBarGap)), style.Height(miniBarH), style.Margin(0, 0, 3, 0), style.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
		for i, v := range months {
			h := max(3, statsRound(float32(v)/float32(top)*miniBarH*k))
			col := ink.soft
			if i == n-1 {
				col = ink.strong
			}
			pt.Fill(ui.Rect{X: r.X + float32(i*(monthBarW+miniBarGap)), Y: r.Y + r.H - h, W: monthBarW, H: h}, col, 2)
		}
	})
}

// 近 7 天的圆点：读完了实心，没读空心，依次弹出。
func streakDots(days []int, k float32, ink statsInk) {
	ui.Box().Style(style.Width(7*miniDot+6*miniDotGap), style.Height(miniDot), style.Margin(0, 0, 8, 0), style.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
		for j, n := range days {
			sc := clamp01(k*9 - float32(j))
			d := miniDot * sc
			if d <= 0 {
				continue
			}
			cx := r.X + float32(j*(miniDot+miniDotGap)) + miniDot/2
			box := ui.Rect{X: cx - d/2, Y: r.Y + (miniDot-d)/2, W: d, H: d}
			if n > 0 {
				pt.Fill(box, ink.strong, d/2)
			} else {
				pt.Border(box, ink.soft, 1, d/2)
			}
		}
	})
}

func (a *app) weekCovers(ids []int, sources map[int][]int, k float32, ink statsInk) {
	works, _ := a.statWorks(ids, func(id int) []int { return sources[id] }, 3)
	ui.Row().Style(style.Margin(0, 0, 3, 0), style.NoShrink(true)).Children(func() {
		for j, m := range works {
			op := clamp01(k*3 - float32(j)*0.6)
			dx := statsRound((1 - clamp01(k*2-float32(j)*0.3)) * -6)
			box := ui.Box().Key("cover:"+strconv.Itoa(m.id)).Style(
				style.Width(statsCoverW), style.Height(statsCoverH), style.Radius(miniR),
				style.Overflow(style.Clip), style.NoShrink(true),
				style.BorderWidth(1.5), style.BorderColor(ink.card), style.Background(ink.track),
				style.Opacity(op), style.X(dx),
			)
			if j > 0 {
				box.Style(style.Margin(0, 0, 0, -5))
			}
			box.Children(func() { a.coverArt(box, m, false) })
		}
	})
}

func heatDayLabels(s home.Stats, ink statsInk) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Column().Style(style.Width(heatLabelW), style.Margin(0, 8, 0, 0), style.Padding(heatTop, 0, 0, 0), style.Gap(heatGap), style.NoShrink(true)).Children(func() {
		for i := range home.WeekDays {
			label := ""
			if i%2 == 0 && i < 5 {
				label = m.HomeWeekdayNarrow(s.Day(i))
			}
			ui.Box().Style(style.Height(heatCell), style.Justify(style.Center)).Children(func() {
				if label != "" {
					ui.Text(label).Key("day"+strconv.Itoa(i)).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true))
				}
			})
		}
	})
}

// 用单次 Draw 自绘以省去 371 个独立盒子的每帧排版开销；最新一周贴右，卡片变窄时从左边裁掉旧的几周。
func (a *app) heatMap(p *homePage, s *home.Stats, weeks int, ink statsInk, span string) {
	full := heatWidth(weeks)
	hidden := home.HeatWeeks - weeks
	heat := s.Heat
	c := ui.Current()
	box := ui.Box().Key("heat").Style(style.Width(full), style.Shrink(1), style.MinWidth(0), style.Height(heatH)).
		Role(ui.RoleImage).Label(locales.In(c.Locale()).HomeStatsHeatAria(span))
	// 放不下时靠右露出最近几周
	boxSize := box.Size()
	boxW := func() float32 {
		if w := boxSize.Get().Width; w > 0 {
			return w
		}
		return full
	}
	hvSig := ui.NewSignal(-1)
	box.OnPointerMove(func(px, py float32) {
		left := ui.Untrack(boxW) - full
		col := int((px - left) / heatStep)
		row := int((py - heatTop) / heatStep)
		if px >= left && py >= heatTop && col < weeks && row < 7 {
			j := (hidden+col)*7 + row
			if home.HeatLevel(heat[j]) >= 0 {
				hvSig.Set(j)
				return
			}
		}
		hvSig.Set(-1)
	})
	box.OnHover(func(in bool) {
		if !in {
			hvSig.Set(-1)
		}
	})
	// 指着的格子弹大，刚离开的那格从当时的大小缩回去
	grow := ui.NewAnimated(0, heatHoverGrow)
	shrink := ui.NewAnimated(0, heatHoverGrow)
	prev := -1
	ui.Watch(hvSig.Get, func(i, old int) {
		if old >= 0 {
			prev = old
			shrink.Jump(grow.Peek())
			shrink.Set(0)
		}
		if i >= 0 {
			grow.Jump(0)
			grow.Set(1)
		}
		box.Repaint()
	})
	repaint := func(float32, float32) { box.Repaint() }
	ui.Watch(grow.Get, repaint)
	ui.Watch(shrink.Get, repaint)
	enterAt := p.stats.enterAt
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		cur := hvSig.Peek()
		back := -1
		if prev != cur && shrink.Peek() > 0.001 {
			back = prev
		}
		x0 := r.X + r.W - full
		t := time.Duration(math.MaxInt64)
		if !enterAt.IsZero() && !kitPainterPrefs(pt).ReduceMotion {
			t = pt.Now().Sub(enterAt)
		}
		moving := false
		pt.Clip(ui.Rect{X: r.X, Y: r.Y, W: r.W + 4, H: r.H + 4}, 0, func() {
			for col := range weeks {
				d := t - time.Duration(col)*enterColStep
				fade := clamp01(float32(d) / float32(enterCellIn))
				pop := 0.4 + 0.6*statsEase(clamp01(float32(d)/float32(enterCellPop)))
				if fade < 1 || pop < 1 {
					moving = true
				}
				if fade <= 0 {
					continue
				}
				for row := range 7 {
					j := (hidden+col)*7 + row
					lv := home.HeatLevel(heat[j])
					if lv < 0 || j == cur || j == back {
						continue
					}
					cx, cy := x0+float32(col*heatStep)+heatCell/2, r.Y+heatTop+float32(row*heatStep)+heatCell/2
					pt.Fill(heatSquare(cx, cy, heatCell*pop), fadeColor(ink.cell[lv], fade), heatR*pop)
				}
			}
			// 放大的格子最后画，压在相邻格子上
			big := func(j int, k float32) {
				col, row := j/7-hidden, j%7
				sz := heatCell * (1 + (heatGrowTo-1)*k)
				cx, cy := x0+float32(col*heatStep)+heatCell/2, r.Y+heatTop+float32(row*heatStep)+heatCell/2
				pt.Fill(heatSquare(cx, cy, sz), ink.cell[home.HeatLevel(heat[j])], heatR*sz/heatCell)
			}
			if back >= 0 {
				big(back, shrink.Peek())
			}
			if cur >= 0 {
				big(cur, grow.Peek())
			}
		})
		if moving {
			pt.RepaintNext()
		}
	})
	box.Children(func() {
		ui.DynamicOn(boxW, func(w float32) { heatMonths(s, hidden, weeks, w-full, ink) })
		ui.Show(func() bool { return hvSig.Get() >= 0 }, func() {
			last := ui.Untrack(hvSig.Get)
			a.heatTip(s, func() int {
				if i := hvSig.Get(); i >= 0 {
					last = i
				}
				return last
			}, hidden, boxW, full, ink)
		})
	})
}

func heatSquare(cx, cy, size float32) ui.Rect {
	return ui.Rect{X: cx - size/2, Y: cy - size/2, W: size, H: size}
}

func fadeColor(col style.Color, k float32) style.Color {
	col.A = uint8(float32(col.A)*k + 0.5)
	return col
}

// 每月 1 日所在的那一列上方标月份；最后两列放不下就不标。
func heatMonths(s *home.Stats, hidden, weeks int, left float32, ink statsInk) {
	c := ui.Current()
	m := locales.In(c.Locale())
	for col := range max(0, weeks-2) {
		for row := range 7 {
			d := s.Day((hidden+col)*7 + row)
			if d.Day() != 1 {
				continue
			}
			ui.Text(homeMonthShort(m, d)).Key("month:"+strconv.Itoa(col)).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true), style.Position(style.Absolute), style.Left(left+float32(col*heatStep)), style.Top(0))
		}
	}
}

// 浮层一直挂着才能在格子间滑；刚从隐藏出现时直接跳到格子上方。
// heatTip 悬停期间常驻，换格子时滑过去；day 是悬停的格子，收起中保持最后一格。
func (a *app) heatTip(s *home.Stats, day func() int, hidden int, boxW func() float32, full float32, ink statsInk) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	tip := ui.Column().Key("heatTip").Style(
		style.Position(style.Absolute), style.Width(heatTipW),
		style.Left(func() float32 {
			w := boxW()
			left := w - full
			cx := left + float32((day()/7-hidden)*heatStep) + heatCell/2
			return min(max(cx, left+heatTipW/2), w-heatTipW/2) - heatTipW/2
		}),
		style.Bottom(func() float32 { return heatH - (heatTop + float32((day()%7)*heatStep) - heatTipLift) }),
		style.Padding(10-1, 12-1, 12-1, 12-1), style.Gap(8), style.Radius(16), style.ZIndex(5), style.Origin(0.5, 1),
		style.Enter(style.Scale(0.94), style.Opacity(0)), style.Exit(style.Scale(0.94), style.Opacity(0)),
		ui.Animate(&ui.Transition{Animation: heatTipSlide, Position: true, Pose: true, Opacity: true}),
	).IgnoreInput(true)
	panelGlass(tip)
	tip.Children(func() {
		ui.DynamicOn(day, func(i int) {
			n := s.Heat[i]
			d := s.Day(i)
			date := msgs.HomeStatsHeatDate(int(d.Month()), d.Day(), msgs.HomeWeekdayShort(d))
			if i == s.Today {
				date = msgs.HomeStatsTodayPrefix() + date
			}
			head := msgs.HomeStatsDayNone()
			if n > 0 {
				head = msgs.HomeStatsDayRead(n)
			}
			ids := make([]int, len(s.Works[i]))
			count := map[int]int{}
			for j, w := range s.Works[i] {
				ids[j], count[w.Manga] = w.Manga, w.N
			}
			ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
				ui.Text(head).Style(style.FontSize(fontBody), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				ui.Text(date).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true), style.NoShrink(true))
			})
			works, reps := a.statWorks(ids, countSources(s.Works[i]), 3)
			for j, m := range works {
				ui.Row().Key("tip:"+strconv.Itoa(m.id)).Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					box := ui.Box().Style(style.Width(18), style.Height(24), style.Radius(4), style.Overflow(style.Clip), style.NoShrink(true), style.Background(ink.track))
					box.Children(func() { a.coverArt(box, m, false) })
					ui.Text(m.title).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
					ui.Text(msgs.HomeChapters(count[reps[j]])).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
				})
			}
		})
	})
}

func (a *app) statsTop(s home.Stats, k float32, ink statsInk) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	ids := make([]int, len(s.Top))
	count := map[int]int{}
	for j, w := range s.Top {
		ids[j], count[w.Manga] = w.Manga, w.N
	}
	works, reps := a.statWorks(ids, countSources(s.Top), 3)
	most := 1
	for _, id := range reps {
		most = max(most, count[id])
	}
	ui.Column().Key("statsTop").Style(style.Grow(1), style.MinWidth(0), style.Margin(0, 0, 0, statsSideGap), style.Gap(10)).Role(ui.RoleGroup).Label(msgs.HomeStatsTop()).Children(func() {
		ui.Row().Style(style.Height(heatMonthH), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(msgs.HomeStatsTop()).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			ui.Text(msgs.HomeStatsTopTotal(s.TopWorks)).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true))
		})
		for j, m := range works {
			n := count[reps[j]]
			op := clamp01(k*3 - float32(j)*0.5)
			dx := statsRound((1 - clamp01(k*2-float32(j)*0.3)) * 8)
			bar := ink.soft
			if j == 0 {
				bar = ink.strong
			}
			pct := float32(n) / float32(most) * k
			ui.Row().Key("top:"+strconv.Itoa(m.id)).Style(style.Height(32), style.Gap(10), style.Align(style.Center), style.Opacity(op), style.X(dx)).Children(func() {
				box := ui.Box().Style(style.Width(24), style.Height(32), style.Radius(4), style.Overflow(style.Clip), style.NoShrink(true), style.Background(ink.track))
				box.Children(func() { a.coverArt(box, m, false) })
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
						ui.Text(m.title).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
						ui.Text(msgs.HomeChapters(statsRolled(n, k))).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
					})
					ui.Box().Style(style.Height(4), style.Radius(2), style.Background(ink.track)).Draw(func(pt *ui.Painter, r ui.Rect) {
						pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * pct, H: r.H}, bar, 2)
					})
				})
			})
		}
	})
}
