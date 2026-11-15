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

// 首页「这一周」（照网页版 WeekSection）：宽窗口是 7 天 × 三行的格子，每格叠最多三张封面，
// 点一格在那一行下面弹出玻璃托盘；窄窗口按天切换。规则在 internal/home/week.go。
const (
	weekLabelW  = 112 // 行名那一栏
	weekColGap  = 6
	weekCellH   = 140
	weekStackH  = 78
	weekCoverW  = 48
	weekCoverH  = 64
	weekStack   = 3 // 一格最多叠几张
	weekTrayX   = weekLabelW + weekColGap
	weekTileMin = 112 // 托盘里一格最窄
)

// weekPage 是这一周的更新一页取几话；整周要取齐，测试里调小测翻页。
var weekPage = 1000

// homeWeek 是这一周和本月更新两个模块的数据和界面状态。更新取齐了才换上，取的途中、取坏了都留着上一份。
// 两个模块共用一份更新：本月更新露过以后从月历第一格起取，这一周从里面挑这 7 天的，不再单独取一遍。
type homeWeek struct {
	ups       []home.Update
	start     int64 // ups 是从哪天零点起取的
	want      int64 // 正在取或最近一次要取的起点；看了月视图、起点变早了就重取
	asOf      int64 // 要取的时候这一周从哪天起；换了一天和它对不上就整个首页重取
	seq       int   // 每取一次加一，起点变了以后之前在路上的作废
	loaded    bool
	loading   bool
	err       string
	monthSeen bool // 本月更新露过：之后都连月历一起取

	reads      []home.WeekRead // 最近阅读里这一周的，来自继续阅读那份 RecentReads
	readsFull  bool            // RecentReads 取满了，更早几天的阅读可能没取到
	oldestRead int64

	works map[int]weekWork // 作品 id → 书名、封面，书库里还没有的（或不在书库的）用它

	rev      int // ups、reads 换了就加一，lanes 跟着重算
	lanes    []home.Lane
	lanesKey weekLanesKey

	tray weekCell // 展开的那一格，lane 为空是没展开
	day  int      // 窄窗口选的哪一天
	// 托盘每换一次（点开、换一格、收起）moves 加一；构建时看到它变了，就从那一帧起算动效的时间（weekmotion.go）
	moves, movesSeen int
	movedAt          time.Time
	// 封面飞的两头（weekmotion.go）：叠放的每张上一帧排在哪；这次展开托盘里飞来的那几张排在哪（排过了叠放那张才藏）；
	// 刚收起时托盘里那几张在哪，叠放的从那里飞回
	stackAt  map[weekCoverMatch]stackFrom
	tileAt   map[weekCoverMatch]ui.Rect
	backFrom map[weekCoverMatch]ui.Rect
	backLane string // 刚收起的托盘是哪一行的：飞回的封面要压过下面几行

	month     home.Month
	monthKey  weekLanesKey
	monthTray time.Time // 月历里展开的那天（MonthDay.Date），零值是没展开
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
}

func (w *homeWeek) work(id int, title, cover, source string) {
	if w.works == nil {
		w.works = map[int]weekWork{}
	}
	w.works[id] = weekWork{title, cover, source}
}

// loadWeek 从这一周第一天（看过月视图就从月历第一格）零点起按抓取时间倒序一页页取齐（网页版 useWeekUpdates）。
// gen 同继续阅读那份，进度、历史一变（homeStale）两边一起作废。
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

// fillWeekReads 从继续阅读那份最近阅读里挑出这一周读过的（历史里删掉的不要）。
func (p *homePage) fillWeekReads(r *api.RecentReadsResponse, reads []home.Read) {
	w := &p.week
	w.reads = w.reads[:0]
	nodes := r.Chapters.Nodes
	w.readsFull, w.oldestRead = len(nodes) >= recentReadsLimit, 0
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

// recentReadsLimit 是 RecentReads 一次取几话（home-operations.graphql 里的 first）。
const recentReadsLimit = 150

// weekLanes 是这一周的三行；数据、日子、特别关心标记都没变时用上次排好的。
func (a *app) weekLanes(p *homePage) []home.Lane {
	w := &p.week
	key := weekLanesKey{w.rev, a.marks.rev, home.WeekStart(a.now)}
	if key != w.lanesKey {
		fav := a.markTimes(marks.Favorite)
		w.lanes = home.Week(w.ups, func(id int) bool { _, ok := fav[id]; return ok }, w.reads, a.now)
		w.lanesKey = key
	}
	return w.lanes
}

// openCell 是展开着的那一格；数据刷新后那一格空了、整行没了，就当收起。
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
			if p.wide {
				weekFit(c, wk.motion(c), func() { a.weekGrid(c, p, lanes, w) })
			} else {
				a.weekTabs(c, p, lanes, w)
			}
		},
	}, true
}

// weekError：取坏了。有上一份时留着它显示，但得说出来。retry 是按钮上的字，两个模块各说各的。
func (a *app) weekError(c *ui.Context, p *homePage, retry string) {
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, p.week.err).FontSize(fontSmall).TextColor(c.Theme().Danger).SingleLine().MinWidth(0).Shrink(1)
		if softButton(c, retry).Clicked() {
			a.homeStale()
		}
	})
}

