package main

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 卡片固定高，正文区一律 weekBodyH（250）。这一周左栏放当天锚点与分立灯条，右侧直接横滑大封面；
// 月历（homemonth.go）仍共用这里的浮层与取数逻辑。
const (
	weekBodyH      = home.CardH - 2*homeCardPad - ctrlH - homeHeadGap
	weekCompactAt  = 520 // 小于该宽按紧凑上下排布（半宽或极窄窗口）
	weekLeftW      = 256
	weekColGap     = 6
	weekSlotGap    = 4
	weekStack      = 3 // 月历格子里最多叠几张小封面
	weekChartH     = 148
	weekMiniChartH = 86
	weekRailGap    = 16
	weekMiniGap    = 12
	weekCoverW     = 146 // 与全首页封面行（homeTileMaxW 153）统一量级
	weekMiniCoverW = 82
	weekCompactH   = weekBodyH - weekMiniChartH
	weekFadeW      = 32
	weekMiniFadeW  = 24
	weekTipW       = 216
	weekTipGap     = 6
	weekEnterCol   = 32 * time.Millisecond
	weekEnterSlot  = 22 * time.Millisecond
	weekEnterFade  = 220 * time.Millisecond
)

var (
	weekPillSlide = webSpring(320*time.Millisecond, 0.12)
	weekRailEase  = ui.Animation{Duration: 300 * time.Millisecond, Ease: flightEase}
	weekFadeAnim  = ui.Animation{Duration: 180 * time.Millisecond, Ease: flightEase}
)

type weekPalette struct {
	fav, upd, rec       ui.Color
	slotOff, pill, ring ui.Color
	hover               ui.Color
}

// 浅色下三色同步调沉，与 #fafafa 卡片底保持对比度和协调感；暗色下提亮。
func weekColors(t *ui.Theme) weekPalette {
	if t.Dark {
		return weekPalette{
			fav:     ui.Hex("#e6b450"),
			upd:     ui.Hex("#ececef"),
			rec:     ui.Hex("#6ea8dc"),
			slotOff: ui.RGBA(255, 255, 255, 0.08),
			pill:    ui.RGBA(255, 255, 255, 0.11),
			ring:    ui.RGBA(255, 255, 255, 0.22),
			hover:   ui.RGBA(255, 255, 255, 0.07),
		}
	}
	return weekPalette{
		fav:     ui.Hex("#c67b14"),
		upd:     ui.Hex("#2e3036"),
		rec:     ui.Hex("#3d75ab"),
		slotOff: ui.RGBA(0, 0, 0, 0.07),
		pill:    ui.RGBA(0, 0, 0, 0.08),
		ring:    ui.RGBA(0, 0, 0, 0.22),
		hover:   ui.RGBA(0, 0, 0, 0.05),
	}
}

func (pal weekPalette) forCat(k home.WeekCat) ui.Color {
	switch k {
	case home.WeekCatFavorite:
		return pal.fav
	case home.WeekCatRecent:
		return pal.rec
	default:
		return pal.upd
	}
}

func (pal weekPalette) forLane(id string) ui.Color {
	switch id {
	case home.LaneFavorite:
		return pal.fav
	case home.LaneRecent:
		return pal.rec
	default:
		return pal.upd
	}
}

// 分页大小，测试可调小以验证翻页。
var weekPage = 1000

// 这一周与本月更新共用更新数据：启用月历后起点提前至月初，周视图直接从中截取 7 天。
type homeWeek struct {
	ups       []home.Update
	start     int64 // ups 的起始零点
	want      int64 // 目标起点；月历启用导致起点提前时触发重取
	asOf      int64 // 抓取时对应的本周起点，跨日后触发整个首页重取
	seq       int
	loaded    bool
	loading   bool
	err       error
	monthSeen bool // 启用过月视图后保持从月初起取

	reads      []home.WeekRead
	readsFull  bool // RecentReads 触及上限，更早几天可能不全
	oldestRead int64

	works map[int]weekWork // 非书库或未入库作品元数据兜底

	rev      int
	lanes    []home.Lane
	lanesKey weekLanesKey

	day        int
	prevDay    int
	filter     string // "" 表示全部，其余为 LaneFavorite / LaneUpdates / LaneRecent
	railScroll ui.ScrollState
	drag       weekRailDrag
	enterAt    time.Time

	railMoves, railMovesSeen int
	railMovedAt              time.Time

	// 保留给本月更新浮层与收起过渡使用
	moves, movesSeen int
	movedAt          time.Time
	popSlot          string
	popKey           popFit
	popUp            bool
	popH             float32
	popOwner         string
	stackAt          map[weekCoverMatch]stackFrom
	tileAt           map[weekCoverMatch]ui.Rect
	backFrom         map[weekCoverMatch]ui.Rect

	month     home.Month
	monthKey  weekLanesKey
	monthTray time.Time
}

type weekRailDrag struct {
	active bool
	moved  bool
	dist   float32
	source string
}

type weekBarHover struct {
	day, lastDay   int
	kind, lastKind home.WeekCat
	leftAt         time.Time
}

func (w *homeWeek) trayOpen() bool { return !w.monthTray.IsZero() }

func (w *homeWeek) closeTray() {
	if w.trayOpen() || w.popSlot != "" {
		w.moves++
		w.backFrom, w.tileAt = w.tileAt, nil
	}
	w.monthTray, w.popSlot = time.Time{}, ""
}

func (w *homeWeek) setMonthTray(day time.Time) {
	if !day.IsZero() {
		w.popOwner = "month"
		w.moves++
		w.tileAt, w.backFrom = nil, nil
	} else if w.trayOpen() {
		w.moves++
		w.backFrom, w.tileAt = w.tileAt, nil
	}
	w.monthTray = day
}

// raises 说本月更新卡片要不要压在别的卡片上：月历浮层开着，或刚收起还在淡出。
func (w *homeWeek) raises(c *ui.Context, id string) bool {
	if id == "month" {
		return !w.monthTray.IsZero() || w.popOwner == id && w.motion(c).moving
	}
	return false
}

type weekWork struct{ title, cover, source string }

type weekLanesKey struct {
	rev, marks int
	start      int64
	hide       homeHideKey
}

func (w *homeWeek) work(id int, title, cover, source string) {
	if w.works == nil {
		w.works = map[int]weekWork{}
	}
	w.works[id] = weekWork{title, cover, source}
}

