// Package apitest provides a local Suwayomi fake for API and UI tests.
// It accepts only tokens it issued; all titles, chapters, and images are synthetic.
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

// Fixture credentials work only on this fake server.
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

	Version  string // Zero defaults to "v2.4.2366".
	TTL      time.Duration
	Mangas   int
	Chapters int
	Pages    int

	CoverWidth, CoverHeight int
	PageWidth, PageHeight   int
	Delay                   time.Duration
	BadPages                map[int]bool
	// Return nil to generate the image automatically. page is zero-based.
	// The image handler reads these fields under f.imgMu; after startup, update them through SetBadPages, SetCoverImage, or SetPageImage.
	CoverImage func(manga int) []byte
	PageImage  func(chapter, page int) []byte
	// Unlike SetManga, Describe does not register a title as known and does not affect category counts.
	Describe func(id int, m Manga) Manga

	writeDelay time.Duration
	moreDelay  time.Duration
	pagesDelay time.Duration
	failWrites bool
	// failOps selectively rejects GraphQL operations to simulate partial success.
	// Key it by operation name, such as "DeleteGlobalMetas". failWrites remains the global write switch.
	failOps map[string]bool

	// A zero Now uses time.Now().
	Now time.Time
	// Added identifies a newly added title whose first AddedChapters were fetched at add time and do not count as updates.
	Added, AddedChapters int
	// Zero completes one title on each poll.
	CheckTime time.Duration

	job        job
	jobStart   time.Time
	lastUpdate int64
	fetchedAt  map[int]int64 // Seconds.
	ops        map[string]int
	imgCount   int

	// hiddenHistory simulates history-removal metadata: chapter ID to read timestamp in seconds at removal, scoped to UserID.
	hiddenHistory map[int]int64
	// NoUser makes the account query return no signed-in account (ID -1).
	NoUser bool
	// Nonempty UserError fails the account query, for example to simulate an older server without user.
	UserError string
	// A nonzero user overrides the UserID returned by account queries; see SetUser.
	user int
	// A nil Queue uses FakeQueue.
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
	metaKeys           []string // Keys from the last GlobalMetasByKeys request.
	downloadSettings   *downloadSettingsState
	// Extra handles operations without built-in fixtures. The caller holds f.mu, and a leading "!" indicates an error.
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
	held, dropped map[string]int // Counts for held requests and those dropped after a client disconnect while held.
}

// Hold pauses future requests for op before processing until the returned release function is called.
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

// Held returns how many requests for an operation are blocked and how many were discarded following client disconnect.
// The server can observe disconnection after client cancellation. Wait for the discard count before releasing or a canceled request might still run.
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

// SetFailOperation fails only the named operation, so a test can have writes succeed while deletions fail.
func (f *Server) SetFailOperation(op string, fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failOps == nil {
		f.failOps = map[string]bool{}
	}
	f.failOps[op] = fail
}

// writeFailsLocked checks if a write should fail. The caller must hold f.mu.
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
		// Fixture REST routes cover images and backup downloads. Unknown routes such as the Shiki probe /api/v1/info return 404,
		// not an image response.
		if !isImagePath(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		// Image handlers do not hold the main lock while delaying or encoding a response.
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
	// All remaining operations require authentication. Invalid tokens return HTTP 200 with Unauthorized, matching the real server.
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
		var nodes, positions []string
		for _, id := range f.libraryIDs() {
			nodes = append(nodes, f.libraryMangaJSON(id))
			for _, ch := range f.chapters(id) {
				if !ch.Read && ch.LastPage > 0 {
					positions = append(positions, fmt.Sprintf(`{"mangaId":%d,"user":{"lastPageRead":%d}}`, id, ch.LastPage))
				}
			}
		}
		var ratings []string
		for _, src := range FakeSources {
			ratings = append(ratings, fmt.Sprintf(`{"id":"%d","contentWarning":%q}`, src.ID, warning(src.NSFW)))
		}
		data(`{"positions":{"nodes":[` + strings.Join(positions, ",") + `]},"sources":{"nodes":[` + strings.Join(ratings, ",") + `]},"categories":` + f.categoryListJSON() + `,` +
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
		// The default synopsis needs more than three lines to exercise expansion.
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

// feed returns library chapters in descending fetch order. Chapter 1 carries the library-add timestamp so the client can exclude it from updates.
// For ordinary titles, group the remaining chapters two per day, newest first. Use early-morning timestamps anchored to local midnight so the day does not depend on when tests run.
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

// LastMetaKeys returns keys from the last GlobalMetasByKeys call, for asserting that only the failed write batch was reread.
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
	Category              int // 0 is uncategorized, 1 is 「在追」, and 2 is 「完结」.
	Unread, Downloaded    int
	InLibraryAt           int64  // Seconds.
	LastReadAt, FetchedAt int64  // Seconds; LastReadAt is zero for an unread entry.
	Status                string // ONGOING or COMPLETED.
	Source                int
	// Source URL; empty defaults to /manga/<id>.
	URL         string
	Genre       []string
	Description string
	// ThumbStamp corresponds to thumbnailUrlLastFetched in seconds. Change it to simulate a refreshed cover.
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
	LastReadAt          int64 // Seconds; zero means no read timestamp.
	UploadDate          int64 // Milliseconds.
}

type Write struct {
	Op       string // SaveProgress or MarkChapters.
	IDs      []int
	LastPage *int
	Read     *bool
}

// SetUser makes the account query return id to simulate switching users. Zero restores UserID.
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

// k is one-based.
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

// SetBadPages safely replaces the faulty-page set while the server is serving image requests.
func (f *Server) SetBadPages(pages map[int]bool) {
	f.imgMu.Lock()
	f.BadPages = pages
	f.imgMu.Unlock()
}

// SetCoverImage safely replaces the cover-image callback.
func (f *Server) SetCoverImage(fn func(manga int) []byte) {
	f.imgMu.Lock()
	f.CoverImage = fn
	f.imgMu.Unlock()
}

// SetPageImage safely replaces the page-image callback.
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
	var wd, ht int
	if cover {
		n, _ = strconv.Atoi(parts[len(parts)-2])
		wd, ht = f.CoverWidth, f.CoverHeight
	} else {
		// Tests set the page size after connecting, while covers may still be loading. Cover requests must not read it.
		wd, ht = f.PageWidth, f.PageHeight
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

// isImagePath recognizes Suwayomi REST cover, extension and source thumbnail, and chapter page paths.
func isImagePath(p string) bool {
	parts := strings.Split(p, "/")
	return strings.HasSuffix(p, "/thumbnail") || len(parts) >= 2 && parts[len(parts)-2] == "page"
}
