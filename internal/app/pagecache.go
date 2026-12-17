package app

import (
	"context"
	"fmt"
	"log"
	"sync/atomic"

	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 读过的页图原样存在本机（cacheRoot 下，按服务端分目录），回翻、重开同一话、下次启动都不再下载。
// 离线副本的页本来就在本机，不另存；演示模式没有 cacheRoot，不落盘。

// pageCacheLimit 是所有服务端合计的上限：连上服务端时、以及之后每写入八分之一，在后台清一次。
// 只有测试改它。
var pageCacheLimit int64 = 1 << 30

type imageCache struct {
	limit atomic.Int64

	mu       diskcache.Guard // 读与写、删不交错：Windows 上开着的文件删不掉
	written  int64           // 上次清理后写入的字节数，由 mu 保护
	trimming atomic.Bool
}

type pageCache struct {
	epoch atomic.Uint64 // 清除、重新载入时加一，在那之前发起的下载不再写进来
	imageCache
	cover imageCache
	// 设置页显示的占用，只在界面线程读写
	used int64
	busy bool
}

func (a *app) pageDisk() *diskcache.Cache {
	a.pageCache.limit.Store(a.imageLimit(false))
	return diskcache.Open(a.imageRoot(), diskcache.Pages, a.serverInstance())
}

// 键不用页面地址：它随服务端版本、章节顺序变，变了缓存就再也读不中。
func pageCacheKey(manga, chapter, num int) string {
	return fmt.Sprintf("%d/%d/%d", manga, chapter, num)
}

// 版本号带页数和话名：图源增删了页，或服务端重建库后同一编号指到别的话，旧图作废。
// 不带上传时间：有的图源用相对时间，每次刷新都变。
func pageCacheVersion(total int, name string) string {
	return fmt.Sprintf("%d %q", total, name)
}

// pageReader 返回取第 p 页原图的函数，供后台调用：先读本机缓存，没有或 use 不了就向服务端
// （或离线副本）取，取到且 use 得了才存下。取不到时字节为 nil；取到了但 use 不了时连字节带错误返回。
func (a *app) pageReader(s step, p page) func(context.Context, func([]byte) error) ([]byte, error) {
	fetch, ch := a.pageFetcher(), s.chapter()
	var disk *diskcache.Cache
	if !p.local {
		disk = a.pageDisk()
	}
	c, root, epoch := &a.pageCache, a.imageRoot(), a.pageCache.epoch.Load()
	key, version := pageCacheKey(s.d.m.id, ch.id, p.num), pageCacheVersion(p.total, ch.name)
	return func(ctx context.Context, use func([]byte) error) ([]byte, error) {
		if data, ok := c.get(disk, key, version); ok {
			if use(data) == nil {
				return data, nil
			}
			c.drop(disk, key)
		}
		data, err := fetch(ctx, p, ch.id)
		if err != nil {
			return nil, err
		}
		if err := use(data); err != nil {
			return data, err
		}
		c.put(root, disk, key, version, data, epoch)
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

// 写不进去就当没有缓存，不打扰阅读。
func (c *pageCache) put(root string, disk *diskcache.Cache, key, version string, data []byte, epoch uint64) {
	if disk == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.epoch.Load() != epoch {
		return
	}
	if err := disk.Put(key, version, data); err != nil {
		log.Printf("图片存不到本机：%v", err)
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
	go func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		defer c.trimming.Store(false)
		if current := c.limit.Load(); current != 0 {
			limit = current
		}
		diskcache.Trim(root, kind, limit)
	}()
}

// forget 删掉一话前 n 页的缓存，重新载入本话时用。
func (c *pageCache) forget(disk *diskcache.Cache, manga, chapter, n int) {
	c.epoch.Add(1)
	for num := range n {
		c.drop(disk, pageCacheKey(manga, chapter, num))
	}
}

// measurePageCache 在后台数缓存占用，clear 为真时先清空。
func (a *app) measurePageCache(clear bool) {
	c, root := &a.pageCache, a.imageRoot()
	if c.busy || root == "" {
		return
	}
	c.busy = true
	if clear {
		c.epoch.Add(1)
	}
	// 不走 later：缓存跨服务端，数的途中换了会话结果照样作数
	go func() {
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
		softButton(m.SettingsPageCacheClear()).
			Disabled(live(func() bool { return p.busy || p.used == 0 })).
			OnClick(act(func() { a.measurePageCache(true) }))
	})
}