func (a *app) loadWeek(p *homePage) {
	w := &p.week
	w.seq++
	gen, seq, start, asOf := p.gen, w.seq, home.Since(a.now, w.monthSeen), home.WeekStart(a.now)
	w.loading, w.want, w.asOf = true, start, asOf
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		var ups []home.Update
		var err error
		works := map[int]weekWork{}
		for offset := 0; ; {
			var r *api.WeekUpdatesResponse
			r, err = api.WeekUpdates(ctx, s, weekPage, offset, strconv.FormatInt(start-1, 10))
			if err != nil {
				break
			}
			nodes := r.Chapters.Nodes
			for _, n := range nodes {
				// 加入书库（或迁移）那一刻一并抓到的不算新章节，同更新页
				fetched := seconds(n.FetchedAt, false)
				if fetched <= seconds(n.Manga.User.InLibraryAt, false) {
					continue
				}
				ups = append(ups, home.Update{Manga: n.Manga.Id, Chapter: n.Name, At: fetched, Read: n.User.IsRead})
				works[n.Manga.Id] = weekWork{title: n.Manga.Title, cover: deref(n.Manga.ThumbnailUrl)}
			}
			if !r.Chapters.PageInfo.HasNextPage {
				break
			}
			if len(nodes) == 0 {
				err = errWeekIncomplete
				break
			}
			offset += len(nodes)
		}
		return func() {
			if gen != p.gen || seq != w.seq {
				return
			}
			w.loading = false
			if err != nil {
				w.err = err
				return
			}
			for id, x := range works {
				w.work(id, x.title, x.cover, x.source)
			}
			w.ups, w.start, w.loaded, w.err = ups, start, true, nil
			w.rev++
			a.saveHomeWeek(start, asOf, ups, works)
		}
	})
}

var errWeekIncomplete = errors.New("this week's updates are incomplete")

func (p *homePage) fillWeekReads(nodes []recentNode, full bool, reads []home.Read) {
	w := &p.week
	w.reads = w.reads[:0]
	w.readsFull, w.oldestRead = full, 0
	for i, n := range nodes {
		x := reads[i]
		if w.oldestRead == 0 || (x.Chapter.LastReadAt > 0 && x.Chapter.LastReadAt < w.oldestRead) {
			w.oldestRead = x.Chapter.LastReadAt
		}
		if !x.Visible || x.Chapter.LastReadAt <= 0 {
			continue
		}
		w.reads = append(w.reads, home.WeekRead{Manga: x.Manga, Chapter: n.Name, At: x.Chapter.LastReadAt, Pct: home.Progress(x.Chapter)})
		var source string
		if n.Manga.Source != nil {
			source = n.Manga.Source.Id
		}
		w.work(n.Manga.Id, n.Manga.Title, deref(n.Manga.ThumbnailUrl), source)
	}
	w.rev++
}

// 须与 home-operations.graphql 中 RecentReads 的 first 一致。
const recentReadsLimit = 150

func (a *app) weekLanes(p *homePage) []home.Lane {
	w := &p.week
	key := weekLanesKey{w.rev, a.marks.rev, home.WeekStart(a.now), a.homeHideKey()}
	if key != w.lanesKey {
		fav := a.markTimes(marks.Favorite)
		w.lanes = home.Week(a.weekUps(p), func(id int) bool { _, ok := fav[id]; return ok }, w.reads, a.now)
		w.lanesKey = key
	}
	return w.lanes
}

// weekUps 是这一周和月历用的更新，去掉首页要隐藏的 NSFW 作品（阅读那一半在 fillHome 里已经筛过）。
func (a *app) weekUps(p *homePage) []home.Update {
	if !a.homeHideKey().on {
		return p.week.ups
	}
	var out []home.Update
	for _, u := range p.week.ups {
		if !a.homeHidden(a.weekManga(p, u.Manga)) {
			out = append(out, u)
		}
	}
	return out
}

func (a *app) weekManga(p *homePage, id int) *manga {
	x := p.week.works[id]
	return a.strayFrom(a.mangaRef(id, x.title, x.cover), x.source)
}

func (w *homeWeek) selectDay(day int) {
	day = min(max(day, 0), home.WeekDays-1)
	if day == w.day {
		return
	}
	w.prevDay, w.day = w.day, day
	w.railScroll.X = 0
	w.railScroll.ScrollTo(0, 0, ui.Animation{})
	w.railMoves++
}

func (w *homeWeek) toggleFilter(id string, lanes []home.Lane) {
	if w.filter == id {
		w.filter = ""
	} else {
		w.filter = id
	}
	if len(home.WeekDayEntries(lanes, w.day, w.filter)) == 0 {
		for d := range home.WeekDays {
			if len(home.WeekDayEntries(lanes, d, w.filter)) > 0 {
				w.prevDay, w.day = w.day, d
				break
			}
		}
	}
	w.railScroll.X = 0
	w.railScroll.ScrollTo(0, 0, ui.Animation{})
	w.railMoves++
}

// 更新没取到时阅读记录照常排（它们来自另一个请求），报错放在标题行。
func (a *app) weekBlock(p *homePage, w float32) (homeBlock, bool) {
	wk := &p.week
	m := a.messages()
	if !wk.loaded && wk.err == nil {
		return homeBlock{}, false
	}
	lanes := a.weekLanes(p)
	wk.day = min(max(wk.day, 0), home.WeekDays-1)
	if wk.filter != "" && !slicesContainsLane(lanes, wk.filter) {
		wk.filter = ""
	}
	compact := w < weekCompactAt
	stats := home.WeekDayStats(lanes)
	slotMax := 10
	if compact {
		slotMax = 6
	}
	step, slots := home.WeekSlots(stats, slotMax)

	var b homeBlock
	if len(lanes) > 0 && !compact {
		sum := homeWeekSummary(m, lanes, home.Partial([]int64{wk.oldestRead}, wk.readsFull, a.now))
		if step > 1 {
			sum = joinDot(sum, m.HomeWeekSlotScale(step))
		}
		b.meta = sum
	}
	switch {
	case wk.err != nil:
		b.action = func(c *ui.Context) { a.weekError(c, p, m.HomeRetryWeek()) }
	case len(lanes) > 0:
		b.action = func(c *ui.Context) { a.weekHeaderActions(c, wk, lanes, stats, compact) }
	}
	switch {
	case len(lanes) == 0 && wk.err != nil:
		b.body = func(*ui.Context) {}
	case len(lanes) == 0:
		b.body = func(c *ui.Context) {
			t := c.Theme()
			m := locales.In(c.Locale())
			ui.Column(c).Grow(1).Center().Gap(6).Children(func() {
				ui.Text(c, m.HomeWeekEmptyTitle()).FontSize(fontBody).FontWeight(600).SingleLine()
				ui.Text(c, m.HomeWeekEmptyHint()).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0)
			})
		}
	default:
		b.body = func(c *ui.Context) {
			if wk.enterAt.IsZero() {
				wk.enterAt = c.Now()
			}
			if compact {
				a.weekCompactBody(c, p, lanes, stats, slots, w)
			} else {
				a.weekFullBody(c, p, lanes, stats, slots, w)
			}
		}
	}
	return b, true
}

