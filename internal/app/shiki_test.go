package app

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// shikiBook is a fictional work imported into real Shiki with three unread chapters ordered newest first.
func shikiBook() shikitest.Backup {
	var chapters []shikitest.Chapter
	for k := 3; k >= 1; k-- {
		chapters = append(chapters, shikitest.Chapter{
			URL: "/m/star/" + string(rune('0'+k)), Name: "第 " + string(rune('0'+k)) + " 话",
			ChapterNumber: float32(k), SourceOrder: int64(3 - k),
		})
	}
	return shikitest.Backup{
		Sources: []shikitest.Source{{Name: "虚构图源", SourceID: 4242}},
		Manga:   []shikitest.Manga{{Source: 4242, URL: "/m/star", Title: "星海", Favorite: true, Chapters: chapters}},
	}
}

// shikiChapters returns the manga ID and chapters (oldest first) for 「星海」 in account c's library.
func shikiChapters(t *testing.T, c *client.Client) (manga int, chapters []int) {
	t.Helper()
	lib, err := c.Library(context.Background())
	if err != nil || len(lib.Entries) != 1 {
		t.Fatalf("Unexpected library result: %+v, %v", lib, err)
	}
	d, err := c.Manga(context.Background(), lib.Entries[0].Manga.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := len(d.Chapters) - 1; i >= 0; i-- {
		chapters = append(chapters, int(d.Chapters[i].ID))
	}
	return int(d.Manga.ID), chapters
}

// shikiRead reports whether account c has marked chapter as read on the server.
func shikiRead(t *testing.T, c *client.Client, manga, chapter int) bool {
	t.Helper()
	d, err := c.Manga(context.Background(), int64(manga))
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range d.Chapters {
		if ch.ID == int64(chapter) {
			return ch.State.Read
		}
	}
	t.Fatalf("Missing chapter %d", chapter)
	return false
}

// onShiki points the harness at a wrapper in front of real Shiki. h.down can still simulate a disconnect.
func (h *harness) onShiki(s *shikitest.Server) {
	h.t.Helper()
	h.url = startMemServer(h.t, h.downable(s.Shiki.Handler()))
	h.t.Cleanup(s.Shiki.CloseStreams)
}

func (h *harness) shikiLogin(name, password string) {
	h.t.Helper()
	h.submitShikiLogin(name, password)
	h.until("main window", func() bool { return h.a.screen == screenMain && !h.a.busy })
}

// submitShikiLogin signs in without waiting for the main window, which stays busy until the library is read.
func (h *harness) submitShikiLogin(name, password string) {
	h.t.Helper()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin && !h.a.busy })
	h.fillInto(zh.AuthUsername(), name)
	h.fillInto(zh.AuthPassword(), password)
	h.clickLoginButton()
}

func (h *harness) shikiAccount(s *shikitest.Server, user int64) backend.Account {
	return backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: s.InstanceID}, int(user))
}

// Signing in to real Shiki creates a Shiki session, identifies the account by instance and user, saves the token, and displays Library.
func TestConnectsToShikiAndSignsIn(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), shikiBook())
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	if h.a.conn.Kind() != backend.Shiki || h.a.account.Kind != backend.Shiki || h.a.account.ID != s.InstanceID || h.a.account.User <= 0 {
		t.Fatalf("Unexpected session %s and account %+v", h.a.conn.Kind(), h.a.account)
	}
	if _, err := h.store.Load(); err != nil {
		t.Fatal("No token was saved after sign-in")
	}
	h.until("library", func() bool { return h.tt.HasText("星海") })
}

// On Shiki, open details, mark a chapter read, and mark read through a chapter. Chapters display oldest first, writes reach the server, and unread counts update.
func TestShikiDetailMarksChapters(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	manga, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.tt.HasText("星海") })
	h.tt.SetLocale("zh-Hans")
	h.click("星海")
	h.until("manga details", func() bool {
		return h.a.detail != nil && !h.a.detail.loading && h.tt.HasText(zh.DetailChapterRowUnread("第 3 话"))
	})
	if got := h.a.detail.chapters; len(got) != 3 || got[0].name != "第 1 话" || got[2].name != "第 3 话" {
		t.Fatalf("Incorrect chapter order: %+v", got)
	}

	if err := h.tt.RightClick(zh.DetailChapterRowUnread("第 2 话")); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.DetailMarkThroughRead())
	h.until("first two chapters read", func() bool {
		return h.tt.HasText(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead())) &&
			h.tt.HasText(zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	})
	if !shikiRead(t, admin, manga, chapters[0]) || !shikiRead(t, admin, manga, chapters[1]) || shikiRead(t, admin, manga, chapters[2]) {
		t.Fatal("The server's read state is incorrect")
	}
	if h.a.detail.m.unread != 1 {
		t.Fatalf("Unexpected library unread count: %d", h.a.detail.m.unread)
	}
}

// With Shiki, category management retains the default category without listing it as visible, and new categories are written to the server.
func TestShikiCategoryManager(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	if _, err := admin.CreateCategory(context.Background(), "追更"); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.a.openCategoryManager()
	h.until("categories and library", func() bool { return h.a.categoryManager.state.loaded })
	m := h.a.categoryManager
	// Favorite and Read Later presets keep their dedicated entries, and the discarded preset is the shelf category.
	if len(m.items) != 5 || !m.items[0].isDefault || m.items[0].count != 1 || len(m.visibleItems()) != 1 || m.visibleItems()[0].name != "追更" {
		t.Fatalf("Unexpected categories: %+v", m.items)
	}
	h.a.writeCategory(categoryChange{action: categoryCreate, name: "新番"})
	categoryManagerDone(h)
	cats, err := admin.Categories(context.Background())
	if err != nil || len(cats) != 5 || cats[4].Name != "新番" {
		t.Fatalf("Unexpected server categories: %+v, %v", cats, err)
	}
	if got := m.visibleItems(); len(got) != 2 || got[1].name != "新番" {
		t.Fatalf("Unexpected categories in the UI: %+v", got)
	}
}

// On Shiki, Continue Reading on Home and the History page reflect chapter 2 as the last read and chapter 3 as next.
func TestShikiHomeAndHistory(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	b := shikiBook()
	for i := range b.Manga[0].Chapters {
		b.Manga[0].Chapters[i].Read = b.Manga[0].Chapters[i].ChapterNumber <= 2
	}
	now := time.Now().UnixMilli()
	b.Manga[0].History = []shikitest.History{{URL: "/m/star/1", LastRead: now - 7_200_000}, {URL: "/m/star/2", LastRead: now - 3_600_000}}
	s.Import(admin, b)
	h := newHarness(t, "NONE", nil, "")
	h.a.landing, h.a.section = sectionHome, sectionHome
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("Continue reading on Home", func() bool { return h.tt.HasText("星海") && h.tt.HasText("第 3 话") })
	act(func() { h.a.goTo(sectionHistory) })()
	h.until("History", func() bool { return h.a.history != nil && !h.a.history.loading && h.tt.HasText("第 2 话") })
	if h.a.history.err != nil {
		t.Fatalf("History failed: %s", h.a.history.err)
	}
}

