package app

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"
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
	b.click(zh.HistoryTabReading())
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
			b.click(zh.HistoryTabReading())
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
	toggle := func() { act(func() { b.a.togglePageBookmark(r.d, b.chs[0][4], 7) })() }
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
	b.click(zh.HistoryTabReading())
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
	b.click(zh.HistoryTabReading())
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

	// Verify active zoom / asking entries are protected during releaseBookmarkSpreads.
	zoomKey := bookmarkmedia.Key{MangaID: 99, ChapterID: 999, Page: 1}
	askingKey := bookmarkmedia.Key{MangaID: 99, ChapterID: 999, Page: 2}
	b.a.history.marks.zoom = &bookmarkZoom{it: BookmarkGalleryItem{Key: zoomKey}, open: true}
	g.spreads[askingKey].asking = true
	b.a.releaseBookmarkSpreads()
	if g.spreads[zoomKey] == nil || g.spreads[zoomKey].bmp == nil {
		t.Fatal("expected zoomed spread to be protected from releaseBookmarkSpreads")
	}
	if g.spreads[askingKey] == nil || g.spreads[askingKey].bmp == nil {
		t.Fatal("expected asking spread to be protected from releaseBookmarkSpreads")
	}
	if !cancelCalled {
		t.Fatal("expected idle in-flight probe to be canceled on releaseBookmarkSpreads")
	}
	b.a.history.marks.zoom = nil
	g.spreads[askingKey].asking = false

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
