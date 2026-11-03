package main

import (
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

const updatesPage = 60

// pollEvery 是推送断开时查检查进度的间隔；测试里调短。
var pollEvery = 3 * time.Second

// updateJob 是服务端检查更新的进度。推送、开始检查的回应和轮询都换算成它。
type updateJob struct {
	running     bool
	done, total int
}

// update 是更新页里的一话。
type update struct {
	id, manga   int
	name, title string
	fetched     int64 // 秒
	read        bool
}

// updates 是更新页：已经取到的章节和检查更新的状态。
type updates struct {
	rows      []update // 服务端给的顺序，已去掉加入书库时一并抓到的
	raw       int      // 服务端给过的条数，下一页从这里接着取
	total     int
	more      bool
	loading   bool
	err       string
	gen       int   // 整个重取时加一，之前在路上的下一页作废
	lastCheck int64 // 毫秒，0 表示还不知道
	open      map[int]bool
	opening   int // 正在打开的那话，0 表示没有
	list      ui.ListState

	// 拍平成列表行的结果，按 rev 和日期缓存
	rev, builtRev int
	builtDay      string
	built         []updateRow
}

// updateRow 是列表里的一行：日期标题、一部作品（一话或折起来的几话）、展开后的一话。
type updateRow struct {
	kind   int
	day    string
	count  int
	idx    []int // rows 的下标；作品行是这部这一天的全部，展开的一话行只有一个
	nested bool
}

const (
	rowDay = iota
	rowManga
	rowChapter
)

func (r updateRow) key(u *updates) any {
	switch r.kind {
	case rowDay:
		return "d" + r.day
	case rowManga:
		return "m" + r.day + "#" + strconv.Itoa(u.rows[r.idx[0]].manga)
	}
	return u.rows[r.idx[0]].id
}

// subscribe 订阅检查更新的进度。
func (a *app) subscribe() {
	live := a.session.Live()
	gen, ctx := a.gen, a.sessionCtx
	live.OnState = func(up bool) {
		a.post(func() {
			if gen == a.gen {
				a.live = up
			}
		})
	}
	go live.Subscribe(ctx, api.LibraryUpdateStatus_Operation, nil, func(data json.RawMessage) {
		var r api.LibraryUpdateStatusResponse
		if json.Unmarshal(data, &r) != nil {
			return
		}
		j := r.LibraryUpdateStatusChanged.JobsInfo
		a.post(func() {
			if gen == a.gen {
				a.jobChanged(updateJob{j.IsRunning, j.FinishedJobs, j.TotalJobs})
			}
		})
	})
}

// jobChanged 记下检查进度；一轮检查结束时重取更新列表、检查时间和书库。
func (a *app) jobChanged(j updateJob) {
	was := a.job != nil && a.job.running
	a.job = &j
	if was && !j.running {
		if u := a.updates; u != nil {
			a.loadUpdates(u, 0, max(updatesPage, u.raw))
			a.loadLastCheck(u)
		}
		a.loadLibrary()
	}
	if !was && j.running {
		a.pollUpdates()
	}
}

// pollUpdates 在检查进行中定时查进度。推送连着也查：断线重连时可能正好漏了最后一条，
// 那样会一直显示在检查。
func (a *app) pollUpdates() {
	gen, s, ctx := a.gen, a.session, a.sessionCtx
	time.AfterFunc(pollEvery, func() {
		a.post(func() {
			if gen != a.gen || a.job == nil || !a.job.running {
				return
			}
			a.later(func() func() {
				r, err := api.UpdateStatus(ctx, s)
				return func() {
					if err != nil || a.job == nil || !a.job.running {
						a.pollUpdates()
						return
					}
					j := r.LibraryUpdateStatus.JobsInfo
					a.jobChanged(updateJob{j.IsRunning, j.FinishedJobs, j.TotalJobs})
					if j.IsRunning {
						a.pollUpdates()
					}
				}
			})
		})
	})
}

// openUpdates 第一次进更新页时取列表、检查时间和有没有正在进行的检查。
func (a *app) openUpdates() *updates {
	if a.updates != nil {
		return a.updates
	}
	u := &updates{open: map[int]bool{}}
	u.list.Key = func(i int) any { return u.built[i].key(u) }
	a.updates = u
	a.loadUpdates(u, 0, updatesPage)
	a.loadLastCheck(u)
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.UpdateStatus(ctx, s)
		return func() {
			if err == nil && a.job == nil {
				j := r.LibraryUpdateStatus.JobsInfo
				a.jobChanged(updateJob{j.IsRunning, j.FinishedJobs, j.TotalJobs})
			}
		}
	})
	return u
}

