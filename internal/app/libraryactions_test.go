package app

import (
	"image"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func TestLibraryBulkMarkAcrossMangasAndResetUnreadProgress(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 1")
	h.click("虚构作品 3")
	h.click(zh.LibraryBulkMarkRead())
	h.until("两部都已追平", func() bool {
		return !h.a.libraryWriting && h.a.mangas[0].unread == 0 && h.a.mangas[2].unread == 0
	})
	for _, id := range []int{1001, 1002, 3001, 3002} {
		if !h.fake.ChapterState(id).Read {
			t.Fatalf("章节 %d 没标为已读", id)
		}
	}
	if h.fake.ChapterState(4002).Read {
		t.Fatal("标记修改了未选的作品")
	}
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 1")
	h.click(zh.LibraryBulkMarkUnread())
	h.until("整部未读", func() bool { return !h.a.libraryWriting && h.a.mangas[0].unread == 2 })
	for _, id := range []int{1001, 1002} {
		c := h.fake.ChapterState(id)
		if c.Read || c.LastPage != 0 {
			t.Fatalf("章节 %d 没恢复为从头未读", id)
		}
	}
	c := h.fake.ChapterState(1002)
	c.LastPage = 3
	h.fake.SetChapter(1002, c)
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 1")
	h.click(zh.LibraryBulkMarkUnread())
	h.until("未读的半话清零", func() bool { return !h.a.libraryWriting && h.fake.ChapterState(1002).LastPage == 0 })
}

func TestLibrarySameTitleMatchesWebNormalization(t *testing.T) {
	for _, tc := range []struct{ title, want string }{
		{"Ｆｏｏ　ＢＡＲ！", "foobar"},
		{"foo-bar / ☀", "foobar"},
		{"ﾏﾝｶﾞ", "マンガ"},
		{"Oﬃce", "office"},
		{"CAFE\u0301", "café"},
		{"İ!", "i\u0307"},
		{"ΟΣ", "ος"},
		{"A\u0085B", "a\u0085b"},
		{"\uFEFF。！？ + ￥", ""},
		{"今朝搖曳依舊", "今朝摇曳依旧"},
		{"進擊的巨人", "进击的巨人"},
	} {
		if got := titleKey(tc.title); got != tc.want {
			t.Errorf("%q 的同名比较结果为 %q，应为 %q", tc.title, got, tc.want)
		}
	}
	all := []*manga{{id: 1, title: "foo-bar"}, {id: 2, title: "ＦＯＯ ＢＡＲ"}, {id: 3, title: "Foo Bar！"}, {id: 4, title: "foo bar 2"}}
	matches := sameTitleMangas(all, all[1])
	if len(matches) != 2 || matches[0].id != 1 || matches[1].id != 3 {
		t.Fatalf("同名应排除自身和续作，得到 %v", titles(matches))
	}
	if len(sameTitleMangas([]*manga{{id: 1, title: "！？"}}, &manga{id: 2, title: "。"})) != 0 {
		t.Fatal("去掉标点后为空的标题被当成同名")
	}
}

func TestLibraryAddRefreshesMembershipAndKeepsCover(t *testing.T) {
	h := isolatedLibraryHarness(t)
	m := h.a.mangaRef(601, "虚构作品 601", "/api/v1/manga/601/thumbnail")
	m.image = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	cover := m.image
	m.tinted, m.hue, m.sat = true, .2, .3
	h.a.removedLibrary = map[int]bool{601: true}
	h.a.prepareLibraryAdd(m)
	h.until("作品加入书库", func() bool { return !h.a.libraryWriting && h.a.libraryAdd == nil && h.a.inLibrary(m) })
	if len(h.a.mangas) != 4 || h.a.mangaByID(601) == nil || m.image != cover || !m.tinted || m.sourceName == "" || m.added == 0 || m.total != 2 {
		t.Fatalf("加入后作品数据或封面没有保留：%+v", m)
	}
	if h.a.removedLibrary[601] {
		t.Fatal("加入后还保留了旧的移出标记")
	}
	h.a.prepareLibraryAdd(m)
	if h.fake.Requests("AddLibraryManga") != 1 {
		t.Fatal("已加入的作品被重复写入")
	}
	h.a.loadLibrary()
	h.until("重新取书库", func() bool { return !h.a.busy })
	if len(h.a.mangas) != 4 || h.a.mangaByID(601) == nil {
		t.Fatal("重新取书库后新加入的作品丢失，或引入了中间的虚构 id")
	}
}

func TestLibraryAddWaitsForSameTitleConfirmationAndCanCancel(t *testing.T) {
	h := isolatedLibraryHarness(t)
	old := apitest.FakeManga(1)
	old.Title = "foo-bar"
	h.fake.SetManga(1, old)
	fresh := apitest.FakeManga(602)
	fresh.Title = "Ｆｏｏ　ＢＡＲ！"
	h.fake.SetManga(602, fresh)
	m := h.a.mangaRef(602, fresh.Title, "")
	h.a.prepareLibraryAdd(m)
	h.until("同名检查完成", func() bool { return h.a.libraryAdd != nil && h.a.libraryAdd.phase == libraryAddConfirm })
	op := h.a.libraryAdd
	if len(op.matches) != 1 || op.matches[0].id != 1 || h.fake.Requests("AddLibraryManga") != 0 || h.a.inLibrary(m) {
		t.Fatal("没有查到服务端最新同名结果，或未确认就加入")
	}
	h.a.cancelLibraryAdd()
	h.a.confirmLibraryAdd(op)
	if h.a.libraryAdd != nil || h.a.libraryWriting || h.fake.Requests("AddLibraryManga") != 0 {
		t.Fatal("取消后旧确认仍然发出了写操作")
	}
	h.a.prepareLibraryAdd(m)
	h.until("再次检查同名", func() bool { return h.a.libraryAdd != nil && h.a.libraryAdd.phase == libraryAddConfirm })
	h.a.confirmLibraryAdd(h.a.libraryAdd)
	h.until("确认加入完成", func() bool { return h.a.libraryAdd == nil && !h.a.libraryWriting && h.a.inLibrary(m) })
	if len(h.a.mangas) != 4 || h.a.mangaByID(1) == nil || h.fake.Requests("AddLibraryManga") != 1 {
		t.Fatal("选择仍然加入时删除了旧版本或没有加入新版本")
	}
}

func TestLibraryAddFailureIsRetryable(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetFailWrites(true)
	m := h.a.mangaRef(601, "虚构作品 601", "")
	h.a.prepareLibraryAdd(m)
	h.until("入库失败", func() bool { return h.a.libraryAdd != nil && h.a.libraryAdd.phase == libraryAddFailed })
	if h.a.inLibrary(m) || h.a.libraryWriting || h.shownText(zh.LibraryAddFailed("")) == "" {
		t.Fatal("失败后伪造了入库成功或没有恢复操作")
	}
	h.fake.SetFailWrites(false)
	h.a.confirmLibraryAdd(h.a.libraryAdd)
	h.until("入库重试成功", func() bool { return h.a.libraryAdd == nil && h.a.inLibrary(m) })
}

func TestLibraryAddCancellationCannotWriteAfterCheckReturns(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "Library")
	m := h.a.mangaRef(601, "虚构作品 601", "")
	h.a.prepareLibraryAdd(m)
	waitGatedResponse(t, ready)
	h.a.cancelLibraryAdd()
	close(release)
	h.until("取消后的检查返回", func() bool { return *applied == 1 })
	if h.a.libraryAdd != nil || h.a.libraryWriting || h.a.inLibrary(m) || h.fake.Requests("AddLibraryManga") != 0 {
		t.Fatal("取消检查后，晚到结果仍继续入库")
	}
}