// withPages supplies an n-page list and images per chapter in front of real Shiki, bypassing the need for a source plugin. Forward other requests to Shiki.
func withPages(t *testing.T, next http.Handler, n int) http.Handler {
	img := marginPNG(t, 60, 90, image.Rect(5, 5, 55, 85))
	list := regexp.MustCompile(`^/api/v1/chapters/(\d+)/pages$`)
	page := regexp.MustCompile(`^/api/v1/chapters/\d+/pages/\d+$`)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case list.MatchString(r.URL.Path):
			id := list.FindStringSubmatch(r.URL.Path)[1]
			pages := make([]api.Page, n)
			for i := range pages {
				pages[i] = api.Page{Index: i, URL: "/api/v1/chapters/" + id + "/pages/" + strconv.Itoa(i)}
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(pages)
		case page.MatchString(r.URL.Path):
			w.Header().Set("Content-Type", "image/png")
			w.Write(img)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// When reading on Shiki, fetch pages from the server, record progress on page turns, and mark the chapter read on advancing to the next.
func TestShikiReaderWritesProgress(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	manga, chapters := shikiChapters(t, admin)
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
	h.until("library", func() bool { return h.tt.HasText("星海") })
	h.tt.SetLocale("zh-Hans")
	h.click("星海")
	start := zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话")
	h.until("reading entry point for a single source", func() bool { return h.tt.HasText(start) })
	h.read(start)
	h.until("page loaded", func() bool { return h.tt.HasText("1 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("progress written to the server", func() bool {
		d, err := admin.Manga(context.Background(), int64(manga))
		return err == nil && slices.ContainsFunc(d.Chapters, func(c api.Chapter) bool { return c.ID == int64(chapters[0]) && c.State.LastPage == 1 })
	})
	h.click(zh.ReaderNextChapter())
	h.until("chapter 1 marked read", func() bool { return shikiRead(t, admin, manga, chapters[0]) })
}

func TestShikiIncompleteChapterPageNotice(t *testing.T) {
	for _, tc := range []struct {
		lang, prefix, want string
	}{
		{"en", "Could not load pages:", "Could not load pages: The server returned an incomplete response."},
		{"zh-Hans", "页面载入失败：", "页面载入失败：服务端返回的结果不完整"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			s := shikitest.Start(t)
			admin := s.Admin()
			s.Import(admin, shikiBook())
			_, chapters := shikiChapters(t, admin)

			h := newHarness(t, "NONE", nil, "")
			next := s.Shiki.Handler()
			pagesPath := "/api/v1/chapters/" + strconv.Itoa(chapters[0]) + "/pages"
			front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == pagesPath {
					// ChapterPages must reject a page list that skips index 1.
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `[{"index":0,"url":"/stub-page-0.png"},{"index":2,"url":"/stub-page-2.png"}]`)
					return
				}
				next.ServeHTTP(w, r)
			})))
			t.Cleanup(func() {
				s.Shiki.CloseStreams()
				front.Close()
			})
			h.url = front.URL
			h.connect()
			h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)

			h.a.shell.locale = func() string { return tc.lang }
			h.tt.SetLocale(tc.lang)
			m := locales.In(tc.lang)
			h.openReader("星海", m.DetailReadWithChapter(m.DetailReadStart(), "第 1 话"))
			h.until("chapter page load error", func() bool { return h.shownText(tc.prefix) != "" })
			if got := h.shownText(tc.prefix); got != tc.want {
				t.Errorf("page load error = %q; want %q", got, tc.want)
			}
			if h.a.screen != screenMain || h.a.detail == nil || h.a.reader != nil {
				t.Error("an incomplete page list should leave the user on the details page")
			}
		})
	}
}

// When connected to Shiki, omit unsupported settings panes such as Sync. If the remembered pane is unavailable, open the first pane.
// All remaining panes open without errors.
func TestShikiSettingsListsWhatItHas(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), shikiBook())
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.tt.HasText("星海") })
	h.a.settingsTab = "sync"
	h.click(zh.NavSettings())
	h.until("Settings page", func() bool { return h.a.section == sectionSettings && h.tt.HasText(zh.NavSettingsTabs()) })
	if h.a.shownSettingsTab().id != tabGeneral {
		t.Fatalf("The remembered Sync tab is unavailable on Shiki; showed %q instead of the fallback", h.a.shownSettingsTab().id)
	}
	if h.tt.HasText(zh.SettingsTabSync()) {
		t.Error("Shiki still lists the Sync tab")
	}
	if !h.tt.HasText(zh.SettingsTabBackup()) {
		t.Error("Shiki does not list the Backup tab")
	}
	for _, tab := range settingsTabs {
		if !tab.shown(h.a) {
			continue
		}
		label := tab.label(zh)
		h.click(label)
		h.until(label+"tab", func() bool { return h.a.shownSettingsTab().id == tab.id })
		for range 5 {
			h.settle()
		}
		for _, bad := range []string{zh.CommonRetry(), zh.ErrorNotSupported()} {
			if h.tt.HasText(bad) {
				t.Errorf("The %s tab showed unexpected %q; visible text: %q", label, bad, h.tt.Texts())
			}
		}
	}
}

