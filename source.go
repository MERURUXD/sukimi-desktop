package main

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

	ui.Watch(live(func() int {
		epoch.Get()
		cols := max(p.cols, 1)
		n := 1 + (len(p.items)+cols-1)/cols + 1
		_, last := p.list.Visible()
		if p.more && !p.loading && p.err == nil && last >= n-3 {
			return n
		}
		return 0
	}), func(n, _ int) {
		if n > 0 {
			a.loadSourcePage(p, false)
		}
	})

	box.Children(func() {
		list := ui.List(rowsMemo.Get, func(r sourceListRow) int { return r.key }, func(r sourceListRow, _ ui.ListRow) {
			switch r.kind {
			case 0:
				ui.Column().Style(style.Padding(shelfTop, shelfRight, 20, pageLeft), style.Gap(14)).Children(func() {
					head := ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						ui.Box().Style(style.Width(ctrlH), style.Height(ctrlH), style.NoShrink(true))
						ui.Text(p.src.name).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true), style.MinWidth(0))
						note := languageName(m, langGroup(p.src.lang))
						if p.src.version != "" {
							note += " · v" + p.src.version
						}
						ui.Text(note).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Margin(6, 0, 0, 0))
					})
					if y := head.Bounds().Y; y > 0 {
						p.backY = y
					}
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
				ui.Row().Style(style.Gap(tileGapX), style.Padding(0, shelfRight, tileGapY, pageLeft), style.Align(style.Start)).Children(func() {
					ui.Dynamic(func() {
						epoch.Get()
						cols := max(r.cols, 1)
						for k := range cols {
							i := r.idx*cols + k
							if i >= len(p.items) {
								ui.Box().Style(style.Grow(1), style.Basis(0))
								continue
							}
							item := p.items[i]
							a.coverCard(item, "source", p.inLib[item.id] || a.mangaByID(item.id) != nil, "", 2)
						}
					})
				})
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.TrackScroll(scroll)
		p.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
		topEdgeScrimLive("source-scrim", func() bool { return p.bar.stuck(&p.list) })
	})
}

// slot 区分同一作品在同一页不同位置的卡片（搜索里书库组与图源组可能是同一个 *manga），供封面飞行定位。
func (a *app) coverCard(m *manga, slot string, inLib bool, meta string, lines int) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	inLibLive := live(func() bool {
		if a.removedLibrary[m.id] {
			return false
		}
		return inLib
	})
	a.wantCover(m)
	label := live(func() string {
		if inLibLive() {
			return msgs.BrowseCardInLibraryLabel(m.title)
		}
		return msgs.BrowseCardOpenLabel(m.title)
	})
	hov := ui.NewSignal(false)
	card := ui.Column().Key(m.id).Focusable().Label(label).Style(style.Gap(8), style.Grow(1), style.Basis(0), style.MinWidth(0))
	card.OnHover(hov.Set)
	menuOpen := a.rowMenuOpen("card" + strconv.Itoa(m.id))
	a.rowMenu(card, "card"+strconv.Itoa(m.id), msgs.CommonItemActions(m.title), func() []menuItem {
		return a.cardMenu(msgs, m, inLibLive())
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
			ui.Show(inLibLive, func() {
				ui.Row().Style(
					style.Position(style.Absolute), style.Left(8), style.Top(8), style.Height(22), style.Padding(0, 8), style.Gap(4), style.Radius(11), style.Align(style.Center),
					style.Background(style.RGBA(0, 0, 0, 0.5)), style.TextColor(style.Hex("#ffffff")),
				).Children(func() {
					ui.Icon(iconCheck).Style(style.Width(11), style.Height(11))
					ui.Text(msgs.BrowseInLibrary()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Hex("#ffffff")))
				})
			})
			ui.Show(func() bool { return !inLibLive() && (hover() || adding()) }, func() {
				add := ui.ButtonBase().Key("add-library").Label(msgs.BrowseAddToLibrary()).Tooltip(msgs.BrowseAddToLibrary()).Disabled(adding).Style(
					style.Position(style.Absolute), style.Right(8), style.Top(8), style.Width(30), style.Height(30), style.Radius(15),
					style.Align(style.Center), style.Justify(style.Center),
					style.Background(style.RGBA(0, 0, 0, 0.5)), style.TextColor(style.Hex("#ffffff")),
				)
				add.Children(func() {
					ui.Show(adding, func() { spinnerColored(style.Hex("#ffffff")).Style(style.Width(14), style.Height(14)) })
					ui.Show(func() bool { return !adding() }, func() {
						ui.Icon(iconPlus).Style(style.Width(14), style.Height(14))
					})
				})
				add.OnClick(act(func() { a.startLibraryAdd(m) }))
			})
		})
		getSh = liftCoverLive(cover, hover)
		a.flyingTo(m, false, slot, cover, getSh())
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
			style.Top(func() float32 {
				if p.backY > 0 {
					return p.backY + 2
				}
				return shelfTop + 2
			}),
			style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center),
			style.Opacity(func() float32 {
				if !p.bar.seen || kitPrefs().ReduceMotion {
					return 1
				}
				return clamp01((p.bar.ctrlY - edge) / 26)
			}),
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
		p.bar.scrollTop(&p.list)
		if p.search.Valid() {
			p.search.Focus()
		}
	}))
	a.islandSourceFilterButton(p)
	islandBackToTop(func() { p.bar.scrollTop(&p.list) })
}

func (a *app) sourceTabs(p *sourcePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Dynamic(func() {
		epoch.Get()
		tabs := p.tabs(m)
		if len(tabs) == 3 && tabs[1] == "" {
			sel := min(p.tab, 1)
			capsuleTabs(&sel, m.BrowseActionPopular(), m.BrowseSearchResultsTab()).Label(m.BrowseSourceList()).Style(style.NoShrink(true))
			ui.Watch(live(func() int { return sel }), func(idx, _ int) {
				want := idx * 2
				if want != p.tab {
					p.tab = want
					a.loadSourcePage(p, true)
					touch()
				}
			})
			return
		}
		sel := p.tab
		capsuleTabs(&sel, tabs...).Label(m.BrowseSourceList()).Style(style.NoShrink(true))
		ui.Watch(live(func() int { return sel }), func(idx, _ int) {
			if idx != p.tab {
				p.tab = idx
				a.loadSourcePage(p, true)
				touch()
			}
		})
		ui.Watch(live(func() int { return p.tab }), func(tab, _ int) {
			if tab != sel {
				sel = tab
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
