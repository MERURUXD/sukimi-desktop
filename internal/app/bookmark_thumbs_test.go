package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
)

func setupDummyOfflineCBZ(t *testing.T, rig *galleryTestRig) (string, []byte, time.Time) {
	t.Helper()
	offDir := filepath.Join(t.TempDir(), "offline-cbz")
	if err := os.MkdirAll(offDir, 0o755); err != nil {
		t.Fatalf("mkdir offline dir: %v", err)
	}
	cbzPath := filepath.Join(offDir, "chapter-999999.cbz")
	payload := []byte("synthetic-offline-cbz-sentinel-do-not-touch")
	if err := os.WriteFile(cbzPath, payload, 0o644); err != nil {
		t.Fatalf("write dummy cbz: %v", err)
	}
	past := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(cbzPath, past, past); err != nil {
		t.Fatalf("chtimes dummy cbz: %v", err)
	}
	rig.a.cfg.OfflineDir = offDir
	info, err := os.Stat(cbzPath)
	if err != nil {
		t.Fatalf("stat dummy cbz: %v", err)
	}
	return cbzPath, payload, info.ModTime()
}

func assertDummyOfflineCBZUntouched(t *testing.T, cbzPath string, wantPayload []byte, wantMod time.Time) {
	t.Helper()
	info, err := os.Stat(cbzPath)
	if err != nil {
		t.Fatalf("offline cbz unexpectedly missing or unreadable: %v", err)
	}
	if !info.ModTime().Equal(wantMod) {
		t.Fatalf("offline cbz modtime changed: got %v, want %v", info.ModTime(), wantMod)
	}
	got, err := os.ReadFile(cbzPath)
	if err != nil {
		t.Fatalf("read offline cbz: %v", err)
	}
	if !bytes.Equal(got, wantPayload) {
		t.Fatalf("offline cbz content modified")
	}
}

func countCachedChapterURLs(chPages map[int][]string) int {
	total := 0
	for _, urls := range chPages {
		total += len(urls)
	}
	return total
}

func makeSyntheticChapterPages(chID, count int) []string {
	urls := make([]string, count)
	for i := range count {
		urls[i] = fmt.Sprintf("/api/v1/ch/%d/page/%d.png", chID, i)
	}
	return urls
}

func makeThumbDetail(mangaID int, chIDs ...int) *detail {
	chs := make([]chapter, 0, len(chIDs))
	for _, id := range chIDs {
		chs = append(chs, chapter{id: id, name: fmt.Sprintf("Ch %d", id), pages: 50})
	}
	return &detail{
		m:        &manga{id: mangaID, source: "100"},
		sourceID: "100",
		chapters: chs,
	}
}

