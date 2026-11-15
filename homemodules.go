package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

// 首页模块区：宽窗口两列、窄窗口一列，模块各自定好半宽或整宽，半宽的自动补空位，只靠留白不加框。
const (
	homeColMin = 420 // 一列最窄：两列放不下就排成一列
	homeColGap = 48
	homeRowGap = 56
	homeTiles  = 3 // 半宽模块一排几张封面
)

// homeModule 是模块表里的一项。block 算出这一块这次画什么，w 是这一块的宽；
// 没有内容时 ok 为假，整块不出现。顺序和藏起来的由 config.Home 定（home.Normalize）。
type homeModule struct {
	id, title string
	span      home.Span
	off       bool // 默认藏起：在「编辑首页」里加回才出现
	block     func(a *app, p *homePage, w float32) (b homeBlock, ok bool)
}

// homeBlock 是一个模块这一帧的内容：标题右边的副文和按钮，标题下面的内容。
type homeBlock struct {
	meta   string
	action func(c *ui.Context)
	body   func(c *ui.Context)
}

// homeModules 的顺序就是默认顺序。
var homeModules = []homeModule{
	{id: "week", title: "这一周", span: home.Full, block: (*app).weekBlock},
	// 月历和这一周共用一份更新；默认藏起，免得首页一上来就是两大块整宽的
	{id: "month", title: "本月更新", span: home.Full, off: true, block: (*app).monthBlock},
	{id: "stats", title: "阅读统计", span: home.Half, block: (*app).statsBlock},
	{id: "stale", title: "好久没看", span: home.Half, block: (*app).staleBlock},
	{id: "later", title: "稍后再看", span: home.Full, block: (*app).laterBlock},
	{id: "random", title: "随机推荐", span: home.Half, block: (*app).randomBlock},
	{id: "downloads", title: "下载", span: home.Half, block: (*app).downloadsBlock},
}

func homeModuleIDs() []string {
	ids := make([]string, len(homeModules))
	for i, m := range homeModules {
		ids[i] = m.id
	}
	return ids
}

// homeDefaults 是默认布局：模块表的顺序，藏起默认藏起的。
func homeDefaults() home.Layout {
	l := home.Layout{Order: homeModuleIDs()}
	for _, m := range homeModules {
		if m.off {
			l.Hidden = append(l.Hidden, m.id)
		}
	}
	return l
}

func homeModuleByID(id string) homeModule {
	return homeModules[slices.IndexFunc(homeModules, func(m homeModule) bool { return m.id == id })]
}

// homeRow 是模块区的一行：一个整宽的，或者一两个半宽的。
type homeRow struct {
	key    string
	mods   []homeModule
	blocks []homeBlock
}

// homeRows 按配置的顺序算出这一帧要显示的模块，排成一行行。w 是模块区的宽。
func (a *app) homeRows(p *homePage, w float32, cols int) []homeRow {
	l := a.homeLayout()
	half := w
	if cols == 2 {
		half = (w - homeColGap) / 2
	}
	blocks := map[string]homeBlock{}
	var ids []string
	for _, id := range l.Order {
		if slices.Contains(l.Hidden, id) {
			continue
		}
		m := homeModuleByID(id)
		mw := w
		if m.span == home.Half {
			mw = half
		}
		b, ok := m.block(a, p, mw)
		if !ok && p.editing {
			// 编辑时没内容的也露出来：不然下载这种多半空着的没法挪、没法藏，有了任务才冒出来
			b, ok = homeBlock{body: homeEmptyBody}, true
		}
		if ok {
			blocks[id] = b
			ids = append(ids, id)
		}
	}
	span := func(id string) home.Span { return homeModuleByID(id).span }
	var rows []homeRow
	for _, r := range home.Pack(ids, span, cols) {
		row := homeRow{key: strings.Join(r, "+")}
		for _, id := range r {
			row.mods = append(row.mods, homeModuleByID(id))
			row.blocks = append(row.blocks, blocks[id])
		}
		rows = append(rows, row)
	}
	return rows
}

