package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

// manga 是书库里的一部作品。时间都换算成秒，0 表示没有。
type manga struct {
	id                  int
	title, author, path string
	search              string // 小写的书名和作者，搜索用
	categories          []int  // 用户的分类，不含搁置分类
	shelved             bool   // 在搁置分类里，见 shelve.go
	genre               []string
	filterTags          []string // 筛选用的标签，见 indexTags
	unread, downloaded  int
	added, read         int64 // 加入书库、最近阅读
	updated             int64 // 最新一话抓到或发布的时间，取较晚的
	fetched             int64 // 最新一话抓到的时间：特别关心的离开提示只看这个
	total               int   // 一共几话
	status              api.MangaStatus
	source, sourceName  string
	// 首页「好久没看」「还没开始读」用：最近读的那话叫什么、在历史里删掉过没有，有没有标了已读的章节
	readName  string
	readHides []hideMark
	everRead  bool

	// 封面：格子第一次出现时才排队下载；是后台缩好的小图，见 cover.go。画的地方用 app.cover 取
	image     *ui.Bitmap
	requested bool
	// 封面主色（见 coverTint、coverPalette），和封面一起在后台算好；tinted 为 false 表示没取到
	hue, sat float32
	tinted   bool
	palette  flowPalette
}

type category struct {
	id        int
	name      string
	isDefault bool
}

// shelf 是书库的分类、搜索和排序，只在本机算，不发请求。
type shelf struct {
	category int // 分类 id，allCategories 表示全部
	query    string
	sort     string // 见 librarySorts
	desc     bool
	filter   shelfFilter
}

const allCategories = -1

type librarySort struct {
	key, label string
	desc       bool                 // 选这一项时默认的方向
	of         func(m *manga) int64 // nil 表示按书名
}

// 没有数据（值为 0）的作品不论正序倒序都排在最后，和网页版一样。
var librarySorts = []librarySort{
	{"updated", "最近更新", true, func(m *manga) int64 { return m.updated }},
	{"read", "最近阅读", true, func(m *manga) int64 { return m.read }},
	{"added", "加入时间", true, func(m *manga) int64 { return m.added }},
	{"title", "书名", false, nil},
	{"unread", "未读数", true, func(m *manga) int64 { return int64(m.unread) }},
}

func sortIndex(key string) int {
	return max(0, slices.IndexFunc(librarySorts, func(s librarySort) bool { return s.key == key }))
}

// parseSort 读配置里的「排序:方向」，如 "title:asc"；认不出就用默认。
func parseSort(s string) (string, bool) {
	key, dir, _ := strings.Cut(s, ":")
	ls := librarySorts[sortIndex(key)]
	switch dir {
	case "asc":
		return ls.key, false
	case "desc":
		return ls.key, true
	}
	return ls.key, ls.desc
}

func formatSort(key string, desc bool) string {
	if desc {
		return key + ":desc"
	}
	return key + ":asc"
}

// inCategory：没分类的作品归在默认分类，和网页版一样。
func (m *manga) inCategory(id, defaultID int) bool {
	if id == allCategories {
		return true
	}
	if id == defaultID && len(m.categories) == 0 {
		return true
	}
	return slices.Contains(m.categories, id)
}

// apply 返回符合条件的作品，排好序。
func (s shelf) apply(all []*manga, defaultID int) []*manga { return s.applyBy(all, defaultID, nil) }

// applyBy 同 apply；added 不是 nil 时「加入时间」按它排（稍后再看按加入稍后再看的时间）。
// 稍后再看、特别关心标签传进来的就是那几部，不再按分类筛。
func (s shelf) applyBy(all []*manga, defaultID int, added func(*manga) int64) []*manga {
	q := strings.ToLower(strings.TrimSpace(s.query))
	category := s.category
	if category == laterCategory || category == favoriteCategory {
		category = allCategories
	}
	var out []*manga
	for _, m := range all {
		if !m.inCategory(category, defaultID) || q != "" && !strings.Contains(m.search, q) || !s.filter.pass(m) {
			continue
		}
		out = append(out, m)
	}
	value := librarySorts[sortIndex(s.sort)].of
	if s.sort == "added" && added != nil {
		value = added
	}
	slices.SortStableFunc(out, func(a, b *manga) int {
		if value != nil {
			va, vb := value(a), value(b)
			if (va == 0) != (vb == 0) {
				return cmp.Compare(vb, va) // 0 排最后，不看方向
			}
			if c := cmp.Compare(va, vb); c != 0 {
				if s.desc {
					return -c
				}
				return c
			}
			return naturalCompare(a.title, b.title)
		}
		c := naturalCompare(a.title, b.title)
		if s.desc {
			return -c
		}
		return c
	})
	return out
}

