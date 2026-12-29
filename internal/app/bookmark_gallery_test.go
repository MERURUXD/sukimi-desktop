package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type fakeBookmarkConn struct {
	backend.Conn

	mu sync.Mutex

	supported    bool
	supportedErr error
	supportCalls int

	pageFn       func(ctx context.Context, q backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error)
	pageCalls    []backend.PageBookmarkQuery
	summaryFn    func(ctx context.Context, ids []int) ([]backend.Manga, error)
	summaryCalls [][]int

	detailFn    func(ctx context.Context, id int, fromSource bool) (backend.MangaDetail, error)
	detailCalls []int

	setMarksFn    func(ctx context.Context, chapter int, pages []int) error
	setMarksCalls []bookmarkWriteCall

	chapterPagesFn func(ctx context.Context, chapter int) ([]string, error)
	fetchFn        func(ctx context.Context, path string) ([]byte, error)
	fetchCalls     []string
}

type bookmarkWriteCall struct {
	chapter int
	pages   []int
}

func newFakeBookmarkConn() *fakeBookmarkConn {
	return &fakeBookmarkConn{supported: true}
}

func (f *fakeBookmarkConn) Kind() backend.Kind { return backend.Shiki }

func (f *fakeBookmarkConn) PageBookmarksSupported(ctx context.Context) (bool, error) {
	f.mu.Lock()
	f.supportCalls++
	sup, err := f.supported, f.supportedErr
	f.mu.Unlock()
	if err != nil {
		return false, err
	}
	return sup, nil
}

func (f *fakeBookmarkConn) PageBookmarks(ctx context.Context, q backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
	f.mu.Lock()
	f.pageCalls = append(f.pageCalls, q)
	fn := f.pageFn
	f.mu.Unlock()
	if fn == nil {
		return backend.Page[backend.PageBookmark]{Total: -1}, nil
	}
	return fn(ctx, q)
}

func (f *fakeBookmarkConn) MangaSummaries(ctx context.Context, ids []int) ([]backend.Manga, error) {
	f.mu.Lock()
	f.summaryCalls = append(f.summaryCalls, slices.Clone(ids))
	fn := f.summaryFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, ids)
	}
	out := make([]backend.Manga, 0, len(ids))
	for _, id := range ids {
		out = append(out, backend.Manga{
			ID:       id,
			Title:    "Manga",
			Cover:    "/api/v1/manga/thumb",
			SourceID: "100",
		})
	}
	return out, nil
}

func (f *fakeBookmarkConn) MangaDetail(ctx context.Context, id int, fromSource bool) (backend.MangaDetail, error) {
	f.mu.Lock()
	f.detailCalls = append(f.detailCalls, id)
	fn := f.detailFn
	f.mu.Unlock()
	if fn == nil {
		return backend.MangaDetail{}, errors.New("unexpected MangaDetail call")
	}
	return fn(ctx, id, fromSource)
}

func (f *fakeBookmarkConn) SetPageBookmarks(ctx context.Context, chapter int, pages []int) error {
	f.mu.Lock()
	f.setMarksCalls = append(f.setMarksCalls, bookmarkWriteCall{chapter: chapter, pages: slices.Clone(pages)})
	fn := f.setMarksFn
	f.mu.Unlock()
	if fn == nil {
		return nil
	}
	return fn(ctx, chapter, slices.Clone(pages))
}

func (f *fakeBookmarkConn) ChapterPages(ctx context.Context, chapter int) ([]string, error) {
	f.mu.Lock()
	fn := f.chapterPagesFn
	f.mu.Unlock()
	if fn == nil {
		return []string{"/api/v1/page/0.png", "/api/v1/page/1.png"}, nil
	}
	return fn(ctx, chapter)
}

func (f *fakeBookmarkConn) Library(context.Context) (backend.Library, error) {
	return backend.Library{}, nil
}

func (f *fakeBookmarkConn) GlobalMeta(context.Context, string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (f *fakeBookmarkConn) GlobalMetaKeys(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (f *fakeBookmarkConn) Fetch(ctx context.Context, p string) ([]byte, error) {
	f.mu.Lock()
	f.fetchCalls = append(f.fetchCalls, p)
	fn := f.fetchFn
	f.mu.Unlock()
	if fn == nil {
		return makeGalleryTestPNG(tColor(10, 20, 30)), nil
	}
	return fn(ctx, p)
}

type unsupportedBookmarkConn struct {
	backend.Conn
}

func (unsupportedBookmarkConn) Kind() backend.Kind { return backend.Suwayomi }

func tColor(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 255} }

func makeGalleryTestPNG(c color.NRGBA) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

type galleryTestRig struct {
	t     *testing.T
	a     *app
	conn  *fakeBookmarkConn
	mu    sync.Mutex
	queue []func()
	wake  chan struct{}
}

func newGalleryTestRig(t *testing.T, conn *fakeBookmarkConn) *galleryTestRig {
	t.Helper()
	rig := &galleryTestRig{
		t:    t,
		conn: conn,
		wake: make(chan struct{}, 64),
	}
	cfg := &config{
		path:     filepath.Join(t.TempDir(), "config.json"),
		NSFWHide: "on",
		NSFWBlur: "on",
	}
	post := func(fn func()) {
		rig.mu.Lock()
		rig.queue = append(rig.queue, fn)
		rig.mu.Unlock()
		select {
		case rig.wake <- struct{}{}:
		default:
		}
	}
	a := newApp(cfg, nil, post)
	a.conn = conn
	a.info = backend.ServerInfo{
		Name:     "Shiki Test",
		Instance: backend.Instance{Kind: backend.Shiki, ID: "inst-test"},
	}
	a.account = backend.AccountOf(a.info.Instance, 7)
	// Configure resolved non-NSFW marks so privacy checks pass unless a test overrides them.
	a.libraryLoaded = true
	a.marks = markState{
		user:  new(7),
		loads: map[string]*markLoad{marks.NSFW: {ok: true}},
		adult: map[string]bool{},
	}
	rig.a = a
	t.Cleanup(func() {
		a.resetSession()
		a.bmMediaWork.Wait()
	})
	return rig
}

func (r *galleryTestRig) drainOnce() int {
	r.mu.Lock()
	fns := r.queue
	r.queue = nil
	r.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
	return len(fns)
}

// settle runs the callbacks of all background work. bmMediaWork alone is not
// enough: a job leaves it just before it posts its callback.
func (r *galleryTestRig) settle() {
	r.t.Helper()
	r.a.bmMediaWork.Wait()
	r.waitUntil("background work", func() bool { return r.a.inflight.Load() == 0 })
}

func (r *galleryTestRig) waitUntil(desc string, cond func() bool) {
	r.t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		r.drainOnce()
		if cond() {
			return
		}
		select {
		case <-r.wake:
		case <-deadline.C:
			r.t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func TestBookmarkGalleryPaginationEmptyPagesDedupAndBatching(t *testing.T) {
	conn := newFakeBookmarkConn()
	t1 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	t2 := t1.Add(-time.Hour)
	t3 := t1.Add(-2 * time.Hour)
	conn.pageFn = func(_ context.Context, q backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
		switch q.Cursor {
		case "":
			return backend.Page[backend.PageBookmark]{Items: nil, Next: "c2", Total: -1}, nil
		case "c2":
			return backend.Page[backend.PageBookmark]{Items: nil, Next: "c3", Total: -1}, nil
		case "c3":
			return backend.Page[backend.PageBookmark]{
				Items: []backend.PageBookmark{
					{WorkID: 10, MangaID: 1, Title: "Dawn", ChapterID: 11, ChapterName: "Ch 1", SourceID: "50", SourceName: "Alpha", SourceAvailable: true, Page: 2, CreatedAt: t1},
					{WorkID: 10, MangaID: 1, Title: "Dawn", ChapterID: 11, ChapterName: "Ch 1", SourceID: "50", SourceName: "Alpha", SourceAvailable: true, Page: 2, CreatedAt: t1}, // duplicate
					{WorkID: 20, MangaID: 2, Title: "Harbor", ChapterID: 22, ChapterName: "Ch 2", SourceID: "60", SourceName: "Beta", SourceAvailable: false, Page: 0, CreatedAt: t2},
				},
				Next:  "c4",
				Total: -1,
			}, nil
		case "c4":
			return backend.Page[backend.PageBookmark]{
				Items: []backend.PageBookmark{
					{WorkID: 10, MangaID: 1, Title: "Dawn", ChapterID: 11, ChapterName: "Ch 1", SourceID: "50", SourceName: "Alpha", SourceAvailable: true, Page: 2, CreatedAt: t1}, // cross-page duplicate
					{WorkID: 20, MangaID: 2, Title: "Harbor", ChapterID: 23, ChapterName: "Ch 3", ChapterMissing: true, SourceID: "60", SourceName: "Beta", SourceAvailable: false, Page: 4, CreatedAt: t3},
				},
				Next:  "",
				Total: -1,
			}, nil
		default:
			t.Fatalf("unexpected cursor %q", q.Cursor)
			return backend.Page[backend.PageBookmark]{}, nil
		}
	}
	conn.summaryFn = func(_ context.Context, ids []int) ([]backend.Manga, error) {
		return []backend.Manga{
			{ID: 1, Title: "Dawn", Cover: "/api/v1/manga/1/cover", SourceID: "50"},
			{ID: 2, Title: "Harbor", Cover: "https://leak.example/cover?token=secret", SourceID: "60"},
		}, nil
	}

	rig := newGalleryTestRig(t, conn)
	rig.a.loadBookmarkGallery(bookmarkGalleryFilter{Limit: 10}, false)
	rig.waitUntil("gallery ready", func() bool {
		return rig.a.bookmarkGallery.state == bookmarkGalleryReady
	})

	snap := rig.a.bookmarkGalleryView()
	if snap.State != bookmarkGalleryReady || len(snap.Items) != 3 {
		t.Fatalf("got state=%v items=%d; want ready, 3", snap.State, len(snap.Items))
	}
	if snap.HasMore {
		t.Fatal("expected HasMore=false after empty Next cursor")
	}
	if got := len(conn.pageCalls); got != 4 {
		t.Fatalf("expected 4 cursor hops (skipping 2 empty pages), got %d", got)
	}
	// MangaSummaries must be fetched ONCE for the unique batch [1, 2], never N+1.
	if got := len(conn.summaryCalls); got != 1 || !slices.Equal(conn.summaryCalls[0], []int{1, 2}) {
		t.Fatalf("unexpected MangaSummaries calls: %v; want [[1 2]]", conn.summaryCalls)
	}
	if !snap.Items[0].HasCover || snap.Items[0].cover != "/api/v1/manga/1/cover" {
		t.Fatalf("expected sanitized cover for manga 1, got HasCover=%v cover=%q", snap.Items[0].HasCover, snap.Items[0].cover)
	}
	if snap.Items[1].HasCover || snap.Items[1].cover != "" {
		t.Fatalf("expected unsafe URL with query token to be stripped, got HasCover=%v cover=%q", snap.Items[1].HasCover, snap.Items[1].cover)
	}
	target := snap.Items[2].JumpTarget()
	if target.WorkID != 20 || target.MangaID != 2 || target.ChapterID != 23 || target.Page != 4 || !target.ChapterMissing || target.SourceAvailable {
		t.Fatalf("unexpected jump target: %+v", target)
	}
}

func TestBookmarkGalleryRepeatedCursorAndMaxHops(t *testing.T) {
	t.Run("same cursor", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		conn.pageFn = func(_ context.Context, q backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
			return backend.Page[backend.PageBookmark]{Next: "stuck", Total: -1}, nil
		}
		rig := newGalleryTestRig(t, conn)
		rig.a.loadBookmarkGallery(bookmarkGalleryFilter{Limit: 10}, false)
		rig.waitUntil("cursor loop error", func() bool {
			return rig.a.bookmarkGallery.state == bookmarkGalleryFailed
		})
		if !errors.Is(rig.a.bookmarkGallery.err, errBookmarkCursorLoop) {
			t.Fatalf("got err=%v; want %v", rig.a.bookmarkGallery.err, errBookmarkCursorLoop)
		}
	})

	t.Run("cycle cursor", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		conn.pageFn = func(_ context.Context, q backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
			if q.Cursor == "" || q.Cursor == "b" {
				return backend.Page[backend.PageBookmark]{Next: "a", Total: -1}, nil
			}
			return backend.Page[backend.PageBookmark]{Next: "b", Total: -1}, nil
		}
		rig := newGalleryTestRig(t, conn)
		rig.a.loadBookmarkGallery(bookmarkGalleryFilter{Limit: 10}, false)
		rig.waitUntil("cursor cycle error", func() bool {
			return rig.a.bookmarkGallery.state == bookmarkGalleryFailed
		})
		if !errors.Is(rig.a.bookmarkGallery.err, errBookmarkCursorLoop) {
			t.Fatalf("got err=%v; want %v", rig.a.bookmarkGallery.err, errBookmarkCursorLoop)
		}
	})

	t.Run("max hops empty pages", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		var n int
		conn.pageFn = func(_ context.Context, q backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
			n++
			return backend.Page[backend.PageBookmark]{Next: "c" + string(rune('a'+n%26)) + string(rune('0'+n/26)), Total: -1}, nil
		}
		rig := newGalleryTestRig(t, conn)
		rig.a.loadBookmarkGallery(bookmarkGalleryFilter{Limit: 10}, false)
		rig.waitUntil("max hops error", func() bool {
			return rig.a.bookmarkGallery.state == bookmarkGalleryFailed
		})
		if !errors.Is(rig.a.bookmarkGallery.err, errBookmarkMaxHops) {
			t.Fatalf("got err=%v; want %v", rig.a.bookmarkGallery.err, errBookmarkMaxHops)
		}
		if len(conn.pageCalls) != bookmarkGalleryMaxHops {
			t.Fatalf("expected %d hops, got %d", bookmarkGalleryMaxHops, len(conn.pageCalls))
		}
	})
}

