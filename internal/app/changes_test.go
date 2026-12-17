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

// 别的设备标了已读：开着的详情和书库的未读数跟着变；读着的时候先压着，退出阅读器再重读。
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
	h.until("library unread count to update", func() bool { return h.a.detail.m.unread == 2 })

	h.settle()
	h.read(zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话"))
	h.until("page loaded", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 3") })
	read(chapters[2])
	h.until("another change to arrive and be queued", func() bool { return len(h.a.changes.Manga) > 0 && !h.a.changes.armed })
	if h.tt.HasText(zh.DetailChapterRowProgress("第 3 话", zh.DetailRead())) || h.a.detail.m.unread != 2 {
		t.Fatal("data should not reload while the reader is open")
	}
	act(h.a.leaveReader)()
	h.until("reload after leaving the reader", func() bool { return h.a.detail.m.unread == 1 })

	// 切到别栏时详情留在书库栏，回来不重取：变了也要重取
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

// 变更到时详情正在取：途中那份是变之前的，到了不用，再取一次。
func TestShikiChangeDuringDetailLoad(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	// hold 打开时，作品详情照常从服务端读出，扣着不回，直到 release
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

// 变更到时追踪网站列表、作品的追踪记录正在取：途中那份作废，重取。
func TestChangeDuringTrackingLoad(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	id := h.a.detail.m.id

	h.a.tracking = nil // 还没取到过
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

// 别的设备装卸插件、改了图源设置：浏览页建过就重取图源与扩展列表，切到别栏也一样。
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
