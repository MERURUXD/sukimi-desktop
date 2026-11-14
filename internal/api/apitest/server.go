// Package apitest 是本地模拟的 Suwayomi 服务端，给接口测试和界面测试用。
// 只认它自己发出的令牌，作品、章节和图片全是虚构的。
package apitest

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 测试账号，只在这个假服务端上有效。
const (
	Username = "demo"
	Password = "demo-pass"
)

// Server 实现 http.Handler，用 httptest.NewServer 起服务。
type Server struct {
	mu        sync.Mutex
	auth      string // NONE、UI_LOGIN、SIMPLE_LOGIN
	valid     map[string]bool
	refresh   string
	refreshes int
	seq       int
	lastAuth  string

	Version  string        // 服务端报的版本号，默认 api.MinServerVersion 那一版
	TTL      time.Duration // access token 有效期，默认 5 分钟
	Mangas   int           // 书库里的作品数，默认 3
	Chapters int           // 每部的话数，默认 2
	Pages    int           // 每话页数，默认 5

	// 图片尺寸，默认封面 30×40、漫画页 60×90；演示模式调成真漫画的大小
	CoverWidth, CoverHeight int
	PageWidth, PageHeight   int
	Delay                   time.Duration // 每张图的响应延迟，模拟网络
	BadPages                map[int]bool  // 这些页返回坏数据，测失败提示
	// 演示用真图：返回 nil 时照旧现画。封面按作品 id，内页按章节 id 和页号（从 0 起）
	CoverImage func(manga int) []byte
	PageImage  func(chapter, page int) []byte
	// Describe 改写没被 SetManga 覆盖过的作品资料（书名、简介等），演示用；
	// 不像 SetManga 那样把作品记进已知列表，图源里的作品不会算进分类数量
	Describe func(id int, m Manga) Manga

	writeDelay time.Duration // 写进度、标已读的响应延迟，测写入排队
	moreDelay  time.Duration // 更新列表第二页起的响应延迟，测翻页途中整个重取
	pagesDelay time.Duration // 取一话页面列表的响应延迟
	failWrites bool

	// Now 是更新页章节抓取时间的基准，界面测试设成 Tester 的时钟，零值用当前时间
	Now time.Time
	// Added 是刚加进书库的那部（0 表示没有）：有 AddedChapters 话，都是加入那一刻抓的，
	// 排在更新列表最上面但都不算更新
	Added, AddedChapters int
	// CheckTime 是检查更新要多久；0 表示每查一次进度完成一部
	CheckTime time.Duration

	// 检查更新：全部完成后记下检查时间（毫秒）
	job        job
	jobStart   time.Time
	lastUpdate int64
	fetchedAt  map[int]int64 // NewChapter 设过的抓取时间（秒），按章节 id
	ops        map[string]int
	imgCount   int

	// Hidden 是网页版「从历史记录移除」写在章节元数据里的标记：章节 id → 移除时的阅读时间（秒），
	// 记在 UserID 那个账号名下
	Hidden map[int]int64
	// NoUser 让查当前账号报错，模拟查不到账号的服务端
	NoUser bool
	// Queue 是下载队列，nil 时用 FakeQueue；DownloaderStopped 表示下载器停着
	Queue              []Download
	DownloaderStopped  bool
	DownloadDelay      time.Duration
	downloadFailures   map[string]int
	downloadWrites     []DownloadWrite
	downloadedChapters map[int]bool
	extensionState     map[string]Extension
	extensionStores    []ExtensionStore
	sourceFilters      map[string][]map[string]any
	sourcePreferences  map[string][]map[string]any
	categoryState      map[int]Category
	nextCategoryID     int
	removedMangas      map[int]bool
	libraryAddedAt     map[int]int64
	mangaState         map[int]Manga
	mangaCategories    map[int][]int
	tracking           *trackingState
	globalMetas        map[string]string
	metaWrites         int
	downloadSettings   *downloadSettingsState
	// Extra 回答上面都没接的操作（返回 JSON 的 data 部分，"!" 开头是报错），界面测试临时补几个操作用；
	// 调用时持着锁
	Extra func(op string, vars map[string]any) (string, bool)
	// MetaDelay 是写、删全局元数据的响应延迟，测写的途中又重读
	MetaDelay time.Duration
	// FailShelfTags 是接下来几次给搁置分类打标记要失败
	FailShelfTags int

	// 写过的章节状态（按章节 id）和收到的写入，没写过的用 FakeChapters 的
	state        map[int]Chapter
	historyTimes map[int]bool
	writes       []Write

	imgMu  sync.Mutex
	images map[string][]byte
}

