//go:build mygo1pending

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// shikiBook 是导进真 Shiki 的虚构作品：三话，从新到旧排，都没读。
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

// shikiChapters 是 c 这个账号书库里「星海」的作品号与各话（从旧到新）。
func shikiChapters(t *testing.T, c *client.Client) (manga int, chapters []int) {
	t.Helper()
	lib, err := c.Library(context.Background())
	if err != nil || len(lib.Entries) != 1 {
		t.Fatalf("书库 %+v, %v", lib, err)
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

// shikiRead 是 c 这个账号在服务端上把第 chapter 话标成已读没有。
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
	t.Fatalf("没有第 %d 话", chapter)
	return false
}

// onShiki 把 harness 连的地址换成真 Shiki 前面的一层，h.down 照样能断网。
func (h *harness) onShiki(s *shikitest.Server) {
	h.t.Helper()
	front := httptest.NewServer(h.downable(s.Shiki.Handler()))
	h.t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
}

func (h *harness) shikiLogin(name, password string) {
	h.t.Helper()
	h.until("登录页", func() bool { return h.a.screen == screenLogin && !h.a.busy })
	h.typeInto(zh.AuthUsername(), name)
	h.typeInto(zh.AuthPassword(), password)
	h.clickLoginButton()
	h.until("进主界面", func() bool { return h.a.screen == screenMain && !h.a.busy })
}

func (h *harness) shikiAccount(s *shikitest.Server, user int64) backend.Account {
	return backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: s.InstanceID}, int(user))
}

// 连上真的 Shiki、登录：会话按 Shiki 开，账号按 Shiki 实例与用户认，令牌存下，书库照常显示。
func TestConnectsToShikiAndSignsIn(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), shikiBook())
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	if h.a.conn.Kind() != backend.Shiki || h.a.account.Kind != backend.Shiki || h.a.account.ID != s.InstanceID || h.a.account.User <= 0 {
		t.Fatalf("会话 %s，账号 %+v", h.a.conn.Kind(), h.a.account)
	}
	if _, err := h.store.Load(); err != nil {
		t.Fatal("登录后没存令牌")
	}
	h.until("书库", func() bool { return h.tt.HasText("星海") })
}

// 连着 Shiki 打开详情、标已读、标到这一话为止：章节从旧到新排，写到服务端，未读数跟着变。
func TestShikiDetailMarksChapters(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	manga, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("书库", func() bool { return h.tt.HasText("星海") })
	h.tt.SetLocale("zh-Hans")
	h.click("星海")
	h.until("详情", func() bool {
		return h.a.detail != nil && !h.a.detail.loading && h.tt.HasText(zh.DetailChapterRowUnread("第 3 话"))
	})
	if got := h.a.detail.chapters; len(got) != 3 || got[0].name != "第 1 话" || got[2].name != "第 3 话" {
		t.Fatalf("章节顺序 %+v", got)
	}

	if err := h.tt.RightClick(zh.DetailChapterRowUnread("第 2 话")); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.DetailMarkThroughRead())
	h.until("前两话已读", func() bool {
		return h.tt.HasText(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead())) &&
			h.tt.HasText(zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	})
	if !shikiRead(t, admin, manga, chapters[0]) || !shikiRead(t, admin, manga, chapters[1]) || shikiRead(t, admin, manga, chapters[2]) {
		t.Fatal("服务端上的已读不对")
	}
	if h.a.detail.m.unread != 1 {
		t.Fatalf("书库里的未读数是 %d", h.a.detail.m.unread)
	}
}

// 连着 Shiki 管分类：默认分类在、可见分类不含它；新建写到服务端。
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
	h.until("分类与书库", func() bool { return h.a.categoryManager.state.loaded })
	m := h.a.categoryManager
	if len(m.items) != 2 || !m.items[0].isDefault || m.items[0].count != 1 || len(m.visibleItems()) != 1 || m.visibleItems()[0].name != "追更" {
		t.Fatalf("分类 %+v", m.items)
	}
	h.a.writeCategory(categoryChange{action: categoryCreate, name: "新番"})
	categoryManagerDone(h)
	cats, err := admin.Categories(context.Background())
	if err != nil || len(cats) != 2 || cats[1].Name != "新番" {
		t.Fatalf("服务端上的分类 %+v, %v", cats, err)
	}
	if got := m.visibleItems(); len(got) != 2 || got[1].name != "新番" {
		t.Fatalf("界面上的分类 %+v", got)
	}
}

