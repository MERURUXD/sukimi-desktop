package app

import (
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const historyPage = 60

type read struct {
	id, manga       int
	title, cover    string
	source          string
	name            string
	pages, lastPage int // Zero pages means the server has not counted them; lastPage is zero-based.
	done            bool
	at              int64 // Unix seconds.
	hidden          bool
}

type history struct {
	rows        []read // Newest first in server order, including hidden entries.
	more        bool
	next        string // Cursor for the next page.
	loading     bool
	err         catalogError
	errNext     bool
	gen         int
	seg         int
	query       string
	list        legacyListState
	lines       []feedLine
	place       feedPlace
	bar         pageBar
	marks       bookmarkPage // Page bookmarks, the other thing this page shows.
	search      ui.Element
	opening     int
	hiding      bool
	pendingUndo []int
	stale       bool

	rev   int
	built historyBuild
}

type historyBuild struct {
	rev, seg int
	marksRev int
	query    string
	today    string
	days     []historyGroup
	shown    int
}

type historyGroup struct {
	date    time.Time
	entries []historyEntry
}

type historyEntry struct {
	r    *read
	more int // Excludes hidden chapters.
}

type historyListRow struct {
	key  string
	kind uint8 // 0=head 1=day 2=entries 3=foot 4=bookmark group 5=bookmarks
	line feedLine
}

func (a *app) openHistory() *history {
	if a.history != nil {
		if a.history.stale && !a.history.loading {
			a.loadHistory(a.history, false)
		}
		return a.history
	}
	h := &history{}
	a.history = h
	a.loadHistory(h, false)
	a.showHistorySnap(h)
	return h
}

// loadHistory starts from the beginning when next is false, or continues from the saved cursor.
func (a *app) loadHistory(h *history, next bool) {
	if !next {
		h.gen++
		h.stale = false
	}
	gen := h.gen
	h.loading = true
	s, ctx := a.conn, a.sessionCtx
	cursor := ""
	if next {
		cursor = h.next
	}
	a.later(func() func() {
		page, err := s.History(ctx, backend.ReadsQuery{Cursor: cursor, Limit: historyPage})
		return func() {
			if gen != h.gen {
				return
			}
			h.loading = false
			if err != nil {
				h.err = detailOf(err)
				h.errNext = next
				return
			}
			h.err = nil
			h.errNext = false
			rows := make([]read, 0, len(page.Items))
			for _, n := range page.Items {
				x := read{
					id: n.Chapter.ID, manga: n.Manga.ID, title: n.Manga.Title, cover: n.Manga.Cover, source: n.Manga.SourceID, name: n.Chapter.Name,
					pages: n.Chapter.Pages, lastPage: n.Chapter.LastPage, done: n.Chapter.Read, at: n.Chapter.LastReadAt,
					hidden: !home.Visible(n.Chapter.LastReadAt, n.Chapter.HiddenAt),
				}
				rows = append(rows, x)
			}
			if next {
				h.rows = append(h.rows, rows...)
			} else {
				h.rows = rows
			}
			h.next = page.Next
			h.more = page.Next != ""
			h.rev++
			if !next {
				a.saveHistorySnap(h)
			}
		}
	})
}

// build keeps only the last-read chapter of each manga on each day, matching the web client and Mihon.
func (h *history) build(now time.Time) historyBuild {
	return h.buildWorks(now, 0, func(id int) int { return id })
}

func (a *app) buildHistory(h *history) historyBuild {
	return h.buildWorks(a.now, a.marks.rev, a.personalRepresentative)
}

func (h *history) buildWorks(now time.Time, marksRev int, representative func(int) int) historyBuild {
	q := strings.ToLower(strings.TrimSpace(h.query))
	today := now.Format(time.DateOnly)
	b := h.built
	if b.today != "" && b.rev == h.rev && b.seg == h.seg && b.marksRev == marksRev && b.query == q && b.today == today {
		return b
	}
	b = historyBuild{rev: h.rev, seg: h.seg, marksRev: marksRev, query: q, today: today}
	// day == -1 means the newest entry for this work and day was filtered out, so do not count older chapters for it.
	type at struct{ day, entry int }
	seen := map[string]at{}
	for i := range h.rows {
		r := &h.rows[i]
		if r.hidden {
			continue
		}
		d := localDay(time.Unix(r.at, 0).In(now.Location()))
		key := d.Format(time.DateOnly) + "#" + strconv.Itoa(representative(r.manga))
		if p, ok := seen[key]; ok {
			if p.day >= 0 {
				b.days[p.day].entries[p.entry].more++
			}
			continue
		}
		if h.seg == 1 && r.done || q != "" && !strings.Contains(strings.ToLower(r.title), q) {
			seen[key] = at{-1, -1}
			continue
		}
		if n := len(b.days); n == 0 || !b.days[n-1].date.Equal(d) {
			b.days = append(b.days, historyGroup{date: d})
		}
		g := &b.days[len(b.days)-1]
		seen[key] = at{len(b.days) - 1, len(g.entries)}
		g.entries = append(g.entries, historyEntry{r: r})
		b.shown++
	}
	h.built = b
	return b
}

func readStat(m locales.Messages, r *read) string {
	switch {
	case r.done:
		return m.HistoryFinished()
	case r.pages > 0:
		return m.HistoryReadProgress(min(r.lastPage+1, r.pages), r.pages)
	}
	return m.HistoryReadPage(r.lastPage + 1)
}

// readFraction is the share reached in this chapter. An unknown page count returns zero and shows only the ring track.
func readFraction(r *read) float32 {
	if r.pages <= 0 {
		return 0
	}
	return min(float32(r.lastPage+1)/float32(r.pages), 1)
}

const (
	ringStroke = 3
	ringBox    = ctrlH + 2*(ringStroke+1) // Leave a one-unit gap between the ring and the button.
)

// resumeRing wraps the usual round glass button in a progress ring, clockwise from 12 o'clock.
// Return the button itself so callers can attach tooltips and click handlers as usual.
func resumeRing(label string, frac float32, icon *ui.SVG) ui.Element {
	var btn ui.Element
	ui.Box().Style(style.Width(ringBox), style.Height(ringBox), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).
		Draw(func(p *ui.Painter, r ui.Rect) {
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			rad := r.W/2 - ringStroke/2
			p.StrokePath(ringPath(cx, cy, rad), ringStroke, style.Palette.Text.Alpha(0.12))
			if frac > 0 {
				p.StrokePath(ringPath(cx, cy, rad).Trim(0, frac), ringStroke, style.Palette.Text)
			}
		}).
		Children(func() { btn = iconPill(label, icon) })
	return btn
}

// ringPath traces a full circle clockwise from 12 o'clock (Path.Circle starts at 3), so Trim measures progress from the top.
func ringPath(cx, cy, r float32) *ui.Path {
	const k = 0.5522847498
	var p ui.Path
	p.MoveTo(cx, cy-r)
	p.CubeTo(cx+r*k, cy-r, cx+r, cy-r*k, cx+r, cy)
	p.CubeTo(cx+r, cy+r*k, cx+r*k, cy+r, cx, cy+r)
	p.CubeTo(cx-r*k, cy+r, cx-r, cy+r*k, cx-r, cy)
	p.CubeTo(cx-r, cy-r*k, cx-r*k, cy-r, cx, cy-r)
	return &p
}

func faintText(t *ui.Theme) style.Color {
	f := t.TextMuted
	f.A = uint8(float32(f.A) * 0.7)
	return f
}

func (a *app) historyView() {
	h := a.openHistory()
	a.openBookmarkPage(true)
	h.marks.view.onCleanup(func() {
		a.releaseBookmarkSpreadsIfClosed()
	})
	// Consume stale flags while this page is mounted, too: reload after changes to progress or history visibility elsewhere, as in homeView.
	ui.Watch(epoch.Get, func(_, _ int) {
		if h.stale && !h.loading && a.history == h {
			a.openHistory()
			touch() // Show the loading state immediately.
		}
		a.openBookmarkPage(false)
		if p := h.marks.pick; p != nil && p.stage == pickLoading {
			if a.pickLoadedBookmarks(h); p.stage != pickLoading {
				touch()
			}
		}
	})
	a.bookmarkZoomView(h)
	c := ui.Current()
	m := locales.In(c.Locale())
	scroll := h.list.state()
	box := ui.Box().Style(style.Grow(1))
	boxSize := box.Size()
	winSize := c.Size()
	// Subscribe to the column count rather than raw widths; a width correction after layout need not rebuild rows if the count stays the same.
	room := a.listRoom(boxSize, winSize)
	colCount := ui.NewMemo(func() int { return feedColsFor(room()) })
	rowW := a.rowRoom(room, feedColsFor)
	cells := glides[string]{}
	markCols := ui.NewMemo(func() int { return tileCols(room()) })
	markW := a.rowRoom(room, tileCols)

	rowsMemo := ui.NewMemoFunc(func() []historyListRow {
		epoch.Get()
		if h.marks.on {
			return a.bookmarkRows(h, markCols.Get())
		}
		b := a.buildHistory(h)
		cols := colCount.Get()
		keys := func(ln feedLine) (out []string) {
			if ln.from >= 0 && ln.day < len(b.days) {
				g := b.days[ln.day]
				for _, e := range g.entries[min(ln.from, len(g.entries)):min(ln.to, len(g.entries))] {
					out = append(out, g.date.Format(time.DateOnly)+"#"+strconv.Itoa(e.r.manga))
				}
			}
			return out
		}
		h.place.hold(cols, topLine(&h.list, 1, h.lines, keys))
		sizes := make([]int, len(b.days))
		for i, g := range b.days {
			sizes[i] = len(g.entries)
		}
		h.lines = feedLayout(sizes, cols)
		out := make([]historyListRow, 0, 2+len(h.lines))
		out = append(out, historyListRow{key: "head", kind: 0})
		for _, ln := range h.lines {
			g := b.days[ln.day]
			if ln.from < 0 {
				out = append(out, historyListRow{key: "d" + g.date.Format(time.DateOnly), kind: 1, line: ln})
				continue
			}
			out = append(out, historyListRow{key: h.place.key(keys(ln)), kind: 2, line: ln})
		}
		out = append(out, historyListRow{key: "foot", kind: 3})
		return out
	}, func(a, b []historyListRow) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i].key != b[i].key || a[i].kind != b[i].kind || a[i].line != b[i].line {
				return false
			}
		}
		return true
	})

	h.list.loadNearEnd(6, func() int {
		if h.marks.on {
			return a.morePageBookmarks(h)
		}
		if !h.more || h.loading || (h.err != nil && (len(h.rows) == 0 || h.errNext)) {
			return 0
		}
		return 1 + len(h.lines) + 1
	}, func() {
		if h.marks.on {
			a.loadBookmarkGallery(a.bookmarkGallery.filter, true)
			return
		}
		a.loadHistory(h, true)
	})

	box.Children(func() {
		list := ui.List(rowsMemo.Get, func(r historyListRow) string { return r.key }, func(r historyListRow, _ ui.ListRow) {
			switch r.kind {
			case 0:
				ui.Column().Style(style.Padding(a.pagePad(shelfTop, shelfRight, 0, 0)), style.Gap(14)).Children(func() {
					a.historyHead(h)
					ui.DynamicOn(live(func() loadErrKey {
						if h.marks.on {
							return a.bookmarkPageProblem(m)
						}
						if h.loading || h.err == nil || h.errNext || len(h.rows) == 0 {
							return loadErrKey{}
						}
						return loadErrKey{true, h.err(locales.In(c.Locale()))}
					}), func(k loadErrKey) {
						if !k.failed {
							return
						}
						if h.marks.on {
							pageProblem(k.text, act(a.retryBookmarkPage))
							return
						}
						msg := locales.In(c.Locale())
						pageProblem(msg.HistoryLoadFailed(k.text), act(func() { a.loadHistory(h, false) }))
					})
					ui.DynamicOn(live(func() bookmarkMediaBannerKey {
						if !h.marks.on {
							return bookmarkMediaBannerKey{}
						}
						return a.bookmarkMediaBanner(locales.In(c.Locale()))
					}), func(b bookmarkMediaBannerKey) {
						if !b.shown {
							return
						}
						if b.canRebuild {
							pageProblemAction(b.text, b.actionLabel, b.rebuilding, act(a.rebuildBookmarkMediaStores))
							return
						}
						pageProblemAction(b.text, "", false, nil)
					})
					ui.DynamicOn(live(func() bool { return h.marks.on }), func(marks bool) {
						if marks {
							return // The head has their only control.
						}
						h.bar.run = 0
						// Do not subscribe this effect to epoch. The tabs write back inside it; rebuilding on each touch would tear down the selection just made.
						sel := h.seg
						h.bar.inFlow(&h.list, "history-ctrl", func() {
							capsuleTabs(&sel, m.CommonAll(), m.HistoryUnfinished()).Label(m.HistoryRange()).Style(style.NoShrink(true)).OnChange(func() {
								if sel == h.seg {
									return
								}
								h.seg = sel
								h.bar.scrollTop(&h.list)
								touch()
							})
							ui.Watch(live(func() int { return h.seg }), func(seg, _ int) {
								if seg != sel {
									sel = seg
									touch()
								}
							})
						}, func() {
							in := searchReveal(&h.query, searchRevealOpts{Label: m.HistorySearch()}, nil)
							in.Ref(&h.search)
							h.bar.claimSearch(&h.list, in)
						})
					})
				})
			case 3:
				type footState struct {
					marks   bookmarkFoot
					loading bool
					failed  loadErrKey
					errNext bool
					empty   bool
					seg     int
					query   string
				}
				ui.DynamicOn(live(func() footState {
					switch {
					case h.marks.on:
						return footState{marks: a.bookmarkFootState(h)}
					case h.loading:
						return footState{loading: true}
					case h.err != nil && (len(h.rows) == 0 || h.errNext):
						return footState{failed: loadErrKey{true, h.err(locales.In(c.Locale()))}, errNext: h.errNext}
					case a.buildHistory(h).shown == 0:
						return footState{empty: true, seg: h.seg, query: strings.TrimSpace(h.query)}
					}
					return footState{}
				}), func(k footState) {
					if h.marks.on {
						a.bookmarkFootView(k.marks)
						return
					}
					a.historyFoot(h, a.buildHistory(h))
				})
			case 4:
				a.bookmarkGroupHead(h, r.line, cells)
			case 5:
				a.bookmarkRow(h, r.line, markCols.Get, markW, cells)
			case 1:
				type dayHead struct{ label, count string }
				ui.DynamicOn(live(func() dayHead {
					b := a.buildHistory(h)
					if ln := r.line; ln.day >= 0 && ln.day < len(b.days) {
						g := b.days[ln.day]
						return dayHead{feedDayLabel(m, g.date, a.now, true), m.HistorySeriesCount(len(g.entries))}
					}
					return dayHead{}
				}), func(hd dayHead) {
					if hd.label != "" {
						sectionHead(hd.label, hd.count, nil).Style(style.Padding(a.pagePad(30, shelfRight, 10, feedPad)))
					}
				})
			default:
				// Rows remake only when what they show changes; covers and opening state bind their own.
				ui.DynamicOn(colCount.Get, func(cols int) {
					a.feedRow(r.line, cols, rowW, func(j int) {
						ui.DynamicOn(live(func() historyCellKey { return a.historyCellKey(m, h, r.line.day, j) }), func(k historyCellKey) {
							if k.m == nil {
								return
							}
							b := a.buildHistory(h)
							g := b.days[r.line.day]
							a.historyRowView(h, g.date, g.entries[j], a.now, cells)
						})
					})
				})
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.TrackScroll(scroll)
		h.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
		h.list.first = func() int { f, _ := list.Visible(); return f }
		h.list.visible = func() (int, int) {
			f, e := list.Visible()
			if e > f {
				return f, e - 1
			}
			return -1, -1
		}
	})
}

func (a *app) historyFoot(h *history, b historyBuild) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Column().Style(style.Padding(a.pagePad(32, shelfRight, 64, 0)), style.Align(style.Center), style.Gap(12)).Children(func() {
		switch {
		case h.loading:
			spinner()
		case h.err != nil && (len(h.rows) == 0 || h.errNext):
			failBlock(m.HistoryLoadFailed(h.err(m)), act(func() {
				if h.loading {
					return
				}
				a.loadHistory(h, h.errNext)
			}))
		case b.shown == 0:
			q := strings.TrimSpace(h.query)
			title := m.HistoryUnfinishedEmpty()
			switch {
			case q != "":
				title = m.HistoryNoMatch(q)
			case h.seg == 0:
				title = m.HistoryEmpty()
			}
			emptyBlock(title, "").Style(style.Margin(32, 0, 0, 0))
			ui.Show(live(func() bool { return strings.TrimSpace(h.query) != "" }), func() {
				softButton(m.CommonClearSearch()).OnClick(act(func() { h.query = "" }))
			})
		}
	})
}

// historyCellKey is what a cell of the history feed shows, so that the cell is
// remade only when that changes; covers and opening state bind their own. m is
// nil where the line has no such cell.
type historyCellKey struct {
	m    *manga
	r    read
	more int
	day  string
}

func (a *app) historyCellKey(msg locales.Messages, h *history, day, j int) historyCellKey {
	b := a.buildHistory(h)
	if day < 0 || day >= len(b.days) || j < 0 || j >= len(b.days[day].entries) {
		return historyCellKey{}
	}
	g := b.days[day]
	e := g.entries[j]
	r := e.r
	m := a.strayFrom(a.mangaRef(r.manga, r.title, r.cover), r.source)
	label := g.date.Format(time.DateOnly) + " " + a.now.Location().String() + " " + feedDayLabel(msg, g.date, a.now, true)
	return historyCellKey{m: m, r: *r, more: e.more, day: label}
}

func (a *app) historyRowView(h *history, day time.Time, e historyEntry, now time.Time, cells glides[string]) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	r := e.r
	m := a.strayFrom(a.mangaRef(r.manga, r.title, r.cover), r.source)
	msg := locales.In(c.Locale())
	stat := readStat(msg, r)
	at := time.Unix(r.at, 0).In(now.Location()).Format("15:04")
	slot := "his" + day.Format(time.DateOnly) + "#" + strconv.Itoa(r.manga)
	cell := feedCell(slot)
	cells.add(a, slot, cell)
	cell.Children(func() {
		hov := ui.NewSignal(false)
		// Use RoleListItem rather than RoleButton because RoleButton is presentational in MyGo and hides nested cover/action buttons from assistive technology.
		row := feedHead(ui.Row()).Focusable().Role(ui.RoleListItem)
		row.Label(msg.HistoryEntryLabel(r.title, r.name, stat, feedDayLabel(msg, day, now, true), at))
		menuOpen := a.rowMenuOpen(slot)
		a.rowMenu(row, slot, msg.CommonItemActions(r.title), func() []menuItem {
			items := []menuItem{
				{label: msg.CommonContinueReading(), icon: iconPlay, do: func() { a.readFromHistory(h, r) }},
				detailItem(msg.CommonViewDetails(), func() { a.openDetailFrom(m, sectionHistory) }),
			}
			return append(append(items, a.feedShelfItems(r.manga)...),
				menuItem{separator: true}, menuItem{label: msg.HistoryHide(), icon: iconTrash, danger: true, do: func() { a.hideHistory(h, *r, now) }})
		})
		row.OnHover(hov.Set)
		row.Style(style.Background(func() style.Color {
			if hov.Get() || row.FocusWithin() || menuOpen() {
				return rowHover
			}
			return style.Transparent
		}))
		show := func() bool { return hov.Get() || row.FocusWithin() || menuOpen() }
		row.Children(func() {
			a.feedCover(m, sectionHistory, slot)
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				feedTitle(r.title, false)
				ui.Show(live(func() bool { return h.opening == r.id }), func() {
					feedLine2(msg.CommonOpening(), false)
				})
				ui.Show(live(func() bool { return h.opening != r.id }), func() {
					feedLine2(joinDot(r.name, stat), false)
				})
				more := ""
				if e.more > 0 {
					more = msg.HistoryReadMore(e.more)
				}
				feedMeta(joinDot(at, more))
			})
			ui.Show(live(func() bool { return !r.done }), func() {
				resumeRing(msg.HistoryOpenTitle(r.title), readFraction(r), iconPlay).Tooltip(msg.CommonContinueReading()).OnClick(act(func() { a.readFromHistory(h, r) }))
			})
			binHov := ui.NewSignal(false)
			bin := ui.ButtonBase().Key("hide").Label(msg.HistoryHideTitle(r.title)).Tooltip(msg.HistoryHide()).Style(
				style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
				style.TextColor(func() style.Color {
					if binHov.Get() {
						return errText(t)
					}
					return style.Palette.TextMuted
				}),
				style.Opacity(func() float32 {
					if show() {
						return 1
					}
					return 0
				}),
			)
			bin.OnHover(binHov.Set)
			bin.Children(func() {
				animIcon(iconTrash, 16, iconAnimOpts{Hovered: binHov.Get, Color: style.Palette.TextMuted})
			})
			bin.OnClick(act(func() { a.hideHistory(h, *r, now) }))
		})
		row.OnClick(act(func() { a.readFromHistory(h, r) }))
		a.entryAt(entryKey(entryHistory, r.id), row, feedItemR)
	})
}

