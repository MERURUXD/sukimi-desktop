package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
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
	list   legacyListState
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
	s.list.ScrollTo(0, style.Start)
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

// searchListRow 只放认行的东西：行值一变 MyGo 就整行重建，组里的内容由各自的绑定跟着变。
type searchListRow struct {
	key  string // 图源组按图源 ID 认，结果先后到达、组的顺序变了也不重建
	kind uint8  // 0=header, 1=library, 2=source group, 3=footer
	hit  *searchHit
}

func (a *app) searchView() {
	s := a.search
	if s == nil {
		a.section = sectionLib
		return
	}
	c := ui.Current()
	m := locales.In(c.Locale())
	a.searchSources(s)
	scroll := s.list.state()

	box := ui.Box().Style(style.Grow(1))
	boxSize := box.Size()
	winSize := c.Size()
	cols := ui.NewMemo(func() int {
		bw := boxSize.Get().Width
		if bw <= 0 {
			bw = winSize.Get().Width
		}
		if w := bw - pageLeft - shelfRight; w > 0 {
			s.cols = tileCols(w)
		}
		return s.perRow()
	})
	rowsMemo := ui.NewMemoFunc(func() []searchListRow {
		epoch.Get()
		groups, _, _ := s.shown()
		out := make([]searchListRow, 0, 3+len(groups))
		out = append(out, searchListRow{key: "head", kind: 0})
		out = append(out, searchListRow{key: "lib", kind: 1})
		for _, h := range groups {
			out = append(out, searchListRow{key: "src:" + h.src.id, kind: 2, hit: h})
		}
		out = append(out, searchListRow{key: "foot", kind: 3})
		return out
	}, slices.Equal)

	box.Children(func() {
		list := ui.List(rowsMemo.Get, func(r searchListRow) string { return r.key }, func(r searchListRow, _ ui.ListRow) {
			switch r.kind {
			case 0:
				ui.Column().Style(style.Padding(shelfTop, shelfRight, 0, pageLeft), style.Gap(14)).Children(func() {
					ui.Text(live(func() string { return m.BrowseSearchTitle(s.q) })).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
					s.bar.inFlow(&s.list, "search-ctrl", 0, func() { a.searchStatus(s) }, func() { a.searchLang(s, false) })
				})
			case 1:
				ui.DynamicOn(live(func() bool { return len(a.libraryHits(s.q, cols.Get())) > 0 }), func(found bool) {
					if found {
						a.searchGroup(s, nil, cols.Get)
					}
				})
			case 3:
				ui.Column().Style(style.Padding(36, shelfRight, 64, pageLeft)).Children(func() {
					ui.Dynamic(func() {
						epoch.Get()
						groups, _, none := s.shown()
						switch {
						case len(none) > 0:
							ui.Text(m.BrowseNoResults(strings.Join(none, m.BrowseListSeparator()))).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Wrap(true))
						case a.sourcesFailed(s):
							failBlock(a.browse.srcState.err(m), act(a.loadSources)).Style(style.Margin(12, 0, 0, 0))
						case a.browse != nil && a.browse.srcState.loaded && len(a.browse.sources) == 0 && len(groups) == 0 && len(a.libraryHits(s.q, s.perRow())) == 0:
							ui.Column().Style(style.Gap(12), style.Align(style.Start)).Children(func() {
								emptyBlock(m.BrowseSearchNoSources(), m.BrowseSearchNoSourcesHint())
								action := m.LibraryEmptyAction()
								if a.admin() {
									action = m.BrowseSearchOpenExtensions()
								}
								softButton(action).Key("search-no-sources").OnClick(act(func() {
									a.section = sectionBrowse
									if a.admin() && a.browse != nil {
										a.browse.tab = 1
										a.loadExtensions()
									}
								}))
							})
						}
					})
				})
			default:
				a.searchGroup(s, r.hit, cols.Get)
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.TrackScroll(scroll)
		s.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
		topEdgeScrimLive("search-scrim", func() bool { return s.bar.stuck(&s.list) })
	})
}

// searchGroup 画一组结果，h 为 nil 时是书库里的命中。组头、结果区和每张卡各按自己的数据重建：
// 别的图源回来或后台提示不动这一组，键盘焦点留在原处。
func (a *app) searchGroup(s *search, h *searchHit, cols func() int) {
	c := ui.Current()
	m := locales.In(c.Locale())
	items := func(n int) []*manga {
		if h == nil {
			return a.libraryHits(s.q, n)
		}
		return h.items
	}
	type head struct {
		name, sub string
		all       bool
	}
	headOf := live(func() head {
		n := cols()
		if h == nil {
			return head{name: m.BrowseLibrary(), sub: m.BrowseResultCount(len(items(n)))}
		}
		hd := head{name: h.src.name}
		switch h.state {
		case searchOK:
			hd.sub = m.BrowseResultCount(len(h.items))
			if h.more {
				hd.sub = m.BrowseResultCountMore(len(h.items))
			}
			hd.all = h.more || len(h.items) > n
		case searchWait:
			hd.sub = m.BrowseSearching()
		}
		return hd
	})
	type body struct {
		state, cols, n int
		failed         bool // 有错误可显示；文字在显示时按当前语言取
	}
	bodyOf := live(func() body {
		b := body{state: searchOK, cols: cols()}
		if h != nil {
			b.state = h.state
			b.failed = h.state == searchFail && h.err != nil
		}
		b.n = min(len(items(b.cols)), b.cols)
		return b
	})
	type card struct {
		item  *manga
		inLib bool
		meta  string
	}
	cardAt := func(k, n int) func() card {
		return live(func() card {
			list := items(n)
			if k >= len(list) {
				return card{}
			}
			item := list[k]
			if h == nil {
				meta := m.BrowseFinished()
				if item.unread > 0 {
					meta = m.BrowseUnreadCount(item.unread)
				}
				return card{item, false, meta}
			}
			return card{item, h.inLib[item.id] || a.mangaByID(item.id) != nil, detailStatusLabel(m, h.status[item.id])}
		})
	}
	slot := "search:lib"
	if h != nil {
		slot = "search:" + h.src.id
	}
	ui.Column().Style(style.Padding(28, shelfRight, 0, pageLeft), style.Gap(10)).Children(func() {
		ui.DynamicOn(headOf, func(hd head) {
			var right func()
			if hd.all {
				src := h.src
				right = func() {
					all := ui.ButtonBase().Label(m.BrowseViewAllIn(hd.name)).Style(
						style.Height(28), style.Padding(0, 4), style.Gap(2), style.Align(style.Center),
						style.TextColor(style.Palette.TextMuted),
					).Children(func() {
						ui.Text(m.BrowseViewAll()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
						ui.Icon(iconChevronRight).Style(style.Width(14), style.Height(14))
					})
					all.OnClick(act(func() {
						a.goTo(sectionBrowse)
						a.openSource(src, backend.Popular)
						a.searchSource(a.browse.open, s.q)
					}))
				}
			}
			sectionHead(hd.name, hd.sub, right).Label(hd.name)
		})
		ui.DynamicOn(bodyOf, func(b body) {
			t := ui.Untrack(c.Theme)
			switch {
			case b.state == searchOK:
				ui.Row().Style(style.Gap(tileGapX), style.Align(style.Start)).Children(func() {
					for k := range b.cols {
						if k >= b.n {
							ui.Box().Style(style.Grow(1), style.Basis(0))
							continue
						}
						ui.DynamicOn(cardAt(k, b.cols), func(cd card) {
							if cd.item != nil {
								a.coverCard(cd.item, slot, cd.inLib, cd.meta, 1)
							}
						})
					}
				})
			case b.state == searchWait:
				ui.Row().IgnoreInput(true).Style(style.Gap(tileGapX)).Children(func() {
					for range b.cols {
						ui.Column().Style(style.Grow(1), style.Basis(0), style.Gap(10)).Children(func() {
							ui.Box().Style(style.AspectRatio(3.0/4), style.Radius(coverR), style.Background(fillColor(t)))
							ui.Box().Style(style.Width(90), style.Height(12), style.Radius(6), style.Background(fillColor(t)))
						})
					}
				})
			case b.failed:
				err := h.err
				ui.Row().Style(style.Height(44), style.Gap(12), style.Padding(0, 4), style.Align(style.Center)).Children(func() {
					ui.Text(err(m)).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.SingleLine(true), style.MinWidth(0))
					softButton(m.CommonRetry()).Key("retry-source").Label(m.BrowseRetrySource(h.src.name)).
						OnClick(act(func() { a.retrySearch(s, h) }))
				})
			}
		})
	})
}

func (a *app) searchStatus(s *search) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.MinWidth(0), style.Height(ctrlH), style.Gap(8), style.Align(style.Center), style.Overflow(style.Clip)).Children(func() {
		ui.Dynamic(func() {
			epoch.Get()
			groups, waiting, none := s.shown()
			total := len(groups) + len(none)
			text := m.BrowseSearchComplete(total)
			switch {
			case a.sourcesFailed(s):
				text = m.BrowseSearchSourcesFailed()
			case waiting > 0 || s.pending:
				spinner().Style(style.Width(13), style.Height(13))
				text = m.BrowseSearchProgress(total, waiting)
			}
			ui.Text(text).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
		})
	})
}

