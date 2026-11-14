package main

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// sourcePage 是进了一个图源后的封面网格：热门、最新或图源内搜索，滚到底接着取下一页。
// 取作品会让服务端去图源抓取（出网，慢且可能失败），结果也记进服务端数据库（不进书库），和网页版浏览时一样。
type sourcePage struct {
	src          source
	tab          int
	input        string
	searched     string
	searchActive bool
	filters      sourceFilterState
	filterInputs map[string]*string // 筛选面板里文字条件的输入框，开面板和重置时清掉
	filterMotion popMotion          // 筛选面板从按钮里长出来、缩回去的进度
	requestKey   string

	items   []*manga
	inLib   map[int]bool // 服务端说在书库里的（本机书库没载入的也算）
	page    int          // 已取到第几页，从 1 起
	more    bool
	loading bool
	err     string
	gen     int // 换列表时加一，在路上的旧页作废

	list  ui.ListState
	ctrlY float32
	backY float32 // 标题行上一帧在窗口里的高度，返回按钮按它画
	cols  int
}

// kind 是当前分段对应的列表。
func (p *sourcePage) kind() api.FetchSourceMangaType {
	switch {
	case p.tab == 2:
		return api.FetchSourceMangaTypeSearch
	case p.tab == 1 && p.src.latest:
		return api.FetchSourceMangaTypeLatest
	}
	return api.FetchSourceMangaTypePopular
}

// tabs 是分段的名字：不支持「最新」的图源没有那一段，搜过才有「搜索结果」。
func (p *sourcePage) tabs() []string {
	tabs := []string{"热门"}
	if p.src.latest {
		tabs = append(tabs, "最新")
	}
	if p.searchActive || p.searched != "" || len(p.filters.applied) > 0 {
		for len(tabs) < 2 {
			tabs = append(tabs, "") // 占住第二段的位置，下标和 kind 对得上
		}
		tabs = append(tabs, "搜索结果")
	}
	return tabs
}

// openSource 进图源，kind 是热门或最新。
func (a *app) openSource(s source, kind api.FetchSourceMangaType) {
	p := &sourcePage{src: s}
	if kind == api.FetchSourceMangaTypeLatest && s.latest {
		p.tab = 1
	}
	a.openBrowse().open = p
	a.loadSourcePage(p, true)
}

// searchSource 在图源里搜 q，从全局搜索的「查看全部」或图源页的搜索框来。
func (a *app) searchSource(p *sourcePage, q string) {
	if p == nil {
		return
	}
	q = strings.TrimSpace(q)
	if q == "" && len(p.filters.applied) == 0 && !p.searchActive {
		return
	}
	p.input, p.searched, p.tab = q, q, 2
	p.searchActive = true
	a.loadSourcePage(p, true)
}

// loadSourcePage 取下一页；fresh 为真时从第 1 页重新取（换了分段或搜索词）。
func (a *app) loadSourcePage(p *sourcePage, fresh bool) {
	if p == nil {
		return
	}
	id, kind := p.src.id, p.kind()
	var q *string
	var filters []api.FilterChangeInput
	if kind == api.FetchSourceMangaTypeSearch {
		query := p.searched
		q = &query
		filters = cloneSourceFilterChanges(p.filters.applied)
	}
	keyData, _ := json.Marshal([]any{id, kind, q, filters})
	key := string(keyData)
	fresh = fresh || key != p.requestKey
	if !fresh && (p.loading || p.page > 0 && !p.more) {
		return
	}
	if fresh {
		p.gen++
		p.requestKey = key
		p.items, p.inLib, p.page, p.more, p.err = nil, map[int]bool{}, 0, false, ""
		p.list.ScrollTo(0, ui.Start)
	}
	if a.session == nil || a.sessionCtx == nil {
		p.loading, p.err = false, "请先连接服务端，再浏览图源"
		return
	}
	gen, page := p.gen, p.page+1
	p.loading, p.err = true, ""
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
		defer cancel()
		r, err := api.FetchSourceManga(ctx, s, id, kind, page, q, filters)
		if err == nil && (r == nil || r.FetchSourceManga == nil || r.FetchSourceManga.Mangas == nil) {
			err = errors.New("图源作品响应不完整")
		}
		return func() {
			if gen != p.gen {
				return
			}
			p.loading = false
			if err != nil {
				p.err = "图源没有回应：" + err.Error()
				return
			}
			p.page, p.more = page, r.FetchSourceManga.HasNextPage
			seen := make(map[int]bool, len(p.items))
			for _, item := range p.items {
				seen[item.id] = true
			}
			for _, n := range r.FetchSourceManga.Mangas {
				if seen[n.Id] {
					continue
				}
				seen[n.Id] = true
				p.items = append(p.items, a.strayFrom(a.mangaRef(n.Id, n.Title, deref(n.ThumbnailUrl)), p.src.id))
				p.inLib[n.Id] = n.User.InLibrary
			}
		}
	})
}

