package main

import (
	"strings"
	"testing"
	"time"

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
	if h.tt.HasText("下一话") {
		t.Error("最后一话还显示「下一话」")
	}
	h.click("上一话")
	h.until("跳回第 2 话", func() bool { return h.at("第 2 话", "1 / 3") })
}

func TestStripRunsIntoNextChapter(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 1 话 · 已读")
	r := h.a.reader
	// 一话只有 3 页，一打开就快到末尾了，下一话先接上
	h.until("接上第 2 话", func() bool { return len(r.pages) >= 6 })
	r.list.ScrollToEnd()
	h.until("滚到底进了后面的话", func() bool { return r.pages[r.index].ch >= 1 && h.tt.HasText("长条") })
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

func TestModeButtonCyclesAndSaves(t *testing.T) {
	h := readerHarness(t, "rtl", 2, "第 1 话 · 已读")
	h.click("阅读方式")
	h.until("换成左到右", func() bool { return h.a.reader.mode == "ltr" && h.tt.HasText("左到右") })
	h.click("阅读方式")
	h.until("换成长条", func() bool { return h.a.reader.mode == "strip" })
	if got := loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json")).Reading; got != "strip" {
		t.Errorf("阅读方式没记住：%q", got)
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