// New 建一个登录方式为 auth（NONE、UI_LOGIN 等）的假服务端。
func New(auth string) *Server {
	return &Server{
		auth: auth, valid: map[string]bool{}, TTL: 5 * time.Minute, Mangas: 3, Chapters: 2, Pages: 5,
		CoverWidth: 30, CoverHeight: 40, PageWidth: 60, PageHeight: 90,
		downloadSettings: newDownloadSettingsState(),
	}
}

// JWT 造一个只带 exp 的令牌，签名是假的。
func JWT(exp time.Time, n int) string {
	enc := base64.RawURLEncoding.EncodeToString
	payload, _ := json.Marshal(map[string]int64{"exp": exp.Unix(), "n": int64(n)})
	return enc([]byte(`{"alg":"none"}`)) + "." + enc(payload) + ".sig"
}

func (f *Server) issue() string {
	f.seq++
	t := JWT(time.Now().Add(f.TTL), f.seq)
	f.valid[t] = true
	return t
}

// ExpireAll 作废所有 access token，模拟令牌到期。
func (f *Server) ExpireAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.valid = map[string]bool{}
}

// RevokeRefresh 作废续期令牌，模拟 60 天到期或在别处退出。
func (f *Server) RevokeRefresh() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refresh = ""
}

// RefreshToken 返回当前有效的续期令牌。
func (f *Server) RefreshToken() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refresh
}

// Refreshes 返回续期请求的次数。
func (f *Server) Refreshes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refreshes
}

// LastAuth 返回最近一个需要鉴权的请求带的 Authorization 头。
func (f *Server) LastAuth() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastAuth
}

func (f *Server) authed(r *http.Request) bool {
	h := r.Header.Get("Authorization")
	f.lastAuth = h
	return f.auth == "NONE" || f.valid[strings.TrimPrefix(h, "Bearer ")]
}

func (f *Server) SetWriteDelay(delay time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writeDelay = delay
}

func (f *Server) SetMoreDelay(delay time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moreDelay = delay
}

func (f *Server) SetPagesDelay(delay time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pagesDelay = delay
}

func (f *Server) SetFailWrites(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failWrites = fail
}

func (f *Server) responseDelay(operation string, offset float64) time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case operation == "SaveProgress" || operation == "MarkChapters":
		return f.writeDelay
	case operation == "ChapterPages":
		return f.pagesDelay
	case operation == "SetGlobalMeta" || operation == "SetGlobalMetas" || operation == "DeleteGlobalMetas":
		return f.MetaDelay
	case isDownloadWrite(operation):
		return f.DownloadDelay
	case operation == "UpdatesFeed" && offset > 0:
		return f.moreDelay
	}
	return 0
}

