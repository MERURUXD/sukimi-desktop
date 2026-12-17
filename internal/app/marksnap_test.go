package app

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
	h.until("library and marks", func() bool {
		return len(h.a.visible) == 3 && h.a.marksReady(marks.NSFW) && h.a.marksReady(marks.Favorite)
	})
	h.until("marks snapshot saved", func() bool {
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
	h.until("library and marks from snapshot", func() bool {
		return h.a.libraryLoaded && h.a.marksShown(marks.NSFW) && h.a.mangaByID(1) != nil
	})
	if h.a.marksReady(marks.NSFW) {
		t.Fatal("Marks were considered ready before loading finished")
	}
	if !h.a.nsfwBlurred(h.a.mangaByID(1)) || h.a.nsfwBlurred(h.a.mangaByID(3)) {
		t.Fatal("Only the title previously marked NSFW should be blurred")
	}
	if items := h.a.favoriteItems(); len(items) != 1 || items[0].id != 2 {
		t.Fatalf("Favorites should list title 2 from the snapshot; got %d titles", len(items))
	}
	writes := h.fake.Requests("SetGlobalMeta") + h.fake.Requests("SetGlobalMetas") + h.fake.Requests("DeleteGlobalMetas")
	h.a.setFavorites([]int{3}, true)
	if got := h.fake.Requests("SetGlobalMeta") + h.fake.Requests("SetGlobalMetas") + h.fake.Requests("DeleteGlobalMetas"); got != writes {
		t.Fatal("A server write was made using marks from the snapshot")
	}
	release()
	h.until("latest version shown", func() bool { return h.a.marksReady(marks.NSFW) && h.a.marksReady(marks.Favorite) })
	h.until("library refreshed", func() bool { return !h.a.libraryStale })
	if h.a.isNSFW(h.a.mangaByID(1)) {
		t.Fatal("The fresh marks did not remove an NSFW mark cleared elsewhere")
	}
}

func TestMarksSnapDroppedOnSignOut(t *testing.T) {
	h := marksSnapHarness(t)
	h.a.signOut()
	var s marksSnap
	if h.a.snaps.Load(marksSnapName, h.owner(), marksSnapFormat, &s) {
		t.Fatal("Marks snapshot remained after sign-out")
	}
}

// 整个分类标的 NSFW 要靠书库里的分类才判断得了：标记快照先到、书库还没到时照旧全部模糊。
func TestMarksSnapBlursUntilLibraryArrives(t *testing.T) {
	h := snapHarness(t, "NONE")
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWCategoryKey(2)), "1") // 作品 2 在「完结」
	h.connect()
	h.until("marks snapshot saved", func() bool {
		var s marksSnap
		return h.a.snaps.Load(marksSnapName, h.owner(), marksSnapFormat, &s) && s.Values[marks.NSFWCategoryKey(2)] == "1"
	})
	h.a.snaps.Remove(h.a.snaps.Ticket(), librarySnapName)
	release := h.fake.Hold("Library")
	defer release()
	h.a.connect()
	h.until("snapshot marks applied first", func() bool { return h.a.marksShown(marks.NSFW) })
	if h.a.libraryLoaded {
		t.Fatal("Library request did not remain blocked")
	}
	// 首页、本周更新里的作品对象不带分类
	if !h.a.nsfwBlurred(&manga{id: 2, title: "虚构作品 2"}) {
		t.Fatal("Before the library loaded, snapshot marks unblurred titles in an NSFW category")
	}
	release()
	h.until("library data received", func() bool { return h.a.libraryLoaded && h.a.mangaByID(2) != nil })
	if !h.a.nsfwBlurred(h.a.mangaByID(2)) || h.a.nsfwBlurred(h.a.mangaByID(3)) {
		t.Fatal("Only title 2 in the NSFW category should be blurred after the library loads")
	}
}
