package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

const sectionSearch = "search"

// 限制并发搜索的图源数，避免服务端同时抓取过多外部站点。每个图源同一时刻只搜一次；
// 整源迁移全打同一个图源，所以串行。
const searchParallel = 3

var searchWaitFor = 10 * time.Second

const (
	searchWait = iota
	searchOK
	searchNone
	searchFail
)

type searchHit struct {
	src    source
	state  int
	items  []*manga
	status map[int]backend.MangaStatus
	inLib  map[int]bool
	more   bool
	err    catalogError
}

type search struct {
	q       string
	back    string
	gen     int
	pending bool
	// 这一轮的取消与并发名额：新一轮搜索取消上一轮（排着队的不再发），重试也占同一份名额
	ctx    context.Context
	cancel context.CancelFunc
	slots  chan struct{}
	hits   []*searchHit
	order  []*searchHit
	lang   langFilter
	list   ui.ListState
	bar    pageBar
	cols   int
}

func (s *search) perRow() int {
	if s.cols > 0 {
		return s.cols
	}
	return 6
}

func (a *app) startSearch() {
	q := strings.TrimSpace(a.searchInput)
	if q == "" {
		return
	}
	s := a.search
	if s == nil {
		s = &search{}
		a.search = s
	}
	if a.section != sectionSearch {
		s.back = a.section
	}
	a.section = sectionSearch
	if a.detail != nil && a.detail.from != "" {
		a.dropDetail()
	}
	s.q, s.hits, s.order, s.pending = q, nil, nil, true
	s.gen++
	if s.cancel != nil {
		s.cancel()
	}
	s.ctx, s.cancel = context.WithCancel(a.sessionCtx)
	s.slots = make(chan struct{}, searchParallel)
	s.list.ScrollTo(0, ui.Start)
	if b := a.openBrowse(); !b.srcState.loaded {
		a.loadSources() // 上次载入失败时重新提交即重试
	}
	a.searchSources(s)
}

// sourcesFailed 表示本次搜索在等图源列表，而图源列表载入失败了。
func (a *app) sourcesFailed(s *search) bool {
	b := a.browse
	return s.pending && b != nil && b.srcState.err != nil && !b.srcState.loading
}

func (a *app) clearSearch() {
	a.searchInput = ""
	if a.section == sectionSearch && a.search != nil {
		a.section = a.search.back
		if a.section == "" {
			a.section = sectionLib
		}
	}
}

func (a *app) searchSources(s *search) {
	b := a.browse
	if !s.pending || b == nil || !b.srcState.loaded {
		return
	}
	s.pending = false
	for _, src := range b.sources {
		h := &searchHit{src: src, status: map[int]backend.MangaStatus{}, inLib: map[int]bool{}}
		s.hits = append(s.hits, h)
		a.searchOne(s, h)
	}
}

// searchOne 占这一轮的一个名额搜一个图源；轮次被取消时排队的直接放弃。
func (a *app) searchOne(s *search, h *searchHit) {
	gen, q, src, slots, round := s.gen, s.q, h.src, s.slots, s.ctx
	sess := a.conn
	a.later(func() func() {
		select {
		case slots <- struct{}{}:
		case <-round.Done():
			return nil
		}
		defer func() { <-slots }()
		// 新一轮取消旧一轮时，让出的空位和 round 结束同时就绪，select 随机选，可能先拿到空位
		if round.Err() != nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(round, searchWaitFor)
		defer cancel()
		r, err := sess.Browse(ctx, backend.BrowseQuery{Source: src.id, Listing: backend.Search, Query: q})
		return func() {
			if gen == s.gen {
				a.searchDone(s, h, r, err)
			}
		}
	})
}

func (a *app) searchDone(s *search, h *searchHit, r backend.Page[backend.Manga], err error) {
	if !slices.Contains(s.order, h) {
		s.order = append(s.order, h)
	}
	switch {
	case err != nil && ctxTimedOut(err):
		h.state, h.err = searchFail, func(m locales.Messages) string { return m.BrowseSearchTimeout(int(searchWaitFor.Seconds())) }
	case err != nil:
		h.state, h.err = searchFail, func(m locales.Messages) string { return m.BrowseSearchError(errorDetail(m, err)) }
	case len(r.Items) == 0:
		h.state = searchNone
	default:
		h.state, h.more = searchOK, r.Next != ""
		for _, n := range r.Items {
			m := a.strayFrom(a.mangaRef(n.ID, n.Title, n.Cover), h.src.id)
			h.items = append(h.items, m)
			h.inLib[n.ID] = n.InLibrary
			h.status[n.ID] = n.Status
		}
	}
}

