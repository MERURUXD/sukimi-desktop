package app

import (
	"image"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func TestLibraryBulkMarkAcrossMangasAndResetUnreadProgress(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 1")
	h.click("虚构作品 3")
	h.click(zh.LibraryBulkMarkRead())
	h.until("both manga caught up", func() bool {
		return !h.a.libraryWriting && h.a.mangas[0].unread == 0 && h.a.mangas[2].unread == 0
	})
	for _, id := range []int{1001, 1002, 3001, 3002} {
		if !h.fake.ChapterState(id).Read {
			t.Fatalf("Chapter %d was not marked read", id)
		}
	}
	if h.fake.ChapterState(4002).Read {
		t.Fatal("Marking chapters changed an unselected title")
	}
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 1")
	h.click(zh.LibraryBulkMarkUnread())
	h.until("entire manga unread", func() bool { return !h.a.libraryWriting && h.a.mangas[0].unread == 2 })
	for _, id := range []int{1001, 1002} {
		c := h.fake.ChapterState(id)
		if c.Read || c.LastPage != 0 {
			t.Fatalf("Chapter %d was not reset to unread from the beginning", id)
		}
	}
	c := h.fake.ChapterState(1002)
	c.LastPage = 3
	h.fake.SetChapter(1002, c)
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 1")
	h.click(zh.LibraryBulkMarkUnread())
	h.until("progress reset for a partly read chapter marked unread", func() bool { return !h.a.libraryWriting && h.fake.ChapterState(1002).LastPage == 0 })
}

func TestLibrarySameTitleMatchesWebNormalization(t *testing.T) {
	for _, tc := range []struct{ title, want string }{
		{"Ｆｏｏ　ＢＡＲ！", "foobar"},
		{"foo-bar / ☀", "foobar"},
		{"ﾏﾝｶﾞ", "マンガ"},
		{"Oﬃce", "office"},
		{"CAFE\u0301", "café"},
		{"İ!", "i\u0307"},
		{"ΟΣ", "ος"},
		{"A\u0085B", "a\u0085b"},
		{"\uFEFF。！？ + ￥", ""},
		{"今朝搖曳依舊", "今朝摇曳依旧"},
		{"進擊的巨人", "进击的巨人"},
	} {
		if got := titleKey(tc.title); got != tc.want {
			t.Errorf("same-title comparison for %q: got %q, want %q", tc.title, got, tc.want)
		}
	}
	all := []*manga{{id: 1, title: "foo-bar"}, {id: 2, title: "ＦＯＯ ＢＡＲ"}, {id: 3, title: "Foo Bar！"}, {id: 4, title: "foo bar 2"}}
	matches := sameTitleMangas(all, all[1])
	if len(matches) != 2 || matches[0].id != 1 || matches[1].id != 3 {
		t.Fatalf("Same-title matching should exclude the original title and its sequel; got %v", titles(matches))
	}
	if len(sameTitleMangas([]*manga{{id: 1, title: "！？"}}, &manga{id: 2, title: "。"})) != 0 {
		t.Fatal("A title left empty by punctuation removal was treated as a match")
	}
}

func TestLibraryAddRefreshesMembershipAndKeepsCover(t *testing.T) {
	h := isolatedLibraryHarness(t)
	m := h.a.mangaRef(601, "虚构作品 601", "/api/v1/manga/601/thumbnail")
	m.image = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	cover := m.image
	m.tinted, m.hue, m.sat = true, .2, .3
	h.a.removedLibrary = map[int]bool{601: true}
	h.a.prepareLibraryAdd(m)
	h.until("manga added to the library", func() bool { return !h.a.libraryWriting && h.a.libraryAdd == nil && h.a.inLibrary(m) })
	if len(h.a.mangas) != 4 || h.a.mangaByID(601) == nil || m.image != cover || !m.tinted || m.sourceName == "" || m.added == 0 || m.total != 2 {
		t.Fatalf("Title data or cover was not retained after adding it to the library: %+v", m)
	}
	if h.a.removedLibrary[601] {
		t.Fatal("The old removal marker persisted after adding the title")
	}
	h.a.prepareLibraryAdd(m)
	if h.fake.Requests("AddLibraryManga") != 1 {
		t.Fatal("Adding a title already in the library repeated the write")
	}
	h.a.loadLibrary()
	h.until("library refetched", func() bool { return !h.a.busy })
	if len(h.a.mangas) != 4 || h.a.mangaByID(601) == nil {
		t.Fatal("Reloading the library dropped the newly added title or introduced the temporary placeholder ID")
	}
}

func TestLibraryAddWaitsForSameTitleConfirmationAndCanCancel(t *testing.T) {
	h := isolatedLibraryHarness(t)
	old := apitest.FakeManga(1)
	old.Title = "foo-bar"
	h.fake.SetManga(1, old)
	fresh := apitest.FakeManga(602)
	fresh.Title = "Ｆｏｏ　ＢＡＲ！"
	h.fake.SetManga(602, fresh)
	m := h.a.mangaRef(602, fresh.Title, "")
	h.a.prepareLibraryAdd(m)
	h.until("duplicate title check completed", func() bool { return h.a.libraryAdd != nil && h.a.libraryAdd.phase == libraryAddConfirm })
	op := h.a.libraryAdd
	if len(op.matches) != 1 || op.matches[0].id != 1 || h.fake.Requests("AddLibraryManga") != 0 || h.a.inLibrary(m) {
		t.Fatal("The latest same-title matches were not fetched from the server, or the title was added without confirmation")
	}
	h.a.cancelLibraryAdd()
	h.a.confirmLibraryAdd(op)
	if h.a.libraryAdd != nil || h.a.libraryWriting || h.fake.Requests("AddLibraryManga") != 0 {
		t.Fatal("The old confirmation still triggered a write after cancellation")
	}
	h.a.prepareLibraryAdd(m)
	h.until("repeat duplicate title check", func() bool { return h.a.libraryAdd != nil && h.a.libraryAdd.phase == libraryAddConfirm })
	h.a.confirmLibraryAdd(h.a.libraryAdd)
	h.until("confirmed add completed", func() bool { return h.a.libraryAdd == nil && !h.a.libraryWriting && h.a.inLibrary(m) })
	if len(h.a.mangas) != 4 || h.a.mangaByID(1) == nil || h.fake.Requests("AddLibraryManga") != 1 {
		t.Fatal("Adding anyway removed the old version or failed to add the new version")
	}
}

func TestLibraryAddFailureIsRetryable(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetFailWrites(true)
	m := h.a.mangaRef(601, "虚构作品 601", "")
	h.a.prepareLibraryAdd(m)
	h.until("add-to-library failure", func() bool { return h.a.libraryAdd != nil && h.a.libraryAdd.phase == libraryAddFailed })
	if h.a.inLibrary(m) || h.a.libraryWriting || h.shownText(zh.LibraryAddFailed("")) == "" {
		t.Fatal("The failure was reported as a successful add or the action did not become available again")
	}
	h.fake.SetFailWrites(false)
	h.a.confirmLibraryAdd(h.a.libraryAdd)
	h.until("add succeeds on retry", func() bool { return h.a.libraryAdd == nil && h.a.inLibrary(m) })
}

func TestLibraryAddCancellationCannotWriteAfterCheckReturns(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "Library")
	m := h.a.mangaRef(601, "虚构作品 601", "")
	h.a.prepareLibraryAdd(m)
	waitGatedResponse(t, ready)
	h.a.cancelLibraryAdd()
	close(release)
	h.until("check result received after cancellation", func() bool { return *applied == 1 })
	if h.a.libraryAdd != nil || h.a.libraryWriting || h.a.inLibrary(m) || h.fake.Requests("AddLibraryManga") != 0 {
		t.Fatal("A late check result added the title after the check was canceled")
	}
}

