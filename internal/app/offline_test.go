package app

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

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
	if _, ok := h.tt.Find(zh.DetailStoredLocally()); !ok {
		t.Errorf("chapter row has no local copy indicator: %q", h.tt.Texts())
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
	h.down.Store(true)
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
	want := `Couldn't save "Demo" · Chapter 1 to this computer: Page 2: read failed`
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
		"1 chapter on this computer",
		"虚构作品 2, 1 chapter on this computer",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("English offline shelf is missing %q: %q", want, h.tt.Texts())
		}
	}

	h.click("虚构作品 2")
	h.until("local chapters", func() bool {
		return h.tt.HasText("Local chapters") && h.tt.HasText("虚构作品 2 cover")
	})
	for _, want := range []string{
		"Back to offline shelf",
		"虚构作品 2 cover",
		"Manga · Local copy",
		"1 chapter stored · 3 chapters total",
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
	last := len(r.pages) - 1
	act(func() { h.a.showSpread(last, nil, 0) })()
	h.until("the last page", func() bool { return r.pages[last].image != nil || r.pages[last].err != nil })
	if err := r.pages[last].err; err != nil {
		t.Fatalf("later pages of the open chapter could not be read: %s", err(zh))
	}

	// After the reader closes, the chapter can be removed.
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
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
