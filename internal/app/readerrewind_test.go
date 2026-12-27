package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/rewind"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// rewindHarness sets up 「虚构作品 2」 with six chapters of five pages: chapters 1 to 4 read,
// chapter 5 left at page 4, all last read ago.
func rewindHarness(t *testing.T, ago time.Duration) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 6, 5
	at := time.Now().Add(-ago).Unix()
	for k := 1; k <= 4; k++ {
		h.fake.SetChapter(apitest.ChapterID(2, k), apitest.Chapter{Order: k, Name: "第 " + string(rune('0'+k)) + " 话", Read: true, LastReadAt: at - 100})
	}
	h.fake.SetChapter(apitest.ChapterID(2, 5), apitest.Chapter{Order: 5, Name: "第 5 话", LastPage: 3, LastReadAt: at})
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", rewindRow)
	h.until("reader at chapter 5, page 4", func() bool { return h.a.screen == screenReader && h.tt.HasText("4 / 5") })
	return h
}

var rewindRow = zh.DetailChapterRowProgress("第 5 话", zh.DetailPageProgressUnknownTotal(4))

func (h *harness) chapterNow() string { return h.a.reader.here().chapter().name }

func (h *harness) hasTextContaining(part string) bool {
	return slices.ContainsFunc(h.tt.Texts(), func(s string) bool { return strings.Contains(s, part) })
}

func progressWrites(h *harness) int {
	n := 0
	for _, w := range h.fake.Writes() {
		if w.Op == "SaveProgress" {
			n++
		}
	}
	return n
}

// After a long break the reader offers a look-back; it leaves the followed place alone,
// survives leaving and reopening, and returning goes back to the original page.
func TestLookBackKeepsOriginalPlace(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer to look back", func() bool {
		return h.a.reader.resume.kind == resumeAsk && h.hasTextContaining("停在第 5 话 第 4 页")
	})
	var labels []string
	var prev3 func()
	for _, it := range h.a.rewindTargets(zh) {
		labels = append(labels, it.label+"|"+it.hint)
		if it.label == zh.ReaderResumePrev3() {
			prev3 = it.do
		}
	}
	want := []string{zh.ReaderResumePrev() + "|第 4 话", zh.ReaderResumePrev3() + "|" + zh.ReaderResumeFrom("第 2 话"), zh.ReaderResumeStart() + "|第 1 话", "|", zh.ReaderResumePick() + "|"}
	if !slices.Equal(labels, want) {
		t.Fatalf("Look-back choices %q, want %q", labels, want)
	}
	writes := progressWrites(h)
	act(prev3)()
	h.until("looking back at chapter 2", func() bool {
		return h.chapterNow() == "第 2 话" && h.tt.HasText(zh.ReaderRewindStarted("第 2 话")) && h.tt.HasText(zh.ReaderRewindBackTo("第 5 话"))
	})
	h.pageDown(6) // Through chapter 2 into chapter 3.
	h.until("chapter 3", func() bool { return h.chapterNow() == "第 3 话" })
	h.settle()
	if got := progressWrites(h); got != writes {
		t.Fatalf("A look-back wrote progress %d times: %+v", got-writes, h.fake.Writes())
	}

	h.tt.Key(0, ui.KeyEscape)
	h.until("details", func() bool { return h.a.screen == screenMain })
	h.settle()
	h.click(rewindRow)
	h.until("reopened at chapter 5", func() bool { return h.a.screen == screenReader && h.tt.HasText("4 / 5") })
	h.until("offer to continue", func() bool { return h.tt.HasText(zh.ReaderRewinding("第 3 话", "第 5 话", "4")) })
	h.click(zh.ReaderRewindContinue())
	h.until("back in chapter 3", func() bool { return h.chapterNow() == "第 3 话" })

	h.click(zh.ReaderRewindBackTo("第 5 话"))
	h.until("returned", func() bool {
		return h.chapterNow() == "第 5 话" && h.tt.HasText("4 / 5") && h.tt.HasText(zh.ReaderRewindReturned("第 5 话", "4"))
	})
	if _, ok := h.a.rewindStore().Get(h.a.account.Key(), 2); ok || h.a.reader.rewind != nil {
		t.Fatal("Returning should end the look-back")
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.until("progress written again", func() bool { return h.fake.ChapterState(apitest.ChapterID(2, 5)).LastPage == 4 })
}

// Reading on past the original page ends a look-back by itself.
func TestLookBackEndsAtOriginalPage(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	act(func() { h.a.rewindTargets(zh)[0].do() })()
	h.until("chapter 4", func() bool { return h.chapterNow() == "第 4 话" })
	h.pageDown(5)
	h.until("chapter 5", func() bool { return h.chapterNow() == "第 5 话" })
	h.pageDown(3)
	h.until("back at the original page", func() bool { return h.a.reader.rewind == nil && h.a.reader.resume.kind == resumeReturned })
}

// The offer appears only after a long break, and goes away when not taken.
func TestLookBackOfferOnlyAfterLongBreak(t *testing.T) {
	h := rewindHarness(t, 3*24*time.Hour)
	h.settle()
	if h.a.reader.resume.kind != resumeNone {
		t.Fatal("A recent read should not offer a look-back")
	}

	h = rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	h.pageDown(1)
	if h.a.reader.resume.kind != resumeAsk {
		t.Fatal("One page turn should not dismiss the offer")
	}
	h.pageDown(2)
	h.until("dismissed after three turns", func() bool { return h.a.reader.resume.kind == resumeNone })
	if h.a.reader.rewind != nil {
		t.Fatal("Ignoring the offer should not start a look-back")
	}
}

