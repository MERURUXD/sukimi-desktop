package main

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 卡片的实底色；继续阅读铺模糊封面（bare），不用这个底。
func homeCardColor(t *ui.Theme) ui.Color {
	if t.Dark {
		return ui.Hex("#212121")
	}
	return ui.Hex("#fafafa")
}

const (
	homeCardPad  = 20
	homeHeadGap  = 18
	homeTitleGap = 24
)

type homeModule struct {
	id     string
	span   home.Span // 默认宽度，用户可在编辑首页里改
	off    bool
	bare   bool        // 卡片自己画底（继续阅读的模糊封面），不套实底和标题行
	styles []homeStyle // 可选样式，第一项是默认；不止一项时编辑首页里能打开「编辑小组件」面板
	block  func(a *app, p *homePage, w float32) (b homeBlock, ok bool)
}

// homeStyle 的 id 存进布局；默认样式的 id 是 ""，不存。
type homeStyle struct{ id string }

var contStyles = []homeStyle{
	{""},
	{"ticket"},
}

// w 是卡片内容区的实际宽度，各模块按它分档排版。
type homeBlock struct {
	meta   string
	action func(c *ui.Context)
	body   func(c *ui.Context)
}

var homeModules = []homeModule{
	{id: "continue", span: home.Full, bare: true, block: (*app).continueBlock, styles: contStyles},
	{id: "week", span: home.Full, block: (*app).weekBlock},
	// 与 week 共用更新数据，默认隐藏避免首页出现两个整宽大模块
	{id: "month", span: home.Full, off: true, block: (*app).monthBlock},
	{id: "stats", span: home.Half, block: (*app).statsBlock},
	{id: "stale", span: home.Half, block: (*app).staleBlock},
	{id: "later", span: home.Full, block: (*app).laterBlock},
	{id: "random", span: home.Half, block: (*app).randomBlock},
	{id: "downloads", span: home.Half, block: (*app).downloadsBlock},
}

func homeDefaults() home.Default {
	d := home.Default{Span: map[string]home.Span{}}
	for _, m := range homeModules {
		d.Order = append(d.Order, m.id)
		d.Span[m.id] = m.span
		if m.off {
			d.Hidden = append(d.Hidden, m.id)
		}
	}
	return d
}

func homeModuleByID(id string) homeModule {
	return homeModules[slices.IndexFunc(homeModules, func(m homeModule) bool { return m.id == id })]
}

type homeCard struct {
	mod   homeModule
	cell  home.Cell
	block homeBlock
	empty bool // 只在编辑模式里露出来的空模块
}

func (a *app) homeCards(p *homePage, full float32) ([]homeCard, float32) {
	l := a.homeLayout()
	def := homeDefaults()
	span := func(id string) home.Span { return l.SpanOf(def, id) }
	vis := l.Visible()
	var ids []string
	blocks := map[string]homeCard{}
	for _, id := range vis {
		m := homeModuleByID(id)
		inner := full
		if span(id) == home.Half {
			inner = home.HalfW(full)
		}
		if !m.bare {
			inner -= 2 * homeCardPad
		}
		b, ok := m.block(a, p, max(inner, 0))
		card := homeCard{mod: m, block: b}
		if !ok {
			if !p.editing {
				continue
			}
			// 编辑态下空模块仍占位，否则如下载队列等平时为空的模块无法调整顺序或移除
			card.block, card.empty = homeBlock{body: homeEmptyBody(m)}, true
		}
		blocks[id] = card
		ids = append(ids, id)
	}
	cells, h := home.Place(ids, span, full)
	out := make([]homeCard, len(cells))
	for i, cell := range cells {
		k := blocks[cell.ID]
		k.cell = cell
		if k.mod.bare && k.empty {
			k.mod.bare = false
		}
		out[i] = k
	}
	return out, h
}

func homeAllButton(c *ui.Context, key, label string, onClick func()) {
	m := locales.In(c.Locale())
	glassButton(ui.ButtonBase(c.Key(key)).Label(label).Height(ctrlH).Padding(0, 10, 0, 14).Gap(6).Radius(ctrlR), c.Theme(), false).
		Children(func() {
			ui.Text(c, m.CommonAll()).FontSize(fontBody).SingleLine()
			ui.Icon(c, iconChevron).Size(14, 14)
		}).OnClick(onClick)
}

type homeTile struct {
	m     *manga
	sub   string
	week  bool
	done  bool
	badge string
	bar   bool
	pct   int
	// 托盘格动效参数：match 非空表示从叠放飞入，其余按 order 依次进场
	match  any
	wk     *homeWeek
	motion weekMotion
	order  int
}

// 封面行只排一行，封面由行高定：正文 250 减书名和小字两行 46，封面最高 204 × 153。
const (
	homeTileMaxW = 153
	homeTileGap  = 16
)

