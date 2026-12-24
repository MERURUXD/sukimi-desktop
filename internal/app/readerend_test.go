package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The completion title follows the work's status. For a finished work with gaps, count unread chapters and target the first one.
// Count the chapter just finished as read; exclude chapters no longer available from their source.
func TestEndTitleByStatus(t *testing.T) {
	d := func(status backend.MangaStatus, read ...bool) *detail {
		d := &detail{status: status}
		for i, r := range read {
			d.chapters = append(d.chapters, chapter{id: i + 1, read: r})
		}
		return d
	}
	for _, c := range []struct {
		what   string
		d      *detail
		want   endTitle
		unread int
		first  int
	}{
		{"连载中，中间没读也是追平", d(backend.StatusOngoing, true, false, false), endCaughtUp, 1, 2},
		{"休载", d(backend.StatusOnHiatus, true, true, false), endCaughtUp, 0, 0},
		{"已完结每话都读过", d(backend.StatusCompleted, true, true, false), endSeries, 0, 0},
		{"出版完结每话都读过", d(backend.StatusPublishingFinished, true, false), endSeries, 0, 0},
		{"已完结中间有没读的", d(backend.StatusCompleted, true, false, false, false), endFinal, 2, 2},
		{"停更", d(backend.StatusCancelled, false, false), endLast, 1, 1},
		{"状态未知", d(backend.StatusUnknown, true), endLast, 0, 0},
	} {
		last := step{c.d, len(c.d.chapters)}
		e := (&reader{}).endOf(last, false)
		if e.title != c.want || e.unread != c.unread || e.first.id != c.first || e.read != len(c.d.chapters)-c.unread {
			t.Errorf("%s: heading %d, %d unread chapters, first unread %d, %d read chapters", c.what, e.title, e.unread, e.first.id, e.read)
		}
	}
	gone := d(backend.StatusCompleted, true, false, false)
	gone.chapters[1].missing = true
	if e := (&reader{}).endOf(step{gone, 3}, false); e.title != endSeries || e.unread != 0 {
		t.Errorf("a chapter no longer on the source should not count as unread: heading %d, %d unread chapters", e.title, e.unread)
	}
}

// If the preferred version of the first unread chapter is gone, "Read Chapter N" (「读第 N 话」) opens an available version from another source.
func TestEndFirstUnreadReadable(t *testing.T) {
	a := &detail{m: labManga(9301, "虚构作品"), status: backend.StatusCompleted, chapters: labChapters(9301, labNumbered("第%d话", 1, 3), 0, func(n int, c *chapter) {
		c.read, c.missing = n != 2, n == 2
	})}
	b := &detail{m: labManga(9302, "虚构作品 连载版"), chapters: labChapters(9302, labNumbered("第 %d 话", 1, 3), 0, nil)}
	d := labWork([]*detail{a, b}, []string{"竹林书屋", "纸上书店"})
	r := &reader{home: d, rt: &route{home: d}}
	e := r.endOf(step{a, a.chapters[2].id}, false)
	if e.title != endFinal || e.unread != 1 || e.first.d != b || e.first.chapter().name != "第 2 话" {
		t.Fatalf("heading %d, %d unread chapters, first unread chapter is %d of %q", e.title, e.unread, e.first.d.m.id, e.first.chapter().name)
	}
}

// Use unified rows for a multi-source work: a chapter read in either source counts as read, leaving only the chapter unread in both.
func TestFinishCountsUnifiedWork(t *testing.T) {
	a := bamboo(numbered("第%d话", 1, 10)...)
	a.read = a.chapters
	book := unifiedBook(a, paper(numbered("第 %d 话", 1, 12)...))
	book.Manga[1].Status = 2 // Mihon's "已完结" status.
	u := newUnifiedHarness(t, book)
	u.pages.Store(true)
	u.a.cfg.Reading = "ltr"
	u.readAt(1, "第 12 话")
	u.readThrough()
	u.until("last chapter finished with 1 unread chapter remaining", func() bool {
		return u.tt.HasText(zh.ReaderEndFinal()) && u.tt.HasText(zh.ReaderEndUnread(1)) && u.tt.HasText(zh.ReaderEndRead("第 11 话"))
	})
	e := u.a.reader.end
	u.until("11 chapters read", func() bool { return e.timed && u.tt.HasText(zh.ReaderEndStats(11, rsDuration(zh, e.spent))) })
}

// Include the current Shiki reading session in the completion screen's total, not just the time already reported.
func TestFinishCountsThisVisit(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), shikiBook())
	h := newHarness(t, "NONE", nil, "")
	front := httptest.NewServer(h.downable(withPages(t, s.Shiki.Handler(), 3)))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.tt.SetLocale("zh-Hans")
	h.openReader("星海", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	h.tt.Advance(time.Minute)
	h.pageDown(3)
	h.until("reading time on the completion screen", func() bool { e := h.a.reader.end; return e != nil && e.timed })
	if e := h.a.reader.end; e.spent < time.Minute {
		t.Fatalf("reading time %v excludes the minute just spent reading", e.spent)
	}
}

// Completion is not a page. Entering it neither writes progress nor changes the page list or position. Turning back returns to the last page.
func TestFinishIsNotAPage(t *testing.T) {
	h := progressHarness(t, 2)
	h.read("第 3 话")
	r := h.a.reader
	h.pageDown(2)
	h.until("last page marks the chapter read", func() bool { return h.reading("第 3 话", 3) && h.fake.ChapterState(apitest.ChapterID(2, 3)).Read })
	h.settle()
	saves, pages := h.saves(), len(r.pages)
	h.pageDown(1)
	h.until("completion screen", func() bool { return h.tt.HasText(zh.ReaderEndSeries()) })
	h.settle()
	h.pageDown(2)
	h.settle()
	if got := h.saves(); !slices.Equal(got, saves) || len(r.pages) != pages || r.index != pages-1 {
		t.Fatalf("completion screen counted as a page: progress %v → %v, page list %d → %d pages, current page %d", saves, got, pages, len(r.pages), r.index+1)
	}
	h.tt.Key(0, ui.KeyLeft)
	h.until("Left arrow to return to the last page", func() bool { return r.end == nil && h.reading("第 3 话", 3) })
}

