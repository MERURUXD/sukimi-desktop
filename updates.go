package main

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

const updatesPage = 60

// 后台检查更新的轮询间隔；测试中会调短。
var pollEvery = 3 * time.Second

type updateJob struct {
	running     bool
	done, total int
}

type update struct {
	id, manga           int
	name, title, source string
	cover, sourceID     string // 提醒带封面用
	fetched             int64  // 秒
	read, downloaded    bool
}

type updates struct {
	rows      []update // 服务端返回顺序，已剔除入库时初始抓取的章节
	raw       int      // 服务端累计返回的原始条数（含被过滤项），从头重取时取这么多
	next      string   // 下一页的游标
	total     int
	more      bool
	loading   bool
	stale     bool
	err       catalogError
	gen       int
	lastCheck int64 // 秒，0 表示未知
	checkGen  int   // 只认最后一次发出的「上次检查」请求
	opening   int
	list      ui.ListState
	lines     []feedLine
	bar       pageBar

	// 键为「日期#作品 id」，避免新抓取章节改变首话后折叠状态丢失
	open map[string]*bool

	rev, builtRev int
	builtDay      string
	builtFavs     map[int]bool
	built         []updateDay
}

type updateDay struct {
	date   time.Time
	count  int
	groups [][]int
}

func (a *app) subscribe() {
	s, gen, ctx := a.conn, a.gen, a.sessionCtx
	onLive := func(up bool) {
		a.post(func() {
			if gen != a.gen {
				return
			}
			a.live = up
			a.liveChanged(up)
			if up {
				if a.wasLive {
					a.catchUp()
				}
				a.wasLive = true
			}
		})
	}
	go s.Watch(ctx, backend.Watcher{Live: onLive, Job: func(j backend.UpdateJob) {
		a.post(func() {
			if gen == a.gen {
				a.jobChanged(jobOf(j))
			}
		})
	}, Changed: func(ch backend.Change) {
		a.post(func() {
			if gen == a.gen {
				a.changed(ch)
			}
		})
	}})
}

func jobOf(j backend.UpdateJob) updateJob { return updateJob{j.Running, j.Done, j.Total} }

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

func (a *app) roundEnded() {
	if u := a.updates; u != nil {
		a.loadUpdates(u, false, max(updatesPage, u.raw))
		a.loadLastCheck(u)
	}
	a.loadLibrary()
	a.homeStale()
}

// 即使推送已连接也定时轮询：断线重连期间可能漏掉结束推送，避免一直卡在「检查中」。
// 每轮开始换一条新链，旧链在下一步自行停下，重连多少次都只有一条在跑。
func (a *app) pollUpdates() {
	a.updatePoll++
	a.pollUpdatesStep(a.updatePoll)
}

func (a *app) pollUpdatesStep(chain int) {
	gen, s, ctx := a.gen, a.conn, a.sessionCtx
	time.AfterFunc(pollEvery, func() {
		a.post(func() {
			if gen != a.gen || chain != a.updatePoll || a.job == nil || !a.job.running {
				return
			}
			a.later(func() func() {
				j, err := s.UpdateStatus(ctx)
				return func() {
					if chain != a.updatePoll {
						return
					}
					if err != nil || a.job == nil || !a.job.running {
						a.pollUpdatesStep(chain)
						return
					}
					a.jobChanged(jobOf(j))
					if j.Running {
						a.pollUpdatesStep(chain)
					}
				}
			})
		})
	})
}

func (a *app) openUpdates() *updates {
	if a.updates != nil {
		if a.updates.stale && !a.updates.loading {
			a.loadUpdates(a.updates, false, max(updatesPage, a.updates.raw))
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
				return "d" + g.date.Format(time.DateOnly)
			}
			return "m" + g.date.Format(time.DateOnly) + "#" + strconv.Itoa(u.rows[g.groups[ln.from][0]].manga)
		}
		return "foot"
	}
	a.updates = u
	a.loadUpdates(u, false, updatesPage)
	a.showUpdatesSnap(u)
	a.loadLastCheck(u)
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		j, err := s.UpdateStatus(ctx)
		return func() {
			if err == nil && a.job == nil {
				a.jobChanged(jobOf(j))
			}
		}
	})
	return u
}

