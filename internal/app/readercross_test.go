package app

import (
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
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
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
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
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("chapter 2 opened with chapter 1 completion notice", func() bool {
		return h.reading("第 2 话", 1) && h.tt.HasText(zh.ReaderCrossFinished("第 1 话"))
	})
	h.tt.Advance(crossStay + time.Second)
	h.until("automatic collapse after delay", func() bool { return !h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) })

	h.tt.Key(0, ui.KeyPageUp)
	h.until("return to chapter 1 with a return notice, not a completion notice", func() bool {
		return h.reading("第 1 话", 3) && h.tt.HasText(zh.ReaderCrossBack()) && !h.tt.HasText(zh.ReaderCrossFinished("第 2 话"))
	})
}

// 往回瞄一眼没读过的上一话的末页再翻回来：进度不把那一话记成读完，胶囊也不说已读完。
func TestCrossBackGlanceNotFinished(t *testing.T) {
	h := unreadHarness(t, "ltr")
	h.tt.Key(0, ui.KeyPageUp)
	h.until("last page of chapter 2 after going back", func() bool { return h.reading("第 2 话", 3) && h.tt.HasText(zh.ReaderCrossBack()) })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("return to chapter 3", func() bool { return h.reading("第 3 话", 1) && !h.tt.HasText(zh.ReaderCrossBack()) })
	if h.tt.HasText(zh.ReaderCrossFinished("第 2 话")) {
		t.Fatal("The notice said chapter 2 was finished after only a glance at its last page")
	}
	h.settle()
	if h.fake.ChapterState(apitest.ChapterID(2, 2)).Read {
		t.Fatal("Glancing at the previous chapter's last page marked chapter 2 read")
	}
}

// unreadHarness 打开第 3 话第 1 页，第 2 话没读过。
func unreadHarness(t *testing.T, mode string) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 600
	h.a.cfg.Reading = mode
	ch2 := apitest.ChapterID(2, 2)
	c := h.fake.ChapterState(ch2)
	c.Read, c.LastPage = false, 0
	h.fake.SetChapter(ch2, c)
	h.connect()
	h.openReader("虚构作品 2", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	return h
}

// 胶囊不挡翻页：从胶囊上开始的触控板横滑照样翻页。只有胶囊上的按钮接输入。
func TestCrossCapsuleLetsSwipesThrough(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.pageDown(3)
	h.until("chapter 2 opened with chapter 1 completion notice", func() bool {
		return h.reading("第 2 话", 1) && h.tt.HasText(zh.ReaderCrossFinished("第 1 话"))
	})
	at, _ := h.tt.Find(zh.ReaderCrossFinished("第 1 话"))
	p := ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2}
	h.tt.SendScroll(p, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan})
	for range 10 {
		h.tt.SendScroll(p, ui.ScrollEvent{DX: 40, Precise: true, Phase: ui.ScrollMoved})
	}
	h.tt.SendScroll(p, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded})
	h.until("next page after swiping horizontally from the notice pill", func() bool { return h.reading("第 2 话", 2) })
}

// 胶囊停够收起后就没了：换主题、减少动画让胶囊重建时，收起了的不再冒出来。
func TestCrossExpiredStaysGone(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.pageDown(3)
	h.until("chapter 2 opened", func() bool { return h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) })
	h.tt.Advance(crossStay + time.Second)
	h.until("automatic collapse after delay", func() bool { return !h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) })
	h.tt.SetDark(true)
	h.tt.SetReduceMotion(false)
	h.settle()
	if h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) {
		t.Fatal("Rebuilding the notice made an expired pill reappear")
	}
}

// 用「下一话」跳过去：没看完上一话，只写新话名。
func TestCrossJumpDoesNotSayFinished(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderNextChapter())
	h.until("jump to chapter 2", func() bool { return h.reading("第 2 话", 1) })
	if r := h.a.reader; r.cross.kind != crossJump || h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) {
		t.Fatalf("Unexpected chapter-jump notice: %v", r.cross.kind)
	}
}