func TestLibraryAddOldSnapshotCannotRemoveNewMembership(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "Library")
	h.a.loadLibrary()
	waitGatedResponse(t, ready)
	m := h.a.mangaRef(601, "虚构作品 601", "")
	h.a.prepareLibraryAdd(m)
	h.until("新作品加入完成", func() bool { return h.a.libraryAdd == nil && h.a.inLibrary(m) })
	close(release)
	// 入库后还会重读标记，回来的结果不止 4 个
	h.until("旧书库响应返回", func() bool { return *applied >= 4 && !h.a.busy })
	if !h.a.inLibrary(m) || len(h.a.mangas) != 4 {
		t.Fatal("旧书库快照覆盖了新加入的作品")
	}
}

func TestLibraryAddSessionResetDiscardsOldResult(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "AddLibraryManga")
	h.a.prepareLibraryAdd(h.a.mangaRef(601, "虚构作品 601", ""))
	h.until("开始入库写操作", func() bool { return h.a.libraryAdd != nil && h.a.libraryAdd.phase == libraryAddSaving })
	waitGatedResponse(t, ready)
	h.a.resetSession()
	close(release)
	h.until("旧会话入库结果返回", func() bool { return *applied == 2 })
	if h.a.libraryAdd != nil || h.a.libraryWriting || len(h.a.mangas) != 0 || h.failures() != 0 {
		t.Fatal("旧会话结果污染了新会话的书库或提示")
	}
}