// loadUpdates 从第 offset 条起取 first 条；offset 为 0 是整个重取，换掉已有的。
func (a *app) loadUpdates(u *updates, offset, first int) {
	if offset == 0 {
		u.gen++
	}
	gen := u.gen
	u.loading = true
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.UpdatesFeed(ctx, s, first, offset)
		return func() {
			if gen != u.gen {
				return
			}
			u.loading = false
			if err != nil {
				u.err = "更新载入失败：" + err.Error()
				return
			}
			u.err = ""
			var rows []update
			for _, n := range r.Chapters.Nodes {
				fetched := seconds(n.FetchedAt, false)
				// 加入书库（或迁移）那一刻一并抓到的不算更新，和网页版一样
				if fetched <= seconds(n.Manga.User.InLibraryAt, false) {
					continue
				}
				rows = append(rows, update{n.Id, n.Manga.Id, n.Name, n.Manga.Title, fetched, n.User.IsRead})
			}
			if offset == 0 {
				u.rows, u.raw = rows, 0
			} else {
				u.rows = append(u.rows, rows...)
			}
			u.raw += len(r.Chapters.Nodes)
			u.total, u.more = r.Chapters.TotalCount, r.Chapters.PageInfo.HasNextPage
			u.rev++
		}
	})
}

func (a *app) loadLastCheck(u *updates) {
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.LastUpdate(ctx, s)
		return func() {
			if err == nil {
				u.lastCheck, _ = strconv.ParseInt(r.LastUpdateTimestamp.Timestamp, 10, 64)
			}
		}
	})
}

func (a *app) checkUpdates() {
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.UpdateLibrary(ctx, s)
		return func() {
			if err != nil {
				a.message = "检查更新没开始：" + err.Error()
				return
			}
			j := r.UpdateLibrary.UpdateStatus.JobsInfo
			a.jobChanged(updateJob{j.IsRunning, j.FinishedJobs, j.TotalJobs})
		}
	})
}

// readUpdate 打开更新页里的一话：先取这部的章节，不显示详情页，读完按 Esc 回到更新页。
func (a *app) readUpdate(u *updates, row update) {
	if u.opening != 0 {
		return
	}
	u.opening = row.id
	m := a.mangaByID(row.manga)
	if m == nil {
		m = &manga{id: row.manga, title: row.title}
	}
	d := &detail{m: m}
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.MangaDetail(ctx, s, row.manga)
		return func() {
			u.opening = 0
			if err != nil {
				a.message = "打开失败：" + err.Error()
				return
			}
			d.fill(r)
			if i := slices.IndexFunc(d.chapters, func(c chapter) bool { return c.id == row.id }); i >= 0 {
				a.openChapter(d, i)
			}
		}
	})
}

func (a *app) mangaByID(id int) *manga {
	for _, m := range a.mangas {
		if m.id == id {
			return m
		}
	}
	return nil
}

// build 把章节排成列表行：按抓取的日子分组，同一天同一部的几话折成一行；
// 每天里有没读的排前面，同一档保持抓取时间新的在前。
func (u *updates) build(now time.Time) []updateRow {
	today := now.Format(time.DateOnly)
	if u.built != nil && u.builtRev == u.rev && u.builtDay == today {
		return u.built
	}
	var out []updateRow
	for i := 0; i < len(u.rows); {
		day := dayLabel(u.rows[i].fetched, now)
		j := i
		for j < len(u.rows) && dayLabel(u.rows[j].fetched, now) == day {
			j++
		}
		var groups [][]int
		at := map[int]int{}
		for k := i; k < j; k++ {
			id := u.rows[k].manga
			if g, ok := at[id]; ok {
				groups[g] = append(groups[g], k)
			} else {
				at[id] = len(groups)
				groups = append(groups, []int{k})
			}
		}
		slices.SortStableFunc(groups, func(x, y []int) int { return u.readRank(x) - u.readRank(y) })
		out = append(out, updateRow{kind: rowDay, day: day, count: j - i})
		for _, g := range groups {
			out = append(out, updateRow{kind: rowManga, day: day, idx: g})
			if len(g) > 1 && u.open[u.rows[g[0]].id] {
				for _, k := range g {
					out = append(out, updateRow{kind: rowChapter, day: day, idx: []int{k}, nested: true})
				}
			}
		}
		i = j
	}
	u.built, u.builtRev, u.builtDay = out, u.rev, today
	return out
}

