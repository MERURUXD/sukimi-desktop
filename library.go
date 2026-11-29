package main

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/coverdisk"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// manga 的时间戳单位为秒，0 表示无。
type manga struct {
	id                  int
	title, author, path string
	search              string
	categories          []int // 不含搁置分类
	shelved             bool
	genre               []string
	filterTags          []string
	unread, downloaded  int
	added, read         int64
	updated             int64 // 最新一话抓到或发布时间，取较晚者
	fetched             int64 // 最新一话抓取时间；特别关心的离开提示只看此字段
	total               int
	status              api.MangaStatus
	source, sourceName  string
	// readName/readHides/everRead 供首页「好久没看」「还没开始读」区分未开始与被隐藏/仅标已读作品
	readName  string
	readHides []hideMark
	everRead  bool

	image     *ui.Bitmap
	requested bool
	// coverFailed 表示这次会话取不到封面（服务端报错或图解不开），占位不再显示载入动画。
	coverFailed bool
	// coverDisk 只对书库作品为真：封面按 coverStamp（服务端的 thumbnailUrlLastFetched）存到本机。
	// imageStamp 是 image 实际取自的版本：书库重载会把新的 coverStamp 盖到同一对象上，不能拿它判断手里的图新不新
	coverDisk              bool
	coverStamp, imageStamp string
	// tinted 为 false 表示未取到主色
	hue, sat float32
	tinted   bool
	palette  flowPalette
}

type category struct {
	id        int
	name      string
	isDefault bool
}

type shelf struct {
	category int
	query    string
	sort     string
	desc     bool
	filter   shelfFilter
}

const allCategories = -1

type librarySort struct {
	key  string
	desc bool
	of   func(m *manga) int64 // nil 表示按书名
}

// 没有数据（值为 0）的作品不论正序倒序都排在最后，和网页版一样。
var librarySorts = []librarySort{
	{"updated", true, func(m *manga) int64 { return m.updated }},
	{"read", true, func(m *manga) int64 { return m.read }},
	{"added", true, func(m *manga) int64 { return m.added }},
	{"title", false, nil},
	{"unread", true, func(m *manga) int64 { return int64(m.unread) }},
}

func librarySortLabel(m locales.Messages, key string) string {
	switch key {
	case "read":
		return m.LibrarySortRead()
	case "added":
		return m.LibrarySortAdded()
	case "title":
		return m.LibrarySortTitle()
	case "unread":
		return m.LibrarySortUnread()
	default:
		return m.LibrarySortUpdated()
	}
}

func sortIndex(key string) int {
	return max(0, slices.IndexFunc(librarySorts, func(s librarySort) bool { return s.key == key }))
}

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

// 没分类的作品归在默认分类，和网页版一样。
func (m *manga) inCategory(id, defaultID int) bool {
	if id == allCategories {
		return true
	}
	if id == defaultID && len(m.categories) == 0 {
		return true
	}
	return slices.Contains(m.categories, id)
}

func (s shelf) apply(all []*manga, defaultID int) []*manga { return s.applyBy(all, defaultID, nil) }

// matcher 判断作品是否通过分类、搜索词与筛选（NSFW 三态除外）；稍后再看/特别关心由调用方预筛选，此处跳过分类过滤。
func (s shelf) matcher(defaultID int) func(*manga) bool {
	q := strings.ToLower(strings.TrimSpace(s.query))
	category := s.category
	if category == laterCategory || category == favoriteCategory {
		category = allCategories
	}
	return func(m *manga) bool {
		return m.inCategory(category, defaultID) && (q == "" || strings.Contains(m.search, q)) && s.filter.pass(m)
	}
}

// shelfPool 是当前标签页的候选作品：稍后再看与特别关心各取自己的名单（稍后再看含书库外作品）。
func (a *app) shelfPool() []*manga {
	switch a.shelf.category {
	case laterCategory:
		return a.laterItems()
	case favoriteCategory:
		return a.favoriteItems()
	}
	return a.mangas
}

