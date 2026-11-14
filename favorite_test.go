package main

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// favoriteKey 是假服务端当前账号的特别关心键。
func favoriteKey(id int) string { return marks.Key(marks.Favorite, apitest.UserID, id) }

func visibleIDs(h *harness) []int {
	var ids []int
	for _, m := range h.a.visible {
		ids = append(ids, m.id)
	}
	return ids
}

// 网页版标的特别关心：标签只列书库里的，别的账号和写坏的不算，「全部」里置顶。
func TestFavoriteTabListsLibraryMarksAndPinsThem(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(favoriteKey(3), "1800000000")
	h.fake.SetGlobalMeta(favoriteKey(9), "1800000000") // 不在书库：移出书库后标记保留但不列
	h.fake.SetGlobalMeta("sukimi.favorite.2.1", "1800000000")
	h.fake.SetGlobalMeta(favoriteKey(2), "坏值")
	h.connect()
	h.until("特别关心标签", func() bool { return h.tt.HasText("特别关心 1") })
	if got := visibleIDs(h); len(got) != 3 || got[0] != 3 {
		t.Fatalf("「全部」里特别关心没置顶：%v", got)
	}
	h.click("特别关心 1")
	h.until("特别关心的作品", func() bool { return h.a.shelf.category == favoriteCategory && slices.Equal(visibleIDs(h), []int{3}) })
	// 标签夹在分类和稍后再看之间
	h.fake.SetGlobalMeta(laterKey(1), "1800000000")
	h.a.loadMarks(marks.Later)
	h.until("两个标签都在", func() bool { return h.tt.HasText("稍后再看 1") })
	tabs := h.a.cache.tabs
	if len(tabs) < 2 || tabs[len(tabs)-2].id != favoriteCategory || tabs[len(tabs)-1].id != laterCategory {
		t.Fatalf("标签顺序不对：%v", tabs)
	}
}

func TestFavoriteToggleFromDetail(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") && h.a.marksReady(marks.Favorite) })
	if h.tt.HasText("特别关心 0") {
		t.Fatal("没有特别关心时也显示了标签")
	}
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click("特别关心")
	h.until("设为特别关心", func() bool {
		_, ok := h.fake.GlobalMeta(favoriteKey(1))
		return ok && h.a.isFavorite(1) && h.tt.HasText("取消特别关心")
	})
	value, _ := h.fake.GlobalMeta(favoriteKey(1))
	if at, err := strconv.ParseInt(value, 10, 64); err != nil || at <= 0 {
		t.Fatalf("标记时间写成了 %q，网页版要整数秒", value)
	}
	h.click("取消特别关心")
	h.until("取消特别关心", func() bool {
		_, ok := h.fake.GlobalMeta(favoriteKey(1))
		return !ok && !h.a.isFavorite(1)
	})
}

// 多选设特别关心一个请求写完；不在书库的（稍后再看里混进来的）跳过。
func TestFavoriteBulkSetsInOneRequestAndSkipsOutsideLibrary(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 3 && h.a.marksReady(marks.Favorite) })
	h.a.setFavorites([]int{1, 2, 9}, true)
	h.until("写上", func() bool { return h.a.isFavorite(1) && h.a.isFavorite(2) })
	if n := h.fake.Requests("SetGlobalMetas"); n != 1 {
		t.Fatalf("多选写了 %d 次", n)
	}
	if _, ok := h.fake.GlobalMeta(favoriteKey(9)); ok {
		t.Fatal("不在书库的也设了特别关心")
	}
	v1, _ := h.fake.GlobalMeta(favoriteKey(1))
	v2, _ := h.fake.GlobalMeta(favoriteKey(2))
	if v1 == "" || v1 != v2 {
		t.Fatalf("一批的标记时间不一样：%q %q", v1, v2)
	}
	if !h.a.allFavorite([]int{1, 2, 9}) || h.a.allFavorite([]int{1, 3}) {
		t.Fatal("多选栏的取消判断不对")
	}
	h.a.setFavorites([]int{1, 2}, false)
	h.until("取消", func() bool { return !h.a.isFavorite(1) && !h.a.isFavorite(2) })
}