func TestBookmarkGalleryUnsupportedAndLoadMore(t *testing.T) {
	t.Run("interface absent", func(t *testing.T) {
		rig := newGalleryTestRig(t, newFakeBookmarkConn())
		rig.a.conn = unsupportedBookmarkConn{}
		rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
		rig.waitUntil("unsupported", func() bool {
			return rig.a.bookmarkGallery.state == bookmarkGalleryUnsupported
		})
	})

	t.Run("api level too old", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		conn.supported = false
		rig := newGalleryTestRig(t, conn)
		rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
		rig.waitUntil("unsupported", func() bool {
			return rig.a.bookmarkGallery.state == bookmarkGalleryUnsupported
		})
		if len(conn.pageCalls) != 0 {
			t.Fatalf("expected zero PageBookmarks calls when unsupported, got %d", len(conn.pageCalls))
		}
	})

	t.Run("loadMore preserves filter and deduplicates", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		t1 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		conn.pageFn = func(_ context.Context, q backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
			if q.WorkID != 77 || q.MangaID != 9 {
				t.Errorf("filter lost on query: %+v", q)
			}
			if q.Cursor == "" {
				return backend.Page[backend.PageBookmark]{
					Items: []backend.PageBookmark{{WorkID: 77, MangaID: 9, Title: "W", ChapterID: 1, SourceID: "5", Page: 0, CreatedAt: t1}},
					Next:  "p2",
				}, nil
			}
			return backend.Page[backend.PageBookmark]{
				Items: []backend.PageBookmark{
					{WorkID: 77, MangaID: 9, Title: "W", ChapterID: 1, SourceID: "5", Page: 0, CreatedAt: t1},
					{WorkID: 77, MangaID: 9, Title: "W", ChapterID: 1, SourceID: "5", Page: 3, CreatedAt: t1.Add(-time.Minute)},
				},
				Next: "",
			}, nil
		}
		rig := newGalleryTestRig(t, conn)
		rig.a.loadBookmarkGallery(bookmarkGalleryFilter{WorkID: 77, MangaID: 9, Limit: 1}, false)
		rig.waitUntil("page 1 ready", func() bool {
			return rig.a.bookmarkGallery.state == bookmarkGalleryReady && rig.a.bookmarkGallery.hasMore
		})
		// Passing a different filter on loadMore must be ignored in favor of active scope.
		rig.a.loadBookmarkGallery(bookmarkGalleryFilter{WorkID: 999}, true)
		rig.waitUntil("page 2 ready", func() bool {
			return rig.a.bookmarkGallery.state == bookmarkGalleryReady && !rig.a.bookmarkGallery.hasMore
		})
		snap := rig.a.bookmarkGalleryView()
		if len(snap.Items) != 2 {
			t.Fatalf("got %d items after loadMore; want 2", len(snap.Items))
		}
	})
}

func TestBookmarkGalleryGroupingAndSorting(t *testing.T) {
	tNew := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	tOld := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	items := []BookmarkGalleryItem{
		{Key: bookmarkmedia.Key{MangaID: 2, ChapterID: 20, Page: 5}, WorkID: 0, MangaID: 2, Title: "Standalone", ChapterID: 20, SourceID: "s1", SourceName: "Src One", Page: 5}, // undated
		{Key: bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: 2}, WorkID: 100, MangaID: 1, Title: "Beta", ChapterID: 10, SourceID: "s2", SourceName: "Src Two", Page: 2, CreatedAt: tOld},
		{Key: bookmarkmedia.Key{MangaID: 3, ChapterID: 30, Page: 0}, WorkID: 50, MangaID: 3, Title: "Alpha", ChapterID: 30, SourceID: "s1", SourceName: "Src One", Page: 0, CreatedAt: tNew},
	}

	tests := []struct {
		name  string
		order bookmarkGallerySort
		want  []int // MangaID order
	}{
		{name: "newest undated last", order: sortNewest, want: []int{3, 1, 2}},
		{name: "oldest undated last", order: sortOldest, want: []int{1, 3, 2}},
		{name: "work standalone last", order: sortWork, want: []int{3, 1, 2}},
		{name: "page canonical", order: sortPage, want: []int{1, 2, 3}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cp := slices.Clone(items)
			sortBookmarkGalleryItems(cp, tc.order)
			got := make([]int, len(cp))
			for i, it := range cp {
				got[i] = it.MangaID
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("sort %v yielded manga order %v; want %v", tc.order, got, tc.want)
			}
		})
	}

	sorted := slices.Clone(items)
	sortBookmarkGalleryItems(sorted, sortNewest)

	if g := groupBookmarkGalleryItems(sorted, groupByNone); len(g) != 1 || len(g[0].Items) != 3 {
		t.Fatalf("groupByNone unexpected: %+v", g)
	}
	if g := groupBookmarkGalleryItems(sorted, groupByWork); len(g) != 3 || g[0].Key != "work:50" || g[2].Key != "manga:2" {
		t.Fatalf("groupByWork unexpected: %+v", g)
	}
	if g := groupBookmarkGalleryItems(sorted, groupBySource); len(g) != 2 || g[0].Key != "source:s1" || len(g[0].Items) != 2 || g[1].Key != "source:s2" {
		t.Fatalf("groupBySource unexpected: %+v", g)
	}
}

func TestBookmarkGalleryNSFWAndPrivacyFailClosed(t *testing.T) {
	conn := newFakeBookmarkConn()
	tNew := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	tOld := tNew.Add(-time.Hour)
	conn.pageFn = func(_ context.Context, q backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
		return backend.Page[backend.PageBookmark]{
			Items: []backend.PageBookmark{
				{WorkID: 1, MangaID: 10, Title: "Safe Title", ChapterID: 101, SourceID: "safe-src", SourceName: "Safe", SourceAvailable: true, Page: 1, CreatedAt: tNew},
				{WorkID: 2, MangaID: 20, Title: "Secret Adult Title", ChapterID: 201, SourceID: "adult-src", SourceName: "Adult", SourceAvailable: true, Page: 2, CreatedAt: tOld},
			},
			Next: "",
		}, nil
	}
	conn.summaryFn = func(_ context.Context, ids []int) ([]backend.Manga, error) {
		return []backend.Manga{
			{ID: 10, Title: "Safe Title", Cover: "/api/v1/manga/10/cover", SourceID: "safe-src"},
			{ID: 20, Title: "Secret Adult Title", Cover: "/api/v1/manga/20/cover", SourceID: "adult-src"},
		}, nil
	}

	rig := newGalleryTestRig(t, conn)
	// Simulate marks still loading -> MUST fail closed!
	rig.a.marks.loads[marks.NSFW].ok = false
	rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
	rig.waitUntil("loaded while privacy pending", func() bool {
		return rig.a.bookmarkGallery.state == bookmarkGalleryReady
	})

	pendingSnap := rig.a.bookmarkGalleryView()
	if !pendingSnap.PrivacyPending || len(pendingSnap.Items) != 0 || pendingSnap.HiddenCount != 2 || len(pendingSnap.Groups) != 0 {
		t.Fatalf("fail-closed check failed: %+v", pendingSnap)
	}
	if rig.a.strays[10] != nil || rig.a.strays[20] != nil {
		t.Fatalf("hidden manga entries polluted strays cache: stray10=%+v stray20=%+v", rig.a.strays[10], rig.a.strays[20])
	}

	// Now finish loading marks with "adult-src" marked NSFW.
	rig.a.marks.loads[marks.NSFW].ok = true
	rig.a.marks.adult["adult-src"] = true
	rig.a.marks.rev++

	filteredSnap := rig.a.bookmarkGalleryView()
	if filteredSnap.PrivacyPending || len(filteredSnap.Items) != 1 || filteredSnap.HiddenCount != 1 {
		t.Fatalf("expected 1 visible and 1 hidden item, got %+v", filteredSnap)
	}
	if filteredSnap.Items[0].MangaID != 10 || filteredSnap.Items[0].Blurred {
		t.Fatalf("unexpected visible item: %+v", filteredSnap.Items[0])
	}

	// Disable hide, keep blur: adult item appears blurred with accurate reason.
	rig.a.cfg.NSFWHide = "off"
	blurSnap := rig.a.bookmarkGalleryView()
	if len(blurSnap.Items) != 2 || blurSnap.HiddenCount != 0 {
		t.Fatalf("expected 2 items with hide off, got %+v", blurSnap)
	}
	if !blurSnap.Items[1].Blurred || blurSnap.Items[1].NSFWReason != marks.NSFWSource {
		t.Fatalf("expected blurred NSFWSource on stray manga 20, got Blurred=%v reason=%v", blurSnap.Items[1].Blurred, blurSnap.Items[1].NSFWReason)
	}

	// Shift+H temporary reveal bypasses both hide and blur.
	rig.a.cfg.NSFWHide = "on"
	rig.a.nsfwRevealed = true
	revealSnap := rig.a.bookmarkGalleryView()
	if len(revealSnap.Items) != 2 || revealSnap.Items[0].Blurred || revealSnap.Items[1].Blurred {
		t.Fatalf("expected revealed unblurred items, got %+v", revealSnap)
	}
	// Turning reveal back off immediately hides the adult item again.
	rig.a.nsfwRevealed = false
	rehiddenSnap := rig.a.bookmarkGalleryView()
	if len(rehiddenSnap.Items) != 1 || rehiddenSnap.HiddenCount != 1 {
		t.Fatalf("expected adult item re-hidden, got %+v", rehiddenSnap)
	}

	// Non-library item with empty SourceID fails closed when any source is marked NSFW
	// OR when MangaSummaries failed for that ID.
	t.Run("unknown source fails closed", func(t *testing.T) {
		c2 := newFakeBookmarkConn()
		c2.pageFn = func(_ context.Context, _ backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
			return backend.Page[backend.PageBookmark]{
				Items: []backend.PageBookmark{
					{WorkID: 3, MangaID: 30, Title: "Unknown Source Title", ChapterID: 301, SourceID: "", SourceAvailable: true, Page: 0, CreatedAt: tNew},
				},
			}, nil
		}
		c2.summaryFn = func(_ context.Context, _ []int) ([]backend.Manga, error) {
			return nil, errors.New("temporary summaries outage")
		}
		r2 := newGalleryTestRig(t, c2)
		r2.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
		r2.waitUntil("loaded with failed summaries", func() bool {
			return r2.a.bookmarkGallery.state == bookmarkGalleryReady
		})
		sFail := r2.a.bookmarkGalleryView()
		if !sFail.PrivacyPending || len(sFail.Items) != 0 || sFail.HiddenCount != 1 {
			t.Fatalf("expected fail-closed when MangaSummaries failed for unknown source, got %+v", sFail)
		}
		if r2.a.strays[30] != nil {
			t.Fatalf("fail-closed item polluted strays: %+v", r2.a.strays[30])
		}

		// Even without metaFailed, if any adult/marked source exists, unknown source stays hidden.
		delete(r2.a.bookmarkGallery.metaFailed, 30)
		r2.a.marks.adult["some-adult-src"] = true
		r2.a.marks.rev++
		sAdult := r2.a.bookmarkGalleryView()
		if !sAdult.PrivacyPending || len(sAdult.Items) != 0 || sAdult.HiddenCount != 1 {
			t.Fatalf("expected fail-closed when marked source exists and item source is empty, got %+v", sAdult)
		}
	})
}