// Enter activates the primary action from completion and returns to Details if that is where the reader opened. Esc closes the reader.
func TestFinishKeys(t *testing.T) {
	for _, key := range []ui.Key{ui.KeyEnter, ui.KeyEscape} {
		h := readerHarness(t, "ltr", 2, "第 3 话")
		h.pageDown(3)
		h.until("completion screen", func() bool { return h.tt.HasText(zh.ReaderEndSeries()) })
		if h.tt.HasText(zh.DetailBackTo(zh.NavLibrary())) {
			t.Fatal("when opened from Details, both destinations are the same; only Return to Details should remain")
		}
		h.tt.Key(0, key)
		h.until("back to Details after leaving the reader", func() bool { return h.a.screen != screenReader && h.a.shownDetail() != nil })
	}
}

// Completion owns its keyboard input: no chapter switch on [, bookmark on B, or mode change on M. Turning back still returns to the last page.
func TestFinishOwnsKeys(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	r := h.a.reader
	h.pageDown(3)
	h.until("completion screen", func() bool { return r.end != nil })
	for _, k := range []struct {
		mods ui.Modifiers
		key  ui.Key
	}{{0, ui.KeyBracketLeft}, {0, ui.KeyB}, {ui.Shift, ui.KeyB}, {0, ui.KeyM}} {
		h.tt.Key(k.mods, k.key)
		h.until("all background results to arrive", func() bool { return h.a.inflight.Load() == 0 })
		if r.end == nil || !h.reading("第 3 话", 3) || r.mode != "ltr" || len(r.here().chapter().pageMarks) > 0 {
			t.Fatalf("pressing %v on the completion screen acted on the page beneath: completion screen %v, %s page %d, reading mode %s, page bookmarks %v", k.key,
				r.end != nil, r.here().chapter().name, r.pages[r.index].num+1, r.mode, r.here().chapter().pageMarks)
		}
	}
	h.tt.Key(0, ui.KeyPageUp)
	h.until("Return to the last page by turning back", func() bool { return r.end == nil && h.reading("第 3 话", 3) })
}

// Completion and the top bar share window buttons and the drag region. Keep them when bars hide, without duplicate keys on entry or exit.
func TestFinishSharesWindowChrome(t *testing.T) {
	var logged syncBuffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	h := readerHarness(t, "ltr", 2, "第 3 话")
	r := h.a.reader
	h.pageDown(3)
	h.until("completion screen", func() bool { return r.end != nil })
	h.settle()
	if h.tt.HasText(zh.ReaderNextChapter()) || !h.tt.HasText(zh.ChromeMinimize()) {
		t.Fatalf("completion screen should hide top and bottom bars but keep window controls: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyPageUp)
	h.until("back to the last page", func() bool { return r.end == nil })
	h.settle()
	if s := logged.String(); strings.Contains(s, "given twice") {
		t.Fatalf("entering or leaving the completion screen created duplicate window controls: %s", s)
	}
}

// If the previous chapter's read write is in flight, first show the known unread count, then update it once the write succeeds.
func TestFinishFollowsProgressWrites(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	ch2 := apitest.ChapterID(2, 2)
	c := h.fake.ChapterState(ch2)
	c.Read, c.LastPage = false, 0
	h.fake.SetChapter(ch2, c)
	h.connect()
	h.openReader("虚构作品 2", "第 2 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 2 话", 1) })
	release := h.fake.Hold("SaveProgress")
	defer release()
	h.pageDown(3)
	h.until("chapter 3", func() bool { return h.reading("第 3 话", 1) })
	h.pageDown(3)
	h.until("one unread chapter reported before chapter 2's read mark is saved", func() bool {
		return h.tt.HasText(zh.ReaderEndFinal()) && h.tt.HasText(zh.ReaderEndUnread(1))
	})
	release()
	h.until("work marked complete after the write succeeds", func() bool {
		return h.tt.HasText(zh.ReaderEndSeries()) && !h.tt.HasText(zh.ReaderEndUnread(1))
	})
}

// readLastChapter opens Chapter 3 of fictional Work 2. All three chapters have three pages, and Chapters 1 and 2 are already read.
func readLastChapter(t *testing.T) (*harness, int) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	ch3 := apitest.ChapterID(2, 3)
	c := h.fake.ChapterState(ch3)
	c.Read, c.LastPage = false, 0
	h.fake.SetChapter(ch3, c)
	h.connect()
	h.openReader("虚构作品 2", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	return h, ch3
}

// When the final progress write fails both remotely and locally, completion reports the failure even with the top bar hidden.
// Offer a retry and leave the chapter unread until the retry saves it. Clear the warning after success.
func TestFinishSaysProgressNotSaved(t *testing.T) {
	h, ch3 := readLastChapter(t)
	r := h.a.reader
	h.fake.SetFailWrites(true)
	h.pageDown(3)
	failed := zh.ReaderProgressSaveFailed("")
	h.until("unsaved progress notice on the completion screen, with chapter 3 still unread", func() bool {
		return r.end != nil && h.tt.HasText(failed) && h.tt.HasText(zh.ReaderEndFinal()) && h.tt.HasText(zh.ReaderEndUnread(1))
	})
	h.fake.SetFailWrites(false)
	h.click(zh.CommonRetry())
	h.until("chapter 3 counted after a successful retry", func() bool {
		return !h.tt.HasText(failed) && h.tt.HasText(zh.ReaderEndSeries()) && h.fake.ChapterState(ch3).Read
	})
}

