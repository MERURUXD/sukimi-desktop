package main

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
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
	id, manga           int
	name, title, source string // source 是图源名，可能是空的
	fetched             int64  // 秒
	read                bool
}

// updates 是更新页：已经取到的章节和检查更新的状态。
type updates struct {
	rows      []update // 服务端给的顺序，已去掉加入书库时一并抓到的
	raw       int      // 服务端给过的条数，下一页从这里接着取
	total     int
	more      bool
	loading   bool
	stale     bool
	err       string
	gen       int   // 整个重取时加一，之前在路上的下一页作废
	lastCheck int64 // 毫秒，0 表示还不知道
	opening   int   // 正在打开的那话，0 表示没有
	list      ui.ListState
	lines     []feedLine // 这一帧的列表行，按 built 和列数排
	ctrlY     float32    // 标题下控件那一行上一帧在窗口里的高度，见 updatesBar

	// 一部同一天出了好几话时合成一组，展开着的那些：键是日子和作品 id（新抓到一话时组里最新那话会变）
	open map[string]*bool

	// 拍平成列表行的结果，按 rev 和日期缓存
	rev, builtRev int
	builtDay      string
	built         []updateDay
}

// updateDay 是一天抓到的更新：每部一项，项是这部这天各话在 rows 里的下标（新的在前）。
type updateDay struct {
	label  string
	count  int // 一共几话
	groups [][]int
}

