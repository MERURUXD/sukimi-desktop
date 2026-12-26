package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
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

// Marking a chapter unread must not be undone later by a completion queued before it.
func TestMarkUnreadDropsQueuedCompletion(t *testing.T) {
	h := newReplayHarness(t)
	h.queue(offline.Progress{Page: 3, Read: true, At: time.Now().Unix()})
	h.save(progress.Write{Page: 3})
	h.save(progress.Write{Page: 3, Read: true})
	h.queue(offline.Progress{Page: 3, Read: true, At: time.Now().Unix()})
	h.a.markChapterIDs([]int{h.chapter}, false, func(err error) { t.Error(err) })
	h.until("marked unread", func() bool { return !h.a.libraryWriting })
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
	h.post(h.a.syncOffline)
	h.until("replay finished", func() bool { return h.a.inflight.Load() == 0 })
	if _, read := h.server(); read {
		t.Fatal("a completion queued earlier marked the chapter read again")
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
