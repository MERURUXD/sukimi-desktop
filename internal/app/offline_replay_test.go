package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// replayHarness opens the details of an in-process Shiki work whose first unread chapter has a local copy.
// hold keeps the next detail responses back, already computed, until release closes.
type replayHarness struct {
	*harness
	chapter      int
	hold         atomic.Bool
	noUser       atomic.Bool // Fail account lookups while the rest of the server still answers.
	dropped      atomic.Bool // The first event stream already ended; later ones stay up.
	failMark     atomic.Bool // Fail chapter mark writes.
	markRequests atomic.Int32
	held         chan struct{}
	release      chan struct{}
	streams      chan struct{} // Closing it ends the event streams opened so far.
}

func newReplayHarness(t *testing.T) *replayHarness {
	t.Helper()
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	h := &replayHarness{harness: newHarness(t, "NONE", nil, ""), held: make(chan struct{}, 8), release: make(chan struct{}), streams: make(chan struct{})}
	detail := regexp.MustCompile(`^/api/v1/manga/\d+$`)
	next := s.Shiki.Handler()
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && r.URL.Path == "/api/v1/chapters/state" {
			h.markRequests.Add(1)
			if h.failMark.Load() {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
		}
		if h.noUser.Load() && r.URL.Path == "/api/v1/me" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if r.URL.Path == "/api/v1/events" && !h.dropped.Load() {
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			go func() {
				select {
				case <-h.streams:
					cancel()
				case <-ctx.Done():
				}
			}()
			r = r.WithContext(ctx)
		}
		if !h.hold.Load() || r.Method != http.MethodGet || !detail.MatchString(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		h.held <- struct{}{}
		<-h.release
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
	})))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("live updates connected", func() bool { return h.a.live && h.a.offStore() != nil })
	h.click("星海")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading && !h.a.detail.refreshing })

	d, st := h.a.detail, h.a.offStore()
	for _, c := range d.chapters {
		if !c.read {
			h.chapter = c.id
			break
		}
	}
	if h.chapter == 0 {
		t.Fatal("the fake work has no unread chapter")
	}
	if err := st.PutManga(offlineManga(d), 1); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(d.m.id, h.chapter)
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if err := w.Add([]byte("page")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Commit(1); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *replayHarness) queue(p offline.Progress) {
	h.t.Helper()
	p.Chapter = h.chapter
	if err := h.a.offStore().Record(p, true); err != nil {
		h.t.Fatal(err)
	}
}

func (h *replayHarness) save(w progress.Write) {
	h.t.Helper()
	w.Chapter = h.chapter
	h.a.progress().Set(w)
	h.a.progress().Flush()
	h.until("progress saved", func() bool { return !h.a.progress().Pending() })
}

func (h *replayHarness) server() (page int, read bool) {
	h.t.Helper()
	return h.serverChapter(h.chapter)
}

func (h *replayHarness) serverChapter(chapterID int) (page int, read bool) {
	h.t.Helper()
	r, err := h.a.conn.MangaDetail(h.a.sessionCtx, h.a.detail.m.id, false)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, c := range r.Chapters {
		if c.ID == chapterID {
			return c.LastPage, c.Read
		}
	}
	h.t.Fatal("chapter missing on the server")
	return 0, false
}

func (h *replayHarness) storeCopy(chapterID int) {
	h.t.Helper()
	d, st := h.a.detail, h.a.offStore()
	w, err := st.Begin(d.m.id, chapterID)
	if err != nil {
		h.t.Fatal(err)
	}
	for range 4 {
		if err := w.Add([]byte("page")); err != nil {
			h.t.Fatal(err)
		}
	}
	if err := w.Commit(1); err != nil {
		h.t.Fatal(err)
	}
}

func (h *replayHarness) queueChapter(chapterID int, p offline.Progress) {
	h.t.Helper()
	p.Chapter = chapterID
	if err := h.a.offStore().Record(p, true); err != nil {
		h.t.Fatal(err)
	}
}

// Progress kept during an outage must reach the server when the connection recovers, without a restart.
func TestQueuedProgressReplaysWhenLiveUpdatesRecover(t *testing.T) {
	h := newReplayHarness(t)
	h.queue(offline.Progress{Page: 3, Read: true, At: time.Now().Unix()})
	h.dropped.Store(true)
	close(h.streams)
	h.until("live updates dropped", func() bool { return !h.a.live })
	h.until("queued progress sent back", func() bool { return len(h.a.offStore().Pending()) == 0 })
	if _, read := h.server(); !read {
		t.Fatal("the finished chapter is still unread on the server")
	}
}

// A replay that read the queue before a newer page was saved must not put the older page back.
func TestReplayDoesNotOverwriteNewerSave(t *testing.T) {
	h := newReplayHarness(t)
	h.queue(offline.Progress{Page: 1, At: time.Now().Unix()})
	h.hold.Store(true)
	h.post(h.a.syncOffline)
	h.until("replay waiting for details", func() bool { return len(h.held) > 0 })
	h.hold.Store(false)
	h.save(progress.Write{Page: 2})
	close(h.release)
	h.until("replay finished", func() bool { return h.a.inflight.Load() == 0 })
	if page, _ := h.server(); page != 2 {
		t.Fatalf("server page is %d after the replay; want the newer page 2", page)
	}
	if p := h.a.offStore().Pending(); len(p) != 0 {
		t.Fatalf("superseded progress is still queued: %+v", p)
	}
}

