package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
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

	list             ui.ListState
	bar              pageBar
	search           ui.Handle
	filterFromIsland bool
	backY            float32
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

func (a *app) sourceView(p *sourcePage) {
	c := ui.Current()
	t, m := c.Theme(), locales.In(c.Locale())
	box := ui.Box().Style(style.Grow(1))
	if w := box.LayoutBounds().W - pageLeft - shelfRight; w > 0 {
		p.cols = tileCols(w)
	}
	cols := max(p.cols, 1)
	rows := (len(p.items) + cols - 1) / cols
	n := 1 + rows + 1
	if _, last := p.list.Visible(); p.more && !p.loading && p.err == nil && last >= n-3 {
		a.loadSourcePage(p, false)
	}
	box.Children(func() {
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		ui.List(&p.list, n, func(row int) {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case row == 0:
				ui.Column().Style(style.Padding(shelfTop, shelfRight, 20, pageLeft), style.Gap(14)).Children(func() {
					head := ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						ui.Box().Size(ctrlH, ctrlH).Style(style.NoShrink(true)) // 占位用；实际返回按钮在 sourceBar 中绘制以盖住窗口拖动条
						ui.Text(p.src.name).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true), style.MinWidth(0))
						note := languageName(m, langGroup(p.src.lang))
						if p.src.version != "" {
							note += " · v" + p.src.version
						}
						ui.Text(note).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Margin(6, 0, 0, 0))
					})
					p.backY = head.Bounds().Y
					p.bar.inFlow(&p.list, "source-ctrl", searchMinW+2*ctrlH+16, func() { a.sourceTabs(p) }, func() { a.sourceTools(p) })
				})
			case row == n-1:
				ui.Column().Style(style.Padding(16, shelfRight, 64, pageLeft), style.Align(style.Center), style.Gap(12)).Children(func() {
					switch {
					case p.err != nil:
						failBlockCentered(p.err(m), func() { a.loadSourcePage(p, len(p.items) == 0) })
					case p.loading:
						spinner()
					case len(p.items) == 0 && p.tab == 2:
						emptyBlock(m.BrowseSourceNoSearchResults(p.searched), "")
					case len(p.items) == 0:
						emptyBlock(m.BrowseSourceEmpty(), "")
					}
				})
			default:
				ui.Row().Style(style.Gap(tileGapX), style.Padding(0, shelfRight, tileGapY, pageLeft), style.Align(style.Start)).Children(func() {
					for k := 0; k < cols; k++ {
						i := (row-1)*cols + k
						if i >= len(p.items) {
							ui.Box().Style(style.Grow(1), style.Basis(0))
							continue
						}
						m := p.items[i]
						a.coverCard(m, "source", p.inLib[m.id] || a.mangaByID(m.id) != nil, "", 2)
					}
				})
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		topEdgeScrim("source-scrim", p.bar.stuck(&p.list))
	})
}

