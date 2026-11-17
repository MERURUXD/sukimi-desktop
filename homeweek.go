package main

import (
	"errors"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

const (
	weekLabelW  = 112
	weekColGap  = 6
	weekCellH   = 140
	weekStackH  = 78
	weekCoverW  = 48
	weekCoverH  = 64
	weekStack   = 3
	weekTrayX   = weekLabelW + weekColGap
	weekTileMin = 112
	weekGridMin = 500 - 2*homeCardPad // 卡宽不到 500 时按天切
)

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

	month     home.Month
	monthKey  weekLanesKey
	monthTray time.Time
}

func (w *homeWeek) trayOpen() bool { return w.tray.lane != "" || !w.monthTray.IsZero() }

func (w *homeWeek) closeTray() { w.setTray(weekCell{}); w.monthTray = time.Time{} }

func (w *homeWeek) setTray(cell weekCell) {
	if cell != w.tray {
		w.backFrom, w.tileAt, w.backLane = w.tileAt, nil, w.tray.lane
		w.tray = cell
		w.moves++
	}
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
				w.err = "更新载入失败：" + err.Error()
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

var errWeekIncomplete = errors.New("这一周的更新没取全，请重试")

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

func (a *app) weekBlock(p *homePage, w float32) (homeBlock, bool) {
	wk := &p.week
	if !wk.loaded {
		if wk.err == "" {
			return homeBlock{}, false
		}
		return homeBlock{body: func(c *ui.Context) { a.weekError(c, p, "重试这一周") }}, true
	}
	lanes := a.weekLanes(p)
	if len(lanes) == 0 {
		// 取坏了照样露出报错和重试，不然分不清是没东西还是没取到
		return homeBlock{body: func(c *ui.Context) {
			if wk.err != "" {
				a.weekError(c, p, "重试这一周")
				return
			}
			ui.Text(c, "这七天没有新章节，也没有阅读记录").FontSize(fontBody).TextColor(c.Theme().TextMuted).Margin(18, 0, 0, 0)
		}}, true
	}
	partial := home.Partial([]int64{wk.oldestRead}, wk.readsFull, a.now)
	return homeBlock{
		meta: home.Summary(lanes, partial),
		body: func(c *ui.Context) {
			if wk.err != "" {
				a.weekError(c, p, "重试这一周")
			}
			if w >= weekGridMin {
				weekFit(c, wk.motion(c), func() { a.weekGrid(c, p, lanes, w) })
			} else {
				a.weekTabs(c, p, lanes, w)
			}
		},
	}, true
}

func (a *app) weekError(c *ui.Context, p *homePage, retry string) {
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, p.week.err).FontSize(fontSmall).TextColor(c.Theme().Danger).SingleLine().MinWidth(0).Shrink(1)
		if softButton(c, retry).Clicked() {
			a.homeStale()
		}
	})
}

func weekToday(t *ui.Theme) ui.Color    { return weekInk(t, 0.06, 0.04) }
func weekSelected(t *ui.Theme) ui.Color { return weekInk(t, 0.16, 0.09) }
func weekFaint(t *ui.Theme) ui.Color    { return weekInk(t, 0.34, 0.34) }

func weekInk(t *ui.Theme, inDark, inLight float32) ui.Color {
	if t.Dark {
		return ui.RGBA(255, 255, 255, inDark)
	}
	return ui.RGBA(0, 0, 0, inLight)
}

func readVeil(t *ui.Theme) ui.Color {
	k := t.Background
	k.A = 140
	return k
}

func weekRow(c *ui.Context, label func(), day func(i int)) ui.Element {
	return ui.Row(c).Gap(weekColGap).AlignItems(ui.Stretch).Children(func() {
		ui.Column(c).Width(weekLabelW).Shrink(0).Padding(0, 8, 0, 0).Gap(4).Justify(ui.Center).Children(label)
		for i := range home.WeekDays {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { day(i) })
		}
	})
}

