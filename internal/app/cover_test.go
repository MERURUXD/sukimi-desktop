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
