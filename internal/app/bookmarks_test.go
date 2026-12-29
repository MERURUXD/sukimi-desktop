package app

import (
	"context"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// This is the raw GraphQL error returned by apitest, not localized UI copy.
const fakeBookmarkWriteError = "input: 书签保存失败（测试）"

func bookmarkMenu(t *testing.T, h *harness, row, action string) {
	t.Helper()
	if err := h.tt.RightClick(row); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(action)
}

func assertBookmarkProgressUnchanged(t *testing.T, before, after apitest.Chapter) {
	t.Helper()
	if before.Read != after.Read || before.LastPage != after.LastPage || before.LastReadAt != after.LastReadAt {
		t.Fatalf("updating a bookmark changed reading progress: before %+v, after %+v", before, after)
	}
}

func TestBookmarksChapterMenuFilterAndEmptyState(t *testing.T) {
	for _, lang := range []string{"zh-Hans", "en"} {
		t.Run(lang, func(t *testing.T) {
			h := detailHarness(t, 3)
			h.a.shell.locale = func() string { return lang }
			h.tt.SetLocale(lang)
			h.settle()
			m := locales.In(lang)
			d := h.a.detail
			id := apitest.ChapterID(1, 2)
			before := h.fake.ChapterState(id)
			row := m.DetailChapterRowProgress(before.Name, m.DetailPageProgressUnknownTotal(3))
			bookmarkMenu(t, h, row, m.DetailAddChapterBookmark())
			h.until("bookmark saved and count updated", func() bool {
				return h.tt.HasText(m.DetailChapterFilterBookmarked(1)) && h.tt.HasText(m.DetailChapterBookmarked())
			})
			if !h.fake.ChapterState(id).Bookmarked {
				t.Fatal("the chapter bookmark was not saved")
			}
			assertBookmarkProgressUnchanged(t, before, h.fake.ChapterState(id))
			h.click(m.DetailChapterFilterBookmarked(1))
			h.until("filter shows only the bookmarked chapter", func() bool {
				lines := h.a.chapterView(d).chapterLines()
				return len(lines) == 1 && lines[0].key.id == id
			})
			bookmarkMenu(t, h, row, m.DetailRemoveChapterBookmark())
			h.until("removing the bookmark shows the empty state", func() bool {
				return h.tt.HasText(m.DetailNoChapterBookmarks()) && h.tt.HasText(detailChapterFilterLabel(m, 3, 0))
			})
			after := h.fake.ChapterState(id)
			if after.Bookmarked {
				t.Fatal("the chapter bookmark was not removed from the server")
			}
			assertBookmarkProgressUnchanged(t, before, after)
			act(func() { h.a.openDetail(d.m) })()
			h.until("reload after bookmark removal", func() bool { return !h.a.detail.loading })
			if h.a.detail.chapters[1].bookmarked {
				t.Fatal("the removed bookmark returned after reload")
			}
		})
	}
}

func TestBookmarksMultiSelectAndRetry(t *testing.T) {
	heavyTest(t)
	h := detailHarness(t, 3)
	d := h.a.detail
	before := []apitest.Chapter{}
	for _, ch := range d.chapters {
		before = append(before, h.fake.ChapterState(ch.id))
	}
	h.fake.SetFailWrites(true)
	h.click(zh.DetailSelect())
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	if err := func() error {
		h.tt.HoldModifiers(ui.Shift)
		defer h.tt.HoldModifiers(0)
		return h.tt.Click(zh.DetailChapterRowUnread(before[2].Name))
	}(); err != nil {
		t.Fatal(err)
	}
	h.click(zh.DetailAddBookmarks())
	h.until("chapter bookmark failure is visible", func() bool { return h.tt.HasText(zh.DetailBookmarkChapterSaveFailed(fakeBookmarkWriteError)) })
	if d.allBookmarked([]int{0, 1, 2}) || h.a.bookmarksPending(d, []int{0, 1, 2}) {
		t.Fatal("failed write did not leave bookmarks unchanged and clear pending state")
	}
	h.fake.SetFailWrites(false)
	h.click(zh.DetailAddBookmarks())
	h.until("bookmarks saved for the selected chapters", func() bool {
		return h.tt.HasText(zh.DetailChapterFilterBookmarked(3)) && h.tt.HasText(zh.DetailRemoveBookmarks())
	})
	for i, ch := range before {
		after := h.fake.ChapterState(ch.ID)
		if !after.Bookmarked || !d.chapters[i].bookmarked {
			t.Fatal("not all selected chapters were bookmarked")
		}
		assertBookmarkProgressUnchanged(t, ch, after)
	}
	h.click(zh.DetailRemoveBookmarks())
	h.until("bookmarks removed for the selected chapters", func() bool {
		return h.tt.HasText(detailChapterFilterLabel(zh, 3, 0)) && h.tt.HasText(zh.DetailAddBookmarks())
	})
}

func TestBookmarksEnglishChapterLabelsAndErrors(t *testing.T) {
	h := detailHarness(t, 3)
	h.a.shell.locale = func() string { return "en" }
	h.tt.SetLocale("en")
	en := locales.In("en")
	row := en.DetailChapterRowProgress("第 2 话", en.DetailPageProgressUnknownTotal(3))

	bookmarkMenu(t, h, row, "Add chapter bookmark")
	h.until("English chapter bookmark labels", func() bool {
		return h.tt.HasText("Bookmarked 1") && h.tt.HasText("Chapter bookmarked")
	})
	h.click(en.DetailChapterFilterBookmarked(1))

	h.fake.SetFailWrites(true)
	bookmarkMenu(t, h, row, "Remove chapter bookmark")
	h.until("English chapter bookmark error", func() bool {
		return h.tt.HasText("Could not save the chapter bookmarks") &&
			h.tt.HasText("Chapter bookmarked")
	})
}

func TestBookmarksPageUsesAccountMetadataWithoutChangingChapter(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	id := apitest.ChapterID(2, 1)
	before := h.fake.ChapterState(id)
	before.PageBookmarks = map[string]string{apitest.PageBookmarkKey(apitest.UserID): "2, 0, 2, -1, 1x", apitest.PageBookmarkKey(99): "1"}
	h.fake.SetChapter(id, before)
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("Current page bookmark loaded", func() bool { return h.a.reader != nil && h.tt.HasText(zh.DetailRemovePageBookmark()) })
	h.click(zh.DetailRemovePageBookmark())
	h.until("current page bookmark removed", func() bool { return h.tt.HasText(zh.DetailAddPageBookmark()) })
	after := h.fake.ChapterState(id)
	if after.PageBookmarks[apitest.PageBookmarkKey(apitest.UserID)] != "2" || after.PageBookmarks[apitest.PageBookmarkKey(99)] != "1" || after.Bookmarked != before.Bookmarked {
		t.Fatalf("The page bookmark was not written by account and page number: %+v", after)
	}
	assertBookmarkProgressUnchanged(t, before, after)
	h.click(zh.DetailAddPageBookmark())
	h.until("current page bookmark restored", func() bool { return h.tt.HasText(zh.DetailRemovePageBookmark()) })
	if got := h.fake.ChapterState(id).PageBookmarks[apitest.PageBookmarkKey(apitest.UserID)]; got != "0,2" {
		t.Fatalf("Page bookmarks were not deduplicated and sorted in ascending order: %q", got)
	}
	if h.fake.Requests("SetBookmarks") != 0 {
		t.Fatal("A page bookmark changed the chapter bookmark")
	}
	h.click(zh.ReaderBack())
	h.until("return to manga details", func() bool { return h.a.reader == nil })
	h.a.openDetail(h.a.detail.m)
	h.until("Metadata reload", func() bool { return !h.a.detail.loading && h.a.detail.fresh })
	h.a.openChapter(h.a.detail, 0, "")
	h.until("Page bookmark still present after reopening", func() bool { return h.a.reader != nil && h.tt.HasText(zh.DetailRemovePageBookmark()) })
}

func TestBookmarksEnglishPageLabelsAndErrors(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.shell.locale = func() string { return "en" }
	h.fake.Chapters, h.fake.Pages = 2, 3
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.SetLocale("en")
	en := locales.In("en")
	h.until("reader has fresh account metadata", func() bool { return h.a.reader != nil && h.a.reader.d.fresh })
	h.until("English page bookmark button", func() bool { return h.tt.HasText("Bookmark this page") })

	h.fake.SetFailWrites(true)
	h.click(en.DetailAddPageBookmark())
	h.until("English page bookmark error", func() bool {
		return h.tt.HasText("Could not save this page bookmark") && h.tt.HasText("Bookmark this page")
	})
	h.fake.SetFailWrites(false)
	h.click(en.DetailAddPageBookmark())
	h.until("English label after saving the page bookmark", func() bool { return h.tt.HasText("Remove page bookmark") })
}

func TestBookmarksPageFailureCanRetry(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("current details in view", func() bool { return h.a.reader.d.fresh })
	h.fake.SetFailWrites(true)
	details := h.fake.Requests("MangaDetail")
	h.click(zh.DetailAddPageBookmark())
	failure := zh.DetailBookmarkPageSaveFailed(fakeBookmarkWriteError)
	h.until("Current page bookmark failure notice", func() bool { return h.tt.HasText(failure) })
	if h.a.reader.d.pageMarksTrusted() && h.fake.Requests("MangaDetail") == details {
		t.Fatal("A failed write still treated the cached list as trustworthy without reloading it")
	}
	h.until("editing enabled after reload", func() bool { return h.tt.HasText(zh.DetailAddPageBookmark()) && h.a.reader.d.pageMarksTrusted() })
	if h.fake.ChapterState(apitest.ChapterID(2, 1)).PageBookmarks[apitest.PageBookmarkKey(apitest.UserID)] != "" {
		t.Fatal("The current page bookmark was saved despite the failure")
	}
	h.fake.SetFailWrites(false)
	h.click(zh.DetailAddPageBookmark())
	h.until("retry success", func() bool {
		return h.tt.HasText(zh.DetailRemovePageBookmark()) && h.a.reader.bookmarkError == nil && !h.tt.HasText(failure)
	})
}

func TestBookmarksPageUnknownAccountNeverWrites(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.NoUser = true
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.reader != nil && h.a.reader.d.fresh })
	h.click(zh.DetailAddPageBookmark())
	h.until("Account not found notice", func() bool { return h.tt.HasText(zh.DetailBookmarkAccountUnavailable()) })
	// Refetch details after a failed write. Do not edit the cached list before the result comes back.
	h.until("Edits blocked until reload", func() bool { return h.tt.HasText(zh.DetailAddPageBookmark()) })
	before := h.fake.Requests("CurrentUser")
	h.click(zh.DetailAddPageBookmark())
	h.until("Account lookup on a second click", func() bool { return h.fake.Requests("CurrentUser") > before })
	if h.fake.Requests("SetPageBookmarks") != 0 {
		t.Fatal("A page bookmark was written for an unknown account")
	}
}