func ctxTimedOut(err error) bool {
	return errors.Is(err, context.DeadlineExceeded)
}

func (a *app) retrySearch(s *search, h *searchHit) {
	h.state, h.err, h.items = searchWait, nil, nil
	a.searchOne(s, h)
}

func (s *search) shown() (groups []*searchHit, waiting int, none []string) {
	pass := func(h *searchHit) bool {
		return langPass(s.lang.current(nil), langGroup(h.src.lang))
	}
	inOrder := make(map[*searchHit]bool, len(s.order))
	for _, h := range s.order {
		inOrder[h] = true
		if !pass(h) {
			continue
		}
		if h.state == searchNone {
			none = append(none, h.src.name)
		} else {
			groups = append(groups, h)
			if h.state == searchWait {
				waiting++
			}
		}
	}
	for _, h := range s.hits {
		if !inOrder[h] && pass(h) && h.state == searchWait {
			groups = append(groups, h)
			waiting++
		}
	}
	return groups, waiting, none
}

func (a *app) libraryHits(q string, n int) []*manga {
	q = strings.ToLower(q)
	var out []*manga
	for _, m := range a.mangas {
		if strings.Contains(m.search, q) {
			out = append(out, m)
			if len(out) == n {
				break
			}
		}
	}
	return out
}

var iconChevronRight = iconChevron

func (a *app) searchView(c *ui.Context) {
	s, t, m := a.search, c.Theme(), locales.In(c.Locale())
	if s == nil {
		a.section = sectionLib
		return
	}
	a.searchSources(s)
	lib := a.libraryHits(s.q, s.perRow())
	groups, _, none := s.shown()
	n := 1 + 1 + len(groups) + 1
	ui.Box(c).Grow(1).Children(func() {
		ui.List(c, &s.list, n, func(i int) {
			switch {
			case i == 0:
				ui.Column(c).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(14).Children(func() {
					ui.Text(c, m.BrowseSearchTitle(s.q)).FontSize(fontPage).Bold().SingleLine()
					s.bar.inFlow(c, &s.list, "search-ctrl", 0, func() { a.searchStatus(c, s) }, func() { a.searchLang(c, s, false) })
				})
			case i == 1:
				if len(lib) > 0 {
					a.searchGroup(c, s, nil, lib)
				}
			case i == n-1:
				ui.Column(c).Padding(36, shelfRight, 64, pageLeft).Children(func() {
					switch {
					case len(none) > 0:
						ui.Text(c, m.BrowseNoResults(strings.Join(none, m.BrowseListSeparator()))).FontSize(fontSmall).TextColor(t.TextMuted).Wrap()
					case a.sourcesFailed(s):
						failBlock(c, a.browse.srcState.err(m), a.loadSources).Margin(12, 0, 0, 0)
					case a.browse != nil && a.browse.srcState.loaded && len(a.browse.sources) == 0 && len(groups) == 0 && len(lib) == 0:
						ui.Column(c).Gap(12).AlignItems(ui.Start).Children(func() {
							emptyBlock(c, m.BrowseSearchNoSources(), m.BrowseSearchNoSourcesHint())
							action := m.LibraryEmptyAction()
							if a.admin() {
								action = m.BrowseSearchOpenExtensions()
							}
							softButton(c.Key("search-no-sources"), action).OnClick(func() {
								a.section = sectionBrowse
								if a.admin() && a.browse != nil {
									a.browse.tab = 1
									a.loadExtensions()
								}
							})
						})
					}
				})
			default:
				a.searchGroup(c, s, groups[i-2], nil)
			}
		}).ItemKey(func(i int) any {
			switch {
			case i == 0:
				return "head"
			case i == 1:
				return "lib"
			case i == n-1:
				return "tail"
			default:
				return "src:" + groups[i-2].src.id
			}
		}).Fill()
		topEdgeScrim(c, "search-scrim", s.bar.stuck(&s.list))
	})
}

