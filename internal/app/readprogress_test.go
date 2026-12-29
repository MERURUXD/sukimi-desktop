package app

import (
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func init() { progressDelay = 30 * time.Millisecond }

// Fake work 2 has read chapters 1 and 2 and unread chapter 3. No chapters of work 6 have been read.
func progressHarness(t *testing.T, manga int) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 6, 3, 3
	h.a.cfg.Reading = "ltr"
	h.connect()
	title := "虚构作品 " + string(rune('0'+manga))
	h.until("library", func() bool { return h.tt.HasText(title) })
	// Scroll the tile toward the middle of the viewport before clicking so it is not clipped at the edge.
	for i, m := range h.a.visible {
		if m.title == title {
			h.a.shelfScrollTo(i, style.Center)
		}
	}
	h.tt.Frame()
	h.click(title)
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	return h
}

func (h *harness) read(row string) {
	h.t.Helper()
	h.click(row)
	h.until("reader", func() bool { return h.a.screen == screenReader })
}

func (h *harness) saves() []string {
	var out []string
	for _, w := range h.fake.Writes() {
		if w.Op != "SaveProgress" {
			continue
		}
		s := itoa(w.IDs[0]) + ":" + itoa(*w.LastPage)
		if w.Read != nil {
			s += ":read"
		}
		out = append(out, s)
	}
	return out
}

func itoa(n int) string {
	return strconv.Itoa(n)
}

func (h *harness) hasSave(want string) bool {
	for _, s := range h.saves() {
		if s == want {
			return true
		}
	}
	return false
}

func TestProgressSavedAfterTurningAndMarkedReadAtEnd(t *testing.T) {
	h := progressHarness(t, 2)
	ch3 := apitest.ChapterID(2, 3)
	h.read("第 3 话")
	h.tt.Key(0, ui.KeyPageDown)
	h.until("progress saved for page 2", func() bool { return h.hasSave(itoa(ch3) + ":1") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("chapter marked read on the last page", func() bool { return h.hasSave(itoa(ch3) + ":2:read") })
	if c := h.fake.ChapterState(ch3); !c.Read || c.LastPage != 2 {
		t.Errorf("Server state for chapter 3: %+v", c)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("detail page updated", func() bool {
		return h.tt.HasText(zh.DetailChapterRowProgress("第 3 话", zh.DetailRead())) && h.tt.HasText(zh.DetailChapterSummary(3, 0))
	})
	if h.a.detail.m.unread != 0 {
		t.Errorf("Library still shows %d unread chapters", h.a.detail.m.unread)
	}
}

func TestOpeningReadChapterWritesNothingUntilTurned(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	// The server retains the final page of a finished chapter. Rereading starts at page 1 without overwriting the saved page with page 1.
	c := apitest.FakeChapters(2, 3)[0]
	c.LastPage = 2
	h.fake.SetChapter(c.ID, c)
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 3") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	h.until("processing completed", func() bool { return !h.a.progress().Pending() })
	if s := h.saves(); len(s) != 0 {
		t.Errorf("Progress was written without turning the page: %q", s)
	}
}

func TestTurningBackBeforeDelayWritesNothing(t *testing.T) {
	h := progressHarness(t, 6)
	progressDelay = time.Hour
	defer func() { progressDelay = 30 * time.Millisecond }()
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageUp)
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain && !h.a.progress().Pending() })
	if s := h.saves(); len(s) != 0 {
		t.Errorf("Returning to the original page still wrote progress: %q", s)
	}
}

