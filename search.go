package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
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

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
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
	s.list.ScrollTo(0, nil)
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

func (a *app) searchView() {
	unported("search.go:app.searchView")
}

func (a *app) searchGroup(s *search, h *searchHit, lib []*manga) {
	unported("search.go:app.searchGroup")
}

func (a *app) searchStatus(s *search) {
	unported("search.go:app.searchStatus")
}

func (a *app) searchLang(s *search, island bool) {
	var langs []langCount
	if b := a.browse; b != nil {
		langs = b.sourceLangs()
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
	stuck := s.bar.stuck(&s.list)
	if s.lang.open && s.lang.fromIsland != stuck {
		s.lang.open = false
	}
	floatIsland("search-island", stuck, func() { a.searchIsland(s) })
}

func (a *app) searchIsland(s *search) {
	unported("search.go:app.searchIsland")
}
