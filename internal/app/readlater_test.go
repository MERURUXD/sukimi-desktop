package app

import (
	"github.com/egoist/mygo/ui"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func laterKey(id int) string { return apitest.AccountKey(apitest.UserID, marks.Key(marks.Later, id)) }

func laterIDs(h *harness) []int {
	var ids []int
	for _, m := range h.a.visible {
		ids = append(ids, m.id)
	}
	slices.Sort(ids)
	return ids
}

func TestLaterTabListsMarksFromWebIncludingOutsideLibrary(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	// Work 9 is not in Library. None is finished, so sweepLater will not remove them.
	h.fake.SetGlobalMeta(laterKey(2), "1800000000")
	h.fake.SetGlobalMeta(laterKey(9), "1800000001")
	h.fake.SetGlobalMeta("sukimi.later.2.3", "1800000000")
	h.fake.SetGlobalMeta(laterKey(3), "坏值")
	h.connect()
	h.until("Read later tab", func() bool { return h.tt.HasText(zh.LibraryLaterTab(2)) })
	h.click(zh.LibraryLaterTab(2))
	h.until("Read later titles", func() bool { return h.a.shelf.category == laterCategory && len(h.a.visible) == 2 })
	if got := laterIDs(h); !slices.Equal(got, []int{2, 9}) {
		t.Fatalf("Unexpected titles in Read later: %v", got)
	}
	if !h.tt.HasText("虚构作品 9") {
		t.Fatal("A title outside the library was not shown")
	}
	// Sort by the time added to Read Later, not when added to Library.
	act(func() { h.a.shelf.sort, h.a.shelf.desc = "added", true })()
	h.tt.Frame()
	if h.a.visible[0].id != 9 {
		t.Fatalf("Sorting by date added used the library's addition time: %s came first", h.a.visible[0].title)
	}
}

func TestLaterAutoRemovesWorksReadAfterAdding(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	// Fake work 4 has no unread chapters and was last read at 1750003000. A Read Later entry added before that counts as finished; a later entry does not.
	h.fake.SetGlobalMeta(laterKey(4), "1700000000")
	h.fake.Mangas = 5
	h.fake.SetGlobalMeta(laterKey(2), "1700000000")
	h.connect()
	h.until("finished title removed automatically", func() bool {
		_, ok := h.fake.GlobalMeta(laterKey(4))
		return !ok
	})
	if _, ok := h.fake.GlobalMeta(laterKey(2)); !ok {
		t.Fatal("An unfinished title was also removed")
	}
	h.until("tab count updated", func() bool { return h.tt.HasText(zh.LibraryLaterTab(1)) })
}

func TestLaterToggleFromDetail(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") && h.a.marksReady(marks.Later) })
	if h.tt.HasText(zh.LibraryLaterTab(0)) {
		t.Fatal("The tab was shown with no Read later titles")
	}
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.ShelfButtonCount(1)) // The category it is in.
	h.settle()
	h.click(zh.LibraryReadLater())
	h.until("added to Read Later", func() bool {
		_, ok := h.fake.GlobalMeta(laterKey(1))
		return ok && h.a.isLater(1)
	})
	value, _ := h.fake.GlobalMeta(laterKey(1))
	if at, err := strconv.ParseInt(value, 10, 64); err != nil || at <= 0 {
		t.Fatalf("Addition time was written as %q; the web client expects integer seconds", value)
	}
	if !h.tt.Checked(zh.LibraryReadLater()) {
		t.Fatal("The menu item was not checked after adding the title to Read later")
	}
	h.click(zh.LibraryReadLater())
	h.until("title removed from Read later", func() bool {
		_, ok := h.fake.GlobalMeta(laterKey(1))
		return !ok && !h.a.isLater(1)
	})
}

func TestLaterHiddenWithoutAccount(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.NoUser = true
	h.fake.SetGlobalMeta(laterKey(1), "1800000000")
	h.connect()
	h.until("library loads normally", func() bool { return len(h.a.visible) == 3 && h.a.marks.noUser })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	if h.tt.HasText(zh.LibraryReadLater()) || h.tt.HasText(zh.LibraryRemoveFromLater()) {
		t.Fatal("Read later was shown even though no account could be found")
	}
	if h.fake.MetaWrites() != 0 {
		t.Fatal("A favorite mark was written without a known account")
	}
}

func TestLaterOldReadDoesNotUndoWrite(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.until("updated reading progress", func() bool { return h.a.marksReady(marks.Later) && !h.a.marks.loads[marks.Later].busy })
	ready, release := gateDownloadResponse(t, h, "GlobalMetas")
	h.a.loadMarks(marks.Later)
	waitGatedResponse(t, ready)
	h.setShelf(onLater, true, 1)
	h.until("write completed", func() bool { return h.a.isLater(1) && !h.a.markPending(marks.Later, 1) })
	close(release)
	h.until("old read returns", func() bool { return !h.a.marks.loads[marks.Later].busy })
	if !h.a.isLater(1) {
		t.Fatal("A stale read overwrote the title just added to Read later")
	}
}

