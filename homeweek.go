package main

import (
	"errors"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 卡片固定高，正文区一律 weekBodyH；这一周和本月更新都在这块里绝对定位排格子。
const (
	weekBodyH     = home.CardH - 2*homeCardPad - ctrlH - homeHeadGap
	weekLabelW    = 72
	weekColGap    = 6
	weekHeadH     = 22
	weekRowsTop   = weekHeadH + weekColGap
	weekRowMax    = 96
	weekCellPad   = 8
	weekCoverW    = 30
	weekCoverH    = 40
	weekStack     = 3
	weekFanW      = 54 // 三张叠放散开后的外框
	weekFanH      = 44
	weekCountH    = 14
	weekTextX     = weekCellPad + weekFanW + weekCellPad
	weekWideCol   = 140                 // 每格到这么宽，叠放封面旁边写得下书名
	weekDateCol   = 80                  // 表头星期旁边带日期
	weekListMax   = 500 - 2*homeCardPad // 卡宽不到 500 放不下 7 列，按天切
	weekTabsH     = 52                  // 按天档的分段控件
	weekDayTop    = weekTabsH + 14      // 按天档第一行的位置
	weekDayGap    = 8                   // 按天档行间距
	weekDayRowMax = 64                  // 按天档行高上限
	weekDayW      = 36                  // 按天档封面
	weekDayH      = 48
)

type weekTier int

const (
	weekByDay weekTier = iota
	weekNarrow
	weekWide
)

type weekGeom struct {
	tier weekTier
	col  float32
}

// w 是卡片内容区宽（卡宽 − 40），所以每格宽 = (卡宽 − 154) / 7。
func weekGeomOf(w float32) weekGeom {
	col := (w - weekLabelW - 7*weekColGap) / 7
	switch {
	case w < weekListMax:
		return weekGeom{weekByDay, col}
	case col >= weekWideCol:
		return weekGeom{weekWide, col}
	}
	return weekGeom{weekNarrow, col}
}

func (g weekGeom) colX(day int) float32 {
	return weekLabelW + weekColGap + float32(day)*(g.col+weekColGap)
}

// 行高按行数平分（三行 70），一两行时封顶，免得格子空得发虚。
func weekRowH(lanes int) float32 {
	n := float32(max(lanes, 1))
	return min(weekRowMax, (weekBodyH-weekRowsTop-(n-1)*weekColGap)/n)
}

func weekRowY(i int, h float32) float32 { return weekRowsTop + float32(i)*(h+weekColGap) }

func weekDayRowH(lanes int) float32 {
	n := float32(max(lanes, 1))
	return min(weekDayRowMax, (weekBodyH-weekDayTop-(n-1)*weekDayGap)/n)
}

// 按天档一行横排放得下几张封面；放不下时最后一格换成「+N」。
func weekDayFit(w float32) int {
	return max(1, int((w-weekLabelW-weekDayGap+weekColGap)/(weekDayW+weekColGap)))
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
	err       string
	monthSeen bool // 启用过月视图后保持从月初起取

	reads      []home.WeekRead
	readsFull  bool // RecentReads 触及上限，更早几天可能不全
	oldestRead int64

	works map[int]weekWork // 非书库或未入库作品元数据兜底

	rev      int
	lanes    []home.Lane
	lanesKey weekLanesKey

	tray weekCell
	day  int
	// 托盘切换时递增，驱动 weekmotion.go 的动效计时
	moves, movesSeen int
	movedAt          time.Time
	// FLIP 飞行起止坐标（weekmotion.go）
	stackAt  map[weekCoverMatch]stackFrom
	tileAt   map[weekCoverMatch]ui.Rect
	backFrom map[weekCoverMatch]ui.Rect
	backLane string // 刚收起托盘所在行，飞回封面需提层以压过下方行

	// 浮层朝上还是朝下、多高，只在它出现、窗口改高或内容变多变少时定：随滚动位置再判，会在指针下翻来翻去
	popSlot  string
	popKey   popFit
	popUp    bool
	popH     float32
	popOwner string // 最近一次开浮层的模块，收起动画途中它的卡片仍要压在别的卡片上

	month     home.Month
	monthKey  weekLanesKey
	monthTray time.Time
}

func (w *homeWeek) trayOpen() bool { return w.tray.lane != "" || !w.monthTray.IsZero() }

func (w *homeWeek) closeTray() {
	w.setTray(weekCell{})
	w.monthTray, w.popSlot = time.Time{}, ""
}

func (w *homeWeek) setTray(cell weekCell) {
	if cell != w.tray {
		w.backFrom, w.tileAt, w.backLane = w.tileAt, nil, w.tray.lane
		w.tray = cell
		w.moves++
	}
	if cell.lane != "" {
		w.monthTray, w.popOwner = time.Time{}, "week"
	}
}

// 这一周和本月更新只开一个浮层。
func (w *homeWeek) setMonthTray(day time.Time) {
	if !day.IsZero() {
		w.setTray(weekCell{})
		w.popOwner = "month"
	}
	w.monthTray = day
}

// raises 说模块的卡片要不要压在别的卡片上：浮层开着，或刚收起、浮层和飞回的封面还在动。
func (w *homeWeek) raises(c *ui.Context, id string) bool {
	switch id {
	case "week":
		return w.tray.lane != "" || w.popOwner == id && w.motion(c).moving
	case "month":
		return !w.monthTray.IsZero() || w.popOwner == id && w.motion(c).moving
	}
	return false
}

type weekWork struct{ title, cover, source string }

type weekCell struct {
	lane string
	day  int
}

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
	gen, seq, start := p.gen, w.seq, home.Since(a.now, w.monthSeen)
	w.loading, w.want, w.asOf = true, start, home.WeekStart(a.now)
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
				w.err = err.Error()
				return
			}
			for id, x := range works {
				w.work(id, x.title, x.cover, x.source)
			}
			w.ups, w.start, w.loaded, w.err = ups, start, true, ""
			w.rev++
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