// sourceTimeout 是图源取一页最多等多久；图源在国外、慢的时候常要好几秒。
var sourceTimeout = 20 * time.Second

func (a *app) closeSource() {
	if a.browse != nil {
		a.browse.open = nil
	}
}

var (
	iconPlus  = lucide(`<path d="M12 5v14"/><path d="M5 12h14"/>`)
	iconCheck = lucide(`<path d="m5 12 5 5 9-10"/>`)
)

// sourceView 和书库一样整页一个列表：第 0 行标题和控件的位置，之后每行一排封面，最后是页脚。
func (a *app) sourceView(c *ui.Context, p *sourcePage) {
	t := c.Theme()
	box := ui.Box(c).Grow(1)
	if w := box.LayoutBounds().W - pageLeft - shelfRight; w > 0 {
		p.cols = tileCols(w)
	}
	cols := max(p.cols, 1)
	rows := (len(p.items) + cols - 1) / cols
	n := 1 + rows + 1
	if _, last := p.list.Visible(); p.more && !p.loading && p.err == "" && last >= n-3 {
		a.loadSourcePage(p, false)
	}
	box.Children(func() {
		ui.List(c, &p.list, n, func(row int) {
			switch {
			case row == 0:
				ui.Column(c).Padding(shelfTop, shelfRight, 20, pageLeft).Gap(14).Children(func() {
					head := ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(ctrlH, ctrlH).Shrink(0) // 返回按钮的位置，按钮在 sourceBar 里画（要盖在拖动条上面）
						ui.Text(c, p.src.name).FontSize(fontPage).Bold().SingleLine().MinWidth(0)
						note := langName(langGroup(p.src.lang))
						if p.src.version != "" {
							note += " · v" + p.src.version
						}
						ui.Text(c, note).FontSize(fontBody).TextColor(t.TextMuted).SingleLine().Margin(6, 0, 0, 0)
					})
					p.backY = head.Bounds().Y
					p.ctrlY = ui.Box(c).Height(ctrlH).Bounds().Y
				})
			case row == n-1:
				ui.Column(c).Padding(16, shelfRight, 64, pageLeft).AlignItems(ui.Center).Gap(12).Children(func() {
					switch {
					case p.err != "":
						ui.Text(c, p.err).FontSize(fontBody).Wrap()
						if softButton(c, "重试").Clicked() {
							a.loadSourcePage(p, len(p.items) == 0)
						}
					case p.loading:
						ui.Spinner(c)
					case len(p.items) == 0 && p.tab == 2:
						ui.Text(c, "没有找到「"+p.searched+"」").FontSize(fontBody).TextColor(t.TextMuted)
					case len(p.items) == 0:
						ui.Text(c, "这个图源没有给出作品").FontSize(fontBody).TextColor(t.TextMuted)
					case p.more:
						ui.Text(c, "往下滚接着取下一页").FontSize(fontSmall).TextColor(t.TextMuted)
					}
				})
			default:
				ui.Row(c).Gap(tileGapX).Padding(0, shelfRight, tileGapY, pageLeft).AlignItems(ui.Start).Children(func() {
					for k := 0; k < cols; k++ {
						i := (row-1)*cols + k
						if i >= len(p.items) {
							ui.Box(c).Grow(1).Basis(0)
							continue
						}
						m := p.items[i]
						a.coverCard(c, m, p.inLib[m.id] || a.mangaByID(m.id) != nil, "", 2)
					}
				})
			}
		}).Fill()
	})
}

