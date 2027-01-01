package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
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

type gatedProgressConn struct {
	backend.Conn

	mu              sync.Mutex
	detailTarget    int
	detailStarted   chan struct{}
	detailRelease   chan struct{}
	detailErr       error
	detailCalls     int
	chaptersStarted chan struct{}
	chaptersRelease chan struct{}
}

func (g *gatedProgressConn) gateDetail(manga int) (started, release chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	started = make(chan struct{})
	release = make(chan struct{})
	g.detailTarget = manga
	g.detailStarted = started
	g.detailRelease = release
	return started, release
}

func (g *gatedProgressConn) setDetailErr(err error) {
	g.mu.Lock()
	g.detailErr = err
	g.mu.Unlock()
}

func (g *gatedProgressConn) detailCallCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.detailCalls
}

func (g *gatedProgressConn) gateChaptersOf() (started, release chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	started = make(chan struct{})
	release = make(chan struct{})
	g.chaptersStarted = started
	g.chaptersRelease = release
	return started, release
}

func (g *gatedProgressConn) MangaDetail(ctx context.Context, id int, refresh bool) (backend.MangaDetail, error) {
	g.mu.Lock()
	g.detailCalls++
	var started, release chan struct{}
	if g.detailStarted != nil && (g.detailTarget == 0 || g.detailTarget == id) {
		started, release = g.detailStarted, g.detailRelease
		g.detailStarted, g.detailRelease = nil, nil
	}
	err := g.detailErr
	g.mu.Unlock()
	if started != nil {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return backend.MangaDetail{}, ctx.Err()
		}
	}
	if err != nil {
		return backend.MangaDetail{}, err
	}
	return g.Conn.MangaDetail(ctx, id, refresh)
}

func (g *gatedProgressConn) ChaptersOf(ctx context.Context, ids []int) ([]backend.ChapterOf, error) {
	g.mu.Lock()
	started, release := g.chaptersStarted, g.chaptersRelease
	g.chaptersStarted, g.chaptersRelease = nil, nil
	g.mu.Unlock()
	if started != nil {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return g.Conn.ChaptersOf(ctx, ids)
}

// Starting an unrelated library write while retryProgress is fetching MangaDetail must be blocked by writesPending
// rather than overlapping and silently dropping the progress retry.
func TestProgressRetryNotDroppedByConcurrentLibraryWrite(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })
	h.fake.SetFailWrites(false)

	gate := &gatedProgressConn{Conn: h.a.conn}
	h.a.conn = gate
	started, release := gate.gateDetail(2)
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	beforeSave := h.fake.Requests("SaveProgress")
	beforeMark := h.fake.Requests("MarkChapters")

	act(h.a.retryProgress)()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for retryProgress MangaDetail")
	}

	if !h.a.writesPending() {
		t.Fatal("expected writesPending() to be true while resendProgress is fetching MangaDetail")
	}

	// Attempt an unrelated library write (manga 1) while manga 2's retryProgress is in flight.
	act(func() { h.a.markLibrary([]int{1}, true) })()
	if h.a.libraryWriting {
		t.Fatal("expected concurrent markLibrary to be rejected while resendProgress is in flight")
	}
	if got := h.fake.Requests("MarkChapters"); got != beforeMark {
		t.Fatalf("unexpected MarkChapters requests during in-flight resend: %d -> %d", beforeMark, got)
	}

	unlock()
	h.until("retryProgress saved chapter 1", func() bool {
		return h.fake.ChapterState(ch1).Read && len(h.a.unsaved.writes) == 0 && !h.a.writesPending()
	})
	if got := h.fake.Requests("SaveProgress"); got <= beforeSave {
		t.Fatalf("expected SaveProgress to run after releasing MangaDetail, count stayed %d", got)
	}
}

// Triggering resendProgress (e.g. reconnect) while an unrelated library write holds libraryWriting
// must defer the resend until endLibraryWrite completes and then save the failed progress.
func TestProgressRetryDeferredDuringUnrelatedLibraryWrite(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })
	h.fake.SetFailWrites(false)

	gate := &gatedProgressConn{Conn: h.a.conn}
	h.a.conn = gate
	started, release := gate.gateChaptersOf()
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	// Start an unrelated library write on manga 1.
	act(func() { h.a.markLibrary([]int{1}, true) })()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for markLibrary ChaptersOf")
	}
	if !h.a.libraryWriting {
		t.Fatal("expected libraryWriting to be true during markLibrary")
	}

	// Reconnect / retry arrives while unrelated library write is in flight.
	act(func() { h.a.resendProgress(true) })()
	if got := gate.detailCallCount(); got != 0 {
		t.Fatalf("expected resendProgress to defer MangaDetail while libraryWriting, got %d call(s)", got)
	}

	unlock()
	h.until("deferred resend completed after library write", func() bool {
		return !h.a.libraryWriting && h.fake.ChapterState(ch1).Read && len(h.a.unsaved.writes) == 0 && !h.a.writesPending()
	})
}