func bookmarkRequestGate(t *testing.T, h *harness, operation string) (<-chan struct{}, func()) {
	t.Helper()
	entered, release := make(chan struct{}, 10), make(chan struct{})
	var once sync.Once
	unlock := func() { once.Do(func() { close(release) }) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			var req struct{ OperationName string }
			json.Unmarshal(body, &req)
			if req.OperationName == operation {
				entered <- struct{}{}
				<-release
			}
		}
		h.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { unlock(); srv.Close() })
	h.url = srv.URL
	return entered, unlock
}

func TestBookmarksPendingFollowsChapterAcrossPagesAndDetails(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	entered, release := bookmarkRequestGate(t, h, "SetPageBookmarks")
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("account loaded", func() bool { return h.a.reader != nil && h.a.reader.d.fresh })
	r := h.a.reader
	h.click(zh.DetailAddPageBookmark())
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("No page bookmark request was sent")
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.until("Next page in the same chapter", func() bool { return r.pages[r.index].num == 1 })
	h.click(zh.DetailBookmarkSavingPage())
	h.a.togglePageBookmark(r.d, r.d.chapters[0].id, 1)
	h.a.goChapter(r.chapterStep(1))
	h.until("switch to another chapter", func() bool { return r.chapterIndex(r.index) == 1 })
	release()
	h.until("Original chapter's page bookmark saved", func() bool {
		return h.fake.ChapterState(apitest.ChapterID(2, 1)).PageBookmarks[apitest.PageBookmarkKey(apitest.UserID)] == "0"
	})
	h.until("result applied", func() bool { return slices.Equal(r.d.chapters[0].pageMarks, []int{0}) })
	if h.fake.Requests("SetPageBookmarks") != 1 || !h.tt.HasText(zh.DetailAddPageBookmark()) || len(r.d.chapters[1].pageMarks) != 0 {
		t.Fatal("Bookmark was written twice or a late result marked a page in the new chapter")
	}
}