// If a page 2 write fails but the last-page write is already pending, completion uses the newest result.
// Do not offer a stale retry that could restore page 2 or overwrite the pending read mark. Count Chapter 3 as read while pending; once saved, the server records the last page and the read mark.
func TestFinishDropsProgressSupersededByLastPage(t *testing.T) {
	h, ch3 := readLastChapter(t)
	r := h.a.reader
	failed := zh.ReaderProgressSaveFailed("")
	h.fake.SetFailWrites(true)
	h.pageDown(1)
	h.until("page 2 progress write to fail", func() bool { return h.tt.HasText(failed) })
	h.fake.SetFailWrites(false)
	release := h.fake.Hold("SaveProgress")
	defer release()
	h.pageDown(2)
	h.until("completion screen with a last-page progress write pending", func() bool {
		waiting, _ := h.fake.Held("SaveProgress")
		return r.end != nil && waiting == 1
	})
	h.settle()
	if h.tt.HasText(failed) || !h.tt.HasText(zh.ReaderEndSeries()) {
		t.Fatalf("completion screen reported page 2's failure while the last-page write was pending: %q", h.tt.Texts())
	}
	release()
	h.until("progress saved on the last page", func() bool { c := h.fake.ChapterState(ch3); return c.Read && c.LastPage == 2 })
	if h.tt.HasText(failed) {
		t.Fatalf("completion screen still reported unsaved progress after the last-page write succeeded: %q", h.tt.Texts())
	}
}

// If page 2 fails only after completion opens, ignore that failure while the later last-page save is pending.
// When the last-page save succeeds, the server records the last page and marks the chapter read.
func TestFinishIgnoresStaleProgressFailingLate(t *testing.T) {
	h, ch3 := readLastChapter(t)
	r := h.a.reader
	failed := zh.ReaderProgressSaveFailed("")
	h.fake.SetFailWrites(true)
	first := h.fake.Hold("SaveProgress")
	defer first()
	h.pageDown(1)
	h.until("page 2 progress write in flight", func() bool { waiting, _ := h.fake.Held("SaveProgress"); return waiting == 1 })
	h.pageDown(2)
	h.until("completion screen", func() bool { return r.end != nil })
	last := h.fake.Hold("SaveProgress")
	defer last()
	first()
	// The hold count drops before the request count rises. One completed failed request is page 2; the remaining held request is for the final page.
	h.until("page 2 write failed while the last-page write is pending", func() bool {
		waiting, _ := h.fake.Held("SaveProgress")
		return h.fake.Requests("SaveProgress") == 1 && waiting == 1
	})
	h.fake.SetFailWrites(false)
	h.settle()
	if h.tt.HasText(failed) || !h.tt.HasText(zh.ReaderEndSeries()) {
		t.Fatalf("completion screen reported page 2's failure while the last-page write was pending: %q", h.tt.Texts())
	}
	last()
	h.until("progress saved on the last page", func() bool { c := h.fake.ChapterState(ch3); return c.Read && c.LastPage == 2 })
}

// For a finished work with unread gaps, state the count and link "Read Chapter N" (「读第 N 话」) to the first unread chapter.
func TestFinishReadsFirstUnread(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	ch1 := apitest.ChapterID(2, 1)
	c := h.fake.ChapterState(ch1)
	c.Read, c.LastPage = false, 0
	h.fake.SetChapter(ch1, c)
	h.connect()
	h.openReader("虚构作品 2", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	h.pageDown(3)
	h.until("last chapter finished with 1 unread chapter remaining", func() bool { return h.tt.HasText(zh.ReaderEndFinal()) && h.tt.HasText(zh.ReaderEndUnread(1)) })
	h.click(zh.ReaderEndRead("第 1 话"))
	h.until("chapter 1 to open", func() bool { return h.a.reader.end == nil && h.reading("第 1 话", 1) })
}

// If a chapter switch is fetching when completion opens on the old chapter, the new chapter must dismiss and replace the completion screen,
// not load underneath it.
func TestFinishClosesWhenSwitchLands(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	r := h.a.reader
	h.pageDown(2)
	h.until("the last page of the last chapter", func() bool { return h.reading("第 3 话", 3) })
	h.settle()
	release := h.fake.Hold("ChapterPages")
	defer release()
	h.tt.Key(0, ui.KeyBracketLeft)
	h.pageDown(1)
	h.until("completion screen while chapter 2 is loading", func() bool { return r.end != nil })
	release()
	h.until("chapter 2 to appear", func() bool { return r.here().chapter().name == "第 2 话" && len(r.fetching) == 0 })
	h.settle()
	if r.end != nil || h.tt.HasText(zh.ReaderEndSeries()) {
		t.Fatal("completion screen still covered chapter 2 after switching to it")
	}
}

// Opening a member's last chapter from Updates or History may leave the membership unknown when turning past the page.
// Wait instead of declaring completion. On failure offer a retry; once members are known, follow the planned next chapter in another source.
func TestFinishWaitsForWorkMembership(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 1, 5)...))
	act(func() { u.a.closeDetail() })()
	hold := make(chan struct{})
	u.mu.Lock()
	u.holdWorks, u.failWorks = hold, true
	u.mu.Unlock()
	defer func() {
		select {
		case <-hold:
		default:
			close(hold)
		}
	}()
	md, err := u.s.Admin().Manga(t.Context(), int64(u.ids[0]))
	if err != nil {
		t.Fatal(err)
	}
	var last int
	for _, c := range md.Chapters {
		if c.Name == "第3话" {
			last = int(c.ID)
		}
	}
	act(func() { u.a.readChapterByID(u.a.mangaRef(u.ids[0], "潮汐", ""), last, "", func() {}) })()
	u.until("chapter 3 from source A", func() bool { return u.reading(0, "第3话", 1) })
	u.readThrough()
	u.until("turn past the last page", func() bool { return u.a.reader.end != nil || u.tt.HasText(zh.ReaderRouteLoading()) })
	if u.a.reader.end != nil {
		t.Fatal("completion screen opened before work membership was confirmed")
	}
	close(hold)
	u.until("confirmation failure notice with retry", func() bool { return u.tt.HasText(zh.ReaderRouteUnsure()) && u.tt.HasText(zh.CommonRetry()) })
	if u.a.reader.end != nil {
		t.Fatal("completion screen opened after work membership lookup failed")
	}
	u.mu.Lock()
	u.failWorks = false
	u.mu.Unlock()
	u.click(zh.CommonRetry())
	u.until("reading to continue at chapter 4 from source B after the check", func() bool { return u.reading(1, "第 4 话", 1) && u.a.reader.end == nil })
}

