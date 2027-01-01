package shiki_test

import (
	"context"
	"encoding/binary"
	"errors"
	"maps"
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

// The pinned Shiki supports work-level tracking. A work without a binding is not tracked and is not an error.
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

// counted proxies and records requests so a test can count calls.
type counted struct {
	mu    sync.Mutex
	paths []string
	// tracked stores the entry IDs submitted with each tracking-list request.
	tracked [][]string
	// On stallPath, return the gateway error or wait for the client to time out.
	stallPath string
	gateway   int
	canceled  chan error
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
	c := &counted{}
	return c, c.login(t, s)
}

func (c *counted) login(t *testing.T, s *shikitest.Server) *sk.Session {
	t.Helper()
	target, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	done := t.Context().Done()
	proxy := httputil.NewSingleHostReverseProxy(target)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.paths = append(c.paths, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/api/v1/tracks" {
			c.tracked = append(c.tracked, r.URL.Query()["manga"])
		}
		c.mu.Unlock()
		if r.URL.Path == c.stallPath {
			if c.gateway != 0 {
				http.Error(w, http.StatusText(c.gateway), c.gateway)
				return
			}
			select {
			case <-r.Context().Done():
				select {
				case c.canceled <- r.Context().Err():
				default:
				}
			case <-done:
			}
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	var se *sk.Session
	if c.stallPath != "" && c.gateway == 0 {
		se = sk.NewSessionWithHeaderTimeout(t, ts.URL, c.stallPath, 5*time.Millisecond)
	} else {
		se = sk.NewSession(ts.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	}
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	return se
}

// anilistEntry encodes an AniList tracking record in Mihon backup manga field 18, which imports as a tracking binding.
func anilistEntry(media uint64) []byte {
	inner := []byte{0x08, 0x02, 0xa0, 0x06}
	inner = binary.AppendUvarint(inner, media)
	return append(binary.AppendUvarint([]byte{0x92, 0x01}, uint64(len(inner))), inner...)
}

// trackedMangasPerWork is the old per-entry lookup, retained as the reference for results and request counts.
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

// During full-library sync, unbound entries do not each require a work lookup. Request count does not grow by one per library entry,
// and results match the per-entry reference. Entries outside the library still need individual lookup.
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
	// Bindings belong to the first members of works 0, 2, and 4; standalone 20; and out-of-library x0 (grouped with 10 and 11) and x2 (grouped with out-of-library x1).
	selfBound := map[int]uint64{0: 100, 4: 104, 8: 108, 20: 120}
	for i := range favorites {
		backup.Manga = append(backup.Manga, entry(strconv.Itoa(i), true, selfBound[i]))
	}
	backup.Manga = append(backup.Manga, entry("x0", false, 200), entry("x1", false, 0), entry("x2", false, 202), entry("x3", false, 0), entry("x4", false, 204))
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
	work(id(20), x(4)) // Both bound, to different entries.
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
	// Expect a batch for direct bindings, the library work list, a work lookup each for x1 and x3, and a batch for additional members.
	if len(after) != 5 {
		t.Fatalf("Full library sync sent %d requests: %v", len(after), after)
	}
	t.Logf("%d entries: %d requests with individual work lookups, %d now", len(all), len(before), len(after))

	// The bindings themselves reach the same manga, each under its own ID.
	tracks, err := se.TracksOf(ctx, all)
	remote := map[int]string{}
	for _, tr := range tracks {
		if remote[tr.MangaID] != "" {
			t.Errorf("Manga %d has two bindings to one tracker", tr.MangaID)
		}
		remote[tr.MangaID] = tr.RemoteID
	}
	if bound := map[int]string{id(0): "100", id(1): "100", id(4): "104", id(5): "104", id(8): "108", id(9): "108",
		id(10): "200", id(11): "200", id(20): "120", x(1): "202"}; err != nil || !maps.Equal(remote, bound) {
		t.Fatalf("Bindings = %v, err=%v; want %v", remote, err, bound)
	}

	// A small selection uses individual work lookups and returns the same result.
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

// For a subset of the library, load the full work list but query tracking only for members of the selected works.
// Do not query unrelated work members from the library.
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
	// Pick the first member from works 0–4 and include each unselected second member when querying bindings.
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

// If fetching the full work list times out, fall back to individual lookups with equivalent results instead of failing the batch.
func TestTrackedMangasFallsBackWhenLibraryWorksTimesOut(t *testing.T) {
	t.Run("请求超时", func(t *testing.T) { trackedFallsBack(t, 0) })
	// Simulate a proxy's 504; the individual lookups still respond.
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
	c := &counted{stallPath: "/api/v1/library/works", gateway: gateway, canceled: make(chan error, 1)}
	se := c.login(t, s)
	// Entry 0 has a binding and shares a work with 1, so 1 counts as tracked despite having no direct binding.
	if _, err := se.CreateWork(ctx, backend.WorkEdit{PrimaryMangaID: id(0), MangaIDs: []int{id(0), id(1)}}); err != nil {
		t.Fatal(err)
	}
	var batch []int
	for i := 1; i < favorites; i++ {
		batch = append(batch, id(i))
	}
	c.take()
	got, err := se.TrackedMangas(ctx, batch)
	if err != nil || !slices.Equal(got, []int{id(1)}) {
		t.Fatalf("Tracked works after a work-list timeout = %v, err=%v; want fallback to individual lookups yielding [%d]", got, err, id(1))
	}
	if gateway == 0 {
		select {
		case err := <-c.canceled:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Stalled request context error = %v, want cancellation", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Proxy did not observe cancellation of the stalled request")
		}
	}
	if paths := c.take(); !slices.Contains(paths, "GET "+c.stallPath) || !slices.Contains(paths, "GET /api/v1/works") {
		t.Fatalf("Expected list and fallback requests, got %v", paths)
	}
}
