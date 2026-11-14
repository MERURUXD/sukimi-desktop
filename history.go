package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

const historyPage = 60

// hiddenKeyPrefix 是网页版「从历史记录移除」写在章节元数据里的键，后面跟账号 id。
// 服务端改不了阅读时间，网页版记下移除时的阅读时间：之后没再读过就不显示，重新读了又出现。
// 桌面端认同一个标记，两边看到的历史一致。
const hiddenKeyPrefix = "suwayomi-web.historyHiddenAt"

// read 是历史里的一话。时间是秒。
type read struct {
	id, manga       int
	title, cover    string
	source          string // 图源 id，整个图源标了 NSFW 时用
	name            string
	pages, lastPage int // pages 为 0 表示服务端还没数过；lastPage 从 0 起
	done            bool
	at              int64
	hidden          bool // 网页版移除过、之后没再读
}

// history 是历史页：已经取到的阅读记录、筛选和列表状态。
type history struct {
	rows    []read // 服务端给的顺序（最近读的在前），含移除过的
	more    bool
	loading bool
	err     string
	gen     int  // 整个重取时加一，之前在路上的下一页作废
	user    *int // 当前账号；nil 表示查不到，这时不藏任何记录
	seg     int  // 0 全部、1 未读完，绑在分段控件上
	query   string
	list    ui.ListState
	lines   []feedLine // 这一帧的列表行，按 built.days 和列数排
	ctrlY   float32
	opening int // 正在打开的那话
	hiding  bool
	stale   bool

	rev   int
	built historyBuild
}

// historyBuild 是按条件筛过、按天分好的记录，条件和数据都没变时沿用。
type historyBuild struct {
	rev, seg int
	query    string
	today    string
	days     []historyGroup
	shown    int // 一共几项
}

// historyGroup 是一天里各部读的最后一话，最近读的在前。
type historyGroup struct {
	label   string
	entries []historyEntry
}

// historyEntry 是一部这天读的最后一话；more 是这天这部还读了几话（不算移除过的）。
type historyEntry struct {
	r    *read
	more int
}

func (a *app) openHistory() *history {
	if a.history != nil {
		if a.history.stale && !a.history.loading {
			a.loadHistory(a.history, 0)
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
				return "d" + g.label
			}
			return g.label + "#" + strconv.Itoa(g.entries[ln.from].r.manga)
		}
		return "foot"
	}
	a.history = h
	a.loadHistory(h, 0)
	return h
}

// loadHistory 从第 offset 条起取一页；offset 为 0 是整个重取。头一次先查当前账号，移除标记的键要用。
func (a *app) loadHistory(h *history, offset int) {
	if offset == 0 {
		h.gen++
		h.stale = false
	}
	gen := h.gen
	h.loading = true
	s, ctx := a.session, a.sessionCtx
	known := h.user
	a.later(func() func() {
		user := known
		if user == nil {
			if r, err := api.CurrentUser(ctx, s); err == nil {
				user = &r.User.Id
			}
		}
		r, err := api.History(ctx, s, historyPage, offset)
		return func() {
			if gen != h.gen {
				return
			}
			h.loading, h.user = false, user
			if err != nil {
				h.err = "历史载入失败：" + err.Error()
				return
			}
			h.err = ""
			rows := make([]read, 0, len(r.Chapters.Nodes))
			for _, n := range r.Chapters.Nodes {
				x := read{
					id: n.Id, manga: n.Manga.Id, title: n.Manga.Title, cover: deref(n.Manga.ThumbnailUrl), source: n.Manga.SourceId, name: n.Name,
					pages: max(n.PageCount, 0), lastPage: n.User.LastPageRead, done: n.User.IsRead,
					at: seconds(n.User.LastReadAt, false),
				}
				for _, m := range n.Meta {
					if hiddenBy(m.Key, user) && x.at <= seconds(m.Value, false) {
						x.hidden = true
					}
				}
				rows = append(rows, x)
			}
			if offset == 0 {
				h.rows = rows
			} else {
				h.rows = append(h.rows, rows...)
			}
			h.more = r.Chapters.PageInfo.HasNextPage
			h.rev++
		}
	})
}

// hiddenBy：键是不是当前账号的移除标记。不知道是谁时不藏；旧版不分账号的键只对单用户（id 0）有效。
func hiddenBy(key string, user *int) bool {
	if user == nil {
		return false
	}
	return key == hiddenKeyPrefix+"."+strconv.Itoa(*user) || *user == 0 && key == hiddenKeyPrefix
}

// hideMark 是一话的章节元数据里的移除标记，读到时还不知道当前账号，先都留着。
type hideMark struct {
	key string
	at  int64
}

func appendHide(marks []hideMark, key, value string) []hideMark {
	if !strings.HasPrefix(key, hiddenKeyPrefix) {
		return marks
	}
	return append(marks, hideMark{key, seconds(value, false)})
}

