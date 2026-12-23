package app

import (
	"image"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"weak"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

func TestResetSessionReleasesOldCoversAndSessionCaches(t *testing.T) {
	const (
		mangaCount = 40
		coverW     = 320
		coverH     = 480
	)
	a := newApp(&config{}, nil, func(fn func()) { fn() })
	t.Cleanup(func() {
		if a.stop != nil {
			a.stop()
		}
	})
	a.now = time.Unix(1_700_000_000, 0)

	mangas := make([]*manga, mangaCount)
	ptrs := make([]weak.Pointer[ui.Bitmap], mangaCount)
	for i := range mangaCount {
		id := 10_000 + i
		m := &manga{
			id:    id,
			title: "虚构作品 " + strconv.Itoa(i),
			path:  "/covers/fake-" + strconv.Itoa(id) + ".png",
		}
		img := image.NewRGBA(image.Rect(0, 0, coverW, coverH))
		bmp := ui.NewBitmap(img)
		m.requested = true
		a.replaceCover(m, bmp, 4*coverW*coverH)
		mangas[i] = m
		ptrs[i] = weak.Make(bmp)
	}
	a.mangas = mangas

	// Populate a.byID so mangaIndex.of holds a strong reference to the old []*manga slice.
	if got := a.mangaByID(10_000); got != mangas[0] {
		t.Fatalf("mangaByID(10000) = %v, want %v", got, mangas[0])
	}

	// Populate the other four session-scoped caches/states that resetSession must clear.
	a.shelfShows = shelfDisplay{
		rev:  shelfDisplayRev{defs: 3, manual: true},
		hide: []bookshelf{{name: "虚构隐藏书架", policy: map[string]bool{backend.ShelfPolicyHideFromHome: true}}},
		blur: []bookshelf{{name: "虚构模糊书架", policy: map[string]bool{backend.ShelfPolicyBlurCovers: true}}},
	}
	a.bookmarks = bookmarkState{
		gen:             a.gen,
		revision:        7,
		chapters:        map[int]chapterBookmarkState{101: {bookmarked: true, revision: 7}},
		pages:           map[int]pageBookmarkState{101: {pages: []int{2, 5}, revision: 7}},
		pagesDistrusted: map[int]uint64{10_000: 6},
		pagesIdle:       []func(){func() {}},
	}
	a.menus = map[string]*choiceMenu{
		"shelf-sort": {open: true, hi: 1},
	}
	a.flight = &flight{
		m:        mangas[0],
		toDetail: true,
		section:  sectionLib,
		start:    a.now,
	}

	// Drop local strong references to the old slice and manga structs before measuring.
	mangas = nil

	for range 2 {
		runtime.GC()
	}
	var beforeMS runtime.MemStats
	runtime.ReadMemStats(&beforeMS)

	a.resetSession()

	for range 4 {
		runtime.GC()
	}
	var afterMS runtime.MemStats
	runtime.ReadMemStats(&afterMS)

	alive := 0
	for _, wp := range ptrs {
		if wp.Value() != nil {
			alive++
		}
	}
	t.Logf("resetSession cover GC: alive=%d/%d HeapAlloc before=%.2f MiB (%d B) after=%.2f MiB (%d B) delta=%+.2f MiB",
		alive, mangaCount,
		float64(beforeMS.HeapAlloc)/(1<<20), beforeMS.HeapAlloc,
		float64(afterMS.HeapAlloc)/(1<<20), afterMS.HeapAlloc,
		float64(int64(afterMS.HeapAlloc)-int64(beforeMS.HeapAlloc))/(1<<20))

	if alive != 0 {
		t.Errorf("old session cover bitmaps still alive after resetSession + GC: %d/%d, want 0", alive, mangaCount)
	}
	if a.byID.of != nil || a.byID.at != nil {
		t.Errorf("a.byID was not cleared by resetSession: len(of)=%d len(at)=%d", len(a.byID.of), len(a.byID.at))
	}
	if len(a.shelfShows.hide) != 0 || len(a.shelfShows.blur) != 0 || a.shelfShows.rev != (shelfDisplayRev{}) {
		t.Errorf("a.shelfShows was not cleared by resetSession: %+v", a.shelfShows)
	}
	if a.bookmarks.gen != 0 || a.bookmarks.revision != 0 || a.bookmarks.chapters != nil ||
		a.bookmarks.pages != nil || a.bookmarks.pagesDistrusted != nil || a.bookmarks.pagesIdle != nil {
		t.Errorf("a.bookmarks was not cleared by resetSession: %+v", a.bookmarks)
	}
	if a.menus != nil {
		t.Errorf("a.menus was not cleared by resetSession: len=%d", len(a.menus))
	}
	if a.flight != nil {
		t.Errorf("a.flight was not cleared by resetSession: %+v", a.flight)
	}

	// Verify post-reset rebuilds and nil-map operations remain safe.
	if got := a.mangaByID(10_000); got != nil {
		t.Errorf("mangaByID(10000) after resetSession = %v, want nil", got)
	}
	a.sweepMenus()
	if rev := a.bookmarkSnapshot(); rev != 0 || a.bookmarks.gen != a.gen || a.bookmarks.chapters == nil {
		t.Errorf("bookmarkSnapshot after resetSession = rev:%d gen:%d (want 0, %d)", rev, a.bookmarks.gen, a.gen)
	}
}

func TestResetSessionShowAwayUpdatesIgnoresStaleTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var (
			mu      sync.Mutex
			pending []func()
		)
		post := func(fn func()) {
			mu.Lock()
			pending = append(pending, fn)
			mu.Unlock()
		}
		drain := func() {
			for {
				mu.Lock()
				cbs := pending
				pending = nil
				mu.Unlock()
				if len(cbs) == 0 {
					return
				}
				for _, fn := range cbs {
					fn()
				}
			}
		}

		a := newApp(&config{}, nil, post)
		t.Cleanup(func() {
			if a.stop != nil {
				a.stop()
			}
		})

		// Session 1 shows the away-updates notice (showSeq becomes 1).
		a.showAwayUpdates(3)
		if a.awayState.shown != 3 || a.awayState.showSeq != 1 {
			t.Fatalf("session 1 awayState = %+v, want shown=3 showSeq=1", a.awayState)
		}

		// Halfway through awayShow, switch sessions and immediately show a new notice (showSeq becomes 1 again).
		time.Sleep(awayShow / 2)
		a.resetSession()
		a.showAwayUpdates(5)
		if a.awayState.shown != 5 || a.awayState.showSeq != 1 {
			t.Fatalf("session 2 awayState = %+v, want shown=5 showSeq=1", a.awayState)
		}

		// Advance past session 1's timer deadline; its stale callback must not clear session 2's banner.
		time.Sleep(awayShow/2 + time.Millisecond)
		synctest.Wait()
		drain()
		if a.awayState.shown != 5 {
			t.Errorf("stale session 1 timer cleared session 2 awayState.shown: got %d, want 5", a.awayState.shown)
		}

		// Advance past session 2's own timer deadline; session 2's timer should dismiss its banner cleanly.
		time.Sleep(awayShow / 2)
		synctest.Wait()
		drain()
		if a.awayState.shown != 0 {
			t.Errorf("session 2 timer did not dismiss its own banner: got %d, want 0", a.awayState.shown)
		}
	})
}
