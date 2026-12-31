package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/seam"
	"github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"
)

// spreadBookmarks has bookmarks on page 8 of a chapter, whose pages 8 and 9 are the halves of a spread, and on pages
// that stand alone. Spreads are joined, right to left. asked counts the images the server sent, by page of that chapter.
func spreadBookmarks(t *testing.T, more ...bookmarkMark) (b *bookmarkHarness, asked func(page int) int) {
	t.Helper()
	b = newBookmarkHarness(t, bookmarkTitles, append(decemberMarks(), more...))
	first, second := syntheticSplitSpreadPNG(t, 300, 430, 0, 0, true)
	var mu sync.Mutex
	count := map[int]int{}
	b.image = func(work, ch, page int) []byte {
		if work != 0 || ch != 4 {
			return nil
		}
		mu.Lock()
		count[page]++
		mu.Unlock()
		switch page {
		case 7:
			return first
		case 8:
			return second
		}
		return syntheticDistinctPagePNG(t, 300, 430, page+1)
	}
	b.a.cfg.ReaderStitch, b.a.cfg.ReaderDouble, b.a.cfg.Reading = true, true, "rtl"
	b.tt.Resize(1280, 820)
	return b, func(page int) int {
		mu.Lock()
		defer mu.Unlock()
		return count[page]
	}
}

func (b *bookmarkHarness) mate(work, ch, page int) bool {
	st, _ := b.a.bookmarkMateStore()
	return st != nil && st.Has(b.key(work, ch, page))
}

func (b *bookmarkHarness) zoomSpread() *ui.Bitmap {
	b.t.Helper()
	b.click(b.label("雾港灯塔", 4, 7))
	b.until("spread", func() bool { return b.a.history.marks.zoom.spread != nil })
	return b.a.history.marks.zoom.spread
}

func TestJoinBookmarkSpread(t *testing.T) {
	for _, rtl := range []bool{true, false} {
		first, second := syntheticSplitSpreadPNG(t, 300, 430, 0, 0, rtl)
		pages := [][]byte{syntheticDistinctPagePNG(t, 300, 430, 1), first, second, syntheticDistinctPagePNG(t, 300, 430, 2)}
		read := func(n int) []byte {
			if n >= len(pages) {
				return nil
			}
			return pages[n]
		}
		for page, mate := range map[int]int{1: 2, 2: 1} {
			sp, ok := joinBookmarkSpread(page, rtl, read)
			if !ok || sp.mate != mate || sp.img.Bounds().Dx() != 600 || sp.left != ((page == 1) != rtl) {
				t.Errorf("rtl %v, page %d: joined %v with %d, on the left %v", rtl, page, ok, sp.mate, sp.left)
			}
		}
		for _, page := range []int{0, 3} {
			if sp, ok := joinBookmarkSpread(page, rtl, read); ok {
				t.Errorf("rtl %v: page %d was joined with %d", rtl, page, sp.mate)
			}
		}
		if _, ok := joinBookmarkSpread(1, rtl, func(n int) []byte {
			if n == 2 {
				return nil
			}
			return read(n)
		}); ok {
			t.Error("joined with a page that is not at hand")
		}
	}
}

// Enlarging half of a spread looks for the other half and unfolds to both, with the bookmarked half in place. The half is
// kept, so that the list shows the spread from then on.
func TestBookmarkZoomUnfoldsSpread(t *testing.T) {
	b, asked := spreadBookmarks(t)
	b.openBookmarks()
	if n := asked(6) + asked(8); n != 0 {
		t.Errorf("the list alone fetched the pages beside a bookmark %d times", n)
	}
	b.motionOn()
	hold := make(chan struct{})
	b.mu.Lock()
	b.hold = hold
	b.mu.Unlock()
	was := b.picture(b.key(0, 4, 7))
	b.click(b.label("雾港灯塔", 4, 7))
	b.settle()
	h := b.a.history
	alone := h.marks.zoom.at
	if alone.W > alone.H {
		t.Fatalf("the page shows at %v before its other half is there", alone)
	}
	close(hold)
	b.until("spread", func() bool { return h.marks.zoom.spread != nil })
	last := alone.W
	for i := range 40 {
		b.tt.Advance(16 * time.Millisecond)
		now := h.marks.zoom.at.W
		if now < last-1 || i == 0 && now > alone.W*1.5 {
			t.Fatalf("frame %d: the picture went from %v to %v wide", i, last, now)
		}
		last = now
	}
	if at := h.marks.zoom.at; absFloat32(at.W/at.H-600.0/430) > 0.01 {
		t.Errorf("the spread is at %v", at)
	}
	if !b.mate(0, 4, 8) || b.mate(0, 4, 6) {
		t.Error("the other half was not kept, or the wrong one was")
	}
	b.tt.MoveTo(ui.Point{X: 1279, Y: 819})
	b.tt.Key(0, ui.KeyEscape)
	b.tt.Advance(time.Second)
	b.settle()
	b.showReading()
	b.settle()
	b.click(zh.HistoryTabBookmarks())
	b.pictures()
	if got := b.picture(b.key(0, 4, 7)); got.W < was.W*1.8 {
		t.Errorf("the spread is %v wide on the next visit, the page was %v", got.W, was.W)
	}
}

// With both halves bookmarked, the one that arrives first finds no other half yet. It is compared again once that is here,
// without leaving its place empty meanwhile.
func TestBookmarkSpreadFindsLaterHalf(t *testing.T) {
	for _, late := range []int{7, 8} {
		b, _ := spreadBookmarks(t, bookmarkMark{0, 4, 8, time.Date(2026, 12, 23, 9, 0, 0, 0, time.Local)})
		hold := make(chan struct{})
		release := sync.OnceFunc(func() { close(hold) })
		t.Cleanup(release)
		base := b.image
		b.image = func(work, ch, page int) []byte {
			if work == 0 && ch == 4 && page == late {
				<-hold
			}
			return base(work, ch, page)
		}
		b.openHistory()
		b.click(zh.HistoryTabBookmarks())
		early := b.key(0, 4, 15-late)
		spread := func(page int) *bookmarkSpread { return b.a.bookmarkGallery.spreads[b.key(0, 4, page)] }
		b.until("first check", func() bool {
			b.tt.Frame()
			sp := b.a.bookmarkGallery.spreads[early]
			return sp != nil && sp.checked
		})
		if spread(early.Page).bmp != nil {
			t.Fatal("joined with a page that has not arrived")
		}
		release()
		b.until("both spreads", func() bool {
			b.tt.Frame()
			if !spread(early.Page).checked {
				t.Fatal("the page left its place while it was compared again")
			}
			sp := spread(late)
			return spread(early.Page).bmp != nil && sp != nil && sp.bmp != nil
		})
		b.pictures()
	}
}

