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

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// TODO(mygo 1.0): ui.Element is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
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
		p.list.ScrollTo(0, nil)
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
	unported("source.go:app.sourceView")
}

// slot 区分同一作品在同一页不同位置的卡片（搜索里书库组与图源组可能是同一个 *manga），供封面飞行定位。
func (a *app) coverCard(m *manga, slot string, inLib bool, meta string, lines int) {
	unported("source.go:app.coverCard")
}

func (a *app) sourceBar(p *sourcePage) {
	unported("source.go:app.sourceBar")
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
	unported("source.go:app.sourceTabs")
}

func (a *app) sourceTools(p *sourcePage) {
	unported("source.go:app.sourceTools")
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
