package main

import (
	"image"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// chapter 的时间戳单位为秒。
type chapter struct {
	id, order       int
	name, scanlator string
	uploaded        int64
	pages           int // 服务端没数过时是 0
	lastPage        int // 从 0 起
	read            bool
	downloaded      bool
	bookmarked      bool
	pageMarks       []int // 当前账号的页书签，升序
	lastReadAt      int64
	missing         bool // 图源上已经没有这一话
}

func (c chapter) inProgress() bool { return !c.read && c.lastPage > 0 }

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
type detail struct {
	m          *manga
	readerMeta map[string]string // 按作品记住的阅读方式：上次取到的作品元数据加上这次改过的
	loading    bool              // 还没有内容：快照和最新的都没到
	refreshing bool
	// again：取的途中服务端说这部变了（detailChanged），途中这份到了不用，再取一次
	again   bool
	refetch bool // 最新的到时阅读器正开着这部，章节列表没换，关掉阅读器后再取
	// fresh：章节的书签、元数据是这次从服务端取到的。来自快照时为假，页书签要按服务端现有的列表改，到了才放开
	fresh bool
	// pageMarksUnknown：这次取到的详情没带上页书签（查不到当前账号），各话沿用手里原有的，
	// 只能看不能改：页书签整份覆盖写回，按旧的改会冲掉别处加的
	pageMarksUnknown bool
	// pageMarksStale：改页书签没写成或没确认，服务端可能已经是新的了，重取到之前不能照着改
	pageMarksStale bool
	err            catalogError
	title          string
	author         string
	status         backend.MangaStatus
	source         string
	desc           string
	genres         []string
	lastRead       int       // 服务端可能对未读作品也返回此字段，需配合 lastReadAt 判断
	chapters       []chapter // 按来源顺序从旧到新
	list           ui.ListState
	scroll         ui.ScrollState
	rows           []int // 列表第 k 行对应 chapters[rows[k-2]]
	opened         time.Time
	hero           ui.Rect
	sheet          bool
	tags           tagEditor
	filter         int
	asc            bool
	resume         bool
	from           string // 为空表示从书库打开
	slot           string // 为空表示非封面网格入口打开
	slotR          float32
	sourceID       string
	realURL        string
	coverNotice    string
	zoom           bool
	full           *ui.Bitmap
	picking        bool
	picked         map[int]bool
	anchor         int       // Shift 区间选起点；-1 表示未选
	flowTime       float64   // 流动背景累计时间（秒），暂停时冻结
	flowAt         time.Time // 上一帧时间戳，暂停时清零
	flowImg        *image.RGBA
	flowBmp        *ui.Bitmap
	flowKey        flowCacheKey
}

type flowCacheKey struct {
	pal flowPalette
	t   float32
	asp float32
}

type detailReadAction uint8

const (
	detailReadActionNone detailReadAction = iota
	detailReadActionStart
	detailReadActionContinue
	detailReadActionRestart
)

// 优先级（对齐网页版）：读到一半 → 上次读完的下一话 → 首个未读。
func nextToReadAction(chapters []chapter, lastReadID int) (int, detailReadAction) {
	if len(chapters) == 0 {
		return -1, detailReadActionNone
	}
	last := -1
	for i, c := range chapters {
		if c.id == lastReadID && c.lastReadAt > 0 {
			last = i
		}
	}
	if last >= 0 && !chapters[last].read {
		return last, detailReadActionContinue
	}
	if last >= 0 {
		for i := last + 1; i < len(chapters); i++ {
			if !chapters[i].read {
				return i, detailReadActionContinue
			}
		}
	}
	anyRead := false
	for _, c := range chapters {
		anyRead = anyRead || c.read
	}
	if last < 0 && !anyRead {
		return 0, detailReadActionStart
	}
	for i, c := range chapters {
		if !c.read {
			return i, detailReadActionContinue
		}
	}
	return 0, detailReadActionRestart
}

func detailReadLabel(m locales.Messages, action detailReadAction) string {
	switch action {
	case detailReadActionStart:
		return m.DetailReadStart()
	case detailReadActionContinue:
		return m.CommonContinueReading()
	case detailReadActionRestart:
		return m.DetailReadRestart()
	}
	return ""
}

func detailStatusLabel(m locales.Messages, status backend.MangaStatus) string {
	switch status {
	case backend.StatusOngoing:
		return m.DetailStatusOngoing()
	case backend.StatusCompleted:
		return m.DetailStatusCompleted()
	case backend.StatusPublishingFinished:
		return m.DetailStatusPublishingFinished()
	case backend.StatusOnHiatus:
		return m.DetailStatusOnHiatus()
	case backend.StatusCancelled:
		return m.DetailStatusCancelled()
	case backend.StatusLicensed:
		return m.DetailStatusLicensed()
	}
	return ""
}

func (a *app) openDetail(m *manga) *detail {
	if a.libraryWriting {
		a.say(a.messages().DetailLibraryUpdating())
		return nil
	}
	d := &detail{m: m, loading: true}
	a.loadTrackPanel(m.id)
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
	a.showDetailSnap(d)
	a.refreshDetail(d)
	return d
}

func (d *detail) fill(r backend.MangaDetail) {
	var kept map[int][]int
	if r.PageBookmarksUnknown {
		kept = map[int][]int{}
		for _, c := range d.chapters {
			kept[c.id] = c.pageMarks
		}
	}
	d.fresh, d.refetch, d.pageMarksUnknown, d.pageMarksStale = true, false, r.PageBookmarksUnknown, false
	d.title = r.Title
	d.realURL = r.WebURL
	var names []string
	for _, v := range []string{r.Author, r.Artist} {
		if v != "" && !strings.Contains(strings.Join(names, ""), v) {
			names = append(names, v)
		}
	}
	d.author = strings.Join(names, " / ")
	d.status = r.Status
	d.source, d.sourceID = r.SourceName, r.SourceID
	d.desc = strings.TrimSpace(r.Description)
	d.genres = r.Genre
	d.lastRead = r.LastReadChapter
	d.chapters = make([]chapter, len(r.Chapters))
	for i, n := range r.Chapters {
		d.chapters[i] = chapter{
			id: n.ID, order: n.Order, name: n.Name, scanlator: n.Scanlator,
			uploaded: n.UploadedAt, pages: n.Pages,
			lastPage: n.LastPage, read: n.Read, downloaded: n.Downloaded,
			lastReadAt: n.LastReadAt, bookmarked: n.Bookmarked, pageMarks: slices.Clone(n.PageBookmarks),
			missing: n.Missing,
		}
		if kept != nil {
			d.chapters[i].pageMarks = kept[n.ID]
		}
	}
}

// pageMarksTrusted：页书签是服务端这会儿的，可以照着改。
func (d *detail) pageMarksTrusted() bool { return d.fresh && !d.pageMarksUnknown && !d.pageMarksStale }

func (d *detail) name() string {
	if d.title != "" {
		return d.title
	}
	return d.m.title
}

// 详情页挂在打开它的那一栏下面（from 为空即书库）：侧栏照旧高亮那一栏，
// 切到别栏时详情留在原栏，回来还在；在别栏时不画也不接快捷键。
func (d *detail) host() string {
	if d.from != "" {
		return d.from
	}
	return sectionLib
}

// shownDetail 返回当前栏正在显示的详情；详情挂在别栏时为 nil。
func (a *app) shownDetail() *detail {
	if d := a.detail; d != nil && a.section == d.host() {
		return d
	}
	return nil
}

func (a *app) openDetailFrom(m *manga, from string) {
	if d := a.openDetail(m); d != nil {
		d.from = from
		a.section = d.host()
	}
}

func (a *app) openDetailFromCover(m *manga, from string, ff feedFlight) {
	if d := a.openDetail(m); d != nil {
		d.from, d.slot, d.slotR = from, ff.slot, ff.r
		a.section = d.host()
		a.flight = &flight{m: m, from: ff.from, toDetail: true, section: from, slot: ff.slot, cellR: ff.r, cellShadow: ff.sh}
	}
}

func (a *app) dropDetail() *detail {
	d := a.detail
	if d != nil {
		a.detail = nil
		a.persistDetail(d)
		a.sweepLater()
	}
	return d
}

// goTo 是程序里「去某一栏」的入口：到的是那一栏本身，挂在那里的详情随之关掉。
// 侧栏切栏直接写 section，不经这里，详情留在原栏。
func (a *app) goTo(section string) {
	if d := a.detail; d != nil && d.host() == section {
		a.dropDetail()
	}
	a.section = section
}

func (a *app) closeDetail() {
	d := a.dropDetail()
	if d == nil {
		return
	}
	if d.from != "" {
		a.section = d.from
		// 从菜单打开的不飞：原来那一栏没有这张封面
		if d.slot != "" && d.hero.W > 0 {
			a.flight = &flight{m: d.m, from: d.hero, section: d.from, slot: d.slot, cellR: d.slotR}
		}
		return
	}
	if d.hero.W > 0 {
		a.flight = &flight{m: d.m, from: d.hero}
	}
}

func (d *detail) backLabel(m locales.Messages) string {
	for _, n := range navItems {
		if n.section == d.from {
			return m.DetailBackTo(n.label(m))
		}
	}
	return m.DetailBackToLibrary()
}

func (d *detail) indexOf(id int) int {
	return slices.IndexFunc(d.chapters, func(c chapter) bool { return c.id == id })
}

func (d *detail) upTo(i int) []int {
	out := make([]int, i+1)
	for k := range out {
		out[k] = k
	}
	return out
}

func detailChapterFilterLabel(m locales.Messages, filter, count int) string {
	switch filter {
	case 1:
		return m.DetailChapterFilterUnread(count)
	case 2:
		return m.DetailChapterFilterDownloaded(count)
	case 3:
		return m.DetailChapterFilterBookmarked(count)
	default:
		return m.DetailChapterFilterAll(count)
	}
}

const riseStep = 80 * time.Millisecond

// 头部三栏固定为封面高度，保证标题、简介长度不影响下方章节列表位置。
const (
	coverW = 220
	coverH = coverW * 4 / 3
	asideW = 272
	// 中间一栏最低宽度以容纳按钮和进度，低于总宽阈值时隐藏右侧追踪栏。
	infoMinW = 400
)

func (a *app) detailView() {
	c := ui.Current()
	d := a.detail
	if d.opened.IsZero() {
		d.opened = c.Now()
	}
	d.rows = d.rows[:0]
	if !d.loading {
		for k := range d.chapters {
			i := len(d.chapters) - 1 - k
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
	if !d.loading {
		n++
	}
	n += len(d.rows)
	if len(d.rows) > 0 {
		n++
	}
	now := c.Now()
	box := ui.Box().Style(style.Grow(1))
	w, h := box.LayoutBounds().W, box.LayoutBounds().H
	box.Children(func() {
		a.detailList(d, n, now)
		if d.picking {
			a.chapterPickBar(d, w)
		}
	})
	a.descSheet(d)
	a.tagSheet(d)
	a.coverZoom(d, h)
}

func (a *app) detailList(d *detail, n int, now time.Time) {
	// 单独的 key：不然和首页、更新、历史的列表排在树的同一个位置，mygo 当成同一个元素接着用，
	// 返回时那一页的列表带着详情页的内容高度，把恢复的滚动位置当成越界，一下跳到最底下
	// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
	ui.List(&d.list, n, func(row int) {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case row == 0:
			a.detailHero(d)
		case row == 1:
			head := ui.Column().Style(style.Padding(36, 32, 0, pageLeft)).Children(func() { a.chapterHead(d) })
			rise(head, d.opened, 2*riseStep, 10)
		case row-1 <= len(d.rows):
			a.chapterRow(d, d.rows[row-2], row, now)
		default:
			a.detailFooter(d, now)
		}
	}).Key("detailList").
		TrackScroll(&d.scroll).Style(style.Width(style.Fill), style.Height(style.Fill))
}

// 盖在拖动条上方才能响应点击，因此自身需带 DragWindow；外层 PassThrough 且右侧让出 capsRoom()，避免挡住窗口按钮或底层点击。
// 未吸顶时返回钮用 barH 对齐窗口按钮外框高度，吸顶后缩为 barBtn 装入胶囊。
func (a *app) detailBar() {
	c := ui.Current()
	d, t := a.detail, c.Theme()
	first, _ := d.list.Visible()
	stuck := first > 0
	room := ui.Row().Style(style.Position(style.Absolute), style.Top(edge), style.Left(pageLeft-10), style.Right(capsRoom()), style.Height(barH)).PassThrough(true)
	room.Children(func() { a.detailBarPill(d, t, stuck) })
}

const detailBarTitleW = 360

func (a *app) detailBarPill(d *detail, t *ui.Theme, stuck bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	bar := ui.Row().Style(style.Height(barH), style.MinWidth(0), style.Gap(10), style.Align(style.Center), style.Radius(capsR)).DragWindow()
	backSize := float32(barH)
	if stuck {
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		navGlass(bar.Padding(0, barPad-1))
		backSize = barBtn
	}
	bar.Children(func() {
		backLabel := d.backLabel(m)
		back := ui.ButtonBase().Label(backLabel).Tooltip(m.DetailBackTooltip(backLabel)).Size(backSize, backSize).Style(style.Radius(backSize/2), style.Align(style.Center), style.Justify(style.Center))
		back.Children(func() {
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			animIcon(iconBack, 18, iconAnimOpts{Hovered: back.Hovered()})
		}).OnClick(a.closeDetail)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if back.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			back.Background(rowHover)
		} else if !stuck {
			navGlass(back)
		}
		if !stuck {
			return
		}
		// TODO(mygo 1.0): .Background(t.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Size(27, 36).Style(style.Radius(miniR), style.Overflow(style.Clip), style.Background(t.Surface)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if img := a.cover(d.m); img != nil {
				ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
			}
		})
		ui.Text(d.name()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0), style.MaxWidth(detailBarTitleW), style.Margin(0, 6, 0, 0))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if i, action := nextToReadAction(d.chapters, d.lastRead); i >= 0 {
			verb := detailReadLabel(m, action)
			accent, on := coverAccent(d.m, t)
			read := ui.ButtonBase().Label(m.DetailReadWithChapter(verb, d.chapters[i].name)).Style(style.Height(barBtn), style.Padding(0, 16), style.Gap(6), style.Radius(barBtn/2))
			read.Children(func() {
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				animIcon(iconPlay, 11, iconAnimOpts{Hovered: read.Hovered(), Color: on})
				// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(verb).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(on))
			}).OnClick(func() { a.openChapter(d, i, entryBar) })
			solidFace(read, accent, barBtn/2)
			a.entryAt(entryBar, read, barBtn/2)
		}
	})
}