func (w *homeWeek) openCell(lanes []home.Lane) (home.Lane, int, bool) {
	for _, l := range lanes {
		if l.ID == w.tray.lane && len(l.Days[w.tray.day]) > 0 {
			return l, w.tray.day, true
		}
	}
	return home.Lane{}, 0, false
}

func (a *app) weekManga(p *homePage, id int) *manga {
	x := p.week.works[id]
	return a.strayFrom(a.mangaRef(id, x.title, x.cover), x.source)
}

// 更新没取到时阅读记录照常排（它们来自另一个请求），报错放在标题行。
func (a *app) weekBlock(p *homePage, w float32) (homeBlock, bool) {
	wk := &p.week
	m := a.messages()
	if !wk.loaded && wk.err == "" {
		return homeBlock{}, false
	}
	lanes := a.weekLanes(p)
	var b homeBlock
	switch {
	case wk.err != "":
		b.action = func(c *ui.Context) { a.weekError(c, p, m.HomeRetryWeek()) }
	case len(lanes) > 0:
		b.meta = homeWeekSummary(m, lanes, home.Partial([]int64{wk.oldestRead}, wk.readsFull, a.now))
	}
	switch {
	case len(lanes) == 0 && wk.err != "":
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
		g := weekGeomOf(w)
		b.body = func(c *ui.Context) {
			if g.tier == weekByDay {
				a.weekByDay(c, p, lanes, w)
			} else {
				a.weekGrid(c, p, lanes, w, g)
			}
		}
	}
	return b, true
}

