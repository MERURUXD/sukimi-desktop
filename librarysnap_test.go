package main

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// snapHarness 连上一次，等书库快照存好。
func snapHarness(t *testing.T, auth string) *harness {
	t.Helper()
	h := newHarness(t, auth, nil, "")
	h.useSnaps()
	return h
}

// useSnaps 给测试开一个临时快照目录；删目录前等后台排着的写盘做完（Load 排在它们后面）。
func (h *harness) useSnaps() {
	snaps := openSnaps(h.t.TempDir())
	h.a.snaps = snaps
	h.t.Cleanup(func() { snaps.Load("", backend.Account{}, "", new(any)) })
}

func (h *harness) snapSaved() bool {
	_, ok := loadLibrarySnap(h.a.snaps, h.owner(), backend.Suwayomi)
	return ok
}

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
	// 失败和读快照谁先到都有可能：失败先到时快照照样补上
	h.until("刷新失败且显示快照", func() bool { return h.a.libraryErr != nil && !h.a.busy && h.a.libraryStale })
	if len(h.a.visible) != 3 {
		t.Fatalf("刷新失败时应留着快照：stale=%t 显示 %d 部", h.a.libraryStale, len(h.a.visible))
	}
	h.settle()
	if !h.tt.HasText(h.a.libraryErr(h.a.messages())) {
		t.Fatal("刷新失败没在书库标题下说")
	}
	h.fake.SetFailOperation("Library", false)
	h.a.loadLibrary()
	h.until("重试成功", func() bool { return !h.a.libraryStale && h.a.libraryErr == nil && !h.a.busy })
}

func TestLibrarySnapNotUsedAfterLoginAndDroppedOnSignOut(t *testing.T) {
	h := snapHarness(t, "UI_LOGIN")
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.settle()
	h.login(apitest.Password)
	h.until("书库", func() bool { return len(h.a.visible) == 3 })
	h.until("快照存好", h.snapSaved)

	act(func() { h.a.signOut() })()
	if h.snapSaved() {
		t.Fatal("退出登录后快照还在")
	}

	// 上一个账号留下的快照：重新登录（可能是另一个人）时不显示，并且删掉
	lib := backend.Library{Categories: []backend.Category{}, Manga: []backend.Manga{{}}}
	act(func() {
		h.a.snaps.Save(h.a.snaps.Ticket(), librarySnapName, h.owner(), snapVersion(backend.Suwayomi, librarySnapFormat), &lib)
	})()
	if !h.snapSaved() {
		t.Fatal("没能造出旧快照")
	}
	release := h.fake.Hold("Library")
	defer release()
	h.settle()
	act(func() { h.a.username = "" })() // 退出登录后用户名还留在框里
	h.login(apitest.Password)
	h.until("进主界面", func() bool { return h.a.screen == screenMain })
	h.settle()
	if h.snapSaved() || h.a.libraryStale || len(h.a.mangas) != 0 {
		t.Fatalf("登录后用了旧快照：快照在 %t，stale=%t，书库 %d 部", h.snapSaved(), h.a.libraryStale, len(h.a.mangas))
	}
}

// 缺分类或作品列表的快照（字段是后加的）不用。
func TestLibrarySnapNeedsFullResponse(t *testing.T) {
	s := openSnaps(t.TempDir())
	version := snapVersion(backend.Suwayomi, librarySnapFormat)
	lib := backend.Library{Manga: []backend.Manga{}}
	s.Save(s.Ticket(), librarySnapName, suwayomiAccount("http://a.test"), version, &lib)
	if _, ok := loadLibrarySnap(s, suwayomiAccount("http://a.test"), backend.Suwayomi); ok {
		t.Fatal("没有分类列表的快照被用了")
	}
	lib.Categories = []backend.Category{}
	s.Save(s.Ticket(), librarySnapName, suwayomiAccount("http://a.test"), version, &lib)
	if _, ok := loadLibrarySnap(s, suwayomiAccount("http://a.test"), backend.Suwayomi); !ok {
		t.Fatal("完整的快照读不到")
	}
	if _, ok := loadLibrarySnap(s, suwayomiAccount("http://a.test"), backend.Shiki); ok {
		t.Fatal("另一种后端的快照被用了")
	}
	if openSnaps("") != nil {
		t.Fatal("没有目录时应不存快照")
	}
}