// added 非空时覆盖「加入时间」排序键。
func (s shelf) applyBy(all []*manga, defaultID int, added func(*manga) int64) []*manga {
	match := s.matcher(defaultID)
	var out []*manga
	for _, m := range all {
		if match(m) {
			out = append(out, m)
		}
	}
	value := librarySorts[sortIndex(s.sort)].of
	if s.sort == "added" && added != nil {
		value = added
	}
	slices.SortStableFunc(out, func(a, b *manga) int {
		if value != nil {
			va, vb := value(a), value(b)
			if (va == 0) != (vb == 0) {
				return cmp.Compare(vb, va)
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

// 汉字按 Unicode 码点排（不按拼音）；零堆分配以适应排序热路径。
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

func seconds(s string, ms bool) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	if ms {
		n /= 1000
	}
	return n
}

func (a *app) loadLibrary() {
	if a.libraryWriting {
		// 写完补跑，否则这次重载（含回到窗口后的 checkAway）就此丢掉
		a.libraryPending = true
		return
	}
	a.libraryQuery++
	query := a.libraryQuery
	downloadRevision := a.downloadSnapshot()
	progressRevision := a.progressSnapshot()
	s, ctx := a.session, a.sessionCtx
	m := a.messages()
	a.busy = true
	a.later(func() func() {
		r, err := api.Library(ctx, s)
		if err == nil && (r == nil || r.Categories.Nodes == nil || r.Mangas.Nodes == nil) {
			err = fmt.Errorf("%s", m.LibraryLibraryLoadIncomplete())
		}
		if err != nil {
			return func() {
				if query == a.libraryQuery {
					a.busy, a.libraryErr = false, m.LibraryLibraryLoadFailed(errorDetail(m, err))
					a.flushNotices()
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
			wasStale := a.libraryStale
			a.busy, a.libraryLoaded, a.libraryErr = false, true, ""
			a.acceptLibrarySnapshot(mangas, cats, downloadRevision, progressRevision)
			a.saveLibrarySnap(r)
			a.trimDetailSnaps()
			a.startCoverWorkers()
			a.loadLibraryMarks(wasStale)
			if wasStale && a.marksReady(marks.Later) {
				// 快照期间同步的稍后再看挂的是快照里的作品对象，已移出书库的不会被上面就地换新：
				// 整份重新同步，按最新数据挂上对象并判断自动移出（快照期间 sweepLater 不动）
				a.syncLater(true)
			}
			// 标记没变时 marksChanged 不触发，离开期间的更新要在这里比较
			a.checkAway()
			a.flushNotices()
		}
	})
}

// acceptLibrarySnapshot 保留同一作品的对象身份，封面下载回调和详情、阅读器都继续引用当前数据。
// 收的是服务端刚给的整份书库，本机快照（showLibrarySnap）用完它再标回 stale。
func (a *app) acceptLibrarySnapshot(mangas []*manga, cats []category, downloadRevision, progressRevision uint64) {
	a.libraryStale = false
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
	// 稍后再看、阅读统计按 id 查到的作品也走这里，其中不在书库的不落盘
	m.coverDisk, m.coverStamp = n.User.InLibrary, deref(n.ThumbnailUrlLastFetched)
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
// 书库作品的封面版本号变了，说明服务端刷新过元数据、封面可能换了：先显示旧的，同时重新取，取到再换上。
// 浏览、历史里来的那份没有版本号，是本次会话现取的，不用重取。
func keepCovers(old, fresh []*manga) {
	byID := make(map[int]*manga, len(old))
	for _, m := range old {
		if m.image != nil {
			byID[m.id] = m
		}
	}
	for _, m := range fresh {
		if o := byID[m.id]; o != nil && o.path == m.path {
			m.image, m.imageStamp = o.image, o.imageStamp
			m.requested = !m.coverDisk || o.imageStamp == m.coverStamp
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
	src  coverSrc
	maxW int
}

// coverSrc 是一张封面从哪取：书库作品（disk）先读本机缓存，按 stamp 判断新旧。
type coverSrc struct {
	path, stamp string
	disk        bool
}

func (m *manga) coverSrc() coverSrc { return coverSrc{m.path, m.coverStamp, m.coverDisk} }

func (a *app) coverCache() *coverdisk.Cache { return coverdisk.Open(a.cacheRoot, a.server) }

// 本机封面缓存的总量上限（所有服务端合计），每次连上服务端时在后台清一次。
const coverDiskLimit = 512 << 20

type decodedCover struct {
	bmp      *ui.Bitmap
	size     int
	hue, sat float32
	tinted   bool
	palette  flowPalette
}

// 会话内复用已有 worker，换会话时由 resetSession 通过 ctx 取消停止。
func (a *app) startCoverWorkers() {
	if a.coverJobs != nil {
		return
	}
	s, ctx, gen, disk := a.session, a.sessionCtx, a.gen, a.coverCache()
	if root := a.cacheRoot; root != "" {
		go coverdisk.Trim(root, coverDiskLimit)
	}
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
				c, err := readCover(ctx, s, disk, j.src, func(data []byte) (decodedCover, error) {
					bmp, size, hue, sat, tinted, pal, err := makeCover(data, j.maxW)
					return decodedCover{bmp, size, hue, sat, tinted, pal}, err
				})
				if err != nil && ctx.Err() != nil {
					continue
				}
				a.post(func() {
					if gen != a.gen || j.m.path != j.src.path || j.m.coverStamp != j.src.stamp {
						return
					}
					if err != nil {
						j.m.coverFailed = true
						return
					}
					j.m.coverFailed = false
					j.m.hue, j.m.sat, j.m.tinted = c.hue, c.sat, c.tinted
					j.m.palette, j.m.imageStamp = c.palette, j.src.stamp
					a.replaceCover(j.m, c.bmp, c.size)
				})
			}
		}()
	}
}

// readCover 取封面原图交给 use。书库作品先读本机，本机那份 use 不了（解不开）就删掉改从服务端取；
// 从服务端取到且 use 成功才存到本机。磁盘出错不影响从服务端取。
func readCover[T any](ctx context.Context, s *api.Session, disk *coverdisk.Cache, src coverSrc, use func([]byte) (T, error)) (T, error) {
	if src.disk {
		if data, ok := disk.Get(src.path, src.stamp); ok {
			if v, err := use(data); err == nil {
				return v, nil
			}
			disk.Drop(src.path)
		}
	}
	data, err := s.Fetch(ctx, src.path)
	if err != nil {
		var zero T
		return zero, err
	}
	v, err := use(data)
	if err == nil && src.disk {
		if err := disk.Put(src.path, src.stamp, data); err != nil {
			log.Printf("封面存不到本机：%v", err)
		}
	}
	return v, err
}

func (a *app) wantCover(m *manga) {
	if u := a.covers[m.image]; u != nil {
		u.seen = a.now
	}
	if m.requested || m.path == "" || a.coverJobs == nil {
		return
	}
	select {
	case a.coverJobs <- coverJob{m: m, src: m.coverSrc(), maxW: a.thumbPx()}:
		m.requested = true
	default:
	}
}

// 默认分类 ID 因用户权限而异（管理员 0，其他用户从 1 起），需以 default 标记识别。
func (a *app) defaultCategory() int {
	for _, c := range a.categories {
		if c.isDefault {
			return c.id
		}
	}
	return 0
}

type tab struct {
	id    int
	name  string
	count int
	kind  tabKind
}

type tabKind uint8

const (
	tabCategory tabKind = iota
	tabAll
	tabFavorite
	tabLater
)

func (t tab) label(m locales.Messages) string {
	switch t.kind {
	case tabAll:
		return m.LibraryAllTab(t.count)
	case tabFavorite:
		return m.LibraryFavoriteTab(t.count)
	case tabLater:
		return m.LibraryLaterTab(t.count)
	case tabCategory:
		name := t.name
		if name == "" {
			name = m.LibraryDefaultCategory()
		}
		return m.LibraryCategoryTab(t.count, name)
	default:
		return t.name
	}
}

// 缓存每帧复用的筛选排序结果；修改作品数据后必须递增 libraryRev 触发重算。
type shelfCache struct {
	shelf   shelf
	rev     int
	marks   int
	visible []*manga
	tabs    []tab
}

func (a *app) refreshShelf() {
	if a.cache.rev == a.libraryRev && a.cache.marks == a.marks.rev && a.cache.shelf == a.shelf && a.cache.rev != 0 {
		return
	}
	def := a.defaultCategory()
	later, favorites := a.laterItems(), a.favoriteItems()
	var added func(*manga) int64
	if a.shelf.category == laterCategory {
		times := a.markTimes(marks.Later)
		added = func(m *manga) int64 { return times[m.id] }
	}
	visible := a.shelf.applyBy(a.shelfPool(), def, added)
	if f := a.shelf.filter; f.nsfw != 0 {
		visible = slices.DeleteFunc(visible, func(m *manga) bool { return !f.passNSFW(a.isNSFW(m)) })
	}
	if a.shelf.category != favoriteCategory && a.cfg.favoriteFirst() {
		// 仅书库内作品生效
		visible = favoritesFirst(visible, a.markTimes(marks.Favorite))
	}
	a.cache = shelfCache{shelf: a.shelf, rev: a.libraryRev, marks: a.marks.rev, visible: visible, tabs: a.tabs(def, len(favorites), len(later))}
	a.visible = a.cache.visible
}

func (a *app) tabs(def, favorites, later int) []tab {
	tabs := []tab{{id: allCategories, count: len(a.mangas), kind: tabAll}}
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
			name = ""
		} else {
			onlyDefault = false
		}
		tabs = append(tabs, tab{id: c.id, name: name, count: n, kind: tabCategory})
	}
	showFavorite := favorites > 0 || a.shelf.category == favoriteCategory
	showLater := later > 0 || a.shelf.category == laterCategory
	if showFavorite || showLater {
		if onlyDefault {
			tabs = tabs[:1] // 只有默认分类时它和「全部」一样，不另列
		}
		if showFavorite {
			tabs = append(tabs, tab{id: favoriteCategory, count: favorites, kind: tabFavorite})
		}
		if showLater {
			tabs = append(tabs, tab{id: laterCategory, count: later, kind: tabLater})
		}
		return tabs
	}
	if onlyDefault {
		return nil
	}
	return tabs
}

// 最小格宽随内容区宽度线性插值，兼顾窄窗口与宽屏密度。
const (
	tileMinW   = 150
	tileMaxW   = 200
	tileGapX   = 24
	tileGapY   = 32
	shelfTop   = 34
	shelfRight = 32
	shelfPad   = barPad
)

func tileCols(w float32) int {
	least := min(max(tileMinW+(w-600)/30, tileMinW), tileMaxW)
	return max(1, int((w+tileGapX)/(least+tileGapX)))
}

// 用 List 自排网格而非 GridView，以便追踪第 0 行滚出状态来驱动吸顶控件条。
func (a *app) libraryView(c *ui.Context) {
	t := c.Theme()
	m := locales.In(c.Locale())
	if len(a.mangas) == 0 && len(a.laterItems()) == 0 {
		ui.Column(c).Grow(1).Padding(shelfTop, shelfRight, 0, pageLeft).Gap(16).Children(func() {
			pageTitle(c, m.LibraryTitle(), "")
			switch {
			case a.busy:
				ui.Spinner(c)
			case a.libraryErr != "":
				failBlock(c, a.libraryErr, a.loadLibrary)
			default:
				emptyBlock(c, m.LibraryEmpty(), "")
			}
		})
		return
	}
	a.refreshShelf()
	box := ui.Box(c).Grow(1)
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
		count := m.LibraryResultCount(len(a.visible))
		if a.shelf.query != "" {
			count = m.LibrarySearchResultsCount(len(a.visible))
		}
		ui.List(c, &a.shelfList, n, func(row int) {
			switch {
			case row == 0:
				ui.Column(c).Padding(shelfTop, shelfRight, 20, pageLeft).Gap(14).Children(func() {
					pageTitle(c, m.LibraryTitle(), count)
					if a.libraryErr != "" && !a.busy {
						pageProblem(c, a.libraryErr, a.loadLibrary)
					}
					ctrl := ui.Row(c.Key("shelf-ctrl")).Height(ctrlH).Gap(stickyGap).AlignItems(ui.Center)
					if b := ctrl.Bounds(); b.H > 0 {
						a.shelfCtrlY = b.Y
						a.shelfCtrlSeen = true
					}
					stuck := a.shelfStuck()
					if stuck {
						ctrl.Opacity(0).IgnoreInput(true)
						return
					}
					if a.shelfCtrlSeen && !c.Preferences().ReduceMotion {
						if fade := clamp01((a.shelfCtrlY - edge) / 26); fade < 1 {
							ctrl.Opacity(fade)
						}
					}
					ctrl.Children(func() {
						ui.Row(c.Key("left")).MinWidth(0).Shrink(1).AlignItems(ui.Center).ClipInset(-barH, 0, -barH, 0, 0).Children(func() {
							a.libraryTabs(c)
						})
						ui.Box(c).Grow(1)
						ui.Row(c.Key("right")).MinWidth(inFlowToolsMinW).Shrink(1000).Gap(8).AlignItems(ui.Center).ClipInset(-barH, -1, -barH, -1, 0).Children(func() {
							a.libraryTools(c)
						})
					})
				})
			case row == n-1:
				ui.Box(c).Height(100) // 为底部「最近在读」浮条留出滚动余量
			case len(a.visible) == 0:
				empty := m.LibraryNoMatch()
				switch {
				case a.shelf.category == laterCategory && len(a.laterItems()) == 0:
					empty = m.LibraryNoReadLater()
				case a.shelf.category == favoriteCategory && len(a.favoriteItems()) == 0:
					empty = m.LibraryNoFavorites()
				case a.shelf.category != laterCategory && len(a.mangas) == 0:
					empty = m.LibraryNoLibrary()
				}
				ui.Text(c, empty).TextColor(t.TextMuted).Wrap().Padding(60, shelfRight, 0, pageLeft)
			default:
				ui.Row(c).Gap(tileGapX).Padding(0, shelfRight, tileGapY, pageLeft).AlignItems(ui.Start).Children(func() {
					for k := 0; k < cols; k++ {
						i := (row-1)*cols + k
						if i >= len(a.visible) {
							ui.Box(c).Grow(1).Basis(0)
							continue
						}
						a.shelfTile(c, a.visible[i], since)
					}
				})
			}
		}).Fill()
		topEdgeScrim(c, "shelf-scrim", a.shelfStuck())
	})
}

// 在 mainView 中绘制于飞行封面之后，使封面飞回底排时从浮条下方穿过。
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

func (a *app) shelfScrollTop() {
	a.shelfList.ScrollTo(0, ui.Start)
	a.shelfCtrlY = 0
	a.shelfCtrlSeen = false
}

func (a *app) shelfStuck() bool {
	first, _ := a.shelfList.Visible()
	return first > 0 || (a.shelfCtrlSeen && a.shelfCtrlY <= edge)
}

func barStuck(list *ui.ListState, y float32) bool {
	first, _ := list.Visible()
	return first > 0 || y-shelfPad <= edge
}

func (a *app) shelfScrollTo(i int, align ui.Align) {
	a.shelfList.ScrollTo(1+i/max(a.shelfCols, 1), align)
}

func (a *app) shelfTile(c *ui.Context, m *manga, since time.Time) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	var from ui.Rect
	var sh coverShadow
	key := "tile" + strconv.Itoa(m.id)
	tile := ui.Column(c.Key(m.id)).Gap(8).Grow(1).Basis(0).MinWidth(0).Focusable()
	hover := tile.Hovered()
	menuOn := a.rowMenu(tile, key, msgs.LibraryItemActions(m.title), func() []menuItem { return a.tileMenu(c, m) })
	picked := a.picking && a.picked[m.id]
	tile.Children(func() {
		cover := ui.Box(c).AspectRatio(3.0 / 4).Radius(coverR).Clip().Background(t.Surface)
		cover.Children(func() {
			a.coverArt(c, cover, m, hover || menuOn || tile.FocusWithin()).Label(m.title)
			if a.picking {
				pickDot(c, picked, 8)
			} else {
				// 照网页版：右上角一列，特别关心的星在上，已下载在下；画在模糊层之上
				favorite := a.isFavorite(m.id) && a.inLibrary(m)
				if favorite || m.downloaded > 0 {
					ui.Column(c).Absolute().Right(8).Top(8).Gap(4).Children(func() {
						if favorite {
							coverBadge(c, msgs.LibraryFavoriteBadge(), iconStarFill)
						}
						if m.downloaded > 0 {
							coverBadge(c, msgs.LibraryDownloadedBadge(), iconDownloaded)
						}
					})
				}
			}
		})
		sh = liftCover(cover, !a.picking && (hover || menuOn))
		if a.picking && !picked {
			cover.Opacity(0.55)
		}
		if picked {
			cover.Border(2, t.Text)
		}
		from = cover.Bounds()
		a.flyingTo(m, false, "", cover, sh)
		ui.Text(c, m.title).SingleLine().FontSize(fontBody).FontWeight(500)
		switch {
		case m.read == 0 && m.total > 0:
			ui.Text(c, msgs.LibraryNotStarted(m.total)).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		case m.unread == 0 && m.total > 0:
			ui.Text(c, msgs.LibraryCaughtUp(m.total)).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		default:
			unreadLine(c, m.unread)
		}
	})
	tile.OnClick(func() {
		if a.picking {
			a.picked[m.id] = !a.picked[m.id]
			return
		}
		if d := a.openDetail(m); d != nil {
			a.flight = &flight{m: m, from: from, toDetail: true, cellShadow: sh}
		}
	})
	// 封面飞回时其余格子淡入，避免视觉干扰
	if !since.IsZero() && a.flight.m != m {
		rise(c, tile, since, 0, 0)
	}
}

func coverBadge(c *ui.Context, label string, icon *ui.SVG) {
	ui.Box(c).Size(22, 22).Radius(11).Center().Background(ui.RGBA(0, 0, 0, 0.42)).TextColor(ui.Hex("#ffffff")).Label(label).
		Children(func() { ui.Icon(c, icon).Size(12, 12) })
}

func pickDot(c *ui.Context, on bool, inset float32) {
	m := locales.In(c.Locale())
	d := ui.Box(c).Absolute().Right(inset).Top(inset).Size(22, 22).Radius(11).Center().Shadow(0, 1, 4, 0, ui.RGBA(0, 0, 0, 0.3))
	if on {
		d.Background(ui.Hex("#ffffff")).TextColor(ui.Hex("#111111")).Label(m.LibrarySelected()).Children(func() {
			ui.Icon(c, iconCheck).Size(13, 13)
		})
		return
	}
	d.Background(ui.RGBA(0, 0, 0, 0.25)).Border(1.5, ui.Hex("#ffffff")).Label(m.LibraryNotSelected())
}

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
	messages := locales.In(c.Locale())
	const barW = 460
	left := sideRoom + max(0, (w-sideRoom-barW)/2)
	a.raiseFloor(20 + 60)
	bar := ui.Row(c).Absolute().Left(left).Bottom(20).Width(barW).Height(60).Padding(0, 8, 0, 6).Gap(8).
		AlignItems(ui.Center).Radius(30).Label(messages.LibraryRecentlyReading())
	navGlass(bar).Children(func() {
		open := ui.ButtonBase(c).Label(messages.LibraryOpenMangaDetails(m.title)).Grow(1).MinWidth(0).Height(48).Padding(0, 10, 0, 4).Gap(12).
			Radius(24).AlignItems(ui.Center)
		show := open.Hovered() || open.Focused()
		open.Children(func() {
			thumb := ui.Box(c).Size(33, 44).Radius(miniR).Clip().Shrink(0).Background(t.Surface)
			thumb.Children(func() { a.coverArt(c, thumb, m, show) })
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, m.title).FontSize(fontBody).FontWeight(600).SingleLine()
				unreadLine(c, m.unread)
			})
		})
		if open.Hovered() {
			open.Background(rowHover)
		}
		open.OnClick(func() { a.openDetail(m) })
		accent, on := coverAccent(m, t)
		ui.ButtonBase(c).Label(messages.LibraryContinueReadingManga(m.title)).Height(36).Padding(0, 16).Radius(18).Shrink(0).Background(accent).
			Children(func() { ui.Text(c, messages.LibraryContinueReading()).FontSize(fontBody).FontWeight(600).TextColor(on) }).
			OnClick(func() {
				if d := a.openDetail(m); d != nil {
					d.resume = true
				}
			})
	})
}

