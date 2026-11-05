package main

import (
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
	lastReadAt      int64
}

// inProgress：读了一部分还没读完。
func (c chapter) inProgress() bool { return !c.read && c.lastPage > 0 }

// detail 是打开的作品详情页。
type detail struct {
	m        *manga // 书库里的那一部，封面直接用它的
	loading  bool
	err      string
	author   string
	status   string
	source   string
	desc     string
	genres   []string
	lastRead int       // 服务端给的最近阅读的那一话；没读过的作品也可能给，要看阅读时间
	chapters []chapter // 按来源顺序从旧到新
	list     ui.ListState
	rows     []int     // 这一帧列表里的章节下标，按筛选和排序算；列表第 k 行是 rows[k-2]
	opened   time.Time // 第一次显示的时间，内容从这时起依次上移淡入
	hero     ui.Rect   // 上一帧大封面在窗口里的位置，返回书库时封面从这里飞回去
	sheet    bool      // 完整简介的面板开着
	filter   int       // 章节筛选，见 chapterFilters
	asc      bool      // 章节从第 1 话排起；默认新的在上面
	resume   bool      // 从书库的「最近在读」点继续阅读：章节一到就打开该读的那话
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

func (a *app) openDetail(m *manga) {
	d := &detail{m: m, loading: true}
	// 第 0 行是头部，第 1 行是章节的表头，之后是 rows 里的章节，最后是页脚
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
			if d.resume {
				if i, _ := nextToRead(d.chapters, d.lastRead); i >= 0 {
					a.openChapter(d, i)
				}
			}
		}
	})
}

func (d *detail) fill(r *api.MangaDetailResponse) {
	mg := r.Manga
	var names []string
	for _, s := range []*string{mg.Author, mg.Artist} {
		if v := deref(s); v != "" && !strings.Contains(strings.Join(names, ""), v) {
			names = append(names, v)
		}
	}
	d.author = strings.Join(names, " / ")
	d.status = mangaStatus[mg.Status]
	if mg.Source != nil {
		d.source = mg.Source.DisplayName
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
		}
	}
}

