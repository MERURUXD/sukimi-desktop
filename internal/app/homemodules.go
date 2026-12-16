package app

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
	action func()
	body   func()
	// sig 非空时卡片里面只在它变了时重建（切换动画要求元素常驻），须涵盖建视图时读到的一切数据
	sig string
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
	hov := ui.NewSignal(false)
	b := glassButton(ui.ButtonBase().Key(key).Label(label).Style(s.Height(ctrlH), s.Padding(0, 10, 0, 14), s.Gap(6), s.Radius(ctrlR)), c.Theme(), false)
	b.OnHover(hov.Set)
	b.Children(func() {
		glassText(m.CommonAll()).Style(s.FontSize(fontBody), s.SingleLine(true))
		glassGlyph(iconChevron, 14, iconAnimOpts{Hovered: hov.Get})
	}).OnClick(act(onClick))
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
				tile.Style(
					s.Enter(s.Y(8), s.Opacity(0)),
					s.Exit(s.Y(8), s.Opacity(0)),
					ui.Animate(&ui.Transition{Animation: an, Colors: true, Opacity: true, Pose: true, AfterExits: true}),
				)
			}
		}
	})
}

func (a *app) homeCoverTile(slot string, x homeTile, w float32) ui.Element {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	m := x.m
	hov := ui.NewSignal(false)
	// 标签挂在可聚焦的外层容器上，封面未下载完成时也能正常读屏
	tile := ui.Column().Key(slot).Label(m.title).Style(s.Gap(8), s.Width(w), s.NoShrink(true)).Focusable()
	tile.OnHover(hov.Set)
	var cover ui.Element
	var sh func() coverShadow
	open := act(func() {
		var cur coverShadow
		if sh != nil {
			cur = sh()
		}
		a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: cover.Bounds(), r: coverR, sh: cur})
	})
	a.rowMenu(tile, slot, msgs.HomeModuleActions(m.title), func() []menuItem { return a.homeTileMenu(m, open) })
	menuOpen := a.rowMenuOpen(slot)
	active := func() bool { return hov.Get() || menuOpen() || tile.FocusWithin() }
	lifted := func() bool { return hov.Get() || menuOpen() }
	tile.Children(func() {
		cover = ui.Box().Style(s.Width(w), s.Height(w*4/3), s.Radius(coverR), s.Overflow(s.Clip), s.Background(s.Palette.Surface))
		cover.Children(func() {
			a.coverArtLive(cover, m, active, "")
		})
		sh = liftCover(cover, lifted)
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
	hov := ui.NewSignal(false)
	tile := ui.Column().Key(slot).Label(label).Style(s.Gap(8), s.Grow(1), s.Basis(0), s.MinWidth(0)).Focusable()
	tile.OnHover(hov.Set)
	var cover ui.Element
	var sh func() coverShadow
	open := act(func() {
		var cur coverShadow
		if sh != nil {
			cur = sh()
		}
		a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: cover.Bounds(), r: coverR, sh: cur})
	})
	a.rowMenu(tile, slot, msgs.HomeModuleActions(m.title), func() []menuItem { return a.homeTileMenu(m, open) })
	menuOpen := a.rowMenuOpen(slot)
	active := func() bool { return hov.Get() || menuOpen() || tile.FocusWithin() }
	lifted := func() bool { return hov.Get() || menuOpen() }
	tile.Children(func() {
		cover = ui.Box().Style(s.AspectRatio(3.0/4), s.Radius(coverR), s.Overflow(s.Clip), s.Background(s.Palette.Surface))
		cover.Children(func() {
			a.coverArtLive(cover, m, active, "")
			homeTileMarks(x)
		})
		sh = liftCover(cover, lifted)
		a.flyingTo(m, false, slot, cover, sh)
		ui.Column().Style(s.Gap(2), s.MinWidth(0)).Children(func() {
			ui.Text(m.title).Style(s.FontSize(fontBody), s.FontWeight(600), s.SingleLine(true))
			ui.Text(x.sub).Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
	})
	tile.OnClick(open)
}

func homeTileMarks(x homeTile) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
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
			ui.Box().Style(s.Grow(float32(x.pct)), s.Basis(0), s.Background(s.RGB(255, 255, 255)))
			ui.Box().Style(s.Grow(float32(100-x.pct)), s.Basis(0))
		})
	}
}

// 排除已搁置作品和要隐藏的 NSFW 作品。
func (a *app) homeWorks(pick func(*manga, home.Work) bool) []*manga {
	if a.homeHidePending() {
		return nil
	}
	return a.libraryWorks(a.cfg.nsfwHide() && !a.nsfwRevealed, pick)
}

