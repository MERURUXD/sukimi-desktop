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

type Server struct {
	mu        sync.Mutex
	auth      string // NONE、UI_LOGIN、SIMPLE_LOGIN
	valid     map[string]bool
	refresh   string
	refreshes int
	seq       int
	lastAuth  string

	Version  string // 零值默认 "v2.4.2366"
	TTL      time.Duration
	Mangas   int
	Chapters int
	Pages    int

	CoverWidth, CoverHeight int
	PageWidth, PageHeight   int
	Delay                   time.Duration
	BadPages                map[int]bool
	// 返回 nil 时回退自动生成；page 从 0 起。
	// 图片请求持 f.imgMu 读这些字段（见 serveImage）；服务端已启动后改写应通过 SetBadPages / SetCoverImage / SetPageImage。
	CoverImage func(manga int) []byte
	PageImage  func(chapter, page int) []byte
	// 与 SetManga 不同，Describe 不会把作品记入已知列表（不会计入分类数量）
	Describe func(id int, m Manga) Manga

	writeDelay time.Duration
	moreDelay  time.Duration
	pagesDelay time.Duration
	failWrites bool
	// failOps 按操作名单独失败，用来构造「一部分请求成功、另一部分失败」的部分成功场景；
	// 键为 GraphQL 操作名（如 "DeleteGlobalMetas"）。failWrites 仍是所有写操作的统一开关。
	failOps map[string]bool

	// Now 为零值时使用 time.Now()
	Now time.Time
	// Added 指定刚入库的作品 id，其 AddedChapters 话抓于入库时刻且不计为更新
	Added, AddedChapters int
	// 0 表示每次轮询完成一部
	CheckTime time.Duration

	job        job
	jobStart   time.Time
	lastUpdate int64
	fetchedAt  map[int]int64 // 秒
	ops        map[string]int
	imgCount   int

	// Hidden 模拟「从历史记录移除」元数据：章节 id → 移除时阅读时间（秒），记于 UserID 名下
	Hidden map[int]int64
	// NoUser：服务端答了账号查询却没有当前账号（id 为 -1）。
	NoUser bool
	// UserError 非空时账号查询报这个错，如旧版服务端没有 user 查询。
	UserError string
	// user 非零时账号查询答这个号（默认 UserID），见 SetUser
	user int
	// Queue 为 nil 时使用 FakeQueue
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
	mangaMetas         map[int]map[string]string
	metaClears         int
	metaWrites         int
	metaKeys           []string // 最后一次 GlobalMetasByKeys 的键列表
	downloadSettings   *downloadSettingsState
	// Extra 处理未内置的操作，返回值以「!」开头表示错误；调用时持有 f.mu
	Extra         func(op string, vars map[string]any) (string, bool)
	MetaDelay     time.Duration
	FailShelfTags int
	backup        []byte

	state        map[int]Chapter
	historyTimes map[int]bool
	writes       []Write

	imgMu  sync.Mutex
	images map[string][]byte

	holds         map[string]chan struct{}
	held, dropped map[string]int // 扣住中的请求数、扣住期间客户端断开的请求数
}

// Hold 让之后的 op 请求停在处理之前，直到调用返回的 release；用来构造「请求还在路上」的场景。
func (f *Server) Hold(op string) (release func()) {
	ch := make(chan struct{})
	f.mu.Lock()
	if f.holds == nil {
		f.holds = map[string]chan struct{}{}
	}
	f.holds[op] = ch
	f.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			f.mu.Lock()
			if f.holds[op] == ch {
				delete(f.holds, op)
			}
			f.mu.Unlock()
			close(ch)
		})
	}
}

// Held 返回某个操作正扣着几个请求，以及扣住期间有几个因客户端断开而丢弃。
// 服务端发现断开晚于客户端取消，要等丢弃数到位才能放行，否则已取消的请求仍会照常处理。
func (f *Server) Held(op string) (waiting, dropped int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.held[op], f.dropped[op]
}

func (f *Server) countHold(op string, held, dropped int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.held == nil {
		f.held, f.dropped = map[string]int{}, map[string]int{}
	}
	f.held[op] += held
	f.dropped[op] += dropped
}

func New(auth string) *Server {
	return &Server{
		auth: auth, valid: map[string]bool{}, TTL: 5 * time.Minute, Mangas: 3, Chapters: 2, Pages: 5,
		CoverWidth: 30, CoverHeight: 40, PageWidth: 60, PageHeight: 90,
		downloadSettings: newDownloadSettingsState(),
	}
}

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

func (f *Server) ExpireAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.valid = map[string]bool{}
}

func (f *Server) RevokeRefresh() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refresh = ""
}

func (f *Server) RefreshToken() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refresh
}

func (f *Server) Refreshes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refreshes
}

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

func (f *Server) SetChapterCount(count int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Chapters = count
}

