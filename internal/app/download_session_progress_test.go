package app

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func deviceChapterRow(h *harness, name string) string {
	h.t.Helper()
	h.click(zh.NavDownloads())
	h.until("downloads", func() bool {
		q := h.a.downloads
		return q != nil && q.loaded && !q.collection.loading && len(q.books.rows) > 0
	})
	h.click(zh.DownloadsAvailableOffline())
	book := joinNonEmpty(" · ", "虚构作品 2", zh.DownloadsChapterCount(1))
	h.until("device copy", func() bool {
		_, ok := h.tt.Find(book)
		return h.a.downloads.tab == downloadOffline && ok
	})
	h.click(book)
	row := zh.DownloadsItemAccessible("虚构作品 2", name, zh.DownloadsAvailableOffline())
	h.until("device chapter", func() bool { _, ok := h.tt.Find(row); return ok })
	return row
}

func readDeviceChapter(h *harness, row string, id int) *reader {
	h.t.Helper()
	h.read(row)
	// Prefetch can already have appended another chapter.
	h.until("local chapter", func() bool {
		r := h.a.reader
		return r != nil && len(r.pages) > 0 && r.here().id == id && r.pages[r.index].image != nil
	})
	r := h.a.reader
	if p := r.pages[r.index]; !p.local || p.num != 0 || p.total != 4 {
		h.t.Fatalf("expected the first of four device pages, got local=%v page=%d total=%d", p.local, p.num, p.total)
	}
	return r
}

func TestDownloadReaderLosesVolumeDuringQueueReconnect(t *testing.T) {
	root := filepath.Join(t.TempDir(), "drive")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	h, id := offlineHarness(t, func(h *harness) {
		h.fake.SetQueue([]apitest.Download{})
		h.a.cfg.OfflineDir, h.a.offlineRoot = root, root
		h.a.cfg.ReaderPreload = preloadMin
	})
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	r := readDeviceChapter(h, deviceChapterRow(h, "第 3 话"), id)
	reconnect := func() {
		h.down.Store(true)
		h.until("queue disconnected", func() bool { return h.a.downloads.err != nil })
		h.down.Store(false)
		h.until("queue reconnected", func() bool { return h.a.downloads.err == nil })
	}
	if err := os.Rename(root, root+".away"); err != nil {
		t.Fatal(err)
	}
	reconnect()
	h.until("selected directory detached", func() bool {
		return h.a.offStore() == nil && errors.Is(h.a.offlineOpenErr, offline.ErrLocationUnavailable)
	})
	p := r.pages[2]
	if !p.local || p.data != nil {
		t.Fatal("expected an uncached device page")
	}
	// Run the actual preview read here first, so a panic fails this test
	// instead of terminating the test binary from a page worker.
	func() {
		defer func() {
			if v := recover(); v != nil {
				t.Fatalf("reading a detached page panicked: %v", v)
			}
		}()
		if data := h.a.localPageBytes(r.stepOf(p), p)(); data != nil {
			t.Fatal("unexpected preview on a detached drive")
		}
	}()
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.until("retryable page", func() bool { return r.index == 2 && r.pages[2].errFetch && h.tt.HasText(zh.ReaderRetry()) })
	if _, err := h.a.pageSource(r.pages[r.index])(); !errors.Is(err, offline.ErrLocationUnavailable) {
		t.Fatalf("unexpected error copying the missing page: %v", err)
	}
	if err := os.Rename(root+".away", root); err != nil {
		t.Fatal(err)
	}
	reconnect()
	h.until("reattached device", func() bool { return h.a.offlineHas(id) })
	h.click(zh.ReaderRetry())
	h.until("same page loaded", func() bool { return r.index == 2 && r.pages[2].image != nil })
}

