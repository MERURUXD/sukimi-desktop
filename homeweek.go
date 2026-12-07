package main

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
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
	fav, upd, rec       style.Color
	slotOff, pill, ring style.Color
	hover               style.Color
}

// 浅色下三色同步调沉，与 #fafafa 卡片底保持对比度和协调感；暗色下提亮。
func weekColors(t *ui.Theme) weekPalette {
	if t.Dark {
		return weekPalette{
			fav:     style.Hex("#e6b450"),
			upd:     style.Hex("#ececef"),
			rec:     style.Hex("#6ea8dc"),
			slotOff: style.RGBA(255, 255, 255, 0.08),
			pill:    style.RGBA(255, 255, 255, 0.11),
			ring:    style.RGBA(255, 255, 255, 0.22),
			hover:   style.RGBA(255, 255, 255, 0.07),
		}
	}
	return weekPalette{
		fav:     style.Hex("#c67b14"),
		upd:     style.Hex("#2e3036"),
		rec:     style.Hex("#3d75ab"),
		slotOff: style.RGBA(0, 0, 0, 0.07),
		pill:    style.RGBA(0, 0, 0, 0.08),
		ring:    style.RGBA(0, 0, 0, 0.22),
		hover:   style.RGBA(0, 0, 0, 0.05),
	}
}

func (pal weekPalette) forCat(k home.WeekCat) style.Color {
	switch k {
	case home.WeekCatFavorite:
		return pal.fav
	case home.WeekCatRecent:
		return pal.rec
	default:
		return pal.upd
	}
}