func (h *replayHarness) checkOfflineMark(id int, read bool, page int) {
	h.t.Helper()
	for _, m := range h.a.offStore().Mangas() {
		for _, c := range m.Chapters {
			if c.ID == id && c.Saved() {
				if c.Read != read || c.LastPage != page || (c.DoneAt > 0) != read {
					h.t.Fatalf("offline chapter = %+v, want read=%v page=%d", c, read, page)
				}
				return
			}
		}
	}
	h.t.Fatalf("missing offline chapter %d", id)
}

// Marking a chapter unread must not be undone later by a completion queued before it.
func TestMarkUnreadDropsQueuedCompletion(t *testing.T) {
	h := newReplayHarness(t)
	h.queue(offline.Progress{Page: 3, Read: true, At: time.Now().Unix()})
	h.save(progress.Write{Page: 3})
	h.save(progress.Write{Page: 3, Read: true})
	h.queue(offline.Progress{Page: 3, Read: true, At: time.Now().Unix()})
	h.a.markChapterIDs([]int{h.chapter}, false, func(err error) { t.Error(err) })
	h.until("marked unread", func() bool { return !h.a.libraryWriting })
	h.checkOfflineMark(h.chapter, false, 0)
	h.post(h.a.syncOffline)
	h.until("replay finished", func() bool { return h.a.inflight.Load() == 0 })
	if _, read := h.server(); read {
		t.Fatal("a completion queued earlier marked the chapter read again")
	}
}

// A server that answers the probe but cannot restore the session is as unusable as an unreachable one: open the shelf instead of stranding the user on an empty page.
func TestFailedRestoreOpensOfflineShelf(t *testing.T) {
	h := newReplayHarness(t)
	h.noUser.Store(true)
	h.a.connect()
	h.until("connection attempt finished", func() bool { return !h.a.busy })
	if h.a.screen != screenOffline || h.a.conn != nil || h.a.off == nil || h.a.off.note == nil {
		t.Fatalf("after a failed restore: screen=%v conn=%v; want the offline shelf with a reason", h.a.screen, h.a.conn)
	}
	h.noUser.Store(false)
	h.a.connect()
	h.until("reconnected", func() bool { return h.a.screen == screenMain && h.a.conn != nil })
}

// Without a local copy there is no shelf to open, so show the connection problem where it can be retried.
func TestFailedRestoreWithoutCopiesReturnsToConnect(t *testing.T) {
	h := newReplayHarness(t)
	if err := h.a.offStore().Delete(h.chapter); err != nil {
		t.Fatal(err)
	}
	h.noUser.Store(true)
	h.a.connect()
	h.until("connection attempt finished", func() bool { return !h.a.busy })
	if h.a.screen != screenConnect || h.a.authProblem == nil {
		t.Fatalf("after a failed restore: screen=%v problem=%v; want the connection screen with an error", h.a.screen, h.a.authProblem != nil)
	}
}

// Leaving a session must not lose the last page turns of a chapter with a local copy, whether still debounced or in flight.
func TestSessionResetKeepsUnsentProgress(t *testing.T) {
	h := newReplayHarness(t)
	was := progressDelay
	progressDelay = time.Hour
	t.Cleanup(func() { progressDelay = was })
	h.a.progress().Set(progress.Write{Chapter: h.chapter, Page: 2})
	h.down.Store(true)
	h.a.connect()
	h.until("offline shelf", func() bool { return h.a.screen == screenOffline })
	p := h.a.offStore().Pending()
	if len(p) != 1 || p[0].Chapter != h.chapter || p[0].Page != 2 {
		t.Fatalf("queued progress = %+v, want page 2 of chapter %d", p, h.chapter)
	}
}

// Progress sent back late keeps its reading time, so Continue Reading stays at the chapter read since.
func TestReplayKeepsLaterLastRead(t *testing.T) {
	h := newReplayHarness(t)
	then := time.Now().Add(-10 * time.Minute).Unix()
	h.queue(offline.Progress{Page: 1, At: then})
	d, later := h.a.detail, 0
	for _, c := range d.chapters {
		if c.id != h.chapter {
			later = c.id
		}
	}
	h.a.progress().Set(progress.Write{Chapter: later, Page: 1})
	h.a.progress().Flush()
	h.until("later chapter saved", func() bool { return !h.a.progress().Pending() && d.lastRead == later })
	h.post(h.a.syncOffline)
	h.until("queued progress sent back", func() bool { return len(h.a.offStore().Pending()) == 0 && h.a.inflight.Load() == 0 })
	h.settle()
	if c := d.chapters[d.indexOf(h.chapter)]; d.lastRead != later || c.lastPage != 1 || c.lastReadAt != then {
		t.Fatalf("last read = %d, want %d; replayed chapter = page %d at %d, want page 1 at %d", d.lastRead, later, c.lastPage, c.lastReadAt, then)
	}
}

