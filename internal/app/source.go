package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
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
	err     catalogError
	gen     int

	list             legacyListState
	bar              pageBar
	search           ui.Element
	filterFromIsland bool
	filterGen        int // 重置筛选草稿时加一，让条件控件按新值重建
	cols             int
}

func (p *sourcePage) kind() backend.Listing {
	switch {
	case p.tab == 2:
		return backend.Search
	case p.tab == 1 && p.src.latest:
		return backend.Latest
	}
	return backend.Popular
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

func (a *app) openSource(s source, kind backend.Listing) {
	p := &sourcePage{src: s}
	if kind == backend.Latest && s.latest {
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
	q := backend.BrowseQuery{Source: p.src.id, Listing: p.kind()}
	if q.Listing == backend.Search {
		q.Query, q.Filters = p.searched, maps.Clone(p.filters.applied)
	}
	keyData, _ := json.Marshal([]any{q.Source, q.Listing, q.Query, q.Filters})
	key := string(keyData)
	fresh = fresh || key != p.requestKey
	if !fresh && (p.loading || p.page > 0 && !p.more) {
		return
	}
	if fresh {
		p.gen++
		p.requestKey = key
		p.items, p.inLib, p.page, p.more, p.err = nil, map[int]bool{}, 0, false, nil
		p.list.ScrollTo(0, style.Start)
	}
	if a.conn == nil || a.sessionCtx == nil {
		p.loading, p.err = false, locales.Messages.BrowseConnectBeforeBrowse
		return
	}
	gen, page := p.gen, p.page+1
	q.Cursor = strconv.Itoa(page)
	p.loading, p.err = true, nil
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
		defer cancel()
		r, err := s.Browse(ctx, q)
		if errors.Is(err, backend.ErrIncomplete) {
			err = catalogError(locales.Messages.BrowseSourceResponseIncomplete)
		}
		return func() {
			if gen != p.gen {
				return
			}
			p.loading = false
			if err != nil {
				p.err = func(m locales.Messages) string { return m.BrowseSourceNoResponse(errorDetail(m, err)) }
				return
			}
			p.page, p.more = page, r.Next != ""
			seen := make(map[int]bool, len(p.items))
			for _, item := range p.items {
				seen[item.id] = true
			}
			for _, n := range r.Items {
				if seen[n.ID] {
					continue
				}
				seen[n.ID] = true
				p.items = append(p.items, a.strayFrom(a.mangaRef(n.ID, n.Title, n.Cover), p.src.id))
				p.inLib[n.ID] = n.InLibrary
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

type sourceListRow struct {
	key  int
	kind uint8 // 0=header, 1=tiles, 2=footer
	idx  int   // tile row index
	cols int
}

func (a *app) sourceView(p *sourcePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	box := ui.Box().Style(style.Grow(1))
	boxSize := box.Size()
	winSize := c.Size()
	scroll := p.list.state()

	rowsMemo := ui.NewMemoFunc(func() []sourceListRow {
		epoch.Get()
		bw := boxSize.Get().Width
		if bw <= 0 {
			bw = winSize.Get().Width
		}
		if w := bw - pageLeft - shelfRight; w > 0 {
			p.cols = tileCols(w)
		}
		cols := max(p.cols, 1)
		nRows := (len(p.items) + cols - 1) / cols
		out := make([]sourceListRow, 0, 2+nRows)
		out = append(out, sourceListRow{key: 0, kind: 0})
		for r := range nRows {
			out = append(out, sourceListRow{key: r + 1, kind: 1, idx: r, cols: cols})
		}
		out = append(out, sourceListRow{key: -1, kind: 2})
		return out
	}, slices.Equal)

	p.list.loadNearEnd(3, func() int {
		if !p.more || p.loading || p.err != nil {
			return 0
		}
		cols := max(p.cols, 1)
		return 1 + (len(p.items)+cols-1)/cols + 1
	}, func() { a.loadSourcePage(p, false) })

	box.Children(func() {
		list := ui.List(rowsMemo.Get, func(r sourceListRow) int { return r.key }, func(r sourceListRow, _ ui.ListRow) {
			switch r.kind {
			case 0:
				ui.Column().Style(style.Padding(shelfTop, shelfRight, 20, pageLeft), style.Gap(14)).Children(func() {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						ui.Box().Style(style.Width(ctrlH), style.Height(ctrlH), style.NoShrink(true))
						ui.Text(p.src.name).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true), style.MinWidth(0))
						ratingTag(m, p.src.rating)
						note := languageName(m, langGroup(p.src.lang))
						if p.src.version != "" {
							note += " · v" + p.src.version
						}
						ui.Text(note).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Margin(6, 0, 0, 0))
					})
					p.bar.inFlow(&p.list, "source-ctrl", searchMinW+2*ctrlH+16, func() { a.sourceTabs(p) }, func() { a.sourceTools(p) })
				})
			case 2:
				ui.Column().Style(style.Padding(16, shelfRight, 64, pageLeft), style.Align(style.Center), style.Gap(12)).Children(func() {
					ui.Dynamic(func() {
						epoch.Get()
						switch {
						case p.err != nil:
							failBlockCentered(p.err(m), act(func() { a.loadSourcePage(p, len(p.items) == 0) }))
						case p.loading:
							spinner()
						case len(p.items) == 0 && p.tab == 2:
							emptyBlock(m.BrowseSourceNoSearchResults(p.searched), "")
						case len(p.items) == 0:
							emptyBlock(m.BrowseSourceEmpty(), "")
						}
					})
				})
			default:
				// 每格按自己的作品与入库状态重建：随版本号整行重建会在每次无关的 touch（封面到了、队列轮询）
				// 时拆掉有焦点的卡片，同 searchGroup。
				type card struct {
					item *manga
					mark cardMark
				}
				cols := max(r.cols, 1)
				ui.Row().Style(style.Gap(tileGapX), style.Padding(0, shelfRight, tileGapY, pageLeft), style.Align(style.Start)).Children(func() {
					for k := range cols {
						i := r.idx*cols + k
						ui.DynamicOn(live(func() card {
							if i >= len(p.items) {
								return card{}
							}
							item := p.items[i]
							return card{item, a.cardMarkOf(item, p.inLib[item.id])}
						}), func(cd card) {
							if cd.item == nil {
								ui.Box().Style(style.Grow(1), style.Basis(0))
								return
							}
							a.coverCard(cd.item, "source", cd.mark, "", 2)
						})
					}
				})
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.TrackScroll(scroll)
		p.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
		p.list.visible = func() (int, int) {
			f, e := list.Visible()
			if e > f {
				return f, e - 1
			}
			return -1, -1
		}
	})
}

// cardMark 是浏览、搜索结果卡封面上的标记：这个条目已在书库，或者它自己没收藏、但是书库里某部
// 多来源作品的另一个来源（work 是那部作品的名字）。两者只会有一个。
type cardMark struct {
	inLib bool
	work  string
}

// cardMarkOf 认出一个结果条目在书库里的身份。inLib 是服务端给的收藏状态，和本机书库一起算。
// 只用手上的分组投影（a.shelfWorks），不发请求；服务端不支持作品分组时它是空的，卡片同以前。
func (a *app) cardMarkOf(m *manga, inLib bool) cardMark {
	if inLib || a.mangaByID(m.id) != nil {
		return cardMark{inLib: true}
	}
	if card := a.shelfWorks[m.id]; card != nil && card.work.multi() {
		return cardMark{work: card.title}
	}
	return cardMark{}
}

// slot 区分同一作品在同一页不同位置的卡片（搜索里书库组与图源组可能是同一个 *manga），供封面飞行定位。
func (a *app) coverCard(m *manga, slot string, mark cardMark, meta string, lines int) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	inLibLive := live(func() bool {
		if a.removedLibrary[m.id] {
			return false
		}
		return mark.inLib
	})
	// 徽标和读屏标签描述来源自身，书库操作则针对整部作品。
	workInLibrary := live(func() bool { return inLibLive() || a.workEditor != nil && a.shelfWorks[m.id] != nil })
	a.wantCover(m)
	label := live(func() string {
		switch {
		case inLibLive():
			return msgs.BrowseCardInLibraryLabel(m.title)
		case mark.work != "":
			return msgs.BrowseCardLinkedLabel(m.title, mark.work)
		}
		return msgs.BrowseCardOpenLabel(m.title)
	})
	hov := ui.NewSignal(false)
	card := ui.Column().Key(m.id).Focusable().Label(label).Style(style.Gap(8), style.Grow(1), style.Basis(0), style.MinWidth(0))
	card.OnHover(hov.Set)
	menuOpen := a.rowMenuOpen("card" + strconv.Itoa(m.id))
	a.rowMenu(card, "card"+strconv.Itoa(m.id), msgs.CommonItemActions(m.title), func() []menuItem {
		return a.cardMenu(msgs, m, workInLibrary())
	})
	hover := func() bool { return hov.Get() || card.FocusWithin() || menuOpen() }
	_, addingNow := a.addingPhase(m)
	adding := live(func() bool { _, on := a.addingPhase(m); return on })
	_ = addingNow

	var coverEl ui.Element
	var getSh func() coverShadow
	card.Children(func() {
		cover := ui.Box().Style(style.AspectRatio(3.0/4), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
		coverEl = cover
		cover.Children(func() {
			a.coverArtLive(cover, m, hover, "")
			ui.Show(live(func() bool {
				return a.cover(m) == nil && !a.coverLoading(m) && len([]rune(m.title)) > 0
			}), func() {
				ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text(string([]rune(m.title)[0])).Style(style.FontSize(fontPage), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.Opacity(0.4))
				})
			})
			ui.Show(inLibLive, func() { cardMarkBadge(msgs.BrowseInLibrary(), "", iconCheck) })
			if mark.work != "" {
				cardMarkBadge(msgs.WorkLinked(), msgs.BrowseLinkedWork(mark.work), iconVersions)
			}
			ui.Show(func() bool { return !workInLibrary() && (hover() || adding()) }, func() {
				add := ui.ButtonBase().Key("add-library").Label(msgs.BrowseAddToLibrary()).Tooltip(msgs.BrowseAddToLibrary()).Disabled(adding).Style(
					style.Position(style.Absolute), style.Right(8), style.Top(8), style.Width(30), style.Height(30), style.Radius(15),
					style.Align(style.Center), style.Justify(style.Center),
					style.Background(style.RGBA(0, 0, 0, 0.5)), style.TextColor(style.Hex("#ffffff")),
				)
				addHov := ui.NewSignal(false)
				add.OnHover(addHov.Set)
				add.Children(func() {
					ui.Show(adding, func() { spinnerColored(style.Hex("#ffffff")).Style(style.Width(14), style.Height(14)) })
					ui.Show(func() bool { return !adding() }, func() {
						animIcon(iconPlus, 14, iconAnimOpts{Hovered: addHov.Get, Color: style.Hex("#ffffff")})
					})
				})
				add.OnClick(act(func() { a.startLibraryAdd(m) }))
			})
		})
		getSh = liftCover(cover, hover)
		a.flyingTo(m, false, slot, cover, getSh)
		title := ui.Text(m.title).Style(style.FontSize(fontBody), style.FontWeight(500), style.LineHeight(1.35))
		if lines > 1 {
			title.Style(style.Wrap(true), style.MaxLines(lines))
		} else {
			title.Style(style.SingleLine(true))
		}
		if meta != "" {
			ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
	})
	card.OnClick(act(func() {
		a.openDetailFromCover(m, a.section, feedFlight{slot: slot, from: coverEl.Bounds(), r: coverR, sh: getSh()})
	}))
}

// cardMarkBadge 是结果卡封面左上的标记胶囊：浅色封面上也看得清，带字。tip 不空时作悬停提示。
func cardMarkBadge(text, tip string, icon *ui.SVG) {
	badge := ui.Row().Style(
		style.Position(style.Absolute), style.Left(8), style.Top(8), style.Height(22), style.Padding(0, 8), style.Gap(4), style.Radius(11), style.Align(style.Center),
		style.Background(style.RGBA(0, 0, 0, 0.5)), style.TextColor(style.Hex("#ffffff")),
	)
	if tip != "" {
		badge.Tooltip(tip)
	}
	badge.Children(func() {
		ui.Icon(icon).Style(style.Width(11), style.Height(11))
		ui.Text(text).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Hex("#ffffff")))
	})
}

