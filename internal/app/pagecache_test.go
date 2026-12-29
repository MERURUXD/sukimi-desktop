package app

import (
	"context"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

type pageHits struct {
	mu    sync.Mutex
	count int
	bad   bool // When true, the server sends undecodable content.
}

func (p *pageHits) total() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.count
}

func (p *pageHits) setBad(bad bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bad = bad
}

// pageCacheHarness connects to the fake server with local caching enabled and counts page image responses.
// Give every chapter and page a different image width so reads from the wrong cache entry are detectable.
func pageCacheHarness(t *testing.T) (*harness, *pageHits) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	var imgs [3][3][]byte
	for ch := range imgs {
		for n := range imgs[ch] {
			imgs[ch][n] = marginPNG(t, 60+10*n+30*ch, 90, image.Rect(5, 5, 55, 85))
		}
	}
	hits := &pageHits{}
	h.fake.PageImage = func(ch, n int) []byte {
		hits.mu.Lock()
		defer hits.mu.Unlock()
		hits.count++
		if hits.bad {
			return []byte("这不是图片")
		}
		return imgs[ch%3][n%3]
	}
	h.useCacheRoot(t.TempDir())
	h.a.cfg.Reading = "ltr"
	h.connect()
	return h, hits
}

// readChapter opens chapter 1 and waits for all three pages to finish processing, excluding next-chapter prefetch.
func (h *harness) readChapter() {
	h.t.Helper()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.until("page image loaded", h.pagesSettled)
}

func (h *harness) pagesSettled() bool {
	r := h.a.reader
	if r == nil || len(r.fetching) > 0 {
		return false
	}
	lo, hi := r.window()
	for i := max(0, lo); i <= min(hi, len(r.pages)-1); i++ {
		if p := r.pages[i]; p.loading || p.data == nil && p.err == nil {
			return false
		}
	}
	return true
}

func (h *harness) closeAndReopen() {
	h.t.Helper()
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool {
		return h.a.screen == screenMain && h.tt.HasText(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	})
	h.settle()
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.until("page image loaded", h.pagesSettled)
}

func (h *harness) pageWidths() (w []float32) {
	for _, p := range h.a.reader.pages {
		w = append(w, p.width)
	}
	return w
}

func TestPagesLoadFromDiskOnReopen(t *testing.T) {
	h, hits := pageCacheHarness(t)
	h.readChapter()
	first, widths := hits.total(), h.pageWidths()
	if first < 3 || widths[0] == widths[1] {
		t.Fatalf("First open fetched %d pages; page widths: %v", first, widths)
	}
	check := func(when string) {
		t.Helper()
		if got := hits.total(); got != first {
			t.Fatalf("%s requested %d more pages from the server", when, got-first)
		}
		if got := h.pageWidths(); !slices.Equal(got, widths) || h.a.reader.pages[0].image == nil {
			t.Fatalf("%s read the local cache with page widths %v, want %v", when, got, widths)
		}
	}
	h.closeAndReopen()
	check("same chapter reopened")
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	h.relaunch()
	h.readChapter()
	check("next launch")
}

func TestReloadChapterRefetchesAndRecaches(t *testing.T) {
	h, hits := pageCacheHarness(t)
	h.readChapter()
	first := hits.total()
	h.a.reloadChapter()
	h.until("reload completed", func() bool { return h.a.reader.activeReload == nil && h.pagesSettled() })
	if got := hits.total() - first; got < 3 {
		t.Fatalf("Chapter reload requested only %d pages from the server, want at least 3", got)
	}
	after := hits.total()
	h.closeAndReopen()
	if got := hits.total(); got != after {
		t.Fatalf("Reopening after reload requested %d more pages from the server", got-after)
	}
}

// Do not cache undecodable content; otherwise Retry would keep reading it.
func TestBadPageIsNotCached(t *testing.T) {
	h, hits := pageCacheHarness(t)
	hits.setBad(true)
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("failure notice", func() bool { return h.a.screen == screenReader && h.tt.HasText(zh.ReaderPageLoadFailed()) })
	h.until("page image loaded", h.pagesSettled)
	if got := diskcache.Usage(h.a.cacheRoot, diskcache.Pages); got != 0 {
		t.Fatalf("Undecodable content was cached: %d bytes", got)
	}
	hits.setBad(false)
	h.click(zh.ReaderRetry())
	h.until("visible after retry", func() bool { return h.a.reader.pages[0].image != nil })
}

