package app

import (
	"image/color"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func favoriteKey(id int) string {
	return apitest.AccountKey(apitest.UserID, marks.Key(marks.Favorite, id))
}

func visibleIDs(h *harness) []int {
	var ids []int
	for _, m := range h.a.visible {
		ids = append(ids, m.id)
	}
	return ids
}

func TestFavoriteTabListsLibraryMarksAndPinsThem(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(favoriteKey(3), "1800000000")
	h.fake.SetGlobalMeta(favoriteKey(9), "1800000000") // 非书库作品不列出
	h.fake.SetGlobalMeta("sukimi.favorite.2.1", "1800000000")
	h.fake.SetGlobalMeta(favoriteKey(2), "坏值")
	h.connect()
	h.until("favorites badge", func() bool { return h.tt.HasText(zh.LibraryFavoriteTab(1)) })
	if got := visibleIDs(h); len(got) != 3 || got[0] != 3 {
		t.Fatalf("Favorites were not pinned in All: %v", got)
	}
	h.click(zh.LibraryFavoriteTab(1))
	h.until("Favorite titles", func() bool { return h.a.shelf.category == favoriteCategory && slices.Equal(visibleIDs(h), []int{3}) })
	h.fake.SetGlobalMeta(laterKey(1), "1800000000")
	h.a.loadMarks(marks.Later)
	h.until("both badges visible", func() bool { return h.tt.HasText(zh.LibraryLaterTab(1)) })
	tabs := h.a.cache.tabs
	if len(tabs) < 2 || tabs[len(tabs)-2].id != favoriteCategory || tabs[len(tabs)-1].id != laterCategory {
		t.Fatalf("Unexpected tab order: %v", tabs)
	}
}

func TestFavoriteToggleFromDetail(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") && h.a.marksReady(marks.Favorite) })
	if h.tt.HasText(zh.LibraryFavoriteTab(0)) {
		t.Fatal("The tab was visible with no favorites")
	}
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.LibraryFavorite())
	h.until("mark as favorite", func() bool {
		_, ok := h.fake.GlobalMeta(favoriteKey(1))
		return ok && h.a.isFavorite(1) && h.tt.HasText(zh.LibraryUnfavorite())
	})
	value, _ := h.fake.GlobalMeta(favoriteKey(1))
	if at, err := strconv.ParseInt(value, 10, 64); err != nil || at <= 0 {
		t.Fatalf("Mark timestamp was stored as %q; the web client expects integer seconds", value)
	}
	h.click(zh.LibraryUnfavorite())
	h.until("remove from favorites", func() bool {
		_, ok := h.fake.GlobalMeta(favoriteKey(1))
		return !ok && !h.a.isFavorite(1)
	})
}

func TestFavoriteBulkSetsInOneRequestAndSkipsOutsideLibrary(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 3 && h.a.marksReady(marks.Favorite) })
	h.a.setFavorites([]int{1, 2, 9}, true)
	h.until("write complete", func() bool { return h.a.isFavorite(1) && h.a.isFavorite(2) })
	if n := h.fake.Requests("SetGlobalMetas"); n != 1 {
		t.Fatalf("Bulk selection issued %d writes", n)
	}
	if _, ok := h.fake.GlobalMeta(favoriteKey(9)); ok {
		t.Fatal("A title outside the library was marked as a favorite")
	}
	v1, _ := h.fake.GlobalMeta(favoriteKey(1))
	v2, _ := h.fake.GlobalMeta(favoriteKey(2))
	if v1 == "" || v1 != v2 {
		t.Fatalf("Mark timestamps differ within one batch: %q %q", v1, v2)
	}
	if !h.a.allFavorite([]int{1, 2, 9}) || h.a.allFavorite([]int{1, 3}) {
		t.Fatal("The bulk action bar chose the wrong removal state")
	}
	h.a.setFavorites([]int{1, 2}, false)
	h.until("cancellation", func() bool { return !h.a.isFavorite(1) && !h.a.isFavorite(2) })
}

func TestFavoriteHiddenWithoutAccount(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.NoUser = true
	h.fake.SetGlobalMeta(favoriteKey(1), "1800000000")
	h.connect()
	h.until("library loads normally", func() bool { return len(h.a.visible) == 3 && h.a.marks.noUser })
	if h.tt.HasText(zh.LibraryFavoriteTab(1)) {
		t.Fatal("Favorites were visible without a known account")
	}
	h.a.setFavorites([]int{2}, true)
	h.settle()
	if h.fake.MetaWrites() != 0 {
		t.Fatal("A favorite mark was written without a known account")
	}
}

