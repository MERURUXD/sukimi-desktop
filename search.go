package main

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// sectionSearch 是侧栏搜索的结果页。不在侧栏的导航项里，进来时导航项都不选中。
const sectionSearch = "search"

// 每个图源搜一次都要服务端去外部网站抓，同时只搜这么几个；每个最多等 searchWaitFor。
const searchParallel = 3

var searchWaitFor = 10 * time.Second

// 搜索各图源的状态
const (
	searchWait = iota
	searchOK
	searchNone
	searchFail
)

// searchHit 是一个图源的搜索结果。
type searchHit struct {
	src   source
	state int
	items []*manga
	meta  map[int]string // 卡片下面那行：连载状态
	inLib map[int]bool
	more  bool // 不止这一页，「查看全部」进图源里看
	err   string
}

// search 是搜索结果页：书库里的在最前，之后每个图源一组，先回来的先显示。
type search struct {
	q       string // 搜的词
	back    string // 从哪一栏进来的，清除搜索时回去
	gen     int
	pending bool // 图源列表还没取到，取到再搜
	hits    []*searchHit
	order   []*searchHit // 回来的先后，「还在找」的排在后面
	lang    string
	list    ui.ListState
	ctrlY   float32
}

// startSearch 用侧栏框里的词搜所有图源。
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
		a.detail = nil
	}
	s.q, s.hits, s.order, s.pending = q, nil, nil, true
	s.gen++
	s.list.ScrollTo(0, ui.Start)
	a.openBrowse()
	a.searchSources(s)
}

// clearSearch 清掉侧栏框里的词，回到进来之前那一栏。
func (a *app) clearSearch() {
	a.searchInput = ""
	if a.section == sectionSearch && a.search != nil {
		a.section = a.search.back
		if a.section == "" {
			a.section = sectionLib
		}
	}
}

// searchSources 在图源列表到了之后给每个图源排一次搜索。
func (a *app) searchSources(s *search) {
	b := a.browse
	if !s.pending || b == nil || !b.srcState.loaded {
		return
	}
	s.pending = false
	gen, q := s.gen, s.q
	slots := make(chan struct{}, searchParallel)
	for _, src := range b.sources {
		h := &searchHit{src: src, meta: map[int]string{}, inLib: map[int]bool{}}
		s.hits = append(s.hits, h)
		sess, ctx := a.session, a.sessionCtx
		a.later(func() func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(ctx, searchWaitFor)
			defer cancel()
			r, err := api.FetchSourceManga(ctx, sess, src.id, api.FetchSourceMangaTypeSearch, 1, &q)
			return func() {
				if gen != s.gen {
					return
				}
				a.searchDone(s, h, r, err)
			}
		})
	}
}

func (a *app) searchDone(s *search, h *searchHit, r *api.FetchSourceMangaResponse, err error) {
	s.order = append(s.order, h)
	switch {
	case err != nil && ctxTimedOut(err):
		h.state, h.err = searchFail, "出错：图源 "+strconv.Itoa(int(searchWaitFor.Seconds()))+" 秒没有回应"
	case err != nil:
		h.state, h.err = searchFail, "出错："+err.Error()
	case len(r.FetchSourceManga.Mangas) == 0:
		h.state = searchNone
	default:
		h.state, h.more = searchOK, r.FetchSourceManga.HasNextPage
		for _, n := range r.FetchSourceManga.Mangas {
			m := a.mangaRef(n.Id, n.Title, deref(n.ThumbnailUrl))
			h.items = append(h.items, m)
			h.inLib[n.Id] = n.User.InLibrary
			h.meta[n.Id] = mangaStatus[n.Status]
		}
	}
}

func ctxTimedOut(err error) bool {
	return strings.Contains(err.Error(), context.DeadlineExceeded.Error())
}

