package main

import (
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

const (
	homeReads    = 4
	homeBannerH  = 440 // 不含 homeFade
	homeBannerHN = 400
	homeFade     = 80
	homeArtW     = 330
	homeArtWN    = 300
	homeTextW    = 460
	homeBarW     = 380
)

type homePage struct {
	reads   []homeRead
	anyRead bool // 区分「还没开始读」与「都读完了」
	loaded  bool
	loading bool
	err     string
	gen     int
	stale   bool // 进度或历史变更后标记，下次进首页重取
	user    *int // 过滤历史隐藏记录用；nil 表示未查到，不隐藏
	cur     int
	recent  *api.RecentReadsResponse // 留着原始结果：隐藏 NSFW 的开关或标记变了要重新筛
	hideKey homeHideKey
	opening int
	seed    string
	batch   int
	wide    bool    // 上一帧模块区是否双列，页头高度据此联动
	barW    float32 // 窄窗口收短以避免与右上角封面重叠
	keys    []string
	editing bool // 仅当前停留有效，离开首页即重置
	week    homeWeek
	stats   homeStats
	list    ui.ListState
	scroll  ui.ScrollState
}

// 不直接持有 *manga：最近阅读可能早于书库到达，按 id 每帧用 mangaRef 关联。
type homeRead struct {
	home.Reading
	title, cover, source string
	meta                 string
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
	p.list.Key = func(i int) any {
		if i < len(p.keys) {
			return p.keys[i]
		}
		return i
	}
	a.homePage = p
	p.week.monthSeen = a.homeShows("month") // 月历露着就一开始从月初取，免得先取这一周再重取
	a.loadHome(p)
	a.homeLazy(p)
	return p
}

func (a *app) loadHome(p *homePage) {
	p.gen++
	gen := p.gen
	p.loading, p.stale = true, false
	a.loadWeek(p)
	s, ctx, known := a.session, a.sessionCtx, p.user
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
				p.err = "继续阅读载入失败：" + err.Error()
				return
			}
			p.err, p.loaded, p.recent = "", true, r
			a.fillHome(p)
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
			Chapter: home.Chapter{ID: n.Id, Name: n.Name, Pages: max(n.PageCount, 0), LastPage: n.User.LastPageRead,
				Read: n.User.IsRead, LastReadAt: at},
			Visible: home.Visible(at, hiddenAt(hides, user)),
		}
		if u := n.Manga.User.FirstUnreadChapter; u != nil {
			reads[i].FirstUnread = &home.Chapter{ID: u.Id, Name: u.Name, Pages: max(u.PageCount, 0), LastPage: u.User.LastPageRead,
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
			meta: joinDot(deref(mg.Author), sourceName, mangaStatus[mg.Status]),
		})
	}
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
	w := box.LayoutBounds().W - pageLeft - shelfRight
	cols := 1
	if w >= 2*homeColMin+homeColGap {
		cols = 2
	}
	p.wide = cols == 2
	artW := float32(homeArtW)
	if !p.wide {
		artW = homeArtWN
	}
	p.barW = min(homeBarW, max(box.LayoutBounds().W-artW-24-pageLeft, 200))
	rows := a.homeRows(p, max(w, 0), cols)
	type item struct {
		key  string
		view func()
	}
	items := []item{{"head", func() {
		ui.Column(c).Padding(shelfTop, shelfRight, 0, pageLeft).Children(func() {
			pageTitle(c, "首页", "")
			a.homeHero(c, p)
			if p.editing {
				homeEditHint(c)
			}
		})
	}}}
	for _, r := range rows {
		items = append(items, item{r.key, func() { a.homeRowView(c, p, r, cols) }})
	}
	if hidden := a.homeLayout().Hidden; p.editing && len(hidden) > 0 {
		items = append(items, item{"hidden", func() { a.homeHiddenRow(c, hidden) }})
	}
	items = append(items, item{"foot", func() { a.homeEditBar(c, p) }})
	p.keys = p.keys[:0]
	for _, it := range items {
		p.keys = append(p.keys, it.key)
	}
	box.Children(func() {
		ui.List(c, &p.list, len(items), func(i int) { items[i].view() }).TrackScroll(&p.scroll).Fill()
	})
}

