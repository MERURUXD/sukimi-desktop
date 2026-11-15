package main

import (
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// 首页（用户 11-14 定按「首页模块版」做）：页头是继续阅读，同一张封面重度模糊铺成一条、
// 穿过侧栏，右上角一张清楚的封面；下面是模块区（homemodules.go）。规则在 internal/home。
const (
	homeReads    = 4   // 继续阅读最多几部，‹ 1/4 › 切换
	homeBannerH  = 440 // 页头那条的高（不算往下淡出的 80），窄窗口 400
	homeBannerHN = 400
	homeFade     = 80
	homeArtW     = 330 // 右上角清楚封面的宽（3:4），窄窗口 300
	homeArtWN    = 300
	homeTextW    = 460 // 继续阅读那一栏最宽
	homeBarW     = 380 // 进度那一行最宽
)

// homePage 是首页的状态。书库、稍后再看的数据直接用 app 上的，这里只有继续阅读要单独取的最近阅读。
type homePage struct {
	reads   []homeRead // 继续阅读，最近读的在前
	anyRead bool       // 有没删掉的阅读记录：没有继续阅读时分「还没开始读」和「都读完了」
	loaded  bool
	loading bool
	err     string
	gen     int  // 重取时加一，之前在路上的作废
	stale   bool // 读过、标过已读，下次进首页重取
	user    *int // 当前账号，历史里删掉的记录按它认；nil 是查不到，不藏
	cur     int  // 页头在显示第几部
	opening int  // 正在打开的那话
	seed    string
	batch   int      // 随机推荐换了几批
	wide    bool     // 上一帧模块区排得下两列；页头的高也跟着它
	barW    float32  // 进度那一行的宽：窄窗口里收短，右端不压到右上角那张清楚的封面
	keys    []string // 这一帧列表里各项的键，和 homeView 画的一一对应
	editing bool     // 编辑首页：只在这一次停在首页时有，离开首页就收（app.view）
	week    homeWeek
	stats   homeStats
	list    ui.ListState
	scroll  ui.ScrollState
}

// homeRead 是继续阅读的一部。作品按 id 每帧去书库里找（mangaRef）：最近阅读可能比书库先到。
type homeRead struct {
	home.Reading
	title, cover, source string
	meta                 string // 作者 · 图源 · 状态
	at                   int64
}

func (a *app) openHome() *homePage {
	if p := a.homePage; p != nil {
		w := &p.week
		// 过了零点，这一周换了一天：重取更新，格子也挪一天
		if w.asOf != 0 && w.asOf != home.WeekStart(a.now) {
			p.stale = true
		}
		w.monthSeen = w.monthSeen || a.homeShows("month")
		switch {
		case p.stale && !p.loading && !w.loading:
			a.loadHome(p)
		case !p.stale && w.want != home.Since(a.now, w.monthSeen):
			// 头一次换到月视图：起点提前到月历第一格，只重取更新；取坏了不在这里一直重试，等用户点重试
			a.loadWeek(p)
		}
		a.homeLazy(p)
		return p
	}
	// 随机推荐每次启动换一个种子，同一次运行里切走再回来还是同一批（网页版每次打开页面换种子）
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

// loadHome 取最近阅读和这一周的更新；头一次先查当前账号，历史里删掉的记录要按它认。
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
			p.err, p.loaded = "", true
			p.fill(r, user, a.now.Unix())
		}
	})
}

func (p *homePage) fill(r *api.RecentReadsResponse, user *int, now int64) {
	nodes := r.Chapters.Nodes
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
	p.fillWeekReads(r, reads)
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
	// 重取后还停在同一部上：在第 3 部点了继续阅读，读完回来它排到了最前，页头跟着它走
	p.cur = max(0, slices.IndexFunc(p.reads, func(r homeRead) bool { return r.Manga == was.Manga }))
}

func (a *app) homeManga(r homeRead) *manga {
	return a.strayFrom(a.mangaRef(r.Manga, r.title, r.cover), r.source)
}

