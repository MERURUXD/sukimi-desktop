package main

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
)

// snapHarness 连上一次，等书库快照存好。
func snapHarness(t *testing.T, auth string) *harness {
	t.Helper()
	h := newHarness(t, auth, nil, "")
	h.a.libSnap = newLibrarySnap(t.TempDir())
	return h
}

func (h *harness) snapSaved() bool { return h.a.libSnap.load(h.url) != nil }

func unreadOf(h *harness, id int) int {
	if m := h.a.mangaByID(id); m != nil {
		return m.unread
	}
	return -1
}

func TestLibrarySnapShownUntilFreshArrives(t *testing.T) {
	h := snapHarness(t, "NONE")
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 3 })
	h.until("快照存好", h.snapSaved)
	titles := shownTitles(h)
	oldUnread := unreadOf(h, 1)

	changed := apitest.FakeManga(1)
	changed.Unread = oldUnread + 5
	h.fake.SetManga(1, changed)
	h.fake.Mangas = 4
	release := h.fake.Hold("Library")
	defer release()
	h.a.connect()
	h.until("先显示快照", func() bool { return h.a.libraryStale && len(h.a.visible) == 3 })
	if got := shownTitles(h); !slices.Equal(got, titles) {
		t.Fatalf("快照里的书库是 %q，上次是 %q", got, titles)
	}
	if unreadOf(h, 1) != oldUnread {
		t.Fatal("快照期间未读数不是上次的")
	}
	if !h.a.busy {
		t.Fatal("快照期间应仍在载入，离开提醒等最新书库再算")
	}
	h.until("快照的封面", h.coversLoaded)

	h.a.markLibrary([]int{1}, true)
	h.until("挡下的提示", func() bool { return h.tt.HasText(zh.LibraryStillRefreshing()) })
	if h.a.libraryWriting || h.fake.Requests("LibraryChapterStates") != 0 || h.fake.Requests("MarkChapters") != 0 {
		t.Fatal("快照期间不该改书库")
	}

	release()
	h.until("换成最新的", func() bool { return !h.a.libraryStale && !h.a.busy && len(h.a.visible) == 4 })
	if unreadOf(h, 1) != oldUnread+5 {
		t.Fatalf("最新书库的未读数是 %d，应为 %d", unreadOf(h, 1), oldUnread+5)
	}
	if !h.a.startLibraryAction() {
		t.Fatal("最新书库到了以后仍不让改书库")
	}
	h.a.endLibraryWrite()
}

func TestLibrarySnapStaysWhenRefreshFails(t *testing.T) {
	h := snapHarness(t, "NONE")
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 3 })
	h.until("快照存好", h.snapSaved)
	h.fake.SetFailOperation("Library", true)
	h.a.connect()
	h.until("刷新失败", func() bool { return h.a.libraryErr != "" && !h.a.busy })
	if !h.a.libraryStale || len(h.a.visible) != 3 {
		t.Fatalf("刷新失败时应留着快照：stale=%t 显示 %d 部", h.a.libraryStale, len(h.a.visible))
	}
	h.settle()
	if !h.tt.HasText(h.a.libraryErr) {
		t.Fatal("刷新失败没在书库标题下说")
	}
	h.fake.SetFailOperation("Library", false)
	h.a.loadLibrary()
	h.until("重试成功", func() bool { return !h.a.libraryStale && h.a.libraryErr == "" && !h.a.busy })
}

func TestLibrarySnapNotUsedAfterLoginAndDroppedOnSignOut(t *testing.T) {
	h := snapHarness(t, "UI_LOGIN")
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.settle()
	h.login(apitest.Password)
	h.until("书库", func() bool { return len(h.a.visible) == 3 })
	h.until("快照存好", h.snapSaved)

	h.a.signOut()
	if h.snapSaved() {
		t.Fatal("退出登录后快照还在")
	}

	// 上一个账号留下的快照：重新登录（可能是另一个人）时不显示，并且删掉
	var r api.LibraryResponse
	r.Categories.Nodes = []api.LibraryCategoriesCategoryNodeListNodesCategoryType{}
	r.Mangas.Nodes = []api.LibraryMangasMangaNodeListNodesMangaType{{}}
	h.a.libSnap.save(h.a.libSnap.current(), h.url, &r)
	if !h.snapSaved() {
		t.Fatal("没能造出旧快照")
	}
	release := h.fake.Hold("Library")
	defer release()
	h.settle()
	h.a.username = "" // 退出登录后用户名还留在框里
	h.login(apitest.Password)
	h.until("进主界面", func() bool { return h.a.screen == screenMain })
	h.settle()
	if h.snapSaved() || h.a.libraryStale || len(h.a.mangas) != 0 {
		t.Fatalf("登录后用了旧快照：快照在 %t，stale=%t，书库 %d 部", h.snapSaved(), h.a.libraryStale, len(h.a.mangas))
	}
}

func TestLibrarySnapFileChecks(t *testing.T) {
	s := newLibrarySnap(t.TempDir())
	var r api.LibraryResponse
	r.Categories.Nodes = []api.LibraryCategoriesCategoryNodeListNodesCategoryType{}
	r.Mangas.Nodes = []api.LibraryMangasMangaNodeListNodesMangaType{}
	s.save(s.current(), "http://a.test", &r)
	if s.load("http://a.test") == nil {
		t.Fatal("同一台服务端读不到快照")
	}
	if s.load("http://b.test") != nil {
		t.Fatal("另一台服务端读到了这台的快照")
	}
	// 删之前排队的存不能把删掉的写回去
	epoch := s.current()
	s.drop()
	s.save(epoch, "http://a.test", &r)
	if s.load("http://a.test") != nil {
		t.Fatal("删掉以后又被之前排队的存写了回去")
	}
	if newLibrarySnap("") != nil {
		t.Fatal("没有目录时应不存快照")
	}
	var off *librarySnap
	off.save(0, "http://a.test", &r)
	off.drop()
	if off.load("http://a.test") != nil {
		t.Fatal("nil 快照读到了内容")
	}
}