func TestBrokenCachedPageFallsBackToServer(t *testing.T) {
	h, hits := pageCacheHarness(t)
	h.readChapter()
	first := hits.total()
	r := h.a.reader
	ch := r.stepOf(r.pages[0]).chapter()
	disk := diskcache.Open(h.a.cacheRoot, diskcache.Pages, backend.SuwayomiAt(h.a.server))
	key := pageCacheKey(r.d.m.id, ch.id, 0)
	version := pageCacheVersion(r.pages[0].total, ch.name)
	if _, ok := disk.Get(key, version); !ok {
		t.Fatal("First page was not saved locally")
	}
	if err := disk.Put(key, version, []byte("坏掉的缓存")); err != nil {
		t.Fatal(err)
	}
	h.closeAndReopen()
	if got := hits.total(); got != first+1 {
		t.Fatalf("Corrupt cache should fetch exactly one additional page from the server, got %d", got-first)
	}
	if p := h.a.reader.pages[0]; p.image == nil || p.err != nil {
		t.Fatalf("Corrupt cache did not fall back to the server: %q", p.err)
	}
}

func TestClearPageCacheFromSettings(t *testing.T) {
	h, hits := pageCacheHarness(t)
	h.readChapter()
	first := hits.total()
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	h.openSettings(zh.SettingsReading())
	h.until("disk usage counted", func() bool { return !h.a.pageCache.busy && h.a.pageCache.used > 0 })
	scrollInto(h, zh.SettingsPageCacheClear())
	h.click(zh.SettingsPageCacheClear())
	h.until("cleanup completed", func() bool { return !h.a.pageCache.busy && h.a.pageCache.used == 0 })
	if got := diskcache.Usage(h.a.cacheRoot, diskcache.Pages); got != 0 {
		t.Fatalf("Local page images still occupy %d bytes after clearing", got)
	}
	if hits.total() != first {
		t.Fatal("Page images were downloaded again while clearing the cache")
	}
}

// Page loads outlive the session that started them, so removing the cache directory must wait for their disk writes.
func TestStopWaitsForPageLoads(t *testing.T) {
	h, _ := pageCacheHarness(t)
	// Loaders stop at the disk cache until the lock is released.
	h.a.pageCache.mu.Lock()
	unlock := sync.OnceFunc(h.a.pageCache.mu.Unlock)
	defer unlock()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("page loads started", func() bool { return h.a.reader != nil && len(h.a.reader.loads) > 0 })
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		stopApp(h.a)
	}()
	select {
	case <-stopped:
		t.Error("The app stopped while page loads could still write to disk")
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	<-stopped
}

// Late downloads started before a reload or clear must not put stale images back in the cache.
func TestStaleDownloadIsNotCached(t *testing.T) {
	var c pageCache
	root := t.TempDir()
	disk := diskcache.Open(root, diskcache.Pages, backend.SuwayomiAt("http://a.test"))
	before := c.mu.Epoch.Load()
	c.forget(context.Background(), disk, 1, 2, 3)
	c.put(context.Background(), root, disk, "k", "1", []byte("旧图"), before)
	if _, ok := c.get(disk, "k", "1"); ok {
		t.Fatal("Download started before reload wrote to the cache")
	}
	c.put(context.Background(), root, disk, "k", "1", []byte("新图"), c.mu.Epoch.Load())
	if _, ok := c.get(disk, "k", "1"); !ok {
		t.Fatal("Subsequent download did not write to the cache")
	}
}

