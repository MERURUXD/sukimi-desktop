package main

import (
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/egoist/mygo/ui"
)

// readerHarness 用 3 话、每话 3 页的假书库，按 mode 打开第 manga 部的 row 那一行。
func readerHarness(t *testing.T, mode string, manga int, row string) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = mode
	h.connect()
	h.openReader("虚构作品 "+string(rune('0'+manga)), row)
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	return h
}

func (h *harness) at(chapter, counter string) bool {
	return h.tt.HasText("虚构作品 2 · "+chapter) && h.tt.HasText(counter)
}

func TestRightToLeftTurnsWithLeftKeyAndLeftSide(t *testing.T) {
	h := readerHarness(t, "rtl", 2, "第 1 话 · 已读")
	h.tt.Key(0, ui.KeyLeft)
	h.until("← 是下一页", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.Key(0, ui.KeyRight)
	h.until("→ 是上一页", func() bool { return h.at("第 1 话", "1 / 3") })
	h.tt.ClickAt(100, 400)
	h.until("点左边是下一页", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.ClickAt(900, 400)
	h.until("点右边是上一页", func() bool { return h.at("第 1 话", "1 / 3") })
}

func TestLeftToRightTurnsWithRightKey(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.tt.Key(0, ui.KeyRight)
	h.until("→ 是下一页", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.ClickAt(900, 400)
	h.until("点右边是下一页", func() bool { return h.at("第 1 话", "3 / 3") })
}

func TestPagedTurnsIntoNextAndPreviousChapter(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("最后一页再翻进下一话", func() bool { return h.at("第 2 话", "1 / 3") })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("往回翻回到上一话末页", func() bool { return h.at("第 1 话", "3 / 3") })
}

func TestPagedPrependsPreviousChapter(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 2 话 · 已读")
	h.until("第 2 话", func() bool { return h.at("第 2 话", "1 / 3") })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("接上第 1 话的末页", func() bool { return h.at("第 1 话", "3 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("再往后回到第 2 话", func() bool { return h.at("第 2 话", "1 / 3") })
}

func TestLastChapterSaysSo(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	for range 4 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("提示最后一话", func() bool { return h.tt.HasText("已经是最后一话") && h.at("第 3 话", "3 / 3") })
}

func TestJumpChapterButtons(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 2 话 · 已读")
	h.click("下一话")
	h.until("跳到第 3 话", func() bool { return h.at("第 3 话", "1 / 3") })
	// 最后一话的「下一话」还在，只是点不动
	h.click("下一话")
	h.tt.Frame()
	if !h.at("第 3 话", "1 / 3") || len(h.a.reader.fetching) != 0 {
		t.Error("最后一话点「下一话」还在换话")
	}
	h.click("上一话")
	h.until("跳回第 2 话", func() bool { return h.at("第 2 话", "1 / 3") })
}

// 右到左时底栏两头对调：下一话在左边，和往左翻是下一页一致。
func TestNextChapterButtonSidesFollowDirection(t *testing.T) {
	for _, c := range []struct {
		mode     string
		nextLeft bool
	}{{"rtl", true}, {"ltr", false}} {
		h := readerHarness(t, c.mode, 2, "第 2 话 · 已读")
		h.until("底栏", func() bool { return h.tt.HasText("下一话") })
		next, _ := h.tt.Find("下一话")
		prev, _ := h.tt.Find("上一话")
		if (next.X < prev.X) != c.nextLeft {
			t.Errorf("%s：下一话在 x=%v，上一话在 x=%v", c.mode, next.X, prev.X)
		}
		// 进度也跟着反过来：右到左时第 1 页那段在最右边
		first, _ := h.tt.Find("跳到第 1 页")
		last, _ := h.tt.Find("跳到第 3 页")
		if (first.X > last.X) != c.nextLeft {
			t.Errorf("%s：第 1 段在 x=%v，第 3 段在 x=%v", c.mode, first.X, last.X)
		}
	}
}

// 一话页数太多时分段点不准，换成滑条，右到左时从右往左。
func TestManyPagesUseSlider(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, segMax+1
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", "第 1 话 · 已读")
	h.until("滑条", func() bool { return h.tt.HasText("跳页") })
	if h.tt.HasText("跳到第 1 页") {
		t.Error("页数多时还画了分段")
	}
	s, _ := h.tt.Find("跳页")
	h.tt.ClickAt(s.X+2, s.Y+s.H/2) // 右到左时最左端是最后一页
	h.until("跳到最后一页", func() bool { return h.tt.HasText("61 / 61") })
}

func TestProgressSegmentJumpsToPage(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.until("分段", func() bool { return h.tt.HasText("跳到第 3 页") })
	h.click("跳到第 3 页")
	h.until("跳到第 3 页", func() bool { return h.at("第 1 话", "3 / 3") })
	h.click("跳到第 1 页")
	h.until("跳回第 1 页", func() bool { return h.at("第 1 话", "1 / 3") })
}

func TestStripRunsIntoNextChapter(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 1 话 · 已读")
	r := h.a.reader
	// 一话只有 3 页，一打开就快到末尾了，下一话先接上
	h.until("接上第 2 话", func() bool { return len(r.pages) >= 6 })
	r.list.ScrollToEnd()
	h.until("滚到底进了后面的话", func() bool { return r.pages[r.index].ch >= 1 && r.mode == "strip" })
	if !strings.Contains(strings.Join(h.tt.Texts(), " "), "虚构作品 2 · 第 ") {
		t.Errorf("顶栏没有标题：%q", h.tt.Texts())
	}
	h.until("第 3 话也接上", func() bool { return len(r.pages) == 9 })
}

func TestStripWidthZooms(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 1 话 · 已读")
	r := h.a.reader
	h.tt.Pinch(500, 400, 1.5)
	h.tt.Frame()
	if r.stripWidth != stripDefault*1.5 {
		t.Errorf("捏合没把长条调宽：%v", r.stripWidth)
	}
	// 测试工具的 Wheel 带不上按住的 Ctrl，直接给处理函数一个带 Ctrl 的滚轮
	h.a.stripInput(ui.InputEvent{Kind: ui.InputScroll, Mods: ui.Ctrl, DY: 1})
	if r.stripWidth != stripDefault*1.5-10 {
		t.Errorf("Ctrl+滚轮往下没有调窄：%v", r.stripWidth)
	}
	for range 100 {
		h.a.stripInput(ui.InputEvent{Kind: ui.InputScroll, Mods: ui.Ctrl, DY: -1})
	}
	if r.stripWidth != stripMax {
		t.Errorf("宽度超过了上限：%v", r.stripWidth)
	}
}

func TestPagedZoomDragAndReset(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	r := h.a.reader
	h.until("第一页的图", func() bool { return r.pages[0].image != nil })
	h.tt.Pinch(500, 400, 1.5)
	h.tt.Frame()
	if r.zoom != 1.5 {
		t.Fatalf("捏合没有放大：%v", r.zoom)
	}
	h.a.pagedInput(ui.InputEvent{Kind: ui.InputScroll, Mods: ui.Ctrl, DY: -1, X: 500, Y: 400})
	if r.zoom != 1.5*1.25 {
		t.Fatalf("Ctrl+滚轮往上没有放大：%v", r.zoom)
	}
	for range 100 {
		h.a.pagedInput(ui.InputEvent{Kind: ui.InputScroll, Mods: ui.Ctrl, DY: 1, X: 500, Y: 400})
	}
	if r.zoom != 1 || r.panX != 0 || r.panY != 0 {
		t.Errorf("缩回去应停在整页：缩放 %v 偏移 %v,%v", r.zoom, r.panX, r.panY)
	}
	h.tt.Pinch(500, 400, 2)
	h.tt.Frame()
	// 假漫画页是竖的，放大后上下超出窗口，能上下拖
	before := r.panY
	h.tt.Press(500, 400)
	h.tt.Move(500, 350)
	h.tt.Release(500, 350)
	h.tt.Frame()
	if r.panY == before {
		t.Error("放大后拖不动")
	}
	if h.at("第 1 话", "1 / 3") == false {
		t.Error("拖动时翻了页")
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.until("翻页", func() bool { return h.at("第 1 话", "2 / 3") })
	if r.zoom != 1 || r.panY != 0 {
		t.Errorf("翻页后没有恢复整页：缩放 %v 偏移 %v", r.zoom, r.panY)
	}
}

func TestWheelTurnsPages(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.tt.Wheel(500, 400, 0, 1)
	h.until("滚轮往下是下一页", func() bool { return h.at("第 1 话", "2 / 3") })
}

// 方向键和分页 / 长条按钮都记进设置；从长条点回「分页」还是原来的方向。
func TestModeAndDirectionButtonsSave(t *testing.T) {
	h := readerHarness(t, "rtl", 2, "第 1 话 · 已读")
	saved := func() string { return loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json")).Reading }
	h.click("右到左")
	h.until("换成左到右", func() bool { return h.a.reader.mode == "ltr" && h.tt.HasText("左到右") })
	if got := saved(); got != "ltr" {
		t.Errorf("方向没记住：%q", got)
	}
	h.click("长条")
	h.until("换成长条", func() bool { return h.a.reader.mode == "strip" })
	if got := saved(); got != "strip" {
		t.Errorf("长条没记住：%q", got)
	}
	// 长条时方向键点不动
	h.click("左到右")
	h.tt.Frame()
	if h.a.reader.mode != "strip" {
		t.Errorf("长条时点方向键换成了 %q", h.a.reader.mode)
	}
	h.click("分页")
	h.until("回到分页", func() bool { return h.a.reader.mode == "ltr" })
	if got := saved(); got != "ltr" {
		t.Errorf("回到分页后没记住：%q", got)
	}
}

// 关掉再打开还是长条；这时点「分页」回到上次分页用的方向。
func TestPagedButtonRemembersDirectionAcrossSessions(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.click("长条")
	h.until("换成长条", func() bool { return h.a.reader.mode == "strip" })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain })
	if got := loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json")).PagedDir; got != "ltr" {
		t.Errorf("分页方向没记住：%q", got)
	}
	h.settle()
	h.click("第 1 话 · 已读")
	h.until("又进阅读器", func() bool { return h.a.screen == screenReader })
	if h.a.reader.mode != "strip" {
		t.Fatalf("再打开不是长条：%q", h.a.reader.mode)
	}
	h.click("分页")
	h.until("回到分页", func() bool { return h.a.reader.mode == "ltr" })
}

// 鼠标停在顶栏、底栏或窗口按钮上不动，栏不藏。
func TestReaderBarsStayWhileHovered(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.until("底栏", func() bool { return h.tt.HasText("预加载 3 页") })
	for _, label := range []string{"预加载 3 页", "阅读设置", "最小化"} {
		r, _ := h.tt.Find(label)
		h.tt.Move(r.X+r.W/2, r.Y+r.H/2)
		h.tt.Advance(barIdle + time.Second)
		if !h.tt.HasText("返回") {
			t.Errorf("鼠标停在「%s」上，栏藏起来了", label)
		}
	}
	h.tt.Move(500, 400)
	h.tt.Advance(barIdle + time.Second)
	if h.tt.HasText("返回") {
		t.Error("鼠标停在图上，栏没藏")
	}
}

func TestChapterMenuResumesHalfReadChapter(t *testing.T) {
	h := progressHarness(t, 1)
	h.fake.Pages = 5
	h.read("第 1 话 · 已读")
	h.click("换话")
	h.until("换话菜单", func() bool { return h.tt.HasText("第 2 话 · 读到第 3 页") })
	if !h.tt.HasText("第 1 话 · 在读") || !h.tt.HasText("第 3 话 · 未读") {
		t.Errorf("菜单项不对：%q", h.tt.Texts())
	}
	// 新的在上
	if c3, _ := h.tt.Find("第 3 话 · 未读"); func() bool { c1, _ := h.tt.Find("第 1 话 · 在读"); return c3.Y > c1.Y }() {
		t.Error("最新的一话不在最上面")
	}
	h.click("第 2 话 · 读到第 3 页")
	h.until("从上次那页接着看", func() bool { return h.tt.HasText("虚构作品 1 · 第 2 话") && h.tt.HasText("3 / 5") })
	if h.a.reader.pop != popNone || h.tt.HasText("第 3 话 · 未读") {
		t.Error("换话后菜单没关")
	}
	time.Sleep(5 * progressDelay)
	h.until("写完", func() bool { return !h.a.progress().Pending() })
	if c := h.fake.ChapterState(apitest.ChapterID(1, 2)); c.LastPage != 2 {
		t.Errorf("从菜单换过去把第 2 话的进度改成了第 %d 页", c.LastPage+1)
	}
}

// 弹层开着时 Esc 先关弹层，点外面只关弹层、不翻页；开着时顶栏不自动藏。
func TestReaderPopoversCloseFirst(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.click("换话")
	h.until("换话菜单", func() bool { return h.tt.HasText("第 1 话 · 在读") })
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.screen != screenReader || h.tt.HasText("第 1 话 · 在读") {
		t.Fatalf("Esc 没先关菜单：界面 %v，文字 %q", h.a.screen, h.tt.Texts())
	}
	// 菜单开着时直接点「阅读设置」，一下就换成设置面板
	h.click("换话")
	h.until("换话菜单", func() bool { return h.tt.HasText("第 1 话 · 在读") })
	h.click("阅读设置")
	h.until("设置面板", func() bool { return h.tt.HasText("翻页回到整页") && !h.tt.HasText("第 1 话 · 在读") })
	h.tt.Advance(barIdle + time.Second)
	if !h.tt.HasText("返回") {
		t.Error("设置面板开着，顶栏藏起来了")
	}
	h.tt.ClickAt(900, 400) // 左到右时点右边本来是下一页
	h.tt.Frame()
	if h.tt.HasText("翻页回到整页") {
		t.Error("点外面没关设置面板")
	}
	if !h.at("第 1 话", "1 / 3") {
		t.Error("点外面关面板时翻了页")
	}
}

func TestSettingsPanelAdjustsStripWidth(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 1 话 · 已读")
	h.click("阅读设置")
	h.until("设置面板", func() bool { return h.tt.HasText("长条宽度") && h.tt.HasText("50%") })
	// 滑条在「长条宽度」那行字下面，按在最左端是最窄
	label, _ := h.tt.Find("长条宽度")
	h.tt.ClickAt(label.X+1, label.Y+label.H+16)
	h.tt.Frame()
	if h.a.reader.stripWidth != stripMin || !h.tt.HasText("20%") {
		t.Errorf("滑条没调到最窄：%v；%q", h.a.reader.stripWidth, h.tt.Texts())
	}
	if h.a.reader.index != 0 {
		t.Error("调滑条时翻了页")
	}
}

func TestStripScrollsWithWheel(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 1 话 · 已读")
	r := h.a.reader
	h.until("第一页的图", func() bool { return r.pages[0].image != nil })
	// 鼠标滚轮一格要滑一会儿才到，得让时间走
	for range 3 {
		h.tt.Wheel(500, 400, 0, 300)
		h.tt.Advance(500 * time.Millisecond)
	}
	h.until("滚动后换了当前页", func() bool { return r.index > 0 })
}

func TestStaleChapterResultIsDropped(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 2 话 · 已读")
	r := h.a.reader
	h.click("上一话")
	h.until("换成第 1 话", func() bool { return h.at("第 1 话", "1 / 3") && len(r.fetching) == 0 })
	// 模拟换话之前发出的「接上第 3 话」晚到：这时只有第 1 话，后面不能直接接第 3 话
	r.pages = r.pages[:3]
	h.a.fetchChapter(r, 2, joinAppend)
	h.until("晚到的结果处理完", func() bool { return len(r.fetching) == 0 })
	for i := 1; i < len(r.pages); i++ {
		if d := r.pages[i].ch - r.pages[i-1].ch; d != 0 && d != 1 {
			t.Fatalf("接起来的话不连续：第 %d 页从第 %d 话跳到第 %d 话", i, r.pages[i-1].ch+1, r.pages[i].ch+1)
		}
	}
}

func TestLastChapterNoticeClearsOnTurnBack(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("提示最后一话", func() bool { return h.tt.HasText("已经是最后一话") })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("往回翻后提示消失", func() bool { return !h.tt.HasText("已经是最后一话") })
}

func TestStripLoadsAheadWithinTallPage(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	// 条漫：一页比好几屏还高
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 1, 10, 400, 8000
	h.a.cfg.Reading = "strip"
	h.connect()
	h.openReader("虚构作品 2", "第 1 话 · 已读")
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	h.until("第一页的图", func() bool { return r.pages[0].image != nil })
	ahead := preloadAhead + 1
	if r.pages[ahead].loading || r.pages[ahead].image != nil {
		t.Fatalf("还没滚就载入了第 %d 页", ahead+1)
	}
	// 在第一页里往下滚，直到第二页露出来：第一张没变，但该多预载一页了
	for range 100 {
		if _, last := r.list.Visible(); last >= 1 {
			break
		}
		h.tt.Scroll(500, 400, 0, 300)
		h.tt.Frame()
	}
	h.until("多预载一页", func() bool { return r.pages[ahead].loading || r.pages[ahead].image != nil })
	if r.index != 0 {
		t.Errorf("第一页还看得见，当前页却成了第 %d 页", r.index+1)
	}
}

// 换话菜单从换话钮里长出来；长好后鼠标还停在按钮上，按钮的提示不能冒出来把菜单顶掉
// （mygo 里提示一出来，挂在同一个按钮上的弹层就不画了）。
func TestChapterMenuStaysWhilePointerRests(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 1 话 · 已读")
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.tt.Move(600, 300)
	h.tt.Advance(time.Second)
	h.click("换话")
	h.tt.Advance(2 * time.Second)
	item, ok := h.tt.Find("第 2 话 · 已读")
	if !ok || h.a.reader.pop != popChapters {
		t.Fatalf("换话菜单没开着：%q", h.tt.Texts())
	}
	img := h.tt.Image()
	// 菜单是一块浅色玻璃，跟阅读器的底色分得开
	in, out := img.RGBAAt(int(item.X+item.W/2), int(item.Y+item.H/2)), img.RGBAAt(500, 500)
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	if d(in.R, out.R)+d(in.G, out.G)+d(in.B, out.B) < 9 {
		t.Errorf("换话菜单在排版里却没画出来：菜单处 %v，底色 %v", in, out)
	}
}
