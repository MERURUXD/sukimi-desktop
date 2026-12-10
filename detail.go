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
	number          float64 // 话号，-1 为不知道（离线副本不带），只能当位置提示；见 backend.Chapter.Number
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

type detail struct {
	work       *workDetail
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
	rows           []int // 列表第 k 行对应 chapters[rows[k-2]]
	opened         time.Time
	heroEl         ui.Element // 大封面；返回时从它现在的位置起飞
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

func (a *app) detailReadTarget(d *detail, m locales.Messages, entry string) (verb, chapter string, click func()) {
	if w := d.work; w != nil {
		if w.work.ID != 0 {
			return m.CommonContinueReading(), "", func() { a.startWorkRead(d, 0, 0, entry) }
		}
		if !w.checked {
			if w.loadErr != nil {
				return m.CommonRetry(), m.WorkSources(), func() { a.openWorkSources(d) }
			}
			return "", "", nil
		}
	}
	if i, action := nextToReadAction(d.chapters, d.lastRead); i >= 0 {
		return detailReadLabel(m, action), d.chapters[i].name, func() { a.openChapter(d, i, entry) }
	}
	return "", "", nil
}

func detailReadButtonLabel(m locales.Messages, verb, chapter string) string {
	if chapter != "" {
		return m.DetailReadWithChapter(verb, chapter)
	}
	return verb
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
	d := a.showDetail(m)
	if d != nil {
		a.showDetailSnap(d)
		a.refreshDetail(d)
	}
	return d
}

func (a *app) showDetail(m *manga) *detail {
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
	a.detail.cancelWorkDetail()
	a.detail = d
	a.initWorkDetail(d)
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
			id: n.ID, order: n.Order, name: n.Name, number: n.Number, scanlator: n.Scanlator,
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
		d.cancelWorkDetail()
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
	hero := d.heroEl.Bounds()
	if d.from != "" {
		a.section = d.from
		// 从菜单打开的不飞：原来那一栏没有这张封面
		if d.slot != "" && hero.W > 0 {
			a.flight = &flight{m: d.m, from: hero, section: d.from, slot: d.slot, cellR: d.slotR}
		}
		return
	}
	if hero.W > 0 {
		a.flight = &flight{m: d.m, from: hero}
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
	// 内容区放得下完整三栏时用上面的尺寸；再窄时栏间距、右栏和中栏一起按比例收到下面这组下限。
	infoMinW  = 400
	heroGap   = 32
	asideMinW = 220
	infoTight = 300
	gapTight  = 20
	gapStack  = 24 // 放不下三栏时封面与信息栏的间距
	trackRowH = 32
	// 主钮右边三枚 36 的圆钮连同间距；话名至少放得下这么宽才显示
	heroSideBtns   = 3 * (36 + 8)
	heroChapterMin = 48
	heroWideW      = coverW + asideW + 2*heroGap + infoMinW
	heroMinW       = coverW + asideMinW + 2*gapTight + infoTight
)

// heroColumns 按内容区宽度给出头部的栏间距和右栏宽度；aside 为 0 表示放不下三栏。
func heroColumns(w float32) (gap, aside float32) {
	if w < heroMinW {
		return gapStack, 0
	}
	k := min((w-heroMinW)/(heroWideW-heroMinW), 1)
	return gapTight + k*(heroGap-gapTight), asideMinW + k*(asideW-asideMinW)
}

type detailListRow struct {
	key  int
	kind uint8 // 0=hero, 1=head, 2=chapter, 3=footer
	idx  int   // index into d.chapters
	pos  int   // row position (for pickCorners / rise stagger)
}

func (a *app) detailView() {
	c := ui.Current()
	d := a.detail
	if d == nil {
		return
	}
	if d.opened.IsZero() {
		d.opened = c.Now()
	}
	box := ui.Box().Style(style.Grow(1))
	boxSize := box.Size()
	box.Children(func() {
		a.detailList(d)
		ui.Show(live(func() bool { return d.picking }), func() {
			ui.Dynamic(func() {
				epoch.Get()
				a.chapterPickBar(d, boxSize.Get().Width)
			})
		})
	})
	a.descSheet(d)
	a.workDetailSheet(d)
	a.tagSheet(d)
	a.coverZoom(d, boxSize)
}

func (a *app) detailList(d *detail) {
	c := ui.Current()
	scroll := d.list.state()
	rowsMemo := ui.NewMemoFunc(func() []detailListRow {
		epoch.Get()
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
		out := make([]detailListRow, 0, len(d.rows)+3)
		out = append(out, detailListRow{key: -1, kind: 0})
		if !d.loading {
			out = append(out, detailListRow{key: -2, kind: 1})
		}
		for k, idx := range d.rows {
			out = append(out, detailListRow{key: d.chapters[idx].id, kind: 2, idx: idx, pos: k + 2})
		}
		if len(d.rows) > 0 {
			out = append(out, detailListRow{key: -3, kind: 3})
		}
		return out
	}, slices.Equal)

	list := ui.List(rowsMemo.Get, func(r detailListRow) int { return r.key }, func(r detailListRow, _ ui.ListRow) {
		switch r.kind {
		case 0:
			a.detailHero(d)
		case 1:
			head := ui.Column().Style(style.Padding(36, 32, 0, pageLeft)).Children(func() { a.chapterHead(d) })
			rise(head, d.opened, 2*riseStep, 10)
		case 2:
			ui.DynamicOn(live(func() chapterFace { return a.chapterFace(d, r.key, ui.Untrack(c.Theme)) }), func(f chapterFace) {
				ui.Untrack(func() bool { a.chapterRow(d, f.idx, f.pos, c.Now()); return true })
			})
		default:
			a.detailFooter(d, c.Now())
		}
	}).Style(style.Width(style.Fill), style.Height(style.Fill))
	list.Key("detailList")
	list.TrackScroll(scroll)
	d.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
}

// 盖在拖动条上方才能响应点击，因此自身需带 DragWindow；外层 PassThrough 且右侧让出 capsRoom()，避免挡住窗口按钮或底层点击。
// 未吸顶时返回钮用 barH 对齐窗口按钮外框高度，吸顶后缩为 barBtn 装入胶囊。
func (a *app) detailBar() {
	c := ui.Current()
	d := a.detail
	if d == nil {
		return
	}
	t := ui.Untrack(c.Theme)
	scroll := d.list.state()
	stuck := func() bool { return scroll.Y() > 240 }
	room := ui.Row().PassThrough(true).Style(style.Position(style.Absolute), style.Top(edge), style.Left(pageLeft-10), style.Right(capsRoom()), style.Height(barH))
	room.Children(func() {
		ui.DynamicOn(stuck, func(isStuck bool) {
			a.detailBarPill(d, t, isStuck)
		})
	})
}

const detailBarTitleW = 360

func (a *app) detailBarPill(d *detail, t *ui.Theme, stuck bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	bar := ui.Row().DragWindow().Style(style.Height(barH), style.MinWidth(0), style.Gap(10), style.Align(style.Center), style.Radius(capsR))
	backSize := float32(barH)
	if stuck {
		navGlass(bar.Style(style.Padding(0, barPad-1)))
		backSize = barBtn
	}
	bar.Children(func() {
		backLabel := d.backLabel(m)
		backHov := ui.NewSignal(false)
		back := ui.ButtonBase().Label(backLabel).Tooltip(m.DetailBackTooltip(backLabel)).Style(
			style.Width(backSize), style.Height(backSize), style.Radius(backSize/2),
			style.Align(style.Center), style.Justify(style.Center),
			style.Hover(style.Background(rowHover)),
		)
		if !stuck {
			navGlass(back)
		}
		back.OnHover(backHov.Set)
		back.Children(func() {
			animIcon(iconBack, 18, iconAnimOpts{Hovered: backHov.Get})
		}).OnClick(act(a.closeDetail))
		if !stuck {
			return
		}
		ui.Box().Style(style.Width(27), style.Height(36), style.Radius(miniR), style.Overflow(style.Clip), style.Background(t.Surface)).Children(func() {
			ui.Show(live(func() bool { return a.cover(d.m) != nil }), func() {
				ui.Image(live(func() ui.ImageSource { return d.m.image })).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
			})
		})
		ui.Text(live(func() string { return d.name() })).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0), style.MaxWidth(detailBarTitleW), style.Margin(0, 6, 0, 0))
		ui.Dynamic(func() {
			epoch.Get()
			if verb, chapter, click := a.detailReadTarget(d, m, entryBar); click != nil {
				accent, on := coverAccent(d.m, t)
				readHov := ui.NewSignal(false)
				read := ui.ButtonBase().Label(detailReadButtonLabel(m, verb, chapter)).Style(style.Height(barBtn), style.Padding(0, 16), style.Gap(6), style.Radius(barBtn/2), style.Align(style.Center))
				read.OnHover(readHov.Set)
				read.Children(func() {
					animIcon(iconPlay, 11, iconAnimOpts{Hovered: readHov.Get, Color: on})
					ui.Text(verb).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(on))
				}).OnClick(act(click))
				solidFace(read, accent, barBtn/2)
				a.entryAt(entryBar, read, barBtn/2)
			}
		})
	})
}