func TestDownloadOfflineTurnDuringInstanceReconnect(t *testing.T) {
	first, next := shikitest.Start(t), shikitest.Start(t)
	first.Import(first.Admin(), shikiBook())
	next.Import(next.Admin(), shikiBook())
	manga, ids := shikiChapters(t, first.Admin())
	id := ids[2]
	if m, ch := shikiChapters(t, next.Admin()); manga != m || ch[2] != id {
		t.Fatal("expected the same numeric IDs on both instances")
	}
	var endpoint downloadLoginEndpoint
	endpoint.current.Store(next)
	var reconnecting atomic.Bool
	probe, replay := make(chan struct{}), make(chan struct{})
	h := newHarnessWith(t, "NONE", nil, "", func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if reconnecting.Load() {
				var wait chan struct{}
				switch r.URL.Path {
				case "/api/v1/info":
					wait = probe
				case "/api/v1/manga/" + itoa(manga):
					wait = replay
				}
				if wait != nil {
					select {
					case <-wait:
					case <-r.Context().Done():
						return
					}
				}
			} else if r.Method == http.MethodPatch && r.URL.Path == "/api/v1/chapters/state" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			endpoint.ServeHTTP(w, r)
		})
	})
	t.Cleanup(first.Shiki.CloseStreams)
	t.Cleanup(next.Shiki.CloseStreams)
	resumeProbe, resumeReplay := releaseOnce(t, probe), releaseOnce(t, replay)
	h.a.keys, h.a.cfg.Reading = &backend.MemoryKeyring{}, "ltr"
	login := func() {
		h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
		h.until("library", func() bool { return h.tt.HasText("星海") && !h.a.offlineSyncing })
		d, err := backend.DownloadDetail(t.Context(), h.a.conn, manga)
		if err != nil {
			t.Fatal(err)
		}
		saveWorkFixtureChapter(t, h, d, id, 4)
	}

	// Leave a real failed turn behind on the replacement, then remove its file.
	h.connect()
	login()
	replacement := h.a.account
	h.tt.SetLocale("zh-Hans")
	h.click("星海")
	row := zh.DetailChapterRowUnread("第 3 话")
	h.until("chapter", func() bool { return h.tt.HasText(row) })
	readDeviceChapter(h, row, id)
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	h.until("failed turn saved offline", func() bool { return h.a.screen == screenMain && len(h.a.offStore().Pending()) == 1 })
	before := h.a.offStore().Pending()
	if before[0].Chapter != id || before[0].Page != 1 {
		t.Fatalf("wrong initial turn: %+v", before)
	}
	act(func() { h.a.deleteOffline([]int{id}) })()
	h.until("only pending progress remains", func() bool { return !h.a.offlineHas(id) })

	act(h.a.changeServer)()
	endpoint.current.Store(first)
	act(h.a.submitConnect)()
	login()
	original := h.a.account
	h.down.Store(true)
	act(h.a.connect)()
	h.until("offline shelf", func() bool { return h.a.screen == screenOffline && h.tt.HasText(zh.OfflineReconnect()) })
	endpoint.current.Store(next)
	reconnecting.Store(true)
	h.down.Store(false)
	h.click(zh.OfflineReconnect())
	h.click("星海")
	h.until("offline chapters", func() bool { return h.tt.HasText(zh.OfflineChapterUnread("第 3 话")) })
	readDeviceChapter(h, zh.OfflineChapterUnread("第 3 话"), id)
	// Delay both the debounce and any completion posted by an earlier flush.
	old := h.a.syncer
	late := make(chan struct{})
	resumeOld := releaseOnce(t, late)
	old.Post = func(fn func()) {
		<-late
		h.post(fn)
	}
	var fire func()
	old.After = func(_ time.Duration, fn func()) func() {
		fire = fn
		return func() { fire = nil }
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	if fire == nil || h.a.reader.index != 2 || !h.a.busy {
		t.Fatal("expected a debounced turn during the probe")
	}
	resumeProbe()
	h.until("replacement restored", func() bool {
		return h.a.screen == screenMain && h.a.account == replacement && h.a.offlineSyncing
	})
	saved := h.openStore(original).Pending()
	if len(saved) != 1 || saved[0].Chapter != id || saved[0].Page != 2 {
		t.Errorf("offline turn missing at account switch: %+v", saved)
	}
	if fire != nil {
		fire()
	}
	resumeOld()
	h.until("old turn drained", func() bool { return !old.Pending() })
	if got := h.a.offStore().Pending(); !slices.Equal(got, before) {
		t.Fatalf("another instance changed pending progress: %+v, want %+v", got, before)
	}
	if got := h.openStore(original).Pending(); !slices.Equal(got, saved) {
		t.Fatalf("late callback changed the original account: %+v, want %+v", got, saved)
	}
	resumeReplay()
	h.until("replacement replay finished", func() bool { return !h.a.offlineSyncing && len(h.a.offStore().Pending()) == 0 })
}