// endHarness opens page 1 of Chapter 3, with crossPages pages and one viewport of prefetch. The chapter list is verified only near the end,
// so changing the fake server after opening affects that final verification.
func endHarness(t *testing.T, mode string) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, crossPages, 400, 600
	h.a.cfg.Reading, h.a.cfg.ReaderPreload = mode, preloadMin
	h.connect()
	h.openReader("虚构作品 2", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	return h
}

// A failed chapter-list check keeps completion closed and reports that the end could not be confirmed. After a successful retry, turn past the last page.
func TestFinishWaitsForListCheck(t *testing.T) {
	h := endHarness(t, "ltr")
	r := h.a.reader
	h.fake.SetFailOperation("MangaDetail", true)
	h.pageDown(crossPages)
	h.until("notice that the chapter list may be stale", func() bool { return h.tt.HasText(zh.ReaderEndUnsure()) })
	if r.end != nil {
		t.Fatal("completion screen should not open after a failed check")
	}
	asked := h.fake.Requests("MangaDetail")
	h.tt.Advance(time.Second)
	h.settle()
	if got := h.fake.Requests("MangaDetail"); got != asked {
		t.Fatalf("a failed check caused repeated automatic reloads: %d → %d", asked, got)
	}
	h.fake.SetFailOperation("MangaDetail", false)
	h.click(zh.CommonRetry())
	h.until("completion screen after a successful reload", func() bool { return r.end != nil && !h.tt.HasText(zh.ReaderEndUnsure()) })
}

// If another source's chapter list came from a snapshot and final verification fails, retry must fetch it again.
// Having cached chapters must not suppress the fetch and leave completion stuck.
func TestFinishRetryRechecksMember(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(bamboo(numbered("第%d话", 1, 12)...), paper(numbered("第 %d 话", 1, 10)...)))
	u.pages.Store(true)
	u.a.cfg.Reading = "ltr"
	other := u.a.detail.member(u.ids[1])
	act(func() { other.fresh = false })()
	u.mu.Lock()
	u.blocked[u.ids[1]] = true
	u.mu.Unlock()
	u.readAt(0, "第12话")
	u.readThrough()
	u.until("confirmation failure notice with retry", func() bool { return u.tt.HasText(zh.ReaderEndUnsure()) && u.tt.HasText(zh.CommonRetry()) })
	u.unblock()
	u.click(zh.CommonRetry())
	u.until("completion screen after fetching the other source", func() bool { return u.a.reader.end != nil })
}

// End-of-work verification checks each source's chapter list. Concurrent member loads stay within memberLoads; queued members still count toward verification.
// Turning past the last page waits for all verification to complete.
func TestFinishChecksMembersWithinLimit(t *testing.T) {
	n := memberLoads + 2
	names, titles := numbered("书源 %d", 1, n), numbered("潮汐 %d", 1, n)
	var srcs []unifiedSource
	for k := range n {
		srcs = append(srcs, unifiedSource{source: names[k], title: titles[k], chapters: numbered("第%d话", 1, 3)})
	}
	u := routeHarness(t, srcs...)
	hold := make(chan struct{})
	defer func() {
		if hold != nil {
			close(hold)
		}
	}()
	u.mu.Lock()
	u.holdMembers = hold
	u.mu.Unlock()
	before := u.fetches.Load()
	u.readAt(0, "第3话")
	// The current work gets its own request; other members share the limit.
	most := int64(1 + memberLoads)
	u.until("chapter list check after reading to the last chapter", func() bool { return u.fetches.Load()-before >= most })
	time.Sleep(100 * time.Millisecond) // Allow time for any requests that would have exceeded the concurrency limit to arrive.
	if got := u.fetches.Load() - before; got > most {
		t.Fatalf("fetched %d chapter lists concurrently; limit is %d", got, most)
	}
	u.readThrough()
	u.until("turn past the final page while waiting for verification", func() bool { return u.tt.HasText(zh.ReaderEndChecking()) && u.a.reader.end == nil })
	close(hold)
	hold = nil
	u.until("completion screen after all checks finish", func() bool { return u.a.reader.end != nil })
	if got := u.fetches.Load() - before; got != int64(n) {
		t.Fatalf("checked %d chapter lists; want one per source (%d)", got, n)
	}
}

// While the reader is open, it defers change notifications and keeps its chapter list. Final verification detects a newly published chapter,
// so do not claim completion or offer a retry that cannot replace the in-reader list. Offer "返回作品详情" so the reader can find the new chapter there.
func TestFinishNotWhenServerHasMore(t *testing.T) {
	for _, mode := range []string{"ltr", "strip"} {
		t.Run(mode, func(t *testing.T) {
			h := endHarness(t, mode)
			r := h.a.reader
			h.fake.Chapters = 4
			if mode == "strip" {
				h.stripToEnd()
			} else {
				h.pageDown(crossPages)
			}
			h.until("unconfirmed result notice", func() bool { return h.tt.HasText(zh.ReaderEndUnsure()) })
			if mode == "strip" {
				h.stripToEnd() // Verification changed the footer and increased its height.
			}
			if r.end != nil || h.tt.HasText(zh.CommonRetry()) {
				t.Fatalf("new chapter appeared on the server: completion screen %v, visible text %q", r.end != nil, h.tt.Texts())
			}
			h.click(zh.ReaderBackToDetail())
			h.until("chapter 4 visible after returning to Details", func() bool { return h.a.screen != screenReader && h.tt.HasText("第 4 话") })
		})
	}
}