// A resent write that ends up in the queue is still from when it was read, not from when resending it failed.
func TestQueuedResendKeepsReadingTime(t *testing.T) {
	then := time.Now().Add(-10 * time.Minute).Unix()
	for name, queue := range map[string]func(h *replayHarness, w progress.Write){
		"resend failed": func(h *replayHarness, w progress.Write) { h.a.keepProgress(h.a.offStore(), w) },
		"session ended": func(h *replayHarness, w progress.Write) {
			h.down.Store(true)
			h.a.progress().Set(w)
			h.a.keepUnsentProgress()
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newReplayHarness(t)
			w := progress.Write{Manga: h.a.detail.m.id, Chapter: h.chapter, Page: 1, At: then}
			h.post(func() { queue(h, w) })
			h.until("write queued", func() bool { return len(h.a.offStore().Pending()) == 1 })
			if p := h.a.offStore().Pending()[0]; p.At != then || p.Page != 1 {
				t.Fatalf("queued %+v, want page 1 at %d", p, then)
			}
		})
	}
}

// Marking a whole title also drops queued progress of chapters the server already has as marked.
func TestLibraryMarkDropsQueuedCompletion(t *testing.T) {
	h := newReplayHarness(t)
	h.queue(offline.Progress{Page: 3, Read: true, At: time.Now().Unix()})
	h.post(func() { h.a.markLibrary([]int{h.a.detail.m.id}, false) })
	h.until("title marked unread", func() bool { return !h.a.libraryWriting && h.a.inflight.Load() == 0 })
	h.checkOfflineMark(h.chapter, false, 0)
	if p := h.a.offStore().Pending(); len(p) != 0 {
		t.Fatalf("pending after library mark = %+v", p)
	}
	h.post(h.a.syncOffline)
	h.until("replay finished", func() bool { return h.a.inflight.Load() == 0 })
	if _, read := h.server(); read {
		t.Fatal("a completion queued earlier marked the chapter read again")
	}
}

func TestLibraryMarkReadUpdatesCopiesOnlyAfterSuccess(t *testing.T) {
	h := newReplayHarness(t)
	h.queue(offline.Progress{Page: 2, At: 110})
	// The mark's own change event refreshes the open details, and the server never learned of page 2.
	h.hold.Store(true)
	defer close(h.release)
	for _, fail := range []bool{true, false} {
		h.failMark.Store(fail)
		h.post(func() { h.a.markLibrary([]int{h.a.detail.m.id}, true) })
		h.until("library mark finished", func() bool { return !h.a.libraryWriting })
		h.checkOfflineMark(h.chapter, !fail, 2)
		p := h.a.offStore().Pending()
		if fail && (len(p) != 1 || p[0].Chapter != h.chapter || p[0].Page != 2) || !fail && len(p) != 0 {
			t.Fatalf("library mark failure=%v, pending=%+v", fail, p)
		}
	}
}

func TestMarkSameUnreadRepairsOfflineCopyWithoutPending(t *testing.T) {
	h := newReplayHarness(t)
	if err := h.a.offStore().Record(offline.Progress{Chapter: h.chapter, Read: true, Page: 3, At: 110}, false); err != nil {
		t.Fatal(err)
	}
	h.post(func() { h.a.markIDs(h.a.detail, []int{h.chapter}, false) })
	h.until("offline mark finished", func() bool { return !h.a.libraryWriting && h.a.inflight.Load() == 0 })
	h.checkOfflineMark(h.chapter, false, 0)
	if got := h.markRequests.Load(); got != 0 {
		t.Fatalf("remote mark requests = %d, want none", got)
	}
}

// Marking a chapter unread from detail view must also drop queued offline progress when the server snapshot is already unread.
func TestMarkUnreadSameChapterDropsQueuedCompletion(t *testing.T) {
	for name, trigger := range map[string]func(h *replayHarness){
		"markChapters": func(h *replayHarness) {
			d := h.a.detail
			h.a.markChapters(d, []int{d.indexOf(h.chapter)}, false)
		},
		"markIDs": func(h *replayHarness) {
			h.a.markIDs(h.a.detail, []int{h.chapter}, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newReplayHarness(t)
			h.queue(offline.Progress{Page: 3, Read: true, At: time.Now().Unix()})
			h.markRequests.Store(0)
			h.post(func() { trigger(h) })
			h.until("mark cleanup finished", func() bool { return !h.a.libraryWriting && h.a.inflight.Load() == 0 })
			if got := h.markRequests.Load(); got != 0 {
				t.Fatalf("remote MarkChapters requests = %d, want 0 for same-state chapter", got)
			}
			if p := h.a.offStore().Pending(); len(p) != 0 {
				t.Fatalf("superseded progress is still queued after %s: %+v", name, p)
			}
			h.post(h.a.syncOffline)
			h.until("replay finished", func() bool { return h.a.inflight.Load() == 0 })
			if page, read := h.server(); page != 0 || read {
				t.Fatalf("server state = (page=%d, read=%v), want (page=0, read=false)", page, read)
			}
		})
	}
}

