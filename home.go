package main

import (
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

type homePage struct {
	reads   []homeRead
	anyRead bool // 区分「还没开始读」与「都读完了」
	// 最近阅读记录到了服务端条数上限、凑不满也在读：一部长篇连读太多话会把别的作品挤出窗口
	readsCut bool
	loaded   bool
	loading  bool
	err      string
	gen      int
	stale    bool // 进度或历史变更后标记，下次进首页重取
	user     *int // 过滤历史隐藏记录用；nil 表示未查到，不隐藏
	cur      int
	recent   *api.RecentReadsResponse // 留着原始结果：隐藏 NSFW 的开关或标记变了要重新筛
	hideKey  homeHideKey
	opening  int
	seed     string
	batch    int
	editing  bool     // 仅当前停留有效，离开首页即重置
	ctrlY    float32  // 标题行上一帧在窗口中的 Y，homeBar 据此对齐
	adding   bool     // 添加小组件面板开着
	sheet    string   // 编辑小组件面板开着的模块，"" 是没开
	full     float32  // 整宽卡片的宽，编辑小组件面板按它排预览
	shown    []string // 本帧画出来的卡片，挪位按它找相邻的
	addAt    ui.Rect
	week     homeWeek
	stats    homeStats
	scroll   ui.ScrollState
}

// 不直接持有 *manga：最近阅读可能早于书库到达，按 id 每帧用 mangaRef 关联。
type homeRead struct {
	home.Reading
	title, cover, source string
	author, sourceName   string
	status               backend.MangaStatus
	unread               int
	at                   int64
}

func (a *app) openHome() *homePage {
	if p := a.homePage; p != nil {
		w := &p.week
		if w.asOf != 0 && w.asOf != home.WeekStart(a.now) {
			p.stale = true
		}
		w.monthSeen = w.monthSeen || a.homeShows("month")
		switch {
		case p.stale && !p.loading && !w.loading:
			a.loadHome(p)
		case !p.stale && w.want != home.Since(a.now, w.monthSeen):
			// 首次切入月视图时将起点提前至月初，仅触发一次以免失败时死循环重试
			a.loadWeek(p)
		}
		a.homeLazy(p)
		return p
	}
	// 单次运行内保持同一种子（网页版每次打开页面换种子）
	p := &homePage{seed: strconv.FormatInt(a.now.UnixNano(), 36)}
	a.homePage = p
	p.week.monthSeen = a.homeShows("month") // 月历露着就一开始从月初取，免得先取这一周再重取
	a.loadHome(p)
	a.homeLazy(p)
	a.showHomeSnap(p)
	return p
}

func (a *app) loadHome(p *homePage) {
	p.gen++
	gen := p.gen
	p.loading, p.stale = true, false
	a.loadWeek(p)
	s, ctx, known := a.gql(), a.sessionCtx, p.user
	a.later(func() func() {
		user := known
		if user == nil {
			if r, err := api.CurrentUser(ctx, s); err == nil {
				user = &r.User.Id
			}
		}
		r, err := api.RecentReads(ctx, s)
		return func() {
			if gen != p.gen {
				return
			}
			p.loading, p.user = false, user
			if err != nil {
				p.err = errorDetail(a.messages(), err)
				return
			}
			p.err, p.loaded, p.recent = "", true, r
			a.fillHome(p)
			a.saveHomeRecent(user, r)
		}
	})
}

type recentNode = api.RecentReadsChaptersChapterNodeListNodesChapterType

func (a *app) syncHomeHide() {
	if p := a.homePage; p != nil && p.recent != nil && p.hideKey != a.homeHideKey() {
		a.fillHome(p)
	}
}

// fillHome 按当前的隐藏 NSFW 设置重新挑继续阅读和这一周的阅读：同网页版从源头去掉，被去掉的由后面的补上。
func (a *app) fillHome(p *homePage) {
	p.hideKey = a.homeHideKey()
	var nodes []recentNode
	for _, n := range p.recent.Chapters.Nodes {
		var source string
		if n.Manga.Source != nil {
			source = n.Manga.Source.Id
		}
		if !a.homeHidden(a.strayFrom(a.mangaRef(n.Manga.Id, n.Manga.Title, deref(n.Manga.ThumbnailUrl)), source)) {
			nodes = append(nodes, n)
		}
	}
	p.fill(nodes, len(p.recent.Chapters.Nodes) >= recentReadsLimit, p.user, a.now.Unix())
}

// full：服务端给的条数到了上限，更早几天的阅读可能不全。
func (p *homePage) fill(nodes []recentNode, full bool, user *int, now int64) {
	reads := make([]home.Read, len(nodes))
	p.anyRead = false
	for i, n := range nodes {
		var hides []hideMark
		for _, m := range n.Meta {
			hides = appendHide(hides, m.Key, m.Value)
		}
		at := seconds(n.User.LastReadAt, false)
		reads[i] = home.Read{
			Manga: n.Manga.Id,
			Chapter: home.Chapter{ID: n.Id, Name: n.Name, Number: n.ChapterNumber, Pages: max(n.PageCount, 0), LastPage: n.User.LastPageRead,
				Read: n.User.IsRead, LastReadAt: at},
			Visible: home.Visible(at, hiddenAt(hides, user)),
		}
		if u := n.Manga.User.FirstUnreadChapter; u != nil {
			reads[i].FirstUnread = &home.Chapter{ID: u.Id, Name: u.Name, Number: u.ChapterNumber, Pages: max(u.PageCount, 0), LastPage: u.User.LastPageRead,
				LastReadAt: seconds(u.User.LastReadAt, false)}
		}
		p.anyRead = p.anyRead || reads[i].Visible
	}
	p.fillWeekReads(nodes, full, reads)
	was, _ := p.current()
	p.reads = nil
	for _, x := range home.Continue(reads, now, homeReads) {
		i := 0
		for nodes[i].Id != x.Chapter.ID {
			i++
		}
		mg := nodes[i].Manga
		var source, sourceName string
		if mg.Source != nil {
			source, sourceName = mg.Source.Id, mg.Source.DisplayName
		}
		p.reads = append(p.reads, homeRead{
			Reading: x, title: mg.Title, cover: deref(mg.ThumbnailUrl), source: source, at: x.Chapter.LastReadAt,
			author: deref(mg.Author), sourceName: sourceName, status: api.StatusOf(mg.Status), unread: mg.User.UnreadCount,
		})
	}
	p.readsCut = full && len(p.reads) < homeReads
	// 刷新后跟随此前正在看的作品，即使排序位置已前移
	p.cur = max(0, slices.IndexFunc(p.reads, func(r homeRead) bool { return r.Manga == was.Manga }))
}

func (a *app) homeManga(r homeRead) *manga {
	return a.strayFrom(a.mangaRef(r.Manga, r.title, r.cover), r.source)
}

func (p *homePage) current() (homeRead, bool) {
	if p == nil || len(p.reads) == 0 {
		return homeRead{}, false
	}
	return p.reads[p.cur%len(p.reads)], true
}

func (a *app) homeView(c *ui.Context) {
	p := a.openHome()
	a.syncHomeHide()
	box := ui.Box(c).Grow(1)
	full := max(box.LayoutBounds().W-pageLeft-shelfRight, 0)
	p.full = full
	cards, gridH := a.homeCards(p, full)
	box.Children(func() {
		ui.Scroll(c).TrackScroll(&p.scroll).Fill().Children(func() {
			ui.Column(c).Padding(shelfTop, shelfRight, homeBottom, pageLeft).Children(func() {
				a.homeTitle(c, p)
				a.homeNotice(c, p)
				a.homeGrid(c, p, cards, gridH)
			})
		})
	})
}

const homeBottom = 72

// homeNotice 放整页共有的状态：卡片可以被移除，这些提示不能跟着某张卡走。
func (a *app) homeNotice(c *ui.Context, p *homePage) {
	m := locales.In(c.Locale())
	msg, retry := "", func() {}
	switch {
	case a.homeHidePending() && p.loaded && !a.busy && !a.marksLoading(marks.NSFW):
		what := m.HomeNsfwMarksFailed()
		if !a.libraryLoaded {
			what = m.HomeLibraryFailed()
		}
		msg = m.HomeHiddenNsfwNotice(what)
		retry = func() {
			if a.libraryLoaded {
				a.loadMarks(marks.NSFW)
			} else {
				a.loadLibrary()
			}
		}
	case p.err != "":
		// 刷新失败时卡片里仍展示旧数据，但 stale 已清除且不会自动再拉，须提示用户手动重试
		msg, retry = m.HomeContinueLoadFailed(p.err), func() { a.loadHome(p) }
	default:
		return
	}
	pageProblem(c, msg, retry).Margin(0, 0, homeTitleGap, 0)
}