func (a *app) searchLang(s *search, island bool) {
	// 直接从书库搜索时图源可能还没取到，选项要跟着载入后的列表变
	langs := func() []langCount {
		if b := a.browse; b != nil {
			return b.sourceLangs()
		}
		return nil
	}
	if island {
		langPickerIsland(&s.lang, nil, langs)
		return
	}
	langPicker(&s.lang, nil, langs)
}

func (a *app) searchBar() {
	s := a.search
	if s == nil {
		return
	}
	stuck := live(func() bool { return s.bar.stuck(&s.list) })
	ui.Watch(stuck, func(on, _ bool) {
		if s.lang.open && s.lang.fromIsland != on {
			s.lang.open = false
			touch()
		}
	})
	floatIslandLive("search-island", stuck, func() { a.searchIsland(s) })
}

func (a *app) searchIsland(s *search) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Height(barBtn), style.Padding(0, 8, 0, 14), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Text(live(func() string { return m.BrowseSearchTitle(s.q) })).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MaxWidth(220))
		ui.Show(live(func() bool {
			_, waiting, _ := s.shown()
			return waiting > 0 || s.pending
		}), func() {
			spinner().Style(style.Width(13), style.Height(13))
		})
	})
	a.searchLang(s, true)
	islandBackToTop(func() { s.bar.scrollTop(&s.list) })
}
