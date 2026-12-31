package app

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"weak"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/readerprefs"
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

func TestResetSessionReleasesStoresUndoStateAndRecheckTimers(t *testing.T) {
	const (
		accountCount = 13
		addr         = "https://fake-reset-leak.example"
	)
	baseDir := t.TempDir()
	offRoot := filepath.Join(baseDir, "offline-root")
	cfg := &config{
		path:       filepath.Join(baseDir, "config.json"),
		Server:     addr,
		OfflineDir: offRoot,
	}
	a := newApp(cfg, nil, func(fn func()) { fn() })
	a.offlineRoot = offRoot
	t.Cleanup(func() {
		if a.stop != nil {
			a.stop()
		}
	})

	var (
		bmWeaks   []weak.Pointer[bookmarkmedia.Store]
		offWeaks  []weak.Pointer[offline.Store]
		timers    []*time.Timer
		sentinels = map[string][]byte{}
	)
	t.Cleanup(func() {
		for _, tm := range timers {
			if tm != nil {
				tm.Stop()
			}
		}
	})

	runOneAccount := func(i int) {
		acct := backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: fmt.Sprintf("fake-inst-%02d", i)}, i+1)
		st, err := offline.Open(offRoot, acct, addr)
		if err != nil {
			t.Fatalf("offline.Open(%d): %v", i, err)
		}
		if err := st.PutManga(offline.Manga{ID: 1000 + i, Title: fmt.Sprintf("虚构离线作品 %02d", i)}, 1); err != nil {
			t.Fatalf("PutManga(%d): %v", i, err)
		}
		sentinelPath := filepath.Join(offline.Dir(offRoot, acct), fmt.Sprintf("sentinel-%02d.bin", i))
		sentinelData := []byte(fmt.Sprintf("offline-sentinel-payload-%02d-\x00\xff", i))
		if err := os.WriteFile(sentinelPath, sentinelData, 0o644); err != nil {
			t.Fatalf("write sentinel(%d): %v", i, err)
		}
		sentinels[sentinelPath] = sentinelData

		a.useAccount(acct, st, offRoot, nil)
		bmSt, err := a.bookmarkMediaStore()
		if err != nil || bmSt == nil {
			t.Fatalf("bookmarkMediaStore(%d): st=%v err=%v", i, bmSt, err)
		}
		mateSt, err := a.bookmarkMateStore()
		if err != nil || mateSt == nil {
			t.Fatalf("bookmarkMateStore(%d): st=%v err=%v", i, mateSt, err)
		}

		a.pauseOffline(a.off)
		if a.off.recheck == nil {
			t.Fatalf("pauseOffline(%d) did not arm recheck timer", i)
		}
		timers = append(timers, a.off.recheck)
		bmWeaks = append(bmWeaks, weak.Make(bmSt), weak.Make(mateSt))
		offWeaks = append(offWeaks, weak.Make(st))

		a.prefsConfirm = true
		a.prefsDone = prefsRestored
		a.prefsUndoRec = &readerprefs.Record{Set: map[string]string{"mode": "single"}}
		a.prefsUndo = map[string]string{"mode": "single", "zoom": "fit"}

		a.resetSession()
	}

	for i := range accountCount {
		runOneAccount(i)
	}
	// Sign out after the final switch so no active session retains the last offline store.
	a.forgetAccount()

	stillArmed := 0
	for _, tm := range timers {
		if tm.Stop() {
			stillArmed++
		}
	}
	// Release local *time.Timer references before GC; Go's time.Timer keeps its
	// callback closure (which captures *offlineState -> *offline.Store) until the
	// Timer itself is unreachable.
	timers = nil

	time.Sleep(100 * time.Millisecond)
	for range 4 {
		runtime.GC()
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	aliveBM := 0
	for _, wp := range bmWeaks {
		if wp.Value() != nil {
			aliveBM++
		}
	}
	aliveOff := 0
	for _, wp := range offWeaks {
		if wp.Value() != nil {
			aliveOff++
		}
	}

	liveMapEntries := 0
	for _, wp := range a.bmMediaStores {
		if wp.Value() != nil {
			liveMapEntries++
		}
	}
	a.pruneBookmarkMediaStores()

	t.Logf("after %d switches + forgetAccount + idle GC: bmMediaStores=%d (liveBeforePrune=%d) aliveBMWeak=%d/%d aliveOffStoreWeak=%d/%d offlineDamageNotedNil=%v prefsConfirm=%v prefsDone=%q prefsUndoRecNil=%v prefsUndoNil=%v stillArmedRecheckTimers=%d/%d HeapAlloc=%d B (%.2f MiB) goroutines=%d",
		accountCount, len(a.bmMediaStores), liveMapEntries, aliveBM, len(bmWeaks), aliveOff, len(offWeaks),
		a.offlineDamageNoted.Value() == nil,
		a.prefsConfirm, a.prefsDone, a.prefsUndoRec == nil, a.prefsUndo == nil,
		stillArmed, accountCount, ms.HeapAlloc, float64(ms.HeapAlloc)/(1<<20), runtime.NumGoroutine())

	if a.offlineDamageNoted.Value() != nil {
		t.Errorf("offlineDamageNoted still points to an offline.Store after forgetAccount + GC")
	}

	if liveMapEntries != 0 {
		t.Errorf("bmMediaStores still has live entries after forgetAccount + GC: got %d, want 0", liveMapEntries)
	}
	if len(a.bmMediaStores) != 0 {
		t.Errorf("bmMediaStores not cleared after post-GC prune: got %d entries, want 0", len(a.bmMediaStores))
	}
	if aliveBM != 0 {
		t.Errorf("old bookmarkmedia.Store instances still alive: %d/%d, want 0", aliveBM, len(bmWeaks))
	}
	if aliveOff != 0 {
		t.Errorf("old offline.Store instances still alive: %d/%d, want 0", aliveOff, len(offWeaks))
	}
	if a.prefsConfirm || a.prefsDone != "" || a.prefsUndoRec != nil || a.prefsUndo != nil {
		t.Errorf("reader prefs undo state not cleared: confirm=%v done=%q rec=%v undo=%v",
			a.prefsConfirm, a.prefsDone, a.prefsUndoRec, a.prefsUndo)
	}
	if stillArmed != 0 {
		t.Errorf("old recheck timers still armed: %d/%d, want 0", stillArmed, accountCount)
	}
	for path, want := range sentinels {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("offline sentinel %s unreadable: %v", path, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("offline sentinel %s modified: got %x, want %x", path, got, want)
		}
	}
}

