package app

import (
	"cmp"
	"context"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/egoist/mygo/ui"
)

const (
	bmThumbMaxEntries    = 64
	bmThumbBudgetBytes   = 16 << 20
	bmThumbMaxConcurrent = 3
	bmThumbBaseW         = 220
)

type bmThumbEntry struct {
	bmp     *ui.Bitmap
	bytes   int
	seenSeq uint64
	loading bool
	failed  bool
	seq     uint64
	cancel  context.CancelFunc
}

type bmThumbJob struct {
	key       bookmarkmedia.Key
	workID    int64
	sourceID  string
	chPages   int
	chName    string
	chMissing bool
	seq       uint64
}

type bmThumbCache struct {
	entries    map[bookmarkmedia.Key]*bmThumbEntry
	totalBytes int
	seq        uint64
	seenSeq    uint64
	rev        uint64
	inFlight   int
	queue      []bmThumbJob
	chPages    map[int][]string
}

func (c *bmThumbCache) touchSeen(e *bmThumbEntry) {
	c.seenSeq++
	e.seenSeq = c.seenSeq
}

func workIDForDetail(d *detail) int64 {
	if d == nil {
		return 0
	}
	if d.work != nil && d.work.work.ID > 0 {
		return d.work.work.ID
	}
	if d.m != nil && d.m.work != nil && d.m.work.ID > 0 {
		return d.m.work.ID
	}
	return 0
}

func (a *app) ensureBookmarkThumbs() *bmThumbCache {
	if a.bmThumbs == nil {
		a.bmThumbs = &bmThumbCache{
			entries: map[bookmarkmedia.Key]*bmThumbEntry{},
			chPages: map[int][]string{},
		}
	}
	return a.bmThumbs
}

func (a *app) bookmarkThumbRev() uint64 {
	if a.bmThumbs == nil {
		return 0
	}
	return a.bmThumbs.rev
}

func (a *app) resetBookmarkThumbs() {
	c := a.bmThumbs
	if c == nil {
		return
	}
	for _, e := range c.entries {
		if e.cancel != nil {
			e.cancel()
			e.cancel = nil
		}
	}
	c.entries = nil
	c.queue = nil
	c.chPages = nil
	a.bmThumbs = nil
}

func (a *app) evictBookmarkThumbs(keys ...bookmarkmedia.Key) {
	c := a.bmThumbs
	if c == nil || len(keys) == 0 {
		return
	}
	drop := make(map[bookmarkmedia.Key]struct{}, len(keys))
	changed := false
	for _, k := range keys {
		drop[k] = struct{}{}
		if e := c.entries[k]; e != nil {
			if e.cancel != nil {
				e.cancel()
				e.cancel = nil
			}
			c.totalBytes -= e.bytes
			if c.totalBytes < 0 {
				c.totalBytes = 0
			}
			delete(c.entries, k)
			changed = true
		}
	}
	c.queue = slices.DeleteFunc(c.queue, func(j bmThumbJob) bool {
		_, rm := drop[j.key]
		return rm
	})
	if changed {
		c.rev++
	}
}

func (a *app) clearFailedBookmarkThumbsForManga(mangaID int) {
	c := a.bmThumbs
	if c == nil || mangaID <= 0 {
		return
	}
	changed := false
	for k, e := range c.entries {
		if k.MangaID == mangaID && e.failed {
			delete(c.entries, k)
			changed = true
		}
	}
	if changed {
		c.rev++
	}
}

func (a *app) bmThumbMaxW() int {
	s := a.scale
	if s == 0 {
		s = 1.5
	}
	s = min(max(s, 1), 2.5)
	return int(bmThumbBaseW*s + 0.5)
}

func (a *app) readerPageData(chID, page int) []byte {
	r := a.reader
	if r == nil || chID <= 0 || page < 0 {
		return nil
	}
	for i := range r.pages {
		p := r.pages[i]
		if p.step < 0 || p.step >= len(r.path) {
			continue
		}
		if p.num == page && r.path[p.step].id == chID && len(p.data) > 0 {
			return slices.Clone(p.data)
		}
	}
	return nil
}