// Choosing an earlier chapter from the list after 「选择章节…」 starts a look-back.
func TestLookBackFromChapterList(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	act(h.a.pickRewind)()
	if h.a.reader.pop != popChapters {
		t.Fatal("The chapter list should open")
	}
	act(func() { h.a.reader.pop = popNone; h.a.pickListed(step{h.a.reader.d, apitest.ChapterID(2, 1)}) })()
	h.until("looking back at chapter 1", func() bool { return h.chapterNow() == "第 1 话" && h.a.reader.rewind != nil })
	if o := h.a.reader.rewind.Origin; o.Chapter != apitest.ChapterID(2, 5) || o.Page != 3 {
		t.Errorf("Original place %+v", o)
	}
}

// unread marks a fictional chapter of 「虚构作品 2」 unread in the open reader.
func unread(h *harness, k int) {
	act(func() {
		d := h.a.reader.d
		i := d.indexOf(apitest.ChapterID(2, k))
		d.chapters[i].read, d.chapters[i].lastPage = false, 0
	})()
}

func touched(h *harness, id int) bool {
	for _, w := range h.fake.Writes() {
		if slices.Contains(w.IDs, id) {
			return true
		}
	}
	return false
}

// Returning lands on the saved page even where the chapter would open elsewhere.
func TestLookBackReturnsToSavedPage(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	act(func() { h.a.rewindTargets(zh)[0].do() })()
	h.until("chapter 4", func() bool { return h.chapterNow() == "第 4 话" })
	act(func() { h.a.reader.rewind.Origin.Page = 1 })()
	act(h.a.returnFromRewind)()
	h.until("back at page 2 of chapter 5", func() bool { return h.chapterNow() == "第 5 话" && h.tt.HasText("2 / 5") })
	if h.a.reader.rewind != nil {
		t.Error("Landing should end the look-back")
	}
}

// Leaving the looked-back chapter on the way back writes nothing for it.
func TestLookBackReturnWritesNothingBehind(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	unread(h, 4)
	act(func() { h.a.rewindTargets(zh)[0].do() })()
	h.until("chapter 4", func() bool { return h.chapterNow() == "第 4 话" })
	h.pageDown(1)
	h.settle()
	act(h.a.returnFromRewind)()
	h.until("returned", func() bool { return h.chapterNow() == "第 5 话" && h.a.reader.rewind == nil })
	h.settle()
	if touched(h, apitest.ChapterID(2, 4)) {
		t.Fatalf("Returning wrote progress for the looked-back chapter: %+v", h.fake.Writes())
	}
}

// A cancelled 「选择章节…」 does not turn a later chapter change into a look-back.
func TestLookBackPickCancelled(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	act(h.a.pickRewind)()
	h.tt.Key(0, ui.KeyEscape)
	h.until("chapter list closed", func() bool { return h.a.reader.pop == popNone })
	act(func() { h.a.pickChapter(step{h.a.reader.d, apitest.ChapterID(2, 1)}) })()
	h.until("chapter 1", func() bool { return h.chapterNow() == "第 1 话" })
	if h.a.reader.rewind != nil {
		t.Fatal("A cancelled pick started a look-back")
	}
}

// In continuous mode, an unread chapter scrolled past during a look-back is not marked read.
func TestLookBackStripMarksNothingRead(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	unread(h, 3)
	act(func() { h.a.startRewind(step{h.a.reader.d, apitest.ChapterID(2, 2)}) })()
	h.until("chapter 2", func() bool { return h.chapterNow() == "第 2 话" })
	var added bool
	act(func() {
		// Chapter 3, short and unread, shown in full below the top of chapter 2.
		r := h.a.reader
		r.mode = "strip"
		r.path = []step{{r.d, apitest.ChapterID(2, 2)}, {r.d, apitest.ChapterID(2, 3)}}
		paths := pageList{paths: []string{"a", "b"}}
		r.pages = append(pagesOf(0, paths), pagesOf(1, paths)...)
		for i := range r.pages {
			r.pages[i].aspect = 1
		}
		r.index, r.lastVisible = 0, len(r.pages)
		added = h.a.stripEnds()
	})()
	h.settle()
	if added || touched(h, apitest.ChapterID(2, 3)) {
		t.Fatalf("A look-back marked a chapter read: %+v", h.fake.Writes())
	}
}

