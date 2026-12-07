package main

import (
	"math"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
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
	unported("homemodules.go:homeAllButton")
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
	unported("homemodules.go:app.homeTileRow")
}

func (a *app) homeCoverTile(slot string, x homeTile, w float32) ui.Element {
	panic(unported("homemodules.go:app.homeCoverTile"))
}

func (a *app) homeTileView(slot string, x homeTile) {
	unported("homemodules.go:app.homeTileView")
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
	panic(unported("homemodules.go:app.staleBlock"))
}

func (a *app) laterBlock(_ *homePage, w float32) (homeBlock, bool) {
	panic(unported("homemodules.go:app.laterBlock"))
}

func (a *app) randomBlock(p *homePage, w float32) (homeBlock, bool) {
	panic(unported("homemodules.go:app.randomBlock"))
}
