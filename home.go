package main

import (
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type homePage struct {
	reads   []homeRead
	anyRead bool // 区分「还没开始读」与「都读完了」
	// 最近阅读记录到了服务端条数上限、凑不满也在读：一部长篇连读太多话会把别的作品挤出窗口
	readsCut bool
	loaded   bool
	loading  bool
	// recentRev：recent 每换一份（取到或从本机快照恢复）加一，小组件据此分辨是不是新取的数据（gen 还会因作废而变）
	recentRev int
	err       catalogError
	gen       int
	stale     bool // 进度或历史变更后标记，下次进首页重取
	cur       int
	// 继续阅读进度条上次停在哪
	contFrac    float32
	contFracSet bool
	contShades  map[contShadeSlot]*contShade
	recent      []backend.Read // 留着原始结果：隐藏 NSFW 的开关或标记变了要重新筛；nil 是还没取到
	hideKey     homeHideKey
	opening     int
	seed        string
	batch       int
	editing     bool     // 仅当前停留有效，离开首页即重置
	ctrlY       float32  // 标题行上一帧在窗口中的 Y，homeBar 据此对齐
	adding      bool     // 添加小组件面板开着
	sheet       string   // 编辑小组件面板开着的模块，"" 是没开
	full        float32  // 整宽卡片的宽，编辑小组件面板按它排预览
	shown       []string // 本帧画出来的卡片，挪位按它找相邻的
	addAt       ui.Rect
	week        homeWeek
	stats       homeStats
	drag        homeDrag
	scroll      *ui.ScrollState
	viewport    ui.Element // 首页滚动区：月历浮层按它的可见范围定朝向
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
	p := a.newHomePage(a.homeShows("month")) // 月历露着就一开始从月初取，免得先取这一周再重取
	a.homeLazy(p)
	return p
}

// newHomePage 建首页数据并开始取；不碰首页的模块与布局，小组件没进过首页也能用。
func (a *app) newHomePage(monthSeen bool) *homePage {
	// 单次运行内保持同一种子（网页版每次打开页面换种子）
	p := &homePage{seed: strconv.FormatInt(a.now.UnixNano(), 36), scroll: ui.NewScrollState()}
	a.homePage = p
	p.week.monthSeen = monthSeen || a.widgets != nil // 小组件大号有本月月历
	a.loadHome(p)
	a.showHomeSnap(p)
	return p
}

func (a *app) loadHome(p *homePage) {
	p.gen++
	gen := p.gen
	p.loading, p.stale = true, false
	a.loadWeek(p)
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		r, err := s.RecentReads(ctx)
		return func() {
			if gen != p.gen {
				return
			}
			p.loading = false
			defer a.finishTrackingQuit() // 退出时等着这次取完（小组件要用）
			if err != nil {
				p.err = detailOf(err)
				return
			}
			p.err, p.loaded, p.recent = nil, true, r
			p.recentRev++
			a.fillHome(p)
			a.saveHomeRecent(r)
		}
	})
}

func (a *app) syncHomeHide() {
	if p := a.homePage; p != nil && p.recent != nil && p.hideKey != a.homeHideKey() {
		a.fillHome(p)
	}
}

// fillHome 按当前的隐藏 NSFW 设置重新挑继续阅读和这一周的阅读：同网页版从源头去掉，被去掉的由后面的补上。
func (a *app) fillHome(p *homePage) {
	p.hideKey = a.homeHideKey()
	var nodes []backend.Read
	for _, n := range p.recent {
		if !a.homeHidden(a.strayFrom(a.mangaRef(n.Manga.ID, n.Manga.Title, n.Manga.Cover), n.Manga.SourceID)) {
			nodes = append(nodes, n)
		}
	}
	p.fill(nodes, len(p.recent) >= backend.RecentReadsLimit, a.now.Unix(), a.personalRepresentative)
	a.writeContinueWidget(p)
}