// ensureBookmarkOriginalSaved persists the bookmarked page to the account-scoped
// bookmarkmedia store, reusing reader memory, offline copy, or page disk cache
// before hitting the network.
func (a *app) ensureBookmarkOriginalSaved(d *detail, chID, page int) {
	if d == nil || d.m == nil || d.m.id <= 0 || chID <= 0 || page < 0 {
		return
	}
	key := bookmarkmedia.Key{MangaID: d.m.id, ChapterID: chID, Page: page}
	st, storeErr := a.bookmarkMediaStore()
	if st == nil || storeErr != nil {
		return
	}
	waitDel := a.pendingBookmarkDelete(key)
	if waitDel == nil {
		if _, listed := st.Lookup(key); listed {
			if c := a.bmThumbs; c != nil {
				if e := c.entries[key]; e != nil && e.bmp != nil && !e.failed {
					return
				}
			}
		}
	}
	var chName string
	var chPages int
	var chMissing bool
	if idx := d.indexOf(chID); idx >= 0 {
		ch := d.chapters[idx]
		chName, chPages, chMissing = ch.name, ch.pages, ch.missing
	}
	meta := bookmarkmedia.Meta{
		WorkID:   workIDForDetail(d),
		SourceID: cmp.Or(d.sourceID, d.m.source),
	}
	raw := a.readerPageData(chID, page)
	off := a.offStore()
	disk := a.pageDisk()
	pc := &a.pageCache
	conn := a.conn
	ctx := a.sessionCtx
	if ctx == nil {
		return
	}
	gen := a.gen
	maxW := a.bmThumbMaxW()
	c := a.ensureBookmarkThumbs()
	c.seq++
	seq := c.seq
	reqCtx, cancel := context.WithCancel(ctx)
	existing := c.entries[key]
	var cachedPages []string
	if len(c.chPages[chID]) > 0 {
		cachedPages = slices.Clone(c.chPages[chID])
	}
	if existing == nil {
		e := &bmThumbEntry{loading: true, seq: seq, cancel: cancel}
		c.touchSeen(e)
		c.entries[key] = e
	} else {
		if existing.cancel != nil {
			existing.cancel()
		}
		existing.loading = true
		existing.failed = false
		c.touchSeen(existing)
		existing.seq = seq
		existing.cancel = cancel
	}

	a.bmMediaWork.Add(1)
	a.later(func() func() {
		defer a.bmMediaWork.Done()
		defer cancel()
		if waitDel != nil {
			select {
			case <-waitDel:
			case <-reqCtx.Done():
			}
		}
		var fetchedPages []string
		var data []byte
		alreadySaved := false
		if reqCtx.Err() == nil {
			if b, _, err := st.OpenImage(key); err == nil && len(b) > 0 {
				data = b
				alreadySaved = true
			}
		}
		if !alreadySaved {
			data = raw
			if len(data) == 0 && off != nil {
				if b, err := off.Page(chID, page); err == nil && len(b) > 0 {
					data = b
				}
			}
			if len(data) == 0 && disk != nil && chPages > 0 {
				if b, ok := pc.get(disk, pageCacheKey(key.MangaID, chID, page), pageCacheVersion(chPages, chName)); ok && len(b) > 0 {
					data = b
				}
			}
			if len(data) == 0 && !chMissing && conn != nil && reqCtx.Err() == nil {
				pages := cachedPages
				if len(pages) == 0 {
					if p, err := conn.ChapterPages(reqCtx, chID); err == nil && len(p) > 0 {
						pages = p
						fetchedPages = p
					}
				}
				if page >= 0 && page < len(pages) && pages[page] != "" && reqCtx.Err() == nil {
					if b, err := conn.Fetch(reqCtx, pages[page]); err == nil && len(b) > 0 {
						data = b
						meta.Ext = pageExtFromPath(pages[page])
					}
				}
			}
		}
		var bmp *ui.Bitmap
		var bmpBytes int
		if len(data) > 0 && reqCtx.Err() == nil {
			if !alreadySaved {
				_, _, _ = st.SaveContext(reqCtx, key, meta, data)
			}
			if cover, err := makeCover(data, maxW); err == nil {
				bmp, bmpBytes = cover.bmp, cover.size
			}
		}
		return func() {
			if gen != a.gen || a.bmThumbs != c {
				return
			}
			if len(fetchedPages) > 0 {
				c.chPages[chID] = fetchedPages
			}
			cur := c.entries[key]
			if cur == nil || cur.seq != seq {
				return
			}
			cur.loading = false
			cur.cancel = nil
			if bmp != nil {
				c.totalBytes -= cur.bytes
				cur.bmp = bmp
				cur.bytes = bmpBytes
				cur.failed = false
				c.totalBytes += bmpBytes
				a.trimBookmarkThumbs()
			} else {
				cur.failed = true
			}
			c.rev++
			touch()
		}
	})
}