// When a library write explicitly marks the SAME title unread while resendProgress is deferred,
// forgetManga runs before the deferred resend and the failed finish must NOT overwrite the explicit mark.
func TestProgressRetryDeferredDoesNotOverwriteSameTitleExplicitMark(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })
	h.fake.SetFailWrites(false)

	gate := &gatedProgressConn{Conn: h.a.conn}
	h.a.conn = gate
	started, release := gate.gateChaptersOf()
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	act(func() { h.a.markLibrary([]int{2}, false) })()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for same-title markLibrary")
	}

	// Reconnect / retry arrives while same-title explicit unread mark is in flight.
	act(func() { h.a.resendProgress(true) })()

	unlock()
	h.until("same-title mark and deferred resend settled", func() bool {
		return !h.a.libraryWriting && !h.a.writesPending() && h.a.inflight.Load() == 0
	})
	h.settle()
	if h.fake.ChapterState(ch1).Read {
		t.Fatal("deferred resend overwrote same-title explicit unread mark")
	}
	if len(h.a.unsaved.writes) != 0 {
		t.Fatalf("expected unsaved writes to be dropped by explicit mark, got %+v", h.a.unsaved.writes)
	}
}

// Verify the same deferred resend recovery on the real in-process Shiki backend.
func TestProgressRetryDeferredDuringLibraryWriteOnShiki(t *testing.T) {
	s := shikitest.Start(t)
	b := shikiBook()
	b.Manga = append(b.Manga, shikitest.Manga{
		Source: 4242, URL: "/m/moon", Title: "月海", Favorite: true,
		Chapters: []shikitest.Chapter{{URL: "/m/moon/1", Name: "第 1 话", ChapterNumber: 1, SourceOrder: 0}},
	})
	s.Import(s.Admin(), b)

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	if h.a.conn.Kind() != backend.Shiki {
		t.Fatalf("expected Shiki backend, got %v", h.a.conn.Kind())
	}

	lib, err := s.Admin().Library(context.Background())
	if err != nil || len(lib.Entries) != 2 {
		t.Fatalf("unexpected Shiki library: %+v, %v", lib, err)
	}
	var targetManga, otherManga int
	for _, e := range lib.Entries {
		if e.Manga.Title == "星海" {
			targetManga = int(e.Manga.ID)
		} else {
			otherManga = int(e.Manga.ID)
		}
	}
	d, err := s.Admin().Manga(context.Background(), int64(targetManga))
	if err != nil || len(d.Chapters) == 0 {
		t.Fatalf("unexpected Shiki manga detail: %+v, %v", d, err)
	}
	ch1 := int(d.Chapters[len(d.Chapters)-1].ID)

	gate := &gatedProgressConn{Conn: h.a.conn}
	h.a.conn = gate
	started, release := gate.gateChaptersOf()
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	act(func() {
		h.a.unsaved.add(progress.Write{Manga: targetManga, Chapter: ch1, Page: 2, Read: true, At: 100}, errors.New("offline"))
		h.a.markLibrary([]int{otherManga}, true)
	})()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Shiki markLibrary ChaptersOf")
	}

	act(func() { h.a.resendProgress(true) })()
	unlock()

	h.until("Shiki deferred resend saved chapter 1", func() bool {
		return !h.a.libraryWriting && !h.a.writesPending() && len(h.a.unsaved.writes) == 0 && shikiRead(t, s.Admin(), targetManga, ch1)
	})
}