// subscribe 订阅检查更新的进度。
func (a *app) subscribe() {
	live := a.session.Live()
	gen, ctx := a.gen, a.sessionCtx
	live.OnState = func(up bool) {
		a.post(func() {
			if gen != a.gen {
				return
			}
			a.live = up
			if up {
				if a.wasLive {
					a.catchUp()
				}
				a.wasLive = true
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
		a.roundEnded()
	}
	if !was && j.running {
		a.pollUpdates()
	}
}

// roundEnded 在一轮检查结束后重取更新列表、检查时间和书库；新章节的提醒跟着列表走（noticeFeed）。
func (a *app) roundEnded() {
	if u := a.updates; u != nil {
		a.loadUpdates(u, 0, max(updatesPage, u.raw))
		a.loadLastCheck(u)
	}
	a.loadLibrary()
	a.homeStale() // 读完的作品有了新的一话，回到继续阅读里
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
		if a.updates.stale && !a.updates.loading {
			a.loadUpdates(a.updates, 0, max(updatesPage, a.updates.raw))
		}
		return a.updates
	}
	u := &updates{}
	u.list.Key = func(i int) any {
		k := i - u.lead()
		switch {
		case i == 0:
			return "head"
		case k < 0:
			return "note"
		case k < len(u.lines):
			ln := u.lines[k]
			g := u.built[ln.day]
			if ln.from < 0 {
				return "d" + g.label
			}
			return "m" + g.label + "#" + strconv.Itoa(u.rows[g.groups[ln.from][0]].manga)
		}
		return "foot"
	}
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
		u.stale = false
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
			var newest int64
			for _, n := range r.Chapters.Nodes {
				fetched := seconds(n.FetchedAt, false)
				newest = max(newest, fetched)
				// 加入书库（或迁移）那一刻一并抓到的不算更新，和网页版一样
				if fetched <= seconds(n.Manga.User.InLibraryAt, false) {
					continue
				}
				rows = append(rows, update{n.Id, n.Manga.Id, n.Name, n.Manga.Title, sourceName(n.Manga.Source), fetched, n.User.IsRead})
			}
			if offset == 0 {
				u.rows, u.raw = rows, 0
				a.noticeFeed(rows, newest)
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
	a.readChapterByID(a.mangaRef(row.manga, row.title, ""), row.id, entryKey(entryUpdate, row.id), func() { u.opening = 0 })
}

// 更新、历史、下载页里的一格作阅读器的入口，后面跟话的 id
const (
	entryUpdate   = "upd"
	entryHistory  = "his"
	entryDownload = "dl"
)

// readChapterByID 直接打开 m 的 chapterID 那一话：先取这部的章节，不显示详情页，
// 读完按 Esc 回到原来那一栏。from 是点的哪个入口（见 readerEntry）。取到之后（不论成败）调 done。
func (a *app) readChapterByID(m *manga, chapterID int, from string, done func()) {
	if a.libraryWriting {
		a.message = "正在更新书库，请稍后再试"
		done()
		return
	}
	a.enterFrom(from)
	d := &detail{m: m}
	bookmarkRevision := a.bookmarkSnapshot()
	downloadRevision := a.downloadSnapshot()
	a.readerRequest++
	request := a.readerRequest
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.MangaDetail(ctx, s, m.id)
		return func() {
			done()
			if request != a.readerRequest {
				return
			}
			if err != nil {
				a.message = "打开失败：" + err.Error()
				return
			}
			d.fill(r)
			a.restoreBookmarks(d, bookmarkRevision)
			a.restoreDetailDownloads(d, downloadRevision)
			if i := slices.IndexFunc(d.chapters, func(c chapter) bool { return c.id == chapterID }); i >= 0 {
				a.openChapter(d, i, from)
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

// mangaRef 是 id 那部作品：书库里有就用书库的，没有就用一份临时的（同一个会话里按 id 共用，封面只下一次）。
func (a *app) mangaRef(id int, title, cover string) *manga {
	if m := a.mangaByID(id); m != nil {
		return m
	}
	if m := a.strays[id]; m != nil {
		return m
	}
	if a.strays == nil {
		a.strays = map[int]*manga{}
	}
	m := &manga{id: id, title: title, path: cover, search: strings.ToLower(title)}
	a.strays[id] = m
	return m
}

// strayFrom 给图源里搜到的、不在书库的作品记上图源：整个图源标了 NSFW 时它们也算。
func (a *app) strayFrom(m *manga, source string) *manga {
	if m.source == "" {
		m.source = source
	}
	return m
}

// build 把章节按抓取的日子分组，同一天同一部的几话合成一项；
// 每天里有没读的排前面，同一档保持抓取时间新的在前。
func (u *updates) build(now time.Time) []updateDay {
	today := now.Format(time.DateOnly)
	if u.built != nil && u.builtRev == u.rev && u.builtDay == today {
		return u.built
	}
	out := []updateDay{}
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
		out = append(out, updateDay{label: day, count: j - i, groups: groups})
		i = j
	}
	u.built, u.builtRev, u.builtDay = out, u.rev, today
	return out
}

// lead 是整页列表里更新各行前面有几项：标题，一行也没有时（载入失败或还没有更新）再加一行提示。
// 已经有行时载入失败的提示在底部，见 updatesView。
func (u *updates) lead() int {
	if len(u.rows) == 0 && (u.err != "" || !u.loading && !u.more) {
		return 2
	}
	return 1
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
	iconRefresh = lucide(`<path d="M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/><path d="M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16"/><path d="M16 16h5v5"/>`)
	iconChevron = lucide(`<path d="m9 6 6 6-6 6"/>`)
)

// 行悬停时的底色，深浅色都只是一层淡灰
var rowHover = ui.RGBA(128, 128, 128, 0.1)

// updatesView 和书库一样整页一个列表：第 0 行是标题和给控件留的位置，
// 之后是可能有的一行提示、按天分组、几列排的各项，最后是底部的转圈或提示。控件在 updatesBar 里。
func (a *app) updatesView(c *ui.Context) {
	u, t, now := a.openUpdates(), c.Theme(), c.Now()
	days := u.build(now)
	box := ui.Box(c).Grow(1)
	cols := feedCols(box)
	sizes := make([]int, len(days))
	for i, d := range days {
		sizes[i] = len(d.groups)
	}
	u.lines = feedLayout(sizes, cols)
	lead := u.lead()
	n := lead + len(u.lines) + 1
	// 快到底时接着取下一页。刚加进书库的长篇，加入时抓到的几十话都不算更新，
	// 可能占满整页，这时列表是空的也要接着取
	if _, last := u.list.Visible(); u.more && !u.loading && u.err == "" && last >= n-6 {
		a.loadUpdates(u, u.raw, updatesPage)
	}
	box.Children(func() {
		ui.List(c, &u.list, n, func(i int) {
			k := i - lead
			switch {
			case i == 0:
				ui.Column(c).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(14).Children(func() {
					pageTitle(c, "更新", "")
					u.ctrlY = ui.Box(c).Height(barH - 2*shelfPad).Bounds().Y
				})
			case k < 0:
				a.updatesNote(c, u)
			case k == len(u.lines):
				// 内容左边和各项里的封面对齐
				foot := ui.Column(c).Padding(28, shelfRight, 64, pageLeft+feedPad).AlignItems(ui.Start)
				foot.Children(func() {
					switch {
					case u.loading:
						ui.Spinner(c)
					case u.err != "" && len(days) > 0:
						// 接着取的那页失败了：提示放在滚到的底部，标题下面的那行已经滚出去看不见
						a.loadFailed(c, u)
					case u.more && u.err == "":
						ui.Text(c, "滚到底会接着载入更早的更新").FontSize(fontSmall).TextColor(t.TextMuted)
					}
				})
			default:
				ln := u.lines[k]
				d := days[ln.day]
				if ln.from < 0 {
					sectionHead(c, d.label, strconv.Itoa(d.count)+" 话", nil).Padding(30, shelfRight, 10, pageLeft+feedPad)
					return
				}
				feedRow(c, ln, cols, func(j int) { a.updateRowView(c, u, d.label, d.groups[j], now) })
			}
		}).Fill()
	})
}

// updatesNote 是还没有一行更新时控件行下面的提示：载入失败可以重试，或者还没有更新。
func (a *app) updatesNote(c *ui.Context, u *updates) {
	t := c.Theme()
	note := ui.Column(c).Padding(56, shelfRight, 0, pageLeft+feedPad)
	if u.err != "" {
		note.Children(func() { a.loadFailed(c, u) })
		return
	}
	note.Gap(6).Children(func() {
		ui.Text(c, "还没有更新").FontSize(fontTitle).FontWeight(600)
		ui.Text(c, "书库里的漫画出了新章节会列在这里，按抓取的日子分组").FontSize(fontSmall).TextColor(t.TextMuted)
	})
}

// loadFailed 是「更新载入失败」和重试，重试整个重取。
func (a *app) loadFailed(c *ui.Context, u *updates) {
	ui.Column(c).Gap(14).AlignItems(ui.Start).Children(func() {
		ui.Text(c, u.err).FontSize(fontBody).Wrap()
		softButton(c, "重试").OnClick(func() { a.loadUpdates(u, 0, max(updatesPage, u.raw)) })
	})
}

func (a *app) updatesBar(c *ui.Context) {
	u := a.updates
	if u == nil || u.ctrlY == 0 {
		return
	}
	stuck := barStuck(&u.list, u.ctrlY)
	stickyBar(c, stuck, u.ctrlY, 0, func(k float32) { a.updatesStatus(c, u, k) }, func() { a.updatesCheck(c) })
}

// barStatus 是控件行左边那组只有状态字时的一行：吸住后字不贴着玻璃的圆角，k 是吸住的程度（stickyProgress）。
func barStatus(c *ui.Context, k float32) ui.Element {
	return ui.Row(c).MinWidth(0).Height(ctrlH).Gap(8).AlignItems(ui.Center).ClipX().Padding(0, 12*k)
}

// updatesStatus 是控件行的左半：检查状态。
func (a *app) updatesStatus(c *ui.Context, u *updates, k float32) {
	t := c.Theme()
	running := a.job != nil && a.job.running
	barStatus(c, k).Children(func() {
		if running {
			ui.Text(c, "正在检查："+strconv.Itoa(a.job.done)+" / "+strconv.Itoa(a.job.total)).
				FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
			if a.job.total > 0 {
				ui.Progress(c, float64(a.job.done)/float64(a.job.total)).Label("检查进度").
					Width(140).Height(4).Radius(2).Shrink(0).Margin(0, 0, 0, 2).Background(trackColor(t))
			}
			return
		}
		if u.lastCheck > 0 {
			ui.Text(c, "上次检查："+ago(time.UnixMilli(u.lastCheck), c.Now())).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
			ui.Text(c, "·").FontSize(fontSmall).TextColor(t.TextMuted)
			c.After(time.Minute) // 「几分钟前」要跟着走
		}
		// 圆点和侧栏底部服务端那行同一个颜色
		dot, live := t.TextMuted, "实时推送未连接"
		if a.live {
			dot, live = t.Success, "实时推送已连接"
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dot)
			ui.Text(c, live).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
	})
}

// updatesCheck 是右半的主按钮「检查更新」。
// 这页没有封面色可跟，主按钮用黑白（主题里的强调色就是正文色）。
func (a *app) updatesCheck(c *ui.Context) {
	t := c.Theme()
	running := a.job != nil && a.job.running
	label, bg, fg := "检查更新", t.Accent, t.AccentText
	check := ui.ButtonBase(c).Height(ctrlH).Padding(0, 16, 0, 13).Gap(7).Radius(ctrlR).Shrink(0)
	switch {
	case running:
		// 检查中换成禁用的玻璃按钮，跟书库那颗检查更新一样
		label, bg, fg = "检查中…", ui.Transparent, t.TextMuted
		glassButton(check, t, false).Disabled(true)
	case check.Hovered():
		bg = t.AccentHover
	}
	check.Label(label).Background(bg).TextColor(fg).Children(func() {
		ui.Icon(c, iconRefresh).Size(15, 15)
		ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(fg)
	}).OnClick(a.checkUpdates)
}

// updateRowView 是一部作品这天的更新，照网页版：一话的直接是那一话；几话的合成一组，
// 点开往下展开各话。点封面进详情，点一话读那一话。
func (a *app) updateRowView(c *ui.Context, u *updates, day string, g []int, now time.Time) {
	first := u.rows[g[0]]
	slot := "upd" + day + "#" + strconv.Itoa(first.manga)
	m := a.mangaRef(first.manga, first.title, "")
	at := time.Unix(first.fetched, 0).In(now.Location()).Format("15:04")
	feedCell(c, slot).Children(func() {
		if len(g) == 1 {
			a.updateSingle(c, u, day, first, m, slot, at)
		} else {
			a.updateGroup(c, u, day, g, m, slot, at)
		}
	})
}

// updateMenu 是一格的右键菜单。
func (a *app) updateMenu(row ui.Element, slot, title string, m *manga) bool {
	return a.rowMenu(row, slot, title+" 的操作", func() []menuItem {
		return []menuItem{{label: "查看作品详情", do: func() { a.openDetailFrom(m, sectionUpdate) }}}
	})
}

// updateSingle 是这天只出了一话：书名、话名、图源和时间三行。
func (a *app) updateSingle(c *ui.Context, u *updates, day string, ch update, m *manga, slot, at string) {
	state := "已读"
	if !ch.read {
		state = "未读"
	}
	row := feedHead(ui.Row(c)).Label(ch.title + "，" + ch.name + "，" + state + "，" + day + " " + at + "。打开阅读")
	menuOn := a.updateMenu(row, slot, ch.title, m)
	if row.Hovered() || row.FocusWithin() || menuOn {
		row.Background(rowHover)
	}
	row.Children(func() {
		a.feedCover(c, m, sectionUpdate, slot)
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if !ch.read {
					unreadDot(c, true, 8)
				}
				feedTitle(c, ch.title, ch.read)
			})
			if u.opening == ch.id {
				feedLine2(c, "正在打开…", false)
			} else {
				feedLine2(c, ch.name, !ch.read)
			}
			feedMeta(c, joinDot(ch.source, at))
		})
	})
	row.OnClick(func() { a.readUpdate(u, ch) })
	a.entryAt(entryKey(entryUpdate, ch.id), row, feedItemR)
}

// updateGroup 是这天出了几话：叠起来的封面带话数，「最新一话 等 N 话 · M 话未读」，
// 右边的箭头表示能展开；点开在下面列出各话，新的在前（和网页版一样）。
func (a *app) updateGroup(c *ui.Context, u *updates, day string, g []int, m *manga, slot, at string) {
	t := c.Theme()
	first := u.rows[g[0]]
	unread := 0
	for _, k := range g {
		if !u.rows[k].read {
			unread++
		}
	}
	if u.open == nil {
		u.open = map[string]*bool{}
	}
	open := u.open[slot]
	if open == nil {
		open = new(bool)
		u.open[slot] = open
	}
	n := strconv.Itoa(len(g))
	summary := first.name + " 等 " + n + " 话"
	label := first.title + "，" + n + " 话"
	if unread > 0 {
		summary += " · " + strconv.Itoa(unread) + " 话未读"
		label += "，" + strconv.Itoa(unread) + " 话没读"
	}
	parts := ui.CollapsibleBase(c.Key("group"), open)
	head := feedHead(parts.Trigger).Label(label + "，" + day + " " + at)
	menuOn := a.updateMenu(head, slot, first.title, m)
	if head.Hovered() || head.FocusWithin() || menuOn {
		head.Background(rowHover)
	}
	head.Children(func() {
		a.feedStack(c, m, len(g), sectionUpdate, slot)
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if unread > 0 {
					unreadDot(c, true, 8)
				}
				feedTitle(c, first.title, unread == 0)
			})
			feedLine2(c, summary, unread > 0)
			feedMeta(c, joinDot(first.source, at))
		})
		ui.Icon(c, iconChevronDown).Size(22, 22).Shrink(0).TextColor(t.TextMuted).
			Transform(ui.Rotation(180 * parts.Progress()))
	})
	if panel := parts.Panel(func() {
		for _, k := range g {
			a.updateNested(c, u, day, u.rows[k])
		}
		ui.Box(c).Height(8)
	}); panel.Valid() {
		panel.Opacity(parts.Progress())
	}
}