// At the bottom of strip mode, scrolling with the zoom modifier adjusts width; it must not open completion.
func TestStripZoomAtEndNotPull(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 3 话")
	r := h.a.reader
	h.stripToEnd()
	h.until("pull-down hint at the end", func() bool { return h.tt.HasText(zh.ReaderEndPull()) })
	h.stripToEnd()
	width := r.stripWidth
	at := ui.Point{X: 500, Y: 400}
	for range 20 {
		h.tt.SendScroll(at, ui.ScrollEvent{DY: 60, Mods: zoomMods()})
		h.tt.Frame()
	}
	if r.end != nil || r.pull.Peek() > 0 || r.stripWidth >= width {
		t.Fatalf("scrolling with the zoom modifier: completion screen %v, pull %v, width %v → %v", r.end != nil, r.pull.Peek(), width, r.stripWidth)
	}
}

// In strip mode, a short final chapter can be fully visible below the previous chapter at the bottom. Closing without pulling further
// still marks both chapters read if their last pages were visible. Reaching the bottom matters even when the visible rows did not change.
// This also applies when a taller window shows the previous chapter's last page beneath the top visible row.
func TestStripCloseRecordsShortLastChapter(t *testing.T) {
	for _, c := range []struct {
		what string
		high float32
		top  int // Zero-based page index of Chapter 2 in the top visible row at the bottom.
	}{
		{"最上面一行是第 2 话的末页", 700, 2},
		{"第 2 话的末页也露在下面", 800, 1},
	} {
		t.Run(c.what, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 100
			h.a.cfg.Reading = "strip"
			ch2, ch3 := apitest.ChapterID(2, 2), apitest.ChapterID(2, 3)
			s := h.fake.ChapterState(ch2)
			s.Read, s.LastPage = false, 0
			h.fake.SetChapter(ch2, s)
			h.connect()
			h.tt.Resize(float32(testerW), c.high)
			h.openReader("虚构作品 2", "第 2 话")
			h.until("reader to continue at chapter 3", func() bool { r := h.a.reader; return r != nil && len(r.path) == 2 })
			r := h.a.reader
			h.until("all page images loaded and the pull-down hint visible", func() bool {
				return !slices.ContainsFunc(r.pages, func(p page) bool { return p.aspect == 0 }) && h.tt.HasText(zh.ReaderEndPull())
			})
			h.until("mouse wheel reaches the bottom", func() bool {
				if !r.atBottom() {
					h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 30)
				}
				h.tt.Frame()
				return r.atBottom()
			})
			if first, _ := r.list.Visible(); r.stepOf(r.pages[first]).id != ch2 || r.pages[first].num != c.top {
				t.Fatalf("top row at the bottom should be chapter 2 page %d; row %d of %d", c.top+1, first, len(r.pages))
			}
			h.tt.Key(0, ui.KeyEscape)
			h.until("reader closed", func() bool { return h.a.screen != screenReader })
			h.until("write completion", func() bool { return !h.a.progress().Pending() })
			if !h.fake.ChapterState(ch2).Read || !h.fake.ChapterState(ch3).Read {
				t.Fatalf("chapter 2 read %v, chapter 3 read %v, writes %v", h.fake.ChapterState(ch2).Read, h.fake.ChapterState(ch3).Read, h.saves())
			}
		})
	}
}

// A strip-mode chapter still using image placeholder dimensions does not count as read just because the placeholder is visible at the bottom.
// Mark it read once the actual bottom is visible after the image loads.
func TestStripPlaceholderEndWaitsForImages(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 100
	h.a.cfg.Reading = "strip"
	ch2, ch3 := apitest.ChapterID(2, 2), apitest.ChapterID(2, 3)
	s := h.fake.ChapterState(ch2)
	s.Read, s.LastPage = false, 0
	h.fake.SetChapter(ch2, s)
	open := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(open) }) }
	t.Cleanup(release)
	h.fake.PageImage = func(ch, _ int) []byte {
		if ch == ch3 {
			<-open
		}
		return nil
	}
	h.connect()
	h.tt.Resize(float32(testerW), 1600)
	h.openReader("虚构作品 2", "第 2 话")
	h.until("reader to continue at chapter 3", func() bool { r := h.a.reader; return r != nil && len(r.path) == 2 })
	r := h.a.reader
	act(func() { r.stripWidth = stripMin })()
	h.until("bottom reached using placeholder sizes, with the pull-down hint", func() bool {
		r.list.ScrollToEnd()
		h.tt.Frame()
		return h.tt.HasText(zh.ReaderEndPull()) && r.atBottom() && r.lastVisible == len(r.pages)-1
	})
	h.settle()
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	if first, _ := r.list.Visible(); r.stepOf(r.pages[first]).id != ch2 || r.pages[len(r.pages)-1].aspect != 0 {
		t.Fatalf("top row should still be in chapter 2 while chapter 3 images load; row %d", first)
	}
	if slices.ContainsFunc(h.saves(), func(s string) bool { return strings.HasPrefix(s, itoa(ch3)+":") }) {
		t.Fatalf("chapter 3 used placeholder sizes and should not be recorded; writes %v", h.saves())
	}
	release()
	h.until("chapter 3 recorded as read after its images load", func() bool { return !h.a.progress().Pending() && h.fake.ChapterState(ch3).Read })
}