func pageTitle(c *ui.Context, title, note string) ui.Element {
	return ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
		ui.Text(c, title).FontSize(fontPage).Bold()
		if note != "" {
			ui.Text(c, note).FontSize(fontSmall).TextColor(c.Theme().TextMuted)
		}
	})
}

func unreadLine(c *ui.Context, unread int) {
	t := c.Theme()
	m := locales.In(c.Locale())
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		if unread == 0 {
			ui.Text(c, m.LibraryFinished()).FontSize(fontSmall).TextColor(t.TextMuted)
			return
		}
		ui.Box(c).Size(6, 6).Radius(3).Background(t.Text)
		ui.Text(c, m.LibraryUnreadChapters(unread)).FontSize(fontSmall)
	})
}

var (
	iconDownloaded = lucide(`<path d="M12 4v12"/><path d="m7 11 5 5 5-5"/><path d="M5 20h14"/>`)
	iconSortDesc   = lucide(`<path d="m3 16 4 4 4-4"/><path d="M7 20V4"/><path d="M11 4h10"/><path d="M11 8h7"/><path d="M11 12h4"/>`)
	iconSortAsc    = lucide(`<path d="m3 8 4-4 4 4"/><path d="M7 4v16"/><path d="M11 12h4"/><path d="M11 16h7"/><path d="M11 20h10"/>`)
	iconFilter     = lucide(`<path d="M3 6h18"/><path d="M7 12h10"/><path d="M10 18h4"/>`)
	iconArrowUp    = lucide(`<path d="m5 12 7-7 7 7"/><path d="M12 19V5"/>`)
)