func TestBookmarksChapterPendingSurvivesDetailReopen(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	entered, release := bookmarkRequestGate(t, h, "SetBookmarks")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	d := h.a.detail
	h.a.setBookmarks(d, []int{1, 1}, true)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("No chapter bookmark request was sent")
	}
	act(h.a.closeDetail)()
	h.a.openDetail(d.m)
	h.until("manga details reopened", func() bool { return !h.a.detail.loading })
	h.a.setBookmarks(h.a.detail, []int{1}, true)
	release()
	h.until("Bookmark synchronized in the reopened details", func() bool { return h.a.detail.chapters[1].bookmarked })
	if h.fake.Requests("SetBookmarks") != 1 || !d.chapters[1].bookmarked {
		t.Fatal("Reopening repeated the request or left the previous details state unsynchronized")
	}
}

func TestBookmarksFailureVisibleAfterDetailReopen(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.fake.SetFailWrites(true)
	entered, release := bookmarkRequestGate(t, h, "SetBookmarks")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	d := h.a.detail
	h.a.setBookmarks(d, []int{1}, true)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("No chapter bookmark request was sent")
	}
	act(h.a.closeDetail)()
	h.a.openDetail(d.m)
	h.until("manga details reopened", func() bool { return !h.a.detail.loading && h.a.detail.fresh })
	release()
	h.until("Previous bookmark request failure shown in reopened details", func() bool { return h.tt.HasText(zh.DetailBookmarkChapterSaveFailed(fakeBookmarkWriteError)) })
	h.fake.SetFailWrites(false)
	h.a.setBookmarks(h.a.detail, []int{1}, true)
	h.until("retry available on the new detail page", func() bool { return h.tt.HasText(zh.DetailChapterFilterBookmarked(1)) })
}