func (pal weekPalette) forLane(id string) style.Color {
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

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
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
func (w *homeWeek) raises(id string) bool {
	if id == "month" {
		return !w.monthTray.IsZero() || w.popOwner == id && w.motion().moving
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
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		var ups []home.Update
		var err error
		works := map[int]weekWork{}
		for cursor := ""; ; {
			var page backend.Page[backend.Update]
			page, err = s.Updates(ctx, backend.UpdatesQuery{Cursor: cursor, Limit: weekPage, Since: start})
			if err != nil {
				break
			}
			for _, n := range page.Items {
				// 加入书库（或迁移）那一刻一并抓到的不算新章节，同更新页
				fetched := n.Chapter.FetchedAt
				if fetched <= n.Manga.AddedAt {
					continue
				}
				ups = append(ups, home.Update{Manga: n.Manga.ID, Chapter: n.Chapter.Name, At: fetched, Read: n.Chapter.Read})
				works[n.Manga.ID] = weekWork{title: n.Manga.Title, cover: n.Manga.Cover}
			}
			if page.Next == "" {
				break
			}
			if len(page.Items) == 0 {
				err = errWeekIncomplete
				break
			}
			cursor = page.Next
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

func (p *homePage) fillWeekReads(nodes []backend.Read, full bool, reads []home.Read) {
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
		w.reads = append(w.reads, home.WeekRead{Manga: x.Manga, Chapter: n.Chapter.Name, At: x.Chapter.LastReadAt, Pct: home.Progress(x.Chapter)})
		w.work(n.Manga.ID, n.Manga.Title, n.Manga.Cover, n.Manga.SourceID)
	}
	w.rev++
}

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
		b.action = func() { a.weekError(p, m.HomeRetryWeek()) }
	case len(lanes) > 0:
		b.action = func() { a.weekHeaderActions(wk, lanes, stats, compact) }
	}
	switch {
	case len(lanes) == 0 && wk.err != nil:
		b.body = func() {}
	case len(lanes) == 0:
		b.body = func() {
			c := ui.Current()
			m := locales.In(c.Locale())
			ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
				ui.Text(m.HomeWeekEmptyTitle()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				ui.Text(m.HomeWeekEmptyHint()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
			})
		}
	default:
		b.body = func() {
			c := ui.Current()
			if wk.enterAt.IsZero() {
				wk.enterAt = c.Now()
			}
			if compact {
				a.weekCompactBody(p, lanes, stats, slots, w)
			} else {
				a.weekFullBody(p, lanes, stats, slots, w)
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

func (a *app) weekHeaderActions(wk *homeWeek, lanes []home.Lane, stats [home.WeekDays]home.WeekDayCounts, compact bool) {
	c := ui.Current()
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
	ui.Row().Style(style.Gap(gap), style.Align(style.Center)).Children(func() {
		for _, id := range []string{home.LaneFavorite, home.LaneUpdates, home.LaneRecent} {
			if !slicesContainsLane(lanes, id) {
				continue
			}
			count := sel.For(id)
			focused := wk.filter == id
			dimmed := wk.filter != "" && !focused
			full := homeWeekFilterFull(msgs, id)
			short := homeWeekFilterShort(msgs, id)
			btn := ui.ButtonBase().Key("wkFilter:"+id).
				Label(msgs.HomeWeekFilterLabel(full, count)).Tooltip(full).Checked(focused).
				Style(style.Height(h), style.Padding(0, padX), style.Gap(4), style.Radius(h/2), style.Direction(style.Horizontal), style.Align(style.Center), style.NoShrink(true))
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			switch {
			case focused:
				// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				btn.Background(pal.pill).Border(1, pal.ring)
			case btn.Hovered():
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				btn.Background(pal.hover)
			default:
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				btn.Background(weekSoft(t))
			}
			if dimmed || (!focused && count == 0) {
				// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
				btn.Style(ui.LiveOpacity(0.45))
			}
			btn.Children(func() {
				// TODO(mygo 1.0): .Background(pal.forLane(id)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Size(8, 8).Style(style.Radius(4), style.NoShrink(true), style.Background(pal.forLane(id)))
				label := ui.Text(short).Style(style.FontSize(fontSmall), style.SingleLine(true))
				num := ui.Text(strconv.Itoa(count)).Style(style.FontSize(fontSmall), style.FontFeatures("tnum"), style.SingleLine(true))
				if focused {
					// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
					label.FontWeight(600)
					// TODO(mygo 1.0): .Bold is an attribute now: put s.Bold(…) in the element's Style, given a signal or a function of the state
					num.Bold()
				} else {
					// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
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
		btn := weekIconButton("weekAction", action, action, iconArrowUpRight)
		if compact {
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			btn.Size(28, 28).Radius(14)
		}
		btn.OnClick(func() { g.do(a) })
	})
}

func (a *app) weekFullBody(p *homePage, lanes []home.Lane, stats [home.WeekDays]home.WeekDayCounts, slots [home.WeekDays][]home.WeekCat, w float32) {
	c := ui.Current()
	wk := &p.week
	days := home.Days(a.now)
	ui.Row().Key("weekBody").Style(style.Height(weekBodyH), style.Gap(24), style.Align(style.Stretch)).Label(locales.In(c.Locale()).HomeModuleWeek()).Children(func() {
		ui.Column().Style(style.Width(weekLeftW), style.NoShrink(true), style.Height(weekBodyH), style.Justify(style.SpaceBetween)).Children(func() {
			a.weekDayHero(wk, days, stats)
			a.weekBarChart(p, lanes, days, stats, slots, weekLeftW, weekChartH, false)
		})
		railW := max(w-weekLeftW-24, 0)
		a.weekCoverRail(p, lanes, days, railW, weekBodyH, false)
	})
}

func (a *app) weekCompactBody(p *homePage, lanes []home.Lane, stats [home.WeekDays]home.WeekDayCounts, slots [home.WeekDays][]home.WeekCat, w float32) {
	c := ui.Current()
	days := home.Days(a.now)
	ui.Column().Key("weekBody").Style(style.Height(weekBodyH), style.Justify(style.SpaceBetween)).Label(locales.In(c.Locale()).HomeModuleWeek()).Children(func() {
		a.weekCoverRail(p, lanes, days, w, weekCompactH, true)
		a.weekBarChart(p, lanes, days, stats, slots, w, weekMiniChartH, true)
	})
}

func (a *app) weekDayHero(wk *homeWeek, days [home.WeekDays]home.Day, stats [home.WeekDays]home.WeekDayCounts) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	d := days[wk.day]
	name := homeWeekDayName(msgs, d.Date, wk.day)
	date := homeDateShort(msgs, d.Date)
	sub := weekDayHeroSummary(msgs, stats[wk.day], wk.filter)

	box := ui.Column().Key("weekHero:"+strconv.Itoa(wk.day)+":"+wk.filter).Style(style.Height(56), style.Gap(4), style.MinWidth(0))
	dy := float32(-6)
	if wk.day >= wk.prevDay {
		dy = 6
	}
	// TODO(mygo 1.0): style.Transform has no Fade: fade with s.Opacity(1 - fade) (Fade 1 was left out)
	enterPose(box, wk.railMotion(), style.Transform{Y: dy}, weekFade)
	box.Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
			ui.Text(name).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
			ui.Text(date).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
		})
		ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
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

func (a *app) weekBarChart(p *homePage, lanes []home.Lane, days [home.WeekDays]home.Day, stats [home.WeekDays]home.WeekDayCounts, slots [home.WeekDays][]home.WeekCat, chartW, chartH float32, mini bool) {
	c := ui.Current()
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

	chart := ui.Box().Key("weekChart").Size(chartW, chartH).Role(ui.RoleGroup).Label(msgs.HomeWeekDayRegionLabel())
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	hv := ui.Local(chart, "hover", func() weekBarHover { return weekBarHover{day: -1, lastDay: -1} })

	hoverDay, hoverKind := -1, home.WeekCatNone
	// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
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
			// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
			c.Invalidate()
		}
	}

	chart.Children(func() {
		// 滑动选中底片
		// TODO(mygo 1.0): .Width(colW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(pal.pill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		pill := ui.Box().Key("dayPill").Style(style.Position(style.Absolute), style.Top(0), style.Width(colW), style.Height(chartH), style.Radius(coverR), style.Background(pal.pill)).IgnoreInput(true)
		// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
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

			// TODO(mygo 1.0): .Left(float32(i) * colPitch) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			btn := ui.ButtonBase().Key("dayCol:"+strconv.Itoa(i)).
				Label(msgs.HomeWeekDayButton(name, date, summary)).
				Style(style.Position(style.Absolute), style.Left(float32(i)*colPitch), style.Top(0), style.Radius(coverR), style.Padding(padY, 0), style.Direction(style.Vertical), style.Justify(style.SpaceBetween), style.Align(style.Center)).Size(colW, chartH).
				Checked(active)
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if !active && btn.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				btn.Background(pal.hover)
			}
			btn.Children(func() {
				cnt := ui.Text(countStr).Style(style.FontSize(fontSmall), style.FontFeatures("tnum"), style.SingleLine(true))
				if active {
					// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
					cnt.FontWeight(600)
				} else {
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					cnt.TextColor(style.Palette.TextMuted)
				}
				lbl := ui.Text(homeWeekDayShort(msgs, d.Date, i)).Style(style.FontSize(fontSmall), style.SingleLine(true))
				if i == 0 || active {
					// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
					lbl.FontWeight(600)
				} else {
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					lbl.TextColor(style.Palette.TextMuted)
				}
			})
			btn.OnClick(func() { wk.selectDay(i) })
		}

		// 格子层放在底片和列按钮之后，保证高亮胶囊始终在底片之上、浮窗之下。
		ui.Box().Key("weekSlots").Style(style.Position(style.Absolute), style.Top(0), style.Left(0)).Size(chartW, chartH).IgnoreInput(true).Draw(func(pt *ui.Painter, r ui.Rect) {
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
			a.weekBarTooltip(p, lanes, days, stats, hv.lastDay, hv.lastKind, colW, colPitch, chartW, chartH, shown, hv.day >= 0, pal)
		}
	})
}

func (a *app) weekBarTooltip(p *homePage, lanes []home.Lane, days [home.WeekDays]home.Day, stats [home.WeekDays]home.WeekDayCounts, day int, kind home.WeekCat, colW, colPitch, chartW, chartH float32, shown, on bool, pal weekPalette) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	d := days[day]
	cStat := stats[day]
	dayName := homeWeekDayName(msgs, d.Date, day)
	date := homeDateShort(msgs, d.Date)

	tipW := min(weekTipW, chartW)
	cx := float32(day)*colPitch + colW/2
	x := min(max(cx-tipW/2, 0), max(chartW-tipW, 0))

	// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
	tip := ui.Column().Key("weekTip").Style(style.Position(style.Absolute), style.Width(tipW), style.Bottom(chartH+weekTipGap), style.Padding(10-1, 12-1, 10-1, 12-1), style.Gap(6), style.Radius(16), style.ZIndex(5)).TransformOrigin(0.5, 1).IgnoreInput(true)
	if !shown {
		// TODO(mygo 1.0): animations keyed on an element are gone: Jump, Velocity and Settled are methods of the *ui.Animated made once (see docs/ui/migration.md#animation)
		tip.Jump(weekTipX{}, x)
	}
	// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
	tip.Left(tip.AnimateTo(weekTipX{}, x, heatTipSlide))
	pose := style.Transform{}
	if !on {
		// TODO(mygo 1.0): style.Transform has no Fade: fade with s.Opacity(1 - fade) (Fade 1 was left out)
		pose = style.Transform{Scale: 0.94}
	}
	// 无阴影玻璃，遵守 CLAUDE.md
	// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
	navGlass(tip).AnimatePose(pose, heatTipFade)

	tip.Children(func() {
		entries := home.WeekDayEntries(lanes, day, kind.LaneID())
		if kind != home.WeekCatNone && len(entries) > 0 {
			laneID := kind.LaneID()
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .Background(pal.forCat(kind)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Size(8, 8).Style(style.Radius(4), style.NoShrink(true), style.Background(pal.forCat(kind)))
				ui.Text(homeWeekFilterFull(msgs, laneID)).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				ui.Text(dayName+" "+date).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			})
			metric := weekDayHeroSummary(msgs, cStat, laneID)
			ui.Text(metric).Style(style.FontSize(fontBody), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))
			var titles []string
			for _, e := range entries[:min(2, len(entries))] {
				titles = append(titles, a.weekManga(p, e.Manga).title)
			}
			line := strings.Join(titles, "、")
			if len(entries) > 2 {
				line = msgs.HomeWeekTooltipTitlesMore(line, len(entries))
			}
			ui.Text(line).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
			return
		}

		totalStr := msgs.HomeWeekDayNoActivity()
		if cStat.Total > 0 {
			totalStr = msgs.HomeWeekDayTotal(cStat.Total)
		}
		ui.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
			ui.Text(dayName+" · "+date).Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			ui.Text(totalStr).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
		})
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .Background(pal.forCat(r.cat)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Size(8, 8).Style(style.Radius(4), style.NoShrink(true), style.Background(pal.forCat(r.cat)))
				ui.Text(homeWeekFilterFull(msgs, r.cat.LaneID())).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				ui.Text(r.val).Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			})
		}
	})
}

