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

// Limit concurrency across successive queries so the server does not fetch too many sites at once. Start with one search per source;
// whole-source migration sends requests to one destination, so it runs those searches serially.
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
	// A new round cancels the previous context so queued requests do not start. Retries share the current round's slots.
	ctx    context.Context
	cancel context.CancelFunc
	slots  chan struct{}
	hits   []*searchHit
	order  []*searchHit
	lang   langFilter
	list   legacyListState
	bar    pageBar
	lib    stripState // Horizontal scroll position of the library hits row.
}

// Cap library results in a single row; refine the query to see more specific matches.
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
		// Replacing the results that opened Similar must not make Search its own back target.
		if p := a.similar; a.section == sectionSimilar && p != nil && p.from == sectionSearch {
			p.from = s.back
		}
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
	a.pruneStrays()
	s.ctx, s.cancel = context.WithCancel(a.sessionCtx)
	if s.slots == nil {
		s.slots = make(chan struct{}, searchParallel)
	}
	s.list.ScrollTo(0, style.Start)
	if b := a.openBrowse(); !b.srcState.loaded {
		a.loadSources() // Resubmitting retries a previously failed source-directory load.
	}
	a.searchSources(s)
}

// sourcesFailed reports when a search is waiting for a source directory whose load failed.
func (a *app) sourcesFailed(s *search) bool {
	b := a.browse
	return s.pending && b != nil && b.srcState.err != nil && !b.srcState.loading
}