// naturalCompare 比较书名，连续的数字按数值比，「第 2 话」排在「第 10 话」前。
// 汉字按编码排，不按拼音。直接在字符串上走，不分配内存：排序时每次比较都会调用。
func naturalCompare(a, b string) int {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if isDigit(a[i]) && isDigit(b[j]) {
			si, sj := i, j
			for i < len(a) && isDigit(a[i]) {
				i++
			}
			for j < len(b) && isDigit(b[j]) {
				j++
			}
			na := strings.TrimLeft(a[si:i], "0")
			nb := strings.TrimLeft(b[sj:j], "0")
			if c := cmp.Compare(len(na), len(nb)); c != 0 {
				return c
			}
			if c := strings.Compare(na, nb); c != 0 {
				return c
			}
			continue
		}
		ra, wa := utf8.DecodeRuneInString(a[i:])
		rb, wb := utf8.DecodeRuneInString(b[j:])
		if la, lb := unicode.ToLower(ra), unicode.ToLower(rb); la != lb {
			return cmp.Compare(la, lb)
		}
		i += wa
		j += wb
	}
	return cmp.Compare(len(a)-i, len(b)-j)
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

const (
	coverWorkers = 4
	coverQueue   = 64
)

// seconds 把服务端的时间字符串换成秒；ms 为真时原值是毫秒。
func seconds(s string, ms bool) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	if ms {
		n /= 1000
	}
	return n
}

func (a *app) loadLibrary() {
	if a.libraryWriting {
		return
	}
	a.libraryQuery++
	query := a.libraryQuery
	downloadRevision := a.downloadSnapshot()
	progressRevision := a.progressSnapshot()
	s, ctx := a.session, a.sessionCtx
	a.busy = true
	a.later(func() func() {
		r, err := api.Library(ctx, s)
		if err == nil && (r == nil || r.Categories.Nodes == nil || r.Mangas.Nodes == nil) {
			err = fmt.Errorf("服务端未返回完整书库")
		}
		if err != nil {
			return func() {
				if query == a.libraryQuery {
					a.busy, a.message = false, "书库载入失败："+err.Error()
				}
			}
		}
		cats := libraryCategories(r)
		mangas := make([]*manga, len(r.Mangas.Nodes))
		for i, n := range r.Mangas.Nodes {
			mangas[i] = libraryManga(n.LibraryMangaFields)
		}
		return func() {
			if query != a.libraryQuery {
				return
			}
			a.busy = false
			a.acceptLibrarySnapshot(mangas, cats, downloadRevision, progressRevision)
			a.startCoverWorkers()
			a.loadMarks(marks.Later)
			a.loadMarks(marks.Favorite)
			a.loadMarks(marks.NSFW)
			a.loadMarks(marks.Tags)
		}
	})
}

// acceptLibrarySnapshot 保留同一作品的对象身份，封面下载回调和详情、阅读器都继续引用当前数据。
func (a *app) acceptLibrarySnapshot(mangas []*manga, cats []category, downloadRevision, progressRevision uint64) {
	a.restoreLibraryDownloads(mangas, downloadRevision)
	a.restoreLibraryProgress(mangas, progressRevision)
	byID := make(map[int][]*manga, len(a.mangas))
	for _, old := range a.mangas {
		byID[old.id] = append(byID[old.id], old)
	}
	for _, old := range a.strays {
		byID[old.id] = append(byID[old.id], old)
	}
	if a.detail != nil {
		byID[a.detail.m.id] = append(byID[a.detail.m.id], a.detail.m)
	}
	if a.reader != nil {
		byID[a.reader.d.m.id] = append(byID[a.reader.d.m.id], a.reader.d.m)
	}
	for i, fresh := range mangas {
		refs := byID[fresh.id]
		keepCovers(refs, []*manga{fresh})
		for _, old := range refs {
			*old = *fresh
		}
		if len(refs) > 0 {
			mangas[i] = refs[0]
		}
		delete(a.removedLibrary, fresh.id)
	}
	a.mangas, a.categories = mangas, cats
	a.indexTags()
	a.pruneCategoryRefs()
	a.validateLibraryCategory()
}

func (a *app) pruneCategoryRefs() {
	valid := make(map[int]bool, len(a.categories))
	for _, c := range a.categories {
		valid[c.id] = true
	}
	refs := slices.Clone(a.mangas)
	for _, m := range a.strays {
		refs = append(refs, m)
	}
	if a.detail != nil {
		refs = append(refs, a.detail.m)
	}
	if a.reader != nil {
		refs = append(refs, a.reader.d.m)
	}
	for _, m := range refs {
		m.categories = slices.DeleteFunc(slices.Clone(m.categories), func(id int) bool { return !valid[id] })
	}
}

func (a *app) validateLibraryCategory() {
	if a.shelf.category != laterCategory && a.shelf.category != favoriteCategory && !slices.ContainsFunc(a.categories, func(c category) bool { return c.id == a.shelf.category }) {
		a.shelf.category = allCategories
	}
}

