package main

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
	pages, lastPage int // pages 为 0 表示服务端还没数过；lastPage 从 0 起
	done            bool
	at              int64 // 秒
	hidden          bool
}

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
type history struct {
	rows    []read // 按服务端返回倒序（含已隐藏项）
	more    bool
	next    string // 下一页的游标
	loading bool
	err     catalogError
	gen     int
	seg     int
	query   string
	list    ui.ListState
	lines   []feedLine
	bar     pageBar
	search  ui.Handle
	opening int
	hiding  bool
	stale   bool

	rev   int
	built historyBuild
}

type historyBuild struct {
	rev, seg int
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
	more int // 不含已隐藏的章节
}

func (a *app) openHistory() *history {
	if a.history != nil {
		if a.history.stale && !a.history.loading {
			a.loadHistory(a.history, false)
		}
		return a.history
	}
	h := &history{}
	h.list.Key = func(i int) any {
		switch k := i - 1; {
		case i == 0:
			return "head"
		case k < len(h.lines):
			ln := h.lines[k]
			g := h.built.days[ln.day]
			if ln.from < 0 {
				return "d" + g.date.Format(time.DateOnly)
			}
			return g.date.Format(time.DateOnly) + "#" + strconv.Itoa(g.entries[ln.from].r.manga)
		}
		return "foot"
	}
	a.history = h
	a.loadHistory(h, false)
	a.showHistorySnap(h)
	return h
}

// loadHistory 从头取（next 为假）或接着上次的游标取下一页。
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
				return
			}
			h.err = nil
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