// Liveness: when MangaDetail fails (e.g. server unreachable), sending/pendingResend must clear
// so subsequent library writes and app quit are never permanently blocked.
func TestProgressRetryFailureDoesNotBlockLibraryOrQuit(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })
	h.fake.SetFailWrites(false)

	gate := &gatedProgressConn{Conn: h.a.conn}
	gate.setDetailErr(errors.New("server unreachable"))
	h.a.conn = gate

	act(h.a.retryProgress)()
	h.until("failed MangaDetail cleared sending", func() bool {
		return !h.a.unsaved.sending && !h.a.writesPending() && h.a.inflight.Load() == 0
	})
	if !h.a.unsaved.has(ch1) {
		t.Fatal("expected failed write to remain queued for later retry after MangaDetail error")
	}

	// User must still be able to perform library writes even with an unsaved progress write present.
	act(func() { h.a.markLibrary([]int{1}, true) })()
	h.until("library write succeeded after failed resend", func() bool {
		return !h.a.libraryWriting && !h.a.quitPending() && h.fake.ChapterState(apitest.ChapterID(1, 1)).Read
	})

	// And app quit must not be blocked when no resend is in flight.
	f := &fakeShell{}
	f.install(h.a)
	var ready bool
	act(func() { ready = h.a.readyToQuit() })()
	if !ready || h.a.quitting != quitDone {
		t.Fatalf("expected immediate quit when resend is not in flight: ready=%v quitting=%v", ready, h.a.quitting)
	}
}

// Liveness: if MangaDetail hangs during resendProgress, app quit must still complete within quitWait
// rather than blocking indefinitely.
func TestProgressRetryHungMangaDetailDoesNotBlockQuitForever(t *testing.T) {
	h, _ := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })

	gate := &gatedProgressConn{Conn: h.a.conn}
	h.a.conn = gate
	started, release := gate.gateDetail(2)
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	act(h.a.retryProgress)()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for hung MangaDetail")
	}

	f := &fakeShell{}
	f.install(h.a)
	setForTest(t, &quitWait, 40*time.Millisecond)

	var ready bool
	act(func() { ready = h.a.readyToQuit() })()
	if ready || h.a.quitting != quitFlushing {
		t.Fatalf("expected quitFlushing while MangaDetail is in flight: ready=%v quitting=%v", ready, h.a.quitting)
	}

	h.until("quit completed via quitWait deadline", func() bool {
		return f.quits == 1 && h.a.quitting == quitDone
	})
}

// Liveness: if MangaDetail fails while quitting (quitFlushing), quit finishes promptly without waiting for quitWait.
func TestProgressRetryFailureFinishesQuitPromptly(t *testing.T) {
	h, _ := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })

	gate := &gatedProgressConn{Conn: h.a.conn}
	gate.setDetailErr(errors.New("server unreachable"))
	h.a.conn = gate
	started, release := gate.gateDetail(2)
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	act(h.a.retryProgress)()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for MangaDetail")
	}

	f := &fakeShell{}
	f.install(h.a)
	setForTest(t, &quitWait, time.Hour)

	var ready bool
	act(func() { ready = h.a.readyToQuit() })()
	if ready || h.a.quitting != quitFlushing {
		t.Fatalf("expected quitFlushing while MangaDetail is in flight: ready=%v quitting=%v", ready, h.a.quitting)
	}

	unlock()
	h.until("quit finished immediately after MangaDetail failed", func() bool {
		return f.quits == 1 && h.a.quitting == quitDone
	})
}

// Liveness: when resendProgress is deferred during a same-title explicit mark and quitFlushing starts,
// clearing unsaved writes in markLibrary lets resumeDeferredResend finish quit promptly without waiting for quitWait.
func TestProgressRetryDeferredClearedByMarkFinishesQuitPromptly(t *testing.T) {
	h, _ := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })
	h.fake.SetFailWrites(false)

	gate := &gatedProgressConn{Conn: h.a.conn}
	h.a.conn = gate
	started, release := gate.gateChaptersOf()
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	act(func() { h.a.markLibrary([]int{2}, false) })()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for markLibrary ChaptersOf")
	}

	act(func() { h.a.resendProgress(true) })()
	if !h.a.unsaved.pendingResend {
		t.Fatal("expected pendingResend to be set while libraryWriting is active")
	}

	f := &fakeShell{}
	f.install(h.a)
	setForTest(t, &quitWait, time.Hour)

	var ready bool
	act(func() { ready = h.a.readyToQuit() })()
	if ready || h.a.quitting != quitFlushing {
		t.Fatalf("expected quitFlushing while markLibrary and pendingResend are active: ready=%v quitting=%v", ready, h.a.quitting)
	}

	unlock()
	h.until("quit finished promptly after explicit mark cleared deferred resend", func() bool {
		return f.quits == 1 && h.a.quitting == quitDone && !h.a.unsaved.pendingResend
	})
}