// libraryWorks 是书库里没搁置、hide 时不算敏感作品、pick 选中的作品，多来源作品只算一次。
// 多来源作品按整部判断：阅读时间看最近读过的已收藏成员（同书库作品卡的数），
// 有没有未读、读没读过看全部已收藏成员，不让没读过或读得早的来源单独入选，
// 也不因代表的来源读完了或没有章节，就让别的来源还有未读的作品落选。
// 返回的是代表成员：最近读过的，都没读过时取还有未读章节的。
func (a *app) libraryWorks(hide bool, pick func(*manga, home.Work) bool) []*manga {
	var out []*manga
	var works []home.Work
	at := make(map[workMarkRef]int)
	// 搁置的来源不入选、不算未读，但读过它的作品已经开始读了，最近在它上面读过也不算好久没看
	type shelvedProgress struct {
		ever bool
		last int64
	}
	shelved := make(map[workMarkRef]shelvedProgress)
	for _, m := range a.mangas {
		if m.shelved {
			ref := a.homeWorkRef(m.id)
			p := shelved[ref]
			p.ever = p.ever || m.everRead || m.read > 0
			p.last = max(p.last, m.read)
			shelved[ref] = p
			continue
		}
		if hide && a.isNSFW(m) {
			continue
		}
		ref := a.homeWorkRef(m.id)
		i, ok := at[ref]
		if !ok {
			at[ref] = len(out)
			out = append(out, m)
			works = append(works, homeWork(m))
			continue
		}
		w := works[i]
		if workRepBetter(m, out[i]) {
			out[i], works[i] = m, homeWork(m)
		}
		works[i].Unread = max(works[i].Unread, w.Unread, m.unread)
		works[i].EverRead = works[i].EverRead || w.EverRead || m.everRead
	}
	for ref, i := range at {
		p := shelved[ref]
		works[i].EverRead = works[i].EverRead || p.ever
		works[i].LastReadAt = max(works[i].LastReadAt, p.last)
	}
	picked := out[:0]
	for i, m := range out {
		if pick(m, works[i]) {
			picked = append(picked, m)
		}
	}
	return picked
}

// homeWorkRef 是首页把条目归到的作品：先看个人分组，服务端没有个人分组（Shiki 接口级别 6–7 有书库作品卡、
// 没有作品标记）时看书库的作品卡，与统计的 statsWorkGroup 一致。
func (a *app) homeWorkRef(id int) workMarkRef {
	if ref := a.personalRef(id); ref.workID != 0 {
		return ref
	}
	if card := a.shelfWorks[id]; card != nil && card.work != nil && card.work.ID != 0 {
		return workMarkRef{workID: card.work.ID}
	}
	return workMarkRef{mangaID: id}
}

// workRepBetter 判断 m 是否比 r 更适合代表同一部作品：读得更近的优先，
// 读的时间相同时读过的优先，再相同时有未读章节的优先。
func workRepBetter(m, r *manga) bool {
	if m.read != r.read {
		return m.read > r.read
	}
	if m.everRead != r.everRead {
		return m.everRead
	}
	return m.unread > 0 && r.unread <= 0
}

func homeWork(m *manga) home.Work {
	return home.Work{Unread: m.unread, LastReadAt: m.read, EverRead: m.everRead,
		Visible: home.Visible(m.read, m.readHiddenAt)}
}

// 排除继续阅读和也在读里已有的作品，避免重复。
func (a *app) staleBlock(p *homePage, w float32) (homeBlock, bool) {
	n := homeTileCount(w)
	tiles := a.staleTiles(p, n)
	if len(tiles) == 0 {
		return homeBlock{}, false
	}
	msgs := a.messages()
	return homeBlock{
		meta: msgs.HomeHalfwayStale(home.StaleDays),
		body: func() { a.homeTileRow("stale", tiles, n, w, 0) },
	}, true
}

func (a *app) staleTiles(p *homePage, n int) []homeTile {
	now := a.now.Unix()
	msgs := a.messages()
	shown := map[workMarkRef]bool{}
	for _, r := range p.reads {
		shown[a.homeWorkRef(r.Manga)] = true
	}
	// 最近读的可能是已搁置的来源，卡片仍打开未搁置的代表成员。
	last := make(map[*manga]int64)
	works := a.homeWorks(func(m *manga, w home.Work) bool {
		if shown[a.homeWorkRef(m.id)] || !home.Stale(w, now) {
			return false
		}
		last[m] = w.LastReadAt
		return true
	})
	slices.SortStableFunc(works, func(x, y *manga) int { return cmp.Compare(last[y], last[x]) })
	var tiles []homeTile
	for _, m := range works[:min(n, len(works))] {
		tiles = append(tiles, homeTile{m: m, sub: joinDot(m.readName, msgs.HomeNotOpenedFor(homeElapsed(msgs, now-last[m])))})
	}
	return tiles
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
	works := a.homeWorks(func(_ *manga, w home.Work) bool { return home.NotStarted(w) })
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
			hov := ui.NewSignal(false)
			btn := glassButton(ui.ButtonBase().Key("shuffle").Label(msgs.HomeRandomNewBatch()).Style(s.Height(ctrlH), s.Padding(0, 14, 0, 12), s.Gap(6), s.Radius(ctrlR)), c.Theme(), false)
			btn.OnHover(hov.Set)
			btn.Children(func() {
				glassGlyph(iconShuffle, 15, iconAnimOpts{Hovered: hov.Get})
				glassText(msgs.HomeRandomNewBatchShort()).Style(s.FontSize(fontBody), s.SingleLine(true))
			}).OnClick(act(func() { p.batch++ }))
		}
	}
	return b, true
}
