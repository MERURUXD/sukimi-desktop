package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
)

type exportStubConn struct {
	backend.Conn

	delay time.Duration

	mu          sync.Mutex
	pages       map[int][]string
	blobs       map[string][]byte
	chapterHits map[int]int
	fetchHits   map[string]int
	onFetch     func(ctx context.Context, path string)
	onPages     func(ctx context.Context, chapterID int)
}

func newExportStubConn(delay time.Duration) *exportStubConn {
	return &exportStubConn{
		delay:       delay,
		pages:       map[int][]string{},
		blobs:       map[string][]byte{},
		chapterHits: map[int]int{},
		fetchHits:   map[string]int{},
	}
}

func (c *exportStubConn) sleep(ctx context.Context) error {
	if c.delay <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(c.delay)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *exportStubConn) ChapterPages(ctx context.Context, chapterID int) ([]string, error) {
	c.mu.Lock()
	c.chapterHits[chapterID]++
	cb := c.onPages
	out := slices.Clone(c.pages[chapterID])
	c.mu.Unlock()
	if cb != nil {
		cb(ctx, chapterID)
	}
	if err := c.sleep(ctx); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("chapter not found")
	}
	return out, nil
}

func (c *exportStubConn) Fetch(ctx context.Context, path string) ([]byte, error) {
	c.mu.Lock()
	c.fetchHits[path]++
	cb := c.onFetch
	blob := c.blobs[path]
	c.mu.Unlock()
	if cb != nil {
		cb(ctx, path)
	}
	if err := c.sleep(ctx); err != nil {
		return nil, err
	}
	if len(blob) == 0 {
		return nil, errors.New("page not found")
	}
	return blob, nil
}

func (c *exportStubConn) chapterCalls(chapterID int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.chapterHits[chapterID]
}

// exportTestHarness runs (*app).exportBookmarks with a synthetic app, media store, and mock backend.
type exportTestHarness struct {
	tb   testing.TB
	a    *app
	conn *exportStubConn
	st   *bookmarkmedia.Store
	mate *bookmarkmedia.Store

	mu      sync.Mutex
	pending []func()
	wake    chan struct{}
}

func newExportTestHarness(tb testing.TB, conn *exportStubConn) *exportTestHarness {
	tb.Helper()
	h := &exportTestHarness{
		tb:   tb,
		conn: conn,
		wake: make(chan struct{}, 1),
	}
	cfg := loadConfig(tb.TempDir())
	h.a = newApp(cfg, &backend.MemoryTokens{}, h.post)
	h.a.account = backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "export-test"}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	h.a.sessionCtx = ctx
	h.a.conn = conn
	tb.Cleanup(func() {
		cancel()
		h.a.bmMediaWork.Wait()
	})
	var err error
	if h.st, err = h.a.bookmarkMediaStore(); err != nil {
		tb.Fatalf("open bookmark media store: %v", err)
	}
	if h.mate, err = h.a.bookmarkMateStore(); err != nil {
		tb.Fatalf("open bookmark mate store: %v", err)
	}
	return h
}

