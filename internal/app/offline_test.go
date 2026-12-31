package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// offlineHarness connects and opens details for work 2. setup runs before connecting.
func offlineHarness(t *testing.T, setup ...func(*harness)) (*harness, int) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 4
	h.a.cfg.Reading = "ltr"
	for _, f := range setup {
		f(h)
	}
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	h.tt.SetLocale("zh-Hans")
	h.click("虚构作品 2")
	h.until("manga details", func() bool {
		return h.a.detail != nil && !h.a.detail.loading && h.tt.HasText(zh.DetailChapterRowUnread("第 3 话"))
	})
	h.settle()
	return h, apitest.ChapterID(2, 3)
}

func (h *harness) rowMenu(row, action string) {
	h.t.Helper()
	if err := h.tt.RightClick(row); err != nil {
		h.t.Fatal(err)
	}
	h.tt.Frame()
	h.click(action)
}

func (h *harness) saveToThisComputer(row string, chapter int) {
	h.t.Helper()
	h.rowMenu(row, zh.DetailSaveLocally())
	h.until("save to this device", func() bool { return h.a.offlineHas(chapter) && !h.a.offlineQueued(chapter) })
}

func TestSavedChapterIsReadFromThisComputer(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	if _, ok := h.tt.Find(zh.DetailDownloaded()); !ok {
		t.Errorf("chapter row has no download indicator: %q", h.tt.Texts())
	}

	lists, images := h.fake.Requests("ChapterPages"), h.fake.ImageRequests()
	h.click(zh.DetailChapterRowUnread("第 3 话"))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 4") })
	r := h.a.reader
	h.until("image loaded", func() bool { return r.pages[0].image != nil && r.pages[3].image != nil })
	if got := h.fake.Requests("ChapterPages"); got != lists {
		t.Errorf("the server was asked for the page list despite a complete local chapter: %d → %d", lists, got)
	}
	if got := h.fake.ImageRequests(); got != images {
		t.Errorf("the server was asked for images despite a complete local chapter: %d → %d", images, got)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	h.rowMenu(zh.DetailChapterRowUnread("第 3 话"), zh.DetailDeleteLocalCopy())
	h.until("local copy removal", func() bool { return !h.a.offlineHas(id) })
	if n := len(h.a.offStore().Mangas()); n != 0 {
		t.Errorf("all copies were deleted, but %d titles remained in the list", n)
	}
}

func TestSaveFailureLeavesNoCopy(t *testing.T) {
	h, id := offlineHarness(t)
	h.fake.SetFailOperation("ChapterPages", true)
	h.rowMenu(zh.DetailChapterRowUnread("第 3 话"), zh.DetailSaveLocally())
	h.until("error notice", func() bool {
		return !h.a.offlineQueued(id) && h.shownText(zh.OfflineSaveFailed("虚构作品 2", "第 3 话", "")) != ""
	})
	if h.a.offlineHas(id) {
		t.Fatal("an incomplete save should not count as a local copy")
	}
}

func TestOfflineMessagesUseCurrentLanguage(t *testing.T) {
	a := &app{shell: shell{locale: func() string { return "en" }}}
	m := a.messages()
	err := offlinePageError{page: 2, cause: errors.New("read failed")}
	detail := offlineErrorText(m, err)
	if detail != "Page 2: read failed" {
		t.Fatalf("page error was not in the current language: %q", detail)
	}
	got := m.OfflineSaveFailed("Demo", "Chapter 1", detail)
	want := `Couldn’t download “Demo” · Chapter 1 to this device. Page 2: read failed`
	if got != want {
		t.Fatalf("save error was not in the current language: %q", got)
	}
}

func TestOfflineDateFormatFollowsLocale(t *testing.T) {
	now := time.Date(2026, time.November, 18, 12, 0, 0, 0, time.Local)
	recent := time.Date(2026, time.March, 4, 12, 0, 0, 0, time.Local).Unix()
	older := time.Date(2025, time.March, 4, 12, 0, 0, 0, time.Local).Unix()
	for _, tc := range []struct {
		name   string
		locale string
		sec    int64
		want   string
	}{
		{"中文今年", "zh-Hans", recent, "03-04"},
		{"中文往年", "zh-Hans", older, "2025-03-04"},
		{"英文今年", "en", recent, "Mar 4"},
		{"英文往年", "en", older, "Mar 4, 2025"},
	} {
		if got := chapterDate(locales.In(tc.locale), tc.sec, now); got != tc.want {
			t.Errorf("%s: date is %q; want %q", tc.name, got, tc.want)
		}
	}
}

func TestOfflineShelfUsesEnglishMessages(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.tt.SetLocale("en")
	h.a.shell.locale = func() string { return "en" }
	h.down.Store(true)
	h.a.connect()
	h.until("offline shelf", func() bool {
		return h.a.screen == screenOffline && h.tt.HasText("Offline shelf")
	})
	h.tt.Frame()
	for _, want := range []string{
		"Could not connect to",
		"1 title",
		"1 chapter",
		"Reconnect",
		"Use a different server",
		"1 chapter on this device",
		"虚构作品 2, 1 chapter on this device",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("English offline shelf is missing %q: %q", want, h.tt.Texts())
		}
	}

	h.click("虚构作品 2")
	h.until("local chapters", func() bool {
		return h.tt.HasText("Downloaded chapters") && h.tt.HasText("虚构作品 2 cover")
	})
	for _, want := range []string{
		"Back to offline shelf",
		"虚构作品 2 cover",
		"Manga · Offline reading",
		"1 chapter downloaded · 3 chapters total",
		"第 3 话 · Unread",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("English local copy view is missing %q: %q", want, h.tt.Texts())
		}
	}
}

func TestOfflineShelfReadsAndSendsProgressBackOnReconnect(t *testing.T) {
	heavyTest(t)
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)

	h.down.Store(true)
	act(func() { h.a.connect() })()
	h.until("offline shelf", func() bool { return h.a.screen == screenOffline && h.tt.HasText(zh.OfflineShelfTitle()) })
	if !h.tt.HasText("虚构作品 2") || !h.tt.HasText(zh.OfflineSavedChapterCount(1)) || h.tt.HasText("虚构作品 1") {
		t.Fatalf("offline shelf should only show the saved title: %q", h.tt.Texts())
	}
	h.click("虚构作品 2")
	h.until("local chapters", func() bool { return h.tt.HasText(zh.CommonSectionGroup(zh.OfflineLocalChapters())) })
	if h.tt.HasText("第 1 话") {
		t.Errorf("unsaved chapters should not be listed: %q", h.tt.Texts())
	}
	h.click(zh.OfflineChapterUnread("第 3 话"))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 4") })
	r := h.a.reader
	h.until("image loaded", func() bool { return r.pages[0].image != nil })
	for range 3 {
		h.tt.Key(0, ui.KeyRight)
	}
	h.until("completed reading recorded locally", func() bool {
		p := h.a.offStore().Pending()
		return len(p) == 1 && p[0].Chapter == id && p[0].Read
	})
	h.tt.Key(0, ui.KeyEscape)
	h.until("the title in the offline shelf again", func() bool {
		return h.a.screen == screenOffline && h.tt.HasText(zh.OfflineChapterStatus("第 3 话", zh.OfflineRead()))
	})
	if w := h.fake.Writes(); len(w) != 0 {
		t.Fatalf("offline session should not have made writes: %+v", w)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.until("shelf", func() bool { return h.tt.HasText(zh.OfflineReconnect()) })
	h.click(zh.OfflineReconnect())
	if h.tt.Frame(); !h.a.busy || !h.tt.HasText(zh.OfflineSavedChapterCount(1)) {
		t.Fatalf("offline shelf should not be empty while reconnecting: %q", h.tt.Texts())
	}
	h.until("reconnect failure", func() bool { return !h.a.busy })
	if h.a.screen != screenOffline || h.a.conn != nil || !h.tt.HasText("虚构作品 2") || !h.tt.HasText(zh.OfflineSavedChapterCount(1)) {
		t.Fatalf("offline shelf should remain open after reconnect fails: %q", h.tt.Texts())
	}

	h.down.Store(false)
	h.click(zh.OfflineReconnect())
	h.until("report back after reconnect", func() bool {
		return h.a.screen == screenMain && h.fake.ChapterState(id).Read && len(h.a.offStore().Pending()) == 0
	})
}

func TestUnreachableServerWithNothingSavedStaysOnConnect(t *testing.T) {
	h := newHarness(t, "NONE", nil, "self")
	h.down.Store(true)
	h.a.start()
	h.until("connection failure", func() bool { return !h.a.busy && h.tt.HasText(zh.AuthConnectFailed("")) })
	if h.a.screen != screenConnect {
		t.Fatalf("offline shelf should not open when nothing is saved locally")
	}
}