func slicesContainsLane(lanes []home.Lane, id string) bool {
	for _, l := range lanes {
		if l.ID == id {
			return true
		}
	}
	return false
}

func (a *app) weekHeaderActions(c *ui.Context, wk *homeWeek, lanes []home.Lane, stats [home.WeekDays]home.WeekDayCounts, compact bool) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	pal := weekColors(t)
	sel := stats[wk.day]
	h := float32(32)
	gap := float32(6)
	padX := float32(10)
	if compact {
		h, gap, padX = 28, 4, 8
	}
	ui.Row(c).Gap(gap).AlignItems(ui.Center).Children(func() {
		for _, id := range []string{home.LaneFavorite, home.LaneUpdates, home.LaneRecent} {
			if !slicesContainsLane(lanes, id) {
				continue
			}
			count := sel.For(id)
			focused := wk.filter == id
			dimmed := wk.filter != "" && !focused
			full := homeWeekFilterFull(msgs, id)
			short := homeWeekFilterShort(msgs, id)
			btn := ui.ButtonBase(c.Key("wkFilter:"+id)).
				Label(msgs.HomeWeekFilterLabel(full, count)).Tooltip(full).Checked(focused).
				Height(h).Padding(0, padX).Gap(4).Radius(h / 2).Row().AlignItems(ui.Center).Shrink(0)
			switch {
			case focused:
				btn.Background(pal.pill).Border(1, pal.ring)
			case btn.Hovered():
				btn.Background(pal.hover)
			default:
				btn.Background(weekSoft(t))
			}
			if dimmed || (!focused && count == 0) {
				btn.Opacity(0.45)
			}
			btn.Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(pal.forLane(id))
				label := ui.Text(c, short).FontSize(fontSmall).SingleLine()
				num := ui.Text(c, strconv.Itoa(count)).FontSize(fontSmall).FontFeatures("tnum").SingleLine()
				if focused {
					label.FontWeight(600)
					num.Bold()
				} else {
					num.FontWeight(600)
				}
			})
			btn.OnClick(func() { wk.toggleFilter(id, lanes) })
		}
		target := wk.filter
		if target == "" {
			if slicesContainsLane(lanes, home.LaneUpdates) {
				target = home.LaneUpdates
			} else {
				target = lanes[0].ID
			}
		}
		g := weekGo[target]
		action := homeLaneAction(msgs, target)
		btn := weekIconButton(c, "weekAction", action, action, iconArrowUpRight)
		if compact {
			btn.Size(28, 28).Radius(14)
		}
		btn.OnClick(func() { g.do(a) })
	})
}

func (a *app) weekFullBody(c *ui.Context, p *homePage, lanes []home.Lane, stats [home.WeekDays]home.WeekDayCounts, slots [home.WeekDays][]home.WeekCat, w float32) {
	wk := &p.week
	days := home.Days(a.now)
	ui.Row(c.Key("weekBody")).Height(weekBodyH).Gap(24).AlignItems(ui.Stretch).Label(locales.In(c.Locale()).HomeModuleWeek()).Children(func() {
		ui.Column(c).Width(weekLeftW).Shrink(0).Height(weekBodyH).Justify(ui.SpaceBetween).Children(func() {
			a.weekDayHero(c, wk, days, stats)
			a.weekBarChart(c, p, lanes, days, stats, slots, weekLeftW, weekChartH, false)
		})
		railW := max(w-weekLeftW-24, 0)
		a.weekCoverRail(c, p, lanes, days, railW, weekBodyH, false)
	})
}

func (a *app) weekCompactBody(c *ui.Context, p *homePage, lanes []home.Lane, stats [home.WeekDays]home.WeekDayCounts, slots [home.WeekDays][]home.WeekCat, w float32) {
	days := home.Days(a.now)
	ui.Column(c.Key("weekBody")).Height(weekBodyH).Justify(ui.SpaceBetween).Label(locales.In(c.Locale()).HomeModuleWeek()).Children(func() {
		a.weekCoverRail(c, p, lanes, days, w, weekCompactH, true)
		a.weekBarChart(c, p, lanes, days, stats, slots, w, weekMiniChartH, true)
	})
}

func (a *app) weekDayHero(c *ui.Context, wk *homeWeek, days [home.WeekDays]home.Day, stats [home.WeekDays]home.WeekDayCounts) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	d := days[wk.day]
	name := homeWeekDayName(msgs, d.Date, wk.day)
	date := homeDateShort(msgs, d.Date)
	sub := weekDayHeroSummary(msgs, stats[wk.day], wk.filter)

	box := ui.Column(c.Key("weekHero:" + strconv.Itoa(wk.day) + ":" + wk.filter)).Height(56).Gap(4).MinWidth(0)
	dy := float32(-6)
	if wk.day >= wk.prevDay {
		dy = 6
	}
	enterPose(c, box, wk.railMotion(c), ui.Pose{Y: dy, Fade: 1}, weekFade)
	box.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
			ui.Text(c, name).FontSize(fontPage).Bold().SingleLine()
			ui.Text(c, date).FontSize(fontBody).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
		})
		ui.Text(c, sub).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().MinWidth(0)
	})
}