// 报错跟重试放在标题行右边；按钮上只写「重试」，读屏标签分得清是哪个模块。
func (a *app) weekError(c *ui.Context, p *homePage, retry string) {
	t := c.Theme()
	m := locales.In(c.Locale())
	ui.Text(c, homeWeekErrorMessage(m, p.week.err)).FontSize(fontSmall).TextColor(t.Danger).SingleLine().MinWidth(0).Shrink(1)
	glassButton(ui.ButtonBase(c.Key(retry)).Label(retry).Height(ctrlH).Padding(0, 14).Radius(ctrlR).Shrink(0), t, false).
		Children(func() { ui.Text(c, m.CommonRetry()).FontSize(fontBody).SingleLine() }).
		OnClick(a.homeStale)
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

func dayHas(lanes []home.Lane, day int) int {
	n := 0
	for _, l := range lanes {
		n += len(l.Days[day])
	}
	return n
}

func (a *app) weekGrid(c *ui.Context, p *homePage, lanes []home.Lane, w float32, g weekGeom) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	wk := &p.week
	days := home.Days(a.now)
	open, openDay, isOpen := wk.openCell(lanes)
	m := wk.motion(c)
	rowH := weekRowH(len(lanes))
	pressed := false
	body := ui.Box(c.Key("weekBody")).Height(weekBodyH).Label(msgs.HomeModuleWeek())
	body.Children(func() {
		ui.Box(c).Absolute().Left(g.colX(0)).Top(-4).Width(g.col).Height(weekRowY(len(lanes)-1, rowH) + rowH + 8).
			Radius(coverR).Background(weekToday(t)).IgnoreInput(true)
		for i, d := range days {
			head := ui.Row(c).Absolute().Left(g.colX(i)).Top(0).Width(g.col).Height(weekHeadH).Padding(0, weekCellPad).Gap(6).
				AlignItems(ui.Baseline).IgnoreInput(true)
			head.Children(func() {
				name := ui.Text(c, homeWeekDayName(msgs, d.Date, i)).FontSize(fontSmall).FontWeight(500).SingleLine().Shrink(0)
				if g.col >= weekDateCol {
					name.FontSize(fontBody)
				}
				if i == 0 {
					name.Bold()
				}
				if dayHas(lanes, i) == 0 {
					name.TextColor(weekFaint(t))
				}
				if g.col >= weekDateCol {
					ui.Text(c, homeDateShort(msgs, d.Date)).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().MinWidth(0)
				}
			})
		}
		for i, l := range lanes {
			row := ui.Box(c.Key("lane:" + l.ID)).Absolute().Left(0).Top(weekRowY(i, rowH)).Width(w).Height(rowH)
			if m.moving && wk.backLane == l.ID {
				// 飞回的封面是用姿势挪的，画的先后还按树：不提上来会被下面几行的叠放封面盖住
				row.ZIndex(1)
			}
			row.Children(func() {
				ui.Column(c).Absolute().Left(0).Top(0).Width(weekLabelW).Height(rowH).Justify(ui.Center).Gap(2).Children(func() {
					ui.Text(c, homeLaneName(msgs, l)).FontSize(fontBody).FontWeight(600).SingleLine()
					ui.Text(c, homeLaneTotal(msgs, l)).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
				})
				for day := range home.WeekDays {
					if a.weekCell(c, p, l, day, days[day], g, rowH, isOpen && open.ID == l.ID && openDay == day) {
						pressed = true
					}
				}
			})
		}
		if !isOpen {
			return
		}
		idx := 0
		for i, l := range lanes {
			if l.ID == open.ID {
				idx = i
			}
		}
		entries := open.Days[openDay]
		stacked := map[int]bool{}
		for _, e := range entries[:min(weekStack, len(entries))] {
			stacked[e.Manga] = true
		}
		a.weekPop(c, p, weekPopup{
			title: msgs.HomeWeekPopupTitle(homeWeekDayName(msgs, days[openDay].Date, openDay), homeLaneName(msgs, open)),
			meta:  homeUpdatesMeta(msgs, open.Days[openDay]), slot: "week:" + open.ID + "-" + strconv.Itoa(openDay),
			lane: open.ID, kind: open.Kind, entries: entries, owner: "week",
			anchor: ui.Rect{X: g.colX(openDay), Y: weekRowY(idx, rowH), W: g.col, H: rowH},
			flip:   true, motion: m,
			match: func(id int) any {
				if !stacked[id] {
					return nil
				}
				return weekCoverMatch{open.ID, openDay, id}
			},
		}, body, w, pressed)
	})
}

