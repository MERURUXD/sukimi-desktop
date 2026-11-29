package main

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 拉取列表会触发服务端向图源抓取并写入数据库（不进书库），耗时较长且可能失败。
type sourcePage struct {
	src          source
	tab          int
	input        string
	searched     string
	searchActive bool
	filters      sourceFilterState
	filterInputs map[string]*string // 开面板和重置时清空，避免残留旧输入指针
	filterMotion popMotion
	requestKey   string

	items   []*manga
	inLib   map[int]bool // 服务端返回的在库标记，包含本机书库尚未载入的作品
	page    int          // 从 1 起（0 表示未载入）
	more    bool
	loading bool
	err     string
	gen     int

	list             ui.ListState
	bar              pageBar
	search           ui.Handle
	filterFromIsland bool
	backY            float32
	cols             int
}

func (p *sourcePage) kind() api.FetchSourceMangaType {
	switch {
	case p.tab == 2:
		return api.FetchSourceMangaTypeSearch
	case p.tab == 1 && p.src.latest:
		return api.FetchSourceMangaTypeLatest
	}
	return api.FetchSourceMangaTypePopular
}

func (p *sourcePage) tabs(ms ...locales.Messages) []string {
	m := locales.In("zh-Hans")
	if len(ms) > 0 {
		m = ms[0]
	}
	tabs := []string{m.BrowseActionPopular()}
	if p.src.latest {
		tabs = append(tabs, m.BrowseActionLatest())
	}
	if p.searchActive || p.searched != "" || len(p.filters.applied) > 0 {
		for len(tabs) < 2 {
			tabs = append(tabs, "") // 占住第二段的位置，下标和 kind 对得上
		}
		tabs = append(tabs, m.BrowseSearchResultsTab())
	}
	return tabs
}

func (a *app) openSource(s source, kind api.FetchSourceMangaType) {
	p := &sourcePage{src: s}
	if kind == api.FetchSourceMangaTypeLatest && s.latest {
		p.tab = 1
	}
	a.openBrowse().open = p
	a.loadSourcePage(p, true)
}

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
		p.loading, p.err = false, a.messages().BrowseConnectBeforeBrowse()
		return
	}
	gen, page := p.gen, p.page+1
	p.loading, p.err = true, ""
	s, ctx := a.session, a.sessionCtx
	m := a.messages()
	a.later(func() func() {
		ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
		defer cancel()
		r, err := api.FetchSourceManga(ctx, s, id, kind, page, q, filters)
		if err == nil && (r == nil || r.FetchSourceManga == nil || r.FetchSourceManga.Mangas == nil) {
			err = errors.New(m.BrowseSourceResponseIncomplete())
		}
		return func() {
			if gen != p.gen {
				return
			}
			p.loading = false
			if err != nil {
				p.err = m.BrowseSourceNoResponse(errorDetail(m, err))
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

// 跨站抓取常需数秒，单独放宽超时避免过早中断。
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

func (a *app) sourceView(c *ui.Context, p *sourcePage) {
	t, m := c.Theme(), locales.In(c.Locale())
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
						ui.Box(c).Size(ctrlH, ctrlH).Shrink(0) // 占位用；实际返回按钮在 sourceBar 中绘制以盖住窗口拖动条
						ui.Text(c, p.src.name).FontSize(fontPage).Bold().SingleLine().MinWidth(0)
						note := languageName(m, langGroup(p.src.lang))
						if p.src.version != "" {
							note += " · v" + p.src.version
						}
						ui.Text(c, note).FontSize(fontBody).TextColor(t.TextMuted).SingleLine().Margin(6, 0, 0, 0)
					})
					p.backY = head.Bounds().Y
					p.bar.inFlow(c, &p.list, "source-ctrl", searchMinW+2*ctrlH+16, func() { a.sourceTabs(c, p) }, func() { a.sourceTools(c, p) })
				})
			case row == n-1:
				ui.Column(c).Padding(16, shelfRight, 64, pageLeft).AlignItems(ui.Center).Gap(12).Children(func() {
					switch {
					case p.err != "":
						failBlock(c, p.err, func() { a.loadSourcePage(p, len(p.items) == 0) })
					case p.loading:
						ui.Spinner(c)
					case len(p.items) == 0 && p.tab == 2:
						emptyBlock(c, m.BrowseSourceNoSearchResults(p.searched), "")
					case len(p.items) == 0:
						emptyBlock(c, m.BrowseSourceEmpty(), "")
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
						a.coverCard(c, m, "source", p.inLib[m.id] || a.mangaByID(m.id) != nil, "", 2)
					}
				})
			}
		}).Fill()
		topEdgeScrim(c, "source-scrim", p.bar.stuck(&p.list))
	})
}

