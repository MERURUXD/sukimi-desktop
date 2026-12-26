package app

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/egoist/mygo/ui"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	row := make([]byte, w*4)
	for x := range w {
		row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = 200, 40, 40, 255
	}
	for y := range h {
		copy(img.Pix[y*img.Stride:], row)
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMakeCoverShrinksLargeCovers(t *testing.T) {
	c, err := makeCover(pngOf(t, 720, 1080), 320)
	if err != nil {
		t.Fatal(err)
	}
	tinted, pal := c.tinted, c.palette
	if w, h := c.bmp.Size(); w != 320 || h != 480 || c.size != 4*320*480 {
		t.Errorf("Resized to %d×%d, %d bytes; want 320×480", w, h, c.size)
	}
	if !tinted || !pal.ok {
		t.Errorf("Red cover yielded no dominant tint or four-color palette: tinted=%v pal=%v", tinted, pal.ok)
	}
	var sum float32
	for _, w := range pal.weights {
		sum += w
	}
	if sum < 0.99 || sum > 1.01 {
		t.Errorf("Four-color palette weights sum to %v, want approximately 1", sum)
	}
	c, err = makeCover(pngOf(t, 30, 40), 320)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := c.bmp.Size(); w != 30 || h != 40 {
		t.Errorf("Small image was resized to %d×%d", w, h)
	}
	c, err = makeCover(pngOf(t, 400, 4000), 320)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := c.bmp.Size(); h != 640 || w != 64 {
		t.Errorf("Tall image was resized to %d×%d, want 64×640", w, h)
	}
	if _, err := makeCover([]byte("不是图"), 320); err == nil {
		t.Error("Invalid data produced no error")
	}
}

// MyGO decodes EXIF orientation and scales the cover to the height limit.
func TestCoverWithExifOrientation(t *testing.T) {
	data := jpegWithOrientation(t, 8, 8, 6)
	if c, err := makeCover(data, 4); err != nil || c.bmp == nil {
		t.Errorf("Image with an orientation tag failed to decode: %v", err)
	}
	c, err := makeCover(data, 2)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := c.bmp.Size(); max(w, h) > 4 || c.size != 4*w*h {
		t.Errorf("Cover decoded by mygo was not resized to the height limit: %d×%d, %d bytes accounted for", w, h, c.size)
	}
}

func TestTrimCoversDropsLeastRecentlyShown(t *testing.T) {
	a := newApp(&config{}, nil, func(fn func()) { fn() })
	t.Cleanup(a.stop)
	a.now = time.Unix(1000, 0)
	one := func() *ui.Bitmap { return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1))) }
	old, mid, fresh := &manga{id: 1, image: one(), requested: true}, &manga{id: 2, image: one(), requested: true}, &manga{id: 3, image: one(), requested: true}
	a.mangas = []*manga{old, mid}
	a.strays = map[int]*manga{3: fresh}
	a.coverLanded(old.image, coverBudget/2)
	a.now = a.now.Add(time.Minute)
	a.coverLanded(mid.image, coverBudget/4)
	a.wantCover(old)
	if old.image == nil || mid.image == nil {
		t.Fatal("Cover was evicted before reaching the cache limit")
	}
	a.now = a.now.Add(time.Minute)
	a.wantCover(mid)
	a.coverLanded(fresh.image, coverBudget/2)
	if old.image != nil || old.requested {
		t.Error("Least recently displayed cover was not evicted or could not be fetched again after eviction")
	}
	if mid.image == nil || fresh.image == nil {
		t.Error("Recently displayed cover was evicted")
	}
	if want := coverBudget/4 + coverBudget/2; a.coverBytes != want || len(a.covers) != 2 {
		t.Errorf("Cache accounts for %d bytes and %d covers, want %d bytes and 2 covers", a.coverBytes, len(a.covers), want)
	}
}