func libraryManga(n api.LibraryMangaFields) *manga {
	m := &manga{
		id: n.Id, title: n.Title,
		unread: n.User.UnreadCount, downloaded: n.User.DownloadCount,
		added: seconds(n.User.InLibraryAt, false), total: n.Chapters.TotalCount, status: n.Status,
	}
	if n.Source != nil {
		m.source, m.sourceName = n.Source.Id, n.Source.DisplayName
	}
	if n.ThumbnailUrl != nil {
		m.path = *n.ThumbnailUrl
	}
	m.author = strings.Join(slices.DeleteFunc([]string{deref(n.Author), deref(n.Artist)}, func(s string) bool { return s == "" }), " / ")
	m.search = strings.ToLower(m.title + "\n" + m.author)
	m.genre = n.Genre
	cats := n.Categories.Nodes
	m.categories, m.shelved = shelfSplit(len(cats), func(i int) int { return cats[i].Id }, func(i int) bool { return isShelfCategory(cats[i].Meta) })
	if c := n.User.LastReadChapter; c != nil {
		m.read = seconds(c.User.LastReadAt, false)
		m.readName = c.Name
		for _, x := range c.Meta {
			m.readHides = appendHide(m.readHides, x.Key, x.Value)
		}
	}
	m.everRead = n.User.LatestReadChapter != nil
	// fetchedAt 是秒，uploadDate 是毫秒。
	if c := n.LatestFetchedChapter; c != nil {
		m.updated = seconds(c.FetchedAt, false)
		m.fetched = m.updated
	}
	if c := n.LatestUploadedChapter; c != nil {
		m.updated = max(m.updated, seconds(c.UploadDate, true))
	}
	return m
}