func TestLibraryCategoryWritesKeepOtherCategoriesAndSelection(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.a.picking, h.a.picked = true, map[int]bool{1: true, 3: true}
	ids := []int{1, 3, 1}
	h.a.changeLibraryCategory(ids, 2, true)
	ids[0] = 2
	h.until("批量添加分类", func() bool { return !h.a.libraryWriting })
	if !slices.Equal(h.a.mangaByID(1).categories, []int{1, 2}) || !slices.Equal(h.a.mangaByID(3).categories, []int{2}) {
		t.Fatal("添加分类时覆盖了无关分类，或没有作用到全部选择")
	}
	if !h.a.picking || !h.a.picked[1] || !h.a.picked[3] {
		t.Fatal("改分类后丢失了多选")
	}
	choices := h.a.libraryCategoryChoices([]int{1, 3})
	if len(choices) != 2 || choices[0].inAll || !choices[1].inAll {
		t.Fatal("分类选择没有排除默认分类，或混淆了部分和全部包含")
	}
	h.a.changeLibraryCategory([]int{1, 3}, 2, false)
	h.until("批量移出分类", func() bool { return !h.a.libraryWriting })
	if !slices.Equal(h.a.mangaByID(1).categories, []int{1}) || !h.a.mangaByID(3).inCategory(h.a.defaultCategory(), h.a.defaultCategory()) {
		t.Fatal("移除分类时改了其他分类，或没有归回默认分类")
	}
	h.a.loadLibrary()
	h.until("分类重新取好", func() bool { return !h.a.busy })
	if !slices.Equal(h.a.mangaByID(1).categories, []int{1}) || len(h.a.mangaByID(3).categories) != 0 {
		t.Fatal("重新载入后分类变更丢失")
	}
}

func TestLibraryCategoryFailureKeepsDataAndCanRetry(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetFailWrites(true)
	h.a.changeLibraryCategory([]int{1}, 2, true)
	h.until("分类失败", func() bool { return !h.a.libraryWriting })
	if !slices.Equal(h.a.mangaByID(1).categories, []int{1}) || h.shownText(zh.LibraryCategoryChangeFailedDetail("")) == "" {
		t.Fatal("分类失败没有提示，或提前改了本机分类")
	}
	h.fake.SetFailWrites(false)
	h.a.changeLibraryCategory([]int{1}, 2, true)
	h.until("分类重试成功", func() bool { return !h.a.libraryWriting })
	if !slices.Equal(h.a.mangaByID(1).categories, []int{1, 2}) {
		t.Fatal("重试分类没有成功")
	}
}

func TestLibraryCategoryRejectsDefaultAndStaleSelection(t *testing.T) {
	h := isolatedLibraryHarness(t)
	for _, tc := range []struct {
		ids []int
		cat int
	}{{[]int{1}, 0}, {[]int{1}, 999}, {[]int{1, 999}, 1}, {nil, 1}} {
		h.a.changeLibraryCategory(tc.ids, tc.cat, true)
	}
	if h.a.libraryWriting || h.fake.Requests("SetLibraryCategories") != 0 {
		t.Fatal("默认分类或过期的选择仍发出了写操作")
	}
}

func TestLibraryCategoryOldSnapshotCannotUndoSavedCategories(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "Library")
	h.a.loadLibrary()
	waitGatedResponse(t, ready)
	h.a.changeLibraryCategory([]int{3}, 1, true)
	h.until("分类保存完成", func() bool { return !h.a.libraryWriting })
	close(release)
	// 书库回调之后还会重读作品标记，结果数不止 2；书库回调清掉 busy
	h.until("分类旧快照返回", func() bool { return *applied >= 2 && !h.a.busy })
	if !slices.Equal(h.a.mangaByID(3).categories, []int{1}) {
		t.Fatal("旧书库快照恢复了变更前的分类")
	}
}