// Shiki source migration always includes all supported data, so omit read and bookmark choices and download deletion. Submit just one migration request.
// Migration refreshes the target from its source, which requires a plugin. Stub the migration response in front of real Shiki.
func TestShikiMigrationLeavesTransferToServer(t *testing.T) {
	s := shikitest.Start(t)
	book := shikiBook()
	book.Sources = append(book.Sources, shikitest.Source{Name: "另一个图源", SourceID: 4343})
	book.Manga[0].Chapters[2].Read = true
	moved := book.Manga[0]
	moved.Source, moved.URL, moved.Title = 4343, "/n/star", "星海（新）"
	moved.Chapters = slices.Clone(moved.Chapters)
	for i := range moved.Chapters {
		moved.Chapters[i].URL, moved.Chapters[i].Read = "/n"+moved.Chapters[i].URL[2:], false
	}
	book.Manga = append(book.Manga, moved)
	s.Import(s.Admin(), book)
	h := newHarness(t, "NONE", nil, "")
	var mu sync.Mutex
	var sent []string
	var arrived atomic.Bool
	moving := make(chan struct{})
	finish := sync.OnceFunc(func() { close(moving) })
	defer finish()
	migrate := regexp.MustCompile(`^/api/v1/manga/\d+/migrate$`)
	detail := regexp.MustCompile(`^/api/v1/manga/\d+$`)
	refresh := regexp.MustCompile(`^/api/v1/manga/\d+/refresh$`)
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			sent = append(sent, r.Method+" "+r.URL.Path+" "+string(body))
			mu.Unlock()
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		switch {
		case migrate.MatchString(r.URL.Path):
			arrived.Store(true)
			<-moving
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(api.MigrateResult{})
		case r.Method == http.MethodGet && detail.MatchString(r.URL.Path), refresh.MatchString(r.URL.Path):
			// Only migrate to sources with installed plugins. Refreshing from the source rereads the same data.
			get := r.Clone(r.Context())
			get.Method, get.URL.Path, get.Body = http.MethodGet, strings.TrimSuffix(r.URL.Path, "/refresh"), http.NoBody
			rec := httptest.NewRecorder()
			s.Shiki.Handler().ServeHTTP(rec, get)
			var d api.MangaDetail
			if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || rec.Code != http.StatusOK {
				t.Errorf("Unexpected details: %d %s", rec.Code, rec.Body)
			}
			d.Source.Available = true
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(d)
		default:
			s.Shiki.Handler().ServeHTTP(w, r)
		}
	})))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.tt.HasText("星海") && h.tt.HasText("星海（新）") })
	var from, to *manga
	for _, m := range h.a.mangas {
		switch m.title {
		case "星海":
			from = m
		case "星海（新）":
			to = m
		}
	}
	h.a.openMigrationTo(from, to)
	h.until("migration preview", func() bool { return h.tt.HasText(zh.MigrationUiServerTransfersAll()) })
	if h.tt.HasText(zh.MigrationUiReadCount(1)) {
		t.Fatal("Shiki still offers a choice about migrating read status")
	}
	h.until("marks", func() bool { return h.a.marksReady(marks.Later) })
	h.click(zh.MigrationUiStart())
	h.until("migration request", arrived.Load)
	// A mark added while the server moves the title belongs on the new entry.
	if err := h.a.putOnShelf(shelfKey{kind: shelfLater}, []int{from.id}, true, false, func(err error) {
		if err != nil {
			t.Error(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	finish()
	h.until("migration completed", func() bool { return h.a.migration != nil && h.a.migration.phase == migrationDone })
	h.until("mark saved", func() bool { return !h.a.shelfWrites.unsent() })
	marked, err := h.a.conn.GlobalMeta(t.Context(), marks.Prefix(marks.Later))
	if err != nil || len(marked) != 1 || marked[marks.PersonalKey(marks.Later, to.id)] == "" {
		t.Errorf("Read later marks after migration = %v, %v; want only the new entry", marked, err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := "POST /api/v1/manga/" + strconv.Itoa(from.id) + `/migrate {"targetId":` + strconv.Itoa(to.id) + `,"removeOld":true}`
	if i := slices.IndexFunc(sent, func(w string) bool { return migrate.MatchString(strings.Fields(w)[1]) }); i < 0 || sent[i] != want {
		t.Fatalf("Unexpected request: %q", sent)
	}
	if slices.ContainsFunc(sent, func(w string) bool { return strings.Contains(w, "/downloads") }) {
		t.Fatalf("Migration touched downloads: %q", sent)
	}
}

// End-to-end in-process Shiki migration test verifying that the client does not prewrite or delete global meta,
// failed server migration preserves target manual NSFW "1" and leaves no orphaned marks, and retry succeeds cleanly.
func TestShikiMigrationEndToEndMarksRollbackAndRetry(t *testing.T) {
	s := shikitest.Start(t)
	book := shikiBook()
	book.Sources = append(book.Sources, shikitest.Source{Name: "另一个图源", SourceID: 4343})
	book.Manga[0].Chapters[2].Read = true
	moved := book.Manga[0]
	moved.Source, moved.URL, moved.Title, moved.Favorite = 4343, "/n/star", "星海（新）", false
	moved.Chapters = slices.Clone(moved.Chapters)
	for i := range moved.Chapters {
		moved.Chapters[i].URL, moved.Chapters[i].Read = "/n"+moved.Chapters[i].URL[2:], false
	}
	book.Manga = append(book.Manga, moved)
	s.Import(s.Admin(), book)

	admin := s.Admin()
	lib, err := admin.Library(t.Context())
	if err != nil || len(lib.Entries) != 1 {
		t.Fatalf("Unexpected initial Shiki library: %+v, %v", lib, err)
	}
	fromID := int(lib.Entries[0].Manga.ID)
	toID := fromID + 1
	d, err := admin.Manga(t.Context(), int64(toID))
	if err != nil || d.Manga.Title != "星海（新）" || d.InLibrary {
		t.Fatalf("Unexpected target manga %d: %+v, %v", toID, d, err)
	}

	h := newHarness(t, "NONE", nil, "")
	var failMigrate atomic.Bool
	failMigrate.Store(true)
	var recordMeta atomic.Bool
	var mu sync.Mutex
	var metaWrites []string
	var migrateCalls atomic.Int32
	migrate := regexp.MustCompile(`^/api/v1/manga/\d+/migrate$`)
	detail := regexp.MustCompile(`^/api/v1/manga/\d+$`)
	refresh := regexp.MustCompile(`^/api/v1/manga/\d+/refresh$`)
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if recordMeta.Load() && r.Method != http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/meta") {
			mu.Lock()
			metaWrites = append(metaWrites, r.Method+" "+r.URL.Path)
			mu.Unlock()
		}
		switch {
		case migrate.MatchString(r.URL.Path):
			migrateCalls.Add(1)
			if failMigrate.Load() {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":"simulated migration failure"}`)
				return
			}
			// Simulate Shiki's server-side atomic MigrateManga transaction: move library membership and migrate marks
			// while keeping target manual NSFW "1" and source NSFW "0".
			if err := admin.AddToLibrary(r.Context(), int64(toID)); err != nil {
				t.Errorf("server add target: %v", err)
			}
			if err := admin.RemoveFromLibrary(r.Context(), int64(fromID)); err != nil {
				t.Errorf("server remove source: %v", err)
			}
			for key, val := range map[string]string{
				marks.PersonalKey(marks.Later, toID):    "1000",
				marks.PersonalKey(marks.Favorite, toID): "1000",
				marks.PersonalKey(marks.Tags, toID):     `{"add":["Action"],"hide":[]}`,
			} {
				if err := admin.SetMeta(r.Context(), api.MetaEntry{MetaKey: api.MetaKey{Scope: "global", Key: key}, Value: val}); err != nil {
					t.Errorf("server set migrated meta %s: %v", key, err)
				}
			}
			for _, feature := range []string{marks.Later, marks.Favorite, marks.Tags} {
				if err := admin.DeleteMeta(r.Context(), api.MetaKey{Scope: "global", Key: marks.PersonalKey(feature, fromID)}); err != nil {
					t.Errorf("server clean source meta %s: %v", feature, err)
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.MigrateResult{MangaID: int64(fromID), TargetID: int64(toID), Matched: 3, MarkedRead: 1})
		case r.Method == http.MethodGet && detail.MatchString(r.URL.Path), refresh.MatchString(r.URL.Path):
			// Mark imported fictional sources as available so migration validation accepts them.
			get := r.Clone(r.Context())
			get.Method, get.URL.Path, get.Body = http.MethodGet, strings.TrimSuffix(r.URL.Path, "/refresh"), http.NoBody
			rec := httptest.NewRecorder()
			s.Shiki.Handler().ServeHTTP(rec, get)
			var md api.MangaDetail
			if err := json.Unmarshal(rec.Body.Bytes(), &md); err != nil || rec.Code != http.StatusOK {
				t.Errorf("Unexpected details: %d %s", rec.Code, rec.Body)
			}
			md.Source.Available = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(md)
		default:
			s.Shiki.Handler().ServeHTTP(w, r)
		}
	})))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.a.mangaByID(fromID) != nil })

	// Seed source marks (later, favorite, tags, nsfw="0") and target manual nsfw="1".
	if err := h.a.conn.SetGlobalMeta(t.Context(), []backend.MetaEntry{
		{Key: marks.PersonalKey(marks.Later, fromID), Value: "1000"},
		{Key: marks.PersonalKey(marks.Favorite, fromID), Value: "1000"},
		{Key: marks.PersonalKey(marks.Tags, fromID), Value: `{"add":["Action"],"hide":[]}`},
		{Key: marks.PersonalKey(marks.NSFW, fromID), Value: "0"},
		{Key: marks.PersonalKey(marks.NSFW, toID), Value: "1"},
	}); err != nil {
		t.Fatalf("seed marks: %v", err)
	}

	// Verify preview sheet hides later/favorite chips even when source has both marks.
	from := h.a.mangaByID(fromID)
	to := h.a.mangaRef(toID, "星海（新）", "")
	h.a.openMigrationTo(from, to)
	h.until("migration preview", func() bool {
		return h.a.migration != nil && h.a.migration.phase == migrationReady && h.tt.HasText(zh.MigrationUiServerTransfersAll())
	})
	if dialog := migrationDialogTexts(h.tt); slices.Contains(dialog, zh.MigrationUiReadLater()) || slices.Contains(dialog, zh.MigrationUiFavorite()) {
		t.Fatalf("Shiki preview should hide later/favorite chips; dialog=%q", dialog)
	}

	// Attempt 1: server returns 400 Bad Request; client must not write meta and target must stay intact.
	recordMeta.Store(true)
	h.click(zh.MigrationUiStart())
	h.until("failed migration", func() bool {
		return h.a.migration != nil && h.a.migration.phase == migrationFailed && !h.a.migrationActive()
	})
	mu.Lock()
	gotMetaWrites := slices.Clone(metaWrites)
	mu.Unlock()
	if len(gotMetaWrites) != 0 {
		t.Fatalf("failed Shiki migration issued client meta writes: %v", gotMetaWrites)
	}
	if h.a.migration.sourceRemoved || len(h.a.migration.cleanupKeys) != 0 {
		t.Fatalf("failed Shiki migration recorded unexpected recovery state: sourceRemoved=%t cleanupKeys=%v",
			h.a.migration.sourceRemoved, h.a.migration.cleanupKeys)
	}

	afterFailTarget, err := admin.Manga(t.Context(), int64(toID))
	if err != nil || afterFailTarget.InLibrary {
		t.Fatalf("target should remain out of library after failed migration: inLibrary=%t err=%v", afterFailTarget.InLibrary, err)
	}
	nsfwMeta, err := h.a.conn.GlobalMeta(t.Context(), marks.Prefix(marks.NSFW))
	if err != nil || nsfwMeta[marks.PersonalKey(marks.NSFW, toID)] != "1" {
		t.Fatalf("target manual NSFW 1 was corrupted after failed migration: %v (err=%v)", nsfwMeta, err)
	}
	for _, feature := range []string{marks.Later, marks.Favorite, marks.Tags} {
		got, err := h.a.conn.GlobalMeta(t.Context(), marks.Prefix(feature))
		if err != nil {
			t.Fatalf("read %s marks: %v", feature, err)
		}
		if _, leaked := got[marks.PersonalKey(feature, toID)]; leaked {
			t.Fatalf("failed Shiki migration left orphaned %s mark on target: %v", feature, got)
		}
	}

	// Attempt 2: retry must re-run Migrate directly (not cleanup) without client meta writes.
	failMigrate.Store(false)
	h.click(zh.CommonRetry())
	h.until("retry preview ready", func() bool {
		return h.a.migration != nil && h.a.migration.phase == migrationReady
	})
	h.click(zh.MigrationUiStart())
	h.until("retry migration completed", func() bool {
		return h.a.migration != nil && h.a.migration.phase == migrationDone && !h.a.migrationActive()
	})
	h.until("marks reloaded", func() bool {
		return h.a.markTimes(marks.Later)[toID] > 0 && h.a.markTimes(marks.Favorite)[toID] > 0
	})
	if migrateCalls.Load() != 2 {
		t.Fatalf("expected 2 migrate requests across failure + retry; got %d", migrateCalls.Load())
	}
	mu.Lock()
	gotMetaWrites = slices.Clone(metaWrites)
	mu.Unlock()
	if len(gotMetaWrites) != 0 {
		t.Fatalf("successful Shiki migration issued client meta writes: %v", gotMetaWrites)
	}

	// Verify final state: target in library with migrated marks & NSFW "1", source removed with NSFW "0" kept.
	finalFrom, err := admin.Manga(t.Context(), int64(fromID))
	if err != nil || finalFrom.InLibrary {
		t.Fatalf("source should be removed from library: inLibrary=%t err=%v", finalFrom.InLibrary, err)
	}
	finalTo, err := admin.Manga(t.Context(), int64(toID))
	if err != nil || !finalTo.InLibrary {
		t.Fatalf("target should be in library: inLibrary=%t err=%v", finalTo.InLibrary, err)
	}
	nsfwMeta, err = h.a.conn.GlobalMeta(t.Context(), marks.Prefix(marks.NSFW))
	if err != nil || nsfwMeta[marks.PersonalKey(marks.NSFW, toID)] != "1" || nsfwMeta[marks.PersonalKey(marks.NSFW, fromID)] != "0" {
		t.Fatalf("unexpected NSFW marks after migration: %v (err=%v)", nsfwMeta, err)
	}
	for _, feature := range []string{marks.Later, marks.Favorite, marks.Tags} {
		got, err := h.a.conn.GlobalMeta(t.Context(), marks.Prefix(feature))
		if err != nil {
			t.Fatalf("read %s marks: %v", feature, err)
		}
		if got[marks.PersonalKey(feature, toID)] == "" {
			t.Fatalf("expected %s mark migrated to target %d: %v", feature, toID, got)
		}
		if _, stale := got[marks.PersonalKey(feature, fromID)]; stale {
			t.Fatalf("expected server to clean source %s mark on %d: %v", feature, fromID, got)
		}
	}
}