func TestOfflineStateTransitionsStopRecheckTimers(t *testing.T) {
	const addr = "https://fake-offline-transitions.example"

	newTestApp := func(t *testing.T) (*app, string, string, []byte) {
		t.Helper()
		baseDir := t.TempDir()
		offRoot := filepath.Join(baseDir, "offline-root")
		cfg := &config{
			path:       filepath.Join(baseDir, "config.json"),
			Server:     addr,
			OfflineDir: offRoot,
		}
		var (
			mu      sync.Mutex
			pending []func()
		)
		a := newApp(cfg, nil, func(fn func()) {
			mu.Lock()
			pending = append(pending, fn)
			mu.Unlock()
		})
		a.offlineRoot = offRoot
		t.Cleanup(func() {
			// Drain any posted callbacks before stopping.
			for range 50 {
				mu.Lock()
				cbs := pending
				pending = nil
				mu.Unlock()
				for _, fn := range cbs {
					fn()
				}
				if a.inflight.Load() == 0 {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if a.stop != nil {
				a.stop()
			}
		})

		acct := backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "fake-inst-trans"}, 1)
		st, err := offline.Open(offRoot, acct, addr)
		if err != nil {
			t.Fatalf("offline.Open: %v", err)
		}
		if err := st.PutManga(offline.Manga{ID: 42, Title: "虚构迁移哨兵"}, 1); err != nil {
			t.Fatalf("PutManga: %v", err)
		}
		sentinelPath := filepath.Join(offline.Dir(offRoot, acct), "sentinel.bin")
		sentinelData := []byte("transition-sentinel-\x01\x02\x03")
		if err := os.WriteFile(sentinelPath, sentinelData, 0o644); err != nil {
			t.Fatalf("write sentinel: %v", err)
		}
		a.useAccount(acct, st, offRoot, nil)
		return a, offRoot, sentinelPath, sentinelData
	}

	t.Run("forgetAccount", func(t *testing.T) {
		a, _, sentinelPath, sentinelData := newTestApp(t)
		a.pauseOffline(a.off)
		tm := a.off.recheck
		t.Cleanup(func() { tm.Stop() })

		a.forgetAccount()
		if a.off != nil {
			t.Fatalf("a.off = %v, want nil", a.off)
		}
		if tm.Stop() {
			t.Error("forgetAccount left old recheck timer armed")
		}
		got, err := os.ReadFile(sentinelPath)
		if err != nil || !bytes.Equal(got, sentinelData) {
			t.Fatalf("sentinel changed after forgetAccount: err=%v got=%x", err, got)
		}
	})

	t.Run("changeServer", func(t *testing.T) {
		a, _, sentinelPath, sentinelData := newTestApp(t)
		a.pauseOffline(a.off)
		tm := a.off.recheck
		t.Cleanup(func() { tm.Stop() })

		a.changeServer()
		if a.off != nil {
			t.Fatalf("a.off = %v, want nil", a.off)
		}
		if tm.Stop() {
			t.Error("changeServer left old recheck timer armed")
		}
		got, err := os.ReadFile(sentinelPath)
		if err != nil || !bytes.Equal(got, sentinelData) {
			t.Fatalf("sentinel changed after changeServer: err=%v got=%x", err, got)
		}
	})

	t.Run("startOfflineMove", func(t *testing.T) {
		a, offRoot, sentinelPath, sentinelData := newTestApp(t)
		a.pauseOffline(a.off)
		tm := a.off.recheck
		t.Cleanup(func() { tm.Stop() })

		// Target a blocked managed directory (under bookmark media root) so no disk files are moved,
		// while still exercising startOfflineMove's immediate state detach.
		a.startOfflineMove(filepath.Join(filepath.Dir(a.cfg.path), "bookmark-media"))
		if a.off != nil {
			t.Fatalf("a.off = %v, want nil during move", a.off)
		}
		if tm.Stop() {
			t.Error("startOfflineMove left old recheck timer armed")
		}
		// Ensure the sentinel under offRoot is completely untouched.
		got, err := os.ReadFile(sentinelPath)
		if err != nil || !bytes.Equal(got, sentinelData) {
			t.Fatalf("sentinel under %s changed after startOfflineMove: err=%v got=%x", offRoot, err, got)
		}
	})

	t.Run("sameStateReuseKeepsRecheckTimer", func(t *testing.T) {
		a, _, sentinelPath, sentinelData := newTestApp(t)
		a.pauseOffline(a.off)
		same := a.off
		tm := same.recheck
		t.Cleanup(func() { tm.Stop() })

		// Re-assigning the exact same *offlineState (e.g. retaining the offline shelf) must not stop its timer.
		a.setOfflineState(same)
		if a.off != same || a.off.recheck != tm {
			t.Fatalf("setOfflineState(same) altered state or cleared recheck timer: off=%v recheck=%v", a.off, a.off.recheck)
		}
		if !tm.Stop() {
			t.Error("setOfflineState(same) unexpectedly stopped the timer on the reused offlineState")
		}
		got, err := os.ReadFile(sentinelPath)
		if err != nil || !bytes.Equal(got, sentinelData) {
			t.Fatalf("sentinel changed after same-state reuse: err=%v got=%x", err, got)
		}
	})
}