// 连续跨话：还是那一颗胶囊，换字并重新计时。
func TestCrossRapidReplaces(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("chapter 2 opened", func() bool { return h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) })
	h.tt.Advance(crossStay - 500*time.Millisecond)
	h.tt.Key(0, ui.KeyPageUp)
	h.until("return notice for chapter 1", func() bool {
		return h.tt.HasText(zh.ReaderCrossBack()) && !h.tt.HasText(zh.ReaderCrossFinished("第 1 话"))
	})
	h.tt.Advance(time.Second)
	h.tt.Frame()
	if !h.tt.HasText(zh.ReaderCrossBack()) {
		t.Fatal("Changing the message did not restart the timer; the previous timer dismissed it")
	}
	h.tt.Advance(crossStay + time.Second)
	h.until("notice dismissed after the restarted timer", func() bool { return !h.tt.HasText(zh.ReaderCrossBack()) })
}

// 关了连续阅读：翻过末页停下，胶囊带「继续读」且不自动收；点它或再往后翻一次都接着读。
func TestCrossHeldContinues(t *testing.T) {
	for _, how := range []string{"button", "turn"} {
		t.Run(how, func(t *testing.T) {
			h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
			setPrefs(h.tt, ui.Preferences{TextScale: 1})
			h.a.cfg.ReaderAutoNext = "off"
			for range 3 {
				h.tt.Key(0, ui.KeyPageDown)
			}
			h.until("continue reading offered at the last page", func() bool {
				return h.reading("第 1 话", 3) && h.tt.HasText(zh.ReaderCrossContinue("第 2 话"))
			})
			h.tt.Advance(150 * time.Millisecond)
			if err := h.tt.Click(zh.ReaderCrossContinue("第 2 话")); err == nil {
				t.Fatal("Continue accepted a click before the capsule expanded")
			}
			h.tt.Advance(crossStay + time.Second)
			h.tt.Frame()
			if !h.tt.HasText(zh.ReaderCrossContinue("第 2 话")) {
				t.Fatal("A notice waiting for user input should not dismiss itself")
			}
			if how == "button" {
				h.click(zh.ReaderCrossContinue("第 2 话"))
			} else {
				h.tt.Key(0, ui.KeyPageDown)
			}
			h.until("reading continued in chapter 2", func() bool {
				return h.reading("第 2 话", 1) && h.tt.HasText(zh.ReaderCrossFinished("第 1 话"))
			})
		})
	}
}

// 关了连续阅读时往回瞄一眼没读过的上一话的末页再往后翻：停下给继续读，但不说上一话已读完。
func TestCrossHeldAfterGlanceNotFinished(t *testing.T) {
	h := unreadHarness(t, "ltr")
	h.a.cfg.ReaderAutoNext = "off"
	h.tt.Key(0, ui.KeyPageUp)
	h.until("last page of chapter 2 after going back", func() bool { return h.reading("第 2 话", 3) })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("continue reading offered at the last page", func() bool { return h.reading("第 2 话", 3) && h.tt.HasText(zh.ReaderCrossContinue("第 3 话")) })
	if h.tt.HasText(zh.ReaderCrossFinished("第 2 话")) {
		t.Fatal("The notice said chapter 2 was finished after only a glance at its last page")
	}
}

// 停下等人的胶囊说的是翻过末页时那一屏：不翻页、用底栏的分段跳到别的页也收起，不留在别的页上。
func TestCrossHeldClearsOnJump(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.a.cfg.ReaderAutoNext = "off"
	h.pageDown(3)
	h.until("continue reading offered at the last page", func() bool { return h.reading("第 1 话", 3) && h.tt.HasText(zh.ReaderCrossContinue("第 2 话")) })
	h.tt.MoveTo(ui.Point{X: 500, Y: h.a.reader.viewH - 4})
	h.until("bottom bar segments", func() bool { return h.tt.HasText(zh.ReaderJumpToPage(1)) })
	h.click(zh.ReaderJumpToPage(1))
	h.until("first page after jump with notice dismissed", func() bool {
		return h.reading("第 1 话", 1) && !h.tt.HasText(zh.ReaderCrossContinue("第 2 话"))
	})
}

// 下一话在取：胶囊转圈说正在载入；取到了换成已读完。
func TestCrossLoadingThenLands(t *testing.T) {
	h := crossHarness(t)
	release := h.fake.Hold("ChapterPages")
	defer release()
	h.pageDown(crossPages)
	h.until("waiting for the next chapter after advancing past the final page", func() bool { return h.tt.HasText(zh.ReaderCrossLoading()) && h.reading("第 1 话", crossPages) })
	release()
	h.until("chapter 2 opened after loading", func() bool {
		return h.reading("第 2 话", 1) && h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) && !h.tt.HasText(zh.ReaderCrossLoading())
	})
}