// weekCell 返回这一帧有没有按在格子上：按在格子上由格子自己切换浮层，不算点在浮层外面。
func (a *app) weekCell(c *ui.Context, p *homePage, l home.Lane, day int, d home.Day, g weekGeom, rowH float32, open bool) bool {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	entries := l.Days[day]
	if len(entries) == 0 {
		return false
	}
	first := a.weekManga(p, entries[0].Manga).title
	title := first
	if len(entries) > 1 {
		title = msgs.HomeWorksAndMore(first, len(entries))
	}
	sub := homeCellSub(msgs, l, day)
	state := msgs.HomeShowAll()
	if open {
		state = msgs.HomeExpanded()
	}
	unread := l.Kind == home.Reads
	for _, e := range entries {
		unread = unread || !e.Done()
	}
	ink := t.TextMuted
	if unread {
		ink = t.Text
	}
	b := ui.ButtonBase(c.Key("cell:" + l.ID + ":" + strconv.Itoa(day))).
		Label(msgs.HomeWeekCellLabel(homeWeekDayName(msgs, d.Date, day), homeLaneName(msgs, l), title, sub, state)).
		Expanded(open).Absolute().Left(g.colX(day)).Top(0).Width(g.col).Height(rowH).Radius(coverR)
	switch {
	case open:
		b.Background(weekSelected(t))
	case b.Hovered():
		b.Background(weekHover)
	}
	fan := b.Animate(weekFanKey{}, boolF(b.Hovered() || b.Focused()), 220*time.Millisecond)
	wide := g.tier == weekWide
	top := (rowH - weekFanH - weekCountH - 4) / 2
	if wide {
		top = (rowH - weekFanH + 2) / 2
	}
	b.Children(func() {
		ui.Box(c).Absolute().Left(weekCellPad).Top(top).Size(weekFanW, weekFanH).IgnoreInput(true).Children(func() {
			a.weekStack(c, p, l, day, entries, fan, open, b.Hovered())
		})
		if wide {
			ui.Column(c).Absolute().Left(weekTextX).Right(weekCellPad).Top(0).Bottom(0).Justify(ui.Center).Gap(2).MinWidth(0).
				IgnoreInput(true).Children(func() {
				ui.Text(c, title).FontSize(fontBody).FontWeight(600).SingleLine()
				ui.Text(c, sub).FontSize(fontSmall).TextColor(ink).FontFeatures("tnum").SingleLine()
			})
			return
		}
		count := msgs.HomeChapters(l.Chapters(day))
		if l.Kind == home.Reads {
			count = msgs.HomeWorks(len(entries))
		}
		ui.Text(c, count).Absolute().Left(weekCellPad).Top(top + weekFanH + 4).FontSize(fontSmall).FontWeight(600).TextColor(ink).
			FontFeatures("tnum").SingleLine().IgnoreInput(true)
	})
	b.OnClick(func() {
		if open {
			p.week.closeTray()
		} else {
			p.week.setTray(weekCell{l.ID, day})
		}
	})
	return b.PressedInside()
}

type weekFanKey struct{}

