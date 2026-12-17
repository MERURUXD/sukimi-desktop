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

// offlineHarness 连上后打开第 2 部的详情；setup 在连接前跑。
func offlineHarness(t *testing.T, setup ...func(*harness)) (*harness, int) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 4
	h.a.cfg.Reading = "ltr"
	for _, f := range setup {
		f(h)
	}
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 2") })
	h.tt.SetLocale("zh-Hans")
	h.click("虚构作品 2")
	h.until("详情", func() bool {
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
	h.until("存到本机", func() bool { return h.a.offlineHas(chapter) && !h.a.offlineQueued(chapter) })
}

func TestSavedChapterIsReadFromThisComputer(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	if _, ok := h.tt.Find(zh.DetailStoredLocally()); !ok {
		t.Errorf("章节行上没有本机副本的标记：%q", h.tt.Texts())
	}

	lists, images := h.fake.Requests("ChapterPages"), h.fake.ImageRequests()
	h.click(zh.DetailChapterRowUnread("第 3 话"))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 4") })
	r := h.a.reader
	h.until("图载入", func() bool { return r.pages[0].image != nil && r.pages[3].image != nil })
	if got := h.fake.Requests("ChapterPages"); got != lists {
		t.Errorf("本机有整话还去服务端取了页面列表：%d → %d", lists, got)
	}
	if got := h.fake.ImageRequests(); got != images {
		t.Errorf("本机有整话还去服务端取了图：%d → %d", images, got)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain })
	h.rowMenu(zh.DetailChapterRowUnread("第 3 话"), zh.DetailDeleteLocalCopy())
	h.until("删掉本机副本", func() bool { return !h.a.offlineHas(id) })
	if n := len(h.a.offStore().Mangas()); n != 0 {
		t.Errorf("副本删光了，清单里还留着 %d 部", n)
	}
}

func TestSaveFailureLeavesNoCopy(t *testing.T) {
	h, id := offlineHarness(t)
	h.down.Store(true)
	h.rowMenu(zh.DetailChapterRowUnread("第 3 话"), zh.DetailSaveLocally())
	h.until("报错", func() bool {
		return !h.a.offlineQueued(id) && h.shownText(zh.OfflineSaveFailed("虚构作品 2", "第 3 话", "")) != ""
	})
	if h.a.offlineHas(id) {
		t.Fatal("没存完整的不该算本机有")
	}
}

func TestOfflineMessagesUseCurrentLanguage(t *testing.T) {
	a := &app{shell: shell{locale: func() string { return "en" }}}
	m := a.messages()
	err := offlinePageError{page: 2, cause: errors.New("read failed")}
	detail := offlineErrorText(m, err)
	if detail != "Page 2: read failed" {
		t.Fatalf("页面错误没有按当前语言显示：%q", detail)
	}
	got := m.OfflineSaveFailed("Demo", "Chapter 1", detail)
	want := `Couldn't save "Demo" · Chapter 1 to this computer: Page 2: read failed`
	if got != want {
		t.Fatalf("保存错误没有按当前语言显示：%q", got)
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
			t.Errorf("%s：日期是 %q，想要 %q", tc.name, got, tc.want)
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
			t.Errorf("英文书架缺少 %q：%q", want, h.tt.Texts())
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
			t.Errorf("英文本机副本缺少 %q：%q", want, h.tt.Texts())
		}
	}
}

