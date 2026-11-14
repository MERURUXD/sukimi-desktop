package main

import (
	"image"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// chapter 是详情页里的一话。时间换算成秒。
type chapter struct {
	id, order       int
	name, scanlator string
	uploaded        int64
	pages           int // 服务端没数过时是 0
	lastPage        int // 从 0 起
	read            bool
	downloaded      bool
	bookmarked      bool
	meta            map[string]string
	lastReadAt      int64
}

// inProgress：读了一部分还没读完。
func (c chapter) inProgress() bool { return !c.read && c.lastPage > 0 }

// detail 是打开的作品详情页。
type detail struct {
	m           *manga // 书库里的那一部，封面直接用它的
	loading     bool
	err         string
	author      string
	status      string
	source      string
	desc        string
	genres      []string
	lastRead    int       // 服务端给的最近阅读的那一话；没读过的作品也可能给，要看阅读时间
	chapters    []chapter // 按来源顺序从旧到新
	list        ui.ListState
	scroll      ui.ScrollState
	rows        []int     // 这一帧列表里的章节下标，按筛选和排序算；列表第 k 行是 rows[k-2]
	opened      time.Time // 第一次显示的时间，内容从这时起依次上移淡入
	hero        ui.Rect   // 上一帧大封面在窗口里的位置，返回书库时封面从这里飞回去
	sheet       bool      // 完整简介的面板开着
	tags        tagEditor // 「编辑标签」面板
	filter      int       // 章节筛选，见 chapterFilters
	asc         bool      // 章节从第 1 话排起；默认新的在上面
	resume      bool      // 从书库的「最近在读」点继续阅读：章节一到就打开该读的那话
	from        string    // 从哪一栏打开的（历史、更新等），返回时回去；空是书库
	slot        string    // 从更新、历史哪一格的封面打开的，返回时封面飞回那一格；空是没从封面打开
	sourceID    string
	realURL     string
	coverNotice string
	zoom        bool         // 封面放大着
	full        *ui.Bitmap   // 放大时用的原图，见 loadFullCover
	picking     bool         // 章节在多选
	picked      map[int]bool // 多选选中的章节下标
	anchor      int          // 多选上次点的那话，Shift 区间选从这里起；-1 是还没点
	user        *int
	userLoading bool
	flowTime    float64   // 流动背景累计走过的时间（秒），暂停时冻结
	flowAt      time.Time // 上一帧推进流动背景的时间，暂停时清零
	flowImg     *image.RGBA
	flowBmp     *ui.Bitmap
	flowKey     flowCacheKey
}

type flowCacheKey struct {
	pal flowPalette
	t   float32
	asp float32
}

// 连载状态的中文名，和网页版一样；UNKNOWN 不显示。
var mangaStatus = map[api.MangaStatus]string{
	api.MangaStatusOngoing:            "连载中",
	api.MangaStatusCompleted:          "已完结",
	api.MangaStatusPublishingFinished: "连载结束",
	api.MangaStatusOnHiatus:           "休刊",
	api.MangaStatusCancelled:          "已腰斩",
	api.MangaStatusLicensed:           "已授权",
}

// nextToRead 是「继续阅读」指向的那一话和按钮上的字，规则照网页版：
// 读到一半的那话 → 上次读完的下一话 → 第一话未读；从没读过是「开始阅读」，全读完是「重新阅读」。
func nextToRead(chapters []chapter, lastReadID int) (int, string) {
	if len(chapters) == 0 {
		return -1, ""
	}
	last := -1
	for i, c := range chapters {
		if c.id == lastReadID && c.lastReadAt > 0 {
			last = i
		}
	}
	if last >= 0 && !chapters[last].read {
		return last, "继续阅读"
	}
	if last >= 0 {
		for i := last + 1; i < len(chapters); i++ {
			if !chapters[i].read {
				return i, "继续阅读"
			}
		}
	}
	anyRead := false
	for _, c := range chapters {
		anyRead = anyRead || c.read
	}
	if last < 0 && !anyRead {
		return 0, "开始阅读"
	}
	for i, c := range chapters {
		if !c.read {
			return i, "继续阅读"
		}
	}
	return 0, "重新阅读"
}

func (a *app) openDetail(m *manga) *detail {
	if a.libraryWriting {
		a.message = "正在更新书库，请稍后再试"
		return nil
	}
	d := &detail{m: m, loading: true}
	a.loadTrackPanel(m.id)
	// 第 0 行是头部，第 1 行是章节标题和筛选，之后是 rows 里的章节，最后是页脚
	d.list.Key = func(i int) any {
		switch {
		case i == 0:
			return "hero"
		case i == 1:
			return "head"
		case i-1 <= len(d.rows):
			return d.chapters[d.rows[i-2]].id
		}
		return "foot"
	}
	a.detail = d
	bookmarkRevision := a.bookmarkSnapshot()
	downloadRevision := a.downloadSnapshot()
	a.loadBookmarkUser(d)
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.MangaDetail(ctx, s, m.id)
		return func() {
			if a.detail != d {
				return
			}
			d.loading = false
			if err != nil {
				d.err = "详情载入失败：" + err.Error()
				return
			}
			d.fill(r)
			a.restoreBookmarks(d, bookmarkRevision)
			a.restoreDetailDownloads(d, downloadRevision)
			a.offlineSeen(d)
			if d.resume {
				if i, _ := nextToRead(d.chapters, d.lastRead); i >= 0 {
					// 从书库直接接着读的，详情页头部的按钮就是入口
					a.openChapter(d, i, entryHero)
				}
			}
		}
	})
	return d
}

