package app

import (
	"image/color"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func favoriteKey(id int) string {
	return apitest.AccountKey(apitest.UserID, marks.Key(marks.Favorite, id))
}

func visibleIDs(h *harness) []int {
	var ids []int
	for _, m := range h.a.visible {
		ids = append(ids, m.id)
	}
	return ids
}

func TestFavoriteTabListsLibraryMarksAndPinsThem(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(favoriteKey(3), "1800000000")
	h.fake.SetGlobalMeta(favoriteKey(9), "1800000000") // Works outside Library are not listed.
	h.fake.SetGlobalMeta("sukimi.favorite.2.1", "1800000000")
	h.fake.SetGlobalMeta(favoriteKey(2), "坏值")
	h.connect()
	h.until("favorites badge", func() bool { return h.tt.HasText(zh.LibraryFavoriteTab(1)) })
	if got := visibleIDs(h); len(got) != 3 || got[0] != 3 {
		t.Fatalf("Favorites were not pinned in All: %v", got)
	}
	h.click(zh.LibraryFavoriteTab(1))
	h.until("Favorite titles", func() bool { return h.a.shelf.category == favoriteCategory && slices.Equal(visibleIDs(h), []int{3}) })
	h.fake.SetGlobalMeta(laterKey(1), "1800000000")
	h.a.loadMarks(marks.Later)
	h.until("both badges visible", func() bool { return h.tt.HasText(zh.LibraryLaterTab(1)) })
	tabs := h.a.cache.tabs
	if len(tabs) < 2 || tabs[len(tabs)-2].id != favoriteCategory || tabs[len(tabs)-1].id != laterCategory {
		t.Fatalf("Unexpected tab order: %v", tabs)
	}
}

func TestFavoriteToggleFromDetail(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") && h.a.marksReady(marks.Favorite) })
	if h.tt.HasText(zh.LibraryFavoriteTab(0)) {
		t.Fatal("The tab was visible with no favorites")
	}
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.LibraryFavorite())
	h.until("mark as favorite", func() bool {
		_, ok := h.fake.GlobalMeta(favoriteKey(1))
		return ok && h.a.isFavorite(1) && h.tt.HasText(zh.LibraryUnfavorite())
	})
	value, _ := h.fake.GlobalMeta(favoriteKey(1))
	if at, err := strconv.ParseInt(value, 10, 64); err != nil || at <= 0 {
		t.Fatalf("Mark timestamp was stored as %q; the web client expects integer seconds", value)
	}
	h.click(zh.LibraryUnfavorite())
	h.until("remove from favorites", func() bool {
		_, ok := h.fake.GlobalMeta(favoriteKey(1))
		return !ok && !h.a.isFavorite(1)
	})
}

func TestFavoriteBulkSetsInOneRequestAndSkipsOutsideLibrary(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 3 && h.a.marksReady(marks.Favorite) })
	h.a.setFavorites([]int{1, 2, 9}, true)
	h.until("write complete", func() bool { return h.a.isFavorite(1) && h.a.isFavorite(2) })
	if n := h.fake.Requests("SetGlobalMetas"); n != 1 {
		t.Fatalf("Bulk selection issued %d writes", n)
	}
	if _, ok := h.fake.GlobalMeta(favoriteKey(9)); ok {
		t.Fatal("A title outside the library was marked as a favorite")
	}
	v1, _ := h.fake.GlobalMeta(favoriteKey(1))
	v2, _ := h.fake.GlobalMeta(favoriteKey(2))
	if v1 == "" || v1 != v2 {
		t.Fatalf("Mark timestamps differ within one batch: %q %q", v1, v2)
	}
	if !h.a.allFavorite([]int{1, 2, 9}) || h.a.allFavorite([]int{1, 3}) {
		t.Fatal("The bulk action bar chose the wrong removal state")
	}
	h.a.setFavorites([]int{1, 2}, false)
	h.until("cancellation", func() bool { return !h.a.isFavorite(1) && !h.a.isFavorite(2) })
}

func TestFavoriteHiddenWithoutAccount(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.NoUser = true
	h.fake.SetGlobalMeta(favoriteKey(1), "1800000000")
	h.connect()
	h.until("library loads normally", func() bool { return len(h.a.visible) == 3 && h.a.marks.noUser })
	if h.tt.HasText(zh.LibraryFavoriteTab(1)) {
		t.Fatal("Favorites were visible without a known account")
	}
	h.a.setFavorites([]int{2}, true)
	h.settle()
	if h.fake.MetaWrites() != 0 {
		t.Fatal("A favorite mark was written without a known account")
	}
}

