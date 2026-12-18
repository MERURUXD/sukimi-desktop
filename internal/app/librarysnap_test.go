package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// snapHarness connects and waits for the library snapshot to save.
func snapHarness(t *testing.T, auth string) *harness {
	t.Helper()
	h := newHarness(t, auth, nil, "")
	h.useSnaps()
	return h
}

// useSnaps creates a temporary snapshot directory. Before deleting it, wait for queued writes with a Load behind them.
func (h *harness) useSnaps() {
	snaps := openSnaps(h.t.TempDir())
	h.a.snaps = snaps
	h.t.Cleanup(func() { snaps.Load("", backend.Account{}, "", new(any)) })
}

func (h *harness) snapSaved() bool {
	_, ok := loadLibrarySnap(h.a.snaps, h.owner(), backend.Suwayomi)
	return ok
}

func unreadOf(h *harness, id int) int {
	if m := h.a.mangaByID(id); m != nil {
		return m.unread
	}
	return -1
}

func TestLibrarySnapShownUntilFreshArrives(t *testing.T) {
	h := snapHarness(t, "NONE")
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 3 })
	h.until("snapshot saved", h.snapSaved)
	titles := shownTitles(h)
	oldUnread := unreadOf(h, 1)

	changed := apitest.FakeManga(1)
	changed.Unread = oldUnread + 5
	h.fake.SetManga(1, changed)
	h.fake.Mangas = 4
	release := h.fake.Hold("Library")
	defer release()
	h.a.connect()
	h.until("snapshot displayed first", func() bool { return h.a.libraryStale && len(h.a.visible) == 3 })
	if got := shownTitles(h); !slices.Equal(got, titles) {
		t.Fatalf("Snapshot library = %q, previous library = %q", got, titles)
	}
	if unreadOf(h, 1) != oldUnread {
		t.Fatal("Snapshot did not retain the previous unread count")
	}
	if !h.a.busy {
		t.Fatal("Snapshot should still be loading, with the leave warning deferred until the current library arrives")
	}
	h.until("snapshot covers", h.coversLoaded)

	h.a.markLibrary([]int{1}, true)
	h.until("blocked-action notice", func() bool { return h.tt.HasText(zh.LibraryStillRefreshing()) })
	if h.a.libraryWriting || h.fake.Requests("LibraryChapterStates") != 0 || h.fake.Requests("MarkChapters") != 0 {
		t.Fatal("Library should not change while the snapshot is shown")
	}

	release()
	h.until("latest version shown", func() bool { return !h.a.libraryStale && !h.a.busy && len(h.a.visible) == 4 })
	if unreadOf(h, 1) != oldUnread+5 {
		t.Fatalf("Current library unread count = %d, want %d", unreadOf(h, 1), oldUnread+5)
	}
	if !h.a.startLibraryAction() {
		t.Fatal("Library changes remained blocked after the latest library arrived")
	}
	h.a.endLibraryWrite()
}

func TestLibrarySnapStaysWhenRefreshFails(t *testing.T) {
	h := snapHarness(t, "NONE")
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 3 })
	h.until("snapshot saved", h.snapSaved)
	h.fake.SetFailOperation("Library", true)
	h.a.connect()
	// Fetch failure and snapshot load can complete in either order. Apply the snapshot even if failure arrives first.
	h.until("failed refresh with snapshot still visible", func() bool { return h.a.libraryErr != nil && !h.a.busy && h.a.libraryStale })
	if len(h.a.visible) != 3 {
		t.Fatalf("Refresh failure should retain the snapshot: stale=%t, %d works displayed", h.a.libraryStale, len(h.a.visible))
	}
	h.settle()
	if !h.tt.HasText(h.a.libraryErr(h.a.messages())) {
		t.Fatal("Refresh failure was not shown below the Library heading")
	}
	h.fake.SetFailOperation("Library", false)
	h.a.loadLibrary()
	h.until("retry success", func() bool { return !h.a.libraryStale && h.a.libraryErr == nil && !h.a.busy })
}