func TestBookmarkGallerySpreadPageResolution(t *testing.T) {
	tests := []struct {
		name      string
		spread    []int
		selected  int
		wantPage  int
		wantPos   int
		wantMulti bool
		wantOK    bool
	}{
		{name: "single page", spread: []int{3}, selected: 3, wantPage: 3, wantPos: 0, wantMulti: false, wantOK: true},
		{name: "LTR right page", spread: []int{4, 5}, selected: 5, wantPage: 5, wantPos: 1, wantMulti: true, wantOK: true},
		{name: "RTL right-side earlier page", spread: []int{5, 4}, selected: 5, wantPage: 5, wantPos: 0, wantMulti: true, wantOK: true},
		{name: "RTL left-side later page", spread: []int{5, 4}, selected: 4, wantPage: 4, wantPos: 1, wantMulti: true, wantOK: true},
		{name: "not in spread", spread: []int{4, 5}, selected: 6, wantOK: false},
		{name: "negative selected", spread: []int{0, 1}, selected: -1, wantOK: false},
		{name: "empty spread", spread: nil, selected: 0, wantOK: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page, ok := resolveSpreadBookmarkPage(tc.spread, tc.selected)
			if ok != tc.wantOK || page != tc.wantPage {
				t.Fatalf("resolveSpreadBookmarkPage(%v, %d) = (%d, %v); want (%d, %v)", tc.spread, tc.selected, page, ok, tc.wantPage, tc.wantOK)
			}
			info, ok2 := resolveBookmarkSpread(tc.spread, tc.selected)
			if ok2 != tc.wantOK {
				t.Fatalf("resolveBookmarkSpread ok = %v; want %v", ok2, tc.wantOK)
			}
			if ok2 && (info.ActualPage != tc.wantPage || info.SpreadPos != tc.wantPos || info.IsSpread != tc.wantMulti) {
				t.Fatalf("unexpected spread info: %+v", info)
			}
		})
	}
}

func TestBookmarkGallerySafeBatchRemovalFetchesFullList(t *testing.T) {
	conn := newFakeBookmarkConn()
	// Gallery only shows page 2 of chapter 101; server actually has [0, 2, 5, 9].
	conn.detailFn = func(_ context.Context, id int, _ bool) (backend.MangaDetail, error) {
		switch id {
		case 10:
			return backend.MangaDetail{
				Title: "Manga 10",
				Chapters: []backend.Chapter{
					{ID: 101, Name: "Ch 1", PageBookmarks: []int{0, 2, 5, 9}},
					{ID: 102, Name: "Ch 2", PageBookmarks: []int{4}},
				},
			}, nil
		case 20:
			return backend.MangaDetail{
				Title:                "Manga 20",
				PageBookmarksUnknown: true,
				Chapters:             []backend.Chapter{{ID: 201, Name: "Ch 1"}},
			}, nil
		default:
			return backend.MangaDetail{}, errors.New("unexpected detail")
		}
	}

	rig := newGalleryTestRig(t, conn)
	g := rig.a.ensureBookmarkGallery()
	g.state = bookmarkGalleryReady
	g.raw = []backend.PageBookmark{
		{MangaID: 10, ChapterID: 101, Page: 2},
		{MangaID: 10, ChapterID: 102, Page: 4},
	}
	g.seen = map[bookmarkmedia.Key]struct{}{
		{MangaID: 10, ChapterID: 101, Page: 2}: {},
		{MangaID: 10, ChapterID: 102, Page: 4}: {},
	}

	var got bookmarkRemovalResult
	done := false
	rig.a.removeBookmarkPages([]bookmarkRemovalTarget{
		{MangaID: 10, ChapterID: 101, Pages: []int{2, 99}},
		{MangaID: 10, ChapterID: 102, Pages: []int{4}},
		{MangaID: 20, ChapterID: 201, Pages: []int{1}},
	}, func(res bookmarkRemovalResult) {
		got = res
		done = true
	})

	rig.waitUntil("batch removal settled", func() bool { return done })

	// Manga 10 must fetch MangaDetail ONCE even though 2 chapters were removed.
	manga10Fetches := 0
	for _, id := range conn.detailCalls {
		if id == 10 {
			manga10Fetches++
		}
	}
	if manga10Fetches != 1 {
		t.Fatalf("expected 1 MangaDetail fetch for manga 10, got %d (all: %v)", manga10Fetches, conn.detailCalls)
	}
	// Verify authoritative remaining lists (preserving 0, 5, 9 on ch 101; empty list on ch 102).
	if len(conn.setMarksCalls) != 2 {
		t.Fatalf("expected 2 SetPageBookmarks writes, got %+v", conn.setMarksCalls)
	}
	writes := map[int][]int{}
	for _, w := range conn.setMarksCalls {
		writes[w.chapter] = w.pages
	}
	if !slices.Equal(writes[101], []int{0, 5, 9}) {
		t.Fatalf("ch 101 write = %v; want [0 5 9] (un-shown bookmarks must survive!)", writes[101])
	}
	if len(writes[102]) != 0 || writes[102] == nil {
		t.Fatalf("ch 102 write = %#v; want []int{}", writes[102])
	}
	if len(got.Succeeded) != 2 || len(got.Failed) != 1 || !got.Partial() {
		t.Fatalf("unexpected removal summary: %+v", got)
	}
	if !errors.Is(got.Failed[0].Err, errBookmarkAccountUnknown) {
		t.Fatalf("expected errBookmarkAccountUnknown for manga 20, got %v", got.Failed[0].Err)
	}
	if len(g.raw) != 0 || g.state != bookmarkGalleryEmpty {
		t.Fatalf("expected gallery pruned to empty after removal, got raw=%d state=%v", len(g.raw), g.state)
	}
}

func TestBookmarkGalleryBatchRemovalRestorePendingDistrustAndLiveDetail(t *testing.T) {
	t.Run("blocked during backup restore", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		rig := newGalleryTestRig(t, conn)
		rig.a.backupView = &backupView{restoring: true}

		var got bookmarkRemovalResult
		rig.a.removeBookmarkPages([]bookmarkRemovalTarget{{MangaID: 1, ChapterID: 10, Pages: []int{2}}}, func(res bookmarkRemovalResult) {
			got = res
		})
		if len(got.Busy) != 1 || !errors.Is(got.Busy[0].Err, errBookmarkRestoreRunning) {
			t.Fatalf("expected Busy restore error, got %+v", got)
		}
		if len(conn.detailCalls) != 0 || len(conn.setMarksCalls) != 0 {
			t.Fatal("expected zero server calls during restore")
		}
	})

	t.Run("pending lock partial success and distrust on errors", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		var accountUnknown bool
		var mu sync.Mutex
		conn.setMarksFn = func(_ context.Context, chapter int, _ []int) error {
			switch chapter {
			case 102:
				return backend.ErrBookmarkUnconfirmed
			case 103:
				mu.Lock()
				accountUnknown = true
				mu.Unlock()
				return backend.ErrAccountUnknown
			default:
				return nil
			}
		}
		// The refetch that restores trust must not land before the removal reports.
		reported := make(chan struct{})
		conn.detailFn = func(ctx context.Context, id int, _ bool) (backend.MangaDetail, error) {
			select {
			case <-reported:
			case <-ctx.Done():
				return backend.MangaDetail{}, ctx.Err()
			}
			mu.Lock()
			unk := accountUnknown
			mu.Unlock()
			return backend.MangaDetail{
				Title:                "Manga",
				PageBookmarksUnknown: unk,
				Chapters:             []backend.Chapter{{ID: 101, PageBookmarks: []int{1, 2}}, {ID: 102, PageBookmarks: []int{3, 4}}, {ID: 103, PageBookmarks: []int{5}}},
			}, nil
		}

		rig := newGalleryTestRig(t, conn)
		live := &detail{
			m:     &manga{id: 10, title: "Live"},
			fresh: true,
			chapters: []chapter{
				{id: 101, pageMarks: []int{1, 2}},
				{id: 102, pageMarks: []int{3, 4}},
				{id: 103, pageMarks: []int{5}},
				{id: 104, pageMarks: []int{6}},
			},
		}
		rig.a.detail = live
		// Hold a pending lock on ch 104.
		rig.a.bookmarkSnapshot()
		rig.a.bookmarks.pages[104] = pageBookmarkState{pending: true}

		var got bookmarkRemovalResult
		var staleAtDone, unknownAtDone bool
		done := false
		rig.a.removeBookmarkPages([]bookmarkRemovalTarget{
			{MangaID: 10, ChapterID: 101, Pages: []int{1}},
			{MangaID: 10, ChapterID: 102, Pages: []int{3}},
			{MangaID: 10, ChapterID: 103, Pages: []int{5}},
			{MangaID: 10, ChapterID: 104, Pages: []int{6}},
		}, func(res bookmarkRemovalResult) {
			got = res
			staleAtDone = live.pageMarksStale
			unknownAtDone = live.pageMarksUnknown
			done = true
			close(reported)
		})

		rig.waitUntil("partial removal settled", func() bool { return done })
		if len(got.Succeeded) != 1 || got.Succeeded[0].ChapterID != 101 {
			t.Fatalf("expected ch 101 succeeded, got %+v", got)
		}
		if len(got.Failed) != 2 || len(got.Busy) != 1 || got.Busy[0].ChapterID != 104 {
			t.Fatalf("expected 2 failed + 1 busy, got %+v", got)
		}
		if !got.Partial() {
			t.Fatal("expected Partial() == true")
		}
		if rig.a.bookmarks.pagesDistrusted[10] == 0 {
			t.Fatal("expected pagesDistrusted[10] bumped after write errors")
		}
		if !staleAtDone || !unknownAtDone {
			t.Fatalf("expected live detail marked stale+unknown after ErrBookmarkUnconfirmed/ErrAccountUnknown, got stale=%v unknown=%v", staleAtDone, unknownAtDone)
		}
	})

	t.Run("reuses verified writable live detail without refetch", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		rig := newGalleryTestRig(t, conn)
		live := &detail{
			m:        &manga{id: 30, title: "LiveWritable"},
			fresh:    true,
			chapters: []chapter{{id: 301, pageMarks: []int{0, 2, 4}}},
		}
		rig.a.detail = live

		var got bookmarkRemovalResult
		done := false
		rig.a.removeBookmarkPages([]bookmarkRemovalTarget{
			{MangaID: 30, ChapterID: 301, Pages: []int{2}},
		}, func(res bookmarkRemovalResult) {
			got = res
			done = true
		})

		rig.waitUntil("live detail removal settled", func() bool { return done })
		if len(conn.detailCalls) != 0 {
			t.Fatalf("expected zero MangaDetail fetches when live detail is writable, got %v", conn.detailCalls)
		}
		if len(conn.setMarksCalls) != 1 || !slices.Equal(conn.setMarksCalls[0].pages, []int{0, 4}) {
			t.Fatalf("unexpected write calls: %+v", conn.setMarksCalls)
		}
		if len(got.Succeeded) != 1 || !slices.Equal(live.chapters[0].pageMarks, []int{0, 4}) {
			t.Fatalf("expected live detail synced to [0 4], got res=%+v marks=%v", got, live.chapters[0].pageMarks)
		}
	})
}

