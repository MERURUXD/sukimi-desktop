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

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// TODO(mygo 1.0): ui.Element is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
type history struct {
	rows    []read // 按服务端返回倒序（含已隐藏项）
	more    bool
	next    string // 下一页的游标
	loading bool
	err     catalogError
	gen     int
	seg     int
	query   string
	list    legacyListState
	lines   []feedLine
	bar     pageBar
	search  ui.Element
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
	unported("history.go:app.historyView")
}

func (a *app) historyFoot(h *history, b historyBuild) {
	unported("history.go:app.historyFoot")
}

func (a *app) historyRowView(h *history, day time.Time, e historyEntry, now time.Time) {
	unported("history.go:app.historyRowView")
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

func searchBoxBind(query *string, placeholder string, w float32, handle *ui.Element) {
	row, in := kitTextInput(query, kitInputOpts{Search: true, Label: placeholder, Placeholder: placeholder, Width: w})
	row.Style(style.MinWidth(searchMinW), style.Shrink(100))
	if handle != nil {
		in.Ref(handle)
	}
}