func weekDayHeroSummary(m locales.Messages, s home.WeekDayCounts, filter string) string {
	switch filter {
	case home.LaneFavorite:
		return m.HomeUpdateSummary(s.Favorite, s.FavChapters, s.FavUnread)
	case home.LaneUpdates:
		return m.HomeUpdateSummary(s.Updates, s.UpdChapters, s.UpdUnread)
	case home.LaneRecent:
		return m.HomeWeekCellReads(s.Recent)
	}
	if s.Total == 0 {
		return m.HomeWeekDayNoActivity()
	}
	parts := []string{m.HomeWeekDayTotal(s.Total)}
	if ch := s.FavChapters + s.UpdChapters; ch > 0 {
		parts = append(parts, m.HomeChapters(ch))
	}
	if un := s.FavUnread + s.UpdUnread; un > 0 {
		parts = append(parts, m.HomeUnreadShort(un))
	}
	return strings.Join(parts, " · ")
}

type (
	weekDayPillX   struct{}
	weekTipX       struct{}
	weekHoverGrowK struct{ day int }
)

func (a *app) weekBarChart(c *ui.Context, p *homePage, lanes []home.Lane, days [home.WeekDays]home.Day, stats [home.WeekDays]home.WeekDayCounts, slots [home.WeekDays][]home.WeekCat, chartW, chartH float32, mini bool) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	wk := &p.week
	pal := weekColors(t)

	cols := home.WeekDays
	colGap := float32(weekSlotGap)
	colW := (chartW - float32(cols-1)*colGap) / float32(cols)
	colPitch := colW + colGap

	padY := float32(8)
	pillW, pillH, pillGap := float32(24), float32(6), float32(3)
	slotCount := 10
	stackTop := float32(30)
	if mini {
		padY = 4
		pillW = min(24, max(16, colW-8))
		pillH, pillGap = 5, 2
		slotCount = 6
		stackTop = 23
	}
	pillPitch := pillH + pillGap
	pillR := pillH / 2
	stackBottom := stackTop + float32(slotCount)*pillH + float32(slotCount-1)*pillGap

	chart := ui.Box(c.Key("weekChart")).Size(chartW, chartH).Role(ui.RoleGroup).Label(msgs.HomeWeekDayRegionLabel())
	hv := ui.Local(chart, "hover", func() weekBarHover { return weekBarHover{day: -1, lastDay: -1} })

	hoverDay, hoverKind := -1, home.WeekCatNone
	if px, py, over := chart.PointerPosition(); over {
		col := min(max(int(px/colPitch), 0), cols-1)
		hoverDay = col
		litCount := 0
		for _, k := range slots[col] {
			if k != home.WeekCatNone {
				litCount++
			}
		}
		if litCount > 0 {
			// 在已点亮灯柱的连续区间内（含两格之间的 2–3px 细缝）直接归入相邻格，避免微动闪烁成总体
			litTop := stackBottom - float32(litCount)*pillPitch
			if py >= litTop && py <= stackBottom {
				idx := min(max(int((stackBottom-py)/pillPitch), 0), litCount-1)
				hoverKind = slots[col][idx]
			}
		}
	}

	shown := hv.day >= 0
	if hoverDay != hv.day || hoverKind != hv.kind {
		if hoverDay < 0 && hv.day >= 0 {
			hv.leftAt = c.Now()
		} else if hoverDay >= 0 {
			hv.leftAt = time.Time{}
		}
		hv.day, hv.kind = hoverDay, hoverKind
		if hoverDay >= 0 {
			hv.lastDay, hv.lastKind = hoverDay, hoverKind
		}
	}
	if hv.day < 0 && hv.lastDay >= 0 {
		if c.Preferences().ReduceMotion || (!hv.leftAt.IsZero() && c.Now().Sub(hv.leftAt) >= heatTipFade.Duration) {
			hv.lastDay, hv.lastKind, hv.leftAt = -1, home.WeekCatNone, time.Time{}
		} else {
			c.Invalidate()
		}
	}

	chart.Children(func() {
		// 滑动选中底片
		pill := ui.Box(c.Key("dayPill")).Absolute().Top(0).Width(colW).Height(chartH).Radius(coverR).Background(pal.pill).IgnoreInput(true)
		pill.Left(pill.AnimateTo(weekDayPillX{}, float32(wk.day)*colPitch, weekPillSlide))

		for i, d := range days {
			cStat := stats[i]
			shownCount := cStat.For(wk.filter)
			countStr := "·"
			if shownCount > 0 {
				countStr = strconv.Itoa(shownCount)
			}
			active := i == wk.day
			name := homeWeekDayName(msgs, d.Date, i)
			date := homeDateShort(msgs, d.Date)
			summary := weekDayHeroSummary(msgs, cStat, wk.filter)

			btn := ui.ButtonBase(c.Key("dayCol:"+strconv.Itoa(i))).
				Label(msgs.HomeWeekDayButton(name, date, summary)).
				Absolute().Left(float32(i)*colPitch).Top(0).Size(colW, chartH).Radius(coverR).
				Checked(active).Padding(padY, 0).Column().Justify(ui.SpaceBetween).AlignItems(ui.Center)
			if !active && btn.Hovered() {
				btn.Background(pal.hover)
			}
			btn.Children(func() {
				cnt := ui.Text(c, countStr).FontSize(fontSmall).FontFeatures("tnum").SingleLine()
				if active {
					cnt.FontWeight(600)
				} else {
					cnt.TextColor(t.TextMuted)
				}
				lbl := ui.Text(c, homeWeekDayShort(msgs, d.Date, i)).FontSize(fontSmall).SingleLine()
				if i == 0 || active {
					lbl.FontWeight(600)
				} else {
					lbl.TextColor(t.TextMuted)
				}
			})
			btn.OnClick(func() { wk.selectDay(i) })
		}

		// 格子层放在底片和列按钮之后，保证高亮胶囊始终在底片之上、浮窗之下。
		ui.Box(c.Key("weekSlots")).Absolute().Top(0).Left(0).Size(chartW, chartH).IgnoreInput(true).Draw(func(pt *ui.Painter, r ui.Rect) {
			elapsed := time.Duration(math.MaxInt64)
			if !wk.enterAt.IsZero() && !pt.Preferences().ReduceMotion {
				elapsed = pt.Now().Sub(wk.enterAt)
			}
			moving := false
			for col := range cols {
				cx := r.X + float32(col)*colPitch + (colW-pillW)/2
				selected := col == wk.day
				hoveredCol := col == hv.day
				for sIdx := range slotCount {
					kind := slots[col][sIdx]
					y := r.Y + stackBottom - float32(sIdx)*pillPitch - pillH
					// 先画未点亮底槽
					pt.Fill(ui.Rect{X: cx, Y: y, W: pillW, H: pillH}, pal.slotOff, pillR)
					if kind == home.WeekCatNone {
						continue
					}
					delay := time.Duration(col)*weekEnterCol + time.Duration(sIdx)*weekEnterSlot
					prog := clamp01(float32(elapsed-delay) / float32(weekEnterFade))
					if prog < 1 {
						moving = true
					}
					if prog <= 0 {
						continue
					}
					alpha := float32(0.72)
					if selected {
						alpha = 1
					}
					if wk.filter != "" && kind.LaneID() != wk.filter {
						alpha = 0.14
					}
					wExtra := float32(0)
					if hoveredCol {
						switch {
						case hv.kind != home.WeekCatNone && kind == hv.kind:
							wExtra = 3
						case hv.kind == home.WeekCatNone:
							wExtra = 1.5
						}
					}
					sc := 0.82 + 0.18*statsEase(prog)
					dw := (pillW + wExtra) * sc
					dh := pillH * sc
					box := ui.Rect{X: cx + (pillW-dw)/2, Y: y + (pillH-dh)/2, W: dw, H: dh}
					pt.Fill(box, fadeColor(pal.forCat(kind), alpha*prog), pillR*sc)
				}
			}
			if moving {
				pt.AnimationFrame()
			}
		})

		if hv.lastDay >= 0 {
			a.weekBarTooltip(c, p, lanes, days, stats, hv.lastDay, hv.lastKind, colW, colPitch, chartW, chartH, shown, hv.day >= 0, pal)
		}
	})
}

