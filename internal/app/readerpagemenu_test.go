package app

import (
	"bytes"
	"image/png"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func pagedReader(t *testing.T, double bool) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 5
	h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = "ltr", double, "off"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	counter := "1 / 5"
	if double {
		counter = "1-2 / 5"
	}
	h.until(counter, func() bool { return h.a.screen == screenReader && h.tt.HasText(counter) })
	return h
}

func doubleReader(t *testing.T) *harness { return pagedReader(t, true) }

// pageCenter 是第 num 页（从 0 起）画面的中心。
func (h *harness) pageCenter(num int) ui.Point {
	h.t.Helper()
	r := h.a.reader
	var p ui.Point
	h.until("页面画好", func() bool {
		b, ok := r.pageBounds(pageKey{r.path[0].id, num})
		if !ok || r.pages[num].image == nil {
			return false
		}
		p = ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
		return true
	})
	return p
}

// 双页时右键第 2 页：菜单对着这一页，另一页压暗，不翻页；加的书签记在第 2 页上。
func TestReaderPageMenuTargetsClickedPage(t *testing.T) {
	h := doubleReader(t)
	r := h.a.reader
	h.tt.RightClickAt(h.pageCenter(1))
	h.tt.Frame()
	second, first := pageKey{r.path[0].id, 1}, pageKey{r.path[0].id, 0}
	if k, ok := h.a.menu.key.(pageMenuKey); h.a.menu == nil || !ok || k.page != second {
		t.Fatalf("菜单应对着第 2 页：%+v", h.a.menu)
	}
	if !h.a.pageDimmed(first) || h.a.pageDimmed(second) {
		t.Fatal("应压暗没点中的第 1 页")
	}
	if !h.tt.HasText("1-2 / 5") || r.index != 0 {
		t.Fatal("右键不该翻页")
	}
	h.click(zh.DetailAddPageBookmark())
	id := apitest.ChapterID(2, 1)
	h.until("第 2 页书签写入", func() bool {
		return h.fake.ChapterState(id).PageBookmarks[apitest.PageBookmarkKey(apitest.UserID)] == "1"
	})
	if h.a.menu != nil {
		t.Fatal("选了之后菜单该收起")
	}
}

// 右键页外的空白不开菜单（单页时页两边留白）。
func TestReaderPageMenuIgnoresMargin(t *testing.T) {
	h := pagedReader(t, false)
	h.pageCenter(0)
	b, _ := h.a.reader.pageBounds(pageKey{h.a.reader.path[0].id, 0})
	if b.X < 4 {
		t.Fatalf("页面左边没有留白，测不到页外：%+v", b)
	}
	h.tt.RightClickAt(ui.Point{X: b.X / 2, Y: b.Y + b.H/2})
	h.tt.Frame()
	if h.a.menu != nil {
		t.Fatalf("页外右键不该开菜单：%+v", h.a.menu.key)
	}
}

// 键盘打开时对着整屏：两页各一组，右侧写页码，不压暗。
func TestReaderPageMenuByKeyboardListsBothPages(t *testing.T) {
	h := doubleReader(t)
	h.pageCenter(0)
	h.tt.Key(ui.Shift, ui.KeyF10)
	h.tt.Frame()
	if h.a.menu == nil {
		t.Fatal("Shift+F10 应打开逐页菜单")
	}
	var hints []string
	for _, it := range h.a.menu.items {
		if it.label == zh.DetailAddPageBookmark() {
			hints = append(hints, it.hint)
		}
	}
	if len(hints) != 2 || hints[0] != zh.ReaderPage(1) || hints[1] != zh.ReaderPage(2) {
		t.Fatalf("两页的书签项应各写页码：%q", hints)
	}
	if h.a.pageDimmed(pageKey{h.a.reader.path[0].id, 0}) {
		t.Fatal("对着整屏时不压暗")
	}
}

// 复制此页把原图转成 PNG 放进剪贴板。
func TestReaderPageMenuCopiesPage(t *testing.T) {
	h := doubleReader(t)
	at := h.pageCenter(0)
	h.tt.RightClickAt(at)
	h.tt.Frame()
	h.click(zh.ReaderCopyPage())
	h.until("已复制", func() bool { return h.tt.HasText(zh.ReaderPageCopied()) })
	data, err := h.tt.ClipboardData().Read(transfer.PNG)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("剪贴板里不是 PNG：%v", err)
	}
}