func TestLibraryAddOldSnapshotCannotRemoveNewMembership(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "Library")
	h.a.loadLibrary()
	waitGatedResponse(t, ready)
	m := h.a.mangaRef(601, "虚构作品 601", "")
	h.a.prepareLibraryAdd(m)
	h.until("new title added", func() bool { return h.a.libraryAdd == nil && h.a.inLibrary(m) })
	close(release)
	// Adding to Library also reloads marks, so more than four results can arrive.
	h.until("stale library response received", func() bool { return *applied >= 4 && !h.a.busy })
	if !h.a.inLibrary(m) || len(h.a.mangas) != 4 {
		t.Fatal("A stale library snapshot overwrote the newly added title")
	}
}

func TestLibraryAddSessionResetDiscardsOldResult(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "AddLibraryManga")
	h.a.prepareLibraryAdd(h.a.mangaRef(601, "虚构作品 601", ""))
	h.until("add-to-library write started", func() bool { return h.a.libraryAdd != nil && h.a.libraryAdd.phase == libraryAddSaving })
	waitGatedResponse(t, ready)
	h.a.resetSession()
	close(release)
	h.until("add-to-library result from the previous session received", func() bool { return *applied == 2 })
	if h.a.libraryAdd != nil || h.a.libraryWriting || len(h.a.mangas) != 0 || h.failures() != 0 {
		t.Fatal("A result from the previous session affected the new session's library or notice")
	}
}