// In strip mode, pulling about one-third of the viewport past the bottom opens completion. A short pull snaps back; scrolling up returns to the last page.
func TestStripPullOpensFinish(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 3 话")
	r := h.a.reader
	h.stripToEnd()
	h.until("pull-down hint at the end", func() bool { return h.tt.HasText(zh.ReaderEndPull()) })
	h.stripToEnd() // Verification changed the footer and increased its height.
	at := ui.Point{X: 500, Y: 400}
	h.tt.Scroll(at, 0, 40)
	h.tt.Frame()
	if r.pull.Peek() <= 0 || r.end != nil {
		t.Fatalf("a short pull at the bottom should move the page without opening completion; pull %v", r.pull.Peek())
	}
	h.tt.Advance(swipeQuiet + 100*time.Millisecond)
	h.until("snapback after releasing below the pull threshold", func() bool { return r.pull.Peek() == 0 })
	// The second pull also responds and snaps back; the frame-driven indicator updates both effects.
	h.tt.Scroll(at, 0, 40)
	h.tt.Frame()
	if r.pull.Peek() <= 0 {
		t.Fatal("page did not follow the second pull")
	}
	h.until("snapback after the second pull stops below the threshold", func() bool { return r.pull.Peek() == 0 })
	for range 20 {
		if r.end != nil {
			break
		}
		h.tt.Scroll(at, 0, 60)
		h.tt.Frame()
	}
	h.until("completion screen after crossing the pull threshold", func() bool { return h.tt.HasText(zh.ReaderEndSeries()) })
	h.tt.Scroll(at, 0, -40)
	h.until("scroll back to the last page", func() bool { return r.end == nil && !h.tt.HasText(zh.ReaderEndSeries()) })
}

// If the last image has not loaded in a two-page spread, its width may change pagination. Turning past the provisional spread does not finish the work.
// A loaded spread-width image gets its own spread. With split-wide-pages enabled, read both halves before completion.
func TestFinishWaitsForLastPageSize(t *testing.T) {
	for _, layout := range []string{"double", "split"} {
		t.Run(layout, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Chapters, h.fake.Pages = 3, 4
			wide, open := twoTonePNG(t), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(open) }) }
			t.Cleanup(release)
			h.fake.PageImage = func(_, n int) []byte {
				if n != 3 {
					return nil
				}
				<-open
				return wide
			}
			h.a.cfg.Reading, h.a.cfg.ReaderOffset, h.a.cfg.ReaderSplit = "ltr", "off", layout == "split"
			h.connect()
			h.openReader("虚构作品 2", "第 3 话")
			h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
			r := h.a.reader
			if layout == "double" {
				act(func() { h.a.setDouble(true) })()
				h.until("two-page display", func() bool { return r.double() })
				h.pageDown(1)
				h.until("last screen with the final page still loading", func() bool { return h.reading("第 3 话", 3) && slices.Contains(r.spread(), 3) })
			} else {
				h.pageDown(3)
				h.until("last page still loading", func() bool { return h.reading("第 3 话", 4) })
			}
			h.until("chapter list check to finish", func() bool { return h.a.endState(r.path[0]) == endKnown })
			h.pageDown(1)
			h.settle()
			if r.end != nil {
				t.Fatal("turning past the last page opened completion while the image dimensions were still unknown")
			}
			release()
			h.until("last page loaded", func() bool { return r.pages[3].orig != 0 })
			h.pageDown(1)
			if layout == "double" {
				h.until("wide spread to occupy a screen by itself", func() bool { return h.reading("第 3 话", 4) && len(r.spread()) == 1 && r.end == nil })
			} else {
				h.until("second half of the split final page", func() bool { return h.reading("第 3 话", 4) && r.half == 1 && r.end == nil })
			}
			h.pageDown(1)
			h.until("completion screen after advancing past the last page", func() bool { return r.end != nil })
		})
	}
}

// At the bottom of the final strip chapter, turning past the end queues an action during verification. Scrolling up within the last tall page cancels it.
// Finishing the check must neither pull the reader back down nor open completion. Even after returning to the bottom, another turn is required.
func TestStripPendingTurnDropsWhenLeavingBottom(t *testing.T) {
	for _, back := range []bool{false, true} {
		name := "stay"
		if back {
			name = "back"
		}
		t.Run(name, func(t *testing.T) {
			h := endHarness(t, "strip")
			r := h.a.reader
			release := h.fake.Hold("MangaDetail")
			defer release()
			h.stripToEnd()
			h.until("chapter list check in progress", func() bool { return h.tt.HasText(zh.ReaderEndChecking()) })
			h.tt.Key(0, ui.KeyPageDown)
			h.tt.Frame()
			h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, -120)
			h.until("a slight scroll upward while still on the last page", func() bool { return !r.atBottom() && r.lastVisible == len(r.pages)-1 })
			if back {
				h.stripToEnd()
			}
			release()
			h.until("verification completed", func() bool { return !r.d.refreshing && h.a.inflight.Load() == 0 })
			h.settle()
			// Verification changes the footer height, so even returning to the old bottom may leave the reader above the new one. Check for unwanted scrolling only in the stay case.
			if r.end != nil || !back && r.atBottom() {
				t.Fatalf("leaving the bottom did not clear the pending turn: completion screen %v, at bottom %v", r.end != nil, r.atBottom())
			}
		})
	}
}