func TestSignedOutDoesNotOpenOfflineShelf(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.a.signOut()
	h.down.Store(true)
	h.a.connect()
	h.until("connection failure", func() bool { return !h.a.busy && h.tt.HasText(zh.AuthConnectFailed("")) })
	if h.a.screen == screenOffline {
		t.Fatal("after signing out, an unreachable server should not expose saved copies")
	}
}

func TestDownloadTrimUpdatesLibraryBeforePageListReturns(t *testing.T) {
	const addr = "https://downloads.invalid"
	root, owner := t.TempDir(), testSyncOwner()
	st, err := offline.Open(root, owner, addr)
	if err != nil {
		t.Fatal(err)
	}
	// Seed the manifest at the configured quota without allocating a GiB.
	old := offline.Manga{ID: 1, Chapters: []offline.Chapter{{ID: 11, Pages: 1, Read: true, Bytes: 1 << 30}}}
	if err := st.PutManga(old, 1); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(offline.Dir(root, owner), "m1", "c11"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err = offline.Open(root, owner, addr)
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	conn := &storeChapterTestConn{
		benchConn: benchConn{Conn: &fakeDownloadPolicyConn{}},
		pagesFn: func(context.Context, int) ([]string, error) {
			close(started)
			<-release
			return []string{"page"}, nil
		},
		fetchFn: func(context.Context, string) ([]byte, error) { return []byte("new"), nil },
	}
	e := newPolicyTestEnv(t, conn)
	a := e.a
	a.cfg.OfflineLimitGB = 1
	a.off = &offlineState{store: st, savedManga: st.SavedMangaIDs()}
	a.mangas = []*manga{{id: 1}, {id: 2}}
	q := &downloads{tab: downloadOffline}
	a.downloads = q
	a.rebuildDownloadBooks(q)
	if !a.libraryShelfManga()[0].hasDownloads() || q.books.chapters != 1 || !a.offlineHas(11) {
		t.Fatal("missing original download")
	}
	next := offline.Manga{ID: 2, Chapters: []offline.Chapter{{ID: 21}}}
	a.off.enqueue([]offlineJob{{manga: 2, chapter: 21, snapshot: &next}})
	a.pumpOffline()
	defer func() {
		close(release)
		e.waitUntil("device download completion", func() bool { return a.inflight.Load() == 0 })
		if !a.offlineHas(21) || !a.libraryShelfManga()[1].hasDownloads() {
			t.Error("new download missing after the page list returned")
		}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("page list request did not start")
	}
	e.drain()
	a.rebuildDownloadBooks(q)
	if a.offlineHas(11) || a.libraryShelfManga()[0].hasDownloads() || q.books.chapters != 0 {
		t.Fatalf("after trim, saved=%v library=%v offline chapters=%d", a.offlineHas(11), a.mangas[0].hasDownloads(), q.books.chapters)
	}
}

func TestSavingStopsAtLimitAndDropsEarliestFinished(t *testing.T) {
	h, id := offlineHarness(t)
	st, ctx, s := h.a.offStore(), h.a.sessionCtx, h.a.gql()
	step := func(int, int) {}
	snap := offlineManga(h.a.detail)
	third := offlineJob{manga: 2, chapter: id, snapshot: &snap}
	if err := storeChapter(ctx, s, nil, st, third, 10, step); err != errOfflineFull || st.Has(id) {
		t.Fatalf("exceeding the limit with no finished chapter to evict should stop the save without a copy: err=%v has=%v", err, st.Has(id))
	}
	first := offlineJob{manga: 2, chapter: apitest.ChapterID(2, 1)}
	second := offlineJob{manga: 2, chapter: apitest.ChapterID(2, 2)}
	for _, job := range []offlineJob{third, first} {
		if err := storeChapter(ctx, s, nil, st, job, 1<<30, step); err != nil {
			t.Fatal(err)
		}
	}
	// Trigger quota cleanup and verify it removes the earliest finished chapter, chapter 1, first.
	if err := storeChapter(ctx, s, nil, st, second, st.Usage()+1, step); err != nil {
		t.Fatal(err)
	}
	if st.Has(first.chapter) || !st.Has(second.chapter) || !st.Has(id) {
		t.Fatalf("finished chapter 1 should be deleted: 1=%v 2=%v 3=%v", st.Has(first.chapter), st.Has(second.chapter), st.Has(id))
	}
}

// The reader loads offline pages from disk as they are reached. Do not evict the open chapter to save another, or later pages will fail to load.
func TestSavingDoesNotTrimChapterOpenInReader(t *testing.T) {
	h, third := offlineHarness(t, func(h *harness) { h.fake.Pages = 12 })
	first := apitest.ChapterID(2, 1)
	h.saveToThisComputer(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()), first)
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 12") })
	r := h.a.reader
	h.until("first page", func() bool { return r.pages[0].image != nil })

	// Space is tight enough that saving chapter 3 requires evicting a finished chapter, and the only finished chapter is open in the reader.
	st, ctx, s := h.a.offStore(), h.a.sessionCtx, h.a.gql()
	job := offlineJob{manga: 2, chapter: third}
	if err := storeChapter(ctx, s, nil, st, job, st.Usage()+1, func(int, int) {}); err != errOfflineFull {
		t.Fatalf("if only the open chapter could free space, the save should report insufficient space: %v", err)
	}
	if !st.Has(first) || st.Has(third) {
		t.Fatalf("open chapter 1 was removed, or chapter 3 was kept without freeing space: 1=%v 3=%v", st.Has(first), st.Has(third))
	}
	release := h.fake.Hold("SaveProgress")
	defer release()
	last := len(r.pages) - 1
	act(func() { h.a.showSpread(last, nil, 0) })()
	h.until("the last page", func() bool { return r.pages[last].image != nil || r.pages[last].err != nil })
	if err := r.pages[last].err; err != nil {
		t.Fatalf("later pages of the open chapter could not be read: %s", err(zh))
	}

	// Leaving the reader starts the final write. The device file is still its fallback.
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details with progress still being saved", func() bool {
		n, _ := h.fake.Held("SaveProgress")
		return h.a.screen == screenMain && n == 1
	})
	if st.Trim(0, 0) || !st.Has(first) {
		t.Fatal("trim discarded the fallback while the last page was still being saved")
	}
	release()
	h.until("progress saved", func() bool { return !h.a.progress().Pending() })
	if err := storeChapter(ctx, s, nil, st, job, st.Usage()+1, func(int, int) {}); err != nil || st.Has(first) || !st.Has(third) {
		t.Fatalf("after closing the reader, finished chapter 1 should make space for chapter 3: err=%v 1=%v 3=%v", err, st.Has(first), st.Has(third))
	}
}

func TestReplayTakesTheFurtherProgress(t *testing.T) {
	for _, tc := range []struct {
		name       string
		p          offline.Progress
		serverRead bool
		serverPage int
		want, read bool
	}{
		{"服务端已读就不动", offline.Progress{Page: 2}, true, 0, false, false},
		{"本机读完了", offline.Progress{Page: 7, Read: true}, false, 3, true, true},
		{"本机读得更远", offline.Progress{Page: 5}, false, 3, true, false},
		{"服务端读得更远", offline.Progress{Page: 2}, false, 3, false, false},
	} {
		w, ok := replay(tc.p, tc.serverRead, tc.serverPage)
		if ok != tc.want || w.Read != tc.read || ok && w.Page != tc.p.Page {
			t.Errorf("%s: got %+v, %v", tc.name, w, ok)
		}
	}
}

func TestOfflineSettingsShowLocationAndSaveAutoDelete(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.openSettings(zh.SettingsTabStorage())
	h.click(zh.SettingsOfflineReading())
	h.until("offline reading", func() bool { return h.tt.HasText(zh.CommonSectionGroup(zh.SettingsOfflineReading())) })
	if !h.tt.HasText(h.a.offlineRoot) || !h.tt.HasText(zh.SettingsOfflineStored(1, zh.OfflineSizeUnderMB())) {
		t.Errorf("save location or storage usage is missing: %q", h.tt.Texts())
	}
	h.clickSettingControl(zh.SettingsOfflineDeleteAfterRead())
	if saved := loadConfig(filepath.Dir(h.a.cfg.path)); h.a.cfg.OfflineExpireDays != 7 || saved.OfflineExpireDays != 7 {
		t.Errorf("automatic deletion was not saved to config: in memory %d, on disk %d", h.a.cfg.OfflineExpireDays, saved.OfflineExpireDays)
	}
	if h.tt.Frame(); !h.tt.HasText(zh.SettingsOfflineDeleteAfterDays()) {
		t.Errorf("enabling automatic deletion should show the days field: %q", h.tt.Texts())
	}
}