// 切换版式不回弹：宽度过冲会把右栏挤成负数。
var heroStackMotion = ui.Animation{Spring: ui.SpringOptions{Duration: 340 * time.Millisecond}}

// heroShape 是头部这一刻的版式。三栏尺寸随宽度直接走，只有三栏与两栏之间的切换带过渡。
type heroShape struct {
	stack func() float32 // 0 = 三栏，1 = 右栏收进信息栏
	infoW func() float32 // 两栏时信息栏的宽度
}

func (a *app) detailHero(d *detail) {
	winSize := ui.Current().Size()
	ui.Column().Style(style.Padding(dragH+16, 32, 0, pageLeft)).Children(func() {
		row := ui.Row().Style(style.Height(coverH), style.Align(style.Stretch))
		rowSize := row.Size()
		// 量到之前按窗口宽度推算，首帧就是对的版式，不会一打开就播切换动画
		avail := func() float32 {
			if w := rowSize.Get().Width; w > 0 {
				return w
			}
			return winSize.Get().Width - pageLeft - 32
		}
		// 收起途中右栏沿用最窄的三栏尺寸
		columns := func() (gap, aside float32) { return heroColumns(max(avail(), heroMinW)) }
		moving := ui.AnimateTo(func() float32 {
			if _, aside := heroColumns(avail()); aside == 0 {
				return 1
			}
			return 0
		}, heroStackMotion)
		shape := heroShape{
			stack: func() float32 { return min(max(moving.Get(), 0), 1) },
			infoW: func() float32 { return avail() - coverW - gapStack },
		}
		row.Children(func() {
			cover := a.heroCover(d)
			d.heroEl = cover
			a.flyingTo(d.m, true, "", cover, nil)
			info := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4), style.MarginLeft(func() float32 {
				gap, _ := columns()
				return gap + (gapStack-gap)*shape.stack()
			})).Children(func() { a.detailInfo(d, shape) })
			rise(info, d.opened, 0, 10)
			// 右栏一直建着，收起时只是缩到零宽并隐藏：切回来不重新载入，星星和分布图也不再进场。
			slot := ui.Column().Style(
				style.NoShrink(true),
				style.Width(func() float32 { _, w := columns(); return w * (1 - shape.stack()) }),
				style.MarginLeft(func() float32 { gap, _ := columns(); return gap * (1 - shape.stack()) }),
				style.Opacity(func() float32 { return max(1-1.6*shape.stack(), 0) }),
				style.Invisible(func() bool { return shape.stack() >= 1 }),
				style.Overflow(func() style.OverflowMode {
					if shape.stack() > 0 {
						return style.Clip
					}
					return style.Visible
				}),
			)
			slot.Children(func() {
				// 里面的宽度不跟着收，内容整体滑出去而不是边缩边重排
				aside := ui.Column().Style(style.Width(func() float32 { _, w := columns(); return w }), style.NoShrink(true), style.Grow(1)).
					Children(func() { a.trackAside(d) })
				rise(aside, d.opened, riseStep, 10)
			})
		})
	})
}