var (
	migrationPluginOnce sync.Once
	migrationPluginWasm []byte
	migrationPluginErr  error
)

// fictionalMigrationPluginWasm builds a minimal pure-stdlib wasip1 plugin once per test binary
// so real Shiki POST /api/v1/manga/{id}/migrate can refresh the target source and execute its
// real MigrateManga + migrateLegacyWorkMarks SQLite transaction without any /migrate stub.
func fictionalMigrationPluginWasm(t *testing.T) []byte {
	t.Helper()
	migrationPluginOnce.Do(func() {
		const src = `package main

import (
	"encoding/json"
	"unsafe"
)

var allocs = map[uint32][]byte{}

//go:wasmexport shiki_abi
func shikiABI() uint32 { return 1 }

//go:wasmexport shiki_alloc
func shikiAlloc(n uint32) uint32 {
	if n == 0 {
		n = 1
	}
	b := make([]byte, n)
	p := uint32(uintptr(unsafe.Pointer(&b[0])))
	allocs[p] = b
	return p
}

//go:wasmexport shiki_free
func shikiFree(p uint32) { delete(allocs, p) }

//go:wasmexport shiki_call
func shikiCall(p, n uint32) uint64 {
	raw := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(p))), n)
	var req struct {
		Method string ` + "`json:\"method\"`" + `
	}
	_ = json.Unmarshal(raw, &req)
	var out string
	switch req.Method {
	case "manifest":
		out = ` + "`{\"result\":{\"abi\":1,\"id\":\"fiction.mig\",\"version\":\"1.0.0\",\"sources\":[{\"key\":\"dest\",\"name\":\"虚构目标源\",\"lang\":\"zh\"}]}}`" + `
	case "popular":
		out = ` + "`{\"result\":{\"manga\":[{\"url\":\"/n/star\",\"title\":\"星海（新）\"}],\"hasNext\":false}}`" + `
	case "details":
		out = ` + "`{\"result\":{\"url\":\"/n/star\",\"title\":\"星海（新）\"}}`" + `
	case "chapters":
		out = ` + "`{\"result\":[{\"url\":\"/n/star/3\",\"name\":\"第 3 话\",\"number\":3},{\"url\":\"/n/star/2\",\"name\":\"第 2 话\",\"number\":2},{\"url\":\"/n/star/1\",\"name\":\"第 1 话\",\"number\":1}]}`" + `
	default:
		out = ` + "`{\"error\":{\"code\":\"unsupported\",\"message\":\"unsupported\"}}`" + `
	}
	b := []byte(out)
	rp := shikiAlloc(uint32(len(b)))
	copy(allocs[rp], b)
	return (uint64(rp) << 32) | uint64(len(b))
}

func main() {}
`
		dir, err := os.MkdirTemp("", "sukimi-mig-plugin-*")
		if err != nil {
			migrationPluginErr = err
			return
		}
		defer os.RemoveAll(dir)
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fictionmig\n\ngo 1.24\n"), 0o644); err != nil {
			migrationPluginErr = err
			return
		}
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
			migrationPluginErr = err
			return
		}
		outPath := filepath.Join(dir, "plugin.wasm")
		cmd := exec.Command("go", "build", "-buildvcs=false", "-buildmode=c-shared", "-o", outPath, ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
		if output, err := cmd.CombinedOutput(); err != nil {
			migrationPluginErr = err
			_ = output
			return
		}
		migrationPluginWasm, migrationPluginErr = os.ReadFile(outPath)
	})
	if migrationPluginErr != nil {
		t.Fatalf("build fictional migration plugin: %v", migrationPluginErr)
	}
	return migrationPluginWasm
}