// hiddenAt 是 marks 里当前账号的移除时间。
func hiddenAt(marks []hideMark, user *int) []int64 {
	var out []int64
	for _, m := range marks {
		if hiddenBy(m.key, user) {
			out = append(out, m.at)
		}
	}
	return out
}

// build 按天分组，同一天同一部只留最后读的那一话（和网页版、Mihon 一样）。
func (h *history) build(now time.Time) historyBuild {
	q := strings.ToLower(strings.TrimSpace(h.query))
	today := now.Format(time.DateOnly)
	b := h.built
	if b.today != "" && b.rev == h.rev && b.seg == h.seg && b.query == q && b.today == today {
		return b
	}
	b = historyBuild{rev: h.rev, seg: h.seg, query: q, today: today}
	// seen 记这天这部留下的那一项在哪：天的下标、项的下标；筛掉了是 -1
	type at struct{ day, entry int }
	seen := map[string]at{}
	for i := range h.rows {
		r := &h.rows[i]
		if r.hidden {
			continue
		}
		d := historyDay(r.at, now)
		key := d + "#" + strconv.Itoa(r.manga)
		if p, ok := seen[key]; ok {
			// 同一天这部后面更早读的几话不再出现，只在留下的那项里记个数
			if p.day >= 0 {
				b.days[p.day].entries[p.entry].more++
			}
			continue
		}
		// 筛选只看留下的这一话
		if h.seg == 1 && r.done || q != "" && !strings.Contains(strings.ToLower(r.title), q) {
			seen[key] = at{-1, -1}
			continue
		}
		if n := len(b.days); n == 0 || b.days[n-1].label != d {
			b.days = append(b.days, historyGroup{label: d})
		}
		g := &b.days[len(b.days)-1]
		seen[key] = at{len(b.days) - 1, len(g.entries)}
		g.entries = append(g.entries, historyEntry{r: r})
		b.shown++
	}
	h.built = b
	return b
}

// historyDay 是读的那天：今天、昨天，更早的带上星期，翻找「上周三读的那部」时好认。
func historyDay(sec int64, now time.Time) string {
	d := dayLabel(sec, now)
	if d == "今天" || d == "昨天" {
		return d
	}
	return d + " " + weekdays[time.Unix(sec, 0).In(now.Location()).Weekday()]
}

var weekdays = [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// readStat 是读到哪了：读完了、读到第几页（不知道页数时不编比例），字照网页版。
func readStat(r *read) string {
	switch {
	case r.done:
		return "已读完"
	case r.pages > 0:
		return "读到 " + strconv.Itoa(min(r.lastPage+1, r.pages)) + " / " + strconv.Itoa(r.pages) + " 页"
	}
	return "读到第 " + strconv.Itoa(r.lastPage+1) + " 页"
}

// faintText 比 TextMuted 再淡一档，给「已读完」和时间用，比书名、章节都弱。
func faintText(t *ui.Theme) ui.Color {
	f := t.TextMuted
	f.A = uint8(float32(f.A) * 0.7)
	return f
}

// historyView 和更新页一样整页一个列表：第 0 行是标题和给控件留的位置，之后是按天分组、几列排的各项，最后是页脚。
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
		a.loadHistory(h, len(h.rows))
	}
	box.Children(func() {
		ui.List(c, &h.list, n, func(i int) {
			k := i - 1
			switch {
			case i == 0:
				ui.Column(c).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(14).Children(func() {
					pageTitle(c, "历史", "")
					h.ctrlY = ui.Box(c).Height(barH - 2*shelfPad).Bounds().Y
				})
			case k == len(h.lines):
				a.historyFoot(c, h, b)
			default:
				ln := h.lines[k]
				g := b.days[ln.day]
				if ln.from < 0 {
					sectionHead(c, g.label, strconv.Itoa(len(g.entries))+" 部", nil).Padding(30, shelfRight, 10, pageLeft+feedPad)
					return
				}
				feedRow(c, ln, cols, func(j int) { a.historyRowView(c, h, g.label, g.entries[j], now) })
			}
		}).Fill()
	})
}

// historyFoot：转圈、载入失败、空着时的说明，或提示往下滚还有。
func (a *app) historyFoot(c *ui.Context, h *history, b historyBuild) {
	t := c.Theme()
	foot := ui.Column(c).Padding(32, shelfRight, 64, pageLeft).AlignItems(ui.Center).Gap(12)
	foot.Children(func() {
		switch {
		case h.err != "":
			ui.Text(c, h.err).FontSize(fontBody).Wrap()
			if softButton(c, "重试").Clicked() {
				a.loadHistory(h, 0)
			}
		case h.loading:
			ui.Spinner(c)
		case b.shown == 0:
			q := strings.TrimSpace(h.query)
			title, hint := "最近的都读完了", "读到一半的漫画会出现在这里"
			switch {
			case q != "":
				title, hint = "没有找到「"+q+"」", "只按漫画名找；换个关键词，或者切回「全部」再找"
			case h.seg == 0:
				title, hint = "还没有阅读记录", "读过的漫画会按日子列在这里"
			}
			ui.Text(c, title).FontSize(fontTitle).FontWeight(600).Margin(32, 0, 0, 0)
			ui.Text(c, hint).FontSize(fontSmall).TextColor(t.TextMuted)
			if q != "" && softButton(c, "清除搜索").Clicked() {
				h.query = ""
			}
		case h.more:
			ui.Text(c, "往下滚接着取更早的记录").FontSize(fontSmall).TextColor(faintText(t))
		}
	})
}