func (h *exportTestHarness) post(fn func()) {
	h.mu.Lock()
	h.pending = append(h.pending, fn)
	h.mu.Unlock()
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

func (h *exportTestHarness) drain() {
	for {
		h.mu.Lock()
		if len(h.pending) == 0 {
			h.mu.Unlock()
			return
		}
		batch := h.pending
		h.pending = nil
		h.mu.Unlock()
		for _, fn := range batch {
			fn()
		}
	}
}

func (h *exportTestHarness) runExport(items []BookmarkGalleryItem, dir string) (bookmarkExportResult, []int) {
	h.tb.Helper()
	var (
		got      bookmarkExportResult
		finished bool
		prog     []int
	)
	h.a.exportBookmarks(items, dir, func(n int) {
		prog = append(prog, n)
	}, func(res bookmarkExportResult) {
		got = res
		finished = true
	})
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	for !finished {
		h.drain()
		if finished {
			break
		}
		select {
		case <-h.wake:
		case <-deadline.C:
			h.tb.Fatal("timed out waiting for exportBookmarks")
		}
	}
	h.drain()
	return got, prog
}

func (h *exportTestHarness) saveLocal(k bookmarkmedia.Key, data []byte) {
	h.tb.Helper()
	if _, _, err := h.st.Save(k, bookmarkmedia.Meta{WorkID: int64(k.MangaID), Ext: ".png"}, data); err != nil {
		h.tb.Fatalf("save local %v: %v", k, err)
	}
}

func (h *exportTestHarness) saveMate(k bookmarkmedia.Key, data []byte) {
	h.tb.Helper()
	if _, _, err := h.mate.Save(k, bookmarkmedia.Meta{WorkID: int64(k.MangaID), Ext: ".png"}, data); err != nil {
		h.tb.Fatalf("save mate %v: %v", k, err)
	}
}

func exportSyntheticPagePNG(tb testing.TB, w, h, seed int) []byte {
	tb.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			r := uint8((x*3 + y*5 + seed*37) % 256)
			g := uint8((x*7 + y*2 + seed*53) % 256)
			b := uint8((x*11 + y*13 + seed*71) % 256)
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		tb.Fatalf("encode synthetic page png: %v", err)
	}
	return buf.Bytes()
}

