package app

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

func pinnedRow(h *harness, name string) *pinRow {
	h.t.Helper()
	var id string
	for _, s := range h.a.browse.sources {
		if s.name == name {
			id = s.id
		}
	}
	h.until("置顶行载完", func() bool {
		r := h.a.browse.pins[id]
		return r != nil && !r.loading && len(r.items) > 0
	})
	h.settle()
	return h.a.browse.pins[id]
}

func TestBrowsePinnedSourceShowsLatestRow(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowsePinSource("竹林书屋"))
	r := pinnedRow(h, "竹林书屋")
	// 假服务端的「最新」是热门倒过来：取对了就是号大的在前
	if first, last := r.items[0].id, r.items[len(r.items)-1].id; first < last {
		t.Errorf("置顶行应取最新，首尾是 %d…%d", first, last)
	}
	if got := browseShown(h)[:2]; !slices.Equal(got, []string{"#" + zh.BrowseGroupPinned(), "竹林书屋"}) {
		t.Errorf("置顶分组 %q", got)
	}
	first := zh.BrowseCardOpenLabel(r.items[0].title)
	card, ok := h.tt.AccessNamed(first)
	if !ok {
		t.Fatalf("置顶行里没有 %q", first)
	}
	if card.Bounds.X < pageLeft-1 {
		t.Errorf("没滚过的置顶行应从内容区左缘开始，第一张在 x=%v", card.Bounds.X)
	}

	// 竖向滚轮滚整页，不横滚这一行
	at := card.Bounds.Center()
	h.tt.Scroll(at, 0, 60)
	if r.scroll.X() != 0 || h.a.browse.list.state().Y() == 0 {
		t.Errorf("竖向滚轮应滚整页：行 x=%v，页 y=%v", r.scroll.X(), h.a.browse.list.state().Y())
	}
	h.tt.Scroll(at, 0, -60)

	// 横向滚动（触控板横扫）才横滚，作品从侧栏下面穿过
	card, _ = h.tt.AccessNamed(first)
	h.tt.Scroll(card.Bounds.Center(), 300, 0)
	if r.scroll.X() < 299 {
		t.Fatalf("横向滚动没滚动置顶行：x=%v", r.scroll.X())
	}
	card, _ = h.tt.AccessNamed(first)
	if card.Bounds.X >= sideRoom {
		t.Fatalf("滚过后第一张应在侧栏下面，x=%v", card.Bounds.X)
	}
	// 侧栏下面的卡片点不到：点下去是侧栏的
	h.tt.ClickAt(ui.Point{X: sideRoom - 20, Y: card.Bounds.Center().Y})
	h.settle()
	if h.a.shownDetail() != nil {
		t.Fatal("点到了侧栏后面的卡片")
	}

	// 从详情回来，这一行仍停在原处
	scrolled := r.scroll.X()
	h.click(zh.BrowseCardOpenLabel(r.items[4].title))
	h.until("详情", func() bool { return h.a.shownDetail() != nil })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到浏览", func() bool { return h.a.shownDetail() == nil })
	h.settle()
	if r.scroll.X() != scrolled {
		t.Errorf("从详情回来横向位置 %v，应仍是 %v", r.scroll.X(), scrolled)
	}
	if card, ok := h.tt.AccessNamed(zh.BrowseCardOpenLabel(r.items[4].title)); !ok || card.Bounds.X < sideRoom {
		t.Errorf("回来后那张卡片不在原处：%+v", card.Bounds)
	}

	// 悬停露出两端箭头，点了按一屏翻
	h.tt.MoveTo(ui.Point{X: 700, Y: card.Bounds.Center().Y})
	before := r.scroll.X()
	h.click(zh.BrowsePinRowMore("竹林书屋"))
	h.settle()
	if r.scroll.X() <= before {
		t.Errorf("「下一页」没往右滚：%v → %v", before, r.scroll.X())
	}
	h.click(zh.BrowsePinRowBack("竹林书屋"))
	h.settle()
	h.click(zh.BrowsePinRowBack("竹林书屋"))
	h.settle()
	if r.scroll.X() != 0 {
		t.Errorf("「上一页」应滚回开头，x=%v", r.scroll.X())
	}

	// 查看全部进图源的最新
	h.click(zh.BrowseViewAllIn("竹林书屋"))
	h.until("图源页", func() bool { p := h.a.browse.open; return p != nil && p.kind() == backend.Latest })
	h.post(act(h.a.closeSource))
	h.until("回到浏览", func() bool { return h.a.browse.open == nil })

	// 标题行里取消置顶，回到语言分组
	h.click(zh.BrowseUnpinSource("竹林书屋"))
	h.settle()
	if len(h.a.cfg.PinnedSources) != 0 || slices.Contains(browseShown(h), "#"+zh.BrowseGroupPinned()) {
		t.Errorf("取消置顶后仍有置顶：%q", browseShown(h))
	}
}