func TestOfflineShelfReadsAndSendsProgressBackOnReconnect(t *testing.T) {
	heavyTest(t)
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)

	h.down.Store(true)
	act(func() { h.a.connect() })()
	h.until("离线书架", func() bool { return h.a.screen == screenOffline && h.tt.HasText(zh.OfflineShelfTitle()) })
	if !h.tt.HasText("虚构作品 2") || !h.tt.HasText(zh.OfflineSavedChapterCount(1)) || h.tt.HasText("虚构作品 1") {
		t.Fatalf("书架上只该有存过的那一部：%q", h.tt.Texts())
	}
	h.click("虚构作品 2")
	h.until("本机章节", func() bool { return h.tt.HasText(zh.CommonSectionGroup(zh.OfflineLocalChapters())) })
	if h.tt.HasText("第 1 话") {
		t.Errorf("没存的话不该列出来：%q", h.tt.Texts())
	}
	h.click(zh.OfflineChapterUnread("第 3 话"))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 4") })
	r := h.a.reader
	h.until("图载入", func() bool { return r.pages[0].image != nil })
	for range 3 {
		h.tt.Key(0, ui.KeyRight)
	}
	h.until("读完记在本机", func() bool {
		p := h.a.offStore().Pending()
		return len(p) == 1 && p[0].Chapter == id && p[0].Read
	})
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到书架里的这一部", func() bool {
		return h.a.screen == screenOffline && h.tt.HasText(zh.OfflineChapterStatus("第 3 话", zh.OfflineRead()))
	})
	if w := h.fake.Writes(); len(w) != 0 {
		t.Fatalf("断着网不该有写入：%+v", w)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.until("书架", func() bool { return h.tt.HasText(zh.OfflineReconnect()) })
	h.click(zh.OfflineReconnect())
	if h.tt.Frame(); !h.a.busy || !h.tt.HasText(zh.OfflineSavedChapterCount(1)) {
		t.Fatalf("重连途中书架不该空：%q", h.tt.Texts())
	}
	h.until("重连失败", func() bool { return !h.a.busy })
	if h.a.screen != screenOffline || h.a.conn != nil || !h.tt.HasText("虚构作品 2") || !h.tt.HasText(zh.OfflineSavedChapterCount(1)) {
		t.Fatalf("重连失败后还该在书架上：%q", h.tt.Texts())
	}

	h.down.Store(false)
	h.click(zh.OfflineReconnect())
	h.until("连上后回传", func() bool {
		return h.a.screen == screenMain && h.fake.ChapterState(id).Read && len(h.a.offStore().Pending()) == 0
	})
}

func TestUnreachableServerWithNothingSavedStaysOnConnect(t *testing.T) {
	h := newHarness(t, "NONE", nil, "self")
	h.down.Store(true)
	h.a.start()
	h.until("连接失败", func() bool { return !h.a.busy && h.tt.HasText(zh.AuthConnectFailed("")) })
	if h.a.screen != screenConnect {
		t.Fatalf("本机什么都没存，不该进离线书架")
	}
}

func TestSignedOutDoesNotOpenOfflineShelf(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.a.signOut()
	h.down.Store(true)
	h.a.connect()
	h.until("连接失败", func() bool { return !h.a.busy && h.tt.HasText(zh.AuthConnectFailed("")) })
	if h.a.screen == screenOffline {
		t.Fatal("退出登录后连不上也不该给看本机存的")
	}
}

func TestSavingStopsAtLimitAndDropsEarliestFinished(t *testing.T) {
	h, id := offlineHarness(t)
	st, ctx, s := h.a.offStore(), h.a.sessionCtx, h.a.gql()
	step := func(int, int) {}
	snap := offlineManga(h.a.detail)
	third := offlineJob{manga: 2, chapter: id, snapshot: &snap}
	if err := storeChapter(ctx, s, nil, st, third, 10, step); err != errOfflineFull || st.Has(id) {
		t.Fatalf("超了上限又没有读完的可删，要停下并不留副本：err=%v has=%v", err, st.Has(id))
	}
	first := offlineJob{manga: 2, chapter: apitest.ChapterID(2, 1)}
	second := offlineJob{manga: 2, chapter: apitest.ChapterID(2, 2)}
	for _, job := range []offlineJob{third, first} {
		if err := storeChapter(ctx, s, nil, st, job, 1<<30, step); err != nil {
			t.Fatal(err)
		}
	}
	// 触发上限清理，验证优先删除最早读完的第 1 话。
	if err := storeChapter(ctx, s, nil, st, second, st.Usage()+1, step); err != nil {
		t.Fatal(err)
	}
	if st.Has(first.chapter) || !st.Has(second.chapter) || !st.Has(id) {
		t.Fatalf("该删读完的第 1 话：1=%v 2=%v 3=%v", st.Has(first.chapter), st.Has(second.chapter), st.Has(id))
	}
}