// Continuing a look-back after reopening starts at the page it reached.
func TestLookBackContinuesAtPageReached(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	act(func() { h.a.startRewind(step{h.a.reader.d, apitest.ChapterID(2, 2)}) })()
	h.until("chapter 2", func() bool { return h.chapterNow() == "第 2 话" })
	h.pageDown(2)
	h.until("page 3", func() bool { return h.tt.HasText("3 / 5") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("details", func() bool { return h.a.screen == screenMain })
	h.settle()
	h.click(rewindRow)
	h.until("offer to continue", func() bool { return h.tt.HasText(zh.ReaderRewindContinue()) })
	h.click(zh.ReaderRewindContinue())
	h.until("back at page 3 of chapter 2", func() bool { return h.chapterNow() == "第 2 话" && h.tt.HasText("3 / 5") })
}

// Opened at a later chapter of a work with several sources, the look-back choices reach back past the first step.
func TestLookBackTargetsAcrossRoute(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	u.readAt(0, "第10话")
	var labels []string
	act(func() {
		for _, it := range u.a.rewindTargets(zh) {
			labels = append(labels, it.label+"|"+it.hint)
		}
	})()
	if !slices.Contains(labels, zh.ReaderResumePrev5()+"|"+zh.ReaderResumeFrom("第5话")) || !slices.Contains(labels, zh.ReaderResumeStart()+"|第1话") {
		t.Fatalf("Look-back choices %q", labels)
	}
	if n := len(u.a.reader.rt.path.Steps()); n != 1 {
		t.Errorf("Listing the choices changed the reading route: %d steps", n)
	}
}

// Scrolling a continuous look-back down to the original page ends it.
func TestLookBackStripEndsAtOriginalPage(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	act(func() { h.a.rewindTargets(zh)[0].do() })()
	h.until("chapter 4", func() bool { return h.chapterNow() == "第 4 话" })
	act(func() {
		// Chapter 5 joined below chapter 4, scrolled by the reader to its original page.
		r := h.a.reader
		r.mode = "strip"
		r.path = []step{{r.d, apitest.ChapterID(2, 4)}, {r.d, apitest.ChapterID(2, 5)}}
		paths := pageList{paths: []string{"a", "b", "c", "d", "e"}}
		r.pages = append(pagesOf(0, paths), pagesOf(1, paths)...)
		h.a.readingSeen(true)
		r.index = 5 + 3
		h.a.trackProgress(false) // As the settled visible rows report it.
	})()
	if h.a.reader.rewind != nil {
		t.Fatal("Scrolling to the original page should end the look-back")
	}
}

// A failed chapter load during startRewind or pickListed must not leave a
// fake active look-back or persisted entry, and progress tracking on the
// current chapter must continue normally.
func TestLookBackStartAndPickLoadFailureRevertsState(t *testing.T) {
	for _, via := range []string{"startRewind", "pickListed"} {
		t.Run(via, func(t *testing.T) {
			h := rewindHarness(t, 90*24*time.Hour)
			h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
			h.settle()

			ch4, ch5 := apitest.ChapterID(2, 4), apitest.ChapterID(2, 5)
			h.fake.SetFailOperation("ChapterPages", true)

			act(func() {
				r := h.a.reader
				to := step{r.d, ch4}
				if via == "startRewind" {
					h.a.startRewind(to)
					return
				}
				h.a.pickRewind()
				r.pop = popNone
				h.a.pickListed(to)
			})()

			h.until("failed look-back load settled", func() bool {
				return len(h.a.reader.fetching) == 0 && h.a.reader.cross.kind == crossFailed
			})
			h.settle()

			r := h.a.reader
			if r.rewind != nil {
				t.Fatalf("%s failure left r.rewind set: %+v", via, r.rewind)
			}
			if r.rewindPending != nil {
				t.Fatalf("%s failure left r.rewindPending set: %+v", via, r.rewindPending)
			}
			if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); ok {
				t.Fatalf("%s failure persisted rewind entry in rewindStore", via)
			}
			if r.resume.kind == resumeStarted {
				t.Fatalf("%s failure showed resumeStarted note", via)
			}

			// Normal page turns in chapter 5 must still report reading progress.
			beforeWrites := progressWrites(h)
			h.tt.Key(0, ui.KeyPageUp)
			h.until("progress written after failed look-back", func() bool {
				return h.fake.ChapterState(ch5).LastPage == 2 && progressWrites(h) > beforeWrites
			})

			// Retrying the look-back once chapter loading recovers must succeed.
			h.fake.SetFailOperation("ChapterPages", false)
			act(func() {
				r := h.a.reader
				to := step{r.d, ch4}
				if via == "startRewind" {
					h.a.startRewind(to)
					return
				}
				h.a.pickRewind()
				r.pop = popNone
				h.a.pickListed(to)
			})()
			h.until("retry look-back loaded chapter 4", func() bool {
				return h.chapterNow() == "第 4 话" && h.a.reader.rewind != nil && h.a.reader.resume.kind == resumeStarted
			})
			if o := h.a.reader.rewind.Origin; o.Chapter != ch5 || o.Page != 2 {
				t.Fatalf("retry look-back origin = %+v, want chapter %d page 2", o, ch5)
			}
			if got, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); !ok || got != *h.a.reader.rewind {
				t.Fatalf("saved look-back = %+v %v, want %+v", got, ok, *h.a.reader.rewind)
			}
		})
	}
}

// A failed chapter load during returnFromRewind must clear r.returning while
// keeping the active look-back valid, so later normal forward paging into the
// original chapter does not end the look-back early on page 1, and retrying
// returnFromRewind still works.
func TestLookBackReturnLoadFailureClearsReturning(t *testing.T) {
	t.Run("forwardTurnKeepsLookBackUntilOriginPage", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
		ch4 := apitest.ChapterID(2, 4)
		act(func() { h.a.startRewind(step{h.a.reader.d, ch4}) })()
		h.until("looking back at chapter 4", func() bool { return h.chapterNow() == "第 4 话" && h.a.reader.rewind != nil })

		// Turn to the last page of chapter 4 so one more forward turn enters chapter 5 page 1.
		h.pageDown(4)
		h.until("chapter 4 last page", func() bool { return h.chapterNow() == "第 4 话" && h.tt.HasText("5 / 5") })
		// Let the chapter 5 prefetch finish; the return would otherwise join a request sent before the failure and succeed.
		h.until("chapter 5 prefetched", func() bool { return len(h.a.reader.fetching) == 0 })
		h.settle()

		h.fake.SetFailOperation("ChapterPages", true)
		act(h.a.returnFromRewind)()
		h.until("failed return settled", func() bool {
			return len(h.a.reader.fetching) == 0 && h.a.reader.cross.kind == crossFailed
		})
		h.settle()

		r := h.a.reader
		if r.returning != nil {
			t.Fatalf("failed returnFromRewind left r.returning set: %+v", r.returning)
		}
		if r.rewind == nil {
			t.Fatal("failed returnFromRewind should keep r.rewind active")
		}
		if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); !ok {
			t.Fatal("failed returnFromRewind should keep persisted look-back")
		}

		// Recover network and turn forward normally into chapter 5 page 1.
		h.fake.SetFailOperation("ChapterPages", false)
		h.pageDown(1)
		h.until("entered chapter 5 page 1", func() bool { return h.chapterNow() == "第 5 话" && h.tt.HasText("1 / 5") })
		if h.a.reader.rewind == nil {
			t.Fatal("entering chapter 5 page 1 ended look-back prematurely after a failed return")
		}

		// Advancing to the original page (page 4, 0-based index 3) ends the look-back.
		h.pageDown(3)
		h.until("ended look-back at original page", func() bool {
			return h.a.reader.rewind == nil && h.a.reader.resume.kind == resumeReturned && h.tt.HasText("4 / 5")
		})
	})

	t.Run("retryReturnSucceeds", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
		ch4 := apitest.ChapterID(2, 4)
		act(func() { h.a.startRewind(step{h.a.reader.d, ch4}) })()
		h.until("looking back at chapter 4", func() bool { return h.chapterNow() == "第 4 话" && h.a.reader.rewind != nil })
		h.settle()

		h.fake.SetFailOperation("ChapterPages", true)
		act(h.a.returnFromRewind)()
		h.until("failed return settled", func() bool {
			return len(h.a.reader.fetching) == 0 && h.a.reader.cross.kind == crossFailed
		})
		if h.a.reader.returning != nil || h.a.reader.rewind == nil {
			t.Fatalf("after failed return: returning=%+v rewind=%+v", h.a.reader.returning, h.a.reader.rewind)
		}

		h.fake.SetFailOperation("ChapterPages", false)
		act(h.a.returnFromRewind)()
		h.until("retry return landed on original page", func() bool {
			return h.chapterNow() == "第 5 话" && h.tt.HasText("4 / 5") && h.a.reader.rewind == nil && h.a.reader.resume.kind == resumeReturned
		})
	})
}

