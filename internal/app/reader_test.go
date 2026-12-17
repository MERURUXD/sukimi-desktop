package app

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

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

// chapterIndex 是第 i 页那一话在它那部详情里按来源顺序的下标。
func (r *reader) chapterIndex(i int) int {
	s := r.stepOf(r.pages[i])
	return s.d.indexOf(s.id)
}

// chapterStep 是打开的那部里按来源顺序第 i 话。
func (r *reader) chapterStep(i int) step { return step{r.d, r.d.chapters[i].id} }

func TestRightToLeftTurnsWithLeftKeyAndLeftSide(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	fire := holdClicks(h)
	h.tt.Key(0, ui.KeyLeft)
	h.until("← 是下一页", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.Key(0, ui.KeyRight)
	h.until("→ 是上一页", func() bool { return h.at("第 1 话", "1 / 3") })
	h.tt.ClickAt(ui.Point{X: 100, Y: 400})
	fire()
	h.until("点左边是下一页", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.ClickAt(ui.Point{X: 900, Y: 400})
	fire()
	h.until("点右边是上一页", func() bool { return h.at("第 1 话", "1 / 3") })
}

func TestLeftToRightTurnsWithRightKey(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	fire := holdClicks(h)
	h.tt.Key(0, ui.KeyRight)
	h.until("→ 是下一页", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.ClickAt(ui.Point{X: 900, Y: 400})
	fire()
	h.until("点右边是下一页", func() bool { return h.at("第 1 话", "3 / 3") })
}

func TestPagedTurnsIntoNextAndPreviousChapter(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("最后一页再翻进下一话", func() bool { return h.at("第 2 话", "1 / 3") })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("往回翻回到上一话末页", func() bool { return h.at("第 1 话", "3 / 3") })
}

func TestPagedPrependsPreviousChapter(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	h.until("第 2 话", func() bool { return h.at("第 2 话", "1 / 3") })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("接上第 1 话的末页", func() bool { return h.at("第 1 话", "3 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("再往后回到第 2 话", func() bool { return h.at("第 2 话", "1 / 3") })
}

// 已完结、每话都读过的作品读完最后一话：完成界面说全作阅读完成，页还停在最后一页。
func TestLastChapterOpensFinish(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("完成界面", func() bool { return h.tt.HasText(zh.ReaderEndSeries()) && h.reading("第 3 话", 3) })
}

func TestJumpChapterButtons(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	h.click(zh.ReaderNextChapter())
	h.until("跳到第 3 话", func() bool { return h.at("第 3 话", "1 / 3") })
	h.click(zh.ReaderNextChapter())
	h.tt.Frame()
	if !h.at("第 3 话", "1 / 3") || len(h.a.reader.fetching) != 0 {
		t.Error("最后一话点「下一话」还在换话")
	}
	h.click(zh.ReaderPreviousChapter())
	h.until("跳回第 2 话", func() bool { return h.at("第 2 话", "1 / 3") })
}

func TestNextChapterButtonSidesFollowDirection(t *testing.T) {
	for _, c := range []struct {
		mode     string
		nextLeft bool
	}{{"rtl", true}, {"ltr", false}} {
		h := readerHarness(t, c.mode, 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("底栏", func() bool { return h.tt.HasText(zh.ReaderNextChapter()) })
		next, _ := h.tt.Find(zh.ReaderNextChapter())
		prev, _ := h.tt.Find(zh.ReaderPreviousChapter())
		if (next.X < prev.X) != c.nextLeft {
			t.Errorf("%s：下一话在 x=%v，上一话在 x=%v", c.mode, next.X, prev.X)
		}
		first, _ := h.tt.Find(zh.ReaderJumpToPage(1))
		last, _ := h.tt.Find(zh.ReaderJumpToPage(3))
		if (first.X > last.X) != c.nextLeft {
			t.Errorf("%s：第 1 段在 x=%v，第 3 段在 x=%v", c.mode, first.X, last.X)
		}
	}
}

func TestManyPagesUseSlider(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, segMax+1
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("滑条", func() bool { return h.tt.HasText(zh.ReaderJumpPage()) })
	if h.tt.HasText(zh.ReaderJumpToPage(1)) {
		t.Error("页数多时还画了分段")
	}
	s, _ := h.tt.Find(zh.ReaderJumpPage())
	h.tt.ClickAt(ui.Point{X: s.X + 2, Y: s.Y + s.H/2}) // 右到左时最左端是最后一页
	h.until("跳到最后一页", func() bool { return h.tt.HasText("61 / 61") })
}

func TestProgressSegmentJumpsToPage(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("分段", func() bool { return h.tt.HasText(zh.ReaderJumpToPage(3)) })
	h.click(zh.ReaderJumpToPage(3))
	h.until("跳到第 3 页", func() bool { return h.at("第 1 话", "3 / 3") })
	h.click(zh.ReaderJumpToPage(1))
	h.until("跳回第 1 页", func() bool { return h.at("第 1 话", "1 / 3") })
}

func TestStripRunsIntoNextChapter(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("接上第 2 话", func() bool { return len(r.pages) >= 6 })
	r.list.ScrollToEnd()
	h.until("滚到底进了后面的话", func() bool { return r.chapterIndex(r.index) >= 1 && r.mode == "strip" })
	if !strings.Contains(strings.Join(h.tt.Texts(), " "), "虚构作品 2 · 第 ") {
		t.Errorf("顶栏没有标题：%q", h.tt.Texts())
	}
	h.until("第 3 话也接上", func() bool { return len(r.pages) == 9 })
}

func TestStripWidthZooms(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.tt.Pinch(ui.Point{X: 500, Y: 400}, 1.5)
	h.tt.Frame()
	if r.stripWidth != stripDefault*1.5 {
		t.Errorf("捏合没把长条调宽：%v", r.stripWidth)
	}
	// 测试工具的 Wheel 带不上按住的 Ctrl，直接给处理函数一个带 Ctrl 的滚轮
	h.a.stripScroll(ui.ScrollEvent{Mods: ui.Ctrl, DY: 1})
	if r.stripWidth != stripDefault*1.5-10 {
		t.Errorf("Ctrl+滚轮往下没有调窄：%v", r.stripWidth)
	}
	for range 100 {
		h.a.stripScroll(ui.ScrollEvent{Mods: ui.Ctrl, DY: -1})
	}
	if r.stripWidth != stripMax {
		t.Errorf("宽度超过了上限：%v", r.stripWidth)
	}
}

func TestPagedZoomDragAndReset(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("第一页的图", func() bool { return r.pages[0].image != nil })
	h.tt.Pinch(ui.Point{X: 500, Y: 400}, 1.5)
	h.tt.Frame()
	if r.zoom != 1.5 {
		t.Fatalf("捏合没有放大：%v", r.zoom)
	}
	h.a.pagedScroll(ui.ScrollEvent{Mods: ui.Ctrl, DY: -1, X: 500, Y: 400}, time.Time{})
	if r.zoom != 1.5*1.25 {
		t.Fatalf("Ctrl+滚轮往上没有放大：%v", r.zoom)
	}
	for range 100 {
		h.a.pagedScroll(ui.ScrollEvent{Mods: ui.Ctrl, DY: 1, X: 500, Y: 400}, time.Time{})
	}
	if r.zoom != 1 || r.panX != 0 || r.panY != 0 {
		t.Errorf("缩回去应停在整页：缩放 %v 偏移 %v,%v", r.zoom, r.panX, r.panY)
	}
	h.tt.Pinch(ui.Point{X: 500, Y: 400}, 2)
	h.tt.Frame()
	// 假漫画页为竖图，放大后竖向溢出可拖动
	before := r.panY
	h.tt.Press(ui.Point{X: 500, Y: 400}, 0)
	h.tt.MoveTo(ui.Point{X: 500, Y: 350})
	h.tt.Release(ui.Point{X: 500, Y: 350})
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
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.Wheel(ui.Point{X: 500, Y: 400}, 0, 1, false, 0)
	h.until("滚轮往下是下一页", func() bool { return h.at("第 1 话", "2 / 3") })
}

func TestModeAndDirectionButtonsSave(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	// 按作品记住：记进这部作品的元数据
	saved := func(field, want string) func() bool {
		return func() bool { return h.fake.MangaMeta(2)["sukimi.reader."+field] == want }
	}
	h.click(zh.ReaderDirectionRTL())
	h.until("换成左到右", func() bool { return h.a.reader.mode == "ltr" && h.tt.HasText(zh.ReaderDirectionLTR()) })
	h.until("方向记住", saved("dir", "ltr"))
	h.click(zh.ReaderStrip())
	h.until("换成长条", func() bool { return h.a.reader.mode == "strip" })
	h.until("长条记住", saved("mode", "webtoon"))
	h.click(zh.ReaderDirectionLTR())
	h.tt.Frame()
	if h.a.reader.mode != "strip" {
		t.Errorf("长条时点方向键换成了 %q", h.a.reader.mode)
	}
	h.click(zh.ReaderPaged())
	h.until("回到分页", func() bool { return h.a.reader.mode == "ltr" })
	h.until("回到分页记住", saved("mode", "single"))
}

func TestPagedButtonRemembersDirectionAcrossSessions(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	id := h.a.reader.d.m.id
	h.click(zh.ReaderStrip())
	h.until("换成长条", func() bool { return h.a.reader.mode == "strip" })
	h.until("记进这部作品", func() bool { return h.fake.MangaMeta(id)["sukimi.reader.mode"] == "webtoon" })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain })
	if got := loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json")); got.Reading != "ltr" {
		t.Errorf("按作品记住时全局默认不该变：%q", got.Reading)
	}
	h.settle()
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("又进阅读器", func() bool { return h.a.screen == screenReader })
	if h.a.reader.mode != "strip" {
		t.Fatalf("再打开不是长条：%q", h.a.reader.mode)
	}
	h.click(zh.ReaderPaged())
	h.until("回到分页", func() bool { return h.a.reader.mode == "ltr" })
}

func TestReaderBarsStayWhileHovered(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("底栏", func() bool { return h.tt.HasText(zh.ReaderPreload(3)) })
	for _, label := range []string{zh.ReaderPreload(3), zh.ReaderSettings(), zh.ChromeMinimize()} {
		r, _ := h.tt.Find(label)
		h.tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		h.tt.Advance(barIdle + time.Second)
		if !h.tt.HasText(zh.ReaderBack()) {
			t.Errorf("鼠标停在「%s」上，栏藏起来了", label)
		}
	}
	h.tt.MoveTo(ui.Point{X: 500, Y: 400})
	h.tt.Advance(barIdle / 2)
	if !h.tt.HasText(zh.ReaderBack()) {
		t.Error("刚从栏上移开，栏就藏了")
	}
	h.tt.Advance(barIdle)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Error("鼠标停在图上，栏没藏")
	}
}

// 按住跳页滑条往画面里拖出底栏：悬停不再成立，栏要留到松开之后。
func TestReaderBarStaysWhileSeeking(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Pages = segMax + 20
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("跳页滑条", func() bool { return h.tt.HasText(zh.ReaderJumpPage()) })
	s, _ := h.tt.Find(zh.ReaderJumpPage())
	x := s.X + s.W/2
	h.tt.Press(ui.Point{X: x, Y: s.Y + s.H/2}, 0)
	for _, y := range []float32{400, 300} {
		h.tt.MoveTo(ui.Point{X: x + 40, Y: y})
		h.tt.Advance(barIdle + time.Second)
		if !h.tt.HasText(zh.ReaderBack()) {
			t.Fatalf("按着滑条拖到 y=%v，栏藏起来了", y)
		}
	}
	h.tt.Release(ui.Point{X: x + 40, Y: 300})
	h.tt.Advance(barIdle / 2)
	if !h.tt.HasText(zh.ReaderBack()) {
		t.Error("刚松开滑条，栏就藏了")
	}
	h.tt.Advance(barIdle)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Error("松开滑条后栏一直不收起")
	}
}

func TestChapterMenuResumesHalfReadChapter(t *testing.T) {
	h := progressHarness(t, 1)
	h.fake.Pages = 5
	h.read(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderChapters())
	current := "第 1 话 · " + zh.ReaderCurrentReading()
	resume := "第 2 话 · " + zh.ReaderStatusAtPage(3)
	unread := "第 3 话 · " + zh.ReaderStatusUnread()
	h.until("换话菜单", func() bool { return h.tt.HasText(resume) })
	if !h.tt.HasText(current) || !h.tt.HasText(unread) {
		t.Errorf("菜单项不对：%q", h.tt.Texts())
	}
	c3, found3 := h.tt.Find(unread)
	c1, found1 := h.tt.Find(current)
	if !found3 || !found1 || c3.Y > c1.Y {
		t.Error("最新的一话不在最上面")
	}
	h.click(resume)
	h.until("从上次那页接着看", func() bool { return h.tt.HasText("虚构作品 1 · 第 2 话") && h.tt.HasText("3 / 5") })
	if h.a.reader.pop != popNone || h.tt.HasText(unread) {
		t.Error("换话后菜单没关")
	}
	h.until("写完", func() bool { return !h.a.progress().Pending() })
	if c := h.fake.ChapterState(apitest.ChapterID(1, 2)); c.LastPage != 2 {
		t.Errorf("从菜单换过去把第 2 话的进度改成了第 %d 页", c.LastPage+1)
	}
}

func TestReaderPopoversCloseFirst(t *testing.T) {
	heavyTest(t)
	current := "第 1 话 · " + zh.ReaderCurrentReading()
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderChapters())
	h.until("换话菜单", func() bool { return h.tt.HasText(current) })
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.screen != screenReader || h.tt.HasText(current) {
		t.Fatalf("Esc 没先关菜单：界面 %v，文字 %q", h.a.screen, h.tt.Texts())
	}
	h.click(zh.ReaderChapters())
	h.until("换话菜单", func() bool { return h.tt.HasText(current) })
	h.click(zh.ReaderSettings())
	h.until("设置面板", func() bool { return h.tt.HasText(zh.ReaderFitGroup()) && !h.tt.HasText(current) })
	h.tt.Advance(barIdle + time.Second)
	if !h.tt.HasText(zh.ReaderBack()) {
		t.Error("设置面板开着，顶栏藏起来了")
	}
	fire := holdClicks(h)
	h.tt.ClickAt(ui.Point{X: 900, Y: 400})
	fire()
	if h.tt.HasText(zh.ReaderFitGroup()) {
		t.Error("点外面没关设置面板")
	}
	if !h.at("第 1 话", "1 / 3") {
		t.Error("点外面关面板时翻了页")
	}
	h.tt.Advance(barIdle / 2)
	if !h.tt.HasText(zh.ReaderBack()) {
		t.Error("刚关掉面板，栏就藏了")
	}
	h.tt.Advance(barIdle)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Error("关掉面板后栏一直不收起")
	}
}