// slot 区分同一作品在同一页不同位置的卡片（搜索里书库组与图源组可能是同一个 *manga），供封面飞行定位。
func (a *app) coverCard(m *manga, slot string, inLib bool, meta string, lines int) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	if a.removedLibrary[m.id] {
		inLib = false
	}

	a.wantCover(m)
	label := msgs.BrowseCardOpenLabel(m.title)
	if inLib {
		label = msgs.BrowseCardInLibraryLabel(m.title)
	}
	card := ui.Column().Key(m.id).Style(style.Gap(8), style.Grow(1), style.Basis(0), style.MinWidth(0)).Label(label)
	menuOn := a.rowMenu(card, "card"+strconv.Itoa(m.id), msgs.CommonItemActions(m.title), func() []menuItem { return a.cardMenu(msgs, m, inLib) })
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	hover := card.Hovered() || card.FocusWithin() || menuOn
	_, adding := a.addingPhase(m)
	var from ui.Rect
	var sh coverShadow
	card.Children(func() {
		cover := ui.Box().Style(style.AspectRatio(3.0/4), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
		cover.Children(func() {
			a.coverArt(cover, m, hover)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if rs := []rune(m.title); m.image == nil && !a.coverLoading(m) && len(rs) > 0 {
				ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text(string(rs[0])).Style(style.FontSize(fontPage), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.Opacity(0.4))
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if inLib {
				ui.Row().Style(style.Position(style.Absolute), style.Left(8), style.Top(8), style.Height(22), style.Padding(0, 8), style.Gap(4), style.Radius(11), style.Align(style.Center), style.Background(style.RGBA(0, 0, 0, 0.5)), style.TextColor(style.Hex("#ffffff"))).Children(func() {
					ui.Icon(iconCheck).Size(11, 11)
					ui.Text(msgs.BrowseInLibrary()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Hex("#ffffff")))
				})
			} else if hover || adding {
				add := ui.ButtonBase().Key("add-library").Label(msgs.BrowseAddToLibrary()).Tooltip(msgs.BrowseAddToLibrary()).Style(style.Position(style.Absolute), style.Right(8), style.Top(8), style.Radius(15), style.Align(style.Center), style.Justify(style.Center), style.Background(style.RGBA(0, 0, 0, 0.5)), style.TextColor(style.Hex("#ffffff"))).Size(30, 30).
					Disabled(adding).Children(func() {
					if adding {
						spinnerColored(style.Hex("#ffffff")).Size(14, 14)
					} else {
						ui.Icon(iconPlus).Size(14, 14)
					}
				})
				add.OnClick(func() { a.startLibraryAdd(m) })
			}
		})
		sh = liftCover(cover, hover)
		from = cover.Bounds()
		a.flyingTo(m, false, slot, cover, sh)
		title := ui.Text(m.title).Style(style.FontSize(fontBody), style.FontWeight(500), style.LineHeight(1.35))
		if lines > 1 {
			// TODO(mygo 1.0): .MaxLines is an attribute now: put s.MaxLines(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Wrap is an attribute now: put s.Wrap(…) in the element's Style, given a signal or a function of the state
			title.Wrap().MaxLines(lines)
		} else {
			// TODO(mygo 1.0): .SingleLine is an attribute now: put s.SingleLine(…) in the element's Style, given a signal or a function of the state
			title.SingleLine()
		}
		if meta != "" {
			ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
	})
	card.OnClick(func() { a.openDetailFromCover(m, a.section, feedFlight{slot: slot, from: from, r: coverR, sh: sh}) })
}

func (a *app) sourceBar(p *sourcePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	stuck := p.bar.stuck(&p.list)
	if p.filters.editing && p.filterFromIsland != stuck {
		p.cancelSourceFilters()
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !stuck && p.backY > 0 {
		if first, _ := p.list.Visible(); first == 0 {
			// TODO(mygo 1.0): .Top(p.backY + 2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			back := glassButton(ui.ButtonBase().Key("source-back").Label(m.BrowseSourceBack()).Tooltip(m.BrowseSourceBackShortcut(backKeyName)).Style(style.Position(style.Absolute), style.Left(pageLeft), style.Top(p.backY+2), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center)).Size(ctrlH, ctrlH), c.Theme(), false)
			back.Children(func() {
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				animIcon(iconBack, 16, iconAnimOpts{Hovered: back.Hovered()})
			})
			if p.bar.seen && !c.Preferences().ReduceMotion {
				if fade := clamp01((p.bar.ctrlY - edge) / 26); fade < 1 {
					// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
					back.Style(ui.LiveOpacity(fade))
				}
			}
			back.OnClick(a.closeSource)
		}
	}
	floatIsland("source-island", stuck, func() { a.sourceIsland(p) })
}

func (a *app) sourceIsland(p *sourcePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	barIcon(m.BrowseSourceBack(), iconBack, 16, false).Tooltip(m.BrowseSourceBackShortcut(backKeyName)).OnClick(a.closeSource)
	ui.Text(p.src.name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MaxWidth(180), style.Margin(0, 2, 0, 4))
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
	barIcon(m.BrowseSearchInSource(p.src.name), iconSearch, 15, p.input != "").OnClick(func() {
		p.bar.scrollTop(&p.list)
		p.search.Focus()
	})
	a.islandSourceFilterButton(p)
	islandBackToTop(func() { p.bar.scrollTop(&p.list) })
}

func (a *app) sourceTabs(p *sourcePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	tabs := p.tabs(m)
	// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	if len(tabs) == 3 && tabs[1] == "" {
		// 映射 tab 下标（0→0, 1→2），跳过占位的「最新」段。
		sel := min(p.tab, 1)
		// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if capsuleTabs(&sel, m.BrowseActionPopular(), m.BrowseSearchResultsTab()).Label(m.BrowseSourceList()).Style(style.NoShrink(true)).Changed() {
			p.tab = sel * 2
			a.loadSourcePage(p, true)
		}
	} else if capsuleTabs(&p.tab, tabs...).Label(m.BrowseSourceList()).Style(style.NoShrink(true)).Changed() {
		a.loadSourcePage(p, true)
	}
}

func (a *app) sourceTools(p *sourcePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	// 不带清除：清空文字不会撤回已搜出的结果
	// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
	row, in := kitTextInput(&p.input, kitInputOpts{Icon: iconSearch, Label: m.BrowseSearchInSource(p.src.name), Placeholder: m.BrowseSearchInSource(p.src.name), Width: 220})
	row.MinWidth(98).Shrink(100)
	if in.Bind(&p.search).Submitted() {
		a.searchSource(p, p.input)
	}
	a.sourceFilterButton(p)
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if a.admin() && iconPill(m.BrowseSourceSettings(), iconSettings2).Size(ctrlH, ctrlH).Style(style.NoShrink(true)).Clicked() {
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