// Superseding an in-flight returnFromRewind must also clear r.returning so a
// later forward turn into the original chapter does not end the look-back early.
func TestLookBackReturnSupersededClearsReturning(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	ch4 := apitest.ChapterID(2, 4)
	act(func() { h.a.startRewind(step{h.a.reader.d, ch4}) })()
	h.until("looking back at chapter 4", func() bool { return h.chapterNow() == "第 4 话" && h.a.reader.rewind != nil })
	h.pageDown(4)
	// The last page prefetches chapter 5. A return started before that lands joins its request instead of sending the one held below.
	h.until("chapter 4 last page with chapter 5 appended", func() bool {
		return h.chapterNow() == "第 4 话" && h.tt.HasText("5 / 5") && len(h.a.reader.path) == 2 && len(h.a.reader.fetching) == 0
	})
	h.settle()

	release := h.fake.Hold("ChapterPages")
	defer release()
	act(h.a.returnFromRewind)()
	h.until("return fetch held", func() bool {
		waiting, _ := h.fake.Held("ChapterPages")
		return waiting == 1 && h.a.reader.returning != nil
	})

	// Re-selecting the current chapter supersedes the in-flight return.
	act(func() { h.a.goChapter(h.a.reader.here()) })()
	release()
	h.until("superseded return finished", func() bool { return len(h.a.reader.fetching) == 0 })
	h.settle()

	if h.a.reader.returning != nil {
		t.Fatalf("superseded returnFromRewind left r.returning set: %+v", h.a.reader.returning)
	}
	if h.a.reader.rewind == nil {
		t.Fatal("superseded returnFromRewind should keep r.rewind active")
	}

	h.pageDown(1)
	h.until("entered chapter 5 page 1", func() bool { return h.chapterNow() == "第 5 话" && h.tt.HasText("1 / 5") })
	if h.a.reader.rewind == nil {
		t.Fatal("entering chapter 5 page 1 ended look-back prematurely after superseded return")
	}
}

func hasAccessNamed(tt *ui.Tester, name string) bool {
	for _, info := range tt.AccessAll() {
		if info.Name == name || strings.Contains(info.Name, name) {
			return true
		}
	}
	return false
}

func accessCenter(tt *ui.Tester, name string) (ui.Point, bool) {
	for _, info := range tt.AccessAll() {
		if info.Name == name || strings.Contains(info.Name, name) {
			b := info.Bounds
			if b.W > 0 && b.H > 0 {
				return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}, true
			}
		}
	}
	return ui.Point{}, false
}