func (d *detail) fill(r *api.MangaDetailResponse) {
	mg := r.Manga
	d.realURL = deref(mg.RealUrl)
	var names []string
	for _, s := range []*string{mg.Author, mg.Artist} {
		if v := deref(s); v != "" && !strings.Contains(strings.Join(names, ""), v) {
			names = append(names, v)
		}
	}
	d.author = strings.Join(names, " / ")
	d.status = mangaStatus[mg.Status]
	if mg.Source != nil {
		d.source, d.sourceID = mg.Source.DisplayName, mg.Source.Id
	}
	d.desc = strings.TrimSpace(deref(mg.Description))
	d.genres = mg.Genre
	if c := mg.User.LastReadChapter; c != nil {
		d.lastRead = c.Id
	}
	d.chapters = make([]chapter, len(r.Chapters.Nodes))
	for i, n := range r.Chapters.Nodes {
		d.chapters[i] = chapter{
			id: n.Id, order: n.SourceOrder, name: n.Name, scanlator: deref(n.Scanlator),
			uploaded: seconds(n.UploadDate, true), pages: n.PageCount,
			lastPage: n.User.LastPageRead, read: n.User.IsRead, downloaded: n.User.IsDownloaded,
			lastReadAt: seconds(n.User.LastReadAt, false),
			bookmarked: n.User.IsBookmarked, meta: map[string]string{},
		}
		for _, m := range n.Meta {
			d.chapters[i].meta[m.Key] = m.Value
		}
	}
}

// openDetailFrom 从别的栏打开详情：详情页挂在书库下面，返回时回到 from 那一栏。
func (a *app) openDetailFrom(m *manga, from string) {
	if d := a.openDetail(m); d != nil {
		a.section = sectionLib
		d.from = from
	}
}

// openDetailFromCover 从更新、历史一格的封面打开详情：封面从那一格飞进去，返回时飞回来。
func (a *app) openDetailFromCover(m *manga, from string, ff feedFlight) {
	if d := a.openDetail(m); d != nil {
		a.section = sectionLib
		d.from, d.slot = from, ff.slot
		a.flight = &flight{m: m, from: ff.from, toDetail: true, section: from, slot: ff.slot, cellR: feedCoverR}
	}
}

func (a *app) closeDetail() {
	d := a.detail
	if d == nil {
		return
	}
	a.detail = nil
	a.sweepLater() // 在详情里读完了已有章节的，回来时移出稍后再看
	if d.from != "" {
		a.section = d.from
		// 菜单、搜索里打开的不飞：原来那一栏没有这张封面
		if d.slot != "" && d.hero.W > 0 {
			a.flight = &flight{m: d.m, from: d.hero, section: d.from, slot: d.slot, cellR: feedCoverR}
		}
		return
	}
	if d.hero.W > 0 {
		a.flight = &flight{m: d.m, from: d.hero}
	}
}