func TestBookmarkThumbsSuccessBoundsAndEviction(t *testing.T) {
	heavyTest(t)
	const (
		totalChapters = 200
		pagesPerChap  = 50
		mangaID       = 501
	)
	pngBytes := makeGalleryTestPNG(tColor(40, 120, 200))
	conn := newFakeBookmarkConn()
	conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
		return makeSyntheticChapterPages(ch, pagesPerChap), nil
	}
	conn.fetchFn = func(ctx context.Context, path string) ([]byte, error) {
		return pngBytes, nil
	}

	rig := newGalleryTestRig(t, conn)
	cbzPath, cbzPayload, cbzMod := setupDummyOfflineCBZ(t, rig)
	d := makeThumbDetail(mangaID)

	var mBefore, mAfter runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&mBefore)

	for i := range totalChapters {
		chID := 1000 + i
		bm := detailPageMark{
			manga:   d,
			chID:    chID,
			page:    0,
			chPages: pagesPerChap,
			chName:  fmt.Sprintf("Ch %d", chID),
		}
		rig.a.bookmarkThumb(bm)
		if (i+1)%8 == 0 || i == totalChapters-1 {
			rig.waitUntil(fmt.Sprintf("batch up to ch %d settled", chID), func() bool {
				c := rig.a.bmThumbs
				return c != nil && c.inFlight == 0 && len(c.queue) == 0
			})
		}
	}
	rig.a.bmMediaWork.Wait()
	rig.drainOnce()

	runtime.GC()
	runtime.ReadMemStats(&mAfter)

	c := rig.a.bmThumbs
	if c == nil {
		t.Fatalf("expected bmThumbs cache to exist")
	}
	t.Logf("METRIC success_200: entries=%d chPages=%d totalURLs=%d totalBytes=%d heapAllocDelta=%d",
		len(c.entries), len(c.chPages), countCachedChapterURLs(c.chPages), c.totalBytes,
		int64(mAfter.HeapAlloc)-int64(mBefore.HeapAlloc))

	if len(c.entries) > bmThumbMaxEntries {
		t.Errorf("len(c.entries) = %d, want <= %d", len(c.entries), bmThumbMaxEntries)
	}
	if len(c.chPages) > bmThumbMaxEntries {
		t.Errorf("len(c.chPages) = %d, want <= %d", len(c.chPages), bmThumbMaxEntries)
	}

	// Delete a currently cached chapter's bookmark and verify its unreferenced chPages entry is cleaned.
	targetCh := 1000 + totalChapters - 1
	targetKey := bookmarkmedia.Key{MangaID: mangaID, ChapterID: targetCh, Page: 0}
	if c.entries[targetKey] == nil {
		t.Fatalf("expected latest chapter %d to remain cached before deletion", targetCh)
	}
	if len(c.chPages[targetCh]) == 0 {
		t.Fatalf("expected latest chapter %d to have chPages before deletion", targetCh)
	}

	rig.a.deleteBookmarkMediaForPages(mangaID, targetCh, 0)
	rig.a.bmMediaWork.Wait()
	rig.drainOnce()

	if c.entries[targetKey] != nil {
		t.Errorf("expected deleted bookmark key %+v to be evicted from c.entries", targetKey)
	}
	if _, exists := c.chPages[targetCh]; exists {
		t.Errorf("expected unreferenced chapter %d to be pruned from c.chPages after deleteBookmarkMediaForPages", targetCh)
	}

	assertDummyOfflineCBZUntouched(t, cbzPath, cbzPayload, cbzMod)
}