func TestOfflineReportsReaderPageErrorsInCurrentLanguage(t *testing.T) {
	err := readerPagesError{cause: errReaderNoPages}
	if got := offlineErrorText(locales.In("en"), err); got != "This chapter has no pages." {
		t.Fatalf("unexpected English local copy error: %q", got)
	}
}

// When push and probing both fail, show one disconnect notice. Offer a switch to an available local copy, and dismiss the notice when push reconnects.
func TestServerLostOffersOfflineShelf(t *testing.T) {
	h, id := offlineHarness(t)
	h.rowMenu(zh.DetailChapterRowUnread("第 3 话"), zh.DetailSaveLocally())
	h.until("save to this device", func() bool { return h.a.offlineHas(id) })
	// A lost push stream is not a disconnect if the server still responds. The fake server has no push stream, so treat it as previously connected.
	h.post(func() { h.a.wasLive, h.a.live = true, false; h.a.liveChanged(false) })
	h.until("probe completed", func() bool { return !h.a.probingOutage })
	if h.a.outage {
		t.Fatal("an outage should not be reported while the server is reachable")
	}

	h.down.Store(true)
	h.post(func() { h.a.live = false; h.a.liveChanged(false) })
	h.until("confirmed disconnect", func() bool { return h.a.outage })
	h.settle()
	if !h.tt.HasText(zh.ServerLost()) {
		t.Fatal("outage notice was not shown")
	}
	h.down.Store(false)
	h.post(func() { h.a.live = true; h.a.liveChanged(true) })
	h.until("live updates reconnect", func() bool { return !h.a.outage })
	h.settle()
	if h.tt.HasText(zh.ServerLost()) {
		t.Error("outage notice remained after the live feed reconnected")
	}

	h.down.Store(true)
	h.post(func() { h.a.live = false; h.a.liveChanged(false) })
	h.until("a second confirmed outage", func() bool { return h.a.outage })
	h.settle()
	h.click(zh.ServerLostReadOffline())
	h.until("open the offline shelf", func() bool { return h.a.screen == screenOffline })
}

// Switching to a local copy from the disconnect notice starts on the main UI. During the probe, Home can reload the download queue and start polling under the new session.
// Entering the offline shelf must stop that poll. Otherwise it sends a request on a nil connection at the next tick and crashes the app.
func TestOfflineShelfStopsDownloadPoll(t *testing.T) {
	h, id := offlineHarness(t)
	h.rowMenu(zh.DetailChapterRowUnread("第 3 话"), zh.DetailSaveLocally())
	h.until("save to this device", func() bool { return h.a.offlineHas(id) })
	h.click(zh.NavHome())
	h.until("download queue loaded on Home", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })

	h.down.Store(true)
	h.post(func() { h.a.wasLive, h.a.live = true, false; h.a.liveChanged(false) })
	h.until("confirmed disconnect", func() bool { return h.a.outage })
	h.settle()
	h.click(zh.ServerLostReadOffline())
	h.until("open the offline shelf", func() bool { return h.a.screen == screenOffline })

	later := time.Now().Add(10 * downloadsPoll)
	h.until("one polling interval to elapse", func() bool { return time.Now().After(later) })
}

// If the server is back when Read Local Copy is clicked, reconnect in a new session, stay on Home, and show the new session's content.
func TestReconnectFromOutageToastRefreshesHome(t *testing.T) {
	h, id := offlineHarness(t)
	h.a.landing = sectionHome
	h.rowMenu(zh.DetailChapterRowUnread("第 3 话"), zh.DetailSaveLocally())
	h.until("save to this device", func() bool { return h.a.offlineHas(id) })
	h.click(zh.NavHome())
	h.until("Home", h.homeLoaded)

	h.down.Store(true)
	h.post(func() { h.a.wasLive, h.a.live = true, false; h.a.liveChanged(false) })
	h.until("confirmed disconnect", func() bool { return h.a.outage })
	h.settle()
	h.down.Store(false)
	gen := h.a.gen
	h.click(zh.ServerLostReadOffline())
	h.until("Home after reconnecting", func() bool { return h.a.gen != gen && h.a.screen == screenMain && h.homeLoaded() })

	// On-page buttons must act on the current page state.
	h.tt.Resize(1280, 3200) // The edit entry is at the bottom of Home.
	h.tt.Frame()
	h.click(zh.HomeEdit())
	h.until("enter edit mode", func() bool { return h.a.homePage.editing })
}

func TestBulkDeleteOfflineRequiresConfirm(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.a.detail.togglePicking()
	h.tt.Frame()
	h.click(zh.DetailChapterRowUnread("第 3 话"))
	h.tt.Frame()
	h.click(zh.DetailDeleteLocalCopy())
	h.tt.Frame()
	if !h.a.offlineHas(id) {
		t.Fatal("first click on bulk-delete offline chapters should not delete them")
	}
	if !h.tt.HasText(zh.DetailConfirmDeleteLocalCopy()) {
		t.Fatal("first click did not enter the deletion confirmation state")
	}
	h.tt.Advance(repeatClickTime)
	h.click(zh.DetailConfirmDeleteLocalCopy())
	h.until("local copies removed after the second click", func() bool { return !h.a.offlineHas(id) })
}

// At the local-copy quota, saving the first chapter of another work must evict old finished chapters for space,
// without treating the newly registered work as empty and deleting its entry before the chapter can be saved.
func TestSavingFirstChapterOfNewMangaAtLimit(t *testing.T) {
	h, _ := offlineHarness(t)
	st, ctx, s := h.a.offStore(), h.a.sessionCtx, h.a.gql()
	step := func(int, int) {}
	old := offline.Manga{ID: 2, Title: "虚构作品 2", Chapters: []offline.Chapter{{ID: apitest.ChapterID(2, 1), Order: 1, Read: true}}}
	if err := storeChapter(ctx, s, nil, st, offlineJob{manga: 2, chapter: apitest.ChapterID(2, 1), snapshot: &old}, 1<<30, step); err != nil {
		t.Fatal(err)
	}
	limit := st.Usage()
	fresh := offline.Manga{ID: 1, Title: "虚构作品 1", Chapters: []offline.Chapter{{ID: apitest.ChapterID(1, 1), Order: 1}}}
	job := offlineJob{manga: 1, chapter: apitest.ChapterID(1, 1), snapshot: &fresh}
	if err := storeChapter(ctx, s, nil, st, job, limit, step); err != nil {
		t.Fatalf("removing old finished chapters should make room for the new title's first chapter: %v", err)
	}
	if !st.Has(job.chapter) || st.Has(apitest.ChapterID(2, 1)) {
		t.Fatalf("the newly saved chapter should remain and the finished chapter should be removed: new=%v old=%v", st.Has(job.chapter), st.Has(apitest.ChapterID(2, 1)))
	}
}

func TestOfflineQueueDeduplicatesPreservesOrderAndSnapshots(t *testing.T) {
	st, err := offline.Open(t.TempDir(), suwayomiAccount("https://queue.example"), "https://queue.example")
	if err != nil {
		t.Fatal(err)
	}
	d1 := &detail{
		m: &manga{id: 1, title: "虚构作品 1"},
		chapters: []chapter{
			{id: 101, order: 1, name: "第 1 话"},
			{id: 102, order: 2, name: "第 2 话"},
			{id: 103, order: 3, name: "第 3 话"},
		},
	}
	d2 := &detail{
		m: &manga{id: 2, title: "虚构作品 2"},
		chapters: []chapter{
			{id: 201, order: 1, name: "第 1 话"},
			{id: 202, order: 2, name: "第 2 话"},
		},
	}
	// Mark chapter 101 as already stored locally so it must be skipped and chapter 102 must carry d1's snapshot.
	if err := st.PutManga(offlineManga(d1), 1); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(d1.m.id, 101)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("page")); err != nil {
		w.Abort()
		t.Fatal(err)
	}
	if err := w.Commit(2); err != nil {
		t.Fatal(err)
	}

	a := &app{
		cfg:   &config{},
		conn:  benchConn{},
		off:   &offlineState{store: st, running: true},
		shell: shell{locale: func() string { return "en" }},
	}
	// First batch: includes already-stored (101), duplicates within the same batch (102, 201), and two sources.
	a.saveOfflineLocs([]chapterLoc{
		{d1, 0}, // 101: already saved
		{d1, 1}, // 102: first queued for d1 -> snapshot
		{d2, 0}, // 201: first queued for d2 -> snapshot
		{d1, 1}, // 102: duplicate in batch
		{d1, 2}, // 103: shares the listing with 102
		{d2, 0}, // 201: duplicate in batch
	})
	// Second batch: duplicates against already-queued (102, 201) plus one new chapter (202 -> snapshot for d2 in new batch).
	a.saveOfflineLocs([]chapterLoc{
		{d1, 1}, // 102: already queued
		{d2, 0}, // 201: already queued
		{d2, 1}, // 202: new in second batch
	})

	wantOrder := []struct{ manga, chapter int }{
		{1, 102}, {2, 201}, {1, 103}, {2, 202},
	}
	if len(a.off.jobs) != len(wantOrder) || len(a.off.queued) != len(wantOrder) {
		t.Fatalf("queue size mismatch: jobs=%d queued=%d want=%d", len(a.off.jobs), len(a.off.queued), len(wantOrder))
	}
	for i, want := range wantOrder {
		got := a.off.jobs[i]
		if got.manga != want.manga || got.chapter != want.chapter || got.snapshot == nil || got.snapshot.ID != want.manga {
			t.Fatalf("job[%d] = {manga:%d chapter:%d snap:%v}; want %+v", i, got.manga, got.chapter, got.snapshot != nil, want)
		}
		if !a.offlineQueued(want.chapter) {
			t.Fatalf("chapter %d should be indexed as queued", want.chapter)
		}
	}
	if a.off.jobs[0].snapshot != a.off.jobs[2].snapshot {
		t.Fatal("chapters of the same detail should share a listing")
	}
	if a.offlineQueued(101) {
		t.Fatal("already-saved chapter 101 should not be queued")
	}
}