func TestBookmarkGalleryOriginalMediaLifecycleAndIsolation(t *testing.T) {
	pngData := makeGalleryTestPNG(tColor(120, 80, 200))
	conn := newFakeBookmarkConn()
	conn.chapterPagesFn = func(_ context.Context, _ int) ([]string, error) {
		return []string{"/api/v1/page/0.png", "/api/v1/page/1.png?sig=abc"}, nil
	}
	conn.fetchFn = func(_ context.Context, _ string) ([]byte, error) {
		return pngData, nil
	}

	rig := newGalleryTestRig(t, conn)
	item := BookmarkGalleryItem{
		Key:             bookmarkmedia.Key{MangaID: 5, ChapterID: 51, Page: 1},
		WorkID:          500,
		MangaID:         5,
		Title:           "Starlight",
		ChapterID:       51,
		ChapterName:     "Ch 1",
		ChapterMissing:  false,
		SourceID:        "src-1",
		SourceAvailable: true,
		Page:            1,
	}

	var firstRes bookmarkOriginalResult
	done1 := false
	rig.a.saveBookmarkOriginal(context.Background(), item, func(res bookmarkOriginalResult) {
		firstRes = res
		done1 = true
	})
	rig.waitUntil("original saved", func() bool { return done1 })
	if firstRes.State != bookmarkOriginalSaved || !firstRes.Created || firstRes.Err != nil {
		t.Fatalf("unexpected first save result: %+v", firstRes)
	}
	if len(conn.fetchCalls) != 1 {
		t.Fatalf("expected 1 Fetch call, got %d", len(conn.fetchCalls))
	}

	// Second save hits local store as duplicate without fetching network bytes.
	var dupRes bookmarkOriginalResult
	done2 := false
	rig.a.saveBookmarkOriginal(context.Background(), item, func(res bookmarkOriginalResult) {
		dupRes = res
		done2 = true
	})
	if !done2 || dupRes.State != bookmarkOriginalDuplicate || dupRes.Created {
		t.Fatalf("expected immediate duplicate result, got done=%v res=%+v", done2, dupRes)
	}
	if len(conn.fetchCalls) != 1 {
		t.Fatalf("duplicate save must not re-fetch, got %d calls", len(conn.fetchCalls))
	}

	// Stats & export.
	st, err := rig.a.bookmarkMediaStats()
	if err != nil || st.Count != 1 || st.TotalBytes != int64(len(pngData)) {
		t.Fatalf("unexpected stats: %+v err=%v", st, err)
	}
	exportDir := t.TempDir()
	exportedPath, err := rig.a.exportBookmarkOriginal(item.Key, exportDir, "Starlight Ch1 p2")
	if err != nil {
		t.Fatalf("export failed: %v", err)
	}
	gotBytes, err := os.ReadFile(exportedPath)
	if err != nil || !bytes.Equal(gotBytes, pngData) {
		t.Fatalf("exported image mismatch: err=%v len=%d", err, len(gotBytes))
	}

	// Offline / source unavailable still reports HasLocalOriginal == true.
	acctA := rig.a.account
	offStore, err := offline.Open(t.TempDir(), acctA, "https://offline.example")
	if err != nil {
		t.Fatalf("offline.Open failed: %v", err)
	}
	g := rig.a.ensureBookmarkGallery()
	g.state = bookmarkGalleryReady
	g.raw = []backend.PageBookmark{{
		WorkID: 500, MangaID: 5, Title: "Starlight", ChapterID: 51, ChapterName: "Ch 1",
		ChapterMissing: true, SourceID: "src-1", SourceAvailable: false, Page: 1,
	}}
	rig.a.conn = nil
	rig.a.off = &offlineState{store: offStore}
	offlineSnap := rig.a.bookmarkGalleryView()
	if len(offlineSnap.Items) != 1 || !offlineSnap.Items[0].HasLocalOriginal {
		t.Fatalf("expected local original usable offline even when source/chapter unavailable: %+v", offlineSnap.Items)
	}

	// Account switch isolation via resetSession().
	rig.a.resetSession()
	rig.a.conn = conn
	rig.a.account = backend.AccountOf(rig.a.info.Instance, 99) // Account B
	if rig.a.bookmarkGallery != nil {
		t.Fatal("expected bookmarkGallery cleared on resetSession()")
	}
	if _, hasFile, ok := rig.a.lookupBookmarkOriginal(item.Key); ok || hasFile {
		t.Fatal("Account B leaked Account A's saved bookmark original!")
	}
	stB, err := rig.a.bookmarkMediaStats()
	if err != nil || stB.Count != 0 {
		t.Fatalf("Account B stats leaked: %+v err=%v", stB, err)
	}

	// Switching back to Account A still sees Account A's original, and delete removes it.
	rig.a.resetSession()
	rig.a.conn = conn
	rig.a.account = acctA
	if _, hasFile, ok := rig.a.lookupBookmarkOriginal(item.Key); !ok || !hasFile {
		t.Fatal("Account A lost its saved original after round-trip switch")
	}
	rig.a.deleteBookmarkMediaForPages(item.Key.MangaID, item.Key.ChapterID, item.Key.Page)
	rig.settle()
	if _, hasFile, ok := rig.a.lookupBookmarkOriginal(item.Key); ok || hasFile {
		t.Fatal("deleted original still reported present")
	}

	// Missing config dir or unresolved account returns ErrNoLocation.
	rig.a.account = backend.Account{}
	if _, err := rig.a.bookmarkMediaStats(); !errors.Is(err, bookmarkmedia.ErrNoLocation) {
		t.Fatalf("expected ErrNoLocation for unresolved account, got %v", err)
	}
	rig.a.account = acctA
	rig.a.cfg.path = ""
	if _, err := rig.a.bookmarkMediaStats(); !errors.Is(err, bookmarkmedia.ErrNoLocation) {
		t.Fatalf("expected ErrNoLocation for empty config dir, got %v", err)
	}
}

