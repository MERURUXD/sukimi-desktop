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
	"github.com/egoist/mygo/style"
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

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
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
	list      legacyListState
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
func favoriteMark() {
	unported("updates.go:favoriteMark")
}

var rowHover = style.RGBA(128, 128, 128, 0.1)

func (a *app) updatesView() {
	unported("updates.go:app.updatesView")
}

func (a *app) updatesNote(u *updates) {
	unported("updates.go:app.updatesNote")
}

func (a *app) loadFailed(u *updates) {
	c := ui.Current()
	ui.Column().Style(style.Gap(14), style.Align(style.Start)).Children(func() {
		failBlock(locales.In(c.Locale()).UpdatesLoadFailed(u.err(locales.In(c.Locale()))), func() { a.loadUpdates(u, false, max(updatesPage, u.raw)) })
	})
}

func (a *app) updatesBar() {
	u := a.updates
	if u == nil {
		return
	}
	floatIsland("updates-island", u.bar.stuck(&u.list), func() { a.updatesIsland(u) })
}

func (a *app) updatesIsland(u *updates) {
	unported("updates.go:app.updatesIsland")
}

func (a *app) updatesStatus(u *updates) {
	unported("updates.go:app.updatesStatus")
}

func (a *app) updatesCheck() {
	unported("updates.go:app.updatesCheck")
}

func (a *app) updateRowView(u *updates, date time.Time, g []int, favs map[int]bool, now time.Time) {
	c := ui.Current()
	first := u.rows[g[0]]
	day := feedDayLabel(locales.In(c.Locale()), date, now, false)
	slot := "upd" + date.Format(time.DateOnly) + "#" + strconv.Itoa(first.manga)
	m := a.mangaRef(first.manga, first.title, "")
	at := time.Unix(first.fetched, 0).In(now.Location()).Format("15:04")
	feedCell(slot).Children(func() {
		if len(g) == 1 {
			a.updateSingle(u, day, first, m, slot, at, favs[first.manga])
		} else {
			a.updateGroup(u, day, g, m, slot, at, favs[first.manga])
		}
	})
}

func (a *app) updateMenu(row ui.Element, slot, title string, m *manga) bool {
	c := ui.Current()
	return a.rowMenu(row, slot, locales.In(c.Locale()).CommonItemActions(title), func() []menuItem {
		return append([]menuItem{{label: locales.In(c.Locale()).UpdatesViewDetails(), do: func() { a.openDetailFrom(m, sectionUpdate) }}}, a.markMenuItems(m.id)...)
	})
}

func (a *app) updateSingle(u *updates, day string, ch update, m *manga, slot, at string, fav bool) {
	unported("updates.go:app.updateSingle")
}

func (a *app) updateGroup(u *updates, day string, g []int, m *manga, slot, at string, fav bool) {
	unported("updates.go:app.updateGroup")
}

func (a *app) updateNested(u *updates, day string, ch update) {
	unported("updates.go:app.updateNested")
}

// 照网页版：标已读 / 未读只在悬停或聚焦时露出（位置一直留着），下载一直在；排队、下载中换成进度，下完了是一个勾。
func (a *app) updateActions(ch update, hover bool) {
	unported("updates.go:app.updateActions")
}

func feedIconButton(key, label, tip string, icon *ui.SVG) ui.Element {
	panic(unported("updates.go:feedIconButton"))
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
func unreadDot(on bool, size float32) {
	unported("updates.go:unreadDot")
}