// historyRowView 是一部作品那天读的最后一话，照网页版：书名；话名、读到哪、时间；这天还读了几话。
// 右边没读完的有继续读的按钮，悬停时露出移除。点封面进详情，点别处接着读那一话。
func (a *app) historyRowView(c *ui.Context, h *history, day string, e historyEntry, now time.Time) {
	t := c.Theme()
	r := e.r
	m := a.strayFrom(a.mangaRef(r.manga, r.title, r.cover), r.source)
	stat := readStat(r)
	at := time.Unix(r.at, 0).In(now.Location()).Format("15:04")
	slot := "his" + day + "#" + strconv.Itoa(r.manga)
	feedCell(c, slot).Children(func() {
		row := feedHead(ui.Row(c)).Label(r.title + "，" + r.name + "，" + stat + "，" + day + " " + at + "。打开继续阅读")
		menuOn := a.rowMenu(row, slot, r.title+" 的操作", func() []menuItem {
			return []menuItem{
				{label: "继续阅读", do: func() { a.readFromHistory(h, r) }},
				{label: "查看详情", do: func() { a.openDetailFrom(m, sectionHistory) }},
				{separator: true},
				{label: "从历史记录移除", danger: true, do: func() { a.hideHistory(h, *r, now) }},
			}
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
					feedLine2(c, "正在打开…", false)
				} else {
					feedLine2(c, joinDot(r.name, stat, at), false)
				}
				if e.more > 0 {
					feedMeta(c, "这天还读了 "+strconv.Itoa(e.more)+" 话")
				}
			})
			if !r.done {
				iconPill(c, "继续阅读《"+r.title+"》", iconPlay).Tooltip("继续阅读").OnClick(func() { a.readFromHistory(h, r) })
			}
			// 移除只在悬停或键盘移进这一格时露出来，平时不占眼
			bin := ui.ButtonBase(c.Key("hide")).Label("移除《"+r.title+"》这条记录").Tooltip("从历史记录移除").
				Size(ctrlH, ctrlH).Radius(ctrlR).Center().Shrink(0).TextColor(t.TextMuted)
			if bin.Hovered() {
				bin.TextColor(t.Danger)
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

// readFromHistory 接着读历史里的那一话：和更新页一样先取这部的章节，读完按 Esc 回到历史。
func (a *app) readFromHistory(h *history, r *read) {
	if h.opening != 0 {
		return
	}
	h.opening = r.id
	a.readChapterByID(a.strayFrom(a.mangaRef(r.manga, r.title, r.cover), r.source), r.id, entryKey(entryHistory, r.id), func() { h.opening = 0 })
}

func (a *app) historyBar(c *ui.Context) {
	h := a.history
	if h == nil || h.ctrlY == 0 {
		return
	}
	stuck := barStuck(&h.list, h.ctrlY)
	// 左边是范围，右边是搜索，不放统计数字
	stickyBar(c, stuck, h.ctrlY, barGroupW(searchMinW), func(float32) {
		if capsuleTabs(c.Key("range"), &h.seg, "全部", "未读完").Label("范围").Shrink(0).Changed() {
			h.list.ScrollTo(0, ui.Start)
		}
	}, func() { searchBox(c, &h.query, "在历史里找", 220) })
}

// searchBox 是控件行右边的搜索胶囊：有字时右边带清除，Esc 也清除。
func searchBox(c *ui.Context, query *string, placeholder string, w float32) {
	t := c.Theme()
	ui.Row(c.Key(placeholder)).Width(w).MinWidth(98).Shrink(100).Height(ctrlH).Padding(0, 4, 0, 12).Gap(6).Radius(ctrlR).
		AlignItems(ui.Center).Background(fillColor(t)).Children(func() {
		ui.Icon(c, iconSearch).Size(14, 14).Opacity(0.6)
		in := ui.TextInput(c.Key("q"), query).Label(placeholder).Placeholder(placeholder).
			Grow(1).MinWidth(0).Padding(0).Background(ui.Transparent).Border(0, ui.Transparent).FontSize(fontBody)
		if *query == "" {
			return
		}
		in.OnShortcut(0, ui.KeyEscape, func() { *query = "" })
		clear := ui.ButtonBase(c).Label("清除搜索").Tooltip("清除搜索（Esc）").Size(24, 24).Radius(12).Center().Shrink(0).
			TextColor(t.TextMuted).Children(func() { ui.Icon(c, iconClose).Size(10, 10) })
		if clear.Hovered() {
			clear.Background(ui.RGBA(128, 128, 128, 0.2))
		}
		clear.OnClick(func() { *query = "" })
	})
}