func (a *app) detailHero(d *detail) {
	ui.Column().Style(style.Padding(dragH+16, 32, 0, pageLeft)).Children(func() {
		row := ui.Row().Style(style.Height(coverH), style.Gap(32), style.Align(style.Stretch))
		// LayoutBounds 取上一帧宽度，窄窗口时隐藏右侧追踪栏以保住中间信息栏。
		wide := row.LayoutBounds().W >= coverW+asideW+2*32+infoMinW
		row.Children(func() {
			cover := a.heroCover(d)
			d.hero = cover.Bounds()
			a.flyingTo(d.m, true, "", cover, coverShadow{})
			info := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() { a.detailInfo(d) })
			rise(info, d.opened, 0, 10)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if wide {
				aside := ui.Column().Style(style.Width(asideW), style.NoShrink(true)).Children(func() { a.trackAside(d) })
				rise(aside, d.opened, riseStep, 10)
			}
		})
	})
}

// 外层零高度盒子排在页面内容之前，使绝对定位的背景压在页面底下；h 为上一帧内容高度。
func (a *app) detailBackdrop(h float32) {
	c := ui.Current()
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
	clear := style.Palette.Background
	clear.A = 0
	alpha := pickAlpha(t.Dark, 0.6, 0.5) * riseProgress(d.opened, 0)
	// TODO(mygo 1.0): c.WindowActive() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	// TODO(mygo 1.0): c.WindowHidden() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	flowing := d.m.palette.ok && a.cfg.flowBackdrop() && !c.Preferences().ReduceMotion &&
		c.WindowActive() && !c.WindowHidden() && top+0.72*h > 0
	if !flowing {
		d.flowAt = time.Time{}
	}
	ui.Box().Style(style.Height(0)).IgnoreInput(true).Children(func() {
		// TODO(mygo 1.0): .Top(top) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Position(style.Absolute), style.Top(top), style.Left(0), style.Right(0), style.Height(h), style.Overflow(style.Clip)).IgnoreInput(true).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.m.palette.ok {
				pal := d.m.palette
				ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).Draw(func(p *ui.Painter, box ui.Rect) {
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
				// TODO(mygo 1.0): .Opacity(alpha) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Opacity(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Image(img).Fit(ui.Cover).Style(style.Position(style.Absolute), style.Top(-160), style.Left(-120), style.Right(-120), style.Bottom(-160), style.Opacity(alpha)).Blur(90)
			}
			ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), ui.GradientFill(ui.LinearGradient{From: clear, To: style.Palette.
				Background, Angle: 180, Start: 0.05, End: 0.72}))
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
	tint := style.RGBA(255, 255, 255, min(max(alpha, 0), 1))
	p.ImageRegion(d.flowBmp, ui.Rect{}, box, ui.ImageOptions{Tint: tint})
}

