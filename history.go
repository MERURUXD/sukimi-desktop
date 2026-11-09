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
	ctrlY   float32
	opening int // 正在打开的那话
	hiding  bool
	stale   bool

	rev   int
	built historyBuild
}

// historyBuild 是按条件拍平的列表行，条件和数据都没变时沿用。
type historyBuild struct {
	rev, seg int
	query    string
	today    string
	rows     []historyRow
	shown    int // 作品行数
}

// historyRow 是日期标题（entry 为 nil）或一部作品那天读的最后一话。
type historyRow struct {
	day   string
	entry *read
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
		rows := h.built.rows
		switch k := i - 1; {
		case i == 0:
			return "head"
		case k < len(rows) && rows[k].entry == nil:
			return "d" + rows[k].day
		case k < len(rows):
			return rows[k].day + "#" + strconv.Itoa(rows[k].entry.manga)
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
					id: n.Id, manga: n.Manga.Id, title: n.Manga.Title, cover: deref(n.Manga.ThumbnailUrl), name: n.Name,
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

// build 按天分组，同一天同一部只留最后读的那一话（和网页版、Mihon 一样）。
func (h *history) build(now time.Time) historyBuild {
	q := strings.ToLower(strings.TrimSpace(h.query))
	today := now.Format(time.DateOnly)
	b := h.built
	if b.rows != nil && b.rev == h.rev && b.seg == h.seg && b.query == q && b.today == today {
		return b
	}
	b = historyBuild{rev: h.rev, seg: h.seg, query: q, today: today, rows: []historyRow{}}
	seen := map[string]bool{}
	day := ""
	for i := range h.rows {
		r := &h.rows[i]
		if r.hidden {
			continue
		}
		d := historyDay(r.at, now)
		key := d + "#" + strconv.Itoa(r.manga)
		if seen[key] {
			continue
		}
		// 同一天这部后面更早读的几话不再出现，筛选只看留下的这一话
		seen[key] = true
		if h.seg == 1 && r.done || q != "" && !strings.Contains(strings.ToLower(r.title), q) {
			continue
		}
		if d != day {
			b.rows = append(b.rows, historyRow{day: d})
			day = d
		}
		b.rows = append(b.rows, historyRow{day: d, entry: r})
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

// readStat 是右边那列：读完了、读到第几页（不知道页数时不编比例）。
func readStat(r *read) string {
	switch {
	case r.done:
		return "已读完"
	case r.pages > 0:
		return "已读 " + strconv.Itoa(min(r.lastPage+1, r.pages)) + "/" + strconv.Itoa(r.pages) + " 页"
	}
	return "读到第 " + strconv.Itoa(r.lastPage+1) + " 页"
}

// faintText 比 TextMuted 再淡一档，给「已读完」和时间用，比书名、章节都弱。
func faintText(t *ui.Theme) ui.Color {
	f := t.TextMuted
	f.A = uint8(float32(f.A) * 0.7)
	return f
}

// historyView 和更新页一样整页一个列表：第 0 行是标题和给控件留的位置，之后是按日分组的各行，最后是页脚。
func (a *app) historyView(c *ui.Context) {
	h, t, now := a.openHistory(), c.Theme(), c.Now()
	b := h.build(now)
	n := 1 + len(b.rows) + 1
	if _, last := h.list.Visible(); h.more && !h.loading && h.err == "" && last >= n-6 {
		a.loadHistory(h, len(h.rows))
	}
	ui.List(c, &h.list, n, func(i int) {
		k := i - 1
		switch {
		case i == 0:
			ui.Column(c).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(14).Children(func() {
				pageTitle(c, "历史", "")
				h.ctrlY = ui.Box(c).Height(barH - 2*shelfPad).Bounds().Y
			})
		case k == len(b.rows):
			a.historyFoot(c, h, b)
		case b.rows[k].entry == nil:
			ui.Text(c, b.rows[k].day).FontSize(12).FontWeight(500).TextColor(t.TextMuted).
				Padding(22, shelfRight, 2, pageLeft+8)
		default:
			ui.Column(c).Padding(0, shelfRight, 0, pageLeft).Children(func() { a.historyRowView(c, h, b.rows[k], now) })
		}
	}).Grow(1)
}

// historyFoot：转圈、载入失败、空着时的说明，或提示往下滚还有。
func (a *app) historyFoot(c *ui.Context, h *history, b historyBuild) {
	t := c.Theme()
	foot := ui.Column(c).Padding(32, shelfRight, 64, pageLeft).AlignItems(ui.Center).Gap(12)
	foot.Children(func() {
		switch {
		case h.err != "":
			ui.Text(c, h.err).FontSize(14).Wrap()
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
			ui.Text(c, title).FontSize(14).Margin(32, 0, 0, 0)
			ui.Text(c, hint).FontSize(12).TextColor(t.TextMuted)
			if q != "" && softButton(c, "清除搜索").Clicked() {
				h.query = ""
			}
		case h.more:
			ui.Text(c, "往下滚接着取更早的记录").FontSize(12).TextColor(faintText(t))
		}
	})
}

// historyRowView 是一部作品那天读的最后一话：迷你封面、书名和章节、阅读状态、时间。点了接着读那一话。
func (a *app) historyRowView(c *ui.Context, h *history, hr historyRow, now time.Time) {
	t := c.Theme()
	r := hr.entry
	m := a.mangaRef(r.manga, r.title, r.cover)
	stat := readStat(r)
	sub := r.name
	if h.opening == r.id {
		sub = "正在打开…"
	}
	key := "his" + strconv.Itoa(r.id)
	row := ui.Row(c.Key(key)).Height(60).Padding(0, 8).Gap(14).Radius(8).AlignItems(ui.Center).
		Label(r.title + "，" + r.name + "，" + stat + "，" + hr.day + " " + time.Unix(r.at, 0).Format("15:04") + "。打开继续阅读")
	menuOn := a.rowMenu(row, key, r.title+" 的操作", func() []menuItem {
		return []menuItem{
			{label: "继续阅读", do: func() { a.readFromHistory(h, r) }},
			{label: "查看详情", do: func() { a.openDetailFrom(m, sectionHistory) }},
			{separator: true},
			{label: "从历史记录移除", danger: true, do: func() { a.hideHistory(h, *r, now) }},
		}
	})
	if row.Hovered() || row.FocusWithin() || menuOn {
		row.Background(rowHover)
	}
	wide := row.LayoutBounds().W == 0 || row.LayoutBounds().W >= 460 // 窄了先收起阅读状态，封面、书名和时间一直在
	row.Children(func() {
		ui.Box(c).Size(36, 50).Shrink(0).Radius(miniR).Background(t.Surface).Clip().Children(func() {
			a.wantCover(m)
			if m.image != nil {
				ui.Image(c, m.image).Fill().Fit(ui.Cover)
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, r.title).FontSize(14).FontWeight(500).SingleLine()
			ui.Text(c, sub).FontSize(12).TextColor(t.TextMuted).SingleLine()
		})
		if wide {
			// 状态列固定宽、右对齐、等宽数字，上下几行的数字对得齐；读完的再淡一档
			fg := t.TextMuted
			if r.done {
				fg = faintText(t)
			}
			ui.Text(c, stat).FontSize(12).TextColor(fg).FontFeatures("tnum").SingleLine().Width(104).Shrink(0).
				TextAlign(ui.End).Margin(0, 6, 0, 0)
		}
		ui.Text(c, time.Unix(r.at, 0).In(now.Location()).Format("15:04")).FontSize(12).TextColor(faintText(t)).
			FontFeatures("tnum").Width(60).Shrink(0).TextAlign(ui.End)
	})
	row.OnClick(func() { a.readFromHistory(h, r) })
}

// readFromHistory 接着读历史里的那一话：和更新页一样先取这部的章节，读完按 Esc 回到历史。
func (a *app) readFromHistory(h *history, r *read) {
	if h.opening != 0 {
		return
	}
	h.opening = r.id
	a.readChapterByID(a.mangaRef(r.manga, r.title, r.cover), r.id, func() { h.opening = 0 })
}

func (a *app) historyBar(c *ui.Context) {
	h := a.history
	if h == nil || h.ctrlY == 0 {
		return
	}
	stuck := barStuck(&h.list, h.ctrlY)
	stickyBar(c, stuck, h.ctrlY, func() { a.historyControls(c, h) })
}

// historyControls：左边是范围，右边是搜索，不放统计数字。
func (a *app) historyControls(c *ui.Context, h *history) {
	ui.Row(c).Grow(1).Gap(8).AlignItems(ui.Center).ClipX().Children(func() {
		if capsuleTabs(c.Key("range"), &h.seg, "全部", "未读完").Label("范围").Shrink(0).Changed() {
			h.list.ScrollTo(0, ui.Start)
		}
		ui.Spacer(c)
		searchBox(c, &h.query, "在历史里找", 220)
	})
}

// searchBox 是控件行右边的搜索胶囊：有字时右边带清除，Esc 也清除。
func searchBox(c *ui.Context, query *string, placeholder string, w float32) {
	t := c.Theme()
	ui.Row(c.Key(placeholder)).Width(w).MinWidth(98).Shrink(100).Height(ctrlH).Padding(0, 4, 0, 12).Gap(6).Radius(ctrlR).
		AlignItems(ui.Center).Background(fillColor(t)).Children(func() {
		ui.Icon(c, iconSearch).Size(14, 14).Opacity(0.6)
		in := ui.TextInput(c.Key("q"), query).Label(placeholder).Placeholder(placeholder).
			Grow(1).MinWidth(0).Padding(0).Background(ui.Transparent).Border(0, ui.Transparent).FontSize(13)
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