func TestReadFromSpreadOpensBookmarkedPage(t *testing.T) {
	b, _ := spreadBookmarks(t)
	b.openBookmarks()
	b.zoomSpread()
	b.settle()
	b.click(zh.GalleryReadHere())
	b.until("reader", func() bool { return b.a.screen == screenReader && len(b.a.reader.pages) > 0 })
	b.settle()
	r := b.a.reader
	b.until("joined pages", func() bool { return r.readyStitched(r.spread()) != nil })
	if got := r.pages[r.index].num; got != 7 || !slices.Equal(r.spread(), []int{r.index, r.index + 1}) {
		t.Errorf("the reader is on page %d and shows %v", got, r.spread())
	}
}

// Pages are joined only while the reader does so.
func TestBookmarkSpreadFollowsSetting(t *testing.T) {
	for name, set := range map[string]func(c *config){
		"off":   func(c *config) { c.ReaderStitch = false },
		"strip": func(c *config) { c.Reading = "strip" },
	} {
		t.Run(name, func(t *testing.T) {
			b, asked := spreadBookmarks(t)
			b.openBookmarks()
			b.zoomSpread()
			b.tt.Key(0, ui.KeyEscape)
			b.settle()
			b.showReading()
			act(func() { set(b.a.cfg) })()
			b.settle()
			n := asked(8)
			b.click(zh.HistoryTabBookmarks())
			b.pictures()
			if got := b.picture(b.key(0, 4, 7)); got.W > got.H {
				t.Errorf("the page shows as a spread: %v", got)
			}
			b.click(b.label("雾港灯塔", 4, 7))
			b.settle()
			if at := b.a.history.marks.zoom.at; at.W > at.H {
				t.Errorf("the page is enlarged as a spread: %v", at)
			}
			if asked(8) != n {
				t.Error("the other half was fetched")
			}
		})
	}
}

// A bookmark set on joined pages keeps the other half at once, and removing it removes that too.
func TestBookmarkFromReaderKeepsOtherHalf(t *testing.T) {
	b, asked := spreadBookmarks(t)
	b.openBookmarks()
	it, _ := b.a.buildBookmarkPage(b.a.history).item(0, 0)
	act(func() { b.a.readBookmark(it) })()
	b.until("reader", func() bool { return b.a.screen == screenReader && len(b.a.reader.pages) > 0 })
	r := b.a.reader
	b.until("joined pages", func() bool { return r.readyStitched(r.spread()) != nil })
	toggle := func() {
		// The server can echo the removal before the second click. Wait
		// for the same writable list the reader button requires.
		b.until("writable page bookmarks", func() bool { return b.a.pageMarksWritable(r.d) })
		act(func() { b.a.togglePageBookmark(r.d, b.chs[0][4], 7) })()
	}
	toggle()
	b.until("removal", func() bool { return !b.a.bookmarkMediaHas(b.key(0, 4, 7)) })
	toggle()
	b.until("other half", func() bool { return b.mate(0, 4, 8) })
	n := asked(8)
	b.tt.Key(0, ui.KeyEscape)
	b.until("back", func() bool { return b.a.screen == screenMain })
	b.pictures()
	b.until("spread in the list", func() bool {
		sp := b.a.bookmarkGallery.spreads[b.key(0, 4, 7)]
		return sp != nil && sp.bmp != nil
	})
	if asked(8) != n {
		t.Error("the list fetched the half it has")
	}
	b.a.removeBookmark(it)
	b.until("removal of the half", func() bool { return !b.mate(0, 4, 8) })
}

func (a *app) bookmarkMediaHas(k bookmarkmedia.Key) bool {
	st, _ := a.bookmarkMediaStore()
	return st.Has(k)
}

// demoSplitSpread cuts a demo page into the halves of a spread.
func demoSplitSpread(t *testing.T) (first, second []byte) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(os.Getenv("SUKIMI_DEMO_DATA"), "pages", "*.webp"))
	enc := func(img image.Image) []byte {
		var buf bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		img, err := decodeImage(data)
		if err != nil {
			t.Fatal(err)
		}
		w, h := img.Bounds().Dx()-120, img.Bounds().Dy()
		half := w * 795 / 1100
		for top := h / 2; top > 60; top -= 40 {
			crop := image.Rect(60, top, 60+w, min(top+2*half*1590/2200, h))
			full := image.NewRGBA(image.Rect(0, 0, 2200, 1590))
			xdraw.CatmullRom.Scale(full, full.Rect, img, crop, xdraw.Src, nil)
			left, right := full.SubImage(image.Rect(0, 0, 1100, 1590)), full.SubImage(image.Rect(1100, 0, 2200, 1590))
			if seam.Compare(seam.Extract(right), seam.Extract(left), true).Match {
				return enc(right), enc(left)
			}
		}
	}
	t.Skip("no demo page can be split")
	return nil, nil
}

// demoSpreadBookmarks is demoBookmarks with the newest one on half of a spread.
func demoSpreadBookmarks(t *testing.T) (*bookmarkHarness, BookmarkGalleryItem) {
	t.Helper()
	b := demoBookmarks(t)
	first, second := demoSplitSpread(t)
	base := b.image
	b.image = func(work, ch, page int) []byte {
		if work == 0 && ch == 3 && page == 4 {
			return first
		}
		if work == 0 && ch == 3 && page == 5 {
			return second
		}
		return base(work, ch, page)
	}
	b.a.cfg.ReaderStitch, b.a.cfg.ReaderDouble, b.a.cfg.Reading = true, true, "rtl"
	b.tt.Resize(1280, 820)
	b.openWide()
	it, _ := b.a.buildBookmarkPage(b.a.history).item(0, 0)
	return b, it
}