func TestOfflineQueueIndexInvalidatesAfterCompletionFailureAndFull(t *testing.T) {
	h, id3 := offlineHarness(t)
	id1, id2 := apitest.ChapterID(2, 1), apitest.ChapterID(2, 2)

	// 1. Completion removes each finished chapter from the membership index.
	act(func() { h.a.saveOffline(h.a.detail, []int{0, 1}) })()
	h.until("two chapters saved", func() bool {
		return h.a.offlineHas(id1) && h.a.offlineHas(id2) && !h.a.offlineQueued(id1) && !h.a.offlineQueued(id2)
	})
	if len(h.a.off.jobs) != 0 || len(h.a.off.queued) != 0 {
		t.Fatalf("completed queue should be empty: jobs=%d queued=%d", len(h.a.off.jobs), len(h.a.off.queued))
	}

	// 2. Single-job failure removes the failed head from the index and lets the chapter be re-queued.
	h.fake.SetFailOperation("ChapterPages", true)
	act(func() { h.a.saveOffline(h.a.detail, []int{2}) })()
	h.until("failed save cleared from queue", func() bool {
		return !h.a.off.running && !h.a.offlineQueued(id3)
	})
	if len(h.a.off.jobs) != 0 || len(h.a.off.queued) != 0 {
		t.Fatalf("failed single job should leave queue empty: jobs=%d queued=%d", len(h.a.off.jobs), len(h.a.off.queued))
	}

	// 3. Head failure and full-store clear drop only head vs entire queue and keep the membership index in sync.
	o := &offlineState{store: h.a.off.store}
	o.enqueue([]offlineJob{
		{manga: 2, chapter: id1},
		{manga: 2, chapter: id2},
		{manga: 2, chapter: id3},
	})
	o.finishHead()
	if o.hasQueued(id1) || !o.hasQueued(id2) || !o.hasQueued(id3) {
		t.Fatalf("finishHead should remove only id1: 1=%v 2=%v 3=%v", o.hasQueued(id1), o.hasQueued(id2), o.hasQueued(id3))
	}
	// Explicit cancellation clears all remaining jobs.
	o.clearJobs()
	if o.hasQueued(id2) || o.hasQueued(id3) || len(o.jobs) != 0 || len(o.queued) != 0 {
		t.Fatalf("clearJobs should empty both jobs and index: jobs=%d queued=%d", len(o.jobs), len(o.queued))
	}
}

func TestOfflineQueueIndexInvalidatesOnAccountSwitch(t *testing.T) {
	root := t.TempDir()
	acctA := suwayomiAccount("https://account-a.example")
	acctB := suwayomiAccount("https://account-b.example")
	stA, err := offline.Open(root, acctA, "https://account-a.example")
	if err != nil {
		t.Fatal(err)
	}
	stB, err := offline.Open(root, acctB, "https://account-b.example")
	if err != nil {
		t.Fatal(err)
	}
	d := &detail{
		m:        &manga{id: 1, title: "虚构作品 1"},
		chapters: []chapter{{id: 501, order: 1, name: "第 1 话"}, {id: 502, order: 2, name: "第 2 话"}},
	}
	a := &app{
		cfg:         &config{},
		conn:        benchConn{},
		account:     acctA,
		offlineRoot: root,
		off:         &offlineState{store: stA, running: true},
		shell:       shell{locale: func() string { return "en" }},
	}
	a.saveOffline(d, []int{0, 1})
	if !a.offlineQueued(501) || !a.offlineQueued(502) {
		t.Fatal("chapters should be queued before account switch")
	}

	// Switching accounts replaces a.off with the new store's fresh offlineState, invalidating the old queue index.
	a.useAccount(acctB, stB, root, nil)
	if a.offlineQueued(501) || a.offlineQueued(502) {
		t.Fatal("account switch must invalidate prior offline queue membership")
	}
	if a.off == nil || len(a.off.jobs) != 0 || len(a.off.queued) != 0 {
		t.Fatalf("new account should start with empty offline queue: off=%+v", a.off)
	}

	// Re-queuing under account B and then resetting the session must also clear the index.
	a.off.running = true
	a.saveOffline(d, []int{0})
	if !a.offlineQueued(501) {
		t.Fatal("chapter 501 should be queued under account B")
	}
	a.resetSession()
	if a.offlineQueued(501) || len(a.off.jobs) != 0 || len(a.off.queued) != 0 {
		t.Fatalf("resetSession must clear offline queue membership: jobs=%d queued=%d", len(a.off.jobs), len(a.off.queued))
	}
}

func TestChapterViewReflectsOfflineQueueState(t *testing.T) {
	st, err := offline.Open(t.TempDir(), suwayomiAccount("https://view.example"), "https://view.example")
	if err != nil {
		t.Fatal(err)
	}
	d1 := &detail{
		m: &manga{id: 1, title: "虚构作品 1"},
		chapters: []chapter{
			{id: 11, order: 1, name: "第 1 话", read: true, lastReadAt: 100},
			{id: 12, order: 2, name: "第 2 话", downloaded: true},
			{id: 13, order: 3, name: "第 3 话", bookmarked: true},
		},
		fresh: true,
	}
	d2 := &detail{
		m: &manga{id: 2, title: "虚构作品 2"},
		chapters: []chapter{
			{id: 21, order: 1, name: "第 1 话"},
			{id: 22, order: 2, name: "第 2 话"},
			{id: 23, order: 3, name: "第 3 话"},
		},
		fresh: true,
	}
	a := &app{
		cfg:   &config{},
		conn:  benchConn{},
		off:   &offlineState{store: st, running: true},
		shell: shell{locale: func() string { return "zh-Hans" }},
	}
	a.saveOfflineLocs([]chapterLoc{{d1, 1}}) // queue chapter 12

	// Single-source mode.
	vSingle := a.buildChapterView(d1)
	if vSingle.counts != [4]int{3, 2, 1, 1} || vSingle.next != 12 {
		t.Fatalf("single-source view counts/next = %v/%d; want [3 2 1 1]/12", vSingle.counts, vSingle.next)
	}
	for i := range vSingle.lines {
		l := &vSingle.lines[i]
		wantWait := l.key.id == 12
		if got := a.lineState(vSingle, l).offlineWait; got != wantWait {
			t.Fatalf("single-source chapter %d offlineWait = %v; want %v", l.key.id, got, wantWait)
		}
	}

	// Unified mode.
	d1.work = &workDetail{
		work:    backend.Work{ID: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}},
		members: []backend.Manga{{ID: 1, SourceName: "甲社"}, {ID: 2, SourceName: "乙社"}},
		others:  map[int]*detail{2: d2},
	}
	vUnified := a.buildChapterView(d1)
	if vUnified.counts != [4]int{3, 2, 1, 1} || vUnified.next != 12 {
		t.Fatalf("unified view counts/next = %v/%d; want [3 2 1 1]/12", vUnified.counts, vUnified.next)
	}
	for i := range vUnified.lines {
		l := &vUnified.lines[i]
		if l.key.kind != lineChapter {
			continue
		}
		wantWait := l.key.id == 12
		if got := a.lineState(vUnified, l).offlineWait; got != wantWait {
			t.Fatalf("unified chapter %d offlineWait = %v; want %v", l.key.id, got, wantWait)
		}
	}

	// Clearing the queue and rebuilding on a new view reflects the updated state.
	a.off.clearJobs()
	vAfter := a.buildChapterView(d1)
	if l, ok := vAfter.line(lineKey{kind: lineChapter, id: 12}); !ok || a.lineState(vAfter, l).offlineWait {
		t.Fatalf("after queue clear, rebuilt view should report offlineWait=false")
	}
}

