package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// stripEdgeHarness 用长条打开第 1 话：每话 crossPages 页、只预载一屏，打开后再弄坏取页，碰到的就是滚到底时的那一次。
func stripEdgeHarness(t *testing.T, autoNext bool) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, crossPages, 400, 600
	h.a.cfg.Reading, h.a.cfg.ReaderPreload = "strip", preloadMin
	if !autoNext {
		h.a.cfg.ReaderAutoNext = "off"
	}
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
	return h
}

// stripToEnd 把长条滚到底，等排版定下来（图载完改了行高、末尾块换了样子）再滚一次，直到真在底上、末页的比例已知。
func (h *harness) stripToEnd() {
	h.t.Helper()
	r := h.a.reader
	h.until("滚到底", func() bool {
		r.list.ScrollToEnd()
		h.tt.Frame()
		s := r.list.state()
		return s.MaxY() > 0 && r.seesEnd() && r.lastVisible == len(r.pages)-1
	})
}

// 两话之间是一条分隔：看到了上一话的末页就说已读完、接着是哪一话；分隔画在末页那一行里，行号仍是页号。
func TestStripSeparatorBetweenChapters(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("接上第 2 话", func() bool { return len(r.pages) >= 6 })
	r.list.ScrollTo(2, style.Start)
	h.until("第 1 话末页下面说已读完", func() bool { return h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) })
	r.list.ScrollTo(3, style.Start)
	h.until("第 4 行就是第 2 话第 1 页", func() bool { return r.index == 3 && h.reading("第 2 话", 1) })
}

// 长条往回接上没读过的上一话、停在它的末页：分隔照样说接着是哪一话，但不说上一话已读完。
func TestStripBackGlanceNotFinished(t *testing.T) {
	h := unreadHarness(t, "strip")
	r := h.a.reader
	h.tt.Key(0, ui.KeyUp)
	h.until("接上第 2 话、停在它的末页", func() bool { return len(r.path) == 2 && h.reading("第 2 话", 3) })
	h.until("末页下面的分隔", func() bool {
		return h.tt.HasExactText("第 2 话") || h.tt.HasText(zh.ReaderCrossFinished("第 2 话"))
	})
	if h.tt.HasText(zh.ReaderCrossFinished("第 2 话")) {
		t.Fatal("只是往回接上了第 2 话的末页，分隔说它已读完")
	}
}

// 关了连续阅读：一话读到底给「继续读」和「返回作品详情」；继续读把下一话接在下面并滚过去。
func TestStripTailHeldContinues(t *testing.T) {
	h := stripEdgeHarness(t, false)
	r := h.a.reader
	h.stripToEnd()
	h.until("末尾给继续读", func() bool {
		return h.tt.HasText(zh.ReaderCrossContinue("第 2 话")) && h.tt.HasText(zh.ReaderBackToDetail())
	})
	if len(r.path) != 1 {
		t.Fatal("关了连续阅读还接上了下一话")
	}
	h.click(zh.ReaderCrossContinue("第 2 话"))
	h.until("接着读第 2 话", func() bool { return h.reading("第 2 话", 1) })
}

// 「返回作品详情」：从详情页打开的就回到详情页。
func TestStripTailBackToDetail(t *testing.T) {
	h := stripEdgeHarness(t, false)
	h.stripToEnd()
	h.until("末尾给返回作品详情", func() bool { return h.tt.HasText(zh.ReaderBackToDetail()) })
	h.click(zh.ReaderBackToDetail())
	h.until("回到详情", func() bool { return h.a.screen != screenReader && h.a.shownDetail() != nil })
}

// 下一话没取到：末尾是失败块，写明原因，带重试；重试取到就接在下面。
func TestStripTailFailedRetries(t *testing.T) {
	h := stripEdgeHarness(t, true)
	r := h.a.reader
	h.fake.SetFailOperation("ChapterPages", true)
	h.stripToEnd()
	h.until("末尾说第 2 话没取到", func() bool { return h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) })
	requests := h.fake.Requests("ChapterPages")
	r.list.ScrollTo(len(r.pages)-3, style.Start)
	h.until("滚上去", func() bool { return r.lastVisible < len(r.pages)-1 })
	h.stripToEnd()
	if got := h.fake.Requests("ChapterPages"); got != requests {
		t.Fatalf("没取到之后每次滚动都在重取：%d → %d", requests, got)
	}
	h.fake.SetFailOperation("ChapterPages", false)
	h.click(zh.CommonRetry())
	h.until("重试取到，接上第 2 话", func() bool { return len(r.path) == 2 && !h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) })
}