// 连着 Shiki 看首页的继续阅读与历史页：最近读的是第 2 话，接着读第 3 话。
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
	h.until("首页的继续阅读", func() bool { return h.tt.HasText("星海") && h.tt.HasText("第 3 话") })
	h.a.goTo(sectionHistory)
	h.until("历史", func() bool { return h.a.history != nil && !h.a.history.loading && h.tt.HasText("第 2 话") })
	if h.a.history.err != nil {
		t.Fatalf("历史出错：%s", h.a.history.err)
	}
}

// withPages 在真 Shiki 前面接上每话 n 页的页列表与页图（这两样要图源插件），别的请求照常交给 Shiki。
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

// 连着 Shiki 读一话：页从服务端取，翻页写进度，读到下一话把这一话标成已读。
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
	h.until("书库", func() bool { return h.tt.HasText("星海") })
	h.tt.SetLocale("zh-Hans")
	h.click("星海")
	h.until("详情", func() bool {
		return h.a.detail != nil && !h.a.detail.loading && h.tt.HasText(zh.DetailChapterRowUnread("第 1 话"))
	})
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	h.until("页载入", func() bool { return h.tt.HasText("1 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("进度写到服务端", func() bool {
		d, err := admin.Manga(context.Background(), int64(manga))
		return err == nil && slices.ContainsFunc(d.Chapters, func(c api.Chapter) bool { return c.ID == int64(chapters[0]) && c.State.LastPage == 1 })
	})
	h.click(zh.ReaderNextChapter())
	h.until("第 1 话标已读", func() bool { return shikiRead(t, admin, manga, chapters[0]) })
}

// 连着 Shiki 时，服务端没有的设置分栏（同步）不列；记着的那一栏没了就回到第一栏。
// 其余每一栏都能打开，不报错。
func TestShikiSettingsListsWhatItHas(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), shikiBook())
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("书库", func() bool { return h.tt.HasText("星海") })
	h.a.settingsTab = "sync"
	h.click(zh.NavSettings())
	h.until("设置页", func() bool { return h.a.section == sectionSettings && h.tt.HasText(zh.NavSettingsTabs()) })
	if h.a.shownSettingsTab().id != tabGeneral {
		t.Fatalf("记着的同步分栏在 Shiki 上没有，却显示 %q", h.a.shownSettingsTab().id)
	}
	if h.tt.HasText(zh.SettingsTabSync()) {
		t.Error("Shiki 上还列着同步分栏")
	}
	if !h.tt.HasText(zh.SettingsTabBackup()) {
		t.Error("Shiki 上没列备份分栏")
	}
	for _, tab := range settingsTabs {
		if !tab.shown(h.a) {
			continue
		}
		label := tab.label(zh)
		h.click(label)
		h.until(label+"分栏", func() bool { return h.a.shownSettingsTab().id == tab.id })
		for range 5 {
			h.settle()
		}
		for _, bad := range []string{zh.CommonRetry(), zh.ErrorNotSupported()} {
			if h.tt.HasText(bad) {
				t.Errorf("%s 分栏出现 %q；界面文字 %q", label, bad, h.tt.Texts())
			}
		}
	}
}