func (a *app) detailInfo(d *detail) {
	c := ui.Current()
	t := c.Theme()
	m := locales.In(c.Locale())
	kicker := m.DetailManga()
	if status := detailStatusLabel(m, d.status); status != "" {
		kicker = m.DetailCategoryWithStatus(status)
	}
	ui.Text(kicker).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	ui.Text(d.name()).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true)).Tooltip(d.name())
	accent, on := coverAccent(d.m, t)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if d.author != "" {
		// TODO(mygo 1.0): .TextColor(accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(d.author).Style(style.FontSize(fontTitle), style.FontWeight(500), style.TextColor(accent), style.SingleLine(true))
	}
	a.tagRow(d)
	ui.Column().Style(style.Height(90), style.Margin(10, 0, 0, 0), style.NoShrink(true)).Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case d.err != nil:
			// 有快照时章节照常列着，取最新的失败只在这里说
			problemLine(d.err(m), func() { a.refreshDetail(d) })
		case d.loading:
			spinner().Label(m.CommonLoading())
		default:
			text := ui.Text(d.desc).Style(style.FontSize(fontBody), style.LineHeight(22.0/fontBody), style.MaxLines(3), style.Height(66), style.Opacity(0.88))
			// 宽度取上一帧排版结果，超三行才显示「更多」。
			if w := text.LayoutBounds().W; w > 0 && descLines(d.desc, w) > 3 {
				more := ui.ButtonBase().Label(m.DetailDescriptionMoreAccessible()).Style(style.Height(24), style.AlignSelf(style.Start)).Children(func() {
					ui.Text(m.DetailDescriptionMore()).Style(style.FontSize(fontSmall), style.FontWeight(600))
				})
				// TODO(mygo 1.0): this handler changes d.sheet, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				more.OnClick(func() {
					d.sheet = true
				})
			}
		}
	})
	ui.Spacer()
	a.addFailLine(d.m) // 头部高度固定，放在按钮上面才不会挤出去
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if i, action := nextToReadAction(d.chapters, d.lastRead); i >= 0 {
			verb, ch := detailReadLabel(m, action), d.chapters[i]
			read := ui.ButtonBase().Key("detail-read").Label(m.DetailReadWithChapter(verb, ch.name)).Style(style.Height(36), style.Padding(0, 18, 0, 16), style.Gap(8), style.Radius(18))
			read.Children(func() {
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				animIcon(iconPlay, 13, iconAnimOpts{Hovered: read.Hovered(), Color: on})
				// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(verb).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(on))
				// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(ch.name).Style(style.FontSize(fontBody), style.TextColor(on), style.Opacity(0.7), style.SingleLine(true), style.MaxWidth(220))
			}).OnClick(func() { a.openChapter(d, i, entryHero) })
			solidFace(read, accent, 18)
			a.entryAt(entryHero, read, 18)
		}
		a.heroActions(d)
		if d.refreshing && !d.loading {
			spinner().Label(m.CommonLoading())
		}
	})
}

