package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// crossHarness opens Chapter 1 at page 1, with crossPages per chapter and one screen of preload. The next chapter is not fetched until near the end,
// so holding or failing page-list requests after opening affects the request made while advancing past the last page.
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

// reading checks the chapter and page in reader state because the top bar may be hidden.
func (h *harness) reading(chapter string, page int) bool {
	r := h.a.reader
	return r != nil && len(r.pages) > 0 && r.here().chapter().name == chapter && r.pages[r.index].num+1 == page
}

func (h *harness) pageDown(n int) {
	for range n {
		h.tt.Key(0, ui.KeyPageDown)
	}
}

// Advancing from a finished chapter shows completion and the next chapter, then hides the notice. Going back reports only the chapter returned to.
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

// Glancing back at an unread chapter's last page and returning does not mark it read or show a completion notice.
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

// unreadHarness opens Chapter 3 on page 1 and leaves Chapter 2 unread.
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

// A horizontal touchpad gesture starting on the notice still turns the page. Only its buttons take input.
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

// An expired notice stays gone when theme and motion changes rebuild the view.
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

// Next chapter jumps without finishing the previous chapter; show the destination without a completion message.
func TestCrossJumpDoesNotSayFinished(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderNextChapter())
	h.until("jump to chapter 2", func() bool { return h.reading("第 2 话", 1) })
	if r := h.a.reader; r.cross.kind != crossJump || h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) {
		t.Fatalf("Unexpected chapter-jump notice: %v", r.cross.kind)
	}
}

// Rapid chapter transitions update one notice and restart its dismissal timer.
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

// With auto-advance off, turning past the last page leaves a persistent Continue reading notice; clicking it or turning again continues.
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

// With auto-advance off, glancing back at an unread chapter and turning forward offers Continue reading without saying that chapter is finished.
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

// The waiting notice belongs to the end spread. Jumping away with the bottom-bar page selector should dismiss it too.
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

// While the next chapter loads, show a spinner. Once it opens, replace loading with completion.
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

// The final two-page spread is anchored at its first page. Hold it while loading the next chapter so moving the index to the last page cannot dismiss the notice.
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

// A failed next-chapter fetch leaves a persistent notice with a reason, Retry, and Exit Reader. A successful retry continues reading.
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

// If the reader backs up while the next chapter loads, keep any later error for the end. Another turn past the end retries and can show the failure there.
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

