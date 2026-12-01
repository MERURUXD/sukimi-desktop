package main

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

const historyPage = 60

// 与网页版共用的章节元数据键（后缀为账号 ID），记录移除时的阅读时间戳；此后未重读则隐藏。
const hiddenKeyPrefix = "suwayomi-web.historyHiddenAt"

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

type history struct {
	rows    []read // 按服务端返回倒序（含已隐藏项）
	more    bool
	next    string // 下一页的游标
	loading bool
	err     string
	gen     int
	user    *int // nil 表示尚未取得当前账号，此时不隐藏任何记录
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
	s, ctx, known := a.conn, a.sessionCtx, h.user
	cursor := ""
	if next {
		cursor = h.next
	}
	a.later(func() func() {
		user := known
		if user == nil {
			if id, err := s.CurrentUser(ctx); err == nil {
				user = &id
			}
		}
		page, err := s.History(ctx, backend.ReadsQuery{Cursor: cursor, Limit: historyPage})
		return func() {
			if gen != h.gen {
				return
			}
			h.loading, h.user = false, user
			if err != nil {
				h.err = errorDetail(a.messages(), err)
				return
			}
			h.err = ""
			rows := make([]read, 0, len(page.Items))
			for _, n := range page.Items {
				x := read{
					id: n.Chapter.ID, manga: n.Manga.ID, title: n.Manga.Title, cover: n.Manga.Cover, source: n.Manga.SourceID, name: n.Chapter.Name,
					pages: n.Chapter.Pages, lastPage: n.Chapter.LastPage, done: n.Chapter.Read, at: n.Chapter.LastReadAt,
				}
				for k, v := range n.Chapter.Meta {
					if hiddenBy(k, user) && x.at <= seconds(v, false) {
						x.hidden = true
					}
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

// 不明账号时不隐藏；兼容旧版无账号后缀的键（仅对单用户 id 0 生效）。
func hiddenBy(key string, user *int) bool {
	if user == nil {
		return false
	}
	return key == hiddenKeyPrefix+"."+strconv.Itoa(*user) || *user == 0 && key == hiddenKeyPrefix
}

// 解析书库时可能尚未取得当前账号，先暂存所有移除标记待后续按账号过滤。
type hideMark struct {
	key string
	at  int64
}

// appendHides 按键名顺序收下章节元数据里的移除标记，结果与 map 的遍历顺序无关。
func appendHides(marks []hideMark, meta map[string]string) []hideMark {
	for _, k := range slices.Sorted(maps.Keys(meta)) {
		marks = appendHide(marks, k, meta[k])
	}
	return marks
}

func appendHide(marks []hideMark, key, value string) []hideMark {
	if !strings.HasPrefix(key, hiddenKeyPrefix) {
		return marks
	}
	return append(marks, hideMark{key, seconds(value, false)})
}

func hiddenAt(marks []hideMark, user *int) []int64 {
	var out []int64
	for _, m := range marks {
		if hiddenBy(m.key, user) {
			out = append(out, m.at)
		}
	}
	return out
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

func faintText(t *ui.Theme) ui.Color {
	f := t.TextMuted
	f.A = uint8(float32(f.A) * 0.7)
	return f
}

func (a *app) historyView(c *ui.Context) {
	h, now := a.openHistory(), c.Now()
	b := h.build(now)
	box := ui.Box(c).Grow(1)
	cols := feedCols(box)
	sizes := make([]int, len(b.days))
	for i, g := range b.days {
		sizes[i] = len(g.entries)
	}
	h.lines = feedLayout(sizes, cols)
	n := 1 + len(h.lines) + 1
	if _, last := h.list.Visible(); h.more && !h.loading && h.err == "" && last >= n-6 {
		a.loadHistory(h, true)
	}
	box.Children(func() {
		ui.List(c, &h.list, n, func(i int) {
			k := i - 1
			switch {
			case i == 0:
				ui.Column(c).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(14).Children(func() {
					pageTitle(c, locales.In(c.Locale()).NavHistory(), "")
					h.bar.inFlow(c, &h.list, "history-ctrl", searchMinW, func() {
						if capsuleTabs(c.Key("range"), &h.seg, locales.In(c.Locale()).CommonAll(), locales.In(c.Locale()).HistoryUnfinished()).Label(locales.In(c.Locale()).HistoryRange()).Shrink(0).Changed() {
							h.bar.scrollTop(&h.list)
						}
					}, func() {
						searchBoxBind(c, &h.query, locales.In(c.Locale()).HistorySearch(), 220, &h.search)
					})
				})
			case k == len(h.lines):
				a.historyFoot(c, h, b)
			default:
				ln := h.lines[k]
				g := b.days[ln.day]
				if ln.from < 0 {
					sectionHead(c, feedDayLabel(locales.In(c.Locale()), g.date, now, true), locales.In(c.Locale()).HistorySeriesCount(len(g.entries)), nil).Padding(30, shelfRight, 10, pageLeft+feedPad)
					return
				}
				feedRow(c, ln, cols, func(j int) { a.historyRowView(c, h, g.date, g.entries[j], now) })
			}
		}).Fill()
		topEdgeScrim(c, "history-scrim", h.bar.stuck(&h.list))
	})
}

func (a *app) historyFoot(c *ui.Context, h *history, b historyBuild) {
	foot := ui.Column(c).Padding(32, shelfRight, 64, pageLeft).AlignItems(ui.Center).Gap(12)
	foot.Children(func() {
		switch {
		case h.err != "":
			failBlock(c, locales.In(c.Locale()).HistoryLoadFailed(h.err), func() { a.loadHistory(h, false) })
		case h.loading:
			ui.Spinner(c)
		case b.shown == 0:
			q := strings.TrimSpace(h.query)
			title, hint := locales.In(c.Locale()).HistoryFinishedRecent(), locales.In(c.Locale()).HistoryUnfinishedHint()
			switch {
			case q != "":
				title, hint = locales.In(c.Locale()).HistoryNoMatch(q), locales.In(c.Locale()).HistorySearchHint()
			case h.seg == 0:
				title, hint = locales.In(c.Locale()).HistoryEmpty(), locales.In(c.Locale()).HistoryEmptyHint()
			}
			emptyBlock(c, title, hint).Margin(32, 0, 0, 0)
			if q != "" && softButton(c, locales.In(c.Locale()).CommonClearSearch()).Clicked() {
				h.query = ""
			}
		}
	})
}

func (a *app) historyRowView(c *ui.Context, h *history, day time.Time, e historyEntry, now time.Time) {
	t := c.Theme()
	r := e.r
	m := a.strayFrom(a.mangaRef(r.manga, r.title, r.cover), r.source)
	msg := locales.In(c.Locale())
	stat := readStat(msg, r)
	at := time.Unix(r.at, 0).In(now.Location()).Format("15:04")
	slot := "his" + day.Format(time.DateOnly) + "#" + strconv.Itoa(r.manga)
	feedCell(c, slot).Children(func() {
		row := feedHead(ui.Row(c)).Label(msg.HistoryEntryLabel(r.title, r.name, stat, feedDayLabel(msg, day, now, true), at))
		menuOn := a.rowMenu(row, slot, msg.CommonItemActions(r.title), func() []menuItem {
			items := []menuItem{
				{label: locales.In(c.Locale()).CommonContinueReading(), do: func() { a.readFromHistory(h, r) }},
				{label: locales.In(c.Locale()).CommonViewDetails(), do: func() { a.openDetailFrom(m, sectionHistory) }},
			}
			return append(append(items, a.markMenuItems(r.manga)...),
				menuItem{separator: true}, menuItem{label: locales.In(c.Locale()).HistoryHide(), danger: true, do: func() { a.hideHistory(h, *r, now) }})
		})
		lit := row.Hovered() || row.FocusWithin() || menuOn
		if lit {
			row.Background(rowHover)
		}
		row.Children(func() {
			a.feedCover(c, m, sectionHistory, slot)
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				feedTitle(c, r.title, false)
				if h.opening == r.id {
					feedLine2(c, locales.In(c.Locale()).CommonOpening(), false)
				} else {
					feedLine2(c, joinDot(r.name, stat, at), false)
				}
				if e.more > 0 {
					feedMeta(c, msg.HistoryReadMore(e.more))
				}
			})
			if !r.done {
				iconPill(c, msg.HistoryOpenTitle(r.title), iconPlay).Tooltip(locales.In(c.Locale()).CommonContinueReading()).OnClick(func() { a.readFromHistory(h, r) })
			}
			bin := ui.ButtonBase(c.Key("hide")).Label(msg.HistoryHideTitle(r.title)).Tooltip(locales.In(c.Locale()).HistoryHide()).
				Size(ctrlH, ctrlH).Radius(ctrlR).Center().Shrink(0).TextColor(t.TextMuted)
			if bin.Hovered() {
				bin.TextColor(errText(t))
			}
			if !lit {
				bin.Opacity(0)
			}
			bin.Children(func() { ui.Icon(c, iconTrash).Size(16, 16) }).OnClick(func() { a.hideHistory(h, *r, now) })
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

func (a *app) historyBar(c *ui.Context) {
	h := a.history
	if h == nil {
		return
	}
	floatIsland(c, "history-island", h.bar.stuck(&h.list), func() { a.historyIsland(c, h) })
}

func (a *app) historyIsland(c *ui.Context, h *history) {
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
	a.islandChoiceButton(c, "history-range", m.HistoryRange(), labels[min(max(h.seg, 0), len(labels)-1)], items)
	if barIcon(c, m.HistorySearch(), iconSearch, 15, h.query != "").Clicked() {
		h.bar.scrollTop(&h.list)
		h.search.Focus(c)
	}
	islandBackToTop(c, func() { h.bar.scrollTop(&h.list) })
}

func searchBox(c *ui.Context, query *string, placeholder string, w float32) {
	searchBoxBind(c, query, placeholder, w, nil)
}

func searchBoxBind(c *ui.Context, query *string, placeholder string, w float32, handle *ui.Handle) {
	t := c.Theme()
	ui.Row(c.Key(query)).Width(w).MinWidth(98).Shrink(100).Height(ctrlH).Padding(0, 4, 0, 12).Gap(6).Radius(ctrlR).
		AlignItems(ui.Center).Background(fillColor(t)).Children(func() {
		ui.Icon(c, iconSearch).Size(14, 14).Opacity(0.6)
		in := ui.TextInput(c.Key("q"), query).Label(placeholder).Placeholder(placeholder).
			Grow(1).MinWidth(0).Padding(0).Background(ui.Transparent).Border(0, ui.Transparent).FontSize(fontBody)
		if handle != nil {
			in.Bind(handle)
		}
		if *query == "" {
			return
		}
		in.OnShortcut(0, ui.KeyEscape, func() { *query = "" })
		clear := ui.ButtonBase(c).Label(locales.In(c.Locale()).CommonClearSearch()).Tooltip(locales.In(c.Locale()).CommonClearSearchShortcut()).Size(24, 24).Radius(12).Center().Shrink(0).
			TextColor(t.TextMuted).Children(func() { ui.Icon(c, iconClose).Size(10, 10) })
		if clear.Hovered() {
			clear.Background(ui.RGBA(128, 128, 128, 0.2))
		}
		clear.OnClick(func() { *query = "" })
	})
}