// 阅读器里开着的离线话是翻到哪页才读盘的：后台存新的一话腾地方时，不能把它删了让后面的页读不出。
func TestSavingDoesNotTrimChapterOpenInReader(t *testing.T) {
	h, third := offlineHarness(t, func(h *harness) { h.fake.Pages = 12 })
	first := apitest.ChapterID(2, 1)
	h.saveToThisComputer(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()), first)
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 12") })
	r := h.a.reader
	h.until("第一页", func() bool { return r.pages[0].image != nil })

	// 空间只够再存一点：存第 3 话就得删读完的话，唯一读完的正开在阅读器里
	st, ctx, s := h.a.offStore(), h.a.sessionCtx, h.a.gql()
	job := offlineJob{manga: 2, chapter: third}
	if err := storeChapter(ctx, s, nil, st, job, st.Usage()+1, func(int, int) {}); err != errOfflineFull {
		t.Fatalf("只能删开着的话腾地方时应报空间不够：%v", err)
	}
	if !st.Has(first) || st.Has(third) {
		t.Fatalf("开着的第 1 话被删了，或没腾出地方的第 3 话留下了：1=%v 3=%v", st.Has(first), st.Has(third))
	}
	last := len(r.pages) - 1
	act(func() { h.a.showSpread(last, nil, 0) })()
	h.until("翻到最后一页", func() bool { return r.pages[last].image != nil || r.pages[last].err != nil })
	if err := r.pages[last].err; err != nil {
		t.Fatalf("开着的话后面的页读不出：%s", err(zh))
	}

	// 关掉阅读器后照常可以删
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain })
	if err := storeChapter(ctx, s, nil, st, job, st.Usage()+1, func(int, int) {}); err != nil || st.Has(first) || !st.Has(third) {
		t.Fatalf("阅读器关了，读完的第 1 话该腾给第 3 话：err=%v 1=%v 3=%v", err, st.Has(first), st.Has(third))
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
			t.Errorf("%s：得到 %+v, %v", tc.name, w, ok)
		}
	}
}

func TestOfflineSettingsShowLocationAndSaveAutoDelete(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.openSettings(zh.SettingsTabStorage())
	h.click(zh.SettingsOfflineReading())
	h.until("离线阅读", func() bool { return h.tt.HasText(zh.CommonSectionGroup(zh.SettingsOfflineReading())) })
	if !h.tt.HasText(h.a.offlineRoot) || !h.tt.HasText(zh.SettingsOfflineStored(1, zh.OfflineSizeUnderMB())) {
		t.Errorf("没显示保存位置或占用：%q", h.tt.Texts())
	}
	h.clickSettingControl(zh.SettingsOfflineDeleteAfterRead())
	if saved := loadConfig(filepath.Dir(h.a.cfg.path)); h.a.cfg.OfflineExpireDays != 7 || saved.OfflineExpireDays != 7 {
		t.Errorf("自动删除没存进配置：内存 %d，文件 %d", h.a.cfg.OfflineExpireDays, saved.OfflineExpireDays)
	}
	if h.tt.Frame(); !h.tt.HasText(zh.SettingsOfflineDeleteAfterDays()) {
		t.Errorf("打开后该出天数那一行：%q", h.tt.Texts())
	}
}

func TestOfflineReportsReaderPageErrorsInCurrentLanguage(t *testing.T) {
	err := readerPagesError{cause: errReaderNoPages}
	if got := offlineErrorText(locales.In("en"), err); got != "This chapter has no pages." {
		t.Fatalf("英文本机副本错误是 %q", got)
	}
}