func (f *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/v1/") {
		f.mu.Lock()
		ok := f.authed(r)
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// 图片不占着锁：延迟和编码大图时，其他请求照常响应
		f.serveImage(w, r)
		return
	}
	var req struct {
		OperationName string         `json:"operationName"`
		Variables     map[string]any `json:"variables"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	offset, _ := req.Variables["offset"].(float64)
	time.Sleep(f.responseDelay(req.OperationName, offset))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ops == nil {
		f.ops = map[string]int{}
	}
	f.ops[req.OperationName]++
	data := func(v string) { fmt.Fprintf(w, `{"data":%s}`, v) }
	fail := func(msg string) { fmt.Fprintf(w, `{"errors":[{"message":%q}],"data":null}`, msg) }
	switch req.OperationName {
	case "AboutServer":
		v := f.Version
		if v == "" {
			v = "v2.4.2366"
		}
		data(fmt.Sprintf(`{"aboutServer":{"name":"Suwayomi-Server","version":%q}}`, v))
		return
	case "Login":
		if req.Variables["username"] != Username || req.Variables["password"] != Password {
			fail("Invalid username or password")
			return
		}
		f.refresh = fmt.Sprintf("refresh-%d", f.seq)
		data(fmt.Sprintf(`{"login":{"accessToken":%q,"refreshToken":%q}}`, f.issue(), f.refresh))
		return
	case "RefreshToken":
		f.refreshes++
		if f.refresh == "" || req.Variables["refreshToken"] != f.refresh {
			fail("Invalid refresh token")
			return
		}
		data(fmt.Sprintf(`{"refreshToken":{"accessToken":%q}}`, f.issue()))
		return
	}
	// 其余都要鉴权；令牌无效时和真服务端一样回 200 加 Unauthorized
	if !f.authed(r) {
		fail("Exception while fetching data : Unauthorized")
		return
	}
	if f.downloadFailures[req.OperationName] > 0 {
		f.downloadFailures[req.OperationName]--
		fail("下载操作失败（测试）")
		return
	}
	if f.failWrites && (req.OperationName == "SaveProgress" || req.OperationName == "MarkChapters") {
		fail("写入失败（测试）")
		return
	}
	switch req.OperationName {
	case "ServerAuthMode":
		data(fmt.Sprintf(`{"settings":{"authMode":%q}}`, f.auth))
	case "Library":
		var nodes []string
		for _, id := range f.libraryIDs() {
			nodes = append(nodes, f.libraryMangaJSON(id))
		}
		data(`{"categories":` + f.categoryListJSON() + `,` +
			`"mangas":{"nodes":[` + strings.Join(nodes, ",") + `]}}`)
	case "MangaDetail":
		id := int(req.Variables["id"].(float64))
		m := f.manga(id)
		status := "ONGOING"
		if m.Category == 2 {
			status = "COMPLETED"
		}
		// 默认简介故意写得很长，测「更多」；演示数据用作品自己的简介和题材
		desc := "这是" + m.Title + "的简介，内容全是虚构的。" + strings.Repeat("这句话重复几遍，让简介超过三行，好看展开和收起。", 8) + "\n第二段用来看换行。"
		if m.Description != "" {
			desc = m.Description
		}
		genre := genreJSON(m)
		chapters := f.chapters(id)
		lastRead := "null"
		for _, c := range chapters {
			if c.LastReadAt > 0 {
				lastRead = fmt.Sprintf(`{"id":%d}`, c.ID)
			}
		}
		var nodes []string
		for _, c := range chapters {
			var metas []string
			for key, value := range c.PageBookmarks {
				metas = append(metas, fmt.Sprintf(`{"key":%q,"value":%q}`, key, value))
			}
			nodes = append(nodes, fmt.Sprintf(`{"id":%d,"name":%q,"sourceOrder":%d,"scanlator":null,"uploadDate":"%d","pageCount":%d,`+
				`"meta":[%s],"user":{"isRead":%t,"isBookmarked":%t,"lastPageRead":%d,"lastReadAt":"%d","isDownloaded":%t}}`,
				c.ID, c.Name, c.Order, c.UploadDate, c.PageCount, strings.Join(metas, ","), c.Read, c.Bookmarked, c.LastPage, c.LastReadAt, f.isDownloaded(c.ID)))
		}
		data(fmt.Sprintf(`{"manga":{"id":%d,"title":%q,"thumbnailUrl":"/api/v1/manga/%d/thumbnail","author":%q,"artist":null,"realUrl":"https://example.test/manga/%d",`+
			`"description":%q,"genre":%s,"status":%q,"source":{"id":"%d","displayName":%q},"user":{"lastReadChapter":%s}},`+
			`"chapters":{"nodes":[%s]}}`,
			id, m.Title, id, m.Author, id, desc, genre, status, m.Source, FakeSources[m.Source-1].Name, lastRead, strings.Join(nodes, ",")))
	case "SaveProgress":
		id := int(req.Variables["id"].(float64))
		w := Write{Op: "SaveProgress", IDs: []int{id}}
		page := int(req.Variables["lastPageRead"].(float64))
		w.LastPage = &page
		if v, ok := req.Variables["isRead"]; ok {
			b := v.(bool)
			w.Read = &b
		}
		f.apply(w)
		data(`{"updateChapter":{"chapter":` + f.chapterJSON(id) + `}}`)
	case "MarkChapters":
		w := Write{Op: "MarkChapters"}
		for _, v := range req.Variables["ids"].([]any) {
			w.IDs = append(w.IDs, int(v.(float64)))
		}
		b := req.Variables["isRead"].(bool)
		w.Read = &b
		if v, ok := req.Variables["lastPageRead"]; ok {
			page := int(v.(float64))
			w.LastPage = &page
		}
		f.apply(w)
		var out []string
		for _, id := range w.IDs {
			out = append(out, f.chapterJSON(id))
		}
		data(`{"updateChapters":{"chapters":[` + strings.Join(out, ",") + `]}}`)
	case "UpdatesFeed":
		first, offset := int(req.Variables["first"].(float64)), int(req.Variables["offset"].(float64))
		feed := f.feed()
		var out []string
		for i := offset; i < min(offset+first, len(feed)); i++ {
			c := feed[i]
			m := f.manga(c.manga)
			out = append(out, fmt.Sprintf(`{"id":%d,"name":%q,"fetchedAt":"%d","user":{"isRead":%t},"manga":{"id":%d,"title":%q,"source":{"displayName":%q},"user":{"inLibraryAt":"%d"}}}`,
				c.id, f.chapter(c.id).Name, c.fetched, f.chapter(c.id).Read, c.manga, m.Title, sourceName(m.Source), f.inLibraryAt(c.manga)))
		}
		data(fmt.Sprintf(`{"chapters":{"totalCount":%d,"pageInfo":{"hasNextPage":%t},"nodes":[%s]}}`,
			len(feed), offset+first < len(feed), strings.Join(out, ",")))
	case "WeekUpdates":
		first, offset := int(req.Variables["first"].(float64)), int(req.Variables["offset"].(float64))
		since, _ := strconv.ParseInt(req.Variables["since"].(string), 10, 64)
		feed := slices.DeleteFunc(f.feed(), func(c fed) bool { return c.fetched <= since })
		var out []string
		for i := offset; i < min(offset+first, len(feed)); i++ {
			c := feed[i]
			out = append(out, fmt.Sprintf(`{"id":%d,"name":%q,"fetchedAt":"%d","user":{"isRead":%t},"manga":{"id":%d,"title":%q,"thumbnailUrl":"/api/v1/manga/%d/thumbnail","user":{"inLibraryAt":"%d"}}}`,
				c.id, f.chapter(c.id).Name, c.fetched, f.chapter(c.id).Read, c.manga, f.manga(c.manga).Title, c.manga, f.inLibraryAt(c.manga)))
		}
		data(fmt.Sprintf(`{"chapters":{"pageInfo":{"hasNextPage":%t},"nodes":[%s]}}`, offset+first < len(feed), strings.Join(out, ",")))
	case "LastUpdate":
		if f.lastUpdate == 0 {
			f.lastUpdate = f.now().Add(-3 * time.Hour).UnixMilli()
		}
		data(fmt.Sprintf(`{"lastUpdateTimestamp":{"timestamp":"%d"}}`, f.lastUpdate))
	case "UpdateLibrary":
		f.job, f.jobStart = job{running: true, total: f.Mangas}, time.Now()
		data(`{"updateLibrary":{"updateStatus":` + f.job.json() + `}}`)
	case "UpdateStatus":
		if f.job.running {
			f.job.finished++
			if f.CheckTime > 0 {
				f.job.finished = int(time.Since(f.jobStart) * time.Duration(f.job.total) / f.CheckTime)
			}
			if f.job.finished >= f.job.total {
				f.job.running = false
				f.lastUpdate = f.now().UnixMilli()
			}
		}
		data(`{"libraryUpdateStatus":` + f.job.json() + `}`)
	case "ChapterPages":
		id := int(req.Variables["chapterId"].(float64))
		var pages []string
		for i := range f.Pages {
			pages = append(pages, fmt.Sprintf(`"/api/v1/manga/0/chapter/%d/page/%d"`, id, i))
		}
		data(`{"fetchChapterPages":{"pages":[` + strings.Join(pages, ",") + `]}}`)
	default:
		if v, ok := f.serveMore(req.OperationName, req.Variables); ok {
			if msg, bad := strings.CutPrefix(v, "!"); bad {
				fail(msg)
				return
			}
			data(v)
			return
		}
		if f.Extra != nil {
			if v, ok := f.Extra(req.OperationName, req.Variables); ok {
				if msg, bad := strings.CutPrefix(v, "!"); bad {
					fail(msg)
					return
				}
				data(v)
				return
			}
		}
		fail("unknown operation " + req.OperationName)
	}
}

type job struct {
	running         bool
	finished, total int
}

func (j job) json() string {
	return fmt.Sprintf(`{"jobsInfo":{"isRunning":%t,"finishedJobs":%d,"totalJobs":%d}}`, j.running, j.finished, j.total)
}

// inLibraryAt 是第 i 部加入书库的时间（秒）。
func (f *Server) inLibraryAt(i int) int64 {
	if at, ok := f.libraryAddedAt[i]; ok {
		return at
	}
	if i == f.Added {
		return f.now().Add(time.Hour).Unix()
	}
	return f.manga(i).InLibraryAt
}

// count 是第 i 部的话数。
func (f *Server) count(i int) int {
	if i == f.Added {
		return f.AddedChapters
	}
	return f.Chapters
}

func (f *Server) now() time.Time {
	if f.Now.IsZero() {
		return time.Now()
	}
	return f.Now
}

type fed struct {
	id, manga, order int
	fetched          int64
}

// feed 是更新页的章节，按抓取时间从新到旧。第 1 话是加入书库那一刻抓的（不算更新）；
// 其余从最新一话往前每两话一天，同一天里同一部有两话，都在当天凌晨，测试跑到几点都落在同一天。
func (f *Server) feed() []fed {
	y, mo, d := f.now().Date()
	midnight := time.Date(y, mo, d, 0, 0, 0, 0, f.now().Location())
	var out []fed
	for _, i := range f.libraryIDs() {
		for k := 1; k <= f.count(i); k++ {
			at := f.inLibraryAt(i)
			if k > 1 && i != f.Added {
				day := (f.Chapters - k) / 2
				at = midnight.AddDate(0, 0, -day).Add(time.Duration(k%2)*time.Minute*30 + time.Duration(i)*time.Second).Unix()
			}
			if v, ok := f.fetchedAt[ChapterID(i, k)]; ok {
				at = v
			}
			out = append(out, fed{ChapterID(i, k), i, k, at})
		}
	}
	slices.SortStableFunc(out, func(a, b fed) int {
		if a.fetched != b.fetched {
			return cmp.Compare(b.fetched, a.fetched)
		}
		return cmp.Compare(b.order, a.order)
	})
	return out
}

// NewChapter 让 id 那一话变成后台检查刚抓到的：抓取时间比已有的都新（每调一次再晚一分钟），
// 检查时间也跟着更新，像服务端自己查完了一轮。
func (f *Server) NewChapter(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fetchedAt == nil {
		f.fetchedAt = map[int]int64{}
	}
	at := f.now().Add(2*time.Hour + time.Duration(len(f.fetchedAt))*time.Minute)
	f.fetchedAt[id] = at.Unix()
	f.lastUpdate = at.UnixMilli()
}

// Requests 是收到某个操作的次数。
func (f *Server) Requests(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ops[op]
}

// ImageRequests 是收到的图片请求数（封面和漫画页）。
func (f *Server) ImageRequests() int {
	f.imgMu.Lock()
	defer f.imgMu.Unlock()
	return f.imgCount
}

// Manga 是假书库里第 i 部作品的数据，测试用它算出该有的排序和筛选结果。
type Manga struct {
	Title, Author         string
	Category              int // 0 表示没分类（归默认分类），1「在追」，2「完结」
	Unread, Downloaded    int
	InLibraryAt           int64  // 秒
	LastReadAt, FetchedAt int64  // 秒；LastReadAt 为 0 表示没读过
	Status                string // ONGOING 或 COMPLETED：「完结」分类里的是完结的
	Source                int    // FakeSources 里的 id，前三个图源轮着
	// 详情页的题材和简介，空的用默认的（简介很长，测「更多」）
	Genre       []string
	Description string
}

// FakeManga 按编号造出固定的数据：编号越小越近更新，加入书库越早。
func FakeManga(i int) Manga {
	m := Manga{
		Title:       fmt.Sprintf("虚构作品 %d", i),
		Author:      []string{"甲", "乙", "丙"}[i%3] + "作者",
		Category:    i % 3,
		Unread:      i % 4,
		InLibraryAt: 1_700_000_000 + int64(i)*1000,
		FetchedAt:   1_760_000_000 - int64(i)*3600,
	}
	if i%2 == 0 {
		m.Downloaded = 2
	}
	m.Status, m.Source = "ONGOING", 1+i%3
	if m.Category == 2 {
		m.Status = "COMPLETED"
	}
	if i%5 != 0 {
		m.LastReadAt = 1_750_000_000 + int64(i*7%11)*500
	}
	return m
}

// Chapter 是假书库里一话的数据。
type Chapter struct {
	ID, Order           int
	Name                string
	PageCount, LastPage int
	Read                bool
	Bookmarked          bool
	PageBookmarks       map[string]string
	LastReadAt          int64 // 秒，0 表示没读过
	UploadDate          int64 // 毫秒
}

// Write 是假服务端收到的一次写入。没带的字段是 nil。
type Write struct {
	Op       string // SaveProgress 或 MarkChapters
	IDs      []int
	LastPage *int
	Read     *bool
}

// Writes 返回收到的全部写入，按收到的顺序。
func (f *Server) Writes() []Write {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Write(nil), f.writes...)
}

// ChapterState 返回 id 那一话现在的状态（含写入过的）。
func (f *Server) ChapterState(id int) Chapter {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.chapter(id)
}

// SetChapter 预先设定 id 那一话的状态，不算一次写入。
func (f *Server) SetChapter(id int, c Chapter) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state == nil {
		f.state = map[int]Chapter{}
	}
	c.ID = id
	f.state[id] = c
	if f.historyTimes == nil {
		f.historyTimes = map[int]bool{}
	}
	f.historyTimes[id] = true
}

func (f *Server) chapter(id int) Chapter {
	if c, ok := f.state[id]; ok {
		return c
	}
	manga, k := id/1000, id%1000
	return FakeChapters(manga, max(k, f.count(manga)))[k-1]
}

func (f *Server) chapters(manga int) []Chapter {
	out := make([]Chapter, f.count(manga))
	for k := range out {
		out[k] = f.chapter(ChapterID(manga, k+1))
	}
	return out
}

func (f *Server) apply(w Write) {
	f.writes = append(f.writes, w)
	if f.state == nil {
		f.state = map[int]Chapter{}
	}
	for _, id := range w.IDs {
		c := f.chapter(id)
		if w.LastPage != nil {
			c.LastPage = *w.LastPage
		}
		if w.Read != nil {
			c.Read = *w.Read
		}
		c.LastReadAt = time.Now().Unix()
		f.state[id] = c
		if f.historyTimes == nil {
			f.historyTimes = map[int]bool{}
		}
		f.historyTimes[id] = true
	}
}

func (f *Server) chapterJSON(id int) string {
	c := f.chapter(id)
	unread := 0
	for _, o := range f.chapters(id / 1000) {
		if !o.Read {
			unread++
		}
	}
	return fmt.Sprintf(`{"id":%d,"user":{"isRead":%t,"lastPageRead":%d},"manga":{"id":%d,"user":{"unreadCount":%d}}}`,
		id, c.Read, c.LastPage, id/1000, unread)
}

// ChapterID 是第 manga 部第 k 话（从 1 起）的 id。
func ChapterID(manga, k int) int { return manga*1000 + k }

// FakeChapters 造出第 manga 部的 n 话：前 manga%3 话读完了，
// 编号为奇数的作品下一话读到第 3 页（lastPageRead 从 0 起，是 2）。
func FakeChapters(manga, n int) []Chapter {
	read := manga % 3
	out := make([]Chapter, n)
	for k := 1; k <= n; k++ {
		c := Chapter{
			ID: ChapterID(manga, k), Order: k, Name: fmt.Sprintf("第 %d 话", k),
			UploadDate: (1_700_000_000 + int64(k)*86400) * 1000,
		}
		switch {
		case k <= read:
			c.Read, c.LastReadAt = true, 1_750_000_000+int64(k)
		case k == read+1 && manga%2 == 1:
			c.LastPage, c.LastReadAt = 2, 1_750_000_100
		}
		out[k-1] = c
	}
	return out
}

// serveImage 返回当场生成的图片：每张颜色不同，带斜纹；小图用 PNG，大图用 JPEG（和真漫画页一样）。
func (f *Server) serveImage(w http.ResponseWriter, r *http.Request) {
	if f.Delay > 0 {
		time.Sleep(f.Delay)
	}
	parts := strings.Split(r.URL.Path, "/")
	n, _ := strconv.Atoi(parts[len(parts)-1])
	wd, ht := f.PageWidth, f.PageHeight
	if strings.HasSuffix(r.URL.Path, "/thumbnail") {
		n, _ = strconv.Atoi(parts[len(parts)-2])
		wd, ht = f.CoverWidth, f.CoverHeight
	} else if f.BadPages[n] {
		w.Write([]byte("这不是图片"))
		return
	}
	var real []byte
	if cover := strings.HasSuffix(r.URL.Path, "/thumbnail"); cover && f.CoverImage != nil {
		real = f.CoverImage(n)
	} else if !cover && f.PageImage != nil && len(parts) >= 3 {
		chapter, _ := strconv.Atoi(parts[len(parts)-3])
		real = f.PageImage(chapter, n)
	}
	if real != nil {
		f.imgMu.Lock()
		f.imgCount++
		f.imgMu.Unlock()
		w.Write(real)
		return
	}
	key := fmt.Sprintf("%d-%dx%d", n, wd, ht)
	f.imgMu.Lock()
	f.imgCount++
	b, ok := f.images[key]
	f.imgMu.Unlock()
	if !ok {
		b = drawImage(n, wd, ht)
		f.imgMu.Lock()
		if f.images == nil {
			f.images = map[string][]byte{}
		}
		f.images[key] = b
		f.imgMu.Unlock()
	}
	w.Write(b)
}

func drawImage(n, wd, ht int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, wd, ht))
	// 每张一个色相，竖向渐暗，加斜纹，翻页时一眼能看出换了页
	hue := float64(n*47%360) / 360
	for y := range ht {
		shade := 1 - 0.5*float64(y)/float64(ht)
		for x := range wd {
			v := shade
			if (x+y)/max(8, wd/40)%2 == 0 {
				v *= 0.85
			}
			r, g, b := hsv(hue, 0.45, v)
			img.SetRGBA(x, y, color.RGBA{r, g, b, 255})
		}
	}
	var buf bytes.Buffer
	if wd*ht > 100_000 {
		jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	} else {
		png.Encode(&buf, img)
	}
	return buf.Bytes()
}

func hsv(h, s, v float64) (uint8, uint8, uint8) {
	i := int(h * 6)
	f := h*6 - float64(i)
	p, q, t := v*(1-s), v*(1-f*s), v*(1-(1-f)*s)
	var r, g, b float64
	switch i % 6 {
	case 0:
		r, g, b = v, t, p
	case 1:
		r, g, b = q, v, p
	case 2:
		r, g, b = p, v, t
	case 3:
		r, g, b = p, q, v
	case 4:
		r, g, b = t, p, v
	default:
		r, g, b = v, p, q
	}
	return uint8(r * 255), uint8(g * 255), uint8(b * 255)
}

// genreJSON 是作品的题材：默认「奇幻」「日常」，演示数据用作品自己的。
func genreJSON(m Manga) string {
	if len(m.Genre) == 0 {
		return `["奇幻","日常"]`
	}
	b, _ := json.Marshal(m.Genre)
	return string(b)
}
