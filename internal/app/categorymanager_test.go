package app

import (
	"image"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func categoryManagerHarness(t *testing.T, categories []apitest.Category) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	if categories != nil {
		h.fake.SetCategories(categories)
	}
	h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	h.a.openCategoryManager()
	h.until("分类与书库", func() bool { return h.a.categoryManager.state.loaded })
	return h
}

func categoryManagerDone(h *harness) {
	h.t.Helper()
	h.until("分类操作结束", func() bool { return !h.a.libraryWriting && h.a.categoryManager.action == categoryIdle })
}

func categoryFixture() []apitest.Category {
	return []apitest.Category{
		{ID: 0, Name: "不是固定名称", Default: true},
		{ID: 1, Name: "在追", Order: 10},
		{ID: 91, Name: "普通名字", Order: 20, Meta: map[string]string{"sukimi.shelf": ""}},
		{ID: 2, Name: "完结", Order: 40, IncludeInUpdate: "INCLUDE", Meta: map[string]string{"其他键": "保留值"}},
		{ID: 92, Name: "另一个隐藏分类", Order: 50, Meta: map[string]string{"sukimi.shelf": "false"}},
		{ID: 3, Name: "搁置", Order: 70},
	}
}

func categoryVisibleIDs(m *categoryManager) []int {
	var ids []int
	for _, c := range m.visibleItems() {
		ids = append(ids, c.id)
	}
	return ids
}

func TestCategoryManagerRetainsFullDataAndProtectsHiddenCategories(t *testing.T) {
	h := categoryManagerHarness(t, categoryFixture())
	m := h.a.categoryManager
	if len(m.items) != 6 || len(h.a.categories) != 4 || !slices.Equal(categoryVisibleIDs(m), []int{1, 2, 3}) {
		t.Fatal("完整分类没有保留，或可见分类没有按标记过滤")
	}
	c := m.find(2)
	if c.order != 40 || c.count != 1 || c.includeInUpdate != backend.InclusionInclude || len(c.meta) != 1 || c.meta[0].value != "保留值" || m.find(0).count != 1 {
		t.Fatalf("分类资料不完整 %+v", m.items)
	}
	for _, id := range []int{0, 91, 92, 999} {
		h.a.renameCategory(id, "不能改")
		h.a.toggleCategoryUpdate(id)
		h.a.moveCategory(id, 1)
		h.a.requestCategoryDeletion(id)
		h.a.confirmCategoryDeletion()
	}
	for _, op := range []string{"UpdateCategory", "MoveCategory", "DeleteCategory"} {
		if h.fake.Requests(op) != 0 {
			t.Fatalf("保护分类仍发出了 %s", op)
		}
	}
	if m.remove != nil || h.a.libraryWriting {
		t.Fatal("保护分类进入了待删除或保存状态")
	}
}

func TestCategoryManagerTrimsNamesAndAllowsWebDuplicateNames(t *testing.T) {
	h := categoryManagerHarness(t, nil)
	m := h.a.categoryManager
	h.a.createCategory(" \n\t ")
	h.a.renameCategory(1, " \t ")
	if h.fake.Requests("CreateCategory") != 0 || h.fake.Requests("UpdateCategory") != 0 || m.actionStatus.text(zh) == "" {
		t.Fatal("空名称没有被拒绝")
	}
	h.a.createCategory(" \n在追\t ")
	categoryManagerDone(h)
	if m.find(3) == nil || m.find(3).name != "在追" || !m.state.loaded || h.fake.Requests("CreateCategory") != 1 {
		t.Fatal("新建没有去掉首尾空白，或自创了同名限制")
	}
	h.a.renameCategory(3, " \n完结\t ")
	categoryManagerDone(h)
	if m.find(3).name != "完结" || h.a.categories[3].name != "完结" || h.fake.Requests("UpdateCategory") != 1 {
		t.Fatal("改名没有同步缓存，或拒绝了网页版允许的同名")
	}
	h.a.shelf.category = 3
	h.a.loadLibrary()
	h.until("空分类重读", func() bool { return !h.a.busy })
	if h.a.shelf.category != 3 {
		t.Fatal("重读把仍存在的空分类跳回全部")
	}
}