// 假数据中作品 1 最新章节抓取时间晚于作品 2。
func TestFavoriteAwayPromptAfterLongAbsence(t *testing.T) {
	h := newHarness(t, "NONE", nil, "self") // 换了服务端会清掉离开时间
	m1, m2 := apitest.FakeManga(1), apitest.FakeManga(2)
	h.a.cfg.LeftAt, h.a.cfg.LeftUser = (m1.FetchedAt+m2.FetchedAt)/2, apitest.UserID
	for _, id := range []int{1, 2} {
		h.fake.SetGlobalMeta(favoriteKey(id), "1700000000")
	}
	h.a.start() // 已记着这台服务端，启动直接连
	h.until("leave notice", func() bool { return h.tt.HasText(zh.LibraryFavoriteUpdates(1)) })
	h.click(zh.LibraryFavoriteUpdatesOpen(1))
	h.until("open Favorites", func() bool { return h.a.shelf.category == favoriteCategory && h.a.awayState.shown == 0 })
}

func TestFavoriteAwayPromptSkipsShortAbsenceAndOtherAccount(t *testing.T) {
	for name, left := range map[string]func(*config){
		"离开太短": func(c *config) { c.LeftAt, c.LeftUser = time.Now().Unix()-60, apitest.UserID },
		"别的账号": func(c *config) { c.LeftAt, c.LeftUser = 1, apitest.UserID+1 },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "self")
			left(h.a.cfg)
			h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
			h.a.start() // 已记着这台服务端，启动直接连
			h.until("updated reading progress", func() bool { return h.a.marksReady(marks.Favorite) && h.tt.HasText(zh.LibraryFavoriteTab(1)) })
			h.settle()
			if h.a.awayState.shown != 0 || h.a.awayState.since != 0 {
				t.Fatalf("Unexpected notification: %+v", h.a.awayState)
			}
		})
	}
}

func TestFavoriteAwayClearedOnServerSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cfg.LeftAt, h.a.cfg.LeftUser = 1, apitest.UserID
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("updated reading progress", func() bool { return h.tt.HasText(zh.LibraryFavoriteTab(1)) })
	h.settle()
	if h.a.cfg.LeftAt != 0 || h.a.awayState.shown != 0 {
		t.Fatalf("The departure timestamp from the old server was used after switching servers: %d %d", h.a.cfg.LeftAt, h.a.awayState.shown)
	}
}

func TestFavoriteAwayRecordsLeaveAndReloadsOnReturn(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("updated reading progress", func() bool { return h.tt.HasText(zh.LibraryFavoriteTab(1)) && !h.a.busy })
	h.a.leaveWindow()
	if h.a.cfg.LeftAt == 0 || h.a.cfg.LeftUser != apitest.UserID {
		t.Fatalf("The departure timestamp was not recorded: %d %d", h.a.cfg.LeftAt, h.a.cfg.LeftUser)
	}
	first := h.a.cfg.LeftAt
	h.a.leaveWindow()
	if h.a.cfg.LeftAt != first {
		t.Fatal("A duplicate leave event changed the departure timestamp")
	}
	loads := h.fake.Requests("Library")
	h.a.backToWindow()
	h.settle()
	if h.fake.Requests("Library") != loads || h.a.awayState.shown != 0 {
		t.Fatal("A short absence triggered a reload or notification")
	}
	h.a.leaveWindow()
	h.a.cfg.LeftAt = apitest.FakeManga(1).FetchedAt - 10
	h.a.backToWindow()
	h.until("Notification after reload", func() bool { return h.fake.Requests("Library") > loads && h.a.awayState.shown == 1 })
}

func TestFavoritesFirstKeepsOrderWithinGroups(t *testing.T) {
	list := []*manga{{id: 1}, {id: 2}, {id: 3}, {id: 4}}
	got := favoritesFirst(list, map[int]int64{4: 1, 2: 1})
	var ids []int
	for _, m := range got {
		ids = append(ids, m.id)
	}
	if !slices.Equal(ids, []int{2, 4, 1, 3}) {
		t.Fatalf("Order after moving favorites to the top: %v", ids)
	}
}

// 书库封面右上角带星标；排序菜单里能关掉「特别关心排在最前」
func TestFavoriteBadgeAndFirstSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(favoriteKey(3), "1800000000")
	h.connect()
	h.until("favorite pinned first", func() bool { got := visibleIDs(h); return len(got) == 3 && got[0] == 3 })
	if _, ok := h.tt.Find(zh.LibraryFavoriteBadge()); !ok {
		t.Fatalf("Missing favorite star on the cover; UI text: %q", h.tt.Texts())
	}
	h.click(zh.LibrarySort())
	h.tt.Advance(time.Second)
	h.click(zh.LibraryFavoriteFirst())
	h.until("favorite no longer pinned", func() bool { return visibleIDs(h)[0] != 3 })
	if h.a.cfg.FavoriteFirst != "off" {
		t.Errorf("Toggle persisted as %q", h.a.cfg.FavoriteFirst)
	}
}

