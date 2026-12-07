package main

import (
	"errors"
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
	unported("homeweek.go:homeWeek.selectDay")
}

func (w *homeWeek) toggleFilter(id string, lanes []home.Lane) {
	unported("homeweek.go:homeWeek.toggleFilter")
}

// 更新没取到时阅读记录照常排（它们来自另一个请求），报错放在标题行。
func (a *app) weekBlock(p *homePage, w float32) (homeBlock, bool) {
	panic(unported("homeweek.go:app.weekBlock"))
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
	unported("homeweek.go:app.weekHeaderActions")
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
	unported("homeweek.go:app.weekBarChart")
}

func (a *app) weekBarTooltip(p *homePage, lanes []home.Lane, days [home.WeekDays]home.Day, stats [home.WeekDays]home.WeekDayCounts, day int, kind home.WeekCat, colW, colPitch, chartW, chartH float32, shown, on bool, pal weekPalette) {
	unported("homeweek.go:app.weekBarTooltip")
}

func (a *app) weekCoverRail(p *homePage, lanes []home.Lane, days [home.WeekDays]home.Day, railW, railH float32, mini bool) {
	unported("homeweek.go:app.weekCoverRail")
}

type (
	weekFadeLeftKey  struct{}
	weekFadeRightKey struct{}
)

func (a *app) handleWeekRailDrag(wk *homeWeek, el ui.Element, source string) {
	unported("homeweek.go:app.handleWeekRailDrag")
}

func (a *app) weekRailTile(p *homePage, wk *homeWeek, e home.WeekEntry, idx int, tileW, dir float32, mo weekMotion, pal weekPalette) {
	unported("homeweek.go:app.weekRailTile")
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
	unported("homeweek.go:app.weekPop")
}

func weekIconButton(key, label, tip string, icon *ui.SVG) ui.Element {
	panic(unported("homeweek.go:weekIconButton"))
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