func startRealMigrationShiki(t *testing.T) (*shikitest.Server, int, int) {
	t.Helper()
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	lib, err := admin.Library(t.Context())
	if err != nil || len(lib.Entries) != 1 {
		t.Fatalf("Unexpected initial Shiki library: %+v, %v", lib, err)
	}
	fromID := int(lib.Entries[0].Manga.ID)
	if _, err := admin.UploadPlugin(t.Context(), fictionalMigrationPluginWasm(t)); err != nil {
		t.Fatalf("UploadPlugin: %v", err)
	}
	sources, err := admin.Sources(t.Context())
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}
	var pluginSourceID int64
	for _, src := range sources {
		if src.Kind == "plugin" && src.Available {
			pluginSourceID = src.ID
			break
		}
	}
	if pluginSourceID == 0 {
		t.Fatalf("no available plugin source found in %+v", sources)
	}
	page, err := admin.Browse(t.Context(), pluginSourceID, api.BrowseRequest{Listing: "popular", Page: 1})
	if err != nil || len(page.Manga) == 0 {
		t.Fatalf("Browse plugin source: items=%d err=%v", len(page.Manga), err)
	}
	return s, fromID, int(page.Manga[0].ID)
}

func migrationDialogTexts(tt *ui.Tester) []string {
	texts := tt.Texts()
	if i := slices.Index(texts, zh.MigrationUiTitle()); i >= 0 {
		return texts[i:]
	}
	return texts
}

// End-to-end test against real Shiki MigrateManga (no /migrate stub) proving that when source has
// manual NSFW "1" and target has no marks, Shiki's migrateLegacyWorkMarks transfers NSFW "1" to target
// while the client issues zero meta writes.
func TestShikiMigrationEndToEndServerTransfersNSFW(t *testing.T) {
	heavyTest(t)
	s, fromID, toID := startRealMigrationShiki(t)

	h := newHarness(t, "NONE", nil, "")
	var recordMeta atomic.Bool
	var mu sync.Mutex
	var metaWrites []string
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if recordMeta.Load() && r.Method != http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/meta") {
			mu.Lock()
			metaWrites = append(metaWrites, r.Method+" "+r.URL.Path)
			mu.Unlock()
		}
		s.Shiki.Handler().ServeHTTP(w, r)
	})))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.a.mangaByID(fromID) != nil })

	// Source has NSFW "1" plus later/favorite/tags; target has no marks at all.
	if err := h.a.conn.SetGlobalMeta(t.Context(), []backend.MetaEntry{
		{Key: marks.PersonalKey(marks.NSFW, fromID), Value: "1"},
		{Key: marks.PersonalKey(marks.Later, fromID), Value: "1000"},
		{Key: marks.PersonalKey(marks.Favorite, fromID), Value: "1000"},
		{Key: marks.PersonalKey(marks.Tags, fromID), Value: `{"add":["Action"],"hide":[]}`},
	}); err != nil {
		t.Fatalf("seed marks: %v", err)
	}

	from := h.a.mangaByID(fromID)
	to := h.a.mangaRef(toID, "星海（新）", "")
	h.a.openMigrationTo(from, to)
	h.until("migration preview", func() bool {
		return h.a.migration != nil && h.a.migration.phase == migrationReady && h.tt.HasText(zh.MigrationUiServerTransfersAll())
	})
	if dialog := migrationDialogTexts(h.tt); slices.Contains(dialog, zh.MigrationUiReadLater()) || slices.Contains(dialog, zh.MigrationUiFavorite()) {
		t.Fatalf("Shiki preview should hide later/favorite chips; dialog=%q", dialog)
	}

	recordMeta.Store(true)
	h.click(zh.MigrationUiStart())
	h.until("migration completed", func() bool {
		return h.a.migration != nil && h.a.migration.phase == migrationDone && !h.a.migrationActive()
	})

	mu.Lock()
	gotMetaWrites := slices.Clone(metaWrites)
	mu.Unlock()
	if len(gotMetaWrites) != 0 {
		t.Fatalf("Shiki migration issued unexpected client meta writes: %v", gotMetaWrites)
	}

	nsfwMeta, err := h.a.conn.GlobalMeta(t.Context(), marks.Prefix(marks.NSFW))
	if err != nil {
		t.Fatalf("read NSFW marks: %v", err)
	}
	if got := nsfwMeta[marks.PersonalKey(marks.NSFW, toID)]; got != "1" {
		t.Fatalf("target NSFW after real Shiki migration = %q, want \"1\" (all=%v)", got, nsfwMeta)
	}
	for _, feature := range []string{marks.Later, marks.Favorite, marks.Tags} {
		got, err := h.a.conn.GlobalMeta(t.Context(), marks.Prefix(feature))
		if err != nil {
			t.Fatalf("read %s marks: %v", feature, err)
		}
		if got[marks.PersonalKey(feature, toID)] == "" {
			t.Fatalf("expected real Shiki to migrate %s mark to target %d: %v", feature, toID, got)
		}
		if _, stale := got[marks.PersonalKey(feature, fromID)]; stale {
			t.Fatalf("expected real Shiki to clean source %s mark on %d: %v", feature, fromID, got)
		}
	}
}

