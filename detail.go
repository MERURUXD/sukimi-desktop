package main

import (
	"image"
	"slices"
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

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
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
	list           legacyListState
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
	unported("detail.go:app.detailList")
}

// 盖在拖动条上方才能响应点击，因此自身需带 DragWindow；外层 PassThrough 且右侧让出 capsRoom()，避免挡住窗口按钮或底层点击。
// 未吸顶时返回钮用 barH 对齐窗口按钮外框高度，吸顶后缩为 barBtn 装入胶囊。
func (a *app) detailBar() {
	unported("detail.go:app.detailBar")
}

const detailBarTitleW = 360

func (a *app) detailBarPill(d *detail, t *ui.Theme, stuck bool) {
	unported("detail.go:app.detailBarPill")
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
	unported("detail.go:app.detailBackdrop")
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
	unported("detail.go:app.detailInfo")
}

func (a *app) chapterHead(d *detail) {
	unported("detail.go:app.chapterHead")
}

const (
	chMarkW = 14
	chIconW = 18
	chProgW = 130
	chDateW = 84
)

func (a *app) chapterRow(d *detail, i, row int, now time.Time) {
	unported("detail.go:app.chapterRow")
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
	unported("detail.go:app.descSheet")
}

func descLines(desc string, w float32) int {
	panic(unported("detail.go:descLines"))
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