// Reading many chapters in one session must trigger cleanup without waiting for reconnect.
func TestPageCacheTrimsWhileWriting(t *testing.T) {
	old := pageCacheLimit
	pageCacheLimit = 800
	t.Cleanup(func() { pageCacheLimit = old })
	var c pageCache
	root := t.TempDir()
	disk := diskcache.Open(root, diskcache.Pages, backend.SuwayomiAt("http://a.test"))
	write := func(n int) {
		c.put(context.Background(), root, disk, pageCacheKey(1, 2, n), "1", make([]byte, 100), 0)
	}
	idle := func() {
		for deadline := time.Now().Add(5 * time.Second); c.trimming.Load(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("Cache trim never completed")
			}
		}
	}
	for n := range 40 {
		write(n)
	}
	// Run only one cleanup at a time. A later trigger cleans up writes made during it; wait for idle before writing another page.
	idle()
	write(40)
	idle()
	if got := diskcache.Usage(root, diskcache.Pages); got > pageCacheLimit {
		t.Fatalf("Page images occupy %d bytes after writes, want no more than %d", got, pageCacheLimit)
	}
}

func countCacheFiles(dir string) int {
	var n int
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

// Canceling a page load context before or during decode must not write the page into the disk cache.
func TestCanceledPageReadDoesNotWriteCache(t *testing.T) {
	h, _ := pageCacheHarness(t)
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.until("page image loaded", h.pagesSettled)

	r := h.a.reader
	p := r.pages[0]
	s := r.stepOf(p)
	pagesDir := filepath.Join(h.a.imageRoot(), "pages")
	if err := os.RemoveAll(pagesDir); err != nil {
		t.Fatal(err)
	}

	read := h.a.pageReader(s, p)
	ctx, cancel := context.WithCancel(context.Background())
	_, err := read(ctx, func(data []byte) error {
		cancel()
		return nil
	})
	if err != nil && ctx.Err() == nil {
		t.Fatalf("unexpected error before cancel: %v", err)
	}
	if got := countCacheFiles(pagesDir); got != 0 {
		t.Fatalf("canceled page read wrote %d file(s) into pages cache, want 0", got)
	}

	// Pre-canceled context must also skip caching.
	canceledCtx, stop := context.WithCancel(context.Background())
	stop()
	_, _ = read(canceledCtx, func([]byte) error { return nil })
	if got := countCacheFiles(pagesDir); got != 0 {
		t.Fatalf("pre-canceled page read wrote %d file(s) into pages cache, want 0", got)
	}
}

// Closing the reader and calling stopApp must not leave background pageCache writes writing into pagesDir after cleanup.
func TestStopAppAndLeaveReaderDrainPageCacheWrites(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, 3
	img := marginPNG(t, 60, 90, image.Rect(5, 5, 55, 85))

	var fetched atomic.Int32
	allFetched := make(chan struct{})
	releaseFetch := make(chan struct{})
	var closeAllOnce sync.Once
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseFetch) }) }
	t.Cleanup(release)

	h.fake.PageImage = func(ch, n int) []byte {
		if fetched.Add(1) >= 3 {
			closeAllOnce.Do(func() { close(allFetched) })
		}
		select {
		case <-releaseFetch:
		case <-time.After(5 * time.Second):
		}
		return img
	}

	h.useCacheRoot(t.TempDir())
	h.a.cfg.Reading = "ltr"
	h.connect()

	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })

	select {
	case <-allFetched:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for 3 page fetches to start (got %d)", fetched.Load())
	}

	// Hold pageCache.mu so page puts queue behind the lock, then release fetches so they decode and reach c.put.
	h.a.pageCache.mu.Lock()
	locked := true
	unlock := func() {
		if locked {
			locked = false
			h.a.pageCache.mu.Unlock()
		}
	}
	t.Cleanup(unlock)

	release()
	// Give the 3 worker goroutines time to decode and reach c.put.
	time.Sleep(50 * time.Millisecond)

	h.a.leaveReader()

	stopDone := make(chan struct{})
	go func() {
		stopApp(h.a)
		close(stopDone)
	}()

	// If stopApp returns while pageCache.mu is still held, unlock only after removing pagesDir so any late writes show up.
	select {
	case <-stopDone:
		pagesDir := filepath.Join(h.a.imageRoot(), "pages")
		if err := os.RemoveAll(pagesDir); err != nil {
			t.Fatal(err)
		}
		unlock()
		time.Sleep(80 * time.Millisecond)
		if got := countCacheFiles(pagesDir); got != 0 {
			t.Fatalf("pages cache received %d file write(s) after leaveReader + stopApp + RemoveAll", got)
		}
	case <-time.After(80 * time.Millisecond):
		// stopApp is properly waiting for in-flight pageCache work; release the lock and verify it drains cleanly.
		unlock()
		select {
		case <-stopDone:
		case <-time.After(5 * time.Second):
			t.Fatal("stopApp did not return after releasing pageCache.mu")
		}
		pagesDir := filepath.Join(h.a.imageRoot(), "pages")
		if err := os.RemoveAll(pagesDir); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
		if got := countCacheFiles(pagesDir); got != 0 {
			t.Fatalf("pages cache received %d file write(s) after stopApp drained and RemoveAll", got)
		}
	}
}