func TestCategoryManagerMovesAcrossHiddenUsingRealOrderAndTogglesUpdate(t *testing.T) {
	h := categoryManagerHarness(t, categoryFixture())
	var positions []int
	var includes []string
	extensionProxy(h, func(op string, vars map[string]any, _ http.ResponseWriter) bool {
		if op == "MoveCategory" {
			positions = append(positions, int(vars["position"].(float64)))
		}
		if op == "UpdateCategory" {
			patch := vars["patch"].(map[string]any)
			includes = append(includes, patch["includeInUpdate"].(string))
		}
		return false
	})
	h.a.moveCategory(1, -1)
	h.a.moveCategory(3, 1)
	h.a.moveCategory(1, 2)
	h.a.moveCategory(1, 1)
	categoryManagerDone(h)
	if !slices.Equal(categoryVisibleIDs(h.a.categoryManager), []int{2, 1, 3}) {
		t.Fatal("下移没有跨过隐藏分类")
	}
	h.a.moveCategory(1, -1)
	categoryManagerDone(h)
	if !slices.Equal(positions, []int{40, 2}) || !slices.Equal(categoryVisibleIDs(h.a.categoryManager), []int{1, 2, 3}) {
		t.Fatalf("移动没有使用相邻可见分类的真实 order %v", positions)
	}
	for _, id := range []int{1, 1, 2} {
		h.a.toggleCategoryUpdate(id)
		categoryManagerDone(h)
	}
	if !slices.Equal(includes, []string{"EXCLUDE", "UNSET", "UNSET"}) || h.a.categoryManager.find(2).includeInUpdate != backend.InclusionUnset {
		t.Fatalf("更新规则应只写排除或未设置，得到 %v", includes)
	}
}

func TestCategoryManagerDeleteConfirmationKeepsMangasAndOtherCategories(t *testing.T) {
	h := categoryManagerHarness(t, nil)
	a, m := h.a, h.a.categoryManager
	a.changeLibraryCategory([]int{1}, 2, true)
	h.until("添加第二分类", func() bool { return !a.libraryWriting })
	a.changeLibraryCategory([]int{2}, 1, true)
	h.until("添加待删分类", func() bool { return !a.libraryWriting })
	a.changeLibraryCategory([]int{2}, 2, false)
	h.until("只留待删分类", func() bool { return !a.libraryWriting })
	a.shelf.category = 1
	stray := &manga{id: 601, categories: []int{1, 2}}
	detailManga := &manga{id: 602, categories: []int{1, 2}}
	readerManga := &manga{id: 603, categories: []int{1}}
	a.strays = map[int]*manga{601: stray}
	a.detail = &detail{m: detailManga}
	a.reader = &reader{d: &detail{m: readerManga}}
	a.confirmCategoryDeletion()
	a.requestCategoryDeletion(1)
	if m.remove == nil || m.remove.name != "在追" || h.fake.Requests("DeleteCategory") != 0 {
		t.Fatal("请求删除时没有保留确认信息，或已经写入")
	}
	a.cancelCategoryDeletion()
	a.confirmCategoryDeletion()
	if h.fake.Requests("DeleteCategory") != 0 || m.remove != nil {
		t.Fatal("取消之后仍然删除分类")
	}
	a.requestCategoryDeletion(1)
	a.confirmCategoryDeletion()
	categoryManagerDone(h)
	if len(a.mangas) != 3 || !slices.Equal(a.mangaByID(1).categories, []int{2}) || len(a.mangaByID(2).categories) != 0 || !a.mangaByID(2).inCategory(a.defaultCategory(), a.defaultCategory()) {
		t.Fatal("删除分类移出了作品、覆盖了其他分类，或没有回默认分类")
	}
	if !slices.Equal(stray.categories, []int{2}) || !slices.Equal(detailManga.categories, []int{2}) || len(readerManga.categories) != 0 {
		t.Fatal("非书库缓存还留着已删除分类，或丢掉了有效关联")
	}
	if m.find(1) != nil || m.remove != nil || a.shelf.category != allCategories || h.fake.Requests("RemoveLibraryMangas") != 0 {
		t.Fatal("分类删除没有同步目录或筛选，或误发移出书库操作")
	}
}