func boolF(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

// CPU 上画 21 格 × 3 张模糊投影每帧多十毫秒左右，改以旋转角度区分层次；
// 展开时封面飞入浮层，原位待浮层首帧排好后再隐藏（避免空一帧）。
func (a *app) weekStack(c *ui.Context, p *homePage, l home.Lane, day int, entries []home.Entry, fan float32, open, hover bool) {
	t := c.Theme()
	w := &p.week
	mo := w.motion(c)
	reduce := c.Preferences().ReduceMotion
	for k := min(weekStack, len(entries)) - 1; k >= 0; k-- {
		e := entries[k]
		key := weekCoverMatch{l.ID, day, e.Manga}
		if _, flown := w.tileAt[key]; open && (reduce || flown) {
			continue
		}
		m := a.weekManga(p, e.Manga)
		x := float32(k) * lerp(8, 12, fan)
		deg := float32(k) * lerp(3, 6, fan)
		// 旋转的圆角裁剪在 D3D11 上会逐帧生成 CPU 遮罩，普通封面的圆角直接画在图片上。
		// 展开时只剩角标，封面回来不能把角标上一帧的位置当成自己的。
		cover := ui.Box(c.Key(key)).Absolute().Left(x).Top(float32(k)).Size(weekCoverW, weekCoverH).Radius(miniR).
			Background(t.Surface).TransformOrigin(0.5, 0.5)
		if deg != 0 {
			cover.Rotate(deg)
		}
		weekStackCover(c, w, cover, key, deg, mo)
		blurred := !hover && a.nsfwBlurred(m)
		if blurred {
			// 隐私模糊会放大图片，仍需裁剪以免溢出。
			cover.Clip()
		}
		cover.Children(func() {
			if img := a.cover(m); img != nil {
				art := ui.Image(c, img).Fill().Fit(ui.Cover)
				if blurred {
					blurNSFWImage(art)
				} else {
					art.Radius(miniR)
				}
			}
			if l.Kind == home.Updates && e.Done() {
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(miniR).Background(readVeil(t))
			}
		})
	}
	if len(entries) > weekStack {
		ui.Row(c.Key("overflow")).Absolute().Top(-7).Left(weekCoverW).Height(16).Padding(0, 5).Radius(8).AlignItems(ui.Center).Background(t.Text).
			ZIndex(1).Children(func() {
			ui.Text(c, "+"+strconv.Itoa(len(entries)-weekStack)).FontSize(fontSmall).Bold().FontFeatures("tnum").
				TextColor(t.Background).SingleLine()
		})
	}
}

// 按天档：上面 7 段选一天，下面每行横排封面；点行弹同一个浮层。
func (a *app) weekByDay(c *ui.Context, p *homePage, lanes []home.Lane, w float32) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	wk := &p.week
	days := home.Days(a.now)
	wk.day = min(max(wk.day, 0), home.WeekDays-1)
	if wk.tray.lane != "" && wk.tray.day != wk.day {
		wk.closeTray()
	}
	open, _, isOpen := wk.openCell(lanes)
	rh := weekDayRowH(len(lanes))
	fit := weekDayFit(w)
	pressed := false
	body := ui.Box(c.Key("weekBody")).Height(weekBodyH).Label(msgs.HomeModuleWeek())
	body.Children(func() {
		seg := ui.SegmentedBase(c, &wk.day, home.WeekDays)
		seg.Track.Absolute().Left(0).Top(0).Width(w).Height(weekTabsH).Padding(4).Gap(2).Radius(14).Background(weekSoft(t)).
			Label(msgs.HomeChooseDay()).Children(func() {
			for i, d := range days {
				n := dayHas(lanes, i)
				name := homeWeekDayName(msgs, d.Date, i)
				date := homeDateShort(msgs, d.Date)
				label := msgs.HomeWeekDayEmpty(name, date)
				if n > 0 {
					label = msgs.HomeWeekDayItems(name, date, n)
				}
				on := i == wk.day
				s := seg.Segment(i).Grow(1).Basis(0).MinWidth(0).Column().Justify(ui.Center).AlignItems(ui.Center).Gap(1).Radius(10).Label(label)
				switch {
				case on && t.Dark:
					s.Background(ui.RGBA(255, 255, 255, 0.18))
				case on:
					s.Background(ui.Hex("#ffffff")).Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.12))
				case s.Hovered():
					s.Background(weekHover)
				}
				s.Children(func() {
					nameText := ui.Text(c, name).FontSize(fontSmall).FontWeight(500).SingleLine()
					dateText := ui.Text(c, date).FontSize(fontSmall).TextColor(weekFaint(t)).FontFeatures("tnum").SingleLine()
					switch {
					case on:
						nameText.Bold()
						dateText.TextColor(t.TextMuted)
					case n == 0:
						nameText.TextColor(weekFaint(t))
					}
				})
			}
		})
		for i, l := range lanes {
			entries := l.Days[wk.day]
			y := float32(weekDayTop) + float32(i)*(rh+weekDayGap)
			if len(entries) == 0 {
				ui.Column(c.Key("day:" + l.ID)).Absolute().Left(0).Top(y).Width(weekLabelW).Height(rh).Justify(ui.Center).Gap(2).Children(func() {
					ui.Text(c, homeLaneName(msgs, l)).FontSize(fontBody).FontWeight(600).SingleLine()
					ui.Text(c, msgs.HomeTodayEmpty()).FontSize(fontSmall).TextColor(weekFaint(t)).SingleLine()
				})
				continue
			}
			on := isOpen && open.ID == l.ID
			state := msgs.HomeShowAll()
			if on {
				state = msgs.HomeExpanded()
			}
			sub := msgs.HomeChapters(l.Chapters(wk.day))
			if l.Kind == home.Reads {
				sub = msgs.HomeWeekCellReads(len(entries))
			}
			b := ui.ButtonBase(c.Key("day:" + l.ID)).
				Label(msgs.HomeWeekDayRowLabel(homeWeekDayName(msgs, days[wk.day].Date, wk.day), homeLaneName(msgs, l), len(entries), sub, state)).
				Expanded(on).Absolute().Left(0).Top(y).Width(w).Height(rh).Row().Gap(weekDayGap).Justify(ui.Start).AlignItems(ui.Center).Radius(coverR)
			switch {
			case on:
				b.Background(weekSelected(t))
			case b.Hovered():
				b.Background(weekHover)
			}
			shown := entries
			if len(entries) > fit {
				shown = entries[:fit-1]
			}
			hover := b.Hovered()
			b.Children(func() {
				ui.Column(c).Width(weekLabelW).Shrink(0).Justify(ui.Center).Gap(2).Children(func() {
					ui.Text(c, homeLaneName(msgs, l)).FontSize(fontBody).FontWeight(600).SingleLine()
					ui.Text(c, sub).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
				})
				ui.Row(c).Gap(weekColGap).AlignItems(ui.Center).IgnoreInput(true).Children(func() {
					for _, e := range shown {
						m := a.weekManga(p, e.Manga)
						ui.Box(c).Size(weekDayW, weekDayH).Shrink(0).Radius(miniR).Clip().Background(t.Surface).Children(func() {
							if img := a.cover(m); img != nil {
								a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, hover)
							}
							if l.Kind == home.Updates && e.Done() {
								ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(readVeil(t))
							}
						})
					}
					if len(shown) < len(entries) {
						ui.Box(c).Size(weekDayW, weekDayH).Shrink(0).Radius(miniR).Center().Background(weekSoft(t)).Children(func() {
							ui.Text(c, "+"+strconv.Itoa(len(entries)-len(shown))).FontSize(fontSmall).Bold().FontFeatures("tnum").SingleLine()
						})
					}
				})
			})
			b.OnClick(func() {
				if on {
					wk.closeTray()
				} else {
					wk.setTray(weekCell{l.ID, wk.day})
				}
			})
			if b.PressedInside() {
				pressed = true
			}
		}
		if !isOpen {
			return
		}
		idx := 0
		for i, l := range lanes {
			if l.ID == open.ID {
				idx = i
			}
		}
		a.weekPop(c, p, weekPopup{
			title: msgs.HomeWeekPopupTitle(homeWeekDayName(msgs, days[wk.day].Date, wk.day), homeLaneName(msgs, open)),
			meta:  homeUpdatesMeta(msgs, open.Days[wk.day]), slot: "weekd:" + open.ID + "-" + strconv.Itoa(wk.day),
			lane: open.ID, kind: open.Kind, entries: open.Days[wk.day], owner: "week",
			anchor: ui.Rect{X: weekLabelW + weekDayGap, Y: weekDayTop + float32(idx)*(rh+weekDayGap), W: 3 * weekLabelW, H: rh},
			motion: wk.motion(c),
		}, body, w, pressed)
	})
}

