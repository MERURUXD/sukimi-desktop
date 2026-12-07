package main

import (
	"cmp"
	"context"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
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
	status              backend.MangaStatus
	source, sourceName  string
	// readName/readHiddenAt/everRead 供首页「好久没看」「还没开始读」区分未开始与被隐藏/仅标已读作品
	readName     string
	readHiddenAt int64
	everRead     bool

	image     *ui.Bitmap
	requested bool
	// coverFailed 表示这次会话取不到封面（服务端报错或图解不开），占位不再显示载入动画。
	coverFailed bool
	// coverDisk 只对书库作品为真：封面按 coverStamp（服务端的 thumbnailUrlLastFetched）存到本机。
	// imageStamp、imagePath 是 image 实际取自的版本与地址：书库重载会把新的 coverStamp、path 盖到同一对象上，不能拿它判断手里的图新不新
	coverDisk                         bool
	coverStamp, imageStamp, imagePath string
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

// seconds 换算 Suwayomi 的数字字符串时间（秒或毫秒），只给还直接用 GraphQL 结果的页面。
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
	s, ctx := a.conn, a.sessionCtx
	a.busy = true
	a.later(func() func() {
		lib, err := s.Library(ctx)
		if errors.Is(err, backend.ErrIncomplete) {
			err = catalogError(locales.Messages.LibraryLibraryLoadIncomplete)
		}
		if err != nil {
			return func() {
				if query == a.libraryQuery {
					a.busy = false
					a.libraryErr = func(m locales.Messages) string { return m.LibraryLibraryLoadFailed(errorDetail(m, err)) }
					// 书库页标题下就地显示；在别的页面触发的（加入书库、同步、恢复等）那里看不到，补一条提示
					if a.section != sectionLib || a.shownDetail() != nil {
						a.fail(a.libraryErr(a.messages()))
					}
					a.flushNotices()
				}
			}
		}
		cats, mangas := libraryOf(lib)
		return func() {
			if query != a.libraryQuery {
				return
			}
			wasStale := a.libraryStale
			a.busy, a.libraryLoaded, a.libraryErr = false, true, nil
			a.acceptLibrarySnapshot(mangas, cats, downloadRevision, progressRevision)
			a.saveLibrarySnap(lib)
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

// 移出书库、改分类或迁移把当前自建分类搬空后，该标签会被 tabs() 隐藏，此时退回「全部」避免界面高亮全部却仍按旧分类筛。
func (a *app) leaveEmptyLibraryCategory() {
	cat := a.shelf.category
	if cat == allCategories || cat == laterCategory || cat == favoriteCategory {
		return
	}
	def := a.defaultCategory()
	if !slices.ContainsFunc(a.mangas, func(m *manga) bool { return m.inCategory(cat, def) }) {
		a.shelf.category = allCategories
	}
}

func libraryManga(n backend.Manga) *manga {
	m := &manga{
		id: n.ID, title: n.Title,
		unread: n.Unread, downloaded: n.Downloaded,
		added: n.AddedAt, total: n.Chapters, status: n.Status,
		source: n.SourceID, sourceName: n.SourceName, path: n.Cover,
		// 稍后再看、阅读统计按 id 查到的作品也走这里，其中不在书库的不落盘
		coverDisk: n.InLibrary, coverStamp: n.CoverVersion,
		everRead: n.EverRead, fetched: n.LatestFetchedAt,
		updated: max(n.LatestFetchedAt, n.LatestUploadedAt),
	}
	m.author = strings.Join(slices.DeleteFunc([]string{n.Author, n.Artist}, func(s string) bool { return s == "" }), " / ")
	m.search = strings.ToLower(m.title + "\n" + m.author)
	m.genre = n.Genre
	m.categories, m.shelved = splitShelf(n.Categories)
	if c := n.LastRead; c != nil {
		m.read, m.readName = c.ReadAt, c.Name
		m.readHiddenAt = c.HiddenAt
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
		if o := byID[m.id]; o != nil && m.path != "" {
			imgPath := o.imagePath
			if imgPath == "" {
				imgPath = o.path
			}
			m.image, m.imageStamp, m.imagePath = o.image, o.imageStamp, imgPath
			m.requested = imgPath == m.path && (!m.coverDisk || o.imageStamp == m.coverStamp)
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

func (a *app) coverCache() *diskcache.Cache {
	return diskcache.Open(a.cacheRoot, diskcache.Covers, a.serverInstance())
}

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
	s, ctx, gen, disk := a.conn, a.sessionCtx, a.gen, a.coverCache()
	if root := a.cacheRoot; root != "" {
		go diskcache.Trim(root, diskcache.Covers, coverDiskLimit)
	}
	a.pageCache.trim(a.cacheRoot)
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
					j.m.palette, j.m.imageStamp, j.m.imagePath = c.palette, j.src.stamp, j.src.path
					a.replaceCover(j.m, c.bmp, c.size)
				})
			}
		}()
	}
}

// readCover 取封面原图交给 use。书库作品先读本机，本机那份 use 不了（解不开）就删掉改从服务端取；
// 从服务端取到且 use 成功才存到本机。磁盘出错不影响从服务端取。
func readCover[T any](ctx context.Context, s backend.Conn, disk *diskcache.Cache, src coverSrc, use func([]byte) (T, error)) (T, error) {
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
)

func tileCols(w float32) int {
	least := min(max(tileMinW+(w-600)/30, tileMinW), tileMaxW)
	return max(1, int((w+tileGapX)/(least+tileGapX)))
}

// 用 List 自排网格而非 GridView，以便追踪第 0 行滚出状态来驱动吸顶控件条。
func (a *app) libraryView() {
	unported("library.go:app.libraryView")
}

// 在 mainView 中绘制于飞行封面之后，使封面飞回底排时从浮条下方穿过。
func (a *app) libraryFloat(w float32) {
	if !a.picking || (len(a.mangas) == 0 && len(a.laterItems()) == 0) {
		return
	}
	a.shelfPickBar(w)
}

func (a *app) shelfScrollTop() {
	a.shelfList.ScrollTo(0, nil)
	a.shelfCtrlY = 0
	a.shelfCtrlSeen = false
}

func (a *app) shelfStuck() bool {
	first, _ := a.shelfList.Visible()
	return first > 0 || (a.shelfCtrlSeen && a.shelfCtrlY <= edge)
}

func (a *app) shelfScrollTo(i int, align style.Alignment) {
	unported("library.go:app.shelfScrollTo")
}

func (a *app) shelfTile(m *manga, since time.Time) {
	unported("library.go:app.shelfTile")
}

func coverBadge(label string, icon *ui.SVG) {
	unported("library.go:coverBadge")
}

func pickDot(on bool, inset float32) {
	unported("library.go:pickDot")
}

func pageTitle(title, note string) ui.Element {
	return ui.Row().Style(style.Gap(10), style.Align(style.Baseline)).Children(func() {
		ui.Text(title).Style(style.FontSize(fontPage), style.FontWeight(style.Bold))
		if note != "" {
			ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
		}
	})
}

func unreadLine(unread int) {
	unported("library.go:unreadLine")
}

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
func topEdgeScrim(key string, show bool) {
	unported("library.go:topEdgeScrim")
}

// floatIsland 在页首工具栏滚出视口后于左上浮出轻量玻璃小岛，带弹簧滑入与淡入淡出。
func floatIsland(key string, show bool, body func()) {
	unported("library.go:floatIsland")
}

// pageBar 管理页首工具栏的滚动测量、淡出隐退与轻量吸顶判定。
type pageBar struct {
	ctrlY float32
	seen  bool
}

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
func (b *pageBar) stuck(list *legacyListState) bool {
	panic(unported("library.go:pageBar.stuck"))
}

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
func (b *pageBar) scrollTop(list *legacyListState) {
	unported("library.go:pageBar.scrollTop")
}

// applyInFlowLeftClip 为左侧选项卡留出弹性拉伸与抬起镜片的左右溢出余量；
// 仅在窗口缩窄、右侧 spacer 消失时收紧右裁切，防止与右侧搜索栏重叠。
func applyInFlowLeftClip(leftRow, spacer ui.Element) {
	unported("library.go:applyInFlowLeftClip")
}

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
func (b *pageBar) inFlow(list *legacyListState, key string, rightMin float32, left, right func()) {
	unported("library.go:pageBar.inFlow")
}

func (a *app) islandChoiceButton(key, label, current string, items []menuChoice) {
	unported("library.go:app.islandChoiceButton")
}

func islandBackToTop(onTop func()) {
	c := ui.Current()
	barDivider()
	barIcon(locales.In(c.Locale()).CommonBackToTop(), iconArrowUp, 15, false).OnClick(func() {
		onTop()
	})
}

func (a *app) libraryBar() {
	if len(a.mangas) == 0 && len(a.laterItems()) == 0 {
		return
	}
	stuck := a.shelfStuck()
	if a.filterOpen && a.filterFromIsland != stuck {
		a.filterOpen = false
	}
	floatIsland("shelf-island", stuck, func() { a.libraryIsland() })
}

func (a *app) libraryIsland() {
	c := ui.Current()
	m := locales.In(c.Locale())
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if tabs := a.cache.tabs; len(tabs) > 1 {
		i := max(0, slices.IndexFunc(tabs, func(tb tab) bool { return tb.id == a.shelf.category }))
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
		a.islandChoiceButton("shelf-cat", m.LibraryCategories(), tabs[i].label(m), items)
	} else {
		count := m.LibraryResultCount(len(a.visible))
		if a.shelf.query != "" {
			count = m.LibrarySearchResultsCount(len(a.visible))
		}
		ui.Row().Style(style.Height(barBtn), style.Padding(0, 10, 0, 14), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(m.LibraryTitle()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Text(count).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
	}
	barIcon(m.LibrarySearch(), iconSearch, 15, a.shelf.query != "").OnClick(func() {
		a.shelfScrollTop()
		a.shelfSearch.Focus()
	})
	a.islandFilterButton()
	islandBackToTop(a.shelfScrollTop)
}

const stickyGap = 8

// 窄窗口收缩顺序：先搜索框缩至 searchMinW，再排序按钮缩至仅图标（sortMinW），最后才裁剪左侧作品数。
const (
	searchW         = 180
	searchMinW      = 98
	sortMinW        = 45 // 内边距 12×2 + 图标 15 + 间距 6
	inFlowToolsMinW = searchMinW + sortMinW + 3*ctrlH + 4*8
)

func (a *app) libraryTabs() {
	unported("library.go:app.libraryTabs")
}

func (a *app) libraryTools() {
	unported("library.go:app.libraryTools")
}

// 仅持久化排序，分类与筛选不保存。
func (a *app) saveSort() {
	a.cfg.LibrarySort = formatSort(a.shelf.sort, a.shelf.desc)
	a.saveConfig()
}
