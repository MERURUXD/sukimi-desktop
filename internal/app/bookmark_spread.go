package app

import (
	"cmp"
	"context"
	"image"
	"path/filepath"
	"slices"
	"sync"
	"weak"

	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/seam"
	"github.com/egoist/mygo/ui"
)

// A bookmark on one half of a split spread shows the whole spread while the reader joins such pages. The halves are
// matched as the reader matches them, see stitchedAt.

const (
	bookmarkSpreadMaxThumbs   = 24
	bookmarkSpreadMaxChecked  = 128
	bookmarkSpreadBudgetBytes = 16 << 20
	bookmarkSpreadWorkers     = 2 // Each decodes up to four full pages.
	bookmarkSpreadDir         = "bookmark-spreads"
)

// bookmarkSpread is what is known about the spread a bookmarked page belongs to.
type bookmarkSpread struct {
	it      BookmarkGalleryItem
	rtl     bool
	asking  bool       // The enlarged picture waits for the comparison under way.
	checked bool       // The pages at hand were compared once.
	bmp     *ui.Bitmap // The joined thumbnail; nil if the page stands alone, as far as known.
	bytes   int
	px      int // Target pixel width decoded or attempted for bmp.
	seenSeq uint64
	left    bool // The bookmarked page is the left half.
	seq     uint64
	cancel  context.CancelFunc
}

func (g *bookmarkGallery) touchSpread(sp *bookmarkSpread) {
	if g == nil || sp == nil {
		return
	}
	g.spreadSeenSeq++
	sp.seenSeq = g.spreadSeenSeq
}

func (g *bookmarkGallery) setSpreadBitmap(sp *bookmarkSpread, bmp *ui.Bitmap, bytes int) {
	if g == nil || sp == nil {
		return
	}
	g.spreadBytes -= sp.bytes
	sp.bmp = bmp
	if bmp == nil {
		sp.bytes = 0
	} else {
		sp.bytes = max(0, bytes)
	}
	g.spreadBytes += sp.bytes
	if g.spreadBytes < 0 {
		g.spreadBytes = 0
	}
}

func (g *bookmarkGallery) deleteSpread(key bookmarkmedia.Key) {
	if g == nil {
		return
	}
	if sp := g.spreads[key]; sp != nil {
		if sp.cancel != nil {
			sp.cancel()
			sp.cancel = nil
		}
		sp.asking = false
		sp.seq++
		g.spreadBytes -= sp.bytes
		if g.spreadBytes < 0 {
			g.spreadBytes = 0
		}
		sp.bmp, sp.bytes, sp.px = nil, 0, 0
	}
	delete(g.spreads, key)
}

// bookmarkJoins reports whether the reader joins split spreads of a work, and in which direction it reads.
func (a *app) bookmarkJoins(mangaID int, workID int64) (rtl, on bool) {
	if a.cfg == nil {
		return false, false
	}
	c := a.cfg
	if acct := a.prefAccount(false); acct != nil {
		if rec := acct.Record(acct.Key(mangaID, workID), false); rec != nil {
			c = withPrefs(c, rec.Set)
		}
	}
	mode := c.reading()
	return mode == "rtl", c.ReaderStitch && mode != "strip"
}

func bookmarkMateRoot(root string) string { return filepath.Join(root, bookmarkSpreadDir) }

// bookmarkMateStore keeps the other halves apart from the bookmarked originals, which only hold pages someone chose.
func (a *app) bookmarkMateStore() (*bookmarkmedia.Store, error) {
	g := a.ensureBookmarkGallery()
	root := a.bookmarkMediaRoot()
	owner := a.offlineOwner().Key()
	mateRoot := ""
	if root != "" {
		mateRoot = bookmarkMateRoot(root)
	}
	dir := bookmarkmedia.Dir(mateRoot, owner)
	if dir == "" {
		if g.media != nil || g.mates != nil || g.mediaOwner != "" || g.mediaRoot != "" {
			retireBookmarkMedia(g)
		}
		return nil, bookmarkmedia.ErrNoLocation
	}
	if g.mediaOwner == owner && g.mediaRoot == root {
		if g.mates != nil {
			err := g.mates.ManifestError()
			if isRecoverableManifestErr(err) {
				a.maybeAutoRebuildBookmarkMedia(g.mates)
			}
			return g.mates, err
		}
	} else {
		retireBookmarkMedia(g)
	}
	var st *bookmarkmedia.Store
	if wp, ok := a.bmMediaStores[dir]; ok {
		st = wp.Value()
		if st == nil {
			delete(a.bmMediaStores, dir)
		}
	}
	if st == nil {
		var err error
		st, err = bookmarkmedia.Open(mateRoot, owner)
		if st == nil {
			g.mates, g.mediaOwner, g.mediaRoot = nil, owner, root
			return nil, err
		}
		a.pruneBookmarkMediaStores()
		if a.bmMediaStores == nil {
			a.bmMediaStores = map[string]weak.Pointer[bookmarkmedia.Store]{}
		}
		a.bmMediaStores[dir] = weak.Make(st)
	}
	g.mates, g.mediaOwner, g.mediaRoot = st, owner, root
	err := st.ManifestError()
	if isRecoverableManifestErr(err) {
		a.maybeAutoRebuildBookmarkMedia(st)
	}
	return st, err
}