func (a *app) sourceBar(p *sourcePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	stuck := live(func() bool { return p.bar.stuck(&p.list) })
	ui.Watch(stuck, func(on, _ bool) {
		if p.filters.editing && p.filterFromIsland != on {
			p.cancelSourceFilters()
			touch()
		}
	})
	ui.Show(func() bool {
		if stuck() {
			return false
		}
		first, _ := p.list.Visible()
		return first == 0
	}, func() {
		backHov := ui.NewSignal(false)
		back := glassButton(ui.ButtonBase().Key("source-back").Label(m.BrowseSourceBack()).Tooltip(m.BrowseSourceBackShortcut(backKeyName)).Style(
			style.Position(style.Absolute), style.Left(pageLeft),
			// 跟着页头的标题行滚
			style.Top(func() float32 { return shelfTop + 2 - p.list.state().Y() }),
			style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center),
			style.Opacity(p.bar.fade),
		), ui.Untrack(c.Theme), false)
		back.OnHover(backHov.Set)
		back.Children(func() { animIcon(iconBack, 16, iconAnimOpts{Hovered: backHov.Get}) })
		back.OnClick(act(a.closeSource))
	})
	floatIslandLive("source-island", stuck, func() { a.sourceIsland(p) })
}

func (a *app) sourceIsland(p *sourcePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	barIcon(m.BrowseSourceBack(), iconBack, 16, false).Tooltip(m.BrowseSourceBackShortcut(backKeyName)).OnClick(act(a.closeSource))
	ui.Text(p.src.name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MaxWidth(180), style.Margin(0, 2, 0, 4))
	ui.Dynamic(func() {
		epoch.Get()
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
			a.islandChoiceButton("source-tab", m.BrowseSourceList(), curLabel, items)
		}
	})
	barIconLive(m.BrowseSearchInSource(p.src.name), iconSearch, 15, live(func() bool { return p.input != "" })).OnClick(act(func() {
		p.bar.toSearch(&p.list)
	}))
	a.islandSourceFilterButton(p)
	islandBackToTop(func() { p.bar.scrollTop(&p.list) })
}