// Defense in depth: even if libraryWriting becomes true while MangaDetail is already in flight,
// the resendProgress callback records pendingResend and endLibraryWrite recovers it automatically.
func TestProgressRetryCallbackLibraryWritingOverlapRecoversOnEndLibraryWrite(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })
	h.fake.SetFailWrites(false)

	gate := &gatedProgressConn{Conn: h.a.conn}
	h.a.conn = gate
	started, release := gate.gateDetail(2)
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	act(h.a.retryProgress)()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for retryProgress MangaDetail")
	}

	// Simulate a library write holding libraryWriting when MangaDetail returns.
	act(func() { h.a.libraryWriting = true })()
	unlock()
	h.until("callback recorded pendingResend", func() bool {
		return !h.a.unsaved.sending && h.a.unsaved.pendingResend
	})

	act(h.a.endLibraryWrite)()
	h.until("endLibraryWrite resumed and saved chapter 1", func() bool {
		return !h.a.libraryWriting && !h.a.writesPending() && h.fake.ChapterState(ch1).Read && len(h.a.unsaved.writes) == 0
	})
}

// Reconnecting while an in-flight MangaDetail fails transiently must queue a follow-up resend
// so quitFlushing waits for the second round and saves chapter 1 before exiting.
func TestProgressRetryReconnectWhileSendingResumesAndSavesBeforeQuit(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })
	h.fake.SetFailWrites(false)

	gate := &gatedProgressConn{Conn: h.a.conn}
	gate.setDetailErr(errors.New("transient detail failure"))
	h.a.conn = gate
	started, release := gate.gateDetail(2)
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	act(func() { h.a.resendProgress(false) })()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first-round MangaDetail")
	}

	// Server recovers and event stream reconnects while round 1 is still in flight.
	gate.setDetailErr(nil)
	act(func() { h.a.resendProgress(true) })()

	f := &fakeShell{}
	f.install(h.a)
	setForTest(t, &quitWait, time.Hour)
	var ready bool
	act(func() { ready = h.a.readyToQuit() })()
	if ready || h.a.quitting != quitFlushing {
		t.Fatalf("expected quitFlushing while resend is in flight: ready=%v quitting=%v", ready, h.a.quitting)
	}

	unlock()
	h.until("second round saved chapter 1 and finished quit", func() bool {
		return f.quits == 1 && h.a.quitting == quitDone && h.fake.ChapterState(ch1).Read && len(h.a.unsaved.writes) == 0
	})
	if got := gate.detailCallCount(); got < 2 {
		t.Fatalf("expected a second MangaDetail round after reconnect, got %d call(s)", got)
	}
}

// Clicking manual Retry while an in-flight resend is settling an already-synced chapter must resume
// and save an earlier chapter that was previously marked in u.resent.
func TestProgressRetryManualRetryWhileSendingAlreadySyncedChapterResumesResentChapter(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })

	// First resend attempt for ch1 fails while writes still fail, marking ch1 in u.resent.
	act(func() { h.a.resendProgress(false) })()
	h.until("ch1 marked resent after failed retry", func() bool {
		return h.a.unsaved.resent[ch1] && h.a.unsaved.has(ch1) && !h.a.unsaved.sending && !h.a.progress().Pending()
	})

	// ch2 is already further ahead on the server, so round 1 settles ch2 without issuing SaveProgress.
	ch2 := apitest.ChapterID(2, 2)
	c2 := h.fake.ChapterState(ch2)
	c2.LastPage = 2
	h.fake.SetChapter(ch2, c2)
	h.fake.SetFailWrites(false)

	gate := &gatedProgressConn{Conn: h.a.conn}
	h.a.conn = gate
	started, release := gate.gateDetail(2)
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	act(func() {
		h.a.unsaved.add(progress.Write{Manga: 2, Chapter: ch2, Page: 1, At: 200}, errors.New("offline"))
		h.a.resendProgress(false)
	})()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for round 1 MangaDetail")
	}

	// User clicks manual Retry on the completion screen while round 1 is in flight.
	act(h.a.retryProgress)()
	unlock()

	h.until("manual retry resumed and saved ch1", func() bool {
		return h.fake.ChapterState(ch1).Read && len(h.a.unsaved.writes) == 0 && !h.a.writesPending()
	})
}