// SUKIMI_BOOKMARK_SPREAD names a directory for screenshots, and a video at normal speed, of a bookmark on half of a spread.
func TestBookmarkSpreadShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_BOOKMARK_SPREAD")
	if dir == "" {
		t.Skip("set SUKIMI_BOOKMARK_SPREAD to a directory")
	}
	b, it := demoSpreadBookmarks(t)
	away := ui.Point{X: 1279, Y: 819}
	label := zh.GalleryItemLabel(it.Title, bookmarkPlace(zh, it))
	shot := func(name string) {
		b.tt.MoveTo(away)
		b.settle()
		if err := os.WriteFile(filepath.Join(dir, name+".png"), encodeImagePNG(t, b.tt.Image()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	shot("list-alone")
	b.motionOn()
	v := newBookmarkVideo(b)
	v.record(400 * time.Millisecond)
	hold := make(chan struct{})
	b.mu.Lock()
	b.hold = hold
	b.mu.Unlock()
	b.click(label)
	b.tt.MoveTo(away)
	v.record(700 * time.Millisecond)
	shot("zoom-alone")
	close(hold)
	b.until("spread", func() bool { return b.a.history.marks.zoom.spread != nil })
	v.record(900 * time.Millisecond)
	shot("zoom-spread")
	b.tt.Key(0, ui.KeyEscape)
	v.record(800 * time.Millisecond)
	b.showReading()
	b.settle()
	b.click(zh.HistoryTabBookmarks())
	b.pictures()
	b.tt.MoveTo(away)
	shot("list-spread")
	v.record(400 * time.Millisecond)
	b.click(label)
	b.tt.MoveTo(away)
	v.record(900 * time.Millisecond)
	b.click(zh.GalleryReadHere())
	b.tt.MoveTo(away)
	b.until("reader", func() bool { return b.a.screen == screenReader })
	v.record(1500 * time.Millisecond)
	b.tt.Key(0, ui.KeyEscape)
	v.record(1000 * time.Millisecond)
	v.save(filepath.Join(dir, "bookmark-spread.mp4"))
}

func TestBookmarkSpreadCorruptManifestBannerAndRebuild(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores chmod 0500 read-only directory permissions")
	}
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.connect()
	b.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	b.until("main", func() bool { return b.a.screen == screenMain && b.a.libraryLoaded && !b.a.libraryStale })

	// Seed a mate image in bookmark-spreads, then simulate a quarantined corrupt manifest in a read-only dir.
	mateRoot := bookmarkMateRoot(b.a.bookmarkMediaRoot())
	owner := b.a.offlineOwner().Key()
	st, err := bookmarkmedia.Open(mateRoot, owner)
	if err != nil {
		t.Fatal(err)
	}
	mateKey := b.key(0, 4, 8)
	if _, _, err := st.Save(mateKey, bookmarkmedia.Meta{Ext: ".png"}, syntheticDistinctPagePNG(t, 64, 64, 8)); err != nil {
		t.Fatal(err)
	}
	dir := st.Dir()
	if err := os.Remove(filepath.Join(dir, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json.corrupt-20261226-120000"), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	b.tt.SetLocale("zh-Hans")
	b.click(zh.NavHistory())
	b.until("history", func() bool { return b.a.history != nil && !b.a.history.loading })
	b.until("bookmarks", func() bool {
		g := b.a.bookmarkGallery
		return g != nil && g.state != bookmarkGalleryUnloaded && g.state != bookmarkGalleryLoading
	})
	b.until("bookmarks tab", func() bool {
		_, ok := b.tt.Find(zh.HistoryTabBookmarks())
		return !b.a.homeHidePending() && ok
	})
	b.click(zh.HistoryTabBookmarks())
	b.until("corrupt banner visible", func() bool {
		return b.tt.HasText(zh.BookmarkMediaCorrupt()) && b.tt.HasText(zh.BookmarkMediaRebuild()) && b.a.inflight.Load() == 0
	})
	bmKey := b.key(0, 4, 7)
	if b.a.bookmarkGallery.paired[bmKey] {
		t.Fatalf("expected %+v not to be paired while mate manifest is corrupt", bmKey)
	}

	// Restore permissions and trigger manual rebuild from the gallery banner button.
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b.click(zh.BookmarkMediaRebuild())
	b.until("banner cleared", func() bool {
		return !b.tt.HasText(zh.BookmarkMediaCorrupt()) && b.a.inflight.Load() == 0
	})
	if !b.mate(0, 4, 8) {
		t.Fatal("expected mate image to be visible after manual rebuild from gallery")
	}
	if !b.a.bookmarkGallery.paired[bmKey] {
		t.Fatalf("expected %+v to be paired after mate manifest rebuild, got paired=%v", bmKey, b.a.bookmarkGallery.paired)
	}
}

func TestBookmarkSpreadTrimBudgetAndLRU(t *testing.T) {
	a := &app{
		cfg: &config{ReaderStitch: true, ReaderDouble: true, Reading: "rtl"},
		bookmarkGallery: &bookmarkGallery{
			spreads: map[bookmarkmedia.Key]*bookmarkSpread{},
		},
		bmThumbs: &bmThumbCache{
			shown: map[bookmarkmedia.Key]int{},
		},
		history: &history{},
	}
	g := a.bookmarkGallery

	// Simulate 2x HiDPI spread thumbnails (880x630 RGBA = 2,217,600 bytes each; 12 items = ~25.4 MiB > 16 MiB budget).
	const (
		w, h      = 880, 630
		itemBytes = 4 * w * h
	)
	makeBmp := func() *ui.Bitmap {
		return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, w, h)))
	}
	keyOf := func(page int) bookmarkmedia.Key {
		return bookmarkmedia.Key{MangaID: 1, ChapterID: 10, Page: page}
	}

	var keys []bookmarkmedia.Key
	for i := range 12 {
		k := keyOf(i)
		keys = append(keys, k)
		sp := &bookmarkSpread{
			it:      BookmarkGalleryItem{Key: k, MangaID: 1, WorkID: 1, SourceID: "src", Page: i},
			rtl:     true,
			checked: true,
		}
		g.spreads[k] = sp
		g.touchSpread(sp)
		g.setSpreadBitmap(sp, makeBmp(), itemBytes)
	}

	// Protect key 0 (shown), key 1 (in-flight), key 2 (zoomed), and touch key 3 via bookmarkSpreadOf so key 4 is oldest evictable.
	a.bmThumbs.shown[keys[0]] = 1
	_, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	g.spreads[keys[1]].cancel = cancel1
	a.history.marks.zoom = &bookmarkZoom{it: BookmarkGalleryItem{Key: keys[2]}, open: true}
	if got := a.bookmarkSpreadOf(g.spreads[keys[3]].it); got == nil {
		t.Fatal("expected bookmarkSpreadOf to hit existing spread")
	}

	a.trimBookmarkSpreads()

	if g.spreadBytes > bookmarkSpreadBudgetBytes {
		t.Fatalf("spreadBytes = %d, want <= %d", g.spreadBytes, bookmarkSpreadBudgetBytes)
	}
	// Protected entries and recently touched key 3 must survive.
	for _, keep := range []int{0, 1, 2, 3, 11} {
		if g.spreads[keys[keep]] == nil || g.spreads[keys[keep]].bmp == nil {
			t.Fatalf("expected key %d to be retained after LRU trim", keep)
		}
	}
	// Oldest unshown entries (4, 5, 6, 7, 8) must be evicted in LRU order before newer ones.
	if g.spreads[keys[4]] != nil {
		t.Fatal("expected oldest evictable key 4 to be evicted")
	}
	if g.spreads[keys[5]] != nil {
		t.Fatal("expected second-oldest evictable key 5 to be evicted")
	}

	// Verify spreadBytes matches the exact sum of remaining entries.
	sum := 0
	for _, sp := range g.spreads {
		sum += sp.bytes
	}
	if g.spreadBytes != sum {
		t.Fatalf("spreadBytes = %d, sum of remaining = %d", g.spreadBytes, sum)
	}

	// Add 210 non-spread checked entries and verify LRU trimming to bookmarkSpreadMaxChecked.
	checkedBase := 100
	for i := range 210 {
		k := keyOf(checkedBase + i)
		sp := &bookmarkSpread{
			it:      BookmarkGalleryItem{Key: k, MangaID: 1, WorkID: 1, SourceID: "src", Page: checkedBase + i},
			rtl:     true,
			checked: true,
		}
		g.spreads[k] = sp
		g.touchSpread(sp)
	}
	// Mark oldest checked entry as shown so it is protected.
	a.bmThumbs.shown[keyOf(checkedBase)] = 1
	a.trimBookmarkSpreads()

	checkedCount := 0
	for _, sp := range g.spreads {
		if sp.checked && sp.bmp == nil {
			checkedCount++
		}
	}
	if checkedCount > bookmarkSpreadMaxChecked {
		t.Fatalf("checked non-spread count = %d, want <= %d", checkedCount, bookmarkSpreadMaxChecked)
	}
	if g.spreads[keyOf(checkedBase)] == nil {
		t.Fatal("expected shown checked entry to be retained")
	}
	if g.spreads[keyOf(checkedBase+1)] != nil {
		t.Fatal("expected oldest unshown checked entry to be evicted")
	}
	if g.spreads[keyOf(checkedBase+209)] == nil {
		t.Fatal("expected newest checked entry to be retained")
	}

	// Dropping all remaining keys must bring spreadBytes cleanly to zero.
	var allKeys []bookmarkmedia.Key
	for k := range g.spreads {
		allKeys = append(allKeys, k)
	}
	a.dropBookmarkSpreads(allKeys)
	if g.spreadBytes != 0 || len(g.spreads) != 0 {
		t.Fatalf("after dropBookmarkSpreads: spreadBytes=%d len=%d, want 0/0", g.spreadBytes, len(g.spreads))
	}
}