func TestBookmarkMediaStoreReuseAcrossSessionSwitchDuringMateDeleteAndRebuild(t *testing.T) {
	const addr = "https://fake-bm-lifecycle.example"

	newTestApp := func(t *testing.T) (*app, chan func(), string, backend.Account, backend.Account, string, []byte) {
		t.Helper()
		baseDir := t.TempDir()
		offRoot := filepath.Join(baseDir, "offline-root")
		cfg := &config{
			path:       filepath.Join(baseDir, "config.json"),
			Server:     addr,
			OfflineDir: offRoot,
		}
		post := make(chan func(), 64)
		a := newApp(cfg, nil, func(fn func()) { post <- fn })
		a.offlineRoot = offRoot
		a.server = addr
		t.Cleanup(func() {
			if a.stop != nil {
				a.stop()
			}
			a.bmMediaWork.Wait()
		})

		acctA := backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "fake-bm-inst-a"}, 101)
		acctB := backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "fake-bm-inst-b"}, 202)
		stA, err := offline.Open(offRoot, acctA, addr)
		if err != nil {
			t.Fatalf("offline.Open(acctA): %v", err)
		}
		if err := stA.PutManga(offline.Manga{ID: 7001, Title: "虚构离线哨兵"}, 1); err != nil {
			t.Fatalf("PutManga: %v", err)
		}
		sentinelPath := filepath.Join(offline.Dir(offRoot, acctA), "sentinel-bm.bin")
		sentinelData := []byte("offline-sentinel-bm-lifecycle-\x00\xfe\xff")
		if err := os.WriteFile(sentinelPath, sentinelData, 0o644); err != nil {
			t.Fatalf("write sentinel: %v", err)
		}
		a.useAccount(acctA, stA, offRoot, nil)
		return a, post, offRoot, acctA, acctB, sentinelPath, sentinelData
	}

	drainPosts := func(post chan func()) {
		for {
			select {
			case fn := <-post:
				fn()
			default:
				return
			}
		}
	}

	t.Run("mateDeleteAcrossForgetAndRelogin", func(t *testing.T) {
		a, post, offRoot, acctA, acctB, sentinelPath, sentinelData := newTestApp(t)
		k1 := bookmarkmedia.Key{MangaID: 91, ChapterID: 911, Page: 0}
		kNew := bookmarkmedia.Key{MangaID: 91, ChapterID: 911, Page: 10}
		mateDel := bookmarkmedia.Key{MangaID: 91, ChapterID: 911, Page: 1}  // neighbor of k1 (Page+1)
		mateNew := bookmarkmedia.Key{MangaID: 91, ChapterID: 911, Page: 11} // unrelated mate saved concurrently

		var mainWeak, mateWeak weak.Pointer[bookmarkmedia.Store]
		func() {
			mainSt, err := a.bookmarkMediaStore()
			if err != nil || mainSt == nil {
				t.Fatalf("bookmarkMediaStore(1): st=%v err=%v", mainSt, err)
			}
			mateSt, err := a.bookmarkMateStore()
			if err != nil || mateSt == nil {
				t.Fatalf("bookmarkMateStore(1): st=%v err=%v", mateSt, err)
			}
			mainWeak, mateWeak = weak.Make(mainSt), weak.Make(mateSt)

			if _, _, err := mainSt.Save(k1, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(10, 20, 30))); err != nil {
				t.Fatalf("seed main k1: %v", err)
			}
			if _, _, err := mateSt.Save(mateDel, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(40, 50, 60))); err != nil {
				t.Fatalf("seed mate mateDel: %v", err)
			}

			// Gate deleteBookmarkMediaForPages behind a pending channel so the background worker
			// is guaranteed to still hold mainSt and mateSt while session resets & account switches run.
			gate := make(chan struct{})
			a.bmPendingDeletes = map[bmPendingDeleteKey]chan struct{}{
				{dir: mainSt.Dir(), key: k1}: gate,
			}
			a.deleteBookmarkMediaForPages(k1.MangaID, k1.ChapterID, k1.Page)

			// Exercise sign-out, server switch, and switching to a different fake account while delete is in flight.
			a.resetSession()
			a.forgetAccount()
			a.changeServer()
			stB, err := offline.Open(offRoot, acctB, addr)
			if err != nil {
				t.Fatalf("offline.Open(acctB): %v", err)
			}
			a.useAccount(acctB, stB, offRoot, nil)
			if _, err := a.bookmarkMediaStore(); err != nil {
				t.Fatalf("bookmarkMediaStore(acctB): %v", err)
			}
			if _, err := a.bookmarkMateStore(); err != nil {
				t.Fatalf("bookmarkMateStore(acctB): %v", err)
			}
			a.forgetAccount()

			// Quickly re-login acctA while the old delete goroutine is still active.
			stA2, err := offline.Open(offRoot, acctA, addr)
			if err != nil {
				t.Fatalf("offline.Open(acctA2): %v", err)
			}
			a.useAccount(acctA, stA2, offRoot, nil)

			reMain, err := a.bookmarkMediaStore()
			if err != nil || reMain == nil {
				t.Fatalf("bookmarkMediaStore(2): st=%v err=%v", reMain, err)
			}
			reMate, err := a.bookmarkMateStore()
			if err != nil || reMate == nil {
				t.Fatalf("bookmarkMateStore(2): st=%v err=%v", reMate, err)
			}
			if reMain != mainSt {
				close(gate)
				t.Fatal("re-login created a second main bookmarkmedia.Store while background delete still held the first")
			}
			if reMate != mateSt {
				close(gate)
				t.Fatal("re-login created a second mate bookmarkmedia.Store while background delete still held the first")
			}

			// Release the blocked delete and run concurrent Saves on the reused main & mate stores.
			close(gate)
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				if _, _, err := reMain.Save(kNew, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(70, 80, 90))); err != nil {
					t.Errorf("concurrent reMain.Save(kNew): %v", err)
				}
			}()
			go func() {
				defer wg.Done()
				if _, _, err := reMate.Save(mateNew, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(100, 110, 120))); err != nil {
					t.Errorf("concurrent reMate.Save(mateNew): %v", err)
				}
			}()
			wg.Wait()
			a.bmMediaWork.Wait()
			drainPosts(post)

			// Reopen fresh from disk to verify manifest consistency (neither Save nor Delete lost).
			root := a.bookmarkMediaRoot()
			owner := a.offlineOwner().Key()
			diskMain, err := bookmarkmedia.Open(root, owner)
			if err != nil || diskMain == nil {
				t.Fatalf("reopen main from disk: st=%v err=%v", diskMain, err)
			}
			if diskMain.Has(k1) || !diskMain.Has(kNew) {
				t.Fatalf("disk main state mismatch: has(k1)=%v has(kNew)=%v", diskMain.Has(k1), diskMain.Has(kNew))
			}
			if stats := diskMain.Stats(); stats.MissingFiles != 0 || stats.Count != 1 {
				t.Fatalf("disk main stats = %+v, want Count=1 MissingFiles=0", stats)
			}
			diskMate, err := bookmarkmedia.Open(bookmarkMateRoot(root), owner)
			if err != nil || diskMate == nil {
				t.Fatalf("reopen mate from disk: st=%v err=%v", diskMate, err)
			}
			if diskMate.Has(mateDel) || !diskMate.Has(mateNew) {
				t.Fatalf("disk mate state mismatch: has(mateDel)=%v has(mateNew)=%v", diskMate.Has(mateDel), diskMate.Has(mateNew))
			}
			if stats := diskMate.Stats(); stats.MissingFiles != 0 || stats.Count != 1 {
				t.Fatalf("disk mate stats = %+v, want Count=1 MissingFiles=0", stats)
			}

			// Switch away after background work finished so old stores become reclaimable.
			a.resetSession()
			a.forgetAccount()
		}()

		for range 4 {
			runtime.GC()
		}
		if mainWeak.Value() != nil || mateWeak.Value() != nil {
			t.Fatalf("old stores not reclaimed after background delete finished and session switched: mainAlive=%v mateAlive=%v",
				mainWeak.Value() != nil, mateWeak.Value() != nil)
		}
		a.pruneBookmarkMediaStores()
		if len(a.bmMediaStores) != 0 {
			t.Fatalf("bmMediaStores not pruned after GC: got %d entries, want 0", len(a.bmMediaStores))
		}
		got, err := os.ReadFile(sentinelPath)
		if err != nil || !bytes.Equal(got, sentinelData) {
			t.Fatalf("offline sentinel changed: err=%v got=%x", err, got)
		}
	})

	t.Run("rebuildAcrossSessionSwitchAndRelogin", func(t *testing.T) {
		a, post, offRoot, acctA, acctB, sentinelPath, sentinelData := newTestApp(t)
		k1 := bookmarkmedia.Key{MangaID: 92, ChapterID: 921, Page: 0}
		kNew := bookmarkmedia.Key{MangaID: 92, ChapterID: 921, Page: 5}
		mate1 := bookmarkmedia.Key{MangaID: 92, ChapterID: 921, Page: 1}
		mateNew := bookmarkmedia.Key{MangaID: 92, ChapterID: 921, Page: 6}

		root := a.bookmarkMediaRoot()
		owner := a.offlineOwner().Key()
		// Seed valid backing files, then corrupt both manifests on disk before opening through app.
		seedMain, err := bookmarkmedia.Open(root, owner)
		if err != nil {
			t.Fatalf("seed main Open: %v", err)
		}
		if _, _, err := seedMain.Save(k1, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(11, 22, 33))); err != nil {
			t.Fatalf("seed main Save: %v", err)
		}
		seedMate, err := bookmarkmedia.Open(bookmarkMateRoot(root), owner)
		if err != nil {
			t.Fatalf("seed mate Open: %v", err)
		}
		if _, _, err := seedMate.Save(mate1, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(44, 55, 66))); err != nil {
			t.Fatalf("seed mate Save: %v", err)
		}
		if err := os.WriteFile(filepath.Join(seedMain.Dir(), "manifest.json"), []byte(`{"version":1,"entries":[`), 0o600); err != nil {
			t.Fatalf("corrupt main manifest: %v", err)
		}
		if err := os.WriteFile(filepath.Join(seedMate.Dir(), "manifest.json"), []byte(`{"version":1,"entries":[`), 0o600); err != nil {
			t.Fatalf("corrupt mate manifest: %v", err)
		}
		seedMain, seedMate = nil, nil

		var mainWeak, mateWeak weak.Pointer[bookmarkmedia.Store]
		func() {
			// Prevent auto-rebuild during initial Open so we control the in-flight rebuild window explicitly.
			mainDir := bookmarkmedia.Dir(root, owner)
			mateDir := bookmarkmedia.Dir(bookmarkMateRoot(root), owner)
			a.bmMediaAutoTried = map[string]bool{mainDir: true, mateDir: true}

			mainSt, mainErr := a.bookmarkMediaStore()
			if mainSt == nil || !isRecoverableManifestErr(mainErr) {
				t.Fatalf("bookmarkMediaStore(1): st=%v err=%v, want recoverable manifest error", mainSt, mainErr)
			}
			mateSt, mateErr := a.bookmarkMateStore()
			if mateSt == nil || !isRecoverableManifestErr(mateErr) {
				t.Fatalf("bookmarkMateStore(1): st=%v err=%v, want recoverable manifest error", mateSt, mateErr)
			}
			mainWeak, mateWeak = weak.Make(mainSt), weak.Make(mateSt)

			// Simulate an in-flight background rebuild goroutine holding both mainSt and mateSt.
			rebuildStarted := make(chan struct{})
			releaseRebuild := make(chan struct{})
			var rebuildWG sync.WaitGroup
			rebuildWG.Add(1)
			go func() {
				defer rebuildWG.Done()
				close(rebuildStarted)
				<-releaseRebuild
				if _, err := mainSt.Rebuild(); err != nil {
					t.Errorf("background mainSt.Rebuild: %v", err)
				}
				if _, err := mateSt.Rebuild(); err != nil {
					t.Errorf("background mateSt.Rebuild: %v", err)
				}
			}()
			<-rebuildStarted

			// Switch session / sign out / switch server / login acctB while rebuild goroutine holds mainSt & mateSt.
			a.resetSession()
			a.forgetAccount()
			a.changeServer()
			stB, err := offline.Open(offRoot, acctB, addr)
			if err != nil {
				t.Fatalf("offline.Open(acctB): %v", err)
			}
			a.useAccount(acctB, stB, offRoot, nil)
			if _, err := a.bookmarkMediaStore(); err != nil {
				t.Fatalf("bookmarkMediaStore(acctB): %v", err)
			}
			a.forgetAccount()

			// Quickly re-login acctA while rebuild is still in flight.
			stA2, err := offline.Open(offRoot, acctA, addr)
			if err != nil {
				t.Fatalf("offline.Open(acctA2): %v", err)
			}
			a.useAccount(acctA, stA2, offRoot, nil)
			// Mark auto-tried so re-login exercises explicit concurrent Save against the in-flight Rebuild.
			a.bmMediaAutoTried = map[string]bool{mainDir: true, mateDir: true}

			reMain, _ := a.bookmarkMediaStore()
			reMate, _ := a.bookmarkMateStore()
			if reMain != mainSt {
				close(releaseRebuild)
				rebuildWG.Wait()
				t.Fatal("re-login created a second main bookmarkmedia.Store while background rebuild still held the first")
			}
			if reMate != mateSt {
				close(releaseRebuild)
				rebuildWG.Wait()
				t.Fatal("re-login created a second mate bookmarkmedia.Store while background rebuild still held the first")
			}

			// Release background Rebuild and concurrently Save new entries on the reused stores.
			close(releaseRebuild)
			var saveWG sync.WaitGroup
			saveWG.Add(2)
			go func() {
				defer saveWG.Done()
				if _, _, err := reMain.Save(kNew, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(77, 88, 99))); err != nil {
					t.Errorf("concurrent reMain.Save(kNew): %v", err)
				}
			}()
			go func() {
				defer saveWG.Done()
				if _, _, err := reMate.Save(mateNew, bookmarkmedia.Meta{Ext: ".png"}, makeGalleryTestPNG(tColor(111, 122, 133))); err != nil {
					t.Errorf("concurrent reMate.Save(mateNew): %v", err)
				}
			}()
			rebuildWG.Wait()
			saveWG.Wait()
			a.bmMediaWork.Wait()
			drainPosts(post)

			// Reopen fresh from disk: manifest must be healthy and contain both rebuilt and concurrently saved entries.
			diskMain, err := bookmarkmedia.Open(root, owner)
			if err != nil || diskMain == nil {
				t.Fatalf("reopen main from disk after rebuild: st=%v err=%v", diskMain, err)
			}
			if !diskMain.Has(k1) || !diskMain.Has(kNew) {
				t.Fatalf("disk main state mismatch after rebuild: has(k1)=%v has(kNew)=%v", diskMain.Has(k1), diskMain.Has(kNew))
			}
			if stats := diskMain.Stats(); stats.MissingFiles != 0 || stats.Count != 2 {
				t.Fatalf("disk main stats = %+v, want Count=2 MissingFiles=0", stats)
			}
			diskMate, err := bookmarkmedia.Open(bookmarkMateRoot(root), owner)
			if err != nil || diskMate == nil {
				t.Fatalf("reopen mate from disk after rebuild: st=%v err=%v", diskMate, err)
			}
			if !diskMate.Has(mate1) || !diskMate.Has(mateNew) {
				t.Fatalf("disk mate state mismatch after rebuild: has(mate1)=%v has(mateNew)=%v", diskMate.Has(mate1), diskMate.Has(mateNew))
			}
			if stats := diskMate.Stats(); stats.MissingFiles != 0 || stats.Count != 2 {
				t.Fatalf("disk mate stats = %+v, want Count=2 MissingFiles=0", stats)
			}

			a.resetSession()
			a.forgetAccount()
		}()

		for range 4 {
			runtime.GC()
		}
		if mainWeak.Value() != nil || mateWeak.Value() != nil {
			t.Fatalf("old stores not reclaimed after rebuild finished and session switched: mainAlive=%v mateAlive=%v",
				mainWeak.Value() != nil, mateWeak.Value() != nil)
		}
		a.pruneBookmarkMediaStores()
		if len(a.bmMediaStores) != 0 {
			t.Fatalf("bmMediaStores not pruned after GC: got %d entries, want 0", len(a.bmMediaStores))
		}
		got, err := os.ReadFile(sentinelPath)
		if err != nil || !bytes.Equal(got, sentinelData) {
			t.Fatalf("offline sentinel changed: err=%v got=%x", err, got)
		}
	})
}