func TestLibraryCategoryWritesKeepOtherCategoriesAndSelection(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.a.picking, h.a.picked = true, map[int]bool{1: true, 3: true}
	ids := []int{1, 3, 1}
	h.setShelf(shelfKey{shelfCategory, 2}, true, ids...)
	ids[0] = 2
	h.shelvesIdle()
	if !slices.Equal(h.a.mangaByID(1).categories, []int{1, 2}) || !slices.Equal(h.a.mangaByID(3).categories, []int{2}) {
		t.Fatal("Adding the category overwrote unrelated categories or did not update the entire selection")
	}
	if !h.a.picking || !h.a.picked[1] || !h.a.picked[3] {
		t.Fatal("The bulk selection was lost after changing categories")
	}
	h.setShelf(shelfKey{shelfCategory, 2}, false, 1, 3)
	h.shelvesIdle()
	if !slices.Equal(h.a.mangaByID(1).categories, []int{1}) || !h.a.mangaByID(3).inCategory(h.a.defaultCategory(), h.a.defaultCategory()) {
		t.Fatal("Removing the category changed unrelated categories or did not restore Default")
	}
	h.a.loadLibrary()
	h.until("categories reloaded", func() bool { return !h.a.busy })
	if !slices.Equal(h.a.mangaByID(1).categories, []int{1}) || len(h.a.mangaByID(3).categories) != 0 {
		t.Fatal("The category change was lost after reloading")
	}
}

func TestLibraryCategoryFailureKeepsDataAndCanRetry(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetFailWrites(true)
	h.setShelf(shelfKey{shelfCategory, 2}, true, 1)
	h.shelvesIdle()
	if !slices.Equal(h.a.mangaByID(1).categories, []int{1}) || h.shownText(zh.ShelfPutFailed("完结", "")) == "" {
		t.Fatal("The category failure produced no notice or changed local categories before confirmation")
	}
	h.fake.SetFailWrites(false)
	h.setShelf(shelfKey{shelfCategory, 2}, true, 1)
	h.shelvesIdle()
	if !slices.Equal(h.a.mangaByID(1).categories, []int{1, 2}) {
		t.Fatal("Retrying the category action did not succeed")
	}
}

func TestLibraryCategoryRejectsDefaultAndStaleSelection(t *testing.T) {
	h := isolatedLibraryHarness(t)
	for _, tc := range []struct {
		ids []int
		cat int
	}{{[]int{1}, 0}, {[]int{1}, 999}, {[]int{1, 999}, 1}, {nil, 1}} {
		h.setShelf(shelfKey{shelfCategory, int64(tc.cat)}, true, tc.ids...)
	}
	h.shelvesIdle()
	if h.fake.Requests("SetLibraryCategories") != 0 {
		t.Fatal("The Default category or a stale selection triggered a write")
	}
}