func TestDownloadFailedReconnectKeepsOfflineReader(t *testing.T) {
	h, id := savedReaderHarness(t)
	owner := h.a.account
	h.down.Store(true)
	act(h.a.connect)()
	h.until("offline shelf", func() bool { return h.a.screen == screenOffline && h.tt.HasText(zh.OfflineReconnect()) })
	release := h.fake.Hold("AboutServer")
	defer release()
	h.down.Store(false)
	h.click(zh.OfflineReconnect())
	h.until("probe", func() bool { n, _ := h.fake.Held("AboutServer"); return n == 1 })
	h.click("虚构作品 2")
	row := zh.OfflineChapterUnread("第 3 话")
	h.until("chapter", func() bool { return h.tt.HasText(row) })
	r := readDeviceChapter(h, row, id)
	h.tt.Key(0, ui.KeyPageDown)
	// The second part of the probe cannot read the authentication mode.
	h.down.Store(true)
	release()
	h.until("failed reconnect", func() bool { return !h.a.busy })
	if h.a.screen != screenReader || h.a.reader != r || h.a.conn != nil {
		t.Fatal("failed reconnect interrupted the offline reader")
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.until("latest offline turn", func() bool {
		p := h.a.offStore().Pending()
		return len(p) == 1 && p[0].Chapter == id && p[0].Page == 2
	})
	if p := h.openStore(owner).Pending(); len(p) != 1 || p[0].Page != 2 {
		t.Fatalf("missing turn while still reading: %+v", p)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to offline chapters", func() bool { return h.a.screen == screenOffline })
	h.tt.Key(0, ui.KeyEscape)
	h.until("back to shelf", func() bool { return h.tt.HasText(zh.OfflineReconnect()) })
	h.down.Store(false)
	h.click(zh.OfflineReconnect())
	h.until("original account replay", func() bool {
		return h.a.screen == screenMain && h.a.account == owner && !h.a.offlineSyncing
	})
	if h.fake.ChapterState(id).LastPage != 2 || len(h.a.offStore().Pending()) != 0 {
		t.Fatalf("wrong page after recovering the connection: %v", h.saves())
	}
}

func TestDownloadNextOnlineChapterAfterListingTimeout(t *testing.T) {
	for _, mode := range []string{"timeout", "current"} {
		t.Run(mode, func(t *testing.T) {
			h, id := offlineHarness(t, func(h *harness) {
				h.fake.SetQueue([]apitest.Download{})
				h.fake.Chapters = 4
			})
			h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
			row := deviceChapterRow(h, "第 3 话")
			// Another device got farther in the next, online-only chapter.
			next := apitest.ChapterID(2, 4)
			c := h.fake.ChapterState(next)
			c.LastPage, c.LastReadAt = 2, time.Now().Unix()
			h.fake.SetChapter(next, c)
			release := func() {}
			if mode == "timeout" {
				release = h.fake.Hold("MangaDetail")
				defer release()
			}
			r := readDeviceChapter(h, row, id)
			release()
			h.tt.Key(0, ui.KeyBracketRight)
			h.until("next chapter", func() bool { return r.here().id == next && r.pages[r.index].image != nil })
			if r.pages[r.index].local {
				t.Fatal("expected network pages")
			}
			want := 2
			if mode == "timeout" {
				if n := r.pages[r.index].num; n != 0 {
					t.Fatalf("stale listing started at page %d", n)
				}
				h.tt.Key(0, ui.KeyPageDown)
			} else {
				if n := r.pages[r.index].num; n != 2 {
					t.Fatalf("verified listing started at page %d", n)
				}
				h.tt.Key(0, ui.KeyPageUp)
				want = 1 // An intentional turn back from a verified position.
			}
			if p := r.pages[r.index]; r.here().id != next || p.num != 1 {
				t.Fatalf("expected a turn to page 1, got %d", p.num)
			}
			h.tt.Key(0, ui.KeyEscape)
			h.until("turn settled", func() bool { return h.a.screen == screenMain && !h.a.progress().Pending() })
			if got := h.fake.ChapterState(next).LastPage; got != want {
				t.Fatalf("next chapter saved page %d, want %d, writes %v", got, want, h.saves())
			}
		})
	}
}

func TestDownloadMergedChapterSignOutDuringSave(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	manga, ids := shikiChapters(t, admin)
	id := ids[2]
	entered, blocked := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	h := newHarnessWith(t, "NONE", nil, "", func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPatch && r.URL.Path == "/api/v1/chapters/state" && !first.Swap(true) {
				close(entered)
				select {
				case <-blocked:
					w.WriteHeader(http.StatusServiceUnavailable)
				case <-r.Context().Done():
				}
				return
			}
			s.Shiki.Handler().ServeHTTP(w, r)
		})
	})
	t.Cleanup(s.Shiki.CloseStreams)
	release := releaseOnce(t, blocked)
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.tt.HasText("星海") })
	h.tt.SetLocale("zh-Hans")
	st := h.a.offStore()
	// Copies saved before a source merge. Shiki keeps the chapter ID
	// when its URL was unique to the old title.
	saveWorkFixtureChapter(t, h, backend.MangaDetail{ID: manga, Title: "星海", Chapters: []backend.Chapter{
		{ID: ids[0], Name: "第 1 话"},
	}}, ids[0], 2)
	saveWorkFixtureChapter(t, h, backend.MangaDetail{ID: 77, Title: "旧标题", Chapters: []backend.Chapter{
		{ID: id, Name: "第 3 话"},
	}}, id, 4)
	act(func() { h.a.deviceDownloadsChanged(st) })()
	h.click("星海")
	row := zh.DetailChapterRowUnread("第 3 话")
	h.until("merged listing", func() bool {
		return h.tt.HasText(row) && slices.ContainsFunc(st.Mangas(), func(m offline.Manga) bool {
			return m.ID == manga && len(m.Chapters) == 3
		})
	})
	if r := readDeviceChapter(h, row, id); r.here().d.m.id != manga || st.MangaOf(id) != 77 {
		t.Fatal("expected to open the old device copy from the merged title")
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	waitGate(t, h, entered, "turn awaiting confirmation")
	h.openSettings(zh.SettingsTabServer())
	h.clickSettingControl(zh.SettingsServerSignOut())
	h.settle()
	h.click(zh.SettingsServerConfirmSignOut())
	h.until("signed out", func() bool { return h.a.screen == screenLogin })
	release()
	if p := h.openStore(st.Owner()).Pending(); len(p) != 1 || p[0].Chapter != id || p[0].Page != 1 {
		t.Fatalf("lost the turn at sign-out: %+v", p)
	}
	h.fillInto(zh.AuthPassword(), shikitest.AdminPassword)
	h.clickLoginButton()
	h.until("replay after sign-in", func() bool { return h.a.screen == screenMain && !h.a.offlineSyncing })
	d, err := admin.Manga(t.Context(), int64(manga))
	if err != nil {
		t.Fatal(err)
	}
	st = h.a.offStore()
	for _, c := range d.Chapters {
		if c.ID == int64(id) && c.State.LastPage == 1 && len(st.Pending()) == 0 && st.MangaOf(id) == 77 {
			return
		}
	}
	t.Fatalf("turn did not reach the merged title, pending=%+v, local owner=%d", st.Pending(), st.MangaOf(id))
}