var weekGo = map[string]struct {
	do func(a *app)
}{
	home.LaneFavorite: {(*app).openFavorites},
	home.LaneUpdates:  {func(a *app) { a.section = sectionUpdate }},
	home.LaneRecent:   {func(a *app) { a.section = sectionHistory }},
}

// 浮层：玻璃，贴在 anchor（所在模块正文里的格子）下方或上方，夹在卡片左右边以内，可以伸出卡片压在别的卡片上。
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
// anchorY 是 anchor 在窗口里的上边，view 是首页滚动区在窗口里的可见范围。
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
	flip                           bool    // 封面从叠放飞进来（weekmotion.go）；否则普通弹出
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
		key = "tray:" + d.slot // 区分不同格子，切换时旧浮层淡出、新浮层与封面各自飞入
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
		// 浮层压在别的卡片上，点外面就收；右键菜单开着时那一下是给菜单的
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
		// 玻璃单独淡入且不缩放（缩放玻璃会每帧重采样背景），避免连带淡入飞行中的封面
		tray.Border(1, ui.Transparent) // 占位 1 DIP 边框，保持与非分层时一致的排版尺寸
		tray.Transition(ui.ElementTransition{Colors: true, Exit: &ui.Motion{}, ExitDuration: weekTrayExit, ExitEase: flightEase})
		glass = func() {
			// 压在流式兄弟之下，避免绝对定位盖住内容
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
