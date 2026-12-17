package app

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"

	"github.com/egoist/mygo/ui"
)

func TestHeroCoverZoomBadgeKeepsWhiteInk(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.tt.SetDark(false)
	h.fake.SetCoverImage(func(int) []byte {
		return makeTestPNG(t, func(_, _ int) color.RGBA { return color.RGBA{A: 255} })
	})
	h.fake.Chapters = 3
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情封面", func() bool {
		return h.a.detail != nil && !h.a.detail.loading && h.a.detail.m.image != nil
	})
	h.settle()

	cover, ok := h.tt.Find(zh.DetailZoomCover())
	if !ok {
		t.Fatal("找不到详情封面")
	}
	h.tt.MoveTo(ui.Point{X: cover.X + cover.W/2, Y: cover.Y + cover.H/2})
	h.tt.Frame()

	img := cropDIP(h.tt, testerW, cover.X+cover.W-42, cover.Y+cover.H-42, 32, 32)
	bright := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if min(img.Pix[i], img.Pix[i+1], img.Pix[i+2]) >= 180 {
			bright++
		}
	}
	if bright < 4 {
		t.Fatalf("浅色主题的深色封面上，放大角标只找到 %d 个浅色像素", bright)
	}
}

func detailHarness(t *testing.T, chapters int) *harness {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = chapters
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	return h
}