// Keep the look-back capsule mounted while any control inside it holds keyboard
// focus, while hovered, or while the reader-rewind menu is open; resume a full
// rewindIdle countdown once interaction leaves.
func TestReaderRewindCapsuleFocusAndMenuPauseAutoDismiss(t *testing.T) {
	t.Run("resumeAskFocusAndResumeIdle", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer shown", func() bool { return h.a.resumeShown() && h.a.reader.resume.kind == resumeAsk })

		for _, label := range []string{zh.ReaderResumeLookBack(), zh.ReaderResumeDismiss()} {
			if err := h.tt.Focus(label); err != nil {
				t.Fatalf("focus %s: %v", label, err)
			}
			// Keep pointer in neutral canvas so only keyboard focus holds the capsule.
			h.tt.MoveTo(ui.Point{X: 500, Y: 400})
			h.tt.Advance(rewindIdle + time.Second)
			if !h.a.resumeShown() || h.a.reader.resume.kind != resumeAsk {
				t.Fatalf("Capsule auto-dismissed while %s held keyboard focus", label)
			}
			if !h.tt.Focused(label) {
				t.Fatalf("Keyboard focus left %s while capsule should stay mounted", label)
			}
			if !hasAccessNamed(h.tt, label) {
				t.Fatalf("Accessibility tree dropped %s while focused", label)
			}
		}

		// Blur by clicking neutral canvas: stays visible past half rewindIdle, hides after full rewindIdle.
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.Frame()
		if h.tt.Focused(zh.ReaderResumeDismiss()) {
			t.Fatal("Focus did not leave dismiss button after clicking neutral canvas")
		}
		h.tt.Advance(rewindIdle / 2)
		if !h.a.resumeShown() {
			t.Fatal("Capsule hid immediately after focus left")
		}
		h.tt.Advance(rewindIdle)
		if h.a.resumeShown() || h.a.reader.resume.kind != resumeNone {
			t.Fatal("Capsule did not auto-dismiss after focus left and rewindIdle elapsed")
		}
	})

	t.Run("readerRewindMenuOpenPausesAutoDismiss", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer shown", func() bool { return h.a.resumeShown() && h.a.reader.resume.kind == resumeAsk })

		if err := h.tt.Focus(zh.ReaderResumeLookBack()); err != nil {
			t.Fatalf("focus look-back trigger: %v", err)
		}
		h.tt.MoveTo(ui.Point{X: 500, Y: 400})
		h.tt.Key(0, ui.KeyEnter)
		h.until("reader-rewind menu open", func() bool {
			m := h.a.menus["reader-rewind"]
			return m != nil && m.open
		})
		// Move selection into the menu items.
		h.tt.Key(0, ui.KeyDown)
		h.tt.Frame()

		h.tt.Advance(rewindIdle + time.Second)
		if !h.a.resumeShown() || h.a.reader.resume.kind != resumeAsk {
			t.Fatal("Capsule auto-dismissed while reader-rewind menu was open")
		}
		if m := h.a.menus["reader-rewind"]; m == nil || !m.open {
			t.Fatal("reader-rewind menu closed after rewindIdle elapsed")
		}
		if !hasAccessNamed(h.tt, zh.ReaderResumeLookBack()) {
			t.Fatal("Accessibility tree dropped look-back trigger while menu was open")
		}
		if !hasAccessNamed(h.tt, zh.ReaderResumePrev()) || !hasAccessNamed(h.tt, zh.ReaderResumePick()) {
			t.Fatal("Accessibility tree dropped reader-rewind menu items after rewindIdle")
		}

		// Close menu with Esc, then blur to neutral canvas and verify full rewindIdle countdown.
		h.tt.Key(0, ui.KeyEscape)
		h.until("reader-rewind menu closed", func() bool {
			m := h.a.menus["reader-rewind"]
			return m == nil || !m.open
		})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.Frame()
		h.tt.Advance(rewindIdle / 2)
		if !h.a.resumeShown() {
			t.Fatal("Capsule hid immediately after closing menu and blurring")
		}
		h.tt.Advance(rewindIdle)
		if h.a.resumeShown() || h.a.reader.resume.kind != resumeNone {
			t.Fatal("Capsule did not auto-dismiss after closing menu and blurring")
		}
	})

	t.Run("resumeBackFocusPausesAutoDismiss", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer shown", func() bool { return h.a.reader.resume.kind == resumeAsk })
		act(func() { h.a.startRewind(step{h.a.reader.d, apitest.ChapterID(2, 2)}) })()
		h.until("chapter 2", func() bool { return h.chapterNow() == "第 2 话" })
		h.tt.Key(0, ui.KeyEscape)
		h.until("details", func() bool { return h.a.screen == screenMain })
		h.settle()
		h.click(rewindRow)
		h.until("resumeBack shown", func() bool {
			return h.a.screen == screenReader && h.a.reader != nil && h.a.resumeShown() && h.a.reader.resume.kind == resumeBack
		})

		for _, label := range []string{zh.ReaderRewindContinue(), zh.ReaderRewindReturn()} {
			if err := h.tt.Focus(label); err != nil {
				t.Fatalf("focus %s: %v", label, err)
			}
			h.tt.MoveTo(ui.Point{X: 500, Y: 400})
			h.tt.Advance(rewindIdle + time.Second)
			if !h.a.resumeShown() || h.a.reader.resume.kind != resumeBack {
				t.Fatalf("resumeBack capsule auto-dismissed while %s held focus", label)
			}
			if !h.tt.Focused(label) {
				t.Fatalf("Keyboard focus left %s while resumeBack capsule should stay mounted", label)
			}
		}

		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.Frame()
		h.tt.Advance(rewindIdle / 2)
		if !h.a.resumeShown() {
			t.Fatal("resumeBack capsule hid immediately after focus left")
		}
		h.tt.Advance(rewindIdle)
		if h.a.resumeShown() || h.a.reader.resume.kind != resumeNone {
			t.Fatal("resumeBack capsule did not auto-dismiss after focus left")
		}
	})

	t.Run("hoverPausesAndTemporaryHideResets", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer shown", func() bool { return h.a.resumeShown() && h.a.reader.resume.kind == resumeAsk })

		pt, ok := accessCenter(h.tt, zh.ReaderResumeLookBack())
		if !ok {
			t.Fatal("could not locate look-back button bounds")
		}
		h.tt.MoveTo(pt)
		h.tt.Frame()
		h.tt.Advance(rewindIdle + time.Second)
		if !h.a.resumeShown() || h.a.reader.resume.kind != resumeAsk {
			t.Fatal("Capsule auto-dismissed while pointer hovered over look-back button")
		}

		// Temporarily hiding the capsule via a popover must reset hover/focus state on cleanup
		// so the capsule still auto-dismisses once the popover closes and pointer is away.
		act(func() { h.a.reader.pop = popChapters })()
		h.tt.Frame()
		h.tt.MoveTo(ui.Point{X: 500, Y: 400})
		h.tt.Frame()
		act(func() { h.a.reader.pop = popNone })()
		h.tt.Frame()
		if !h.a.resumeShown() {
			t.Fatal("Capsule did not return after temporary popover closed")
		}
		h.tt.Advance(rewindIdle + time.Second)
		if h.a.resumeShown() || h.a.reader.resume.kind != resumeNone {
			t.Fatal("Capsule stayed stuck after temporary unmount; cleanup did not reset busy signals")
		}
	})

	t.Run("mouseOpenedMenuPausesWhenPointerLeavesAndDismissButtonStillCloses", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer shown", func() bool { return h.a.resumeShown() && h.a.reader.resume.kind == resumeAsk })

		// Open menu via mouse click, then move pointer completely outside the capsule.
		h.click(zh.ReaderResumeLookBack())
		h.until("reader-rewind menu open", func() bool {
			m := h.a.menus["reader-rewind"]
			return m != nil && m.open
		})
		h.tt.MoveTo(ui.Point{X: 500, Y: 400})
		h.tt.Frame()
		h.tt.Advance(rewindIdle + time.Second)
		if !h.a.resumeShown() || h.a.reader.resume.kind != resumeAsk {
			t.Fatal("Capsule auto-dismissed while mouse-opened reader-rewind menu was open and pointer moved away")
		}
		if m := h.a.menus["reader-rewind"]; m == nil || !m.open {
			t.Fatal("Mouse-opened reader-rewind menu closed after rewindIdle while pointer was away")
		}

		// Close menu and verify clicking the dismiss button still clears the capsule immediately.
		h.tt.Key(0, ui.KeyEscape)
		h.until("reader-rewind menu closed", func() bool {
			m := h.a.menus["reader-rewind"]
			return m == nil || !m.open
		})
		h.tt.Advance(500 * time.Millisecond)
		h.click(zh.ReaderResumeDismiss())
		h.until("dismissed immediately", func() bool {
			return !h.a.resumeShown() && h.a.reader.resume.kind == resumeNone
		})
	})
}