// backLabel 是详情页返回按钮的名字。
func (d *detail) backLabel() string {
	for _, n := range navItems {
		if n.section == d.from {
			return "返回" + n.label
		}
	}
	return "返回书库"
}

// upTo 是第 0 到第 i 话的下标。
func (d *detail) upTo(i int) []int {
	out := make([]int, i+1)
	for k := range out {
		out[k] = k
	}
	return out
}

// shortDate 显示章节日期：今年的只写月日。
func shortDate(sec int64, now time.Time) string {
	if sec <= 0 {
		return ""
	}
	t := time.Unix(sec, 0)
	if t.Year() == now.Year() {
		return t.Format("01-02")
	}
	return t.Format("2006-01-02")
}

var (
	iconBack = lucide(`<path d="m15 18-6-6 6-6"/>`)
	iconPlay = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M7 4.5v15a1 1 0 0 0 1.5.86l12.5-7.5a1 1 0 0 0 0-1.72L8.5 3.64A1 1 0 0 0 7 4.5Z"/></svg>`))
)

// 详情页内容依次出现的间隔
const riseStep = 80 * time.Millisecond

// 头部三栏都和大封面一样高，标题、简介多长都不会把下面推下去
const (
	coverW = 220
	coverH = coverW * 4 / 3
	asideW = 272
	// 中间一栏至少这么宽才放得下两个按钮和进度；窗口再窄就不放 Bangumi 那栏
	infoMinW = 400
)

// 章节筛选。
var chapterFilters = []string{"全部", "未读", "已下载", "书签"}

var (
	iconCheckAll = lucide(`<path d="M18 6 7 17l-5-5"/><path d="m22 10-7.5 7.5L13 16"/>`)
	iconSort     = lucide(`<path d="m3 8 4-4 4 4"/><path d="M7 4v16"/><path d="m21 16-4 4-4-4"/><path d="M17 20V4"/>`)
	iconMulti    = lucide(`<path d="m3 7 2 2 4-4"/><path d="m3 17 2 2 4-4"/><path d="M13 6h8"/><path d="M13 12h8"/><path d="M13 18h8"/>`)
)

// detailView 整页是一个列表：第 0 行是头部，第 1 行是章节标题和筛选，后面每行一话，最后是页脚，一起滚。
func (a *app) detailView(c *ui.Context) {
	d := a.detail
	if d.opened.IsZero() {
		d.opened = c.Now()
	}
	d.rows = d.rows[:0]
	if !d.loading && d.err == "" {
		for k := range d.chapters {
			i := len(d.chapters) - 1 - k // 默认新的在上面
			if d.asc {
				i = k
			}
			ch := d.chapters[i]
			if d.filter == 1 && ch.read || d.filter == 2 && !ch.downloaded || d.filter == 3 && !ch.bookmarked {
				continue
			}
			d.rows = append(d.rows, i)
		}
	}
	n := 1
	if !d.loading && d.err == "" {
		n++ // 章节的表头
	}
	n += len(d.rows)
	if len(d.rows) > 0 {
		n++ // 页脚
	}
	now := c.Now()
	box := ui.Box(c).Grow(1)
	w, h := box.LayoutBounds().W, box.LayoutBounds().H
	box.Children(func() {
		a.detailList(c, d, n, now)
		if d.picking {
			a.chapterPickBar(c, d, w)
		}
	})
	a.descSheet(c, d)
	a.tagSheet(c, d)
	a.coverZoom(c, d, h)
}

func (a *app) detailList(c *ui.Context, d *detail, n int, now time.Time) {
	ui.List(c, &d.list, n, func(row int) {
		switch {
		case row == 0:
			a.detailHero(c, d)
		case row == 1:
			head := ui.Column(c).Padding(36, 32, 0, pageLeft).Children(func() { a.chapterHead(c, d) })
			rise(c, head, d.opened, 2*riseStep, 10)
		case row-1 <= len(d.rows):
			a.chapterRow(c, d, d.rows[row-2], row, now)
		default:
			a.detailFooter(c, d, now)
		}
	}).TrackScroll(&d.scroll).Fill()
}

