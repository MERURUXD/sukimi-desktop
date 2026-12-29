package app

import (
	"cmp"
	"context"
	"slices"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/egoist/mygo/ui"
)

const (
	bmThumbMaxEntries    = 64
	bmThumbMaxFailed     = 512
	bmThumbBudgetBytes   = 16 << 20
	bmThumbMaxConcurrent = 3
	bmThumbBaseW         = 220
)

type bmThumbEntry struct {
	bmp     *ui.Bitmap
	bytes   int
	px      int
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
	maxW      int
	seq       uint64
	wide      bool // Shown twice as wide as other pages.
	onlyShown bool // Skipped if no view shows the page any more once its turn comes.
}

type chPagesFlight struct {
	done   chan struct{}
	cancel context.CancelFunc
	pages  []string
	err    error
}

type bmThumbCache struct {
	entries        map[bookmarkmedia.Key]*bmThumbEntry
	failed         map[bookmarkmedia.Key]uint64
	shown          map[bookmarkmedia.Key]int // Views showing the page, which keep its thumbnail whatever the budget.
	totalBytes     int
	seq            uint64
	seenSeq        uint64
	rev            uint64
	inFlight       int
	queue          []bmThumbJob
	chPages        map[int][]string
	chPagesSeen    map[int]uint64
	chPagesMu      sync.Mutex
	chPagesFlights map[int]*chPagesFlight
	chPagesClosed  bool
}

func (c *bmThumbCache) touchSeen(e *bmThumbEntry) {
	c.seenSeq++
	e.seenSeq = c.seenSeq
}

func (c *bmThumbCache) touchFailed(key bookmarkmedia.Key) {
	if c.failed == nil {
		c.failed = map[bookmarkmedia.Key]uint64{}
	}
	c.seenSeq++
	c.failed[key] = c.seenSeq
}

func (c *bmThumbCache) markFailed(key bookmarkmedia.Key) {
	c.touchFailed(key)
	if len(c.failed) <= bmThumbMaxFailed {
		return
	}
	type failedVictim struct {
		key     bookmarkmedia.Key
		seenSeq uint64
	}
	victims := make([]failedVictim, 0, len(c.failed))
	for k, seq := range c.failed {
		victims = append(victims, failedVictim{key: k, seenSeq: seq})
	}
	slices.SortFunc(victims, func(x, y failedVictim) int {
		if d := cmp.Compare(x.seenSeq, y.seenSeq); d != 0 {
			return d
		}
		if d := cmp.Compare(x.key.MangaID, y.key.MangaID); d != 0 {
			return d
		}
		if d := cmp.Compare(x.key.ChapterID, y.key.ChapterID); d != 0 {
			return d
		}
		return cmp.Compare(x.key.Page, y.key.Page)
	})
	for _, v := range victims {
		if len(c.failed) <= bmThumbMaxFailed {
			break
		}
		delete(c.failed, v.key)
	}
}

func (c *bmThumbCache) touchChapterPages(chID int) {
	if c.chPagesSeen == nil {
		c.chPagesSeen = map[int]uint64{}
	}
	c.seenSeq++
	c.chPagesSeen[chID] = c.seenSeq
}

func (c *bmThumbCache) cachedChapterPages(chID int) []string {
	if len(c.chPages[chID]) == 0 {
		return nil
	}
	c.touchChapterPages(chID)
	return slices.Clone(c.chPages[chID])
}

func (c *bmThumbCache) setChapterPages(chID int, pages []string) {
	if chID <= 0 || len(pages) == 0 {
		return
	}
	if c.chPages == nil {
		c.chPages = map[int][]string{}
	}
	c.chPages[chID] = pages
	c.touchChapterPages(chID)
}

func (c *bmThumbCache) pruneChapterPages() {
	if len(c.chPages) == 0 {
		return
	}
	referenced := make(map[int]struct{}, len(c.entries)+len(c.queue))
	for k := range c.entries {
		referenced[k.ChapterID] = struct{}{}
	}
	for _, j := range c.queue {
		referenced[j.key.ChapterID] = struct{}{}
	}
	c.chPagesMu.Lock()
	for chID := range c.chPagesFlights {
		referenced[chID] = struct{}{}
	}
	c.chPagesMu.Unlock()

	for chID := range c.chPages {
		if _, ok := referenced[chID]; !ok {
			delete(c.chPages, chID)
			delete(c.chPagesSeen, chID)
		}
	}
	if len(c.chPages) <= bmThumbMaxEntries {
		return
	}
	type chVictim struct {
		id      int
		seenSeq uint64
	}
	victims := make([]chVictim, 0, len(c.chPages))
	for chID := range c.chPages {
		victims = append(victims, chVictim{id: chID, seenSeq: c.chPagesSeen[chID]})
	}
	slices.SortFunc(victims, func(x, y chVictim) int {
		if d := cmp.Compare(x.seenSeq, y.seenSeq); d != 0 {
			return d
		}
		return cmp.Compare(x.id, y.id)
	})
	for _, v := range victims {
		if len(c.chPages) <= bmThumbMaxEntries {
			break
		}
		delete(c.chPages, v.id)
		delete(c.chPagesSeen, v.id)
	}
}