func TestShowOfflineCoverWorkersBoundedAndCancelOnResetSession(t *testing.T) {
	const workCount = 180
	coverPNG := pngOf(t, 32, 32)
	root, st := seedOfflineStoreWithCovers(t, workCount, coverPNG)
	beforeFiles := snapshotDirFiles(t, root)

	var (
		postMu sync.Mutex
		posts  []func()
	)
	drainPosts := func() {
		for {
			postMu.Lock()
			if len(posts) == 0 {
				postMu.Unlock()
				return
			}
			batch := posts
			posts = nil
			postMu.Unlock()
			for _, fn := range batch {
				fn()
			}
		}
	}

	a := newApp(&config{}, nil, func(fn func()) {
		postMu.Lock()
		posts = append(posts, fn)
		postMu.Unlock()
	})
	t.Cleanup(func() {
		a.stop()
		a.coverWork.Wait()
		drainPosts()
	})

	runtime.GC()
	beforeG := runtime.NumGoroutine()
	a.showOffline(st, nil)
	afterShowG := runtime.NumGoroutine()
	spawned := afterShowG - beforeG

	// Queue on-demand cover loads (no-op if legacy code already spawned all N goroutines).
	for i := range a.off.shelf {
		a.wantCover(a.off.shelf[i].m)
	}

	// Immediately cancel the session and measure how quickly background cover work exits.
	cancelStart := time.Now()
	a.resetSession()

	done := make(chan struct{})
	go func() {
		a.coverWork.Wait()
		for a.inflight.Load() > 0 {
			drainPosts()
			time.Sleep(2 * time.Millisecond)
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("offline cover workers did not exit within 10s after resetSession")
	}
	cancelElapsed := time.Since(cancelStart)
	drainPosts()

	t.Logf("offline worker metrics: works=%d beforeG=%d afterShowG=%d spawned=%d cancelElapsed=%v",
		workCount, beforeG, afterShowG, spawned, cancelElapsed)

	// Allow a small margin for runtime/GC goroutines, but spawning O(N) goroutines (180) must fail.
	if spawned > coverWorkers+4 {
		t.Fatalf("showOffline spawned %d goroutines for %d works; want bounded by coverWorkers (%d)", spawned, workCount, coverWorkers)
	}
	if cancelElapsed > 150*time.Millisecond {
		t.Fatalf("offline cover workers took %v to exit after resetSession; expected prompt cancellation", cancelElapsed)
	}
	assertDirFilesUnchanged(t, root, beforeFiles)
}

func TestResumeOfflineCoversResetsFailedAndUntrackedBitmaps(t *testing.T) {
	coverPNG := pngOf(t, 64, 96)
	_, st := seedOfflineStoreWithCovers(t, 2, coverPNG)

	var (
		postMu sync.Mutex
		posts  []func()
	)
	drainPosts := func() {
		for {
			postMu.Lock()
			if len(posts) == 0 {
				postMu.Unlock()
				return
			}
			batch := posts
			posts = nil
			postMu.Unlock()
			for _, fn := range batch {
				fn()
			}
		}
	}

	a := newApp(&config{}, nil, func(fn func()) {
		postMu.Lock()
		posts = append(posts, fn)
		postMu.Unlock()
	})
	t.Cleanup(func() {
		a.stop()
		a.coverWork.Wait()
		drainPosts()
	})

	a.showOffline(st, nil)
	if len(a.off.shelf) != 2 {
		t.Fatalf("offline shelf has %d works, want 2", len(a.off.shelf))
	}
	w0 := a.off.shelf[0].m
	w1 := a.off.shelf[1].m

	// Offline covers must not shimmer (coverLoading == false) even with active workers.
	if a.coverLoading(w0) {
		t.Fatal("coverLoading should be false for offlineCover works")
	}

	// Load w0's cover and mark w1 as failed.
	a.wantCover(w0)
	deadline := time.Now().Add(3 * time.Second)
	for w0.image == nil && time.Now().Before(deadline) {
		drainPosts()
		time.Sleep(5 * time.Millisecond)
	}
	drainPosts()
	if w0.image == nil || a.covers[w0.image] == nil || a.coverBytes == 0 {
		t.Fatalf("w0 cover should be loaded and tracked: image=%v tracked=%v coverBytes=%d", w0.image != nil, a.covers[w0.image] != nil, a.coverBytes)
	}
	w1.requested, w1.coverFailed = true, true
	openM := &manga{id: w1.id, title: w1.title, offlineCover: true, requested: true, coverFailed: true}
	a.off.open = &detail{m: openM}

	// Simulate reconnect attempt: resetSession clears a.covers/a.coverBytes/a.offlineCoverJobs while retaining shelf.
	shelf := a.off
	a.resetSession()
	a.off = shelf

	a.resumeOfflineCovers(shelf)

	if a.offlineCoverJobs == nil {
		t.Fatal("resumeOfflineCovers did not restart offline cover worker pool")
	}
	if w1.requested || w1.coverFailed {
		t.Fatalf("resumeOfflineCovers must reset both requested and coverFailed on shelf items: requested=%v coverFailed=%v", w1.requested, w1.coverFailed)
	}
	if openM.requested || openM.coverFailed {
		t.Fatalf("resumeOfflineCovers must reset both requested and coverFailed on open detail: requested=%v coverFailed=%v", openM.requested, openM.coverFailed)
	}
	if w0.image != nil || w0.requested || w0.coverFailed {
		t.Fatalf("resumeOfflineCovers must drop untracked bitmap after resetSession so it re-registers in budget: image=%v requested=%v coverFailed=%v", w0.image != nil, w0.requested, w0.coverFailed)
	}

	// Both w0 (previously untracked) and w1 (previously failed) should now reload and register in a.covers/a.coverBytes.
	a.wantCover(w0)
	a.wantCover(w1)
	deadline = time.Now().Add(3 * time.Second)
	for (w0.image == nil || w1.image == nil) && time.Now().Before(deadline) {
		drainPosts()
		time.Sleep(5 * time.Millisecond)
	}
	drainPosts()
	if w0.image == nil || w1.image == nil {
		t.Fatalf("covers did not reload after resumeOfflineCovers: w0=%v w1=%v", w0.image != nil, w1.image != nil)
	}
	if a.covers[w0.image] == nil || a.covers[w1.image] == nil || a.coverBytes == 0 {
		t.Fatalf("reloaded covers must be tracked in cover budget: w0=%v w1=%v coverBytes=%d", a.covers[w0.image] != nil, a.covers[w1.image] != nil, a.coverBytes)
	}
}

func newOfflineShelfPerfHarness(tb testing.TB, workCount int, scale float32) (*app, *ui.Tester, []*ui.Bitmap) {
	tb.Helper()
	works := make([]offlineWork, workCount)
	for i := range works {
		works[i] = offlineWork{
			m: &manga{
				id:    i + 1,
				title: fmt.Sprintf("虚构离线作品 %03d", i+1),
			},
			saved: (i % 5) + 1,
		}
	}
	a := &app{
		cfg:          &config{},
		server:       "https://offline-demo.example",
		screen:       screenOffline,
		reduceMotion: true,
		off:          &offlineState{shelf: works},
		shell:        shell{locale: func() string { return "zh-Hans" }},
	}
	tt := ui.NewTesterWith(a.view, 1280, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
	})
	tt.SetScale(scale)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	covers := make([]*ui.Bitmap, 16)
	for i := range covers {
		covers[i] = solidBitmap(24, 32, color.RGBA{
			R: uint8(40 + i*12),
			G: uint8(90 + (i*7)%120),
			B: uint8(150 + (i*5)%90),
			A: 255,
		})
	}
	return a, tt, covers
}

func countRemakesSince(tt *ui.Tester, since int) int {
	n := 0
	for _, r := range tt.Remakes()[since:] {
		if r.Remade() {
			n++
		}
	}
	return n
}