// 双页时最后一屏从它的第一页起：翻过末页时不动这一屏，在取下一话的胶囊留着，不因落到末页那一页被当成换了屏收起。
func TestCrossDoublePastEndKeepsSpread(t *testing.T) {
	h := crossHarness(t)
	h.a.cfg.ReaderOffset = "off"
	act(func() { h.a.setDouble(true) })()
	h.until("two-page display", func() bool { return h.a.reader.double() && h.reading("第 1 话", 1) })
	release := h.fake.Hold("ChapterPages")
	defer release()
	h.pageDown(crossPages/2 - 1)
	h.until("last spread starting at page 7 with images loaded", func() bool { return h.reading("第 1 话", crossPages-1) && h.a.reader.seesEnd() })
	h.pageDown(1)
	h.until("waiting for the next chapter after advancing past the final page", func() bool { return h.tt.HasText(zh.ReaderCrossLoading()) })
	h.settle()
	if !h.tt.HasText(zh.ReaderCrossLoading()) || !h.reading("第 1 话", crossPages-1) {
		t.Fatalf("Advancing past the last page changed the spread: page %d, visible text %q", h.a.reader.index+1, h.tt.Texts())
	}
}

// 下一话没取到：胶囊写明原因，带重试与退出阅读，不自动收；重试取到就接着读。
func TestCrossFailedRetries(t *testing.T) {
	h := crossHarness(t)
	h.fake.SetFailOperation("ChapterPages", true)
	h.pageDown(crossPages)
	h.until("chapter 2 fetch failure notice", func() bool {
		return h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) && h.tt.HasText(zh.ReaderCrossExit()) && h.reading("第 1 话", crossPages)
	})
	h.tt.Advance(crossStay + time.Second)
	h.tt.Frame()
	if !h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) {
		t.Fatal("Fetch failure notice should not dismiss itself")
	}
	h.fake.SetFailOperation("ChapterPages", false)
	h.click(zh.CommonRetry())
	h.until("chapter 2 opened after retry", func() bool {
		return h.reading("第 2 话", 1) && !h.tt.HasText(zh.ReaderCrossFailed("第 2 话"))
	})
}

// 翻过末页在取下一话时又往回翻：之后没取到不在别的页上冒出胶囊，记下留给末页；再翻过末页时照常再取、在胶囊上说。
func TestCrossFailAfterLeavingEnd(t *testing.T) {
	h := crossHarness(t)
	release := h.fake.Hold("ChapterPages")
	defer release()
	h.pageDown(crossPages)
	h.until("waiting for the next chapter after advancing past the final page", func() bool { return h.tt.HasText(zh.ReaderCrossLoading()) && h.reading("第 1 话", crossPages) })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("previous page with the loading notice dismissed", func() bool {
		return h.reading("第 1 话", crossPages-1) && !h.tt.HasText(zh.ReaderCrossLoading())
	})
	h.fake.SetFailOperation("ChapterPages", true)
	release()
	h.until("fetch completed", func() bool { return h.a.inflight.Load() == 0 })
	h.settle()
	if h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) {
		t.Fatal("After leaving the last page, the fetch failure notice appeared on a different page")
	}
	h.pageDown(2)
	h.until("second fetch failure after advancing past the last page again", func() bool {
		return h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) && h.reading("第 1 话", crossPages)
	})
}