// 外层零高度盒子排在页面内容之前，使绝对定位的背景压在页面底下。
func (a *app) detailBackdrop(h float32) {
	c := ui.Current()
	d := a.detail
	if d == nil {
		return
	}
	t := ui.Untrack(c.Theme)
	scroll := d.list.state()
	winSize := c.Size()
	ui.Show(live(func() bool { return a.cover(d.m) != nil }), func() {
		ui.Box().IgnoreInput(true).Style(style.Height(0)).Children(func() {
			box := ui.Box().IgnoreInput(true).Style(
				style.Position(style.Absolute), style.Left(0), style.Right(0), style.Overflow(style.Clip),
				style.Top(func() float32 { return -scroll.Y() }),
				style.Height(func() style.Length {
					hh := winSize.Get().Height
					if hh <= 0 {
						hh = h
					}
					return style.Px(max(hh, 400))
				}),
			)
			box.Children(func() {
				clear := t.Background
				clear.A = 0
				alpha := pickAlpha(t.Dark, 0.6, 0.5)
				reduce := kitPrefs().ReduceMotion
				fill := style.Of(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0))
				ui.Show(live(func() bool { return d.m.palette.ok }), func() {
					active, hidden := c.WindowActive(), c.WindowHidden()
					flow := ui.Box().Style(fill)
					flow.Draw(func(p *ui.Painter, rect ui.Rect) {
						now := p.Now()
						// 窗口不在前台、背景滚出视野时停住，回来后从停住处接着走
						if a.cfg.flowBackdrop() && !reduce && active.Peek() && !hidden.Peek() && 0.72*rect.H > scroll.Y() {
							if !d.flowAt.IsZero() && now.After(d.flowAt) {
								d.flowTime += min(now.Sub(d.flowAt).Seconds(), 0.1) * flowSpeed
							}
							d.flowAt = now
							p.AnimationFrameRate(30)
						} else {
							d.flowAt = time.Time{}
						}
						in := float32(1)
						if k := float32(now.Sub(d.opened)) / float32(riseDuration); !reduce && !d.opened.IsZero() && k < 1 {
							in = flightEase(max(k, 0))
							p.AnimationFrame()
						}
						paintFlow(p, rect, d, d.m.palette, float32(d.flowTime), alpha*in)
					})
					// 停住后不再自己要帧，条件变回来时重画一次接上
					ui.Effect(func() {
						epoch.Get()
						active.Get()
						hidden.Get()
						scroll.Y()
						flow.Repaint()
					})
				})
				ui.Show(live(func() bool { return !d.m.palette.ok }), func() {
					// 只淡入图，上面的渐变一直不透明，淡入途中也不会露出硬边
					in := ui.Box().Style(fill)
					rise(in, d.opened, 0, 0)
					in.Children(func() {
						ui.Image(live(func() ui.ImageSource { return d.m.image })).Fit(ui.Cover).Style(
							style.Position(style.Absolute), style.Top(-160), style.Left(-120), style.Right(-120), style.Bottom(-160),
							style.Opacity(alpha), style.Blur(90),
						)
					})
				})
				ui.Box().Style(fill, ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
					{Color: clear, At: 0.05},
					{Color: t.Background, At: 0.72},
				}}))
			})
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

func (a *app) detailInfo(d *detail, shape heroShape) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	ui.Text(live(func() string {
		if status := detailStatusLabel(m, d.status); status != "" {
			return m.DetailCategoryWithStatus(status)
		}
		return m.DetailManga()
	})).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	name := live(func() string { return d.name() })
	ui.Text(name).Tooltip(name).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
	ui.Show(live(func() bool { return d.author != "" }), func() {
		accent, _ := coverAccent(d.m, t)
		ui.Text(live(func() string { return d.author })).Style(style.FontSize(fontTitle), style.FontWeight(500), style.TextColor(accent), style.SingleLine(true))
	})
	a.tagRow(d)
	// 两栏时简介少给一行，让出评分行的高度，头部总高不变
	descH := func() float32 { return 90 - 22*shape.stack() }
	descN := func() int {
		if shape.stack() >= 0.5 {
			return 2
		}
		return 3
	}
	ui.Column().Style(style.Height(descH), style.Margin(10, 0, 0, 0), style.NoShrink(true)).Children(func() {
		// 简介仅在内容变化时重建：「更多」要等正文排版后才知道出不出，每次刷新重建会闪掉一帧
		type descState struct {
			problem string
			loading bool
			desc    string
		}
		ui.DynamicOn(live(func() descState {
			st := descState{loading: d.loading, desc: d.desc}
			if d.err != nil {
				st.problem = d.err(m)
			}
			return st
		}), func(st descState) {
			switch {
			case st.problem != "":
				problemLine(st.problem, act(func() { a.refreshDetail(d) }))
			case st.loading:
				spinner().Label(m.CommonLoading())
			default:
				text := ui.Text(d.desc).Style(style.FontSize(fontBody), style.LineHeight(22.0/fontBody), style.MaxLines(descN), style.Height(func() float32 { return 66 - 22*shape.stack() }), style.Overflow(style.Clip), style.Opacity(0.88))
				textSize := text.Size()
				ui.Show(func() bool {
					w := textSize.Get().Width
					return w > 0 && descLines(d.desc, w) > descN()
				}, func() {
					more := ui.ButtonBase().Label(m.DetailDescriptionMoreAccessible()).Style(style.Height(24), style.AlignSelf(style.Start))
					more.Children(func() {
						ui.Text(m.DetailDescriptionMore()).Style(style.FontSize(fontSmall), style.FontWeight(600))
					})
					more.OnClick(act(func() { d.sheet = true }))
				})
			}
		})
	})
	ui.Show(func() bool { return shape.stack() > 0 }, func() { a.trackRow(d, shape) })
	ui.Spacer()
	a.addFailLine(d.m)
	actions := ui.Row().Style(style.Gap(8), style.Align(style.Center))
	actionsSize := actions.Size()
	actions.Children(func() {
		ui.Dynamic(func() {
			epoch.Get()
			if verb, chapter, click := a.detailReadTarget(d, m, entryHero); click != nil {
				accent, on := coverAccent(d.m, t)
				readHov := ui.NewSignal(false)
				read := ui.ButtonBase().Key("detail-read").Label(detailReadButtonLabel(m, verb, chapter)).Style(
					style.Height(36), style.Padding(0, 18, 0, 16), style.Gap(8), style.Radius(18), style.Align(style.Center),
					style.MinWidth(0), style.Shrink(1),
				)
				read.OnHover(readHov.Set)
				read.Children(func() {
					animIcon(iconPlay, 13, iconAnimOpts{Hovered: readHov.Get, Color: on})
					ui.Text(verb).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(on), style.SingleLine(true), style.NoShrink(true))
					if chapter != "" {
						// 窄到话名只剩省略号时整段不显示；按钮的读屏文字仍带话名
						used := 16 + 13 + 8 + shapeText(verb, style.Of(style.FontSize(fontBody), style.FontWeight(600)), 0).Width + 8 + 18 + heroSideBtns
						full := shapeText(chapter, style.FontSize(fontBody), 0).Width
						ui.Show(func() bool {
							w := actionsSize.Get().Width
							return w <= 0 || w-used >= min(full, heroChapterMin)
						}, func() {
							ui.Text(chapter).Style(style.FontSize(fontBody), style.TextColor(on), style.Opacity(0.7), style.SingleLine(true), style.MaxWidth(220), style.MinWidth(0), style.Shrink(1))
						})
					}
				}).OnClick(act(click))
				solidFace(read, accent, 18)
				a.entryAt(entryHero, read, 18)
			}
		})
		a.heroActions(d)
	})
}