// 让封面不超过 homeTileMaxW 宽的最少张数；w 是卡片内容区宽。
func homeTileCount(w float32) int {
	return max(1, int(math.Ceil(float64((w+homeTileGap)/(homeTileMaxW+homeTileGap)))))
}

func homeTileWidth(w float32, n int) float32 {
	return (w - homeTileGap*float32(n-1)) / float32(n)
}

var homeSwapAnim = ui.Animation{Duration: 260 * time.Millisecond, Ease: flightEase}

// batch 只有随机推荐用：换批时整排换 key，旧的逐张淡出下沉，等它们走完新的再逐张浮上来。
func (a *app) homeTileRow(c *ui.Context, module string, tiles []homeTile, n int, w float32, batch int) {
	tw := homeTileWidth(w, n)
	swap := module == "random" && !c.Preferences().ReduceMotion
	ui.Row(c).Gap(homeTileGap).AlignItems(ui.Start).Children(func() {
		for i, x := range tiles {
			slot := module + ":" + strconv.Itoa(x.m.id)
			if module == "random" {
				slot = module + "#" + strconv.Itoa(batch) + ":" + strconv.Itoa(x.m.id)
			}
			tile := a.homeCoverTile(c, slot, x, tw)
			if swap {
				an := homeSwapAnim
				an.Delay = time.Duration(i) * 30 * time.Millisecond
				away := &ui.Motion{Y: 8}
				// Colors 只为把位置和尺寸排除在外：改窗口宽时封面直接到位，不带错开延迟
				tile.Transition(ui.ElementTransition{Animation: &an, Enter: away, Exit: away, AfterExits: true, Colors: true})
			}
		}
	})
}

func (a *app) homeCoverTile(c *ui.Context, slot string, x homeTile, w float32) ui.Element {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	m := x.m
	// 标签挂在可聚焦的外层容器上，封面未下载完成时也能正常读屏
	tile := ui.Column(c.Key(slot)).Label(m.title).Gap(8).Width(w).Shrink(0).Focusable()
	hover := tile.Hovered()
	var from ui.Rect
	open := func() { a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: from, r: coverR}) }
	menuOn := a.rowMenu(tile, slot, msgs.HomeModuleActions(m.title), func() []menuItem { return a.homeTileMenu(m, open) })
	tile.Children(func() {
		cover := ui.Box(c).AspectRatio(3.0 / 4).Radius(coverR).Clip().Background(t.Surface).Children(func() {
			if img := a.cover(m); img != nil {
				a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, hover || menuOn || tile.FocusWithin())
			}
		})
		if hover || menuOn {
			cover.Transform(ui.Translation(0, -3)).Shadow(0, 10, 24, 0, ui.RGBA(0, 0, 0, 0.25))
		}
		from = cover.Bounds()
		a.flyingTo(m, false, slot, cover)
		ui.Column(c).Gap(2).MinWidth(0).Children(func() {
			ui.Text(c, m.title).FontSize(fontBody).FontWeight(600).SingleLine()
			ui.Text(c, x.sub).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
	})
	tile.OnClick(open)
	return tile
}

func (a *app) homeTileView(c *ui.Context, slot string, x homeTile) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	m := x.m
	// 标签挂在可聚焦的外层容器上，封面未下载完成时也能正常读屏
	label := m.title
	if x.week {
		label += "，" + x.sub
		if x.done {
			label += "，" + msgs.HomeRead()
		}
	}
	tile := ui.Column(c.Key(slot)).Label(label).Gap(8).Grow(1).Basis(0).MinWidth(0).Focusable()
	hover := tile.Hovered()
	var from ui.Rect
	open := func() { a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: from, r: coverR}) }
	menuOn := a.rowMenu(tile, slot, msgs.HomeModuleActions(m.title), func() []menuItem { return a.homeTileMenu(m, open) })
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

func (a *app) homeTileMenu(m *manga, open func()) []menuItem {
	items := []menuItem{{label: a.messages().HomeOpenDetails(), do: open}}
	if more := append(a.laterMenuItem(m.id), withoutIcons(a.nsfwMenuItem(m))...); len(more) > 0 {
		items = append(append(items, menuItem{separator: true}), more...)
	}
	return items
}

// 排除已搁置作品和要隐藏的 NSFW 作品。
func (a *app) homeWorks(pick func(*manga) bool) []*manga {
	if a.homeHidePending() {
		return nil
	}
	var out []*manga
	hide := a.cfg.nsfwHide() && !a.nsfwRevealed
	for _, m := range a.mangas {
		if !m.shelved && !(hide && a.libNSFW(m)) && pick(m) {
			out = append(out, m)
		}
	}
	return out
}