func (a *app) weekGrid(c *ui.Context, p *homePage, lanes []home.Lane, w float32) {
	t := c.Theme()
	days := home.Days(a.now)
	open, openDay, isOpen := p.week.openCell(lanes)
	m := p.week.motion(c)
	lane := func(l home.Lane) {
		col := ui.Column(c.Key("lane:"+l.ID)).Margin(0, 0, weekColGap, 0)
		if m.moving && p.week.backLane == l.ID {
			// 飞回的封面是用姿势挪的，画的先后还按树：不提上来会被下面几行（画在后面）的叠放封面盖住
			col.ZIndex(1)
		}
		col.Children(func() {
			weekRow(c, func() {
				ui.Text(c, l.Name).FontSize(fontTitle).Bold().SingleLine()
				ui.Text(c, l.Total()).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
			}, func(i int) { a.weekCell(c, p, l, i, days[i], isOpen && open.ID == l.ID && openDay == i) })
		})
	}
	// 托盘与后续行置于同一 Grid 单元格以覆盖后续行，并在末行展开时撑开下方模块；
	// 网格结构固定保持不变，防止切换展开格时后续行变更父节点而丢失 Exit 拷贝或重播进场
	var from func(i int)
	from = func(i int) {
		if i == len(lanes) {
			return
		}
		l := lanes[i]
		lane(l)
		ui.Grid(c.Key("under:" + l.ID)).Columns(1).Children(func() {
			ui.Column(c).RowStart(1).ColumnStart(1).Children(func() { from(i + 1) })
			if !isOpen || open.ID != l.ID {
				return
			}
			entries := open.Days[openDay]
			stacked := map[int]bool{}
			for _, e := range entries[:min(weekStack, len(entries))] {
				stacked[e.Manga] = true
			}
			a.dayTray(c, p, dayTray{
				title: days[openDay].Name + " · " + open.Name, meta: open.TrayMeta(openDay), slot: "week:" + open.ID + "-" + strconv.Itoa(openDay),
				lane: open.ID, kind: open.Kind, entries: entries,
				week: true, motion: m,
				match: func(id int) any {
					if !stacked[id] {
						return nil
					}
					return weekCoverMatch{open.ID, openDay, id}
				},
			}, w, weekTrayX)
		})
	}
	ui.Column(c).Label("这一周").Children(func() {
		weekRow(c, func() {}, func(i int) {
			ui.Row(c).Gap(6).Padding(0, 10, 10, 10).AlignItems(ui.Baseline).Children(func() {
				name := ui.Text(c, days[i].Name).FontSize(fontBody).FontWeight(500).SingleLine().Shrink(0)
				if i == 0 {
					name.Bold()
				}
				ui.Text(c, days[i].Date).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().MinWidth(0)
			})
		})
		from(0)
	})
}

func (a *app) weekCell(c *ui.Context, p *homePage, l home.Lane, day int, d home.Day, open bool) {
	t := c.Theme()
	entries := l.Days[day]
	slot := ui.Column(c).MinHeight(weekCellH).Radius(coverR)
	if day == 0 && len(entries) > 0 {
		slot.Background(weekToday(t))
	}
	if len(entries) == 0 {
		return
	}
	first := a.weekManga(p, entries[0].Manga).title
	title := first
	if len(entries) > 1 {
		title = first + " 等 " + strconv.Itoa(len(entries)) + " 部"
	}
	sub := l.CellSub(day)
	state := "点开看全部"
	if open {
		state = "已展开"
	}
	slot.Children(func() {
		b := ui.ButtonBase(c.Key("cell:"+l.ID+":"+strconv.Itoa(day))).Label(d.Name+" "+l.Name+"："+title+"，"+sub+"。"+state).
			Expanded(open).Column().Grow(1).Padding(14, 10, 10, 10).Gap(8).Radius(coverR).AlignItems(ui.Start)
		switch {
		case open:
			b.Background(weekSelected(t))
		case b.Hovered():
			b.Background(ui.RGBA(128, 128, 128, 0.12))
		}
		fan := b.Animate(weekFanKey{}, boolF(b.Hovered() || b.Focused()), 220*time.Millisecond)
		b.Children(func() {
			ui.Box(c).Height(weekStackH).AlignSelf(ui.Stretch).IgnoreInput(true).Children(func() {
				a.weekStack(c, p, l, day, entries, fan, open, b.Hovered())
			})
			ui.Column(c).Gap(2).AlignSelf(ui.Stretch).MinWidth(0).Children(func() {
				ui.Text(c, title).FontSize(fontBody).FontWeight(600).SingleLine()
				ui.Text(c, sub).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
			})
		})
		b.OnClick(func() {
			if open {
				p.week.setTray(weekCell{})
			} else {
				p.week.setTray(weekCell{l.ID, day})
			}
		})
	})
}