func (c *bmThumbCache) fetchChapterPages(
	sessionCtx context.Context,
	reqCtx context.Context,
	conn backend.Conn,
	chID int,
	wg *sync.WaitGroup,
) ([]string, error) {
	if reqCtx.Err() != nil {
		return nil, reqCtx.Err()
	}
	if conn == nil || chID <= 0 || sessionCtx == nil {
		return nil, nil
	}
	c.chPagesMu.Lock()
	if c.chPagesClosed {
		c.chPagesMu.Unlock()
		return nil, context.Canceled
	}
	f := c.chPagesFlights[chID]
	if f == nil {
		// Derive the shared flight context from sessionCtx rather than reqCtx so
		// canceling a single bookmark does not abort sibling waiters in the same chapter.
		flightCtx, flightCancel := context.WithCancel(sessionCtx)
		f = &chPagesFlight{
			done:   make(chan struct{}),
			cancel: flightCancel,
		}
		if c.chPagesFlights == nil {
			c.chPagesFlights = map[int]*chPagesFlight{}
		}
		c.chPagesFlights[chID] = f
		if wg != nil {
			wg.Add(1)
		}
		c.chPagesMu.Unlock()
		go func() {
			defer func() {
				flightCancel()
				c.chPagesMu.Lock()
				if c.chPagesFlights[chID] == f {
					delete(c.chPagesFlights, chID)
				}
				c.chPagesMu.Unlock()
				close(f.done)
				if wg != nil {
					wg.Done()
				}
			}()
			pages, err := conn.ChapterPages(flightCtx, chID)
			if err == nil && len(pages) > 0 {
				f.pages = pages
			} else {
				f.err = err
			}
		}()
	} else {
		c.chPagesMu.Unlock()
	}
	select {
	case <-f.done:
		if reqCtx.Err() != nil {
			return nil, reqCtx.Err()
		}
		if f.err != nil || len(f.pages) == 0 {
			return nil, f.err
		}
		return slices.Clone(f.pages), nil
	case <-reqCtx.Done():
		return nil, reqCtx.Err()
	}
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
			entries:        map[bookmarkmedia.Key]*bmThumbEntry{},
			failed:         map[bookmarkmedia.Key]uint64{},
			chPages:        map[int][]string{},
			chPagesSeen:    map[int]uint64{},
			chPagesFlights: map[int]*chPagesFlight{},
		}
	}
	return a.bmThumbs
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
	c.chPagesMu.Lock()
	c.chPagesClosed = true
	for chID, f := range c.chPagesFlights {
		if f.cancel != nil {
			f.cancel()
		}
		delete(c.chPagesFlights, chID)
	}
	c.chPagesMu.Unlock()
	c.entries = nil
	c.failed = nil
	c.queue = nil
	c.chPages = nil
	c.chPagesSeen = nil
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
		if _, wasFailed := c.failed[k]; wasFailed {
			delete(c.failed, k)
			changed = true
		}
	}
	c.queue = slices.DeleteFunc(c.queue, func(j bmThumbJob) bool {
		_, rm := drop[j.key]
		return rm
	})
	c.pruneChapterPages()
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
	for k := range c.failed {
		if k.MangaID == mangaID {
			delete(c.failed, k)
			changed = true
		}
	}
	c.pruneChapterPages()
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
	waitDel := a.pendingBookmarkDelete(st.Dir(), key)
	if waitDel == nil {
		if _, listed := st.Lookup(key); listed {
			if c := a.bmThumbs; c != nil {
				if e := c.entries[key]; e != nil && e.bmp != nil {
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
	mate, mateData := a.readerMate(chID, page)
	mates, _ := a.bookmarkMateStore()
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
	delete(c.failed, key)
	existing := c.entries[key]
	cachedPages := c.cachedChapterPages(chID)
	if existing == nil {
		e := &bmThumbEntry{px: maxW, loading: true, seq: seq, cancel: cancel}
		c.touchSeen(e)
		c.entries[key] = e
	} else {
		if existing.cancel != nil {
			existing.cancel()
		}
		if existing.px > maxW {
			maxW = existing.px
		}
		existing.px = maxW
		existing.loading = true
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
					if p, err := c.fetchChapterPages(ctx, reqCtx, conn, chID, &a.bmMediaWork); err == nil && len(p) > 0 {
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
			if mates != nil && len(mateData) > 0 {
				_, _, _ = mates.SaveContext(reqCtx, bookmarkmedia.Key{MangaID: key.MangaID, ChapterID: chID, Page: mate}, bookmarkmedia.Meta{WorkID: meta.WorkID, SourceID: meta.SourceID}, mateData)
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
				c.setChapterPages(chID, fetchedPages)
			}
			cur := c.entries[key]
			if cur == nil || cur.seq != seq {
				c.pruneChapterPages()
				return
			}
			cur.loading = false
			cur.cancel = nil
			if bmp != nil {
				delete(c.failed, key)
				c.totalBytes -= cur.bytes
				cur.bmp = bmp
				cur.bytes = bmpBytes
				if maxW > cur.px {
					cur.px = maxW
				}
				c.totalBytes += bmpBytes
				if len(mateData) > 0 {
					a.dropBookmarkSpreads([]bookmarkmedia.Key{key})
					a.pairBookmark(key, true)
				}
				a.bookmarkPictureLanded(key, bmp)
			} else if cur.bmp == nil {
				c.totalBytes -= cur.bytes
				if c.totalBytes < 0 {
					c.totalBytes = 0
				}
				delete(c.entries, key)
				c.markFailed(key)
			}
			a.trimBookmarkThumbs()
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
	a.dropBookmarkSpreads(keys)
	mates, _ := a.bookmarkMateStore()
	st, _ := a.bookmarkMediaStore()
	if st != nil {
		a.cancelBookmarkOriginalSaves(keys...)
		dir := st.Dir()
		if a.bmPendingDeletes == nil {
			a.bmPendingDeletes = map[bmPendingDeleteKey]chan struct{}{}
		}
		var prevDels []<-chan struct{}
		seenPrev := map[chan struct{}]struct{}{}
		done := make(chan struct{})
		for _, k := range keys {
			pk := bmPendingDeleteKey{dir: dir, key: k}
			if prev := a.bmPendingDeletes[pk]; prev != nil {
				if _, dup := seenPrev[prev]; !dup {
					seenPrev[prev] = struct{}{}
					prevDels = append(prevDels, prev)
				}
			}
			a.bmPendingDeletes[pk] = done
		}
		gen := a.gen
		a.bmMediaWork.Add(1)
		a.later(func() func() {
			defer a.bmMediaWork.Done()
			defer close(done)
			for _, prev := range prevDels {
				<-prev
			}
			_, _ = st.Delete(keys...)
			if mates != nil {
				_, _ = mates.Delete(bookmarkMateKeys(keys)...)
			}
			return func() {
				if a.bmPendingDeletes != nil {
					for _, k := range keys {
						pk := bmPendingDeleteKey{dir: dir, key: k}
						if a.bmPendingDeletes[pk] == done {
							delete(a.bmPendingDeletes, pk)
						}
					}
				}
				if gen != a.gen {
					return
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
	if bm.manga == nil || bm.manga.m == nil {
		return nil, false
	}
	return a.bookmarkThumbOf(bmThumbJob{
		key:       bookmarkmedia.Key{MangaID: bm.manga.m.id, ChapterID: bm.chID, Page: bm.page},
		workID:    workIDForDetail(bm.manga),
		sourceID:  cmp.Or(bm.manga.sourceID, bm.manga.m.source),
		chPages:   bm.chPages,
		chName:    bm.chName,
		chMissing: bm.chMissing,
	})
}

// bookmarkThumbOf is bookmarkThumb for a page described by job; it fills in the width and sequence itself.
func (a *app) bookmarkThumbOf(job bmThumbJob) (*ui.Bitmap, bool) {
	key := job.key
	if !key.Valid() {
		return nil, false
	}
	c := a.ensureBookmarkThumbs()
	if job.maxW = a.bmThumbMaxW(); job.wide {
		job.maxW *= 2
	}
	enqueue := func() uint64 {
		c.seq++
		job.seq = c.seq
		c.queue = append(c.queue, job)
		return c.seq
	}
	if e := c.entries[key]; e != nil {
		c.touchSeen(e)
		// Upgrade in place when the display scale grows; keep the old bitmap visible until the higher-res decode lands.
		// Never downgrade when scale shrinks, avoiding boundary-drag thrashing.
		if e.bmp != nil && !e.loading && !e.failed && e.px > 0 && job.maxW > e.px && a.sessionCtx != nil {
			e.loading = true
			e.seq = enqueue()
			a.pumpBookmarkThumbs()
		}
		return e.bmp, e.loading
	}
	if _, failed := c.failed[key]; failed {
		c.touchFailed(key)
		return nil, false
	}
	if a.sessionCtx == nil {
		return nil, false
	}
	e := &bmThumbEntry{px: job.maxW, loading: true}
	c.touchSeen(e)
	c.entries[key] = e
	e.seq = enqueue()
	a.pumpBookmarkThumbs()
	return nil, true
}

// showBookmarkThumb keeps the thumbnail of a page while the current view shows it.
func (a *app) showBookmarkThumb(key bookmarkmedia.Key) {
	c := a.ensureBookmarkThumbs()
	if c.shown == nil {
		c.shown = map[bookmarkmedia.Key]int{}
	}
	c.shown[key]++
	ui.OnCleanup(func() {
		if c.shown[key]--; c.shown[key] <= 0 {
			delete(c.shown, key)
		}
	})
}

// clearFailedBookmarkThumbs lets pages that could not be loaded try again.
func (a *app) clearFailedBookmarkThumbs() {
	if c := a.bmThumbs; c != nil && len(c.failed) > 0 {
		clear(c.failed)
		c.rev++
	}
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
		if job.onlyShown && c.shown[job.key] == 0 {
			if e.loading = false; e.bmp == nil {
				delete(c.entries, job.key)
			}
			continue
		}
		c.inFlight++
		sessionCtx := a.sessionCtx
		reqCtx, cancel := context.WithCancel(sessionCtx)
		e.cancel = cancel

		cachedPages := c.cachedChapterPages(job.key.ChapterID)
		st, storeErr := a.bookmarkMediaStore()
		var waitDel <-chan struct{}
		if st != nil {
			waitDel = a.pendingBookmarkDelete(st.Dir(), job.key)
		}
		off := a.offStore()
		disk := a.pageDisk()
		pc := &a.pageCache
		raw := a.readerPageData(job.key.ChapterID, job.key.Page)
		conn := a.conn
		maxW := job.maxW
		if maxW <= 0 {
			maxW = a.bmThumbMaxW()
		}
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
					if p, err := c.fetchChapterPages(sessionCtx, reqCtx, conn, job.key.ChapterID, &a.bmMediaWork); err == nil && len(p) > 0 {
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
			canceled := reqCtx.Err() != nil
			return func() {
				if gen != a.gen || a.bmThumbs != c {
					return
				}
				if c.inFlight > 0 {
					c.inFlight--
				}
				if len(fetchedPages) > 0 {
					c.setChapterPages(job.key.ChapterID, fetchedPages)
				}
				if cur := c.entries[job.key]; cur != nil && cur.seq == job.seq {
					cur.loading = false
					cur.cancel = nil
					if bmp != nil {
						delete(c.failed, job.key)
						c.totalBytes -= cur.bytes
						cur.bmp = bmp
						cur.bytes = bmpBytes
						if maxW > cur.px {
							cur.px = maxW
						}
						c.totalBytes += bmpBytes
						a.bookmarkPictureLanded(job.key, bmp)
					} else if cur.bmp == nil {
						c.totalBytes -= cur.bytes
						if c.totalBytes < 0 {
							c.totalBytes = 0
						}
						delete(c.entries, job.key)
						c.markFailed(job.key)
					} else if !canceled && maxW > cur.px {
						cur.px = maxW
					}
					a.trimBookmarkThumbs()
					c.rev++
					touch()
				} else {
					c.pruneChapterPages()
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
	if len(c.entries) > bmThumbMaxEntries || c.totalBytes > bmThumbBudgetBytes {
		type victim struct {
			key     bookmarkmedia.Key
			failed  bool
			seenSeq uint64
			sz      int
		}
		var candidates []victim
		for k, e := range c.entries {
			if e.loading || c.shown[k] > 0 {
				continue
			}
			candidates = append(candidates, victim{key: k, failed: e.failed || e.bmp == nil, seenSeq: e.seenSeq, sz: e.bytes})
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
	c.pruneChapterPages()
}