func (a *app) homeRowView(c *ui.Context, p *homePage, r homeRow, cols int) {
	row := ui.Row(c).Gap(homeColGap).Padding(homeRowGap, shelfRight, 0, pageLeft).AlignItems(ui.Start)
	if p.editing {
		// 同一行两块的淡底一样高
		row.AlignItems(ui.Stretch)
	}
	row.Children(func() {
		for i, m := range r.mods {
			a.homeModuleView(c, p, m, r.blocks[i])
		}
		// 两列时单独一个半宽的占左边一半，右边空着
		if cols == 2 && len(r.mods) == 1 && r.mods[0].span == home.Half {
			ui.Box(c).Grow(1).Basis(0)
		}
	})
}

func (a *app) homeModuleView(c *ui.Context, p *homePage, m homeModule, b homeBlock) {
	ui.Column(c.Key(m.id)).Grow(1).Basis(0).MinWidth(0).Gap(18).Children(func() {
		homeEditFill(c, p.editing)
		var right func()
		if b.action != nil || p.editing {
			right = func() {
				if b.action != nil {
					b.action(c)
				}
				if p.editing {
					a.homeEditButtons(c, m)
				}
			}
		}
		sectionHead(c, m.title, b.meta, right).MinHeight(ctrlH)
		b.body(c)
	})
}

// homeAllButton 是模块标题右边的「全部 ›」玻璃按钮。
func homeAllButton(c *ui.Context, key, label string, onClick func()) {
	glassButton(ui.ButtonBase(c.Key(key)).Label(label).Height(ctrlH).Padding(0, 10, 0, 14).Gap(6).Radius(ctrlR), c.Theme(), false).
		Children(func() {
			ui.Text(c, "全部").FontSize(fontBody).SingleLine()
			ui.Icon(c, iconChevron).Size(14, 14)
		}).OnClick(onClick)
}

// homeTile 是模块里的一张封面：3:4、圆角同书库，书名、一行小字；点了进详情，封面从这一格飞进去、返回时飞回来。
type homeTile struct {
	m   *manga
	sub string
	// 这一周的格子：书名小一号；读完了蒙一层底色、书名变灰，几话的角标，阅读的进度条
	week  bool
	done  bool
	badge string
	bar   bool
	pct   int
	// 这一周托盘里的：match 是从叠放飞来的那几张的身份（其余为 nil），没有的第 order 格从小一点淡入，字晚一点淡入
	match  any
	wk     *homeWeek // 飞的两头记在这里
	motion weekMotion
	order  int
}

// homeTiles 排一排 cols 张封面，不够的空着，格子和排满时一样宽。
func (a *app) homeTileRow(c *ui.Context, module string, tiles []homeTile, cols int) {
	ui.Row(c).Gap(tileGapX).AlignItems(ui.Start).Children(func() {
		for i := range cols {
			if i >= len(tiles) {
				ui.Box(c).Grow(1).Basis(0)
				continue
			}
			a.homeTileView(c, module+":"+strconv.Itoa(tiles[i].m.id), tiles[i])
		}
	})
}