// keepCovers 让重新载入的作品沿用已经下好的封面。还在下载的不沿用：
// 下载完会填到旧的那份上，新的标成已请求就再也等不到了。
func keepCovers(old, fresh []*manga) {
	byID := make(map[int]*manga, len(old))
	for _, m := range old {
		if m.image != nil {
			byID[m.id] = m
		}
	}
	for _, m := range fresh {
		if o := byID[m.id]; o != nil && o.path == m.path {
			m.image, m.requested = o.image, true
			m.hue, m.sat, m.tinted = o.hue, o.sat, o.tinted
			m.palette = o.palette
		}
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

type coverJob struct {
	m    *manga
	path string
	maxW int // 小图缩到多宽（像素），见 thumbPx
}

// startCoverWorkers 起几个后台下载封面的；格子出现时由 wantCover 排进来。
// 同一个会话里重新载入书库时沿用已有的，换会话时 resetSession 会停掉它们。
func (a *app) startCoverWorkers() {
	if a.coverJobs != nil {
		return
	}
	s, ctx, gen := a.session, a.sessionCtx, a.gen
	jobs := make(chan coverJob, coverQueue)
	a.coverJobs = jobs
	for range coverWorkers {
		go func() {
			for {
				var j coverJob
				select {
				case j = <-jobs:
				case <-ctx.Done():
					return
				}
				data, err := s.Fetch(ctx, j.path)
				if err != nil {
					continue
				}
				bmp, size, hue, sat, tinted, pal, err := makeCover(data, j.maxW)
				if err != nil {
					continue
				}
				a.post(func() {
					if gen == a.gen && j.m.path == j.path {
						j.m.image = bmp
						j.m.hue, j.m.sat, j.m.tinted = hue, sat, tinted
						j.m.palette = pal
						a.coverLanded(bmp, size)
					}
				})
			}
		}()
	}
}

// wantCover 在封面格子建出来时调用，同一部只排一次；队列满了下次出现再排。
// 已经有封面的记下这一帧用过，内存超了上限时最久没用的先丢（trimCovers）。
func (a *app) wantCover(m *manga) {
	if u := a.covers[m.image]; u != nil {
		u.seen = a.now
	}
	if m.requested || m.path == "" || a.coverJobs == nil {
		return
	}
	select {
	case a.coverJobs <- coverJob{m, m.path, a.thumbPx()}:
		m.requested = true
	default:
	}
}

// defaultCategory 是默认分类的 id；每个用户不同（管理员 0，其他人从 1 起），要看 default 标记。
func (a *app) defaultCategory() int {
	for _, c := range a.categories {
		if c.isDefault {
			return c.id
		}
	}
	return 0
}

// tab 是书库顶部的一个分类，name 带着作品数。
type tab struct {
	id   int
	name string
}

// shelfCache 是上次算出的书库列表和分类。界面每帧都要，书多了筛选排序要好几毫秒，
// 所以只在条件（shelf）或书库（libraryRev）变了才重算。改了作品的数据（如未读数）要加 libraryRev。
type shelfCache struct {
	shelf   shelf
	rev     int
	marks   int // 作品标记的 markState.rev，稍后再看的标签和格子跟着它
	visible []*manga
	tabs    []tab
}

// refreshShelf 在条件或书库变了时重算 visible 和 tabs。
func (a *app) refreshShelf() {
	if a.cache.rev == a.libraryRev && a.cache.marks == a.marks.rev && a.cache.shelf == a.shelf && a.cache.rev != 0 {
		return
	}
	def := a.defaultCategory()
	later, favorites := a.laterItems(), a.favoriteItems()
	var visible []*manga
	switch a.shelf.category {
	case laterCategory:
		times := a.markTimes(marks.Later)
		visible = a.shelf.applyBy(later, def, func(m *manga) int64 { return times[m.id] })
	case favoriteCategory:
		visible = a.shelf.apply(favorites, def)
	default:
		visible = a.shelf.apply(a.mangas, def)
	}
	if a.shelf.category != favoriteCategory {
		// 排序时特别关心置顶，同网页版默认的「特别关心排在最前」；不在书库的标记不算
		visible = favoritesFirst(visible, a.markTimes(marks.Favorite))
	}
	a.cache = shelfCache{shelf: a.shelf, rev: a.libraryRev, marks: a.marks.rev, visible: visible, tabs: a.tabs(def, len(favorites), len(later))}
	a.visible = a.cache.visible
}

// tabs 是书库顶部的分类：全部，再加有作品的分类，最后是特别关心（favorites 部）和稍后再看（later 部）。
// 只有默认分类、也没有特别关心和稍后再看时不显示分类。
func (a *app) tabs(def, favorites, later int) []tab {
	tabs := []tab{{allCategories, "全部 " + strconv.Itoa(len(a.mangas))}}
	onlyDefault := true
	for _, c := range a.categories {
		n := 0
		for _, m := range a.mangas {
			if m.inCategory(c.id, def) {
				n++
			}
		}
		if n == 0 {
			continue
		}
		name := c.name
		if c.isDefault {
			name = "默认"
		} else {
			onlyDefault = false
		}
		tabs = append(tabs, tab{c.id, name + " " + strconv.Itoa(n)})
	}
	showFavorite := favorites > 0 || a.shelf.category == favoriteCategory
	showLater := later > 0 || a.shelf.category == laterCategory
	if showFavorite || showLater {
		if onlyDefault {
			tabs = tabs[:1] // 只有默认分类时它和「全部」一样，不另列
		}
		if showFavorite {
			tabs = append(tabs, tab{favoriteCategory, "特别关心 " + strconv.Itoa(favorites)})
		}
		if showLater {
			tabs = append(tabs, tab{laterCategory, "稍后再看 " + strconv.Itoa(later)})
		}
		return tabs
	}
	if onlyDefault {
		return nil
	}
	return tabs
}

// 书库和图源的封面网格：每格至少多宽、横竖的空。
// 最小格宽跟着内容区变宽从 tileMinW 涨到 tileMaxW（tileCols）：定死一个数的话，
// 照顾了窄窗口（860 宽要排下 3 格）大屏上就一排十来格太密，照顾了大屏窄窗口又只剩两格。
const (
	tileMinW = 150
	tileMaxW = 200
	tileGapX = 24
	tileGapY = 32
	// 书库页的上边距和右边距；右上角的窗口按钮浮在标题行右边，不占位置
	shelfTop   = 34
	shelfRight = 32
	shelfPad   = barPad // 控件条的内边距，条高 barH 里剩下 ctrlH 给控件
)

// tileCols 是内容区宽 w 时一排几格：2048 宽的窗口 8 格，1280 宽 5 格，最窄的 860 宽 3 格。
func tileCols(w float32) int {
	least := min(max(tileMinW+(w-600)/30, tileMinW), tileMaxW)
	return max(1, int((w+tileGapX)/(least+tileGapX)))
}

// libraryView 整页是一个列表：第 0 行是标题和控件，之后每行一排封面，最后留出「最近在读」条的高度。
// 用 List 自己排格子而不用 GridView：要知道标题滚没滚出去，控件才能吸顶变成玻璃条。
func (a *app) libraryView(c *ui.Context) {
	t := c.Theme()
	if len(a.mangas) == 0 && len(a.laterItems()) == 0 {
		ui.Column(c).Grow(1).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(16).Children(func() {
			pageTitle(c, "书库", "")
			if a.busy {
				ui.Spinner(c)
			} else {
				ui.Text(c, "书库里还没有作品").TextColor(t.TextMuted)
			}
		})
		return
	}
	a.refreshShelf()
	box := ui.Box(c).Grow(1)
	// 一排几格按上一帧的宽度算
	if w := box.LayoutBounds().W - pageLeft - shelfRight; w > 0 {
		a.shelfCols = tileCols(w)
	}
	cols := max(a.shelfCols, 1)
	rows := (len(a.visible) + cols - 1) / cols
	var since time.Time
	if f := a.flight; f != nil && !f.toDetail {
		since = f.start
	}
	box.Children(func() {
		n := 1 + max(rows, 1) + 1
		ui.List(c, &a.shelfList, n, func(row int) {
			switch {
			case row == 0:
				ui.Column(c).Padding(shelfTop, shelfRight, 20, pageLeft).Gap(14).Children(func() {
					pageTitle(c, "书库", "")
					// 控件只在 libraryBar 里建一份，这里留位置，记下它在窗口里的高度
					a.shelfCtrlY = ui.Box(c).Height(ctrlH).Bounds().Y
				})
			case row == n-1:
				ui.Box(c).Height(100) // 让最后一排能滚到「最近在读」条上面
			case len(a.visible) == 0:
				empty := "没有符合条件的作品"
				switch {
				case a.shelf.category == laterCategory && len(a.laterItems()) == 0:
					empty = "还没有稍后再看的作品。在作品详情页的「更多」里加入，或右键封面加入。"
				case a.shelf.category == favoriteCategory && len(a.favoriteItems()) == 0:
					empty = "还没有特别关心的作品。在作品详情页点星标，或右键封面设置。"
				case a.shelf.category != laterCategory && len(a.mangas) == 0:
					empty = "书库里还没有作品"
				}
				ui.Text(c, empty).TextColor(t.TextMuted).Wrap().Padding(60, shelfRight, 0, pageLeft)
			default:
				ui.Row(c).Gap(tileGapX).Padding(0, shelfRight, tileGapY, pageLeft).AlignItems(ui.Start).Children(func() {
					for k := 0; k < cols; k++ {
						i := (row-1)*cols + k
						if i >= len(a.visible) {
							ui.Box(c).Grow(1).Basis(0) // 最后一排空着的位置，格子和上面一样宽
							continue
						}
						a.shelfTile(c, a.visible[i], since)
					}
				})
			}
		}).Fill()
	})
}

// libraryFloat 是书库底部浮着的玻璃条：平时是「最近在读」，多选时是操作栏。
// 属于导航层，和顶上的控件条一样画在飞着的封面之后（mainView），封面飞回底下一排时从它底下过。
// w 是窗口上一帧的宽度。
func (a *app) libraryFloat(c *ui.Context, w float32) {
	if len(a.mangas) == 0 && len(a.laterItems()) == 0 {
		return
	}
	if a.picking {
		a.shelfPickBar(c, w)
	} else {
		a.nowReading(c, w)
	}
}

// shelfStuck：标题和控件那一行滚出去了，控件改在吸顶的玻璃条里。
func (a *app) shelfStuck() bool { return barStuck(&a.shelfList, a.shelfCtrlY) }

// barStuck：整页列表的第 0 行滚出去了，或者给控件留的位置（上一帧在窗口里的高度 y）滚到离顶 edge，控件条该吸住了。
func barStuck(list *ui.ListState, y float32) bool {
	first, _ := list.Visible()
	return first > 0 || y-shelfPad <= edge
}

// shelfScrollTo 把第 i 部滚到看得见的地方。
func (a *app) shelfScrollTo(i int, align ui.Align) {
	a.shelfList.ScrollTo(1+i/max(a.shelfCols, 1), align)
}

func (a *app) shelfTile(c *ui.Context, m *manga, since time.Time) {
	t := c.Theme()
	img := a.cover(m)
	var from ui.Rect // 上一帧封面的位置，点开时从这里飞出去
	key := "tile" + strconv.Itoa(m.id)
	tile := ui.Column(c.Key(m.id)).Gap(8).Grow(1).Basis(0).MinWidth(0).Focusable()
	hover := tile.Hovered()
	menuOn := a.rowMenu(tile, key, m.title+" 的操作", func() []menuItem { return a.tileMenu(c, m) })
	picked := a.picking && a.picked[m.id]
	tile.Children(func() {
		cover := ui.Box(c).AspectRatio(3.0 / 4).Radius(coverR).Clip().Background(t.Surface).Children(func() {
			if img != nil {
				a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover).Label(m.title), m, hover || menuOn || tile.FocusWithin())
			}
			if a.picking {
				pickDot(c, picked, 8)
			} else if m.downloaded > 0 {
				// 浮在封面上，深浅色都用深底白字才看得清
				ui.Box(c).Absolute().Right(8).Top(8).Size(22, 22).Radius(11).Center().
					Background(ui.RGBA(0, 0, 0, 0.42)).TextColor(ui.Hex("#ffffff")).Label("有已下载的章节").Children(func() {
					ui.Icon(c, iconDownloaded).Size(12, 12)
				})
			}
		})
		switch {
		case a.picking && !picked:
			cover.Opacity(0.55) // 没选中的压暗，选中的一眼看得出
		case !a.picking && (hover || menuOn):
			cover.Transform(ui.Translation(0, -3)).Shadow(0, 10, 24, 0, ui.RGBA(0, 0, 0, 0.25))
		}
		if picked {
			cover.Border(2, t.Text)
		}
		from = cover.Bounds()
		a.flyingTo(m, false, "", cover)
		ui.Text(c, m.title).SingleLine().FontSize(fontBody).FontWeight(500)
		switch {
		case m.read == 0 && m.total > 0:
			ui.Text(c, "未开始 · 共 "+strconv.Itoa(m.total)+" 话").FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		case m.unread == 0 && m.total > 0:
			ui.Text(c, "已追平 · 共 "+strconv.Itoa(m.total)+" 话").FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		default:
			unreadLine(c, m.unread, "已读完")
		}
	})
	tile.OnClick(func() {
		if a.picking {
			a.picked[m.id] = !a.picked[m.id]
			return
		}
		if d := a.openDetail(m); d != nil {
			a.flight = &flight{m: m, from: from, toDetail: true}
		}
	})
	// 封面飞回来时，其他格子很快淡入，不和飞着的那张抢
	if !since.IsZero() && a.flight.m != m {
		rise(c, tile, since, 0, 0)
	}
}