var (
	islandSpring = webSpring(320*time.Millisecond, 0.08)
	islandFade   = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}
	topScrimFade = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}
)

type (
	islandSlideKey  struct{}
	islandAlphaKey  struct{}
	topScrimFadeKey struct{}
)

// topEdgeScrim 在滚动内容区顶部铺一层柔和渐隐遮罩，避免封面顶边直接撞进窗口顶部。
func topEdgeScrim(c *ui.Context, key string, show bool) {
	scrim := ui.Box(c.Key(key)).Absolute().Top(0).Left(0).Right(0).Height(dragH + 20).IgnoreInput(true)
	a := scrim.AnimateTo(topScrimFadeKey{}, boolF(show), topScrimFade)
	if a <= 0.002 {
		return
	}
	bg := c.Theme().Background
	scrim.Opacity(clamp01(a)).LinearGradient(ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: bg.Alpha(0.76), At: 0},
			{Color: bg.Alpha(0.34), At: 0.52},
			{Color: bg.Alpha(0), At: 1},
		},
	})
}

// floatIsland 在页首工具栏滚出视口后于左上浮出轻量玻璃小岛，带弹簧滑入与淡入淡出。
func floatIsland(c *ui.Context, key string, show bool, body func()) {
	host := ui.Row(c.Key(key)).Absolute().Top(edge).Left(pageLeft - barPad).Right(capsRoom).Height(barH).PassThrough()
	p := host.AnimateTo(islandSlideKey{}, boolF(show), islandSpring)
	a := host.AnimateTo(islandAlphaKey{}, boolF(show), islandFade)
	if !show && p <= 0.002 && a <= 0.002 {
		return
	}
	host.Children(func() {
		pill := ui.Row(c.Key("pill")).Height(barH).MinWidth(0).Padding(barPad-1).Gap(2).
			AlignItems(ui.Center).Radius(capsR).DragWindow().TransformOrigin(0.5, 0)
		if !show {
			pill.IgnoreInput(true)
		}
		if y := lerp(-16, 0, p); y != 0 {
			pill.Translate(0, y)
		}
		if s := lerp(0.95, 1, p); s != 1 {
			pill.Scale(s, s)
		}
		if a < 1 {
			pill.Opacity(clamp01(a))
		}
		navGlass(pill).Children(body)
	})
}