func (a *app) homeTileView(c *ui.Context, slot string, x homeTile) {
	t := c.Theme()
	m := x.m
	// 读屏标签放在能聚焦的这一格上，封面还没下载完也有
	label := m.title
	if x.week {
		label += "，" + x.sub
		if x.done {
			label += "，已读"
		}
	}
	tile := ui.Column(c.Key(slot)).Label(label).Gap(8).Grow(1).Basis(0).MinWidth(0).Focusable()
	hover := tile.Hovered()
	var from ui.Rect
	open := func() { a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: from, r: coverR}) }
	menuOn := a.rowMenu(tile, slot, m.title+" 的操作", func() []menuItem { return a.homeTileMenu(m, open) })
	tile.Children(func() {
		cover := ui.Box(c).AspectRatio(3.0 / 4).Radius(coverR).Clip().Background(t.Surface).Children(func() {
			if img := a.cover(m); img != nil {
				a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, hover || menuOn || tile.FocusWithin())
			}
			homeTileMarks(c, x)
		})
		if hover || menuOn {
			cover.Transform(ui.Translation(0, -3)).Shadow(0, 10, 24, 0, ui.RGBA(0, 0, 0, 0.25))
		}
		weekTileCover(c, cover, x)
		from = cover.Bounds()
		a.flyingTo(m, false, slot, cover)
		text := ui.Column(c).Gap(2).MinWidth(0)
		enterPose(c, text, x.motion, ui.Pose{Fade: 1}, weekTextFade)
		text.Children(func() {
			name := ui.Text(c, m.title).FontSize(fontTitle).FontWeight(600).SingleLine()
			if x.week {
				name.FontSize(fontBody)
			}
			if x.done {
				name.FontWeight(500).TextColor(t.TextMuted)
			}
			if x.sub != "" {
				ui.Text(c, x.sub).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
			}
		})
	})
	tile.OnClick(open)
}

// homeTileMarks 是这一周封面上叠的：读完了的底色、左上角几话、底下读到哪。
func homeTileMarks(c *ui.Context, x homeTile) {
	t := c.Theme()
	if x.done {
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(readVeil(t))
	}
	if x.badge != "" {
		ui.Row(c).Absolute().Top(7).Left(7).Height(20).Padding(0, 7).Radius(10).AlignItems(ui.Center).Background(t.Text).Children(func() {
			ui.Text(c, x.badge).FontSize(fontSmall).Bold().FontFeatures("tnum").TextColor(t.Background).SingleLine()
		})
	}
	if x.bar {
		ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).Height(4).Background(ui.RGBA(0, 0, 0, 0.3)).Children(func() {
			ui.Box(c).Grow(float32(x.pct)).Basis(0).Background(ui.RGB(255, 255, 255))
			ui.Box(c).Grow(float32(100 - x.pct)).Basis(0)
		})
	}
}

// homeTileMenu 是首页封面的右键菜单：打开详情，再加稍后再看、NSFW 两个开关（标记读到了才有）。
func (a *app) homeTileMenu(m *manga, open func()) []menuItem {
	items := []menuItem{{label: "打开详情", do: open}}
	if more := append(a.laterMenuItem(m.id), withoutIcons(a.nsfwMenuItem(m))...); len(more) > 0 {
		items = append(append(items, menuItem{separator: true}), more...)
	}
	return items
}

// homeWorks 是书库里能推荐的：搁置了的不想看，不推。
func (a *app) homeWorks(pick func(*manga) bool) []*manga {
	var out []*manga
	for _, m := range a.mangas {
		if !m.shelved && pick(m) {
			out = append(out, m)
		}
	}
	return out
}

func (a *app) homeWork(p *homePage, m *manga) home.Work {
	return home.Work{Unread: m.unread, LastReadAt: m.read, EverRead: m.everRead,
		Visible: home.Visible(m.read, hiddenAt(m.readHides, p.user))}
}

// staleBlock：读到一半、两周多没打开的，最近读过的在前；页头正在轮的几部不再重复。
func (a *app) staleBlock(p *homePage, _ float32) (homeBlock, bool) {
	now := a.now.Unix()
	shown := map[int]bool{}
	for _, r := range p.reads {
		shown[r.Manga] = true
	}
	works := a.homeWorks(func(m *manga) bool { return !shown[m.id] && home.Stale(a.homeWork(p, m), now) })
	if len(works) == 0 {
		return homeBlock{}, false
	}
	slices.SortStableFunc(works, func(x, y *manga) int { return cmp.Compare(y.read, x.read) })
	tiles := make([]homeTile, 0, homeTiles)
	for _, m := range works[:min(homeTiles, len(works))] {
		tiles = append(tiles, homeTile{m: m, sub: joinDot(m.readName, home.Elapsed(now-m.read)+"没看")})
	}
	return homeBlock{
		meta: "读到一半、" + strconv.Itoa(home.StaleDays) + " 天没打开",
		body: func(c *ui.Context) { a.homeTileRow(c, "stale", tiles, homeTiles) },
	}, true
}

