package main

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
	enterAt time.Time // 第一次取到的时刻；重取不重播入场
}

// 移出历史的记录汇总时才筛掉。
type statRead struct {
	home.StatRead
	hiddenAt int64
}

type statsKey struct {
	rev int
	day int
}

func (a *app) homeShows(id string) bool { return !slices.Contains(a.homeLayout().Hidden, id) }

func (a *app) homeLazy(p *homePage) {
	if a.homeShows("stats") && p.stats.gen != p.gen {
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

// 最多 n 部能在首页露出的作品，跳过没取到的和要隐藏的。
func (a *app) statWorks(ids []int, n int) []*manga {
	var out []*manga
	for _, id := range ids {
		if len(out) == n {
			break
		}
		if m := a.statManga(id); m != nil && !a.homeHidden(m) {
			out = append(out, m)
		}
	}
	return out
}

func (a *app) homeStatsSum(p *homePage) home.Stats {
	st := &p.stats
	key := statsKey{st.rev, a.now.Year()*1000 + a.now.YearDay()}
	if key != st.sumKey {
		reads := make([]home.StatRead, 0, len(st.reads))
		for _, r := range st.reads {
			if home.Visible(r.At, r.hiddenAt) {
				reads = append(reads, r.StatRead)
			}
		}
		st.sum, st.sumKey = home.Summarize(reads, a.now), key
	}
	return st.sum
}

func (a *app) statsBlock(p *homePage, w float32) (homeBlock, bool) {
	panic(unported("homestats.go:app.statsBlock"))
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
	mini  func(c *ui.Context, k float32)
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
func statsRoll(at time.Time) float32 {
	panic(unported("homestats.go:statsRoll"))
}

func statsEase(x float32) float32 { return 1 - (1-x)*(1-x)*(1-x) }

func statsRolled(n int, k float32) int { return int(statsRound(float32(n) * k)) }

func statsRound(x float32) float32 { return float32(math.Round(float64(x))) }

func (a *app) statsView(p *homePage, w float32) {
	unported("homestats.go:app.statsView")
}

func (a *app) statsFigureRow(s home.Stats, k float32, ink statsInk, count int) {
	unported("homestats.go:app.statsFigureRow")
}

func statFigureView(f statFigure, k float32, ink statsInk) {
	unported("homestats.go:statFigureView")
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
	unported("homestats.go:weekBars")
}

func yearBars(months []int, k float32, ink statsInk) {
	unported("homestats.go:yearBars")
}

// 近 7 天的圆点：读完了实心，没读空心，依次弹出。
func streakDots(days []int, k float32, ink statsInk) {
	unported("homestats.go:streakDots")
}

func (a *app) weekCovers(ids []int, k float32, ink statsInk) {
	unported("homestats.go:app.weekCovers")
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
					// TODO(mygo 1.0): .TextColor(ink.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(label).Key("day"+strconv.Itoa(i)).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true))
				}
			})
		}
	})
}

type heatGrowKey struct{ i int }

type (
	heatTipX struct{}
	heatTipY struct{}
)

type heatHover struct{ cur, prev, last int }

// 用单次 Draw 自绘以省去 371 个独立盒子的每帧排版开销；最新一周贴右，卡片变窄时从左边裁掉旧的几周。
func (a *app) heatMap(p *homePage, s *home.Stats, weeks int, ink statsInk, span string) {
	unported("homestats.go:app.heatMap")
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
			// TODO(mygo 1.0): .TextColor(ink.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Left(left + float32(col*heatStep)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(homeMonthShort(m, d)).Key("month:"+strconv.Itoa(col)).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true), style.Position(style.Absolute), style.Left(left+float32(col*heatStep)), style.Top(0))
		}
	}
}

// 浮层一直挂着才能在格子间滑；刚从隐藏出现时直接跳到格子上方。
func (a *app) heatTip(s *home.Stats, i, hidden int, left, boxW float32, shown, on bool, ink statsInk) {
	unported("homestats.go:app.heatTip")
}

func (a *app) statsTop(s home.Stats, k float32, ink statsInk) {
	unported("homestats.go:app.statsTop")
}