// retrySearch 只重搜这一个图源。
func (a *app) retrySearch(s *search, h *searchHit) {
	h.state, h.err, h.items = searchWait, "", nil
	s.order = slices.DeleteFunc(s.order, func(x *searchHit) bool { return x == h })
	gen, q, src := s.gen, s.q, h.src
	sess, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		ctx, cancel := context.WithTimeout(ctx, searchWaitFor)
		defer cancel()
		r, err := api.FetchSourceManga(ctx, sess, src.id, api.FetchSourceMangaTypeSearch, 1, &q)
		return func() {
			if gen == s.gen {
				a.searchDone(s, h, r, err)
			}
		}
	})
}

// shown 是按语言筛过、按回来先后排的图源：有结果的、失败的在前（先回来的先显示），还在找的在后；
// 没结果的不成组，只在页尾列名字。
func (s *search) shown() (groups []*searchHit, waiting int, none []string) {
	pass := func(h *searchHit) bool {
		g := langGroup(h.src.lang)
		return s.lang == "" || g == s.lang || g == "all"
	}
	for _, h := range s.order {
		if !pass(h) {
			continue
		}
		if h.state == searchNone {
			none = append(none, h.src.name)
		} else {
			groups = append(groups, h)
		}
	}
	for _, h := range s.hits {
		if pass(h) && h.state == searchWait {
			groups = append(groups, h)
			waiting++
		}
	}
	return groups, waiting, none
}

// libraryHits 是书库里书名或作者对得上的，最多 6 部。
func (a *app) libraryHits(q string) []*manga {
	q = strings.ToLower(q)
	var out []*manga
	for _, m := range a.mangas {
		if strings.Contains(m.search, q) {
			out = append(out, m)
			if len(out) == 6 {
				break
			}
		}
	}
	return out
}

var iconChevronRight = iconChevron

// searchView 整页一个列表：第 0 行标题和控件的位置，然后书库里那组、各图源各一组，最后是没结果的图源。
func (a *app) searchView(c *ui.Context) {
	s, t := a.search, c.Theme()
	if s == nil {
		a.section = sectionLib
		return
	}
	a.searchSources(s)
	lib := a.libraryHits(s.q)
	groups, _, none := s.shown()
	n := 1 + 1 + len(groups) + 1
	ui.List(c, &s.list, n, func(i int) {
		switch {
		case i == 0:
			ui.Column(c).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(14).Children(func() {
				ui.Text(c, "搜索「"+s.q+"」").FontSize(30).Bold().SingleLine()
				s.ctrlY = ui.Box(c).Height(barH - 2*shelfPad).Bounds().Y
			})
		case i == 1:
			if len(lib) > 0 {
				a.searchGroup(c, s, nil, lib)
			}
		case i == n-1:
			ui.Column(c).Padding(36, shelfRight, 64, pageLeft).Children(func() {
				switch {
				case len(none) > 0:
					ui.Text(c, "没有结果："+strings.Join(none, "、")).FontSize(13).TextColor(t.TextMuted).Wrap()
				case s.pending && a.browse != nil && a.browse.srcState.err != "":
					ui.Text(c, a.browse.srcState.err).FontSize(13).Wrap()
				}
			})
		default:
			a.searchGroup(c, s, groups[i-2], nil)
		}
	}).Grow(1)
}