// pickDot 是多选时封面右上角的圆点：没选是空心白圈，选了是实心带勾。书库封面和详情页章节共用。
func pickDot(c *ui.Context, on bool, inset float32) {
	d := ui.Box(c).Absolute().Right(inset).Top(inset).Size(22, 22).Radius(11).Center().Shadow(0, 1, 4, 0, ui.RGBA(0, 0, 0, 0.3))
	if on {
		d.Background(ui.Hex("#ffffff")).TextColor(ui.Hex("#111111")).Label("已选").Children(func() {
			ui.Icon(c, iconCheck).Size(13, 13)
		})
		return
	}
	d.Background(ui.RGBA(0, 0, 0, 0.25)).Border(1.5, ui.Hex("#ffffff")).Label("未选")
}

// nowReading 是书库底部浮着的「最近在读」玻璃条：最近读过的那部，点条打开详情，点按钮直接接着读。
// w 是窗口上一帧的宽度，条在侧栏右边的内容区里居中。
func (a *app) nowReading(c *ui.Context, w float32) {
	var m *manga
	for _, x := range a.mangas {
		if x.read > 0 && (m == nil || x.read > m.read) {
			m = x
		}
	}
	if m == nil || w <= 0 {
		return
	}
	t := c.Theme()
	const barW = 460
	left := sideRoom + max(0, (w-sideRoom-barW)/2)
	bar := ui.Row(c).Absolute().Left(left).Bottom(20).Width(barW).Height(60).Padding(0, 8, 0, 6).Gap(8).
		AlignItems(ui.Center).Radius(30).Label("最近在读")
	navGlass(bar).Children(func() {
		open := ui.ButtonBase(c).Label("打开 "+m.title+" 的详情").Grow(1).MinWidth(0).Height(48).Padding(0, 10, 0, 4).Gap(12).
			Radius(24).AlignItems(ui.Center)
		// 这条不用悬停就一直露着，NSFW 的封面和格子里一样模糊，指上去才看清
		show := open.Hovered() || open.Focused()
		open.Children(func() {
			ui.Box(c).Size(33, 44).Radius(6).Clip().Shrink(0).Background(t.Surface).Children(func() {
				if img := a.cover(m); img != nil {
					a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, show)
				}
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, m.title).FontSize(fontBody).FontWeight(600).SingleLine()
				unreadLine(c, m.unread, "已读完")
			})
		})
		if open.Hovered() {
			open.Background(rowHover)
		}
		open.OnClick(func() { a.openDetail(m) })
		accent, on := coverAccent(m, t)
		ui.ButtonBase(c).Label("继续阅读 "+m.title).Height(36).Padding(0, 16).Radius(18).Shrink(0).Background(accent).
			Children(func() { ui.Text(c, "继续阅读").FontSize(fontBody).FontWeight(600).TextColor(on) }).
			OnClick(func() {
				if d := a.openDetail(m); d != nil {
					d.resume = true
				}
			})
	})
}