func TestBookmarkThumbsFailureBounds(t *testing.T) {
	const (
		totalChapters = 200
		pagesPerChap  = 50
		mangaID       = 502
	)
	conn := newFakeBookmarkConn()
	conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
		return makeSyntheticChapterPages(ch, pagesPerChap), nil
	}
	conn.fetchFn = func(ctx context.Context, path string) ([]byte, error) {
		return nil, errors.New("synthetic fetch failure")
	}

	rig := newGalleryTestRig(t, conn)
	cbzPath, cbzPayload, cbzMod := setupDummyOfflineCBZ(t, rig)
	d := makeThumbDetail(mangaID)

	for i := range totalChapters {
		chID := 2000 + i
		bm := detailPageMark{
			manga:   d,
			chID:    chID,
			page:    0,
			chPages: pagesPerChap,
			chName:  fmt.Sprintf("Ch %d", chID),
		}
		rig.a.bookmarkThumb(bm)
		if (i+1)%8 == 0 || i == totalChapters-1 {
			rig.waitUntil(fmt.Sprintf("failed batch up to ch %d settled", chID), func() bool {
				c := rig.a.bmThumbs
				return c != nil && c.inFlight == 0 && len(c.queue) == 0
			})
		}
	}
	rig.a.bmMediaWork.Wait()
	rig.drainOnce()

	c := rig.a.bmThumbs
	if c == nil {
		t.Fatalf("expected bmThumbs cache to exist")
	}
	t.Logf("METRIC failure_200: entries=%d failed=%d chPages=%d totalURLs=%d",
		len(c.entries), len(c.failed), len(c.chPages), countCachedChapterURLs(c.chPages))

	if len(c.entries) > bmThumbMaxEntries {
		t.Errorf("len(c.entries) = %d, want <= %d after failure load", len(c.entries), bmThumbMaxEntries)
	}
	if len(c.chPages) > bmThumbMaxEntries {
		t.Errorf("len(c.chPages) = %d, want <= %d after failure load", len(c.chPages), bmThumbMaxEntries)
	}
	if len(c.failed) != totalChapters {
		t.Errorf("len(c.failed) = %d, want %d after failure load", len(c.failed), totalChapters)
	}

	// Clearing failed entries for the manga must also prune unreferenced chPages.
	rig.a.clearFailedBookmarkThumbsForManga(mangaID)
	if len(c.entries) != 0 {
		t.Errorf("expected 0 entries after clearFailedBookmarkThumbsForManga, got %d", len(c.entries))
	}
	if len(c.failed) != 0 {
		t.Errorf("expected 0 failed keys after clearFailedBookmarkThumbsForManga, got %d", len(c.failed))
	}
	if len(c.chPages) != 0 {
		t.Errorf("expected 0 chPages after clearFailedBookmarkThumbsForManga, got %d", len(c.chPages))
	}

	// ensureBookmarkOriginalSaved failure path must also respect bmThumbMaxEntries and prune chPages.
	for i := range bmThumbMaxEntries + 20 {
		chID := 3000 + i
		rig.a.ensureBookmarkOriginalSaved(d, chID, 0)
	}
	rig.a.bmMediaWork.Wait()
	rig.drainOnce()

	if len(c.entries) > bmThumbMaxEntries {
		t.Errorf("ensureBookmarkOriginalSaved failure path: len(c.entries) = %d, want <= %d", len(c.entries), bmThumbMaxEntries)
	}
	if len(c.chPages) > bmThumbMaxEntries {
		t.Errorf("ensureBookmarkOriginalSaved failure path: len(c.chPages) = %d, want <= %d", len(c.chPages), bmThumbMaxEntries)
	}
	if len(c.failed) != bmThumbMaxEntries+20 {
		t.Errorf("ensureBookmarkOriginalSaved failure path: len(c.failed) = %d, want %d", len(c.failed), bmThumbMaxEntries+20)
	}

	// Failed key set itself must stay bounded by bmThumbMaxFailed via LRU.
	for i := range bmThumbMaxFailed + 20 {
		c.markFailed(bookmarkmedia.Key{MangaID: mangaID + 1, ChapterID: 8000 + i, Page: 0})
	}
	if len(c.failed) > bmThumbMaxFailed {
		t.Errorf("len(c.failed) = %d, want <= %d", len(c.failed), bmThumbMaxFailed)
	}

	assertDummyOfflineCBZUntouched(t, cbzPath, cbzPayload, cbzMod)
}