func (a *app) chapterHead(d *detail) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	// 只在显示的东西变了才重建；选中的筛选交给分段控件自己跟，重建会丢掉滑块的过渡。
	type face struct {
		counts              [4]int
		asc, picking, tight bool
	}
	winSize := c.Size()
	filterNames := func(counts [4]int) []string {
		names := make([]string, len(counts))
		for k, count := range counts {
			names[k] = detailChapterFilterLabel(m, k, count)
		}
		return names
	}
	ui.DynamicOn(live(func() face {
		f := face{counts: [4]int{len(d.chapters)}, asc: d.asc, picking: d.picking}
		for _, ch := range d.chapters {
			if !ch.read {
				f.counts[1]++
			}
			if ch.downloaded {
				f.counts[2]++
			}
			if ch.bookmarked {
				f.counts[3]++
			}
		}
		// 标题、分段和两枚按钮排不进一行时，省去话数小字并换小号分段
		need := 12 + shapeText(m.DetailChaptersHeading(), style.Of(style.FontSize(fontHead), style.FontWeight(600)), 0).Width +
			capsuleTabsWidth(sizeMD, filterNames(f.counts)) + 2*ctrlH + 4*10
		f.tight = need > winSize.Get().Width-pageLeft-32
		return f
	}), func(f face) {
		summary, size := m.DetailChapterSummary(f.counts[0], f.counts[1]), sizeMD
		if f.tight {
			summary, size = "", sizeSM
		}
		sectionHead(m.DetailChaptersHeading(), summary, func() {
			capsuleTabsWith(&d.filter, capsuleTabsOpts{TrailingCount: true, Size: size}, filterNames(f.counts)...).Label(m.DetailFilterChapters()).
				Style(style.NoShrink(false), style.Shrink(1), style.MinWidth(0))
			sort := m.DetailSortNewest()
			icon := iconSortDesc
			if f.asc {
				sort = m.DetailSortFirst()
				icon = iconSortAsc
			}
			iconPill(sort, icon).OnClick(act(func() { d.asc = !d.asc }))
			multi := iconPill(m.DetailSelect(), iconMulti).Checked(f.picking)
			glassButton(multi, t, f.picking)
			multi.OnClick(act(func() { d.togglePicking() }))
		}).Style(style.Padding(0, 0, 12, 12))
	})
	ui.Show(live(func() bool { return len(d.rows) == 0 }), func() {
		ui.Text(live(func() string {
			switch {
			case len(d.chapters) == 0:
			case d.filter == 1:
				return m.DetailAllRead()
			case d.filter == 2:
				return m.DetailNoDownloadedChapters()
			case d.filter == 3:
				return m.DetailNoChapterBookmarks()
			}
			return m.DetailNoChapters()
		})).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Padding(20, 12))
	})
}

