package app

import (
	"errors"

	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
)

func (a *app) imageRoot() string {
	if a.cacheRoot != "" && a.cfg != nil && a.cfg.ImageDir != "" {
		return a.cfg.ImageDir
	}
	return a.cacheRoot
}

func (a *app) imageLimit(covers bool) int64 {
	var mb int
	if a.cfg != nil {
		mb = a.cfg.PageLimitMB
		if covers {
			mb = a.cfg.CoverLimitMB
		}
	}
	if mb > 0 && mb <= 1<<30 {
		return int64(mb) << 20
	}
	if covers {
		return coverDiskLimit
	}
	return pageCacheLimit
}

func (a *app) setImageLimit(covers bool, mb int) error {
	if mb < 0 || mb > 1<<30 {
		return errors.New("invalid image cache limit")
	}
	cfg := *a.cfg
	c, kind := &a.pageCache.imageCache, diskcache.Pages
	if covers {
		cfg.CoverLimitMB = mb
		c, kind = &a.pageCache.cover, diskcache.Covers
	} else {
		cfg.PageLimitMB = mb
	}
	if err := cfg.save(); err != nil {
		return err
	}
	if covers {
		a.cfg.CoverLimitMB = mb
	} else {
		a.cfg.PageLimitMB = mb
	}
	limit, root := a.imageLimit(covers), a.imageRoot()
	c.limit.Store(limit)
	if root != "" {
		c.startWork()
		go func() {
			defer c.finishWork()
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.limit.Load() == limit {
				diskcache.Trim(root, kind, limit)
				c.written = 0
			}
		}()
	}
	return nil
}

func (a *app) clearCovers(done func(error)) {
	c, root := &a.pageCache.cover, a.imageRoot()
	c.mu.Epoch.Add(1)
	c.startWork()
	go func() {
		defer c.finishWork()
		c.mu.Lock()
		err := diskcache.Clear(root, diskcache.Covers)
		c.written = 0
		c.mu.Unlock()
		if done != nil {
			a.post(func() { done(err) })
		}
	}()
}