func TestBookmarkThumbsFailedAboveCapNoRefetchLoop(t *testing.T) {
	const (
		totalBookmarks = bmThumbMaxEntries + 6 // 70 > 64
		pagesPerChap   = 10
		mangaID        = 508
	)
	pngBytes := makeGalleryTestPNG(tColor(120, 160, 220))
	var chPagesCalls atomic.Int32
	var fetchCalls atomic.Int32
	var shouldFail atomic.Bool
	shouldFail.Store(true)

	conn := newFakeBookmarkConn()
	conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
		chPagesCalls.Add(1)
		return makeSyntheticChapterPages(ch, pagesPerChap), nil
	}
	conn.fetchFn = func(ctx context.Context, path string) ([]byte, error) {
		fetchCalls.Add(1)
		if shouldFail.Load() {
			return nil, errors.New("persistent fetch failure")
		}
		return pngBytes, nil
	}

	rig := newGalleryTestRig(t, conn)
	d := makeThumbDetail(mangaID)
	marks := make([]detailPageMark, totalBookmarks)
	for i := range totalBookmarks {
		chID := 4000 + i
		marks[i] = detailPageMark{
			manga:   d,
			chID:    chID,
			page:    0,
			chPages: pagesPerChap,
			chName:  fmt.Sprintf("Ch %d", chID),
		}
	}

	for _, bm := range marks {
		rig.a.bookmarkThumb(bm)
	}
	rig.waitUntil("initial 70 failed bookmarks settled", func() bool {
		c := rig.a.bmThumbs
		return c != nil && c.inFlight == 0 && len(c.queue) == 0
	})
	rig.a.bmMediaWork.Wait()
	rig.drainOnce()

	if got := chPagesCalls.Load(); got != totalBookmarks {
		t.Fatalf("initial ChapterPages calls = %d, want %d", got, totalBookmarks)
	}
	if got := fetchCalls.Load(); got != totalBookmarks {
		t.Fatalf("initial Fetch calls = %d, want %d", got, totalBookmarks)
	}

	// Simulate repeated panel rebuilds reading all 70 failed bookmarks before clearFailedBookmarkThumbsForManga.
	for round := range 5 {
		for _, bm := range marks {
			if bmp, loading := rig.a.bookmarkThumb(bm); bmp != nil || loading {
				t.Fatalf("round %d ch %d: got bmp=%v loading=%v, want nil, false", round, bm.chID, bmp != nil, loading)
			}
		}
		rig.waitUntil(fmt.Sprintf("rebuild round %d settled", round), func() bool {
			c := rig.a.bmThumbs
			return c != nil && c.inFlight == 0 && len(c.queue) == 0
		})
		rig.a.bmMediaWork.Wait()
		rig.drainOnce()
		if got := fetchCalls.Load(); got != totalBookmarks {
			t.Fatalf("rebuild round %d triggered re-fetch: Fetch calls = %d, want %d", round, got, totalBookmarks)
		}
		if got := chPagesCalls.Load(); got != totalBookmarks {
			t.Fatalf("rebuild round %d triggered ChapterPages re-fetch: calls = %d, want %d", round, got, totalBookmarks)
		}
	}

	// After clearFailedBookmarkThumbsForManga, retrying must work cleanly.
	shouldFail.Store(false)
	rig.a.clearFailedBookmarkThumbsForManga(mangaID)
	rig.a.bookmarkThumb(marks[0])
	rig.waitUntil("retry after clearFailedBookmarkThumbsForManga settled", func() bool {
		c := rig.a.bmThumbs
		return c != nil && c.inFlight == 0 && len(c.queue) == 0
	})
	rig.a.bmMediaWork.Wait()
	rig.drainOnce()

	k0 := bookmarkmedia.Key{MangaID: mangaID, ChapterID: marks[0].chID, Page: 0}
	if e := rig.a.bmThumbs.entries[k0]; e == nil || e.bmp == nil {
		t.Fatalf("expected bookmark %+v to succeed after clearFailedBookmarkThumbsForManga, got %+v", k0, e)
	}
}