func TestFavoriteHiddenWithoutAccount(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.NoUser = true
	h.fake.SetGlobalMeta(favoriteKey(1), "1800000000")
	h.connect()
	h.until("书库照常载入", func() bool { return len(h.a.visible) == 3 && h.a.marks.noUser })
	if h.tt.HasText("特别关心 1") {
		t.Fatal("查不到账号时还显示特别关心")
	}
	h.a.setFavorites([]int{2}, true)
	h.settle()
	if h.fake.MetaWrites() != 0 {
		t.Fatal("查不到账号时写了标记")
	}
}

// 上次离开后抓到新章节、还没读完的特别关心才提示；假作品 1 最新一话抓得比 2、3 晚。
func TestFavoriteAwayPromptAfterLongAbsence(t *testing.T) {
	h := newHarness(t, "NONE", nil, "self") // 换了服务端会清掉离开时间
	m1, m2 := apitest.FakeManga(1), apitest.FakeManga(2)
	h.a.cfg.LeftAt, h.a.cfg.LeftUser = (m1.FetchedAt+m2.FetchedAt)/2, apitest.UserID
	for _, id := range []int{1, 2} {
		h.fake.SetGlobalMeta(favoriteKey(id), "1700000000")
	}
	h.a.start() // 已记着这台服务端，启动直接连
	h.until("离开提示", func() bool { return h.tt.HasText("离开期间 1 部特别关心更新了") })
	h.click("离开期间 1 部特别关心更新了，去看看")
	h.until("去特别关心", func() bool { return h.a.shelf.category == favoriteCategory && h.a.awayState.shown == 0 })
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
			h.until("标记读到", func() bool { return h.a.marksReady(marks.Favorite) && h.tt.HasText("特别关心 1") })
			h.settle()
			if h.a.awayState.shown != 0 || h.a.awayState.since != 0 {
				t.Fatalf("不该提示：%+v", h.a.awayState)
			}
		})
	}
}

// 藏到托盘再回来：离开时记下时间，回来够久就重新载入书库再比较。
// 换了服务端：上一台的离开时间不拿来比。
func TestFavoriteAwayClearedOnServerSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cfg.LeftAt, h.a.cfg.LeftUser = 1, apitest.UserID
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("标记读到", func() bool { return h.tt.HasText("特别关心 1") })
	h.settle()
	if h.a.cfg.LeftAt != 0 || h.a.awayState.shown != 0 {
		t.Fatalf("换服务端后还拿旧的离开时间比：%d %d", h.a.cfg.LeftAt, h.a.awayState.shown)
	}
}

func TestFavoriteAwayRecordsLeaveAndReloadsOnReturn(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("标记读到", func() bool { return h.tt.HasText("特别关心 1") && !h.a.busy })
	h.a.leaveWindow()
	if h.a.cfg.LeftAt == 0 || h.a.cfg.LeftUser != apitest.UserID {
		t.Fatalf("离开时间没记下：%d %d", h.a.cfg.LeftAt, h.a.cfg.LeftUser)
	}
	first := h.a.cfg.LeftAt
	h.a.leaveWindow() // 藏起又最小化：离开时间不往后挪
	if h.a.cfg.LeftAt != first {
		t.Fatal("重复的离开事件改了离开时间")
	}
	// 回来得太快：不重新载入书库
	loads := h.fake.Requests("Library")
	h.a.backToWindow()
	h.settle()
	if h.fake.Requests("Library") != loads || h.a.awayState.shown != 0 {
		t.Fatal("离开没多久也重新载入或提示了")
	}
	// 假装离开了很久，期间作品 1 抓到新一话
	h.a.leaveWindow()
	h.a.cfg.LeftAt = apitest.FakeManga(1).FetchedAt - 10
	h.a.backToWindow()
	h.until("重新载入后提示", func() bool { return h.fake.Requests("Library") > loads && h.a.awayState.shown == 1 })
}

func TestFavoritesFirstKeepsOrderWithinGroups(t *testing.T) {
	list := []*manga{{id: 1}, {id: 2}, {id: 3}, {id: 4}}
	got := favoritesFirst(list, map[int]int64{4: 1, 2: 1})
	var ids []int
	for _, m := range got {
		ids = append(ids, m.id)
	}
	if !slices.Equal(ids, []int{2, 4, 1, 3}) {
		t.Fatalf("置顶后是 %v", ids)
	}
}
