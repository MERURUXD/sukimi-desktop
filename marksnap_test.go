//go:build mygo1pending

package main

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// marksSnapHarness 连上一次（作品 1 标了 NSFW、作品 2 特别关心），等标记快照存好。
func marksSnapHarness(t *testing.T) *harness {
	t.Helper()
	h := snapHarness(t, "NONE")
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)), "1")
	h.fake.SetGlobalMeta(favoriteKey(2), "1700000000")
	h.connect()
	h.until("书库和标记", func() bool {
		return len(h.a.visible) == 3 && h.a.marksReady(marks.NSFW) && h.a.marksReady(marks.Favorite)
	})
	h.until("标记快照存好", func() bool {
		var s marksSnap
		return h.a.snaps.Load(marksSnapName, h.owner(), marksSnapFormat, &s) &&
			s.Values[marks.NSFWMangaKey(1)] == "1" && s.Values[marks.Key(marks.Favorite, 2)] != ""
	})
	return h
}

// 重新连上时先按上次的标记显示：只模糊标了 NSFW 的那部，特别关心照列；写标记仍等最新的。
func TestMarksSnapShownUntilFreshArrives(t *testing.T) {
	h := marksSnapHarness(t)
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)), "")
	release := h.fake.Hold("GlobalMetas")
	defer release()
	h.a.connect()
	h.until("快照里的书库和标记", func() bool {
		return h.a.libraryLoaded && h.a.marksShown(marks.NSFW) && h.a.mangaByID(1) != nil
	})
	if h.a.marksReady(marks.NSFW) {
		t.Fatal("标记还没读回来就算就绪了")
	}
	if !h.a.nsfwBlurred(h.a.mangaByID(1)) || h.a.nsfwBlurred(h.a.mangaByID(3)) {
		t.Fatal("应只模糊上次标了 NSFW 的那部")
	}
	if items := h.a.favoriteItems(); len(items) != 1 || items[0].id != 2 {
		t.Fatalf("特别关心应按上次的列出作品 2：%d 部", len(items))
	}
	writes := h.fake.Requests("SetGlobalMeta") + h.fake.Requests("SetGlobalMetas") + h.fake.Requests("DeleteGlobalMetas")
	h.a.setFavorites([]int{3}, true)
	if got := h.fake.Requests("SetGlobalMeta") + h.fake.Requests("SetGlobalMetas") + h.fake.Requests("DeleteGlobalMetas"); got != writes {
		t.Fatal("按快照里的标记写了服务端")
	}
	release()
	h.until("换成最新的", func() bool { return h.a.marksReady(marks.NSFW) && h.a.marksReady(marks.Favorite) })
	h.until("库也是最新的", func() bool { return !h.a.libraryStale })
	if h.a.isNSFW(h.a.mangaByID(1)) {
		t.Fatal("别处取消的 NSFW 标记没跟着最新的去掉")
	}
}

func TestMarksSnapDroppedOnSignOut(t *testing.T) {
	h := marksSnapHarness(t)
	h.a.signOut()
	var s marksSnap
	if h.a.snaps.Load(marksSnapName, h.owner(), marksSnapFormat, &s) {
		t.Fatal("退出登录后标记快照还在")
	}
}

// 整个分类标的 NSFW 要靠书库里的分类才判断得了：标记快照先到、书库还没到时照旧全部模糊。
func TestMarksSnapBlursUntilLibraryArrives(t *testing.T) {
	h := snapHarness(t, "NONE")
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWCategoryKey(2)), "1") // 作品 2 在「完结」
	h.connect()
	h.until("标记快照存好", func() bool {
		var s marksSnap
		return h.a.snaps.Load(marksSnapName, h.owner(), marksSnapFormat, &s) && s.Values[marks.NSFWCategoryKey(2)] == "1"
	})
	h.a.snaps.Remove(h.a.snaps.Ticket(), librarySnapName)
	release := h.fake.Hold("Library")
	defer release()
	h.a.connect()
	h.until("先按快照里的标记", func() bool { return h.a.marksShown(marks.NSFW) })
	if h.a.libraryLoaded {
		t.Fatal("书库没挂住")
	}
	// 首页、本周更新里的作品对象不带分类
	if !h.a.nsfwBlurred(&manga{id: 2, title: "虚构作品 2"}) {
		t.Fatal("书库还没到就按标记放开了整个分类标 NSFW 的作品")
	}
	release()
	h.until("书库到了", func() bool { return h.a.libraryLoaded && h.a.mangaByID(2) != nil })
	if !h.a.nsfwBlurred(h.a.mangaByID(2)) || h.a.nsfwBlurred(h.a.mangaByID(3)) {
		t.Fatal("书库到了以后应只模糊分类标了 NSFW 的作品 2")
	}
}
