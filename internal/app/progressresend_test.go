package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// finishWhileFailing reads chapter 1 into chapter 2 while the server rejects progress writes, so its finish is not saved.
func finishWhileFailing(t *testing.T) (h *harness, ch1 int) {
	t.Helper()
	h = newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	ch1 = apitest.ChapterID(2, 1)
	for n := 1; n <= 3; n++ {
		c := h.fake.ChapterState(apitest.ChapterID(2, n))
		c.Read, c.LastPage = false, 0
		h.fake.SetChapter(apitest.ChapterID(2, n), c)
	}
	h.connect()
	h.openReader("虚构作品 2", "第 1 话")
	h.until("reader", func() bool { return h.reading("第 1 话", 1) })
	h.fake.SetFailWrites(true)
	h.pageDown(3)
	h.until("chapter 2 opened while the finish of chapter 1 failed", func() bool {
		return h.reading("第 2 话", 1) && h.a.unsaved.has(ch1) && !h.a.progress().Pending()
	})
	return h, ch1
}

// A finish lost to a brief failure is resent once a later page turn is saved, without going back to that chapter.
func TestFailedFinishResentAfterNextSave(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	h.fake.SetFailWrites(false)
	h.pageDown(1)
	h.until("chapter 1 finished on the server", func() bool {
		c := h.fake.ChapterState(ch1)
		return c.Read && c.LastPage == 2 && len(h.a.unsaved.writes) == 0
	})
	h.until("page 2 of chapter 2 saved", func() bool { return h.fake.ChapterState(apitest.ChapterID(2, 2)).LastPage == 1 })
}

// Closing the reader keeps the failed finish until the event stream reconnects.
func TestFailedFinishResentOnReconnectAfterClosing(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })
	h.fake.SetFailWrites(false)
	act(func() { h.a.resendProgress(true) })()
	h.until("chapter 1 finished on the server", func() bool {
		return h.fake.ChapterState(ch1).Read && len(h.a.unsaved.writes) == 0
	})
}

// A resend never moves progress back behind what another device saved meanwhile.
func TestFailedProgressResendOnlyMovesForward(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	h.fake.SetFailWrites(false)
	ch2 := apitest.ChapterID(2, 2)
	c := h.fake.ChapterState(ch2)
	c.LastPage = 2
	h.fake.SetChapter(ch2, c)
	act(func() {
		h.a.unsaved.add(progress.Write{Manga: 2, Chapter: ch2, Page: 1}, nil)
		h.a.resendProgress(true)
	})()
	h.until("resend settled", func() bool {
		return h.fake.ChapterState(ch1).Read && len(h.a.unsaved.writes) == 0 && !h.a.progress().Pending()
	})
	if got := h.fake.ChapterState(ch2).LastPage; got != 2 {
		t.Fatalf("resending an old page moved chapter 2 back to page %d", got)
	}
}

// A write that keeps failing is resent once after a success, not after every page turn.
func TestFailedProgressResendDoesNotRepeat(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(func() { h.a.resendProgress(false) })()
	h.until("resend failed", func() bool {
		return h.a.unsaved.resent[ch1] && h.a.unsaved.has(ch1) && !h.a.progress().Pending()
	})
	n := h.fake.Requests("SaveProgress")
	act(func() { h.a.resendProgress(false) })()
	h.settle()
	if got := h.fake.Requests("SaveProgress"); got != n || h.a.unsaved.sending {
		t.Fatalf("resent %d more times without a reconnect", got-n)
	}
}

// Marking the chapter unread afterwards wins over the failed finish.
func TestExplicitMarkDropsFailedFinish(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.fake.SetFailWrites(false)
	act(func() { h.a.markChapterIDs([]int{ch1}, false, func(err error) { t.Error(err) }) })()
	h.until("marked unread", func() bool { return !h.a.libraryWriting && !h.a.unsaved.has(ch1) })
	act(func() { h.a.resendProgress(true) })()
	h.settle()
	if h.fake.ChapterState(ch1).Read {
		t.Fatal("the failed finish overwrote an explicit mark")
	}
}

// Marking a whole title also drops failures of chapters the server already has as marked.
func TestLibraryMarkDropsFailedFinish(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.fake.SetFailWrites(false)
	act(func() { h.a.markLibrary([]int{2}, false) })()
	h.until("title marked unread", func() bool { return !h.a.libraryWriting })
	if h.a.unsaved.has(ch1) {
		t.Fatal("chapter 1 was already unread on the server, so its failed finish was kept")
	}
}

// Saving an earlier chapter late does not make Continue Reading go back to it.
func TestResentProgressKeepsLaterLastRead(t *testing.T) {
	d := &detail{lastRead: 5, chapters: []chapter{{id: 1}, {id: 5, lastReadAt: 200}}}
	late := func(at int64) func(*chapter) {
		return func(c *chapter) { c.lastPage, c.lastReadAt = 1, at }
	}
	applyChapterChange(d, []int{1}, 100, late(100))
	if d.lastRead != 5 || d.chapters[0].lastPage != 1 || d.chapters[0].lastReadAt != 100 {
		t.Fatalf("after a late save: last read %d, chapter 1 %+v", d.lastRead, d.chapters[0])
	}
	applyChapterChange(d, []int{1}, 300, late(300))
	if d.lastRead != 1 {
		t.Fatalf("a resend newer than the last-read chapter should replace it, got %d", d.lastRead)
	}
}

// Retry on the completion view reads the server first, since its failures can come from readers closed long ago.
func TestManualRetryOnlyMovesForward(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	h.fake.SetFailWrites(false)
	ch3 := apitest.ChapterID(2, 3)
	c := h.fake.ChapterState(ch3)
	c.LastPage = 2
	h.fake.SetChapter(ch3, c)
	act(func() {
		h.a.unsaved.add(progress.Write{Manga: 2, Chapter: ch3, Page: 1}, nil)
		h.a.retryProgress()
	})()
	h.until("retry settled", func() bool {
		return h.fake.ChapterState(ch1).Read && len(h.a.unsaved.writes) == 0 && !h.a.progress().Pending()
	})
	if got := h.fake.ChapterState(ch3).LastPage; got != 2 {
		t.Fatalf("retry moved chapter 3 back to page %d", got)
	}
}