// Marking a mixed batch of changed and already-matching chapters must clear queued progress for both.
func TestMarkUnreadMixedBatchDropsSameAndChangedPending(t *testing.T) {
	for name, trigger := range map[string]func(h *replayHarness, changeCh, sameCh int){
		"markChapters": func(h *replayHarness, changeCh, sameCh int) {
			d := h.a.detail
			h.a.markChapters(d, []int{d.indexOf(changeCh), d.indexOf(sameCh)}, false)
		},
		"markIDs": func(h *replayHarness, changeCh, sameCh int) {
			h.a.markIDs(h.a.detail, []int{changeCh, sameCh}, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newReplayHarness(t)
			d := h.a.detail
			sameCh, changeCh := h.chapter, 0
			for _, c := range d.chapters {
				if c.id != sameCh {
					changeCh = c.id
					break
				}
			}
			if changeCh == 0 {
				t.Fatal("expected a second chapter in the fake work")
			}
			h.storeCopy(changeCh)
			h.post(func() { h.a.markChapterIDs([]int{changeCh}, true, func(err error) { t.Error(err) }) })
			h.until("changed chapter marked read", func() bool {
				return !h.a.libraryWriting && h.a.inflight.Load() == 0 && d.chapters[d.indexOf(changeCh)].read
			})
			now := time.Now().Unix()
			h.queueChapter(sameCh, offline.Progress{Page: 3, Read: true, At: now})
			h.queueChapter(changeCh, offline.Progress{Page: 2, Read: true, At: now})

			h.post(func() { trigger(h, changeCh, sameCh) })
			h.until("mixed batch marked unread", func() bool { return !h.a.libraryWriting && h.a.inflight.Load() == 0 })
			if p := h.a.offStore().Pending(); len(p) != 0 {
				t.Fatalf("superseded progress is still queued after %s: %+v", name, p)
			}
			h.post(h.a.syncOffline)
			h.until("replay finished", func() bool { return h.a.inflight.Load() == 0 })
			for _, id := range []int{sameCh, changeCh} {
				if page, read := h.serverChapter(id); page != 0 || read {
					t.Fatalf("chapter %d server state = (page=%d, read=%v), want (page=0, read=false)", id, page, read)
				}
			}
		})
	}
}

// When a remote mark fails on a mixed batch, pending offline progress for changed chapters stays queued while already-matching chapters are still dropped.
func TestMarkUnreadMixedBatchRemoteFailureKeepsChangedPendingDropsSame(t *testing.T) {
	h := newReplayHarness(t)
	d := h.a.detail
	sameCh, changeCh := h.chapter, 0
	for _, c := range d.chapters {
		if c.id != sameCh {
			changeCh = c.id
			break
		}
	}
	if changeCh == 0 {
		t.Fatal("expected a second chapter in the fake work")
	}
	h.storeCopy(changeCh)
	h.post(func() { h.a.markChapterIDs([]int{changeCh}, true, func(err error) { t.Error(err) }) })
	h.until("changed chapter marked read", func() bool {
		return !h.a.libraryWriting && h.a.inflight.Load() == 0 && d.chapters[d.indexOf(changeCh)].read
	})
	now := time.Now().Unix()
	h.queueChapter(sameCh, offline.Progress{Page: 3, Read: true, At: now})
	h.queueChapter(changeCh, offline.Progress{Page: 2, Read: true, At: now})

	h.failMark.Store(true)
	h.post(func() { h.a.markIDs(d, []int{changeCh, sameCh}, false) })
	h.until("failed mark finished", func() bool { return !h.a.libraryWriting && h.a.inflight.Load() == 0 })
	h.checkOfflineMark(sameCh, false, 0)
	h.checkOfflineMark(changeCh, true, 0)

	p := h.a.offStore().Pending()
	if len(p) != 1 || p[0].Chapter != changeCh {
		t.Fatalf("pending after remote mark failure = %+v, want only changed chapter %d", p, changeCh)
	}
}

// Marking already-matching chapters when the offline store is disabled must complete safely without remote requests.
func TestMarkSameChapterWithoutOfflineStore(t *testing.T) {
	h := newReplayHarness(t)
	d := h.a.detail
	h.post(func() {
		h.a.off = nil
		h.markRequests.Store(0)
		h.a.markChapters(d, []int{d.indexOf(h.chapter)}, false)
		h.a.markIDs(d, []int{h.chapter}, false)
	})
	h.until("mark completed", func() bool { return !h.a.libraryWriting && h.a.inflight.Load() == 0 })
	if got := h.markRequests.Load(); got != 0 {
		t.Fatalf("remote MarkChapters requests = %d, want 0", got)
	}
}