func (a *app) chapterHead(d *detail) {
	c := ui.Current()
	t := c.Theme()
	m := locales.In(c.Locale())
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
	sectionHead(m.DetailChaptersHeading(), m.DetailChapterSummary(len(d.chapters), unread), func() {
		counts := []int{len(d.chapters), unread, downloaded, bookmarked}
		names := make([]string, len(counts))
		for k, count := range counts {
			names[k] = detailChapterFilterLabel(m, k, count)
		}
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if capsuleTabs(&d.filter, names...).Label(m.DetailFilterChapters()).Changed() {
			d.list.ScrollTo(0, style.Start)
		}
		sort := m.DetailSortNewest()
		if d.asc {
			sort = m.DetailSortFirst()
		}
		icon := iconSortDesc
		if d.asc {
			icon = iconSortAsc
		}
		iconPill(sort, icon).OnClick(func() { d.asc = !d.asc })
		multi := glassButton(iconPill(m.DetailSelect(), iconMulti).Checked(d.picking), t, d.picking)
		multi.OnClick(func() {
			d.togglePicking()
		})
	}).Style(style.Padding(0, 0, 12, 12))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.rows) == 0 {
		empty := m.DetailNoChapters()
		switch {
		case len(d.chapters) == 0:
		case d.filter == 1:
			empty = m.DetailAllRead()
		case d.filter == 2:
			empty = m.DetailNoDownloadedChapters()
		case d.filter == 3:
			empty = m.DetailNoChapterBookmarks()
		}
		ui.Text(empty).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Padding(20, 12))
	}
}