// Time spent on the completion screen is not time spent reading a page. For Shiki sessions, resume counting when the reader returns to the final page.
func TestFinishPausesReading(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	front := httptest.NewServer(h.downable(withPages(t, s.Shiki.Handler(), 3)))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.tt.SetLocale("zh-Hans")
	h.openReader("星海", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	h.tt.Advance(time.Minute)
	h.pageDown(3)
	h.until("completion screen", func() bool { return h.a.reader.end != nil })
	// The fake clock advances with real time, so keep the simulated offset below the server's five-minute tolerance.
	h.tt.Advance(2 * time.Minute)
	h.tt.Frame()
	h.tt.Key(0, ui.KeyPageUp)
	h.until("back to the last page", func() bool { return h.a.reader.end == nil && h.reading("第 3 话", 3) })
	h.tt.Advance(30 * time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.until("reader closed", func() bool { return h.a.screen != screenReader })

	var got api.ReadingEntry
	h.until("reading session reported to the server", func() bool {
		page, err := admin.ReadingSessions(context.Background(), client.ReadingQuery{ChapterID: int64(chapters[2])})
		if err != nil || len(page.Entries) != 1 || page.Entries[0].EndedAt == nil {
			return false
		}
		got = page.Entries[0]
		return !h.a.reading.sending && len(h.a.reading.outbox) == 0
	})
	if got.DurationMs < 90_000 || got.DurationMs > 95_000 {
		t.Errorf("reading time was %d ms; want only the minute and a half on the pages, excluding two minutes on completion", got.DurationMs)
	}
}

// pagePNG makes a w-by-h PNG page fixture.
func pagePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// pullDown pulls past the strip bottom until the completion screen opens.
func (h *harness) pullDown() {
	r := h.a.reader
	at := ui.Point{X: 500, Y: 400}
	for range 20 {
		if r.end != nil {
			return
		}
		h.tt.Scroll(at, 0, 60)
		h.tt.Frame()
	}
}

// An unloaded last strip image uses placeholder dimensions. Reaching that temporary bottom must not open completion on pull or a page-turn key.
// Once the taller real image loads, scroll to its actual bottom before pulling to open completion.
func TestStripFinishWaitsForLastImage(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 600
	tall, open := pagePNG(t, 100, 600), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(open) }) }
	t.Cleanup(release)
	h.fake.PageImage = func(_, n int) []byte {
		if n != 2 {
			return nil
		}
		<-open
		return tall
	}
	h.a.cfg.Reading = "strip"
	h.connect()
	h.openReader("虚构作品 2", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	r := h.a.reader
	h.until("chapter list check to finish", func() bool { return h.a.endState(r.path[0]) == endKnown })
	h.until("bottom of the placeholder", func() bool {
		r.list.ScrollToEnd()
		h.tt.Frame()
		return h.tt.HasText(zh.ReaderEndPull()) && r.atBottom() && r.lastVisible == len(r.pages)-1
	})
	if r.pages[2].aspect != 0 {
		t.Fatal("final page already loaded; cannot test pending-image behavior")
	}
	h.pullDown()
	h.tt.Key(0, ui.KeyPageDown)
	h.settle()
	if r.end != nil {
		t.Fatal("completion screen opened before the final page loaded and its bottom was visible")
	}
	release()
	h.until("final page loaded taller than its placeholder", func() bool { return r.pages[2].aspect > 0 && !r.atBottom() })
	h.stripToEnd()
	h.pullDown()
	h.until("completion screen after pulling at the actual bottom", func() bool { return r.end != nil })
}

// With a tall window and narrow strip, the tail of Chapter 1 can stay at the top while all of prefetched Chapter 2 is visible below.
// Even before Chapter 2 joins the route, prefetch Chapter 3 rather than treat the current bottom as completion.
// At Chapter 3's true completion, the previous routed chapter must be Chapter 2.
func TestStripRouteTailNotEnd(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 1, 3)...))
	u.a.cfg.Reading = "strip"
	u.tt.Resize(float32(testerW), 2400)
	u.readAt(0, "第1话")
	r := u.a.reader
	act(func() { r.stripWidth = stripMin })()
	u.until("chapter 3 to load into the strip", func() bool { return len(r.path) == 3 })
	if first, _ := r.list.Visible(); r.stepOf(r.pages[first]).chapter().name != "第1话" {
		t.Fatalf("top row must still be in chapter 1 to exercise this case; row %d", first)
	}
	u.stripToEnd()
	u.until("pull-down hint at the end", func() bool { return u.tt.HasText(zh.ReaderEndPull()) })
	u.stripToEnd()
	u.pullDown()
	u.until("completion screen referring to chapter 3", func() bool { return r.end != nil && u.tt.HasText("潮汐 · 第3话") })
	u.tt.Key(0, ui.KeyPageUp)
	u.until("back to the last page", func() bool { return r.end == nil })
	// Shorten the window and scroll to the bottom so the top visible row enters Chapter 3.
	u.tt.Resize(float32(testerW), 700)
	u.stripToEnd()
	u.until("top row in chapter 3", func() bool { return r.here().chapter().name == "第3话" })
	u.tt.Key(0, ui.KeyBracketLeft)
	u.until("chapter 2 as the previous chapter", func() bool {
		s := r.here()
		return s.d.m.id == u.ids[0] && s.chapter().name == "第2话" && len(r.fetching) == 0
	})
}

// Making the window taller while completion is open reflows the strip beneath it. Do not record the newly exposed earlier row as progress.
func TestStripFinishKeepsProgressOnResize(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 3 话")
	r := h.a.reader
	h.stripToEnd()
	h.until("pull-down hint at the end", func() bool { return h.tt.HasText(zh.ReaderEndPull()) })
	h.stripToEnd()
	h.pullDown()
	h.until("completion screen", func() bool { return r.end != nil })
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	saves, first := h.saves(), r.index
	h.tt.Resize(float32(testerW), 1400)
	h.until("strip layout beneath the completion screen to move its top row earlier", func() bool { return r.index < first })
	h.settle()
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	if got := h.saves(); !slices.Equal(got, saves) {
		t.Fatalf("progress was recorded while the completion screen was open: %v → %v", saves, got)
	}
}