func TestLibrarySnapNotUsedAfterLoginAndDroppedOnSignOut(t *testing.T) {
	h := snapHarness(t, "UI_LOGIN")
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
	h.settle()
	h.login(apitest.Password)
	h.until("library", func() bool { return len(h.a.visible) == 3 })
	h.until("snapshot saved", h.snapSaved)

	act(func() { h.a.signOut() })()
	if h.snapSaved() {
		t.Fatal("Snapshot remained after signing out")
	}

	// Do not show the previous account's snapshot when signing in again, possibly as someone else. Delete it instead.
	lib := backend.Library{Categories: []backend.Category{}, Manga: []backend.Manga{{}}}
	act(func() {
		h.a.snaps.Save(h.a.snaps.Ticket(), librarySnapName, h.owner(), snapVersion(backend.Suwayomi, librarySnapFormat), &lib)
	})()
	if !h.snapSaved() {
		t.Fatal("Could not create an old snapshot for the test")
	}
	release := h.fake.Hold("Library")
	defer release()
	h.settle()
	act(func() { h.a.username = "" })() // The username remains in the field after signing out.
	h.login(apitest.Password)
	h.until("main window", func() bool { return h.a.screen == screenMain })
	h.settle()
	if h.snapSaved() || h.a.libraryStale || len(h.a.mangas) != 0 {
		t.Fatalf("Login used an old snapshot: snapshot present=%t, stale=%t, library size=%d works", h.snapSaved(), h.a.libraryStale, len(h.a.mangas))
	}
}

// Ignore snapshots missing the category or work list, which were added later.
func TestLibrarySnapNeedsFullResponse(t *testing.T) {
	s := openSnaps(t.TempDir())
	version := snapVersion(backend.Suwayomi, librarySnapFormat)
	lib := backend.Library{Manga: []backend.Manga{}}
	s.Save(s.Ticket(), librarySnapName, suwayomiAccount("http://a.test"), version, &lib)
	if _, ok := loadLibrarySnap(s, suwayomiAccount("http://a.test"), backend.Suwayomi); ok {
		t.Fatal("Snapshot without a category list was used")
	}
	lib.Categories = []backend.Category{}
	s.Save(s.Ticket(), librarySnapName, suwayomiAccount("http://a.test"), version, &lib)
	if _, ok := loadLibrarySnap(s, suwayomiAccount("http://a.test"), backend.Suwayomi); !ok {
		t.Fatal("Could not read the complete snapshot")
	}
	if _, ok := loadLibrarySnap(s, suwayomiAccount("http://a.test"), backend.Shiki); ok {
		t.Fatal("Snapshot from a different backend type was used")
	}
	if openSnaps("") != nil {
		t.Fatal("Snapshot should not be saved when no directory is configured")
	}
}

// A work finished in the snapshot may have new chapters on the server. Do not automatically remove it from Read Later based on snapshot unread counts.
func TestLaterSweepWaitsForFreshLibrary(t *testing.T) {
	h := snapHarness(t, "NONE")
	key := apitest.AccountKey(apitest.UserID, marks.Key(marks.Later, 1))
	h.fake.SetGlobalMeta(key, "1700000000")
	caught := apitest.FakeManga(1)
	caught.Unread, caught.LastReadAt = 0, 1_760_000_000
	h.fake.SetManga(1, caught)
	h.a.cfg.LaterAutoRemove = "off"
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 3 })
	h.until("snapshot saved", h.snapSaved)

	h.a.cfg.LaterAutoRemove = ""
	unread := caught
	unread.Unread = 3
	h.fake.SetManga(1, unread)
	release := h.fake.Hold("Library")
	defer release()
	h.a.connect()
	h.until("Read Later from the snapshot", func() bool { return h.a.libraryStale && len(h.a.laterItems()) == 1 && !h.a.laterList.busy })
	h.settle()
	release()
	h.until("latest library data", func() bool { return !h.a.libraryStale && !h.a.busy })
	h.settle()
	if _, ok := h.fake.GlobalMeta(key); !ok || h.fake.Requests("DeleteGlobalMetas") != 0 {
		t.Fatal("A work was removed from Read Later based on the snapshot's stale unread count")
	}
}