func bookmarkNeighbor(k bookmarkmedia.Key, by int) bookmarkmedia.Key {
	k.Page += by
	return k
}

// spreadHalf is a page as far as matching needs it.
type spreadHalf struct {
	data  []byte
	img   image.Image
	edges *seam.Edges
}

type joinedSpread struct {
	img      image.Image
	left     bool // The page asked for is the left half.
	mate     int
	mateData []byte
}

// joinBookmarkSpread finds the page that forms a spread with page and joins the two. read returns nil for a page that is
// not at hand.
func joinBookmarkSpread(page int, rtl bool, read func(int) []byte) (joinedSpread, bool) {
	halves := map[int]*spreadHalf{}
	load := func(n int) *spreadHalf {
		if h, ok := halves[n]; ok {
			return h
		}
		halves[n] = nil
		if n < 0 {
			return nil
		}
		data := read(n)
		if len(data) == 0 {
			return nil
		}
		img, _, err := decodeOrientedImage(data)
		if err != nil {
			return nil
		}
		halves[n] = &spreadHalf{data, img, seam.Extract(img)}
		return halves[n]
	}
	// at compares pages n and n+1.
	at := func(n int) seam.Result {
		x, y := load(n), load(n+1)
		if x == nil || y == nil {
			return seam.Result{}
		}
		return seam.Compare(x.edges, y.edges, rtl)
	}
	if load(page-1) == nil && load(page+1) == nil {
		return joinedSpread{}, false
	}
	first := page
	if before, after := at(page-1), at(page); before.Match && !(after.Match && after.Score >= before.Score) {
		if outer := at(page - 2); outer.Match && outer.Score > before.Score {
			return joinedSpread{}, false
		}
		first = page - 1
	} else if !after.Match {
		return joinedSpread{}, false
	} else if outer := at(page + 1); outer.Match && outer.Score >= after.Score {
		return joinedSpread{}, false
	}
	mate := 2*first + 1 - page
	return joinedSpread{
		img:  seam.Join(load(first).img, load(first+1).img, rtl),
		left: (first == page) != rtl, mate: mate, mateData: load(mate).data,
	}, true
}

// bookmarkSpreadOf returns what is known about the spread of a shown page, or nil where pages are not joined. The first
// time it compares the pages kept on this device.
func (a *app) bookmarkSpreadOf(it BookmarkGalleryItem) *bookmarkSpread {
	g := a.bookmarkGallery
	rtl, on := a.bookmarkJoins(it.MangaID, it.WorkID)
	if g == nil || !on {
		return nil
	}
	sp := g.spreads[it.Key]
	wantW := 2 * a.bmThumbMaxW()
	if sp == nil || sp.rtl != rtl || (sp.bmp != nil && sp.cancel == nil && sp.px > 0 && wantW > sp.px) {
		a.findBookmarkSpread(it, rtl, false, nil)
		sp = g.spreads[it.Key]
	}
	if sp != nil {
		g.touchSpread(sp)
	}
	return sp
}