// On the completion screen for a finished work with unread chapters, a long unread chapter title must not
// push the action button outside the viewport or squash the unread count text into a narrow vertical column.
func TestEndUnreadLongChapterTitleLayout(t *testing.T) {
	const (
		longChapterZH = "第 142 话 特别纪念超长副标题：在星辰坠落的黄昏海岸与久别重逢的伙伴再次约定明天（前后篇完全收录修订版）"
		longChapterEN = "Chapter 142: Special Commemorative Extended Subtitle — Making Another Promise at the Starlit Twilight Coast (Complete Revised Edition)"
	)
	shotDir := os.Getenv("SUKIMI_END_SHOT_DIR")

	cases := []struct {
		name    string
		width   float32
		height  float32
		locale  string
		theme   *ui.Theme
		chapter string
	}{
		{"860-zh-light", 860, 720, "zh-Hans", lightTheme, longChapterZH},
		{"860-zh-dark", 860, 720, "zh-Hans", darkTheme, longChapterZH},
		{"860-en-light", 860, 720, "en", lightTheme, longChapterEN},
		{"860-en-dark", 860, 720, "en", darkTheme, longChapterEN},
		{"1100-en-light", 1100, 720, "en", lightTheme, longChapterEN},
		{"1100-en-dark", 1100, 720, "en", darkTheme, longChapterEN},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &detail{
				m:      labManga(9510, "星海旅人"),
				status: backend.StatusCompleted,
				chapters: []chapter{
					{id: 1, name: tc.chapter, read: false},
					{id: 2, name: "第 143 话", read: false},
					{id: 3, name: "最终话 尾声", read: true},
				},
			}
			last := step{d: d, id: 3}
			end := &readerEnd{last: last, spent: 18 * time.Minute, timed: true}
			cfg := &config{ReaderBg: "auto"}
			r := &reader{d: d, mode: "ltr", cfg: cfg, end: end}
			a := &app{
				cfg:          cfg,
				section:      "library",
				screen:       screenReader,
				reader:       r,
				reduceMotion: true,
			}

			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(tc.theme)
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					a.endView(end)
				})
			}, tc.width, tc.height)
			tt.SetLocale(tc.locale)
			tt.Frame()

			if shotDir != "" {
				if err := os.MkdirAll(shotDir, 0o755); err != nil {
					t.Fatalf("mkdir %s: %v", shotDir, err)
				}
				f, err := os.Create(filepath.Join(shotDir, tc.name+".png"))
				if err != nil {
					t.Fatalf("create shot: %v", err)
				}
				if err := png.Encode(f, tt.Image()); err != nil {
					f.Close()
					t.Fatalf("encode shot: %v", err)
				}
				f.Close()
			}

			m := locales.In(tc.locale)
			unreadText := m.ReaderEndUnread(2)
			readLabel := m.ReaderEndRead(tc.chapter)

			unreadRect, ok := tt.Find(unreadText)
			if !ok {
				t.Fatalf("missing unread count %q; texts=%q", unreadText, tt.Texts())
			}
			btnRect, ok := tt.Find(readLabel)
			if !ok {
				t.Fatalf("missing read button %q; texts=%q", readLabel, tt.Texts())
			}

			const padX = float32(24)
			t.Logf("unread=%+v btn=%+v viewport=%.0fx%.0f", unreadRect, btnRect, tc.width, tc.height)

			// Unread count must stay single-line and readable, not squashed into a tall narrow strip.
			if unreadRect.H > 32 {
				t.Errorf("unread count %q wrapped/squashed vertically: W=%.1f H=%.1f (want H<=32)", unreadText, unreadRect.W, unreadRect.H)
			}
			if unreadRect.W < 40 {
				t.Errorf("unread count %q squashed horizontally: W=%.1f H=%.1f (want W>=40)", unreadText, unreadRect.W, unreadRect.H)
			}

			// Read button must stay inside the horizontal safe area and not overlap the unread count.
			if btnRect.X < padX {
				t.Errorf("read button overflows left safe area: left=%.1f < %.1f", btnRect.X, padX)
			}
			if btnRight := btnRect.X + btnRect.W; btnRight > tc.width-padX {
				t.Errorf("read button overflows right safe area: right=%.1f > %.1f (overflow +%.1fpx)", btnRight, tc.width-padX, btnRight-(tc.width-padX))
			}
			if unreadRect.X < padX {
				t.Errorf("unread count overflows left safe area: left=%.1f < %.1f", unreadRect.X, padX)
			}
			if btnRect.X < unreadRect.X+unreadRect.W-0.5 {
				t.Errorf("read button overlaps unread count: unread right=%.1f, btn left=%.1f", unreadRect.X+unreadRect.W, btnRect.X)
			}
		})
	}

	// Short chapter title should keep its compact natural width rather than stretching to the max row width.
	t.Run("short-chapter-compact", func(t *testing.T) {
		d := &detail{
			m:      labManga(9511, "星海旅人"),
			status: backend.StatusCompleted,
			chapters: []chapter{
				{id: 1, name: "第 1 话", read: false},
				{id: 2, name: "第 2 话", read: true},
			},
		}
		last := step{d: d, id: 2}
		end := &readerEnd{last: last, spent: 5 * time.Minute, timed: true}
		cfg := &config{ReaderBg: "auto"}
		r := &reader{d: d, mode: "ltr", cfg: cfg, end: end}
		a := &app{cfg: cfg, section: "library", screen: screenReader, reader: r, reduceMotion: true}

		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(lightTheme)
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				a.endView(end)
			})
		}, 860, 720)
		tt.SetLocale("zh-Hans")
		tt.Frame()

		btnRect, ok := tt.Find(zh.ReaderEndRead("第 1 话"))
		if !ok {
			t.Fatalf("missing short chapter button; texts=%q", tt.Texts())
		}
		if btnRect.W > 200 {
			t.Errorf("short chapter button stretched unexpectedly: %s", fmt.Sprintf("W=%.1f", btnRect.W))
		}
	})
}