func TestBookmarksOldSessionResultIsDiscarded(t *testing.T) {
	fake := apitest.New("NONE")
	srv := httptest.NewServer(fake)
	defer srv.Close()
	posted := make(chan func(), 1)
	a := &app{conn: suwayomi.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil), sessionCtx: context.Background(), gen: 1,
		post: func(fn func()) { posted <- fn }}
	old := &detail{chapters: []chapter{{id: apitest.ChapterID(1, 2)}}}
	a.detail = old
	a.setBookmarks(old, []int{0}, true)
	var apply func()
	select {
	case apply = <-posted:
	case <-time.After(5 * time.Second):
		t.Fatal("The old session's request did not return")
	}
	a.resetSession()
	defer a.stop()
	a.detail = &detail{chapters: []chapter{{id: apitest.ChapterID(1, 2)}}}
	apply()
	if old.chapters[0].bookmarked || a.detail.chapters[0].bookmarked || a.bookmarkSnapshot() != 0 {
		t.Fatal("A bookmark result from the old session was applied to the new session")
	}
}

func TestBookmarksLateDetailResponseKeepsSavedMetadata(t *testing.T) {
	h := detailHarness(t, 3)
	d := h.a.detail
	snapshot := h.a.bookmarkSnapshot()
	old, err := h.a.conn.MangaDetail(h.a.sessionCtx, d.m.id, false)
	if err != nil {
		t.Fatal(err)
	}
	h.a.setBookmarks(d, []int{1}, true)
	h.until("bookmark save", func() bool { return h.tt.HasText(zh.DetailChapterFilterBookmarked(1)) })
	h.a.togglePageBookmark(d, d.chapters[1].id, 0)
	h.until("Page bookmark saved", func() bool { return slices.Equal(d.chapters[1].pageMarks, []int{0}) })
	d.fill(old)
	h.a.restoreBookmarks(d, snapshot)
	h.tt.Frame()
	if !h.tt.HasText(zh.DetailChapterFilterBookmarked(1)) || !slices.Equal(d.chapters[1].pageMarks, []int{0}) {
		t.Fatal("An outdated details response overwrote the saved chapter or page bookmarks")
	}
}