// searchGroup 是一个图源（h 为 nil 时是书库里）的一组：头行、一行最多 6 个结果，或骨架、失败和重试。
func (a *app) searchGroup(c *ui.Context, s *search, h *searchHit, lib []*manga) {
	t := c.Theme()
	name, sub := "书库里", strconv.Itoa(len(lib))+" 部"
	if h != nil {
		name = h.src.name
		switch h.state {
		case searchOK:
			sub = strconv.Itoa(len(h.items)) + " 部"
			if h.more {
				sub = strconv.Itoa(len(h.items)) + "+ 部"
			}
		case searchWait:
			sub = "还在找…"
		default:
			sub = ""
		}
	}
	ui.Column(c).Padding(28, shelfRight, 0, pageLeft).Gap(10).Children(func() {
		ui.Row(c).Height(28).Gap(10).AlignItems(ui.Center).Children(func() {
			if h == nil {
				ui.Box(c).Size(24, 24).Radius(6).Background(t.Text)
			} else {
				a.iconTile(c, h.src.icon, h.src.name, 24, 6)
			}
			ui.Text(c, name).FontSize(16).FontWeight(600).SingleLine()
			ui.Text(c, sub).FontSize(13).TextColor(t.TextMuted).SingleLine()
			ui.Spacer(c)
			if h != nil && h.state == searchOK && (h.more || len(h.items) > 6) {
				all := ui.ButtonBase(c).Label("在 "+name+" 里查看全部").Height(28).Padding(0, 4).Gap(2).AlignItems(ui.Center).
					TextColor(t.TextMuted).Children(func() {
					ui.Text(c, "查看全部").FontSize(13).TextColor(t.TextMuted)
					ui.Icon(c, iconChevronRight).Size(14, 14)
				})
				all.OnClick(func() {
					a.section = sectionBrowse
					a.openSource(h.src, api.FetchSourceMangaTypePopular)
					a.searchSource(a.browse.open, s.q)
				})
			}
		})
		switch {
		case h == nil || h.state == searchOK:
			ui.Row(c).Gap(20).AlignItems(ui.Start).Children(func() {
				items := lib
				if h != nil {
					items = h.items
				}
				for k := range 6 {
					if k >= len(items) {
						ui.Box(c).Grow(1).Basis(0)
						continue
					}
					m := items[k]
					if h == nil {
						// 书库里那组不用「在书库」角标，下面一行是未读
						meta := "已读完"
						if m.unread > 0 {
							meta = strconv.Itoa(m.unread) + " 话未读"
						}
						a.coverCard(c, m, false, meta, 1)
						continue
					}
					a.coverCard(c, m, h.inLib[m.id] || a.mangaByID(m.id) != nil, h.meta[m.id], 1)
				}
			})
		case h.state == searchWait:
			// 骨架：封面和一条字的位置，不做呼吸动画
			ui.Row(c).Gap(20).IgnoreInput(true).Children(func() {
				for range 6 {
					ui.Column(c).Grow(1).Basis(0).Gap(10).Children(func() {
						ui.Box(c).AspectRatio(3.0 / 4).Radius(coverR).Background(fillColor(t))
						ui.Box(c).Width(90).Height(12).Radius(6).Background(fillColor(t))
					})
				}
			})
		default:
			ui.Row(c).Height(44).Gap(12).Padding(0, 4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, h.err).FontSize(13).TextColor(warnText(t)).SingleLine().MinWidth(0)
				if softButton(c, "重试").Label("重试 " + name).Clicked() {
					a.retrySearch(s, h)
				}
			})
		}
	})
}

// warnText 是搜索失败这类提示的字色，比主题的红柔和。
func warnText(t *ui.Theme) ui.Color {
	if t.Dark {
		return ui.Hex("#ff9f8f")
	}
	return ui.Hex("#b3261e")
}

func (a *app) searchBar(c *ui.Context) {
	s := a.search
	if s == nil || s.ctrlY == 0 {
		return
	}
	stuck := barStuck(&s.list, s.ctrlY)
	stickyBar(c, stuck, s.ctrlY, func() { a.searchControls(c, s, stuck) })
}

// searchControls：左边是还在找几个图源，右边按语言筛。
func (a *app) searchControls(c *ui.Context, s *search, stuck bool) {
	t := c.Theme()
	groups, waiting, none := s.shown()
	total := len(groups) + len(none)
	ui.Row(c).Grow(1).Gap(8).AlignItems(ui.Center).ClipX().Children(func() {
		status := ui.Row(c).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center)
		if stuck {
			status.Padding(0, 0, 0, 10)
		}
		status.Children(func() {
			text := "找完了 " + strconv.Itoa(total) + " 个图源"
			if waiting > 0 || s.pending {
				ui.Spinner(c).Size(13, 13)
				text = "在 " + strconv.Itoa(total) + " 个图源里找 · 还有 " + strconv.Itoa(waiting) + " 个没回来"
			}
			ui.Text(c, text).FontSize(13).TextColor(t.TextMuted).SingleLine().MinWidth(0)
		})
		var langs []string
		if b := a.browse; b != nil {
			langs = b.langsOf(0)
		}
		langChips(c, &s.lang, append([]string{""}, langs...))
	})
}