// Background imageCache work must not block readyToQuit on the UI thread:
// readyToQuit enters quitFlushing immediately, finishes via the event loop once work completes (or after quitWait),
// and stopApp still waits for full drain.
func TestStopAppAndQuitDrainBackgroundImageCacheWork(t *testing.T) {
	t.Run("finishes_on_completion_without_blocking_ui", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		f := &fakeShell{}
		f.install(h.a)
		h.useCacheRoot(t.TempDir())
		h.connect()

		disk := diskcache.Open(h.a.imageRoot(), diskcache.Pages, backend.SuwayomiAt(h.a.server))
		if err := disk.Put("k", "1", make([]byte, 2<<20)); err != nil {
			t.Fatal(err)
		}

		// Block background setImageLimit trim on pageCache.mu.
		h.a.pageCache.mu.Lock()
		unlock := sync.OnceFunc(h.a.pageCache.mu.Unlock)
		t.Cleanup(unlock)

		if err := h.a.setImageLimit(false, 1); err != nil {
			t.Fatal(err)
		}

		// Use a long quitWait so only work completion can trigger finishQuit, and readyToQuit must not block.
		setForTest(t, &quitWait, time.Hour)
		var ready bool
		returnsPromptly(t, "readyToQuit", unlock, func() { ready = h.a.readyToQuit() })
		if ready {
			t.Fatal("readyToQuit returned true while setImageLimit trim was still active")
		}
		if h.a.quitting != quitFlushing {
			t.Fatalf("quitting = %v, want quitFlushing", h.a.quitting)
		}
		if f.hidden != 1 || f.quits != 0 {
			t.Fatalf("hidden=%d quits=%d, want 1, 0", f.hidden, f.quits)
		}

		// Releasing the lock lets finishWork drop active to 0 and post finishImageCacheQuit -> finishQuit.
		unlock()
		h.until("quit after imageCache trim completes", func() bool {
			return f.quits == 1 && h.a.quitting == quitDone
		})
	})

	t.Run("converges_on_quitWait_and_stopApp_drains", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		f := &fakeShell{}
		f.install(h.a)
		h.useCacheRoot(t.TempDir())
		h.connect()

		pagesDir := filepath.Join(h.a.imageRoot(), "pages")
		disk := diskcache.Open(h.a.imageRoot(), diskcache.Pages, backend.SuwayomiAt(h.a.server))
		if err := disk.Put("k", "1", make([]byte, 2<<20)); err != nil {
			t.Fatal(err)
		}

		// Block background setImageLimit trim on pageCache.mu.
		h.a.pageCache.mu.Lock()
		unlock := sync.OnceFunc(h.a.pageCache.mu.Unlock)
		t.Cleanup(unlock)

		if err := h.a.setImageLimit(false, 1); err != nil {
			t.Fatal(err)
		}

		setForTest(t, &quitWait, 60*time.Millisecond)
		start := time.Now()
		if h.a.readyToQuit() {
			t.Fatal("readyToQuit returned true while setImageLimit trim was still active")
		}
		if elapsed := time.Since(start); elapsed >= quitWait {
			t.Fatalf("readyToQuit blocked UI thread for %v (quitWait=%v)", elapsed, quitWait)
		}
		if h.a.quitting != quitFlushing {
			t.Fatalf("quitting = %v, want quitFlushing", h.a.quitting)
		}

		// Even while the trim remains blocked, scheduleQuitDeadline must converge quit after quitWait.
		h.until("quit after quitWait deadline", func() bool {
			return f.quits == 1 && h.a.quitting == quitDone
		})

		// stopApp must still block until the trim goroutine completes once the lock is released.
		stopDone := make(chan struct{})
		go func() {
			stopApp(h.a)
			close(stopDone)
		}()
		select {
		case <-stopDone:
			t.Fatal("stopApp returned while setImageLimit trim goroutine was still blocked")
		case <-time.After(40 * time.Millisecond):
		}
		unlock()
		select {
		case <-stopDone:
		case <-time.After(5 * time.Second):
			t.Fatal("stopApp did not finish after releasing pageCache.mu")
		}
		if err := os.RemoveAll(pagesDir); err != nil {
			t.Fatal(err)
		}
	})
}