// pageTitle 是各栏左上角的大标题，后面可跟一行灰字。
func pageTitle(c *ui.Context, title, note string) ui.Element {
	return ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
		ui.Text(c, title).FontSize(fontPage).Bold()
		if note != "" {
			ui.Text(c, note).FontSize(fontSmall).TextColor(c.Theme().TextMuted)
		}
	})
}

// unreadLine 是书名下面那行：有未读时一个圆点加「n 话未读」，没有时灰字 none。
// 未读数原来是封面角上的角标，和封面混在一起看不清，挪到这里。
func unreadLine(c *ui.Context, unread int, none string) {
	t := c.Theme()
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		if unread == 0 {
			ui.Text(c, none).FontSize(fontSmall).TextColor(t.TextMuted)
			return
		}
		ui.Box(c).Size(6, 6).Radius(3).Background(t.Text)
		ui.Text(c, strconv.Itoa(unread)+" 话未读").FontSize(fontSmall)
	})
}

var (
	iconDownloaded = lucide(`<path d="M12 4v12"/><path d="m7 11 5 5 5-5"/><path d="M5 20h14"/>`)
	iconSortDesc   = lucide(`<path d="m3 16 4 4 4-4"/><path d="M7 20V4"/><path d="M11 4h10"/><path d="M11 8h7"/><path d="M11 12h4"/>`)
	iconSortAsc    = lucide(`<path d="m3 8 4-4 4 4"/><path d="M7 4v16"/><path d="M11 12h4"/><path d="M11 16h7"/><path d="M11 20h10"/>`)
	iconFilter     = lucide(`<path d="M3 6h18"/><path d="M7 12h10"/><path d="M10 18h4"/>`)
)