// Reopening at the original page during a look-back (resumeBack) and continuing
// forward past the original page into the next chapter must dismiss resumeBack,
// end the look-back, hide the top-bar return button, mark the original chapter
// ended, and resume writing reading progress.
func TestLookBackResumeBackAdvanceEndsRewind(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	ch2, ch5, ch6 := apitest.ChapterID(2, 2), apitest.ChapterID(2, 5), apitest.ChapterID(2, 6)
	act(func() { h.a.startRewind(step{h.a.reader.d, ch2}) })()
	h.until("looking back at chapter 2", func() bool { return h.chapterNow() == "第 2 话" && h.a.reader.rewind != nil })

	// Close and reopen chapter 5 at page 4 to enter resumeBack.
	h.tt.Key(0, ui.KeyEscape)
	h.until("details", func() bool { return h.a.screen == screenMain })
	h.settle()
	h.click(rewindRow)
	h.until("reopened at chapter 5 page 4 with resumeBack", func() bool {
		return h.a.screen == screenReader && h.chapterNow() == "第 5 话" && h.tt.HasText("4 / 5") &&
			h.a.reader.resume.kind == resumeBack && h.a.reader.rewind != nil
	})
	writesBefore := progressWrites(h)

	// Advance forward past the original page (page 4 -> page 5) and into chapter 6.
	h.pageDown(1)
	h.until("page 5 ends look-back", func() bool {
		return h.chapterNow() == "第 5 话" && h.tt.HasText("5 / 5") &&
			h.a.reader.rewind == nil && h.a.reader.resume.kind == resumeNone
	})
	if h.tt.HasText(zh.ReaderRewindBackTo("第 5 话")) {
		t.Fatal("top bar still shows return-to-origin button after advancing past original page")
	}
	if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); ok {
		t.Fatal("persisted look-back was not dropped after advancing past original page")
	}
	if !h.a.reader.ended[step{h.a.reader.d, ch5}] {
		t.Fatal("chapter 5 was not marked ended in r.ended after reaching its last page")
	}

	h.pageDown(1)
	h.until("entered chapter 6 and wrote progress", func() bool {
		return h.chapterNow() == "第 6 话" && h.a.reader.rewind == nil &&
			h.fake.ChapterState(ch5).Read && progressWrites(h) > writesBefore
	})
	if h.a.reader.resume.kind != resumeNone {
		t.Fatalf("resume.kind = %v, want resumeNone", h.a.reader.resume.kind)
	}
	if h.tt.HasText(zh.ReaderRewindBackTo("第 5 话")) {
		t.Fatal("top bar still shows return-to-origin button in chapter 6")
	}
	h.pageDown(1)
	h.until("chapter 6 progress saved", func() bool {
		return h.fake.ChapterState(ch6).LastPage == 1
	})
}