func TestOfflineShelfKeyedDynamicNoRemakeOnCoverFanInAndIdleTouch(t *testing.T) {
	for _, workCount := range []int{60, 120} {
		t.Run(fmt.Sprintf("%d_works", workCount), func(t *testing.T) {
			a, tt, covers := newOfflineShelfPerfHarness(t, workCount, 2)
			defer tt.Close()

			// 1. cover_fanin: incremental cover landings must update only coverArtLive without rebuilding the shelf.
			before := len(tt.Remakes())
			for i := range 60 {
				w := a.off.shelf[i]
				bmp := covers[i%len(covers)]
				act(func() {
					w.m.image, w.m.requested = bmp, true
					a.coverLanded(bmp, 24*32*4)
				})()
				tt.Frame()
			}
			if got := countRemakesSince(tt, before); got != 0 {
				t.Errorf("cover_fanin (%d works): got %d remakes, want 0", workCount, got)
			}
			if _, ok := tt.Find(zh.OfflineCoverLabel("虚构离线作品 001")); !ok {
				t.Errorf("cover_fanin (%d works): landed cover 001 not rendered", workCount)
			}

			// 2. idle_touch: unrelated global epoch increments must not rebuild the shelf.
			before = len(tt.Remakes())
			for range 60 {
				touch()
				tt.Frame()
			}
			if got := countRemakesSince(tt, before); got != 0 {
				t.Errorf("idle_touch (%d works): got %d remakes, want 0", workCount, got)
			}
		})
	}

	// 3. Resize within same breakpoint must not remake; resize across tileCols breakpoint must reflow columns.
	a, tt, _ := newOfflineShelfPerfHarness(t, 60, 2)
	defer tt.Close()
	initialCols := max(tileCols(1280-80), 1)
	sameBreakpointW := float32(1260)
	if max(tileCols(sameBreakpointW-80), 1) != initialCols {
		t.Fatalf("test setup error: %v changed cols from %d", sameBreakpointW, initialCols)
	}
	before := len(tt.Remakes())
	tt.Resize(sameBreakpointW, 800)
	tt.Frame()
	if got := countRemakesSince(tt, before); got != 0 {
		t.Errorf("same-breakpoint resize (%v -> %v): got %d remakes, want 0", 1280, sameBreakpointW, got)
	}

	narrowW := float32(640)
	narrowCols := max(tileCols(narrowW-80), 1)
	if narrowCols == initialCols {
		t.Fatalf("test setup error: %v kept cols=%d", narrowW, initialCols)
	}
	before = len(tt.Remakes())
	tt.Resize(narrowW, 800)
	tt.Frame()
	if got := countRemakesSince(tt, before); got == 0 {
		t.Errorf("cross-breakpoint resize (%v -> %v, cols %d -> %d): expected shelf grid remake", sameBreakpointW, narrowW, initialCols, narrowCols)
	}
	r0, ok0 := tt.Find(zh.OfflineWorkLabel("虚构离线作品 001", 1))
	rSameRow, okSame := tt.Find(zh.OfflineWorkLabel(fmt.Sprintf("虚构离线作品 %03d", narrowCols), ((narrowCols-1)%5)+1))
	rNextRow, okNext := tt.Find(zh.OfflineWorkLabel(fmt.Sprintf("虚构离线作品 %03d", narrowCols+1), (narrowCols%5)+1))
	if !ok0 || !okSame || !okNext {
		t.Fatalf("tiles missing after cross-breakpoint resize: ok0=%v okSame=%v okNext=%v", ok0, okSame, okNext)
	}
	if rSameRow.Y != r0.Y {
		t.Errorf("tile %d should share row 1 with tile 1 at cols=%d: y0=%v ySame=%v", narrowCols, narrowCols, r0.Y, rSameRow.Y)
	}
	if rNextRow.Y <= r0.Y {
		t.Errorf("tile %d should wrap to row 2 at cols=%d: y0=%v yNext=%v", narrowCols+1, narrowCols, r0.Y, rNextRow.Y)
	}

	// 4. Replacing a.off while remaining on screenOffline updates header and grid; setting a.off=nil is safe.
	act(func() {
		a.off = &offlineState{
			note: func(locales.Messages) string { return "离线测试提示" },
			shelf: []offlineWork{
				{m: &manga{id: 901, title: "替换离线作品甲"}, saved: 3},
				{m: &manga{id: 902, title: "替换离线作品乙"}, saved: 4},
			},
		}
	})()
	tt.Frame()
	if !tt.HasText("替换离线作品甲") || !tt.HasText("替换离线作品乙") || !tt.HasText("离线测试提示") {
		t.Fatalf("replacing a.off on screenOffline did not refresh header/grid: %q", tt.Texts())
	}
	if !tt.HasText(zh.OfflineShelfSummary(serverHost(zh, a.server), 2, 7)) {
		t.Fatalf("replacing a.off did not refresh header summary: %q", tt.Texts())
	}

	act(func() { a.off = nil })()
	tt.Frame()
	if tt.HasText("替换离线作品甲") {
		t.Fatalf("nil a.off left stale offline tiles rendered: %q", tt.Texts())
	}
}

func BenchmarkOfflineShelfOffscreen(b *testing.B) {
	const framesPerRound = 60
	const rounds = 3
	for _, workCount := range []int{60, 120} {
		for _, mode := range []string{"cover_fanin", "idle_touch", "scrollOnly"} {
			b.Run(fmt.Sprintf("%dw_%s_2x", workCount, mode), func(b *testing.B) {
				var totalRemakes int
				var totalAlloc uint64
				durations := make([]time.Duration, 0, rounds*framesPerRound)

				for round := range rounds {
					a, tt, covers := newOfflineShelfPerfHarness(b, workCount, 2)
					beforeRemakes := len(tt.Remakes())
					runtime.GC()
					var m0, m1 runtime.MemStats
					runtime.ReadMemStats(&m0)

					for f := range framesPerRound {
						t0 := time.Now()
						switch mode {
						case "cover_fanin":
							w := a.off.shelf[f%workCount]
							bmp := covers[(round*framesPerRound+f)%len(covers)]
							act(func() {
								w.m.image, w.m.requested = bmp, true
								a.coverLanded(bmp, 24*32*4)
							})()
							tt.Frame()
						case "idle_touch":
							touch()
							tt.Frame()
						case "scrollOnly":
							dy := float32(-24)
							if f%2 == 1 {
								dy = 24
							}
							tt.Scroll(ui.Point{X: 640, Y: 400}, 0, dy)
						}
						durations = append(durations, time.Since(t0))
					}
					runtime.ReadMemStats(&m1)
					totalRemakes += len(tt.Remakes()) - beforeRemakes
					if m1.TotalAlloc >= m0.TotalAlloc {
						totalAlloc += m1.TotalAlloc - m0.TotalAlloc
					}
					tt.Close()
				}

				slices.Sort(durations)
				n := len(durations)
				p50 := durations[n/2]
				p95 := durations[(n*95)/100]
				maxD := durations[n-1]
				kibPerFrame := float64(totalAlloc) / float64(n) / 1024.0
				remakesPerRound := float64(totalRemakes) / float64(rounds)
				b.ReportMetric(remakesPerRound, "remakes/round")
				b.ReportMetric(float64(p50.Microseconds())/1000.0, "p50_ms")
				b.ReportMetric(float64(p95.Microseconds())/1000.0, "p95_ms")
				b.ReportMetric(float64(maxD.Microseconds())/1000.0, "max_ms")
				b.ReportMetric(kibPerFrame, "KiB/frame")
			})
		}
	}
}

type storeChapterTestConn struct {
	benchConn
	pagesFn func(ctx context.Context, chapter int) ([]string, error)
	fetchFn func(ctx context.Context, path string) ([]byte, error)
}

func (c *storeChapterTestConn) ChapterPages(ctx context.Context, chapter int) ([]string, error) {
	return c.pagesFn(ctx, chapter)
}

func (c *storeChapterTestConn) Fetch(ctx context.Context, path string) ([]byte, error) {
	return c.fetchFn(ctx, path)
}

// The page list can arrive after an explicit unread mark. A queued listing
// must not make the newly unread copy eligible for quota cleanup again.
func TestStoreChapterKeepsUnreadMarkDuringPageLoad(t *testing.T) {
	for _, listed := range []bool{true, false} {
		root, owner := t.TempDir(), testSyncOwner()
		st, err := offline.Open(root, owner, "http://example.invalid")
		if err != nil {
			t.Fatal(err)
		}
		snap := offline.Manga{ID: 1, Chapters: []offline.Chapter{
			{ID: 11, Order: 1, Read: true}, {ID: 12, Order: 2},
		}}
		current := snap
		if !listed {
			current.Chapters = current.Chapters[:1]
		}
		if err := st.PutManga(current, 1); err != nil {
			t.Fatal(err)
		}
		writeTestChapter(t, st, 1, 11)
		conn := &storeChapterTestConn{
			pagesFn: func(context.Context, int) ([]string, error) {
				return []string{"page"}, st.MarkChapters([]int{11}, false, 2)
			},
			fetchFn: func(context.Context, string) ([]byte, error) { return []byte("new"), nil },
		}
		job := offlineJob{manga: 1, chapter: 12, snapshot: &snap}
		err = storeChapter(context.Background(), conn, nil, st, job, st.Usage()+1, func(int, int) {})
		if !errors.Is(err, errOfflineFull) {
			t.Fatalf("listed=%v: wanted quota refusal, got %v", listed, err)
		}
		re, err := offline.Open(root, owner, "http://example.invalid")
		if err != nil {
			t.Fatal(err)
		}
		if !re.Has(11) || re.Has(12) {
			t.Fatalf("listed=%v: wrong copy after cleanup: %+v", listed, re.Mangas())
		}
		if c := re.Mangas()[0].Chapters[0]; c.Read || c.DoneAt != 0 {
			t.Fatalf("listed=%v: unread mark lost: %+v", listed, c)
		}
	}
}