// unread 数已取到的更新里有几话没读；后面还有没取的页时 more 为真，实际可能更多。
func (u *updates) unread() (n int, more bool) {
	for _, r := range u.rows {
		if !r.read {
			n++
		}
	}
	return n, u.more
}

// readRank：组里有没读的排 0，全读完排 1。
func (u *updates) readRank(g []int) int {
	for _, k := range g {
		if !u.rows[k].read {
			return 0
		}
	}
	return 1
}

// dayLabel 是抓取那天：今天、昨天，今年的写月日。
func dayLabel(sec int64, now time.Time) string {
	t := time.Unix(sec, 0).In(now.Location())
	y, m, d := now.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch {
	case !t.Before(midnight):
		return "今天"
	case !t.Before(midnight.AddDate(0, 0, -1)):
		return "昨天"
	case t.Year() == now.Year():
		return t.Format("1 月 2 日")
	}
	return t.Format("2006 年 1 月 2 日")
}

// ago 是「多久以前」，给上次检查时间用。
func ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + " 分钟前"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + " 小时前"
	}
	return strconv.Itoa(int(d.Hours()/24)) + " 天前"
}

var (
	iconRefresh  = lucide(`<path d="M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/><path d="M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16"/><path d="M16 16h5v5"/>`)
	iconChevron  = lucide(`<path d="m9 6 6 6-6 6"/>`)
	iconChevDown = lucide(`<path d="m6 9 6 6 6-6"/>`)
)

// 行悬停时的底色，深浅色都只是一层淡灰
var rowHover = ui.RGBA(128, 128, 128, 0.1)

func (a *app) updatesView(c *ui.Context) {
	u, t, now := a.openUpdates(), c.Theme(), c.Now()
	running := a.job != nil && a.job.running
	ui.Row(c).Gap(16).AlignItems(ui.End).MaxWidth(880).Padding(0, 0, 4, 0).Children(func() {
		ui.Column(c).Grow(1).Gap(6).Children(func() {
			pageTitle(c, "更新", "")
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				if running {
					ui.Text(c, "正在检查："+strconv.Itoa(a.job.done)+" / "+strconv.Itoa(a.job.total)).FontSize(13).TextColor(t.TextMuted)
					if a.job.total > 0 {
						ui.Progress(c, float64(a.job.done)/float64(a.job.total)).Width(140).Label("检查进度")
					}
					return
				}
				live := "实时推送已连接"
				if !a.live {
					live = "实时推送未连接"
				}
				status := live
				if u.lastCheck > 0 {
					status = "上次检查：" + ago(time.UnixMilli(u.lastCheck), now) + " · " + live
					c.After(time.Minute) // 「几分钟前」要跟着走
				}
				ui.Text(c, status).FontSize(13).TextColor(t.TextMuted)
			})
		})
		check := ui.PrimaryButton(c, "").Label("检查更新").Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconRefresh).Size(16, 16)
				ui.Text(c, "检查更新").FontWeight(600)
			})
		})
		if running {
			check.Disabled(true)
		}
		check.OnClick(a.checkUpdates)
	})
	if u.err != "" {
		ui.Text(c, u.err).TextColor(t.Danger).Wrap()
		ui.Button(c, "重试").OnClick(func() { a.loadUpdates(u, 0, max(updatesPage, u.raw)) })
	}
	rows := u.build(now)
	// 快到底时接着取下一页。刚加进书库的长篇，加入时抓到的几十话都不算更新，
	// 可能占满整页，这时列表是空的也要接着取
	if _, last := u.list.Visible(); u.more && !u.loading && u.err == "" && last >= len(rows)-5 {
		a.loadUpdates(u, u.raw, updatesPage)
	}
	if len(rows) == 0 {
		if u.loading || u.more {
			ui.Spinner(c)
		} else if u.err == "" {
			ui.Text(c, "还没有更新").TextColor(t.TextMuted)
		}
		return
	}
	covers := map[int]*manga{}
	for _, m := range a.mangas {
		covers[m.id] = m
	}
	ui.List(c, &u.list, len(rows), func(i int) {
		r := rows[i]
		switch r.kind {
		case rowDay:
			ui.Row(c).Gap(8).AlignItems(ui.Baseline).Padding(22, 10, 8, 10).Children(func() {
				ui.Text(c, r.day).FontSize(16).FontWeight(600)
				ui.Text(c, strconv.Itoa(r.count)+" 话").FontSize(12).TextColor(t.TextMuted)
			})
		case rowManga:
			a.updateRowView(c, u, r, covers[u.rows[r.idx[0]].manga], now)
		case rowChapter:
			a.updateRowView(c, u, r, nil, now)
		}
	}).Grow(1).MaxWidth(880)
}