func (a *app) weekBarTooltip(c *ui.Context, p *homePage, lanes []home.Lane, days [home.WeekDays]home.Day, stats [home.WeekDays]home.WeekDayCounts, day int, kind home.WeekCat, colW, colPitch, chartW, chartH float32, shown, on bool, pal weekPalette) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	d := days[day]
	cStat := stats[day]
	dayName := homeWeekDayName(msgs, d.Date, day)
	date := homeDateShort(msgs, d.Date)

	tipW := min(weekTipW, chartW)
	cx := float32(day)*colPitch + colW/2
	x := min(max(cx-tipW/2, 0), max(chartW-tipW, 0))

	tip := ui.Column(c.Key("weekTip")).Absolute().Width(tipW).Bottom(chartH+weekTipGap).
		Padding(10-1, 12-1, 10-1, 12-1).Gap(6).Radius(16).ZIndex(5).TransformOrigin(0.5, 1).IgnoreInput(true)
	if !shown {
		tip.Jump(weekTipX{}, x)
	}
	tip.Left(tip.AnimateTo(weekTipX{}, x, heatTipSlide))
	pose := ui.Pose{}
	if !on {
		pose = ui.Pose{Scale: 0.94, Fade: 1}
	}
	// 无阴影玻璃，遵守 CLAUDE.md
	navGlass(tip).AnimatePose(pose, heatTipFade)

	tip.Children(func() {
		entries := home.WeekDayEntries(lanes, day, kind.LaneID())
		if kind != home.WeekCatNone && len(entries) > 0 {
			laneID := kind.LaneID()
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(pal.forCat(kind))
				ui.Text(c, homeWeekFilterFull(msgs, laneID)).FontSize(fontSmall).FontWeight(600).SingleLine().Grow(1).MinWidth(0)
				ui.Text(c, dayName+" "+date).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().Shrink(0)
			})
			metric := weekDayHeroSummary(msgs, cStat, laneID)
			ui.Text(c, metric).FontSize(fontBody).FontWeight(600).FontFeatures("tnum").SingleLine()
			var titles []string
			for _, e := range entries[:min(2, len(entries))] {
				titles = append(titles, a.weekManga(p, e.Manga).title)
			}
			line := strings.Join(titles, "、")
			if len(entries) > 2 {
				line = msgs.HomeWeekTooltipTitlesMore(line, len(entries))
			}
			ui.Text(c, line).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0)
			return
		}

		totalStr := msgs.HomeWeekDayNoActivity()
		if cStat.Total > 0 {
			totalStr = msgs.HomeWeekDayTotal(cStat.Total)
		}
		ui.Row(c).Gap(6).AlignItems(ui.Baseline).Children(func() {
			ui.Text(c, dayName+" · "+date).FontSize(fontSmall).FontWeight(600).FontFeatures("tnum").SingleLine().Grow(1).MinWidth(0)
			ui.Text(c, totalStr).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().Shrink(0)
		})
		for _, r := range []struct {
			cat home.WeekCat
			n   int
			val string
		}{
			{home.WeekCatFavorite, cStat.Favorite, msgs.HomeWorks(cStat.Favorite) + " · " + msgs.HomeChapters(cStat.FavChapters)},
			{home.WeekCatUpdates, cStat.Updates, msgs.HomeWorks(cStat.Updates) + " · " + msgs.HomeChapters(cStat.UpdChapters)},
			{home.WeekCatRecent, cStat.Recent, msgs.HomeWorks(cStat.Recent)},
		} {
			if r.n == 0 {
				continue
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(pal.forCat(r.cat))
				ui.Text(c, homeWeekFilterFull(msgs, r.cat.LaneID())).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().Grow(1).MinWidth(0)
				ui.Text(c, r.val).FontSize(fontSmall).FontWeight(600).FontFeatures("tnum").SingleLine().Shrink(0)
			})
		}
	})
}