func TestBookmarkGalleryPass2Regressions(t *testing.T) {
	t.Run("distrustAllPageMarks and togglePageBookmark mark gallery stale", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		rig := newGalleryTestRig(t, conn)
		g := rig.a.ensureBookmarkGallery()
		g.state = bookmarkGalleryReady
		g.stale = false

		rig.a.distrustAllPageMarks()
		if !g.stale {
			t.Fatal("distrustAllPageMarks must mark bookmarkGallery stale without a Change event")
		}

		// Successful togglePageBookmark also marks gallery stale.
		g.stale = false
		live := &detail{
			m:        &manga{id: 50, title: "Toggle"},
			fresh:    true,
			chapters: []chapter{{id: 501, pageMarks: []int{1}}},
		}
		rig.a.detail = live
		rig.a.togglePageBookmark(live, 501, 2)
		rig.waitUntil("togglePageBookmark settled", func() bool {
			return !rig.a.bookmarks.pages[501].pending
		})
		if !g.stale {
			t.Fatal("successful togglePageBookmark must mark bookmarkGallery stale")
		}
	})

	t.Run("removing all page 1 items keeps ready when hasMore", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		conn.detailFn = func(_ context.Context, _ int, _ bool) (backend.MangaDetail, error) {
			return backend.MangaDetail{
				Title:    "Page1",
				Chapters: []backend.Chapter{{ID: 601, PageBookmarks: []int{0}}},
			}, nil
		}
		rig := newGalleryTestRig(t, conn)
		g := rig.a.ensureBookmarkGallery()
		g.state = bookmarkGalleryReady
		g.raw = []backend.PageBookmark{{MangaID: 60, ChapterID: 601, Page: 0}}
		g.seen = map[bookmarkmedia.Key]struct{}{{MangaID: 60, ChapterID: 601, Page: 0}: {}}
		g.next = "cursor-page-2"
		g.hasMore = true

		done := false
		rig.a.removeBookmarkPages([]bookmarkRemovalTarget{{MangaID: 60, ChapterID: 601, Pages: []int{0}}}, func(bookmarkRemovalResult) {
			done = true
		})
		rig.waitUntil("removal settled", func() bool { return done })
		if g.state != bookmarkGalleryReady || !g.hasMore {
			t.Fatalf("expected state=ready and hasMore=true when unloaded pages remain, got state=%v hasMore=%v", g.state, g.hasMore)
		}
	})

	t.Run("reload replaces stale g.meta cache", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		pass := 1
		conn.pageFn = func(_ context.Context, _ backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
			if pass == 1 {
				return backend.Page[backend.PageBookmark]{
					Items: []backend.PageBookmark{{MangaID: 1, ChapterID: 11, SourceID: "s1", Page: 0}},
				}, nil
			}
			return backend.Page[backend.PageBookmark]{
				Items: []backend.PageBookmark{{MangaID: 2, ChapterID: 22, SourceID: "s1", Page: 0}},
			}, nil
		}
		conn.summaryFn = func(_ context.Context, ids []int) ([]backend.Manga, error) {
			if pass == 1 {
				return []backend.Manga{{ID: 1, Title: "Old Title", Cover: "/api/v1/old", SourceID: "s1"}}, nil
			}
			return []backend.Manga{{ID: 2, Title: "New Title", Cover: "/api/v1/new", SourceID: "s1"}}, nil
		}
		rig := newGalleryTestRig(t, conn)
		rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
		rig.waitUntil("first load", func() bool { return rig.a.bookmarkGallery.state == bookmarkGalleryReady })
		if _, ok := rig.a.bookmarkGallery.meta[1]; !ok {
			t.Fatal("expected manga 1 in meta cache")
		}

		pass = 2
		rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
		rig.waitUntil("second load", func() bool {
			return rig.a.bookmarkGallery.state == bookmarkGalleryReady && len(rig.a.bookmarkGallery.meta) == 1 && rig.a.bookmarkGallery.meta[2].title == "New Title"
		})
		if _, stale := rig.a.bookmarkGallery.meta[1]; stale {
			t.Fatal("stale meta entry for manga 1 survived !more reload")
		}
	})

	t.Run("bookmarkMediaStore reflects Rebuild clearing manifest error", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		rig := newGalleryTestRig(t, conn)
		dir := bookmarkmedia.Dir(rig.a.bookmarkMediaRoot(), rig.a.offlineOwner().Key())
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("{not-json"), 0o600); err != nil {
			t.Fatal(err)
		}
		st, err := rig.a.bookmarkMediaStore()
		if st == nil || !errors.Is(err, bookmarkmedia.ErrManifestCorrupt) {
			t.Fatalf("expected corrupt manifest error, got st=%v err=%v", st, err)
		}
		if _, err := st.Rebuild(); err != nil {
			t.Fatalf("Rebuild failed: %v", err)
		}
		_, errAfter := rig.a.bookmarkMediaStore()
		if errAfter != nil {
			t.Fatalf("expected nil error after Rebuild, got stale %v", errAfter)
		}
		if snap := rig.a.bookmarkGalleryView(); snap.MediaErr != nil {
			t.Fatalf("expected bookmarkGalleryView().MediaErr == nil after Rebuild, got %v", snap.MediaErr)
		}
	})

	t.Run("transient removal error fences without redundant refetch", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		conn.detailFn = func(_ context.Context, _ int, _ bool) (backend.MangaDetail, error) {
			return backend.MangaDetail{
				Title:    "Transient",
				Chapters: []backend.Chapter{{ID: 701, PageBookmarks: []int{1, 2}}},
			}, nil
		}
		conn.setMarksFn = func(_ context.Context, _ int, _ []int) error {
			return backend.ErrBookmarkUnconfirmed
		}
		rig := newGalleryTestRig(t, conn)
		var got bookmarkRemovalResult
		done := false
		rig.a.removeBookmarkPages([]bookmarkRemovalTarget{{MangaID: 70, ChapterID: 701, Pages: []int{1}}}, func(res bookmarkRemovalResult) {
			got = res
			done = true
		})
		rig.waitUntil("transient error settled", func() bool { return done })
		rig.waitUntil("all inflight drained", func() bool { return rig.a.inflight.Load() == 0 })
		if len(got.Failed) != 1 || rig.a.bookmarks.pagesDistrusted[70] == 0 {
			t.Fatalf("expected failure and distrust fence, got res=%+v distrusted=%v", got, rig.a.bookmarks.pagesDistrusted[70])
		}
		if len(conn.detailCalls) != 1 {
			t.Fatalf("expected exactly 1 MangaDetail call (no refetch on discarded transient detail), got %v", conn.detailCalls)
		}
	})

	t.Run("deleteBookmarkMediaForPages bumps mediaSeq and cancels in-flight save", func(t *testing.T) {
		entered := make(chan struct{})
		cancelled := make(chan struct{})
		release := make(chan struct{})
		conn := newFakeBookmarkConn()
		conn.fetchFn = func(ctx context.Context, _ string) ([]byte, error) {
			close(entered)
			select {
			case <-ctx.Done():
				close(cancelled)
				return nil, ctx.Err()
			case <-release:
				return makeGalleryTestPNG(tColor(1, 2, 3)), nil
			}
		}
		rig := newGalleryTestRig(t, conn)
		key := bookmarkmedia.Key{MangaID: 80, ChapterID: 801, Page: 0}
		callbackCalled := false
		rig.a.saveBookmarkOriginal(context.Background(), BookmarkGalleryItem{Key: key, MangaID: 80, ChapterID: 801, Page: 0}, func(bookmarkOriginalResult) {
			callbackCalled = true
		})
		<-entered
		seqBefore := rig.a.bookmarkGallery.mediaSeq
		rig.a.deleteBookmarkMediaForPages(key.MangaID, key.ChapterID, key.Page)
		<-cancelled
		close(release)
		rig.settle()
		if rig.a.bookmarkGallery.mediaSeq <= seqBefore {
			t.Fatal("expected mediaSeq bumped by deleteBookmarkMediaForPages")
		}
		if callbackCalled {
			t.Fatal("stale in-flight save callback fired after deleteBookmarkMediaForPages")
		}
		if ms := rig.a.bookmarkGallery.mediaStates[key]; ms.state != bookmarkOriginalNone {
			t.Fatalf("expected state reset to none, got %+v", ms)
		}
	})
}

func TestBookmarkGalleryOutOfOrderCancelRetryAndInvalidation(t *testing.T) {
	entered1 := make(chan struct{})
	release1 := make(chan struct{})
	var calls int
	var mu sync.Mutex

	baseTime := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	conn := newFakeBookmarkConn()
	conn.pageFn = func(ctx context.Context, _ backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
		mu.Lock()
		calls++
		id := calls
		mu.Unlock()
		switch id {
		case 1:
			close(entered1)
			<-release1
			return backend.Page[backend.PageBookmark]{
				Items: []backend.PageBookmark{{MangaID: 1, ChapterID: 11, Title: "Old", SourceID: "s1", Page: 0, CreatedAt: baseTime}},
			}, nil
		case 2:
			return backend.Page[backend.PageBookmark]{
				Items: []backend.PageBookmark{{MangaID: 2, ChapterID: 22, Title: "New", SourceID: "s1", Page: 1, CreatedAt: baseTime.Add(time.Minute)}},
			}, nil
		case 3:
			return backend.Page[backend.PageBookmark]{}, errors.New("temporary failure")
		default:
			return backend.Page[backend.PageBookmark]{
				Items: []backend.PageBookmark{{MangaID: 3, ChapterID: 33, Title: "Recovered", SourceID: "s1", Page: 2, CreatedAt: baseTime.Add(2 * time.Minute)}},
			}, nil
		}
	}

	rig := newGalleryTestRig(t, conn)
	// Start load #1 (blocked).
	rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
	<-entered1

	// Start load #2 (completes immediately).
	rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
	rig.waitUntil("load #2 ready", func() bool {
		return rig.a.bookmarkGallery.state == bookmarkGalleryReady
	})

	// Release load #1 -> must be discarded as out-of-order!
	close(release1)
	rig.waitUntil("load #1 drained", func() bool {
		return rig.a.inflight.Load() == 0
	})
	snap := rig.a.bookmarkGalleryView()
	if len(snap.Items) != 1 || snap.Items[0].MangaID != 2 {
		t.Fatalf("stale load #1 overwrote load #2: %+v", snap.Items)
	}

	// Retry after failure.
	rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
	rig.waitUntil("load #3 failed", func() bool {
		return rig.a.bookmarkGallery.state == bookmarkGalleryFailed
	})
	rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
	rig.waitUntil("load #4 recovered", func() bool {
		return rig.a.bookmarkGallery.state == bookmarkGalleryReady
	})
	if got := rig.a.bookmarkGalleryView().Items[0].MangaID; got != 3 {
		t.Fatalf("expected recovered item manga 3, got %d", got)
	}

	// Change.Meta / Change.AllManga / Change.Manga invalidation in applyChanges().
	for _, ch := range []backend.Change{
		{Meta: true},
		{AllManga: true},
		{Manga: []int{42}},
	} {
		rig.a.bookmarkGallery.stale = false
		rig.a.changes.Change = ch
		rig.a.applyChanges()
		if !rig.a.bookmarkGallery.stale {
			t.Fatalf("expected bookmarkGallery marked stale for change %+v", ch)
		}
		rig.waitUntil("applyChanges background drained", func() bool {
			return rig.a.inflight.Load() == 0
		})
	}

	// Cancel in-flight load.
	cancelEntered := make(chan struct{})
	cancelSeen := make(chan struct{})
	conn.pageFn = func(ctx context.Context, _ backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
		close(cancelEntered)
		<-ctx.Done()
		close(cancelSeen)
		return backend.Page[backend.PageBookmark]{}, ctx.Err()
	}
	rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
	<-cancelEntered
	rig.a.cancelBookmarkGalleryLoad()
	<-cancelSeen
	rig.waitUntil("cancelled load drained", func() bool {
		return rig.a.inflight.Load() == 0
	})
	if rig.a.bookmarkGallery.state != bookmarkGalleryReady {
		t.Fatalf("expected prior ready state preserved on cancel, got %v", rig.a.bookmarkGallery.state)
	}

	// Reset session discards in-flight response completely.
	switchEntered := make(chan struct{})
	switchRelease := make(chan struct{})
	conn.pageFn = func(_ context.Context, _ backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
		close(switchEntered)
		<-switchRelease
		return backend.Page[backend.PageBookmark]{
			Items: []backend.PageBookmark{{MangaID: 99, ChapterID: 999, Title: "Old Session", SourceID: "s1", Page: 0}},
		}, nil
	}
	rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
	<-switchEntered
	rig.a.resetSession()
	close(switchRelease)
	rig.waitUntil("reset session inflight drained", func() bool {
		return rig.a.inflight.Load() == 0
	})
	if rig.a.bookmarkGallery != nil {
		t.Fatal("stale session response repopulated bookmarkGallery after resetSession()")
	}
}