func (a *app) searchGroup(c *ui.Context, s *search, h *searchHit, lib []*manga) {
	t, m := c.Theme(), locales.In(c.Locale())
	name, sub := m.BrowseLibrary(), m.BrowseResultCount(len(lib))
	if h != nil {
		name = h.src.name
		switch h.state {
		case searchOK:
			sub = m.BrowseResultCount(len(h.items))
			if h.more {
				sub = m.BrowseResultCountMore(len(h.items))
			}
		case searchWait:
			sub = m.BrowseSearching()
		default:
			sub = ""
		}
	}
	group := ui.Column(c).Padding(28, shelfRight, 0, pageLeft).Gap(10)
	if w := group.LayoutBounds().W - pageLeft - shelfRight; w > 0 {
		s.cols = tileCols(w)
	}
	cols := s.perRow()
	group.Children(func() {
		var right func()
		if h != nil && h.state == searchOK && (h.more || len(h.items) > cols) {
			right = func() {
				all := ui.ButtonBase(c).Label(m.BrowseViewAllIn(name)).Height(28).Padding(0, 4).Gap(2).AlignItems(ui.Center).
					TextColor(t.TextMuted).Children(func() {
					ui.Text(c, m.BrowseViewAll()).FontSize(fontSmall).TextColor(t.TextMuted)
					ui.Icon(c, iconChevronRight).Size(14, 14)
				})
				all.OnClick(func() {
					a.goTo(sectionBrowse)
					a.openSource(h.src, backend.Popular)
					a.searchSource(a.browse.open, s.q)
				})
			}
		}
		sectionHead(c, name, sub, right).Label(name)
		switch {
		case h == nil || h.state == searchOK:
			ui.Row(c).Gap(tileGapX).AlignItems(ui.Start).Children(func() {
				items := lib
				if h != nil {
					items = h.items
				}
				for k := range cols {
					if k >= len(items) {
						ui.Box(c).Grow(1).Basis(0)
						continue
					}
					item := items[k]
					if h == nil {
						meta := m.BrowseFinished()
						if item.unread > 0 {
							meta = m.BrowseUnreadCount(item.unread)
						}
						a.coverCard(c, item, "search:lib", false, meta, 1)
						continue
					}
					a.coverCard(c, item, "search:"+h.src.id, h.inLib[item.id] || a.mangaByID(item.id) != nil, detailStatusLabel(locales.In(c.Locale()), h.status[item.id]), 1)
				}
			})
		case h.state == searchWait:
			ui.Row(c).Gap(tileGapX).IgnoreInput(true).Children(func() {
				for range cols {
					ui.Column(c).Grow(1).Basis(0).Gap(10).Children(func() {
						ui.Box(c).AspectRatio(3.0 / 4).Radius(coverR).Background(fillColor(t))
						ui.Box(c).Width(90).Height(12).Radius(6).Background(fillColor(t))
					})
				}
			})
		default:
			ui.Row(c).Height(44).Gap(12).Padding(0, 4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, h.err(m)).FontSize(fontBody).TextColor(errText(t)).SingleLine().MinWidth(0)
				if softButton(c.Key("retry-source"), m.CommonRetry()).Label(m.BrowseRetrySource(name)).Clicked() {
					a.retrySearch(s, h)
				}
			})
		}
	})
}

func (a *app) searchStatus(c *ui.Context, s *search) {
	t, m := c.Theme(), locales.In(c.Locale())
	groups, waiting, none := s.shown()
	total := len(groups) + len(none)
	ui.Row(c).MinWidth(0).Height(ctrlH).Gap(8).AlignItems(ui.Center).ClipX().Children(func() {
		text := m.BrowseSearchComplete(total)
		if a.sourcesFailed(s) {
			text = m.BrowseSearchSourcesFailed()
		} else if waiting > 0 || s.pending {
			ui.Spinner(c).Size(13, 13)
			text = m.BrowseSearchProgress(total, waiting)
		}
		ui.Text(c, text).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().MinWidth(0)
	})
}

func (a *app) searchLang(c *ui.Context, s *search, island bool) {
	var langs []langCount
	if b := a.browse; b != nil {
		langs = b.sourceLangs()
	}
	if island {
		langPickerIsland(c, &s.lang, nil, langs)
		return
	}
	langPicker(c, &s.lang, nil, langs)
}

func (a *app) searchBar(c *ui.Context) {
	s := a.search
	if s == nil {
		return
	}
	stuck := s.bar.stuck(&s.list)
	if s.lang.open && s.lang.fromIsland != stuck {
		s.lang.open = false
	}
	floatIsland(c, "search-island", stuck, func() { a.searchIsland(c, s) })
}

func (a *app) searchIsland(c *ui.Context, s *search) {
	m := locales.In(c.Locale())
	_, waiting, _ := s.shown()
	ui.Row(c).Height(barBtn).Padding(0, 8, 0, 14).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, m.BrowseSearchTitle(s.q)).FontSize(fontBody).FontWeight(600).SingleLine().MaxWidth(220)
		if waiting > 0 || s.pending {
			ui.Spinner(c).Size(13, 13)
		}
	})
	a.searchLang(c, s, true)
	islandBackToTop(c, func() { s.bar.scrollTop(&s.list) })
}