// coverCard 是浏览、搜索里的一部作品：封面、书名（lines 行），下面可有一行灰字。
// 在书库里的封面左上角一个「在书库」，不在的悬停时右上角出来「加入书库」。点了进详情。
func (a *app) coverCard(c *ui.Context, m *manga, inLib bool, meta string, lines int) {
	if a.removedLibrary[m.id] {
		inLib = false
	}
	t := c.Theme()
	a.wantCover(m)
	label := m.title + "，打开详情"
	if inLib {
		label = m.title + "，已在书库，打开详情"
	}
	card := ui.Column(c.Key(m.id)).Gap(8).Grow(1).Basis(0).MinWidth(0).Label(label)
	menuOn := a.rowMenu(card, "card"+strconv.Itoa(m.id), m.title+" 的操作", func() []menuItem { return a.cardMenu(m, inLib) })
	hover := card.Hovered() || card.FocusWithin() || menuOn
	_, adding := a.addingPhase(m)
	card.Children(func() {
		cover := ui.Box(c).AspectRatio(3.0 / 4).Radius(coverR).Clip().Background(t.Surface).Children(func() {
			if m.image != nil {
				a.nsfwImage(ui.Image(c, m.image).Fill().Fit(ui.Cover), m, hover)
			} else if rs := []rune(m.title); len(rs) > 0 {
				ui.Text(c, string(rs[0])).FontSize(fontPage).FontWeight(600).TextColor(t.TextMuted).Opacity(0.4).
					Absolute().Top(0).Left(0).Right(0).Bottom(0).TextAlign(ui.Center)
			}
			// 浮在封面上，深浅色都用深底白字才看得清
			if inLib {
				ui.Row(c).Absolute().Left(8).Top(8).Height(22).Padding(0, 8).Gap(4).Radius(11).AlignItems(ui.Center).
					Background(ui.RGBA(0, 0, 0, 0.5)).TextColor(ui.Hex("#ffffff")).Children(func() {
					ui.Icon(c, iconCheck).Size(11, 11)
					ui.Text(c, "在书库").FontSize(fontSmall).FontWeight(600).TextColor(ui.Hex("#ffffff"))
				})
			} else if hover || adding {
				// 检查同名、写入时圆钮里转圈，鼠标移开也留着
				add := ui.ButtonBase(c).Label("加入书库").Tooltip("加入书库").Absolute().Right(8).Top(8).Size(30, 30).Radius(15).Center().
					Background(ui.RGBA(0, 0, 0, 0.5)).TextColor(ui.Hex("#ffffff")).Disabled(adding).Children(func() {
					if adding {
						ui.Spinner(c).Size(14, 14).TextColor(ui.Hex("#ffffff"))
					} else {
						ui.Icon(c, iconPlus).Size(14, 14)
					}
				})
				add.OnClick(func() { a.startLibraryAdd(m) })
			}
		})
		if hover {
			cover.Transform(ui.Translation(0, -3)).Shadow(0, 10, 24, 0, ui.RGBA(0, 0, 0, 0.25))
		}
		title := ui.Text(c, m.title).FontSize(fontBody).FontWeight(500).LineHeight(1.35)
		if lines > 1 {
			title.Wrap().MaxLines(lines)
		} else {
			title.SingleLine()
		}
		if meta != "" {
			ui.Text(c, meta).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		}
	})
	card.OnClick(func() { a.openDetailFrom(m, a.section) })
}