// 推送断开、探测也不通时提示一次掉线；有本机副本就可以从提示改看副本；推送连回来提示收起。
func TestServerLostOffersOfflineShelf(t *testing.T) {
	h, id := offlineHarness(t)
	h.rowMenu(zh.DetailChapterRowUnread("第 3 话"), zh.DetailSaveLocally())
	h.until("存到本机", func() bool { return h.a.offlineHas(id) })
	// 推送断了但服务端还通：不算掉线（假服务端不开推送，直接当作连上过）
	h.post(func() { h.a.wasLive, h.a.live = true, false; h.a.liveChanged(false) })
	h.until("探测结束", func() bool { return !h.a.probingOutage })
	if h.a.outage {
		t.Fatal("服务端还通时不该报掉线")
	}

	h.down.Store(true)
	h.post(func() { h.a.live = false; h.a.liveChanged(false) })
	h.until("确认掉线", func() bool { return h.a.outage })
	h.settle()
	if !h.tt.HasText(zh.ServerLost()) {
		t.Fatal("掉线没有提示")
	}
	h.down.Store(false)
	h.post(func() { h.a.live = true; h.a.liveChanged(true) })
	h.until("推送连回", func() bool { return !h.a.outage })
	h.settle()
	if h.tt.HasText(zh.ServerLost()) {
		t.Error("推送连回来后掉线提示没收起")
	}

	h.down.Store(true)
	h.post(func() { h.a.live = false; h.a.liveChanged(false) })
	h.until("再次确认掉线", func() bool { return h.a.outage })
	h.settle()
	h.click(zh.ServerLostReadOffline())
	h.until("进离线书架", func() bool { return h.a.screen == screenOffline })
}

// 从掉线提示改看副本时人还在主界面上：探测期间首页会按新会话重新取下载队列并轮询，
// 进了离线书架这条轮询必须停掉，否则到点拿空连接发请求，整个应用崩掉。
func TestOfflineShelfStopsDownloadPoll(t *testing.T) {
	h, id := offlineHarness(t)
	h.rowMenu(zh.DetailChapterRowUnread("第 3 话"), zh.DetailSaveLocally())
	h.until("存到本机", func() bool { return h.a.offlineHas(id) })
	h.click(zh.NavHome())
	h.until("首页取到下载队列", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })

	h.down.Store(true)
	h.post(func() { h.a.wasLive, h.a.live = true, false; h.a.liveChanged(false) })
	h.until("确认掉线", func() bool { return h.a.outage })
	h.settle()
	h.click(zh.ServerLostReadOffline())
	h.until("进离线书架", func() bool { return h.a.screen == screenOffline })

	later := time.Now().Add(10 * downloadsPoll)
	h.until("过了一个轮询间隔", func() bool { return time.Now().After(later) })
}

// 点「读本机副本」时服务端已经回来了：重连换了会话，仍停在首页，页面要跟着换成新会话的内容。
func TestReconnectFromOutageToastRefreshesHome(t *testing.T) {
	h, id := offlineHarness(t)
	h.a.landing = sectionHome
	h.rowMenu(zh.DetailChapterRowUnread("第 3 话"), zh.DetailSaveLocally())
	h.until("存到本机", func() bool { return h.a.offlineHas(id) })
	h.click(zh.NavHome())
	h.until("首页", h.homeLoaded)

	h.down.Store(true)
	h.post(func() { h.a.wasLive, h.a.live = true, false; h.a.liveChanged(false) })
	h.until("确认掉线", func() bool { return h.a.outage })
	h.settle()
	h.down.Store(false)
	gen := h.a.gen
	h.click(zh.ServerLostReadOffline())
	h.until("重连后的首页", func() bool { return h.a.gen != gen && h.a.screen == screenMain && h.homeLoaded() })

	// 页面上的按钮改的得是现在这一页
	h.tt.Resize(1280, 3200) // 编辑入口在首页末尾
	h.tt.Frame()
	h.click(zh.HomeEdit())
	h.until("进入编辑", func() bool { return h.a.homePage.editing })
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
		t.Fatal("第一次点击批量删除离线章节不应直接删除")
	}
	if !h.tt.HasText(zh.DetailConfirmDeleteLocalCopy()) {
		t.Fatal("第一次点击后未切换为确认删除状态")
	}
	h.click(zh.DetailConfirmDeleteLocalCopy())
	h.until("二次确认后删掉本机副本", func() bool { return !h.a.offlineHas(id) })
}

// 本机副本到了上限时存另一部作品的头一话：先清掉读完的旧话腾地方，
// 不能把刚记进清单、还没存好任何一话的这部作品一起当成没用的清单收掉，害得这一话存不上。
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
		t.Fatalf("清掉读完的旧话后应能存下新作品的头一话：%v", err)
	}
	if !st.Has(job.chapter) || st.Has(apitest.ChapterID(2, 1)) {
		t.Fatalf("应留下新存的一话、删掉读完的旧话：new=%v old=%v", st.Has(job.chapter), st.Has(apitest.ChapterID(2, 1)))
	}
}