func TestDetailPickRangeAndEscapeLayers(t *testing.T) {
	heavyTest(t)
	h := detailHarness(t, 6)
	d := h.a.detail
	h.click(zh.DetailSelect())
	h.until("操作栏", func() bool { return h.tt.HasText(zh.DetailPickSelected(0)) })
	h.click(zh.DetailChapterRowUnread("第 5 话"))
	// 末行只露出上缘，Click 按整行中点点不到，点露出的那一截
	row, ok := h.tt.Find(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	if !ok || row.Y >= 700 {
		t.Fatalf("末行没露出来：%+v", row)
	}
	h.tt.HoldModifiers(ui.Shift)
	h.tt.ClickAt(ui.Point{X: row.X + row.W/2, Y: (row.Y + 700) / 2})
	h.tt.HoldModifiers(0)
	h.until("区间", func() bool { return h.tt.HasText(zh.DetailPickSelected(5)) })
	if h.a.screen != screenMain {
		t.Fatal("多选时点一话打开了阅读器")
	}
	h.click(zh.DetailZoomCover())
	h.until("放大", func() bool { return d.zoom })
	h.a.shell.saveCover = func(mygo.SaveDialogOptions) (string, error) { return "", nil }
	h.click(zh.DetailSaveImage())
	h.tt.Frame()
	if !d.zoom {
		t.Fatal("点放大层里的按钮把放大关了")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("关放大", func() bool { return !d.zoom && d.picking })
	h.tt.Key(0, ui.KeyEscape)
	h.until("退多选", func() bool { return !d.picking && h.a.detail != nil })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回书库", func() bool { return h.a.detail == nil })
}

func TestPickBarFitsNarrowWindow(t *testing.T) {
	h := detailHarness(t, 3)
	h.tt.Resize(float32(860), float32(700))
	h.click(zh.DetailSelect())
	h.tt.Frame()
	bar, ok := h.tt.Find(zh.DetailPickActions())
	if !ok || bar.X < sideRoom || bar.X+bar.W > 860 {
		t.Errorf("操作栏 %+v 超出了内容区", bar)
	}
}

func TestDetailEnglishSelectionAndZoom(t *testing.T) {
	h := detailHarness(t, 3)
	h.tt.SetLocale("en")
	en := locales.In("en")
	h.tt.Resize(float32(860), float32(700))
	// The action labels themselves are part of the English contract.
	h.click("Select")
	h.until("English chapter selection bar", func() bool { return h.tt.HasExactText("0 chapters selected") })
	for _, want := range []string{"Chapter selection actions", "Select all", "Exit selection"} {
		if !h.tt.HasText(want) {
			t.Errorf("selection bar is missing %q; visible labels: %q", want, h.tt.Texts())
		}
	}
	h.click(en.DetailChapterRowUnread("第 3 话"))
	h.until("English selected chapter count", func() bool { return h.tt.HasText("1 chapter selected") })
	h.click(en.DetailExitSelect())
	h.until("exit chapter selection", func() bool { return !h.a.detail.picking })

	h.click("Enlarge cover")
	h.until("cover zoom opens", func() bool { return h.a.detail.zoom })
	for _, want := range []string{"Enlarged cover", "Save image", "Copy image", "Close (Esc)"} {
		if !h.tt.HasText(want) {
			t.Errorf("cover zoom is missing %q; visible labels: %q", want, h.tt.Texts())
		}
	}
}

func TestDetailTagSearchesEverywhere(t *testing.T) {
	h := detailHarness(t, 2)
	h.click(zh.DetailTagSearch("奇幻"))
	h.until("全局搜索", func() bool { return h.a.section == sectionSearch && h.a.search != nil && h.a.search.q == "奇幻" })
}

func TestDetailMoreMenuHoldsSecondaryActions(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool {
		return h.tt.HasText("虚构作品 1") && h.a.marksReady(marks.Later) && h.a.marksReady(marks.NSFW)
	})
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	for _, gone := range []string{zh.DetailMigrate(), zh.DetailOpenInBrowser(), zh.LibraryReadLater()} {
		if h.tt.HasText(gone) {
			t.Fatalf("%s 还露在按钮行上", gone)
		}
	}
	h.click(zh.DetailMoreActions())
	// 分隔项在水滴菜单里是下一项前的留白，这里记成空串。
	labels := func() []string {
		var out []string
		for _, it := range h.a.menus["detail-more"].items {
			if it.gap {
				out = append(out, "")
			}
			out = append(out, it.label)
		}
		return out
	}
	if got := labels(); !slices.Equal(got, []string{zh.LibraryReadLater(), zh.DetailMigrate(), zh.LibraryShelve(), zh.LibraryMarkNSFW(), "", zh.DetailRefresh(), zh.DetailOpenInBrowser()}) {
		t.Fatalf("书库里的作品「更多」是 %q", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	h.a.detail = nil
	h.tt.Frame()
	m := h.a.mangaRef(601, "虚构作品 601", "")
	h.a.openDetail(m)
	h.until("不在书库的详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	if got := labels(); !slices.Equal(got, []string{zh.LibraryReadLater(), zh.LibraryMarkNSFW(), "", zh.DetailRefresh(), zh.DetailOpenInBrowser()}) {
		t.Fatalf("不在书库的作品「更多」是 %q", got)
	}
}

func TestDetailRefreshFromSourceWithEmptyChapterList(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	g := gateOps(t, h)
	h.fake.Chapters = 0
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("空章节详情", func() bool { return h.a.detail != nil && h.a.detail.fresh })
	h.settle()
	d := h.a.detail
	if len(d.chapters) != 0 {
		t.Fatal("初始详情应没有章节")
	}
	refresh := func() {
		h.click(zh.DetailMoreActions())
		h.click(zh.DetailRefresh())
	}
	queryCount := h.fake.Requests("MangaDetail")
	g.arm("RefreshMangaDetail")
	refresh()
	g.wait(t, "RefreshMangaDetail")
	if !d.refreshing || h.fake.Requests("MangaDetail") != queryCount {
		t.Fatal("应等图源刷新完成再查询详情")
	}
	h.settle()
	refresh()
	fresh := apitest.FakeManga(1)
	fresh.Title, fresh.Description = "刷新后的作品", "图源更新了简介。"
	h.fake.SetManga(1, fresh)
	h.fake.SetChapterCount(1)
	g.release("RefreshMangaDetail")
	h.until("新详情与章节", func() bool {
		return !d.refreshing && h.tt.HasText(fresh.Title) && h.tt.HasText(fresh.Description) && len(d.chapters) == 1
	})
	if h.a.detail != d || h.fake.Requests("RefreshMangaDetail") != 1 || h.fake.Requests("MangaDetail") != queryCount+1 {
		t.Fatal("刷新应在原页面应用，期间重复点击只发一次")
	}

	h.fake.SetFailOperation("RefreshMangaDetail", true)
	h.settle()
	refresh()
	h.until("刷新失败提示", func() bool { return h.tt.HasText(zh.DetailLoadFailed("input: source unavailable")) })
	if len(d.chapters) != 1 || !h.tt.HasText(fresh.Description) {
		t.Fatal("图源刷新失败后应保留现有详情与章节")
	}
}

// 设 SUKIMI_MORPH_ARTIFACTS 可导出中间帧截图。
func morphShots(t *testing.T, h *harness, prefix string) func(name string) {
	dir := os.Getenv("SUKIMI_MORPH_ARTIFACTS")
	return func(name string) {
		if dir == "" {
			return
		}
		_ = os.MkdirAll(dir, 0755)
		f, err := os.Create(filepath.Join(dir, prefix+"-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		_ = png.Encode(f, h.tt.Image())
	}
}

func TestDetailMoreMenuMorphsFromButton(t *testing.T) {
	heavyTest(t)
	h := detailHarness(t, 2)
	h.until("标记", func() bool { return h.a.marksReady(marks.Later) && h.a.marksReady(marks.NSFW) })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	h.tt.Advance(time.Second)
	save := morphShots(t, h, "detail")
	menu := func() *choiceMenu { return h.a.menus["detail-more"] }
	button, ok := h.tt.Find(zh.DetailMoreActions())
	if !ok {
		t.Fatal("找不到「更多」按钮")
	}
	save("closed")
	h.click(zh.DetailMoreActions())
	h.tt.Advance(96 * time.Millisecond)
	save("96ms")
	h.tt.Advance(time.Second)
	save("opened")
	if menu() == nil || menu().motion.phase != popOpen || h.a.menu != nil {
		t.Fatalf("「更多」没用水滴菜单展开：%#v", menu())
	}
	item, ok := h.tt.Find(zh.LibraryReadLater())
	if !ok {
		t.Fatalf("菜单里没有稍后再看；界面文字 %q", h.tt.Texts())
	}
	// 面板右上角对齐按钮右上角，盖住按钮往左下展开
	if right := item.X + item.W + menuPad; right < button.X+button.W-1 || right > button.X+button.W+1 || item.Y > button.Y+button.H {
		t.Errorf("菜单没从按钮处展开：项 %+v，按钮 %+v", item, button)
	}

	// 菜单开着时 Esc 只收菜单，不返回书库
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(120 * time.Millisecond)
	save("closing")
	if h.a.detail == nil || menu() == nil || menu().open || menu().motion.closed() {
		t.Fatalf("Esc 后应只收起菜单并播收起动画：detail=%v menu=%#v", h.a.detail != nil, menu())
	}
	h.tt.Advance(time.Second)
	if menu() != nil || h.a.detail == nil {
		t.Fatalf("收起后状态不对：detail=%v menu=%#v", h.a.detail != nil, menu())
	}

	// 选中后状态当场改变，缩回途中的项仍是点开时那一份
	h.click(zh.DetailMoreActions())
	h.tt.Advance(time.Second)
	h.click(zh.LibraryReadLater())
	h.until("标记写完", func() bool { return h.a.isLater(h.a.detail.m.id) })
	h.tt.Advance(120 * time.Millisecond)
	if menu() == nil || menu().open || menu().motion.closed() {
		t.Fatal("选稍后再看后菜单应在播收起动画")
	}
	if h.tt.Checked(zh.LibraryReadLater()) {
		t.Errorf("缩回途中菜单的勾跟着状态翻了：%q", h.tt.Texts())
	}
	h.tt.Advance(time.Second)
	h.click(zh.DetailMoreActions())
	h.tt.Advance(time.Second)
	if !h.tt.Checked(zh.LibraryReadLater()) {
		t.Errorf("重开后没按新状态打勾：%q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)

	// 菜单缩回途中打开的对话框照常接 Esc，缩回结束不连带关掉它
	h.click(zh.DetailMoreActions())
	h.tt.Advance(time.Second)
	h.click(zh.DetailMigrate())
	h.tt.Advance(time.Second)
	if h.a.migSheet == nil || !h.a.migSheet.open || menu() != nil {
		t.Fatalf("选迁移后应弹出迁移面板且菜单收完：menu=%#v", menu())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if (h.a.migSheet != nil && h.a.migSheet.open) || h.a.detail == nil {
		t.Fatal("Esc 应只关掉迁移面板")
	}

	// 长文案按文字量宽，不被固定宽度截掉
	h.tt.SetLocale("en")
	en := locales.In("en")
	h.tt.Advance(time.Second)
	h.click(en.DetailMoreActions())
	h.tt.Advance(time.Second)
	save("opened-en")
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	h.tt.SetDark(true)
	h.tt.Advance(time.Second)
	h.click(en.DetailMoreActions())
	h.tt.Advance(96 * time.Millisecond)
	save("dark-96ms")
	h.tt.Advance(time.Second)
	save("dark-opened")
}

// 菜单盖住按钮：双击「更多」的第二下落在第一项上，不能当作选了它。
func TestDetailMoreDoubleClickKeepsMenu(t *testing.T) {
	heavyTest(t)
	h := detailHarness(t, 2)
	h.until("标记", func() bool { return h.a.marksReady(marks.Later) && h.a.marksReady(marks.NSFW) })
	menu := func() *choiceMenu { return h.a.menus["detail-more"] }
	for _, reduce := range []bool{true, false} {
		setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: reduce})
		h.settle()
		node, _ := h.tt.AccessNamed(zh.DetailMoreActions()) // 按钮本身：指针停在上面时同名提示气泡也会被 Find 找到
		button := node.Bounds
		x, y := button.X+button.W/2, button.Y+button.H/2
		h.tt.ClickAt(ui.Point{X: x, Y: y})
		// 连点三下，间隔都在连击时限内
		for range 2 {
			h.tt.Advance(350 * time.Millisecond)
			h.tt.ClickAt(ui.Point{X: x, Y: y})
			h.tt.Frame()
			if menu() == nil || !menu().open || len(h.a.marks.pending) != 0 {
				t.Fatalf("reduce=%v：原地连点触发了菜单项", reduce)
			}
		}
		h.tt.Key(0, ui.KeyEscape)
		h.settle()
		if h.a.isLater(h.a.detail.m.id) {
			t.Fatalf("reduce=%v：连点把作品加进了稍后再看", reduce)
		}
	}
	// 过了连击时限，同一处照常选中
	node, _ := h.tt.AccessNamed(zh.DetailMoreActions())
	button := node.Bounds
	x, y := button.X+button.W/2, button.Y+button.H/2
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.settle()
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.until("稍后再看", func() bool { return h.a.isLater(h.a.detail.m.id) })
}

func TestDetailLibraryMenuMorphsFromButton(t *testing.T) {
	heavyTest(t)
	h := detailHarness(t, 2)
	// 星标按钮随标记载入才出现，先等它到位
	h.until("标记", func() bool { return h.a.marksReady(marks.Favorite) })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	h.tt.Advance(time.Second)
	save := morphShots(t, h, "library")
	menu := func() *choiceMenu { return h.a.menus["library-actions"] }
	h.click(zh.DetailInLibrary())
	h.tt.Advance(96 * time.Millisecond)
	save("96ms")
	h.tt.Advance(time.Second)
	save("opened")
	if menu() == nil || menu().motion.phase != popOpen || h.a.menu != nil {
		t.Fatalf("「在书库」没用水滴菜单展开：%#v", menu())
	}
	if items := menu().items; len(items) != 2 || items[0].label != zh.DetailChangeCategories() ||
		items[1].label != zh.DetailRemoveLibrary() || !items[1].danger {
		t.Fatalf("「在书库」菜单项是 %#v", items)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(120 * time.Millisecond)
	save("closing")
	if h.a.detail == nil || menu() == nil || menu().open || menu().motion.closed() {
		t.Fatalf("Esc 后应只收起菜单并播收起动画：detail=%v menu=%#v", h.a.detail != nil, menu())
	}
	h.tt.Advance(time.Second)

	h.click(zh.DetailInLibrary())
	h.tt.Advance(time.Second)
	h.click(zh.DetailChangeCategories())
	h.tt.Advance(time.Second)
	if h.a.catSheet == nil || !h.a.catSheet.open || menu() != nil {
		t.Fatalf("选改分类后应弹出分类面板且菜单收完：menu=%#v", menu())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if (h.a.catSheet != nil && h.a.catSheet.open) || h.a.detail == nil {
		t.Fatal("Esc 应只关掉分类面板")
	}

	h.tt.SetDark(true)
	h.tt.Advance(time.Second)
	h.click(zh.DetailInLibrary())
	h.tt.Advance(96 * time.Millisecond)
	save("dark-96ms")
	h.tt.Advance(time.Second)
	save("dark-opened")
}
