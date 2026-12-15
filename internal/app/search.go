package app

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
	stripState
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
	lib    stripState // 书库那一行的横滚位置
}

// 书库命中一行最多放这么多；再多缩小关键词。
const searchLibraryMax = 40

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
	s.q, s.hits, s.order, s.pending, s.lib = q, nil, nil, true, stripState{}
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

// retrySearch 让这一源重新排到等待中：重试按钮在页尾，骨架和结果就出在它上面。
func (a *app) retrySearch(s *search, h *searchHit) {
	h.state, h.err, h.items, h.stripState = searchWait, nil, nil, stripState{}
	s.order = slices.DeleteFunc(s.order, func(o *searchHit) bool { return o == h })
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
	seen := make(map[workMarkRef]bool)
	for _, m := range a.mangas {
		if !strings.Contains(m.search, q) {
			continue
		}
		ref := a.personalRef(m.id)
		if seen[ref] {
			continue
		}
		seen[ref] = true
		if ref.workID != 0 && a.shelfWorks[m.id] != nil {
			m = a.shelfWorks[m.id]
		}
		out = append(out, m)
		if len(out) == n {
			break
		}
	}
	return out
}

// searchListRow 只放认行的东西：行值一变 MyGo 就整行重建，组里的内容由各自的绑定跟着变。
type searchListRow struct {
	key   string // 图源组按图源 ID 认，结果先后到达、组的顺序变了也不重建
	kind  uint8  // 0=header, 1=library, 2=source group, 3=footer, 4=失败的图源
	hit   *searchHit
	first bool // 失败行里的第一条，和上面的结果隔开
	gen   int  // 书库行换了一轮要重建：横滚位置从头开始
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

	rowsMemo := ui.NewMemoFunc(func() []searchListRow {
		epoch.Get()
		groups, _, _ := s.shown()
		out := make([]searchListRow, 0, 3+len(groups))
		out = append(out, searchListRow{key: "head", kind: 0})
		out = append(out, searchListRow{key: "lib", kind: 1, gen: s.gen})
		var failed []searchListRow
		for _, h := range groups {
			if h.state == searchFail {
				failed = append(failed, searchListRow{key: "fail:" + h.src.id, kind: 4, hit: h, first: len(failed) == 0})
				continue
			}
			out = append(out, searchListRow{key: "src:" + h.src.id, kind: 2, hit: h})
		}
		out = append(out, failed...)
		out = append(out, searchListRow{key: "foot", kind: 3})
		return out
	}, slices.Equal)

	ui.Box().Style(style.Grow(1)).Children(func() {
		list := ui.List(rowsMemo.Get, func(r searchListRow) string { return r.key }, func(r searchListRow, _ ui.ListRow) {
			switch r.kind {
			case 0:
				ui.Column().Style(style.Padding(shelfTop, shelfRight, 12, pageLeft), style.Gap(14)).Children(func() {
					ui.Text(live(func() string { return m.BrowseSearchTitle(s.q) })).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
					s.bar.inFlow(&s.list, "search-ctrl", 0, func() { a.searchStatus(s) }, func() { a.searchLang(s, false) })
				})
			case 1:
				ui.DynamicOn(live(func() bool { return len(a.libraryHits(s.q, 1)) > 0 }), func(found bool) {
					if found {
						a.searchGroup(s, nil)
					}
				})
			case 3:
				ui.Column().Style(style.Padding(20, shelfRight, 64, pageLeft)).Children(func() {
					ui.Dynamic(func() {
						epoch.Get()
						groups, _, none := s.shown()
						switch {
						case len(none) > 0:
							ui.Text(m.BrowseNoResults(strings.Join(none, m.BrowseListSeparator()))).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Wrap(true))
						case a.sourcesFailed(s):
							failBlock(a.browse.srcState.err(m), act(a.loadSources)).Style(style.Margin(12, 0, 0, 0))
						case a.browse != nil && a.browse.srcState.loaded && len(a.browse.sources) == 0 && len(groups) == 0 && len(a.libraryHits(s.q, 1)) == 0:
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
			case 4:
				a.searchFailedRow(s, r.hit, r.first)
			default:
				a.searchGroup(s, r.hit)
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.TrackScroll(scroll)
		s.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
	})
}

// searchGroup 画一组结果，h 为 nil 时是书库里的命中：组头留在内容区，下面是横向滚动的作品。
// 组头、结果区和每张卡各按自己的数据重建：别的图源回来或后台提示不动这一组，键盘焦点留在原处。
func (a *app) searchGroup(s *search, h *searchHit) {
	c := ui.Current()
	m := locales.In(c.Locale())
	strip, slot, name := &s.lib, "search:lib", m.BrowseLibrary()
	items := func() []*manga { return nil }
	if h == nil {
		// 多取一部用来认「还有」。每张卡都要读，整个书库只过一遍。
		hits := ui.NewMemoFunc(func() []*manga {
			epoch.Get()
			return a.libraryHits(s.q, searchLibraryMax+1)
		}, slices.Equal)
		items = hits.Get
	} else {
		strip, slot, name = &h.stripState, "search:"+h.src.id, h.src.name
		items = func() []*manga { return h.items }
	}
	type head struct {
		sub string
		all bool
	}
	headOf := live(func() head {
		if h == nil {
			if n := len(items()); n <= searchLibraryMax {
				return head{sub: m.BrowseResultCount(n)}
			}
			return head{sub: m.BrowseResultCountMore(searchLibraryMax)}
		}
		switch h.state {
		case searchOK:
			if h.more {
				return head{m.BrowseResultCountMore(len(h.items)), true}
			}
			return head{m.BrowseResultCount(len(h.items)), true}
		case searchWait:
			return head{sub: m.BrowseSearching()}
		}
		return head{}
	})
	type body struct{ state, n int }
	bodyOf := live(func() body {
		if h == nil {
			return body{searchOK, min(len(items()), searchLibraryMax)}
		}
		return body{h.state, len(h.items)}
	})
	type card struct {
		item *manga
		mark cardMark
		meta string
	}
	cardAt := func(k int) func() card {
		return live(func() card {
			list := items()
			if k >= len(list) {
				return card{}
			}
			item := list[k]
			if h == nil {
				meta := m.BrowseFinished()
				if item.unread > 0 {
					meta = m.BrowseUnreadCount(item.unread)
				}
				return card{item: item, meta: meta}
			}
			return card{item, a.cardMarkOf(item, h.inLib[item.id]), detailStatusLabel(m, h.status[item.id])}
		})
	}
	ui.Column().Style(style.Padding(16, 0, 0, 0)).Children(func() {
		ui.Column().Style(style.Padding(0, shelfRight, 0, pageLeft)).Children(func() {
			ui.DynamicOn(headOf, func(hd head) {
				var right func()
				if hd.all {
					src := h.src
					right = func() {
						all := ui.ButtonBase().Label(m.BrowseViewAllIn(name)).Style(
							style.Height(28), style.Padding(0, 4), style.Gap(2), style.Align(style.Center),
							style.TextColor(style.Palette.TextMuted),
						).Children(func() {
							ui.Text(m.BrowseViewAll()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
						})
						allHov := ui.NewSignal(false)
						all.OnHover(allHov.Set)
						all.Children(func() {
							animIcon(iconChevronRight, 14, iconAnimOpts{Hovered: allHov.Get, Color: style.Palette.TextMuted})
						})
						all.OnClick(act(func() {
							a.goTo(sectionBrowse)
							a.openSource(src, backend.Popular)
							a.searchSource(a.browse.open, s.q)
						}))
					}
				}
				sectionHead(name, hd.sub, right).Label(name)
			})
		})
		a.coverStrip(strip, name, name, func() {
			t := ui.Untrack(c.Theme)
			ui.DynamicOn(bodyOf, func(b body) {
				switch b.state {
				case searchOK:
					for k := range b.n {
						stripTile(func() {
							ui.DynamicOn(cardAt(k), func(cd card) {
								if cd.item != nil {
									a.coverCard(cd.item, slot, cd.mark, cd.meta, 1)
								}
							})
						})
					}
				case searchWait:
					for range 8 {
						ui.Column().IgnoreInput(true).Style(style.Width(stripTileW), style.NoShrink(true), style.Gap(10)).Children(func() {
							ui.Box().Style(style.Height(stripCoverH), style.Radius(coverR), style.Background(fillColor(t)))
							ui.Box().Style(style.Width(90), style.Height(12), style.Radius(6), style.Background(fillColor(t)))
						})
					}
				}
			})
		})
	})
}

// searchFailedRow 是页尾的一行失败图源：不让出错的源在结果中间占一整段。
func (a *app) searchFailedRow(s *search, h *searchHit, first bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	top := float32(0)
	if first {
		top = 24
	}
	ui.Column().Style(style.Padding(top, shelfRight, 0, pageLeft)).Children(func() {
		ui.Row().Style(style.Height(44), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Text(h.src.name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
			if h.err != nil {
				ui.Text(h.err(m)).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.SingleLine(true), style.MinWidth(0))
			}
			softButton(m.CommonRetry()).Key("retry-source").Label(m.BrowseRetrySource(h.src.name)).
				OnClick(act(func() { a.retrySearch(s, h) }))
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