func TestLibraryAddDuringInitialLoadKeepsWholeLibrary(t *testing.T) {
	for _, tc := range []struct {
		name           string
		cancel, failed bool
		want, results  int
	}{{"取消", true, false, 3, 2}, {"加入", false, false, 4, 3}, {"失败", false, true, 3, 3}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
			applied := countPostedResults(h)
			ready, release := gateDownloadResponse(t, h, "Library")
			h.a.loadLibrary()
			waitGatedResponse(t, ready)
			h.fake.SetFailWrites(tc.failed)
			m := h.a.mangaRef(601, "虚构作品 601", "")
			h.a.prepareLibraryAdd(m)
			if tc.cancel {
				h.a.cancelLibraryAdd()
			} else if tc.failed {
				h.until("初次载入时入库失败", func() bool { return h.a.libraryAdd != nil && h.a.libraryAdd.phase == libraryAddFailed })
			} else {
				h.until("初次载入时入库完成", func() bool { return h.a.libraryAdd == nil && h.a.inLibrary(m) })
			}
			close(release)
			h.until("初次书库请求完成", func() bool { return *applied >= tc.results && !h.a.busy })
			if len(h.a.mangas) != tc.want || len(h.a.categories) != 3 || h.a.coverJobs == nil {
				t.Fatalf("初次载入时%s后，书库剩 %d 部、分类 %d 个、封面任务已建 %t", tc.name, len(h.a.mangas), len(h.a.categories), h.a.coverJobs != nil)
			}
			if tc.cancel && h.fake.Requests("AddLibraryManga") != 0 {
				t.Fatal("初次载入时取消检查仍发出入库写操作")
			}
		})
	}
}

func TestLibraryCategoryLastRemovalReturnsToAll(t *testing.T) {
	h := isolatedLibraryHarness(t)
	m := apitest.FakeManga(2)
	m.Category = 0
	h.fake.SetManga(2, m)
	act(func() { h.a.loadLibrary() })()
	h.until("只保留一个自建分类", func() bool { return !h.a.busy })
	act(func() { h.a.screen, h.a.shelf.category = screenMain, 1 })()
	h.tt.Frame()
	if !h.tt.HasText("虚构作品 1") || h.tt.HasText("虚构作品 2") {
		t.Fatal("测试没有进入自建分类")
	}
	act(func() { h.a.changeLibraryCategory([]int{1}, 1, false) })()
	h.until("移走分类里最后一部", func() bool { return !h.a.libraryWriting })
	if h.a.shelf.category != allCategories || !h.tt.HasText("虚构作品 1") || !h.tt.HasText("虚构作品 2") || !h.tt.HasText("虚构作品 3") {
		t.Fatal("空分类被隐藏后没有回到全部，作品失去入口")
	}
}

func TestLibraryMarkFailureKeepsSelectionAndCanRetry(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.fake.SetFailWrites(true)
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 1")
	h.click(zh.LibraryBulkMarkRead())
	h.until("失败提示", func() bool { return !h.a.libraryWriting && h.shownText(zh.LibraryMarkFailed("")) != "" })
	if !h.a.picking || !h.a.picked[1] || h.fake.ChapterState(1002).Read {
		t.Fatal("失败后丢了选择或伪造了成功状态")
	}
	h.fake.SetFailWrites(false)
	h.click(zh.LibraryBulkMarkRead())
	h.until("原选择重试成功", func() bool { return !h.a.libraryWriting && !h.a.picking && h.fake.ChapterState(1002).Read })
}

func TestRemoveLibraryNeedsConfirmAndKeepsDownloadsAndHistory(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	remove := func(label string) {
		t.Helper()
		if err := h.tt.RightClick("虚构作品 2"); err != nil {
			t.Fatal(err)
		}
		h.tt.Frame()
		h.click(label)
	}
	remove(zh.LibraryRemoveFromLibrary())
	if h.fake.Requests("RemoveLibraryMangas") != 0 {
		t.Fatal("未确认就移出了书库")
	}
	remove(zh.LibraryConfirmRemoveFromLibrary())
	h.until("从书库消失", func() bool { return len(h.a.mangas) == 7 && !h.a.libraryWriting })
	if h.a.inLibrary(h.a.mangaRef(2, "虚构作品 2", "")) {
		t.Fatal("移出后仍显示在书库")
	}
	if !h.fake.ChapterState(apitest.ChapterID(2, 1)).Read || len(h.fake.DownloadQueue()) == 0 {
		t.Fatal("移出书库改了阅读状态或下载队列")
	}
	act(func() { h.a.loadLibrary() })()
	h.until("重取书库", func() bool { return !h.a.busy })
	if slices.Contains(titles(h.a.mangas), "虚构作品 2") {
		t.Fatal("重新载入后移出的作品又回来了")
	}
}