// sourceBar 是图源页的返回按钮和吸顶的控件条，画在拖动条上面才点得到。
func (a *app) sourceBar(c *ui.Context, p *sourcePage) {
	if p.ctrlY == 0 {
		return
	}
	if first, _ := p.list.Visible(); first == 0 {
		back := glassButton(ui.ButtonBase(c).Label("返回浏览").Tooltip("返回（Alt+←）").Absolute().Left(pageLeft).Top(p.backY+2).
			Size(ctrlH, ctrlH).Radius(ctrlR).Center(), c.Theme(), false).Children(func() { ui.Icon(c, iconBack).Size(16, 16) })
		back.OnClick(a.closeSource)
	}
	stuck := barStuck(&p.list, p.ctrlY)
	stickyBar(c, stuck, p.ctrlY, barGroupW(searchMinW, ctrlH, ctrlH), func(float32) { a.sourceTabs(c, p) }, func() { a.sourceTools(c, p) })
}

// sourceTabs 是控件行的左半：热门 / 最新（/ 搜索结果）。
func (a *app) sourceTabs(c *ui.Context, p *sourcePage) {
	tabs := p.tabs()
	if len(tabs) == 3 && tabs[1] == "" {
		// 不支持最新的图源搜过之后：只显示热门和搜索结果，下标照旧
		sel := min(p.tab, 1)
		if capsuleTabs(c.Key("kind2"), &sel, "热门", "搜索结果").Label("列表").Shrink(0).Changed() {
			p.tab = sel * 2
			a.loadSourcePage(p, true)
		}
	} else if capsuleTabs(c.Key("kind"), &p.tab, tabs...).Label("列表").Shrink(0).Changed() {
		a.loadSourcePage(p, true)
	}
}

// sourceTools 是右半：图源内搜索、筛选、图源设置。
func (a *app) sourceTools(c *ui.Context, p *sourcePage) {
	t := c.Theme()
	ui.Row(c.Key("srcsearch")).Width(220).MinWidth(98).Shrink(100).Height(ctrlH).Padding(0, 4, 0, 12).Gap(6).Radius(ctrlR).
		AlignItems(ui.Center).Background(fillColor(t)).Children(func() {
		ui.Icon(c, iconSearch).Size(14, 14).Opacity(0.6)
		in := ui.TextInput(c.Key("q"), &p.input).Label("在"+p.src.name+"里搜").Placeholder("在"+p.src.name+"里搜").
			Grow(1).MinWidth(0).Padding(0).Background(ui.Transparent).Border(0, ui.Transparent).FontSize(fontBody)
		if in.Submitted() {
			a.searchSource(p, p.input)
		}
	})
	a.sourceFilterButton(c, p)
	if iconPill(c, "图源设置", iconSettings2).Size(ctrlH, ctrlH).Shrink(0).Clicked() {
		a.openSourcePreferences(p.src.id)
		a.prefsOpen = true
	}

}

// cardMenu 是图源和搜索结果里一部漫画的右键菜单；已在书库的那部换成移出书库（点两次确认）。
func (a *app) cardMenu(m *manga, inLib bool) []menuItem {
	items := []menuItem{{label: "加入书库", do: func() { a.startLibraryAdd(m) }}}
	if inLib {
		remove := "移出书库"
		if a.removalConfirmed([]int{m.id}) {
			remove = "确定移出书库"
		}
		items = append([]menuItem{{label: remove, danger: true, do: func() { a.askRemoveLibrary([]int{m.id}) }}}, a.favoriteMenuItem(m.id)...)
		items = append(items, withoutIcons(a.shelveMenuItem(m.id))...)
	}
	items = append(items, a.laterMenuItem(m.id)...)
	return append(items, menuItem{label: "打开详情", do: func() { a.openDetailFrom(m, a.section) }})
}