func TestWorkCardCoverRemainsAccountedUntilEvicted(t *testing.T) {
	one := func() *ui.Bitmap { return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1))) }
	shared, replacement, recent := one(), one(), one()
	source := &manga{id: 1, image: shared}
	card := &manga{id: 1, work: &shelfWork{}, image: shared, requested: true}
	newManga := &manga{id: 3, image: recent}
	a := &app{
		now: time.Unix(1000, 0), mangas: []*manga{source},
		shelfWorks: map[int]*manga{1: card, 2: card}, strays: map[int]*manga{3: newManga},
	}
	a.coverLanded(shared, coverBudget/2)
	a.now = a.now.Add(time.Minute)
	a.replaceCover(source, replacement, coverBudget/4)
	if a.covers[shared] == nil || card.image != shared || a.coverBytes != coverBudget*3/4 {
		t.Fatalf("Shared cover still in use by the work card should count toward the cache: %d bytes, %d covers", a.coverBytes, len(a.covers))
	}
	a.coverLanded(recent, coverBudget/2)
	if card.image != nil || card.requested || a.covers[shared] != nil {
		t.Fatal("Work card's old cover was not reclaimed or could not be requested again")
	}
	if source.image != replacement || newManga.image != recent || a.coverBytes != coverBudget*3/4 {
		t.Fatalf("New cover should be retained: %d bytes, %d covers", a.coverBytes, len(a.covers))
	}
}

// Replacing a cover must subtract the old bitmap's bytes.
func TestCoverReplaceDropsOldBytes(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 1
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 1 })
	h.until("cover", h.coversLoaded)

	m := h.a.visible[0]
	first := m.image
	if first == nil {
		t.Fatal("First cover is missing")
	}

	// Replace the bitmap for this manga with one of a different size and byte count.
	c, err := makeCover(pngOf(t, 120, 160), 120)
	if err != nil {
		t.Fatal(err)
	}
	big, bigBytes := c.bmp, c.size
	h.a.replaceCover(m, big, bigBytes)
	if m.image != big {
		t.Fatal("Cover was not replaced")
	}
	if _, ok := h.a.covers[first]; ok {
		t.Fatal("Old bitmap remains in the cache accounting")
	}
	if h.a.coverBytes != bigBytes {
		t.Fatalf("Cache accounts for %d bytes after replacement, want %d for only the new image (old image bytes were not deducted)", h.a.coverBytes, bigBytes)
	}

	// Replace it again; the accounting should still include only the current bitmap.
	c, err = makeCover(pngOf(t, 120, 160), 120)
	if err != nil {
		t.Fatal(err)
	}
	again, againBytes := c.bmp, c.size
	h.a.replaceCover(m, again, againBytes)
	if h.a.coverBytes != againBytes {
		t.Fatalf("Cache accounts for %d bytes after the second replacement, want %d", h.a.coverBytes, againBytes)
	}
	if len(h.a.covers) != 1 {
		t.Fatalf("Cache should account for 1 cover, got %d", len(h.a.covers))
	}
}

// trimCovers drops unreferenced entries before considering older covers for budget eviction. The referenced cover in this fixture stays.
func TestTrimCoversDropsUnreferencedEntries(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 1
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 1 })
	h.until("cover", h.coversLoaded)

	m := h.a.visible[0]
	c, err := makeCover(pngOf(t, 120, 160), 120)
	if err != nil {
		t.Fatal(err)
	}
	orphan := c.bmp
	// Seed an entry without a manga reference, such as an old cover whose discarded manga no longer references it.
	h.a.covers[orphan] = &coverUse{seen: h.a.now.Add(-2 * coverKeep), bytes: 4096}
	h.a.coverBytes += 4096
	before := h.a.coverBytes

	h.a.now = h.a.now.Add(2 * coverKeep)
	h.a.trimCovers()
	if _, ok := h.a.covers[orphan]; ok {
		t.Fatal("Unreferenced entry was not removed from the accounts")
	}
	if h.a.coverBytes != before-4096 {
		t.Fatalf("Cache accounts for %d bytes, want %d (4096 unreferenced bytes were not deducted)", h.a.coverBytes, before-4096)
	}
	if m.image == nil {
		t.Fatal("Cover still in use was incorrectly evicted")
	}
}