func TestBookmarkSpreadReleaseOnLeaveAndRebuild(t *testing.T) {
	b, asked := spreadBookmarks(t)

	// Seed an offline directory sentinel file that must never be modified.
	offlineDir := filepath.Join(t.TempDir(), "offline")
	if err := os.MkdirAll(offlineDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sentinelPath := filepath.Join(offlineDir, "sentinel.txt")
	const sentinelData = "offline-sentinel-unchanged"
	if err := os.WriteFile(sentinelPath, []byte(sentinelData), 0o600); err != nil {
		t.Fatal(err)
	}
	b.a.cfg.OfflineDir = offlineDir

	b.openBookmarks()
	b.zoomSpread()
	b.tt.Key(0, ui.KeyEscape)
	b.tt.Advance(time.Second)
	b.settle()
	// Re-enter bookmarks so the paired spread is rendered in the list and cached in g.spreads.
	b.showReading()
	b.settle()
	b.click(zh.HistoryTabBookmarks())
	b.pictures()

	g := b.a.bookmarkGallery
	spreadKey := b.key(0, 4, 7)
	b.until("spread bitmap cached", func() bool {
		sp := g.spreads[spreadKey]
		return sp != nil && sp.bmp != nil && sp.bytes > 0
	})
	if !g.paired[spreadKey] {
		t.Fatal("expected spreadKey to be marked paired")
	}

	// Stage 1: inflate g.spreads with extra 2x HiDPI bitmaps (~30 MiB) + non-spread checked entries to verify GC reclamation.
	const (
		w, h      = 880, 630
		itemBytes = 4 * w * h
	)
	var cancelCalled bool
	for i := range 14 {
		k := bookmarkmedia.Key{MangaID: 99, ChapterID: 999, Page: i}
		sp := &bookmarkSpread{
			it:      BookmarkGalleryItem{Key: k, MangaID: 99, WorkID: 99, SourceID: "src", Page: i},
			rtl:     true,
			checked: true,
		}
		if i == 0 {
			sp.cancel = func() { cancelCalled = true }
		}
		g.spreads[k] = sp
		g.touchSpread(sp)
		g.setSpreadBitmap(sp, ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, w, h))), itemBytes)
	}
	for i := range 40 {
		k := bookmarkmedia.Key{MangaID: 99, ChapterID: 1000, Page: i}
		sp := &bookmarkSpread{
			it:      BookmarkGalleryItem{Key: k, MangaID: 99, WorkID: 99, SourceID: "src", Page: i},
			rtl:     true,
			checked: true,
		}
		g.spreads[k] = sp
		g.touchSpread(sp)
	}
	if g.spreadBytes < 14*itemBytes {
		t.Fatalf("expected spreadBytes >= %d, got %d", 14*itemBytes, g.spreadBytes)
	}

	// Verify only the currently open zoom entry is protected during releaseBookmarkSpreads;
	// non-zoom asking entries are canceled and released immediately.
	zoomKey := bookmarkmedia.Key{MangaID: 99, ChapterID: 999, Page: 1}
	askingKey := bookmarkmedia.Key{MangaID: 99, ChapterID: 999, Page: 2}
	var askingCanceled bool
	b.a.history.marks.zoom = &bookmarkZoom{it: BookmarkGalleryItem{Key: zoomKey}, open: true}
	g.spreads[askingKey].asking = true
	g.spreads[askingKey].cancel = func() { askingCanceled = true }
	b.a.releaseBookmarkSpreads()
	if g.spreads[zoomKey] == nil || g.spreads[zoomKey].bmp == nil {
		t.Fatal("expected open zoomed spread to be protected from releaseBookmarkSpreads")
	}
	if !askingCanceled || g.spreads[askingKey] != nil {
		t.Fatalf("expected non-zoom asking spread to be canceled and released, canceled=%v entry=%v", askingCanceled, g.spreads[askingKey])
	}
	if !cancelCalled {
		t.Fatal("expected idle in-flight probe to be canceled on releaseBookmarkSpreads")
	}
	// Closing the zoom (open=false) must also allow releaseBookmarkSpreads to drop its spread entry.
	b.a.history.marks.zoom.open = false
	b.a.releaseBookmarkSpreads()
	if g.spreads[zoomKey] != nil {
		t.Fatal("expected closed zoomed spread to be released by releaseBookmarkSpreads")
	}
	b.a.history.marks.zoom = nil

	// Re-populate ~20 MiB to measure Stage 2 heap reclamation cleanly on showBookmarks(h, false).
	for i := range 10 {
		k := bookmarkmedia.Key{MangaID: 98, ChapterID: 998, Page: i}
		sp := &bookmarkSpread{
			it:      BookmarkGalleryItem{Key: k, MangaID: 98, WorkID: 98, SourceID: "src", Page: i},
			rtl:     true,
			checked: true,
		}
		g.spreads[k] = sp
		g.touchSpread(sp)
		g.setSpreadBitmap(sp, ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, w, h))), itemBytes)
	}
	runtime.GC()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	// Stage 2a: switch away from bookmarks tab via showBookmarks(h, false).
	act(func() { b.a.showBookmarks(b.a.history, false) })()
	b.settle()
	if g.spreadBytes != 0 || len(g.spreads) != 0 {
		t.Fatalf("after showBookmarks(false): spreadBytes=%d len=%d, want 0/0", g.spreadBytes, len(g.spreads))
	}
	if !g.paired[spreadKey] || !g.wide[spreadKey] {
		t.Fatalf("expected paired/wide layout flags to be preserved, got paired=%v wide=%v", g.paired[spreadKey], g.wide[spreadKey])
	}
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&after)
	if after.HeapAlloc+uint64(5*itemBytes) >= before.HeapAlloc {
		t.Fatalf("expected HeapAlloc to drop significantly after releasing spread bitmaps: before=%d after=%d", before.HeapAlloc, after.HeapAlloc)
	}

	// Stage 3: return to bookmarks and verify lossless local rebuild with zero extra server requests.
	askedBefore := asked(8)
	act(func() { b.a.showBookmarks(b.a.history, true) })()
	b.pictures()
	b.until("rebuilt spread", func() bool {
		sp := g.spreads[spreadKey]
		return sp != nil && sp.bmp != nil && sp.bytes > 0
	})
	if asked(8) != askedBefore {
		t.Fatalf("expected lossless local rebuild without fetching page 8, asked went %d -> %d", askedBefore, asked(8))
	}

	// Stage 2b: leaving sectionHistory via goTo(sectionLib) also releases spreads.
	act(func() { b.a.goTo(sectionLib) })()
	b.settle()
	if g.spreadBytes != 0 || len(g.spreads) != 0 {
		t.Fatalf("after goTo(sectionLib): spreadBytes=%d len=%d, want 0/0", g.spreadBytes, len(g.spreads))
	}

	// Stage 2c: re-enter history and leave via openNav to sectionLib.
	act(func() { b.a.goTo(sectionHistory) })()
	b.pictures()
	b.until("rebuilt spread again", func() bool {
		sp := g.spreads[spreadKey]
		return sp != nil && sp.bmp != nil
	})
	b.click(zh.NavLibrary())
	b.settle()
	if g.spreadBytes != 0 || len(g.spreads) != 0 {
		t.Fatalf("after openNav(sectionLib): spreadBytes=%d len=%d, want 0/0", g.spreadBytes, len(g.spreads))
	}

	// Verify offline sentinel and persisted bookmark/mate files were never touched.
	gotSentinel, err := os.ReadFile(sentinelPath)
	if err != nil || string(gotSentinel) != sentinelData {
		t.Fatalf("offline sentinel changed or missing: data=%q err=%v", string(gotSentinel), err)
	}
	if !b.a.bookmarkMediaHas(spreadKey) {
		t.Fatal("expected persisted bookmark original to remain on disk")
	}
	if !b.mate(0, 4, 8) {
		t.Fatal("expected persisted mate half in bookmark-spreads to remain on disk")
	}
}