func TestCategoryManagerRefreshFailuresRecoverWithReadsOnly(t *testing.T) {
	for _, failed := range []string{"CategoriesFull", "Library", "两者"} {
		t.Run(failed, func(t *testing.T) {
			h := categoryManagerHarness(t, nil)
			a, m := h.a, h.a.categoryManager
			var fail atomic.Bool
			fail.Store(true)
			extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
				if fail.Load() && (op == failed || failed == "两者" && (op == "CategoriesFull" || op == "Library")) {
					http.Error(w, "刷新失败（测试）", http.StatusBadGateway)
					return true
				}
				return false
			})
			fresh := apitest.FakeManga(1)
			fresh.Title = "服务端新标题"
			h.fake.SetManga(1, fresh)
			a.createCategory("新增分类")
			categoryManagerDone(h)
			if m.state.loaded || m.state.err == nil || !strings.Contains(m.actionStatus.text(zh), zh.LibraryCategoryRefreshIncomplete()) || !strings.Contains(m.actionStatus.text(zh), "重试读取") {
				t.Fatalf("刷新失败没有独立反馈 %+v", m)
			}
			if (m.find(3) != nil) != (failed == "Library") || (a.mangaByID(1).title == fresh.Title) != (failed == "CategoriesFull") {
				t.Fatal("读取成功的一侧未同步，或失败的一侧没有保留旧数据")
			}
			a.createCategory("新增分类")
			if a.libraryWriting {
				t.Fatal("刷新未恢复时允许再次创建，可能重复写入")
			}
			fail.Store(false)
			a.loadCategoryManager()
			h.until("只读恢复分类与书库", func() bool { return m.state.loaded })
			if len(m.items) != 4 || m.find(3) == nil || a.mangaByID(1).title != fresh.Title || len(a.categories) != 4 || h.fake.Requests("CreateCategory") != 1 {
				t.Fatal("读取重试未恢复两份缓存，或重复执行了新建")
			}
		})
	}
}

func TestCategoryManagerCategoryRefreshPrunesOrphansWhenLibraryFails(t *testing.T) {
	h := categoryManagerHarness(t, nil)
	a := h.a
	old := a.mangaByID(1)
	a.strays = map[int]*manga{601: {id: 601, categories: []int{1, 2}}}
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op == "Library" {
			http.Error(w, "书库刷新失败（测试）", http.StatusBadGateway)
			return true
		}
		return false
	})
	a.requestCategoryDeletion(1)
	a.confirmCategoryDeletion()
	categoryManagerDone(h)
	if a.categoryManager.find(1) != nil || a.mangaByID(1) != old || len(old.categories) != 0 || !slices.Equal(a.strays[601].categories, []int{2}) || a.categoryManager.state.err == nil {
		t.Fatal("分类刷新成功但书库失败时没有清理孤儿分类，或没有保留旧作品")
	}
}

func TestCategoryManagerWriteFailureRereadsPartialChangesAndAllowsRetry(t *testing.T) {
	h := categoryManagerHarness(t, nil)
	var fail atomic.Bool
	fail.Store(true)
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op == "UpdateCategory" && fail.Load() {
			h.fake.SetCategories([]apitest.Category{{ID: 0, Name: "Default", Default: true}, {ID: 1, Name: "已部分写入", Order: 1}, {ID: 2, Name: "完结", Order: 2}})
			_, _ = io.WriteString(w, `{"data":null,"errors":[{"message":"写入后出错（测试）"}]}`)
			return true
		}
		return false
	})
	h.a.renameCategory(1, "已部分写入")
	categoryManagerDone(h)
	m := h.a.categoryManager
	if m.find(1).name != "已部分写入" || h.a.categories[1].name != "已部分写入" || !strings.Contains(m.actionStatus.text(zh), "未确认完成") || !m.state.loaded {
		t.Fatal("写失败没有消化服务端部分变化，或误报成功")
	}
	fail.Store(false)
	h.a.renameCategory(1, "重试名称")
	categoryManagerDone(h)
	if m.find(1).name != "重试名称" || !strings.HasSuffix(m.actionStatus.text(zh), "完成") {
		t.Fatal("写入失败后无法重试")
	}
}