func (a *app) weekCoverRail(c *ui.Context, p *homePage, lanes []home.Lane, days [home.WeekDays]home.Day, railW, railH float32, mini bool) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	wk := &p.week
	pal := weekColors(t)
	entries := home.WeekDayEntries(lanes, wk.day, wk.filter)

	host := ui.Box(c.Key("weekRailHost")).Size(railW, railH)
	if !mini {
		host.Grow(1).MinWidth(0)
	}
	host.Children(func() {
		if len(entries) == 0 {
			ui.Box(c).Fill().Center().Children(func() {
				ui.Text(c, homeWeekEmptyFilter(msgs, wk.filter)).FontSize(fontBody).TextColor(t.TextMuted).SingleLine()
			})
			return
		}

		gap := float32(weekRailGap)
		tileW := float32(weekCoverW)
		fadeW := float32(weekFadeW)
		if mini {
			gap, tileW, fadeW = weekMiniGap, weekMiniCoverW, weekMiniFadeW
		}

		rail := ui.ScrollHorizontal(c.Key("weekRail")).TrackScroll(&wk.railScroll).Scrollbars(false).
			Fill().Gap(gap).Padding(0, 4).AlignItems(ui.Center).Label(msgs.HomeWeekWorksScrollLabel())
		a.handleWeekRailDrag(c, wk, rail, "rail")
		mo := wk.railMotion(c)
		dir := float32(1)
		if wk.day < wk.prevDay {
			dir = -1
		}
		rail.Children(func() {
			for idx, e := range entries {
				a.weekRailTile(c, p, wk, e, idx, tileW, dir, mo, pal)
			}
		})

		card := homeCardColor(t)
		cardClear := card
		cardClear.A = 0
		fadeL := ui.Box(c.Key("weekFadeL")).Absolute().Top(0).Bottom(0).Left(0).Width(fadeW).IgnoreInput(true).
			LinearGradient(ui.LinearGradient{Angle: 90, From: card, To: cardClear})
		fadeL.Opacity(fadeL.AnimateTo(weekFadeLeftKey{}, boolF(wk.railScroll.X > 4), weekFadeAnim))
		fadeR := ui.Box(c.Key("weekFadeR")).Absolute().Top(0).Bottom(0).Right(0).Width(fadeW).IgnoreInput(true).
			LinearGradient(ui.LinearGradient{Angle: 270, From: card, To: cardClear})
		fadeR.Opacity(fadeR.AnimateTo(weekFadeRightKey{}, boolF(wk.railScroll.MaxX > 4 && wk.railScroll.X < wk.railScroll.MaxX-4), weekFadeAnim))
	})
}

type (
	weekFadeLeftKey  struct{}
	weekFadeRightKey struct{}
)

func (a *app) handleWeekRailDrag(c *ui.Context, wk *homeWeek, el ui.Element, source string) {
	dx, _, held := el.Dragged()
	if held {
		if !wk.drag.active || wk.drag.source != source {
			wk.drag = weekRailDrag{active: true, source: source}
		}
		if dx < 0 {
			wk.drag.dist -= dx
		} else {
			wk.drag.dist += dx
		}
		if wk.drag.dist > 4 {
			wk.drag.moved = true
		}
		if wk.drag.moved && dx != 0 {
			target := min(max(wk.railScroll.X-dx, 0), wk.railScroll.MaxX)
			wk.railScroll.X = target
			wk.railScroll.ScrollTo(target, 0, ui.Animation{})
		}
		return
	}
	if vx, _, ended := el.DragEnded(); ended {
		if wk.drag.moved {
			if absV := max(vx, -vx); absV > 80 {
				target := min(max(wk.railScroll.X-vx*0.16, 0), wk.railScroll.MaxX)
				wk.railScroll.ScrollTo(target, 0, weekRailEase)
			}
		}
		wk.drag = weekRailDrag{}
		return
	}
	if wk.drag.active && wk.drag.source == source && !el.Pressed() {
		// 拖放未触发 DragEnded 时在下一帧清理
		wk.drag = weekRailDrag{}
	}
}

func (a *app) weekRailTile(c *ui.Context, p *homePage, wk *homeWeek, e home.WeekEntry, idx int, tileW, dir float32, mo weekMotion, pal weekPalette) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	m := a.weekManga(p, e.Manga)
	isRecent := e.Kind == home.LaneRecent
	isFav := e.Kind == home.LaneFavorite

	var sub string
	var badge string
	var done, hasBar bool
	var pct int
	switch {
	case isRecent && e.Pct >= 100:
		sub, hasBar, pct = e.Chapter+" · "+msgs.HomeFinishedReading(), true, 100
	case isRecent && e.Pct >= 0:
		sub, hasBar, pct = e.Chapter+" · "+msgs.HomeWeekReadingPercent(e.Pct), true, e.Pct
	case isRecent:
		sub = e.Chapter
	case e.Chapters > 1:
		sub, badge, done = msgs.HomeChapters(e.Chapters), "+"+strconv.Itoa(e.Chapters), e.Done()
		if e.Unread > 0 && e.Unread < e.Chapters {
			sub += " · " + msgs.HomeUnreadShort(e.Unread)
		}
	default:
		sub, done = e.Chapter, e.Done()
	}

	label := m.title
	if sub != "" {
		label += "，" + sub
	}
	if done {
		label += "，" + msgs.HomeRead()
	}

	slot := "week:" + strconv.Itoa(wk.day) + ":" + e.Kind + ":" + strconv.Itoa(m.id)
	tile := ui.Column(c.Key(slot)).Label(label).Gap(8).Width(tileW).Shrink(0).Focusable()
	hover := tile.Hovered()
	var from ui.Rect
	var sh coverShadow
	open := func() {
		if wk.drag.moved {
			return
		}
		wk.drag = weekRailDrag{}
		a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: from, r: coverR, sh: sh})
	}
	menuOn := a.rowMenu(tile, slot, msgs.HomeModuleActions(m.title), func() []menuItem { return a.homeTileMenu(m, open) })

	an := weekPushSpring
	an.Delay = time.Duration(min(idx, 6)) * 28 * time.Millisecond
	enterPose(c, tile, mo, ui.Pose{X: dir * 12, Scale: 0.96, Fade: 1}, an)

	tile.Children(func() {
		cover := ui.Box(c).AspectRatio(3.0 / 4).Radius(coverR).Clip().Background(t.Surface).Children(func() {
			if img := a.cover(m); img != nil {
				a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, hover || menuOn || tile.FocusWithin())
			}
			if done {
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(readVeil(t))
			}
			if badge != "" {
				ui.Row(c).Absolute().Top(8).Left(8).Height(20).Padding(0, 8).Radius(10).AlignItems(ui.Center).Background(t.Text).Children(func() {
					ui.Text(c, badge).FontSize(fontSmall).Bold().FontFeatures("tnum").TextColor(t.Background).SingleLine()
				})
			}
			if isFav {
				ui.Box(c).Absolute().Top(8).Right(8).Size(20, 20).Radius(10).Center().Background(t.Text).Children(func() {
					ui.Icon(c, iconStarFill).Size(12, 12).TextColor(pal.fav)
				})
			}
			if hasBar {
				ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).Height(4).Background(ui.RGBA(0, 0, 0, 0.3)).Children(func() {
					ui.Box(c).Grow(float32(pct)).Basis(0).Background(pal.rec)
					ui.Box(c).Grow(float32(100 - pct)).Basis(0)
				})
			}
		})
		sh = liftCover(cover, hover || menuOn)
		from = cover.Bounds()
		a.flyingTo(m, false, slot, cover, sh)

		ui.Column(c).Gap(2).MinWidth(0).Children(func() {
			name := ui.Text(c, m.title).FontSize(fontBody).FontWeight(600).SingleLine()
			if done {
				name.FontWeight(500).TextColor(t.TextMuted)
			}
			if sub != "" {
				ui.Row(c).Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
					if isRecent {
						ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(pal.rec)
					}
					ui.Text(c, sub).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().MinWidth(0)
				})
			}
		})
	})
	dragMoved := wk.drag.moved
	tile.OnClick(func() {
		if dragMoved {
			return
		}
		open()
	})
	a.handleWeekRailDrag(c, wk, tile, slot)
}