func (a *app) deleteBookmarkMediaForPages(mangaID, chID int, pages ...int) {
	if mangaID <= 0 || chID <= 0 || len(pages) == 0 {
		return
	}
	keys := make([]bookmarkmedia.Key, 0, len(pages))
	for _, p := range pages {
		k := bookmarkmedia.Key{MangaID: mangaID, ChapterID: chID, Page: p}
		if k.Valid() {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return
	}
	a.evictBookmarkThumbs(keys...)
	st, _ := a.bookmarkMediaStore()
	if st != nil {
		a.cancelBookmarkOriginalSaves(keys...)
		g := a.bookmarkGallery
		mediaCtx := g.mediaCtx
		if g.pendingDeletes == nil {
			g.pendingDeletes = map[bookmarkmedia.Key]chan struct{}{}
		}
		var prevDels []<-chan struct{}
		seenPrev := map[chan struct{}]struct{}{}
		done := make(chan struct{})
		for _, k := range keys {
			if prev := g.pendingDeletes[k]; prev != nil {
				if _, dup := seenPrev[prev]; !dup {
					seenPrev[prev] = struct{}{}
					prevDels = append(prevDels, prev)
				}
			}
			g.pendingDeletes[k] = done
		}
		gen := a.gen
		a.bmMediaWork.Add(1)
		a.later(func() func() {
			defer a.bmMediaWork.Done()
			defer close(done)
			for _, prev := range prevDels {
				select {
				case <-prev:
				case <-mediaCtx.Done():
					return nil
				}
			}
			if mediaCtx.Err() != nil {
				return nil
			}
			_, _ = st.DeleteContext(mediaCtx, keys...)
			return func() {
				if gen != a.gen {
					return
				}
				if a.bookmarkGallery == g && g.pendingDeletes != nil {
					for _, k := range keys {
						if g.pendingDeletes[k] == done {
							delete(g.pendingDeletes, k)
						}
					}
				}
				touch()
			}
		})
	}
	touch()
}

// bookmarkThumb returns a cached thumbnail bitmap (if ready) and whether it is loading.
// Missing entries are queued for background load from bookmarkmedia, reader memory,
// offline copy, page disk cache, or the active server (backfilling bookmarkmedia).
func (a *app) bookmarkThumb(bm detailPageMark) (*ui.Bitmap, bool) {
	if bm.manga == nil || bm.manga.m == nil || bm.manga.m.id <= 0 || bm.chID <= 0 || bm.page < 0 {
		return nil, false
	}
	key := bookmarkmedia.Key{MangaID: bm.manga.m.id, ChapterID: bm.chID, Page: bm.page}
	c := a.ensureBookmarkThumbs()
	if e := c.entries[key]; e != nil {
		c.touchSeen(e)
		return e.bmp, e.loading
	}
	if a.sessionCtx == nil {
		return nil, false
	}
	c.seq++
	seq := c.seq
	e := &bmThumbEntry{loading: true, seq: seq}
	c.touchSeen(e)
	c.entries[key] = e
	c.queue = append(c.queue, bmThumbJob{
		key:       key,
		workID:    workIDForDetail(bm.manga),
		sourceID:  cmp.Or(bm.manga.sourceID, bm.manga.m.source),
		chPages:   bm.chPages,
		chName:    bm.chName,
		chMissing: bm.chMissing,
		seq:       seq,
	})
	a.pumpBookmarkThumbs()
	return nil, true
}

func (a *app) pumpBookmarkThumbs() {
	c := a.bmThumbs
	if c == nil || a.sessionCtx == nil {
		return
	}
	for c.inFlight < bmThumbMaxConcurrent && len(c.queue) > 0 {
		job := c.queue[0]
		c.queue[0] = bmThumbJob{}
		c.queue = c.queue[1:]
		e := c.entries[job.key]
		if e == nil || e.seq != job.seq {
			continue
		}
		c.inFlight++
		reqCtx, cancel := context.WithCancel(a.sessionCtx)
		e.cancel = cancel

		var cachedPages []string
		if len(c.chPages[job.key.ChapterID]) > 0 {
			cachedPages = slices.Clone(c.chPages[job.key.ChapterID])
		}
		st, storeErr := a.bookmarkMediaStore()
		waitDel := a.pendingBookmarkDelete(job.key)
		off := a.offStore()
		disk := a.pageDisk()
		pc := &a.pageCache
		raw := a.readerPageData(job.key.ChapterID, job.key.Page)
		conn := a.conn
		maxW := a.bmThumbMaxW()
		gen := a.gen

		a.bmMediaWork.Add(1)
		a.later(func() func() {
			defer a.bmMediaWork.Done()
			defer cancel()
			if waitDel != nil {
				select {
				case <-waitDel:
				case <-reqCtx.Done():
				}
			}
			var fetchedPages []string
			var data []byte
			if st != nil && reqCtx.Err() == nil {
				if b, _, err := st.OpenImage(job.key); err == nil && len(b) > 0 {
					data = b
				}
			}
			save := func(b []byte, ext string) {
				if st == nil || storeErr != nil || len(b) == 0 {
					return
				}
				_, _, _ = st.SaveContext(reqCtx, job.key, bookmarkmedia.Meta{
					WorkID:   job.workID,
					SourceID: job.sourceID,
					Ext:      ext,
				}, b)
			}
			if len(data) == 0 && len(raw) > 0 {
				data = raw
				save(data, "")
			}
			if len(data) == 0 && off != nil {
				if b, err := off.Page(job.key.ChapterID, job.key.Page); err == nil && len(b) > 0 {
					data = b
					save(data, "")
				}
			}
			if len(data) == 0 && disk != nil && job.chPages > 0 {
				if b, ok := pc.get(disk, pageCacheKey(job.key.MangaID, job.key.ChapterID, job.key.Page), pageCacheVersion(job.chPages, job.chName)); ok && len(b) > 0 {
					data = b
					save(data, "")
				}
			}
			if len(data) == 0 && !job.chMissing && conn != nil && reqCtx.Err() == nil {
				pages := cachedPages
				if len(pages) == 0 {
					if p, err := conn.ChapterPages(reqCtx, job.key.ChapterID); err == nil && len(p) > 0 {
						pages = p
						fetchedPages = p
					}
				}
				if job.key.Page >= 0 && job.key.Page < len(pages) && pages[job.key.Page] != "" && reqCtx.Err() == nil {
					if b, err := conn.Fetch(reqCtx, pages[job.key.Page]); err == nil && len(b) > 0 {
						data = b
						save(data, pageExtFromPath(pages[job.key.Page]))
					}
				}
			}
			var bmp *ui.Bitmap
			var bmpBytes int
			if len(data) > 0 && reqCtx.Err() == nil {
				if cover, err := makeCover(data, maxW); err == nil {
					bmp, bmpBytes = cover.bmp, cover.size
				}
			}
			return func() {
				if gen != a.gen || a.bmThumbs != c {
					return
				}
				if c.inFlight > 0 {
					c.inFlight--
				}
				if len(fetchedPages) > 0 {
					c.chPages[job.key.ChapterID] = fetchedPages
				}
				if cur := c.entries[job.key]; cur != nil && cur.seq == job.seq {
					cur.loading = false
					cur.cancel = nil
					if bmp != nil {
						c.totalBytes -= cur.bytes
						cur.bmp = bmp
						cur.bytes = bmpBytes
						cur.failed = false
						c.totalBytes += bmpBytes
						a.trimBookmarkThumbs()
					} else {
						cur.failed = true
					}
					c.rev++
					touch()
				}
				a.pumpBookmarkThumbs()
			}
		})
	}
}

func (a *app) trimBookmarkThumbs() {
	c := a.bmThumbs
	if c == nil {
		return
	}
	if len(c.entries) <= bmThumbMaxEntries && c.totalBytes <= bmThumbBudgetBytes {
		return
	}
	type victim struct {
		key     bookmarkmedia.Key
		failed  bool
		seenSeq uint64
		sz      int
	}
	var candidates []victim
	for k, e := range c.entries {
		if e.loading {
			continue
		}
		candidates = append(candidates, victim{key: k, failed: e.bmp == nil, seenSeq: e.seenSeq, sz: e.bytes})
	}
	slices.SortFunc(candidates, func(x, y victim) int {
		if x.failed != y.failed {
			if x.failed {
				return -1
			}
			return 1
		}
		return cmp.Compare(x.seenSeq, y.seenSeq)
	})
	for _, v := range candidates {
		if len(c.entries) <= bmThumbMaxEntries && c.totalBytes <= bmThumbBudgetBytes {
			break
		}
		c.totalBytes -= v.sz
		if c.totalBytes < 0 {
			c.totalBytes = 0
		}
		delete(c.entries, v.key)
	}
}