const (
	chMarkW = 14
	chIconW = 18
	chProgW = 130
	chDateW = 84
)

// chapterFace 是章节行建的时候读到的一切。列表按章节认行，这些变了才重建这一行。
type chapterFace struct {
	idx, pos                            int
	name                                string
	uploaded                            int64
	pages, lastPage                     int
	read, downloaded, bookmarked        bool
	missing, next, offline, offlineWait bool
	accent, wash                        style.Color
}

func (a *app) chapterFace(d *detail, id int, t *ui.Theme) chapterFace {
	i := d.indexOf(id)
	if i < 0 {
		return chapterFace{idx: -1}
	}
	ch := d.chapters[i]
	next, action := nextToReadAction(d.chapters, d.lastRead)
	accent, _ := coverAccent(d.m, t)
	f := chapterFace{
		idx: i, pos: slices.Index(d.rows, i) + 2,
		name: ch.name, uploaded: ch.uploaded, pages: ch.pages, lastPage: ch.lastPage,
		read: ch.read, downloaded: ch.downloaded, bookmarked: ch.bookmarked, missing: ch.missing,
		next:   next == i && action != detailReadActionRestart,
		accent: accent, wash: coverWash(d.m, t),
	}
	if a.off != nil {
		f.offline, f.offlineWait = a.offlineHas(ch.id), a.offlineQueued(ch.id)
	}
	return f
}