func TestBookmarksReaderBlockedWhileLibraryWriting(t *testing.T) {
	h := detailHarness(t, 3)
	h.a.libraryWriting = true
	h.a.openChapter(h.a.detail, 0, "")
	h.tt.Frame()
	if h.fake.Requests("ChapterPages") != 0 || !h.tt.HasText(zh.DetailLibraryUpdating()) {
		t.Fatal("The reader opened while a bulk library operation was in progress")
	}
}

func TestBookmarksVisual(t *testing.T) {
	dir := os.Getenv("SUKIMI_BOOKMARK_ARTIFACTS")
	if dir == "" {
		t.Skip("Runs only when exporting bookmark screenshots")
	}
	h := detailHarness(t, 3)
	h.a.setBookmarks(h.a.detail, []int{1}, true)
	h.until("saved bookmark", func() bool { return h.tt.HasText(zh.DetailChapterFilterBookmarked(1)) })
	save := func(name string) {
		t.Helper()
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
	save("detail-bookmarks.png")
	h.a.openChapter(h.a.detail, 0, "")
	h.until("reader", func() bool { return h.a.reader != nil && h.a.reader.d.fresh })
	h.click(zh.DetailAddPageBookmark())
	h.until("Current page bookmark saved", func() bool { return h.tt.HasText(zh.DetailRemovePageBookmark()) })
	save("reader-page-bookmark.png")
}

// When another account has a page bookmark but the current account cannot read its own bookmarks, details still open. An edit warns and refetches without writing.
func TestBookmarksUnknownAccountKeepsDetail(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.NoUser = true
	h.fake.Chapters, h.fake.Pages = 3, 3
	id := apitest.ChapterID(2, 1)
	other := h.fake.ChapterState(id)
	other.PageBookmarks = map[string]string{apitest.PageBookmarkKey(99): "1"}
	h.fake.SetChapter(id, other)
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("details loaded normally", func() bool { return h.a.reader != nil && h.a.reader.d.fresh && h.a.reader.d.pageMarksUnknown })
	// If bookmark state is unknown, do not present Add as a definite action.
	if h.tt.HasText(zh.DetailAddPageBookmark()) || h.tt.HasText(zh.DetailRemovePageBookmark()) {
		t.Fatal("Offered to add or remove a page bookmark while its state was untrusted")
	}
	before := h.fake.Requests("MangaDetail")
	h.click(zh.DetailBookmarkAccountUnavailable())
	h.until("notice and reload", func() bool {
		return h.a.reader.bookmarkError != nil && h.a.reader.bookmarkError.text(zh) == zh.DetailBookmarkAccountUnavailable() && h.fake.Requests("MangaDetail") > before
	})
	if h.fake.Requests("SetPageBookmarks") != 0 || h.fake.ChapterState(id).PageBookmarks[apitest.PageBookmarkKey(99)] != "1" {
		t.Fatal("A page bookmark was written even though the account could not be identified")
	}
}

// If this request did not return page bookmarks, preserve them instead of saving an empty list in the snapshot. The same applies when merging with the reader open.
func TestUnreadablePageMarksKeepWhatWeHad(t *testing.T) {
	d := &detail{m: &manga{id: 1}, chapters: []chapter{{id: 1, pageMarks: []int{2, 5}}}, fresh: true}
	unknown := backend.MangaDetail{PageBookmarksUnknown: true, Chapters: []backend.Chapter{{ID: 1}, {ID: 2}}}
	d.fill(unknown)
	if !slices.Equal(d.chapters[0].pageMarks, []int{2, 5}) || len(d.chapters[1].pageMarks) != 0 || d.pageMarksTrusted() {
		t.Fatalf("State after failing to fetch page bookmarks: %+v", d.chapters)
	}
	if snap := snapOfDetail(d); !slices.Equal(snap.Chapters[0].PageMarks, []int{2, 5}) {
		t.Fatalf("Page bookmarks in the snapshot were cleared: %+v", snap.Chapters[0])
	}
	a := newApp(&config{}, &backend.MemoryTokens{}, func(func()) {})
	defer a.stop()
	a.mergeFreshChapters(d, unknown, 0, 0)
	if !slices.Equal(d.chapters[0].pageMarks, []int{2, 5}) || d.pageMarksTrusted() {
		t.Fatalf("Merging cleared the existing page bookmarks: %+v", d.chapters[0])
	}
	known := backend.MangaDetail{Chapters: []backend.Chapter{{ID: 1, PageBookmarks: []int{7}}, {ID: 2}}}
	a.mergeFreshChapters(d, known, 0, 0)
	if !slices.Equal(d.chapters[0].pageMarks, []int{7}) || !d.pageMarksTrusted() {
		t.Fatalf("Successfully fetched bookmarks did not replace the old ones: %+v", d.chapters[0])
	}
}

// A detail request started before a failed bookmark write may return pre-write data. It cannot restore trust; refetch once it returns.
func TestPageMarksFetchedBeforeFailedWriteStayUntrusted(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	var mu sync.Mutex
	hold := false
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var once sync.Once
	unlock := func() { once.Do(func() { close(release) }) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		var req struct{ OperationName string }
		json.Unmarshal(body, &req)
		mu.Lock()
		held := hold && req.OperationName == "MangaDetail"
		if held {
			hold = false
		}
		mu.Unlock()
		if held {
			entered <- struct{}{}
			<-release
		}
		h.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { unlock(); srv.Close() })
	h.url = srv.URL
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("current details in view", func() bool { return h.a.reader != nil && h.a.reader.d.fresh })
	d := h.a.reader.d
	mu.Lock()
	hold = true
	mu.Unlock()
	h.a.refreshDetail(d)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("The details request was not sent")
	}
	h.fake.SetFailWrites(true)
	h.click(zh.DetailAddPageBookmark())
	failure := zh.DetailBookmarkPageSaveFailed(fakeBookmarkWriteError)
	h.until("Current page bookmark failure notice", func() bool { return h.tt.HasText(failure) })
	h.fake.SetFailWrites(false)
	before := h.fake.Requests("MangaDetail")
	unlock()
	// The pre-write request returns first. Another fetch is still required.
	h.until("Bookmarks trusted only after another fetch", func() bool {
		return h.fake.Requests("MangaDetail") >= before+2 && !d.refreshing && d.pageMarksTrusted()
	})
}