func (a *app) libraryBar(c *ui.Context) {
	if len(a.mangas) == 0 && len(a.laterItems()) == 0 {
		return
	}
	stuck := a.shelfStuck()
	if a.filterOpen && a.filterFromIsland != stuck {
		a.filterOpen = false
	}
	floatIsland(c, "shelf-island", stuck, func() { a.libraryIsland(c) })
}

func (a *app) libraryIsland(c *ui.Context) {
	t := c.Theme()
	m := locales.In(c.Locale())
	if tabs := a.cache.tabs; len(tabs) > 1 {
		i := max(0, slices.IndexFunc(tabs, func(tb tab) bool { return tb.id == a.shelf.category }))
		cur := tabs[i]
		cm := a.menus["shelf-cat"]
		menuOpen := cm != nil && cm.open
		catBtn := ui.ButtonBase(c.Key("island-cat")).Label(m.LibraryCategories()).Height(barBtn).Padding(0, 10, 0, 14).Gap(6).
			Radius(barBtn / 2).AlignItems(ui.Center)
		switch {
		case menuOpen:
			catBtn.Background(navSelected(t))
		case catBtn.Hovered():
			catBtn.Background(rowHover)
		}
		if cm == nil {
			catBtn.Tooltip(m.LibraryCategories())
		}
		face := func() {
			ui.Text(c, cur.label(m)).FontSize(fontBody).FontWeight(600).SingleLine()
			ui.Icon(c, iconChevronDown).Size(14, 14).TextColor(t.TextMuted)
		}
		catBtn.Children(face)
		items := make([]menuChoice, len(tabs))
		for k, tb := range tabs {
			tb := tb
			items[k] = menuChoice{
				label: tb.label(m),
				on:    tb.id == a.shelf.category,
				do: func() {
					a.shelf.category = tb.id
					a.shelfScrollTop()
					switch a.shelf.category {
					case laterCategory:
						a.loadMarks(marks.Later)
					case favoriteCategory:
						a.loadMarks(marks.Favorite)
					}
				},
			}
		}
		tint := ui.Transparent
		switch {
		case menuOpen:
			tint = navSelected(t)
		case catBtn.Hovered():
			tint = rowHover
		}
		glyph := func() {
			ui.Row(c).Width(catBtn.Bounds().W).Height(barBtn).Padding(0, 10, 0, 14).Gap(6).AlignItems(ui.Center).Children(face)
		}
		a.choiceMenu(c, "shelf-cat", catBtn, ui.AnchorTopStart, m.LibraryCategories(), popSource{tint: tint, glyph: glyph}, items)
	} else {
		count := m.LibraryResultCount(len(a.visible))
		if a.shelf.query != "" {
			count = m.LibrarySearchResultsCount(len(a.visible))
		}
		ui.Row(c).Height(barBtn).Padding(0, 10, 0, 14).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.LibraryTitle()).FontSize(fontBody).FontWeight(600).SingleLine()
			ui.Text(c, count).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
	}
	if barIcon(c, m.LibrarySearch(), iconSearch, 15, a.shelf.query != "").Clicked() {
		a.shelfScrollTop()
		a.shelfSearch.Focus(c)
	}
	a.islandFilterButton(c)
	barDivider(c)
	if barIcon(c, m.LibraryBackToTop(), iconArrowUp, 15, false).Clicked() {
		a.shelfScrollTop()
	}
}