type weekFanKey struct{}

func boolF(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

// CPU 上画 21 格 × 3 张模糊投影每帧多十毫秒左右，改以旋转角度区分层次；
// 展开时封面飞入托盘，原位待托盘首帧排好后再隐藏（避免空一帧）。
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
		x := float32(k) * lerp(14, 24, fan)
		deg := float32(k) * lerp(3, 7, fan)
		// 旋转的圆角裁剪在 D3D11 上会逐帧生成 CPU 遮罩，普通封面的圆角直接画在图片上。
		// 展开时只剩角标，封面回来不能把角标上一帧的位置当成自己的。
		cover := ui.Box(c.Key(key)).Absolute().Left(x).Top(float32(k)*3).Size(weekCoverW, weekCoverH).Radius(miniR).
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
		ui.Row(c.Key("overflow")).Absolute().Top(-8).Left(68).Height(18).Padding(0, 7).Radius(9).AlignItems(ui.Center).Background(t.Text).
			Children(func() {
				ui.Text(c, "+"+strconv.Itoa(len(entries)-weekStack)).FontSize(fontSmall).Bold().FontFeatures("tnum").
					TextColor(t.Background).SingleLine()
			})
	}
}

var weekGo = map[string]struct {
	label string
	do    func(a *app)
}{
	home.LaneFavorite: {"去书库的特别关心", (*app).openFavorites},
	home.LaneUpdates:  {"去更新页", func(a *app) { a.section = sectionUpdate }},
	home.LaneRecent:   {"去历史", func(a *app) { a.section = sectionHistory }},
}

// week 非空时走 weekmotion.go 的进出场动效，月历托盘则使用普通 popIn 弹出。
type dayTray struct {
	title, meta, slot, lane string
	kind                    home.LaneKind
	entries                 []home.Entry
	week                    bool
	motion                  weekMotion
	match                   func(manga int) any
}

func (a *app) dayTray(c *ui.Context, p *homePage, d dayTray, w, left float32) {
	t := c.Theme()
	key := "tray"
	if d.week {
		key = "tray:" + d.slot // 区分不同格子，切换时旧托盘淡出、新托盘与封面各自飞入
	}
	tray := ui.Column(c.Key(key)).RowStart(1).ColumnStart(1).AlignSelf(ui.Start).Margin(0, 0, weekColGap, left).
		Padding(20, 22, 24, 22).Radius(sheetR).Label(d.title)
	head := func(e ui.Element) {}
	glass := func() {}
	switch {
	case !d.week:
		navGlass(tray)
		popIn(c, tray.TransformOrigin(0.5, 0), 0.98, -8, ui.ElementTransition{})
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
		bar := ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(0, 0, 18, 0)
		head(bar)
		bar.Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c, d.title).FontSize(fontTitle).Bold().SingleLine()
				ui.Text(c, d.meta).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
			})
			g := weekGo[d.lane]
			weekIconButton(c, g.label, g.label, iconArrowUpRight).OnClick(func() { g.do(a) })
			weekIconButton(c, "收起", "收起（Esc）", iconClose).OnClick(p.week.closeTray)
		})
		inner := w - left - 44 - 2
		cols := max(1, int((inner+16)/(weekTileMin+16)))
		open, done := d.entries, []home.Entry(nil)
		if d.kind == home.Updates {
			open, done = home.SplitDone(d.entries)
		}
		group := func(name string, entries []home.Entry, top float32, first int) {
			ui.Column(c).Margin(top, 0, 0, 0).Children(func() {
				if name != "" {
					head(ui.Text(c, name).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted).Margin(0, 0, 12, 0).SingleLine())
				}
				tiles := a.weekTiles(p, d.kind, entries)
				if d.week {
					for i := range tiles {
						x := &tiles[i]
						x.motion, x.order = d.motion, first+i
						if d.match != nil {
							x.match, x.wk = d.match(x.m.id), &p.week
						}
					}
				}
				a.weekTileGrid(c, d.slot, tiles, cols, 16, 20)
			})
		}
		if len(open) > 0 && len(done) > 0 {
			group("没读完 · "+strconv.Itoa(len(open))+" 部", open, 0, 0)
			group("读完了 · "+strconv.Itoa(len(done))+" 部", done, 26, len(open))
		} else {
			group("", d.entries, 0, 0)
		}
	})
}