func (a *app) chapterRow(d *detail, i, row int, now time.Time) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	if i < 0 || i >= len(d.chapters) {
		return
	}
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
	accent, _ := coverAccent(d.m, t)
	menuKey := "chapter" + strconv.Itoa(ch.id)
	menuOpen := a.rowMenuOpen(menuKey)
	picked := live(func() bool { return d.picking && d.picked[i] })
	hov := ui.NewSignal(false)

	line := ui.Row().Style(style.Padding(0, 32, 0, pageLeft)).Children(func() {
		r := ui.Row().Key(ch.id).Label(label).Focusable().Checked(picked).Style(
			style.Grow(1), style.Height(48), style.Padding(0, 12), style.Gap(10), style.Radius(rowR), style.Align(style.Center),
			style.Dynamic(func() style.Attr {
				if picked() {
					k := row - 2
					above := k > 0 && k < len(d.rows) && d.picked[d.rows[k-1]]
					below := k >= 0 && k+1 < len(d.rows) && d.picked[d.rows[k+1]]
					cs := pickCorners(above, below)
					return style.Of(
						style.Radius(cs[0], cs[1], cs[2], cs[3]),
						style.Background(style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.16, 0.08))),
					)
				}
				if hov.Get() || menuOpen() {
					return style.Of(style.Radius(rowR), style.Background(rowHover))
				}
				if isNext {
					return style.Of(style.Radius(rowR), style.Background(coverWash(d.m, t)))
				}
				return style.Of(style.Radius(rowR), style.Background(style.Transparent))
			}),
		)
		r.OnHover(hov.Set)
		r.Children(func() {
			ui.Box().Style(style.Width(chMarkW), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Show(picked, func() {
					ui.Icon(iconCheck).Style(style.Width(13), style.Height(13))
				})
				ui.Show(func() bool { return !picked() && hov.Get() && !live(func() bool { return d.picking })() }, func() {
					ui.Icon(iconPlay).Style(style.Width(11), style.Height(11))
				})
				ui.Show(func() bool { return !picked() && !(hov.Get() && !live(func() bool { return d.picking })()) && !ch.read }, func() {
					col := t.Text
					if isNext {
						col = accent
					}
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(col))
				})
			})
			name := ui.Text(ch.name).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			if ch.read {
				name.Style(style.TextColor(style.Palette.TextMuted))
			} else {
				name.Style(style.FontWeight(500))
			}
			ui.Box().Style(style.Width(chIconW), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				switch {
				case a.off != nil && a.offlineHas(ch.id):
					ui.Icon(iconOffline).Label(m.DetailStoredLocally()).Style(style.Width(14), style.Height(14), style.Opacity(0.6))
				case a.off != nil && a.offlineQueued(ch.id):
					spinner().Label(m.DetailSavingLocally()).Style(style.Width(13), style.Height(13))
				}
			})
			ui.Box().Style(style.Width(chIconW), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				if ch.downloaded {
					ui.Icon(iconDownloaded).Label(m.DetailDownloaded()).Style(style.Width(14), style.Height(14), style.Opacity(0.6))
				}
			})
			ui.Box().Style(style.Width(chIconW), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				if ch.bookmarked {
					ui.Icon(iconBookmark).Label(m.DetailChapterBookmarked()).Style(style.Width(14), style.Height(14))
				}
			})
			p := ui.Text(prog).Style(style.FontSize(fontSmall), style.SingleLine(true), style.Width(chProgW))
			if isNext {
				p.Style(style.FontWeight(600))
			} else {
				p.Style(style.TextColor(style.Palette.TextMuted))
			}
			if ch.missing {
				ui.Text(m.DetailChapterMissing()).Label(m.DetailChapterMissingHint()).Tooltip(m.DetailChapterMissingHint()).Style(
					style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Width(chDateW), style.TextAlign(style.End),
				)
			} else {
				ui.Text(chapterDate(m, ch.uploaded, now)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Width(chDateW), style.TextAlign(style.End))
			}
		})
		r.OnClick(act(func() {
			if d.picking {
				d.pick(i, c.Modifiers()&ui.Shift != 0)
				return
			}
			a.openChapter(d, i, entryKey(entryChapter, ch.id))
		}))
		a.entryAt(entryKey(entryChapter, ch.id), r, rowR)
		a.rowMenu(r, menuKey, m.CommonItemActions(ch.name), func() []menuItem {
			if d.picking {
				return nil
			}
			at := func(do func(i int)) func() {
				return func() {
					if idx := d.indexOf(ch.id); idx >= 0 {
						do(idx)
					}
				}
			}
			items := []menuItem{{label: m.DetailMarkRead(), do: at(func(idx int) { a.markChapters(d, []int{idx}, true) })}}
			if ch.read {
				items[0] = menuItem{label: m.DetailMarkUnread(), do: at(func(idx int) { a.markChapters(d, []int{idx}, false) })}
			}
			if i > 0 {
				items = append(items, menuItem{label: m.DetailMarkThroughRead(), do: at(func(idx int) { a.markChapters(d, d.upTo(idx), true) })})
			}
			lbl := m.DetailAddChapterBookmark()
			if ch.bookmarked {
				lbl = m.DetailRemoveChapterBookmark()
			}
			if a.bookmarksPending(d, []int{i}) {
				items = append(items, menuItem{label: m.DetailSavingChapterBookmark()})
			} else {
				items = append(items, menuItem{label: lbl, do: at(func(idx int) { a.setBookmarks(d, []int{idx}, !ch.bookmarked) })})
			}
			switch {
			case a.off == nil:
			case a.offlineQueued(ch.id):
				items = append(items, menuItem{label: m.DetailSavingLocallyBusy()})
			case a.offlineHas(ch.id):
				items = append(items, menuItem{label: m.DetailDeleteLocalCopy(), do: func() { a.deleteOffline([]int{ch.id}) }})
			default:
				items = append(items, menuItem{label: m.DetailSaveLocally(), do: at(func(idx int) { a.saveOffline(d, []int{idx}) })})
			}
			return items
		})
	})
	rise(line, d.opened, 3*riseStep+time.Duration(min(row, 10))*20*time.Millisecond, 10)
}