// Canceling the session while waiting for the progress lock must clear libraryWriting and leave queued progress untouched.
func TestMarkUnreadCanceledTurnDoesNotLeakLibraryWriting(t *testing.T) {
	h := newReplayHarness(t)
	d := h.a.detail
	h.post(func() { h.a.markChapterIDs([]int{h.chapter}, true, func(err error) { t.Error(err) }) })
	h.until("chapter marked read", func() bool {
		return !h.a.libraryWriting && h.a.inflight.Load() == 0 && d.chapters[d.indexOf(h.chapter)].read
	})
	h.queue(offline.Progress{Page: 3, Read: true, At: time.Now().Unix()})

	turn := h.a.progressLock()
	if err := turn.take(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { turn.release() })

	h.post(func() { h.a.markIDs(d, []int{h.chapter}, false) })
	h.until("libraryWriting acquired", func() bool { return h.a.libraryWriting })
	h.a.stopSession()
	h.until("canceled mark finished", func() bool { return !h.a.libraryWriting && h.a.inflight.Load() == 0 })

	if p := h.a.offStore().Pending(); len(p) != 1 || p[0].Chapter != h.chapter {
		t.Fatalf("pending after canceled turn = %+v, want chapter %d retained", p, h.chapter)
	}
}

// Dropping queued progress for a same-state chapter must serialize with a concurrent offline replay under progressLock.
func TestMarkUnreadSameChapterSerializesWithSyncOffline(t *testing.T) {
	h := newReplayHarness(t)
	h.queue(offline.Progress{Page: 3, Read: true, At: time.Now().Unix()})
	h.hold.Store(true)
	h.post(h.a.syncOffline)
	h.until("replay waiting for details", func() bool { return len(h.held) > 0 })
	h.hold.Store(false)

	d := h.a.detail
	h.post(func() { h.a.markChapters(d, []int{d.indexOf(h.chapter)}, false) })
	h.until("same-state pending dropped", func() bool { return len(h.a.offStore().Pending()) == 0 })
	close(h.release)
	h.until("replay finished", func() bool { return h.a.inflight.Load() == 0 })
	if page, read := h.server(); page != 0 || read {
		t.Fatalf("server state after concurrent replay = (page=%d, read=%v), want (page=0, read=false)", page, read)
	}
}

// blockingSaveConn embeds *shiki.Session and pauses the next SaveProgress call on a barrier while forwarding all calls and optional interfaces to the real in-process Shiki connection.
type blockingSaveConn struct {
	*shiki.Session
	block   atomic.Bool
	entered chan struct{}
	release chan struct{}
}

func (c *blockingSaveConn) SaveProgress(ctx context.Context, p backend.Progress) (backend.Unread, error) {
	if c.block.CompareAndSwap(true, false) {
		select {
		case c.entered <- struct{}{}:
		default:
		}
		select {
		case <-c.release:
		case <-ctx.Done():
			return backend.Unread{}, ctx.Err()
		}
	}
	return c.Session.SaveProgress(ctx, p)
}