func (a *app) weekError(c *ui.Context, p *homePage, retry string) {
	cardProblem(c, homeWeekErrorMessage(locales.In(c.Locale()), p.week.err), retry, a.homeStale)
}

func weekToday(t *ui.Theme) ui.Color    { return weekInk(t, 0.06, 0.04) }
func weekSelected(t *ui.Theme) ui.Color { return weekInk(t, 0.16, 0.09) }
func weekFaint(t *ui.Theme) ui.Color    { return weekInk(t, 0.34, 0.34) }
func weekSoft(t *ui.Theme) ui.Color     { return weekInk(t, 0.08, 0.05) }

func weekInk(t *ui.Theme, inDark, inLight float32) ui.Color {
	if t.Dark {
		return ui.RGBA(255, 255, 255, inDark)
	}
	return ui.RGBA(0, 0, 0, inLight)
}

var weekHover = ui.RGBA(128, 128, 128, 0.12)

func readVeil(t *ui.Theme) ui.Color {
	k := t.Background
	k.A = 140
	return k
}

type weekFanKey struct{}

func boolF(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

var weekGo = map[string]struct {
	do func(a *app)
}{
	home.LaneFavorite: {(*app).openFavorites},
	home.LaneUpdates:  {func(a *app) { a.section = sectionUpdate }},
	home.LaneRecent:   {func(a *app) { a.section = sectionHistory }},
}

// 以下为本月更新（homemonth.go）共用的玻璃浮层常量与画法：贴在 anchor（月历格）下方或上方，
// 夹在卡片左右边以内，可以伸出卡片压在别的卡片上。
const (
	popGap     = 6
	popPadX    = 20
	popPadT    = 18
	popPadB    = 22
	popTileW   = 80
	popTileGap = 16
	popRowGap  = 18
	popMaxW    = 560
	popMaxCols = 5
	popEdge    = 12  // 离可见区上下边留的空
	popMinH    = 240 // 上下都放不下时至少这么高，里面滚动
	// 以下按字号估的高度，只用来定朝向和要不要内滚
	popHeadH  = 40 + 16
	popGroupH = 16 + 12
	popGroupY = 26
	popTileH  = popTileW*4/3 + 8 + 20 + 2 + 17
)

func popCols(bodyW float32, n int) int {
	most := int((min(bodyW, popMaxW) - 2*popPadX + popTileGap) / (popTileW + popTileGap))
	return min(max(most, 2), popMaxCols, max(n, 2))
}

func popWidth(cols int) float32 {
	return float32(cols)*(popTileW+popTileGap) - popTileGap + 2*popPadX
}

func popHeight(cols int, groups ...int) float32 {
	named := 0
	for _, n := range groups {
		if n > 0 {
			named++
		}
	}
	h := float32(popPadT + popHeadH + popPadB)
	first := true
	for _, n := range groups {
		if n == 0 {
			continue
		}
		rows := float32((n + cols - 1) / cols)
		h += rows*popTileH + (rows-1)*popRowGap
		if named > 1 {
			h += popGroupH
		}
		if !first {
			h += popGroupY
		}
		first = false
	}
	return h
}

// popX 让浮层横向对着 anchor 居中，再夹进正文左右边。
func popX(anchor ui.Rect, bodyW, w float32) float32 {
	return max(min(anchor.X+anchor.W/2-w/2, bodyW-w), 0)
}

// popSide 定浮层朝哪边：下方放得下就在下方，否则上方放得下或比下方宽裕就翻上去；
// 两边都放不下时高度截到那一边的空间（至少 popMinH），里面滚动。
func popSide(anchorY, anchorH, h float32, view ui.Rect) (up bool, height float32) {
	if view.H <= 0 {
		return false, h
	}
	below := view.Y + view.H - popEdge - (anchorY + anchorH + popGap)
	above := anchorY - popGap - (view.Y + popEdge)
	up = h > below && (h <= above || above > below)
	room := below
	if up {
		room = above
	}
	return up, min(h, max(room, popMinH))
}

// popFit 是浮层朝向和高度依赖的、不随滚动变的量：可见区高度和内容要的高度。
type popFit struct{ viewH, need float32 }

type weekPopup struct {
	title, meta, slot, lane, owner string
	kind                           home.LaneKind
	entries                        []home.Entry
	anchor                         ui.Rect // 在模块正文里的位置
	flip                           bool
	motion                         weekMotion
	match                          func(manga int) any
}

// trigger：这一帧按在了切换浮层的格子上，交给格子自己切换，不算点在外面。
func (a *app) weekPop(c *ui.Context, p *homePage, d weekPopup, body ui.Element, bodyW float32, trigger bool) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	w := &p.week
	open, done := d.entries, []home.Entry(nil)
	if d.kind == home.Updates {
		open, done = home.SplitDone(d.entries)
	}
	cols := popCols(bodyW, len(d.entries))
	pw := popWidth(cols)
	need := popHeight(cols, len(open), len(done))
	view := p.scroll.Bounds(c)
	if fit := (popFit{view.H, need}); w.popSlot != d.slot || w.popKey != fit {
		b := body.Bounds()
		w.popSlot, w.popKey, w.popOwner = d.slot, fit, d.owner
		w.popUp, w.popH = popSide(b.Y+d.anchor.Y, d.anchor.H, need, view)
	}
	key := "tray"
	if d.flip {
		key = "tray:" + d.slot
	}
	x := popX(d.anchor, bodyW, pw)
	tray := ui.Column(c.Key(key)).Absolute().Left(x).Width(pw).MaxHeight(w.popH).ZIndex(2).
		Padding(popPadT-1, popPadX-1, popPadB-1, popPadX-1).Radius(sheetR).Label(d.title)
	if w.popUp {
		tray.Bottom(weekBodyH - d.anchor.Y + popGap)
	} else {
		tray.Top(d.anchor.Y + d.anchor.H + popGap)
	}
	scroll := need > w.popH+1
	if scroll {
		tray.Height(w.popH)
	}
	if tray.PressedOutside() && !trigger && a.menu == nil {
		w.closeTray()
		c.Invalidate()
	}
	origin := (d.anchor.X + d.anchor.W/2 - x) / pw
	oy, rise := float32(0), float32(-8)
	if w.popUp {
		oy, rise = 1, 8
	}
	head := func(e ui.Element) {}
	glass := func() {}
	switch {
	case !d.flip:
		navGlass(tray)
		popIn(c, tray.TransformOrigin(origin, oy), 0.98, rise, ui.ElementTransition{})
	case c.Preferences().ReduceMotion:
		navGlass(tray)
	default:
		tray.Border(1, ui.Transparent)
		tray.Transition(ui.ElementTransition{Colors: true, Exit: &ui.Motion{}, ExitDuration: weekTrayExit, ExitEase: flightEase})
		glass = func() {
			g := navGlass(ui.Box(c).Absolute().Top(-1).Left(-1).Right(-1).Bottom(-1).Radius(sheetR).ZIndex(-1))
			enterPose(c, g, d.motion, ui.Pose{Fade: 1}, weekFade)
		}
		headFade := weekFade
		headFade.Delay = weekHeadDelay
		head = func(e ui.Element) { enterPose(c, e, d.motion, ui.Pose{Fade: 1}, headFade) }
	}
	tray.Children(func() {
		glass()
		bar := ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(0, 0, 16, 0).Shrink(0)
		head(bar)
		bar.Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, d.title).FontSize(fontTitle).Bold().SingleLine()
				ui.Text(c, d.meta).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
			})
			g := weekGo[d.lane]
			action := homeLaneAction(msgs, d.lane)
			weekIconButton(c, "laneAction", action, action, iconArrowUpRight).OnClick(func() { g.do(a) })
			weekIconButton(c, "close", msgs.HomeCloseTray(), msgs.HomeCloseTrayShortcut(), iconClose).OnClick(w.closeTray)
		})
		group := func(name string, entries []home.Entry, top float32, first int) {
			ui.Column(c).Margin(top, 0, 0, 0).Shrink(0).Children(func() {
				if name != "" {
					head(ui.Text(c, name).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted).Margin(0, 0, 12, 0).SingleLine())
				}
				tiles := a.weekTiles(p, d.kind, entries)
				if d.flip {
					for i := range tiles {
						x := &tiles[i]
						x.motion, x.order = d.motion, first+i
						if d.match != nil {
							x.match, x.wk = d.match(x.m.id), w
						}
					}
				}
				a.weekTileGrid(c, d.slot, tiles, cols, popTileGap, popRowGap)
			})
		}
		groups := func() {
			if len(open) > 0 && len(done) > 0 {
				group(msgs.HomeWeekUnfinishedGroup(len(open)), open, 0, 0)
				group(msgs.HomeWeekFinishedGroup(len(done)), done, popGroupY, len(open))
			} else {
				group("", d.entries, 0, 0)
			}
		}
		if scroll {
			ui.Scroll(c).Grow(1).MinHeight(0).Children(func() { ui.Column(c).Children(groups) })
		} else {
			groups()
		}
	})
}