func (a *app) detailFooter(d *detail, now time.Time) {
	c := ui.Current()
	m := locales.In(c.Locale())
	text := live(func() string {
		latest := int64(0)
		for _, ch := range d.chapters {
			latest = max(latest, ch.uploaded)
		}
		hint := ""
		if d.picking {
			hint = m.DetailFooterSelectHint()
		}
		switch {
		case latest > 0 && hint != "":
			return m.DetailRecentlyUpdated(chapterDate(m, latest, now), hint)
		case latest > 0:
			return m.DetailUpdatedOn(chapterDate(m, latest, now))
		}
		return hint
	})
	ui.Text(text).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Dynamic(func() style.Attr {
		epoch.Get()
		bottom := float32(56)
		if d.picking {
			bottom = 100 // 让开底部的多选操作条
		}
		return style.Padding(18, 32, bottom, pageLeft+12)
	}))
}

func (a *app) descSheet(d *detail) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	openDialog(&d.sheet, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Style(style.Width(560), style.MaxHeight(480), style.Padding(20, 20, 24, 24), style.Gap(8), style.Radius(sheetR))).Label(m.DetailDescriptionAccessible())
		ui.Row().Style(style.Gap(12), style.Align(style.Start)).Children(func() {
			ui.Text(live(func() string { return d.name() })).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0))
			closeBtn := glassButton(ui.ButtonBase().Label(m.DetailCloseDescription()).Style(
				style.Width(30), style.Height(30), style.Radius(15), style.Align(style.Center), style.Justify(style.Center),
			), t, false)
			closeBtn.Children(func() { ui.Icon(iconClose).Style(style.Width(12), style.Height(12)) })
			closeBtn.OnClick(act(func() { d.sheet = false }))
		})
		meta := joinNonEmpty(" · ", d.author, strings.Join(a.shownTags(d.m.id, d.genres), " · "))
		if meta != "" {
			ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
		}
		ui.ScrollView().Style(style.Grow(1), style.Shrink(1), style.Margin(6, 0, 0, 0)).Children(func() {
			ui.Text(d.desc).Style(style.FontSize(fontBody), style.LineHeight(24.0/fontBody))
		})
	})
}

func descLines(desc string, w float32) int {
	attr := style.FontSize(fontBody)
	h := shapeText(desc, attr, w).Height
	line := shapeText("字", attr, w).Height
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
