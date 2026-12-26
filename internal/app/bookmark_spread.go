package app

import (
	"context"
	"image"
	"path/filepath"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/seam"
	"github.com/egoist/mygo/ui"
)

// A bookmark on one half of a split spread shows the whole spread while the reader joins such pages. The halves are
// matched as the reader matches them, see stitchedAt.

const (
	bookmarkSpreadMaxThumbs = 24
	bookmarkSpreadWorkers   = 2 // Each decodes up to four full pages.
	bookmarkSpreadDir       = "bookmark-spreads"
)

// bookmarkSpread is what is known about the spread a bookmarked page belongs to.
type bookmarkSpread struct {
	it      BookmarkGalleryItem
	rtl     bool
	asking  bool       // The enlarged picture waits for the comparison under way.
	checked bool       // The pages at hand were compared once.
	bmp     *ui.Bitmap // The joined thumbnail; nil if the page stands alone, as far as known.
	left    bool       // The bookmarked page is the left half.
	seq     uint64
	cancel  context.CancelFunc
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
func (a *app) bookmarkMateStore() *bookmarkmedia.Store {
	root := a.bookmarkMediaRoot()
	if root == "" {
		return nil
	}
	root = bookmarkMateRoot(root)
	owner := a.offlineOwner().Key()
	dir := bookmarkmedia.Dir(root, owner)
	if dir == "" {
		return nil
	}
	st := a.bmMediaStores[dir]
	if st == nil {
		if st, _ = bookmarkmedia.Open(root, owner); st == nil {
			return nil
		}
		if a.bmMediaStores == nil {
			a.bmMediaStores = map[string]*bookmarkmedia.Store{}
		}
		a.bmMediaStores[dir] = st
	}
	return st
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
	if sp == nil || sp.rtl != rtl {
		a.findBookmarkSpread(it, rtl, false, nil)
		sp = g.spreads[it.Key]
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
		if sp != nil && sp.cancel != nil {
			sp.cancel()
		}
		sp = &bookmarkSpread{it: it, rtl: rtl}
		g.spreads[key] = sp
	}
	if sp.cancel != nil {
		sp.cancel()
	}
	sp.seq++
	seq := sp.seq
	ctx, cancel := context.WithCancel(a.sessionCtx)
	sp.cancel = cancel

	mates, off, disk, pc := a.bookmarkMateStore(), a.offStore(), a.pageDisk(), &a.pageCache
	thumbs, session, conn, gen := a.ensureBookmarkThumbs(), a.sessionCtx, a.conn, a.gen
	cached := thumbs.cachedChapterPages(key.ChapterID)
	fetch = fetch && conn != nil && !it.ChapterMissing
	sp.asking = done != nil
	maxW, slots, full := 2*a.bmThumbMaxW(), g.spreadSlots, done != nil

	a.bmMediaWork.Add(1)
	a.later(func() func() {
		defer a.bmMediaWork.Done()
		defer cancel()
		local := func(n int) []byte {
			k := bookmarkNeighbor(key, n-key.Page)
			if b, _, err := st.OpenImage(k); err == nil {
				return b
			}
			if mates != nil && n != key.Page {
				if b, _, err := mates.OpenImage(k); err == nil {
					return b
				}
			}
			if off != nil {
				if b, err := off.Page(key.ChapterID, n); err == nil {
					return b
				}
			}
			return nil
		}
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
				pages := cached
				if len(pages) == 0 {
					pages, _ = thumbs.fetchChapterPages(session, ctx, conn, key.ChapterID, &a.bmMediaWork)
				}
				if n < 0 || n >= len(pages) || pages[n] == "" {
					return nil
				}
				if disk != nil {
					if b, ok := pc.get(disk, pageCacheKey(key.MangaID, key.ChapterID, n), pageCacheVersion(len(pages), it.ChapterName)); ok {
						return b
					}
				}
				b, err := conn.Fetch(ctx, pages[n])
				if err != nil {
					return nil
				}
				return b
			}
			// The pages on both sides are always needed, so ask for them at once.
			var beside [2][]byte
			var wg sync.WaitGroup
			for i := range beside {
				wg.Go(func() { beside[i] = remote(key.Page - 1 + 2*i) })
			}
			wg.Wait()
			read = func(n int) []byte {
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
		select {
		case slots <- struct{}{}:
			var ok bool
			if found, ok = joinBookmarkSpread(key.Page, rtl, read); ok && ctx.Err() == nil {
				thumb = ui.NewBitmap(scaledThumb(found.img, maxW))
				if full {
					whole = ui.NewBitmap(found.img)
				}
				if mates != nil {
					_, _, _ = mates.SaveContext(ctx, bookmarkNeighbor(key, found.mate-key.Page), bookmarkmedia.Meta{WorkID: it.WorkID, SourceID: it.SourceID}, found.mateData)
				}
			}
			<-slots
		case <-ctx.Done():
		}
		return func() {
			if gen != a.gen || g != a.bookmarkGallery || g.spreads[key] != sp || sp.seq != seq {
				return
			}
			sp.cancel, sp.asking, sp.checked = nil, false, true
			if thumb != nil {
				sp.bmp, sp.left = thumb, found.left
				a.pairBookmark(key, true)
				a.trimBookmarkSpreads()
			} else {
				a.pairBookmark(key, false)
			}
			if done != nil {
				done(whole)
			}
			touch()
		}
	})
}

// recheckBookmarkSpreads compares the bookmarked pages beside key again, now that its original is stored. Those found
// alone, or still being compared, may have missed it.
func (a *app) recheckBookmarkSpreads(key bookmarkmedia.Key) {
	g := a.bookmarkGallery
	if g == nil {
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

func (a *app) trimBookmarkSpreads() {
	g, shown := a.bookmarkGallery, a.ensureBookmarkThumbs().shown
	n := 0
	for _, sp := range g.spreads {
		if sp.bmp != nil {
			n++
		}
	}
	for key, sp := range g.spreads {
		if n <= bookmarkSpreadMaxThumbs {
			return
		}
		if sp.bmp != nil && sp.cancel == nil && shown[key] == 0 {
			delete(g.spreads, key)
			n--
		}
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
		if sp := g.spreads[key]; sp != nil && sp.cancel != nil {
			sp.cancel()
		}
		delete(g.spreads, key)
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