func (a *app) sourceTabs(p *sourcePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	// 标签文案变了才重建。跟着 epoch 重建会在点分段的写回之前拆掉控件。
	ui.DynamicOn(live(func() string { return strings.Join(p.tabs(m), "\x00") }), func(string) {
		tabs := p.tabs(m)
		// 段下标与 p.tab 双向换算：没有「最新」的图源只有两段，第二段对应 p.tab 2。
		// 搜索提交、吸顶菜单改的都是 p.tab，分段只是它的一种显示，所以两个方向都要同步。
		toSel, fromSel := func(tab int) int { return tab }, func(i int) int { return i }
		if len(tabs) == 3 && tabs[1] == "" {
			tabs = []string{tabs[0], tabs[2]}
			toSel, fromSel = func(tab int) int { return min(tab, 1) }, func(i int) int { return i * 2 }
		}
		sel := toSel(p.tab)
		capsuleTabs(&sel, tabs...).Label(m.BrowseSourceList()).Style(style.NoShrink(true)).OnChange(func() {
			if want := fromSel(sel); want != p.tab {
				p.tab = want
				a.loadSourcePage(p, true)
				touch()
			}
		})
		ui.Watch(live(func() int { return toSel(p.tab) }), func(v, _ int) {
			if v != sel {
				sel = v
				touch()
			}
		})
	})
}