func TestSettingsPanelAdjustsStripWidth(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderSettings())
	h.until("设置面板", func() bool { return h.tt.HasText(zh.ReaderStripWidth()) && h.tt.HasText(zh.ReaderWidthPercent(50)) })
	el, _ := h.tt.AccessByRole(ui.RoleSlider, zh.ReaderStripWidth())
	slider := el.Bounds
	h.tt.ClickAt(ui.Point{X: slider.X + 1, Y: slider.Y + slider.H/2})
	h.tt.Frame()
	if h.a.reader.stripWidth != stripMin || !h.tt.HasText(zh.ReaderWidthPercent(20)) {
		t.Errorf("滑条没调到最窄：%v；%q", h.a.reader.stripWidth, h.tt.Texts())
	}
	if h.a.reader.index != 0 {
		t.Error("调滑条时翻了页")
	}
}

func TestStripScrollsWithWheel(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("第一页的图", func() bool { return r.pages[0].image != nil })
	// 滚轮平滑滚动需要推进时间才完成
	for range 3 {
		h.tt.Wheel(ui.Point{X: 500, Y: 400}, 0, 300, false, 0)
		h.tt.Advance(500 * time.Millisecond)
	}
	h.until("滚动后换了当前页", func() bool { return r.index > 0 })
}