// Snapshot categories can yield an incorrect per-work NSFW write, so block it until live data arrives.
func TestNSFWMangaWriteWaitsForFreshLibrary(t *testing.T) {
	h := snapHarness(t, "NONE")
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 3 })
	h.until("snapshot saved", h.snapSaved)
	release := h.fake.Hold("Library")
	defer release()
	h.a.connect()
	h.until("snapshot and marks", func() bool { return h.a.libraryStale && h.a.marksReady(marks.NSFW) })
	writes := h.fake.Requests("SetGlobalMeta") + h.fake.Requests("SetGlobalMetas") + h.fake.Requests("DeleteGlobalMetas")
	h.a.setNSFW([]*manga{h.a.mangaByID(1)}, true)
	h.until("blocked-action notice", func() bool { return h.tt.HasText(zh.LibraryStillRefreshing()) })
	if got := h.fake.Requests("SetGlobalMeta") + h.fake.Requests("SetGlobalMetas") + h.fake.Requests("DeleteGlobalMetas"); got != writes {
		t.Fatal("An individual work's NSFW flag changed while the snapshot was shown")
	}
}

// If the live library fetch fails, do not use the snapshot to count updates while away or consume the away timestamp. A successful retry can still notify.
func TestAwayCheckWaitsForFreshLibrary(t *testing.T) {
	h := snapHarness(t, "NONE")
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 3 })
	h.until("snapshot saved", h.snapSaved)

	h.a.cfg.LeftAt, h.a.cfg.LeftUser = 1_750_000_000, apitest.UserID
	h.fake.SetFailOperation("Library", true)
	h.a.connect()
	h.until("failed refresh and chapter marked as read", func() bool { return h.a.libraryErr != nil && !h.a.busy && h.a.marksReady(marks.Favorite) })
	h.settle()
	if h.a.awayState.since == 0 || h.a.awayState.shown != 0 {
		t.Fatalf("Updates-while-away notice used the snapshot after a failed refresh: since=%d shown=%d", h.a.awayState.since, h.a.awayState.shown)
	}
	h.fake.SetFailOperation("Library", false)
	h.a.loadLibrary()
	h.until("updates-while-away notice after retry", func() bool { return h.a.awayState.shown > 0 })
}

// A finished work in the snapshot may have left Library and gained chapters. Its absence from the live library is no reason to remove it from Read Later using stale data.
func TestLaterSweepUsesFreshDataForWorkLeftLibrary(t *testing.T) {
	h := snapHarness(t, "NONE")
	key := apitest.AccountKey(apitest.UserID, marks.Key(marks.Later, 3))
	h.fake.SetGlobalMeta(key, "1700000000")
	caught := apitest.FakeManga(3)
	caught.Unread, caught.LastReadAt = 0, 1_760_000_000
	h.fake.SetManga(3, caught)
	h.a.cfg.LaterAutoRemove = "off"
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 3 })
	h.until("snapshot saved", h.snapSaved)

	h.a.cfg.LaterAutoRemove = ""
	unread := caught
	unread.Unread = 3
	h.fake.SetManga(3, unread)
	h.fake.Mangas = 2
	release := h.fake.Hold("Library")
	defer release()
	h.a.connect()
	h.until("Read Later from the snapshot", func() bool { return h.a.libraryStale && len(h.a.laterItems()) == 1 && !h.a.laterList.busy })
	release()
	h.until("latest library and resync", func() bool {
		return !h.a.libraryStale && !h.a.busy && !h.a.laterList.busy && len(h.a.mangas) == 2
	})
	h.settle()
	if _, ok := h.fake.GlobalMeta(key); !ok || h.fake.Requests("DeleteGlobalMetas") != 0 {
		t.Fatal("A work no longer in the library was removed from Read Later based on the snapshot")
	}
	if items := h.a.laterItems(); len(items) != 1 || items[0].unread != 3 {
		t.Fatal("Read Later did not use the latest data")
	}
}