// 顶栏收起后从逐页菜单复制：结果说在顶栏上，顶栏要亮出来。
func TestReaderPageMenuResultWakesBar(t *testing.T) {
	h := doubleReader(t)
	at := h.pageCenter(0)
	r := h.a.reader
	h.tt.Advance(time.Minute)
	h.tt.Frame()
	hidden := r.barSince
	h.tt.RightClickAt(at)
	h.tt.Frame()
	h.click(zh.ReaderCopyPage())
	h.until("已复制", func() bool { return r.notice == zh.ReaderPageCopied() })
	if !r.barSince.After(hidden) {
		t.Fatal("报结果时应亮出顶栏")
	}
}

// 同一页有两个画面（拆开的宽页两半各一屏）时，撤下其中一个，另一个仍登记着。
func TestReaderTrackPageKeepsOtherScreens(t *testing.T) {
	r := &reader{}
	k := pageKey{1, 0}
	extra := ui.NewSignal(true)
	var kept ui.Element
	tt := ui.NewTester(func() {
		kept = ui.Box().Style(style.Width(100), style.Height(100))
		r.trackPage(k, kept)
		ui.Show(extra.Get, func() { r.trackPage(k, ui.Box().Style(style.Width(100), style.Height(100))) })
	}, 400, 300)
	tt.Frame()
	if len(r.pageEls[k]) != 2 {
		t.Fatalf("应有两个画面：%d", len(r.pageEls[k]))
	}
	extra.Set(false)
	tt.Frame()
	if els := r.pageEls[k]; len(els) != 1 || els[0] != kept {
		t.Fatalf("撤下另一个画面后，留着的画面应仍登记着：%v", els)
	}
	if _, ok := r.pageBounds(k); !ok {
		t.Fatal("留着的画面应量得出位置")
	}
}

// 单击翻页还在等双击间隔时右键开菜单：那一下翻页作废，菜单对着的页不会在底下被翻走。
func TestReaderPageMenuCancelsPendingTap(t *testing.T) {
	h := pagedReader(t, false)
	r := h.a.reader
	at := h.pageCenter(0)
	fire := holdClicks(h)
	h.tt.ClickAt(ui.Point{X: r.viewW - 20, Y: r.viewH / 2})
	h.tt.RightClickAt(at)
	h.tt.Frame()
	fire()
	if h.a.menu == nil || r.index != 0 || !h.tt.HasText("1 / 5") {
		t.Fatalf("开菜单后不该再翻页：菜单 %v，第 %d 页", h.a.menu != nil, r.index)
	}
}

// 长条页宽不足 100% 时，右键页两边的留白不开菜单；右键图上照开。
func TestReaderPageMenuStripMargin(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 5
	h.a.cfg.Reading = "strip"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	act(func() { r.stripWidth = 50 })()
	h.settle()
	at := h.pageCenter(0)
	b, _ := r.pageBounds(pageKey{r.path[0].id, 0})
	if b.X < 8 {
		t.Fatalf("页两边应有留白：%+v", b)
	}
	h.tt.RightClickAt(ui.Point{X: b.X / 2, Y: at.Y})
	h.tt.Frame()
	if h.a.menu != nil {
		t.Fatal("右键留白不该开菜单")
	}
	h.tt.RightClickAt(at)
	h.tt.Frame()
	if h.a.menu == nil {
		t.Fatal("右键图上应开菜单")
	}
}

// 菜单开着时换了屏（滑动收尾、定时翻页等），菜单收起，不留在已经换掉的页上。
func TestReaderPageMenuClosesWhenScreenChanges(t *testing.T) {
	h := pagedReader(t, false)
	h.tt.RightClickAt(h.pageCenter(0))
	h.tt.Frame()
	if h.a.menu == nil {
		t.Fatal("应打开逐页菜单")
	}
	act(func() { h.a.turn(1) })()
	h.tt.Frame()
	if h.a.menu != nil || h.a.reader.index != 1 {
		t.Fatalf("换屏后菜单应收起：菜单 %v，第 %d 页", h.a.menu != nil, h.a.reader.index)
	}
}