func TestStaleChapterResultIsDropped(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	r := h.a.reader
	h.click(zh.ReaderPreviousChapter())
	h.until("换成第 1 话", func() bool { return h.at("第 1 话", "1 / 3") && len(r.fetching) == 0 })
	// 模拟换话前发出的预取第 3 话在切回第 1 话后晚到
	r.path, r.pages = r.path[:1], r.pages[:3]
	h.a.fetchChapter(r, r.chapterStep(2), joinAppend)
	h.until("晚到的结果处理完", func() bool { return len(r.fetching) == 0 })
	for i := 1; i < len(r.pages); i++ {
		if d := r.chapterIndex(i) - r.chapterIndex(i-1); d != 0 && d != 1 {
			t.Fatalf("接起来的话不连续：第 %d 页从第 %d 话跳到第 %d 话", i, r.chapterIndex(i-1)+1, r.chapterIndex(i)+1)
		}
	}
}

// 完成界面接在最后一页后面：往回翻回到最后一页。
func TestFinishTurnsBackToLastPage(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("完成界面", func() bool { return h.tt.HasText(zh.ReaderEndSeries()) })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("往回翻回到最后一页", func() bool { return !h.tt.HasText(zh.ReaderEndSeries()) && h.at("第 3 话", "3 / 3") })
}