func (a *app) libraryBar(c *ui.Context) {
	if len(a.mangas) == 0 && len(a.laterItems()) == 0 || a.shelfCtrlY == 0 {
		return
	}
	stickyBar(c, a.shelfStuck(), a.shelfCtrlY, barGroupW(searchMinW, sortMinW, ctrlH, ctrlH, ctrlH), func(float32) { a.libraryTabs(c) }, func() { a.libraryTools(c) })
}

// stickyBar 是书库、更新页标题下面那行控件：平时盖在列表第 0 行留的位置 y 上（按上一帧的位置跟着滚），
// 吸住后贴到顶上、和窗口按钮同一高度，右边让出窗口按钮的位置。
// 吸住后左右两组各是一颗玻璃胶囊，中间空着露出内容：大屏上整条通栏的玻璃又细又长，不好看。
// 吸住前后是同一棵元素树，只换材质和位置，在玻璃里打字、筛到列表回顶也不丢焦点。
// 画在拖动条上面才点得到，所以胶囊自己的空白处能拖窗口，中间的空隙透给下面的拖动条。
//
// rightMin 是右边那组里的控件都缩到底时这组的宽（barGroupW 算），0 是这组不缩。
func stickyBar(c *ui.Context, stuck bool, y, rightMin float32, left func(k float32), right func()) {
	bar := ui.Row(c).Absolute().Left(pageLeft - shelfPad).Height(barH).Gap(stickyGap).PassThrough()
	// 过渡跟着滚动走而不是按时间，往回滚原路退回去：
	// 右边那组先从页面右边距让到窗口按钮旁（slide），赶在控件行升进窗口按钮那一带之前让完，不压着它；
	// 之后玻璃淡入（k），吸住时正好显全。
	slide, k := stickyProgress(c, stuck, y)
	bar.Right(lerp(shelfRight-shelfPad, capsRoom, slide))
	if stuck {
		bar.Top(edge)
	} else {
		bar.Top(y - shelfPad)
	}
	group := func(key string, kids func()) ui.Element {
		// 玻璃的 1 像素边算在尺寸里，没吸住时也留着这道透明边，吸住那一下控件不跳
		g := ui.Row(c.Key(key)).Height(barH).Padding(shelfPad-1).Gap(8).AlignItems(ui.Center).
			Radius(capsR).Border(1, ui.Transparent)
		if stuck {
			g.DragWindow()
		}
		if k > 0 {
			// 淡的是玻璃自己（材质里），控件不跟着变淡
			g.Material(liquid{gone: 1 - k})
		}
		return g.Children(kids)
	}
	bar.Children(func() {
		// 窗口窄了右边那组先让（权重大得多），让到里面的控件都缩到底为止；再窄就裁左边这组。
		// 行默认不比内容窄，要给了最小宽度并裁掉左右，里面控件的缩小才触发。
		// 只裁左右，玻璃按钮悬停、按下时微微胀大的那点上下要留着。
		group("left", func() { left(k) }).Shrink(1).MinWidth(0).ClipX()
		ui.Box(c).Grow(1).PassThrough()
		if r := group("right", right); rightMin > 0 {
			r.Shrink(1000).MinWidth(rightMin).ClipX()
		} else {
			r.Shrink(0)
		}
	})
}

// 吸顶过渡按控件行离吸住还差多远（d）分两段。各页控件行停在页首时 d 都是 72（TestStickyBarRestsClear 守着），
// 两段都得在这以内，停着的时候才没有残留。
const (
	stickySlideFrom = 68   // 右边那组从这里开始往左让
	stickySlideTo   = barH // 让完：再往上控件行就进了窗口按钮那一带
	stickyGlassFrom = 40   // 玻璃从这里开始淡入，到 0（吸住）显全
)

// stickyProgress 是控件行吸住的程度，各 0 到 1：slide 是右边那组让出窗口按钮让了多少，glass 是玻璃显了多少。
// y 是给控件留的位置上一帧在窗口里的高度；系统要求减少动画时不做中间那段。
func stickyProgress(c *ui.Context, stuck bool, y float32) (slide, glass float32) {
	if stuck {
		return 1, 1
	}
	if c.Preferences().ReduceMotion {
		return 0, 0
	}
	// 两头缓一点，开始和到位都不突然
	smooth := func(k float32) float32 { k = clamp01(k); return k * k * (3 - 2*k) }
	d := y - shelfPad - edge
	return smooth((stickySlideFrom - d) / (stickySlideFrom - stickySlideTo)), smooth(1 - d/stickyGlassFrom)
}

// stickyGap 是吸顶的两颗胶囊挤到一起时中间至少留的空。
const stickyGap = 8

// barGroupW 是控件行里一组控件的宽：各控件的宽加间距，再加两头的内边距。
func barGroupW(widths ...float32) float32 {
	w := float32(2*shelfPad + 8*(len(widths)-1))
	for _, x := range widths {
		w += x
	}
	return w
}

// 窄窗口里控件行放不下时按这个顺序让：先是搜索框缩到 searchMinW，再是排序按钮只剩图标，
// 最后才轮到左边那组的作品数。权重越大缩得越快（缩的量还要乘各自的宽度）。
const (
	searchW    = 180
	searchMinW = 98
	sortMinW   = 45 // 内边距 12×2、图标 15、间距 6，字被缩没之后的宽度
)