func TestCategoryManagerRejectsNullAndUnconfirmedResponses(t *testing.T) {
	for _, tc := range []struct {
		op, body string
	}{
		{"CreateCategory", `{"data":null}`},
		{"CreateCategory", `{"data":{"createCategory":{"category":null}}}`},
		{"UpdateCategory", `{"data":{"updateCategory":null}}`},
		{"MoveCategory", `{"data":{"updateCategoryOrder":{"categories":[]}}}`},
		{"DeleteCategory", `{"data":{"deleteCategory":null}}`},
		{"DeleteCategory", `{"data":{"deleteCategory":{"category":null}}}`},
	} {
		t.Run(tc.op+tc.body, func(t *testing.T) {
			h := categoryManagerHarness(t, nil)
			reads := h.fake.Requests("CategoriesFull")
			libraryReads := h.fake.Requests("Library")
			extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
				if op == tc.op {
					_, _ = io.WriteString(w, tc.body)
					return true
				}
				return false
			})
			switch tc.op {
			case "CreateCategory":
				h.a.createCategory("新增分类")
			case "UpdateCategory":
				h.a.renameCategory(1, "新名称")
			case "MoveCategory":
				h.a.moveCategory(1, 1)
			case "DeleteCategory":
				h.a.requestCategoryDeletion(1)
				h.a.confirmCategoryDeletion()
			}
			categoryManagerDone(h)
			m := h.a.categoryManager
			if !strings.Contains(m.actionStatus.text(zh), "未确认完成") || len(m.items) != 3 || m.find(1).name != "在追" || h.fake.Requests("CategoriesFull") != reads+1 || h.fake.Requests("Library") != libraryReads+1 {
				t.Fatalf("空结果误报成功或跳过重读 %+v", m)
			}
		})
	}
}

func TestCategoryManagerAllowsAlreadyDeletedNullRecord(t *testing.T) {
	h := categoryManagerHarness(t, nil)
	h.fake.SetCategories([]apitest.Category{{ID: 0, Name: "Default", Default: true}, {ID: 2, Name: "完结", Order: 2}})
	h.a.requestCategoryDeletion(1)
	h.a.confirmCategoryDeletion()
	categoryManagerDone(h)
	if m := h.a.categoryManager; m.find(1) != nil || m.remove != nil || !strings.HasSuffix(m.actionStatus.text(zh), "完成") {
		t.Fatalf("已经删除的合法空记录没有被接受 %+v", m)
	}
}

func TestCategoryManagerRefreshSynchronizesRefsAndRetainsCoverRetry(t *testing.T) {
	h := categoryManagerHarness(t, nil)
	a := h.a
	old := a.mangaByID(1)
	old.requested = true
	copyForDetail, copyForReader, copyForStray := *old, *old, *old
	a.detail = &detail{m: &copyForDetail}
	a.reader = &reader{d: &detail{m: &copyForReader}}
	a.strays = map[int]*manga{1: &copyForStray}
	covered := a.mangaByID(2)
	covered.image = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	covered.requested, covered.tinted, covered.hue = true, true, .2
	cover := covered.image
	fresh := apitest.FakeManga(1)
	fresh.Title = "新作品资料"
	h.fake.SetManga(1, fresh)
	a.renameCategory(1, "新分类名称")
	categoryManagerDone(h)
	if a.mangaByID(1) != old || old.requested || old.image != nil || a.mangaByID(2) != covered || covered.image != cover || !covered.tinted || covered.hue != .2 {
		t.Fatal("作品身份或已有封面丢失，或无图的失败请求无法重试")
	}
	for _, ref := range []*manga{old, a.detail.m, a.reader.d.m, a.strays[1]} {
		if ref.title != fresh.Title || !slices.Equal(ref.categories, []int{1}) || ref.total == 0 {
			t.Fatal("同 ID 作品缓存没有同步")
		}
	}
	a.wantCover(old)
	h.until("无图封面重新请求", func() bool { return old.image != nil })
	if !old.requested {
		t.Fatal("刷新后封面没有重新入队")
	}
}