func (f *Server) SetFailWrites(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failWrites = fail
}

// SetFailOperation 让指定操作失败、其余照常，用来测部分成功：例如让写入成功而删除失败。
func (f *Server) SetFailOperation(op string, fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failOps == nil {
		f.failOps = map[string]bool{}
	}
	f.failOps[op] = fail
}

// writeFailsLocked 判断一次写操作是否该失败；调用方须已持有 f.mu。
func (f *Server) writeFailsLocked(op string) bool {
	return f.failWrites || f.failOps[op]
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
		if r.URL.Path == backupPath {
			f.serveBackupFile(w)
			return
		}
		// Suwayomi 的 REST 只有封面、页面图与备份下载；别的路径（如探 Shiki 的 /api/v1/info）报 404，
		// 不能当成一张图回出去
		if !isImagePath(r.URL.Path) {
			http.NotFound(w, r)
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
	hold := f.holds[req.OperationName]
	f.mu.Unlock()
	if hold != nil {
		f.countHold(req.OperationName, 1, 0)
		select {
		case <-hold:
			f.countHold(req.OperationName, -1, 0)
		case <-r.Context().Done():
			f.countHold(req.OperationName, -1, 1)
			return
		}
	}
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
		if f.failOps["Library"] {
			fail("library unavailable")
			return
		}
		var nodes []string
		for _, id := range f.libraryIDs() {
			nodes = append(nodes, f.libraryMangaJSON(id))
		}
		var ratings []string
		for _, src := range FakeSources {
			ratings = append(ratings, fmt.Sprintf(`{"id":"%d","contentWarning":%q}`, src.ID, warning(src.NSFW)))
		}
		data(`{"sources":{"nodes":[` + strings.Join(ratings, ",") + `]},"categories":` + f.categoryListJSON() + `,` +
			`"mangas":{"nodes":[` + strings.Join(nodes, ",") + `]}}`)
	case "LibraryOrigins":
		var nodes []string
		sources := map[int]bool{}
		for _, id := range f.libraryIDs() {
			m := f.manga(id)
			url := m.URL
			if url == "" {
				url = fmt.Sprintf("/manga/%d", id)
			}
			nodes = append(nodes, fmt.Sprintf(`{"id":%d,"sourceId":"%d","url":%q}`, id, m.Source, url))
			sources[m.Source] = true
		}
		var srcs []string
		for id := range sources {
			srcs = append(srcs, fmt.Sprintf(`{"id":"%d"}`, id))
		}
		data(`{"mangas":{"nodes":[` + strings.Join(nodes, ",") + `]},"sources":{"nodes":[` + strings.Join(srcs, ",") + `]}}`)
	case "MangaOrigins":
		ids, _ := req.Variables["ids"].([]any)
		var nodes []string
		for _, raw := range ids {
			id, ok := trackInt(raw)
			if !ok || id <= 0 {
				continue
			}
			m := f.manga(id)
			url := m.URL
			if url == "" {
				url = fmt.Sprintf("/manga/%d", id)
			}
			nodes = append(nodes, fmt.Sprintf(`{"id":%d,"sourceId":"%d","url":%q,"title":%q,"source":{"displayName":"虚构图源 %d"}}`,
				id, m.Source, url, m.Title, m.Source))
		}
		data(`{"mangas":{"nodes":[` + strings.Join(nodes, ",") + `]}}`)
	case "RefreshMangaDetail":
		if f.failOps["RefreshMangaDetail"] {
			fail("source unavailable")
			return
		}
		id := int(req.Variables["id"].(float64))
		data(fmt.Sprintf(`{"fetchMangaAndChapters":{"manga":{"id":%d}}}`, id))
	case "MangaDetail":
		if f.failOps["MangaDetail"] {
			fail("manga unavailable")
			return
		}
		id := int(req.Variables["id"].(float64))
		m := f.manga(id)
		status := "ONGOING"
		if m.Category == 2 {
			status = "COMPLETED"
		}
		// 默认简介需超过三行以覆盖展开/收起逻辑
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
			out = append(out, fmt.Sprintf(`{"id":%d,"name":%q,"fetchedAt":"%d","user":{"isRead":%t,"isDownloaded":%t},"manga":{"id":%d,"title":%q,"thumbnailUrl":"/api/v1/manga/%d/thumbnail","source":{"id":"%d","displayName":%q},"user":{"inLibraryAt":"%d"}}}`,
				c.id, f.chapter(c.id).Name, c.fetched, f.chapter(c.id).Read, f.isDownloaded(c.id), c.manga, m.Title, c.manga, m.Source, sourceName(m.Source), f.inLibraryAt(c.manga)))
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
		if f.failOps["ChapterPages"] {
			fail("chapter unavailable")
			return
		}
		id := int(req.Variables["chapterId"].(float64))
		var pages []string
		for i := range f.Pages {
			pages = append(pages, fmt.Sprintf(`"/api/v1/manga/0/chapter/%d/page/%d"`, id, i))
		}
		data(`{"fetchChapterPages":{"pages":[` + strings.Join(pages, ",") + `]}}`)
	case "CreateBackup":
		data(createBackupResponse())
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

func (f *Server) inLibraryAt(i int) int64 {
	if at, ok := f.libraryAddedAt[i]; ok {
		return at
	}
	if i == f.Added {
		return f.now().Add(time.Hour).Unix()
	}
	return f.manga(i).InLibraryAt
}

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

func (f *Server) Requests(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ops[op]
}

// LastMetaKeys 返回最后一次 GlobalMetasByKeys 请求带的键：只重读失败那一批时用它断言读了哪些。
func (f *Server) LastMetaKeys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.metaKeys)
}