func TestShikiMigrationAPILevel24And25(t *testing.T) {
	heavyTest(t)
	t.Run("level 24 uses client mark writes and shows toggles", func(t *testing.T) {
		s := shikitest.Start(t)
		book := shikiBook()
		book.Sources = append(book.Sources, shikitest.Source{Name: "另一个图源", SourceID: 4343})
		moved := book.Manga[0]
		moved.Source, moved.URL, moved.Title, moved.Favorite = 4343, "/n/star", "星海（旧服目标）", false
		moved.Chapters = slices.Clone(moved.Chapters)
		for i := range moved.Chapters {
			moved.Chapters[i].URL = "/n" + moved.Chapters[i].URL[2:]
		}
		book.Manga = append(book.Manga, moved)
		s.Import(s.Admin(), book)

		admin := s.Admin()
		lib, err := admin.Library(t.Context())
		if err != nil || len(lib.Entries) != 1 {
			t.Fatalf("Unexpected initial Shiki library: %+v, %v", lib, err)
		}
		fromID := int(lib.Entries[0].Manga.ID)
		toID := fromID + 1

		h := newHarness(t, "NONE", nil, "")
		var recordMeta atomic.Bool
		var mu sync.Mutex
		var metaWrites []string
		migrate := regexp.MustCompile(`^/api/v1/manga/\d+/migrate$`)
		detail := regexp.MustCompile(`^/api/v1/manga/\d+$`)
		refresh := regexp.MustCompile(`^/api/v1/manga/\d+/refresh$`)
		front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if recordMeta.Load() && r.Method != http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/meta") {
				mu.Lock()
				metaWrites = append(metaWrites, r.Method+" "+r.URL.Path)
				mu.Unlock()
			}
			switch {
			case r.URL.Path == "/api/v1/info":
				rec := httptest.NewRecorder()
				s.Shiki.Handler().ServeHTTP(rec, r)
				var info api.ServerInfo
				_ = json.Unmarshal(rec.Body.Bytes(), &info)
				info.APILevel = 24
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(info)
			case migrate.MatchString(r.URL.Path):
				// Simulate an older level-24 Shiki server that moves library membership without migrating marks.
				if err := admin.AddToLibrary(r.Context(), int64(toID)); err != nil {
					t.Errorf("server add target: %v", err)
				}
				if err := admin.RemoveFromLibrary(r.Context(), int64(fromID)); err != nil {
					t.Errorf("server remove source: %v", err)
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(api.MigrateResult{MangaID: int64(fromID), TargetID: int64(toID), Matched: 3})
			case r.Method == http.MethodGet && detail.MatchString(r.URL.Path), refresh.MatchString(r.URL.Path):
				get := r.Clone(r.Context())
				get.Method, get.URL.Path, get.Body = http.MethodGet, strings.TrimSuffix(r.URL.Path, "/refresh"), http.NoBody
				rec := httptest.NewRecorder()
				s.Shiki.Handler().ServeHTTP(rec, get)
				var md api.MangaDetail
				if err := json.Unmarshal(rec.Body.Bytes(), &md); err != nil || rec.Code != http.StatusOK {
					t.Errorf("Unexpected details: %d %s", rec.Code, rec.Body)
				}
				md.Source.Available = true
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(md)
			default:
				s.Shiki.Handler().ServeHTTP(w, r)
			}
		})))
		t.Cleanup(func() {
			s.Shiki.CloseStreams()
			front.Close()
		})
		h.url = front.URL
		h.connect()
		h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
		h.until("library", func() bool { return h.a.mangaByID(fromID) != nil })

		if err := h.a.conn.SetGlobalMeta(t.Context(), []backend.MetaEntry{
			{Key: marks.PersonalKey(marks.Later, fromID), Value: "1000"},
			{Key: marks.PersonalKey(marks.Favorite, fromID), Value: "1000"},
			{Key: marks.PersonalKey(marks.Tags, fromID), Value: `{"add":["Action"],"hide":[]}`},
			{Key: marks.PersonalKey(marks.NSFW, fromID), Value: "1"},
		}); err != nil {
			t.Fatalf("seed marks: %v", err)
		}

		from := h.a.mangaByID(fromID)
		to := h.a.mangaRef(toID, "星海（旧服目标）", "")
		h.a.openMigrationTo(from, to)
		h.until("migration preview", func() bool {
			return h.a.migration != nil && h.a.migration.phase == migrationReady && h.tt.HasText(zh.MigrationUiServerTransfersCore())
		})
		if !h.tt.HasText(zh.MigrationUiReadLater()) || !h.tt.HasText(zh.MigrationUiFavorite()) {
			t.Fatalf("API level 24 preview should show Read Later and Favorite toggles; texts=%q", h.tt.Texts())
		}

		recordMeta.Store(true)
		h.click(zh.MigrationUiStart())
		h.until("migration completed", func() bool {
			return h.a.migration != nil && h.a.migration.phase == migrationDone && !h.a.migrationActive()
		})

		mu.Lock()
		gotMetaWrites := slices.Clone(metaWrites)
		mu.Unlock()
		if len(gotMetaWrites) == 0 {
			t.Fatal("API level 24 migration should issue client meta writes and cleanup")
		}
		nsfwMeta, err := h.a.conn.GlobalMeta(t.Context(), marks.Prefix(marks.NSFW))
		if err != nil || nsfwMeta[marks.PersonalKey(marks.NSFW, toID)] != "1" {
			t.Fatalf("API level 24 target NSFW = %v (err=%v); want \"1\"", nsfwMeta, err)
		}
		for _, feature := range []string{marks.Later, marks.Favorite, marks.Tags} {
			got, err := h.a.conn.GlobalMeta(t.Context(), marks.Prefix(feature))
			if err != nil {
				t.Fatalf("read %s marks: %v", feature, err)
			}
			if got[marks.PersonalKey(feature, toID)] == "" {
				t.Fatalf("API level 24 client should write %s mark to target %d: %v", feature, toID, got)
			}
			if _, stale := got[marks.PersonalKey(feature, fromID)]; stale {
				t.Fatalf("API level 24 client should clean source %s mark on %d: %v", feature, fromID, got)
			}
		}
	})

	t.Run("level 25 skips client mark writes and hides toggles", func(t *testing.T) {
		s, fromID, toID := startRealMigrationShiki(t)

		h := newHarness(t, "NONE", nil, "")
		var recordMeta atomic.Bool
		var mu sync.Mutex
		var metaWrites []string
		front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if recordMeta.Load() && r.Method != http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/meta") {
				mu.Lock()
				metaWrites = append(metaWrites, r.Method+" "+r.URL.Path)
				mu.Unlock()
			}
			if r.URL.Path == "/api/v1/info" {
				rec := httptest.NewRecorder()
				s.Shiki.Handler().ServeHTTP(rec, r)
				var info api.ServerInfo
				_ = json.Unmarshal(rec.Body.Bytes(), &info)
				info.APILevel = 25
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(info)
				return
			}
			s.Shiki.Handler().ServeHTTP(w, r)
		})))
		t.Cleanup(func() {
			s.Shiki.CloseStreams()
			front.Close()
		})
		h.url = front.URL
		h.connect()
		h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
		h.until("library", func() bool { return h.a.mangaByID(fromID) != nil })

		if err := h.a.conn.SetGlobalMeta(t.Context(), []backend.MetaEntry{
			{Key: marks.PersonalKey(marks.Later, fromID), Value: "1000"},
			{Key: marks.PersonalKey(marks.Favorite, fromID), Value: "1000"},
			{Key: marks.PersonalKey(marks.Tags, fromID), Value: `{"add":["Action"],"hide":[]}`},
			{Key: marks.PersonalKey(marks.NSFW, fromID), Value: "1"},
		}); err != nil {
			t.Fatalf("seed marks: %v", err)
		}

		from := h.a.mangaByID(fromID)
		to := h.a.mangaRef(toID, "星海（新）", "")
		h.a.openMigrationTo(from, to)
		h.until("migration preview", func() bool {
			return h.a.migration != nil && h.a.migration.phase == migrationReady && h.tt.HasText(zh.MigrationUiServerTransfersAll())
		})
		if dialog := migrationDialogTexts(h.tt); slices.Contains(dialog, zh.MigrationUiReadLater()) || slices.Contains(dialog, zh.MigrationUiFavorite()) {
			t.Fatalf("API level 25 preview should hide Read Later and Favorite toggles; dialog=%q", dialog)
		}

		recordMeta.Store(true)
		h.click(zh.MigrationUiStart())
		h.until("migration completed", func() bool {
			return h.a.migration != nil && h.a.migration.phase == migrationDone && !h.a.migrationActive()
		})

		mu.Lock()
		gotMetaWrites := slices.Clone(metaWrites)
		mu.Unlock()
		if len(gotMetaWrites) != 0 {
			t.Fatalf("API level 25 migration issued unexpected client meta writes: %v", gotMetaWrites)
		}
		nsfwMeta, err := h.a.conn.GlobalMeta(t.Context(), marks.Prefix(marks.NSFW))
		if err != nil || nsfwMeta[marks.PersonalKey(marks.NSFW, toID)] != "1" {
			t.Fatalf("API level 25 target NSFW = %v (err=%v); want \"1\"", nsfwMeta, err)
		}
		for _, feature := range []string{marks.Later, marks.Favorite, marks.Tags} {
			got, err := h.a.conn.GlobalMeta(t.Context(), marks.Prefix(feature))
			if err != nil {
				t.Fatalf("read %s marks: %v", feature, err)
			}
			if got[marks.PersonalKey(feature, toID)] == "" {
				t.Fatalf("API level 25 server should migrate %s mark to target %d: %v", feature, toID, got)
			}
			if _, stale := got[marks.PersonalKey(feature, fromID)]; stale {
				t.Fatalf("API level 25 server should clean source %s mark on %d: %v", feature, fromID, got)
			}
		}
	})
}

// shikiRepos provides stub responses for Shiki repositories. Real Shiki adds repositories by fetching a signed index over HTTPS,
// so intercept /api/v1/repos and extension installs in front of it.
type shikiRepos struct {
	mu      sync.Mutex
	level   int // Zero uses the real server's value.
	sent    []string
	repos   []api.Repo
	noKey   bool           // Without a public key, report that the key could not be fetched.
	changed *api.KeyChange // Refresh and install both report key rotation.
}

func (f *shikiRepos) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sent)
}