// loadUpdates 从头取 limit 条（next 为假），或接着上次的游标取下一页。
func (a *app) loadUpdates(u *updates, next bool, limit int) {
	if !next {
		u.gen++
		u.stale = false
	}
	gen := u.gen
	u.loading = true
	s, ctx := a.conn, a.sessionCtx
	cursor := ""
	if next {
		cursor = u.next
	}
	a.later(func() func() {
		page, err := s.Updates(ctx, backend.UpdatesQuery{Cursor: cursor, Limit: limit})
		return func() {
			if gen != u.gen {
				return
			}
			u.loading = false
			if err != nil {
				u.err = detailOf(err)
				return
			}
			u.err = nil
			var rows []update
			var newest int64
			for _, n := range page.Items {
				fetched := n.Chapter.FetchedAt
				newest = max(newest, fetched)
				// 加入书库（或迁移）那一刻一并抓到的不算更新，和网页版一样
				if fetched <= n.Manga.AddedAt {
					continue
				}
				rows = append(rows, update{n.Chapter.ID, n.Manga.ID, n.Chapter.Name, n.Manga.Title, n.Manga.SourceName, n.Manga.Cover, n.Manga.SourceID,
					fetched, n.Chapter.Read, n.Chapter.Downloaded})
			}
			if next {
				u.rows = append(u.rows, rows...)
			} else {
				u.rows, u.raw = rows, 0
				a.noticeFeed(rows, newest)
			}
			u.raw += len(page.Items)
			u.total, u.next, u.more = page.Total, page.Next, page.Next != ""
			u.rev++
			if !next {
				a.saveUpdatesSnap(u)
			}
		}
	})
}

// updatesDownloadsChanged 在下载完成、入队或删除后调用：更新页的已下载以服务端列表为准，
// 正在看就重取（重取会作废在途的旧请求），没在看就等下次打开时重取。
func (a *app) updatesDownloadsChanged() {
	u := a.updates
	if u == nil {
		return
	}
	if a.section == sectionUpdate {
		a.loadUpdates(u, false, max(updatesPage, u.raw))
	} else {
		u.stale = true
	}
}

func (a *app) loadLastCheck(u *updates) {
	u.checkGen++
	gen := u.checkGen
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		at, err := s.LastUpdate(ctx)
		return func() {
			if err == nil && gen == u.checkGen {
				u.lastCheck = at
			}
		}
	})
}

func (a *app) checkUpdates() {
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		j, err := s.UpdateLibrary(ctx)
		return func() {
			if err != nil {
				a.fail(a.messages().UpdatesCheckFailed(errorDetail(a.messages(), err)))
				return
			}
			a.jobChanged(jobOf(j))
		}
	})
}

func (a *app) readUpdate(u *updates, row update) {
	if u.opening != 0 {
		return
	}
	u.opening = row.id
	a.readChapterByID(a.mangaRef(row.manga, row.title, ""), row.id, entryKey(entryUpdate, row.id), func() { u.opening = 0 })
}

const (
	entryUpdate   = "upd"
	entryHistory  = "his"
	entryDownload = "dl"
)