const (
	chMarkW = 14
	chIconW = 18
	chProgW = 130
	chDateW = 84
)

func (a *app) chapterRow(d *detail, i, row int, now time.Time) {
	c := ui.Current()
	t := c.Theme()
	m := locales.In(c.Locale())
	ch := d.chapters[i]
	next, action := nextToReadAction(d.chapters, d.lastRead)
	isNext := next == i && action != detailReadActionRestart
	var prog string
	switch {
	case ch.inProgress() && ch.pages > 0:
		prog = m.DetailPageProgress(ch.lastPage+1, ch.pages)
	case ch.inProgress():
		prog = m.DetailPageProgressUnknownTotal(ch.lastPage + 1)
	case isNext:
		prog = m.DetailNextChapter()
	case ch.read:
		prog = m.DetailRead()
	}
	label := m.DetailChapterRowUnread(ch.name)
	if ch.read || ch.inProgress() {
		label = m.DetailChapterRowProgress(ch.name, prog)
	}
	picked := d.picking && d.picked[i]
	accent, _ := coverAccent(d.m, t)
	line := ui.Row().Style(style.Padding(0, 32, 0, pageLeft)).Children(func() {
		r := ui.Row().Key(ch.id).Style(style.Grow(1), style.Height(48), style.Padding(0, 12), style.Gap(10), style.Radius(rowR), style.Align(style.Center)).Label(label).Focusable()
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		hover := r.Hovered()
		switch {
		case picked:
			k := row - 2
			above := k > 0 && d.picked[d.rows[k-1]]
			below := k+1 < len(d.rows) && d.picked[d.rows[k+1]]
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			r.Radius(pickCorners(above, below)...).Background(style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.16, 0.08))).Checked(true)
		case hover:
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			r.Background(rowHover)
		case isNext:
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			r.Background(coverWash(d.m, t))
		}
		r.Children(func() {
			ui.Box().Style(style.Width(chMarkW), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case picked:
					ui.Icon(iconCheck).Size(13, 13)
				case hover && !d.picking:
					ui.Icon(iconPlay).Size(11, 11)
				case !ch.read:
					dot := ui.Box().Size(6, 6).Style(style.Radius(3), style.Background(style.Palette.Text))
					if isNext {
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						dot.Background(accent)
					}
				}
			})
			name := ui.Text(ch.name).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			if ch.read {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				name.TextColor(style.Palette.TextMuted)
			} else {
				// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
				name.FontWeight(600)
			}
			ui.Box().Style(style.Width(chIconW), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case a.offlineHas(ch.id):
					ui.Icon(iconOffline).Size(14, 14).Style(style.Opacity(0.6)).Label(m.DetailStoredLocally())
				case a.offlineQueued(ch.id):
					spinner().Size(13, 13).Label(m.DetailSavingLocally())
				}
			})
			ui.Box().Style(style.Width(chIconW), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ch.downloaded {
					ui.Icon(iconDownloaded).Size(14, 14).Style(style.Opacity(0.6)).Label(m.DetailDownloaded())
				}
			})
			ui.Box().Style(style.Width(chIconW), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ch.bookmarked {
					ui.Icon(iconBookmark).Size(14, 14).Label(m.DetailChapterBookmarked())
				}
			})
			p := ui.Text(prog).Style(style.FontSize(fontSmall), style.SingleLine(true), style.Width(chProgW))
			if isNext {
				// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
				p.FontWeight(600)
			} else {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				p.TextColor(style.Palette.TextMuted)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ch.missing {
				// 占日期一栏：图源上没了，上传日期也就无从说起
				ui.Text(m.DetailChapterMissing()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Width(chDateW), style.TextAlign(style.End)).
					Label(m.DetailChapterMissingHint()).Tooltip(m.DetailChapterMissingHint())
			} else {
				ui.Text(chapterDate(m, ch.uploaded, now)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Width(chDateW), style.TextAlign(style.End))
			}
		})
		if d.picking {
			r.OnClick(func() {
				// TODO(mygo 1.0): ClickModifiers is gone: in the element's .OnClick, ui.Current().Modifiers() returns the keys its click was made with
				d.pick(i, r.ClickModifiers()&ui.Shift != 0)
			})
			return
		}
		r.OnClick(func() { a.openChapter(d, i, entryKey(entryChapter, ch.id)) })
		a.entryAt(entryKey(entryChapter, ch.id), r, rowR)
		menuOn := a.rowMenu(r, "chapter"+strconv.Itoa(ch.id), m.CommonItemActions(ch.name), func() []menuItem {
			// 菜单开着时章节列表可能从快照换成最新的，下标会变：点下去时再按章节 id 找
			at := func(do func(i int)) func() {
				return func() {
					if i := d.indexOf(ch.id); i >= 0 {
						do(i)
					}
				}
			}
			items := []menuItem{{label: m.DetailMarkRead(), do: at(func(i int) { a.markChapters(d, []int{i}, true) })}}
			if ch.read {
				items[0] = menuItem{label: m.DetailMarkUnread(), do: at(func(i int) { a.markChapters(d, []int{i}, false) })}
			}
			if i > 0 {
				items = append(items, menuItem{label: m.DetailMarkThroughRead(), do: at(func(i int) { a.markChapters(d, d.upTo(i), true) })})
			}
			label := m.DetailAddChapterBookmark()
			if ch.bookmarked {
				label = m.DetailRemoveChapterBookmark()
			}
			if a.bookmarksPending(d, []int{i}) {
				items = append(items, menuItem{label: m.DetailSavingChapterBookmark()})
			} else {
				items = append(items, menuItem{label: label, do: at(func(i int) { a.setBookmarks(d, []int{i}, !ch.bookmarked) })})
			}
			switch {
			case a.off == nil:
			case a.offlineQueued(ch.id):
				items = append(items, menuItem{label: m.DetailSavingLocallyBusy()})
			case a.offlineHas(ch.id):
				items = append(items, menuItem{label: m.DetailDeleteLocalCopy(), do: func() { a.deleteOffline([]int{ch.id}) }})
			default:
				items = append(items, menuItem{label: m.DetailSaveLocally(), do: at(func(i int) { a.saveOffline(d, []int{i}) })})
			}
			return items
		})
		if menuOn && !picked {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			r.Background(rowHover)
		}
	})
	// 限制行号上限，避免长列表靠后的行入场延迟过长。
	rise(line, d.opened, 3*riseStep+time.Duration(min(row, 10))*20*time.Millisecond, 10)
}