// detailBar 是左上角的返回，属于导航层，不跟着滚。头部滚出去后变成吸顶的玻璃胶囊，带上书名和继续阅读。
// 没吸住时返回是单独一个玻璃圆钮，大小和窗口按钮框的高一样（barH），上下边才齐；吸住后它缩到 barBtn 装进胶囊里。
// 胶囊只有内容那么宽（书名最宽 detailBarTitleW），不拉成通栏：大屏上一整条细长的玻璃不好看。
// 画在拖动条上面才点得到，所以自己的空白处也能拖窗口；外面那层只管右边不越过窗口按钮，指针透下去。
func (a *app) detailBar(c *ui.Context) {
	d, t := a.detail, c.Theme()
	first, _ := d.list.Visible()
	stuck := first > 0
	room := ui.Row(c).Absolute().Top(edge).Left(pageLeft - 10).Right(capsRoom).Height(barH).PassThrough()
	room.Children(func() { a.detailBarPill(c, d, t, stuck) })
}

const detailBarTitleW = 360

func (a *app) detailBarPill(c *ui.Context, d *detail, t *ui.Theme, stuck bool) {
	bar := ui.Row(c).Height(barH).MinWidth(0).Gap(10).AlignItems(ui.Center).Radius(capsR).DragWindow()
	backSize := float32(barH)
	if stuck {
		navGlass(bar.Padding(0, barPad-1))
		backSize = barBtn
	}
	bar.Children(func() {
		back := ui.ButtonBase(c).Label(d.backLabel()).Tooltip(d.backLabel()+"（Esc）").Size(backSize, backSize).Radius(backSize / 2).Center().
			Children(func() { ui.Icon(c, iconBack).Size(18, 18) }).OnClick(a.closeDetail)
		if back.Hovered() {
			back.Background(rowHover)
		} else if !stuck {
			navGlass(back)
		}
		if !stuck {
			return
		}
		ui.Box(c).Size(27, 36).Radius(miniR).Clip().Background(t.Surface).Children(func() {
			if img := a.cover(d.m); img != nil {
				ui.Image(c, img).Fill().Fit(ui.Cover)
			}
		})
		ui.Text(c, d.m.title).FontSize(fontBody).FontWeight(600).SingleLine().MinWidth(0).MaxWidth(detailBarTitleW).Margin(0, 6, 0, 0)
		if i, verb := nextToRead(d.chapters, d.lastRead); i >= 0 {
			accent, on := coverAccent(d.m, t)
			read := ui.ButtonBase(c).Label(verb+" · "+d.chapters[i].name).Height(barBtn).Padding(0, 16).Gap(6).Radius(barBtn / 2).Background(accent).
				Children(func() {
					ui.Icon(c, iconPlay).Size(11, 11).TextColor(on)
					ui.Text(c, verb).FontSize(fontSmall).FontWeight(600).TextColor(on)
				}).OnClick(func() { a.openChapter(d, i, entryBar) })
			a.entryAt(entryBar, read, barBtn/2)
		}
	})
}

func (a *app) detailHero(c *ui.Context, d *detail) {
	ui.Column(c).Padding(dragH+16, 32, 0, pageLeft).Children(func() {
		row := ui.Row(c).Height(coverH).Gap(32).AlignItems(ui.Stretch)
		// 窗口窄时中间一栏挤不下按钮，先不放右边 Bangumi 那栏；宽度用上一帧的
		wide := row.LayoutBounds().W >= coverW+asideW+2*32+infoMinW
		row.Children(func() {
			cover := a.heroCover(c, d)
			d.hero = cover.Bounds()
			a.flyingTo(d.m, true, "", cover)
			info := ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() { a.detailInfo(c, d) })
			rise(c, info, d.opened, 0, 10)
			if wide {
				aside := ui.Column(c).Width(asideW).Shrink(0).Children(func() { a.trackAside(c, d) })
				rise(c, aside, d.opened, riseStep, 10)
			}
		})
	})
}