// 不经详情页直接拉取章节列表并打开指定话；无论成功失败都会调用 done。
func (a *app) readChapterByID(m *manga, chapterID int, from string, done func()) {
	if a.libraryWriting {
		a.say(a.messages().UpdatesBusy())
		done()
		return
	}
	a.enterFrom(from)
	d := &detail{m: m}
	bookmarkRevision := a.bookmarkSnapshot()
	downloadRevision := a.downloadSnapshot()
	a.readerRequest++
	request := a.readerRequest
	s, ctx := a.conn, a.sessionCtx
	snaps, server, cached := a.snaps, a.account, a.inLibrary(m)
	a.later(func() func() {
		// 存过这部的详情、里面也有这一话（没有就是之后才更新的），就按它直接开，不等服务端：
		// 阅读器只用章节列表翻话，进度按章节写；最新的随后取来补上书签
		if !cached {
			snaps = nil
		}
		if snap, ok := loadDetailSnap(snaps, server, s.Kind(), m.id); ok &&
			slices.ContainsFunc(snap.Chapters, func(c chapterSnap) bool { return c.ID == chapterID }) {
			return func() {
				done()
				if request != a.readerRequest {
					return
				}
				snap.fill(d)
				a.restoreBookmarks(d, 0)
				a.restoreDetailDownloads(d, 0)
				a.openChapter(d, d.indexOf(chapterID), from)
				a.refreshDetail(d)
			}
		}
		r, err := s.MangaDetail(ctx, m.id, false)
		return func() {
			done()
			if request != a.readerRequest {
				return
			}
			if err != nil {
				a.fail(a.messages().UpdatesOpenFailed(errorDetail(a.messages(), err)))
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

// 首页、筛选每帧要对大量作品查书库，线性扫会变成平方级，故按 id 建索引。
// a.mangas 有好几处直接重新赋值或增删，索引不靠调用方维护：切片换了底层数组或长度变了就重建，查到的位置对不上也重建。
type mangaIndex struct {
	of []*manga
	at map[int]int
}

func (ix *mangaIndex) stale(mangas []*manga) bool {
	return ix.at == nil || len(ix.of) != len(mangas) || len(mangas) > 0 && &ix.of[0] != &mangas[0]
}

func (ix *mangaIndex) build(mangas []*manga) {
	ix.of, ix.at = mangas, make(map[int]int, len(mangas))
	for i, m := range mangas {
		ix.at[m.id] = i
	}
}

func (a *app) mangaByID(id int) *manga {
	ix := &a.byID
	if ix.stale(a.mangas) {
		ix.build(a.mangas)
	}
	i, ok := ix.at[id]
	if !ok {
		return nil
	}
	if m := a.mangas[i]; m.id == id {
		return m
	}
	ix.build(a.mangas)
	if i, ok := ix.at[id]; ok {
		return a.mangas[i]
	}
	return nil
}

// 优先返回书库对象，否则在 strays 中按 id 复用临时对象以共享封面缓存。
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

// 为非书库临时对象补充 source id，使整源 NSFW 规则可生效。
func (a *app) strayFrom(m *manga, source string) *manga {
	if m.source == "" {
		m.source = source
	}
	return m
}

// favs 是要排到每天最前面的特别关心作品（见 updateFavorites）。
func (u *updates) build(now time.Time, favs map[int]bool) []updateDay {
	today := now.Format(time.DateOnly)
	if u.built != nil && u.builtRev == u.rev && u.builtDay == today && maps.Equal(u.builtFavs, favs) {
		return u.built
	}
	out := []updateDay{}
	for i := 0; i < len(u.rows); {
		day := localDay(time.Unix(u.rows[i].fetched, 0).In(now.Location()))
		j := i
		for j < len(u.rows) && localDay(time.Unix(u.rows[j].fetched, 0).In(now.Location())).Equal(day) {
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
		slices.SortStableFunc(groups, func(x, y []int) int { return u.rank(x, favs) - u.rank(y, favs) })
		out = append(out, updateDay{date: day, count: j - i, groups: groups})
		i = j
	}
	u.built, u.builtRev, u.builtDay, u.builtFavs = out, u.rev, today, favs
	return out
}

// 无任何更新行时顶部多占一项显示空/错误提示；已有行时失败提示改在列表底部。
func (u *updates) lead() int {
	if len(u.rows) == 0 && (u.err != nil || !u.loading && !u.more) {
		return 2
	}
	return 1
}

func (u *updates) unread() (n int, more bool) {
	for _, r := range u.rows {
		if !r.read {
			n++
		}
	}
	return n, u.more
}

// rank 是一天里的档位：没读完在前、读完在后（组里有一话没读就算没读完），各自再按特别关心、普通排。
func (u *updates) rank(g []int, favs map[int]bool) int {
	r := 2
	if slices.ContainsFunc(g, func(k int) bool { return !u.rows[k].read }) {
		r = 0
	}
	if !favs[u.rows[g[0]].manga] {
		r += 1
	}
	return r
}

// updateFavorites 同书库星标：仅书库里的特别关心算数；名单很短，每帧现算。
func (a *app) updateFavorites() map[int]bool {
	if !a.marksShown(marks.Favorite) {
		return nil
	}
	var out map[int]bool
	for id := range a.markTimes(marks.Favorite) {
		if a.mangaByID(id) != nil {
			if out == nil {
				out = map[int]bool{}
			}
			out[id] = true
		}
	}
	return out
}

// favoriteMark 是更新行里标题前的特别关心星标。
func favoriteMark(c *ui.Context) {
	ui.Icon(c, iconStarFill).Size(14, 14).Shrink(0).TextColor(c.Theme().Text).Label(locales.In(c.Locale()).LibraryFavoriteBadge())
}

var (
	iconBookCheck   = lucide(`<path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H19a1 1 0 0 1 1 1v18a1 1 0 0 1-1 1H6.5a1 1 0 0 1 0-5H20"/><path d="m9 9.5 2 2 4-4"/>`)
	iconBookOpen    = lucide(`<path d="M12 7v14"/><path d="M3 18a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h5a4 4 0 0 1 4 4 4 4 0 0 1 4-4h5a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-6a3 3 0 0 0-3 3 3 3 0 0 0-3-3z"/>`)
	iconCircleCheck = lucide(`<circle cx="12" cy="12" r="10"/><path d="m9 12 2 2 4-4"/>`)
	iconRefresh     = lucide(`<path d="M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/><path d="M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16"/><path d="M16 16h5v5"/>`)
	iconChevron     = lucide(`<path d="m9 6 6 6-6 6"/>`)
)

var rowHover = ui.RGBA(128, 128, 128, 0.1)

func (a *app) updatesView(c *ui.Context) {
	u, now := a.openUpdates(), c.Now()
	if a.updatesWantQueue() {
		a.watchQueue()
	}
	favs := a.updateFavorites()
	days := u.build(now, favs)
	box := ui.Box(c).Grow(1)
	cols := feedCols(box)
	sizes := make([]int, len(days))
	for i, d := range days {
		sizes[i] = len(d.groups)
	}
	u.lines = feedLayout(sizes, cols)
	lead := u.lead()
	n := lead + len(u.lines) + 1
	// 刚入库的长篇初始章节会被过滤，即使当前列表为空也必须继续翻页，直到拿到后续更新或无更多页
	if _, last := u.list.Visible(); u.more && !u.loading && u.err == nil && last >= n-6 {
		a.loadUpdates(u, true, updatesPage)
	}
	box.Children(func() {
		ui.List(c, &u.list, n, func(i int) {
			k := i - lead
			switch {
			case i == 0:
				ui.Column(c).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(14).Children(func() {
					pageTitle(c, locales.In(c.Locale()).NavUpdates(), "")
					u.bar.inFlow(c, &u.list, "updates-ctrl", 0, func() { a.updatesStatus(c, u) }, func() { a.updatesCheck(c) })
				})
			case k < 0:
				a.updatesNote(c, u)
			case k == len(u.lines):
				foot := ui.Column(c).Padding(28, shelfRight, 64, pageLeft+feedPad).AlignItems(ui.Start)
				foot.Children(func() {
					switch {
					case u.loading:
						ui.Spinner(c)
					case u.err != nil && len(days) > 0:
						a.loadFailed(c, u)
					}
				})
			default:
				ln := u.lines[k]
				d := days[ln.day]
				if ln.from < 0 {
					sectionHead(c, feedDayLabel(locales.In(c.Locale()), d.date, now, false), locales.In(c.Locale()).UpdatesChapterCount(d.count), nil).Padding(30, shelfRight, 10, pageLeft+feedPad)
					return
				}
				feedRow(c, ln, cols, func(j int) { a.updateRowView(c, u, d.date, d.groups[j], favs, now) })
			}
		}).Fill()
		topEdgeScrim(c, "updates-scrim", u.bar.stuck(&u.list))
	})
}

func (a *app) updatesNote(c *ui.Context, u *updates) {
	note := ui.Column(c).Padding(56, shelfRight, 0, pageLeft+feedPad)
	if u.err != nil {
		note.Children(func() { a.loadFailed(c, u) })
		return
	}
	note.Gap(6).Children(func() {
		emptyBlock(c, locales.In(c.Locale()).UpdatesEmpty(), locales.In(c.Locale()).UpdatesEmptyHint())
	})
}

func (a *app) loadFailed(c *ui.Context, u *updates) {
	ui.Column(c).Gap(14).AlignItems(ui.Start).Children(func() {
		failBlock(c, locales.In(c.Locale()).UpdatesLoadFailed(u.err(locales.In(c.Locale()))), func() { a.loadUpdates(u, false, max(updatesPage, u.raw)) })
	})
}

func (a *app) updatesBar(c *ui.Context) {
	u := a.updates
	if u == nil {
		return
	}
	floatIsland(c, "updates-island", u.bar.stuck(&u.list), func() { a.updatesIsland(c, u) })
}

func (a *app) updatesIsland(c *ui.Context, u *updates) {
	t := c.Theme()
	m := locales.In(c.Locale())
	running := a.job != nil && a.job.running
	ui.Row(c).Height(barBtn).Padding(0, 10, 0, 14).Gap(6).AlignItems(ui.Center).Children(func() {
		dot := t.TextMuted
		if a.live {
			dot = t.Success
		}
		ui.Box(c).Size(6, 6).Radius(3).Background(dot)
		ui.Text(c, m.NavUpdates()).FontSize(fontBody).FontWeight(600).SingleLine()
		if running {
			ui.Text(c, m.UpdatesCheckProgress(a.job.done, a.job.total)).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
		}
	})
	label, fg := m.UpdatesCheck(), t.AccentText
	check := ui.ButtonBase(c).Height(barBtn).Padding(0, 14).Gap(6).Radius(barBtn / 2).Shrink(0)
	if running {
		label, fg = m.UpdatesChecking(), t.TextMuted
		check.Disabled(true).Background(ui.Transparent)
	} else {
		solidFace(c, check, t.Accent, barBtn/2)
	}
	check.Label(label).TextColor(fg).Children(func() {
		ui.Icon(c, iconRefresh).Size(15, 15)
		ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(fg)
	}).OnClick(a.checkUpdates)
	islandBackToTop(c, func() { u.bar.scrollTop(&u.list) })
}

func (a *app) updatesStatus(c *ui.Context, u *updates) {
	t := c.Theme()
	running := a.job != nil && a.job.running
	ui.Row(c).MinWidth(0).Height(ctrlH).Gap(8).AlignItems(ui.Center).ClipX().Children(func() {
		if running {
			ui.Text(c, locales.In(c.Locale()).UpdatesCheckProgress(a.job.done, a.job.total)).
				FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
			if a.job.total > 0 {
				ui.Progress(c, float64(a.job.done)/float64(a.job.total)).Label(locales.In(c.Locale()).UpdatesProgressLabel()).
					Width(140).Height(4).Radius(2).Shrink(0).Margin(0, 0, 0, 2).Background(trackColor(t))
			}
			return
		}
		if u.lastCheck > 0 {
			ui.Text(c, locales.In(c.Locale()).UpdatesLastCheck(ago(locales.In(c.Locale()), time.Unix(u.lastCheck, 0), c.Now()))).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
			ui.Text(c, "·").FontSize(fontSmall).TextColor(t.TextMuted)
			c.After(time.Minute) // 定时刷新「几分钟前」相对时间
		}
		dot, live := t.TextMuted, locales.In(c.Locale()).NavLiveOffline()
		if a.live {
			dot, live = t.Success, locales.In(c.Locale()).NavLiveOnline()
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dot)
			ui.Text(c, live).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
	})
}

func (a *app) updatesCheck(c *ui.Context) {
	t := c.Theme()
	running := a.job != nil && a.job.running
	label, fg := locales.In(c.Locale()).UpdatesCheck(), t.AccentText
	check := ui.ButtonBase(c).Height(ctrlH).Padding(0, 16, 0, 13).Gap(7).Radius(ctrlR).Shrink(0)
	if running {
		label, fg = locales.In(c.Locale()).UpdatesChecking(), t.TextMuted
		glassButton(check, t, false).Disabled(true).Background(ui.Transparent)
	} else {
		solidFace(c, check, t.Accent, ctrlR)
	}
	check.Label(label).TextColor(fg).Children(func() {
		ui.Icon(c, iconRefresh).Size(15, 15)
		ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(fg)
	}).OnClick(a.checkUpdates)
}

func (a *app) updateRowView(c *ui.Context, u *updates, date time.Time, g []int, favs map[int]bool, now time.Time) {
	first := u.rows[g[0]]
	day := feedDayLabel(locales.In(c.Locale()), date, now, false)
	slot := "upd" + date.Format(time.DateOnly) + "#" + strconv.Itoa(first.manga)
	m := a.mangaRef(first.manga, first.title, "")
	at := time.Unix(first.fetched, 0).In(now.Location()).Format("15:04")
	feedCell(c, slot).Children(func() {
		if len(g) == 1 {
			a.updateSingle(c, u, day, first, m, slot, at, favs[first.manga])
		} else {
			a.updateGroup(c, u, day, g, m, slot, at, favs[first.manga])
		}
	})
}

func (a *app) updateMenu(c *ui.Context, row ui.Element, slot, title string, m *manga) bool {
	return a.rowMenu(row, slot, locales.In(c.Locale()).CommonItemActions(title), func() []menuItem {
		return append([]menuItem{{label: locales.In(c.Locale()).UpdatesViewDetails(), do: func() { a.openDetailFrom(m, sectionUpdate) }}}, a.markMenuItems(m.id)...)
	})
}

func (a *app) updateSingle(c *ui.Context, u *updates, day string, ch update, m *manga, slot, at string, fav bool) {
	state := locales.In(c.Locale()).UpdatesRead()
	if !ch.read {
		state = locales.In(c.Locale()).UpdatesUnread()
	}
	row := feedHead(ui.Row(c)).Label(locales.In(c.Locale()).UpdatesEntryLabel(ch.title, ch.name, state, day, at))
	menuOn := a.updateMenu(c, row, slot, ch.title, m)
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
				if fav {
					favoriteMark(c)
				}
				feedTitle(c, ch.title, ch.read)
			})
			if u.opening == ch.id {
				feedLine2(c, locales.In(c.Locale()).CommonOpening(), false)
			} else {
				feedLine2(c, ch.name, !ch.read)
			}
			feedMeta(c, joinDot(ch.source, at))
		})
		a.updateActions(c, ch, row.Hovered() || row.FocusWithin() || menuOn)
	})
	row.OnClick(func() { a.readUpdate(u, ch) })
	a.entryAt(entryKey(entryUpdate, ch.id), row, feedItemR)
}