func (a *app) clearSearch() {
	a.searchInput = ""
	if a.search != nil {
		a.search.gen++
		if a.search.cancel != nil {
			a.search.cancel()
			a.search.cancel = nil
		}
	}
	if a.section == sectionSearch && a.search != nil {
		a.section = a.search.back
		if a.section == "" {
			a.section = sectionLib
		}
	}
	if s := a.search; s != nil {
		s.q, s.hits, s.order, s.pending, s.lib = "", nil, nil, false, stripState{}
		a.pruneStrays()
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

// queueSearch holds a slot until the transport actually returns, even if the
// user has canceled the query. A result can also be canceled while queued for UI delivery.
func (a *app) queueSearch(ctx context.Context, slots chan struct{}, run func() func()) {
	if ctx == nil || slots == nil || ctx.Err() != nil {
		return
	}
	a.later(func() func() {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return nil
		}
		// Acquiring a slot and cancellation can become ready together.
		if ctx.Err() != nil {
			return nil
		}
		apply := run()
		if apply == nil {
			return nil
		}
		return func() {
			if ctx.Err() == nil {
				apply()
			}
		}
	})
}

func (a *app) searchOne(s *search, h *searchHit) {
	sess, round, timeout := a.conn, s.ctx, searchWaitFor
	query := backend.BrowseQuery{Source: h.src.id, Listing: backend.Search, Query: s.q}
	a.queueSearch(round, s.slots, func() func() {
		ctx, cancel := context.WithTimeout(round, timeout)
		defer cancel()
		r, err := sess.Browse(ctx, query)
		return func() { a.searchDone(s, h, r, err) }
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

// retrySearch moves a failed source back to the waiting list. Its placeholder and results appear above the footer's failure rows.
func (a *app) retrySearch(s *search, h *searchHit) {
	if s == nil || s != a.search || h == nil || h.state != searchFail || !slices.Contains(s.hits, h) {
		return
	}
	h.state, h.err, h.items, h.stripState = searchWait, nil, nil, stripState{}
	s.order = slices.DeleteFunc(s.order, func(o *searchHit) bool { return o == h })
	a.searchOne(s, h)
}

func (s *search) shown() (groups []*searchHit, waiting int, none []string) {
	groups, waiting, noneHits := s.shownHits()
	for _, h := range noneHits {
		none = append(none, h.src.name)
	}
	return groups, waiting, none
}

func (s *search) shownHits() (groups []*searchHit, waiting int, none []*searchHit) {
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
			none = append(none, h)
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

// searchListRow holds stable row identity and placement data. MyGo remounts a row when its value changes; its content has separate bindings.
type searchListRow struct {
	key   string // Key source groups by source ID so changing result order does not remount them.
	kind  uint8  // 0=header, 1=library, 2=source group, 3=footer, 4=failed source.
	hit   *searchHit
	first bool // First failed row, separated from the results above.
	gen   int  // Scope result rows to one search round.
}

type searchResults struct {
	groups, none []*searchHit
	waiting      int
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

	// Share a single pass over sources and library hits across the mounted
	// rows. Only the individual covers need to react to image arrivals.
	results := ui.NewMemoFunc(func() searchResults {
		contentEpoch.Get()
		groups, waiting, none := s.shownHits()
		return searchResults{groups, none, waiting}
	}, nil) // A hit can change state without changing its pointer.
	library := ui.NewMemoFunc(func() []*manga {
		contentEpoch.Get()
		return a.libraryHits(s.q, searchLibraryMax+1) // One extra hit detects truncation.
	}, slices.Equal)
	rowsMemo := ui.NewMemoFunc(func() []searchListRow {
		groups := results.Get().groups
		out := make([]searchListRow, 0, 3+len(groups))
		out = append(out, searchListRow{key: "head", kind: 0})
		out = append(out, searchListRow{key: "lib", kind: 1, gen: s.gen})
		var failed []searchListRow
		for _, h := range groups {
			if h.state == searchFail {
				failed = append(failed, searchListRow{key: "fail:" + h.src.id, kind: 4, gen: s.gen, hit: h, first: len(failed) == 0})
				continue
			}
			out = append(out, searchListRow{key: "src:" + h.src.id, kind: 2, gen: s.gen, hit: h})
		}
		out = append(out, failed...)
		out = append(out, searchListRow{key: "foot", kind: 3, gen: s.gen})
		return out
	}, slices.Equal)

	ui.Box().Style(style.Grow(1)).Children(func() {
		// Never match a source or footer to the previous query.
		type rowKey struct {
			gen int
			key string
		}
		list := ui.List(rowsMemo.Get, func(r searchListRow) rowKey { return rowKey{r.gen, r.key} }, func(r searchListRow, _ ui.ListRow) {
			switch r.kind {
			case 0:
				ui.Column().Style(style.Padding(a.pagePad(shelfTop, shelfRight, 12, 0)), style.Gap(14)).Children(func() {
					ui.Text(live(func() string { return m.BrowseSearchTitle(s.q) })).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
					s.bar.inFlow(&s.list, "search-ctrl", func() { a.searchStatus(s, results.Get) }, func() { a.searchLang(s, false) })
				})
			case 1:
				ui.DynamicOn(func() bool { return len(library.Get()) > 0 }, func(found bool) {
					if found {
						a.searchGroup(s, nil, library.Get)
					}
				})
			case 3:
				ui.Column().Style(style.Padding(a.pagePad(20, shelfRight, 64, 0))).Children(func() {
					type footer struct {
						text                 string
						failed, empty, admin bool
					}
					ui.DynamicOn(func() footer {
						r := results.Get()
						switch {
						case len(r.none) > 0:
							none := make([]string, len(r.none))
							for i, h := range r.none {
								none[i] = h.src.displayName(m)
							}
							return footer{text: m.BrowseNoResults(strings.Join(none, m.BrowseListSeparator()))}
						case a.sourcesFailed(s):
							return footer{failed: true, text: a.browse.srcState.err(m)}
						case a.browse != nil && a.browse.srcState.loaded && len(a.browse.sources) == 0 && len(r.groups) == 0 && len(library.Get()) == 0:
							return footer{empty: true, admin: a.admin()}
						}
						return footer{}
					}, func(f footer) {
						switch {
						case f.failed:
							failBlock(f.text, act(a.loadSources)).Style(style.Margin(12, 0, 0, 0))
						case f.empty:
							ui.Column().Style(style.Gap(12), style.Align(style.Start)).Children(func() {
								if !f.admin {
									emptyBlock(m.BrowseSearchNoSources(), m.BrowseNoSourcesBodyUser())
									return
								}
								emptyBlock(m.BrowseSearchNoSources(), "")
								softButton(m.BrowseSearchOpenExtensions()).Key("search-no-sources").OnClick(act(func() {
									a.section = sectionBrowse
									if a.admin() && a.browse != nil {
										a.browse.tab = 1
										a.loadExtensions()
									}
								}))
							})
						case f.text != "":
							ui.Text(f.text).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Wrap(true))
						}
					})
				})
			case 4:
				a.searchFailedRow(s, r.hit, r.first)
			default:
				a.searchGroup(s, r.hit, func() []*manga { return r.hit.items })
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.MoveAnimation(ui.Animation{Duration: 300 * time.Millisecond, Ease: kitEaseOut})
		list.TrackScroll(scroll)
		s.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
	})
}

// searchGroup shows a result strip, with h == nil for library hits. The header stays in place above the horizontal list.
// The header, strip, and cards bind their own data. Other sources returning or unrelated notifications need not disturb this group's focus.
func (a *app) searchGroup(s *search, h *searchHit, items func() []*manga) {
	c := ui.Current()
	m := locales.In(c.Locale())
	strip, slot, name := &s.lib, "search:lib", m.BrowseLibrary()
	if h != nil {
		strip, slot, name = &h.stripState, "search:"+h.src.id, h.src.displayName(m)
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
		ui.Column().Style(style.Padding(a.pagePad(0, shelfRight, 0, 0))).Children(func() {
			ui.DynamicOn(headOf, func(hd head) {
				var right func()
				if hd.all {
					src := h.src
					right = func() {
						all := ui.ButtonBase().Label(m.BrowseViewAllIn(name)).Style(
							style.Height(28), style.Padding(0, 4), style.Gap(2), style.Align(style.Center), style.NoShrink(true),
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
							a.openSourceListing(src, backend.Search, s.q)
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
					var sweep coverSweep
					stripList(name, func() {
						for k := range b.n {
							stripTile(func() {
								ui.DynamicOn(cardAt(k), func(cd card) {
									if cd.item != nil {
										a.coverCard(cd.item, slot, cd.mark, cd.meta, 1, &sweep)
									}
								})
							})
						}
					})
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

// searchFailedRow puts a source failure in the footer rather than consuming a result strip.
func (a *app) searchFailedRow(s *search, h *searchHit, first bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	top := float32(0)
	if first {
		top = 24
	}
	ui.Column().Style(style.Padding(a.pagePad(top, shelfRight, 0, 0))).Children(func() {
		name := h.src.displayName(m)
		ui.Row().Style(style.Height(44), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Text(name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MaxWidth(220), style.NoShrink(true))
			if h.err != nil {
				ui.Text(h.err(m)).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
			}
			softButton(m.CommonRetry()).Key("retry-source").Label(m.BrowseRetrySource(name)).
				OnClick(act(func() { a.retrySearch(s, h) }))
		})
	})
}

func (a *app) searchStatus(s *search, results func() searchResults) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.MinWidth(0), style.Height(ctrlH), style.Gap(8), style.Align(style.Center), style.Overflow(style.Clip)).Children(func() {
		type status struct {
			text string
			busy bool
		}
		ui.DynamicOn(func() status {
			r := results()
			total := len(r.groups) + len(r.none)
			switch {
			case a.sourcesFailed(s):
				return status{text: m.BrowseSearchSourcesFailed()}
			case r.waiting > 0 || s.pending:
				return status{text: m.BrowseSearchProgress(total, r.waiting), busy: true}
			}
			return status{text: m.BrowseSearchComplete(total)}
		}, func(st status) {
			if st.busy {
				spinner().Style(style.Width(13), style.Height(13))
			}
			ui.Text(st.text).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
		})
	})
}

func (a *app) searchLang(s *search, island bool) {
	// Options follow the live source directory. This filters the source groups shown, not requests or library hits.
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
	a.floatIslandLive("search-island", stuck, func() { a.searchIsland(s) })
}

func (a *app) searchIsland(s *search) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Height(barBtn), style.Padding(0, 8, 0, 14), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Text(live(func() string { return m.BrowseSearchTitle(s.q) })).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MaxWidth(220))
		ui.Show(func() bool {
			contentEpoch.Get()
			_, waiting, _ := s.shownHits()
			return waiting > 0 || s.pending
		}, func() {
			spinner().Style(style.Width(13), style.Height(13))
		})
	})
	a.searchLang(s, true)
	islandBackToTop(func() { s.bar.scrollTop(&s.list) })
}