func (a *app) closeDetail() {
	if d := a.detail; d != nil && d.hero.W > 0 {
		a.flight = &flight{m: d.m, from: d.hero}
	}
	a.detail = nil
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

// 章节筛选；书签还没有数据，先占位
var chapterFilters = []string{"全部", "未读", "已下载", "书签"}

var (
	iconCheckAll = lucide(`<path d="M18 6 7 17l-5-5"/><path d="m22 10-7.5 7.5L13 16"/>`)
	iconSort     = lucide(`<path d="m3 8 4-4 4 4"/><path d="M7 4v16"/><path d="m21 16-4 4-4-4"/><path d="M17 20V4"/>`)
	iconMulti    = lucide(`<path d="m3 7 2 2 4-4"/><path d="m3 17 2 2 4-4"/><path d="M13 6h8"/><path d="M13 12h8"/><path d="M13 18h8"/>`)
	iconBangumi  = lucide(`<rect x="3" y="7" width="18" height="13" rx="3"/><path d="m8 3 4 4 4-4"/>`)
	iconStar     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="m12 2.5 2.9 6 6.6.9-4.8 4.6 1.2 6.5L12 17.4l-5.9 3.1 1.2-6.5L2.5 9.4l6.6-.9z"/></svg>`))
)

// detailView 整页是一个列表：第 0 行是头部，第 1 行是章节的表头，后面每行一话，最后是页脚，一起滚。
func (a *app) detailView(c *ui.Context) {
	d := a.detail
	if !d.sheet {
		c.OnShortcut(0, ui.KeyEscape, a.closeDetail) // 简介面板开着时 Esc 先关面板
	}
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
			if d.filter == 1 && ch.read || d.filter == 2 && !ch.downloaded || d.filter == 3 {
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
	}).Grow(1)
	a.descSheet(c, d)
}

// detailBar 是左上角的返回，属于导航层，不跟着滚。头部滚出去后变成吸顶的玻璃条，带上书名和继续阅读。
// 没吸住时返回是单独一个玻璃圆钮，大小和窗口按钮框的高一样（barH），上下边才齐；吸住后它缩到 barBtn 装进条里。
// 画在拖动条上面才点得到，所以自己的空白处也能拖窗口。
func (a *app) detailBar(c *ui.Context) {
	d, t := a.detail, c.Theme()
	first, _ := d.list.Visible()
	stuck := first > 0
	bar := ui.Row(c).Absolute().Top(edge).Left(pageLeft - 10).Height(barH).Gap(10).AlignItems(ui.Center).Radius(capsR).DragWindow()
	backSize := float32(barH)
	if stuck {
		navGlass(bar.Right(capsRoom).Padding(0, barPad-1), t, false)
		backSize = barBtn
	}
	bar.Children(func() {
		back := ui.ButtonBase(c).Label("返回书库").Tooltip("返回书库（Esc）").Size(backSize, backSize).Radius(backSize / 2).Center().
			Children(func() { ui.Icon(c, iconBack).Size(18, 18) }).OnClick(a.closeDetail)
		if back.Hovered() {
			back.Background(rowHover)
		} else if !stuck {
			navGlass(back, t, false)
		}
		if !stuck {
			return
		}
		ui.Box(c).Size(27, 36).Radius(miniR).Clip().Background(t.Surface).Children(func() {
			if d.m.image != nil {
				ui.Image(c, d.m.image).Fill().Fit(ui.Cover)
			}
		})
		ui.Text(c, d.m.title).FontSize(13).FontWeight(600).SingleLine().Grow(1).MinWidth(0)
		if i, verb := nextToRead(d.chapters, d.lastRead); i >= 0 {
			accent, on := coverAccent(d.m, t)
			ui.ButtonBase(c).Label(verb+" · "+d.chapters[i].name).Height(barBtn).Padding(0, 16).Gap(6).Radius(barBtn / 2).Background(accent).
				Children(func() {
					ui.Icon(c, iconPlay).Size(11, 11).TextColor(on)
					ui.Text(c, verb).FontSize(12).FontWeight(600).TextColor(on)
				}).OnClick(func() { a.openChapter(d, i) })
		}
	})
}

func (a *app) detailHero(c *ui.Context, d *detail) {
	t := c.Theme()
	ui.Column(c).Padding(dragH+16, 32, 0, pageLeft).Children(func() {
		row := ui.Row(c).Height(coverH).Gap(32).AlignItems(ui.Stretch)
		// 窗口窄时中间一栏挤不下按钮，先不放右边 Bangumi 那栏；宽度用上一帧的
		wide := row.LayoutBounds().W >= coverW+asideW+2*32+infoMinW
		row.Children(func() {
			cover := ui.Box(c).Size(coverW, coverH).Radius(coverR).Clip().Background(t.Surface).
				Shadow(0, 14, 34, 0, ui.RGBA(0, 0, 0, pickAlpha(t.Dark, 0.5, 0.22))).Children(func() {
				if d.m.image != nil {
					ui.Image(c, d.m.image).Fill().Fit(ui.Cover).Label(d.m.title + " 的封面")
				}
			})
			d.hero = cover.Bounds()
			a.flyingTo(d.m, true, cover)
			info := ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() { a.detailInfo(c, d) })
			rise(c, info, d.opened, 0, 10)
			if wide {
				aside := ui.Column(c).Width(asideW).Shrink(0).Justify(ui.SpaceBetween).Children(func() { a.bangumiAside(c, d) })
				rise(c, aside, d.opened, riseStep, 10)
			}
		})
	})
}

// detailBackdrop 照设计稿把封面色铺满整个窗口（侧栏和窗口按钮底下也有），不跟着滚：
// 封面放大、模糊，往下淡回底色，章节列表落在干净的底上。
// 绝对定位的元素画在兄弟元素上面，所以套在一个零高度的盒子里：盒子在页面前面画，背景就在页面底下。
// 高度 h 用上一帧窗口内容的高度。
func (a *app) detailBackdrop(c *ui.Context, h float32) {
	d := a.detail
	if d == nil || d.m.image == nil || h <= 0 {
		return
	}
	t := c.Theme()
	clear := t.Background
	clear.A = 0
	ui.Box(c).Height(0).IgnoreInput(true).Children(func() {
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(h).Clip().IgnoreInput(true).Children(func() {
			// 只淡入图，上面的渐变一直不透明，淡入途中也不会露出硬边
			ui.Image(c, d.m.image).Absolute().Top(-160).Left(-120).Right(-120).Bottom(-160).Fit(ui.Cover).
				Blur(90).Opacity(pickAlpha(t.Dark, 0.6, 0.5) * riseProgress(c, d.opened, 0))
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).
				LinearGradient(ui.LinearGradient{From: clear, To: t.Background, Angle: 180, Start: 0.05, End: 0.72})
		})
	})
}

// detailInfo 是头部中间一栏。每行都只占一行（长了省略），简介固定三行高，按钮压在最底下，
// 所以这一栏的高度不随内容变；完整的书名和简介在「更多」打开的面板里看。
func (a *app) detailInfo(c *ui.Context, d *detail) {
	t := c.Theme()
	kicker := "漫画"
	if d.status != "" {
		kicker += " · " + d.status
	}
	ui.Text(c, kicker).FontSize(12).FontWeight(600).TextColor(t.TextMuted).SingleLine()
	ui.Text(c, d.m.title).FontSize(36).Bold().SingleLine().Tooltip(d.m.title)
	accent, on := coverAccent(d.m, t)
	if d.author != "" {
		ui.Text(c, d.author).FontSize(20).FontWeight(500).TextColor(accent).SingleLine()
	}
	if meta := joinNonEmpty(" · ", strings.Join(d.genres, " · "), d.source); meta != "" {
		ui.Text(c, meta).FontSize(12).TextColor(t.TextMuted).SingleLine()
	}
	ui.Column(c).Height(90).Margin(10, 0, 0, 0).Shrink(0).Children(func() {
		switch {
		case d.loading:
			ui.Spinner(c)
		case d.err != "":
			ui.Text(c, d.err).TextColor(t.Danger).SingleLine()
			ui.Button(c, "重试").AlignSelf(ui.Start).OnClick(func() { a.openDetail(d.m) })
		default:
			text := ui.Text(c, d.desc).FontSize(14).LineHeight(22.0 / 14).Wrap().MaxLines(3).Height(66).Opacity(0.88)
			// 三行放不下才给「更多」；宽度要等排过一次版才知道
			if w := text.LayoutBounds().W; w > 0 && descLines(c, d.desc, w) > 3 {
				more := ui.ButtonBase(c).Label("更多：看完整简介").Height(24).AlignSelf(ui.Start).Children(func() {
					ui.Text(c, "更多").FontSize(12).FontWeight(600)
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
	unread := 0
	for _, ch := range d.chapters {
		if !ch.read {
			unread++
		}
	}
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.ButtonBase(c).Label(verb+" · "+ch.name).Height(36).Padding(0, 18, 0, 16).Gap(8).Radius(18).Background(accent).
			Children(func() {
				ui.Icon(c, iconPlay).Size(13, 13).TextColor(on)
				ui.Text(c, verb).FontSize(13).FontWeight(600).TextColor(on)
				ui.Text(c, ch.name).FontSize(13).TextColor(on).Opacity(0.7).SingleLine().MaxWidth(220)
			}).OnClick(func() { a.openChapter(d, i) })
		if unread > 0 {
			if pill(c, "全部标为已读", iconCheckAll).Clicked() {
				a.markChapters(d, d.upTo(len(d.chapters)-1), true)
			}
		}
		if ch.inProgress() {
			ui.Text(c, "上次读到第 "+strconv.Itoa(ch.lastPage+1)+" 页").FontSize(12).TextColor(t.TextMuted).SingleLine().MinWidth(0)
		}
	})
}

// bangumiAside 是右边给 Bangumi 追踪留的位置（阶段 4 接入），现在只有样子，点了提示还没做。
func (a *app) bangumiAside(c *ui.Context, d *detail) {
	t := c.Theme()
	read := 0
	for _, ch := range d.chapters {
		if ch.read {
			read++
		}
	}
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(34, 34).Radius(9).Center().Background(fillColor(t)).Children(func() { ui.Icon(c, iconBangumi).Size(17, 17) })
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, "Bangumi 在读").FontSize(14).Bold().SingleLine()
			ui.Text(c, "还没关联条目").FontSize(12).TextColor(t.TextMuted).SingleLine()
		})
		todoLink(c, "设置 ›", "Bangumi 设置")
	})
	ui.Row(c).Height(36).Padding(0, 4).Radius(18).AlignItems(ui.Center).Justify(ui.SpaceBetween).Background(fillColor(t)).Children(func() {
		step := func(s, label string) {
			b := ui.ButtonBase(c.Key(s)).Label(label).Size(28, 28).Radius(14).Center().
				Children(func() { ui.Text(c, s).FontSize(16) })
			if b.Clicked() {
				todo(c, "同步 Bangumi 进度")
			}
		}
		step("−", "Bangumi 话数减一")
		ui.Row(c).Gap(4).AlignItems(ui.Baseline).Children(func() {
			ui.Text(c, "读到").FontSize(13).TextColor(t.TextMuted)
			ui.Text(c, strconv.Itoa(read)).FontSize(18).Bold()
			ui.Text(c, "/ ? 话").FontSize(13).TextColor(t.TextMuted)
		})
		step("+", "Bangumi 话数加一")
	})
	ui.Row(c).Gap(4).AlignItems(ui.Center).Label("我的评分：还没评").Children(func() {
		for range 5 {
			ui.Icon(c, iconStar).Size(20, 20).Opacity(0.22)
		}
		ui.Text(c, "—").FontSize(18).Bold().Margin(0, 0, 0, 8)
	})
	ui.Column(c).Gap(6).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
			ui.Text(c, "站内").FontSize(12).TextColor(t.TextMuted)
			ui.Text(c, "—").FontSize(20).Bold()
			ui.Text(c, "还没接入").FontSize(12).TextColor(t.TextMuted).Grow(1)
			todoLink(c, "更多 ›", "Bangumi 详情")
		})
		ui.Row(c).Height(40).Gap(3).AlignItems(ui.End).Children(func() {
			for range 10 {
				ui.Box(c).Grow(1).Height(3).Radius(1.5).Background(trackColor(t))
			}
		})
		ui.Row(c).Justify(ui.SpaceBetween).Children(func() {
			for _, s := range []string{"1", "5", "10"} {
				ui.Text(c, s).FontSize(10).TextColor(t.TextMuted)
			}
		})
	})
}

// chapterHead 是章节的标题、筛选、排序和列名。
func (a *app) chapterHead(c *ui.Context, d *detail) {
	t := c.Theme()
	unread, downloaded := 0, 0
	for _, ch := range d.chapters {
		if !ch.read {
			unread++
		}
		if ch.downloaded {
			downloaded++
		}
	}
	ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(0, 0, 12, 12).Children(func() {
		ui.Text(c, "章节").FontSize(22).Bold()
		ui.Text(c, "共 "+strconv.Itoa(len(d.chapters))+" 话 · 未读 "+strconv.Itoa(unread)).FontSize(13).TextColor(t.TextMuted).
			SingleLine().Grow(1).Margin(0, 0, 0, 2)
		counts := []int{len(d.chapters), unread, downloaded, 0}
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
		if iconPill(c, "多选", iconMulti).Clicked() {
			todo(c, "多选")
		}
	})
	if len(d.rows) == 0 {
		empty := "这部作品还没有章节"
		switch {
		case len(d.chapters) == 0:
		case d.filter == 1:
			empty = "全部读完了"
		case d.filter == 2:
			empty = "还没有下载的章节"
		case d.filter == 3:
			empty = "书签还没做"
		}
		ui.Text(c, empty).FontSize(13).TextColor(t.TextMuted).Padding(20, 12)
		return
	}
	ui.Row(c).Height(30).Gap(12).Padding(0, 12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "#").FontSize(12).TextColor(t.TextMuted).Width(chNumW).TextAlign(ui.End)
		ui.Text(c, "章节").FontSize(12).TextColor(t.TextMuted).Grow(1)
		ui.Text(c, "进度").FontSize(12).TextColor(t.TextMuted).Width(chProgW)
		ui.Text(c, "更新日期").FontSize(12).TextColor(t.TextMuted).Width(chDateW).TextAlign(ui.End)
	})
}

// 章节列宽，表头和每行共用
const (
	chNumW  = 40
	chProgW = 170
	chDateW = 96
)

// chapterRow 是一话：编号（悬停换成播放）、名字、进度、日期四列。下一话那行铺淡淡的封面色，其他行不铺底。
func (a *app) chapterRow(c *ui.Context, d *detail, i, row int, now time.Time) {
	t := c.Theme()
	ch := d.chapters[i]
	next, verb := nextToRead(d.chapters, d.lastRead)
	isNext := next == i && verb != "重新阅读"
	var prog string
	switch {
	case ch.inProgress() && ch.pages > 0:
		prog = "读到第 " + strconv.Itoa(ch.lastPage+1) + " / " + strconv.Itoa(ch.pages) + " 页"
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
	accent, _ := coverAccent(d.m, t)
	line := ui.Row(c).Padding(0, 32, 0, pageLeft).Children(func() {
		r := ui.Row(c).Grow(1).Height(48).Padding(0, 12).Gap(12).Radius(rowR).AlignItems(ui.Center).Label(label)
		hover := r.Hovered()
		switch {
		case hover:
			r.Background(rowHover)
		case isNext:
			r.Background(coverWash(d.m, t))
		}
		r.Children(func() {
			ui.Row(c).Width(chNumW).Gap(6).AlignItems(ui.Center).Justify(ui.End).Children(func() {
				if hover {
					ui.Icon(c, iconPlay).Size(12, 12)
					return
				}
				if !ch.read {
					dot := ui.Box(c).Size(6, 6).Radius(3).Background(t.Text)
					if isNext {
						dot.Background(accent)
					}
				}
				n := ui.Text(c, strconv.Itoa(ch.order)).FontSize(13)
				if ch.read {
					n.TextColor(t.TextMuted)
				} else {
					n.FontWeight(600)
				}
			})
			name := ui.Text(c, ch.name).SingleLine().Grow(1).MinWidth(0)
			if ch.read {
				name.TextColor(t.TextMuted)
			} else {
				name.FontWeight(600)
			}
			ui.Row(c).Width(chProgW).Gap(8).AlignItems(ui.Center).Children(func() {
				p := ui.Text(c, prog).FontSize(12).SingleLine()
				if isNext && !ch.inProgress() {
					p.FontWeight(600)
				} else {
					p.TextColor(t.TextMuted)
				}
				if ch.inProgress() && ch.pages > 0 {
					ui.Box(c).Size(40, 3).Radius(1.5).Clip().Background(trackColor(t)).Children(func() {
						ui.Box(c).Height(3).Width(40 * float32(ch.lastPage+1) / float32(ch.pages)).Background(accent)
					})
				}
			})
			ui.Text(c, shortDate(ch.uploaded, now)).FontSize(12).TextColor(t.TextMuted).Width(chDateW).TextAlign(ui.End)
		})
		r.OnClick(func() { a.openChapter(d, i) }).ContextMenu(func(m *ui.Menu) {
			if ch.read {
				if m.Item("标为未读").Chosen() {
					a.markChapters(d, []int{i}, false)
				}
			} else if m.Item("标为已读").Chosen() {
				a.markChapters(d, []int{i}, true)
			}
			if i > 0 && m.Item("这一话及之前都标为已读").Chosen() {
				a.markChapters(d, d.upTo(i), true)
			}
		})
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
	if latest > 0 {
		s = "最近更新 " + shortDate(latest, now) + " · " + s
	}
	ui.Text(c, s).FontSize(12).TextColor(c.Theme().TextMuted).Padding(18, 32, 56, pageLeft+12)
}

// descSheet 是「更多」打开的玻璃面板：完整的书名、作者、标签和简介，长了在面板里滚。
func (a *app) descSheet(c *ui.Context, d *detail) {
	t := c.Theme()
	ui.DialogBase(c, &d.sheet, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, pickAlpha(t.Dark, 0.35, 0.18)))
		navGlass(panel.Width(560).MaxHeight(480).Padding(20, 20, 24, 24).Gap(8).Radius(sheetR), t, true).Label("简介")
		ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Text(c, d.m.title).FontSize(18).Bold().Wrap().Grow(1).MinWidth(0)
			close := ui.ButtonBase(c).Label("关闭简介").Size(30, 30).Radius(15).Center().Background(fillColor(t)).
				Children(func() { ui.Icon(c, iconClose).Size(12, 12) })
			if close.Clicked() {
				d.sheet = false
			}
		})
		if meta := joinNonEmpty(" · ", d.author, strings.Join(d.genres, " · ")); meta != "" {
			ui.Text(c, meta).FontSize(12).TextColor(t.TextMuted).Wrap()
		}
		ui.Scroll(c).Grow(1).Shrink(1).Margin(6, 0, 0, 0).Children(func() {
			ui.Text(c, d.desc).FontSize(14).LineHeight(24.0 / 14).Wrap()
		})
	})
}

// descLines 是简介排在宽 w 里有几行。
func descLines(c *ui.Context, desc string, w float32) int {
	_, h := c.MeasureText(w, ui.Span{Text: desc, Size: 14})
	_, line := c.MeasureText(w, ui.Span{Text: "字", Size: 14})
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