// 连着 Shiki 换源：服务端总是全带，面板不让选已读、书签这些，也不给删下载；点迁移只发一次服务端迁移。
// 迁移要从图源刷新目标（要插件），这里在真 Shiki 前面录好迁移接口的回答。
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
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(api.MigrateResult{})
		case r.Method == http.MethodGet && detail.MatchString(r.URL.Path), refresh.MatchString(r.URL.Path):
			// 只能迁到装着插件的图源上；从图源刷新就是原样再读一遍
			get := r.Clone(r.Context())
			get.Method, get.URL.Path, get.Body = http.MethodGet, strings.TrimSuffix(r.URL.Path, "/refresh"), http.NoBody
			rec := httptest.NewRecorder()
			s.Shiki.Handler().ServeHTTP(rec, get)
			var d api.MangaDetail
			if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || rec.Code != http.StatusOK {
				t.Errorf("详情 %d %s", rec.Code, rec.Body)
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
	h.until("书库", func() bool { return h.tt.HasText("星海") && h.tt.HasText("星海（新）") })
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
	h.until("迁移预览", func() bool { return h.tt.HasText(zh.MigrationUiServerTransfersAll()) })
	if h.tt.HasText(zh.MigrationUiReadCount(1)) {
		t.Fatal("Shiki 上还让选带不带已读")
	}
	h.click(zh.MigrationUiStart())
	h.until("迁移完成", func() bool { return h.a.migration != nil && h.a.migration.phase == migrationDone })
	mu.Lock()
	defer mu.Unlock()
	want := "POST /api/v1/manga/" + strconv.Itoa(from.id) + `/migrate {"targetId":` + strconv.Itoa(to.id) + `,"removeOld":true}`
	if i := slices.IndexFunc(sent, func(w string) bool { return migrate.MatchString(strings.Fields(w)[1]) }); i < 0 || sent[i] != want {
		t.Fatalf("发出的是 %q", sent)
	}
	if slices.ContainsFunc(sent, func(w string) bool { return strings.Contains(w, "/downloads") }) {
		t.Fatalf("迁移动了下载：%q", sent)
	}
}

// 连着 Shiki 加插件仓库要填公钥：没填不能加，填了随请求发出，加上后两个输入框都清空。
// 真 Shiki 加仓库要去取签过名的索引，这里在它前面录好仓库接口的回答。
func TestShikiAddsRepositoryWithPublicKey(t *testing.T) {
	const indexURL, key = "https://plugins.example.test/index.json", "ed25519:虚构公钥"
	s := shikitest.Start(t)
	var mu sync.Mutex
	var sent []api.AddRepoRequest
	repos := []api.Repo{}
	h := newHarness(t, "NONE", nil, "")
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repos" {
			s.Shiki.Handler().ServeHTTP(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPost {
			var req api.AddRepoRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			sent = append(sent, req)
			repos = append(repos, api.Repo{ID: int64(len(repos) + 1), URL: req.URL, Name: "虚构插件仓库", PublicKey: req.PublicKey})
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(repos[len(repos)-1])
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(repos)
	})))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, "sources")
	h.until("仓库列表", func() bool { return h.tt.HasText(zh.SettingsNoExtensionStores()) })
	h.typeInto(zh.SettingsExtensionStoreAddress(), indexURL)
	h.click(zh.SettingsActionAdd())
	h.settle()
	mu.Lock()
	n := len(sent)
	mu.Unlock()
	if n != 0 {
		t.Fatal("没填公钥就发出了加仓库请求")
	}
	h.typeInto(zh.SettingsExtensionStoreKey(), "  "+key+" ")
	h.click(zh.SettingsActionAdd())
	h.until("加上", func() bool {
		return h.tt.HasText("虚构插件仓库") && h.a.drafts.repo == "" && h.a.drafts.repoKey == ""
	})
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 || sent[0].URL != indexURL || sent[0].PublicKey != key {
		t.Fatalf("加仓库发出 %+v", sent)
	}
}

// 普通用户连 Shiki：扩展、图源设置这些只有管理员能用的不列出来，也不去取扩展列表；管理员照常。
func TestShikiHidesAdminOnlyActionsForUsers(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), shikiBook())
	s.AddUser("reader", "reader-password")
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin("reader", "reader-password")
	h.until("书库", func() bool { return h.a.screen == screenMain })
	if h.a.admin() {
		t.Fatal("普通用户被当成了管理员")
	}
	h.post(func() { h.a.section = sectionBrowse })
	h.until("图源列表", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	h.settle()
	if b := h.a.browse; b.extState.loading || b.extState.loaded || b.extState.err != nil {
		t.Fatal("普通用户还在取扩展列表")
	}
	if slices.Contains(h.tt.Texts(), zh.BrowseExtensionsTab(0)) {
		t.Fatal("普通用户看到了扩展分段")
	}
	if !h.tt.HasText(zh.BrowseNoSourcesBodyUser()) {
		t.Error("没有图源时普通用户看到的还是让自己去装扩展")
	}
}

func TestShikiAdminKeepsAdminActions(t *testing.T) {
	s := shikitest.Start(t)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("主界面", func() bool { return h.a.screen == screenMain })
	if !h.a.admin() {
		t.Fatal("管理员没被认出来")
	}
}