func weekIconButton(c *ui.Context, key, label, tip string, icon *ui.SVG) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(tip).Size(32, 32).Radius(16).Center().Shrink(0).Background(weekSoft(t)).
		Children(func() { ui.Icon(c, icon).Size(14, 14) })
	if b.Hovered() {
		b.Background(weekHover)
	}
	return b
}

var iconArrowUpRight = lucide(`<path d="M7 17 17 7"/><path d="M7 7h10v10"/>`)

func (a *app) weekTiles(p *homePage, kind home.LaneKind, entries []home.Entry) []homeTile {
	m := a.messages()
	tiles := make([]homeTile, len(entries))
	for i, e := range entries {
		x := homeTile{m: a.weekManga(p, e.Manga), week: true}
		switch {
		case kind == home.Reads && e.Pct >= 100:
			x.sub, x.bar, x.pct = e.Chapter+" · "+m.HomeFinishedReading(), true, 100
		case kind == home.Reads && e.Pct >= 0:
			x.sub, x.bar, x.pct = e.Chapter+" · "+m.HomeWeekReadingPercent(e.Pct), true, e.Pct
		case kind == home.Reads:
			x.sub = e.Chapter
		case e.Chapters > 1:
			x.sub, x.badge, x.done = m.HomeChapters(e.Chapters), "+"+strconv.Itoa(e.Chapters), e.Done()
			if e.Unread > 0 && e.Unread < e.Chapters {
				x.sub += " · " + m.HomeUnreadShort(e.Unread)
			}
		default:
			x.sub, x.done = e.Chapter, e.Done()
		}
		tiles[i] = x
	}
	return tiles
}

func (a *app) weekTileGrid(c *ui.Context, slot string, tiles []homeTile, cols int, gapX, gapY float32) {
	ui.Column(c).Gap(gapY).Children(func() {
		for r := 0; r < len(tiles); r += cols {
			ui.Row(c).Gap(gapX).AlignItems(ui.Start).Children(func() {
				for i := r; i < r+cols; i++ {
					if i >= len(tiles) {
						ui.Box(c).Grow(1).Basis(0)
						continue
					}
					a.homeTileView(c, slot+":"+strconv.Itoa(tiles[i].m.id), tiles[i])
				}
			})
		}
	})
}