func TestStripLoadsAheadWithinTallPage(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 1, 10, 400, 8000
	h.a.cfg.Reading = "strip"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	h.until("第一页的图", func() bool { return r.pages[0].image != nil })
	ahead := preloadDefault + 1
	if r.pages[ahead].loading || r.pages[ahead].image != nil {
		t.Fatalf("还没滚就载入了第 %d 页", ahead+1)
	}
	for range 100 {
		if _, last := r.list.Visible(); last >= 1 {
			break
		}
		h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 300)
		h.tt.Frame()
	}
	h.until("多预载一页", func() bool { return r.pages[ahead].loading || r.pages[ahead].image != nil })
	if r.index != 0 {
		t.Errorf("第一页还看得见，当前页却成了第 %d 页", r.index+1)
	}
}

// 验证弹层展开且指针悬停在锚点按钮上时，Tooltip 不会把弹层顶掉（mygo 限制）。
func TestChapterMenuStaysWhilePointerRests(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 600, Y: 300})
	h.tt.Advance(time.Second)
	h.click(zh.ReaderChapters())
	h.tt.Advance(2 * time.Second)
	item, ok := h.tt.Find("第 2 话 · " + zh.ReaderStatusRead())
	if !ok || h.a.reader.pop != popChapters {
		t.Fatalf("换话菜单没开着：%q", h.tt.Texts())
	}
	img := h.tt.Image()
	in, out := img.RGBAAt(int(item.X+item.W/2), int(item.Y+item.H/2)), img.RGBAAt(500, 500)
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	if d(in.R, out.R)+d(in.G, out.G)+d(in.B, out.B) < 9 {
		t.Errorf("换话菜单在排版里却没画出来：菜单处 %v，底色 %v", in, out)
	}
}

