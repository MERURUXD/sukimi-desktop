package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// manga 是书库里的一部作品。时间都换算成秒，0 表示没有。
type manga struct {
	id                  int
	title, author, path string
	search              string // 小写的书名和作者，搜索用
	categories          []int
	unread, downloaded  int
	added, read         int64 // 加入书库、最近阅读
	updated             int64 // 最新一话抓到或发布的时间，取较晚的

	// 封面：格子第一次出现时才排队下载；显示一秒后丢掉 CPU 里的像素，只留显卡里的
	image     *ui.Bitmap
	requested bool
	shownAt   time.Time
	released  bool
	// 封面主色（见 coverTint），和封面一起在后台算好；tinted 为 false 表示没取到
	hue, sat float32
	tinted   bool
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
func (s shelf) apply(all []*manga, defaultID int) []*manga {
	q := strings.ToLower(strings.TrimSpace(s.query))
	var out []*manga
	for _, m := range all {
		if !m.inCategory(s.category, defaultID) || q != "" && !strings.Contains(m.search, q) {
			continue
		}
		out = append(out, m)
	}
	value := librarySorts[sortIndex(s.sort)].of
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
	releaseAfter = time.Second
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
	s, ctx := a.session, a.sessionCtx
	a.busy = true
	a.later(func() func() {
		r, err := api.Library(ctx, s)
		if err != nil {
			return func() { a.busy, a.message = false, "书库载入失败："+err.Error() }
		}
		var cats []category
		for _, c := range r.Categories.Nodes {
			cats = append(cats, category{id: c.Id, name: c.Name, isDefault: c.Default})
		}
		mangas := make([]*manga, len(r.Mangas.Nodes))
		for i, n := range r.Mangas.Nodes {
			m := &manga{
				id: n.Id, title: n.Title,
				unread: n.User.UnreadCount, downloaded: n.User.DownloadCount,
				added: seconds(n.User.InLibraryAt, false),
			}
			if n.ThumbnailUrl != nil {
				m.path = *n.ThumbnailUrl
			}
			m.author = strings.Join(slices.DeleteFunc([]string{deref(n.Author), deref(n.Artist)}, func(s string) bool { return s == "" }), " / ")
			m.search = strings.ToLower(m.title + "\n" + m.author)
			for _, c := range n.Categories.Nodes {
				m.categories = append(m.categories, c.Id)
			}
			if c := n.User.LastReadChapter; c != nil {
				m.read = seconds(c.User.LastReadAt, false)
			}
			// fetchedAt 是秒，uploadDate 是毫秒
			if c := n.LatestFetchedChapter; c != nil {
				m.updated = seconds(c.FetchedAt, false)
			}
			if c := n.LatestUploadedChapter; c != nil {
				m.updated = max(m.updated, seconds(c.UploadDate, true))
			}
			mangas[i] = m
		}
		return func() {
			keepCovers(a.mangas, mangas)
			a.busy, a.mangas, a.categories = false, mangas, cats
			a.libraryRev++
			if !slices.ContainsFunc(cats, func(c category) bool { return c.id == a.shelf.category }) {
				a.shelf.category = allCategories
			}
			a.startCoverWorkers()
		}
	})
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
			m.image, m.requested, m.shownAt, m.released = o.image, true, o.shownAt, o.released
			m.hue, m.sat, m.tinted = o.hue, o.sat, o.tinted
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
				bmp, err := ui.DecodeBitmap(data)
				if err != nil {
					continue
				}
				hue, sat, tinted := coverTint(data)
				a.post(func() {
					if gen == a.gen {
						j.m.image = bmp
						j.m.hue, j.m.sat, j.m.tinted = hue, sat, tinted
					}
				})
			}
		}()
	}
}