func TestLibraryCategoryOldSnapshotCannotUndoSavedCategories(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "Library")
	h.a.loadLibrary()
	waitGatedResponse(t, ready)
	h.setShelf(shelfKey{shelfCategory, 1}, true, 3)
	h.until("categories saved", func() bool { return !h.a.shelfWrites.unsent() })
	close(release)
	// The library callback also reloads work marks, so the result count can exceed two. The callback clears busy.
	h.until("stale category snapshot received", func() bool { return *applied >= 2 && !h.a.busy })
	if !slices.Equal(h.a.mangaByID(3).categories, []int{1}) {
		t.Fatal("A stale library snapshot restored the categories from before the change")
	}
}

func TestLibraryAddDuringInitialLoadKeepsWholeLibrary(t *testing.T) {
	for _, tc := range []struct {
		name           string
		cancel, failed bool
		want, results  int
	}{{"取消", true, false, 3, 2}, {"加入", false, false, 4, 3}, {"失败", false, true, 3, 3}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
			applied := countPostedResults(h)
			ready, release := gateDownloadResponse(t, h, "Library")
			h.a.loadLibrary()
			waitGatedResponse(t, ready)
			h.fake.SetFailWrites(tc.failed)
			m := h.a.mangaRef(601, "虚构作品 601", "")
			h.a.prepareLibraryAdd(m)
			if tc.cancel {
				h.a.cancelLibraryAdd()
			} else if tc.failed {
				h.until("add-to-library failure during initial load", func() bool { return h.a.libraryAdd != nil && h.a.libraryAdd.phase == libraryAddFailed })
			} else {
				h.until("add-to-library completion during initial load", func() bool { return h.a.libraryAdd == nil && h.a.inLibrary(m) })
			}
			close(release)
			h.until("initial library request completed", func() bool { return *applied >= tc.results && !h.a.busy })
			if len(h.a.mangas) != tc.want || len(h.a.categories) != 3 || h.a.coverJobs == nil {
				t.Fatalf("After %s during initial load: %d library titles, %d categories, cover job created=%t", tc.name, len(h.a.mangas), len(h.a.categories), h.a.coverJobs != nil)
			}
			if tc.cancel && h.fake.Requests("AddLibraryManga") != 0 {
				t.Fatal("Canceling the check during initial load still triggered an add-to-library write")
			}
		})
	}
}

// Taking the last work off a shelf leaves the user there, with a way back. The
// tab goes once they turn to another shelf.
func TestLibraryLastRemovalStaysOnShelf(t *testing.T) {
	h := isolatedLibraryHarness(t)
	m := apitest.FakeManga(2)
	m.Category = 0
	h.fake.SetManga(2, m)
	act(func() { h.a.loadLibrary() })()
	h.until("one custom category remaining", func() bool { return !h.a.busy })
	act(func() { h.a.screen, h.a.shelf.key = screenMain, shelfKey{shelfCategory, 1} })()
	h.tt.Frame()
	if !h.tt.HasText("虚构作品 1") || h.tt.HasText("虚构作品 2") {
		t.Fatal("The test did not enter the custom category")
	}
	h.setShelf(shelfKey{shelfCategory, 1}, false, 1)
	h.shelvesIdle()
	shelf, _ := h.a.bookshelf(shelfKey{shelfCategory, 1})
	h.tt.Advance(time.Second)
	if h.a.shelf.key != shelf.key || !h.tt.HasText(zh.ShelfEmpty(shelf.name)) || !h.hasNamed(zh.LibraryCategoryTab(0, shelf.name)) {
		t.Fatalf("the emptied shelf is not shown: %q", h.tt.Texts())
	}
	h.click(zh.NavLibrary())
	h.tt.Advance(time.Second)
	h.tt.Frame()
	if h.a.shelf.key != allShelves || !h.tt.HasText("虚构作品 1") || h.hasNamed(zh.LibraryCategoryTab(0, shelf.name)) {
		t.Fatalf("the empty tab outlived its selection: %q", h.tt.Texts())
	}
}

