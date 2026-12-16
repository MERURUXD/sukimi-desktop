package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// crossHarness 开着第 1 话的第 1 页，每话 crossPages 页、只预载一屏：翻到末页附近才去取下一话，
// 打开后再扣住或弄坏取页，碰到的就是翻过末页时的那一次。
func crossHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, crossPages
	h.a.cfg.Reading, h.a.cfg.ReaderPreload = "ltr", preloadMin
	h.connect()
	h.openReader("虚构作品 2", "第 1 话 · 已读")
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
	return h
}

const crossPages = 8

// reading 按阅读器状态认正看的话与页：工具栏收起后顶栏的文字不在。
func (h *harness) reading(chapter string, page int) bool {
	r := h.a.reader
	return r != nil && len(r.pages) > 0 && r.here().chapter().name == chapter && r.pages[r.index].num+1 == page
}

func (h *harness) pageDown(n int) {
	for range n {
		h.tt.Key(0, ui.KeyPageDown)
	}
}

// 读完末页翻进下一话：胶囊说上一话已读完、进了哪一话，停一会儿自己收起；往回翻进上一话只说回到哪一话。
func TestCrossFinishedThenBack(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("翻进第 2 话，说第 1 话已读完", func() bool {
		return h.reading("第 2 话", 1) && h.tt.HasText(zh.ReaderCrossFinished("第 1 话"))
	})
	h.tt.Advance(crossStay + time.Second)
	h.until("停够了收起", func() bool { return !h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) })

	h.tt.Key(0, ui.KeyPageUp)
	h.until("往回翻进第 1 话：回到，不说已读完", func() bool {
		return h.reading("第 1 话", 3) && h.tt.HasText(zh.ReaderCrossBack()) && !h.tt.HasText(zh.ReaderCrossFinished("第 2 话"))
	})
}

// 用「下一话」跳过去：没看完上一话，只写新话名。
func TestCrossJumpDoesNotSayFinished(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.click(zh.ReaderNextChapter())
	h.until("跳到第 2 话", func() bool { return h.reading("第 2 话", 1) })
	if r := h.a.reader; r.cross.kind != crossJump || h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) {
		t.Fatalf("跳话的胶囊不对：%v", r.cross.kind)
	}
}

// 连续跨话：还是那一颗胶囊，换字并重新计时。
func TestCrossRapidReplaces(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("进第 2 话", func() bool { return h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) })
	h.tt.Advance(crossStay - 500*time.Millisecond)
	h.tt.Key(0, ui.KeyPageUp)
	h.until("换成回到第 1 话", func() bool {
		return h.tt.HasText(zh.ReaderCrossBack()) && !h.tt.HasText(zh.ReaderCrossFinished("第 1 话"))
	})
	h.tt.Advance(time.Second)
	h.tt.Frame()
	if !h.tt.HasText(zh.ReaderCrossBack()) {
		t.Fatal("换字后没有重新计时，跟着上一次的时间收起了")
	}
	h.tt.Advance(crossStay + time.Second)
	h.until("重新计时后照样收起", func() bool { return !h.tt.HasText(zh.ReaderCrossBack()) })
}

// 关了连续阅读：翻过末页停下，胶囊带「继续读」且不自动收；点它或再往后翻一次都接着读。
func TestCrossHeldContinues(t *testing.T) {
	for _, how := range []string{"button", "turn"} {
		t.Run(how, func(t *testing.T) {
			h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
			h.a.cfg.ReaderAutoNext = "off"
			for range 3 {
				h.tt.Key(0, ui.KeyPageDown)
			}
			h.until("停在末页，给继续读", func() bool {
				return h.reading("第 1 话", 3) && h.tt.HasText(zh.ReaderCrossContinue("第 2 话"))
			})
			h.tt.Advance(crossStay + time.Second)
			h.tt.Frame()
			if !h.tt.HasText(zh.ReaderCrossContinue("第 2 话")) {
				t.Fatal("停下等人的胶囊不该自动收起")
			}
			if how == "button" {
				h.click(zh.ReaderCrossContinue("第 2 话"))
			} else {
				h.tt.Key(0, ui.KeyPageDown)
			}
			h.until("接着读第 2 话", func() bool {
				return h.reading("第 2 话", 1) && h.tt.HasText(zh.ReaderCrossFinished("第 1 话"))
			})
		})
	}
}

// 下一话在取：胶囊转圈说正在载入；取到了换成已读完。
func TestCrossLoadingThenLands(t *testing.T) {
	h := crossHarness(t)
	release := h.fake.Hold("ChapterPages")
	defer release()
	h.pageDown(crossPages)
	h.until("翻过末页等下一话", func() bool { return h.tt.HasText(zh.ReaderCrossLoading()) && h.reading("第 1 话", crossPages) })
	release()
	h.until("取到后进第 2 话", func() bool {
		return h.reading("第 2 话", 1) && h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) && !h.tt.HasText(zh.ReaderCrossLoading())
	})
}

// 下一话没取到：胶囊写明原因，带重试与退出阅读，不自动收；重试取到就接着读。
func TestCrossFailedRetries(t *testing.T) {
	h := crossHarness(t)
	h.fake.SetFailOperation("ChapterPages", true)
	h.pageDown(crossPages)
	h.until("说第 2 话没取到", func() bool {
		return h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) && h.tt.HasText(zh.ReaderCrossExit()) && h.reading("第 1 话", crossPages)
	})
	h.tt.Advance(crossStay + time.Second)
	h.tt.Frame()
	if !h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) {
		t.Fatal("没取到的胶囊不该自动收起")
	}
	h.fake.SetFailOperation("ChapterPages", false)
	h.click(zh.CommonRetry())
	h.until("重试取到，接着读第 2 话", func() bool {
		return h.reading("第 2 话", 1) && !h.tt.HasText(zh.ReaderCrossFailed("第 2 话"))
	})
}

// 胶囊上的「退出阅读」关掉阅读器。
func TestCrossFailedExits(t *testing.T) {
	h := crossHarness(t)
	h.fake.SetFailOperation("ChapterPages", true)
	h.pageDown(crossPages)
	h.until("说没取到", func() bool { return h.tt.HasText(zh.ReaderCrossExit()) })
	h.click(zh.ReaderCrossExit())
	h.until("退出阅读器", func() bool { return h.a.screen != screenReader })
}

// 有来源的章节没取到：只给无法确认和重试，不说到头；重试取到了就照翻过末页接着读，进了别的来源在胶囊上说。
func TestCrossUnsureRetries(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...)), 1)
	u.pages.Store(true)
	u.a.cfg.Reading = "ltr"
	u.readAt(0, "第10话")
	u.readThrough()
	u.until("说没法确认", func() bool { return u.tt.HasText(zh.ReaderRouteUnsure()) && u.reading(0, "第10话", routePages) })
	u.mu.Lock()
	delete(u.blocked, u.ids[1])
	u.mu.Unlock()
	u.click(zh.CommonRetry())
	u.until("重取到 B，接着读 B 的第 11 话", func() bool {
		return u.reading(1, "第 11 话", 1) && u.tt.HasText(zh.ReaderCrossFrom("纸上书店")) && !u.tt.HasText(zh.ReaderRouteUnsure())
	})
}