// 阅读器只留窗口附近的页，窗口外的位图与原图字节都放掉。
func TestReaderWindowReleasesImagesOutsideWindow(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("第一页", func() bool { r := h.a.reader; return len(r.pages) > 0 && r.pages[0].image != nil })
	r := h.a.reader
	lo, hi := r.window()
	held := 0
	for i, p := range r.pages {
		if p.image != nil {
			held++
		}
		if (i < lo || i > hi) && (p.image != nil || len(p.data) > 0) {
			t.Fatalf("窗口外的第 %d 页还留着位图或原图字节", i)
		}
	}
	if held == 0 || held > hi-lo+1 {
		t.Fatalf("窗口里留着 %d 页位图（窗口 %d..%d）", held, lo, hi)
	}
}

// 点开一话、页面列表还没回来就按 Esc 关掉详情：晚到的页面列表不能再把界面切进阅读器。
func TestClosingDetailCancelsChapterOpen(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	g := gateOps(t, h)
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	g.arm("ChapterPages")
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.Key(0, ui.KeyEscape)
	h.until("关掉详情", func() bool { return h.a.detail == nil })
	g.release("ChapterPages")
	h.until("取页请求回来", func() bool { return h.fake.Requests("ChapterPages") == 1 })
	if err := h.drainWithin("误进阅读器", func() bool { return h.a.screen == screenReader }, 50*time.Millisecond); err == nil {
		t.Fatal("关掉详情后，晚到的页面列表仍把界面切进了阅读器")
	}
	if h.a.screen != screenMain || h.a.section != sectionLib {
		t.Fatalf("界面不在书库：screen=%d section=%q", h.a.screen, h.a.section)
	}
}