// 吸顶前后保持同一棵元素树（只改材质和位置），避免在玻璃条内输入或筛选回顶时丢失焦点。
// 盖在拖动条上方才能响应点击，因此胶囊自身带 DragWindow，中间空隙 PassThrough 给底层拖动条。
// rightMin 为右侧组最小宽度（0 表示不收缩）。
func stickyBar(c *ui.Context, stuck bool, y, rightMin float32, left func(k float32), right func()) {
	bar := ui.Row(c).Absolute().Left(pageLeft - shelfPad).Height(barH).Gap(stickyGap).PassThrough()
	slide, k := stickyProgress(c, stuck, y)
	bar.Right(lerp(shelfRight-shelfPad, capsRoom, slide))
	if stuck {
		bar.Top(edge)
	} else {
		bar.Top(y - shelfPad)
	}
	group := func(key string, kids func()) ui.Element {
		// 没吸住时也保留 1px 透明边并少 1px 内边距，防止吸顶瞬间控件跳动
		g := ui.Row(c.Key(key)).Height(barH).Padding(shelfPad-1).Gap(8).AlignItems(ui.Center).
			Radius(capsR).Border(1, ui.Transparent)
		if stuck {
			g.DragWindow()
		}
		return g.Children(func() {
			// 玻璃单独做一层垫底淡入，不连带内部控件；没吸住时也建出来（透明度 0 不画），元素树才不变
			navGlass(ui.Box(c).Absolute().Top(-1).Left(-1).Right(-1).Bottom(-1).Radius(capsR).ZIndex(-1).PassThrough()).Opacity(k)
			kids()
		})
	}
	// 只裁左右以保留上下悬停膨胀空间；左右各外放 1 DIP，留住玻璃画在盒子外的暗线
	clipSides := func(e ui.Element) ui.Element { return e.ClipInset(-barH, -1, -barH, -1, 0) }
	bar.Children(func() {
		// 窗口窄时优先让右侧收缩到底，再裁剪左侧；MinWidth 让组能比内容窄
		clipSides(group("left", func() { left(k) }).Shrink(1).MinWidth(0))
		ui.Box(c).Grow(1).PassThrough()
		if r := group("right", right); rightMin > 0 {
			clipSides(r.Shrink(1000).MinWidth(rightMin))
		} else {
			r.Shrink(0)
		}
	})
}