// When the original place is already on the last page of the chapter, reopening
// into resumeBack and turning directly into the next chapter must end the
// look-back before leaveChapter runs so the original chapter is marked read.
func TestLookBackResumeBackLastPageCrossChapter(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 6, 5
	at := time.Now().Add(-90 * 24 * time.Hour).Unix()
	for k := 1; k <= 4; k++ {
		h.fake.SetChapter(apitest.ChapterID(2, k), apitest.Chapter{Order: k, Name: "第 " + string(rune('0'+k)) + " 话", Read: true, LastReadAt: at - 100})
	}
	ch2, ch5, ch6 := apitest.ChapterID(2, 2), apitest.ChapterID(2, 5), apitest.ChapterID(2, 6)
	h.fake.SetChapter(ch5, apitest.Chapter{Order: 5, Name: "第 5 话", LastPage: 4, LastReadAt: at})
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("the library", func() bool { return h.tt.HasText("虚构作品 2") })
	act(func() {
		if err := h.a.rewindStore().Put(h.a.rewindKey(), 2, rewind.Entry{
			Origin: rewind.Spot{Manga: 2, Chapter: ch5, Page: 4, Name: "第 5 话"},
			At:     rewind.Spot{Manga: 2, Chapter: ch2, Page: 0, Name: "第 2 话"},
		}); err != nil {
			t.Fatalf("seed rewindStore: %v", err)
		}
	})()
	lastPageRow := zh.DetailChapterRowProgress("第 5 话", zh.DetailPageProgressUnknownTotal(5))
	h.openReader("虚构作品 2", lastPageRow)
	h.until("reopened at chapter 5 last page with resumeBack", func() bool {
		return h.a.screen == screenReader && h.chapterNow() == "第 5 话" && h.tt.HasText("5 / 5") &&
			h.a.reader.resume.kind == resumeBack && h.a.reader.rewind != nil
	})
	if h.fake.ChapterState(ch5).Read {
		t.Fatal("chapter 5 should still be unread while resumeBack holds the look-back")
	}
	writesBefore := progressWrites(h)

	// One forward turn crosses directly from chapter 5's last page into chapter 6.
	h.pageDown(1)
	h.until("crossed into chapter 6 with chapter 5 finished", func() bool {
		return h.chapterNow() == "第 6 话" && h.a.reader.rewind == nil &&
			h.a.reader.resume.kind == resumeNone && h.fake.ChapterState(ch5).Read &&
			progressWrites(h) > writesBefore
	})
	if !h.a.reader.ended[step{h.a.reader.d, ch5}] {
		t.Fatal("chapter 5 was not marked ended in r.ended when crossing from its last page")
	}
	if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); ok {
		t.Fatal("persisted look-back was not dropped after crossing into chapter 6")
	}
	h.pageDown(1)
	h.until("chapter 6 progress saved", func() bool {
		return h.fake.ChapterState(ch6).LastPage == 1
	})
}

// Jumping from a look-back chapter via the chapter list directly to a chapter
// ahead of the original chapter must end the look-back without writing progress
// for the looked-back chapter.
func TestLookBackJumpAheadOfOriginEndsRewind(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	ch2, ch6 := apitest.ChapterID(2, 2), apitest.ChapterID(2, 6)
	unread(h, 2)
	act(func() { h.a.startRewind(step{h.a.reader.d, ch2}) })()
	h.until("looking back at chapter 2", func() bool { return h.chapterNow() == "第 2 话" && h.a.reader.rewind != nil })
	h.settle()

	act(func() { h.a.pickListed(step{h.a.reader.d, ch6}) })()
	h.until("jumped to chapter 6 and ended look-back", func() bool {
		return h.chapterNow() == "第 6 话" && h.a.reader.rewind == nil && h.a.reader.resume.kind == resumeNone
	})
	if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); ok {
		t.Fatal("persisted look-back was not dropped after jumping ahead of origin")
	}
	if h.tt.HasText(zh.ReaderRewindBackTo("第 5 话")) {
		t.Fatal("top bar still shows return-to-origin button after jumping ahead of origin")
	}
	if touched(h, ch2) {
		t.Fatalf("jumping ahead from look-back wrote progress for chapter 2: %+v", h.fake.Writes())
	}
	h.pageDown(1)
	h.until("chapter 6 progress saved", func() bool {
		return h.fake.ChapterState(ch6).LastPage == 1
	})
}

// Passive layout callbacks (input=false, scrolled=false) and backward paging
// under resumeBack must not prematurely end the look-back.
func TestLookBackResumeBackPassiveAndBackwardPreserved(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	ch2 := apitest.ChapterID(2, 2)
	act(func() { h.a.startRewind(step{h.a.reader.d, ch2}) })()
	h.until("looking back at chapter 2", func() bool { return h.chapterNow() == "第 2 话" && h.a.reader.rewind != nil })

	h.tt.Key(0, ui.KeyEscape)
	h.until("details", func() bool { return h.a.screen == screenMain })
	h.settle()
	h.click(rewindRow)
	h.until("reopened with resumeBack", func() bool {
		return h.a.screen == screenReader && h.chapterNow() == "第 5 话" &&
			h.a.reader.resume.kind == resumeBack && h.a.reader.rewind != nil
	})

	// Passive trackProgress(false) without user scroll must keep resumeBack and rewind.
	act(func() {
		h.a.reader.scrolled = false
		h.a.trackProgress(false)
	})()
	if h.a.reader.resume.kind != resumeBack || h.a.reader.rewind == nil {
		t.Fatalf("passive callback altered state: resume=%v rewind=%+v", h.a.reader.resume.kind, h.a.reader.rewind)
	}

	// Turning backward within chapter 5 keeps both resumeBack and rewind.
	h.tt.Key(0, ui.KeyPageUp)
	h.until("turned back to page 3", func() bool { return h.tt.HasText("3 / 5") })
	if h.a.reader.resume.kind != resumeBack || h.a.reader.rewind == nil {
		t.Fatalf("backward page turn within origin chapter altered state: resume=%v rewind=%+v", h.a.reader.resume.kind, h.a.reader.rewind)
	}

	// Turning backward across into chapter 4 dismisses resumeBack but keeps rewind active.
	h.tt.Key(0, ui.KeyPageUp)
	h.tt.Key(0, ui.KeyPageUp)
	h.tt.Key(0, ui.KeyPageUp)
	h.until("turned back into chapter 4", func() bool { return h.chapterNow() == "第 4 话" })
	if h.a.reader.resume.kind != resumeNone {
		t.Fatalf("crossing backward into chapter 4 kept resume=%v, want resumeNone", h.a.reader.resume.kind)
	}
	if h.a.reader.rewind == nil {
		t.Fatal("crossing backward into chapter 4 ended look-back")
	}
}

