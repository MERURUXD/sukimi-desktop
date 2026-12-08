package main

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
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
	hs.until("首屏的图载完", func() bool {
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
	h.until("两页都可见", func() bool { return r.lastVisible == 1 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("退出阅读器", func() bool { return h.a.screen != screenReader })
	h.until("标已读", func() bool { return h.fake.ChapterState(apitest.ChapterID(2, 3)).Read })
}

// 视口变高、滚动位置不变时，新露出来的页也算看到了。
func TestStripTallerWindowUpdatesLastVisible(t *testing.T) {
	h := stripHarness(t, 6, 400, 300)
	r := h.a.reader
	h.tt.Resize(float32(testerW), 560)
	h.until("矮窗口的可见范围", func() bool { _, last := r.list.Visible(); return last >= 0 && r.lastVisible == last })
	before := r.lastVisible
	h.tt.Resize(float32(testerW), 900)
	h.until("变高后多看到一页", func() bool { _, last := r.list.Visible(); return last > before && r.lastVisible == last })
}

// 跳到已完整可见的页也要把它顶到视口上沿，不能只改页码不动画面。
func TestStripJumpAlignsVisiblePageToTop(t *testing.T) {
	h := stripHarness(t, 12, 400, 100)
	r := h.a.reader
	h.until("第 2 页已可见", func() bool { return r.lastVisible >= 1 })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("第 2 页顶到上沿", func() bool {
		first, _ := r.list.Visible()
		return r.index == 1 && first == 1 && r.list.state().Y() > 0
	})
}