// clearCovers and measurePageCache background goroutines must also drain before stopApp returns,
// and offline local pages (p.local == true) must never write into pageCache.
func TestStopAppDrainsCoverAndMeasureCacheWork(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.useCacheRoot(t.TempDir())
	h.connect()

	// Block both pageCache.mu (for measurePageCache(true)) and pageCache.cover.mu (for clearCovers).
	h.a.pageCache.mu.Lock()
	pageLocked := true
	unlockPage := func() {
		if pageLocked {
			pageLocked = false
			h.a.pageCache.mu.Unlock()
		}
	}
	t.Cleanup(unlockPage)

	h.a.pageCache.cover.mu.Lock()
	coverLocked := true
	unlockCover := func() {
		if coverLocked {
			coverLocked = false
			h.a.pageCache.cover.mu.Unlock()
		}
	}
	t.Cleanup(unlockCover)

	h.a.measurePageCache(true)
	h.a.clearCovers(nil)

	stopDone := make(chan struct{})
	go func() {
		stopApp(h.a)
		close(stopDone)
	}()

	select {
	case <-stopDone:
		t.Fatal("stopApp returned while measurePageCache and clearCovers were still blocked")
	case <-time.After(40 * time.Millisecond):
	}

	unlockPage()
	select {
	case <-stopDone:
		t.Fatal("stopApp returned while clearCovers was still blocked")
	case <-time.After(40 * time.Millisecond):
	}

	unlockCover()
	select {
	case <-stopDone:
	case <-time.After(5 * time.Second):
		t.Fatal("stopApp did not finish after releasing pageCache and cover locks")
	}
}

type cancelWatchConn struct {
	backend.Conn
	mu       sync.Mutex
	targetCh int
	armed    bool
	started  chan struct{}
	canceled chan struct{}
	release  chan struct{}
}

func (g *cancelWatchConn) arm(ch int) (started, canceled, release chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	started = make(chan struct{})
	canceled = make(chan struct{})
	release = make(chan struct{})
	g.targetCh = ch
	g.armed = true
	g.started = started
	g.canceled = canceled
	g.release = release
	return started, canceled, release
}

func (g *cancelWatchConn) ChapterPages(ctx context.Context, chapter int) ([]string, error) {
	g.mu.Lock()
	intercept := g.armed && chapter == g.targetCh
	var started, canceled, release chan struct{}
	if intercept {
		g.armed = false
		started, canceled, release = g.started, g.canceled, g.release
	}
	g.mu.Unlock()
	if !intercept {
		return g.Conn.ChapterPages(ctx, chapter)
	}
	close(started)
	select {
	case <-ctx.Done():
		close(canceled)
		return nil, ctx.Err()
	case <-release:
		return g.Conn.ChapterPages(ctx, chapter)
	}
}