func TestLibraryOldQueryCannotUndoBulkMark(t *testing.T) {
	h := isolatedLibraryHarness(t)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "Library")
	h.a.loadLibrary()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("旧书库快照没发出")
	}
	h.a.markLibrary([]int{1}, true)
	h.until("标记成功", func() bool { return !h.a.libraryWriting && h.a.mangas[0].unread == 0 })
	close(release)
	// 书库回调之后还会重读作品标记，结果数不止 2；书库回调清掉 busy
	h.until("旧快照回调已执行", func() bool { return *applied >= 2 && !h.a.busy })
	if h.a.mangas[0].unread != 0 {
		t.Fatal("旧书库响应覆盖了批量已读结果")
	}
}

func isolatedLibraryHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.a.conn, h.a.cfg.Server = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil), h.url
	h.a.info.Instance, h.a.account = backend.SuwayomiAt(h.url), h.owner()
	h.a.loadLibrary()
	h.until("初始书库", func() bool { return !h.a.busy && len(h.a.mangas) == 3 })
	// 书库载完会读四种标记，要全部等回来，不然晚到的会算进各测试要数的结果里
	h.until("初始标记", func() bool {
		for _, f := range []string{marks.Later, marks.Favorite, marks.NSFW, marks.Tags} {
			if !h.a.marksReady(f) || h.a.marks.loads[f].busy {
				return false
			}
		}
		return true
	})
	return h
}

func countPostedResults(h *harness) *int {
	// 详情页打开时顺带读的追踪记录先等它回来，不然会算进要数的结果里
	if d := h.a.detail; d != nil && h.a.conn != nil {
		h.until("追踪记录", func() bool {
			tr, mt := h.a.trackingData(), h.a.mangaTracking(d.m.id)
			return !tr.loading && !mt.loading
		})
		// 记录回来后右栏会去查公开评分，也等它查完
		h.tt.Frame()
		h.until("公开评分", func() bool {
			b := h.a.bangumiData().mangas[d.m.id]
			return b == nil || !b.loading && !b.running && len(b.queue) == 0
		})
	}
	count := new(int)
	post := h.a.post
	h.a.post = func(fn func()) {
		post(func() {
			fn()
			*count++
		})
	}
	return count
}

func TestMarkUnreadInvalidatesPendingChapterOpen(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.a.openDetail(h.a.mangas[0])
	h.until("初始详情", func() bool { return !h.a.detail.loading && h.a.detail.fresh })
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "ChapterPages")
	h.a.openChapter(h.a.detail, 1, "")
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("页面请求没发出")
	}
	h.a.markLibrary([]int{1}, false)
	h.until("标未读完成", func() bool { return !h.a.libraryWriting })
	close(release)
	h.until("页面回调已执行", func() bool { return *applied == 2 })
	if h.a.reader != nil || h.fake.Requests("SaveProgress") != 0 || h.fake.ChapterState(1002).LastPage != 0 {
		t.Fatal("晚到的页面请求恢复了旧的阅读进度")
	}
}

func TestLibraryBulkMarkRefreshesCachedHistory(t *testing.T) {
	h := historyHarness(t, nil)
	h.click(zh.NavLibrary())
	h.a.markLibrary([]int{1}, true)
	h.until("书库标记完成", func() bool { return !h.a.libraryWriting })
	h.click(zh.NavHistory())
	h.until("历史控件", func() bool { return h.tt.HasText(zh.HistoryUnfinished()) })
	h.click(zh.HistoryUnfinished())
	h.until("历史重新取好", func() bool { return !h.a.history.loading && !h.a.history.stale })
	if h.tt.HasText("虚构作品 1") {
		t.Fatal("历史还把已读完的作品当作未读完")
	}
}