func TestBookmarkGalleryRemovalAfterEarlierWriteNotBusy(t *testing.T) {
	conn := newFakeBookmarkConn()
	conn.detailFn = func(_ context.Context, id int, _ bool) (backend.MangaDetail, error) {
		switch id {
		case 10:
			return backend.MangaDetail{Title: "Manga 10", Chapters: []backend.Chapter{{ID: 101, PageBookmarks: []int{1, 3}}}}, nil
		case 20:
			return backend.MangaDetail{Title: "Manga 20", Chapters: []backend.Chapter{{ID: 201, PageBookmarks: []int{2, 4}}}}, nil
		}
		return backend.MangaDetail{}, errors.New("unexpected detail")
	}
	rig := newGalleryTestRig(t, conn)

	remove := func(target bookmarkRemovalTarget) bookmarkRemovalResult {
		t.Helper()
		var got bookmarkRemovalResult
		done := false
		rig.a.removeBookmarkPages([]bookmarkRemovalTarget{target}, func(res bookmarkRemovalResult) {
			got = res
			done = true
		})
		rig.waitUntil("removal settled", func() bool { return done })
		return got
	}

	// The first write advances the bookmark revision without any restore.
	if got := remove(bookmarkRemovalTarget{MangaID: 10, ChapterID: 101, Pages: []int{1}}); len(got.Succeeded) != 1 {
		t.Fatalf("first removal = %+v, want success", got)
	}
	if rig.a.bookmarks.revision == 0 || rig.a.restoreMark() != 0 {
		t.Fatalf("precondition: revision=%d restoreMark=%d", rig.a.bookmarks.revision, rig.a.restoreMark())
	}
	// A later removal that needs a detail fetch must not mistake that for a finished restore.
	got := remove(bookmarkRemovalTarget{MangaID: 20, ChapterID: 201, Pages: []int{2}})
	if len(got.Succeeded) != 1 || len(got.Busy) != 0 {
		t.Fatalf("second removal = %+v, want success without Busy", got)
	}
	last := conn.setMarksCalls[len(conn.setMarksCalls)-1]
	if last.chapter != 201 || !slices.Equal(last.pages, []int{4}) {
		t.Fatalf("second removal write = %+v, want chapter 201 -> [4]", last)
	}

	// A restore that finishes while the detail fetch is in flight still reports Busy.
	entered := make(chan struct{})
	release := make(chan struct{})
	conn.detailFn = func(_ context.Context, _ int, _ bool) (backend.MangaDetail, error) {
		close(entered)
		<-release
		return backend.MangaDetail{Title: "Manga 10", Chapters: []backend.Chapter{{ID: 101, PageBookmarks: []int{3}}}}, nil
	}
	var busy bookmarkRemovalResult
	done := false
	rig.a.removeBookmarkPages([]bookmarkRemovalTarget{{MangaID: 10, ChapterID: 101, Pages: []int{3}}}, func(res bookmarkRemovalResult) {
		busy = res
		done = true
	})
	<-entered
	rig.a.distrustAllPageMarks()
	writes := len(conn.setMarksCalls)
	close(release)
	rig.waitUntil("removal across restore settled", func() bool { return done })
	if len(busy.Busy) != 1 || !errors.Is(busy.Busy[0].Err, errBookmarkRestoreRunning) {
		t.Fatalf("removal across a finished restore = %+v, want Busy", busy)
	}
	if len(conn.setMarksCalls) != writes {
		t.Fatalf("removal across a finished restore wrote %+v", conn.setMarksCalls[writes:])
	}
}

func TestBookmarkGalleryRemovalFencesPendingLoad(t *testing.T) {
	removedKey := backend.PageBookmark{MangaID: 10, ChapterID: 101, Title: "Manga 10", SourceID: "s1", Page: 2}
	kept := backend.PageBookmark{MangaID: 10, ChapterID: 101, Title: "Manga 10", SourceID: "s1", Page: 5}
	summaryEntered := make(chan struct{})
	summaryRelease := make(chan struct{})
	conn := newFakeBookmarkConn()
	conn.pageFn = func(context.Context, backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
		return backend.Page[backend.PageBookmark]{Items: []backend.PageBookmark{removedKey, kept}}, nil
	}
	conn.summaryFn = func(_ context.Context, ids []int) ([]backend.Manga, error) {
		close(summaryEntered)
		<-summaryRelease
		out := make([]backend.Manga, 0, len(ids))
		for _, id := range ids {
			out = append(out, backend.Manga{ID: id, Title: "Manga", SourceID: "s1"})
		}
		return out, nil
	}
	conn.detailFn = func(context.Context, int, bool) (backend.MangaDetail, error) {
		return backend.MangaDetail{Title: "Manga 10", Chapters: []backend.Chapter{{ID: 101, PageBookmarks: []int{2, 5}}}}, nil
	}
	rig := newGalleryTestRig(t, conn)

	// The refresh has read the bookmark list and is still fetching summaries.
	rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
	<-summaryEntered

	var got bookmarkRemovalResult
	done := false
	rig.a.removeBookmarkPages([]bookmarkRemovalTarget{{MangaID: 10, ChapterID: 101, Pages: []int{2}}}, func(res bookmarkRemovalResult) {
		got = res
		done = true
	})
	rig.waitUntil("removal settled", func() bool { return done })
	if len(got.Succeeded) != 1 {
		t.Fatalf("removal = %+v, want success", got)
	}

	close(summaryRelease)
	rig.waitUntil("pending refresh drained", func() bool { return rig.a.inflight.Load() == 0 })
	g := rig.a.bookmarkGallery
	for _, it := range g.raw {
		if bookmarkKeyOf(it) == bookmarkKeyOf(removedKey) {
			t.Fatalf("refresh started before the removal brought the removed bookmark back: %+v", g.raw)
		}
	}
	if !g.stale {
		t.Fatal("gallery should stay stale so the next open refetches the list")
	}
}

func TestBookmarkGalleryOriginalDeleteDuringSaveCommit(t *testing.T) {
	conn := newFakeBookmarkConn()
	rig := newGalleryTestRig(t, conn)
	item := BookmarkGalleryItem{
		Key:     bookmarkmedia.Key{MangaID: 5, ChapterID: 51, Page: 1},
		MangaID: 5, ChapterID: 51, Page: 1, SourceID: "src-1", SourceAvailable: true,
	}

	reached := make(chan struct{})
	proceed := make(chan struct{})
	g := rig.a.ensureBookmarkGallery()
	g.beforeOriginalCommit = func() {
		close(reached)
		<-proceed
	}
	finished := false
	rig.a.saveBookmarkOriginal(context.Background(), item, func(bookmarkOriginalResult) { finished = true })

	// The worker has fetched the image and is about to commit when the original is deleted.
	<-reached
	rig.a.deleteBookmarkMediaForPages(item.Key.MangaID, item.Key.ChapterID, item.Key.Page)
	close(proceed)
	rig.settle()

	if _, hasFile, ok := rig.a.lookupBookmarkOriginal(item.Key); ok || hasFile {
		t.Fatal("a save that was committing when the original was deleted recreated it")
	}
	if finished {
		t.Fatal("superseded save must not report a result")
	}
	st, err := rig.a.bookmarkMediaStats()
	if err != nil || st.Count != 0 {
		t.Fatalf("stats after delete = %+v err=%v, want empty", st, err)
	}
}

func TestDeleteBookmarkMediaForPagesAsyncAndCancelsInFlightSave(t *testing.T) {
	entered := make(chan struct{})
	cancelled := make(chan struct{})
	release := make(chan struct{})
	conn := newFakeBookmarkConn()
	conn.fetchFn = func(ctx context.Context, _ string) ([]byte, error) {
		close(entered)
		select {
		case <-ctx.Done():
			close(cancelled)
			return nil, ctx.Err()
		case <-release:
			return makeGalleryTestPNG(tColor(4, 5, 6)), nil
		}
	}
	rig := newGalleryTestRig(t, conn)
	keySaved := bookmarkmedia.Key{MangaID: 81, ChapterID: 811, Page: 0}
	keyInFlight := bookmarkmedia.Key{MangaID: 81, ChapterID: 811, Page: 1}

	// Seed one saved original on disk.
	st, err := rig.a.bookmarkMediaStore()
	if err != nil || st == nil {
		t.Fatalf("bookmarkMediaStore: st=%v err=%v", st, err)
	}
	if _, _, err := st.Save(keySaved, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(1, 2, 3))); err != nil {
		t.Fatalf("seed Save: %v", err)
	}

	// Start an in-flight save for keyInFlight.
	callbackCalled := false
	rig.a.saveBookmarkOriginal(context.Background(), BookmarkGalleryItem{
		Key: keyInFlight, MangaID: keyInFlight.MangaID, ChapterID: keyInFlight.ChapterID, Page: keyInFlight.Page,
	}, func(bookmarkOriginalResult) {
		callbackCalled = true
	})
	<-entered
	seqBefore := rig.a.bookmarkGallery.mediaSeq

	// deleteBookmarkMediaForPages cancels in-flight saves synchronously and dispatches st.Delete asynchronously.
	rig.a.deleteBookmarkMediaForPages(81, 811, 0, 1)
	<-cancelled
	close(release)

	rig.settle()

	if rig.a.bookmarkGallery.mediaSeq <= seqBefore {
		t.Fatal("expected mediaSeq bumped by deleteBookmarkMediaForPages")
	}
	if callbackCalled {
		t.Fatal("stale in-flight save callback fired after deleteBookmarkMediaForPages")
	}
	if _, hasFile, ok := rig.a.lookupBookmarkOriginal(keySaved); ok || hasFile {
		t.Fatal("saved original still present after async deleteBookmarkMediaForPages")
	}
	if _, hasFile, ok := rig.a.lookupBookmarkOriginal(keyInFlight); ok || hasFile {
		t.Fatal("canceled in-flight save recreated original")
	}
	stats, err := rig.a.bookmarkMediaStats()
	if err != nil || stats.Count != 0 || stats.MissingFiles != 0 {
		t.Fatalf("stats after async delete = %+v err=%v, want empty with 0 missing files", stats, err)
	}
}

func TestEnsureBookmarkOriginalSavedBackgroundVerifySkipsNetwork(t *testing.T) {
	var fetchCalls atomic.Int32
	conn := newFakeBookmarkConn()
	conn.fetchFn = func(_ context.Context, _ string) ([]byte, error) {
		fetchCalls.Add(1)
		return makeGalleryTestPNG(tColor(9, 8, 7)), nil
	}
	rig := newGalleryTestRig(t, conn)
	st, err := rig.a.bookmarkMediaStore()
	if err != nil || st == nil {
		t.Fatalf("bookmarkMediaStore: st=%v err=%v", st, err)
	}
	key := bookmarkmedia.Key{MangaID: 82, ChapterID: 821, Page: 0}
	if _, _, err := st.Save(key, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(7, 8, 9))); err != nil {
		t.Fatalf("seed Save: %v", err)
	}

	d := &detail{
		m:        &manga{id: 82, title: "AlreadySaved"},
		chapters: []chapter{{id: 821, name: "Ch 1", pages: 5}},
	}
	// Cold bmThumbs cache: ensureBookmarkOriginalSaved verifies on background worker and populates thumb without network Fetch.
	rig.a.ensureBookmarkOriginalSaved(d, 821, 0)
	rig.a.bmMediaWork.Wait()
	rig.waitUntil("thumbnail populated from existing stored original", func() bool {
		return rig.a.bmThumbs != nil && rig.a.bmThumbs.entries[key] != nil && !rig.a.bmThumbs.entries[key].loading && rig.a.bmThumbs.entries[key].bmp != nil
	})
	if got := fetchCalls.Load(); got != 0 {
		t.Fatalf("expected 0 network Fetch calls when original already exists on disk, got %d", got)
	}

	// Warm bmThumbs cache: second call fast-skips on UI thread without spawning background work.
	seqBefore := rig.a.bmThumbs.seq
	rig.a.ensureBookmarkOriginalSaved(d, 821, 0)
	if rig.a.bmThumbs.seq != seqBefore {
		t.Fatalf("expected fast-skip when entry is listed and thumb cached, seq changed %d -> %d", seqBefore, rig.a.bmThumbs.seq)
	}
}