// 吸顶过渡按距吸顶位置距离 d 分两段；各页控件行静止在页首时 d 为 72（TestStickyBarRestsClear 守卫），两段均须在其内以免静止时残留。
const (
	stickySlideFrom = 68
	stickySlideTo   = barH
	stickyGlassFrom = 40
)

// y 为控件占位行上一帧在窗口中的 Y 坐标。
func stickyProgress(c *ui.Context, stuck bool, y float32) (slide, glass float32) {
	if stuck {
		return 1, 1
	}
	if c.Preferences().ReduceMotion {
		return 0, 0
	}
	smooth := func(k float32) float32 { k = clamp01(k); return k * k * (3 - 2*k) }
	d := y - shelfPad - edge
	return smooth((stickySlideFrom - d) / (stickySlideFrom - stickySlideTo)), smooth(1 - d/stickyGlassFrom)
}

const stickyGap = 8

func barGroupW(widths ...float32) float32 {
	w := float32(2*shelfPad + 8*(len(widths)-1))
	for _, x := range widths {
		w += x
	}
	return w
}

// 窄窗口收缩顺序：先搜索框缩至 searchMinW，再排序按钮缩至仅图标（sortMinW），最后才裁剪左侧作品数。
const (
	searchW         = 180
	searchMinW      = 98
	sortMinW        = 45 // 内边距 12×2 + 图标 15 + 间距 6
	inFlowToolsMinW = searchMinW + sortMinW + 3*ctrlH + 4*8
)