func TestReloadChapterCancelsOnLeaveReaderAndPreservesCache(t *testing.T) {
	h, hits := pageCacheHarness(t)
	h.readChapter()
	ch1 := h.a.reader.here().id
	pagesDir := filepath.Join(h.a.imageRoot(), "pages")
	filesBefore := countCacheFiles(pagesDir)
	if filesBefore < 3 {
		t.Fatalf("expected at least 3 cached page files, got %d", filesBefore)
	}
	hitsBefore := hits.total()
	epochBefore := h.a.pageCache.mu.Epoch.Load()

	watch := &cancelWatchConn{Conn: h.a.conn}
	h.a.conn = watch
	started, canceled, release := watch.arm(ch1)
	defer releaseOnce(t, release)()

	h.post(act(func() { h.a.reloadChapter() }))
	waitGate(t, h, started, "reload ChapterPages started")

	h.post(act(func() { h.a.leaveReader() }))
	waitGate(t, h, canceled, "ChapterPages reload canceled after leaveReader")
	h.a.pageWork.Wait()
	h.until("inflight drained", func() bool { return h.a.inflight.Load() == 0 })

	if got := h.a.pageCache.mu.Epoch.Load(); got != epochBefore {
		t.Fatalf("pageCache.epoch changed after canceled reload: %d -> %d", epochBefore, got)
	}
	if got := countCacheFiles(pagesDir); got != filesBefore {
		t.Fatalf("pages cache file count changed after canceled reload: %d -> %d", filesBefore, got)
	}

	// Reopening chapter 1 should still hit the disk cache without re-fetching images.
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader reopened", func() bool { return h.a.screen == screenReader && h.pagesSettled() })
	if got := hits.total(); got != hitsBefore {
		t.Fatalf("reopening chapter after canceled reload requested %d extra page(s)", got-hitsBefore)
	}
}

func TestReloadChapterCancelsOnChapterSwitchAndPreservesCache(t *testing.T) {
	h, _ := pageCacheHarness(t)
	h.readChapter()
	r := h.a.reader
	ch1 := r.here().id
	ch3 := apitest.ChapterID(2, 3)
	pagesDir := filepath.Join(h.a.imageRoot(), "pages")
	filesBefore := countCacheFiles(pagesDir)
	epochBefore := h.a.pageCache.mu.Epoch.Load()

	watch := &cancelWatchConn{Conn: h.a.conn}
	h.a.conn = watch
	started, canceled, release := watch.arm(ch1)
	defer releaseOnce(t, release)()

	h.post(act(func() { h.a.reloadChapter() }))
	waitGate(t, h, started, "ch1 reload started")

	h.post(act(func() { h.a.goChapter(step{r.d, ch3}) }))
	waitGate(t, h, canceled, "stale ch1 reload canceled after switching to ch3")
	h.until("ch3 settled", func() bool { return r.here().id == ch3 && r.activeReload == nil && h.pagesSettled() })
	h.a.pageWork.Wait()

	if r.notice != nil {
		t.Fatalf("canceled stale reload set notice on new chapter: %q", r.notice.text(zh))
	}
	if got := h.a.pageCache.mu.Epoch.Load(); got != epochBefore {
		t.Fatalf("pageCache.epoch changed after chapter-switch canceled reload: %d -> %d", epochBefore, got)
	}
	if got := countCacheFiles(pagesDir); got < filesBefore+3 {
		t.Fatalf("expected ch1 (%d) and ch3 (3) cached files to be preserved, got %d", filesBefore, got)
	}
}

func TestReloadChapterForgetTrackedByQuitAndStopApp(t *testing.T) {
	t.Run("readyToQuit_enters_quitFlushing_and_finishes_on_unlock", func(t *testing.T) {
		h, _ := pageCacheHarness(t)
		f := &fakeShell{}
		f.install(h.a)
		h.readChapter()

		h.a.pageCache.mu.Lock()
		unlock := sync.OnceFunc(h.a.pageCache.mu.Unlock)
		t.Cleanup(unlock)

		h.post(act(func() { h.a.reloadChapter() }))
		h.until("pageCache.forget active", func() bool { return h.a.pageCache.activeWork() })

		setForTest(t, &quitWait, time.Hour)
		var ready bool
		returnsPromptly(t, "readyToQuit", unlock, func() { ready = h.a.readyToQuit() })
		if ready {
			t.Fatal("readyToQuit returned true while pageCache.forget was still active")
		}
		if h.a.quitting != quitFlushing {
			t.Fatalf("quitting = %v, want quitFlushing", h.a.quitting)
		}
		if f.quits != 0 {
			t.Fatalf("quits = %d, want 0 while forget is blocked", f.quits)
		}

		unlock()
		h.until("quit completed after forget unlocked", func() bool {
			return f.quits == 1 && h.a.quitting == quitDone
		})
	})

	t.Run("stopApp_waits_for_blocked_forget", func(t *testing.T) {
		h, _ := pageCacheHarness(t)
		h.readChapter()

		h.a.pageCache.mu.Lock()
		unlock := sync.OnceFunc(h.a.pageCache.mu.Unlock)
		t.Cleanup(unlock)

		h.post(act(func() { h.a.reloadChapter() }))
		h.until("pageCache.forget active", func() bool { return h.a.pageCache.activeWork() })

		stopDone := make(chan struct{})
		go func() {
			stopApp(h.a)
			close(stopDone)
		}()

		select {
		case <-stopDone:
			t.Fatal("stopApp returned while pageCache.forget was still blocked on pageCache.mu")
		case <-time.After(60 * time.Millisecond):
		}

		unlock()
		select {
		case <-stopDone:
		case <-time.After(5 * time.Second):
			t.Fatal("stopApp did not finish after releasing pageCache.mu")
		}
	})
}