// detailBackdrop 照设计稿把封面色铺在详情页顶部（侧栏和窗口按钮底下也有），跟着页面一起滚：
// 从封面取 4 种主色沿李萨如轨道缓慢游走，往下淡回底色，章节列表落在干净的底上；
// 未取到四色调色盘时退回静态模糊封面。
// 绝对定位的元素画在兄弟元素上面，所以套在一个零高度的盒子里：盒子在页面前面画，背景就在页面底下。
// 高度 h 用上一帧窗口内容的高度。
func (a *app) detailBackdrop(c *ui.Context, h float32) {
	d := a.detail
	if d == nil || h <= 0 {
		return
	}
	img := a.cover(d.m)
	if img == nil {
		return
	}
	top := -d.scroll.Y
	if top+h <= 0 {
		d.flowAt = time.Time{}
		return
	}
	t := c.Theme()
	clear := t.Background
	clear.A = 0
	alpha := pickAlpha(t.Dark, 0.6, 0.5) * riseProgress(c, d.opened, 0)
	flowing := d.m.palette.ok && a.cfg.flowBackdrop() && !c.Preferences().ReduceMotion &&
		c.WindowActive() && !c.WindowHidden() && top+0.72*h > 0
	if !flowing {
		d.flowAt = time.Time{}
	}
	ui.Box(c).Height(0).IgnoreInput(true).Children(func() {
		ui.Box(c).Absolute().Top(top).Left(0).Right(0).Height(h).Clip().IgnoreInput(true).Children(func() {
			if d.m.palette.ok {
				pal := d.m.palette
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Draw(func(p *ui.Painter, box ui.Rect) {
					if flowing {
						now := p.Now()
						if !d.flowAt.IsZero() && now.After(d.flowAt) {
							dt := min(now.Sub(d.flowAt).Seconds(), 0.1)
							d.flowTime += dt * flowSpeed
						}
						d.flowAt = now
						p.AnimationFrameRate(30)
					}
					paintFlow(p, box, d, pal, float32(d.flowTime), alpha)
				})
			} else {
				// 只淡入图，上面的渐变一直不透明，淡入途中也不会露出硬边
				ui.Image(c, img).Absolute().Top(-160).Left(-120).Right(-120).Bottom(-160).Fit(ui.Cover).
					Blur(90).Opacity(alpha)
			}
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).
				LinearGradient(ui.LinearGradient{From: clear, To: t.Background, Angle: 180, Start: 0.05, End: 0.72})
		})
	})
}

const (
	flowCPUW = 64
	flowCPUH = 40
)

func paintFlow(p *ui.Painter, box ui.Rect, d *detail, pal flowPalette, flowTime, alpha float32) {
	if box.W <= 0 || box.H <= 0 || alpha <= 0 {
		return
	}
	if p.Accelerated() || flowShaderOnCPU {
		paintFlowShader(p, box, pal, flowTime, alpha)
		return
	}
	asp := box.W / box.H
	key := flowCacheKey{pal: pal, t: flowTime, asp: asp}
	if d.flowBmp == nil || d.flowKey != key {
		if d.flowImg == nil {
			d.flowImg = image.NewRGBA(image.Rect(0, 0, flowCPUW, flowCPUH))
		}
		paintFlowCPU(d.flowImg, pal, flowTime, asp)
		if d.flowBmp == nil {
			d.flowBmp = ui.NewBitmap(d.flowImg)
		} else {
			d.flowBmp.Update(d.flowImg)
		}
		d.flowKey = key
	}
	tint := ui.RGBA(255, 255, 255, min(max(alpha, 0), 1))
	p.ImageRegion(d.flowBmp, ui.Rect{}, box, ui.ImageOptions{Tint: tint})
}