func (f *shikiRepos) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func shikiRepoHarness(t *testing.T, f *shikiRepos) *harness {
	t.Helper()
	s := shikitest.Start(t)
	h := newHarness(t, "NONE", nil, "")
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Lock only intercepted routes. Forwarded routes include the long-lived event stream.
		if p := r.URL.Path; p == "/api/v1/info" || strings.HasPrefix(p, "/api/v1/repos") || p == "/api/v1/plugins" {
			f.mu.Lock()
			defer f.mu.Unlock()
		}
		reply := func(status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(v)
		}
		record := func() {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			f.sent = append(f.sent, r.Method+" "+r.URL.Path+" "+strings.TrimSpace(string(body)))
		}
		keyChanged := func() {
			reply(http.StatusConflict, api.Error{Code: api.CodeKeyChanged, Message: "the key changed", KeyChange: f.changed})
		}
		switch {
		case r.URL.Path == "/api/v1/info" && f.level != 0:
			rec := httptest.NewRecorder()
			s.Shiki.Handler().ServeHTTP(rec, r)
			var info api.ServerInfo
			if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
				t.Error(err)
			}
			info.APILevel = f.level
			reply(http.StatusOK, info)
		case r.URL.Path == "/api/v1/repos" && r.Method == http.MethodGet:
			reply(http.StatusOK, append([]api.Repo{}, f.repos...))
		case r.URL.Path == "/api/v1/repos":
			record()
			var req api.AddRepoRequest
			_, body, _ := strings.Cut(f.sent[len(f.sent)-1], "/api/v1/repos ")
			if err := json.Unmarshal([]byte(body), &req); err != nil {
				t.Error(err)
			}
			if req.PublicKey == "" && f.noKey {
				reply(http.StatusBadRequest, api.Error{Code: api.CodeNoPublicKey, Message: "no public key to discover"})
				return
			}
			repo := api.Repo{ID: int64(len(f.repos) + 1), URL: req.URL, Name: "虚构插件仓库", PublicKey: "ed25519:旧", Fingerprint: "SHA256:虚构旧指纹",
				Plugins: []api.RepoPlugin{{ID: "fiction.star", Version: "1.0.0", Sources: []api.PluginSource{{Key: "star", Name: "星海书屋", Lang: "zh"}}}}}
			f.repos = append(f.repos, repo)
			reply(http.StatusCreated, repo)
		case r.URL.Path == "/api/v1/repos/1/refresh", r.URL.Path == "/api/v1/plugins" && r.Method == http.MethodPost:
			record()
			if f.changed != nil {
				keyChanged()
				return
			}
			reply(http.StatusOK, f.repos[0])
		case r.URL.Path == "/api/v1/repos/1/key":
			record()
			f.repos[0].PublicKey, f.repos[0].Fingerprint = f.changed.NewPublicKey, f.changed.NewFingerprint
			f.changed = nil
			reply(http.StatusOK, f.repos[0])
		default:
			s.Shiki.Handler().ServeHTTP(w, r)
		}
	})))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, "sources")
	h.until("repository list", func() bool { return h.tt.HasText(zh.SettingsNoExtensionStores()) })
	return h
}

const shikiIndexURL = "https://plugins.example.test/index.json"

// By default, enter only the URL; the server fetches the public key. If fetching fails, show the public key field and send any manually entered key.
func TestShikiAddsRepositoryByURL(t *testing.T) {
	f := &shikiRepos{noKey: true}
	h := shikiRepoHarness(t, f)
	if h.tt.HasText(zh.SettingsExtensionStoreKey()) || !h.tt.HasText(zh.SettingsExtensionStoreKeyAuto()) {
		t.Fatal("The public-key field was shown by default, or first-time trust of the repository's public key was not explained")
	}
	h.typeInto(zh.SettingsExtensionStoreAddress(), shikiIndexURL)
	h.click(zh.SettingsActionAdd())
	h.until("public key input expanded", func() bool { return h.tt.HasText(zh.SettingsExtensionStoreKeyOptional()) })
	if !h.tt.HasText(zh.SettingsExtensionAddFailed(zh.ErrorStoreNoKey())) {
		t.Fatalf("Missing explanation that the public key could not be fetched: %q", h.tt.Texts())
	}
	h.typeInto(zh.SettingsExtensionStoreKey(), "  ed25519:虚构公钥 ")
	h.click(zh.SettingsActionAdd())
	h.until("added", func() bool {
		return h.tt.HasText("虚构插件仓库") && h.a.drafts.repo == "" && h.a.drafts.repoKey == "" &&
			h.tt.HasText(zh.SettingsExtensionStoreFingerprint("SHA256:虚构旧指纹"))
	})
	want := []string{
		`POST /api/v1/repos {"url":"` + shikiIndexURL + `"}`,
		`POST /api/v1/repos {"url":"` + shikiIndexURL + `","publicKey":"ed25519:虚构公钥"}`,
	}
	if got := f.requests(); !slices.Equal(got, want) {
		t.Fatalf("Unexpected add-repository request: %q", got)
	}
}

// If a repository rotates its public key, show both fingerprints in the repository row after refresh and replace the key only on confirmation. The same applies during install.
func TestShikiRepositoryKeyChange(t *testing.T) {
	f := &shikiRepos{}
	h := shikiRepoHarness(t, f)
	h.typeInto(zh.SettingsExtensionStoreAddress(), shikiIndexURL)
	h.click(zh.SettingsActionAdd())
	h.until("added", func() bool { return h.tt.HasText("虚构插件仓库") })
	change := &api.KeyChange{RepoID: 1, PublicKey: "ed25519:旧", Fingerprint: "SHA256:虚构旧指纹",
		NewPublicKey: "ed25519:新", NewFingerprint: "SHA256:虚构新指纹"}
	f.set(func() { f.changed = change })
	// Every change reloads the extension list, which disables these buttons until it is back.
	press := func(label string) {
		t.Helper()
		h.until("repository buttons enabled", func() bool { return !h.a.extensionBusy() && !h.a.extensionStores.state.loading })
		h.click(label)
	}
	refresh := zh.SettingsExtensionStoreRefreshTooltip("虚构插件仓库")
	asked := func() bool {
		return h.tt.HasText(zh.SettingsExtensionKeyPinned("SHA256:虚构旧指纹")) &&
			h.tt.HasText(zh.SettingsExtensionKeyPublished("SHA256:虚构新指纹"))
	}
	press(refresh)
	h.until("key change confirmation", asked)
	h.click(zh.CommonCancel())
	h.until("cancellation", func() bool { return h.tt.HasText(zh.SettingsExtensionStoreFingerprint("SHA256:虚构旧指纹")) })
	writes := len(f.requests())
	press(refresh)
	h.until("key change reconfirmation", asked)
	h.settle() // Outlast the repeated-click guard.
	press(zh.SettingsExtensionKeyTrust())
	h.until("key replaced", func() bool { return h.tt.HasText(zh.SettingsExtensionStoreFingerprint("SHA256:虚构新指纹")) })
	want := []string{"POST /api/v1/repos/1/refresh ", `PUT /api/v1/repos/1/key {"publicKey":"ed25519:新","replaces":"ed25519:旧"}`}
	got := f.requests()[writes:]
	if len(got) != 2 || !strings.HasPrefix(got[0], "POST /api/v1/repos/1/refresh") || got[1] != want[1] {
		t.Fatalf("Unexpected request: %q", got)
	}

	f.set(func() {
		change.PublicKey, change.Fingerprint = "ed25519:新", "SHA256:虚构新指纹"
		change.NewPublicKey, change.NewFingerprint = "ed25519:更新", "SHA256:虚构更新指纹"
		f.changed = change
	})
	h.post(func() { h.a.section = sectionBrowse })
	// Start the install in the same callback that sees the list unlocked: a queued reload could lock it again before a posted call runs.
	h.until("install started", func() bool {
		if h.a.browse == nil || !h.a.browse.extState.loaded || len(h.a.browse.exts) != 1 || h.a.extensionLocked() {
			return false
		}
		act(func() { h.a.changeExtension(h.a.browse.exts[0], extensionInstall) })()
		return true
	})
	h.until("install failure mentioning the key change", func() bool {
		return strings.Contains(h.a.browse.actionStatus.text(zh), zh.ErrorStoreKeyChanged())
	})
	openSettingsTab(h, "sources")
	h.until("confirmation request in Settings", func() bool { return h.tt.HasText(zh.SettingsExtensionKeyPublished("SHA256:虚构更新指纹")) })
}