func (a *app) libraryTabs(c *ui.Context) {
	m := locales.In(c.Locale())
	if tabs := a.cache.tabs; tabs != nil {
		i := max(0, slices.IndexFunc(tabs, func(t tab) bool { return t.id == a.shelf.category }))
		names := make([]string, len(tabs))
		for k, t := range tabs {
			names[k] = t.label(m)
		}
		if capsuleTabs(c.Key("category"), &i, names...).Label(m.LibraryCategories()).Shrink(0).Changed() {
			a.shelf.category = tabs[i].id
			a.shelfScrollTop()
			switch a.shelf.category {
			case laterCategory:
				a.loadMarks(marks.Later)
			case favoriteCategory:
				a.loadMarks(marks.Favorite)
			}
		}
	}
}

func (a *app) libraryTools(c *ui.Context) {
	t := c.Theme()
	m := locales.In(c.Locale())
	ui.Row(c).Width(searchW).MinWidth(searchMinW).Shrink(100).Height(ctrlH).Padding(0, 4, 0, 12).Gap(6).Radius(ctrlR).AlignItems(ui.Center).Background(fillColor(t)).Children(func() {
		ui.Icon(c, iconSearch).Size(14, 14).Opacity(0.6)
		ui.TextInput(c.Key("search"), &a.shelf.query).Bind(&a.shelfSearch).Label(m.LibrarySearch()).Placeholder(m.LibrarySearchPlaceholder()).
			Grow(1).MinWidth(0).Padding(0).Background(ui.Transparent).Border(0, ui.Transparent).FontSize(fontBody)
	})
	ls := librarySorts[sortIndex(a.shelf.sort)]
	sortLabel := librarySortLabel(m, ls.key)
	icon := iconSortAsc
	if a.shelf.desc {
		icon = iconSortDesc
	}
	// 设极小非零 Shrink 权重，使其仅在搜索框缩到底后才收缩。
	sort := ui.ButtonBase(c).Label(m.LibrarySort()).Height(ctrlH).MinWidth(sortMinW).Shrink(0.01).Padding(0, 12).Gap(6).Radius(ctrlR)
	if a.menus["sort"] == nil {
		sort.Tooltip(m.LibrarySortTooltip(sortLabel))
	}
	face := func() {
		ui.Icon(c, icon).Size(15, 15).Shrink(0)
		// 不换行且不设省略号，由外层 ClipX 渐进裁剪，避免略窄时整个文本突然变「…」
		ui.Row(c).MinWidth(0).ClipX().Children(func() {
			ui.Text(c, sortLabel).FontSize(fontBody).NoWrap()
		})
	}
	glassButton(sort, t, false).Children(face)
	var items []menuChoice
	for _, s := range librarySorts {
		items = append(items, menuChoice{label: librarySortLabel(m, s.key), on: s.key == ls.key, do: func() {
			a.shelf.sort, a.shelf.desc = s.key, s.desc
			a.saveSort()
		}})
	}
	for _, dir := range []struct {
		label string
		desc  bool
	}{{m.LibrarySortAscending(), false}, {m.LibrarySortDescending(), true}} {
		items = append(items, menuChoice{label: dir.label, on: a.shelf.desc == dir.desc, gap: !dir.desc, do: func() {
			a.shelf.desc = dir.desc
			a.saveSort()
		}})
	}
	if a.marksReady(marks.Favorite) {
		on := a.cfg.favoriteFirst()
		items = append(items, menuChoice{label: m.LibraryFavoriteFirst(), on: on, gap: true, do: func() {
			a.cfg.FavoriteFirst = onOff(!on)
			a.saveConfig()
			a.libraryRev++
		}})
	}
	// 弹出水滴动画复刻按钮外观，跟随按钮当前宽度
	glyph := func() {
		ui.Row(c).Width(sort.Bounds().W).Padding(0, 12).Gap(6).AlignItems(ui.Center).Children(face)
	}
	a.choiceMenu(c, "sort", sort, ui.AnchorTopEnd, m.LibrarySortMenu(), popSource{glass: true, glyph: glyph}, items)
	a.filterButton(c)
	multi := glassButton(iconPill(c, m.LibraryMultiSelect(), iconMulti).Size(ctrlH, ctrlH).Shrink(0).Checked(a.picking), t, a.picking)
	if multi.Clicked() {
		a.togglePicking()
	}
	check := iconPill(c, m.LibraryCheckUpdates(), iconRefresh).Size(ctrlH, ctrlH).Shrink(0)
	if a.job != nil && a.job.running {
		check.Disabled(true).Tooltip(m.LibraryCheckingUpdates())
	}
	if check.Clicked() {
		a.checkUpdates()
		a.say(m.LibraryCheckUpdatesStarted())
	}

}

// 仅持久化排序，分类与筛选不保存。
func (a *app) saveSort() {
	a.cfg.LibrarySort = formatSort(a.shelf.sort, a.shelf.desc)
	a.saveConfig()
}