// 不支持「最新」的图源置顶后出热门，行头也写热门
func TestBrowsePinnedSourceWithoutLatestShowsPopular(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowsePinSource("本地漫画"))
	r := pinnedRow(h, "本地漫画")
	if first, last := r.items[0].id, r.items[len(r.items)-1].id; first > last {
		t.Errorf("应取热门，首尾是 %d…%d", first, last)
	}
	if h.shownText(joinDot(zh.BrowseLanguageMultiple(), zh.BrowseActionPopular())) == "" {
		t.Error("行头应写「热门」")
	}
}

// 导出截图对照设计稿：SUKIMI_UI_ARTIFACTS=目录 go test ./internal/app -run TestBrowsePinnedVisual
func TestBrowsePinnedVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h := browseHarness(t)
	h.click(zh.BrowsePinSource("竹林书屋"))
	h.click(zh.BrowsePinSource("月見書房"))
	pinnedRow(h, "竹林书屋")
	r := pinnedRow(h, "月見書房")
	h.until("封面", h.coversLoaded)
	for _, c := range []struct {
		name string
		w, h float32
		dark bool
	}{{"browse-pins-1280-dark.png", 1280, 800, true}, {"browse-pins-1280-light.png", 1280, 800, false}, {"browse-pins-900-dark.png", 900, 760, true}} {
		h.tt.Resize(c.w, c.h)
		h.tt.SetDark(c.dark)
		r.scroll.ScrollTo(0, 0)
		h.settle()
		saveShot(t, h, c.name)
	}
	h.tt.Resize(1280, 800)
	h.tt.SetDark(true)
	r.scroll.ScrollTo(380, 0)
	h.settle()
	card, _ := h.tt.AccessNamed(zh.BrowseCardOpenLabel(r.items[3].title))
	h.tt.MoveTo(card.Bounds.Center())
	h.settle()
	saveShot(t, h, "browse-pins-scrolled-dark.png")
}

// 回到浏览页时，过时的置顶行重取；重取时照旧显示上次的作品
func TestBrowsePinnedRowRefreshesWhenStale(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowsePinSource("竹林书屋"))
	r := pinnedRow(h, "竹林书屋")
	gen := r.gen
	revisit := func() {
		h.click(zh.NavLibrary())
		h.settle()
		h.click(zh.NavBrowse())
		h.tt.Frame()
	}
	revisit()
	if r.gen != gen {
		t.Fatal("没过时也重取了")
	}
	r.at = r.at.Add(-pinRowStale - time.Minute)
	revisit()
	if r.gen == gen || !r.loading {
		t.Fatal("过时了回到浏览页没有重取")
	}
	if _, ok := h.tt.AccessNamed(zh.BrowseCardOpenLabel(r.items[0].title)); !ok {
		t.Error("重取时应照旧显示上次的作品")
	}
	pinnedRow(h, "竹林书屋")
}