func snapshotDirFiles(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	out := map[string][32]byte{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = sha256.Sum256(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func assertDirFilesUnchanged(t *testing.T, root string, before map[string][32]byte) {
	t.Helper()
	after := snapshotDirFiles(t, root)
	if len(after) != len(before) {
		t.Fatalf("offline directory file count changed: before=%d after=%d", len(before), len(after))
	}
	for rel, want := range before {
		got, ok := after[rel]
		if !ok {
			t.Fatalf("offline file missing after cover trim/reload: %s", rel)
		}
		if got != want {
			t.Fatalf("offline file content changed after cover trim/reload: %s", rel)
		}
	}
}

func seedOfflineStoreWithCovers(t *testing.T, count int, coverPNG []byte) (string, *offline.Store) {
	t.Helper()
	root := t.TempDir()
	st, err := offline.Open(root, suwayomiAccount("https://offline-cover.example"), "https://offline-cover.example")
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= count; i++ {
		meta := offline.Manga{
			ID:     i,
			Title:  fmt.Sprintf("虚构离线作品 %d", i),
			Author: "虚构作者",
			Chapters: []offline.Chapter{
				{ID: i*100 + 1, Order: 1, Name: "第 1 话", Pages: 1, SavedAt: 1700000000 + int64(i)},
			},
		}
		if err := st.PutManga(meta, 1700000000+int64(i)); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveCover(i, coverPNG); err != nil {
			t.Fatal(err)
		}
		// Place a synthetic .cbz chapter file alongside persisted covers to verify zero disk mutation.
		cbzPath := filepath.Join(root, fmt.Sprintf("synthetic-%03d.cbz", i))
		if err := os.WriteFile(cbzPath, []byte(fmt.Sprintf("synthetic-cbz-%d", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, st
}

func TestTrimCoversEvictsOfflineShelfAndOpenDetail(t *testing.T) {
	const (
		workCount = 220
		coverW    = 384
		coverH    = 768
		coverSize = 4 * coverW * coverH // 1.125 MiB per cover; 220 works = 247.50 MiB > 192 MiB budget
	)
	// Use a small valid PNG on disk; eviction accounting uses coverSize explicitly while reload still decodes a real cover.
	coverPNG := pngOf(t, 16, 16)
	root, st := seedOfflineStoreWithCovers(t, workCount, coverPNG)
	beforeFiles := snapshotDirFiles(t, root)

	var (
		postMu sync.Mutex
		posts  []func()
	)
	drainPosts := func() {
		for {
			postMu.Lock()
			if len(posts) == 0 {
				postMu.Unlock()
				return
			}
			batch := posts
			posts = nil
			postMu.Unlock()
			for _, fn := range batch {
				fn()
			}
		}
	}

	a := newApp(&config{}, nil, func(fn func()) {
		postMu.Lock()
		posts = append(posts, fn)
		postMu.Unlock()
	})
	t.Cleanup(func() {
		a.stop()
		a.coverWork.Wait()
		drainPosts()
	})
	a.now = time.Unix(1000, 0)
	a.showOffline(st, nil)

	// Wait for any legacy eager loads (if present on unpatched code) so we can deterministically populate bitmaps.
	deadline := time.Now().Add(5 * time.Second)
	for a.inflight.Load() > 0 && time.Now().Before(deadline) {
		drainPosts()
		time.Sleep(5 * time.Millisecond)
	}
	drainPosts()

	if len(a.off.shelf) != workCount {
		t.Fatalf("offline shelf has %d works, want %d", len(a.off.shelf), workCount)
	}

	// Populate all 220 shelf works with distinct bitmaps (1.125 MiB each, 247.50 MiB total) within coverKeep.
	one := func() *ui.Bitmap { return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1))) }
	for i := range a.off.shelf {
		m := a.off.shelf[i].m
		m.requested = true
		a.now = time.Unix(1000, 0).Add(time.Duration(i) * time.Millisecond)
		a.replaceCover(m, one(), coverSize)
	}
	// Also attach an independent offline open detail with a distinct oldest bitmap to ensure a.off.open is tracked.
	openManga := &manga{id: 9999, title: "虚构离线详情", requested: true}
	a.off.open = &detail{m: openManga}
	openBmp := one()
	a.covers[openBmp] = &coverUse{seen: time.Unix(999, 0), bytes: coverSize}
	a.coverBytes += coverSize
	openManga.image = openBmp

	// Advance past coverKeep and trim.
	a.now = time.Unix(1000, 0).Add(coverKeep + 10*time.Second)
	a.trimCovers()

	var retainedCount, evictedCount, retainedBytes int
	var evictedWork *manga
	for _, w := range a.off.shelf {
		if w.m.image != nil {
			retainedCount++
			retainedBytes += coverSize
		} else {
			evictedCount++
			if evictedWork == nil {
				evictedWork = w.m
			}
		}
	}
	if a.off.open.m.image != nil {
		retainedCount++
		retainedBytes += coverSize
	} else {
		evictedCount++
	}
	t.Logf("offline trim metrics: total=%d evicted=%d retained=%d retainedBytes=%.2f MiB coverBytes=%.2f MiB budget3/4=%.2f MiB",
		workCount+1, evictedCount, retainedCount,
		float64(retainedBytes)/(1<<20), float64(a.coverBytes)/(1<<20), float64(coverBudget*3/4)/(1<<20))

	if evictedCount == 0 {
		t.Fatalf("expected offline covers to be evicted when over budget, evicted=0 retainedBytes=%.2f MiB", float64(retainedBytes)/(1<<20))
	}
	if a.off.open.m.image != nil || a.off.open.m.requested {
		t.Fatalf("oldest offline open detail cover was not evicted or requested flag not reset: image=%v requested=%v", a.off.open.m.image != nil, a.off.open.m.requested)
	}
	if retainedBytes > coverBudget*3/4 {
		t.Fatalf("retained offline cover bytes %.2f MiB exceed coverBudget*3/4 (%.2f MiB)", float64(retainedBytes)/(1<<20), float64(coverBudget*3/4)/(1<<20))
	}
	if a.coverBytes != retainedBytes {
		t.Fatalf("a.coverBytes=%d does not match actual retained offline bytes=%d", a.coverBytes, retainedBytes)
	}
	if evictedWork == nil {
		t.Fatal("expected at least one evicted offline shelf work")
	}
	if evictedWork.requested {
		t.Fatal("evicted offline shelf work must reset requested=false so it can reload on demand")
	}
	if a.coverLoading(evictedWork) {
		t.Fatal("coverLoading should be false for an evicted offline cover to keep a static placeholder without shimmer")
	}

	// Re-rendering the evicted work via wantCover must reload its bitmap from st.Cover.
	a.wantCover(evictedWork)
	if !evictedWork.requested {
		t.Fatal("wantCover did not enqueue reload for evicted offline work")
	}
	reloadDeadline := time.Now().Add(3 * time.Second)
	for evictedWork.image == nil && time.Now().Before(reloadDeadline) {
		drainPosts()
		time.Sleep(5 * time.Millisecond)
	}
	drainPosts()
	if evictedWork.image == nil {
		t.Fatal("evicted offline work cover did not reload from offline store")
	}
	if a.coverLoading(evictedWork) {
		t.Fatal("coverLoading should be false once offline cover bitmap has loaded")
	}
	assertDirFilesUnchanged(t, root, beforeFiles)
}

func TestCoverViewOwnersTrackedAcrossAllViews(t *testing.T) {
	one := func() *ui.Bitmap { return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1))) }
	type holder struct {
		name string
		m    *manga
	}
	seedViews := func(a *app) []holder {
		browseOpen := &manga{id: 1001, title: "虚构浏览列表", path: "/c/1001"}
		browsePin := &manga{id: 1002, title: "虚构置顶行", path: "/c/1002"}
		searchHitM := &manga{id: 1003, title: "虚构搜索命中", path: "/c/1003"}
		searchOrderM := &manga{id: 1004, title: "虚构搜索排序", path: "/c/1004"}
		libAddTarget := &manga{id: 1005, title: "虚构入库目标", path: "/c/1005"}
		libAddMatch := &manga{id: 1006, title: "虚构同名匹配", path: "/c/1006"}
		migFrom := &manga{id: 1007, title: "虚构迁移源", path: "/c/1007"}
		migTo := &manga{id: 1008, title: "虚构迁移目标", path: "/c/1008"}
		migSearch := &manga{id: 1009, title: "虚构迁移搜索", path: "/c/1009"}
		batchFrom := &manga{id: 1010, title: "虚构批量源", path: "/c/1010"}
		batchTo := &manga{id: 1011, title: "虚构批量目标", path: "/c/1011"}
		batchHit := &manga{id: 1012, title: "虚构批量候选", path: "/c/1012"}

		a.cfg.PinnedSources = []string{"pin-1"}
		a.browse = &browse{
			open: &sourcePage{items: []*manga{browseOpen}},
			pins: map[string]*pinRow{"pin-1": {items: []*manga{browsePin}}},
		}
		a.search = &search{
			hits:  []*searchHit{{items: []*manga{searchHitM}}},
			order: []*searchHit{{items: []*manga{searchOrderM}}},
		}
		a.libraryAdd = &libraryAddition{
			target:  libAddTarget,
			matches: []*manga{libAddMatch},
		}
		a.migSheet = &migrationSheet{from: migFrom, to: migTo}
		a.migrationSearch = &migrationSearch{hits: []*searchHit{{items: []*manga{migSearch}}}}
		a.batchMig = &batchMigration{items: []*batchItem{{from: batchFrom, to: batchTo, hits: []*manga{batchHit}}}}

		return []holder{
			{"browse.open", browseOpen},
			{"browse.pins", browsePin},
			{"search.hits", searchHitM},
			{"search.order", searchOrderM},
			{"libraryAdd.target", libAddTarget},
			{"libraryAdd.matches", libAddMatch},
			{"migSheet.from", migFrom},
			{"migSheet.to", migTo},
			{"migrationSearch.hits", migSearch},
			{"batchMig.from", batchFrom},
			{"batchMig.to", batchTo},
			{"batchMig.hits", batchHit},
		}
	}

	t.Run("pruneStrays_and_trimCovers_keep_active_and_opaque", func(t *testing.T) {
		a := newApp(&config{}, nil, func(fn func()) { fn() })
		t.Cleanup(a.stop)
		a.now = time.Unix(1_700_000_000, 0)

		holders := seedViews(a)
		const eachSize = 1 << 20 // 1 MiB each; 12 MiB total << 128 MiB budget
		for _, h := range holders {
			if !a.hasCoverManga(h.m) {
				t.Fatalf("%s: hasCoverManga = false, want true", h.name)
			}
			bmp := one()
			h.m.requested, h.m.coverPx = true, 256
			a.replaceCover(h.m, bmp, eachSize)
			a.noteOpaque(decodedCover{bmp: bmp, opaque: true})
		}

		// Seed an unrelated stray so pruneStrays triggers trimCovers().
		a.strays = map[int]*manga{9999: {id: 9999, title: "虚构过期条目"}}
		a.pruneStrays()
		a.trimCovers()

		wantBytes := len(holders) * eachSize
		if a.coverBytes != wantBytes {
			t.Errorf("a.coverBytes = %d, want %d after pruneStrays+trimCovers", a.coverBytes, wantBytes)
		}
		for _, h := range holders {
			if h.m.image == nil {
				t.Errorf("%s: active cover was unexpectedly cleared", h.name)
				continue
			}
			if a.covers[h.m.image] == nil {
				t.Errorf("%s: active cover dropped from a.covers accounting", h.name)
			}
			if !a.coverOpaque(h.m)() {
				t.Errorf("%s: coverOpaque = false, want true", h.name)
			}
		}
	})

	t.Run("over_budget_evicts_and_preserves_retained_opaque", func(t *testing.T) {
		a := newApp(&config{}, nil, func(fn func()) { fn() })
		t.Cleanup(a.stop)
		a.now = time.Unix(1_700_000_000, 0)

		holders := seedViews(a)
		const eachSize = 16 << 20 // 16 MiB each; 12 * 16 = 192 MiB > 128 MiB budget
		for i, h := range holders {
			// Advance only 10ms per cover so all 12 stay within coverKeep during loading.
			a.now = time.Unix(1_700_000_000, 0).Add(time.Duration(i) * 10 * time.Millisecond)
			bmp := one()
			h.m.requested, h.m.coverPx = true, 256
			a.replaceCover(h.m, bmp, eachSize)
			a.noteOpaque(decodedCover{bmp: bmp, opaque: true})
		}

		// Advance past coverKeep and trim.
		a.now = a.now.Add(coverKeep + time.Second)
		a.trimCovers()

		var retained, evicted int
		for _, h := range holders {
			if h.m.image != nil {
				retained++
				if a.covers[h.m.image] == nil {
					t.Errorf("%s: retained cover missing from a.covers", h.name)
				}
				if !a.coverOpaque(h.m)() {
					t.Errorf("%s: retained cover lost coverOpaque=true", h.name)
				}
			} else {
				evicted++
				if h.m.requested || h.m.coverPx != 0 {
					t.Errorf("%s: evicted cover did not reset requested=%v coverPx=%d", h.name, h.m.requested, h.m.coverPx)
				}
			}
		}
		if evicted == 0 {
			t.Fatalf("expected old covers to be evicted over budget, got evicted=0 retained=%d", retained)
		}
		if a.coverBytes > coverBudget*3/4 {
			t.Errorf("a.coverBytes = %d, want <= %d (coverBudget*3/4)", a.coverBytes, coverBudget*3/4)
		}
		if want := retained * eachSize; a.coverBytes != want {
			t.Errorf("a.coverBytes = %d, want %d (%d retained * %d)", a.coverBytes, want, retained, eachSize)
		}
	})

	t.Run("replaceCover_recognizes_shared_bitmap_owner", func(t *testing.T) {
		const (
			sharedSize = 2 << 20
			newSize    = 1 << 20
		)
		cases := []struct {
			name string
			set  func(a *app, other *manga)
		}{
			{"browse.open", func(a *app, o *manga) { a.browse = &browse{open: &sourcePage{items: []*manga{o}}} }},
			{"browse.pins", func(a *app, o *manga) {
				a.cfg.PinnedSources = []string{"p"}
				a.browse = &browse{pins: map[string]*pinRow{"p": {items: []*manga{o}}}}
			}},
			{"search.hits", func(a *app, o *manga) { a.search = &search{hits: []*searchHit{{items: []*manga{o}}}} }},
			{"search.order", func(a *app, o *manga) { a.search = &search{order: []*searchHit{{items: []*manga{o}}}} }},
			{"libraryAdd.target", func(a *app, o *manga) { a.libraryAdd = &libraryAddition{target: o} }},
			{"libraryAdd.matches", func(a *app, o *manga) { a.libraryAdd = &libraryAddition{matches: []*manga{o}} }},
			{"migSheet.from", func(a *app, o *manga) { a.migSheet = &migrationSheet{from: o} }},
			{"migSheet.to", func(a *app, o *manga) { a.migSheet = &migrationSheet{to: o} }},
			{"migrationSearch.hits", func(a *app, o *manga) { a.migrationSearch = &migrationSearch{hits: []*searchHit{{items: []*manga{o}}}} }},
			{"batchMig.from", func(a *app, o *manga) { a.batchMig = &batchMigration{items: []*batchItem{{from: o}}} }},
			{"batchMig.to", func(a *app, o *manga) { a.batchMig = &batchMigration{items: []*batchItem{{to: o}}} }},
			{"batchMig.hits", func(a *app, o *manga) { a.batchMig = &batchMigration{items: []*batchItem{{hits: []*manga{o}}}} }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				a := newApp(&config{}, nil, func(fn func()) { fn() })
				t.Cleanup(a.stop)
				a.now = time.Unix(1_700_000_000, 0)

				shared := one()
				lib := &manga{id: 1, title: "虚构书库条目", image: shared}
				other := &manga{id: 2, title: "虚构视图共享条目", image: shared}
				a.mangas = []*manga{lib}
				tc.set(a, other)
				a.coverLanded(shared, sharedSize)
				a.noteOpaque(decodedCover{bmp: shared, opaque: true})

				replacement := one()
				a.replaceCover(lib, replacement, newSize)

				if a.covers[shared] == nil {
					t.Fatalf("%s: shared bitmap was prematurely removed from a.covers", tc.name)
				}
				if want := sharedSize + newSize; a.coverBytes != want {
					t.Fatalf("%s: a.coverBytes = %d, want %d", tc.name, a.coverBytes, want)
				}
				if !a.coverOpaque(other)() {
					t.Errorf("%s: shared bitmap lost coverOpaque=true on remaining holder", tc.name)
				}
			})
		}
	})

	t.Run("nil_entries_safe", func(t *testing.T) {
		a := newApp(&config{}, nil, func(fn func()) { fn() })
		t.Cleanup(a.stop)
		a.now = time.Unix(1_700_000_000, 0)

		a.reader = &reader{d: nil}
		a.cfg.PinnedSources = []string{"nil", "items"}
		a.browse = &browse{
			open: nil,
			pins: map[string]*pinRow{"nil": nil, "items": {items: []*manga{nil}}},
		}
		a.search = &search{
			hits:  []*searchHit{nil, {items: []*manga{nil}}},
			order: []*searchHit{nil, {items: []*manga{nil}}},
		}
		a.libraryAdd = &libraryAddition{target: nil, matches: []*manga{nil}}
		a.migSheet = &migrationSheet{from: nil, to: nil}
		a.migrationSearch = &migrationSearch{hits: []*searchHit{nil, {items: []*manga{nil}}}}
		a.batchMig = &batchMigration{items: []*batchItem{nil, {from: nil, to: nil, hits: []*manga{nil}}}}

		if a.hasCoverManga(&manga{id: 42}) {
			t.Fatal("hasCoverManga returned true for unrelated manga")
		}
		if a.hasCoverOwner(one()) {
			t.Fatal("hasCoverOwner returned true for unowned bitmap")
		}
		a.trimCovers()
	})
}

