package shiki_test

import (
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// 本客户端钉的 Shiki 带作品级追踪；没绑过的作品不算追踪中，也不为此报错。
func TestWorkTrackingSupported(t *testing.T) {
	s := shikitest.Start(t)
	se := login(t, s, &backend.MemoryTokens{}, nil)
	if ok, err := se.WorkTrackingSupported(ctx); err != nil || !ok {
		t.Fatalf("Unexpected work-level tracking result: %v, %v", ok, err)
	}
	if got, err := se.TrackedMangas(ctx, []int{1, 2}); err != nil || len(got) != 0 {
		t.Fatalf("Unexpected tracked works: %v, %v", got, err)
	}
}

// counted 把会话的请求经由一层转发记下来，好数一次调用发了几个请求。
type counted struct {
	mu    sync.Mutex
	paths []string
	// tracked 是每次问追踪列表时带的条目号
	tracked [][]string
	// stall 不为 nil 时，转发到这个路径的请求先等它关上（或请求被取消）
	stall     chan struct{}
	stallPath string
	// gateway 不为 0 时，stallPath 不转发，直接以这个状态码作答（像反代超时）
	gateway int
}

func (c *counted) take() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.paths
	c.paths = nil
	return out
}

func countedLogin(t *testing.T, s *shikitest.Server) (*counted, *sk.Session) {
	t.Helper()
	target, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := &counted{}
	proxy := httputil.NewSingleHostReverseProxy(target)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.paths = append(c.paths, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/api/v1/tracks" {
			c.tracked = append(c.tracked, r.URL.Query()["manga"])
		}
		stall, gateway := c.stall, c.gateway
		if r.URL.Path != c.stallPath {
			stall, gateway = nil, 0
		}
		c.mu.Unlock()
		if gateway != 0 {
			http.Error(w, http.StatusText(gateway), gateway)
			return
		}
		if stall != nil {
			select {
			case <-stall:
			case <-r.Context().Done():
				return
			}
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	se := sk.NewSession(ts.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	return c, se
}

// anilistEntry 是 Mihon 备份里条目的一条 AniList 追踪（字段 18），导入后成为追踪记录。
func anilistEntry(media uint64) []byte {
	inner := []byte{0x08, 0x02, 0xa0, 0x06}
	inner = binary.AppendUvarint(inner, media)
	return append(binary.AppendUvarint([]byte{0x92, 0x01}, uint64(len(inner))), inner...)
}

// trackedMangasPerWork 是逐部问作品的老做法，用来对照结果和请求数。
func trackedMangasPerWork(t *testing.T, se *sk.Session, manga []int) []int {
	t.Helper()
	tracks, err := se.SelfTracked(ctx, manga)
	if err != nil {
		t.Fatal(err)
	}
	out, bound := tracks, map[int64]bool{}
	for _, id := range manga {
		if slices.Contains(out, id) {
			continue
		}
		w, err := se.WorkForManga(ctx, id)
		if errors.Is(err, backend.ErrNotFound) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		has, seen := bound[w.ID]
		if !seen {
			wt, err := se.WorkTracks(ctx, w.ID)
			if err != nil {
				t.Fatal(err)
			}
			has = len(wt) > 0
			bound[w.ID] = has
		}
		if has {
			out = append(out, id)
		}
	}
	return out
}

// 整库同步追踪进度时，没自己绑过的条目不再逐部问作品：请求数不随书库大小增长，
// 结果与逐部问作品一样。书库外的条目仍逐部问。
func TestTrackedMangasBatchesWorkLookups(t *testing.T) {
	const favorites = 30
	backup := shikitest.Backup{Sources: []shikitest.Source{{Name: "虚构图源", SourceID: 4242}}}
	entry := func(name string, favorite bool, media uint64) shikitest.Manga {
		m := shikitest.Manga{Source: 4242, URL: "/t/" + name, Title: "条目" + name, Favorite: favorite,
			Chapters: []shikitest.Chapter{{URL: "/t/" + name + "/1", Name: "第 1 话", ChapterNumber: 1}}}
		if media != 0 {
			m.Unknown = anilistEntry(media)
		}
		return m
	}
	// 绑过的：作品 0、2、4 的首个成员，单独的 20；书库外的 x0（与 10、11 同一作品）和 x2（与书库外的 x1 同一作品）
	selfBound := map[int]uint64{0: 100, 4: 104, 8: 108, 20: 120}
	for i := range favorites {
		backup.Manga = append(backup.Manga, entry(strconv.Itoa(i), true, selfBound[i]))
	}
	backup.Manga = append(backup.Manga, entry("x0", false, 200), entry("x1", false, 0), entry("x2", false, 202), entry("x3", false, 0))
	s := shikitest.Start(t)
	s.Import(s.Admin(), backup)
	refs := make([]api.MihonManga, len(backup.Manga))
	for i, m := range backup.Manga {
		refs[i] = api.MihonManga{Source: m.Source, URL: m.URL}
	}
	ids64, err := s.Admin().ResolveManga(ctx, refs...)
	if err != nil {
		t.Fatal(err)
	}
	id := func(i int) int { return int(ids64[i]) }
	x := func(k int) int { return id(favorites + k) }

	c, se := countedLogin(t, s)
	work := func(members ...int) {
		t.Helper()
		if _, err := se.CreateWork(ctx, backend.WorkEdit{PrimaryMangaID: members[0], MangaIDs: members}); err != nil {
			t.Fatal(err)
		}
	}
	for k := range 10 {
		if k != 5 {
			work(id(2*k), id(2*k+1))
		}
	}
	work(id(10), id(11), x(0))
	work(x(1), x(2))
	if got, err := se.SelfTracked(ctx, []int{id(0), x(0), x(2)}); err != nil || len(got) != 3 {
		t.Fatalf("Unexpected imported tracking records: %v, %v", got, err)
	}

	var all []int
	for i := range favorites {
		all = append(all, id(i))
	}
	all = append(all, x(1), x(3))
	c.take()
	want := trackedMangasPerWork(t, se, all)
	before := c.take()
	got, err := se.TrackedMangas(ctx, all)
	after := c.take()
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("Tracked works = %v, err=%v; looking up each work separately gives %v", got, err, want)
	}
	if exp := []int{id(0), id(4), id(8), id(20), id(1), id(5), id(9), id(10), id(11), x(1)}; !slices.Equal(want, exp) {
		t.Fatalf("Comparison result = %v, want %v", want, exp)
	}
	// 自己的追踪一批、书库作品表一次、书库外的 x1 和 x3 各问一次作品、作品里没问过的成员一批
	if len(after) != 5 {
		t.Fatalf("Full library sync sent %d requests: %v", len(after), after)
	}
	t.Logf("%d entries: %d requests with individual work lookups, %d now", len(all), len(before), len(after))

	// 只问几部时逐部问作品，结果仍一样
	few := []int{id(1), id(3), id(11)}
	c.take()
	want = trackedMangasPerWork(t, se, few)
	before = c.take()
	if got, err := se.TrackedMangas(ctx, few); err != nil || !slices.Equal(got, want) || !slices.Equal(got, []int{id(1), id(11)}) {
		t.Fatalf("Small batch result = %v, err=%v; looking up each work separately gives %v", got, err, want)
	}
	after = c.take()
	if len(after) > len(before) || slices.Contains(after, "GET /api/v1/library/works") {
		t.Fatalf("Small batch sent %v; individual work lookups would send %v", after, before)
	}
}

// 只问书库里的一部分：作品表虽然整库拿回来，问追踪的只有这一批所在作品的成员，
// 不把书库别的作品的成员也拿去问。
func TestTrackedMangasAsksOnlyBatchWorks(t *testing.T) {
	const favorites = 40
	backup := shikitest.Backup{Sources: []shikitest.Source{{Name: "虚构图源", SourceID: 4242}}}
	for i := range favorites {
		name := strconv.Itoa(i)
		backup.Manga = append(backup.Manga, shikitest.Manga{Source: 4242, URL: "/t/" + name, Title: "条目" + name, Favorite: true,
			Chapters: []shikitest.Chapter{{URL: "/t/" + name + "/1", Name: "第 1 话", ChapterNumber: 1}}})
	}
	s := shikitest.Start(t)
	s.Import(s.Admin(), backup)
	refs := make([]api.MihonManga, len(backup.Manga))
	for i, m := range backup.Manga {
		refs[i] = api.MihonManga{Source: m.Source, URL: m.URL}
	}
	ids64, err := s.Admin().ResolveManga(ctx, refs...)
	if err != nil {
		t.Fatal(err)
	}
	id := func(i int) int { return int(ids64[i]) }
	c, se := countedLogin(t, s)
	for k := range favorites / 2 {
		if _, err := se.CreateWork(ctx, backend.WorkEdit{PrimaryMangaID: id(2 * k), MangaIDs: []int{id(2 * k), id(2*k + 1)}}); err != nil {
			t.Fatal(err)
		}
	}
	// 作品 0–4 各取前一个成员，后一个没在这一批里，要一并问
	var batch []int
	for k := range 10 {
		batch = append(batch, id(2*k))
	}
	allowed := map[string]bool{}
	for i := range 20 {
		allowed[strconv.Itoa(id(i))] = true
	}
	c.mu.Lock()
	c.tracked = nil
	c.mu.Unlock()
	if _, err := se.TrackedMangas(ctx, batch); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, q := range c.tracked {
		for _, m := range q {
			if !allowed[m] {
				t.Fatalf("Requested work members outside the current batch, %s: %v", m, c.tracked)
			}
		}
	}
}

// 整库的作品表在单个请求的时限内没回来：退回逐部问，结果与逐部问作品一样，不整批报错。
func TestTrackedMangasFallsBackWhenLibraryWorksTimesOut(t *testing.T) {
	t.Run("请求超时", func(t *testing.T) { trackedFallsBack(t, 0) })
	// 反代先超时，答 504；逐部问的小请求照样答得上来
	t.Run("网关超时", func(t *testing.T) { trackedFallsBack(t, http.StatusGatewayTimeout) })
}

func trackedFallsBack(t *testing.T, gateway int) {
	const favorites = 12
	backup := shikitest.Backup{Sources: []shikitest.Source{{Name: "虚构图源", SourceID: 4242}}}
	for i := range favorites {
		name := strconv.Itoa(i)
		m := shikitest.Manga{Source: 4242, URL: "/t/" + name, Title: "条目" + name, Favorite: true,
			Chapters: []shikitest.Chapter{{URL: "/t/" + name + "/1", Name: "第 1 话", ChapterNumber: 1}}}
		if i == 0 {
			m.Unknown = anilistEntry(300)
		}
		backup.Manga = append(backup.Manga, m)
	}
	s := shikitest.Start(t)
	s.Import(s.Admin(), backup)
	refs := make([]api.MihonManga, len(backup.Manga))
	for i, m := range backup.Manga {
		refs[i] = api.MihonManga{Source: m.Source, URL: m.URL}
	}
	ids64, err := s.Admin().ResolveManga(ctx, refs...)
	if err != nil {
		t.Fatal(err)
	}
	id := func(i int) int { return int(ids64[i]) }
	c, se := countedLogin(t, s)
	// 0 绑过，和 1 同一作品：1 自己没绑，靠作品算追踪中
	if _, err := se.CreateWork(ctx, backend.WorkEdit{PrimaryMangaID: id(0), MangaIDs: []int{id(0), id(1)}}); err != nil {
		t.Fatal(err)
	}
	var batch []int
	for i := 1; i < favorites; i++ {
		batch = append(batch, id(i))
	}
	stall := make(chan struct{})
	t.Cleanup(func() { close(stall) })
	c.mu.Lock()
	c.stall, c.stallPath, c.gateway = stall, "/api/v1/library/works", gateway
	c.mu.Unlock()
	if gateway == 0 {
		t.Cleanup(sk.SetRequestTimeout(200 * time.Millisecond))
	}
	got, err := se.TrackedMangas(ctx, batch)
	if err != nil || !slices.Equal(got, []int{id(1)}) {
		t.Fatalf("Tracked works after a work-list timeout = %v, err=%v; want fallback to individual lookups yielding [%d]", got, err, id(1))
	}
}