// detailInfo 是头部中间一栏。每行都只占一行（长了省略），简介固定三行高，按钮压在最底下，
// 所以这一栏的高度不随内容变；完整的书名和简介在「更多」打开的面板里看。
func (a *app) detailInfo(c *ui.Context, d *detail) {
	t := c.Theme()
	kicker := "漫画"
	if d.status != "" {
		kicker += " · " + d.status
	}
	ui.Text(c, kicker).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted).SingleLine()
	ui.Text(c, d.m.title).FontSize(fontPage).Bold().SingleLine().Tooltip(d.m.title)
	accent, on := coverAccent(d.m, t)
	if d.author != "" {
		ui.Text(c, d.author).FontSize(fontTitle).FontWeight(500).TextColor(accent).SingleLine()
	}
	a.tagRow(c, d)
	ui.Column(c).Height(90).Margin(10, 0, 0, 0).Shrink(0).Children(func() {
		switch {
		case d.loading:
			ui.Spinner(c)
		case d.err != "":
			ui.Text(c, d.err).FontSize(fontBody).TextColor(t.Danger).SingleLine()
			ui.Button(c, "重试").AlignSelf(ui.Start).OnClick(func() { a.openDetail(d.m) })
		default:
			text := ui.Text(c, d.desc).FontSize(fontBody).LineHeight(22.0 / fontBody).Wrap().MaxLines(3).Height(66).Opacity(0.88)
			// 三行放不下才给「更多」；宽度要等排过一次版才知道
			if w := text.LayoutBounds().W; w > 0 && descLines(c, d.desc, w) > 3 {
				more := ui.ButtonBase(c).Label("更多：看完整简介").Height(24).AlignSelf(ui.Start).Children(func() {
					ui.Text(c, "更多").FontSize(fontSmall).FontWeight(600)
				})
				if more.Clicked() {
					d.sheet = true
				}
			}
		}
	})
	ui.Spacer(c)
	if d.loading || d.err != "" {
		return
	}
	i, verb := nextToRead(d.chapters, d.lastRead)
	if i < 0 {
		return
	}
	ch := d.chapters[i]
	a.addFailLine(c, d.m) // 头部高度固定，放在按钮上面才不会挤出去
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		read := ui.ButtonBase(c).Label(verb+" · "+ch.name).Height(36).Padding(0, 18, 0, 16).Gap(8).Radius(18).Background(accent).
			Children(func() {
				ui.Icon(c, iconPlay).Size(13, 13).TextColor(on)
				ui.Text(c, verb).FontSize(fontBody).FontWeight(600).TextColor(on)
				ui.Text(c, ch.name).FontSize(fontBody).TextColor(on).Opacity(0.7).SingleLine().MaxWidth(220)
			}).OnClick(func() { a.openChapter(d, i, entryHero) })
		a.entryAt(entryHero, read, 18)
		a.heroActions(c, d)
	})
}

// chapterHead 是章节的标题、筛选、排序和多选。
func (a *app) chapterHead(c *ui.Context, d *detail) {
	t := c.Theme()
	unread, downloaded, bookmarked := 0, 0, 0
	for _, ch := range d.chapters {
		if !ch.read {
			unread++
		}
		if ch.downloaded {
			downloaded++
		}
		if ch.bookmarked {
			bookmarked++
		}
	}
	sectionHead(c, "章节", "共 "+strconv.Itoa(len(d.chapters))+" 话 · 未读 "+strconv.Itoa(unread), func() {
		counts := []int{len(d.chapters), unread, downloaded, bookmarked}
		names := make([]string, len(chapterFilters))
		for k, s := range chapterFilters {
			names[k] = s + " " + strconv.Itoa(counts[k])
		}
		if capsuleTabs(c, &d.filter, names...).Label("筛选章节").Changed() {
			d.list.ScrollTo(0, ui.Start)
		}
		sort := "排序：最新在前"
		if d.asc {
			sort = "排序：从第 1 话开始"
		}
		iconPill(c, sort, iconSort).OnClick(func() { d.asc = !d.asc })
		multi := glassButton(iconPill(c, "多选", iconMulti).Checked(d.picking), t, d.picking)
		if multi.Clicked() {
			d.togglePicking()
		}
	}).Padding(0, 0, 12, 12)
	if len(d.rows) == 0 {
		empty := "这部作品还没有章节"
		switch {
		case len(d.chapters) == 0:
		case d.filter == 1:
			empty = "全部读完了"
		case d.filter == 2:
			empty = "还没有下载的章节"
		case d.filter == 3:
			empty = "还没有添加章节书签"
		}
		ui.Text(c, empty).FontSize(fontBody).TextColor(t.TextMuted).Padding(20, 12)
	}
}

// 章节行不要表头，每列定宽：标记 | 话数 | 章节名 | 本机 | 下载 | 书签 | 进度 | 日期，图标和日期上下对齐。
const (
	chMarkW = 14
	chNumW  = 28
	chIconW = 18
	chProgW = 130
	chDateW = 84
)