func TestReturningToSavedPageAfterLastPageBeforeDelayKeepsRead(t *testing.T) {
	h := progressHarness(t, 6)
	progressDelay = time.Hour
	defer func() { progressDelay = 30 * time.Millisecond }()
	ch1 := apitest.ChapterID(6, 1)
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	// Reach the last page (page 3 / 3) to queue a pending Read: true write.
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.until("reached last page", func() bool { return h.tt.HasText("3 / 3") })
	// Turn back to the saved page (page 1 / 3) within the debounce window, triggering trackProgress -> Clear.
	h.tt.Key(0, ui.KeyPageUp)
	h.tt.Key(0, ui.KeyPageUp)
	h.until("returned to saved page", func() bool { return h.tt.HasText("1 / 3") })
	if !h.a.progress().Pending() {
		t.Fatal("Pending Read write should not be discarded by Clear when returning to the saved page")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details and save completion", func() bool {
		return h.a.screen == screenMain && !h.a.progress().Pending() && h.fake.ChapterState(ch1).Read
	})
	if !h.hasSave(itoa(ch1) + ":1:read") {
		t.Errorf("Expected saved progress with Read: true for chapter 1, got %q", h.saves())
	}
}

func TestLeavingReaderWritesAtOnce(t *testing.T) {
	h := progressHarness(t, 6)
	progressDelay = time.Hour
	defer func() { progressDelay = 30 * time.Millisecond }()
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	h.until("progress saved immediately on leaving", func() bool { return h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":1") })
}

func TestMovingToNextChapterMarksCurrentRead(t *testing.T) {
	h := progressHarness(t, 6)
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	h.click(zh.ReaderNextChapter())
	h.until("chapter 1 marked read", func() bool { return h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":2:read") })
	if h.hasSave(itoa(apitest.ChapterID(6, 2)) + ":0") {
		t.Error("Progress was written immediately on opening chapter 2 at page 1")
	}
}

// If the last-page progress write including the read flag fails, going back one page still writes the read flag, just as after a successful last-page write.
func TestUnsavedReadCarriesIntoLaterWrite(t *testing.T) {
	h, ch3 := readLastChapter(t)
	h.fake.SetFailWrites(true)
	h.pageDown(2)
	h.until("failed write of progress on the final page", func() bool { return h.tt.HasText(zh.ReaderProgressSaveFailed("")) })
	h.fake.SetFailWrites(false)
	h.tt.Key(0, ui.KeyPageUp)
	h.until("page 2 progress saved with the read flag", func() bool { c := h.fake.ChapterState(ch3); return c.Read && c.LastPage == 1 })
}

func TestProgressFailureIsShown(t *testing.T) {
	h := progressHarness(t, 6)
	h.fake.SetFailWrites(true)
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	h.tt.Key(0, ui.KeyPageDown)
	h.until("save failure notice", func() bool { return h.a.reader.notice != nil && h.tt.HasText(h.a.reader.notice.text(zh)) })
}

func TestMarkChaptersFromDetail(t *testing.T) {
	h := progressHarness(t, 2)
	if err := h.tt.RightClick(zh.DetailChapterRowUnread("第 3 话")); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if err := h.tt.Click(zh.DetailMarkRead()); err != nil {
		t.Fatal(err)
	}
	h.until("mark as read", func() bool {
		return h.tt.HasText(zh.DetailChapterRowProgress("第 3 话", zh.DetailRead())) && h.fake.ChapterState(apitest.ChapterID(2, 3)).Read
	})

	if err := h.tt.RightClick(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead())); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if err := h.tt.Click(zh.DetailMarkUnread()); err != nil {
		t.Fatal(err)
	}
	h.until("mark as unread", func() bool { return h.tt.HasText("第 1 话") && h.tt.HasText(zh.DetailChapterSummary(3, 1)) })
	ws := h.fake.Writes()
	last := ws[len(ws)-1]
	if last.Op != "MarkChapters" || *last.Read || last.LastPage == nil || *last.LastPage != 0 {
		t.Errorf("Marking unread should also clear the page number: %+v", last)
	}

	h.click(zh.DetailSelect())
	h.click(zh.DetailSelectAll())
	h.click(zh.DetailMarkRead())
	h.until("all chapters read", func() bool { return h.tt.HasText(zh.DetailChapterSummary(3, 0)) })
	ws = h.fake.Writes()
	if got := ws[len(ws)-1].IDs; len(got) != 1 || got[0] != apitest.ChapterID(2, 1) {
		t.Errorf("Marking all selected chapters read should send only unread chapters: %v", got)
	}
	if h.a.detail.m.unread != 0 {
		t.Errorf("Library still shows %d unread chapters", h.a.detail.m.unread)
	}
}