func (a *app) updateGroup(c *ui.Context, u *updates, day string, g []int, m *manga, slot, at string, fav bool) {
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
	msg := locales.In(c.Locale())
	summary := msg.UpdatesGroupSummary(first.name, len(g))
	chapters := msg.UpdatesChapterCount(len(g))
	label := msg.UpdatesGroupLabel(first.title, chapters, day, at)
	if unread > 0 {
		summary = joinDot(summary, msg.UpdatesGroupUnread(unread))
		label = msg.UpdatesGroupUnreadLabel(first.title, chapters, unread, day, at)
	}
	parts := ui.CollapsibleBase(c.Key("group"), open)
	head := feedHead(parts.Trigger).Label(label)
	menuOn := a.updateMenu(c, head, slot, first.title, m)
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
				if fav {
					favoriteMark(c)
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

func (a *app) updateNested(c *ui.Context, u *updates, day string, ch update) {
	t := c.Theme()
	state := locales.In(c.Locale()).UpdatesRead()
	if !ch.read {
		state = locales.In(c.Locale()).UpdatesUnread()
	}
	at := time.Unix(ch.fetched, 0).Format("15:04")
	// 读屏标签带书名以区分不同作品的同名章节
	row := ui.ButtonBase(c.Key(ch.id)).Label(locales.In(c.Locale()).UpdatesNestedLabel(ch.title, ch.name, state)).Padding(6, 14, 6, feedPad).Gap(18).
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
				feedMeta(c, locales.In(c.Locale()).CommonOpening())
			} else {
				feedMeta(c, at)
			}
		})
		a.updateActions(c, ch, row.Hovered() || row.FocusWithin())
	}).OnClick(func() { a.readUpdate(u, ch) })
	a.entryAt(entryKey(entryUpdate, ch.id), row, feedItemR)
}