func pickLinesForIDs(v *chapterView, ids ...int) []*chapterLine {
	want := make(map[int]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var picked []*chapterLine
	for _, l := range v.chapterLines() {
		for _, loc := range l.versions {
			if want[loc.ch().id] {
				picked = append(picked, l)
				break
			}
		}
	}
	return picked
}

func secondChapterID(t *testing.T, d *detail, exclude int) int {
	t.Helper()
	for _, c := range d.chapters {
		if c.id != exclude {
			return c.id
		}
	}
	t.Fatal("expected a second chapter in the fake work")
	return 0
}

// Mixed multi-select via chapterView -> scopeOf -> markUnread -> markIDs must include chapters whose server snapshot is unread but that have queued offline completion.
func TestMarkUnreadMixedSelectionViaScopeOf(t *testing.T) {
	h := newReplayHarness(t)
	d := h.a.detail
	sameCh := h.chapter
	changeCh := secondChapterID(t, d, sameCh)

	h.storeCopy(changeCh)
	h.post(func() { h.a.markChapterIDs([]int{changeCh}, true, func(err error) { t.Error(err) }) })
	h.until("changed chapter marked read", func() bool {
		return !h.a.libraryWriting && h.a.inflight.Load() == 0 && d.chapters[d.indexOf(changeCh)].read
	})

	h.queueChapter(sameCh, offline.Progress{Page: 3, Read: true, At: time.Now().Unix()})

	done := false
	h.post(func() {
		v := h.a.chapterView(d)
		picked := pickLinesForIDs(v, changeCh, sameCh)
		if len(picked) != 2 {
			t.Errorf("picked %d lines, want 2", len(picked))
			return
		}
		s := h.a.scopeOf(v, picked)
		h.a.markUnread(d, s, func() { done = true })
	})
	h.until("mixed selection markUnread finished", func() bool {
		return done && !h.a.libraryWriting && h.a.inflight.Load() == 0
	})
	if p := h.a.offStore().Pending(); len(p) != 0 {
		t.Fatalf("superseded progress is still queued after scopeOf->markUnread: %+v", p)
	}
	h.post(h.a.syncOffline)
	h.until("replay finished", func() bool { return h.a.inflight.Load() == 0 })
	h.settle()
	for _, id := range []int{changeCh, sameCh} {
		if page, read := h.serverChapter(id); page != 0 || read {
			t.Fatalf("chapter %d server state = (page=%d, read=%v), want (page=0, read=false)", id, page, read)
		}
		c := d.chapters[d.indexOf(id)]
		if c.lastPage != 0 || c.read {
			t.Fatalf("chapter %d cached state = (lastPage=%d, read=%v), want (lastPage=0, read=false)", id, c.lastPage, c.read)
		}
	}
}

// Mixed multi-select mark-read via chapterView -> scopeOf -> markIDs must drop queued offline progress on already-read chapters without breaking single-row context menus.
func TestMarkReadMixedSelectionViaScopeOf(t *testing.T) {
	h := newReplayHarness(t)
	d := h.a.detail
	sameCh := h.chapter
	changeCh := secondChapterID(t, d, sameCh)

	h.storeCopy(changeCh)
	h.post(func() { h.a.markChapterIDs([]int{sameCh}, true, func(err error) { t.Error(err) }) })
	h.until("same chapter marked read", func() bool {
		return !h.a.libraryWriting && h.a.inflight.Load() == 0 && d.chapters[d.indexOf(sameCh)].read
	})

	h.queueChapter(sameCh, offline.Progress{Page: 2, Read: false, At: time.Now().Unix()})

	h.post(func() {
		v := h.a.chapterView(d)
		// Single-row context menu on an already-read chapter with pending progress must still offer Mark Unread.
		single := pickLinesForIDs(v, sameCh)
		if len(single) != 1 {
			t.Errorf("single line count = %d, want 1", len(single))
			return
		}
		items := h.a.lineMenuItems(d, single[0].key, h.a.messages())
		if len(items) == 0 || items[0].label != h.a.messages().DetailMarkUnread() {
			t.Errorf("context menu first item = %q, want %q", items[0].label, h.a.messages().DetailMarkUnread())
		}
		picked := pickLinesForIDs(v, changeCh, sameCh)
		if len(picked) != 2 {
			t.Errorf("picked %d lines, want 2", len(picked))
			return
		}
		s := h.a.scopeOf(v, picked)
		h.a.markIDs(d, s.read, true)
	})
	h.until("mixed selection markRead finished", func() bool {
		return !h.a.libraryWriting && h.a.inflight.Load() == 0 && d.chapters[d.indexOf(changeCh)].read
	})
	if p := h.a.offStore().Pending(); len(p) != 0 {
		t.Fatalf("superseded progress is still queued after scopeOf->markRead: %+v", p)
	}
	h.post(h.a.syncOffline)
	h.until("replay finished", func() bool { return h.a.inflight.Load() == 0 })
	h.settle()
	for _, id := range []int{changeCh, sameCh} {
		if _, read := h.serverChapter(id); !read {
			t.Fatalf("chapter %d server read = false, want true", id)
		}
		if c := d.chapters[d.indexOf(id)]; !c.read {
			t.Fatalf("chapter %d cached read = false, want true", id)
		}
	}
}

// When syncOffline already holds progressLock and is blocked inside SaveProgress, a later explicit mark unread must win on server, local cache, and pending queue.
func TestMarkUnreadWinsOverBlockedSyncOfflineReplay(t *testing.T) {
	for name, trigger := range map[string]func(h *replayHarness){
		"markChapters": func(h *replayHarness) {
			d := h.a.detail
			h.a.markChapters(d, []int{d.indexOf(h.chapter)}, false)
		},
		"markIDs": func(h *replayHarness) {
			h.a.markIDs(h.a.detail, []int{h.chapter}, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newReplayHarness(t)
			bc := &blockingSaveConn{
				Session: h.a.conn.(*shiki.Session),
				entered: make(chan struct{}, 1),
				release: make(chan struct{}),
			}
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(bc.release) }) }
			t.Cleanup(release)

			h.post(func() { h.a.conn = bc })
			h.settle()
			h.queue(offline.Progress{Page: 3, Read: true, At: time.Now().Unix()})

			bc.block.Store(true)
			h.post(h.a.syncOffline)
			h.until("syncOffline entered SaveProgress", func() bool { return len(bc.entered) > 0 })

			// UI snapshot is still page 0 / unread while syncOffline holds progressLock in SaveProgress.
			d := h.a.detail
			if c := d.chapters[d.indexOf(h.chapter)]; c.read || c.lastPage != 0 {
				t.Fatalf("unexpected UI snapshot before mark: (page=%d, read=%v)", c.lastPage, c.read)
			}

			h.post(func() { trigger(h) })
			h.until("explicit mark queued waiting for progressLock", func() bool {
				return h.a.inflight.Load() >= 2
			})

			release()
			h.until("replay and explicit mark finished", func() bool {
				return !h.a.libraryWriting && h.a.inflight.Load() == 0
			})
			h.settle()

			if p := h.a.offStore().Pending(); len(p) != 0 {
				t.Fatalf("pending after reverse race = %+v, want empty", p)
			}
			if page, read := h.server(); page != 0 || read {
				t.Fatalf("server state after reverse race = (page=%d, read=%v), want (page=0, read=false)", page, read)
			}
			if c := d.chapters[d.indexOf(h.chapter)]; c.lastPage != 0 || c.read {
				t.Fatalf("cached state after reverse race = (lastPage=%d, read=%v), want (lastPage=0, read=false)", c.lastPage, c.read)
			}
		})
	}
}

