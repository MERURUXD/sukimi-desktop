package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// stripHarness 打开虚构作品 2 未读的第 3 话，页是 w×h 的图，等首屏的图载完。
func stripHarness(t *testing.T, pages, w, h int) *harness {
	t.Helper()
	hs := progressHarness(t, 2)
	hs.fake.Pages, hs.fake.PageWidth, hs.fake.PageHeight = pages, w, h
	hs.a.cfg.Reading = "strip"
	hs.read("第 3 话")
	r := hs.a.reader
	hs.until("first screen of images loaded", func() bool {
		_, last := r.list.Visible()
		for i := 0; i <= last && i < len(r.pages); i++ {
			if r.pages[i].aspect == 0 {
				return false
			}
		}
		return last >= 0
	})
	return hs
}

// 一屏放得下的短篇不用滚动：首次排版就看到了末页，退出时要记已读。
func TestStripShortChapterShownWholeMarksRead(t *testing.T) {
	h := stripHarness(t, 2, 400, 100)
	r := h.a.reader
	h.until("both pages visible", func() bool { return r.lastVisible == 1 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("reader closed", func() bool { return h.a.screen != screenReader })
	h.until("mark as read", func() bool { return h.fake.ChapterState(apitest.ChapterID(2, 3)).Read })
}

// 视口变高、滚动位置不变时，新露出来的页也算看到了。
func TestStripTallerWindowUpdatesLastVisible(t *testing.T) {
	h := stripHarness(t, 6, 400, 300)
	r := h.a.reader
	h.tt.Resize(float32(testerW), 560)
	h.until("visible range in the short window", func() bool { _, last := r.list.Visible(); return last >= 0 && r.lastVisible == last })
	before := r.lastVisible
	h.tt.Resize(float32(testerW), 900)
	h.until("one more page becomes visible after increasing the height", func() bool { _, last := r.list.Visible(); return last > before && r.lastVisible == last })
}

// 跳到已完整可见的页也要把它顶到视口上沿，不能只改页码不动画面。
func TestStripJumpAlignsVisiblePageToTop(t *testing.T) {
	h := stripHarness(t, 12, 400, 100)
	r := h.a.reader
	h.until("page 2 visible", func() bool { return r.lastVisible >= 1 })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("page 2 aligned to the top edge", func() bool {
		first, _ := r.list.Visible()
		return r.index == 1 && first == 1 && r.list.state().Y() > 0
	})
}

// 往回接上一话挪动了下标，错误页的重试仍要重新请求它自己那一页。
func TestStripRetryAfterPrependReloadsFailedPage(t *testing.T) {
	h := progressHarness(t, 2)
	h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 400, 100
	h.fake.SetBadPages(map[int]bool{0: true})
	h.a.cfg.Reading = "strip"
	h.read(zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	r := h.a.reader
	h.until("Chapter 2 page 1 fails to load", func() bool { return h.tt.HasText(zh.ReaderPageLoadFailed()) })
	h.fake.SetBadPages(nil)
	h.tt.Key(0, ui.KeyPageUp)
	h.until("Chapter 1 prepended", func() bool { return r.chapterIndex(0) == 0 && r.pages[0].image != nil })
	failed := pageKey{apitest.ChapterID(2, 2), 0}
	if i := r.find(failed); i < 0 || r.pages[i].err == nil {
		t.Fatalf("Chapter 2 page 1 should still show the error state: %d", i)
	}
	// 错误页按未知宽高比占位，很高：把它顶到上沿，重试按钮才不在底栏下面
	h.post(act(func() { r.list.ScrollTo(r.find(failed), style.Start) }))
	h.until("error page aligned to the top edge", func() bool { first, _ := r.list.Visible(); return first == r.find(failed) })
	h.click(zh.ReaderRetry())
	h.until("visible after retry", func() bool { i := r.find(failed); return i >= 0 && r.pages[i].image != nil })
}