// laterBlock：稍后再看，最近加入的在前，排满一排；「全部」去书库的稍后再看标签。
func (a *app) laterBlock(_ *homePage, w float32) (homeBlock, bool) {
	items := a.laterItems()
	if len(items) == 0 {
		return homeBlock{}, false
	}
	times := a.markTimes(marks.Later)
	items = slices.Clone(items)
	slices.SortStableFunc(items, func(x, y *manga) int { return cmp.Compare(times[y.id], times[x.id]) })
	cols := tileCols(w)
	now := a.now.Unix()
	tiles := make([]homeTile, 0, cols)
	for _, m := range items[:min(cols, len(items))] {
		tiles = append(tiles, homeTile{m: m, sub: home.Ago(times[m.id], now) + "加的"})
	}
	return homeBlock{
		meta: strconv.Itoa(len(items)) + " 部",
		action: func(c *ui.Context) {
			homeAllButton(c, "laterAll", "稍后再看的全部", func() {
				// 侧栏切走不关详情：不收掉的话书库那栏还显示着它，看不到稍后再看（同 openFavorites）
				a.section, a.detail, a.picking, a.shelf.category = sectionLib, nil, false, laterCategory
				a.shelfList.ScrollTo(0, ui.Start)
			})
		},
		body: func(c *ui.Context) { a.homeTileRow(c, "later", tiles, cols) },
	}, true
}

// randomBlock：书库里一话都没读过的，随机挑三部；「换一批」换的时候打头那部一定换（home.PickBatch）。
func (a *app) randomBlock(p *homePage, _ float32) (homeBlock, bool) {
	works := a.homeWorks(func(m *manga) bool { return home.NotStarted(a.homeWork(p, m)) })
	if len(works) == 0 {
		return homeBlock{}, false
	}
	picked := home.PickBatch(works, homeTiles, p.seed+":random", p.batch, func(m *manga) int { return m.id })
	tiles := make([]homeTile, len(picked))
	for i, m := range picked {
		sub := m.sourceName
		if sub == "" {
			sub = "共 " + strconv.Itoa(m.total) + " 话"
		}
		tiles[i] = homeTile{m: m, sub: sub}
	}
	b := homeBlock{
		meta: "书库里还没开始读的",
		body: func(c *ui.Context) { a.homeTileRow(c, "random", tiles, homeTiles) },
	}
	if len(works) > homeTiles {
		b.action = func(c *ui.Context) {
			glassButton(ui.ButtonBase(c.Key("shuffle")).Label("随机推荐换一批").Height(ctrlH).Padding(0, 14, 0, 12).Gap(6).Radius(ctrlR), c.Theme(), false).
				Children(func() {
					ui.Icon(c, iconShuffle).Size(15, 15)
					ui.Text(c, "换一批").FontSize(fontBody).SingleLine()
				}).OnClick(func() { p.batch++ })
		}
	}
	return b, true
}

var iconShuffle = lucide(`<path d="m18 14 4 4-4 4"/><path d="m18 2 4 4-4 4"/><path d="M2 18h1.973a4 4 0 0 0 3.3-1.7l5.454-8.6a4 4 0 0 1 3.3-1.7H22"/><path d="M2 6h1.972a4 4 0 0 1 3.6 2.2"/><path d="M22 18h-6.041a4 4 0 0 1-3.3-1.8l-.359-.45"/>`)