func (a *app) homeHero(c *ui.Context, p *homePage) {
	t := c.Theme()
	ui.Column(c).Margin(28, 0, 0, 0).MaxWidth(homeTextW).Gap(8).Children(func() {
		r, ok := p.current()
		switch {
		case ok:
			a.homeReading(c, p, r)
			// 刷新失败时仍展示旧数据，但 stale 已清除且不会自动再拉，须提示用户手动重试
			if p.err != "" {
				ui.Row(c).Gap(10).Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
					ui.Text(c, p.err).FontSize(fontSmall).TextColor(t.Danger).SingleLine().MinWidth(0).Shrink(1)
					if softButton(c, "重试").Clicked() {
						a.loadHome(p)
					}
				})
			}
		case a.homeHidePending() && p.loaded && !a.busy && !a.marksLoading(marks.NSFW):
			what := "NSFW 标记没读到"
			if !a.libraryLoaded {
				what = "书库没载入"
			}
			ui.Text(c, what+"，开着「隐藏 NSFW 内容」时先不列作品").FontSize(fontBody).TextColor(t.Danger).Wrap()
			if softButton(c, "重试").Clicked() {
				if a.libraryLoaded {
					a.loadMarks(marks.NSFW)
				} else {
					a.loadLibrary()
				}
			}
		case (!p.loaded || a.homeHidePending()) && p.err == "":
			ui.Box(c).Height(160).Center().Children(func() { ui.Spinner(c) })
		case p.err != "":
			ui.Text(c, p.err).FontSize(fontBody).TextColor(t.Danger).Wrap()
			if softButton(c, "重试").Clicked() {
				a.loadHome(p)
			}
		default:
			a.homeNothing(c, p)
		}
	})
}

func eyebrow(c *ui.Context, s string) {
	ui.Text(c, s).FontSize(fontSmall).FontWeight(600).LetterSpacing(1).TextColor(c.Theme().TextMuted).SingleLine()
}

func (a *app) homeReading(c *ui.Context, p *homePage, r homeRead) {
	t := c.Theme()
	m := a.homeManga(r)
	ch := r.Target.Chapter
	eyebrow(c, "继续阅读 · "+home.Ago(r.at, a.now.Unix())+"读过")
	ui.Text(c, m.title).FontSize(fontPage).Bold().SingleLine().MinWidth(0)
	if r.meta != "" {
		ui.Text(c, r.meta).FontSize(fontBody).TextColor(t.TextMuted).SingleLine().MinWidth(0)
	}
	accent, on := coverAccent(m, t)
	ui.Column(c).MaxWidth(p.barW).Gap(8).Margin(8, 0, 0, 0).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).Children(func() {
				if r.Target.Next {
					ui.Text(c, "下一话 · ").FontSize(fontBody).FontWeight(600).SingleLine().Shrink(0)
				}
				ui.Text(c, ch.Name).FontSize(fontBody).SingleLine().MinWidth(0)
			})
			ui.Text(c, r.Target.Page).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().Shrink(0)
		})
		if r.Target.Bar {
			ui.Row(c).Height(3).Radius(1.5).Clip().Background(trackColor(t)).Children(func() {
				ui.Box(c).Grow(r.Target.Pct).Basis(0).Height(3).Background(accent)
				ui.Box(c).Grow(1 - r.Target.Pct).Basis(0)
			})
		}
	})
	ui.Row(c).Gap(10).Margin(10, 0, 0, 0).AlignItems(ui.Center).Children(func() {
		label := "继续阅读《" + m.title + "》"
		if r.Target.Next {
			label += "下一话，"
		}
		label += ch.Name
		key := entryKey(entryHome, m.id)
		goOn := ui.ButtonBase(c.Key("continue")).Label(label).Height(ctrlH).Padding(0, 18, 0, 16).Gap(8).Radius(ctrlR).Background(accent).
			Children(func() {
				ui.Icon(c, iconPlay).Size(14, 14).TextColor(on)
				ui.Text(c, "继续阅读").FontSize(fontBody).FontWeight(600).TextColor(on)
			})
		goOn.OnClick(func() { a.homeContinue(p, r) })
		a.entryAt(key, goOn, ctrlR)
		detail := glassButton(ui.ButtonBase(c.Key("detail")).Label("《"+m.title+"》的详情").Height(ctrlH).Padding(0, 14).Radius(ctrlR), t, false).
			Children(func() { ui.Text(c, "详情").FontSize(fontBody).SingleLine() })
		detail.OnClick(func() { a.openDetailFrom(m, sectionHome) })
		if len(p.reads) > 1 {
			a.homeSwitcher(c, p)
		}
	})
}

func (a *app) homeSwitcher(c *ui.Context, p *homePage) {
	n := len(p.reads)
	step := func(d int) { p.cur = ((p.cur+d)%n + n) % n }
	arrow := func(d int, verb string, icon *ui.SVG) {
		other := p.reads[((p.cur+d)%n+n)%n]
		label := verb + "：" + other.title
		b := ui.ButtonBase(c.Key(verb)).Label(label).Tooltip(label).Size(32, 32).Radius(16).Center().
			Children(func() { ui.Icon(c, icon).Size(16, 16) })
		if b.Hovered() {
			b.Background(ui.RGBA(128, 128, 128, 0.2))
		}
		b.OnClick(func() { step(d) })
	}
	ui.Row(c).Margin(0, 0, 0, 6).AlignItems(ui.Center).Label("也在读").Children(func() {
		arrow(-1, "上一部", iconBack)
		ui.Text(c, strconv.Itoa(p.cur%n+1)+"/"+strconv.Itoa(n)).FontSize(fontBody).FontWeight(600).FontFeatures("tnum").
			MinWidth(28).TextAlign(ui.Center).SingleLine()
		arrow(1, "下一部", iconChevron)
	})
}