func TestBookmarkThumbsSameChapterDedup(t *testing.T) {
	const (
		mangaID   = 503
		chID      = 9001
		pageCount = 6
	)
	pngBytes := makeGalleryTestPNG(tColor(90, 180, 90))
	var chPagesCalls atomic.Int32
	var fetchCalls atomic.Int32

	conn := newFakeBookmarkConn()
	conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
		chPagesCalls.Add(1)
		timer := time.NewTimer(30 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
			return makeSyntheticChapterPages(ch, pageCount), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	conn.fetchFn = func(ctx context.Context, path string) ([]byte, error) {
		fetchCalls.Add(1)
		return pngBytes, nil
	}

	rig := newGalleryTestRig(t, conn)
	cbzPath, cbzPayload, cbzMod := setupDummyOfflineCBZ(t, rig)
	d := makeThumbDetail(mangaID, chID)

	for p := range pageCount {
		rig.a.bookmarkThumb(detailPageMark{
			manga:   d,
			chID:    chID,
			page:    p,
			chPages: pageCount,
			chName:  "Ch 9001",
		})
	}

	rig.waitUntil("all 6 same-chapter bookmarks loaded", func() bool {
		c := rig.a.bmThumbs
		return c != nil && c.inFlight == 0 && len(c.queue) == 0
	})
	rig.a.bmMediaWork.Wait()
	rig.drainOnce()

	t.Logf("METRIC same_chapter_6: chapterPagesCalls=%d fetchCalls=%d",
		chPagesCalls.Load(), fetchCalls.Load())

	if got := chPagesCalls.Load(); got != 1 {
		t.Errorf("ChapterPages calls = %d, want 1", got)
	}
	if got := fetchCalls.Load(); got != pageCount {
		t.Errorf("Fetch calls = %d, want %d", got, pageCount)
	}
	for p := range pageCount {
		k := bookmarkmedia.Key{MangaID: mangaID, ChapterID: chID, Page: p}
		e := rig.a.bmThumbs.entries[k]
		if e == nil || e.bmp == nil {
			t.Errorf("bookmark page %d not loaded cleanly: %+v", p, e)
		}
		if _, failed := rig.a.bmThumbs.failed[k]; failed {
			t.Errorf("bookmark page %d unexpectedly marked failed", p)
		}
	}

	// Also verify ensureBookmarkOriginalSaved deduplicates concurrent same-chapter ChapterPages calls.
	const chID2 = 9002
	chPagesCalls.Store(0)
	fetchCalls.Store(0)
	for p := range 4 {
		rig.a.ensureBookmarkOriginalSaved(d, chID2, p)
	}
	rig.a.bmMediaWork.Wait()
	rig.drainOnce()

	if got := chPagesCalls.Load(); got != 1 {
		t.Errorf("ensureBookmarkOriginalSaved ChapterPages calls = %d, want 1", got)
	}
	if got := fetchCalls.Load(); got != 4 {
		t.Errorf("ensureBookmarkOriginalSaved Fetch calls = %d, want 4", got)
	}

	assertDummyOfflineCBZUntouched(t, cbzPath, cbzPayload, cbzMod)
}

func TestBookmarkThumbsDedupCancellationAndRetry(t *testing.T) {
	pngBytes := makeGalleryTestPNG(tColor(160, 100, 210))

	t.Run("single bookmark cancel does not abort shared flight", func(t *testing.T) {
		const (
			mangaID = 504
			chID    = 9101
		)
		entered := make(chan struct{}, 2)
		release := make(chan struct{})
		var chPagesCalls atomic.Int32
		var chPagesCanceled atomic.Bool

		conn := newFakeBookmarkConn()
		conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
			chPagesCalls.Add(1)
			select {
			case entered <- struct{}{}:
			default:
			}
			select {
			case <-release:
				return makeSyntheticChapterPages(ch, 4), nil
			case <-ctx.Done():
				chPagesCanceled.Store(true)
				return nil, ctx.Err()
			}
		}
		conn.fetchFn = func(ctx context.Context, path string) ([]byte, error) {
			return pngBytes, nil
		}

		rig := newGalleryTestRig(t, conn)
		cbzPath, cbzPayload, cbzMod := setupDummyOfflineCBZ(t, rig)
		d := makeThumbDetail(mangaID, chID)

		rig.a.bookmarkThumb(detailPageMark{manga: d, chID: chID, page: 0, chPages: 4})

		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for leader ChapterPages to start")
		}

		// Enqueue sibling bookmark while leader flight is in-flight, give its worker
		// a brief moment to join the shared flight, then cancel only leader page 0.
		rig.a.bookmarkThumb(detailPageMark{manga: d, chID: chID, page: 1, chPages: 4})
		time.Sleep(25 * time.Millisecond)
		key0 := bookmarkmedia.Key{MangaID: mangaID, ChapterID: chID, Page: 0}
		key1 := bookmarkmedia.Key{MangaID: mangaID, ChapterID: chID, Page: 1}
		rig.a.evictBookmarkThumbs(key0)
		rig.waitUntil("evicted leader worker exited while shared flight stays open", func() bool {
			c := rig.a.bmThumbs
			return c != nil && c.inFlight == 1
		})
		if chPagesCanceled.Load() {
			t.Errorf("shared ChapterPages request was canceled immediately on single bookmark eviction")
		}

		close(release)
		rig.waitUntil("bookmark page 1 loaded after page 0 canceled", func() bool {
			c := rig.a.bmThumbs
			return c != nil && c.inFlight == 0 && len(c.queue) == 0
		})
		rig.a.bmMediaWork.Wait()
		rig.drainOnce()

		if chPagesCanceled.Load() {
			t.Errorf("shared ChapterPages request was canceled by single bookmark eviction")
		}
		if got := chPagesCalls.Load(); got != 1 {
			t.Errorf("ChapterPages calls = %d, want 1", got)
		}
		if rig.a.bmThumbs.entries[key0] != nil {
			t.Errorf("evicted bookmark key0 should remain absent")
		}
		if e1 := rig.a.bmThumbs.entries[key1]; e1 == nil || e1.bmp == nil {
			t.Errorf("sibling bookmark key1 should succeed, got %+v", e1)
		}
		if _, failed := rig.a.bmThumbs.failed[key1]; failed {
			t.Errorf("sibling bookmark key1 unexpectedly marked failed")
		}
		assertDummyOfflineCBZUntouched(t, cbzPath, cbzPayload, cbzMod)
	})

	t.Run("resetBookmarkThumbs cancels in-flight request and drops stale callbacks", func(t *testing.T) {
		const (
			mangaID = 505
			chID    = 9102
		)
		entered := make(chan struct{}, 1)
		canceled := make(chan struct{}, 1)

		conn := newFakeBookmarkConn()
		conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-ctx.Done()
			select {
			case canceled <- struct{}{}:
			default:
			}
			return nil, ctx.Err()
		}

		rig := newGalleryTestRig(t, conn)
		d := makeThumbDetail(mangaID, chID)
		rig.a.bookmarkThumb(detailPageMark{manga: d, chID: chID, page: 0, chPages: 4})

		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for ChapterPages to start")
		}

		rig.a.resetBookmarkThumbs()

		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for in-flight ChapterPages to be canceled by resetBookmarkThumbs")
		}

		rig.a.bmMediaWork.Wait()
		rig.drainOnce()

		if rig.a.bmThumbs != nil {
			t.Errorf("expected a.bmThumbs to remain nil after stale callbacks drained")
		}
	})

	t.Run("sessionCtx cancel aborts in-flight ChapterPages", func(t *testing.T) {
		const (
			mangaID = 507
			chID    = 9104
		)
		entered := make(chan struct{}, 1)
		canceled := make(chan struct{}, 1)

		conn := newFakeBookmarkConn()
		conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-ctx.Done()
			select {
			case canceled <- struct{}{}:
			default:
			}
			return nil, ctx.Err()
		}

		rig := newGalleryTestRig(t, conn)
		d := makeThumbDetail(mangaID, chID)
		rig.a.bookmarkThumb(detailPageMark{manga: d, chID: chID, page: 0, chPages: 4})

		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for ChapterPages to start")
		}

		rig.a.stop()

		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for in-flight ChapterPages to be canceled by sessionCtx")
		}

		rig.a.bmMediaWork.Wait()
		rig.drainOnce()
		if rig.a.bmThumbs != nil && len(rig.a.bmThumbs.chPages[chID]) > 0 {
			t.Errorf("expected canceled session request not to populate chPages")
		}
	})

	t.Run("error or empty ChapterPages is not cached and retries cleanly", func(t *testing.T) {
		const (
			mangaID = 506
			chID    = 9103
		)
		var attempt atomic.Int32

		conn := newFakeBookmarkConn()
		conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
			switch attempt.Add(1) {
			case 1:
				return nil, errors.New("temporary chapter pages error")
			case 2:
				return []string{}, nil
			default:
				return makeSyntheticChapterPages(ch, 3), nil
			}
		}
		conn.fetchFn = func(ctx context.Context, path string) ([]byte, error) {
			return pngBytes, nil
		}

		rig := newGalleryTestRig(t, conn)
		d := makeThumbDetail(mangaID, chID)
		bm := detailPageMark{manga: d, chID: chID, page: 0, chPages: 3}
		key := bookmarkmedia.Key{MangaID: mangaID, ChapterID: chID, Page: 0}

		// Attempt 1: error
		rig.a.bookmarkThumb(bm)
		rig.waitUntil("attempt 1 settled", func() bool {
			c := rig.a.bmThumbs
			return c != nil && c.inFlight == 0 && len(c.queue) == 0
		})
		if _, ok := rig.a.bmThumbs.chPages[chID]; ok {
			t.Errorf("chPages should not be cached after ChapterPages error")
		}
		rig.a.clearFailedBookmarkThumbsForManga(mangaID)

		// Attempt 2: empty slice
		rig.a.bookmarkThumb(bm)
		rig.waitUntil("attempt 2 settled", func() bool {
			c := rig.a.bmThumbs
			return c != nil && c.inFlight == 0 && len(c.queue) == 0
		})
		if _, ok := rig.a.bmThumbs.chPages[chID]; ok {
			t.Errorf("chPages should not be cached after empty ChapterPages result")
		}
		rig.a.clearFailedBookmarkThumbsForManga(mangaID)

		// Attempt 3: succeeds
		rig.a.bookmarkThumb(bm)
		rig.waitUntil("attempt 3 settled", func() bool {
			c := rig.a.bmThumbs
			return c != nil && c.inFlight == 0 && len(c.queue) == 0
		})
		rig.a.bmMediaWork.Wait()
		rig.drainOnce()

		if got := attempt.Load(); got != 3 {
			t.Errorf("ChapterPages attempts = %d, want 3", got)
		}
		if e := rig.a.bmThumbs.entries[key]; e == nil || e.bmp == nil {
			t.Errorf("expected attempt 3 to succeed, got %+v", e)
		}
		if _, failed := rig.a.bmThumbs.failed[key]; failed {
			t.Errorf("expected attempt 3 not to remain in failed map")
		}
		if len(rig.a.bmThumbs.chPages[chID]) != 3 {
			t.Errorf("expected chPages[%d] len=3 after retry success, got %d", chID, len(rig.a.bmThumbs.chPages[chID]))
		}
	})
}

