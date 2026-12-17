package app

import (
	"image"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type pageHits struct {
	mu    sync.Mutex
	count int
	bad   bool // 为真时服务端返回解不开的内容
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

// pageCacheHarness 开着本机缓存连上假服务端，并数服务端给出页图的次数。
// 各话各页的图宽度不同，读到别的页的缓存时看得出来。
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

// readChapter 打开第 1 话，等三页都处理完（下一话的预取不计，只看本话）。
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
	h.until("reload completed", func() bool { return !h.a.reader.reloading && h.pagesSettled() })
	if got := hits.total() - first; got < 3 {
		t.Fatalf("Chapter reload requested only %d pages from the server, want at least 3", got)
	}
	after := hits.total()
	h.closeAndReopen()
	if got := hits.total(); got != after {
		t.Fatalf("Reopening after reload requested %d more pages from the server", got-after)
	}
}

// 解不开的内容不能存下，否则「重试」永远读到它。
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

// 重新载入、清除之前发起的下载，晚到了也不能把旧图写回来。
func TestStaleDownloadIsNotCached(t *testing.T) {
	var c pageCache
	root := t.TempDir()
	disk := diskcache.Open(root, diskcache.Pages, backend.SuwayomiAt("http://a.test"))
	before := c.epoch.Load()
	c.forget(disk, 1, 2, 3)
	c.put(root, disk, "k", "1", []byte("旧图"), before)
	if _, ok := c.get(disk, "k", "1"); ok {
		t.Fatal("Download started before reload wrote to the cache")
	}
	c.put(root, disk, "k", "1", []byte("新图"), c.epoch.Load())
	if _, ok := c.get(disk, "k", "1"); !ok {
		t.Fatal("Subsequent download did not write to the cache")
	}
}

// 一次读很多话时不能等到下次连接才清理。
func TestPageCacheTrimsWhileWriting(t *testing.T) {
	old := pageCacheLimit
	pageCacheLimit = 800
	t.Cleanup(func() { pageCacheLimit = old })
	var c pageCache
	root := t.TempDir()
	disk := diskcache.Open(root, diskcache.Pages, backend.SuwayomiAt("http://a.test"))
	write := func(n int) {
		c.put(root, disk, pageCacheKey(1, 2, n), "1", make([]byte, 100), 0)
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
	// 清理同时只跑一个，途中写入的由下一次触发清掉：等空下来再写一页
	idle()
	write(40)
	idle()
	if got := diskcache.Usage(root, diskcache.Pages); got > pageCacheLimit {
		t.Fatalf("Page images occupy %d bytes after writes, want no more than %d", got, pageCacheLimit)
	}
}