func TestTrimCoversViewOwnersBudgetEscapeHeap(t *testing.T) {
	const (
		coverCount = 36
		dim        = 1024 // 1024x1024 RGBA = 4 MiB per cover; 36 covers = 144 MiB > 128 MiB budget
		coverSize  = 4 * dim * dim
	)
	a := newApp(&config{}, nil, func(fn func()) { fn() })
	t.Cleanup(a.stop)
	a.now = time.Unix(1_700_000_000, 0)

	warmMS := doubleGC()

	matches := make([]*manga, coverCount)
	a.libraryAdd = &libraryAddition{matches: matches}
	for i := range coverCount {
		m := &manga{id: 5000 + i, title: fmt.Sprintf("虚构同名作品 %d", i), path: fmt.Sprintf("/c/%d", 5000+i), requested: true, coverPx: dim}
		matches[i] = m
		// Keep timestamps within coverKeep while seeding so all 36 load before idle eviction.
		a.now = time.Unix(1_700_000_000, 0).Add(time.Duration(i) * 10 * time.Millisecond)
		img := image.NewRGBA(image.Rect(0, 0, dim, dim))
		bmp := ui.NewBitmap(img)
		a.replaceCover(m, bmp, coverSize)
		a.noteOpaque(decodedCover{bmp: bmp, opaque: true})
	}

	a.now = a.now.Add(coverKeep + time.Second)
	a.trimCovers()
	afterMS := doubleGC()

	var retained, evicted, opaqueCount int
	for _, m := range matches {
		if m.image != nil {
			retained++
			if a.coverOpaque(m)() {
				opaqueCount++
			}
		} else {
			evicted++
		}
	}
	t.Logf("view-owners 144 MiB probe: warmHeap=%d KiB afterHeap=%d KiB delta=%+d KiB coverBytes=%d MiB retained=%d evicted=%d opaque=%d",
		warmMS.HeapAlloc>>10, afterMS.HeapAlloc>>10, (int64(afterMS.HeapAlloc)-int64(warmMS.HeapAlloc))>>10,
		a.coverBytes>>20, retained, evicted, opaqueCount)

	if evicted == 0 {
		t.Fatalf("expected over-budget view covers to be evicted, got evicted=0 retained=%d coverBytes=%d", retained, a.coverBytes)
	}
	if a.coverBytes > coverBudget*3/4 {
		t.Fatalf("a.coverBytes = %d MiB, want <= %d MiB", a.coverBytes>>20, (coverBudget*3/4)>>20)
	}
	if want := retained * coverSize; a.coverBytes != want {
		t.Fatalf("a.coverBytes = %d, want %d (%d retained)", a.coverBytes, want, retained)
	}
	if opaqueCount != retained {
		t.Fatalf("opaque tracked count = %d, want %d (all retained covers)", opaqueCount, retained)
	}
	runtime.KeepAlive(a)
}