// In the fake data, work 1 has a later most-recent chapter fetch time than work 2.
func TestFavoriteAwayPromptAfterLongAbsence(t *testing.T) {
	h := newHarness(t, "NONE", nil, "self") // Switching servers clears the time the user left the window.
	m1, m2 := apitest.FakeManga(1), apitest.FakeManga(2)
	h.a.cfg.LeftAt, h.a.cfg.LeftUser = (m1.FetchedAt+m2.FetchedAt)/2, apitest.UserID
	for _, id := range []int{1, 2} {
		h.fake.SetGlobalMeta(favoriteKey(id), "1700000000")
	}
	h.a.start() // The server is already remembered, so startup connects directly.
	h.until("leave notice", func() bool { return h.tt.HasText(zh.LibraryFavoriteUpdates(1)) })
	h.click(zh.LibraryFavoriteUpdatesOpen(1))
	h.until("open Favorites", func() bool { return h.a.shelf.category == favoriteCategory && h.a.awayState.shown == 0 })
}

func TestFavoriteAwayPromptSkipsShortAbsenceAndOtherAccount(t *testing.T) {
	for name, left := range map[string]func(*config){
		"离开太短": func(c *config) { c.LeftAt, c.LeftUser = time.Now().Unix()-60, apitest.UserID },
		"别的账号": func(c *config) { c.LeftAt, c.LeftUser = 1, apitest.UserID+1 },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "self")
			left(h.a.cfg)
			h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
			h.a.start() // The server is already remembered, so startup connects directly.
			h.until("updated reading progress", func() bool { return h.a.marksReady(marks.Favorite) && h.tt.HasText(zh.LibraryFavoriteTab(1)) })
			h.settle()
			if h.a.awayState.shown != 0 || h.a.awayState.since != 0 {
				t.Fatalf("Unexpected notification: %+v", h.a.awayState)
			}
		})
	}
}

func TestFavoriteAwayClearedOnServerSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cfg.LeftAt, h.a.cfg.LeftUser = 1, apitest.UserID
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("updated reading progress", func() bool { return h.tt.HasText(zh.LibraryFavoriteTab(1)) })
	h.settle()
	if h.a.cfg.LeftAt != 0 || h.a.awayState.shown != 0 {
		t.Fatalf("The departure timestamp from the old server was used after switching servers: %d %d", h.a.cfg.LeftAt, h.a.awayState.shown)
	}
}

func TestFavoriteAwayRecordsLeaveAndReloadsOnReturn(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("updated reading progress", func() bool { return h.tt.HasText(zh.LibraryFavoriteTab(1)) && !h.a.busy })
	h.a.leaveWindow()
	if h.a.cfg.LeftAt == 0 || h.a.cfg.LeftUser != apitest.UserID {
		t.Fatalf("The departure timestamp was not recorded: %d %d", h.a.cfg.LeftAt, h.a.cfg.LeftUser)
	}
	first := h.a.cfg.LeftAt
	h.a.leaveWindow()
	if h.a.cfg.LeftAt != first {
		t.Fatal("A duplicate leave event changed the departure timestamp")
	}
	loads := h.fake.Requests("Library")
	h.a.backToWindow()
	h.settle()
	if h.fake.Requests("Library") != loads || h.a.awayState.shown != 0 {
		t.Fatal("A short absence triggered a reload or notification")
	}
	h.a.leaveWindow()
	h.a.cfg.LeftAt = apitest.FakeManga(1).FetchedAt - 10
	h.a.backToWindow()
	h.until("Notification after reload", func() bool { return h.fake.Requests("Library") > loads && h.a.awayState.shown == 1 })
}

func TestFavoritesFirstKeepsOrderWithinGroups(t *testing.T) {
	list := []*manga{{id: 1}, {id: 2}, {id: 3}, {id: 4}}
	got := favoritesFirst(list, map[int]int64{4: 1, 2: 1})
	var ids []int
	for _, m := range got {
		ids = append(ids, m.id)
	}
	if !slices.Equal(ids, []int{2, 4, 1, 3}) {
		t.Fatalf("Order after moving favorites to the top: %v", ids)
	}
}

// Library covers get a star at the top right, and the sort menu can disable pinning favorite works first.
func TestFavoriteBadgeAndFirstSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(favoriteKey(3), "1800000000")
	h.connect()
	h.until("favorite pinned first", func() bool { got := visibleIDs(h); return len(got) == 3 && got[0] == 3 })
	if _, ok := h.tt.Find(zh.LibraryFavoriteBadge()); !ok {
		t.Fatalf("Missing favorite star on the cover; UI text: %q", h.tt.Texts())
	}
	h.click(zh.LibrarySort())
	h.tt.Advance(time.Second)
	h.click(zh.LibraryFavoriteFirst())
	h.until("favorite no longer pinned", func() bool { return visibleIDs(h)[0] != 3 })
	if h.a.cfg.FavoriteFirst != "off" {
		t.Errorf("Toggle persisted as %q", h.a.cfg.FavoriteFirst)
	}
}