// findBookmarkSpread looks for the other half of a page whose original is stored. With fetch it also asks the server for
// the pages beside it. done, if any, gets the full picture, or nil if the page stands alone.
func (a *app) findBookmarkSpread(it BookmarkGalleryItem, rtl, fetch bool, done func(*ui.Bitmap)) {
	g, key := a.bookmarkGallery, it.Key
	st, _ := a.bookmarkMediaStore()
	if g == nil || st == nil || a.sessionCtx == nil {
		return
	}
	if g.spreads == nil {
		g.spreads = map[bookmarkmedia.Key]*bookmarkSpread{}
		g.spreadSlots = make(chan struct{}, bookmarkSpreadWorkers)
	}
	sp := g.spreads[key]
	if sp == nil || sp.rtl != rtl {
		if sp != nil {
			g.deleteSpread(key)
		}
		sp = &bookmarkSpread{it: it, rtl: rtl}
		g.spreads[key] = sp
	}
	g.touchSpread(sp)
	if sp.cancel != nil {
		sp.cancel()
	}
	sp.seq++
	seq := sp.seq
	ctx, cancel := context.WithCancel(a.sessionCtx)
	sp.cancel = cancel

	src := a.bookmarkPages()
	cached := src.thumbs.cachedChapterPages(key.ChapterID)
	fetch = fetch && src.conn != nil && !it.ChapterMissing
	sp.asking = done != nil
	maxW, slots, full := 2*a.bmThumbMaxW(), g.spreadSlots, done != nil

	a.bmMediaWork.Add(1)
	a.later(func() func() {
		defer a.bmMediaWork.Done()
		defer cancel()
		local := func(n int) []byte { return src.local(bookmarkNeighbor(key, n-key.Page), n != key.Page) }
		read := func(n int) []byte {
			if ctx.Err() != nil {
				return nil
			}
			return local(n)
		}
		if fetch {
			remote := func(n int) []byte {
				if ctx.Err() != nil {
					return nil
				}
				if b := local(n); len(b) > 0 || n == key.Page {
					return b
				}
				return src.remote(ctx, bookmarkNeighbor(key, n-key.Page), it.ChapterName, cached)
			}
			// The pages on both sides are always needed, so ask for them at once.
			var beside [2][]byte
			var wg sync.WaitGroup
			for i := range beside {
				wg.Go(func() { beside[i] = remote(key.Page - 1 + 2*i) })
			}
			wg.Wait()
			read = func(n int) []byte {
				if ctx.Err() != nil {
					return nil
				}
				switch n {
				case key.Page - 1:
					return beside[0]
				case key.Page + 1:
					return beside[1]
				}
				return remote(n)
			}
		}
		var found joinedSpread
		var thumb, whole *ui.Bitmap
		var thumbBytes int
		if ctx.Err() == nil {
			select {
			case slots <- struct{}{}:
				var ok bool
				if ctx.Err() == nil {
					if found, ok = joinBookmarkSpread(key.Page, rtl, read); ok && ctx.Err() == nil {
						scaled := scaledThumb(found.img, maxW)
						b := scaled.Bounds()
						thumbBytes = 4 * b.Dx() * b.Dy()
						thumb = ui.NewBitmap(scaled)
						if full {
							whole = ui.NewBitmap(found.img)
						}
						if src.mates != nil && ctx.Err() == nil {
							_, _, _ = src.mates.SaveContext(ctx, bookmarkNeighbor(key, found.mate-key.Page), bookmarkmedia.Meta{WorkID: it.WorkID, SourceID: it.SourceID}, found.mateData)
						}
					}
				}
				<-slots
			case <-ctx.Done():
			}
		}
		if ctx.Err() != nil {
			return nil
		}
		canceled := ctx.Err() != nil
		return func() {
			if g != a.bookmarkGallery || g.spreads[key] != sp || sp.seq != seq {
				return
			}
			sp.cancel, sp.asking, sp.checked = nil, false, true
			g.touchSpread(sp)
			if thumb != nil {
				g.setSpreadBitmap(sp, thumb, thumbBytes)
				if maxW > sp.px {
					sp.px = maxW
				}
				sp.left = found.left
				a.pairBookmark(key, true)
			} else if sp.bmp == nil {
				g.setSpreadBitmap(sp, nil, 0)
				a.pairBookmark(key, false)
			} else if !canceled && maxW > sp.px {
				sp.px = maxW
			}
			a.trimBookmarkSpreads()
			if done != nil {
				done(whole)
			}
			a.releaseBookmarkSpreadsIfClosed()
			touch()
		}
	})
}

// recheckBookmarkSpreads compares the bookmarked pages beside key again, now that its original is stored. Those found
// alone, or still being compared, may have missed it.
func (a *app) recheckBookmarkSpreads(key bookmarkmedia.Key) {
	g := a.bookmarkGallery
	if g == nil || !a.bookmarksOpen() {
		return
	}
	for _, by := range []int{-1, 1} {
		sp := g.spreads[bookmarkNeighbor(key, by)]
		if sp == nil || sp.bmp != nil || sp.asking {
			continue
		}
		if rtl, on := a.bookmarkJoins(sp.it.MangaID, sp.it.WorkID); on && rtl == sp.rtl {
			a.findBookmarkSpread(sp.it, rtl, false, nil)
		}
	}
}

// pairBookmark notes that a page is half of a spread. The grid makes room for it on the next way in.
func (a *app) pairBookmark(key bookmarkmedia.Key, on bool) {
	g := a.bookmarkGallery
	if g == nil {
		return
	}
	if g.paired == nil {
		g.paired = map[bookmarkmedia.Key]bool{}
	}
	g.paired[key] = on
}

func (a *app) bookmarkZoomKey() (bookmarkmedia.Key, bool) {
	if a.history == nil || a.history.marks.zoom == nil {
		return bookmarkmedia.Key{}, false
	}
	return a.history.marks.zoom.it.Key, true
}