func TestLibraryMarkFailureKeepsSelectionAndCanRetry(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.fake.SetFailWrites(true)
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 1")
	h.click(zh.LibraryBulkMarkRead())
	h.until("failure notice", func() bool { return !h.a.libraryWriting && h.shownText(zh.LibraryMarkFailed("")) != "" })
	if !h.a.picking || !h.a.picked[1] || h.fake.ChapterState(1002).Read {
		t.Fatal("The failure lost the selection or falsely indicated success")
	}
	h.fake.SetFailWrites(false)
	h.click(zh.LibraryBulkMarkRead())
	h.until("retry succeeded with the original selection", func() bool { return !h.a.libraryWriting && !h.a.picking && h.fake.ChapterState(1002).Read })
}

func TestRemoveLibraryNeedsConfirmAndKeepsDownloadsAndHistory(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	remove := func(label string) {
		t.Helper()
		if err := h.tt.RightClick("虚构作品 2"); err != nil {
			t.Fatal(err)
		}
		h.tt.Frame()
		h.click(label)
	}
	remove(zh.LibraryRemoveFromLibrary())
	if h.fake.Requests("RemoveLibraryMangas") != 0 {
		t.Fatal("The title was removed from the library without confirmation")
	}
	// The menu stays open and the item asks to be chosen again, saying what is kept.
	if !h.tt.HasText(zh.LibraryConfirmRemoveFromLibrary()) || !h.tt.HasText(zh.LibraryRemoveKeepsDownloads()) || h.tt.HasText(zh.LibraryRemoveConfirmation()) {
		t.Fatalf("The menu did not turn into its confirmation; visible text: %q", h.tt.Texts())
	}
	h.tt.Advance(repeatClickTime)
	h.click(zh.LibraryConfirmRemoveFromLibrary())
	if h.a.menu != nil {
		t.Fatal("The menu stayed open after removing")
	}
	h.until("manga removed from the library", func() bool { return len(h.a.mangas) == 7 && !h.a.libraryWriting })
	if h.a.inLibrary(h.a.mangaRef(2, "虚构作品 2", "")) {
		t.Fatal("The removed title was still shown in the library")
	}
	if !h.fake.ChapterState(apitest.ChapterID(2, 1)).Read || len(h.fake.DownloadQueue()) == 0 {
		t.Fatal("Removing the title changed reading status or the download queue")
	}
	act(func() { h.a.loadLibrary() })()
	h.until("library refetch", func() bool { return !h.a.busy })
	if slices.Contains(titles(h.a.mangas), "虚构作品 2") {
		t.Fatal("The removed title returned after reloading")
	}
}

func TestLibraryOldQueryCannotUndoBulkMark(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "Library")
	h.a.loadLibrary()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("The stale library snapshot request was not sent")
	}
	h.a.markLibrary([]int{1}, true)
	h.until("mark saved", func() bool { return !h.a.libraryWriting && h.a.mangas[0].unread == 0 })
	close(release)
	// The library callback also reloads work marks, so the result count can exceed two. The callback clears busy.
	h.until("stale snapshot callback processed", func() bool { return *applied >= 2 && !h.a.busy })
	if h.a.mangas[0].unread != 0 {
		t.Fatal("A stale library response overwrote the bulk mark-as-read result")
	}
}

func isolatedLibraryHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.a.conn, h.a.cfg.Server = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil), h.url
	h.a.info.Instance, h.a.account = backend.SuwayomiAt(h.url), h.owner()
	h.a.loadLibrary()
	h.until("initial library", func() bool { return !h.a.busy && len(h.a.mangas) == 3 })
	// Loading Library fetches four types of marks. Wait for all of them so late results do not inflate the counts under test.
	h.until("initial marks", func() bool {
		for _, f := range []string{marks.Later, marks.Favorite, marks.NSFW, marks.Tags} {
			if !h.a.marksReady(f) || h.a.marks.loads[f].busy {
				return false
			}
		}
		return true
	})
	return h
}