func exportSyntheticSplitSpreadPNG(tb testing.TB, halfW, h int, rtl bool, seed int) (first, second []byte) {
	tb.Helper()
	full := image.NewRGBA(image.Rect(0, 0, halfW*2, h))
	for y := range h {
		for x := range halfW * 2 {
			r := uint8((x*2 + y*3 + seed*19) % 256)
			g := uint8((y*4 + x/2 + seed*29) % 256)
			b := uint8((x + y*2 + seed*41) % 256)
			full.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	leftImg := image.NewRGBA(image.Rect(0, 0, halfW, h))
	rightImg := image.NewRGBA(image.Rect(0, 0, halfW, h))
	for y := range h {
		for x := range halfW {
			leftImg.SetRGBA(x, y, full.RGBAAt(x, y))
			rightImg.SetRGBA(x, y, full.RGBAAt(halfW+x, y))
		}
	}
	var leftBuf, rightBuf bytes.Buffer
	if err := png.Encode(&leftBuf, leftImg); err != nil {
		tb.Fatalf("encode left spread half: %v", err)
	}
	if err := png.Encode(&rightBuf, rightImg); err != nil {
		tb.Fatalf("encode right spread half: %v", err)
	}
	if rtl {
		return rightBuf.Bytes(), leftBuf.Bytes()
	}
	return leftBuf.Bytes(), rightBuf.Bytes()
}

func dirFileHashes(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	out := make(map[string][32]byte, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			t.Fatalf("unexpected subdirectory %q in export dir", e.Name())
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read exported file %s: %v", e.Name(), err)
		}
		out[e.Name()] = sha256.Sum256(b)
	}
	return out
}

// serialExportReference runs the exact single-goroutine serial export algorithm
// to verify byte-for-byte and result-struct equivalence against (*app).exportBookmarks.
func serialExportReference(t *testing.T, a *app, items []BookmarkGalleryItem, dir string) bookmarkExportResult {
	t.Helper()
	ctx := a.sessionCtx
	type half struct{ rtl, join bool }
	halves := make([]half, len(items))
	picked := map[bookmarkmedia.Key]bool{}
	for i, it := range items {
		halves[i].rtl, halves[i].join = a.bookmarkJoins(it.MangaID, it.WorkID)
		picked[it.Key] = true
	}
	src, m := a.bookmarkPages(), a.messages()
	lists, asked := map[int][]string{}, map[int]bool{}
	for _, it := range items {
		if _, ok := lists[it.ChapterID]; !ok {
			lists[it.ChapterID] = src.thumbs.cachedChapterPages(it.ChapterID)
		}
	}
	var res bookmarkExportResult
	covered := map[bookmarkmedia.Key]bool{}
	finish := func(from int) bookmarkExportResult {
		for _, it := range items[from:] {
			if !covered[it.Key] {
				res.left = append(res.left, it.Key)
			}
		}
		return res
	}
	if res.dirErr = exportFolder(dir); res.dirErr != nil {
		return finish(0)
	}
	fetched := map[bookmarkmedia.Key][]byte{}
	read := func(it BookmarkGalleryItem, page int) []byte {
		k := bookmarkNeighbor(it.Key, page-it.Page)
		if b := src.local(k, page != it.Page); b != nil {
			return b
		}
		if b, ok := fetched[k]; ok || !picked[k] || it.ChapterMissing {
			return b
		}
		if len(fetched) >= 8 {
			clear(fetched)
		}
		var b []byte
		if pages := lists[k.ChapterID]; len(pages) > 0 {
			b = src.remote(ctx, k, it.ChapterName, pages)
		}
		if b == nil && !asked[k.ChapterID] && ctx.Err() == nil {
			asked[k.ChapterID] = true
			if pages, _ := src.thumbs.fetchChapterPages(src.session, ctx, src.conn, k.ChapterID, src.work); len(pages) > 0 {
				lists[k.ChapterID] = pages
				b = src.remote(ctx, k, it.ChapterName, pages)
			}
		}
		if ctx.Err() == nil {
			fetched[k] = b
		}
		return b
	}
	for i, it := range items {
		if ctx.Err() != nil {
			res.stopped = true
			return finish(i)
		}
		if !covered[it.Key] {
			data := read(it, it.Page)
			if ctx.Err() != nil {
				res.stopped = true
				return finish(i)
			}
			if len(data) == 0 {
				res.missed = append(res.missed, it.Key)
			} else {
				name := savePageName(m, it.Title, it.ChapterName, it.Page+1)
				mate := it.Key
				if halves[i].join {
					sp, ok := joinBookmarkSpread(it.Page, halves[i].rtl, func(n int) []byte { return read(it, n) })
					if ctx.Err() != nil {
						res.stopped = true
						return finish(i)
					}
					var buf bytes.Buffer
					if ok && png.Encode(&buf, sp.img) == nil {
						data, mate = buf.Bytes(), bookmarkNeighbor(it.Key, sp.mate-it.Page)
						name = saveSpreadName(m, it.Title, it.ChapterName, min(it.Page, sp.mate)+1, max(it.Page, sp.mate)+1)
					}
				}
				if _, err := bookmarkmedia.WriteExport(dir, safeFileName(name, m.ReaderPageFilenameFallback()), imageExt(data), data); err != nil {
					res.dirErr = err
					return finish(i)
				}
				res.files++
				covered[mate] = true
			}
		}
	}
	return finish(len(items))
}

func assertMonotonicProgress(t *testing.T, prog []int, maxVal int) {
	t.Helper()
	prev := 0
	for i, v := range prog {
		if v < prev || v > maxVal {
			t.Fatalf("progress[%d]=%d out of monotonic bounds [%d, %d]: %v", i, v, prev, maxVal, prog)
		}
		prev = v
	}
}

func assertExportResultsEqual(t *testing.T, got, want bookmarkExportResult) {
	t.Helper()
	if got.files != want.files {
		t.Errorf("files=%d, want %d", got.files, want.files)
	}
	if !slices.Equal(got.missed, want.missed) {
		t.Errorf("missed=%v, want %v", got.missed, want.missed)
	}
	if !slices.Equal(got.left, want.left) {
		t.Errorf("left=%v, want %v", got.left, want.left)
	}
	if got.stopped != want.stopped {
		t.Errorf("stopped=%v, want %v", got.stopped, want.stopped)
	}
	if (got.dirErr == nil) != (want.dirErr == nil) {
		t.Errorf("dirErr=%v, want %v", got.dirErr, want.dirErr)
	}
}

func makeExportItem(mangaID, chapterID, page int) BookmarkGalleryItem {
	return BookmarkGalleryItem{
		Key:         bookmarkmedia.Key{MangaID: mangaID, ChapterID: chapterID, Page: page},
		WorkID:      int64(mangaID),
		MangaID:     mangaID,
		Title:       fmt.Sprintf("虚构作品 %d", mangaID),
		ChapterID:   chapterID,
		ChapterName: fmt.Sprintf("第 %d 话", chapterID),
		Page:        page,
	}
}

func TestBookmarkExportEmptyAndSingle(t *testing.T) {
	conn := newExportStubConn(0)
	h := newExportTestHarness(t, conn)

	t.Run("empty", func(t *testing.T) {
		dir := t.TempDir()
		res, prog := h.runExport(nil, dir)
		if res.files != 0 || len(res.missed) != 0 || len(res.left) != 0 || res.stopped || res.dirErr != nil {
			t.Fatalf("unexpected empty result: %+v", res)
		}
		if len(prog) != 0 {
			t.Fatalf("expected no progress callbacks for empty export, got %v", prog)
		}
		if got := dirFileHashes(t, dir); len(got) != 0 {
			t.Fatalf("expected 0 files, got %d", len(got))
		}
	})

	t.Run("single_local", func(t *testing.T) {
		it := makeExportItem(1, 10, 2)
		pngData := exportSyntheticPagePNG(t, 64, 64, 1)
		h.saveLocal(it.Key, pngData)
		dir := t.TempDir()
		res, prog := h.runExport([]BookmarkGalleryItem{it}, dir)
		if res.files != 1 || len(res.missed) != 0 || len(res.left) != 0 || res.stopped || res.dirErr != nil {
			t.Fatalf("unexpected single result: %+v", res)
		}
		if !slices.Equal(prog, []int{1}) {
			t.Fatalf("progress=%v, want [1]", prog)
		}
		hashes := dirFileHashes(t, dir)
		if len(hashes) != 1 {
			t.Fatalf("expected 1 file, got %d", len(hashes))
		}
		wantHash := sha256.Sum256(pngData)
		for _, gotHash := range hashes {
			if gotHash != wantHash {
				t.Fatalf("exported single file hash mismatch")
			}
		}
	})

	t.Run("single_chapter_multiple", func(t *testing.T) {
		var items []BookmarkGalleryItem
		for p := range 4 {
			it := makeExportItem(2, 20, p)
			h.saveLocal(it.Key, exportSyntheticPagePNG(t, 64, 64, 10+p))
			items = append(items, it)
		}
		dir := t.TempDir()
		refDir := t.TempDir()
		res, prog := h.runExport(items, dir)
		want := serialExportReference(t, h.a, items, refDir)
		assertExportResultsEqual(t, res, want)
		if !slices.Equal(prog, []int{1, 2, 3, 4}) {
			t.Fatalf("progress=%v, want [1 2 3 4]", prog)
		}
		gotHashes := dirFileHashes(t, dir)
		wantHashes := dirFileHashes(t, refDir)
		if len(gotHashes) != len(wantHashes) {
			t.Fatalf("file count=%d, want %d", len(gotHashes), len(wantHashes))
		}
		for name, wh := range wantHashes {
			if gh, ok := gotHashes[name]; !ok || gh != wh {
				t.Fatalf("file %q mismatch (present=%v)", name, ok)
			}
		}
	})
}

func TestBookmarkExportMultiChapterLocalAndSpreadEquivalence(t *testing.T) {
	conn := newExportStubConn(0)
	h := newExportTestHarness(t, conn)
	h.a.cfg.ReaderStitch = true
	h.a.cfg.ReaderDouble = true
	h.a.cfg.Reading = "rtl"

	// Build 6 chapters interleaved across items, including:
	// - spread pairs where both halves are picked (in the same chapter, interleaved with other chapters)
	// - spread pairs where only one half is picked and the mate is in the mate store
	// - standalone pages
	// - missing pages (neither local nor remote)
	var items []BookmarkGalleryItem
	for ch := 1; ch <= 6; ch++ {
		chID := 100 + ch
		first, second := exportSyntheticSplitSpreadPNG(t, 96, 128, true, ch)
		// Pages 2 & 3 form a spread; both picked.
		k2 := bookmarkmedia.Key{MangaID: ch, ChapterID: chID, Page: 2}
		k3 := bookmarkmedia.Key{MangaID: ch, ChapterID: chID, Page: 3}
		h.saveLocal(k2, first)
		h.saveLocal(k3, second)

		// Page 6 is standalone.
		k6 := bookmarkmedia.Key{MangaID: ch, ChapterID: chID, Page: 6}
		h.saveLocal(k6, exportSyntheticPagePNG(t, 96, 128, ch*10+6))

		// Pages 8 & 9 form a spread; only page 8 picked, page 9 stored as mate.
		mFirst, mSecond := exportSyntheticSplitSpreadPNG(t, 96, 128, true, 50+ch)
		k8 := bookmarkmedia.Key{MangaID: ch, ChapterID: chID, Page: 8}
		k9 := bookmarkmedia.Key{MangaID: ch, ChapterID: chID, Page: 9}
		h.saveLocal(k8, mFirst)
		h.saveMate(k9, mSecond)

		// Interleave chapters so multi-chapter ordering & per-chapter grouping are exercised.
		items = append(items,
			makeExportItem(ch, chID, 2),
			makeExportItem(ch, chID, 6),
			makeExportItem(ch, chID, 8),
		)
		if ch%2 == 0 {
			// Missing page in even chapters.
			items = append(items, makeExportItem(ch, chID, 12))
		}
	}
	// Append second halves of spreads after all other items to verify interleaved order preservation.
	for ch := 1; ch <= 6; ch++ {
		items = append(items, makeExportItem(ch, 100+ch, 3))
	}

	dir := t.TempDir()
	refDir := t.TempDir()
	res, prog := h.runExport(items, dir)
	want := serialExportReference(t, h.a, items, refDir)

	assertExportResultsEqual(t, res, want)
	assertMonotonicProgress(t, prog, len(items))
	if len(prog) == 0 || prog[len(prog)-1] != len(items) {
		t.Fatalf("final progress=%v, want last=%d", prog, len(items))
	}

	gotHashes := dirFileHashes(t, dir)
	wantHashes := dirFileHashes(t, refDir)
	if len(gotHashes) != len(wantHashes) {
		t.Fatalf("file count=%d, want %d", len(gotHashes), len(wantHashes))
	}
	for name, wh := range wantHashes {
		if gh, ok := gotHashes[name]; !ok || gh != wh {
			t.Fatalf("file %q hash mismatch (present=%v)", name, ok)
		}
	}
}

func TestBookmarkExportMultiChapterRemoteEquivalence(t *testing.T) {
	conn := newExportStubConn(2 * time.Millisecond)
	h := newExportTestHarness(t, conn)

	var items []BookmarkGalleryItem
	for ch := 1; ch <= 6; ch++ {
		chID := 200 + ch
		urls := make([]string, 6)
		for p := range 6 {
			u := fmt.Sprintf("/chapter/%d/page/%d.png", chID, p)
			urls[p] = u
			if !(ch == 3 && p == 2) { // Simulate one missing remote page.
				conn.blobs[u] = exportSyntheticPagePNG(t, 48, 48, ch*100+p)
			}
		}
		conn.pages[chID] = urls
		for _, p := range []int{0, 2, 4} {
			items = append(items, makeExportItem(ch, chID, p))
		}
	}

	dir := t.TempDir()
	res, prog := h.runExport(items, dir)
	assertMonotonicProgress(t, prog, len(items))
	if len(prog) == 0 || prog[len(prog)-1] != len(items) {
		t.Fatalf("final progress=%v, want last=%d", prog, len(items))
	}

	// Each chapter's page list should be requested at most once.
	for ch := 1; ch <= 6; ch++ {
		if calls := conn.chapterCalls(200 + ch); calls != 1 {
			t.Errorf("chapter %d page list calls=%d, want 1", 200+ch, calls)
		}
	}

	// Compare against serial reference on a fresh conn with no delay.
	refConn := newExportStubConn(0)
	refConn.pages = conn.pages
	refConn.blobs = conn.blobs
	refH := newExportTestHarness(t, refConn)
	refDir := t.TempDir()
	want := serialExportReference(t, refH.a, items, refDir)

	assertExportResultsEqual(t, res, want)
	gotHashes := dirFileHashes(t, dir)
	wantHashes := dirFileHashes(t, refDir)
	if len(gotHashes) != len(wantHashes) {
		t.Fatalf("file count=%d, want %d", len(gotHashes), len(wantHashes))
	}
	for name, wh := range wantHashes {
		if gh, ok := gotHashes[name]; !ok || gh != wh {
			t.Fatalf("file %q hash mismatch (present=%v)", name, ok)
		}
	}
}

func TestBookmarkExportCancelMidway(t *testing.T) {
	conn := newExportStubConn(0)
	blockCh := make(chan struct{})
	t.Cleanup(sync.OnceFunc(func() { close(blockCh) }))
	var blockedStarted atomic.Int32
	conn.onFetch = func(ctx context.Context, path string) {
		blockedStarted.Add(1)
		select {
		case <-blockCh:
		case <-ctx.Done():
		}
	}

	h := newExportTestHarness(t, conn)
	h.a.cfg.ReaderStitch = true
	h.a.cfg.ReaderDouble = true
	h.a.cfg.Reading = "rtl"

	// Chapter 301: page 0+1 is a local spread (both picked), page 4 is remote (blocks),
	// and page 1 (mate of page 0) appears AFTER page 4 in items!
	// When cancelled while page 4 blocks, page 1 MUST NOT appear in res.left because page 0 already covered it.
	first, second := exportSyntheticSplitSpreadPNG(t, 80, 100, true, 7)
	k301p0 := bookmarkmedia.Key{MangaID: 1, ChapterID: 301, Page: 0}
	k301p1 := bookmarkmedia.Key{MangaID: 1, ChapterID: 301, Page: 1}
	h.saveLocal(k301p0, first)
	h.saveLocal(k301p1, second)
	conn.pages[301] = []string{"/301/0", "/301/1", "/301/2", "/301/3", "/301/4"}
	conn.blobs["/301/4"] = exportSyntheticPagePNG(t, 48, 48, 301)

	// Chapter 302: page 0 is remote (blocks).
	conn.pages[302] = []string{"/302/0"}
	conn.blobs["/302/0"] = exportSyntheticPagePNG(t, 48, 48, 302)

	items := []BookmarkGalleryItem{
		makeExportItem(1, 301, 0),
		makeExportItem(2, 302, 0),
		makeExportItem(1, 301, 4),
		makeExportItem(1, 301, 1),
	}

	dir := t.TempDir()
	var (
		got      bookmarkExportResult
		finished bool
		prog     []int
	)
	cancel := h.a.exportBookmarks(items, dir, func(n int) {
		prog = append(prog, n)
	}, func(res bookmarkExportResult) {
		got = res
		finished = true
	})

	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	// Wait until at least the spread finished and a remote fetch is blocked.
	for {
		h.drain()
		if len(prog) >= 1 && blockedStarted.Load() >= 1 {
			break
		}
		select {
		case <-h.wake:
		case <-time.After(5 * time.Millisecond):
		case <-deadline.C:
			t.Fatalf("timed out waiting for blocked fetch (prog=%v, blocked=%d)", prog, blockedStarted.Load())
		}
	}

	cancel()

	for !finished {
		h.drain()
		if finished {
			break
		}
		select {
		case <-h.wake:
		case <-deadline.C:
			t.Fatal("timed out waiting for cancelled export to finish")
		}
	}
	h.drain()

	if !got.stopped {
		t.Errorf("stopped=%v, want true", got.stopped)
	}
	if got.dirErr != nil {
		t.Errorf("dirErr=%v, want nil", got.dirErr)
	}
	if got.files != 1 {
		t.Errorf("files=%d, want 1", got.files)
	}
	wantLeft := []bookmarkmedia.Key{
		{MangaID: 2, ChapterID: 302, Page: 0},
		{MangaID: 1, ChapterID: 301, Page: 4},
	}
	if !slices.Equal(got.left, wantLeft) {
		t.Errorf("left=%v, want %v", got.left, wantLeft)
	}
	assertMonotonicProgress(t, prog, len(items))
}

func TestBookmarkExportDirErr(t *testing.T) {
	t.Run("missing_dir", func(t *testing.T) {
		conn := newExportStubConn(0)
		h := newExportTestHarness(t, conn)
		items := []BookmarkGalleryItem{
			makeExportItem(1, 401, 0),
			makeExportItem(2, 402, 0),
		}
		gone := filepath.Join(t.TempDir(), "does-not-exist")
		res, prog := h.runExport(items, gone)
		if res.dirErr == nil {
			t.Fatal("expected non-nil dirErr for missing directory")
		}
		if res.stopped {
			t.Errorf("stopped=%v, want false when dirErr occurs", res.stopped)
		}
		if res.files != 0 || len(prog) != 0 {
			t.Errorf("files=%d prog=%v, want 0 and empty", res.files, prog)
		}
		wantLeft := []bookmarkmedia.Key{items[0].Key, items[1].Key}
		if !slices.Equal(res.left, wantLeft) {
			t.Errorf("left=%v, want %v", res.left, wantLeft)
		}
	})

	t.Run("unwritable_dir_multi_chapter", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("read-only directory permissions are not enforced for root or on Windows")
		}
		conn := newExportStubConn(0)
		h := newExportTestHarness(t, conn)
		var items []BookmarkGalleryItem
		for ch := 1; ch <= 4; ch++ {
			it := makeExportItem(ch, 500+ch, 0)
			h.saveLocal(it.Key, exportSyntheticPagePNG(t, 48, 48, ch))
			items = append(items, it)
		}
		roDir := filepath.Join(t.TempDir(), "readonly")
		if err := os.Mkdir(roDir, 0o555); err != nil {
			t.Fatalf("mkdir readonly: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })

		res, _ := h.runExport(items, roDir)
		if res.dirErr == nil {
			t.Fatal("expected non-nil dirErr for read-only directory")
		}
		if res.stopped {
			t.Errorf("stopped=%v, want false when dirErr cancels workers", res.stopped)
		}
		if res.files != 0 {
			t.Errorf("files=%d, want 0", res.files)
		}
		var wantLeft []bookmarkmedia.Key
		for _, it := range items {
			wantLeft = append(wantLeft, it.Key)
		}
		if !slices.Equal(res.left, wantLeft) {
			t.Errorf("left=%v, want %v", res.left, wantLeft)
		}
	})
}

func TestBookmarkExportRunsChaptersConcurrently(t *testing.T) {
	conn := newExportStubConn(0)
	var active, maxActive atomic.Int32
	bothInFlight := make(chan struct{})
	var closeOnce sync.Once
	conn.onFetch = func(ctx context.Context, path string) {
		cur := active.Add(1)
		defer active.Add(-1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		if cur >= 2 {
			closeOnce.Do(func() { close(bothInFlight) })
		}
		select {
		case <-bothInFlight:
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}

	h := newExportTestHarness(t, conn)
	var items []BookmarkGalleryItem
	for ch := 1; ch <= 3; ch++ {
		chID := 600 + ch
		u := fmt.Sprintf("/conc/%d/0.png", chID)
		conn.pages[chID] = []string{u}
		conn.blobs[u] = exportSyntheticPagePNG(t, 32, 32, ch)
		items = append(items, makeExportItem(ch, chID, 0))
	}

	res, _ := h.runExport(items, t.TempDir())
	if res.files != 3 || res.dirErr != nil || res.stopped {
		t.Fatalf("unexpected result: %+v", res)
	}
	if maxActive.Load() < 2 {
		t.Fatalf("expected concurrent multi-chapter fetches (maxActive >= 2), got %d", maxActive.Load())
	}
}

func BenchmarkBookmarkExport(b *testing.B) {
	type benchCase struct {
		name      string
		total     int
		chapters  int
		remote    bool
		spread    bool
		remoteRTT time.Duration
	}
	cases := []benchCase{
		{name: "0_local_0ms", total: 0, chapters: 0},
		{name: "1_local_0ms", total: 1, chapters: 1},
		{name: "1_remote_5ms", total: 1, chapters: 1, remote: true, remoteRTT: 5 * time.Millisecond},
		{name: "24x6ch_local_0ms", total: 24, chapters: 6},
		{name: "24x6ch_spread_local_0ms", total: 24, chapters: 6, spread: true},
		{name: "24x6ch_remote_5ms", total: 24, chapters: 6, remote: true, remoteRTT: 5 * time.Millisecond},
		{name: "100x20ch_local_0ms", total: 100, chapters: 20},
		{name: "100x20ch_remote_5ms", total: 100, chapters: 20, remote: true, remoteRTT: 5 * time.Millisecond},
	}

	pageBlob := exportSyntheticPagePNG(b, 200, 280, 1)
	spreadA, spreadB := exportSyntheticSplitSpreadPNG(b, 200, 280, true, 2)

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			conn := newExportStubConn(tc.remoteRTT)
			h := newExportTestHarness(b, conn)
			if tc.spread {
				h.a.cfg.ReaderStitch = true
				h.a.cfg.ReaderDouble = true
				h.a.cfg.Reading = "rtl"
			}

			items := make([]BookmarkGalleryItem, 0, tc.total)
			if tc.total > 0 {
				perCh := tc.total / tc.chapters
				rem := tc.total % tc.chapters
				for ch := range tc.chapters {
					chID := 1000 + ch + 1
					n := perCh
					if ch < rem {
						n++
					}
					if tc.remote {
						urls := make([]string, n*2+2)
						for p := range urls {
							u := fmt.Sprintf("/bench/%d/%d.png", chID, p)
							urls[p] = u
							conn.blobs[u] = pageBlob
						}
						conn.pages[chID] = urls
					}
					for j := range n {
						page := j * 2
						it := makeExportItem(ch+1, chID, page)
						items = append(items, it)
						if !tc.remote {
							if tc.spread {
								h.saveLocal(it.Key, spreadA)
								h.saveMate(bookmarkNeighbor(it.Key, 1), spreadB)
							} else {
								h.saveLocal(it.Key, pageBlob)
							}
						}
					}
				}
			}

			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				dir := b.TempDir()
				if tc.remote {
					// Ensure each iteration starts with an uncached chapter page list.
					clear(h.a.ensureBookmarkThumbs().chPages)
				}
				b.StartTimer()
				res, _ := h.runExport(items, dir)
				if res.dirErr != nil || res.stopped || len(res.missed) != 0 || len(res.left) != 0 {
					b.Fatalf("unexpected benchmark result: %+v", res)
				}
			}
		})
	}
}