// When syncOffline holds progressLock inside a partial-page SaveProgress, a later explicit mark read must win on server, local cache, and pending queue.
func TestMarkReadWinsOverBlockedSyncOfflineReplay(t *testing.T) {
	h := newReplayHarness(t)
	bc := &blockingSaveConn{
		Session: h.a.conn.(*shiki.Session),
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(bc.release) }) }
	t.Cleanup(release)

	h.post(func() { h.a.conn = bc })
	h.settle()
	h.queue(offline.Progress{Page: 2, Read: false, At: time.Now().Unix()})

	bc.block.Store(true)
	h.post(h.a.syncOffline)
	h.until("syncOffline entered SaveProgress", func() bool { return len(bc.entered) > 0 })

	d := h.a.detail
	h.post(func() { h.a.markIDs(d, []int{h.chapter}, true) })
	h.until("explicit mark read queued waiting for progressLock", func() bool {
		return h.a.libraryWriting && h.a.inflight.Load() >= 2
	})

	release()
	h.until("replay and explicit mark read finished", func() bool {
		return !h.a.libraryWriting && h.a.inflight.Load() == 0
	})
	h.settle()

	if p := h.a.offStore().Pending(); len(p) != 0 {
		t.Fatalf("pending after mark read reverse race = %+v, want empty", p)
	}
	if _, read := h.server(); !read {
		t.Fatal("server state after mark read reverse race is unread, want read")
	}
	if c := d.chapters[d.indexOf(h.chapter)]; !c.read {
		t.Fatal("cached state after mark read reverse race is unread, want read")
	}
}

// Ordinary same-state marks with no pending progress and no replay contention must not send redundant remote MarkChapters requests.
func TestMarkSameStateWithoutPendingSendsNoRemoteRequest(t *testing.T) {
	for _, read := range []bool{false, true} {
		name := "unread"
		if read {
			name = "read"
		}
		t.Run(name, func(t *testing.T) {
			h := newReplayHarness(t)
			d := h.a.detail
			if read {
				h.post(func() { h.a.markChapterIDs([]int{h.chapter}, true, func(err error) { t.Error(err) }) })
				h.until("chapter marked read", func() bool {
					return !h.a.libraryWriting && h.a.inflight.Load() == 0 && d.chapters[d.indexOf(h.chapter)].read
				})
			}
			h.markRequests.Store(0)
			h.checkOfflineMark(h.chapter, read, 0)
			h.post(func() {
				h.a.markChapters(d, []int{d.indexOf(h.chapter)}, read)
				h.a.markIDs(d, []int{h.chapter}, read)
			})
			h.until("ordinary same-state mark idle", func() bool {
				return !h.a.libraryWriting && h.a.inflight.Load() == 0
			})
			if got := h.markRequests.Load(); got != 0 {
				t.Fatalf("remote MarkChapters requests = %d, want 0 for ordinary same-state %s mark", got, name)
			}
		})
	}
}

// Remote mark failures preserve retry semantics for failed writes, and canceled lock waits never leak libraryWriting in either read or unread direction.
func TestMarkBoundaryFailureAndCancelReadAndUnread(t *testing.T) {
	t.Run("remote failure mark read keeps pending for both changed and same", func(t *testing.T) {
		h := newReplayHarness(t)
		d := h.a.detail
		sameCh := h.chapter
		changeCh := secondChapterID(t, d, sameCh)

		h.storeCopy(changeCh)
		h.post(func() { h.a.markChapterIDs([]int{sameCh}, true, func(err error) { t.Error(err) }) })
		h.until("same chapter marked read", func() bool {
			return !h.a.libraryWriting && h.a.inflight.Load() == 0 && d.chapters[d.indexOf(sameCh)].read
		})
		now := time.Now().Unix()
		h.queueChapter(sameCh, offline.Progress{Page: 2, Read: false, At: now})
		h.queueChapter(changeCh, offline.Progress{Page: 1, Read: false, At: now})

		h.failMark.Store(true)
		h.post(func() { h.a.markIDs(d, []int{changeCh, sameCh}, true) })
		h.until("failed mark read finished", func() bool { return !h.a.libraryWriting && h.a.inflight.Load() == 0 })

		p := h.a.offStore().Pending()
		got := map[int]bool{}
		for _, item := range p {
			got[item.Chapter] = true
		}
		if len(p) != 2 || !got[changeCh] || !got[sameCh] {
			t.Fatalf("pending after remote mark-read failure = %+v, want both %d and %d retained", p, changeCh, sameCh)
		}
	})

	t.Run("cancel during lock wait for pure same-state unread does not leak libraryWriting", func(t *testing.T) {
		h := newReplayHarness(t)
		d := h.a.detail
		h.queue(offline.Progress{Page: 3, Read: true, At: time.Now().Unix()})

		turn := h.a.progressLock()
		if err := turn.take(context.Background()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { turn.release() })

		h.post(func() { h.a.markIDs(d, []int{h.chapter}, false) })
		h.until("mark queued waiting on lock", func() bool { return h.a.inflight.Load() > 0 })
		h.a.stopSession()
		h.until("canceled mark finished", func() bool { return !h.a.libraryWriting && h.a.inflight.Load() == 0 })

		if p := h.a.offStore().Pending(); len(p) != 1 || p[0].Chapter != h.chapter {
			t.Fatalf("pending after canceled turn = %+v, want chapter %d retained", p, h.chapter)
		}
	})

	t.Run("cancel during lock wait for mark read does not leak libraryWriting", func(t *testing.T) {
		h := newReplayHarness(t)
		d := h.a.detail
		h.queue(offline.Progress{Page: 1, Read: false, At: time.Now().Unix()})

		turn := h.a.progressLock()
		if err := turn.take(context.Background()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { turn.release() })

		h.post(func() { h.a.markIDs(d, []int{h.chapter}, true) })
		h.until("libraryWriting acquired for mark read", func() bool { return h.a.libraryWriting })
		h.a.stopSession()
		h.until("canceled mark read finished", func() bool { return !h.a.libraryWriting && h.a.inflight.Load() == 0 })

		if p := h.a.offStore().Pending(); len(p) != 1 || p[0].Chapter != h.chapter {
			t.Fatalf("pending after canceled mark read = %+v, want chapter %d retained", p, h.chapter)
		}
	})
}