// Context menus in Updates and History can star a work or add it to Read Later.
func TestMarkEntriesInUpdatesAndHistoryMenus(t *testing.T) {
	h := updatesHarness(t, 1)
	h.until("marks loaded", func() bool { return h.a.marksReady(marks.Favorite) && h.a.marksReady(marks.Later) })
	pick := func(row, item string) {
		t.Helper()
		if err := h.tt.RightClick(row); err != nil {
			t.Fatal(err)
		}
		h.tt.Frame()
		h.click(item)
	}
	pick(zh.UpdatesGroupUnreadLabel("虚构作品 1", zh.UpdatesChapterCount(2), 2, zh.FormatToday(), "00:30"), zh.LibraryFavorite())
	h.until("mark as favorite", func() bool { _, ok := h.fake.GlobalMeta(favoriteKey(1)); return ok })
	pick(zh.UpdatesGroupUnreadLabel("虚构作品 1", zh.UpdatesChapterCount(2), 2, zh.FormatToday(), "00:30"), zh.LibraryReadLater())
	h.until("added to Read Later", func() bool { _, ok := h.fake.GlobalMeta(laterKey(1)); return ok })

	hh := historyHarness(t, nil)
	hh.until("marks loaded", func() bool { return hh.a.marksReady(marks.Later) })
	if err := hh.tt.RightClick("虚构作品 1"); err != nil {
		t.Fatal(err)
	}
	hh.tt.Frame()
	hh.click(zh.LibraryReadLater())
	hh.until("Added to Read Later from History", func() bool { _, ok := hh.fake.GlobalMeta(laterKey(1)); return ok })
}

// If a library write is in flight when the window regains focus, run the blocked reload after the write and report updates from the time away.
func TestBackToWindowReloadsAfterLibraryWrite(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("library and marks", func() bool { return h.tt.HasText(zh.LibraryFavoriteTab(1)) && !h.a.busy })

	h.a.leaveWindow()
	h.a.cfg.LeftAt = apitest.FakeManga(1).FetchedAt - 10
	// Return to the window while a library write is still in flight. Adding a work, checking matching titles, postponing, and migration preflight can all hold this gate.
	h.a.libraryWriting = true
	h.a.backToWindow()
	// Finish the write through the production path so the blocked reload is resumed here.
	h.a.endLibraryWrite()

	// Success is the bottom banner reporting N works updated while away. The comparison should consume and clear since.
	h.until("Notice for updates while away", func() bool {
		return h.a.awayState.shown > 0 && h.a.awayState.since == 0
	})
	if n := h.a.awayState.shown; !h.tt.HasText(zh.LibraryFavoriteUpdates(n)) {
		t.Fatalf("No footer notice for updates while away after returning to the window (shown=%d); UI text: %q", n, h.tt.Texts())
	}
}

// Filter counts in the favorites and Read Later tabs must agree with their lists. Counting by category previously returned zero for both.
func TestFilterCountOnMarkTabs(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(favoriteKey(3), "1800000000")
	h.fake.SetGlobalMeta(laterKey(1), "1800000000")
	h.fake.SetGlobalMeta(laterKey(9), "1800000000") // Read Later also shows works outside Library.
	h.tt.Resize(1400, 700)                          // Both mark tabs must be visible in the category bar so they can be clicked.
	h.connect()
	h.until("both badges", func() bool { return h.tt.HasText(zh.LibraryFavoriteTab(1)) && h.tt.HasText(zh.LibraryLaterTab(2)) })
	for _, tc := range []struct {
		tab  string
		want int
	}{{zh.LibraryFavoriteTab(1), 1}, {zh.LibraryLaterTab(2), 2}} {
		h.click(tc.tab)
		h.until(tc.tab, func() bool { return len(h.a.visible) == tc.want })
		h.click(zh.LibraryFilter())
		h.tt.Advance(time.Second)
		h.until("filter panel count", func() bool { return h.tt.HasText(zh.LibraryFilterApply(tc.want)) })
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Advance(time.Second)
		h.until("filter panel collapsed", func() bool { return !h.a.filterOpen })
	}
}

// The two selected circular buttons in the detail header need the same fill. Ordinary selected gray is barely visible on the cover-tinted backdrop.
func TestDetailFavoriteTintMatchesInLibrary(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") && h.a.marksReady(marks.Favorite) })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.LibraryFavorite())
	h.until("mark as favorite", func() bool { return h.a.isFavorite(1) && h.tt.HasText(zh.LibraryUnfavorite()) })
	h.tt.ClickAt(ui.Point{}) // Move the pointer off the buttons to avoid including the hover color.
	h.settle()

	// Sample just outside the icon on the left side of each circle button.
	img := h.tt.Image()
	k := float32(img.Bounds().Dx()) / testerW
	face := func(label string) color.RGBA {
		r, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("Could not find %q; visible text %q", label, h.tt.Texts())
		}
		return img.RGBAAt(int((r.X+6)*k), int((r.Y+r.H/2)*k))
	}
	lib, fav := face(zh.DetailInLibrary()), face(zh.LibraryUnfavorite())
	if g := colorGap(lib, fav); g > 4 {
		t.Errorf("Favorite tint %v and in-library tint %v differ by %d", fav, lib, g)
	}
}