func TestLaterReachableWithEmptyLibrary(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 0
	h.fake.SetGlobalMeta(laterKey(9), "1800000000")
	h.connect()
	h.until("Read later tab", func() bool { return h.tt.HasText(zh.LibraryLaterTab(1)) })
	if !h.tt.HasText(zh.LibraryNoLibrary()) {
		t.Fatalf("Incorrect All tab notice for an empty library: %q", h.tt.Texts())
	}
	h.click(zh.LibraryLaterTab(1))
	h.until("Read later titles", func() bool { return h.tt.HasText("虚构作品 9") })
	if err := h.tt.RightClick("虚构作品 9"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.openSubmenu()
	for _, label := range []string{zh.LibraryAddToLibrary(), zh.LibraryReadLater()} {
		if !h.tt.HasText(label) {
			t.Fatalf("The context menu is missing %q: %q", label, h.tt.Texts())
		}
	}
	if !h.tt.Checked(zh.LibraryReadLater()) {
		t.Fatal("The context menu was not checked for a title in Read later")
	}
	for _, label := range []string{zh.LibraryRemoveFromLibrary(), zh.LibraryShelve(), zh.LibraryMarkAllRead()} {
		if h.tt.HasText(label) {
			t.Fatalf("The context menu offered %q for a title outside the library", label)
		}
	}
	h.click(zh.LibraryReadLater())
	h.until("remove", func() bool {
		_, ok := h.fake.GlobalMeta(laterKey(9))
		return !ok && h.tt.HasText(zh.LibraryNoLibrary())
	})
}

func TestLaterBulkRemoveAndFailedWrite(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	for _, id := range []int{1, 2, 9} {
		h.fake.SetGlobalMeta(laterKey(id), "1800000000")
	}
	h.connect()
	h.until("Read later tab", func() bool { return h.tt.HasText(zh.LibraryLaterTab(3)) })
	h.click(zh.LibraryLaterTab(3))
	h.until("Read later titles", func() bool { return len(h.a.visible) == 3 })
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 1")
	h.click("虚构作品 9")
	for _, label := range []string{zh.LibraryBulkMarkRead(), zh.LibraryBulkDownloadUnread(), zh.LibraryRemoveFromLibrary()} {
		if h.tt.HasText(label) {
			t.Fatalf("The Read later bulk action bar showed the Library action %q", label)
		}
	}
	h.fake.SetFailWrites(true)
	h.click(zh.LibraryRemoveFromLater())
	h.until("write failure notice", func() bool {
		prefix := zh.ShelfTakeFailed(zh.LibraryReadLater(), "")
		s := h.shownText(prefix)
		return strings.HasPrefix(s, prefix) && strings.Contains(s, "元数据删除失败（测试）")
	})
	if len(h.a.laterItems()) != 3 {
		t.Fatal("The title disappeared from the list even though removal failed")
	}
	h.fake.SetFailWrites(false)
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 1")
	h.click("虚构作品 9")
	h.click(zh.LibraryRemoveFromLater())
	h.until("bulk removal", func() bool { return len(h.a.laterItems()) == 1 && !h.a.picking })
	if _, ok := h.fake.GlobalMeta(laterKey(2)); !ok {
		t.Fatal("An unselected title was also removed")
	}
}

func TestLaterUsesAccountZeroOnLegacyServer(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.UserError = "Validation error (FieldUndefined@[user]) : Field 'user' in type 'Query' is undefined"
	h.fake.SetGlobalMeta(apitest.AccountKey(0, marks.Key(marks.Later, 2)), "1800000000")
	h.connect()
	h.until("Read later for account 0", func() bool { return h.tt.HasText(zh.LibraryLaterTab(1)) })
}

func TestLaterVisual(t *testing.T) {
	dir := os.Getenv("SUKIMI_LATER_ARTIFACTS")
	if dir == "" {
		t.Skip("Run only to export Read later screenshots")
	}
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 8
	for _, id := range []int{2, 3, 9, 11} {
		h.fake.SetGlobalMeta(laterKey(id), strconv.Itoa(1800000000+id))
	}
	h.connect()
	h.until("Read later tab", func() bool { return h.tt.HasText(zh.LibraryLaterTab(4)) })
	save := func(name string) {
		t.Helper()
		h.until("cover", h.coversLoaded)
		h.tt.Advance(time.Second)
		h.tt.Frame()
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	h.click(zh.LibraryLaterTab(4))
	h.until("Read later titles", func() bool { return len(h.a.visible) == 4 })
	save("later-tab-light.png")
	h.tt.SetDark(true)
	save("later-tab-dark.png")
	h.click("虚构作品 9")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	save("later-detail-dark.png")
	h.tt.SetDark(false)
	save("later-detail-light.png")
}

// Finished works stay when auto-removal is off and are removed immediately when it is enabled in Settings.
func TestLaterAutoRemoveSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 5
	h.fake.SetGlobalMeta(laterKey(4), "1700000000")
	h.a.cfg.LaterAutoRemove = "off"
	h.connect()
	h.until("Read later loaded", func() bool { return slices.Contains(h.a.laterList.got, 4) && !h.a.laterList.busy })
	h.tt.Advance(100 * time.Millisecond)
	if _, ok := h.fake.GlobalMeta(laterKey(4)); !ok {
		t.Fatal("The finished title was removed even though automatic removal was disabled")
	}
	h.openSettings(zh.SettingsTabLibrary())
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 2000, false, 0)
	h.tt.Frame()
	h.click(zh.SettingsLaterAutoRemoveSwitch())
	h.until("finished title removed after enabling automatic removal", func() bool {
		_, ok := h.fake.GlobalMeta(laterKey(4))
		return !ok
	})
	if h.a.cfg.LaterAutoRemove != "" {
		t.Errorf("Toggle persisted as %q", h.a.cfg.LaterAutoRemove)
	}
}