// Jump to Chapter 3 and reach its last page while Chapter 2 is still loading. A failure for Chapter 2 no longer belongs to the active end,
// so it must not place a stale failure notice at the end of Chapter 3.
func TestCrossFailAfterJumpAway(t *testing.T) {
	h := crossHarness(t)
	release := h.fake.Hold("ChapterPages")
	defer release()
	h.pageDown(crossPages)
	h.until("waiting for chapter 2 after advancing past the last page", func() bool { return h.tt.HasText(zh.ReaderCrossLoading()) && h.reading("第 1 话", crossPages) })
	h.fake.Hold("ChapterPages")() // Let future page-list requests through without releasing the original Chapter 2 request.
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

func TestCrossFailedExits(t *testing.T) {
	h := crossHarness(t)
	h.fake.SetFailOperation("ChapterPages", true)
	h.pageDown(crossPages)
	h.until("unavailable notice", func() bool { return h.tt.HasText(zh.ReaderCrossExit()) })
	h.click(zh.ReaderCrossExit())
	h.until("reader closed", func() bool { return h.a.screen != screenReader })
}

// A missing source list makes the next chapter uncertain, not the end. Retry resumes the pending turn and names the other source when entered.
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

// When paused at chapter end, shorten the previous title first and leave the entire Continue reading button visible.
// Allow the label inside that button to shorten only if the next chapter title is long too.
func TestCrossHeldLongTitlesKeepContinue(t *testing.T) {
	long := strings.Repeat("很长的话名", 12)
	var whole float32 // Width of Continue reading with short chapter titles.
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
			if lo, hi := float32(testerW-noticeW)/2, float32(testerW+noticeW)/2; b.X < lo || b.X+b.W > hi+0.5 {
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

// Long chapter names in crossFailed and crossFinished must shrink inside the 560px capsule
// without overlapping Retry/Exit buttons, crushing the error reason, or pushing the next chapter title out of bounds.
func TestCrossNoticeLongChapterNamesFitCapsule(t *testing.T) {
	type localeCase struct {
		locale    string
		shortFrom string
		shortTo   string
		longFrom  string
		longTo    string
	}
	cases := []localeCase{
		{
			locale:    "zh-Hans",
			shortFrom: "第 1 话",
			shortTo:   "第 2 话",
			longFrom:  "第 108 话 虚构漫画超长副标题测试：黄昏回廊中的星辰与钟声以及未完的旅途纪念特别篇",
			longTo:    "第 109 话 虚构漫画超长下一话副标题测试：黎明港口与风帆启程前的漫长序章特别收录版",
		},
		{
			locale:    "en",
			shortFrom: "Ch. 1",
			shortTo:   "Ch. 2",
			longFrom:  "Chapter 108: Fictional Extra-Long Subtitle Through the Twilight Corridor of Forgotten Lanterns and Endless Echoes",
			longTo:    "Chapter 109: Fictional Extra-Long Next Chapter Subtitle Beyond the Harbor of Rising Tides and Silver Sails",
		},
	}
	sizes := []struct{ w, h int }{
		{860, 720},
		{1100, 720},
	}

	for _, sz := range sizes {
		for _, dark := range []bool{false, true} {
			for _, lc := range cases {
				themeName := "light"
				if dark {
					themeName = "dark"
				}
				name := fmt.Sprintf("%s/%s/%dx%d", lc.locale, themeName, sz.w, sz.h)
				t.Run(name, func(t *testing.T) {
					resetEpoch()
					a := &app{screen: screenReader, reader: &reader{mode: "ltr"}}
					tt := ui.NewTester(func() {
						a.readerNotice(func() bool { return false }, ui.NewSignal(float32(barH)))
					}, float32(sz.w), float32(sz.h))
					defer tt.Close()
					tt.SetDark(dark)
					tt.SetLocale(lc.locale)
					setPrefs(tt, ui.Preferences{TextScale: 1})
					tt.Frame()

					m := locales.In(lc.locale)
					capsuleLeft := float32(sz.w-noticeW) / 2
					capsuleRight := float32(sz.w+noticeW) / 2

					showCross := func(c crossing) {
						act(func() { a.cross(c) })()
						tt.Advance(1200 * time.Millisecond)
						tt.Frame()
					}
					findBox := func(text string) ui.Rect {
						t.Helper()
						b, ok := tt.Find(text)
						if !ok {
							t.Fatalf("missing text %q; UI: %q", text, tt.Texts())
						}
						return b
					}

					// 1. crossFailed with long chapter name.
					dFailed := &detail{chapters: []chapter{{id: 1, name: lc.shortFrom}, {id: 2, name: lc.longTo}}}
					showCross(crossing{
						kind:  crossFailed,
						from:  step{d: dFailed, id: 1},
						to:    step{d: dFailed, id: 2},
						err:   errReaderNoPages,
						retry: func() {},
					})
					titleBox := findBox(m.ReaderCrossFailed(lc.longTo))
					reasonBox := findBox(m.ReaderNoPages())
					retryBox := findBox(m.CommonRetry())
					exitBox := findBox(m.ReaderCrossExit())
					if titleBox.W <= 0 {
						t.Errorf("crossFailed long title width = %v, want > 0", titleBox.W)
					}
					if reasonBox.W <= 0 {
						t.Errorf("crossFailed reason width = %v, want > 0", reasonBox.W)
					}
					if titleBox.X < capsuleLeft-0.5 {
						t.Errorf("crossFailed title left = %v < capsuleLeft %v", titleBox.X, capsuleLeft)
					}
					if titleBox.X+titleBox.W > retryBox.X+0.5 {
						t.Errorf("crossFailed title overlaps Retry: title=[%v,%v] retry.X=%v", titleBox.X, titleBox.X+titleBox.W, retryBox.X)
					}
					if reasonBox.X+reasonBox.W > retryBox.X+0.5 {
						t.Errorf("crossFailed reason overlaps Retry: reason=[%v,%v] retry.X=%v", reasonBox.X, reasonBox.X+reasonBox.W, retryBox.X)
					}
					if retryBox.W <= 0 || exitBox.W <= 0 {
						t.Errorf("crossFailed buttons collapsed: retry.W=%v exit.W=%v", retryBox.W, exitBox.W)
					}
					if exitBox.X+exitBox.W > capsuleRight+0.5 {
						t.Errorf("crossFailed Exit overflows capsule: exitRight=%v > capsuleRight=%v", exitBox.X+exitBox.W, capsuleRight)
					}

					// 2. crossFinished with long previous chapter name and short next chapter name.
					dFinLongFrom := &detail{chapters: []chapter{{id: 1, name: lc.longFrom}, {id: 2, name: lc.shortTo}}}
					showCross(crossing{
						kind: crossFinished,
						from: step{d: dFinLongFrom, id: 1},
						to:   step{d: dFinLongFrom, id: 2},
					})
					fromBox := findBox(m.ReaderCrossFinished(lc.longFrom))
					toBox := findBox(lc.shortTo)
					if fromBox.W <= 0 {
						t.Errorf("crossFinished(longFrom) from.W = %v, want > 0", fromBox.W)
					}
					if toBox.W <= 0 {
						t.Errorf("crossFinished(longFrom) to.W = %v, want > 0", toBox.W)
					}
					if fromBox.X < capsuleLeft-0.5 {
						t.Errorf("crossFinished(longFrom) from.X = %v < capsuleLeft %v", fromBox.X, capsuleLeft)
					}
					if fromBox.X+fromBox.W >= toBox.X {
						t.Errorf("crossFinished(longFrom) from overlaps to: fromRight=%v >= to.X=%v", fromBox.X+fromBox.W, toBox.X)
					}
					if toBox.X+toBox.W > capsuleRight+0.5 {
						t.Errorf("crossFinished(longFrom) to overflows capsule: toRight=%v > capsuleRight=%v", toBox.X+toBox.W, capsuleRight)
					}

					// 3. crossFinished when both previous and next chapter names are long.
					dFinBoth := &detail{chapters: []chapter{{id: 1, name: lc.longFrom}, {id: 2, name: lc.longTo}}}
					showCross(crossing{
						kind: crossFinished,
						from: step{d: dFinBoth, id: 1},
						to:   step{d: dFinBoth, id: 2},
					})
					bothFrom := findBox(m.ReaderCrossFinished(lc.longFrom))
					bothTo := findBox(lc.longTo)
					if bothFrom.W <= 0 || bothTo.W <= 0 {
						t.Errorf("crossFinished(bothLong) collapsed: from.W=%v to.W=%v", bothFrom.W, bothTo.W)
					}
					if bothFrom.X+bothFrom.W >= bothTo.X {
						t.Errorf("crossFinished(bothLong) overlap: fromRight=%v >= to.X=%v", bothFrom.X+bothFrom.W, bothTo.X)
					}
					if bothTo.X+bothTo.W > capsuleRight+0.5 {
						t.Errorf("crossFinished(bothLong) to overflows capsule: toRight=%v > capsuleRight=%v", bothTo.X+bothTo.W, capsuleRight)
					}

					// 4. Short chapter names in both crossFailed and crossFinished remain intact and unclipped.
					dShort := &detail{chapters: []chapter{{id: 1, name: lc.shortFrom}, {id: 2, name: lc.shortTo}}}
					showCross(crossing{
						kind:  crossFailed,
						from:  step{d: dShort, id: 1},
						to:    step{d: dShort, id: 2},
						err:   errReaderNoPages,
						retry: func() {},
					})
					shortTitle := findBox(m.ReaderCrossFailed(lc.shortTo))
					shortRetry := findBox(m.CommonRetry())
					shortExit := findBox(m.ReaderCrossExit())
					if shortTitle.W <= 0 || shortTitle.X+shortTitle.W > shortRetry.X+0.5 || shortExit.X+shortExit.W > capsuleRight+0.5 {
						t.Errorf("crossFailed(short) invalid layout: title=%+v retry=%+v exit=%+v capsuleRight=%v", shortTitle, shortRetry, shortExit, capsuleRight)
					}

					showCross(crossing{
						kind: crossFinished,
						from: step{d: dShort, id: 1},
						to:   step{d: dShort, id: 2},
					})
					shortFrom := findBox(m.ReaderCrossFinished(lc.shortFrom))
					shortTo := findBox(lc.shortTo)
					if shortFrom.W <= 0 || shortTo.W <= 0 || shortFrom.X+shortFrom.W >= shortTo.X || shortTo.X+shortTo.W > capsuleRight+0.5 {
						t.Errorf("crossFinished(short) invalid layout: from=%+v to=%+v capsuleRight=%v", shortFrom, shortTo, capsuleRight)
					}
				})
			}
		}
	}
}