func (a *app) weekCoverRail(p *homePage, lanes []home.Lane, days [home.WeekDays]home.Day, railW, railH float32, mini bool) {
	c := ui.Current()
	t := c.Theme()
	msgs := locales.In(c.Locale())
	wk := &p.week
	pal := weekColors(t)
	entries := home.WeekDayEntries(lanes, wk.day, wk.filter)

	host := ui.Box().Key("weekRailHost").Size(railW, railH)
	if !mini {
		// TODO(mygo 1.0): .MinWidth is an attribute now: put s.MinWidth(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
		host.Grow(1).MinWidth(0)
	}
	host.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(entries) == 0 {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Text(homeWeekEmptyFilter(msgs, wk.filter)).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			})
			return
		}

		gap := float32(weekRailGap)
		tileW := float32(weekCoverW)
		fadeW := float32(weekFadeW)
		if mini {
			gap, tileW, fadeW = weekMiniGap, weekMiniCoverW, weekMiniFadeW
		}

		rail := ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Height(style.Fill), style.Gap(gap), style.Padding(0, 4), style.Align(style.Center)).Key("weekRail").TrackScroll(&wk.railScroll).Scrollbars(false).
			Label(msgs.HomeWeekWorksScrollLabel())
		a.handleWeekRailDrag(wk, rail, "rail")
		mo := wk.railMotion()
		dir := float32(1)
		if wk.day < wk.prevDay {
			dir = -1
		}
		rail.Children(func() {
			for idx, e := range entries {
				a.weekRailTile(p, wk, e, idx, tileW, dir, mo, pal)
			}
		})

		card := homeCardColor(t)
		cardClear := card
		cardClear.A = 0
		fadeL := ui.Box().Key("weekFadeL").Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(0), style.Width(fadeW), ui.GradientFill(ui.LinearGradient{Angle: 90, From: card, To: cardClear})).IgnoreInput(true)

		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		fadeL.Style(ui.LiveOpacity(fadeL.AnimateTo(weekFadeLeftKey{}, boolF(wk.railScroll.X > 4), weekFadeAnim)))
		fadeR := ui.Box().Key("weekFadeR").Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Right(0), style.Width(fadeW), ui.GradientFill(ui.LinearGradient{Angle: 270, From: card, To: cardClear})).IgnoreInput(true)

		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		fadeR.Style(ui.LiveOpacity(fadeR.AnimateTo(weekFadeRightKey{}, boolF(wk.railScroll.MaxX > 4 && wk.railScroll.X < wk.railScroll.MaxX-4), weekFadeAnim)))
	})
}