func (a *app) homeContinue(p *homePage, r homeRead) {
	if p.opening != 0 {
		return
	}
	p.opening, p.editing = r.Target.Chapter.ID, false
	m := a.homeManga(r)
	a.readChapterByID(m, r.Target.Chapter.ID, entryKey(entryHome, m.id), func() { p.opening = 0 })
}

func (a *app) homeNothing(c *ui.Context, p *homePage) {
	t := c.Theme()
	title, hint := "还没开始读", "在书库里挑一部开始读，读到一半的会出现在这里"
	if p.anyRead {
		title, hint = "最近的都读完了", "两周内读过、还没读完的会出现在这里"
	}
	eyebrow(c, "继续阅读")
	ui.Text(c, title).FontSize(fontPage).Bold().SingleLine()
	ui.Text(c, hint).FontSize(fontBody).TextColor(t.TextMuted).Wrap()
	ui.Row(c).Gap(10).Margin(10, 0, 0, 0).Children(func() {
		lib := ui.ButtonBase(c.Key("toLibrary")).Label("去书库").Height(ctrlH).Padding(0, 18).Radius(ctrlR).Background(t.Accent).
			Children(func() { ui.Text(c, "去书库").FontSize(fontBody).FontWeight(600).TextColor(t.AccentText) })
		lib.OnClick(func() { a.section = sectionLib })
		browse := glassButton(ui.ButtonBase(c.Key("toBrowse")).Label("浏览图源").Height(ctrlH).Padding(0, 14).Radius(ctrlR), t, false).
			Children(func() { ui.Text(c, "浏览图源").FontSize(fontBody).SingleLine() })
		browse.OnClick(func() { a.section = sectionBrowse })
	})
}

func (a *app) homeBackdrop(c *ui.Context, w float32) {
	// 背景比前景先画：隐藏设置刚变时在这里就重筛，免得刚藏起来的那部封面在背景里留一帧
	a.syncHomeHide()
	p := a.homePage
	r, ok := p.current()
	if !ok || w <= 0 {
		return
	}
	m := a.homeManga(r)
	img := a.cover(m)
	if img == nil {
		return
	}
	bannerH, artW, sideEnd := float32(homeBannerH), float32(homeArtW), float32(0.66)
	if !p.wide {
		bannerH, artW, sideEnd = homeBannerHN, homeArtWN, 0.72
	}
	bandH := bannerH + homeFade
	top := -p.scroll.Y
	if top+bandH <= 0 {
		return
	}
	base := c.Theme().Background
	tone := func(alpha float32) ui.Color {
		k := base
		k.A = uint8(alpha * 255)
		return k
	}
	ui.Box(c).Height(0).IgnoreInput(true).Children(func() {
		ui.Box(c).Absolute().Top(top).Left(0).Right(0).Height(bandH).Clip().IgnoreInput(true).Children(func() {
			// 在 1/4 缩小盒中做模糊再放大，将每帧模糊位图开销降至 1/16
			bw, bh := 1.2*w/homeBlurShrink, 1.6*bandH/homeBlurShrink
			ui.Box(c).Absolute().Left(w/2-bw/2).Top(bandH/2-bh/2).Size(bw, bh).
				Transform(ui.Scaling(homeBlurShrink, homeBlurShrink)).Blur(64 / homeBlurShrink).Opacity(0.95).
				Children(func() { ui.Image(c, img).Fill().Fit(ui.Cover) })
			// 用着色器在 GPU 乘透明梯度而不用渐变遮罩：后者会按像素小数偏移键在 CPU 每帧重绘遮罩并上传纹理，
			// 滚动时每帧增耗近 10ms（见 TestHomeScrollKeepsHeroMask）
			ui.Box(c).Absolute().Top(0).Right(0).Size(artW, bannerH).Effect(homeArtFade.Effect(shader.Options{})).
				Children(func() { a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, false) })
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).LinearGradient(ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
				{Color: tone(0.5), At: 0}, {Color: tone(0.42), At: 0.4}, {Color: tone(0), At: sideEnd}}})
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).LinearGradient(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
				{Color: tone(0), At: 0}, {Color: tone(0), At: (bannerH - 200) / bandH}, {Color: base, At: 1}}})
		})
	})
}

const homeBlurShrink = 4

var homeArtFade = shader.MustCompile(`package main

func ColorEffect(pos vec2, color vec4) vec4 {
	s := rectSize()
	ax := clamp(pos.x/(0.34*s.x), 0, 1)
	ay := clamp((s.y-pos.y)/(0.42*s.y), 0, 1)
	return color * (ax * ay)
}
`)
