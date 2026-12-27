package app

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"io/fs"
	"os"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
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

// exportBookmarks writes the pictures of bookmarks to dir, as the grid shows them: originals as they are, halves of a
// joined spread as one picture. It never overwrites a file. progress, if any, is told how many are through, done the
// result, unless the session ends before. The returned function stops it.
func (a *app) exportBookmarks(items []BookmarkGalleryItem, dir string, progress func(int), done func(bookmarkExportResult)) context.CancelFunc {
	if a.sessionCtx == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(a.sessionCtx)
	type half struct{ rtl, join bool }
	halves := make([]half, len(items))
	picked := map[bookmarkmedia.Key]bool{}
	for i, it := range items {
		halves[i].rtl, halves[i].join = a.bookmarkJoins(it.MangaID, it.WorkID)
		picked[it.Key] = true
	}
	src, m, gen := a.bookmarkPages(), a.messages(), a.gen
	// The page lists of chapters. A known one may be out of date, one asked for here is not.
	lists, asked := map[int][]string{}, map[int]bool{}
	for _, it := range items {
		if _, ok := lists[it.ChapterID]; !ok {
			lists[it.ChapterID] = src.thumbs.cachedChapterPages(it.ChapterID)
		}
	}
	a.later(func() func() {
		defer cancel()
		var res bookmarkExportResult
		covered := map[bookmarkmedia.Key]bool{} // By the picture of their other half.
		finish := func(from int) func() {
			for _, it := range items[from:] {
				if !covered[it.Key] {
					res.left = append(res.left, it.Key)
				}
			}
			return func() { done(res) }
		}
		if res.dirErr = exportFolder(dir); res.dirErr != nil {
			return finish(0)
		}
		fetched := map[bookmarkmedia.Key][]byte{}
		// Of the pages beside a bookmark only those exported as well are worth asking the server for.
		read := func(it BookmarkGalleryItem, page int) []byte {
			k := bookmarkNeighbor(it.Key, page-it.Page)
			if b := src.local(k, page != it.Page); b != nil {
				return b
			}
			if b, ok := fetched[k]; ok || !picked[k] || it.ChapterMissing {
				return b
			}
			if len(fetched) >= 8 {
				clear(fetched)
			}
			var b []byte
			if pages := lists[k.ChapterID]; len(pages) > 0 {
				b = src.remote(ctx, k, it.ChapterName, pages)
			}
			if b == nil && !asked[k.ChapterID] && ctx.Err() == nil {
				asked[k.ChapterID] = true
				if pages, _ := src.thumbs.fetchChapterPages(src.session, ctx, src.conn, k.ChapterID, src.work); len(pages) > 0 {
					lists[k.ChapterID] = pages
					b = src.remote(ctx, k, it.ChapterName, pages)
				}
			}
			if ctx.Err() == nil {
				fetched[k] = b
			}
			return b
		}
		for i, it := range items {
			if ctx.Err() != nil {
				res.stopped = true
				return finish(i)
			}
			if !covered[it.Key] {
				data := read(it, it.Page)
				if ctx.Err() != nil {
					res.stopped = true
					return finish(i)
				}
				if len(data) == 0 {
					res.missed = append(res.missed, it.Key)
				} else {
					name := savePageName(m, it.Title, it.ChapterName, it.Page+1)
					mate := it.Key // Whose picture the file has too, if it is another.
					if halves[i].join {
						sp, ok := joinBookmarkSpread(it.Page, halves[i].rtl, func(n int) []byte { return read(it, n) })
						if ctx.Err() != nil { // A half may be missing only for that.
							res.stopped = true
							return finish(i)
						}
						var buf bytes.Buffer
						if ok && png.Encode(&buf, sp.img) == nil {
							data, mate = buf.Bytes(), bookmarkNeighbor(it.Key, sp.mate-it.Page)
							name = saveSpreadName(m, it.Title, it.ChapterName, min(it.Page, sp.mate)+1, max(it.Page, sp.mate)+1)
						}
					}
					if _, err := bookmarkmedia.WriteExport(dir, safeFileName(name, m.ReaderPageFilenameFallback()), imageExt(data), data); err != nil {
						res.dirErr = err
						return finish(i)
					}
					res.files++
					covered[mate] = true
				}
			}
			if progress != nil {
				a.post(func() {
					if gen == a.gen {
						progress(i + 1)
					}
				})
			}
		}
		return finish(len(items))
	})
	return cancel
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