func countPostedResults(h *harness) *int {
	// Wait for tracking records fetched when details open so they do not affect the result count.
	if d := h.a.detail; d != nil && h.a.conn != nil {
		h.until("tracking records", func() bool {
			tr, mt := h.a.trackingData(), h.a.mangaTracking(d.m.id)
			return !tr.loading && !mt.loading
		})
		// Once records arrive, the right pane fetches public ratings. Wait for that as well.
		h.tt.Frame()
		h.until("public ratings", func() bool {
			b := h.a.bangumiData().mangas[d.m.id]
			return b == nil || !b.loading && !b.running && len(b.queue) == 0
		})
	}
	count := new(int)
	post := h.a.post
	h.a.post = func(fn func()) {
		post(func() {
			fn()
			*count++
		})
	}
	return count
}

func TestMarkUnreadInvalidatesPendingChapterOpen(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.a.openDetail(h.a.mangas[0])
	h.until("initial detail view", func() bool { return !h.a.detail.loading && h.a.detail.fresh })
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "ChapterPages")
	h.a.openChapter(h.a.detail, 1, "")
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("The page request was not sent")
	}
	h.a.markLibrary([]int{1}, false)
	h.until("mark-as-unread completed", func() bool { return !h.a.libraryWriting })
	close(release)
	h.until("page callback processed", func() bool { return *applied == 2 })
	if h.a.reader != nil || h.fake.Requests("SaveProgress") != 0 || h.fake.ChapterState(1002).LastPage != 0 {
		t.Fatal("A late page response restored old reading progress")
	}
}

func TestLibraryBulkMarkRefreshesCachedHistory(t *testing.T) {
	h := historyHarness(t, nil)
	h.click(zh.NavLibrary())
	h.a.markLibrary([]int{1}, true)
	h.until("library marking completed", func() bool { return !h.a.libraryWriting })
	h.click(zh.NavHistory())
	h.until("History reloaded", func() bool { return !h.a.history.loading && !h.a.history.stale })
	if i := slices.IndexFunc(h.a.history.rows, func(r read) bool { return r.manga == 1 }); i < 0 || !h.a.history.rows[i].done {
		t.Fatal("History still treated a finished title as unfinished")
	}
}

func TestRemoveLibraryUpdatesCachedSourceBadge(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowseOpenSource("青空漫画"))
	h.until("source manga", func() bool { return h.tt.HasText(zh.BrowseCardInLibraryLabel("虚构作品 1")) })
	h.click(zh.BrowseCardInLibraryLabel("虚构作品 1"))
	h.until("details loaded", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	h.click(zh.DetailRemoveLibrary())
	h.tt.Advance(repeatClickTime)
	h.click(zh.DetailConfirmRemoveLibrary())
	h.until("removal completed", func() bool { return !h.a.libraryWriting && h.tt.HasText(zh.LibraryAddToLibrary()) })
	h.click(zh.BrowseSourceBack())
	h.until("source badge updated", func() bool { return h.tt.HasText(zh.BrowseCardOpenLabel("虚构作品 1")) })
	if h.tt.HasText(zh.BrowseCardInLibraryLabel("虚构作品 1")) {
		t.Fatal("The source cache still marked the removed title as in the library")
	}
}

func TestLibraryMarkBlocksNewReaderAndDetailRequests(t *testing.T) {
	h := isolatedLibraryHarness(t)
	ready, release := gateDownloadResponse(t, h, "LibraryChapterStates")
	h.a.markLibrary([]int{1}, false)
	waitGatedResponse(t, ready)
	done := false
	h.a.readChapterByID(h.a.mangas[0], 1002, "", func() { done = true })
	d := h.a.openDetail(h.a.mangas[0])
	if !done || d != nil || h.fake.Requests("MangaDetail") != 0 || h.fake.Requests("ChapterPages") != 0 {
		t.Fatal("A read that could restore old progress was requested while marking was in progress")
	}
	close(release)
	h.until("mark completed", func() bool { return !h.a.libraryWriting })
	if h.fake.ChapterState(1002).LastPage != 0 {
		t.Fatal("Marking the chapter unread did not clear old progress")
	}
}