// A chapter that fails while a resend is already in flight, followed by a concurrent resendProgress(true),
// must not be dropped when readyToQuit enters quitFlushing.
func TestProgressRetryNewFailureWhileSendingResumesBeforeQuit(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })
	h.fake.SetFailWrites(false)

	// Mark ch1 already synced on the server so round 1 settles ch1 without queuing a SaveProgress write.
	c1 := h.fake.ChapterState(ch1)
	c1.Read, c1.LastPage = true, 2
	h.fake.SetChapter(ch1, c1)
	ch2 := apitest.ChapterID(2, 2)

	gate := &gatedProgressConn{Conn: h.a.conn}
	h.a.conn = gate
	started, release := gate.gateDetail(2)
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	act(func() { h.a.resendProgress(false) })()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for round 1 MangaDetail")
	}

	// Another chapter fails while round 1 is in flight, and a concurrent reconnect/retry arrives.
	act(func() {
		h.a.unsaved.add(progress.Write{Manga: 2, Chapter: ch2, Page: 2, Read: true, At: 250}, errors.New("offline"))
		h.a.resendProgress(true)
	})()

	f := &fakeShell{}
	f.install(h.a)
	setForTest(t, &quitWait, time.Hour)
	var ready bool
	act(func() { ready = h.a.readyToQuit() })()
	if ready || h.a.quitting != quitFlushing {
		t.Fatalf("expected quitFlushing while resend is in flight: ready=%v quitting=%v", ready, h.a.quitting)
	}

	unlock()
	h.until("newly failed ch2 saved before quit", func() bool {
		return f.quits == 1 && h.a.quitting == quitDone && h.fake.ChapterState(ch2).Read && len(h.a.unsaved.writes) == 0
	})
}

// Liveness: if a queued second round also fails MangaDetail, pendingResend stays cleared so it does not
// loop forever and does not block quit or subsequent library writes.
func TestProgressRetryQueuedSecondRoundFailureDoesNotLoopOrBlockQuit(t *testing.T) {
	h, ch1 := finishWhileFailing(t)
	act(h.a.leaveReader)()
	h.until("reader closed", func() bool { return h.a.reader == nil && !h.a.progress().Pending() })
	h.fake.SetFailWrites(false)

	gate := &gatedProgressConn{Conn: h.a.conn}
	gate.setDetailErr(errors.New("server still offline"))
	h.a.conn = gate
	started, release := gate.gateDetail(2)
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	act(h.a.retryProgress)()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for round 1 MangaDetail")
	}

	// Queue a second round while round 1 is in flight.
	act(func() { h.a.resendProgress(true) })()

	f := &fakeShell{}
	f.install(h.a)
	setForTest(t, &quitWait, time.Hour)
	var ready bool
	act(func() { ready = h.a.readyToQuit() })()
	if ready || h.a.quitting != quitFlushing {
		t.Fatalf("expected quitFlushing while resend is in flight: ready=%v quitting=%v", ready, h.a.quitting)
	}

	unlock()
	h.until("second failed round cleared pendingResend and finished quit promptly", func() bool {
		return f.quits == 1 && h.a.quitting == quitDone && !h.a.unsaved.sending && !h.a.unsaved.pendingResend
	})
	h.settle()
	if got := gate.detailCallCount(); got != 2 {
		t.Fatalf("expected exactly 2 MangaDetail attempts without looping, got %d", got)
	}
	if !h.a.unsaved.has(ch1) {
		t.Fatal("expected ch1 to remain in unsaved writes after failed second round")
	}
}

type failFirstResendConn struct {
	*gatedProgressConn
	attempts                 atomic.Int32
	saveStarted, saveRelease chan struct{}
}

func (g *failFirstResendConn) SaveProgress(ctx context.Context, p backend.Progress) (backend.Unread, error) {
	if g.attempts.Add(1) == 1 {
		if g.saveStarted != nil {
			close(g.saveStarted)
			select {
			case <-g.saveRelease:
			case <-ctx.Done():
				return backend.Unread{}, ctx.Err()
			}
		}
		return backend.Unread{}, errors.New("first resend failed")
	}
	return g.Conn.SaveProgress(ctx, p)
}

