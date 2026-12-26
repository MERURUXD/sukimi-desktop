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

// Loading a listing can make the server fetch and store source entries without adding them to the library. That work can be slow or fail.
type sourcePage struct {
	src          source
	tab          int
	input        string
	searched     string
	searchActive bool
	filters      sourceFilterState
	filterInputs map[string]*string // Clear on panel open or reset so controls do not keep old draft pointers.
	filterMotion popMotion
	folders      folderPanel
	requestKey   string

	items     []*manga
	inLib     map[int]bool // Server-reported membership, including entries not yet in the local library list.
	page      int          // Pages start at 1; zero means none has loaded.
	more      bool
	loading   bool
	err       catalogError
	gen       int
	reqCancel context.CancelFunc

	list             legacyListState
	bar              pageBar
	search           ui.Element
	filterFromIsland bool
	filterGen        int // Bump when resetting the draft so filter controls rebuild with the new values.
	cols             int
	place            gridPlace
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
	if p.src.managed {
		tabs[0] = m.LocalShelfAll()
	}
	if p.src.latest {
		tabs = append(tabs, m.BrowseActionLatest())
	}
	if p.searchActive || p.searched != "" || len(p.filters.applied) > 0 {
		for len(tabs) < 2 {
			tabs = append(tabs, "") // Keep the second slot open so the tab index still matches the listing kind.
		}
		tabs = append(tabs, m.BrowseSearchResultsTab())
	}
	return tabs
}

func (p *sourcePage) cancelRequest() {
	if p != nil && p.reqCancel != nil {
		p.reqCancel()
		p.reqCancel = nil
	}
}

func (a *app) openSource(s source, kind backend.Listing) {
	p := &sourcePage{src: s}
	if kind == backend.Latest && s.latest {
		p.tab = 1
	}
	b := a.openBrowse()
	b.open.cancelRequest()
	if r := b.pins[s.id]; r != nil && r.listing == p.kind() && len(r.items) > 0 && !r.loading && time.Since(r.at) <= pinRowStale {
		// The pinned row holds the first page of this listing. Fetching it again would wait on the source, and could reorder
		// titles just after they are shown.
		_, p.requestKey = p.query()
		p.items, p.inLib, p.page, p.more = slices.Clone(r.items), maps.Clone(r.inLib), 1, r.more
		p.cols = tileCols(a.pageRoom(b.win.Width))
	}
	a.startSourceZoom(p, true)
	b.open = p
	if s.managed {
		a.reloadLocalRoots()
	}
	if p.page > 0 {
		a.pruneStrays()
		return
	}
	a.loadSourcePage(p, true)
}