func (a *app) detailFooter(d *detail, now time.Time) {
	c := ui.Current()
	m := locales.In(c.Locale())
	latest := int64(0)
	for _, ch := range d.chapters {
		latest = max(latest, ch.uploaded)
	}
	s, bottom := "", float32(56)
	if d.picking {
		s, bottom = m.DetailFooterSelectHint(), 100 // 留出底部操作栏
	}
	switch {
	case latest > 0 && s != "":
		s = m.DetailRecentlyUpdated(chapterDate(m, latest, now), s)
	case latest > 0:
		s = m.DetailUpdatedOn(chapterDate(m, latest, now))
	}
	ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Padding(18, 32, bottom, pageLeft+12))
}

func (a *app) descSheet(d *detail) {
	c := ui.Current()
	t := c.Theme()
	m := locales.In(c.Locale())
	openDialog("desc-sheet", &d.sheet, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Width(560).MaxHeight(480).Padding(20, 20, 24, 24).Gap(8).Radius(sheetR)).Label(m.DetailDescriptionAccessible())
		ui.Row().Style(style.Gap(12), style.Align(style.Start)).Children(func() {
			ui.Text(d.name()).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0))
			close := glassButton(ui.ButtonBase().Label(m.DetailCloseDescription()).Size(30, 30).Style(style.Radius(15), style.Align(style.Center), style.Justify(style.Center)), t, false).
				Children(func() { ui.Icon(iconClose).Size(12, 12) })
			// TODO(mygo 1.0): this handler changes d.sheet, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			close.OnClick(func() {
				d.sheet = false
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if meta := joinNonEmpty(" · ", d.author, strings.Join(a.shownTags(d.m.id, d.genres), " · ")); meta != "" {
			ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
		}
		ui.ScrollView().Style(style.Grow(1), style.Shrink(1), style.Margin(6, 0, 0, 0)).Children(func() {
			ui.Text(d.desc).Style(style.FontSize(fontBody), style.LineHeight(24.0/fontBody))
		})
	})
}

func descLines(desc string, w float32) int {
	c := ui.Current()
	// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
	_, h := c.MeasureText(w, ui.Span{Text: desc, Style: style.FontSize(fontBody)})
	_, line := c.MeasureText(w, ui.Span{Text: "字", Style: style.FontSize(fontBody)})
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