// chapterRow 是一话，列见 chMarkW 那组常量。下一话那行铺淡淡的封面色，其他行不铺底。
// 多选时单击是选，选中的圆点换成勾，连着选中的几话合成一整块浅底。
func (a *app) chapterRow(c *ui.Context, d *detail, i, row int, now time.Time) {
	t := c.Theme()
	ch := d.chapters[i]
	next, verb := nextToRead(d.chapters, d.lastRead)
	isNext := next == i && verb != "重新阅读"
	var prog string
	switch {
	case ch.inProgress() && ch.pages > 0:
		prog = "读到 " + strconv.Itoa(ch.lastPage+1) + " / " + strconv.Itoa(ch.pages) + " 页"
	case ch.inProgress():
		prog = "读到第 " + strconv.Itoa(ch.lastPage+1) + " 页"
	case isNext:
		prog = "下一话"
	case ch.read:
		prog = "已读"
	}
	label := ch.name + " · 未读"
	if ch.read || ch.inProgress() {
		label = ch.name + " · " + prog
	}
	picked := d.picking && d.picked[i]
	accent, _ := coverAccent(d.m, t)
	line := ui.Row(c).Padding(0, 32, 0, pageLeft).Children(func() {
		r := ui.Row(c.Key(ch.id)).Grow(1).Height(48).Padding(0, 12).Gap(10).Radius(rowR).AlignItems(ui.Center).Label(label).Focusable()
		hover := r.Hovered()
		switch {
		case picked:
			k := row - 2 // 列表第 k 行是 rows[k-2]，见 detail.rows
			above := k > 0 && d.picked[d.rows[k-1]]
			below := k+1 < len(d.rows) && d.picked[d.rows[k+1]]
			r.Radius(pickCorners(above, below)...).Background(ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.16, 0.08))).Checked(true)
		case hover:
			r.Background(rowHover)
		case isNext:
			r.Background(coverWash(d.m, t))
		}
		r.Children(func() {
			ui.Box(c).Width(chMarkW).Center().Children(func() {
				switch {
				case picked:
					ui.Icon(c, iconCheck).Size(13, 13)
				case hover && !d.picking:
					ui.Icon(c, iconPlay).Size(11, 11)
				case !ch.read:
					dot := ui.Box(c).Size(6, 6).Radius(3).Background(t.Text)
					if isNext {
						dot.Background(accent)
					}
				}
			})
			n := ui.Text(c, strconv.Itoa(ch.order)).FontSize(fontSmall).FontFeatures("tnum").Width(chNumW).TextAlign(ui.End)
			name := ui.Text(c, ch.name).FontSize(fontBody).SingleLine().Grow(1).MinWidth(0)
			if ch.read {
				n.TextColor(t.TextMuted)
				name.TextColor(t.TextMuted)
			} else {
				n.FontWeight(600)
				name.FontWeight(600)
			}
			ui.Box(c).Width(chIconW).Center().Children(func() {
				switch {
				case a.offlineHas(ch.id):
					ui.Icon(c, iconOffline).Size(14, 14).Opacity(0.6).Label("已存本机")
				case a.offlineQueued(ch.id):
					ui.Spinner(c).Size(13, 13).Label("正在存到本机")
				}
			})
			ui.Box(c).Width(chIconW).Center().Children(func() {
				if ch.downloaded {
					ui.Icon(c, iconDownloaded).Size(14, 14).Opacity(0.6).Label("已下载")
				}
			})
			ui.Box(c).Width(chIconW).Center().Children(func() {
				if ch.bookmarked {
					ui.Icon(c, iconBookmark).Size(14, 14).Label("章节书签")
				}
			})
			p := ui.Text(c, prog).FontSize(fontSmall).SingleLine().Width(chProgW)
			if isNext {
				p.FontWeight(600)
			} else {
				p.TextColor(t.TextMuted)
			}
			ui.Text(c, shortDate(ch.uploaded, now)).FontSize(fontSmall).TextColor(t.TextMuted).Width(chDateW).TextAlign(ui.End)
		})
		if d.picking {
			if r.Clicked() {
				d.pick(i, r.ClickModifiers()&ui.Shift != 0)
			}
			return
		}
		r.OnClick(func() { a.openChapter(d, i, entryKey(entryChapter, ch.id)) })
		a.entryAt(entryKey(entryChapter, ch.id), r, rowR)
		menuOn := a.rowMenu(r, "chapter"+strconv.Itoa(ch.id), ch.name+" 的操作", func() []menuItem {
			items := []menuItem{{label: "标为已读", do: func() { a.markChapters(d, []int{i}, true) }}}
			if ch.read {
				items[0] = menuItem{label: "标为未读", do: func() { a.markChapters(d, []int{i}, false) }}
			}
			if i > 0 {
				items = append(items, menuItem{label: "这一话及之前都标为已读", do: func() { a.markChapters(d, d.upTo(i), true) }})
			}
			label := "添加章节书签"
			if ch.bookmarked {
				label = "取消章节书签"
			}
			if a.bookmarksPending(d, []int{i}) {
				items = append(items, menuItem{label: "正在保存章节书签…"})
			} else {
				items = append(items, menuItem{label: label, do: func() { a.setBookmarks(d, []int{i}, !ch.bookmarked) }})
			}
			switch {
			case a.off == nil:
			case a.offlineQueued(ch.id):
				items = append(items, menuItem{label: "正在存到本机…"})
			case a.offlineHas(ch.id):
				items = append(items, menuItem{label: "删除本机副本", do: func() { a.deleteOffline([]int{ch.id}) }})
			default:
				items = append(items, menuItem{label: "存到本机", do: func() { a.saveOffline(d, []int{i}) }})
			}
			return items
		})
		if menuOn && !picked {
			r.Background(rowHover)
		}
	})
	// 打开时看得到的前几行跟着头部依次出现；往下滚出来的早过了时间，不再动
	rise(c, line, d.opened, 3*riseStep+time.Duration(min(row, 10))*20*time.Millisecond, 10)
}