func (a *app) homeWork(p *homePage, m *manga) home.Work {
	return home.Work{Unread: m.unread, LastReadAt: m.read, EverRead: m.everRead,
		Visible: home.Visible(m.read, hiddenAt(m.readHides, p.user))}
}

// 排除继续阅读和也在读里已有的作品，避免重复。
func (a *app) staleBlock(p *homePage, w float32) (homeBlock, bool) {
	now := a.now.Unix()
	msgs := a.messages()
	shown := map[int]bool{}
	for _, r := range p.reads {
		shown[r.Manga] = true
	}
	works := a.homeWorks(func(m *manga) bool { return !shown[m.id] && home.Stale(a.homeWork(p, m), now) })
	if len(works) == 0 {
		return homeBlock{}, false
	}
	slices.SortStableFunc(works, func(x, y *manga) int { return cmp.Compare(y.read, x.read) })
	n := homeTileCount(w)
	tiles := make([]homeTile, 0, n)
	for _, m := range works[:min(n, len(works))] {
		tiles = append(tiles, homeTile{m: m, sub: joinDot(m.readName, msgs.HomeNotOpenedFor(homeElapsed(msgs, now-m.read)))})
	}
	return homeBlock{
		meta: msgs.HomeHalfwayStale(home.StaleDays),
		body: func(c *ui.Context) { a.homeTileRow(c, "stale", tiles, n, w, 0) },
	}, true
}

func (a *app) laterBlock(_ *homePage, w float32) (homeBlock, bool) {
	msgs := a.messages()
	items := slices.DeleteFunc(slices.Clone(a.laterItems()), a.homeHidden)
	if len(items) == 0 {
		return homeBlock{}, false
	}
	times := a.markTimes(marks.Later)
	slices.SortStableFunc(items, func(x, y *manga) int { return cmp.Compare(times[y.id], times[x.id]) })
	n := homeTileCount(w)
	now := a.now.Unix()
	tiles := make([]homeTile, 0, n)
	for _, m := range items[:min(n, len(items))] {
		tiles = append(tiles, homeTile{m: m, sub: msgs.HomeAddedAt(homeAgo(msgs, times[m.id], now))})
	}
	return homeBlock{
		meta: msgs.HomeWorks(len(items)),
		action: func(c *ui.Context) {
			homeAllButton(c, "laterAll", msgs.HomeLaterAll(), func() {
				// 侧栏切走不关详情：不收掉的话书库那栏还显示着它，看不到稍后再看（同 openFavorites）
				a.section, a.detail, a.picking, a.shelf.category = sectionLib, nil, false, laterCategory
				a.shelfList.ScrollTo(0, ui.Start)
			})
		},
		body: func(c *ui.Context) { a.homeTileRow(c, "later", tiles, n, w, 0) },
	}, true
}

func (a *app) randomBlock(p *homePage, w float32) (homeBlock, bool) {
	msgs := a.messages()
	works := a.homeWorks(func(m *manga) bool { return home.NotStarted(a.homeWork(p, m)) })
	if len(works) == 0 {
		return homeBlock{}, false
	}
	n := homeTileCount(w)
	batch := p.batch
	picked := home.PickBatch(works, n, p.seed+":random", batch, func(m *manga) int { return m.id })
	tiles := make([]homeTile, len(picked))
	for i, m := range picked {
		sub := m.sourceName
		if sub == "" {
			sub = msgs.HomeTotalChapters(m.total)
		}
		tiles[i] = homeTile{m: m, sub: sub}
	}
	b := homeBlock{
		meta: msgs.HomeEmptyRandom(),
		body: func(c *ui.Context) { a.homeTileRow(c, "random", tiles, n, w, batch) },
	}
	if len(works) > n {
		b.action = func(c *ui.Context) {
			glassButton(ui.ButtonBase(c.Key("shuffle")).Label(msgs.HomeRandomNewBatch()).Height(ctrlH).Padding(0, 14, 0, 12).Gap(6).Radius(ctrlR), c.Theme(), false).
				Children(func() {
					ui.Icon(c, iconShuffle).Size(15, 15)
					ui.Text(c, msgs.HomeRandomNewBatchShort()).FontSize(fontBody).SingleLine()
				}).OnClick(func() { p.batch++ })
		}
	}
	return b, true
}

var iconShuffle = lucide(`<path d="m18 14 4 4-4 4"/><path d="m18 2 4 4-4 4"/><path d="M2 18h1.973a4 4 0 0 0 3.3-1.7l5.454-8.6a4 4 0 0 1 3.3-1.7H22"/><path d="M2 6h1.972a4 4 0 0 1 3.6 2.2"/><path d="M22 18h-6.041a4 4 0 0 1-3.3-1.8l-.359-.45"/>`)
