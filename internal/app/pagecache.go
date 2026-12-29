package app

import (
	"context"
	"fmt"
	"log"
	"sync"
	"sync/atomic"

	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// Cache original page bytes under cacheRoot, scoped to the server instance, for reuse when paging back, reopening a chapter, or restarting the app.
// Pages from an offline copy are already on disk and are not cached again. Demo mode has no cacheRoot and does not persist pages.

// pageCacheLimit is the fallback budget shared by all servers. Trim in the background on connection and whenever writes reach one eighth of the effective budget.
// Only tests override this fallback.
var pageCacheLimit int64 = 1 << 30

type imageCache struct {
	limit atomic.Int64

	mu       diskcache.Guard // Exclude writes and deletions during reads; Windows cannot delete open files.
	written  int64           // Bytes written toward the next trim trigger, guarded by mu.
	trimming atomic.Bool

	workMu sync.Mutex
	active int
	idle   chan struct{}
	onIdle func() // Called without workMu when active reaches 0; may be nil.
}

func (c *imageCache) startWork() {
	c.workMu.Lock()
	c.active++
	c.workMu.Unlock()
}

func (c *imageCache) finishWork() {
	c.workMu.Lock()
	c.active--
	var onIdle func()
	if c.active == 0 {
		if c.idle != nil {
			close(c.idle)
			c.idle = nil
		}
		onIdle = c.onIdle
	}
	c.workMu.Unlock()
	if onIdle != nil {
		onIdle()
	}
}

func (c *imageCache) activeWork() bool {
	c.workMu.Lock()
	n := c.active
	c.workMu.Unlock()
	return n > 0
}

func (c *imageCache) wait() {
	for {
		c.workMu.Lock()
		if c.active == 0 {
			c.workMu.Unlock()
			return
		}
		ch := c.idle
		if ch == nil {
			ch = make(chan struct{})
			c.idle = ch
		}
		c.workMu.Unlock()
		<-ch
	}
}

type pageCache struct {
	epoch atomic.Uint64 // Clearing the cache or reloading a chapter advances the write epoch. Older loaders may finish, but their cache writes are skipped.
	imageCache
	cover imageCache
	// Settings usage and busy state are owned by the UI thread.
	used int64
	busy bool
}

func (c *pageCache) setOnIdle(fn func()) {
	c.imageCache.workMu.Lock()
	c.imageCache.onIdle = fn
	c.imageCache.workMu.Unlock()
	c.cover.workMu.Lock()
	c.cover.onIdle = fn
	c.cover.workMu.Unlock()
}

func (c *pageCache) activeWork() bool {
	return c.imageCache.activeWork() || c.cover.activeWork()
}

func (c *pageCache) wait() {
	c.imageCache.wait()
	c.cover.wait()
}

func (a *app) pageDisk() *diskcache.Cache {
	a.pageCache.limit.Store(a.imageLimit(false))
	return diskcache.Open(a.imageRoot(), diskcache.Pages, a.serverInstance())
}

// Key pages by manga ID, chapter ID, and page index rather than URLs, which can change across server versions or chapter orderings.
func pageCacheKey(manga, chapter, num int) string {
	return fmt.Sprintf("%d/%d/%d", manga, chapter, num)
}

// Include the page count and chapter name to invalidate cached pages after a count change or when a reused chapter ID has a different name.
// Omit upload time because some sources return relative timestamps that change on every refresh.
func pageCacheVersion(total int, name string) string {
	return fmt.Sprintf("%d %q", total, name)
}

// pageReader loads original bytes in the background. On a miss or after dropping cached bytes rejected by use,
// fetch from the server or local copy. Only accepted server bytes can enter the cache. Return nil on fetch failure, or the bytes and error if use rejects them.
func (a *app) pageReader(s step, p page) func(context.Context, func([]byte) error) ([]byte, error) {
	fetch, ch := a.pageFetcher(), s.chapter()
	var disk *diskcache.Cache
	if !p.local {
		disk = a.pageDisk()
	}
	c, root, epoch := &a.pageCache, a.imageRoot(), a.pageCache.epoch.Load()
	key, version := pageCacheKey(s.d.m.id, ch.id, p.num), pageCacheVersion(p.total, ch.name)
	return func(ctx context.Context, use func([]byte) error) ([]byte, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if data, ok := c.get(disk, key, version); ok {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if use(data) == nil {
				return data, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			c.drop(disk, key)
		}
		data, err := fetch(ctx, p, ch.id)
		if err != nil {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err := use(data); err != nil {
			return data, err
		}
		if ctx.Err() != nil {
			return data, nil
		}
		c.put(ctx, root, disk, key, version, data, epoch)
		return data, nil
	}
}

func (c *pageCache) get(disk *diskcache.Cache, key, version string) ([]byte, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return disk.Get(key, version)
}

func (c *pageCache) drop(disk *diskcache.Cache, key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	disk.Drop(key)
}

// Log a disk cache write failure without discarding the page already fetched.
func (c *pageCache) put(ctx context.Context, root string, disk *diskcache.Cache, key, version string, data []byte, epoch uint64) {
	if disk == nil || ctx != nil && ctx.Err() != nil {
		return
	}
	c.startWork()
	defer c.finishWork()
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx != nil && ctx.Err() != nil || c.epoch.Load() != epoch {
		return
	}
	if err := disk.Put(key, version, data); err != nil {
		log.Printf("Could not cache the image on disk: %v", err)
		return
	}
	limit := c.limit.Load()
	if limit == 0 {
		limit = pageCacheLimit
	}
	c.wrote(root, diskcache.Pages, int64(len(data)), limit)
}

func (c *imageCache) wrote(root string, kind diskcache.Kind, n, limit int64) {
	if c.written += n; c.written >= limit/8 {
		c.written = 0
		c.trim(root, kind, limit)
	}
}

func (c *imageCache) trim(root string, kind diskcache.Kind, limit int64) {
	if root == "" || !c.trimming.CompareAndSwap(false, true) {
		return
	}
	c.startWork()
	go func() {
		defer c.finishWork()
		c.mu.Lock()
		defer c.mu.Unlock()
		defer c.trimming.Store(false)
		if current := c.limit.Load(); current != 0 {
			limit = current
		}
		diskcache.Trim(root, kind, limit)
	}()
}

// forget invalidates earlier cache writes and drops the first n cached pages of the chapter being reloaded.
func (c *pageCache) forget(ctx context.Context, disk *diskcache.Cache, manga, chapter, n int) {
	if disk == nil || ctx != nil && ctx.Err() != nil {
		return
	}
	c.startWork()
	defer c.finishWork()
	c.epoch.Add(1)
	for num := range n {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		if ctx != nil && ctx.Err() != nil {
			c.mu.Unlock()
			return
		}
		disk.Drop(pageCacheKey(manga, chapter, num))
		c.mu.Unlock()
	}
}

// measurePageCache counts page-cache usage in the background, optionally clearing it first.
func (a *app) measurePageCache(clear bool) {
	c, root := &a.pageCache, a.imageRoot()
	if c.busy || root == "" {
		return
	}
	c.busy = true
	if clear {
		c.epoch.Add(1)
	}
	// Use post rather than later: the cache spans servers, so a session change must not discard the measurement or leave busy set.
	c.startWork()
	go func() {
		defer c.finishWork()
		var err error
		if clear {
			c.mu.Lock()
			err = diskcache.Clear(root, diskcache.Pages)
			c.written = 0
			c.mu.Unlock()
		}
		used := diskcache.Usage(root, diskcache.Pages)
		a.post(func() {
			c.busy, c.used = false, used
			if clear {
				a.refreshStorageIfShown()
			}
			if err != nil {
				m := a.messages()
				a.fail(m.SettingsPageCacheClearFailed(errorDetail(m, err)))
			}
		})
	}()
}

func (a *app) pageCacheRow() {
	c := ui.Current()
	if a.imageRoot() == "" {
		return
	}
	if a.settingsFresh {
		a.measurePageCache(false)
	}
	m := locales.In(c.Locale())
	p := &a.pageCache
	hint := live(func() string { return m.SettingsPageCacheHint(sizeText(m, p.used), sizeText(m, a.imageLimit(false))) })
	settingRowLive(m.SettingsPageCache(), hint, func() {
		settingsQuietButton(m.SettingsUpscaleClearCache()).Label(m.SettingsPageCacheClear()).
			Disabled(live(func() bool { return p.busy || p.used == 0 })).
			OnClick(act(func() { a.measurePageCache(true) }))
	})
}