func (a *app) readFromHistory(h *history, r *read) {
	if h.opening != 0 {
		return
	}
	h.opening = r.id
	a.readChapterByID(a.strayFrom(a.mangaRef(r.manga, r.title, r.cover), r.source), r.id, entryKey(entryHistory, r.id), func() { h.opening = 0 })
}

func (a *app) historyBar() {
	h := a.history
	if h == nil {
		return
	}
	a.floatIslandLive("history-island", live(func() bool { return h.bar.stuck(&h.list) }), func() {
		ui.DynamicOn(live(func() bool { return h.marks.on }), func(marks bool) {
			if marks {
				a.bookmarkIsland(h)
				return
			}
			a.historyIsland(h)
		})
	})
}

func (a *app) historyIsland(h *history) {
	c := ui.Current()
	m := locales.In(c.Locale())
	labels := []string{m.CommonAll(), m.HistoryUnfinished()}
	a.islandChoiceButtonLive("history-range", m.HistoryRange(),
		func() string { return labels[min(max(h.seg, 0), len(labels)-1)] },
		func() []menuChoice {
			items := make([]menuChoice, len(labels))
			for i, label := range labels {
				i := i
				items[i] = menuChoice{
					label: label,
					on:    h.seg == i,
					do: func() {
						h.seg = i
						h.bar.scrollTop(&h.list)
					},
				}
			}
			return items
		})
	barIconLive(m.HistorySearch(), iconSearch, 15, func() bool { return h.query != "" }).OnClick(act(func() {
		h.bar.toSearch(&h.list)
	}))
	islandBackToTop(func() { h.bar.scrollTop(&h.list) })
}
