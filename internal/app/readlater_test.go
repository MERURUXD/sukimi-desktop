package app

import (
	"github.com/egoist/mygo/ui"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func laterKey(id int) string { return apitest.AccountKey(apitest.UserID, marks.Key(marks.Later, id)) }

func laterIDs(h *harness) []int {
	var ids []int
	for _, m := range h.a.visible {
		ids = append(ids, m.id)
	}
	slices.Sort(ids)
	return ids
}

func TestLaterTabListsMarksFromWebIncludingOutsideLibrary(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	// 9 不在书库；均未读完，不会被 sweepLater 移出
	h.fake.SetGlobalMeta(laterKey(2), "1800000000")
	h.fake.SetGlobalMeta(laterKey(9), "1800000001")
	h.fake.SetGlobalMeta("sukimi.later.2.3", "1800000000")
	h.fake.SetGlobalMeta(laterKey(3), "坏值")
	h.connect()
	h.until("稍后再看标签", func() bool { return h.tt.HasText(zh.LibraryLaterTab(2)) })
	h.click(zh.LibraryLaterTab(2))
	h.until("稍后再看的作品", func() bool { return h.a.shelf.category == laterCategory && len(h.a.visible) == 2 })
	if got := laterIDs(h); !slices.Equal(got, []int{2, 9}) {
		t.Fatalf("稍后再看列出 %v", got)
	}
	if !h.tt.HasText("虚构作品 9") {
		t.Fatal("不在书库的作品没显示")
	}
	// 按「加入时间」排应依据加入稍后再看的时间而非入库时间
	act(func() { h.a.shelf.sort, h.a.shelf.desc = "added", true })()
	h.tt.Frame()
	if h.a.visible[0].id != 9 {
		t.Fatalf("加入时间排序按了书库的加入时间：%s 在前", h.a.visible[0].title)
	}
}

func TestLaterAutoRemovesWorksReadAfterAdding(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	// 假作品 4 没有未读，最近一次读在 1750003000：加入早于它的算读完了，晚于它的不算
	h.fake.SetGlobalMeta(laterKey(4), "1700000000")
	h.fake.Mangas = 5
	h.fake.SetGlobalMeta(laterKey(2), "1700000000")
	h.connect()
	h.until("读完的自动移出", func() bool {
		_, ok := h.fake.GlobalMeta(laterKey(4))
		return !ok
	})
	if _, ok := h.fake.GlobalMeta(laterKey(2)); !ok {
		t.Fatal("没读完的也被移出了")
	}
	h.until("标签数跟着变", func() bool { return h.tt.HasText(zh.LibraryLaterTab(1)) })
}

func TestLaterToggleFromDetail(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") && h.a.marksReady(marks.Later) })
	if h.tt.HasText(zh.LibraryLaterTab(0)) {
		t.Fatal("没有稍后再看时也显示了标签")
	}
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	h.click(zh.LibraryReadLater())
	h.until("加入稍后再看", func() bool {
		_, ok := h.fake.GlobalMeta(laterKey(1))
		return ok && h.a.isLater(1)
	})
	h.click(zh.DetailMoreActions())
	value, _ := h.fake.GlobalMeta(laterKey(1))
	if at, err := strconv.ParseInt(value, 10, 64); err != nil || at <= 0 {
		t.Fatalf("加入时间写成了 %q，网页版要整数秒", value)
	}
	if !h.tt.Checked(zh.LibraryReadLater()) {
		t.Fatal("已加入稍后再看，菜单里没打勾")
	}
	h.click(zh.LibraryReadLater())
	h.until("移出稍后再看", func() bool {
		_, ok := h.fake.GlobalMeta(laterKey(1))
		return !ok && !h.a.isLater(1)
	})
}

func TestLaterHiddenWithoutAccount(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.NoUser = true
	h.fake.SetGlobalMeta(laterKey(1), "1800000000")
	h.connect()
	h.until("书库照常载入", func() bool { return len(h.a.visible) == 3 && h.a.marks.noUser })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	if h.tt.HasText(zh.LibraryReadLater()) || h.tt.HasText(zh.LibraryRemoveFromLater()) {
		t.Fatal("查不到账号时还显示稍后再看")
	}
	if h.fake.MetaWrites() != 0 {
		t.Fatal("查不到账号时写了标记")
	}
}

func TestLaterOldReadDoesNotUndoWrite(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.until("标记读到", func() bool { return h.a.marksReady(marks.Later) && !h.a.marks.loads[marks.Later].busy })
	ready, release := gateDownloadResponse(t, h, "GlobalMetas")
	h.a.loadMarks(marks.Later)
	waitGatedResponse(t, ready)
	h.a.toggleLater(1)
	h.until("写入完成", func() bool { return h.a.isLater(1) && !h.a.markPending(marks.Later, 1) })
	close(release)
	h.until("旧读取回来", func() bool { return !h.a.marks.loads[marks.Later].busy })
	if !h.a.isLater(1) {
		t.Fatal("旧读取盖掉了刚加入的稍后再看")
	}
}

func TestLaterReachableWithEmptyLibrary(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 0
	h.fake.SetGlobalMeta(laterKey(9), "1800000000")
	h.connect()
	h.until("稍后再看标签", func() bool { return h.tt.HasText(zh.LibraryLaterTab(1)) })
	if !h.tt.HasText(zh.LibraryNoLibrary()) {
		t.Fatalf("空书库的「全部」提示不对：%q", h.tt.Texts())
	}
	h.click(zh.LibraryLaterTab(1))
	h.until("稍后再看的作品", func() bool { return h.tt.HasText("虚构作品 9") })
	if err := h.tt.RightClick("虚构作品 9"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	for _, label := range []string{zh.LibraryAddToLibrary(), zh.LibraryReadLater()} {
		if !h.tt.HasText(label) {
			t.Fatalf("右键菜单没有 %q：%q", label, h.tt.Texts())
		}
	}
	if !h.tt.Checked(zh.LibraryReadLater()) {
		t.Fatal("稍后再看里的作品，菜单里没打勾")
	}
	for _, label := range []string{zh.LibraryRemoveFromLibrary(), zh.LibraryEditCategories(), zh.LibraryMarkAllRead()} {
		if h.tt.HasText(label) {
			t.Fatalf("不在书库的作品右键出现了 %q", label)
		}
	}
	h.click(zh.LibraryReadLater())
	h.until("移出", func() bool {
		_, ok := h.fake.GlobalMeta(laterKey(9))
		return !ok && h.tt.HasText(zh.LibraryNoLibrary())
	})
}

func TestLaterBulkRemoveAndFailedWrite(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	for _, id := range []int{1, 2, 9} {
		h.fake.SetGlobalMeta(laterKey(id), "1800000000")
	}
	h.connect()
	h.until("稍后再看标签", func() bool { return h.tt.HasText(zh.LibraryLaterTab(3)) })
	h.click(zh.LibraryLaterTab(3))
	h.until("稍后再看的作品", func() bool { return len(h.a.visible) == 3 })
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 1")
	h.click("虚构作品 9")
	for _, label := range []string{zh.LibraryBulkMarkRead(), zh.LibraryBulkEditCategories(), zh.LibraryRemoveFromLibrary()} {
		if h.tt.HasText(label) {
			t.Fatalf("稍后再看的多选栏出现了书库操作 %q", label)
		}
	}
	h.fake.SetFailWrites(true)
	h.click(zh.LibraryRemoveFromLater())
	h.until("写入失败的提示", func() bool {
		s := h.shownText(zh.LibraryMoveOutLaterFailed(""))
		return strings.HasPrefix(s, zh.LibraryMoveOutLaterFailed("")) && strings.Contains(s, "元数据删除失败（测试）")
	})
	if len(h.a.laterItems()) != 3 {
		t.Fatal("没删成也从列表里拿掉了")
	}
	h.fake.SetFailWrites(false)
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 1")
	h.click("虚构作品 9")
	h.click(zh.LibraryRemoveFromLater())
	h.until("批量移出", func() bool { return len(h.a.laterItems()) == 1 && !h.a.picking })
	if _, ok := h.fake.GlobalMeta(laterKey(2)); !ok {
		t.Fatal("没选的也被移出了")
	}
}

func TestLaterUsesAccountZeroOnLegacyServer(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.UserError = "Validation error (FieldUndefined@[user]) : Field 'user' in type 'Query' is undefined"
	h.fake.SetGlobalMeta(apitest.AccountKey(0, marks.Key(marks.Later, 2)), "1800000000")
	h.connect()
	h.until("账号 0 的稍后再看", func() bool { return h.tt.HasText(zh.LibraryLaterTab(1)) })
}

func TestLaterVisual(t *testing.T) {
	dir := os.Getenv("SUKIMI_LATER_ARTIFACTS")
	if dir == "" {
		t.Skip("只在导出稍后再看截图时运行")
	}
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 8
	for _, id := range []int{2, 3, 9, 11} {
		h.fake.SetGlobalMeta(laterKey(id), strconv.Itoa(1800000000+id))
	}
	h.connect()
	h.until("稍后再看标签", func() bool { return h.tt.HasText(zh.LibraryLaterTab(4)) })
	save := func(name string) {
		t.Helper()
		h.until("封面", h.coversLoaded)
		h.tt.Advance(time.Second)
		h.tt.Frame()
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	h.click(zh.LibraryLaterTab(4))
	h.until("稍后再看的作品", func() bool { return len(h.a.visible) == 4 })
	save("later-tab-light.png")
	h.tt.SetDark(true)
	save("later-tab-dark.png")
	h.click("虚构作品 9")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	save("later-detail-dark.png")
	h.tt.SetDark(false)
	save("later-detail-light.png")
}

// 「读完后自动移出」关掉时读完的留着；在设置里打开就立刻移出
func TestLaterAutoRemoveSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 5
	h.fake.SetGlobalMeta(laterKey(4), "1700000000")
	h.a.cfg.LaterAutoRemove = "off"
	h.connect()
	h.until("稍后再看载入", func() bool { return slices.Contains(h.a.laterList.got, 4) && !h.a.laterList.busy })
	h.tt.Advance(100 * time.Millisecond)
	if _, ok := h.fake.GlobalMeta(laterKey(4)); !ok {
		t.Fatal("关掉自动移出后读完的还是被移出了")
	}
	h.openSettings(zh.SettingsTabLibrary())
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 2000, false, 0)
	h.tt.Frame()
	h.click(zh.SettingsLaterAutoRemoveSwitch())
	h.until("打开后移出读完的", func() bool {
		_, ok := h.fake.GlobalMeta(laterKey(4))
		return !ok
	})
	if h.a.cfg.LaterAutoRemove != "" {
		t.Errorf("开关存成了 %q", h.a.cfg.LaterAutoRemove)
	}
}