func TestProgressRetryWhileSendingWaitsForFailedSave(t *testing.T) {
	for _, stage := range []string{"check", "save"} {
		t.Run(stage, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Chapters, h.fake.Pages = 3, 3
			ch := apitest.ChapterID(2, 2)
			c := h.fake.ChapterState(ch)
			c.Read, c.LastPage = false, 0
			h.fake.SetChapter(ch, c)
			h.connect()
			h.until("library", func() bool { return h.a.libraryLoaded })
			gate := &failFirstResendConn{gatedProgressConn: &gatedProgressConn{Conn: h.a.conn}}
			h.a.conn = gate
			var started, release chan struct{}
			if stage == "check" {
				started, release = gate.gateDetail(2)
			} else {
				started, release = make(chan struct{}), make(chan struct{})
				gate.saveStarted, gate.saveRelease = started, release
			}
			unlock := releaseOnce(t, release)
			act(func() {
				h.a.unsaved.add(progress.Write{Manga: 2, Chapter: ch, Page: 1, At: 100}, errors.New("offline"))
				h.a.resendProgress(false)
			})()
			waitGate(t, h, started, "first progress "+stage)
			f := &fakeShell{}
			f.install(h.a)
			setForTest(t, &quitWait, time.Hour)
			act(func() {
				h.a.retryProgress()
				h.a.resendProgress(false)
				h.a.readyToQuit()
			})()
			unlock()
			h.until("quit after retry", func() bool { return f.quits == 1 })
			if got := gate.attempts.Load(); got != 2 || gate.detailCallCount() != 2 || h.fake.ChapterState(ch).LastPage != 1 || h.a.unsaved.has(ch) {
				t.Fatalf("retry consumed before save settled: checks=%d saves=%d unsaved=%v", gate.detailCallCount(), got, h.a.unsaved.has(ch))
			}
		})
	}
}

func TestProgressRetryKeepsDuplicateSkippable(t *testing.T) {
	for _, tc := range []struct {
		name string
		page int
	}{
		{"needs write", 1},
		{"already synced", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setForTest(t, &progressDelay, time.Hour)
			u := routeHarness(t, bamboo("第1话", "第2话", "第3话"), paper("第 3 话"))
			other := u.a.detail.member(u.ids[1]).chapters[0]
			u.readAt(0, "第1话")

			// A reconnect queues a second check while the first one is failing.
			gate := &gatedProgressConn{Conn: u.a.conn}
			u.a.conn = gate
			gate.setDetailErr(errors.New("offline"))
			first, releaseFirst := gate.gateDetail(u.ids[1])
			unblockFirst := releaseOnce(t, releaseFirst)
			act(func() {
				u.a.unsaved.add(progress.Write{Manga: u.ids[1], Chapter: other.id, Page: tc.page, At: 100}, errors.New("offline"))
				u.a.resendProgress(false)
				u.a.resendProgress(true)
			})()
			waitGate(t, u.harness, first, "first progress check")
			gate.setDetailErr(nil)
			second, releaseSecond := gate.gateDetail(u.ids[1])
			unblockSecond := releaseOnce(t, releaseSecond)
			unblockFirst()
			waitGate(t, u.harness, second, "deferred progress check")
			u.a.conn = gate.Conn

			// Only the second check overlaps the still-cancelable finish.
			u.pageDown(routePages - 1)
			u.until("pending finish", func() bool {
				return u.reading(0, "第1话", routePages) && u.a.progress().Pending()
			})
			unblockSecond()
			u.until("retry settled", func() bool {
				return !u.a.unsaved.sending && !u.a.unsaved.pendingResend && len(u.a.progress().Queued()) == 0
			})
			if _, page, at := u.state(1, other.name); page != tc.page || at != (tc.page > 0) || u.a.unsaved.has(other.id) {
				t.Fatalf("retried chapter: page=%d, has reading time=%v, unsaved=%v", page, at, u.a.unsaved.has(other.id))
			}
			act(func() { u.a.fixRoute(fixSkip) })()
			u.until("skip duplicate", func() bool { return u.reading(0, "第2话", 1) && u.flushed() })
			if read, page, at := u.state(0, "第1话"); read || page != 0 || at {
				t.Fatalf("retry saved the skipped chapter: read=%v, page=%d, has reading time=%v", read, page, at)
			}
		})
	}
}