func TestBookmarkSpreadReleaseAllLeavePathsAndZoomCleanup(t *testing.T) {
	b, asked := spreadBookmarks(t)
	b.openBookmarks()
	b.zoomSpread()
	b.tt.Key(0, ui.KeyEscape)
	b.tt.Advance(time.Second)
	b.settle()
	// Re-enter bookmarks so the paired spread is rendered and cached in g.spreads.
	b.showReading()
	b.settle()
	b.click(zh.HistoryTabBookmarks())
	b.pictures()

	g := b.a.bookmarkGallery
	spreadKey := b.key(0, 4, 7)
	waitSpreadCached := func(label string) {
		t.Helper()
		b.until(label, func() bool {
			sp := g.spreads[spreadKey]
			return sp != nil && sp.bmp != nil && sp.bytes > 0
		})
	}
	assertReleased := func(label string) {
		t.Helper()
		if g.spreadBytes != 0 || len(g.spreads) != 0 {
			t.Fatalf("%s: spreadBytes=%d len=%d, want 0/0", label, g.spreadBytes, len(g.spreads))
		}
		if !g.paired[spreadKey] || !g.wide[spreadKey] {
			t.Fatalf("%s: expected paired/wide preserved, got paired=%v wide=%v", label, g.paired[spreadKey], g.wide[spreadKey])
		}
	}
	returnToBookmarks := func(label string) {
		t.Helper()
		askedBefore := asked(8)
		act(func() { b.a.goTo(sectionHistory) })()
		b.pictures()
		waitSpreadCached(label)
		if asked(8) != askedBefore {
			t.Fatalf("%s: expected lossless local rebuild without fetching page 8, asked %d -> %d", label, askedBefore, asked(8))
		}
	}

	waitSpreadCached("initial spread cached")

	// 1. Global search leave (startSearch assigns a.section = sectionSearch directly).
	act(func() {
		b.a.searchInput = "雾港"
		b.a.startSearch()
	})()
	b.settle()
	assertReleased("startSearch")
	askedBefore := asked(8)
	act(func() { b.a.clearSearch() })()
	b.pictures()
	waitSpreadCached("rebuilt after clearSearch")
	if asked(8) != askedBefore {
		t.Fatalf("after clearSearch: expected 0 extra fetches for page 8, got %d -> %d", askedBefore, asked(8))
	}

	// 2. Direct sectionSettings assignment (TouchBar / trackpanel shortcut path).
	act(func() { b.a.section = sectionSettings })()
	b.settle()
	assertReleased("direct sectionSettings")
	returnToBookmarks("rebuilt after direct sectionSettings")

	// 3. Shelf settings entry (shelfmenu.go: openShelfSettings assigns a.section = sectionSettings).
	act(func() { b.a.openShelfSettings() })()
	b.settle()
	assertReleased("openShelfSettings")
	returnToBookmarks("rebuilt after openShelfSettings")

	// 4. Leaving sectionHistory from a detail page opened from bookmarks (e.g. trackpanel -> sectionSettings).
	it, ok := b.a.buildBookmarkPage(b.a.history).item(0, 0)
	if !ok {
		t.Fatal("expected bookmark item (0, 0)")
	}
	act(func() { b.a.openDetailFrom(b.a.bookmarkManga(it), sectionHistory) })()
	b.settle()
	// While on detail hosted by sectionHistory, bookmarksOpen() is still true.
	if !b.a.bookmarksOpen() {
		t.Fatal("expected bookmarksOpen() to stay true while viewing detail from bookmarks")
	}
	act(func() { b.a.section, b.a.settingsTab = sectionSettings, "tracking" })()
	b.settle()
	assertReleased("detail hosted on sectionHistory -> sectionSettings")
	returnToBookmarks("rebuilt after detail -> sectionSettings")

	// 5. Leaving directly while bookmark zoom overlay is open (marks.zoom != nil):
	// zoomView.onCleanup must clear marks.zoom and release the zoomed spread bitmap.
	b.zoomSpread()
	b.settle()
	if b.a.history.marks.zoom == nil {
		t.Fatal("expected bookmark zoom to be active before leaving")
	}
	act(func() { b.a.goTo(sectionLib) })()
	b.settle()
	if b.a.history.marks.zoom != nil {
		t.Fatal("expected zoomView cleanup to clear marks.zoom on leave")
	}
	assertReleased("leave from active zoom via goTo")
	returnToBookmarks("rebuilt after zoom leave via goTo")

	// 6. Leaving from active zoom via direct search (startSearch).
	b.zoomSpread()
	b.settle()
	act(func() {
		b.a.searchInput = "灯塔"
		b.a.startSearch()
	})()
	b.settle()
	if b.a.history.marks.zoom != nil {
		t.Fatal("expected zoomView cleanup to clear marks.zoom on startSearch")
	}
	assertReleased("leave from active zoom via startSearch")
	act(func() { b.a.clearSearch() })()
	b.pictures()
	waitSpreadCached("rebuilt after zoom leave via startSearch")

	// 7. Rapid leave and re-entry before/across frames must not let stale view cleanup clear the new view.
	askedBefore = asked(8)
	act(func() {
		b.a.section = sectionSettings
		b.a.section = sectionHistory
	})()
	b.settle()
	if sp := g.spreads[spreadKey]; sp == nil || sp.bmp == nil || g.spreadBytes <= 0 {
		t.Fatalf("same-frame rapid leave/re-entry cleared active spread: sp=%v spreadBytes=%d", sp, g.spreadBytes)
	}
	// Also test leave + 1 frame + immediate re-entry (mounts new historyView cleanly and rebuilds locally).
	act(func() { b.a.section = sectionSettings })()
	b.tt.Frame()
	act(func() { b.a.section = sectionHistory })()
	b.pictures()
	waitSpreadCached("rebuilt after 1-frame leave/re-entry")
	if asked(8) != askedBefore {
		t.Fatalf("rapid leave/re-entry triggered extra network fetch: %d -> %d", askedBefore, asked(8))
	}

	// 8. Account switch / resetBookmarkGallery cancels probes and resets gallery cleanly.
	var resetCanceled bool
	probeKey := bookmarkmedia.Key{MangaID: 77, ChapterID: 777, Page: 0}
	g.spreads[probeKey] = &bookmarkSpread{
		it:     BookmarkGalleryItem{Key: probeKey},
		rtl:    true,
		asking: true,
		cancel: func() { resetCanceled = true },
	}
	act(func() {
		b.a.resetBookmarkGallery()
		if b.a.bookmarkGallery != nil {
			t.Fatal("expected resetBookmarkGallery to clear bookmarkGallery immediately")
		}
	})()
	b.settle()
	if !resetCanceled {
		t.Fatal("expected resetBookmarkGallery to cancel in-flight spread probes")
	}
	if g.spreadBytes != 0 || len(g.spreads) != 0 {
		t.Fatalf("expected old gallery spreads cleared after reset, got bytes=%d len=%d", g.spreadBytes, len(g.spreads))
	}
	if b.a.bookmarkGallery == g {
		t.Fatal("expected resetBookmarkGallery not to reuse old bookmarkGallery instance")
	}
}