// 这一周的几种底色（同设计稿）：今天那一列、展开着的那一格、没有记录的那天的字。
func weekToday(t *ui.Theme) ui.Color    { return weekInk(t, 0.06, 0.04) }
func weekSelected(t *ui.Theme) ui.Color { return weekInk(t, 0.16, 0.09) }
func weekFaint(t *ui.Theme) ui.Color    { return weekInk(t, 0.34, 0.34) }

// weekInk 是深色模式下的白、浅色模式下的黑，透明度分别取 inDark、inLight。
func weekInk(t *ui.Theme, inDark, inLight float32) ui.Color {
	if t.Dark {
		return ui.RGBA(255, 255, 255, inDark)
	}
	return ui.RGBA(0, 0, 0, inLight)
}

// readVeil 是读完了的封面上蒙的一层底色。
func readVeil(t *ui.Theme) ui.Color {
	k := t.Background
	k.A = 140 // 0.55
	return k
}

// weekRow 是格子的一行：行名一栏，后面 7 天等宽。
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
	// 每一行下面一格网格，装着下面几行和这一行的托盘（同设计稿，托盘盖在下面几行上）：后画的托盘在上面、先接住指针；
	// 这一格的高取两者大的那个，托盘伸出最后一行时把下面的模块推开，不压上去。
	// 网格一直都在，换哪一格展开下面几行都不换父元素：收起的托盘要在原地留一份拷贝淡出，下面几行的封面也不会被当成新出现的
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

// weekStack 叠最多三张迷你封面：第一张在最上面，后两张往右错开、转一点；悬停时散开（网页版 wk-k）。
// 设计稿每张带投影，CPU 上画 21 格 × 3 张的模糊投影每帧多十毫秒左右，不画；转开的角度已经分得出层次。
// 展开时这几张飞进了托盘，原位不留；托盘里那张排好之前（头一帧）先留着，免得空一帧。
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

// weekGo 是托盘里「去哪儿」那颗按钮：特别关心去书库的特别关心标签，更新去更新页，最近阅读去历史。
var weekGo = map[string]struct {
	label string
	do    func(a *app)
}{
	home.LaneFavorite: {"去书库的特别关心", (*app).openFavorites},
	home.LaneUpdates:  {"去更新页", func(a *app) { a.section = sectionUpdate }},
	home.LaneRecent:   {"去历史", func(a *app) { a.section = sectionHistory }},
}

// dayTray 是展开一天的玻璃托盘里放的：标题、副文、封面格的槽位前缀、去哪儿（按 lane 找 weekGo），和那天的作品。
// week 是这一周的托盘：照网页版的动效进出（weekmotion.go），match 给出从叠放飞来的那几张的身份（其余的给 nil）；
// 月历的托盘仍是一般的弹出。
type dayTray struct {
	title, meta, slot, lane string
	kind                    home.LaneKind
	entries                 []home.Entry
	week                    bool
	motion                  weekMotion
	match                   func(manga int) any
}

// dayTray 画一格展开的玻璃托盘：标题、副文、去哪儿和收起，下面这一格的全部封面。周、月共用。
// 放在下面几行所在的那一格网格里，盖在它们上面。w 是这一周模块的宽，left 是托盘左边让出的宽。
func (a *app) dayTray(c *ui.Context, p *homePage, d dayTray, w, left float32) {
	t := c.Theme()
	key := "tray"
	if d.week {
		key = "tray:" + d.slot // 换一格是另一只托盘：旧的淡出、新的进来，各自的封面各飞各的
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
		// 玻璃单独一层淡入，不带着里面的东西：飞来的封面一路都是实的，标题、其余格子各按各的晚一点淡入。
		// 只淡不缩放：玻璃跟着缩放要重新采样背后。收起时整只留一份不占位置的拷贝淡出，下面的内容同时往上收
		tray.Border(1, ui.Transparent) // 占住玻璃那 1 DIP 的边，排版和不分层时一样
		tray.Transition(ui.ElementTransition{Colors: true, Exit: &ui.Motion{}, ExitDuration: weekTrayExit, ExitEase: flightEase})
		glass = func() {
			// 绝对定位的默认画在流里的兄弟之上，压到 -1 才在内容底下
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
		// first 是这一段第一格在整只托盘里排第几，错开淡入接着上一段数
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

// weekTiles 把一格里的几部换成封面格：更新的标几话、读完了蒙一层；阅读的画进度条。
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

// weekTileGrid 把封面格排成 cols 列，不够一排的空着，格子和排满时一样宽。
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

// weekTabs 是窄窗口的这一周：一排按天切换，下面是那天每一行的封面。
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
			// 窄窗口没有托盘，一排放不下的往下接着排，不然多出来的看不到
			tiles := a.weekTiles(p, l.Kind, entries)
			a.weekTileGrid(c, "weekd:"+l.ID+"-"+strconv.Itoa(wk.day), tiles, cols, tileGapX, tileGapY)
		})
	}
	if !any {
		ui.Text(c, "这一天没有更新，也没有阅读记录").FontSize(fontBody).TextColor(t.TextMuted)
	}
}