// Marking read after keepProgress marked a chapter locally read (while the server is still unread) must write the chapter to the server before clearing the pending queue.
func TestMarkReadAfterKeepProgressWritesServerAndClearsQueue(t *testing.T) {
	h := newReplayHarness(t)
	d := h.a.detail
	sameCh := h.chapter
	otherCh := secondChapterID(t, d, sameCh)

	h.post(func() {
		h.a.keepProgress(h.a.offStore(), progress.Write{
			Manga:   d.m.id,
			Chapter: sameCh,
			Page:    3,
			Read:    true,
			At:      time.Now().Unix(),
		})
	})
	h.until("keepProgress applied locally and queued", func() bool {
		return d.chapters[d.indexOf(sameCh)].read && len(h.a.offStore().Pending()) == 1
	})
	if _, read := h.serverChapter(sameCh); read {
		t.Fatal("precondition failed: chapter should still be unread on the server")
	}

	h.post(func() {
		v := h.a.chapterView(d)
		picked := pickLinesForIDs(v, sameCh, otherCh)
		if len(picked) != 2 {
			t.Errorf("picked %d lines, want 2", len(picked))
			return
		}
		s := h.a.scopeOf(v, picked)
		h.a.markIDs(d, s.read, true)
	})
	h.until("mark read finished", func() bool {
		return !h.a.libraryWriting && h.a.inflight.Load() == 0 && d.chapters[d.indexOf(otherCh)].read
	})

	if p := h.a.offStore().Pending(); len(p) != 0 {
		t.Fatalf("pending after mark read = %+v, want empty", p)
	}
	h.post(h.a.syncOffline)
	h.until("replay finished", func() bool { return h.a.inflight.Load() == 0 })
	for _, id := range []int{sameCh, otherCh} {
		if _, read := h.serverChapter(id); !read {
			t.Fatalf("chapter %d server read = false after mark read + replay, want true", id)
		}
	}
}

// When MarkChapters fails during mark read after keepProgress, the chapter's queued completion must stay in Pending() so a later replay still marks it read on the server.
func TestMarkReadAfterKeepProgressFailureKeepsQueue(t *testing.T) {
	h := newReplayHarness(t)
	d := h.a.detail
	sameCh := h.chapter
	otherCh := secondChapterID(t, d, sameCh)

	h.post(func() {
		h.a.keepProgress(h.a.offStore(), progress.Write{
			Manga:   d.m.id,
			Chapter: sameCh,
			Page:    3,
			Read:    true,
			At:      time.Now().Unix(),
		})
	})
	h.until("keepProgress applied locally and queued", func() bool {
		return d.chapters[d.indexOf(sameCh)].read && len(h.a.offStore().Pending()) == 1
	})

	h.failMark.Store(true)
	h.post(func() {
		v := h.a.chapterView(d)
		picked := pickLinesForIDs(v, sameCh, otherCh)
		if len(picked) != 2 {
			t.Errorf("picked %d lines, want 2", len(picked))
			return
		}
		s := h.a.scopeOf(v, picked)
		h.a.markIDs(d, s.read, true)
	})
	h.until("failed mark read finished", func() bool { return !h.a.libraryWriting && h.a.inflight.Load() == 0 })

	p := h.a.offStore().Pending()
	if len(p) != 1 || p[0].Chapter != sameCh || !p[0].Read {
		t.Fatalf("pending after failed mark read = %+v, want queued read completion for chapter %d", p, sameCh)
	}
	if _, read := h.serverChapter(sameCh); read {
		t.Fatal("chapter should remain unread on server while MarkChapters failed")
	}

	h.failMark.Store(false)
	h.post(h.a.syncOffline)
	h.until("queued progress replayed", func() bool {
		return len(h.a.offStore().Pending()) == 0 && h.a.inflight.Load() == 0
	})
	if _, read := h.serverChapter(sameCh); !read {
		t.Fatal("chapter is still unread on server after replaying preserved queue")
	}
}