func TestRemoveLibraryUpdatesCachedSourceBadge(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowseOpenSource("青空漫画"))
	h.until("图源作品", func() bool { return h.tt.HasText(zh.BrowseCardInLibraryLabel("虚构作品 1")) })
	h.click(zh.BrowseCardInLibraryLabel("虚构作品 1"))
	h.until("详情已加载", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailInLibrary())
	h.click(zh.DetailRemoveLibrary())
	h.click(zh.DetailInLibrary())
	h.click(zh.DetailConfirmRemoveLibrary())
	h.until("移出完成", func() bool { return !h.a.libraryWriting && h.tt.HasText(zh.LibraryAddToLibrary()) })
	h.click(zh.BrowseSourceBack())
	h.until("图源标记已更新", func() bool { return h.tt.HasText(zh.BrowseCardOpenLabel("虚构作品 1")) })
	if h.tt.HasText(zh.BrowseCardInLibraryLabel("虚构作品 1")) {
		t.Fatal("移出后图源缓存仍把作品标为在书库")
	}
}

func TestLibraryMarkBlocksNewReaderAndDetailRequests(t *testing.T) {
	h := isolatedLibraryHarness(t)
	ready, release := gateDownloadResponse(t, h, "LibraryChapterStates")
	h.a.markLibrary([]int{1}, false)
	waitGatedResponse(t, ready)
	done := false
	h.a.readChapterByID(h.a.mangas[0], 1002, "", func() { done = true })
	d := h.a.openDetail(h.a.mangas[0])
	if !done || d != nil || h.fake.Requests("MangaDetail") != 0 || h.fake.Requests("ChapterPages") != 0 {
		t.Fatal("标记进行中仍发出了可能带回旧进度的读取")
	}
	close(release)
	h.until("标记完成", func() bool { return !h.a.libraryWriting })
	if h.fake.ChapterState(1002).LastPage != 0 {
		t.Fatal("标未读没有清掉旧进度")
	}
}

func TestLibraryMarkCannotRacePendingDetailLoad(t *testing.T) {
	h := isolatedLibraryHarness(t)
	ready, release := gateDownloadResponse(t, h, "MangaDetail")
	h.a.openDetail(h.a.mangas[0])
	waitGatedResponse(t, ready)
	h.a.markLibrary([]int{1}, false)
	if h.a.libraryWriting || h.fake.Requests("LibraryChapterStates") != 0 {
		t.Fatal("详情尚在载入时仍开始写入旧章节状态")
	}
	close(release)
	h.until("详情读取完成", func() bool { return !h.a.detail.loading })
	h.a.markLibrary([]int{1}, false)
	h.until("详情读取后可标记", func() bool { return !h.a.libraryWriting && h.fake.ChapterState(1002).LastPage == 0 })
}

func TestLibraryMarkInvalidatesOldUpdatesFeed(t *testing.T) {
	h := isolatedLibraryHarness(t)
	u := &updates{}
	h.a.updates = u
	h.a.loadUpdates(u, false, updatesPage)
	h.until("初始更新", func() bool { return !u.loading })
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "UpdatesFeed")
	h.a.loadUpdates(u, false, updatesPage)
	waitGatedResponse(t, ready)
	h.a.markLibrary([]int{1}, true)
	h.until("批量已读完成", func() bool { return !h.a.libraryWriting })
	waitTracking(h)
	before := *applied
	close(release)
	h.until("旧更新回调已执行", func() bool { return *applied > before })
	found := false
	for _, row := range u.rows {
		if row.id == 1002 {
			found = true
			if !row.read {
				t.Fatal("旧更新响应恢复了未读标记")
			}
		}
	}
	if !found {
		t.Fatal("测试没有检查到目标更新章节")
	}
}

// 移出书库的确认按界面时钟算：确认窗口过了再点就是重新开始。
func TestRemoveLibraryConfirmExpires(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	a := &app{now: start}
	a.askRemoveLibrary([]int{2})
	if !a.removalConfirmed([]int{2}) {
		t.Fatal("刚点过一次应在确认窗口内")
	}
	a.now = start.Add(removeArm)
	if a.removalConfirmed([]int{2}) {
		t.Fatal("确认窗口过了还算确认")
	}
}