// 翻过末页在取第 2 话时从换话菜单跳到第 3 话、读到它的末页：之后第 2 话没取到，那次请求已经不属于这里的末尾，
// 不冒「没取到」的胶囊，在第 3 话的末页上照常翻。
func TestCrossFailAfterJumpAway(t *testing.T) {
	h := crossHarness(t)
	release := h.fake.Hold("ChapterPages")
	defer release()
	h.pageDown(crossPages)
	h.until("waiting for chapter 2 after advancing past the last page", func() bool { return h.tt.HasText(zh.ReaderCrossLoading()) && h.reading("第 1 话", crossPages) })
	h.fake.Hold("ChapterPages")() // 之后的取页不再扣住，第 2 话那次照旧扣着
	h.tt.MoveTo(ui.Point{X: 500, Y: 10})
	h.until("top bar", func() bool { return h.tt.HasText(zh.ReaderChapters()) })
	h.click(zh.ReaderChapters())
	third := "第 3 话 · " + zh.ReaderStatusUnread()
	h.until("chapter picker", func() bool { return h.tt.HasText(third) })
	h.click(third)
	h.until("Jump to chapter 3", func() bool { return h.reading("第 3 话", 1) })
	h.pageDown(crossPages - 1)
	h.until("last page of chapter 3", func() bool { return h.reading("第 3 话", crossPages) && h.a.reader.seesEnd() })
	h.fake.SetFailOperation("ChapterPages", true)
	release()
	h.until("chapter 2 fetch completed", func() bool { return len(h.a.reader.fetching) == 0 && h.a.inflight.Load() == 0 })
	h.settle()
	if h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) {
		t.Fatal("After jumping to a different chapter, the fetch failure for chapter 2 appeared on the last page of chapter 3")
	}
}

// 胶囊上的「退出阅读」关掉阅读器。
func TestCrossFailedExits(t *testing.T) {
	h := crossHarness(t)
	h.fake.SetFailOperation("ChapterPages", true)
	h.pageDown(crossPages)
	h.until("unavailable notice", func() bool { return h.tt.HasText(zh.ReaderCrossExit()) })
	h.click(zh.ReaderCrossExit())
	h.until("reader closed", func() bool { return h.a.screen != screenReader })
}

// 有来源的章节没取到：只给无法确认和重试，不说到头；重试取到了就照翻过末页接着读，进了别的来源在胶囊上说。
func TestCrossUnsureRetries(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...)), 1)
	u.pages.Store(true)
	u.a.cfg.Reading = "ltr"
	u.readAt(0, "第10话")
	u.readThrough()
	u.until("unconfirmed result notice", func() bool { return u.tt.HasText(zh.ReaderRouteUnsure()) && u.reading(0, "第10话", routePages) })
	u.mu.Lock()
	delete(u.blocked, u.ids[1])
	u.mu.Unlock()
	u.click(zh.CommonRetry())
	u.until("chapter 11 from source B opened after retry", func() bool {
		return u.reading(1, "第 11 话", 1) && u.tt.HasText(zh.ReaderCrossFrom("纸上书店")) && !u.tt.HasText(zh.ReaderRouteUnsure())
	})
}

// 关了连续阅读停在末页、话名很长：上一话的名字先截短，「继续读」整颗留在胶囊里、不截一个字；
// 下一话的名字也长时才截按钮里的。
func TestCrossHeldLongTitlesKeepContinue(t *testing.T) {
	long := strings.Repeat("很长的话名", 12)
	var whole float32 // 话名都短时「继续读」有多宽
	for _, c := range []struct{ name, from, to string }{
		{"short", "第 1 话", "第 2 话"},
		{"from", "第 1 话" + long, "第 2 话"},
		{"both", "第 1 话" + long, "第 2 话" + long},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
			h.a.cfg.ReaderAutoNext = "off"
			d := h.a.reader.d
			act(func() {
				for i := range d.chapters {
					switch d.chapters[i].id {
					case apitest.ChapterID(2, 1):
						d.chapters[i].name = c.from
					case apitest.ChapterID(2, 2):
						d.chapters[i].name = c.to
					}
				}
			})()
			h.pageDown(3)
			label := zh.ReaderCrossContinue(c.to)
			h.until("continue reading offered at the last page", func() bool { return h.tt.HasText(label) })
			b, _ := h.tt.Find(label)
			if lo, hi := float32(testerW-crossW)/2, float32(testerW+crossW)/2; b.X < lo || b.X+b.W > hi+0.5 {
				t.Fatalf("Continue Reading spans %v to %v, outside its pill (%v to %v)", b.X, b.X+b.W, lo, hi)
			}
			switch c.name {
			case "short":
				whole = b.W
			case "from":
				if b.W < whole-0.01 {
					t.Fatalf("Only the previous chapter title was long, but Continue Reading shrank from %v to %v and clipped the next chapter title", whole, b.W)
				}
			}
			h.click(label)
			h.until("reading continued in chapter 2", func() bool { return h.reading(c.to, 1) })
		})
	}
}