func TestDeleteThenEnsureBookmarkOriginalSavedOrdering(t *testing.T) {
	conn := newFakeBookmarkConn()
	conn.fetchFn = func(_ context.Context, _ string) ([]byte, error) {
		return makeGalleryTestPNG(tColor(11, 22, 33)), nil
	}
	rig := newGalleryTestRig(t, conn)
	st, err := rig.a.bookmarkMediaStore()
	if err != nil || st == nil {
		t.Fatalf("bookmarkMediaStore: st=%v err=%v", st, err)
	}
	key := bookmarkmedia.Key{MangaID: 82, ChapterID: 821, Page: 0}
	d := &detail{
		m:        &manga{id: 82, title: "RebookmarkOrder"},
		chapters: []chapter{{id: 821, name: "Ch 1", pages: 5}},
	}

	// Unbookmark immediately followed by re-bookmark must execute Delete before
	// SaveContext so the re-bookmarked original is never wiped by the queued Delete.
	for i := range 20 {
		if _, _, err := st.Save(key, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(byte(i+1), 2, 3))); err != nil {
			t.Fatalf("iter %d seed Save: %v", i, err)
		}
		rig.a.deleteBookmarkMediaForPages(82, 821, 0)
		rig.a.ensureBookmarkOriginalSaved(d, 821, 0)
		rig.settle()
		if !st.Has(key) {
			t.Fatalf("iter %d: st.Has(key) = false after deleteBookmarkMediaForPages + ensureBookmarkOriginalSaved", i)
		}
		if b, _, err := st.OpenImage(key); err != nil || len(b) == 0 {
			t.Fatalf("iter %d: OpenImage after re-bookmark failed: len=%d err=%v", i, len(b), err)
		}
	}

	// Unbookmark -> re-bookmark -> unbookmark must leave the key deleted.
	rig.a.deleteBookmarkMediaForPages(82, 821, 0)
	rig.a.ensureBookmarkOriginalSaved(d, 821, 0)
	rig.a.deleteBookmarkMediaForPages(82, 821, 0)
	rig.settle()
	if st.Has(key) {
		t.Fatal("st.Has(key) = true after delete -> ensure -> delete")
	}
}

func TestAsyncDeleteAbortedAfterResetSession(t *testing.T) {
	conn := newFakeBookmarkConn()
	conn.fetchFn = func(_ context.Context, _ string) ([]byte, error) {
		return makeGalleryTestPNG(tColor(7, 8, 9)), nil
	}
	rig := newGalleryTestRig(t, conn)
	acct := rig.a.account

	st1, err := rig.a.bookmarkMediaStore()
	if err != nil || st1 == nil {
		t.Fatalf("bookmarkMediaStore (1): st=%v err=%v", st1, err)
	}
	k1 := bookmarkmedia.Key{MangaID: 83, ChapterID: 831, Page: 0}
	k2 := bookmarkmedia.Key{MangaID: 83, ChapterID: 831, Page: 1}
	if _, _, err := st1.Save(k1, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(1, 2, 3))); err != nil {
		t.Fatalf("seed k1: %v", err)
	}

	// Queue async delete on st1, then immediately resetSession and reconnect to the
	// same account directory. bookmarkMediaStore must reuse the same Store instance so
	// both sessions serialize through the same persistMu without manifest corruption or
	// silently dropping the delete.
	rig.a.deleteBookmarkMediaForPages(83, 831, 0)
	rig.a.resetSession()
	rig.a.conn = conn
	rig.a.account = acct

	st2, err := rig.a.bookmarkMediaStore()
	if err != nil || st2 == nil {
		t.Fatalf("bookmarkMediaStore (2): st=%v err=%v", st2, err)
	}
	if st2 != st1 {
		t.Fatal("expected bookmarkMediaStore to reuse the same Store instance for the same directory after resetSession")
	}
	if _, _, err := st2.Save(k2, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(4, 5, 6))); err != nil {
		t.Fatalf("save k2 on st2: %v", err)
	}

	rig.settle()

	if st2.Has(k1) {
		t.Fatal("queued delete of k1 was lost across resetSession")
	}
	if !st2.Has(k2) {
		t.Fatal("new session entry k2 missing from st2")
	}
	// Reopen from disk to verify manifest and backing files are completely consistent.
	reopened, err := bookmarkmedia.Open(rig.a.bookmarkMediaRoot(), rig.a.offlineOwner().Key())
	if err != nil || reopened == nil {
		t.Fatalf("reopen store: st=%v err=%v", reopened, err)
	}
	if reopened.Has(k1) {
		t.Fatal("reopened manifest still contains deleted k1")
	}
	if !reopened.Has(k2) {
		t.Fatal("reopened manifest lost k2")
	}
	if stats := reopened.Stats(); stats.MissingFiles != 0 || stats.Count != 1 {
		t.Fatalf("reopened stats = %+v, want Count=1 MissingFiles=0", stats)
	}

	// Cross-session delete -> resetSession -> reconnect -> re-save of the same key
	// must still wait for the prior session's queued delete before saving.
	d := &detail{
		m:        &manga{id: 83, title: "CrossSessionOrder"},
		chapters: []chapter{{id: 831, name: "Ch 1", pages: 5}},
	}
	rig.a.deleteBookmarkMediaForPages(83, 831, 1)
	rig.a.resetSession()
	rig.a.conn = conn
	rig.a.account = acct
	rig.a.ensureBookmarkOriginalSaved(d, 831, 1)
	rig.settle()
	if !st2.Has(k2) {
		t.Fatal("re-saved k2 after cross-session delete was wiped")
	}
}

func TestBookmarkMediaCorruptManifestAutoRecovery(t *testing.T) {
	conn := newFakeBookmarkConn()
	rig := newGalleryTestRig(t, conn)
	root := rig.a.bookmarkMediaRoot()
	mateRoot := bookmarkMateRoot(root)
	owner := rig.a.offlineOwner().Key()

	mainKey := bookmarkmedia.Key{MangaID: 91, ChapterID: 911, Page: 0}
	mateKey := bookmarkmedia.Key{MangaID: 91, ChapterID: 911, Page: 1}
	mainImg := syntheticDistinctPagePNG(t, 64, 64, 1)
	mateImg := syntheticDistinctPagePNG(t, 64, 64, 2)

	// Seed both stores with valid images, then truncate both manifests to simulate crash corruption.
	var mainDir, mateDir string
	for i, tc := range []struct {
		root string
		key  bookmarkmedia.Key
		data []byte
	}{
		{root, mainKey, mainImg},
		{mateRoot, mateKey, mateImg},
	} {
		st, err := bookmarkmedia.Open(tc.root, owner)
		if err != nil {
			t.Fatalf("seed open %s: %v", tc.root, err)
		}
		if _, _, err := st.Save(tc.key, bookmarkmedia.Meta{Ext: ".png"}, tc.data); err != nil {
			t.Fatalf("seed save %s: %v", tc.root, err)
		}
		if i == 0 {
			mainDir = st.Dir()
		} else {
			mateDir = st.Dir()
		}
		if err := os.WriteFile(filepath.Join(st.Dir(), "manifest.json"), []byte(`{"version":1,"entries":[`), 0o600); err != nil {
			t.Fatalf("corrupt manifest %s: %v", tc.root, err)
		}
	}

	// Opening through the app layer should quarantine both manifests and auto-rebuild them.
	mainSt, mainErr := rig.a.bookmarkMediaStore()
	if mainSt == nil || !errors.Is(mainErr, bookmarkmedia.ErrManifestCorrupt) {
		t.Fatalf("expected initial quarantined main error, got st=%v err=%v", mainSt, mainErr)
	}
	mateSt, mateErr := rig.a.bookmarkMateStore()
	if mateSt == nil || !errors.Is(mateErr, bookmarkmedia.ErrManifestCorrupt) {
		t.Fatalf("expected initial quarantined mate error, got st=%v err=%v", mateSt, mateErr)
	}
	rig.settle()

	if err := mainSt.ManifestError(); err != nil {
		t.Fatalf("expected main store manifest error cleared after auto-rebuild, got %v", err)
	}
	if err := mateSt.ManifestError(); err != nil {
		t.Fatalf("expected mate store manifest error cleared after auto-rebuild, got %v", err)
	}
	if snap := rig.a.bookmarkGalleryView(); snap.MediaErr != nil || snap.MateMediaErr != nil {
		t.Fatalf("expected nil MediaErr/MateMediaErr after auto-rebuild, got main=%v mate=%v", snap.MediaErr, snap.MateMediaErr)
	}

	// Verify intact originals, preserved .corrupt-* backups, second restart, and restored Save/Delete.
	for _, tc := range []struct {
		name string
		root string
		dir  string
		key  bookmarkmedia.Key
		want []byte
	}{
		{"main", root, mainDir, mainKey, mainImg},
		{"mate", mateRoot, mateDir, mateKey, mateImg},
	} {
		reopened, err := bookmarkmedia.Open(tc.root, owner)
		if err != nil {
			t.Fatalf("%s second restart Open failed: %v", tc.name, err)
		}
		if !reopened.Has(tc.key) {
			t.Fatalf("%s lost key %+v after rebuild + restart", tc.name, tc.key)
		}
		got, _, err := reopened.OpenImage(tc.key)
		if err != nil || !bytes.Equal(got, tc.want) {
			t.Fatalf("%s OpenImage mismatch after rebuild: err=%v len=%d", tc.name, err, len(got))
		}
		matches, _ := filepath.Glob(filepath.Join(tc.dir, "manifest.json.corrupt-*"))
		if len(matches) == 0 {
			t.Fatalf("%s quarantined backup manifest.json.corrupt-* was deleted", tc.name)
		}
		extraKey := bookmarkmedia.Key{MangaID: 91, ChapterID: 911, Page: 9}
		if _, _, err := reopened.SaveContext(t.Context(), extraKey, bookmarkmedia.Meta{Ext: ".png"}, tc.want); err != nil {
			t.Fatalf("%s SaveContext after recovery failed: %v", tc.name, err)
		}
		if deleted, err := reopened.DeleteContext(t.Context(), extraKey); err != nil || deleted != 1 {
			t.Fatalf("%s DeleteContext after recovery failed: deleted=%d err=%v", tc.name, deleted, err)
		}
	}
}