// full：服务端给的条数到了上限，更早几天的阅读可能不全。
func (p *homePage) fill(nodes []backend.Read, full bool, now int64, representative func(int) int) {
	reads := make([]home.Read, len(nodes))
	p.anyRead = false
	for i, n := range nodes {
		c := n.Chapter
		reads[i] = home.Read{
			Manga: n.Manga.ID,
			Chapter: home.Chapter{ID: c.ID, Name: c.Name, Number: c.Number, Pages: c.Pages, LastPage: c.LastPage,
				Read: c.Read, LastReadAt: c.LastReadAt},
			Visible: home.Visible(c.LastReadAt, c.HiddenAt),
		}
		if u := n.FirstUnread; u != nil {
			reads[i].FirstUnread = &home.Chapter{ID: u.ID, Name: u.Name, Number: u.Number, Pages: u.Pages, LastPage: u.LastPage,
				LastReadAt: u.LastReadAt}
		}
		p.anyRead = p.anyRead || reads[i].Visible
	}
	p.fillWeekReads(nodes, full, reads)
	was, _ := p.current()
	p.reads = nil
	byChapter := make(map[int]backend.Manga, len(nodes))
	for _, node := range nodes {
		byChapter[node.Chapter.ID] = node.Manga
	}
	seen := make(map[int]bool)
	for _, x := range home.Continue(reads, now, len(reads)) {
		id := representative(x.Manga)
		if seen[id] {
			continue
		}
		seen[id] = true
		mg := byChapter[x.Chapter.ID]
		p.reads = append(p.reads, homeRead{
			Reading: x, title: mg.Title, cover: mg.Cover, source: mg.SourceID, at: x.Chapter.LastReadAt,
			author: mg.Author, sourceName: mg.SourceName, status: mg.Status, unread: mg.Unread,
		})
		if len(p.reads) == homeReads {
			break
		}
	}
	p.readsCut = full && len(p.reads) < homeReads
	// 刷新后跟随此前正在看的作品，即使排序位置已前移
	p.cur = max(0, slices.IndexFunc(p.reads, func(r homeRead) bool { return representative(r.Manga) == representative(was.Manga) }))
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

func (a *app) homeView() {
	c := ui.Current()
	p := a.openHome()
	if p.scroll == nil {
		p.scroll = ui.NewScrollState()
	}
	a.syncHomeHide()
	ui.Watch(epoch.Get, func(_, _ int) {
		a.openHome()
		a.syncHomeHide()
	})
	box := ui.Box().Style(style.Grow(1))
	boxSize := box.Size()
	winSize := c.Size()
	box.Children(func() {
		p.viewport = ui.ScrollView().TrackScroll(p.scroll).Style(style.Width(style.Fill), style.Height(style.Fill))
		// 可见区尺寸在排版后才更新：这时重量开着的月历浮层，窗口变矮时朝向与高度跟着变
		ui.Watch(p.viewport.Size().Get, func(_, _ ui.Size) {
			if p.week.remeasurePop(p.viewport) {
				touch()
			}
		})
		p.viewport.Children(func() {
			ui.Column().Style(style.Padding(shelfTop, shelfRight, homeBottom, pageLeft)).Children(func() {
				a.homeTitle(p)
				ui.Dynamic(func() {
					epoch.Get()
					a.homeNotice(p)
				})
				a.homeGrid(p, func() float32 {
					bw := boxSize.Get().Width
					if bw <= 0 {
						bw = winSize.Get().Width
					}
					return max(bw-pageLeft-shelfRight, 0)
				})
			})
		})
	})
}

const homeBottom = 72

// homeNotice 放整页共有的状态：卡片可以被移除，这些提示不能跟着某张卡走。
func (a *app) homeNotice(p *homePage) {
	c := ui.Current()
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
	case p.err != nil:
		// 刷新失败时卡片里仍展示旧数据，但 stale 已清除且不会自动再拉，须提示用户手动重试
		msg, retry = m.HomeContinueLoadFailed(p.err(m)), func() { a.loadHome(p) }
	default:
		return
	}
	pageProblem(msg, act(retry)).Style(style.Margin(0, 0, homeTitleGap, 0))
}