func (a *app) sourceTools(p *sourcePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	// 不带清除：清空文字不会撤回已搜出的结果
	row, in := kitTextInput(&p.input, kitInputOpts{Icon: iconSearch, Label: m.BrowseSearchInSource(p.src.name), Placeholder: m.BrowseSearchInSource(p.src.name), Width: 220})
	row.Style(style.MinWidth(98), style.Shrink(100))
	in.Ref(&p.search)
	p.bar.claimSearch(&p.list, in)
	in.OnSubmit(act(func() { a.searchSource(p, p.input) }))
	a.sourceFilterButton(p)
	ui.Show(a.admin, func() {
		iconPill(m.BrowseSourceSettings(), iconSettings2).Style(style.Width(ctrlH), style.Height(ctrlH), style.NoShrink(true)).
			OnClick(act(func() {
				a.openSourcePreferences(p.src.id)
				a.prefsOpen = true
			}))
	})
}

func (a *app) cardMenu(msgs locales.Messages, m *manga, inLib bool) []menuItem {
	items := []menuItem{detailItem(msgs.BrowseOpenDetails(), func() { a.openDetailFrom(m, a.section) })}
	if !inLib {
		items = append(items, menuItem{label: msgs.BrowseAddToLibrary(), icon: iconPlus, do: func() { a.startLibraryAdd(m) }})
	}
	items = append(items, menuItem{separator: true})
	items = append(items, a.favoriteMenuItem(m.id)...)
	items = append(items, a.laterMenuItem(m.id)...)
	if !inLib {
		return items
	}
	if a.libraryCard(m.id) != nil {
		items = append(items, a.categoriesItem([]int{m.id}))
	}
	items = append(items, a.shelveMenuItem(m.id)...)
	return append(items, menuItem{separator: true},
		a.removeItem([]int{m.id}, msgs.BrowseRemoveFromLibrary(), msgs.BrowseConfirmRemoveFromLibrary()))
}