// updateNested 是展开的组里的一话：左边空出封面的宽，话名和时间两行，点了读这一话。
func (a *app) updateNested(c *ui.Context, u *updates, day string, ch update) {
	t := c.Theme()
	state := "已读"
	if !ch.read {
		state = "未读"
	}
	at := time.Unix(ch.fetched, 0).Format("15:04")
	// 读屏名字带上书名：几部都有「第 5 话」，单念话名分不清是哪部的
	row := ui.ButtonBase(c.Key(ch.id)).Label(ch.title+" "+ch.name+"，"+state).Padding(6, 14, 6, feedPad).Gap(18).
		Radius(feedItemR).AlignItems(ui.Center).Justify(ui.Start)
	if row.Hovered() {
		row.Background(rowHover)
	}
	row.Children(func() {
		ui.Box(c).Width(feedCoverW).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if !ch.read {
					unreadDot(c, true, 8)
				}
				name := ui.Text(c, ch.name).FontSize(fontBody).FontWeight(500).SingleLine().MinWidth(0)
				if ch.read {
					name.TextColor(t.TextMuted)
				}
			})
			if u.opening == ch.id {
				feedMeta(c, "正在打开…")
			} else {
				feedMeta(c, at)
			}
		})
	}).OnClick(func() { a.readUpdate(u, ch) })
	a.entryAt(entryKey(entryUpdate, ch.id), row, feedItemR)
}

// unreadDot 是没读的那个圆点；读过时留出同样的位置，行与行对齐。
func unreadDot(c *ui.Context, on bool, size float32) {
	dot := ui.Box(c).Size(size, size).Radius(size / 2).Shrink(0)
	if on {
		dot.Background(c.Theme().Text)
	}
}

// sourceName 是作品的图源名；服务端可能不给图源（图源被卸载了），这时是空的。
func sourceName[T any, P interface {
	*T
	GetDisplayName() string
}](s P) string {
	if s == nil {
		return ""
	}
	return s.GetDisplayName()
}