// wantCover 在封面格子建出来时调用，同一部只排一次；队列满了下次出现再排。
func (a *app) wantCover(m *manga) {
	if m.requested || m.path == "" || a.coverJobs == nil {
		return
	}
	select {
	case a.coverJobs <- coverJob{m, m.path}:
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
	visible []*manga
	tabs    []tab
}

// refreshShelf 在条件或书库变了时重算 visible 和 tabs。
func (a *app) refreshShelf() {
	if a.cache.rev == a.libraryRev && a.cache.shelf == a.shelf && a.cache.rev != 0 {
		return
	}
	def := a.defaultCategory()
	a.cache = shelfCache{shelf: a.shelf, rev: a.libraryRev, visible: a.shelf.apply(a.mangas, def), tabs: a.tabs(def)}
	a.visible = a.cache.visible
}

// tabs 是书库顶部的分类：全部，再加有作品的分类。只有默认分类时不显示分类。
func (a *app) tabs(def int) []tab {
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
	if onlyDefault {
		return nil
	}
	return tabs
}

func (a *app) libraryView(c *ui.Context) {
	t := c.Theme()
	if len(a.mangas) == 0 {
		pageTitle(c, "书库", "")
		if a.busy {
			ui.Spinner(c)
		} else {
			ui.Text(c, "书库里还没有作品").TextColor(t.TextMuted)
		}
		return
	}
	a.refreshShelf()
	a.toolbar(c)
	// 工具栏里的输入可能刚改了条件
	a.refreshShelf()
	if len(a.visible) == 0 {
		ui.Text(c, "没有符合条件的作品").TextColor(t.TextMuted).Padding(80, 0)
		return
	}
	now := c.Now()
	var since time.Time
	if f := a.flight; f != nil && !f.toDetail {
		since = f.start
	}
	ui.GridView(c, &a.grid, len(a.visible), 140, 272, func(i int) {
		m := a.visible[i]
		a.wantCover(m)
		var from ui.Rect // 上一帧封面的位置，点开时从这里飞出去
		tile := ui.Column(c).Gap(8).Grow(1).Children(func() {
			cover := ui.Box(c).AspectRatio(3.0 / 4).Radius(6).Background(t.Surface).Children(func() {
				if m.image != nil {
					ui.Image(c, m.image).Fill().Fit(ui.Cover).Radius(6).Label(m.title)
					a.releaseLater(c, m, now)
				}
				if m.downloaded > 0 {
					// 浮在封面上，深浅色都用深底白字才看得清
					ui.Box(c).Absolute().Right(6).Bottom(6).Size(22, 22).Radius(11).Center().
						Background(ui.RGBA(15, 15, 16, 0.6)).TextColor(ui.Hex("#f2f2f3")).Children(func() {
						ui.Icon(c, iconDownloaded).Size(12, 12)
					})
				}
			})
			from = cover.Bounds()
			a.flyingTo(m, false, cover)
			ui.Text(c, m.title).SingleLine().FontSize(13)
			unreadLine(c, m.unread, "已读完")
		}).OnClick(func() {
			a.flight = &flight{m: m, from: from, toDetail: true}
			a.openDetail(m)
		})
		// 封面飞回来时，其他格子很快淡入，不和飞着的那张抢
		if !since.IsZero() && a.flight.m != m {
			rise(c, tile, since, 0, 0)
		}
	}).Grow(1)
}

// pageTitle 是各栏左上角的大标题，后面可跟一行灰字。
func pageTitle(c *ui.Context, title, note string) ui.Element {
	return ui.Row(c).Gap(10).AlignItems(ui.Baseline).Children(func() {
		ui.Text(c, title).FontSize(26).FontWeight(600)
		if note != "" {
			ui.Text(c, note).FontSize(13).TextColor(c.Theme().TextMuted)
		}
	})
}

// unreadLine 是书名下面那行：有未读时一个圆点加「n 话未读」，没有时灰字 none。
// 未读数原来是封面角上的角标，和封面混在一起看不清，挪到这里。
func unreadLine(c *ui.Context, unread int, none string) {
	t := c.Theme()
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		if unread == 0 {
			ui.Text(c, none).FontSize(12).TextColor(t.TextMuted)
			return
		}
		ui.Box(c).Size(6, 6).Radius(3).Background(t.Text)
		ui.Text(c, strconv.Itoa(unread)+" 话未读").FontSize(12)
	})
}

// releaseLater 在封面显示满 releaseAfter 后丢掉 CPU 里的像素：显卡已经有一份，书库大了也不占内存。
func (a *app) releaseLater(c *ui.Context, m *manga, now time.Time) {
	if m.released {
		return
	}
	if m.shownAt.IsZero() {
		m.shownAt = now
		c.After(releaseAfter)
		return
	}
	if now.Sub(m.shownAt) >= releaseAfter {
		m.image.ReleasePixels()
		m.released = true
	}
}

var (
	iconDownloaded = lucide(`<path d="M12 4v12"/><path d="m7 11 5 5 5-5"/><path d="M5 20h14"/>`)
	iconSortDesc   = lucide(`<path d="m3 16 4 4 4-4"/><path d="M7 20V4"/><path d="M11 4h10"/><path d="M11 8h7"/><path d="M11 12h4"/>`)
	iconSortAsc    = lucide(`<path d="m3 8 4-4 4 4"/><path d="M7 4v16"/><path d="M11 12h4"/><path d="M11 16h7"/><path d="M11 20h10"/>`)
)

// toolbar：标题单独一行，右上角留给窗口按钮；分类、搜索、排序放在标题下面一行，以后加控件也放得下。
func (a *app) toolbar(c *ui.Context) {
	pageTitle(c, "书库", strconv.Itoa(len(a.visible))+" 部")
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		if tabs := a.cache.tabs; tabs != nil {
			i := max(0, slices.IndexFunc(tabs, func(t tab) bool { return t.id == a.shelf.category }))
			names := make([]string, len(tabs))
			for k, t := range tabs {
				names[k] = t.name
			}
			if ui.Segmented(c.Key("category"), &i, names...).Label("分类").Changed() {
				a.shelf.category = tabs[i].id
				a.grid.ScrollTo(0, ui.Start)
			}
		}
		ui.Spacer(c)
		ui.TextInput(c.Key("search"), &a.shelf.query).Label("搜索").Placeholder("搜索书名或作者").Width(240)
		names := make([]string, len(librarySorts))
		for k, s := range librarySorts {
			names[k] = s.label
		}
		label := librarySorts[sortIndex(a.shelf.sort)].label
		if ui.Select(c.Key("sort"), &label, names).Label("排序").Changed() {
			s := librarySorts[slices.Index(names, label)]
			a.shelf.sort, a.shelf.desc = s.key, s.desc
			a.saveSort()
		}
		dir, icon := "升序", iconSortAsc
		if a.shelf.desc {
			dir, icon = "降序", iconSortDesc
		}
		ui.Button(c, "").Label(dir).Tooltip(dir).Children(func() { ui.Icon(c, icon).Size(16, 16) }).OnClick(func() {
			a.shelf.desc = !a.shelf.desc
			a.saveSort()
		})
	})
}

// saveSort 记住排序，下次打开还是这样排；分类和筛选不记。
func (a *app) saveSort() {
	a.cfg.LibrarySort = formatSort(a.shelf.sort, a.shelf.desc)
	a.saveConfig()
}