// Same-chapter returnFromRewind and continueRewind jumps via goSpot must reset
// zoom, pan, pending boundary wait state, and any open page menu, matching showSpread.
func TestGoSpotSameChapterResetsZoomMenuAndWait(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	r := h.a.reader
	ch5 := apitest.ChapterID(2, 5)
	h.until("page 4 rendered", func() bool { return r.pages[3].image != nil })

	// 1. Same-chapter returnFromRewind: start zoomed/panned on page 1 with page menu open and pushed wait state,
	// then return to origin on page 4 of the same chapter.
	h.post(act(func() {
		h.a.show(0)
		r.rewind = &rewind.Entry{
			Origin: rewind.Spot{Manga: r.d.m.id, Chapter: ch5, Page: 3, Name: "第 5 话"},
			At:     rewind.Spot{Manga: r.d.m.id, Chapter: ch5, Page: 0, Name: "第 5 话"},
		}
	}))
	h.until("page 1 rendered", func() bool { return r.index == 0 && r.pages[0].image != nil })

	h.tt.RightClickAt(h.pageCenter(0))
	h.until("page menu opened", func() bool { return h.a.pageMenuOpen() })

	h.post(act(func() {
		r.zoom, r.panX, r.panY = 2.0, 40, 175
		r.pushed = true
		h.a.returnFromRewind()
	}))
	h.until("returned to page 4", func() bool { return r.index == 3 && r.pages[r.index].num == 3 })

	if r.zoom != 1 || r.panX != 0 || r.panY != 0 {
		t.Fatalf("returnFromRewind kept stale zoom/pan: zoom=%v pan=(%v,%v), want 1 (0,0)", r.zoom, r.panX, r.panY)
	}
	if h.a.pageMenuOpen() {
		t.Fatal("returnFromRewind left page menu open")
	}
	if r.pushed {
		t.Fatal("returnFromRewind left pending wait state r.pushed=true")
	}
	if r.rewind != nil || r.resume.kind != resumeReturned {
		t.Fatalf("returnFromRewind altered rewind completion state: rewind=%+v resume=%v", r.rewind, r.resume.kind)
	}

	// 2. Same-chapter continueRewind: zoom/pan on page 4 with page menu open and wait state,
	// then continue look-back to page 2 of the same chapter while keeping r.rewind.
	h.tt.RightClickAt(h.pageCenter(3))
	h.until("page menu reopened", func() bool { return h.a.pageMenuOpen() })

	h.post(act(func() {
		r.rewind = &rewind.Entry{
			Origin: rewind.Spot{Manga: r.d.m.id, Chapter: ch5, Page: 3, Name: "第 5 话"},
			At:     rewind.Spot{Manga: r.d.m.id, Chapter: ch5, Page: 1, Name: "第 5 话"},
		}
		r.zoom, r.panX, r.panY = 2.0, -30, 120
		r.pulled = true
		h.a.continueRewind()
	}))
	h.until("continued to page 2", func() bool { return r.index == 1 && r.pages[r.index].num == 1 })

	if r.zoom != 1 || r.panX != 0 || r.panY != 0 {
		t.Fatalf("continueRewind kept stale zoom/pan: zoom=%v pan=(%v,%v), want 1 (0,0)", r.zoom, r.panX, r.panY)
	}
	if h.a.pageMenuOpen() {
		t.Fatal("continueRewind left page menu open")
	}
	if r.pulled {
		t.Fatal("continueRewind left pending wait state r.pulled=true")
	}
	if r.rewind == nil {
		t.Fatal("continueRewind should preserve active r.rewind")
	}
}

// Same-page goSpot while zoomed must still reset zoom/pan and dismiss the page menu
// without dropping wait state, and overflow fit modes must land at homePan().
func TestGoSpotSameChapterEdgeCases(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	r := h.a.reader
	ch5 := apitest.ChapterID(2, 5)
	h.until("page 4 rendered", func() bool { return r.pages[3].image != nil })

	// Same-page zoomed jump: i == r.index && r.half == 0.
	h.tt.RightClickAt(h.pageCenter(3))
	h.until("page menu opened", func() bool { return h.a.pageMenuOpen() })

	var none *rewind.Spot
	var samePageDone bool
	h.post(act(func() {
		r.zoom, r.panX, r.panY = 2.0, 25, 90
		r.pushed = true
		h.a.goSpot(rewind.Spot{Manga: r.d.m.id, Chapter: ch5, Page: 3}, &none)
		samePageDone = true
	}))
	h.until("same-page goSpot ran", func() bool { return samePageDone })

	if r.zoom != 1 || r.panX != 0 || r.panY != 0 {
		t.Fatalf("same-page goSpot kept stale zoom/pan: zoom=%v pan=(%v,%v), want 1 (0,0)", r.zoom, r.panX, r.panY)
	}
	if h.a.pageMenuOpen() {
		t.Fatal("same-page goSpot left page menu open")
	}
	if !r.pushed {
		t.Fatal("same-page goSpot should not drop wait state when page and half did not change")
	}

	// Overflow fit mode: resetZoom must land at homePan() rather than hardcoded (0, 0).
	var wantX, wantY float32
	h.post(act(func() {
		r.fit = "width"
		r.viewW, r.viewH = 800, 600
		r.pages[0].aspect = 0.5 // 800w => 1600h > 600 viewH, so homePan().y = (1600-600)/2 = 500
		r.zoom, r.panX, r.panY = 2.0, 123, -45
		h.a.goSpot(rewind.Spot{Manga: r.d.m.id, Chapter: ch5, Page: 0}, &none)
		w, ht := r.shownSize()
		wantX, wantY = r.homeOf(w, ht)
	}))
	h.until("jumped to page 1 in width fit", func() bool { return r.index == 0 })

	if wantY <= 0 {
		t.Fatalf("test setup expected vertical overflow in width fit, got homeOf=(%v,%v)", wantX, wantY)
	}
	if r.zoom != 1 || r.panX != wantX || r.panY != wantY {
		t.Fatalf("overflow-fit goSpot landed at zoom=%v pan=(%v,%v), want 1 (%v,%v)", r.zoom, r.panX, r.panY, wantX, wantY)
	}
}