func assertNoOfflineTmpDirs(t *testing.T, root string) {
	t.Helper()
	var leftover []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.Contains(d.Name(), ".tmp-") {
			leftover = append(leftover, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk offline root %s: %v", root, err)
	}
	if len(leftover) > 0 {
		t.Fatalf("found leftover staging directories: %v", leftover)
	}
}

func syntheticChapterPage(chapter, page, size int) []byte {
	buf := make([]byte, size)
	header := fmt.Sprintf("ch=%d;p=%04d;", chapter, page)
	copy(buf, header)
	for i := len(header); i < size; i++ {
		buf[i] = byte((chapter*31 + page*17 + i) & 0xff)
	}
	return buf
}

func TestStoreChapterConcurrentEquivalence(t *testing.T) {
	const maxWorkers = offlinePageFetchWorkers

	t.Run("EmptyChapter_0Pages", func(t *testing.T) {
		root := t.TempDir()
		st, err := offline.Open(root, suwayomiAccount("https://store-empty.example"), "https://store-empty.example")
		if err != nil {
			t.Fatal(err)
		}
		var fetchCalls atomic.Int32
		conn := &storeChapterTestConn{
			pagesFn: func(context.Context, int) ([]string, error) { return nil, nil },
			fetchFn: func(context.Context, string) ([]byte, error) {
				fetchCalls.Add(1)
				return nil, errors.New("unexpected fetch")
			},
		}
		snap := offline.Manga{
			ID:       1,
			Title:    "虚构空章作品",
			Chapters: []offline.Chapter{{ID: 101, Order: 1, Name: "第 1 话"}},
		}
		var steps int
		err = storeChapter(context.Background(), conn, nil, st, offlineJob{
			manga: 1, chapter: 101, snapshot: &snap,
		}, 1<<30, func(int, int) { steps++ })
		if !errors.Is(err, errReaderNoPages) {
			t.Fatalf("empty chapter err = %v; want errReaderNoPages", err)
		}
		if fetchCalls.Load() != 0 || steps != 0 || st.Has(101) {
			t.Fatalf("empty chapter should not fetch or save: fetchCalls=%d steps=%d has=%v", fetchCalls.Load(), steps, st.Has(101))
		}
		assertNoOfflineTmpDirs(t, root)
	})

	t.Run("SinglePage_1Page", func(t *testing.T) {
		root := t.TempDir()
		st, err := offline.Open(root, suwayomiAccount("https://store-single.example"), "https://store-single.example")
		if err != nil {
			t.Fatal(err)
		}
		want := syntheticChapterPage(101, 0, 2048)
		conn := &storeChapterTestConn{
			pagesFn: func(context.Context, int) ([]string, error) { return []string{"/p/0"}, nil },
			fetchFn: func(_ context.Context, path string) ([]byte, error) {
				if path != "/p/0" {
					return nil, fmt.Errorf("unexpected path %q", path)
				}
				return want, nil
			},
		}
		snap := offline.Manga{
			ID:       1,
			Title:    "虚构单页作品",
			Chapters: []offline.Chapter{{ID: 101, Order: 1, Name: "第 1 话"}},
		}
		var steps [][2]int
		err = storeChapter(context.Background(), conn, nil, st, offlineJob{
			manga: 1, chapter: 101, snapshot: &snap,
		}, 1<<30, func(done, total int) {
			steps = append(steps, [2]int{done, total})
		})
		if err != nil {
			t.Fatalf("single-page storeChapter failed: %v", err)
		}
		if !st.Has(101) || st.Pages(101) != 1 {
			t.Fatalf("single-page chapter not stored properly: has=%v pages=%d", st.Has(101), st.Pages(101))
		}
		got, err := st.Page(101, 0)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("single-page content mismatch: err=%v len=%d wantLen=%d", err, len(got), len(want))
		}
		if !slices.Equal(steps, [][2]int{{1, 1}}) {
			t.Fatalf("single-page progress = %v; want [[1 1]]", steps)
		}
		assertNoOfflineTmpDirs(t, root)
	})

	t.Run("MultiPage_30Pages_BoundedConcurrencyAndOrder", func(t *testing.T) {
		const pageCount = 30
		root := t.TempDir()
		st, err := offline.Open(root, suwayomiAccount("https://store-multi.example"), "https://store-multi.example")
		if err != nil {
			t.Fatal(err)
		}
		paths := make([]string, pageCount)
		wantPages := make([][]byte, pageCount)
		pathIdx := make(map[string]int, pageCount)
		for i := range pageCount {
			paths[i] = fmt.Sprintf("/p/%d", i)
			pathIdx[paths[i]] = i
			wantPages[i] = syntheticChapterPage(201, i, 4096)
		}

		var inFlight, maxInFlight atomic.Int32
		conn := &storeChapterTestConn{
			pagesFn: func(context.Context, int) ([]string, error) { return paths, nil },
			fetchFn: func(ctx context.Context, path string) ([]byte, error) {
				cur := inFlight.Add(1)
				for {
					prev := maxInFlight.Load()
					if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
						break
					}
				}
				defer inFlight.Add(-1)

				idx := pathIdx[path]
				// Vary latency so later pages finish before earlier ones, exercising ordered writes.
				delay := time.Duration(4+((pageCount-idx)%4)*3) * time.Millisecond
				select {
				case <-time.After(delay):
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return wantPages[idx], nil
			},
		}
		snap := offline.Manga{
			ID:       2,
			Title:    "虚构多页作品",
			Chapters: []offline.Chapter{{ID: 201, Order: 1, Name: "第 1 话"}},
		}
		var steps [][2]int
		err = storeChapter(context.Background(), conn, nil, st, offlineJob{
			manga: 2, chapter: 201, snapshot: &snap,
		}, 1<<30, func(done, total int) {
			steps = append(steps, [2]int{done, total})
		})
		if err != nil {
			t.Fatalf("30-page storeChapter failed: %v", err)
		}
		if !st.Has(201) || st.Pages(201) != pageCount {
			t.Fatalf("30-page chapter not stored properly: has=%v pages=%d", st.Has(201), st.Pages(201))
		}
		for i := range pageCount {
			got, err := st.Page(201, i)
			if err != nil {
				t.Fatalf("read page %d: %v", i, err)
			}
			if !bytes.Equal(got, wantPages[i]) {
				t.Fatalf("page %d byte mismatch (len=%d want=%d)", i, len(got), len(wantPages[i]))
			}
		}
		if len(steps) != pageCount {
			t.Fatalf("progress count = %d; want %d", len(steps), pageCount)
		}
		for i, s := range steps {
			if s != [2]int{i + 1, pageCount} {
				t.Fatalf("progress[%d] = %v; want [%d %d]", i, s, i+1, pageCount)
			}
		}
		gotMax := int(maxInFlight.Load())
		if gotMax <= 1 {
			t.Fatalf("expected concurrent page prefetch (>1), got max in-flight = %d", gotMax)
		}
		if gotMax > maxWorkers {
			t.Fatalf("max in-flight fetches = %d; exceeds bounded limit %d", gotMax, maxWorkers)
		}
		assertNoOfflineTmpDirs(t, root)
	})

	t.Run("MidChapterFailure_Page7FetchAndEmptyPage", func(t *testing.T) {
		const pageCount = 20
		errPage7 := errors.New("synthetic fetch failure on page 7")
		errPage8 := errors.New("synthetic earlier failure on page 8")

		for _, tc := range []struct {
			name      string
			emptyPage bool
			wantCause error
		}{
			{"fetch_error_page7_even_when_page8_fails_first", false, errPage7},
			{"empty_page_on_page7", true, offline.ErrEmptyPage},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				st, err := offline.Open(root, suwayomiAccount("https://store-fail.example"), "https://store-fail.example")
				if err != nil {
					t.Fatal(err)
				}
				paths := make([]string, pageCount)
				pathIdx := make(map[string]int, pageCount)
				for i := range pageCount {
					paths[i] = fmt.Sprintf("/p/%d", i)
					pathIdx[paths[i]] = i
				}

				var inFlight atomic.Int32
				conn := &storeChapterTestConn{
					pagesFn: func(context.Context, int) ([]string, error) { return paths, nil },
					fetchFn: func(ctx context.Context, path string) ([]byte, error) {
						inFlight.Add(1)
						defer inFlight.Add(-1)
						idx := pathIdx[path]
						switch idx {
						case 6: // 1-based page 7
							select {
							case <-time.After(12 * time.Millisecond):
							case <-ctx.Done():
								return nil, ctx.Err()
							}
							if tc.emptyPage {
								return []byte{}, nil
							}
							return nil, errPage7
						case 7: // 1-based page 8 fails earlier than page 7
							return nil, errPage8
						case 8, 9: // in-flight pages behind page 7
							select {
							case <-time.After(120 * time.Millisecond):
								return syntheticChapterPage(301, idx, 1024), nil
							case <-ctx.Done():
								return nil, ctx.Err()
							}
						default:
							return syntheticChapterPage(301, idx, 1024), nil
						}
					},
				}
				snap := offline.Manga{
					ID:       3,
					Title:    "虚构失败作品",
					Chapters: []offline.Chapter{{ID: 301, Order: 1, Name: "第 1 话"}},
				}
				err = storeChapter(context.Background(), conn, nil, st, offlineJob{
					manga: 3, chapter: 301, snapshot: &snap,
				}, 1<<30, func(int, int) {})

				var pageErr offlinePageError
				if !errors.As(err, &pageErr) {
					t.Fatalf("expected offlinePageError, got %T (%v)", err, err)
				}
				if pageErr.page != 7 {
					t.Fatalf("reported failing page = %d; want 7 (err=%v)", pageErr.page, err)
				}
				if !errors.Is(err, tc.wantCause) {
					t.Fatalf("failing page cause = %v; want %v", err, tc.wantCause)
				}
				if inFlight.Load() != 0 {
					t.Fatalf("workers still in-flight after storeChapter returned: %d", inFlight.Load())
				}
				if st.Has(301) {
					t.Fatal("failed chapter must not be committed")
				}
				assertNoOfflineTmpDirs(t, root)
			})
		}
	})

	t.Run("ContextCancel_AbortCleanAndNoGoroutineLeak", func(t *testing.T) {
		const pageCount = 30
		root := t.TempDir()
		st, err := offline.Open(root, suwayomiAccount("https://store-cancel.example"), "https://store-cancel.example")
		if err != nil {
			t.Fatal(err)
		}
		paths := make([]string, pageCount)
		pathIdx := make(map[string]int, pageCount)
		for i := range pageCount {
			paths[i] = fmt.Sprintf("/p/%d", i)
			pathIdx[paths[i]] = i
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var inFlight atomic.Int32
		startedSlow := make(chan struct{}, 1)
		conn := &storeChapterTestConn{
			pagesFn: func(context.Context, int) ([]string, error) { return paths, nil },
			fetchFn: func(ctx context.Context, path string) ([]byte, error) {
				inFlight.Add(1)
				defer inFlight.Add(-1)
				idx := pathIdx[path]
				if idx >= 4 {
					select {
					case startedSlow <- struct{}{}:
					default:
					}
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return syntheticChapterPage(401, idx, 1024), nil
			},
		}
		snap := offline.Manga{
			ID:       4,
			Title:    "虚构取消作品",
			Chapters: []offline.Chapter{{ID: 401, Order: 1, Name: "第 1 话"}},
		}

		runtime.GC()
		beforeG := runtime.NumGoroutine()

		errCh := make(chan error, 1)
		go func() {
			errCh <- storeChapter(ctx, conn, nil, st, offlineJob{
				manga: 4, chapter: 401, snapshot: &snap,
			}, 1<<30, func(int, int) {})
		}()

		select {
		case <-startedSlow:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for slow fetch to start")
		}
		cancelStart := time.Now()
		cancel()

		var gotErr error
		select {
		case gotErr = <-errCh:
		case <-time.After(3 * time.Second):
			t.Fatal("storeChapter did not return promptly after context cancel")
		}
		if !errors.Is(gotErr, context.Canceled) {
			t.Fatalf("canceled storeChapter err = %v; want context.Canceled", gotErr)
		}
		if elapsed := time.Since(cancelStart); elapsed > 500*time.Millisecond {
			t.Fatalf("storeChapter took %v after cancel; expected prompt abort", elapsed)
		}
		if inFlight.Load() != 0 {
			t.Fatalf("workers still in-flight after cancel: %d", inFlight.Load())
		}
		if st.Has(401) {
			t.Fatal("canceled chapter must not be committed")
		}
		assertNoOfflineTmpDirs(t, root)

		deadline := time.Now().Add(time.Second)
		for runtime.NumGoroutine() > beforeG+2 && time.Now().Before(deadline) {
			runtime.Gosched()
			time.Sleep(5 * time.Millisecond)
		}
		if afterG := runtime.NumGoroutine(); afterG > beforeG+2 {
			t.Fatalf("possible goroutine leak after cancel: before=%d after=%d", beforeG, afterG)
		}
	})
}

type storeChapterBenchConn struct {
	benchConn
	client *http.Client
	base   string
	pages  map[int][]string
}

func (c *storeChapterBenchConn) ChapterPages(_ context.Context, chapter int) ([]string, error) {
	return c.pages[chapter], nil
}

func (c *storeChapterBenchConn) Fetch(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func BenchmarkStoreChapter(b *testing.B) {
	const pageSize = 150 << 10 // 150 KiB synthetic page
	payload := syntheticChapterPage(1, 0, pageSize)

	cases := []struct {
		name     string
		chapters int
		pages    int
		rtt      time.Duration
	}{
		{"Empty_1ch_0p_0ms", 1, 0, 0},
		{"Minimal_1ch_1p_0ms", 1, 1, 0},
		{"Typical_1ch_30p_0ms", 1, 30, 0},
		{"Typical_1ch_30p_50ms", 1, 30, 50 * time.Millisecond},
		{"Typical_5ch_30p_50ms", 5, 30, 50 * time.Millisecond},
		{"Stress_1ch_120p_50ms", 1, 120, 50 * time.Millisecond},
		{"Stress_10ch_50p_50ms", 10, 50, 50 * time.Millisecond},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.rtt > 0 {
					select {
					case <-time.After(tc.rtt):
					case <-r.Context().Done():
						return
					}
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(payload)
			}))
			defer srv.Close()

			tr := srv.Client().Transport.(*http.Transport).Clone()
			tr.MaxIdleConnsPerHost = 16
			client := &http.Client{Transport: tr}
			defer client.CloseIdleConnections()

			pagesByChapter := make(map[int][]string, tc.chapters)
			chapters := make([]offline.Chapter, tc.chapters)
			chapterIDs := make([]int, tc.chapters)
			for c := range tc.chapters {
				id := 1000 + c + 1
				chapterIDs[c] = id
				chapters[c] = offline.Chapter{ID: id, Order: c + 1, Name: fmt.Sprintf("第 %d 话", c+1)}
				if tc.pages > 0 {
					ps := make([]string, tc.pages)
					for p := range tc.pages {
						ps[p] = fmt.Sprintf("/c/%d/p/%d", id, p)
					}
					pagesByChapter[id] = ps
				}
			}
			conn := &storeChapterBenchConn{client: client, base: srv.URL, pages: pagesByChapter}
			snap := offline.Manga{ID: 1, Title: "虚构基准作品", Chapters: chapters}

			st, err := offline.Open(b.TempDir(), suwayomiAccount("https://bench.example"), "https://bench.example")
			if err != nil {
				b.Fatal(err)
			}
			if tc.pages > 0 {
				if err := st.PutManga(snap, 1); err != nil {
					b.Fatal(err)
				}
			}

			step := func(int, int) {}
			ctx := context.Background()

			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				for _, id := range chapterIDs {
					err := storeChapter(ctx, conn, nil, st, offlineJob{
						manga: 1, chapter: id,
					}, 1<<40, step)
					if tc.pages == 0 {
						if !errors.Is(err, errReaderNoPages) {
							b.Fatalf("empty chapter err = %v; want errReaderNoPages", err)
						}
					} else if err != nil {
						b.Fatalf("storeChapter(%d) failed: %v", id, err)
					}
				}
				if tc.pages > 0 {
					b.StopTimer()
					if err := st.Delete(chapterIDs...); err != nil {
						b.Fatal(err)
					}
					if err := st.PutManga(snap, 1); err != nil {
						b.Fatal(err)
					}
					b.StartTimer()
				}
			}
			b.StopTimer()
			if tc.pages > 0 && b.Elapsed() > 0 {
				totalPages := float64(b.N * tc.chapters * tc.pages)
				b.ReportMetric(totalPages/b.Elapsed().Seconds(), "pages/s")
			}
		})
	}
}