// current 是页头正在显示的那一部；没有继续阅读时 ok 为假。
func (p *homePage) current() (homeRead, bool) {
	if p == nil || len(p.reads) == 0 {
		return homeRead{}, false
	}
	return p.reads[p.cur%len(p.reads)], true
}

func (a *app) homeView(c *ui.Context) {
	p := a.openHome()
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
	// 列表的每一项：页头、模块的一行行、编辑时藏起来的那排，最底下是「编辑首页」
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

// homeHero 是页头左边那一栏：继续阅读，或者还没有可接着读的时候的引导。
func (a *app) homeHero(c *ui.Context, p *homePage) {
	t := c.Theme()
	ui.Column(c).Margin(28, 0, 0, 0).MaxWidth(homeTextW).Gap(8).Children(func() {
		r, ok := p.current()
		switch {
		case ok:
			a.homeReading(c, p, r)
			// 重取失败时留着上次的，但得说出来：stale 已经清掉，不点重试就一直是旧的
			if p.err != "" {
				ui.Row(c).Gap(10).Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
					ui.Text(c, p.err).FontSize(fontSmall).TextColor(t.Danger).SingleLine().MinWidth(0).Shrink(1)
					if softButton(c, "重试").Clicked() {
						a.loadHome(p)
					}
				})
			}
		case !p.loaded && p.err == "":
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

// homeSwitcher 是「详情」后面切「也在读」的 ‹ 1/4 ›：不加底，悬停才铺一层灰，首尾相接。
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

// homeContinue 打开继续阅读的那一话：和历史一样先取这部的章节，读完按 Esc 回到首页。
func (a *app) homeContinue(p *homePage, r homeRead) {
	if p.opening != 0 {
		return
	}
	p.opening, p.editing = r.Target.Chapter.ID, false
	m := a.homeManga(r)
	a.readChapterByID(m, r.Target.Chapter.ID, entryKey(entryHome, m.id), func() { p.opening = 0 })
}

// homeNothing 是没有可接着读的时候：不铺大图，给去书库、去浏览的入口。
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

// homeBackdrop 是页头那一条：同一张封面放大重度模糊铺满窗口宽（侧栏底下也有），右上角一张清楚的，
// 左边压一层底色让字看得清，往下淡回底色。跟着页面一起滚。和 detailBackdrop 一样套在零高度的盒子里，画在页面底下。
// w 是窗口宽。
func (a *app) homeBackdrop(c *ui.Context, w float32) {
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
			// 模糊图比那一条大一圈（同设计稿：宽 120%、高 160%，居中）。σ 64 的模糊画在缩小四倍的盒子里再放大回来：
			// 模糊要先把整块画进一张位图，整窗口宽的位图每帧重画太浪费，缩小后只有十六分之一
			bw, bh := 1.2*w/homeBlurShrink, 1.6*bandH/homeBlurShrink
			ui.Box(c).Absolute().Left(w/2-bw/2).Top(bandH/2-bh/2).Size(bw, bh).
				Transform(ui.Scaling(homeBlurShrink, homeBlurShrink)).Blur(64 / homeBlurShrink).Opacity(0.95).
				Children(func() { ui.Image(c, img).Fill().Fit(ui.Cover) })
			// 清楚的那张往左、往下淡出，侧栏底下只剩模糊的。淡出用着色器效果在显卡上乘，不用渐变遮罩：
			// 遮罩（多层 Masks 和带遮罩的裁剪）都先在 CPU 上画成一张遮罩图，缓存按盒子落在像素格里的小数位置记，
			// 滚轮滑动时每帧都落在新位置，每帧重画再传纹理，真显卡上页头露着时一帧多出近十毫秒（TestHomeScrollKeepsHeroMask）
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

// 页头清楚封面的两道淡出：左边 0–34% 由透明到实，底部最后 42% 由实到透明（原先两道渐变遮罩的 0.34 与 0.58–1），两道相乘
var homeArtFade = shader.MustCompile(`package main

func ColorEffect(pos vec2, color vec4) vec4 {
	s := rectSize()
	ax := clamp(pos.x/(0.34*s.x), 0, 1)
	ay := clamp((s.y-pos.y)/(0.42*s.y), 0, 1)
	return color * (ax * ay)
}
`)