// 末页往后翻时下一话还没到，等的时候往回翻了：页表回来只接上，不再把人拽进下一话。
func TestTurnBackCancelsPendingJumpToNextChapter(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 8
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	h.until("第 1 话载完", func() bool { return h.at("第 1 话", "1 / 8") && len(r.fetching) == 0 })
	release := h.fake.Hold("ChapterPages")
	defer release()
	for range 7 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("到末页", func() bool { return h.at("第 1 话", "8 / 8") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("在等第 2 话", func() bool { return r.fetching[r.chapterStep(1)] == joinAppendGo })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("回到第 7 页", func() bool { return h.at("第 1 话", "7 / 8") })
	release()
	h.until("第 2 话接上", func() bool { return len(r.fetching) == 0 && r.chapterIndex(len(r.pages)-1) == 1 })
	h.tt.Frame()
	if !h.at("第 1 话", "7 / 8") {
		t.Fatalf("往回翻后第 2 话的页表回来，把人带到了第 %d 话第 %d 页", r.chapterIndex(r.index)+1, r.pages[r.index].num+1)
	}
}

// pageGate 把假服务端的页图请求扣在半路，blocked 为 -1 时扣所有话，否则只扣那一话；
// 测试结束先放行，服务端才能关掉。started 是进了服务端的页图请求数。
type pageGate struct {
	blocked atomic.Int64
	started atomic.Int32
}

func gatePages(t *testing.T, h *harness) *pageGate {
	g, open := &pageGate{}, make(chan struct{})
	g.blocked.Store(-1)
	h.fake.PageImage = func(ch, n int) []byte {
		if b := g.blocked.Load(); b < 0 || int64(ch) == b {
			g.started.Add(1)
			<-open
		}
		return nil // 照常自动生成
	}
	t.Cleanup(func() { close(open) })
	return g
}

// 关掉阅读器后，还在路上的页图下载要跟着取消，不再接着下载、解码一堆用不上的页。
func TestClosingReaderCancelsPageLoads(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 12
	g := gatePages(t, h)
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.until("页图下载都在路上", func() bool { return g.started.Load() >= 4 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain })
	h.until("关掉阅读器后没有还在跑的下载", func() bool { return h.a.inflight.Load() == 0 })
}

// 换话后上一话还在路上的页图下载要取消：它们回来也会被丢掉，却占着网络和解码。
func TestSwitchingChapterCancelsOldPageLoads(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 12
	g := gatePages(t, h)
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && len(h.a.reader.pages) > 0 })
	r := h.a.reader
	g.blocked.Store(int64(r.path[0].id))
	h.until("页图下载都在路上", func() bool { return g.started.Load() >= 4 })
	h.click(zh.ReaderPreviousChapter())
	h.until("换成第 1 话", func() bool { return h.at("第 1 话", "1 / 12") && len(r.fetching) == 0 })
	h.until("第 1 话的页载完、第 2 话的下载都取消", func() bool {
		return r.pages[0].image != nil && h.a.inflight.Load() == 0
	})
	if r.pages[0].err != nil {
		t.Fatalf("第 1 话第一页报错：%q", r.pages[0].err(zh))
	}
}