func TestReloadChapterDropsOldPreviewThumbnails(t *testing.T) {
	h, _ := pageCacheHarness(t)
	h.readChapter()
	r := h.a.reader
	chID := r.here().id
	otherChID := chID + 999

	bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 8, 8)))
	old0 := thumbKey{page: pageKey{chID, 0}, reload: 0, scale: 1.5}
	old1 := thumbKey{page: pageKey{chID, 1}, reload: 0, scale: 1.5}
	other := thumbKey{page: pageKey{otherChID, 0}, reload: 0, scale: 1.5}
	r.preview.keep(old0, bmp)
	r.preview.keep(other, bmp)
	r.preview.keep(old1, bmp)

	h.post(act(func() { h.a.reloadChapter() }))
	h.until("reload completed", func() bool { return r.activeReload == nil && h.pagesSettled() })

	for k := range r.preview.thumbs {
		if k.page[0] == chID && k.reload == 0 {
			t.Fatalf("stale reload=0 preview thumbnail remained in thumbs: %+v", k)
		}
	}
	for _, k := range r.preview.recent {
		if k.page[0] == chID && k.reload == 0 {
			t.Fatalf("stale reload=0 preview thumbnail remained in recent: %+v", k)
		}
	}
	if r.preview.thumbs[other] == nil || !slices.Contains(r.preview.recent, other) {
		t.Fatal("reloading chapter dropped unrelated chapter preview thumbnail")
	}
}

func TestReloadOfflineChapterDoesNotTouchOfflineFiles(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)

	snapshotDir := func(root string) map[string][]byte {
		out := map[string][]byte{}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[rel] = data
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	beforeFiles := snapshotDir(h.a.offlineRoot)
	if len(beforeFiles) == 0 {
		t.Fatal("expected offline copy files on disk")
	}
	epochBefore := h.a.pageCache.mu.Epoch.Load()

	h.click(zh.DetailChapterRowUnread("第 3 话"))
	h.until("offline reader settled", func() bool {
		return h.a.screen == screenReader && h.a.reader != nil && h.pagesSettled()
	})
	if !h.a.reader.pages[0].local {
		t.Fatal("expected offline chapter pages to be local")
	}

	h.post(act(func() { h.a.reloadChapter() }))
	h.until("offline reload completed", func() bool {
		return h.a.reader.activeReload == nil && h.pagesSettled()
	})
	h.a.pageWork.Wait()

	if got := h.a.pageCache.mu.Epoch.Load(); got != epochBefore {
		t.Fatalf("reloading offline chapter incremented pageCache.epoch: %d -> %d", epochBefore, got)
	}
	afterFiles := snapshotDir(h.a.offlineRoot)
	if len(afterFiles) != len(beforeFiles) {
		t.Fatalf("offline file count changed during reload: %d -> %d", len(beforeFiles), len(afterFiles))
	}
	for rel, want := range beforeFiles {
		got, ok := afterFiles[rel]
		if !ok {
			t.Fatalf("offline file deleted during reload: %s", rel)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("offline file modified during reload: %s", rel)
		}
	}
}