// detailFooter 收住章节列表：最近一次更新和操作提示。
func (a *app) detailFooter(c *ui.Context, d *detail, now time.Time) {
	latest := int64(0)
	for _, ch := range d.chapters {
		latest = max(latest, ch.uploaded)
	}
	s := "单击一话开始阅读，右键标为已读或未读"
	bottom := float32(56)
	if d.picking {
		s, bottom = "单击选一话，按住 Shift 点另一话选中中间所有话", 100 // 留出底部操作栏
	}
	if latest > 0 {
		s = "最近更新 " + shortDate(latest, now) + " · " + s
	}
	ui.Text(c, s).FontSize(fontSmall).TextColor(c.Theme().TextMuted).Padding(18, 32, bottom, pageLeft+12)
}

// descSheet 是「更多」打开的玻璃面板：完整的书名、作者、标签和简介，长了在面板里滚。
func (a *app) descSheet(c *ui.Context, d *detail) {
	t := c.Theme()
	ui.DialogBase(c, &d.sheet, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(560).MaxHeight(480).Padding(20, 20, 24, 24).Gap(8).Radius(sheetR)).Label("简介")
		ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Text(c, d.m.title).FontSize(fontTitle).Bold().Wrap().Grow(1).MinWidth(0)
			close := glassButton(ui.ButtonBase(c).Label("关闭简介").Size(30, 30).Radius(15).Center(), t, false).
				Children(func() { ui.Icon(c, iconClose).Size(12, 12) })
			if close.Clicked() {
				d.sheet = false
			}
		})
		if meta := joinNonEmpty(" · ", d.author, strings.Join(a.shownTags(d.m.id, d.genres), " · ")); meta != "" {
			ui.Text(c, meta).FontSize(fontSmall).TextColor(t.TextMuted).Wrap()
		}
		ui.Scroll(c).Grow(1).Shrink(1).Margin(6, 0, 0, 0).Children(func() {
			ui.Text(c, d.desc).FontSize(fontBody).LineHeight(24.0 / fontBody).Wrap()
		})
	})
}

// descLines 是简介排在宽 w 里有几行。
func descLines(c *ui.Context, desc string, w float32) int {
	_, h := c.MeasureText(w, ui.Span{Text: desc, Size: fontBody})
	_, line := c.MeasureText(w, ui.Span{Text: "字", Size: fontBody})
	if line <= 0 {
		return 0
	}
	return int(h/line + 0.5)
}

func pickAlpha(dark bool, inDark, inLight float32) float32 {
	if dark {
		return inDark
	}
	return inLight
}

func joinNonEmpty(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}