func weekIconButton(c *ui.Context, label, tip string, icon *ui.SVG) ui.Element {
	b := ui.ButtonBase(c.Key(label)).Label(label).Tooltip(tip).Size(ctrlH, ctrlH).Radius(ctrlR).Center().Shrink(0).
		Children(func() { ui.Icon(c, icon).Size(16, 16) })
	if b.Hovered() {
		b.Background(ui.RGBA(128, 128, 128, 0.2))
	}
	return b
}

var iconArrowUpRight = lucide(`<path d="M7 17 17 7"/><path d="M7 7h10v10"/>`)

func (a *app) weekTiles(p *homePage, kind home.LaneKind, entries []home.Entry) []homeTile {
	tiles := make([]homeTile, len(entries))
	for i, e := range entries {
		x := homeTile{m: a.weekManga(p, e.Manga), week: true}
		switch {
		case kind == home.Reads && e.Pct >= 100:
			x.sub, x.bar, x.pct = e.Chapter+" · 读完了", true, 100
		case kind == home.Reads && e.Pct >= 0:
			x.sub, x.bar, x.pct = e.Chapter+" · 读到 "+strconv.Itoa(e.Pct)+"%", true, e.Pct
		case kind == home.Reads:
			x.sub = e.Chapter
		case e.Chapters > 1:
			x.sub, x.badge, x.done = strconv.Itoa(e.Chapters)+" 话", "+"+strconv.Itoa(e.Chapters), e.Done()
			if e.Unread > 0 && e.Unread < e.Chapters {
				x.sub += " · " + strconv.Itoa(e.Unread) + " 话没读"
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

func (a *app) weekTabs(c *ui.Context, p *homePage, lanes []home.Lane, w float32) {
	t := c.Theme()
	wk := &p.week
	days := home.Days(a.now)
	wk.day = min(max(wk.day, 0), home.WeekDays-1)
	seg := ui.SegmentedBase(c, &wk.day, home.WeekDays)
	seg.Track.AlignSelf(ui.Start).Padding(4).Gap(2).Radius(18).Background(fillColor(t)).Label("选哪一天").Children(func() {
		for i, d := range days {
			n := 0
			for _, l := range lanes {
				n += len(l.Days[i])
			}
			label := d.Name + "（" + d.Date + "），没有"
			if n > 0 {
				label = d.Name + "（" + d.Date + "），" + strconv.Itoa(n) + " 项"
			}
			on := i == wk.day
			s := seg.Segment(i).Height(28).Padding(0, 10).Radius(14).Label(label)
			switch {
			case on && t.Dark:
				s.Background(ui.RGBA(255, 255, 255, 0.18))
			case on:
				s.Background(ui.Hex("#ffffff")).Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.12))
			case s.Hovered():
				s.Background(ui.RGBA(128, 128, 128, 0.12))
			}
			s.Children(func() {
				name := ui.Text(c, d.Name).FontSize(fontBody).SingleLine()
				switch {
				case on:
					name.FontWeight(600)
				case n == 0:
					name.TextColor(weekFaint(t))
				}
			})
		}
	})
	cols := tileCols(w)
	any := false
	for _, l := range lanes {
		entries := l.Days[wk.day]
		if len(entries) == 0 {
			continue
		}
		any = true
		ui.Column(c.Key("day:"+l.ID)).Margin(22-18, 0, 0, 0).Gap(12).Children(func() {
			ui.Row(c).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, l.Name).FontSize(fontTitle).Bold().SingleLine()
				ui.Spacer(c)
				ui.Text(c, l.CellSub(wk.day)).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
			})
			tiles := a.weekTiles(p, l.Kind, entries)
			a.weekTileGrid(c, "weekd:"+l.ID+"-"+strconv.Itoa(wk.day), tiles, cols, tileGapX, tileGapY)
		})
	}
	if !any {
		ui.Text(c, "这一天没有更新，也没有阅读记录").FontSize(fontBody).TextColor(t.TextMuted)
	}
}