func TestBookmarkSpreadInFlightAskingProtectedAndDeferredRelease(t *testing.T) {
	t.Run("leave_during_asking_cancels_and_releases_immediately", func(t *testing.T) {
		b, asked := spreadBookmarks(t)
		b.openBookmarks()

		hold := make(chan struct{})
		release := sync.OnceFunc(func() { close(hold) })
		t.Cleanup(release)
		b.mu.Lock()
		b.hold = hold
		b.mu.Unlock()

		spreadKey := b.key(0, 4, 7)
		g := b.a.bookmarkGallery

		// Open zoom to trigger findBookmarkSpread(..., fetch=true, done!=nil) with sp.asking == true.
		b.click(b.label("雾港灯塔", 4, 7))
		b.until("asking in flight", func() bool {
			sp := g.spreads[spreadKey]
			return b.a.history.marks.zoom != nil && sp != nil && sp.asking && sp.cancel != nil
		})
		// Also seed an idle in-flight probe (sp.cancel != nil, sp.asking == false) that must be canceled on leave.
		idleKey := bookmarkmedia.Key{MangaID: 88, ChapterID: 888, Page: 1}
		var idleCanceled bool
		g.spreads[idleKey] = &bookmarkSpread{
			it:     BookmarkGalleryItem{Key: idleKey},
			rtl:    true,
			cancel: func() { idleCanceled = true },
		}

		// Leave bookmarks while asking is in flight.
		act(func() {
			b.a.searchInput = "雾港"
			b.a.startSearch()
		})()
		b.tt.Frame()

		if err := b.drainWithin("leave cancels asking spread", func() bool {
			return b.a.inflight.Load() == 0 && len(g.spreads) == 0 && g.spreadBytes == 0
		}, 2*time.Second); err != nil {
			t.Fatalf("expected asking spread to cancel and release immediately on leave: %v", err)
		}
		if !idleCanceled {
			t.Fatal("expected idle in-flight probe (asking=false) to be canceled on leave")
		}
		if g.spreads[idleKey] != nil {
			t.Fatal("expected idle in-flight probe entry to be removed on leave")
		}
		if b.a.history.marks.zoom != nil {
			t.Fatal("expected zoomView cleanup to clear marks.zoom on leave")
		}

		// Unblocking the server must not persist any mate half for the canceled request.
		release()
		b.settle()
		if asked(6)+asked(8) != 0 {
			t.Fatalf("expected 0 completed neighbor fetches after leave cancel, got p6=%d p8=%d", asked(6), asked(8))
		}
		if b.mate(0, 4, 8) {
			t.Fatal("expected canceled leave not to write mate half to disk")
		}
	})

	t.Run("reenter_after_leave_cancel_refetches_on_zoom", func(t *testing.T) {
		b, _ := spreadBookmarks(t)
		b.openBookmarks()

		hold := make(chan struct{})
		release := sync.OnceFunc(func() { close(hold) })
		t.Cleanup(release)
		b.mu.Lock()
		b.hold = hold
		b.mu.Unlock()

		spreadKey := b.key(0, 4, 7)
		g := b.a.bookmarkGallery

		b.click(b.label("雾港灯塔", 4, 7))
		b.until("asking in flight", func() bool {
			sp := g.spreads[spreadKey]
			return sp != nil && sp.asking && sp.cancel != nil
		})

		// Leave bookmarks while asking is in flight, then re-enter and click the bookmark again.
		act(func() { b.a.section = sectionSettings })()
		b.tt.Frame()
		if err := b.drainWithin("leave cancels inflight", func() bool {
			return b.a.inflight.Load() == 0 && len(g.spreads) == 0
		}, 2*time.Second); err != nil {
			t.Fatalf("expected leave to cancel inflight spread fetch: %v", err)
		}
		act(func() { b.a.section = sectionHistory })()
		b.settle()

		release()
		b.click(b.label("雾港灯塔", 4, 7))
		b.until("spread unfolded on re-entry zoom", func() bool {
			sp := g.spreads[spreadKey]
			return b.a.history.marks.zoom != nil && b.a.history.marks.zoom.spread != nil && sp != nil && !sp.asking && sp.bmp != nil && g.spreadBytes > 0
		})
	})
}