func TestMarkUpToChapter(t *testing.T) {
	h := progressHarness(t, 6)
	if err := h.tt.RightClick("第 2 话"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if err := h.tt.Click(zh.DetailMarkThroughRead()); err != nil {
		t.Fatal(err)
	}
	h.until("first two chapters read", func() bool {
		return h.tt.HasText(zh.DetailChapterRowProgress("第 2 话", zh.DetailRead())) && h.tt.HasText(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	})
	if h.fake.ChapterState(apitest.ChapterID(6, 3)).Read {
		t.Error("Chapter 3 was marked as well")
	}
}

// Fake library work 1: chapter 1 finished, chapter 2 at page 3 (lastPage 2), and chapter 3 unread.
func TestJumpingToChapterKeepsItsProgress(t *testing.T) {
	h := progressHarness(t, 1)
	h.fake.Pages = 5
	h.read(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderNextChapter())
	h.until("Reading resumed on the last page read", func() bool { return h.tt.HasText("虚构作品 1 · 第 2 话") && h.tt.HasText("3 / 5") })
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	if c := h.fake.ChapterState(apitest.ChapterID(1, 2)); c.LastPage != 2 {
		t.Errorf("Jumping to chapter 2 changed its progress to page %d", c.LastPage+1)
	}
}

func TestTurningBackIntoPreviousChapterDoesNotMarkItRead(t *testing.T) {
	h := progressHarness(t, 6)
	h.read("第 2 话")
	h.tt.Key(0, ui.KeyPageUp)
	h.until("return to the last page of chapter 1", func() bool { return h.tt.HasText("虚构作品 6 · 第 1 话") && h.tt.HasText("3 / 3") })
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	if h.fake.ChapterState(apitest.ChapterID(6, 1)).Read {
		t.Error("Turning back to the previous chapter's final page marked it read")
	}
}

func TestStripOpensAtSavedPageWithoutWriting(t *testing.T) {
	h := progressHarness(t, 1)
	h.fake.Pages = 5
	h.a.cfg.Reading = "strip"
	h.read(zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话"))
	h.until("reader at page 3", func() bool { return h.tt.HasText("3 / 5") })
	h.tt.Frame()
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	if s := h.saves(); len(s) != 0 {
		t.Errorf("Opening strip mode at the saved page wrote progress without scrolling: %q", s)
	}
}

func TestUnreadCountUpdatesAfterDetailClosed(t *testing.T) {
	h := progressHarness(t, 2)
	h.fake.SetWriteDelay(100 * time.Millisecond)
	m := h.a.detail.m
	h.read("第 3 话")
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape) // Close the reader and details while the write is still pending.
	h.click(zh.DetailBackToLibrary())
	h.until("library unread count", func() bool { return m.unread == 0 && h.fake.ChapterState(apitest.ChapterID(2, 3)).Read })
}

func TestSinglePageChapterMarkedReadOnClose(t *testing.T) {
	h := progressHarness(t, 6)
	h.fake.Pages = 1
	h.read("第 3 话")
	h.until("open", func() bool { return h.tt.HasText("1 / 1") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("mark as read", func() bool { return h.fake.ChapterState(apitest.ChapterID(6, 3)).Read })
}

func TestPeekingBackDoesNotMarkPreviousRead(t *testing.T) {
	h := progressHarness(t, 6)
	h.read("第 2 话")
	h.tt.Key(0, ui.KeyPageUp)
	h.until("return to the last page of chapter 1", func() bool { return h.tt.HasText("虚构作品 6 · 第 1 话") && h.tt.HasText("3 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("return to Chapter 2", func() bool { return h.tt.HasText("虚构作品 6 · 第 2 话") && h.tt.HasText("1 / 3") })
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	if h.fake.ChapterState(apitest.ChapterID(6, 1)).Read {
		t.Error("Glancing at the previous chapter before returning marked it read")
	}
}

func TestSameProgressWrittenOnce(t *testing.T) {
	h := progressHarness(t, 6)
	h.fake.Pages = 6
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	// Chapter 2's pages arrive while the page 4 progress write is in flight.
	h.fake.SetWriteDelay(80 * time.Millisecond)
	h.fake.SetPagesDelay(40 * time.Millisecond)
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.until("Chapter 2 appended", func() bool { return len(h.a.reader.pages) == 12 })
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	n := 0
	for _, s := range h.saves() {
		if s == itoa(apitest.ChapterID(6, 1))+":3" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("Page 4 progress was written %d times: %q", n, h.saves())
	}
}

// If the detail chapter snapshot is shorter than the indices the UI requested, drop out-of-range entries rather than panicking.
func TestMarkChaptersIgnoresStaleIndex(t *testing.T) {
	h := isolatedLibraryHarness(t)
	d := h.a.openDetail(h.a.mangas[0])
	h.until("details loaded", func() bool { return !d.loading })
	if len(d.chapters) != 2 {
		t.Fatalf("Fixture should contain two chapters; got %d", len(d.chapters))
	}
	d.chapters = d.chapters[:1] // The snapshot is shorter than the requested index range.
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("A stale detail index was not checked and caused a UI thread panic: %v", r)
		}
	}()
	h.a.markChapters(d, []int{0, 1}, true)
}

// After jumping to a chapter from the list and returning to the same details, the primary button resumes the chapter just read, not the server's choice when details opened.
func TestDetailFollowsChapterJustRead(t *testing.T) {
	h := progressHarness(t, 6)
	ch2 := apitest.ChapterID(6, 2)
	h.read("第 2 话")
	h.tt.Key(0, ui.KeyPageDown)
	h.until("progress saved for page 2", func() bool { return h.hasSave(itoa(ch2) + ":1") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain && h.a.detail != nil })
	h.settle()
	want := zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话")
	h.until("primary button resumes chapter 2", func() bool { return h.tt.HasText(want) })
	if h.tt.HasText(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话")) {
		t.Error("Primary button still offers to start reading chapter 1")
	}
}

func TestTurningBackWhileProgressIsInFlight(t *testing.T) {
	h := progressHarness(t, 6)
	id := apitest.ChapterID(6, 1)
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	release := h.fake.Hold("SaveProgress")
	defer release()
	h.tt.Key(0, ui.KeyPageDown)
	h.until("second page write in flight", func() bool { n, _ := h.fake.Held("SaveProgress"); return n == 1 })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("first page", func() bool { return h.a.reader.pages[h.a.reader.index].num == 0 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("reader closed", func() bool { return h.a.screen == screenMain })
	release()
	h.until("writes settled", func() bool { return !h.a.progress().Pending() })
	if c := h.fake.ChapterState(id); c.LastPage != 0 || c.Read || !h.hasSave(itoa(id)+":0") {
		t.Fatalf("server position %d, read %t, writes %v", c.LastPage, c.Read, h.saves())
	}
	if c := (step{d: h.a.detail, id: id}).chapter(); c.lastPage != 0 {
		t.Fatalf("detail retained page %d", c.lastPage)
	}
}

func TestTurningBackAfterProgressFailure(t *testing.T) {
	h := progressHarness(t, 6)
	id := apitest.ChapterID(6, 1)
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	h.fake.SetFailWrites(true)
	h.tt.Key(0, ui.KeyPageDown)
	h.until("second page failed", func() bool { return h.a.unsaved.has(id) })
	h.fake.SetFailWrites(false)
	h.tt.Key(0, ui.KeyPageUp)
	h.until("first page", func() bool { return h.a.reader.pages[h.a.reader.index].num == 0 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("reader closed", func() bool { return h.a.screen == screenMain && !h.a.progress().Pending() })
	if h.a.unsaved.has(id) || !h.hasSave(itoa(id)+":0") {
		t.Fatalf("stale retry after turning back, writes %v", h.saves())
	}
}