func (f *Server) ImageRequests() int {
	f.imgMu.Lock()
	defer f.imgMu.Unlock()
	return f.imgCount
}

type Manga struct {
	Title, Author         string
	Category              int // 0 为未分类，1「在追」，2「完结」
	Unread, Downloaded    int
	InLibraryAt           int64  // 秒
	LastReadAt, FetchedAt int64  // 秒；LastReadAt 为 0 表示未读
	Status                string // ONGOING 或 COMPLETED
	Source                int
	// URL 是作品在源上的地址，空为 /manga/<id>
	URL         string
	Genre       []string
	Description string
	// ThumbStamp 对应 thumbnailUrlLastFetched（秒），测试改它模拟服务端刷新了封面
	ThumbStamp int64
}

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

type Chapter struct {
	ID, Order           int
	Name                string
	PageCount, LastPage int
	Read                bool
	Bookmarked          bool
	PageBookmarks       map[string]string
	LastReadAt          int64 // 秒，0 表示未读
	UploadDate          int64 // 毫秒
}

type Write struct {
	Op       string // SaveProgress 或 MarkChapters
	IDs      []int
	LastPage *int
	Read     *bool
}

// SetUser 让账号查询答 id，模拟换了个人登录；0 恢复默认的 UserID。
func (f *Server) SetUser(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.user = id
}

func (f *Server) Writes() []Write {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Write(nil), f.writes...)
}

func (f *Server) ChapterState(id int) Chapter {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.chapter(id)
}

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

// k 从 1 起。
func ChapterID(manga, k int) int { return manga*1000 + k }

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

// SetBadPages 线程安全地替换故障页集合，可在服务端已启动、测试正在请求图片期间调用。
func (f *Server) SetBadPages(pages map[int]bool) {
	f.imgMu.Lock()
	f.BadPages = pages
	f.imgMu.Unlock()
}

// SetCoverImage 线程安全地替换封面图回调。
func (f *Server) SetCoverImage(fn func(manga int) []byte) {
	f.imgMu.Lock()
	f.CoverImage = fn
	f.imgMu.Unlock()
}

// SetPageImage 线程安全地替换页图回调。
func (f *Server) SetPageImage(fn func(chapter, page int) []byte) {
	f.imgMu.Lock()
	f.PageImage = fn
	f.imgMu.Unlock()
}

func (f *Server) serveImage(w http.ResponseWriter, r *http.Request) {
	if f.Delay > 0 {
		time.Sleep(f.Delay)
	}
	parts := strings.Split(r.URL.Path, "/")
	n, _ := strconv.Atoi(parts[len(parts)-1])
	cover := strings.HasSuffix(r.URL.Path, "/thumbnail")
	wd, ht := f.PageWidth, f.PageHeight
	if cover {
		n, _ = strconv.Atoi(parts[len(parts)-2])
		wd, ht = f.CoverWidth, f.CoverHeight
	}
	f.imgMu.Lock()
	bad := !cover && f.BadPages[n]
	coverFn := f.CoverImage
	pageFn := f.PageImage
	f.imgMu.Unlock()
	if bad {
		w.Write([]byte("这不是图片"))
		return
	}
	var real []byte
	if cover && coverFn != nil {
		real = coverFn(n)
	} else if !cover && pageFn != nil && len(parts) >= 3 {
		chapter, _ := strconv.Atoi(parts[len(parts)-3])
		real = pageFn(chapter, n)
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

func genreJSON(m Manga) string {
	if len(m.Genre) == 0 {
		return `["奇幻","日常"]`
	}
	b, _ := json.Marshal(m.Genre)
	return string(b)
}

// isImagePath 认 Suwayomi REST 的图片路径：封面、插件与源的图标（…/thumbnail）和章节页（…/page/{n}）。
func isImagePath(p string) bool {
	parts := strings.Split(p, "/")
	return strings.HasSuffix(p, "/thumbnail") || len(parts) >= 2 && parts[len(parts)-2] == "page"
}