type (
	weekFadeLeftKey  struct{}
	weekFadeRightKey struct{}
)

func (a *app) handleWeekRailDrag(wk *homeWeek, el ui.Element, source string) {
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

func (a *app) weekRailTile(p *homePage, wk *homeWeek, e home.WeekEntry, idx int, tileW, dir float32, mo weekMotion, pal weekPalette) {
	c := ui.Current()
	t := c.Theme()
	msgs := locales.In(c.Locale())
	m := a.weekManga(p, e.Manga)
	isRecent := e.Kind == home.LaneRecent
	isFav := e.Favorite || e.Kind == home.LaneFavorite

	var sub string
	var badge string
	var done, hasBar bool
	var pct int
	switch {
	case isRecent && e.Pct >= 100:
		sub, done, hasBar, pct = e.Chapter+" · "+msgs.HomeFinishedReading(), true, true, 100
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
	if done && !isRecent {
		label += "，" + msgs.HomeRead()
	}

	slot := "week:" + strconv.Itoa(wk.day) + ":" + e.Kind + ":" + strconv.Itoa(m.id)
	tile := ui.Column().Key(slot).Label(label).Style(style.Gap(8), style.Width(tileW), style.NoShrink(true)).Focusable()
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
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
	// TODO(mygo 1.0): style.Transform has no Fade: fade with s.Opacity(1 - fade) (Fade 1 was left out)
	enterPose(tile, mo, style.Transform{X: dir * 12, Scale: 0.96}, an)

	tile.Children(func() {
		cover := ui.Box().Style(style.AspectRatio(3.0/4), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
		cover.Children(func() {
			a.coverArt(cover, m, hover || menuOn || tile.FocusWithin())
			if done {
				// TODO(mygo 1.0): .Background(readVeil(t)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Background(readVeil(t)))
			}
			if badge != "" {
				ui.Row().Style(style.Position(style.Absolute), style.Top(8), style.Left(8), style.Height(20), style.Padding(0, 8), style.Radius(10), style.Align(style.Center), style.Background(style.Palette.Text)).Children(func() {
					ui.Text(badge).Style(style.FontSize(fontSmall), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.TextColor(style.Palette.Background), style.SingleLine(true))
				})
			}
			if isFav {
				ui.Box().Style(style.Position(style.Absolute), style.Top(8), style.Right(8), style.Radius(10), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Palette.Text)).Size(20, 20).Children(func() {
					// TODO(mygo 1.0): .TextColor(pal.fav) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(iconStarFill).Size(12, 12).Style(style.TextColor(pal.fav))
				})
			}
			if hasBar {
				ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(4), style.Background(style.RGBA(0, 0, 0, 0.3))).Children(func() {
					// TODO(mygo 1.0): .Grow(float32(pct)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Background(pal.rec) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(style.Grow(float32(pct)), style.Basis(0), style.Background(pal.rec))
					// TODO(mygo 1.0): .Grow(float32(100 - pct)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(style.Grow(float32(100-pct)), style.Basis(0))
				})
			}
		})
		sh = liftCover(cover, hover || menuOn)
		from = cover.Bounds()
		a.flyingTo(m, false, slot, cover, sh)

		ui.Column().Style(style.Gap(2), style.MinWidth(0)).Children(func() {
			name := ui.Text(m.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			if done {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
				name.FontWeight(500).TextColor(style.Palette.TextMuted)
			}
			if sub != "" {
				ui.Row().Style(style.Gap(4), style.Align(style.Center), style.MinWidth(0)).Children(func() {
					if isRecent {
						// TODO(mygo 1.0): .Background(pal.rec) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Size(6, 6).Style(style.Radius(3), style.NoShrink(true), style.Background(pal.rec))
					}
					ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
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
	a.handleWeekRailDrag(wk, tile, slot)
}

func (a *app) weekError(p *homePage, retry string) {
	c := ui.Current()
	cardProblem(homeWeekErrorMessage(locales.In(c.Locale()), p.week.err), retry, a.homeStale)
}

func weekToday(t *ui.Theme) style.Color    { return weekInk(t, 0.06, 0.04) }
func weekSelected(t *ui.Theme) style.Color { return weekInk(t, 0.16, 0.09) }
func weekFaint(t *ui.Theme) style.Color    { return weekInk(t, 0.34, 0.34) }
func weekSoft(t *ui.Theme) style.Color     { return weekInk(t, 0.08, 0.05) }

func weekInk(t *ui.Theme, inDark, inLight float32) style.Color {
	if t.Dark {
		return style.RGBA(255, 255, 255, inDark)
	}
	return style.RGBA(0, 0, 0, inLight)
}

var weekHover = style.RGBA(128, 128, 128, 0.12)

func readVeil(t *ui.Theme) style.Color {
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
	home.LaneUpdates:  {func(a *app) { a.goTo(sectionUpdate) }},
	home.LaneRecent:   {func(a *app) { a.goTo(sectionHistory) }},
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
func (a *app) weekPop(p *homePage, d weekPopup, body ui.Element, bodyW float32, trigger bool) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	w := &p.week
	open, done := d.entries, []home.Entry(nil)
	if d.kind == home.Updates {
		open, done = home.SplitDone(d.entries)
	}
	cols := popCols(bodyW, len(d.entries))
	pw := popWidth(cols)
	need := popHeight(cols, len(open), len(done))
	view := p.scroll.Bounds()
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
	// TODO(mygo 1.0): .Left(x) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Width(pw) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .MaxHeight(w.popH) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	tray := ui.Column().Key(key).Style(style.Position(style.Absolute), style.Left(x), style.Width(pw), style.MaxHeight(w.popH), style.ZIndex(2), style.Padding(popPadT-1, popPadX-1, popPadB-1, popPadX-1), style.Radius(sheetR)).Label(d.title)
	if w.popUp {
		// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
		tray.Bottom(weekBodyH - d.anchor.Y + popGap)
	} else {
		// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
		tray.Top(d.anchor.Y + d.anchor.H + popGap)
	}
	scroll := need > w.popH+1
	if scroll {
		// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
		tray.Height(w.popH)
	}
	// TODO(mygo 1.0): PressedOutside() is gone: run the code in .OnPressOutside(func() { … })
	if tray.PressedOutside() && !trigger && a.menu == nil {
		w.closeTray()
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		c.Invalidate()
	}
	origin := (d.anchor.X + d.anchor.W/2 - x) / pw
	oy, rise := float32(0), float32(-8)
	if w.popUp {
		oy, rise = 1, 8
	}
	head := func(e ui.Element) {}
	glass := func() {}
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case !d.flip:
		navGlass(tray)
		// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
		// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
		popIn(tray.TransformOrigin(origin, oy), 0.98, rise, ui.ElementTransition{})
	case c.Preferences().ReduceMotion:
		navGlass(tray)
	default:
		// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
		tray.Border(1, style.Transparent)
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		// TODO(mygo 1.0): ui.Motion is gone: an element enters and exits with the attributes s.Enter(…) and s.Exit(…), animated by ui.Animate(…) (see docs/ui/migration.md#animation)
		tray.Transition(ui.ElementTransition{Colors: true, Exit: &ui.Motion{}, ExitDuration: weekTrayExit, ExitEase: flightEase})
		glass = func() {
			g := navGlass(ui.Box().Style(style.Position(style.Absolute), style.Top(-1), style.Left(-1), style.Right(-1), style.Bottom(-1), style.Radius(sheetR), style.ZIndex(-1)))
			// TODO(mygo 1.0): style.Transform has no Fade: fade with s.Opacity(1 - fade) (Fade 1 was left out)
			enterPose(g, d.motion, style.Transform{}, weekFade)
		}
		headFade := weekFade
		headFade.Delay = weekHeadDelay
		head = func(e ui.Element) {
			// TODO(mygo 1.0): style.Transform has no Fade: fade with s.Opacity(1 - fade) (Fade 1 was left out)
			enterPose(e, d.motion, style.Transform{}, headFade)
		}
	}
	tray.Children(func() {
		glass()
		bar := ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Margin(0, 0, 16, 0), style.NoShrink(true))
		head(bar)
		bar.Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(d.title).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.SingleLine(true))
				ui.Text(d.meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			})
			g := weekGo[d.lane]
			action := homeLaneAction(msgs, d.lane)
			weekIconButton("laneAction", action, action, iconArrowUpRight).OnClick(func() { g.do(a) })
			weekIconButton("close", msgs.HomeCloseTray(), msgs.HomeCloseTrayShortcut(), iconClose).OnClick(w.closeTray)
		})
		group := func(name string, entries []home.Entry, top float32, first int) {
			ui.Column().Style(style.Margin(top, 0, 0, 0), style.NoShrink(true)).Children(func() {
				if name != "" {
					head(ui.Text(name).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.Margin(0, 0, 12, 0), style.SingleLine(true)))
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
				a.weekTileGrid(d.slot, tiles, cols, popTileGap, popRowGap)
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
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if scroll {
			ui.ScrollView().Style(style.Grow(1), style.MinHeight(0)).Children(func() { ui.Column().Children(groups) })
		} else {
			groups()
		}
	})
}

func weekIconButton(key, label, tip string, icon *ui.SVG) ui.Element {
	c := ui.Current()
	t := c.Theme()
	// TODO(mygo 1.0): .Background(weekSoft(t)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := ui.ButtonBase().Key(key).Label(label).Tooltip(tip).Size(32, 32).Style(style.Radius(16), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(weekSoft(t)))
	b.Children(func() {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		animIcon(icon, 14, iconAnimOpts{Hovered: b.Hovered()})
	})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(weekHover)
	}
	return b
}

func (a *app) weekTiles(p *homePage, kind home.LaneKind, entries []home.Entry) []homeTile {
	m := a.messages()
	tiles := make([]homeTile, len(entries))
	for i, e := range entries {
		x := homeTile{m: a.weekManga(p, e.Manga), week: true}
		switch {
		case kind == home.Reads && e.Pct >= 100:
			x.sub, x.done, x.bar, x.pct = e.Chapter+" · "+m.HomeFinishedReading(), true, true, 100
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

func (a *app) weekTileGrid(slot string, tiles []homeTile, cols int, gapX, gapY float32) {
	ui.Column().Style(style.Gap(gapY)).Children(func() {
		for r := 0; r < len(tiles); r += cols {
			ui.Row().Style(style.Gap(gapX), style.Align(style.Start)).Children(func() {
				for i := r; i < r+cols; i++ {
					if i >= len(tiles) {
						ui.Box().Style(style.Grow(1), style.Basis(0))
						continue
					}
					a.homeTileView(slot+":"+strconv.Itoa(tiles[i].m.id), tiles[i])
				}
			})
		}
	})
}
