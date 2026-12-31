package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func init() { changeDelay = 30 * time.Millisecond }

// A read change from another device updates open details and library unread counts. While reading, defer the refresh until the reader closes.
func TestShikiFollowsChangesFromOtherDevice(t *testing.T) {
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
	act(func() { h.a.cfg.Reading = "ltr" })()
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("live updates connected", func() bool { return h.a.live })
	h.tt.SetLocale("zh-Hans")
	h.click("星海")
	h.until("manga details", func() bool {
		return h.a.detail != nil && !h.a.detail.loading && h.tt.HasText(zh.DetailChapterRowUnread("第 1 话"))
	})

	read := func(ch int) { t.Helper(); markRead(t, admin, ch, true) }
	read(chapters[0])
	h.until("detail view updates", func() bool { return h.tt.HasText(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead())) })
	// The detail can update the shared count before the library request has
	// even reached the server. Finish that first change before editing again.
	h.until("first library and detail refresh complete", func() bool {
		return !h.a.busy && !h.a.detail.refreshing && !h.a.changes.armed &&
			h.a.libraryListed == h.a.libraryQuery && h.a.detail.m.unread == 2
	})
	query := h.a.libraryQuery

	h.settle()
	h.read(zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话"))
	h.until("page loaded", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 3") })
	read(chapters[2])
	h.until("another change to arrive and be queued", func() bool { return len(h.a.changes.Manga) > 0 && !h.a.changes.armed })
	i := h.a.detail.indexOf(chapters[2])
	if h.a.libraryQuery != query || i < 0 || h.a.detail.chapters[i].read || h.a.detail.m.unread != 2 {
		t.Fatal("data should not reload while the reader is open")
	}
	act(h.a.leaveReader)()
	h.until("reload after leaving the reader", func() bool {
		i := h.a.detail.indexOf(chapters[2])
		return h.a.libraryListed > query && i >= 0 && h.a.detail.chapters[i].read && h.a.detail.m.unread == 1
	})

	// Switching tabs retains details in Library without reloading them on return. A change still requires a refresh.
	d := h.a.detail
	act(func() { h.a.goTo(sectionHistory) })()
	markRead(t, admin, chapters[0], false)
	h.until("retained detail view in the other section to update", func() bool { return !d.refreshing && !d.chapters[0].read })
}

func markRead(t *testing.T, c *client.Client, ch int, read bool) {
	t.Helper()
	if _, err := c.PatchChapters(context.Background(), api.PatchChapters{ChapterIDs: []int64{int64(ch)}, Read: &read}); err != nil {
		t.Fatal(err)
	}
}

// If details are in flight when a change arrives, discard the pre-change result and fetch again.
func TestShikiChangeDuringDetailLoad(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	// With hold enabled, read details from the server as usual but do not return them until release.
	var hold atomic.Bool
	held, release := make(chan struct{}, 1), make(chan struct{})
	manga := regexp.MustCompile(`^/api/v1/manga/\d+$`)
	next := s.Shiki.Handler()
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hold.Load() || r.Method != http.MethodGet || !manga.MatchString(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		held <- struct{}{}
		<-release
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
	h.until("live updates connected", func() bool { return h.a.live })
	h.click("星海")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading && !h.a.detail.refreshing })
	d := h.a.detail

	hold.Store(true)
	h.a.refreshDetail(d)
	<-held
	markRead(t, admin, chapters[0], true)
	h.until("change received", func() bool { return d.again })
	hold.Store(false)
	close(release)
	h.until("retry to fetch the changed data", func() bool { return !d.refreshing && d.chapters[0].read })
}

// If tracker sites or work tracking records are in flight when a change arrives, discard the in-flight results and refetch.
func TestChangeDuringTrackingLoad(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	id := h.a.detail.m.id

	h.a.tracking = nil // No result has arrived yet.
	tr := h.a.trackingData()
	h.a.loadTrackers()
	h.a.loadMangaTracks(id)
	m := h.a.mangaTracking(id)
	trackers, records := tr.version, m.version
	h.a.changes.Change = backend.Change{Trackers: true, Manga: []int{id}}
	h.a.applyChanges()
	if tr.version == trackers || m.version == records {
		t.Fatal("a change during tracking load should trigger another fetch")
	}
}

// If another device installs or removes a plugin or changes source settings, refresh sources and extensions once Browse has been built, even from another tab.
func TestSourcesChangeReloadsBrowseLists(t *testing.T) {
	h := browseHarness(t)
	h.until("extension list", func() bool { return h.a.browse.extState.loaded && !h.a.browse.extState.loading })
	h.click(zh.NavLibrary())
	h.settle()
	b := h.a.browse
	act(func() {
		h.a.changes.Change = backend.Change{Sources: true}
		h.a.applyChanges()
	})()
	if !b.srcState.loading || !b.extState.loading {
		t.Fatalf("sources %+v and extensions %+v were not refreshed", b.srcState, b.extState)
	}
	h.until("refetch completed", func() bool { return b.srcState.loaded && !b.srcState.loading && !b.extState.loading })
}