func TestBookmarkMediaReadOnlyProtectionUnsupportedAndUnquarantined(t *testing.T) {
	t.Run("UnsupportedVer stays read-only across auto and manual rebuild", func(t *testing.T) {
		conn := newFakeBookmarkConn()
		rig := newGalleryTestRig(t, conn)
		root := rig.a.bookmarkMediaRoot()
		owner := rig.a.offlineOwner().Key()
		dir := bookmarkmedia.Dir(root, owner)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		raw := []byte(`{"version":99,"entries":[{"future":true}]}`)
		manifestPath := filepath.Join(dir, "manifest.json")
		if err := os.WriteFile(manifestPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}

		st, err := rig.a.bookmarkMediaStore()
		var me *bookmarkmedia.ManifestError
		if st == nil || !errors.As(err, &me) || !me.UnsupportedVer || me.Quarantined {
			t.Fatalf("expected UnsupportedVer ManifestError, got st=%v err=%v", st, err)
		}
		// Manual rebuild must refuse to overwrite UnsupportedVer.
		rig.a.rebuildBookmarkMediaStores()
		rig.settle()

		gotBytes, err := os.ReadFile(manifestPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotBytes, raw) {
			t.Fatalf("UnsupportedVer manifest was modified: got %q, want %q", gotBytes, raw)
		}
		if b := rig.a.bookmarkMediaBanner(zh); !b.shown || b.canRebuild || b.text != zh.BookmarkMediaUnsupportedVersion() {
			t.Fatalf("unexpected zh banner for UnsupportedVer: %+v", b)
		}
		enMsg := locales.In("en")
		if b := rig.a.bookmarkMediaBanner(enMsg); !b.shown || b.canRebuild || b.text != enMsg.BookmarkMediaUnsupportedVersion() {
			t.Fatalf("unexpected en banner for UnsupportedVer: %+v", b)
		}
	})

	t.Run("Quarantine failure stays read-only without rebuild button", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores chmod 0500 read-only directory permissions")
		}
		conn := newFakeBookmarkConn()
		rig := newGalleryTestRig(t, conn)
		root := rig.a.bookmarkMediaRoot()
		owner := rig.a.offlineOwner().Key()
		dir := bookmarkmedia.Dir(root, owner)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		raw := []byte(`{corrupt-and-locked`)
		manifestPath := filepath.Join(dir, "manifest.json")
		if err := os.WriteFile(manifestPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

		st, err := rig.a.bookmarkMediaStore()
		var me *bookmarkmedia.ManifestError
		if st == nil || !errors.As(err, &me) || me.Quarantined || me.UnsupportedVer {
			t.Fatalf("expected !Quarantined ManifestError, got st=%v err=%v", st, err)
		}
		rig.a.rebuildBookmarkMediaStores()
		rig.settle()

		gotBytes, err := os.ReadFile(manifestPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotBytes, raw) {
			t.Fatalf("unquarantined manifest was modified: got %q, want %q", gotBytes, raw)
		}
		if b := rig.a.bookmarkMediaBanner(zh); !b.shown || b.canRebuild || b.text != zh.BookmarkMediaQuarantineFailed() {
			t.Fatalf("unexpected zh banner for !Quarantined: %+v", b)
		}
	})
}

func TestBookmarkMediaRebuildIdempotencyAndReentrancy(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores chmod 0500 read-only directory permissions")
	}
	conn := newFakeBookmarkConn()
	rig := newGalleryTestRig(t, conn)
	root := rig.a.bookmarkMediaRoot()
	owner := rig.a.offlineOwner().Key()
	key := bookmarkmedia.Key{MangaID: 92, ChapterID: 921, Page: 0}
	img := syntheticDistinctPagePNG(t, 64, 64, 3)

	st, err := bookmarkmedia.Open(root, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Save(key, bookmarkmedia.Meta{Ext: ".png"}, img); err != nil {
		t.Fatal(err)
	}
	dir := st.Dir()
	if err := os.Remove(filepath.Join(dir, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json.corrupt-20261226-120000"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	// Auto-rebuild runs once and fails due to read-only dir; subsequent opens must not loop.
	appSt, err := rig.a.bookmarkMediaStore()
	if appSt == nil || !isRecoverableManifestErr(err) {
		t.Fatalf("expected recoverable manifest error, got st=%v err=%v", appSt, err)
	}
	rig.settle()
	if !rig.a.bmMediaAutoTried[dir] {
		t.Fatal("expected bmMediaAutoTried to be recorded")
	}
	beforeInflight := rig.a.inflight.Load()
	_, _ = rig.a.bookmarkMediaStore()
	_ = rig.a.bookmarkGalleryView()
	if rig.a.inflight.Load() != beforeInflight {
		t.Fatal("auto-rebuild retried in a loop after failing once")
	}

	// Restore permissions and trigger manual rebuild multiple times concurrently/repeatedly.
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rig.a.rebuildBookmarkMediaStores()
	if !rig.a.bmMediaRebuilding[dir] {
		t.Fatal("expected bmMediaRebuilding[dir] to guard reentrancy")
	}
	// Second immediate call while rebuilding must be a no-op (reentrancy guard).
	inflightAfterFirst := rig.a.inflight.Load()
	rig.a.rebuildBookmarkMediaStores()
	if rig.a.inflight.Load() != inflightAfterFirst {
		t.Fatalf("reentrant rebuild launched duplicate work: inflight %d -> %d", inflightAfterFirst, rig.a.inflight.Load())
	}
	rig.settle()

	if appSt.ManifestError() != nil || !appSt.Has(key) {
		t.Fatalf("manual rebuild failed to recover store: err=%v has=%v", appSt.ManifestError(), appSt.Has(key))
	}
	// Repeating manual rebuild after recovery is an idempotent no-op.
	rig.a.rebuildBookmarkMediaStores()
	rig.settle()
	if !appSt.Has(key) {
		t.Fatal("idempotent second rebuild lost saved image")
	}
}

func TestBookmarkMediaRebuildStaleSessionCallbackIgnored(t *testing.T) {
	conn := newFakeBookmarkConn()
	rig := newGalleryTestRig(t, conn)
	root := rig.a.bookmarkMediaRoot()
	ownerA := rig.a.offlineOwner().Key()
	keyA := bookmarkmedia.Key{MangaID: 93, ChapterID: 931, Page: 0}
	img := syntheticDistinctPagePNG(t, 64, 64, 4)

	stA, err := bookmarkmedia.Open(root, ownerA)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := stA.Save(keyA, bookmarkmedia.Meta{Ext: ".png"}, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stA.Dir(), "manifest.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Trigger rebuild for account A, then switch session/account before draining callbacks.
	_, _ = rig.a.bookmarkMediaStore()
	rig.a.resetSession()
	rig.a.conn = conn
	rig.a.account = backend.AccountOf(rig.a.info.Instance, 99)
	gB := rig.a.ensureBookmarkGallery()
	revBefore := gB.rev
	toastsBefore := len(rig.a.toasts)

	rig.settle()

	if gB.rev != revBefore {
		t.Fatalf("stale rebuild callback bumped new account gallery rev: %d -> %d", revBefore, gB.rev)
	}
	if len(rig.a.toasts) != toastsBefore {
		t.Fatalf("stale rebuild callback emitted toast into new account: %d -> %d", toastsBefore, len(rig.a.toasts))
	}
	if len(rig.a.bmMediaRebuilding) != 0 {
		t.Fatalf("expected empty bmMediaRebuilding after session switch, got %v", rig.a.bmMediaRebuilding)
	}
}

func TestBookmarkMediaRebuildMainStorePreservesPaired(t *testing.T) {
	conn := newFakeBookmarkConn()
	conn.pageFn = func(_ context.Context, _ backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
		return backend.Page[backend.PageBookmark]{
			Items: []backend.PageBookmark{
				{WorkID: 94, MangaID: 94, ChapterID: 941, ChapterName: "Ch 1", Page: 0},
			},
			Total: 1,
		}, nil
	}
	conn.summaryFn = func(_ context.Context, _ []int) ([]backend.Manga, error) {
		return []backend.Manga{{ID: 94, Title: "MainRebuildKeepsPairs"}}, nil
	}
	rig := newGalleryTestRig(t, conn)
	root := rig.a.bookmarkMediaRoot()
	mateRoot := bookmarkMateRoot(root)
	owner := rig.a.offlineOwner().Key()

	mainKey := bookmarkmedia.Key{MangaID: 94, ChapterID: 941, Page: 0}
	mateKey := bookmarkmedia.Key{MangaID: 94, ChapterID: 941, Page: 1}
	mainSt, err := bookmarkmedia.Open(root, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := mainSt.Save(mainKey, bookmarkmedia.Meta{Ext: ".png"}, syntheticDistinctPagePNG(t, 64, 64, 5)); err != nil {
		t.Fatal(err)
	}
	mateSt, err := bookmarkmedia.Open(mateRoot, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := mateSt.Save(mateKey, bookmarkmedia.Meta{Ext: ".png"}, syntheticDistinctPagePNG(t, 64, 64, 6)); err != nil {
		t.Fatal(err)
	}

	rig.a.loadBookmarkGallery(bookmarkGalleryFilter{}, false)
	rig.settle()
	g := rig.a.bookmarkGallery
	if g == nil || !g.paired[mainKey] {
		t.Fatalf("expected %+v to be paired before main-only rebuild, got paired=%v", mainKey, g.paired)
	}

	// Corrupt only the main store manifest, reopen it through the app layer, and trigger auto-rebuild.
	mainDir := mainSt.Dir()
	retireBookmarkMedia(g)
	delete(rig.a.bmMediaStores, mainDir)
	if err := os.WriteFile(filepath.Join(mainDir, "manifest.json"), []byte(`{"version":1,"entries":[`), 0o600); err != nil {
		t.Fatal(err)
	}
	reopenedMain, mainErr := rig.a.bookmarkMediaStore()
	if reopenedMain == nil || !errors.Is(mainErr, bookmarkmedia.ErrManifestCorrupt) {
		t.Fatalf("expected corrupt main manifest error, got st=%v err=%v", reopenedMain, mainErr)
	}
	rig.settle()

	if err := reopenedMain.ManifestError(); err != nil {
		t.Fatalf("expected main store manifest error cleared after rebuild, got %v", err)
	}
	if !reopenedMain.Has(mainKey) {
		t.Fatalf("expected main store to retain %+v after rebuild", mainKey)
	}
	if !g.paired[mainKey] {
		t.Fatalf("expected existing pairing for %+v to be preserved after main-only rebuild, got paired=%v", mainKey, g.paired)
	}
}

func TestGalleryRemovalAcrossMetaChange(t *testing.T) {
	for _, name := range []string{"retained detail", "opening reader", "pending removal"} {
		t.Run(name, func(t *testing.T) {
			c := newFakeBookmarkConn()
			rig := newGalleryTestRig(t, c)
			a := rig.a
			a.changes.armed = true // Hold the coalesced reload until after the edit.
			target := []bookmarkRemovalTarget{{MangaID: 10, ChapterID: 101, Pages: []int{2}}}
			var result bookmarkRemovalResult
			remove := func() {
				a.removeBookmarkPages(target, func(r bookmarkRemovalResult) { result = r })
			}
			list := func(pages ...int) backend.MangaDetail {
				return backend.MangaDetail{Chapters: []backend.Chapter{{ID: 101, PageBookmarks: pages}}}
			}
			c.detailFn = func(context.Context, int, bool) (backend.MangaDetail, error) {
				return list(2), nil
			}
			// Deliver Meta before draining any queued detail response.
			switch name {
			case "retained detail":
				a.detail = &detail{m: &manga{id: 10}}
				a.detail.fill(list(2))
			case "opening reader":
				a.detailForReading(&manga{id: 10}, 101, "", func() { t.Fatal("open failed") }, func(d *detail) { a.detail = d })
			case "pending removal":
				remove()
			}
			a.changed(backend.Change{Meta: true})
			rig.settle()
			if name == "pending removal" {
				if len(c.setMarksCalls) != 0 || len(result.Busy) != 1 || a.bookmarks.pageWritesPending() {
					t.Fatalf("stale removal: result=%+v writes=%v", result, c.setMarksCalls)
				}
			}

			c.detailFn = func(context.Context, int, bool) (backend.MangaDetail, error) {
				return list(2, 5), nil
			}
			remove()
			rig.settle()
			if len(result.Succeeded) != 1 || len(c.setMarksCalls) != 1 || !slices.Equal(c.setMarksCalls[0].pages, []int{5}) {
				t.Fatalf("remote bookmark not preserved: result=%+v writes=%v", result, c.setMarksCalls)
			}
		})
	}
}