func TestProgressRetryKeepsNewerTurnForSameChapter(t *testing.T) {
	setForTest(t, &progressDelay, time.Hour)
	h, ch := finishWhileFailing(t)
	h.fake.SetFailWrites(false)
	gate := &gatedProgressConn{Conn: h.a.conn}
	h.a.conn = gate
	started, release := gate.gateDetail(2)
	unlock := releaseOnce(t, release)
	act(h.a.retryProgress)()
	waitGate(t, h, started, "progress check")
	// A new turn supersedes the failed page and inherits its completion flag.
	act(func() {
		h.a.setProgress(step{d: h.a.reader.here().d, id: ch}, progress.Write{Page: 1})
	})()
	unlock()
	h.until("stale retry settled", func() bool { return !h.a.unsaved.sending })
	if h.a.unsaved.has(ch) || !h.a.progress().Pending() || len(h.a.progress().Queued()) != 0 {
		t.Fatal("retry committed or discarded the newer turn before its delay elapsed")
	}
	act(h.a.progress().Flush)()
	h.until("newer turn saved", func() bool { return !h.a.progress().Pending() })
	if c := h.fake.ChapterState(ch); !c.Read || c.LastPage != 1 {
		t.Fatalf("newer turn lost its page or completion: %+v", c)
	}
}

func TestProgressRetrySignOutDropsQueuedResend(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("sign-in", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("library", func() bool { return h.a.libraryLoaded })
	gate := &gatedProgressConn{Conn: h.a.conn}
	h.a.conn = gate
	started, release := gate.gateDetail(2)
	unlock := releaseOnce(t, release)
	ch := apitest.ChapterID(2, 2)
	act(func() {
		h.a.unsaved.add(progress.Write{Manga: 2, Chapter: ch, Page: 1, At: 100}, errors.New("offline"))
		h.a.resendProgress(false)
	})()
	waitGate(t, h, started, "old session progress check")
	act(func() {
		h.a.retryProgress()
		h.a.signOut()
	})()
	unlock()
	h.until("old session drained", func() bool { return h.a.screen == screenLogin && h.a.inflight.Load() == 0 })
	if h.a.writesPending() || h.a.unsaved.pendingAgain || h.a.unsaved.has(ch) || h.a.syncer != nil || gate.detailCallCount() != 1 || h.fake.Requests("SaveProgress") != 0 {
		t.Fatalf("progress survived sign-out: checks=%d saves=%d pending=%v", gate.detailCallCount(), h.fake.Requests("SaveProgress"), h.a.writesPending())
	}
}

// Verify concurrent reconnect during a transient in-flight MangaDetail failure recovers on the real in-process Shiki backend.
func TestProgressRetryReconnectWhileSendingOnShiki(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), shikiBook())

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	if h.a.conn.Kind() != backend.Shiki {
		t.Fatalf("expected Shiki backend, got %v", h.a.conn.Kind())
	}

	lib, err := s.Admin().Library(context.Background())
	if err != nil || len(lib.Entries) == 0 {
		t.Fatalf("unexpected Shiki library: %+v, %v", lib, err)
	}
	targetManga := int(lib.Entries[0].Manga.ID)
	d, err := s.Admin().Manga(context.Background(), int64(targetManga))
	if err != nil || len(d.Chapters) == 0 {
		t.Fatalf("unexpected Shiki manga detail: %+v, %v", d, err)
	}
	ch1 := int(d.Chapters[len(d.Chapters)-1].ID)

	gate := &gatedProgressConn{Conn: h.a.conn}
	gate.setDetailErr(errors.New("transient Shiki detail failure"))
	h.a.conn = gate
	started, release := gate.gateDetail(targetManga)
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	act(func() {
		h.a.unsaved.add(progress.Write{Manga: targetManga, Chapter: ch1, Page: 2, Read: true, At: 100}, errors.New("offline"))
		h.a.resendProgress(false)
	})()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Shiki round 1 MangaDetail")
	}

	gate.setDetailErr(nil)
	act(func() { h.a.resendProgress(true) })()

	f := &fakeShell{}
	f.install(h.a)
	setForTest(t, &quitWait, time.Hour)
	var ready bool
	act(func() { ready = h.a.readyToQuit() })()
	if ready || h.a.quitting != quitFlushing {
		t.Fatalf("expected quitFlushing while Shiki resend is in flight: ready=%v quitting=%v", ready, h.a.quitting)
	}

	unlock()
	h.until("Shiki second round saved chapter 1 and finished quit", func() bool {
		return f.quits == 1 && h.a.quitting == quitDone && len(h.a.unsaved.writes) == 0 && shikiRead(t, s.Admin(), targetManga, ch1)
	})
}