func TestBookmarkThumbsTrimPrunesUnreferencedAndCapsLRU(t *testing.T) {
	a := &app{}
	c := a.ensureBookmarkThumbs()

	// Unreferenced chapter pages must be pruned even when len(entries) <= bmThumbMaxEntries.
	c.setChapterPages(100, []string{"/p/0.png"})
	c.setChapterPages(101, []string{"/p/1.png"})
	k100 := bookmarkmedia.Key{MangaID: 1, ChapterID: 100, Page: 0}
	c.entries[k100] = &bmThumbEntry{}

	a.trimBookmarkThumbs()
	if _, ok := c.chPages[100]; !ok {
		t.Fatalf("expected referenced chapter 100 to remain in c.chPages")
	}
	if _, ok := c.chPages[101]; ok {
		t.Fatalf("expected unreferenced chapter 101 to be pruned on trim early path")
	}

	// Even when >bmThumbMaxEntries chapters are referenced (e.g. queued/loading), chPages is capped by LRU.
	c.entries = map[bookmarkmedia.Key]*bmThumbEntry{}
	c.chPages = map[int][]string{}
	c.chPagesSeen = map[int]uint64{}
	for i := range bmThumbMaxEntries + 10 {
		chID := 500 + i
		c.entries[bookmarkmedia.Key{MangaID: 1, ChapterID: chID, Page: 0}] = &bmThumbEntry{loading: true}
		c.setChapterPages(chID, []string{"/p/0.png"})
	}
	// Touch the oldest chapter so chapter 501 becomes the LRU victim instead of 500.
	c.cachedChapterPages(500)

	a.trimBookmarkThumbs()
	if len(c.chPages) != bmThumbMaxEntries {
		t.Fatalf("expected len(c.chPages) = %d after LRU cap, got %d", bmThumbMaxEntries, len(c.chPages))
	}
	if _, ok := c.chPages[500]; !ok {
		t.Errorf("expected recently touched chapter 500 to be retained by LRU")
	}
	if _, ok := c.chPages[501]; ok {
		t.Errorf("expected oldest untouched chapter 501 to be evicted by LRU")
	}
}