func TestRemoveLibraryEmptyCategoryReturnsToAll(t *testing.T) {
	h := isolatedLibraryHarness(t)
	m := apitest.FakeManga(2)
	m.Category = 0
	h.fake.SetManga(2, m)
	act(func() { h.a.loadLibrary() })()
	h.until("只保留一个自建分类", func() bool { return !h.a.busy })
	act(func() { h.a.screen, h.a.shelf.category = screenMain, 1 })()
	h.tt.Frame()
	if !h.tt.HasText("虚构作品 1") || h.tt.HasText("虚构作品 2") {
		t.Fatal("测试没有进入自建分类")
	}
	act(func() { h.a.removeLibrary([]int{1}) })()
	h.until("移出分类里最后一部", func() bool { return !h.a.libraryWriting })
	if h.a.shelf.category != allCategories || !h.tt.HasText("虚构作品 2") || !h.tt.HasText("虚构作品 3") {
		t.Fatal("移出最后一部后空分类没有回到全部")
	}
}

func TestFilterPanelCanClearStaleSourceAndTag(t *testing.T) {
	h := isolatedLibraryHarness(t)
	act(func() { h.a.screen = screenMain })()
	act(func() { h.a.shelf.filter = shelfFilter{dl: triExclude, sources: "ghost-src", tags: "1 幽灵标签"} })()
	h.tt.Frame()
	h.click(zh.LibraryFilterActiveCount(3))
	h.until("筛选面板展开", func() bool { return h.a.filterOpen && h.tt.HasText("ghost-src") && h.tt.HasText("幽灵标签") })
	h.click(zh.FilterOpenRow(zh.LibrarySource(), "ghost-src"))
	h.click("ghost-src")
	h.click(zh.FilterBack())
	h.click(zh.FilterOpenRow(zh.LibraryTags(), "幽灵标签"))
	h.click("幽灵标签" + zh.LibraryTagIncludeSuffix())
	h.click(zh.LibraryFilterApply(2))
	h.tt.Frame()
	if h.a.shelf.filter.sources != "" || h.a.shelf.filter.tags != "" {
		t.Fatalf("消失的图源或标签没有单独取消：%+v", h.a.shelf.filter)
	}
	if h.a.shelf.filter.dl != triExclude {
		t.Fatalf("单独取消后其他筛选条件被误清：%+v", h.a.shelf.filter)
	}
}

func TestLibrarySortLabelNotClippedAt860(t *testing.T) {
	h := isolatedLibraryHarness(t)
	act(func() { h.a.screen = screenMain })()
	h.tt.Resize(float32(860), float32(720))
	h.tt.Frame()
	r, ok := h.tt.Find(zh.LibrarySort())
	if !ok {
		t.Fatal("找不到排序按钮")
	}
	if r.W < 85 {
		t.Fatalf("860 宽下排序按钮被压窄至 %.1fpx，文字会被裁切", r.W)
	}
}

// 多选栏上的「确定移出书库」到期就变回「移出书库」，和提示条一起收起，不等下一次无关的刷新。
func TestBulkRemoveConfirmationExpiresOnItsOwn(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(1600), float32(900))
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	act(func() { h.a.togglePicking() })()
	act(func() { h.a.picked = map[int]bool{1: true, 2: true} })()
	h.tt.Frame()
	h.click(zh.LibraryRemoveFromLibrary())
	h.until("要求确认", func() bool { return h.tt.HasText(zh.LibraryConfirmRemoveFromLibrary()) })
	h.tt.Advance(removeArm + 100*time.Millisecond)
	h.tt.Frame()
	if h.tt.HasText(zh.LibraryConfirmRemoveFromLibrary()) || !h.tt.HasText(zh.LibraryRemoveFromLibrary()) {
		t.Fatalf("确认到期后按钮还是确认文案；界面文字 %q", h.tt.Texts())
	}
	if h.fake.Requests("RemoveLibraryMangas") != 0 {
		t.Fatal("没再确认就移出了书库")
	}
}

func TestLibraryClearFiltersKeepsSearch(t *testing.T) {
	h := isolatedLibraryHarness(t)
	act(func() {
		h.a.screen = screenMain
		h.a.shelf.query = "虚构作品 2"
		h.a.shelf.filter = shelfFilter{sources: "ghost-src"}
	})()
	h.tt.Frame()
	h.click(zh.FilterClearGroup(zh.LibraryFilter()))
	h.until("保留搜索结果", func() bool {
		return h.a.shelf.query == "虚构作品 2" && h.a.shelf.filter == (shelfFilter{}) && len(h.a.visible) == 1
	})
}