// 照网页版：标已读 / 未读只在悬停或聚焦时露出（位置一直留着），下载一直在；排队、下载中换成进度，下完了是一个勾。
func (a *app) updateActions(c *ui.Context, ch update, hover bool) {
	t := c.Theme()
	tip, icon := locales.In(c.Locale()).UpdatesMarkRead(), iconBookCheck
	if ch.read {
		tip, icon = locales.In(c.Locale()).UpdatesMarkUnread(), iconBookOpen
	}
	// 读屏名字带上书名和话名：同一屏有好多个「标为已读」
	mark := feedIconButton(c, "mark", locales.In(c.Locale()).UpdatesMarkLabel(ch.title, ch.name, tip), tip, icon).Disabled(a.libraryWriting)
	if !hover && !mark.Focused() {
		mark.Opacity(0)
	}
	mark.OnClick(func() {
		a.markChapterIDs([]int{ch.id}, !ch.read, func(err error) { a.fail(a.messages().UpdatesMarkFailed(errorDetail(a.messages(), err))) })
	})
	ui.Box(c).Width(feedQueueW).Height(ctrlH).Shrink(0).AlignItems(ui.Center).Justify(ui.End).Children(func() {
		q := a.queuedDownload(ch.id)
		switch {
		case q != nil && q.state != backend.DownloadFinished:
			text := locales.In(c.Locale()).UpdatesQueued()
			switch q.state {
			case backend.DownloadFailed:
				text = locales.In(c.Locale()).UpdatesDownloadFailed()
			case backend.DownloadDownloading:
				text = locales.In(c.Locale()).UpdatesDownloading(int(q.progress * 100))
			}
			ui.Text(c, text).FontSize(fontSmall).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine()
		case ch.downloaded || q != nil:
			ui.Box(c).Size(ctrlH, ctrlH).Center().Children(func() {
				ui.Icon(c, iconCircleCheck).Size(18, 18).TextColor(t.TextMuted).Label(locales.In(c.Locale()).UpdatesDownloaded())
			})
		default:
			feedIconButton(c, "download", locales.In(c.Locale()).UpdatesEnqueueLabel(ch.title, ch.name), locales.In(c.Locale()).UpdatesDownload(), iconDownloaded).Disabled(a.downloadBusy()).
				OnClick(func() { a.runDownload(downloadCommand{kind: downloadEnqueue, ids: []int{ch.id}}) })
		}
	})
}

func feedIconButton(c *ui.Context, key, label, tip string, icon *ui.SVG) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(tip).Size(ctrlH, ctrlH).Radius(ctrlR).Center().Shrink(0)
	if b.Hovered() {
		b.Background(rowHover)
	}
	return b.Children(func() { ui.Icon(c, icon).Size(18, 18).TextColor(c.Theme().TextMuted) })
}

func (a *app) queuedDownload(chapter int) *download {
	if a.downloads == nil {
		return nil
	}
	for i := range a.downloads.queue {
		if a.downloads.queue[i].chapter == chapter {
			return &a.downloads.queue[i]
		}
	}
	return nil
}

// 已读时保留空白占位以保持各行对齐
func unreadDot(c *ui.Context, on bool, size float32) {
	dot := ui.Box(c).Size(size, size).Radius(size / 2).Shrink(0)
	if on {
		dot.Background(c.Theme().Text)
	}
}