// 按天每部仅保留最后读的一话（对齐网页版与 Mihon）。
func (h *history) build(now time.Time) historyBuild {
	q := strings.ToLower(strings.TrimSpace(h.query))
	today := now.Format(time.DateOnly)
	b := h.built
	if b.today != "" && b.rev == h.rev && b.seg == h.seg && b.query == q && b.today == today {
		return b
	}
	b = historyBuild{rev: h.rev, seg: h.seg, query: q, today: today}
	// day == -1 表示该项已被筛选排除，同日更早章节不再计数
	type at struct{ day, entry int }
	seen := map[string]at{}
	for i := range h.rows {
		r := &h.rows[i]
		if r.hidden {
			continue
		}
		d := localDay(time.Unix(r.at, 0).In(now.Location()))
		key := d.Format(time.DateOnly) + "#" + strconv.Itoa(r.manga)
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

func faintText(t *ui.Theme) style.Color {
	f := t.TextMuted
	f.A = uint8(float32(f.A) * 0.7)
	return f
}

func (a *app) historyView() {
	c := ui.Current()
	h, now := a.openHistory(), c.Now()
	b := h.build(now)
	box := ui.Box().Style(style.Grow(1))
	cols := feedCols(box)
	sizes := make([]int, len(b.days))
	for i, g := range b.days {
		sizes[i] = len(g.entries)
	}
	h.lines = feedLayout(sizes, cols)
	n := 1 + len(h.lines) + 1
	if _, last := h.list.Visible(); h.more && !h.loading && h.err == nil && last >= n-6 {
		a.loadHistory(h, true)
	}
	box.Children(func() {
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		ui.List(&h.list, n, func(i int) {
			k := i - 1
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case i == 0:
				ui.Column().Style(style.Padding(shelfTop, shelfRight, 0, pageLeft), style.Gap(14)).Children(func() {
					pageTitle(locales.In(c.Locale()).NavHistory(), "")
					h.bar.inFlow(&h.list, "history-ctrl", searchMinW, func() {
						// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						if capsuleTabs(&h.seg, locales.In(c.Locale()).CommonAll(), locales.In(c.Locale()).HistoryUnfinished()).Label(locales.In(c.Locale()).HistoryRange()).Style(style.NoShrink(true)).Changed() {
							h.bar.scrollTop(&h.list)
						}
					}, func() {
						searchBoxBind(&h.query, locales.In(c.Locale()).HistorySearch(), 220, &h.search)
					})
				})
			case k == len(h.lines):
				a.historyFoot(h, b)
			default:
				ln := h.lines[k]
				g := b.days[ln.day]
				if ln.from < 0 {
					sectionHead(feedDayLabel(locales.In(c.Locale()), g.date, now, true), locales.In(c.Locale()).HistorySeriesCount(len(g.entries)), nil).Style(style.Padding(30, shelfRight, 10, pageLeft+feedPad))
					return
				}
				feedRow(ln, cols, func(j int) { a.historyRowView(h, g.date, g.entries[j], now) })
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		topEdgeScrim("history-scrim", h.bar.stuck(&h.list))
	})
}

func (a *app) historyFoot(h *history, b historyBuild) {
	c := ui.Current()
	foot := ui.Column().Style(style.Padding(32, shelfRight, 64, pageLeft), style.Align(style.Center), style.Gap(12))
	foot.Children(func() {
		switch {
		case h.err != nil:
			failBlock(locales.In(c.Locale()).HistoryLoadFailed(h.err(locales.In(c.Locale()))), func() { a.loadHistory(h, false) })
		case h.loading:
			spinner()
		case b.shown == 0:
			q := strings.TrimSpace(h.query)
			title, hint := locales.In(c.Locale()).HistoryFinishedRecent(), locales.In(c.Locale()).HistoryUnfinishedHint()
			switch {
			case q != "":
				title, hint = locales.In(c.Locale()).HistoryNoMatch(q), locales.In(c.Locale()).HistorySearchHint()
			case h.seg == 0:
				title, hint = locales.In(c.Locale()).HistoryEmpty(), locales.In(c.Locale()).HistoryEmptyHint()
			}
			emptyBlock(title, hint).Style(style.Margin(32, 0, 0, 0))
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if q != "" && softButton(locales.In(c.Locale()).CommonClearSearch()).Clicked() {
				h.query = ""
			}
		}
	})
}

func (a *app) historyRowView(h *history, day time.Time, e historyEntry, now time.Time) {
	c := ui.Current()
	t := c.Theme()
	r := e.r
	m := a.strayFrom(a.mangaRef(r.manga, r.title, r.cover), r.source)
	msg := locales.In(c.Locale())
	stat := readStat(msg, r)
	at := time.Unix(r.at, 0).In(now.Location()).Format("15:04")
	slot := "his" + day.Format(time.DateOnly) + "#" + strconv.Itoa(r.manga)
	feedCell(slot).Children(func() {
		row := feedHead(ui.Row()).Label(msg.HistoryEntryLabel(r.title, r.name, stat, feedDayLabel(msg, day, now, true), at))
		menuOn := a.rowMenu(row, slot, msg.CommonItemActions(r.title), func() []menuItem {
			items := []menuItem{
				{label: locales.In(c.Locale()).CommonContinueReading(), do: func() { a.readFromHistory(h, r) }},
				{label: locales.In(c.Locale()).CommonViewDetails(), do: func() { a.openDetailFrom(m, sectionHistory) }},
			}
			return append(append(items, a.markMenuItems(r.manga)...),
				menuItem{separator: true}, menuItem{label: locales.In(c.Locale()).HistoryHide(), danger: true, do: func() { a.hideHistory(h, *r, now) }})
		})
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		lit := row.Hovered() || row.FocusWithin() || menuOn
		if lit {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Background(rowHover)
		}
		row.Children(func() {
			a.feedCover(m, sectionHistory, slot)
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				feedTitle(r.title, false)
				if h.opening == r.id {
					feedLine2(locales.In(c.Locale()).CommonOpening(), false)
				} else {
					feedLine2(joinDot(r.name, stat, at), false)
				}
				if e.more > 0 {
					feedMeta(msg.HistoryReadMore(e.more))
				}
			})
			if !r.done {
				iconPill(msg.HistoryOpenTitle(r.title), iconPlay).Tooltip(locales.In(c.Locale()).CommonContinueReading()).OnClick(func() { a.readFromHistory(h, r) })
			}
			bin := ui.ButtonBase().Key("hide").Label(msg.HistoryHideTitle(r.title)).Tooltip(locales.In(c.Locale()).HistoryHide()).
				Size(ctrlH, ctrlH).Style(style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
			binFg := style.Palette.TextMuted
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if bin.Hovered() {
				binFg = errText(t)
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				bin.TextColor(binFg)
			}
			if !lit {
				// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
				bin.Style(ui.LiveOpacity(0))
			}
			bin.Children(func() {
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				animIcon(iconTrash, 16, iconAnimOpts{Hovered: bin.Hovered(), Color: binFg})
			}).OnClick(func() { a.hideHistory(h, *r, now) })
		})
		row.OnClick(func() { a.readFromHistory(h, r) })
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
	floatIsland("history-island", h.bar.stuck(&h.list), func() { a.historyIsland(h) })
}

func (a *app) historyIsland(h *history) {
	c := ui.Current()
	m := locales.In(c.Locale())
	labels := []string{m.CommonAll(), m.HistoryUnfinished()}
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
	a.islandChoiceButton("history-range", m.HistoryRange(), labels[min(max(h.seg, 0), len(labels)-1)], items)
	barIcon(m.HistorySearch(), iconSearch, 15, h.query != "").OnClick(func() {
		h.bar.scrollTop(&h.list)
		h.search.Focus()
	})
	islandBackToTop(func() { h.bar.scrollTop(&h.list) })
}

func searchBox(query *string, placeholder string, w float32) {
	searchBoxBind(query, placeholder, w, nil)
}

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
func searchBoxBind(query *string, placeholder string, w float32, handle *ui.Handle) {
	// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
	row, in := kitTextInput(query, kitInputOpts{Search: true, Label: placeholder, Placeholder: placeholder, Width: w})
	row.MinWidth(98).Shrink(100)
	if handle != nil {
		in.Bind(handle)
	}
}