func (a *app) updateRowView(c *ui.Context, u *updates, r updateRow, m *manga, now time.Time) {
	t := c.Theme()
	first := u.rows[r.idx[0]]
	read := u.readRank(r.idx) == 1
	group := r.kind == rowManga && len(r.idx) > 1
	title, sub := first.title, first.name
	switch {
	case r.nested:
		title, sub = first.name, ""
	case group:
		sub = strconv.Itoa(len(r.idx)) + " 话 · 最新 " + first.name
	}
	label := time.Unix(first.fetched, 0).Format("15:04")
	if u.opening == first.id {
		label = "正在打开…"
	}
	row := ui.Row(c).Radius(10).Gap(12).AlignItems(ui.Center)
	if r.nested {
		// 展开的一话和作品行的书名对齐：左边让出封面和间距
		row.Padding(0, 10, 0, 68).MinHeight(38).Gap(8)
	} else {
		row.Padding(8, 10)
	}
	if read {
		row.Label(title + "，已读")
	} else {
		row.Label(title + "，未读")
	}
	row.Children(func() {
		if r.nested {
			unreadDot(c, !read, 6)
			name := ui.Text(c, title).FontSize(13).SingleLine().Grow(1)
			if read {
				name.TextColor(t.TextMuted)
			}
		} else {
			ui.Box(c).Width(46).AspectRatio(3.0 / 4).Radius(5).Background(t.Surface).Clip().Children(func() {
				if m == nil {
					return
				}
				a.wantCover(m)
				if m.image != nil {
					ui.Image(c, m.image).Fill().Fit(ui.Cover).Label(m.title + " 的封面")
				}
			})
			ui.Column(c).Grow(1).Gap(3).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if !read {
						unreadDot(c, true, 7)
					}
					name := ui.Text(c, title).SingleLine()
					if read {
						name.TextColor(t.TextMuted)
					} else {
						name.FontWeight(600)
					}
				})
				if sub != "" {
					ui.Text(c, sub).FontSize(12).TextColor(t.TextMuted).SingleLine()
				}
			})
		}
		ui.Text(c, label).FontSize(12).TextColor(t.TextMuted)
		if !r.nested {
			ui.Box(c).Width(16).Center().TextColor(t.TextMuted).Children(func() {
				switch {
				case group && u.open[first.id]:
					ui.Icon(c, iconChevDown).Size(16, 16)
				case group:
					ui.Icon(c, iconChevron).Size(16, 16)
				}
			})
		}
	})
	if row.Hovered() {
		row.Background(rowHover)
	}
	row.OnClick(func() {
		if group {
			u.open[first.id] = !u.open[first.id]
			u.rev++
			return
		}
		a.readUpdate(u, first)
	}).ContextMenu(func(menu *ui.Menu) {
		if m != nil && menu.Item("查看作品详情").Chosen() {
			a.section = sectionLib
			a.openDetail(m)
		}
	})
}

// unreadDot 是没读的那个圆点；读过时留出同样的位置，行与行对齐。
func unreadDot(c *ui.Context, on bool, size float32) {
	dot := ui.Box(c).Size(size, size).Radius(size / 2)
	if on {
		dot.Background(c.Theme().Text)
	}
}
