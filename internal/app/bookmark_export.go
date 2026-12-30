package app

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"io/fs"
	"os"
	"sync"
	"sync/atomic"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// bookmarkPages reads the pages of chapters with bookmarks, for a worker. It is made on the main thread.
type bookmarkPages struct {
	st, mates *bookmarkmedia.Store
	off       *offline.Store
	disk      *diskcache.Cache
	pc        *pageCache
	thumbs    *bmThumbCache
	conn      backend.Conn
	session   context.Context
	work      *sync.WaitGroup
}

func (a *app) bookmarkPages() bookmarkPages {
	st, _ := a.bookmarkMediaStore()
	mates, _ := a.bookmarkMateStore()
	return bookmarkPages{
		st: st, mates: mates, off: a.offStore(), disk: a.pageDisk(), pc: &a.pageCache,
		thumbs: a.ensureBookmarkThumbs(), conn: a.conn, session: a.sessionCtx, work: &a.bmMediaWork,
	}
}

// local reads a page kept on this device, or returns nil. The other halves of spreads are only of use beside a bookmark.
func (s bookmarkPages) local(k bookmarkmedia.Key, beside bool) []byte {
	if s.st != nil {
		if b, _, err := s.st.OpenImage(k); err == nil {
			return b
		}
	}
	if s.mates != nil && beside {
		if b, _, err := s.mates.OpenImage(k); err == nil {
			return b
		}
	}
	if s.off != nil {
		if b, err := s.off.Page(k.ChapterID, k.Page); err == nil {
			return b
		}
	}
	return nil
}

// remote asks the server for a page, unless a page read before is still cached. pages are those of the chapter if they
// are known.
func (s bookmarkPages) remote(ctx context.Context, k bookmarkmedia.Key, chapter string, pages []string) []byte {
	if s.conn == nil || ctx.Err() != nil {
		return nil
	}
	if len(pages) == 0 {
		pages, _ = s.thumbs.fetchChapterPages(s.session, ctx, s.conn, k.ChapterID, s.work)
	}
	if k.Page < 0 || k.Page >= len(pages) || pages[k.Page] == "" {
		return nil
	}
	if s.disk != nil {
		if b, ok := s.pc.get(s.disk, pageCacheKey(k.MangaID, k.ChapterID, k.Page), pageCacheVersion(len(pages), chapter)); ok {
			return b
		}
	}
	b, err := s.conn.Fetch(ctx, pages[k.Page])
	if err != nil {
		return nil
	}
	return b
}

type bookmarkExportResult struct {
	files   int
	missed  []bookmarkmedia.Key // Without a picture.
	left    []bookmarkmedia.Key // Not reached.
	stopped bool
	dirErr  error // The folder cannot be written to.
}

const bookmarkExportWorkers = 6

const (
	exportLeft uint8 = iota
	exportWritten
	exportMissed
	exportCovered
)

type bookmarkExportEntry struct {
	idx       int
	item      BookmarkGalleryItem
	rtl, join bool
}

type bookmarkExportChapter struct {
	entries []bookmarkExportEntry
	pages   []string
}

// exportBookmarks writes the pictures of bookmarks to dir, as the grid shows them: originals as they are, halves of a
// joined spread as one picture. It never overwrites a file. progress, if any, is told how many are through, done the
// result, unless the session ends before. The returned function stops it.
func (a *app) exportBookmarks(items []BookmarkGalleryItem, dir string, progress func(int), done func(bookmarkExportResult)) context.CancelFunc {
	if a.sessionCtx == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(a.sessionCtx)
	x := &bookmarkExport{
		dir: dir, m: a.messages(), src: a.bookmarkPages(),
		picked: map[bookmarkmedia.Key]bool{}, states: make([]uint8, len(items)),
	}
	if progress != nil {
		gen, shown := a.gen, 0
		x.step = func() {
			n := int(x.completed.Add(1))
			a.post(func() {
				// Chapters report concurrently, so counts can arrive out of order.
				if gen == a.gen && n > shown {
					shown = n
					progress(n)
				}
			})
		}
	}
	// Spreads and page lists stay within a chapter, so chapters can run at the same time.
	at := map[int]int{}
	for i, it := range items {
		x.picked[it.Key] = true
		pos, ok := at[it.ChapterID]
		if !ok {
			pos = len(x.chapters)
			at[it.ChapterID] = pos
			// A known page list may be out of date, one asked for while exporting is not.
			x.chapters = append(x.chapters, bookmarkExportChapter{pages: x.src.thumbs.cachedChapterPages(it.ChapterID)})
		}
		en := bookmarkExportEntry{idx: i, item: it}
		en.rtl, en.join = a.bookmarkJoins(it.MangaID, it.WorkID)
		x.chapters[pos].entries = append(x.chapters[pos].entries, en)
	}
	a.later(func() func() {
		defer cancel()
		res := x.run(ctx, items)
		return func() { done(res) }
	})
	return cancel
}