// 更新、历史的右键菜单里能设特别关心、加稍后再看
func TestMarkEntriesInUpdatesAndHistoryMenus(t *testing.T) {
	h := updatesHarness(t, 1)
	h.until("marks loaded", func() bool { return h.a.marksReady(marks.Favorite) && h.a.marksReady(marks.Later) })
	pick := func(row, item string) {
		t.Helper()
		if err := h.tt.RightClick(row); err != nil {
			t.Fatal(err)
		}
		h.tt.Frame()
		h.click(item)
	}
	pick(zh.UpdatesGroupUnreadLabel("虚构作品 1", zh.UpdatesChapterCount(2), 2, zh.FormatToday(), "00:30"), zh.LibraryFavorite())
	h.until("mark as favorite", func() bool { _, ok := h.fake.GlobalMeta(favoriteKey(1)); return ok })
	pick(zh.UpdatesGroupUnreadLabel("虚构作品 1", zh.UpdatesChapterCount(2), 2, zh.FormatToday(), "00:30"), zh.LibraryReadLater())
	h.until("added to Read Later", func() bool { _, ok := h.fake.GlobalMeta(laterKey(1)); return ok })

	hh := historyHarness(t, nil)
	hh.until("marks loaded", func() bool { return hh.a.marksReady(marks.Later) })
	if err := hh.tt.RightClick("虚构作品 1"); err != nil {
		t.Fatal(err)
	}
	hh.tt.Frame()
	hh.click(zh.LibraryReadLater())
	hh.until("Added to Read Later from History", func() bool { _, ok := hh.fake.GlobalMeta(laterKey(1)); return ok })
}

// 回到窗口时书库正在写：被挡下的重载在写完后补跑，离开期间的更新照样提示。
func TestBackToWindowReloadsAfterLibraryWrite(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("library and marks", func() bool { return h.tt.HasText(zh.LibraryFavoriteTab(1)) && !h.a.busy })

	h.a.leaveWindow()
	h.a.cfg.LeftAt = apitest.FakeManga(1).FetchedAt - 10
	// 回到窗口时正好有一次书库写没结束（入库、同名检查、搁置、迁移预检都会这样占着）
	h.a.libraryWriting = true
	h.a.backToWindow()
	// 写结束走产品真实的收尾：被挡下的那次重载在这里补跑
	h.a.endLibraryWrite()

	// 成功 = 底部出现「离开期间有 N 部更新」提示；since 应被比较消费清零
	h.until("Notice for updates while away", func() bool {
		return h.a.awayState.shown > 0 && h.a.awayState.since == 0
	})
	if n := h.a.awayState.shown; !h.tt.HasText(zh.LibraryFavoriteUpdates(n)) {
		t.Fatalf("No footer notice for updates while away after returning to the window (shown=%d); UI text: %q", n, h.tt.Texts())
	}
}

// 特别关心、稍后再看标签页的筛选面板要和列表一样数：之前按分类数，这两个标签恒为 0 部。
func TestFilterCountOnMarkTabs(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(favoriteKey(3), "1800000000")
	h.fake.SetGlobalMeta(laterKey(1), "1800000000")
	h.fake.SetGlobalMeta(laterKey(9), "1800000000") // 书库外的也列在稍后再看里
	h.tt.Resize(1400, 700)                          // 两个标记标签都露在分类栏里才点得到
	h.connect()
	h.until("both badges", func() bool { return h.tt.HasText(zh.LibraryFavoriteTab(1)) && h.tt.HasText(zh.LibraryLaterTab(2)) })
	for _, tc := range []struct {
		tab  string
		want int
	}{{zh.LibraryFavoriteTab(1), 1}, {zh.LibraryLaterTab(2), 2}} {
		h.click(tc.tab)
		h.until(tc.tab, func() bool { return len(h.a.visible) == tc.want })
		h.click(zh.LibraryFilter())
		h.tt.Advance(time.Second)
		h.until("filter panel count", func() bool { return h.tt.HasText(zh.LibraryFilterApply(tc.want)) })
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Advance(time.Second)
		h.until("filter panel collapsed", func() bool { return !h.a.filterOpen })
	}
}

// 详情页头部两颗选中的圆钮要用同一个底色：普通选中灰在封面取色背景上几乎看不出。
func TestDetailFavoriteTintMatchesInLibrary(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") && h.a.marksReady(marks.Favorite) })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.LibraryFavorite())
	h.until("mark as favorite", func() bool { return h.a.isFavorite(1) && h.tt.HasText(zh.LibraryUnfavorite()) })
	h.tt.ClickAt(ui.Point{}) // 指针离开按钮，不带悬停色
	h.settle()

	// Sample just outside the icon on the left side of each circle button.
	img := h.tt.Image()
	k := float32(img.Bounds().Dx()) / testerW
	face := func(label string) color.RGBA {
		r, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("Could not find %q; visible text %q", label, h.tt.Texts())
		}
		return img.RGBAAt(int((r.X+6)*k), int((r.Y+r.H/2)*k))
	}
	lib, fav := face(zh.DetailInLibrary()), face(zh.LibraryUnfavorite())
	if g := colorGap(lib, fav); g > 4 {
		t.Errorf("Favorite tint %v and in-library tint %v differ by %d", fav, lib, g)
	}
}
