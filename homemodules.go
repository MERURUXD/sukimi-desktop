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
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 卡片的实底色；继续阅读铺模糊封面（bare），不用这个底。
func homeCardColor(t *ui.Theme) s.Color {
	if t.Dark {
		return s.Hex("#212121")
	}
	return s.Hex("#fafafa")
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

func homeAllButton(key, label string, onClick func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	b := glassButton(ui.ButtonBase().Key(key).Label(label).Style(s.Height(ctrlH), s.Padding(0, 10, 0, 14), s.Gap(6), s.Radius(ctrlR)), c.Theme(), false)
	b.Children(func() {
		ui.Text(m.CommonAll()).Style(s.FontSize(fontBody), s.SingleLine(true))
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		animIcon(iconChevron, 14, iconAnimOpts{Hovered: b.Hovered()})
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
func (a *app) homeTileRow(module string, tiles []homeTile, n int, w float32, batch int) {
	c := ui.Current()
	tw := homeTileWidth(w, n)
	swap := module == "random" && !c.Preferences().ReduceMotion
	ui.Row().Style(s.Gap(homeTileGap), s.Align(s.Start)).Children(func() {
		for i, x := range tiles {
			slot := module + ":" + strconv.Itoa(x.m.id)
			if module == "random" {
				slot = module + "#" + strconv.Itoa(batch) + ":" + strconv.Itoa(x.m.id)
			}
			tile := a.homeCoverTile(slot, x, tw)
			if swap {
				an := homeSwapAnim
				an.Delay = time.Duration(i) * 30 * time.Millisecond
				// TODO(mygo 1.0): ui.Motion is gone: an element enters and exits with the attributes s.Enter(…) and s.Exit(…), animated by ui.Animate(…) (see docs/ui/migration.md#animation)
				away := &ui.Motion{Y: 8}
				// Colors 只为把位置和尺寸排除在外：改窗口宽时封面直接到位，不带错开延迟
				// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
				// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
				tile.Transition(ui.ElementTransition{Animation: &an, Enter: away, Exit: away, AfterExits: true, Colors: true})
			}
		}
	})
}

func (a *app) homeCoverTile(slot string, x homeTile, w float32) ui.Element {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	m := x.m
	// 标签挂在可聚焦的外层容器上，封面未下载完成时也能正常读屏
	tile := ui.Column().Key(slot).Label(m.title).Style(s.Gap(8), s.Width(w), s.NoShrink(true)).Focusable()
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	hover := tile.Hovered()
	var from ui.Rect
	var sh coverShadow
	open := func() { a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: from, r: coverR, sh: sh}) }
	menuOn := a.rowMenu(tile, slot, msgs.HomeModuleActions(m.title), func() []menuItem { return a.homeTileMenu(m, open) })
	tile.Children(func() {
		cover := ui.Box().Style(s.AspectRatio(3.0/4), s.Radius(coverR), s.Overflow(s.Clip), s.Background(s.Palette.Surface))
		cover.Children(func() {
			a.coverArt(cover, m, hover || menuOn || tile.FocusWithin())
		})
		sh = liftCover(cover, hover || menuOn)
		from = cover.Bounds()
		a.flyingTo(m, false, slot, cover, sh)
		ui.Column().Style(s.Gap(2), s.MinWidth(0)).Children(func() {
			ui.Text(m.title).Style(s.FontSize(fontBody), s.FontWeight(600), s.SingleLine(true))
			ui.Text(x.sub).Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
	})
	tile.OnClick(open)
	return tile
}

func (a *app) homeTileView(slot string, x homeTile) {
	c := ui.Current()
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
	tile := ui.Column().Key(slot).Label(label).Style(s.Gap(8), s.Grow(1), s.Basis(0), s.MinWidth(0)).Focusable()
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	hover := tile.Hovered()
	var from ui.Rect
	var sh coverShadow
	open := func() { a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: from, r: coverR, sh: sh}) }
	menuOn := a.rowMenu(tile, slot, msgs.HomeModuleActions(m.title), func() []menuItem { return a.homeTileMenu(m, open) })
	tile.Children(func() {
		cover := ui.Box().Style(s.AspectRatio(3.0/4), s.Radius(coverR), s.Overflow(s.Clip), s.Background(s.Palette.Surface))
		cover.Children(func() {
			a.coverArt(cover, m, hover || menuOn || tile.FocusWithin())
			homeTileMarks(x)
		})
		sh = liftCover(cover, hover || menuOn)
		weekTileCover(cover, x)
		from = cover.Bounds()
		a.flyingTo(m, false, slot, cover, sh)
		text := ui.Column().Style(s.Gap(2), s.MinWidth(0))
		// TODO(mygo 1.0): style.Transform has no Fade: fade with s.Opacity(1 - fade) (Fade 1 was left out)
		enterPose(text, x.motion, s.Transform{}, weekTextFade)
		text.Children(func() {
			name := ui.Text(m.title).Style(s.FontSize(fontTitle), s.FontWeight(600), s.SingleLine(true))
			if x.week {
				// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
				name.FontSize(fontBody)
			}
			if x.done {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
				name.FontWeight(500).TextColor(s.Palette.TextMuted)
			}
			if x.sub != "" {
				ui.Text(x.sub).Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			}
		})
	})
	tile.OnClick(open)
}

func homeTileMarks(x homeTile) {
	c := ui.Current()
	t := c.Theme()
	if x.done {
		ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Background(readVeil(t)))
	}
	if x.badge != "" {
		ui.Row().Style(s.Position(s.Absolute), s.Top(7), s.Left(7), s.Height(20), s.Padding(0, 7), s.Radius(10), s.Align(s.Center), s.Background(s.Palette.Text)).Children(func() {
			ui.Text(x.badge).Style(s.FontSize(fontSmall), s.FontWeight(s.Bold), s.FontFeatures("tnum"), s.TextColor(s.Palette.Background), s.SingleLine(true))
		})
	}
	if x.bar {
		ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(4), s.Background(s.RGBA(0, 0, 0, 0.3))).Children(func() {
			// TODO(mygo 1.0): .Grow(float32(x.pct)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Grow(float32(x.pct)), s.Basis(0), s.Background(s.RGB(255, 255, 255)))
			// TODO(mygo 1.0): .Grow(float32(100 - x.pct)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Grow(float32(100-x.pct)), s.Basis(0))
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
		Visible: home.Visible(m.read, m.readHiddenAt)}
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
		body: func() { a.homeTileRow("stale", tiles, n, w, 0) },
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
		action: func() {
			homeAllButton("laterAll", msgs.HomeLaterAll(), func() {
				// 侧栏切走不关详情：不收掉的话书库那栏还显示着它，看不到稍后再看（同 openFavorites）
				a.section, a.detail, a.picking, a.shelf.category = sectionLib, nil, false, laterCategory
				a.shelfList.ScrollTo(0, s.Start)
			})
		},
		body: func() { a.homeTileRow("later", tiles, n, w, 0) },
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
		body: func() { a.homeTileRow("random", tiles, n, w, batch) },
	}
	if len(works) > n {
		b.action = func() {
			c := ui.Current()
			btn := glassButton(ui.ButtonBase().Key("shuffle").Label(msgs.HomeRandomNewBatch()).Style(s.Height(ctrlH), s.Padding(0, 14, 0, 12), s.Gap(6), s.Radius(ctrlR)), c.Theme(), false)
			btn.Children(func() {
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				animIcon(iconShuffle, 15, iconAnimOpts{Hovered: btn.Hovered()})
				ui.Text(msgs.HomeRandomNewBatchShort()).Style(s.FontSize(fontBody), s.SingleLine(true))
			}).OnClick(func() { p.batch++ })
		}
	}
	return b, true
}