// bookmarkExport is one export under way. Each chapter belongs to one worker, which alone sets the states of its entries.
type bookmarkExport struct {
	dir       string
	m         locales.Messages
	src       bookmarkPages
	picked    map[bookmarkmedia.Key]bool
	chapters  []bookmarkExportChapter
	states    []uint8 // By item index.
	completed atomic.Int64
	step      func() // Reports one more item through; may be nil.
}

func (x *bookmarkExport) run(ctx context.Context, items []BookmarkGalleryItem) bookmarkExportResult {
	var res bookmarkExportResult
	if res.dirErr = exportFolder(x.dir); res.dirErr == nil {
		// The first failure to write stops the other workers too.
		workCtx, stop := context.WithCancel(ctx)
		defer stop()
		var (
			wg   sync.WaitGroup
			once sync.Once
			next atomic.Int64
		)
		for range min(bookmarkExportWorkers, len(x.chapters)) {
			wg.Go(func() {
				for workCtx.Err() == nil {
					i := int(next.Add(1) - 1)
					if i >= len(x.chapters) {
						return
					}
					if err := x.chapter(workCtx, x.chapters[i]); err != nil {
						once.Do(func() {
							res.dirErr = err
							stop()
						})
					}
				}
			})
		}
		wg.Wait()
		res.stopped = res.dirErr == nil && ctx.Err() != nil
	}
	for i, st := range x.states {
		switch st {
		case exportWritten:
			res.files++
		case exportMissed:
			res.missed = append(res.missed, items[i].Key)
		case exportLeft:
			res.left = append(res.left, items[i].Key)
		}
	}
	return res
}

// chapter exports the bookmarks of one chapter until ctx ends. It returns an error only if the folder cannot be written to.
func (x *bookmarkExport) chapter(ctx context.Context, ch bookmarkExportChapter) error {
	covered := map[bookmarkmedia.Key]bool{} // By the picture of their other half.
	defer func() {
		// After an early stop, halves already in a picture are not left over.
		for _, e := range ch.entries {
			if x.states[e.idx] == exportLeft && covered[e.item.Key] {
				x.states[e.idx] = exportCovered
			}
		}
	}()
	read := x.reader(ctx, ch.pages)
	for _, e := range ch.entries {
		if ctx.Err() != nil {
			return nil
		}
		it := e.item
		if covered[it.Key] {
			x.states[e.idx] = exportCovered
		} else {
			data := read(it, it.Page)
			if ctx.Err() != nil {
				return nil
			}
			if len(data) == 0 {
				x.states[e.idx] = exportMissed
			} else {
				name := savePageName(x.m, it.Title, it.ChapterName, it.Page+1)
				mate := it.Key // Whose picture the file has too, if it is another.
				if e.join {
					sp, ok := joinBookmarkSpread(it.Page, e.rtl, func(n int) []byte { return read(it, n) })
					if ctx.Err() != nil { // A half may be missing only for that.
						return nil
					}
					var buf bytes.Buffer
					if ok && png.Encode(&buf, sp.img) == nil {
						data, mate = buf.Bytes(), bookmarkNeighbor(it.Key, sp.mate-it.Page)
						name = saveSpreadName(x.m, it.Title, it.ChapterName, min(it.Page, sp.mate)+1, max(it.Page, sp.mate)+1)
					}
				}
				if _, err := bookmarkmedia.WriteExport(x.dir, safeFileName(name, x.m.ReaderPageFilenameFallback()), imageExt(data), data); err != nil {
					return err
				}
				x.states[e.idx] = exportWritten
				covered[mate] = true
			}
		}
		if x.step != nil {
			x.step()
		}
	}
	return nil
}

// reader returns a function reading pages of one chapter, whose page list so far is pages. It remembers the last few
// pages fetched, as neighboring bookmarks ask for the same ones.
func (x *bookmarkExport) reader(ctx context.Context, pages []string) func(BookmarkGalleryItem, int) []byte {
	asked := false
	fetched := map[bookmarkmedia.Key][]byte{}
	return func(it BookmarkGalleryItem, page int) []byte {
		k := bookmarkNeighbor(it.Key, page-it.Page)
		if b := x.src.local(k, page != it.Page); b != nil {
			return b
		}
		// Of the pages beside a bookmark only those exported as well are worth asking the server for.
		if b, ok := fetched[k]; ok || !x.picked[k] || it.ChapterMissing {
			return b
		}
		if len(fetched) >= 8 {
			clear(fetched)
		}
		var b []byte
		if len(pages) > 0 {
			b = x.src.remote(ctx, k, it.ChapterName, pages)
		}
		if b == nil && !asked && ctx.Err() == nil {
			asked = true
			if fresh, _ := x.src.thumbs.fetchChapterPages(x.src.session, ctx, x.src.conn, k.ChapterID, x.src.work); len(fresh) > 0 {
				pages = fresh
				b = x.src.remote(ctx, k, it.ChapterName, pages)
			}
		}
		if ctx.Err() == nil {
			fetched[k] = b
		}
		return b
	}
}

// exportFolder reports why dir cannot take files. One that is gone, as on a drive that was removed, is not made anew.
func exportFolder(dir string) error {
	fi, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return errors.Join(fs.ErrInvalid, errors.New("not a folder"))
	}
	return nil
}