func TestLibraryMarkCannotRacePendingDetailLoad(t *testing.T) {
	h := isolatedLibraryHarness(t)
	ready, release := gateDownloadResponse(t, h, "MangaDetail")
	h.a.openDetail(h.a.mangas[0])
	waitGatedResponse(t, ready)
	h.a.markLibrary([]int{1}, false)
	if h.a.libraryWriting || h.fake.Requests("LibraryChapterStates") != 0 {
		t.Fatal("The write of stale chapter state started while details were still loading")
	}
	close(release)
	h.until("details loaded", func() bool { return !h.a.detail.loading })
	h.a.markLibrary([]int{1}, false)
	h.until("marking available after details load", func() bool { return !h.a.libraryWriting && h.fake.ChapterState(1002).LastPage == 0 })
}

func TestLibraryMarkInvalidatesOldUpdatesFeed(t *testing.T) {
	h := isolatedLibraryHarness(t)
	u := &updates{}
	h.a.updates = u
	h.a.loadUpdates(u, false, updatesPage)
	h.until("initial updates", func() bool { return !u.loading })
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "UpdatesFeed")
	h.a.loadUpdates(u, false, updatesPage)
	waitGatedResponse(t, ready)
	h.a.markLibrary([]int{1}, true)
	h.until("bulk mark-as-read completed", func() bool { return !h.a.libraryWriting })
	waitTracking(h)
	before := *applied
	close(release)
	h.until("stale Updates callback processed", func() bool { return *applied > before })
	found := false
	for _, row := range u.rows {
		if row.id == 1002 {
			found = true
			if !row.read {
				t.Fatal("A stale Updates response restored the unread badge")
			}
		}
	}
	if !found {
		t.Fatal("The test did not find the target chapter in Updates")
	}
}

// Removal confirmation uses the UI clock. Clicking after the confirmation window expires starts over.
func TestRemoveLibraryConfirmExpires(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	a := &app{now: start}
	a.askRemoveLibrary([]int{2})
	if !a.removalConfirmed([]int{2}) {
		t.Fatal("The first click should still be within the confirmation window")
	}
	a.now = start.Add(removeArm)
	if a.removalConfirmed([]int{2}) {
		t.Fatal("Confirmation was accepted after its window expired")
	}
}

func TestRemoveLibraryLastWorkStaysOnShelf(t *testing.T) {
	h := isolatedLibraryHarness(t)
	m := apitest.FakeManga(2)
	m.Category = 0
	h.fake.SetManga(2, m)
	act(func() { h.a.loadLibrary() })()
	h.until("one custom category remaining", func() bool { return !h.a.busy })
	act(func() { h.a.screen, h.a.shelf.key = screenMain, shelfKey{shelfCategory, 1} })()
	h.tt.Frame()
	if !h.tt.HasText("虚构作品 1") || h.tt.HasText("虚构作品 2") {
		t.Fatal("The test did not enter the custom category")
	}
	act(func() { h.a.removeLibrary([]int{1}) })()
	h.until("last title removed from the category", func() bool { return !h.a.libraryWriting })
	shelf, _ := h.a.bookshelf(shelfKey{shelfCategory, 1})
	h.tt.Frame()
	if h.a.shelf.key != shelf.key || !h.tt.HasText(zh.ShelfEmpty(shelf.name)) {
		t.Fatalf("the emptied shelf is not shown: %q", h.tt.Texts())
	}
}