// Older servers cannot fetch the public key themselves. Require both fields and do not send without a key.
func TestShikiOlderServerRequiresRepositoryKey(t *testing.T) {
	f := &shikiRepos{level: 9}
	h := shikiRepoHarness(t, f)
	if h.tt.HasText(zh.SettingsExtensionStoreKeyByHand()) {
		t.Fatal("The public key could still be omitted on an older server")
	}
	h.typeInto(zh.SettingsExtensionStoreAddress(), shikiIndexURL)
	h.click(zh.SettingsActionAdd())
	h.settle()
	if got := f.requests(); len(got) != 0 {
		t.Fatalf("Sent %q without entering the public key", got)
	}
	h.typeInto(zh.SettingsExtensionStoreKey(), "ed25519:虚构公钥")
	h.click(zh.SettingsActionAdd())
	h.until("added", func() bool { return h.tt.HasText("虚构插件仓库") })
}

// Hide admin-only features like extensions and source settings for regular Shiki users, and do not fetch extensions for them. Admins retain access.
func TestShikiHidesAdminOnlyActionsForUsers(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), shikiBook())
	s.AddUser("reader", "reader-password")
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin("reader", "reader-password")
	h.until("library", func() bool { return h.a.screen == screenMain })
	if h.a.admin() {
		t.Fatal("A regular user was treated as an administrator")
	}
	h.post(func() { h.a.section = sectionBrowse })
	h.until("source list", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	h.settle()
	if b := h.a.browse; b.extState.loading || b.extState.loaded || b.extState.err != nil {
		t.Fatal("The extension list was fetched for a regular user")
	}
	if slices.Contains(h.tt.Texts(), zh.BrowseExtensionsTab(0)) {
		t.Fatal("A regular user could see the extensions segment")
	}
	// The event stream connecting may reload the list, which shows a spinner meanwhile.
	h.until("empty source list", func() bool { return h.tt.HasText(zh.BrowseNoSourcesTitle()) })
	if !h.tt.HasText(zh.BrowseNoSourcesBodyUser()) {
		t.Error("When no sources existed, a regular user was still told to install extensions")
	}
}

func TestShikiAdminKeepsAdminActions(t *testing.T) {
	s := shikitest.Start(t)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("main window", func() bool { return h.a.screen == screenMain })
	if !h.a.admin() {
		t.Fatal("The administrator was not recognized")
	}
}

// Shiki reading sessions count only foreground time, record viewed pages, and mark completion at the last page.
// Closing the reader includes an end time, and the server merges multiple reports for one reading session into one record.
func TestShikiReaderReportsSession(t *testing.T) {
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
	h.until("library", func() bool { return h.tt.HasText("星海") })
	h.tt.SetLocale("zh-Hans")
	h.click("星海")
	start := zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话")
	h.until("reading entry point", func() bool { return h.tt.HasText(start) })
	h.read(start)
	h.until("page loaded", func() bool { return h.tt.HasText("1 / 3") })
	h.tt.Advance(time.Minute)
	h.tt.Key(0, ui.KeyPageDown)
	h.until("Page 2 after turning", func() bool { return h.readerAt(1) })
	// Exclude the two minutes out of focus. The test clock follows real time, and total clock advancement must stay within the server's five-minute allowance.
	h.tt.SetWindowActive(false)
	h.tt.Frame()
	h.tt.Advance(2 * time.Minute)
	h.tt.SetWindowActive(true)
	h.tt.Frame()
	h.tt.Key(0, ui.KeyPageDown)
	h.until("turn to the last page", func() bool { return h.readerAt(2) })
	h.tt.Advance(30 * time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.until("reader closed", func() bool { return h.a.screen != screenReader })

	var got api.ReadingEntry
	h.until("reading session reported to the server", func() bool {
		page, err := admin.ReadingSessions(context.Background(), client.ReadingQuery{ChapterID: int64(chapters[0])})
		if err != nil || len(page.Entries) != 1 || page.Entries[0].EndedAt == nil {
			return false
		}
		got = page.Entries[0]
		return !h.a.reading.sending && len(h.a.reading.outbox) == 0
	})
	if got.SessionID == "" || got.PageCount == nil || *got.PageCount != 3 ||
		got.Pages == nil || !slices.Equal(*got.Pages, []api.PageRange{{Start: 0, End: 3}}) || got.CompletedAt == nil {
		t.Fatalf("Unexpected reading session: %+v", got)
	}
	if got.DurationMs < 90_000 || got.DurationMs > 95_000 {
		t.Errorf("Reading time was %d ms; expected only the 90 seconds spent in the foreground", got.DurationMs)
	}
}

func (h *harness) readerAt(num int) bool {
	r := h.a.reader
	return r != nil && r.index < len(r.pages) && r.pages[r.index].num == num
}

// On session expiry, keep unsent reading sessions in the account's offline directory, independent of local snapshot deletion. Resend after signing back in to the same account.
func TestShikiPendingReadingSentAfterRelogin(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.tt.HasText("星海") })
	st := h.a.offStore()
	if st == nil {
		t.Fatal("No offline directory")
	}
	act(func() {
		h.a.expired(h.a.conn)
		h.a.username, h.a.password = "", "" // The sign-in form remembers the last username; reenter credentials.
	})()
	if err := st.KeepReading(backend.ReadingSession{ID: "pending-1", Chapter: chapters[0], Started: time.Now().Add(-time.Hour).Truncate(time.Millisecond),
		Active: time.Minute, Pages: []backend.PageRange{{Start: 0, End: 2}}}); err != nil {
		t.Fatal(err)
	}
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("reading session reported to the server", func() bool {
		page, err := admin.ReadingSessions(context.Background(), client.ReadingQuery{ChapterID: int64(chapters[0])})
		return err == nil && len(page.Entries) == 1 && page.Entries[0].SessionID == "pending-1" && len(h.a.offStore().Reading()) == 0
	})
}

// If sign-in reaches the main UI before the offline directory is attached, resend its unsent reading sessions when the directory is attached.
func TestShikiPendingReadingSentWhenOfflineReopens(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.tt.HasText("星海") })
	st := h.a.offStore()
	if st == nil {
		t.Fatal("No offline directory")
	}
	if err := st.KeepReading(backend.ReadingSession{ID: "pending-2", Chapter: chapters[0], Started: time.Now().Add(-time.Hour).Truncate(time.Millisecond),
		Active: time.Minute, Pages: []backend.PageRange{{Start: 0, End: 1}}}); err != nil {
		t.Fatal(err)
	}
	act(func() {
		// The offline directory is not yet attached when the main UI opens.
		h.a.off, h.a.reading = nil, readingState{}
		h.a.loadReading()
		if h.a.reading.synced != nil {
			t.Error("Reading data should not count as synced without an offline directory")
		}
		h.a.reopenOffline(backend.Account{}, false)
	})()
	h.until("reading session reported to the server", func() bool {
		page, err := admin.ReadingSessions(context.Background(), client.ReadingQuery{ChapterID: int64(chapters[0])})
		st := h.a.offStore()
		return err == nil && len(page.Entries) == 1 && page.Entries[0].SessionID == "pending-2" && st != nil && len(st.Reading()) == 0
	})
}

// The settings category list hides the Favorite and Read Later presets instead of labelling them as web shelves.
func TestShikiSettingsHideMarkPresets(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	if _, err := admin.CreateCategory(context.Background(), "追更"); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, "library")
	h.until("shelf settings", func() bool { return h.tt.HasText(zh.SettingsManageShelves()) && h.a.inflight.Load() == 0 })
	// Servers with these presets but without shelf support keep the category list.
	act(func() { h.a.shelfDefs.list = nil })()
	h.until("category rows", func() bool { return h.tt.HasText("追更") && h.tt.HasText("弃置") })
	// Without the fix both presets are listed as ordinary categories; the discarded preset stays the only web shelf row.
	shelves := 0
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, zh.SettingsWebShelfSuffix()) {
			shelves++
		}
	}
	if shelves != 1 || h.tt.HasText("特别关心") {
		t.Fatalf("Favorite and Read Later presets should not be listed as categories: %d web shelf rows", shelves)
	}
}