// 快照里读完了、服务端上又有新话：快照期间不能按快照的未读数把稍后再看自动移出。
func TestLaterSweepWaitsForFreshLibrary(t *testing.T) {
	h := snapHarness(t, "NONE")
	key := apitest.AccountKey(apitest.UserID, marks.Key(marks.Later, 1))
	h.fake.SetGlobalMeta(key, "1700000000")
	caught := apitest.FakeManga(1)
	caught.Unread, caught.LastReadAt = 0, 1_760_000_000
	h.fake.SetManga(1, caught)
	h.a.cfg.LaterAutoRemove = "off"
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 3 })
	h.until("快照存好", h.snapSaved)

	h.a.cfg.LaterAutoRemove = ""
	unread := caught
	unread.Unread = 3
	h.fake.SetManga(1, unread)
	release := h.fake.Hold("Library")
	defer release()
	h.a.connect()
	h.until("快照里的稍后再看", func() bool { return h.a.libraryStale && len(h.a.laterItems()) == 1 && !h.a.laterList.busy })
	h.settle()
	release()
	h.until("最新书库", func() bool { return !h.a.libraryStale && !h.a.busy })
	h.settle()
	if _, ok := h.fake.GlobalMeta(key); !ok || h.fake.Requests("DeleteGlobalMetas") != 0 {
		t.Fatal("按快照里过时的未读数把稍后再看移出了")
	}
}

// 快照期间按快照里的分类算单部 NSFW 的值会写错：先挡下。
func TestNSFWMangaWriteWaitsForFreshLibrary(t *testing.T) {
	h := snapHarness(t, "NONE")
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 3 })
	h.until("快照存好", h.snapSaved)
	release := h.fake.Hold("Library")
	defer release()
	h.a.connect()
	h.until("快照与标记", func() bool { return h.a.libraryStale && h.a.marksReady(marks.NSFW) })
	writes := h.fake.Requests("SetGlobalMeta") + h.fake.Requests("SetGlobalMetas") + h.fake.Requests("DeleteGlobalMetas")
	h.a.setNSFW([]*manga{h.a.mangaByID(1)}, true)
	h.until("挡下的提示", func() bool { return h.tt.HasText(zh.LibraryStillRefreshing()) })
	if got := h.fake.Requests("SetGlobalMeta") + h.fake.Requests("SetGlobalMetas") + h.fake.Requests("DeleteGlobalMetas"); got != writes {
		t.Fatal("快照期间改了单部 NSFW 标记")
	}
}

// 最新书库没取到时不拿快照算离开期间的更新，也不把离开时间消耗掉，重试成功后照常提示。
func TestAwayCheckWaitsForFreshLibrary(t *testing.T) {
	h := snapHarness(t, "NONE")
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 3 })
	h.until("快照存好", h.snapSaved)

	h.a.cfg.LeftAt, h.a.cfg.LeftUser = 1_750_000_000, apitest.UserID
	h.fake.SetFailOperation("Library", true)
	h.a.connect()
	h.until("刷新失败且标记已读", func() bool { return h.a.libraryErr != nil && !h.a.busy && h.a.marksReady(marks.Favorite) })
	h.settle()
	if h.a.awayState.since == 0 || h.a.awayState.shown != 0 {
		t.Fatalf("刷新失败时按快照算了离开提醒：since=%d shown=%d", h.a.awayState.since, h.a.awayState.shown)
	}
	h.fake.SetFailOperation("Library", false)
	h.a.loadLibrary()
	h.until("重试后提示离开期间的更新", func() bool { return h.a.awayState.shown > 0 })
}

// 快照里在书库、读完了；之后被移出书库又有了新话：最新书库里没有它，不能按快照里那份把稍后再看移出。
func TestLaterSweepUsesFreshDataForWorkLeftLibrary(t *testing.T) {
	h := snapHarness(t, "NONE")
	key := apitest.AccountKey(apitest.UserID, marks.Key(marks.Later, 3))
	h.fake.SetGlobalMeta(key, "1700000000")
	caught := apitest.FakeManga(3)
	caught.Unread, caught.LastReadAt = 0, 1_760_000_000
	h.fake.SetManga(3, caught)
	h.a.cfg.LaterAutoRemove = "off"
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 3 })
	h.until("快照存好", h.snapSaved)

	h.a.cfg.LaterAutoRemove = ""
	unread := caught
	unread.Unread = 3
	h.fake.SetManga(3, unread)
	h.fake.Mangas = 2
	release := h.fake.Hold("Library")
	defer release()
	h.a.connect()
	h.until("快照里的稍后再看", func() bool { return h.a.libraryStale && len(h.a.laterItems()) == 1 && !h.a.laterList.busy })
	release()
	h.until("最新书库与重新同步", func() bool {
		return !h.a.libraryStale && !h.a.busy && !h.a.laterList.busy && len(h.a.mangas) == 2
	})
	h.settle()
	if _, ok := h.fake.GlobalMeta(key); !ok || h.fake.Requests("DeleteGlobalMetas") != 0 {
		t.Fatal("按快照里那份把已移出书库的作品从稍后再看移出了")
	}
	if items := h.a.laterItems(); len(items) != 1 || items[0].unread != 3 {
		t.Fatal("稍后再看里不是最新的那份")
	}
}