func TestFilterPanelCanClearStaleSourceAndTag(t *testing.T) {
	h := isolatedLibraryHarness(t)
	act(func() { h.a.screen = screenMain })()
	act(func() { h.a.shelf.filter = shelfFilter{dl: triExclude, sources: "ghost-src", tags: "1 幽灵标签"} })()
	h.tt.Frame()
	h.click(zh.LibraryFilterActiveCount(3))
	h.until("filter panel expanded", func() bool { return h.a.filterOpen && h.tt.HasText("ghost-src") && h.tt.HasText("幽灵标签") })
	h.click(zh.FilterOpenRow(zh.LibrarySource(), "ghost-src"))
	h.click("ghost-src")
	h.click(zh.FilterBack())
	h.click(zh.FilterOpenRow(zh.LibraryTags(), "幽灵标签"))
	h.click("幽灵标签" + zh.LibraryTagIncludeSuffix())
	h.click(zh.LibraryFilterApply(2))
	h.tt.Frame()
	if h.a.shelf.filter.sources != "" || h.a.shelf.filter.tags != "" {
		t.Fatalf("The missing source or tag was not deselected individually: %+v", h.a.shelf.filter)
	}
	if h.a.shelf.filter.dl != triExclude {
		t.Fatalf("Deselecting one filter incorrectly cleared other filters: %+v", h.a.shelf.filter)
	}
}

func TestLibrarySortLabelNotClippedAt860(t *testing.T) {
	h := isolatedLibraryHarness(t)
	act(func() { h.a.screen = screenMain })()
	h.tt.Resize(float32(860), float32(720))
	h.tt.Frame()
	r, ok := h.tt.Find(h.a.librarySortAria(zh))
	if !ok {
		t.Fatal("Could not find the sort button")
	}
	if r.W < 85 {
		t.Fatalf("At a width of 860, the sort button shrank to %.1fpx, clipping its label", r.W)
	}
}

// Confirm Removal in the multi-select bar reverts to Remove from Library when the banner expires, without waiting for an unrelated refresh.
func TestBulkRemoveConfirmationExpiresOnItsOwn(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(1600), float32(900))
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	act(func() { h.a.togglePicking() })()
	act(func() { h.a.picked = map[int]bool{1: true, 2: true} })()
	h.tt.Frame()
	h.click(zh.LibraryRemoveFromLibrary())
	h.until("confirmation requested", func() bool { return h.tt.HasText(zh.LibraryConfirmRemoveFromLibrary()) })
	h.tt.Advance(removeArm + 100*time.Millisecond)
	h.tt.Frame()
	if h.tt.HasText(zh.LibraryConfirmRemoveFromLibrary()) || !h.tt.HasText(zh.LibraryRemoveFromLibrary()) {
		t.Fatalf("The button still shows the confirmation label after expiry; visible text: %q", h.tt.Texts())
	}
	if h.fake.Requests("RemoveLibraryMangas") != 0 {
		t.Fatal("The title was removed from the library without confirming again")
	}
}

func TestLibraryClearFiltersKeepsSearch(t *testing.T) {
	h := isolatedLibraryHarness(t)
	act(func() {
		h.a.screen = screenMain
		h.a.shelf.query = "虚构作品 2"
		h.a.shelf.filter = shelfFilter{sources: "ghost-src"}
	})()
	h.tt.Frame()
	h.click(zh.FilterClearGroup(zh.LibraryFilter()))
	h.until("search results retained", func() bool {
		return h.a.shelf.query == "虚构作品 2" && h.a.shelf.filter == (shelfFilter{}) && len(h.a.visible) == 1
	})
}

// The menu's confirmation lapses like the bar's: the item reads as before and the next choice only asks again.
func TestMenuRemoveConfirmationExpiresInPlace(t *testing.T) {
	h := shelfHarness(t)
	if err := h.tt.RightClick("虚构作品 2"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.LibraryRemoveFromLibrary())
	h.tt.Advance(removeArm + 100*time.Millisecond)
	h.tt.Frame()
	h.tt.Frame()
	if h.tt.HasText(zh.LibraryConfirmRemoveFromLibrary()) || h.a.menu == nil {
		t.Fatalf("The item still asks for confirmation after it lapsed; visible text: %q", h.tt.Texts())
	}
	h.click(zh.LibraryRemoveFromLibrary())
	if h.fake.Requests("RemoveLibraryMangas") != 0 {
		t.Fatal("The title was removed without a fresh confirmation")
	}
}