type fetchCancelSpy struct {
	backend.Conn
	backend.PageBookmarks
	canceled  atomic.Int32
	completed atomic.Int32
}

func (s *fetchCancelSpy) Fetch(ctx context.Context, path string) ([]byte, error) {
	data, err := s.Conn.Fetch(ctx, path)
	if errors.Is(err, context.Canceled) {
		s.canceled.Add(1)
	} else if err == nil {
		s.completed.Add(1)
	}
	return data, err
}

func TestBookmarkZoomCancelSpreadFetch(t *testing.T) {
	setup := func(t *testing.T) (b *bookmarkHarness, asked func(int) int, spy *fetchCancelSpy, hold chan struct{}, release func(), sentinelPath, sentinelData string) {
		t.Helper()
		b, asked = spreadBookmarks(t)

		// Seed offline directory sentinel to verify cancellation never touches OfflineDir.
		offlineDir := filepath.Join(t.TempDir(), "offline")
		if err := os.MkdirAll(offlineDir, 0o755); err != nil {
			t.Fatal(err)
		}
		sentinelPath = filepath.Join(offlineDir, "sentinel.txt")
		sentinelData = "keep-offline-copy-intact"
		if err := os.WriteFile(sentinelPath, []byte(sentinelData), 0o600); err != nil {
			t.Fatal(err)
		}
		b.a.cfg.OfflineDir = offlineDir

		b.openBookmarks()

		spy = &fetchCancelSpy{
			Conn:          b.a.conn,
			PageBookmarks: b.a.conn.(backend.PageBookmarks),
		}
		b.a.conn = spy

		hold = make(chan struct{})
		release = sync.OnceFunc(func() { close(hold) })
		t.Cleanup(release)
		b.mu.Lock()
		b.hold = hold
		b.mu.Unlock()
		return
	}

	assertOfflineIntact := func(t *testing.T, sentinelPath, sentinelData string) {
		t.Helper()
		got, err := os.ReadFile(sentinelPath)
		if err != nil || string(got) != sentinelData {
			t.Fatalf("offline sentinel changed or missing: data=%q err=%v", string(got), err)
		}
	}

	t.Run("close_zoom_cancels_inflight_spread_and_full_decode", func(t *testing.T) {
		b, asked, spy, _, release, sentinelPath, sentinelData := setup(t)
		spreadKey := b.key(0, 4, 7)
		g := b.a.bookmarkGallery

		baseGoroutines := runtime.NumGoroutine()
		b.click(b.label("雾港灯塔", 4, 7))
		b.until("spread asking in flight", func() bool {
			sp := g.spreads[spreadKey]
			return b.a.history.marks.zoom != nil && sp != nil && sp.asking && sp.cancel != nil && b.heldImages.Load() >= 2
		})

		// Close zoom while remote neighbor fetches are still blocked on hold.
		closeStart := time.Now()
		b.tt.Key(0, ui.KeyEscape)
		b.tt.Advance(time.Second)
		b.tt.Frame()

		drainErr := b.drainWithin("close zoom cancels inflight", func() bool {
			return b.a.inflight.Load() == 0 && spy.canceled.Load() >= 2 && b.canceledImages.Load() >= 2
		}, 2*time.Second)
		drainElapsed := time.Since(closeStart)

		sp := g.spreads[spreadKey]
		stillAsking := sp != nil && sp.asking
		inflightAfter := b.a.inflight.Load()
		slotsUsed := len(g.spreadSlots)
		goroutinesAfter := runtime.NumGoroutine()

		t.Logf("metrics[close_zoom]: stillAsking=%v inflight=%d slotsUsed=%d canceled=%d completed=%d asked6=%d asked8=%d mateOnDisk=%v drainElapsed=%v goroutines=%d->%d",
			stillAsking, inflightAfter, slotsUsed, spy.canceled.Load(), spy.completed.Load(), asked(6), asked(8), b.mate(0, 4, 8), drainElapsed, baseGoroutines, goroutinesAfter)

		if drainErr != nil {
			t.Fatalf("expected inflight to drain and fetches to cancel on close zoom: %v (stillAsking=%v inflight=%d canceled=%d completed=%d)",
				drainErr, stillAsking, inflightAfter, spy.canceled.Load(), spy.completed.Load())
		}
		if stillAsking {
			t.Fatal("expected sp.asking to be false immediately after closing zoom")
		}
		if slotsUsed != 0 {
			t.Fatalf("expected spreadSlots to be empty, got %d", slotsUsed)
		}
		if spy.completed.Load() != 0 {
			t.Fatalf("expected 0 completed remote fetches after close, got %d", spy.completed.Load())
		}

		// Release hold and verify no stale write lands in bookmark-spreads/.
		release()
		b.settle()
		if b.mate(0, 4, 8) || b.mate(0, 4, 6) {
			t.Fatal("expected no mate written to bookmark-spreads/ after canceled zoom")
		}
		if asked(6)+asked(8) != 0 {
			t.Fatalf("expected 0 server image completions after cancel, got p6=%d p8=%d", asked(6), asked(8))
		}
		assertOfflineIntact(t, sentinelPath, sentinelData)
	})

	t.Run("leave_bookmarks_cancels_inflight_spread", func(t *testing.T) {
		b, asked, spy, _, release, sentinelPath, sentinelData := setup(t)
		spreadKey := b.key(0, 4, 7)
		g := b.a.bookmarkGallery

		baseGoroutines := runtime.NumGoroutine()
		b.click(b.label("雾港灯塔", 4, 7))
		b.until("spread asking in flight", func() bool {
			sp := g.spreads[spreadKey]
			return b.a.history.marks.zoom != nil && sp != nil && sp.asking && sp.cancel != nil && b.heldImages.Load() >= 2
		})

		// Leave bookmarks directly while zoom is open and spread fetch is in flight.
		leaveStart := time.Now()
		act(func() { b.a.goTo(sectionLib) })()
		b.tt.Frame()

		drainErr := b.drainWithin("leave bookmarks cancels inflight", func() bool {
			return b.a.inflight.Load() == 0 && spy.canceled.Load() >= 2 && b.canceledImages.Load() >= 2
		}, 2*time.Second)
		drainElapsed := time.Since(leaveStart)

		sp := g.spreads[spreadKey]
		stillAsking := sp != nil && sp.asking
		spreadsLen := len(g.spreads)
		inflightAfter := b.a.inflight.Load()
		slotsUsed := len(g.spreadSlots)
		goroutinesAfter := runtime.NumGoroutine()

		t.Logf("metrics[leave_bookmarks]: stillAsking=%v spreadsLen=%d inflight=%d slotsUsed=%d canceled=%d completed=%d asked6=%d asked8=%d mateOnDisk=%v drainElapsed=%v goroutines=%d->%d",
			stillAsking, spreadsLen, inflightAfter, slotsUsed, spy.canceled.Load(), spy.completed.Load(), asked(6), asked(8), b.mate(0, 4, 8), drainElapsed, baseGoroutines, goroutinesAfter)

		if drainErr != nil {
			t.Fatalf("expected inflight to drain and fetches to cancel on leave: %v (stillAsking=%v spreadsLen=%d inflight=%d canceled=%d completed=%d)",
				drainErr, stillAsking, spreadsLen, inflightAfter, spy.canceled.Load(), spy.completed.Load())
		}
		if b.a.history.marks.zoom != nil {
			t.Fatal("expected marks.zoom to be cleared on leave")
		}
		if stillAsking || spreadsLen != 0 || g.spreadBytes != 0 {
			t.Fatalf("expected spreads cleared on leave, got asking=%v len=%d bytes=%d", stillAsking, spreadsLen, g.spreadBytes)
		}
		if slotsUsed != 0 {
			t.Fatalf("expected spreadSlots to be empty, got %d", slotsUsed)
		}

		release()
		b.settle()
		if b.mate(0, 4, 8) || b.mate(0, 4, 6) {
			t.Fatal("expected no mate written to bookmark-spreads/ after leave")
		}
		if asked(6)+asked(8) != 0 {
			t.Fatalf("expected 0 server image completions after leave cancel, got p6=%d p8=%d", asked(6), asked(8))
		}
		assertOfflineIntact(t, sentinelPath, sentinelData)
	})

	t.Run("rapid_close_and_reopen_same_bookmark_unfolds_cleanly", func(t *testing.T) {
		b, _, spy, _, release, sentinelPath, sentinelData := setup(t)
		spreadKey := b.key(0, 4, 7)
		g := b.a.bookmarkGallery

		b.click(b.label("雾港灯塔", 4, 7))
		b.until("first asking in flight", func() bool {
			sp := g.spreads[spreadKey]
			return b.a.history.marks.zoom != nil && sp != nil && sp.asking && sp.cancel != nil && b.heldImages.Load() >= 2
		})

		// Close zoom and immediately reopen the same bookmark before stale callbacks can interfere.
		b.tt.Key(0, ui.KeyEscape)
		b.tt.Advance(time.Second)
		b.tt.Frame()
		if err := b.drainWithin("first fetch canceled", func() bool {
			return spy.canceled.Load() >= 2 && b.canceledImages.Load() >= 2
		}, 2*time.Second); err != nil {
			t.Fatalf("expected first fetch to cancel on close: %v", err)
		}

		release()
		b.click(b.label("雾港灯塔", 4, 7))
		b.until("reopened spread unfolded", func() bool {
			z := b.a.history.marks.zoom
			sp := g.spreads[spreadKey]
			return z != nil && z.open && z.spread != nil && sp != nil && !sp.asking && sp.bmp != nil
		})
		if !b.mate(0, 4, 8) {
			t.Fatal("expected reopened spread to persist mate half")
		}
		assertOfflineIntact(t, sentinelPath, sentinelData)
	})

	t.Run("close_zoom_before_initial_local_check_recovers_tile", func(t *testing.T) {
		b, _ := spreadBookmarks(t)
		spreadKey := b.key(0, 4, 7)

		// Connect and open History first, then occupy both spreadSlots before switching to Bookmarks
		// so page 8's initial local comparison is queued with checked=false when zoom is opened and closed.
		b.openHistory()
		g := b.a.ensureBookmarkGallery()
		g.spreads = map[bookmarkmedia.Key]*bookmarkSpread{}
		g.spreadSlots = make(chan struct{}, bookmarkSpreadWorkers)
		g.spreadSlots <- struct{}{}
		g.spreadSlots <- struct{}{}
		releasedSlots := false
		releaseSlots := func() {
			if !releasedSlots {
				releasedSlots = true
				<-g.spreadSlots
				<-g.spreadSlots
			}
		}
		t.Cleanup(releaseSlots)

		b.click(zh.HistoryTabBookmarks())
		b.pictures()
		b.until("initial local spread check queued", func() bool {
			sp := g.spreads[spreadKey]
			return sp != nil && !sp.checked && !sp.asking && sp.cancel != nil
		})
		item := g.spreads[spreadKey].it

		// Open zoom before the initial local comparison completes, then close with Esc.
		b.click(b.label("雾港灯塔", 4, 7))
		b.until("zoom asking while still unchecked", func() bool {
			sp := g.spreads[spreadKey]
			return b.a.history.marks.zoom != nil && sp != nil && sp.asking && !sp.checked
		})

		b.tt.Key(0, ui.KeyEscape)
		b.tt.Advance(time.Second)
		b.tt.Frame()

		// Free the occupied slots and verify the tile finishes local comparison instead of staying in loading forever.
		releaseSlots()

		if err := b.drainWithin("unchecked spread recovers via local check", func() bool {
			bmp, loading := b.a.bookmarkItemThumb(item)
			sp := g.spreads[spreadKey]
			return bmp != nil && !loading && sp != nil && sp.checked && !sp.asking && sp.cancel == nil
		}, 2*time.Second); err != nil {
			sp := g.spreads[spreadKey]
			bmp, loading := b.a.bookmarkItemThumb(item)
			t.Fatalf("expected unchecked spread entry to recover after zoom cancel: %v (sp=%+v bmp=%v loading=%v)", err, sp, bmp != nil, loading)
		}

		// Sibling check: if an entry was already checked (with an existing result), canceling zoom must preserve it.
		b.zoomSpread()
		existingBmp := g.spreads[spreadKey].bmp
		if existingBmp == nil || !g.spreads[spreadKey].checked {
			t.Fatal("expected spread entry to be checked with bitmap after zoomSpread")
		}
		b.tt.Key(0, ui.KeyEscape)
		b.settle()
		if sp := g.spreads[spreadKey]; sp == nil || !sp.checked || sp.bmp != existingBmp {
			t.Fatalf("expected already-checked spread result to be preserved after zoom close, got %+v", sp)
		}
	})
}