func TestCategoryManagerWriteExcludesOtherLibraryActionsThroughRefresh(t *testing.T) {
	h := categoryManagerHarness(t, nil)
	a := h.a
	ready, release := gateDownloadResponse(t, h, "Library")
	a.createCategory("新增分类")
	waitGatedResponse(t, ready)
	reads := h.fake.Requests("CategoriesFull")
	a.createCategory("不能并发")
	a.renameCategory(1, "不能并发")
	a.changeLibraryCategory([]int{1}, 2, true)
	a.markLibrary([]int{1}, true)
	a.removeLibrary([]int{1})
	a.loadCategoryManager()
	a.loadLibrary()
	if !a.libraryWriting || h.fake.Requests("UpdateCategory") != 0 || h.fake.Requests("SetLibraryCategories") != 0 || h.fake.Requests("LibraryChapterStates") != 0 || h.fake.Requests("RemoveLibraryMangas") != 0 || h.fake.Requests("CategoriesFull") != reads {
		t.Fatal("分类写入后的刷新没有继续保护互斥")
	}
	close(release)
	categoryManagerDone(h)
	ready, release = gateDownloadResponse(t, h, "SetLibraryCategories")
	a.changeLibraryCategory([]int{1}, 2, true)
	waitGatedResponse(t, ready)
	a.createCategory("不能并发")
	close(release)
	h.until("普通书库写操作结束", func() bool { return !a.libraryWriting })
	if h.fake.Requests("CreateCategory") != 1 {
		t.Fatal("已有书库写入时分类仍能并发写入")
	}
}

func TestCategoryManagerOldLibraryCannotRestoreDeletedCategory(t *testing.T) {
	h := categoryManagerHarness(t, nil)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "Library")
	h.a.loadLibrary()
	waitGatedResponse(t, ready)
	h.a.requestCategoryDeletion(1)
	h.a.confirmCategoryDeletion()
	categoryManagerDone(h)
	close(release)
	// 书库回调之后还会重读作品标记，结果数不止 2；书库回调清掉 busy
	h.until("旧书库回调返回", func() bool { return *applied >= 2 && !h.a.busy })
	if h.a.categoryManager.find(1) != nil || slices.Contains(h.a.mangaByID(1).categories, 1) || slices.ContainsFunc(h.a.categories, func(c category) bool { return c.id == 1 }) {
		t.Fatal("旧书库响应恢复了已删除分类")
	}
}

func TestCategoryManagerSessionResetDiscardsOldWriteAndClearsState(t *testing.T) {
	h := categoryManagerHarness(t, nil)
	applied := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "CreateCategory")
	h.a.createCategory("旧会话分类")
	waitGatedResponse(t, ready)
	h.a.resetSession()
	h.a.toasts = nil
	close(release)
	// 不出帧地等回调：出了帧排着的提示就交给窗口了，看不出旧会话有没有说话
	h.drain("旧会话写回调返回", func() bool { return *applied == 1 })
	if h.a.categoryManager != nil || h.a.libraryWriting || len(h.a.mangas) != 0 || len(h.a.categories) != 0 || len(h.a.toasts) != 0 {
		t.Fatal("会话切换没有清理分类状态，或晚到写结果污染了新会话")
	}
}

func TestCategoryLibraryRefreshPreservesConfirmedReadingProgress(t *testing.T) {
	for _, categoryRefresh := range []bool{false, true} {
		name := "书库刷新"
		if categoryRefresh {
			name = "分类刷新"
		}
		t.Run(name, func(t *testing.T) {
			h := categoryManagerHarness(t, nil)
			a := h.a
			m := a.mangaByID(1)
			before := m.unread
			detailManga, readerManga := *m, *m
			a.detail = &detail{m: &detailManga, chapters: []chapter{{id: 1002}}}
			a.reader = &reader{d: &detail{m: &readerManga, chapters: []chapter{{id: 1002}}}}
			ready, release := gateDownloadResponse(t, h, "Library")
			if categoryRefresh {
				a.loadCategoryManager()
			} else {
				a.loadLibrary()
			}
			waitGatedResponse(t, ready)
			a.progress().Set(progress.Write{Chapter: 1002, Page: 3, Read: true})
			a.progress().Flush()
			h.until("进度已保存", func() bool { return m.unread == before-1 })
			close(release)
			h.until("旧书库响应已处理", func() bool { return !a.busy && !a.categoryManager.state.loading })
			if m.unread != before-1 || detailManga.unread != before-1 || readerManga.unread != before-1 || !a.detail.chapters[0].read || !a.reader.d.chapters[0].read {
				t.Fatal("旧书库响应覆盖了书库、详情或阅读器中已确认的进度")
			}
			zero := 0
			if _, err := suwayomi.MarkChapters(a.sessionCtx, a.gql(), []int{1002}, false, &zero); err != nil {
				t.Fatal(err)
			}
			a.loadLibrary()
			h.until("后续刷新接受新进度", func() bool { return !a.busy && m.unread == before })
		})
	}
}