// slot 区分同一作品在同一页不同位置的卡片（搜索里书库组与图源组可能是同一个 *manga），供封面飞行定位。
func (a *app) coverCard(c *ui.Context, m *manga, slot string, inLib bool, meta string, lines int) {
	msgs := locales.In(c.Locale())
	if a.removedLibrary[m.id] {
		inLib = false
	}
	t := c.Theme()
	a.wantCover(m)
	label := msgs.BrowseCardOpenLabel(m.title)
	if inLib {
		label = msgs.BrowseCardInLibraryLabel(m.title)
	}
	card := ui.Column(c.Key(m.id)).Gap(8).Grow(1).Basis(0).MinWidth(0).Label(label)
	menuOn := a.rowMenu(card, "card"+strconv.Itoa(m.id), msgs.CommonItemActions(m.title), func() []menuItem { return a.cardMenu(msgs, m, inLib) })
	hover := card.Hovered() || card.FocusWithin() || menuOn
	_, adding := a.addingPhase(m)
	var from ui.Rect
	var sh coverShadow
	card.Children(func() {
		cover := ui.Box(c).AspectRatio(3.0 / 4).Radius(coverR).Clip().Background(t.Surface)
		cover.Children(func() {
			a.coverArt(c, cover, m, hover)
			if rs := []rune(m.title); m.image == nil && !a.coverLoading(m) && len(rs) > 0 {
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Children(func() {
					ui.Text(c, string(rs[0])).FontSize(fontPage).FontWeight(600).TextColor(t.TextMuted).Opacity(0.4)
				})
			}
			if inLib {
				ui.Row(c).Absolute().Left(8).Top(8).Height(22).Padding(0, 8).Gap(4).Radius(11).AlignItems(ui.Center).
					Background(ui.RGBA(0, 0, 0, 0.5)).TextColor(ui.Hex("#ffffff")).Children(func() {
					ui.Icon(c, iconCheck).Size(11, 11)
					ui.Text(c, msgs.BrowseInLibrary()).FontSize(fontSmall).FontWeight(600).TextColor(ui.Hex("#ffffff"))
				})
			} else if hover || adding {
				add := ui.ButtonBase(c.Key("add-library")).Label(msgs.BrowseAddToLibrary()).Tooltip(msgs.BrowseAddToLibrary()).Absolute().Right(8).Top(8).Size(30, 30).Radius(15).Center().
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
		sh = liftCover(cover, hover)
		from = cover.Bounds()
		a.flyingTo(m, false, slot, cover, sh)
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
	card.OnClick(func() { a.openDetailFromCover(m, a.section, feedFlight{slot: slot, from: from, r: coverR, sh: sh}) })
}

func (a *app) sourceBar(c *ui.Context, p *sourcePage) {
	m := locales.In(c.Locale())
	stuck := p.bar.stuck(&p.list)
	if p.filters.editing && p.filterFromIsland != stuck {
		p.cancelSourceFilters()
	}
	if !stuck && p.backY > 0 {
		if first, _ := p.list.Visible(); first == 0 {
			back := glassButton(ui.ButtonBase(c.Key("source-back")).Label(m.BrowseSourceBack()).Tooltip(m.BrowseSourceBackShortcut()).Absolute().Left(pageLeft).Top(p.backY+2).
				Size(ctrlH, ctrlH).Radius(ctrlR).Center(), c.Theme(), false).Children(func() { ui.Icon(c, iconBack).Size(16, 16) })
			if p.bar.seen && !c.Preferences().ReduceMotion {
				if fade := clamp01((p.bar.ctrlY - edge) / 26); fade < 1 {
					back.Opacity(fade)
				}
			}
			back.OnClick(a.closeSource)
		}
	}
	floatIsland(c, "source-island", stuck, func() { a.sourceIsland(c, p) })
}

func (a *app) sourceIsland(c *ui.Context, p *sourcePage) {
	m := locales.In(c.Locale())
	barIcon(c, m.BrowseSourceBack(), iconBack, 16, false).Tooltip(m.BrowseSourceBackShortcut()).OnClick(a.closeSource)
	ui.Text(c, p.src.name).FontSize(fontBody).FontWeight(600).SingleLine().MaxWidth(180).Margin(0, 2, 0, 4)
	tabs := p.tabs(m)
	var items []menuChoice
	var curLabel string
	for idx, label := range tabs {
		if label == "" {
			continue
		}
		idx := idx
		if p.tab == idx || (curLabel == "" && idx == 0) {
			curLabel = label
		}
		items = append(items, menuChoice{
			label: label,
			on:    p.tab == idx,
			do: func() {
				p.tab = idx
				a.loadSourcePage(p, true)
				p.bar.scrollTop(&p.list)
			},
		})
	}
	if len(items) > 1 {
		a.islandChoiceButton(c, "source-tab", m.BrowseSourceList(), curLabel, items)
	}
	if barIcon(c, m.BrowseSearchInSource(p.src.name), iconSearch, 15, p.input != "").Clicked() {
		p.bar.scrollTop(&p.list)
		p.search.Focus(c)
	}
	a.islandSourceFilterButton(c, p)
	islandBackToTop(c, func() { p.bar.scrollTop(&p.list) })
}

func (a *app) sourceTabs(c *ui.Context, p *sourcePage) {
	m := locales.In(c.Locale())
	tabs := p.tabs(m)
	if len(tabs) == 3 && tabs[1] == "" {
		// 映射 tab 下标（0→0, 1→2），跳过占位的「最新」段。
		sel := min(p.tab, 1)
		if capsuleTabs(c.Key("kind2"), &sel, m.BrowseActionPopular(), m.BrowseSearchResultsTab()).Label(m.BrowseSourceList()).Shrink(0).Changed() {
			p.tab = sel * 2
			a.loadSourcePage(p, true)
		}
	} else if capsuleTabs(c.Key("kind"), &p.tab, tabs...).Label(m.BrowseSourceList()).Shrink(0).Changed() {
		a.loadSourcePage(p, true)
	}
}

func (a *app) sourceTools(c *ui.Context, p *sourcePage) {
	t, m := c.Theme(), locales.In(c.Locale())
	ui.Row(c.Key("srcsearch")).Width(220).MinWidth(98).Shrink(100).Height(ctrlH).Padding(0, 4, 0, 12).Gap(6).Radius(ctrlR).
		AlignItems(ui.Center).Background(fillColor(t)).Children(func() {
		ui.Icon(c, iconSearch).Size(14, 14).Opacity(0.6)
		in := ui.TextInput(c.Key("q"), &p.input).Bind(&p.search).Label(m.BrowseSearchInSource(p.src.name)).Placeholder(m.BrowseSearchInSource(p.src.name)).
			Grow(1).MinWidth(0).Padding(0).Background(ui.Transparent).Border(0, ui.Transparent).FontSize(fontBody)
		if in.Submitted() {
			a.searchSource(p, p.input)
		}
	})
	a.sourceFilterButton(c, p)
	if iconPill(c, m.BrowseSourceSettings(), iconSettings2).Size(ctrlH, ctrlH).Shrink(0).Clicked() {
		a.openSourcePreferences(p.src.id)
		a.prefsOpen = true
	}

}

func (a *app) cardMenu(msgs locales.Messages, m *manga, inLib bool) []menuItem {
	items := []menuItem{{label: msgs.BrowseAddToLibrary(), do: func() { a.startLibraryAdd(m) }}}
	if inLib {
		remove := msgs.BrowseRemoveFromLibrary()
		if a.removalConfirmed([]int{m.id}) {
			remove = msgs.BrowseConfirmRemoveFromLibrary()
		}
		items = append([]menuItem{{label: remove, danger: true, do: func() { a.askRemoveLibrary([]int{m.id}) }}}, a.favoriteMenuItem(m.id)...)
		items = append(items, withoutIcons(a.shelveMenuItem(m.id))...)
	}
	items = append(items, a.laterMenuItem(m.id)...)
	return append(items, menuItem{label: msgs.BrowseOpenDetails(), do: func() { a.openDetailFrom(m, a.section) }})
}