// libraryTabs 是书库标题下面那行的左半：分类和作品数。
func (a *app) libraryTabs(c *ui.Context) {
	t := c.Theme()
	if tabs := a.cache.tabs; tabs != nil {
		i := max(0, slices.IndexFunc(tabs, func(t tab) bool { return t.id == a.shelf.category }))
		names := make([]string, len(tabs))
		for k, t := range tabs {
			names[k] = t.name
		}
		if capsuleTabs(c.Key("category"), &i, names...).Label("分类").Shrink(0).Changed() {
			a.shelf.category = tabs[i].id
			a.shelfList.ScrollTo(0, ui.Start)
			switch a.shelf.category {
			case laterCategory:
				a.loadMarks(marks.Later) // 网页版那边加的，切过来时取到
			case favoriteCategory:
				a.loadMarks(marks.Favorite)
			}
		}
	}
	count := strconv.Itoa(len(a.visible)) + " 部"
	if a.shelf.query != "" {
		count = "找到 " + count
	}
	// 省略号换成空格，缩没时不留一个孤零零的「…」。右边的空是玻璃胶囊里字离圆角的距离。
	ui.Text(c, count).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().Margin(0, 10, 0, 4).MinWidth(0).Ellipsis(" ").Shrink(1000)
}

// libraryTools 是右半：搜索、排序、筛选、多选、检查更新。
func (a *app) libraryTools(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Width(searchW).MinWidth(searchMinW).Shrink(100).Height(ctrlH).Padding(0, 4, 0, 12).Gap(6).Radius(ctrlR).AlignItems(ui.Center).Background(fillColor(t)).Children(func() {
		ui.Icon(c, iconSearch).Size(14, 14).Opacity(0.6)
		// 去掉输入框自己的底和边，用外面这层胶囊
		ui.TextInput(c.Key("search"), &a.shelf.query).Label("搜索").Placeholder("在书库里找").
			Grow(1).MinWidth(0).Padding(0).Background(ui.Transparent).Border(0, ui.Transparent).FontSize(fontBody)
	})
	ls := librarySorts[sortIndex(a.shelf.sort)]
	icon := iconSortAsc
	if a.shelf.desc {
		icon = iconSortDesc
	}
	// 按钮默认不缩，这里要它在搜索框缩到底之后才缩，所以权重取很小（不能是 0）。
	sort := ui.ButtonBase(c).Label("排序").Height(ctrlH).MinWidth(sortMinW).Shrink(0.01).Padding(0, 12).Gap(6).Radius(ctrlR)
	if a.menus["sort"] == nil {
		sort.Tooltip("排序：" + ls.label)
	}
	face := func() {
		ui.Icon(c, icon).Size(15, 15).Shrink(0)
		// 字不换行不省略，外面一层裁左右：按钮比字宽哪怕只窄一丁点，省略号也会把整个字截掉；这样只是看不见那一丁点
		ui.Row(c).MinWidth(0).ClipX().Children(func() {
			ui.Text(c, ls.label).FontSize(fontBody).NoWrap()
		})
	}
	glassButton(sort, t, false).Children(face)
	var items []menuChoice
	for _, s := range librarySorts {
		items = append(items, menuChoice{label: s.label, on: s.key == ls.key, do: func() {
			a.shelf.sort, a.shelf.desc = s.key, s.desc
			a.saveSort()
		}})
	}
	for _, dir := range []struct {
		label string
		desc  bool
	}{{"升序", false}, {"降序", true}} {
		items = append(items, menuChoice{label: dir.label, on: a.shelf.desc == dir.desc, gap: !dir.desc, do: func() {
			a.shelf.desc = dir.desc
			a.saveSort()
		}})
	}
	// 水滴里画按钮的那一份，宽度照按钮，缩没了字的窄按钮里也只剩图标
	glyph := func() {
		ui.Row(c).Width(sort.Bounds().W).Padding(0, 12).Gap(6).AlignItems(ui.Center).Children(face)
	}
	a.choiceMenu(c, "sort", sort, ui.AnchorTopEnd, "排序方式", popSource{glass: true, glyph: glyph}, items)
	a.filterButton(c)
	multi := glassButton(iconPill(c, "多选", iconMulti).Size(ctrlH, ctrlH).Shrink(0).Checked(a.picking), t, a.picking)
	if multi.Clicked() {
		a.togglePicking()
	}
	check := iconPill(c, "检查更新", iconRefresh).Size(ctrlH, ctrlH).Shrink(0)
	if a.job != nil && a.job.running {
		check.Disabled(true).Tooltip("正在检查更新")
	}
	if check.Clicked() {
		a.checkUpdates()
		c.Toast("开始检查更新，结果在「更新」里看")
	}

}

// saveSort 记住排序，下次打开还是这样排；分类和筛选不记。
func (a *app) saveSort() {
	a.cfg.LibrarySort = formatSort(a.shelf.sort, a.shelf.desc)
	a.saveConfig()
}