func (a *app) trimBookmarkSpreads() {
	g := a.bookmarkGallery
	if g == nil || len(g.spreads) == 0 {
		return
	}
	var shown map[bookmarkmedia.Key]int
	if a.bmThumbs != nil {
		shown = a.bmThumbs.shown
	}
	zoomKey, hasZoom := a.bookmarkZoomKey()

	type victim struct {
		key     bookmarkmedia.Key
		seenSeq uint64
	}
	var thumbs, checked int
	var thumbVictims, checkedVictims []victim
	for key, sp := range g.spreads {
		if sp == nil {
			delete(g.spreads, key)
			continue
		}
		evictable := sp.cancel == nil && shown[key] == 0 && !(hasZoom && key == zoomKey)
		if sp.bmp != nil {
			thumbs++
			if evictable {
				thumbVictims = append(thumbVictims, victim{key: key, seenSeq: sp.seenSeq})
			}
		} else if sp.checked {
			checked++
			if evictable {
				checkedVictims = append(checkedVictims, victim{key: key, seenSeq: sp.seenSeq})
			}
		}
	}

	sortVictims := func(list []victim) {
		slices.SortFunc(list, func(x, y victim) int {
			if c := cmp.Compare(x.seenSeq, y.seenSeq); c != 0 {
				return c
			}
			return cmp.Compare(bookmarkItemKey(x.key), bookmarkItemKey(y.key))
		})
	}

	if thumbs > bookmarkSpreadMaxThumbs || g.spreadBytes > bookmarkSpreadBudgetBytes {
		sortVictims(thumbVictims)
		for _, v := range thumbVictims {
			if thumbs <= bookmarkSpreadMaxThumbs && g.spreadBytes <= bookmarkSpreadBudgetBytes {
				break
			}
			g.deleteSpread(v.key)
			thumbs--
		}
	}

	if checked > bookmarkSpreadMaxChecked {
		sortVictims(checkedVictims)
		for _, v := range checkedVictims {
			if checked <= bookmarkSpreadMaxChecked {
				break
			}
			g.deleteSpread(v.key)
			checked--
		}
	}
}

// releaseBookmarkSpreads drops decoded spread bitmaps and idle probe entries when leaving the bookmarks view, keeping
// lightweight layout marks (paired, sizes, wide) and never touching persisted bookmark media or offline files.
func (a *app) releaseBookmarkSpreads() {
	g := a.bookmarkGallery
	if g == nil {
		return
	}
	if len(g.spreads) == 0 {
		g.spreadBytes = 0
		return
	}
	zoomKey, hasZoom := a.bookmarkZoomKey()
	zoomOpen := hasZoom && a.history != nil && a.history.marks.zoom != nil && a.history.marks.zoom.open
	for key, sp := range g.spreads {
		if sp == nil {
			delete(g.spreads, key)
			continue
		}
		if zoomOpen && key == zoomKey {
			continue
		}
		g.deleteSpread(key)
	}
}

// releaseBookmarkSpreadsIfClosed releases decoded spread bitmaps once the bookmarks view is no longer active.
func (a *app) releaseBookmarkSpreadsIfClosed() {
	if !a.bookmarksOpen() {
		a.releaseBookmarkSpreads()
	}
}

// dropBookmarkSpreads forgets the spreads of removed bookmarks. The caller deletes the stored halves, see
// bookmarkMateKeys.
func (a *app) dropBookmarkSpreads(keys []bookmarkmedia.Key) {
	g := a.bookmarkGallery
	if g == nil {
		return
	}
	for _, key := range keys {
		g.deleteSpread(key)
		delete(g.paired, key)
	}
}

// bookmarkMateKeys are the pages that may have been stored as the other halves of keys. Another bookmark may use the same
// half; it is fetched again when that one is enlarged.
func bookmarkMateKeys(keys []bookmarkmedia.Key) []bookmarkmedia.Key {
	var out []bookmarkmedia.Key
	for _, key := range keys {
		for _, by := range []int{-1, 1} {
			if k := bookmarkNeighbor(key, by); k.Valid() {
				out = append(out, k)
			}
		}
	}
	return out
}

// readerMate returns the other half of a page the open reader shows joined.
func (a *app) readerMate(chID, page int) (int, []byte) {
	r := a.reader
	if !r.stitching() {
		return 0, nil
	}
	i := r.find(pageKey{chID, page})
	for _, first := range []int{i - 1, i} {
		if i < 0 || first < 0 || first+1 >= len(r.pages) || !r.stitchedAt(first) {
			continue
		}
		mate := r.pages[2*first+1-i]
		return mate.num, mate.data
	}
	return 0, nil
}