func (p *sourcePage) query() (q backend.BrowseQuery, key string) {
	q = backend.BrowseQuery{Source: p.src.id, Listing: p.kind()}
	if q.Listing == backend.Search {
		q.Query, q.Filters = p.searched, maps.Clone(p.filters.applied)
	}
	keyData, _ := json.Marshal([]any{q.Source, q.Listing, q.Query, q.Filters})
	return q, string(keyData)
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
	if p == nil || p.src.id == localSetupID {
		return
	}
	q, key := p.query()
	fresh = fresh || key != p.requestKey
	if !fresh && (p.loading || p.page > 0 && !p.more) {
		return
	}
	if fresh {
		p.cancelRequest()
		p.gen++
		p.requestKey = key
		p.items, p.inLib, p.page, p.more, p.err = nil, map[int]bool{}, 0, false, nil
		p.list.ScrollTo(0, style.Start)
		a.pruneStrays()
	}
	if a.conn == nil || a.sessionCtx == nil {
		p.loading, p.err = false, locales.Messages.BrowseConnectBeforeBrowse
		return
	}
	gen, page := p.gen, p.page+1
	q.Cursor = strconv.Itoa(page)
	p.loading, p.err = true, nil
	p.cancelRequest()
	reqCtx, reqCancel := context.WithCancel(a.sessionCtx)
	p.reqCancel = reqCancel
	s := a.conn
	a.later(func() func() {
		defer reqCancel()
		ctx, cancel := context.WithTimeout(reqCtx, sourceTimeout)
		defer cancel()
		r, err := s.Browse(ctx, q)
		if errors.Is(err, backend.ErrIncomplete) {
			err = catalogError(locales.Messages.BrowseSourceResponseIncomplete)
		}
		return func() {
			if gen != p.gen {
				return
			}
			p.reqCancel = nil
			p.loading = false
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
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

// Source fetches can take several seconds, so let their requests use a longer timeout.
var sourceTimeout = 20 * time.Second

func (a *app) closeSource() {
	if a.browse != nil && a.browse.open != nil {
		a.startSourceZoom(a.browse.open, false)
		a.browse.open.cancelRequest()
		a.browse.open = nil
	}
	a.pruneStrays()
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

	room := a.listRoom(boxSize, winSize)
	rowW := a.rowRoom(room, tileCols)
	cells := glides[int]{}

	rowsMemo := ui.NewMemoFunc(func() []sourceListRow {
		epoch.Get()
		if w := room(); w > 0 {
			p.cols = tileCols(w)
		}
		cols := max(p.cols, 1)
		p.place.deal(cols, p.list.top()-1)
		nRows := (len(p.items) + cols - 1) / cols
		out := make([]sourceListRow, 0, 2+nRows)
		out = append(out, sourceListRow{key: 0, kind: 0})
		for r := range nRows {
			out = append(out, sourceListRow{key: p.place.key(r), kind: 1, idx: r, cols: cols})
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
				ui.Column().Style(style.Padding(a.pagePad(shelfTop, shelfRight, 20, 0)), style.Gap(14)).Children(func() {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						ui.Box().Style(style.Width(ctrlH), style.Height(ctrlH), style.NoShrink(true))
						name := ui.Text(p.src.name).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true), style.MinWidth(0))
						a.zoomingName(p.src.id, zoomHeader, name, fontPage, float32(style.Bold))
						ratingTag(m, p.src.rating)
						if p.src.managed {
							return
						}
						note := languageName(m, langGroup(p.src.lang))
						if p.src.version != "" {
							note += " · v" + p.src.version
						}
						ui.Text(note).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Margin(6, 0, 0, 0))
					})
					p.bar.inFlow(&p.list, "source-ctrl", func() { a.sourceTabs(p) }, func() { a.sourceTools(p) })
				})
			case 2:
				ui.Column().Style(style.Padding(a.pagePad(16, shelfRight, 64, 0)), style.Align(style.Center), style.Gap(12)).Children(func() {
					ui.Dynamic(func() {
						epoch.Get()
						switch {
						case p.src.managed && len(p.items) == 0 && p.err == nil && !p.loading && p.tab != 2:
							a.localEmpty(p, m)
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
				// Rebuild each cell from its own entry and library mark. Rebuilding the entire row on every touch
				// (such as a cover arrival or queue poll) would discard the focused card; see searchGroup.
				type card struct {
					item *manga
					mark cardMark
				}
				cols := max(r.cols, 1)
				a.pageRow(rowW, tileGapX, tileGapY, func() {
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
							card := a.coverCard(cd.item, sourceSlot, cd.mark, "", 2)
							cells.add(a, cd.item.id, card)
							a.riseWithZoom(card, cd.item, r.idx)
						})
					}
				})
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.TrackScroll(scroll)
		p.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
		p.list.first = func() int { f, _ := list.Visible(); return f }
		p.list.visible = func() (int, int) {
			f, e := list.Visible()
			if e > f {
				return f, e - 1
			}
			return -1, -1
		}
	})
}

// cardMark describes either an entry in the library or an uncollected entry linked to a library work.
// work names the linked work; these two states are mutually exclusive.
type cardMark struct {
	inLib bool
	work  string
}

// cardMarkOf combines the server's inLib flag with the local library list.
// It uses the existing a.shelfWorks projection without making a request. Without grouping support, only entry membership is shown.
func (a *app) cardMarkOf(m *manga, inLib bool) cardMark {
	if inLib || a.mangaByID(m.id) != nil {
		return cardMark{inLib: true}
	}
	if card := a.shelfWorks[m.id]; card != nil && card.work.multi() {
		return cardMark{work: card.title}
	}
	return cardMark{}
}

// slot distinguishes card positions for cover flights: a library search hit and a source hit can share a manga object.
func (a *app) coverCard(m *manga, slot string, mark cardMark, meta string, lines int) ui.Element {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	inLibLive := live(func() bool {
		if a.removedLibrary[m.id] {
			return false
		}
		return mark.inLib
	})
	// Badges and accessibility labels describe the source entry. Library actions can target its work when a work editor is available.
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
	card := accessibleWorkCard(label).Key(m.id).Style(style.Gap(8), style.Grow(1), style.Basis(0), style.MinWidth(0))
	card.OnHover(hov.Set)
	menuOpen := a.rowMenuOpen("card" + strconv.Itoa(m.id))
	a.rowMenu(card, "card"+strconv.Itoa(m.id), msgs.CommonItemActions(m.title), func() []menuItem {
		return a.cardMenu(msgs, m, workInLibrary())
	})
	hover := func() bool { return hov.Get() || card.FocusWithin() || menuOpen() }
	_, addingNow := a.addingPhase(m)
	adding := live(func() bool { _, on := a.addingPhase(m); return on })
	_ = addingNow

	badges := func() {
		ui.Show(inLibLive, func() { cardMarkBadge(msgs.BrowseInLibrary(), "", iconCheck) })
		if mark.work != "" {
			cardMarkBadge(msgs.WorkLinked(), msgs.BrowseLinkedWork(mark.work), iconVersions)
		}
	}
	var coverEl ui.Element
	var getSh func() coverShadow
	card.Children(func() {
		cover := ui.Box().Style(style.AspectRatio(3.0/4), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
		coverEl = cover
		cover.Children(func() {
			a.coverArtGrid(cover, m, hover, "", func() bool { return !hover() })
			ui.Show(live(func() bool {
				return a.cover(m) == nil && !a.coverLoading(m) && len([]rune(m.title)) > 0
			}), func() {
				ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text(string([]rune(m.title)[0])).Style(style.FontSize(fontPage), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.Opacity(0.4))
				})
			})
			badges()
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
		a.zoomingCover(m, slot, cover, getSh, badges)
		a.registerFocusTarget(detailFocusKey(a.section, slot), detailFocusGroup(a.section), card)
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
	return card
}

// cardMarkBadge sits at the cover's top left. Its background keeps the label legible on light art; a nonempty tip adds a tooltip.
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
		if p.folders.open && p.folders.island != on {
			p.folders.open = false
			touch()
		}
		if p.filters.editing && p.filterFromIsland != on {
			p.cancelSourceFilters()
			touch()
		}
	})
	// Do not wait for the list to report row 0: it has no visible rows before its first layout, and nothing would check again
	// while the page is too short to scroll.
	ui.Show(func() bool { return !stuck() }, func() {
		backHov := ui.NewSignal(false)
		back := glassButton(ui.ButtonBase().Key("source-back").Label(m.BrowseSourceBack()).Tooltip(m.BrowseSourceBackShortcut(backKeyName)).Style(
			style.Position(style.Absolute), style.Left(a.pageLeft),
			// Scroll this control with the header's title row.
			style.Top(func() float32 { return shelfTop + 2 - p.list.state().Y() }),
			style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center),
			style.Opacity(p.bar.fade),
		), ui.Untrack(c.Theme), false)
		back.OnHover(backHov.Set)
		back.Children(func() { animIcon(iconBack, 16, iconAnimOpts{Hovered: backHov.Get}) })
		back.OnClick(act(a.closeSource))
	})
	a.floatIslandLive("source-island", stuck, func() { a.sourceIsland(p) })
}

func (a *app) sourceIsland(p *sourcePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	barIcon(m.BrowseSourceBack(), iconBack, 16, false).Tooltip(m.BrowseSourceBackShortcut(backKeyName)).OnClick(act(a.closeSource))
	name := ui.Text(p.src.name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MaxWidth(180), style.Margin(0, 2, 0, 4))
	a.zoomingName(p.src.id, zoomIsland, name, fontBody, 600)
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
	if p.src.managed {
		a.folderButton(p, true)
	} else {
		a.islandSourceFilterButton(p)
	}
	islandBackToTop(func() { p.bar.scrollTop(&p.list) })
}

func (a *app) sourceTabs(p *sourcePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	// Rebuild only when the labels change. Rebuilding on epoch would tear down the control before its selection writes back.
	ui.DynamicOn(live(func() string { return strings.Join(p.tabs(m), "\x00") }), func(string) {
		tabs := p.tabs(m)
		if p.src.managed && len(tabs) == 1 {
			a.localSummary(m)
			return
		}
		// Map the selection to and from p.tab. Without Latest, the second visible segment is Search Results (p.tab 2).
		// Search submissions and sticky-menu actions set p.tab directly, so the segment must also follow changes in that direction.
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
	in := searchReveal(&p.input, searchRevealOpts{Label: m.BrowseSearchInSource(p.src.name), Submitted: true}, func() {
		if p.src.managed {
			a.folderButton(p, false)
			return
		}
		a.sourceFilterButton(p)
		ui.Show(a.admin, func() {
			iconPill(m.BrowseSourceSettings(), iconSettings2).Style(style.Width(ctrlH), style.Height(ctrlH), style.NoShrink(true)).
				OnClick(act(func() {
					a.openSourcePreferences(p.src.id)
					a.prefsOpen = true
				}))
		})
	})
	in.Ref(&p.search)
	p.bar.claimSearch(&p.list, in)
	in.OnSubmit(act(func() { a.searchSource(p, p.input) }))
}

func (a *app) cardMenu(msgs locales.Messages, m *manga, inLib bool) []menuItem {
	items := []menuItem{detailItem(msgs.BrowseOpenDetails(), func() { a.openDetailFrom(m, a.section) })}
	if !inLib {
		items = append(items, menuItem{label: msgs.BrowseAddToLibrary(), icon: iconPlus, do: func() { a.startLibraryAdd(m) }})
	}
	items = append(items, menuItem{separator: true})
	items = append(items, a.shelfItems(shelfTargets{ids: []int{m.id}})...)
	if !inLib {
		return items
	}
	return append(items, menuItem{separator: true},
		a.removeItem([]int{m.id}, msgs.BrowseRemoveFromLibrary(), msgs.BrowseConfirmRemoveFromLibrary()))
}