// 最后一话读到底：只说读完了，不给继续读。
func TestStripTailLastChapter(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 3 话")
	h.stripToEnd()
	h.until("末尾说第 3 话已读完", func() bool { return h.tt.HasText(zh.ReaderCrossFinished("第 3 话")) })
	if h.tt.HasText(zh.ReaderCrossLoading()) || h.tt.HasText(zh.CommonRetry()) {
		t.Fatal("最后一话的末尾不该说在取或给重试")
	}
}

// 最后一话的末页比一屏高：在它顶上按翻页键先滚到底露出末尾块，不当成翻过了末页；到了底再按才打开完成界面。
func TestStripTurnAtTallLastPage(t *testing.T) {
	h := endHarness(t, "strip")
	r := h.a.reader
	h.until("停在末页顶上", func() bool {
		r.list.ScrollTo(len(r.pages)-1, style.Start)
		h.tt.Frame()
		return r.index == len(r.pages)-1 && r.lastVisible == len(r.pages)-1
	})
	h.until("核对完章节列表", func() bool { return h.a.inflight.Load() == 0 })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("滚到底，露出末尾块", func() bool { return h.tt.HasText(zh.ReaderEndPull()) })
	h.settle()
	if r.end != nil {
		t.Fatal("末页还没看完就打开了完成界面")
	}
	h.stripToEnd()
	h.tt.Key(0, ui.KeyPageDown)
	h.until("到了底再按，打开完成界面", func() bool { return r.end != nil })
}

// 多来源作品有来源的章节没取到：长条末尾只说无法确认、给重试，不说读到头。
func TestStripTailUnsure(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...)), 1)
	u.pages.Store(true)
	u.a.cfg.Reading = "strip"
	u.readAt(0, "第10话")
	u.a.reader.list.ScrollToEnd()
	u.until("末尾说无法确认", func() bool { return u.tt.HasText(zh.ReaderRouteUnsure()) && u.tt.HasText(zh.CommonRetry()) })
}

// 多来源作品在长条里、有来源的章节没取到：没滚到末尾就点「下一话」，在顶栏说无法确认，不是点了没反应。
func TestStripNextChapterSaysUnsure(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...)), 1)
	u.pages.Store(true)
	u.a.cfg.Reading = "strip"
	u.readAt(0, "第10话")
	r := u.a.reader
	u.tt.Frame()
	if r.lastVisible >= len(r.pages)-1 {
		t.Fatalf("末尾块已经在眼前，测不出：可见到第 %d 页", r.lastVisible+1)
	}
	// 末尾块在屏外也建着、也写着无法确认：顶栏说了就多出一处
	said := func() (n int) {
		for _, s := range u.tt.Texts() {
			if strings.Contains(s, zh.ReaderRouteUnsure()) {
				n++
			}
		}
		return n
	}
	before := said()
	u.click(zh.ReaderNextChapter())
	u.until("顶栏说无法确认", func() bool { return said() > before })
}

// 关了连续阅读，长条读到一话的底点「继续读」，下一话还在取时又在比一屏高的末页里往上滚了一点：那一下作废，
// 取到了照样接在下面，不把人拽进下一话；滚回底上也不复活。没滚到最底下就点的，先滚到底再算。
func TestStripContinueDropsWhenLeavingBottom(t *testing.T) {
	for _, move := range []string{"stay", "leave", "back"} {
		t.Run(move, func(t *testing.T) {
			h := stripEdgeHarness(t, false)
			r := h.a.reader
			h.stripToEnd()
			h.until("末尾给继续读", func() bool { return h.tt.HasText(zh.ReaderCrossContinue("第 2 话")) })
			// 按钮露着、末尾块底下唤起底栏的那一段还没滚出来
			h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, -40)
			h.until("没在最底下", func() bool { return !r.atBottom() })
			release := h.fake.Hold("ChapterPages")
			defer release()
			h.click(zh.ReaderCrossContinue("第 2 话"))
			h.until("在取第 2 话", func() bool { return h.tt.HasText(zh.ReaderCrossLoading()) })
			if move != "stay" {
				h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, -120)
				h.until("往上滚了一点，还在末页里", func() bool { return !r.atBottom() && r.lastVisible == len(r.pages)-1 })
			}
			if move == "back" {
				h.stripToEnd()
			}
			release()
			h.until("第 2 话接在下面", func() bool { return len(r.path) == 2 && len(r.fetching) == 0 })
			h.settle()
			if got, want := h.reading("第 2 话", 1), move == "stay"; got != want {
				t.Fatalf("%s：进了第 2 话 %v，停在 %s 第 %d 页", move, got, r.here().chapter().name, r.pages[r.index].num+1)
			}
		})
	}
}
