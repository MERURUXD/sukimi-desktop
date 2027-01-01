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

// Chapter 6 can still be loading from the original visit to chapter 5.
// If it lands after chapter 5 is appended again, it is adjacent and stays.
func (h *harness) waitRewindPrefetch() {
	h.t.Helper()
	h.until("chapter 4 last page with chapter 5 appended", func() bool {
		r := h.a.reader
		if !h.reading("第 4 话", 5) || !h.tt.HasText("5 / 5") || len(r.fetching) != 0 {
			return false
		}
		if len(r.path) < 2 || r.path[0].id != apitest.ChapterID(2, 4) || r.path[1].id != apitest.ChapterID(2, 5) {
			return false
		}
		return len(r.path) == 2 || len(r.path) == 3 && r.path[2].id == apitest.ChapterID(2, 6)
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
	h.waitRewindPrefetch()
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

// Canceling an in-flight returnFromRewind must clear r.returning immediately
// before the old response returns, so turning forward into an already-appended
// original chapter cannot end the active look-back prematurely.
func TestLookBackReturnSupersededClearsReturningBeforeResponse(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	ch4 := apitest.ChapterID(2, 4)
	act(func() { h.a.startRewind(step{h.a.reader.d, ch4}) })()
	h.until("looking back at chapter 4", func() bool { return h.chapterNow() == "第 4 话" && h.a.reader.rewind != nil })
	h.pageDown(4)
	h.waitRewindPrefetch()
	h.settle()

	release := h.fake.Hold("ChapterPages")
	defer release()
	act(h.a.returnFromRewind)()
	h.until("return fetch held", func() bool {
		waiting, _ := h.fake.Held("ChapterPages")
		return waiting == 1 && h.a.reader.returning != nil
	})

	// Re-selecting the current chapter cancels the in-flight return before it returns.
	act(func() { h.a.goChapter(h.a.reader.here()) })()
	if h.a.reader.returning != nil {
		t.Fatalf("superseded returnFromRewind left r.returning set before response: %+v", h.a.reader.returning)
	}

	// Turn forward into the already-appended original chapter while the canceled return is still in flight.
	h.pageDown(1)
	h.until("entered chapter 5 page 1", func() bool { return h.chapterNow() == "第 5 话" && h.tt.HasText("1 / 5") })
	if h.a.reader.rewind == nil {
		t.Fatal("entering chapter 5 page 1 before canceled return response ended look-back prematurely")
	}
	if h.a.reader.resume.kind == resumeReturned {
		t.Fatal("entering chapter 5 page 1 triggered resumeReturned after canceled return")
	}

	release()
	h.until("superseded return finished", func() bool { return len(h.a.reader.fetching) == 0 })
	h.settle()
	if h.a.reader.rewind == nil || h.a.reader.returning != nil {
		t.Fatalf("unexpected rewind state after late return response: rewind=%+v returning=%+v", h.a.reader.rewind, h.a.reader.returning)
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

// In two-up mode (both LTR and RTL) with single first page enabled, returning
// from a look-back onto the last spread [3, 4] when Origin.Page is the second
// page (4) must land immediately without sticking on the completion screen or
// writing progress before landing.
func TestLookBackTwoUpLastSpreadSecondPageLands(t *testing.T) {
	portrait := pagePNG(t, 100, 160)
	for _, mode := range []string{"ltr", "rtl"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Chapters, h.fake.Pages = 2, 5
			at := time.Now().Add(-90 * 24 * time.Hour).Unix()
			ch1, ch2 := apitest.ChapterID(2, 1), apitest.ChapterID(2, 2)
			h.fake.SetChapter(ch1, apitest.Chapter{Order: 1, Name: "第 1 话", Read: true, LastReadAt: at - 100})
			h.fake.SetChapter(ch2, apitest.Chapter{Order: 2, Name: "第 2 话", LastPage: 4, LastReadAt: at})
			h.fake.PageImage = func(_, _ int) []byte { return portrait }
			h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = mode, true, "on"

			h.connect()
			row := zh.DetailChapterRowProgress("第 2 话", zh.DetailPageProgressUnknownTotal(5))
			h.openReader("虚构作品 2", row)
			h.until("opened ch2 last spread [3 4] decoded", func() bool {
				r := h.a.reader
				return h.a.screen == screenReader && r != nil && h.chapterNow() == "第 2 话" &&
					len(r.pages) >= 5 && r.pages[3].image != nil && r.pages[4].image != nil
			})
			act(func() { h.a.progress().Flush() })()
			h.until("pre-rewind progress settled", func() bool { return !h.a.progress().Pending() })

			act(func() { h.a.startRewind(step{h.a.reader.d, ch1}) })()
			h.until("looking back at ch1", func() bool {
				r := h.a.reader
				return h.chapterNow() == "第 1 话" && r.rewind != nil && r.rewind.Origin.Page == 4
			})
			h.settle()
			writesBefore := progressWrites(h)

			// Advance through ch1 ([0], [1,2], [3,4]) into ch2 ([0], [1,2]): 4 turns; look-back must remain active with no progress writes.
			for range 4 {
				act(func() { h.a.turn(1) })()
				h.until("spread settled", func() bool { return len(h.a.reader.fetching) == 0 })
			}
			h.until("ch2 spread [1 2]", func() bool {
				r := h.a.reader
				return h.chapterNow() == "第 2 话" && r.pages[r.index].num == 1
			})
			if h.a.reader.rewind == nil {
				t.Fatal("look-back ended prematurely before reaching origin spread [3 4]")
			}
			if got := progressWrites(h); got != writesBefore {
				t.Fatalf("look-back wrote progress %d times before landing: %+v", got-writesBefore, h.fake.Writes())
			}

			// One more forward turn lands on ch2 [3, 4], which includes Origin.Page=4.
			act(func() { h.a.turn(1) })()
			h.until("landed look-back on ch2 last spread [3 4]", func() bool {
				r := h.a.reader
				return h.chapterNow() == "第 2 话" && r.pages[r.index].num == 3 &&
					r.rewind == nil && r.resume.kind == resumeReturned
			})
			if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); ok {
				t.Fatal("persisted look-back was not dropped after landing on [3 4]")
			}

			// Wait for last spread images to decode, then turn forward into completion screen and back to [3, 4].
			h.until("ch2 last spread decoded", func() bool {
				r := h.a.reader
				sp := r.spread()
				return len(sp) == 2 && r.pages[sp[0]].orig != 0 && r.pages[sp[1]].orig != 0
			})
			act(func() { h.a.turn(1) })()
			h.until("completion screen shown", func() bool { return h.a.reader.end != nil })
			if h.a.reader.rewind != nil {
				t.Fatalf("look-back lingered on completion screen: %+v", h.a.reader.rewind)
			}

			act(func() { h.a.turn(-1) })()
			h.until("returned from completion screen to [3 4]", func() bool {
				r := h.a.reader
				return r.end == nil && h.chapterNow() == "第 2 话" && r.pages[r.index].num == 3
			})
			if h.a.reader.rewind != nil {
				t.Fatalf("look-back reappeared after backing out of completion screen: %+v", h.a.reader.rewind)
			}
		})
	}
}

// In two-up mode (LTR and RTL), both the first and second page of a spread
// (left/right page depending on reading direction) must land an active look-back
// when that spread becomes visible, and reopening in resumeBack must preserve
// the look-back without prematurely committing reading progress until the user
// advances past the origin spread.
func TestLookBackTwoUpBothSpreadHalvesAndResumeBack(t *testing.T) {
	portrait := pagePNG(t, 100, 160)
	cases := []struct {
		name       string
		mode       string
		originPage int // 0-based page inside ch2 (spreads: [0], [1,2], [3,4])
		spreadHead int // first page number of the spread containing originPage
		hasNextInC bool
	}{
		{name: "ltr_mid_first", mode: "ltr", originPage: 1, spreadHead: 1, hasNextInC: true},
		{name: "ltr_mid_second", mode: "ltr", originPage: 2, spreadHead: 1, hasNextInC: true},
		{name: "rtl_mid_first", mode: "rtl", originPage: 1, spreadHead: 1, hasNextInC: true},
		{name: "rtl_mid_second", mode: "rtl", originPage: 2, spreadHead: 1, hasNextInC: true},
		{name: "ltr_last_first", mode: "ltr", originPage: 3, spreadHead: 3, hasNextInC: false},
		{name: "ltr_last_second", mode: "ltr", originPage: 4, spreadHead: 3, hasNextInC: false},
		{name: "rtl_last_first", mode: "rtl", originPage: 3, spreadHead: 3, hasNextInC: false},
		{name: "rtl_last_second", mode: "rtl", originPage: 4, spreadHead: 3, hasNextInC: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Chapters, h.fake.Pages = 3, 5
			at := time.Now().Add(-90 * 24 * time.Hour).Unix()
			ch1, ch2, ch3 := apitest.ChapterID(2, 1), apitest.ChapterID(2, 2), apitest.ChapterID(2, 3)
			h.fake.SetChapter(ch1, apitest.Chapter{Order: 1, Name: "第 1 话", Read: true, LastReadAt: at - 100})
			h.fake.SetChapter(ch2, apitest.Chapter{Order: 2, Name: "第 2 话", LastPage: tc.originPage, LastReadAt: at})
			h.fake.SetChapter(ch3, apitest.Chapter{Order: 3, Name: "第 3 话", LastReadAt: 0})
			h.fake.PageImage = func(_, _ int) []byte { return portrait }
			h.a.cfg.Reading, h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = tc.mode, true, "on"

			h.connect()
			h.until("library loaded", func() bool { return h.tt.HasText("虚构作品 2") })
			// 1. Seed a saved look-back at ch1 with Origin at tc.originPage in ch2, then open ch2 into resumeBack.
			act(func() {
				if err := h.a.rewindStore().Put(h.a.rewindKey(), 2, rewind.Entry{
					Origin: rewind.Spot{Manga: 2, Chapter: ch2, Page: tc.originPage, Name: "第 2 话"},
					At:     rewind.Spot{Manga: 2, Chapter: ch1, Page: 0, Name: "第 1 话"},
				}); err != nil {
					t.Fatalf("seed rewindStore: %v", err)
				}
			})()
			writesBefore := progressWrites(h)
			row := zh.DetailChapterRowProgress("第 2 话", zh.DetailPageProgressUnknownTotal(tc.originPage+1))
			h.openReader("虚构作品 2", row)
			h.until("reopened ch2 with resumeBack", func() bool {
				r := h.a.reader
				return h.a.screen == screenReader && r != nil && h.chapterNow() == "第 2 话" &&
					len(r.pages) >= 5 && r.pages[tc.spreadHead].image != nil && r.pages[tc.spreadHead+1].image != nil
			})
			h.settle()
			if h.a.reader.resume.kind != resumeBack || h.a.reader.rewind == nil {
				t.Fatalf("reopening at page %d lost resumeBack/rewind: resume=%v rewind=%+v", tc.originPage, h.a.reader.resume.kind, h.a.reader.rewind)
			}
			if h.fake.ChapterState(ch2).Read {
				t.Fatalf("ch2 was prematurely marked read while resumeBack held look-back at page %d", tc.originPage)
			}
			if got := progressWrites(h); got != writesBefore {
				t.Fatalf("reopening in resumeBack wrote progress prematurely: %+v", h.fake.Writes())
			}

			// Turning back one spread and returning to the origin spread keeps resumeBack and writes nothing.
			act(func() { h.a.turn(-1) })()
			h.settle()
			act(func() { h.a.turn(1) })()
			h.until("back on origin spread", func() bool {
				r := h.a.reader
				return h.chapterNow() == "第 2 话" && r.pages[r.index].num == tc.spreadHead
			})
			h.settle()
			if h.a.reader.resume.kind != resumeBack || h.a.reader.rewind == nil {
				t.Fatalf("returning to origin spread [%d %d] cleared resumeBack/rewind: resume=%v rewind=%+v",
					tc.spreadHead, tc.spreadHead+1, h.a.reader.resume.kind, h.a.reader.rewind)
			}
			if got := progressWrites(h); got != writesBefore {
				t.Fatalf("turning back and returning to origin spread wrote progress prematurely: %+v", h.fake.Writes())
			}

			// 2. Advancing past the origin spread clears resumeBack and ends the look-back.
			act(func() { h.a.turn(1) })()
			if tc.hasNextInC {
				h.until("advanced past origin spread within ch2", func() bool {
					r := h.a.reader
					return h.chapterNow() == "第 2 话" && r.pages[r.index].num == tc.spreadHead+2 &&
						r.rewind == nil && r.resume.kind == resumeNone
				})
			} else {
				h.until("advanced past last spread into ch3", func() bool {
					r := h.a.reader
					return h.chapterNow() == "第 3 话" && r.rewind == nil && r.resume.kind == resumeNone
				})
			}

			// 3. Active look-back landing from ch1 onto the origin spread (fresh harness).
			h2 := newHarness(t, "NONE", nil, "")
			h2.fake.Chapters, h2.fake.Pages = 3, 5
			h2.fake.SetChapter(ch1, apitest.Chapter{Order: 1, Name: "第 1 话", Read: true, LastReadAt: at - 100})
			h2.fake.SetChapter(ch2, apitest.Chapter{Order: 2, Name: "第 2 话", LastPage: tc.originPage, LastReadAt: at})
			h2.fake.SetChapter(ch3, apitest.Chapter{Order: 3, Name: "第 3 话", LastReadAt: 0})
			h2.fake.PageImage = func(_, _ int) []byte { return portrait }
			h2.a.cfg.Reading, h2.a.cfg.ReaderDouble, h2.a.cfg.ReaderOffset = tc.mode, true, "on"

			h2.connect()
			h2.openReader("虚构作品 2", row)
			h2.until("opened ch2 for active landing", func() bool {
				r := h2.a.reader
				return h2.a.screen == screenReader && r != nil && h2.chapterNow() == "第 2 话" &&
					len(r.pages) >= 5 && r.pages[tc.spreadHead].image != nil && r.pages[tc.spreadHead+1].image != nil
			})
			act(func() { h2.a.progress().Flush() })()
			h2.until("pre-rewind progress settled", func() bool { return !h2.a.progress().Pending() })
			act(func() { h2.a.startRewind(step{h2.a.reader.d, ch1}) })()
			h2.until("active look-back in ch1", func() bool {
				r := h2.a.reader
				return h2.chapterNow() == "第 1 话" && r.rewind != nil && r.rewind.Origin.Page == tc.originPage
			})
			h2.settle()
			writesBefore = progressWrites(h2)
			// Turn forward through ch1 ([0], [1,2], [3,4]) and into ch2 up to the origin spread.
			turnsToOrigin := 4 // [0]->[1,2]->[3,4]->ch2[0]->ch2[1,2]
			if tc.spreadHead == 3 {
				turnsToOrigin = 5 // one more turn to ch2[3,4]
			}
			for stepIdx := range turnsToOrigin {
				act(func() { h2.a.turn(1) })()
				h2.until("turn settled", func() bool { return len(h2.a.reader.fetching) == 0 })
				if stepIdx < turnsToOrigin-1 {
					if h2.a.reader.rewind == nil {
						t.Fatalf("active look-back ended prematurely on step %d (ch=%s page=%d)", stepIdx, h2.chapterNow(), h2.a.reader.pages[h2.a.reader.index].num)
					}
					if got := progressWrites(h2); got != writesBefore {
						t.Fatalf("active look-back wrote progress on step %d before landing: before=%d after=%d", stepIdx, writesBefore, got)
					}
				}
			}
			h2.until("active look-back landed on origin spread", func() bool {
				r := h2.a.reader
				return h2.chapterNow() == "第 2 话" && r.pages[r.index].num == tc.spreadHead &&
					r.rewind == nil && r.resume.kind == resumeReturned
			})
		})
	}
}

// In continuous strip mode, scrolling so the origin page is visible at or before
// r.lastVisible (even when r.index is still on an earlier page, or r.lastVisible
// has already entered the next chapter) must land the look-back.
func TestLookBackStripMaxVisiblePageLands(t *testing.T) {
	t.Run("originAtLastVisible", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
		ch4, ch5 := apitest.ChapterID(2, 4), apitest.ChapterID(2, 5)
		act(func() {
			h.a.reader.index = 4 // Origin at ch5 last page (4).
			h.a.startRewind(step{h.a.reader.d, ch4})
		})()
		h.until("chapter 4", func() bool { return h.chapterNow() == "第 4 话" && h.a.reader.rewind != nil })

		act(func() {
			r := h.a.reader
			r.mode = "strip"
			r.path = []step{{r.d, ch4}, {r.d, ch5}}
			paths := pageList{paths: []string{"a", "b", "c", "d", "e"}}
			r.pages = append(pagesOf(0, paths), pagesOf(1, paths)...)
			// Top visible is ch5 page 2, bottom visible is ch5 page 3 (< Origin.Page 4): must stay active.
			h.a.readingSeen(true)
			r.index, r.lastVisible = 5+2, 5+3
			h.a.trackProgress(false)
		})()
		if h.a.reader.rewind == nil {
			t.Fatal("strip look-back ended before Origin.Page became visible")
		}

		act(func() {
			r := h.a.reader
			// Top visible is ch5 page 3, bottom visible is ch5 page 4 (== Origin.Page 4): must land.
			h.a.readingSeen(true)
			r.index, r.lastVisible = 5+3, 5+4
			h.a.trackProgress(false)
		})()
		if h.a.reader.rewind != nil || h.a.reader.resume.kind != resumeReturned {
			t.Fatalf("strip look-back did not land when Origin.Page was at lastVisible: rewind=%+v resume=%v",
				h.a.reader.rewind, h.a.reader.resume.kind)
		}
	})

	t.Run("lastVisibleInNextChapterStillCountsOriginChapter", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
		ch4, ch5, ch6 := apitest.ChapterID(2, 4), apitest.ChapterID(2, 5), apitest.ChapterID(2, 6)
		act(func() {
			h.a.reader.index = 4 // Origin at ch5 last page (4).
			h.a.startRewind(step{h.a.reader.d, ch4})
		})()
		h.until("chapter 4", func() bool { return h.chapterNow() == "第 4 话" && h.a.reader.rewind != nil })

		act(func() {
			r := h.a.reader
			r.mode = "strip"
			r.path = []step{{r.d, ch4}, {r.d, ch5}, {r.d, ch6}}
			paths := pageList{paths: []string{"a", "b", "c", "d", "e"}}
			r.pages = append(append(pagesOf(0, paths), pagesOf(1, paths)...), pagesOf(2, paths)...)
			// Top visible is ch5 page 3, bottom visible is ch6 page 0: ch5 page 4 is visible in between.
			h.a.readingSeen(true)
			r.index, r.lastVisible = 5+3, 10+0
			h.a.trackProgress(false)
		})()
		if h.a.reader.rewind != nil || h.a.reader.resume.kind != resumeReturned {
			t.Fatalf("strip look-back did not land when Origin.Page was visible above next chapter: rewind=%+v resume=%v",
				h.a.reader.rewind, h.a.reader.resume.kind)
		}
	})
}

// In a multi-source work, rewinding from source A's chapter 3 page 2/3 to chapter 2,
// switching to source B during the look-back, and reading forward into source B's
// chapter 3 must end the look-back at or past the origin page without jumping back to
// source A, and record source B's progress and completion through the completion screen.
func TestLookBackCrossSourceSameRowEndsAtOriginPage(t *testing.T) {
	u := routeHarness(t, bamboo("第1话", "第2话", "第3话"), paper("第 1 话", "第 2 话", "第 3 话"))
	u.readAt(0, "第3话")
	u.tt.Key(0, ui.KeyPageDown)
	u.until("source A chapter 3 page 2", func() bool { return u.reading(0, "第3话", 2) })
	u.until("pre-rewind progress flushed", u.flushed)

	// Start look-back to source A's chapter 2.
	aCh2 := step{u.a.detail.member(u.ids[0]), u.a.detail.member(u.ids[0]).chapters[1].id}
	act(func() { u.a.startRewind(aCh2) })()
	u.until("looking back at source A chapter 2", func() bool {
		return u.reading(0, "第2话", 1) && u.a.reader.rewind != nil && u.a.reader.rewind.Origin.Page == 1
	})

	// Switch to source B's chapter 2 during the look-back.
	act(func() { u.a.fixRoute(fixVersion) })()
	u.until("version chooser open", func() bool { return u.a.reader.ask != nil && u.a.reader.ask.kind == askVersion })
	act(func() { u.a.pickRoute(u.a.reader.ask, u.a.reader.ask.cands[0]) })()
	u.until("switched to source B chapter 2", func() bool {
		return u.reading(1, "第 2 话", 1) && u.a.reader.rewind != nil
	})

	// Read through source B chapter 2 into source B chapter 3 page 1/3 (before origin page 2/3).
	u.readThrough()
	u.until("entered source B chapter 3 page 1", func() bool { return u.reading(1, "第 3 话", 1) })
	if u.a.reader.rewind == nil {
		t.Fatal("cross-source look-back ended before reaching origin page in source B chapter 3")
	}

	// Turn to page 2/3 (reaches origin page): look-back must end on source B without jumping back to source A.
	u.tt.Key(0, ui.KeyPageDown)
	u.until("source B chapter 3 page 2 ends look-back", func() bool {
		return u.reading(1, "第 3 话", 2) && u.a.reader.rewind == nil && u.a.reader.resume.kind == resumeNone
	})

	// Turn to page 3/3 and then into the completion screen: source B chapter 3 must be recorded as read.
	u.tt.Key(0, ui.KeyPageDown)
	u.until("source B chapter 3 page 3", func() bool { return u.reading(1, "第 3 话", 3) })
	u.until("source B chapter 3 progress flushed", u.flushed)
	read, lastPage, _ := u.state(1, "第 3 话")
	if !read || lastPage != 2 {
		t.Fatalf("source B chapter 3 state = (read=%v, lastPage=%d), want (true, 2)", read, lastPage)
	}

	u.tt.Key(0, ui.KeyPageDown)
	u.until("completion screen opens with look-back cleared", func() bool {
		return u.a.reader.end != nil && u.a.reader.rewind == nil && u.a.reader.resume.kind == resumeNone
	})
}

// When source B's corresponding chapter has fewer pages than Origin.Page, reaching the
// final page of source B's chapter must end the look-back instead of staying stuck.
func TestLookBackCrossSourceShortVersionEndsAtEnd(t *testing.T) {
	u := routeHarness(t, bamboo("第1话", "第2话", "第3话"), paper("第 1 话", "第 2 话", "第 3 话"))
	u.readAt(0, "第3话")
	u.until("source A chapter 3 page 1", func() bool { return u.reading(0, "第3话", 1) })

	aCh2 := step{u.a.detail.member(u.ids[0]), u.a.detail.member(u.ids[0]).chapters[1].id}
	act(func() {
		u.a.startRewind(aCh2)
	})()
	u.until("looking back at source A chapter 2", func() bool {
		return u.reading(0, "第2话", 1) && u.a.reader.rewind != nil
	})
	// Simulate a longer source A chapter whose saved origin page (4, i.e. 5/6) exceeds source B's 3-page chapter.
	act(func() { u.a.reader.rewind.Origin.Page = 4 })()

	bCh2 := step{u.a.detail.member(u.ids[1]), u.a.detail.member(u.ids[1]).chapters[1].id}
	act(func() { u.a.pickChapter(bCh2) })()
	u.until("switched to source B chapter 2", func() bool { return u.reading(1, "第 2 话", 1) && u.a.reader.rewind != nil })

	u.readThrough()
	u.until("entered source B chapter 3 page 1", func() bool { return u.reading(1, "第 3 话", 1) })
	if u.a.reader.rewind == nil {
		t.Fatal("look-back ended prematurely on page 1 of short source B chapter")
	}
	u.tt.Key(0, ui.KeyPageDown)
	u.until("source B chapter 3 page 2", func() bool { return u.reading(1, "第 3 话", 2) })
	if u.a.reader.rewind == nil {
		t.Fatal("look-back ended prematurely on page 2 of short source B chapter")
	}

	// Page 3/3 is atEnd() for source B's 3-page chapter, so the look-back must end and record completion.
	u.tt.Key(0, ui.KeyPageDown)
	u.until("short source B chapter final page ends look-back", func() bool {
		return u.reading(1, "第 3 话", 3) && u.a.reader.rewind == nil && u.a.reader.resume.kind == resumeNone
	})
	u.until("short source B chapter progress flushed", u.flushed)
	read, lastPage, _ := u.state(1, "第 3 话")
	if !read || lastPage != 2 {
		t.Fatalf("short source B chapter 3 state = (read=%v, lastPage=%d), want (true, 2)", read, lastPage)
	}
}

// Ambiguous conflict rows must not trigger sameRow mid-chapter, while advancing past
// the final page into the completion screen still ends the look-back and marks the chapter read.
func TestLookBackCrossSourceAmbiguousRowAndCompletionScreen(t *testing.T) {
	u := routeHarness(t, bamboo("第1话", "第2话", "第3话"), paper("第1话", "第2话", "第3话上", "第3话下"))
	// Start on source B's "第3话下" (higher sequence index in the same conflict group as source A's "第3话"),
	// so ahead(origin, source A "第3话") is false.
	u.readAt(1, "第3话下")
	u.tt.Key(0, ui.KeyPageDown)
	u.until("source B final part page 2", func() bool { return u.reading(1, "第3话下", 2) })

	bCh2 := step{u.a.detail.member(u.ids[1]), u.a.detail.member(u.ids[1]).chapters[1].id}
	act(func() { u.a.startRewind(bCh2) })()
	u.until("looking back at source B chapter 2", func() bool {
		return u.reading(1, "第2话", 1) && u.a.reader.rewind != nil
	})

	// Jump to source A's conflicting "第3话" (same conflict group, Match == workch.Ambiguous).
	aCh3 := step{u.a.detail.member(u.ids[0]), u.a.detail.member(u.ids[0]).chapters[2].id}
	act(func() { u.a.pickChapter(aCh3) })()
	u.until("opened source A conflicting chapter 3 page 1", func() bool {
		return u.reading(0, "第3话", 1) && u.a.reader.rewind != nil
	})

	// Mid-chapter at page 2/3 (same page index as origin): ambiguous row must NOT end look-back early.
	u.tt.Key(0, ui.KeyPageDown)
	u.until("source A conflicting chapter 3 page 2", func() bool { return u.reading(0, "第3话", 2) })
	origin, ok := u.a.reader.rewindStep(u.a.reader.rewind.Origin)
	if !ok || u.a.reader.sameRow(origin, aCh3) {
		t.Fatalf("sameRow returned true for ambiguous conflict rows: ok=%v", ok)
	}
	if u.a.reader.rewind == nil {
		t.Fatal("ambiguous conflict row should not trigger sameRow landing mid-chapter")
	}

	// Advancing to the final page and opening the completion screen must end look-back and mark read.
	u.tt.Key(0, ui.KeyPageDown)
	u.until("source A conflicting chapter 3 page 3", func() bool { return u.reading(0, "第3话", 3) })
	act(func() { u.a.finish(aCh3) })()
	u.until("completion screen clears ambiguous look-back", func() bool {
		return u.a.reader.end != nil && u.a.reader.rewind == nil && u.a.reader.resume.kind == resumeNone
	})
	u.until("ambiguous chapter 3 progress flushed", u.flushed)
	read, lastPage, _ := u.state(0, "第3话")
	if !read || lastPage != 2 {
		t.Fatalf("source A conflicting chapter 3 state = (read=%v, lastPage=%d), want (true, 2)", read, lastPage)
	}
}

// Reopening on the final page of the final chapter with resumeBack and turning past the
// last page into the completion screen must clear the look-back and mark the chapter read.
func TestLookBackCompletionScreenClearsResumeBack(t *testing.T) {
	u := routeHarness(t, bamboo("第1话", "第2话", "第3话"), paper("第 1 话", "第 2 话", "第 3 话"))
	u.readAt(0, "第3话")
	u.tt.Key(0, ui.KeyPageDown)
	u.tt.Key(0, ui.KeyPageDown)
	u.until("source A chapter 3 page 3", func() bool { return u.reading(0, "第3话", 3) })

	aCh1 := step{u.a.detail.member(u.ids[0]), u.a.detail.member(u.ids[0]).chapters[0].id}
	aCh3 := step{u.a.detail.member(u.ids[0]), u.a.detail.member(u.ids[0]).chapters[2].id}
	act(func() {
		r := u.a.reader
		r.rewind = &rewind.Entry{
			Origin: rewind.Spot{Manga: aCh3.d.m.id, Chapter: aCh3.id, Page: 2, Name: "第3话"},
			At:     rewind.Spot{Manga: aCh1.d.m.id, Chapter: aCh1.id, Page: 0, Name: "第1话"},
		}
		u.a.note(resumeBack)
		// Reset read state so we can verify completion screen writes it after clearing look-back.
		i := aCh3.d.indexOf(aCh3.id)
		aCh3.d.chapters[i].read = false
		aCh3.d.chapters[i].lastPage = 1
	})()

	// Turn past the final page into the completion screen via normal input.
	u.tt.Key(0, ui.KeyPageDown)
	u.until("completion screen clears resumeBack", func() bool {
		return u.a.reader.end != nil && u.a.reader.rewind == nil && u.a.reader.resume.kind == resumeNone
	})
	u.until("final chapter progress flushed", u.flushed)
	read, lastPage, _ := u.state(0, "第3话")
	if !read || lastPage != 2 {
		t.Fatalf("final chapter state = (read=%v, lastPage=%d), want (true, 2)", read, lastPage)
	}
}

// Retrying a failed look-back load from the failure capsule (retryCross) must
// restore the look-back intent for both startRewind and pickListed.
func TestLookBackRetryCrossPreservesStartIntent(t *testing.T) {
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

			h.until("failed look-back capsule shown", func() bool {
				return len(h.a.reader.fetching) == 0 && h.a.reader.cross.kind == crossFailed
			})
			if h.a.reader.rewind != nil || h.a.reader.rewindPending != nil {
				t.Fatalf("%s failure left rewind=%+v pending=%+v", via, h.a.reader.rewind, h.a.reader.rewindPending)
			}

			writes := progressWrites(h)
			h.fake.SetFailOperation("ChapterPages", false)
			act(h.a.retryCross)()

			h.until("retryCross entered chapter 4", func() bool {
				return len(h.a.reader.fetching) == 0 && h.chapterNow() == "第 4 话"
			})
			h.settle()

			r := h.a.reader
			if r.rewind == nil {
				t.Fatalf("%s retryCross lost r.rewind", via)
			}
			if o := r.rewind.Origin; o.Chapter != ch5 || o.Page != 3 {
				t.Fatalf("%s retryCross origin = %+v, want chapter %d page 3", via, o, ch5)
			}
			if r.resume.kind != resumeStarted {
				t.Fatalf("%s retryCross resume.kind = %v, want resumeStarted", via, r.resume.kind)
			}
			if got, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); !ok || got != *r.rewind {
				t.Fatalf("%s retryCross saved look-back = %+v %v, want %+v", via, got, ok, *r.rewind)
			}
			// Turning pages inside the look-back must remain protected and not write progress.
			h.tt.Key(0, ui.KeyPageDown)
			h.until("chapter 4 page 2", func() bool { return h.tt.HasText("2 / 5") })
			h.settle()
			if got := progressWrites(h); got != writes {
				t.Fatalf("%s retryCross look-back wrote progress %d times", via, got-writes)
			}
		})
	}
}

// Retrying a failed returnFromRewind load via retryCross must land on the saved
// original page and end the look-back instead of landing on page 1.
func TestLookBackRetryCrossPreservesReturnIntent(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
	ch4, ch5 := apitest.ChapterID(2, 4), apitest.ChapterID(2, 5)
	// Mark chapter 5 read so joinReplace cannot accidentally rely on c.inProgress()
	// to land on page 4 without r.returning.
	act(func() {
		r := h.a.reader
		i := r.d.indexOf(ch5)
		r.d.chapters[i].read = true
		r.d.chapters[i].lastPage = 0
		h.a.startRewind(step{r.d, ch4})
	})()
	h.until("looking back at chapter 4", func() bool { return h.chapterNow() == "第 4 话" && h.a.reader.rewind != nil })
	h.settle()

	h.fake.SetFailOperation("ChapterPages", true)
	act(h.a.returnFromRewind)()
	h.until("failed return capsule shown", func() bool {
		return len(h.a.reader.fetching) == 0 && h.a.reader.cross.kind == crossFailed
	})
	if h.a.reader.returning != nil || h.a.reader.rewind == nil {
		t.Fatalf("after failed return: returning=%+v rewind=%+v", h.a.reader.returning, h.a.reader.rewind)
	}

	h.fake.SetFailOperation("ChapterPages", false)
	act(h.a.retryCross)()
	h.until("retryCross returned to chapter 5", func() bool {
		return len(h.a.reader.fetching) == 0 && h.chapterNow() == "第 5 话"
	})
	h.settle()

	r := h.a.reader
	if got := r.pages[r.index].num; got != 3 {
		t.Fatalf("retryCross return landed on page index %d, want 3 (4 / 5)", got)
	}
	if r.rewind != nil {
		t.Fatalf("retryCross return left r.rewind active: %+v", r.rewind)
	}
	if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); ok {
		t.Fatal("retryCross return left look-back persisted in rewindStore")
	}
	if r.resume.kind != resumeReturned {
		t.Fatalf("retryCross return resume.kind = %v, want resumeReturned", r.resume.kind)
	}
}

// Retrying a failed continueRewind load via retryCross must land on the saved
// look-back page while keeping the look-back active.
func TestLookBackRetryCrossPreservesContinueIntent(t *testing.T) {
	h := rewindHarness(t, 90*24*time.Hour)
	ch3, ch5 := apitest.ChapterID(2, 3), apitest.ChapterID(2, 5)
	entry := rewind.Entry{
		Origin: rewind.Spot{Manga: 2, Chapter: ch5, Page: 3, Name: "第 5 话"},
		At:     rewind.Spot{Manga: 2, Chapter: ch3, Page: 2, Name: "第 3 话"},
	}
	act(func() {
		h.a.reader.rewind = &entry
		h.a.saveRewind()
		h.a.note(resumeBack)
	})()
	h.settle()

	h.fake.SetFailOperation("ChapterPages", true)
	act(h.a.continueRewind)()
	h.until("failed continue capsule shown", func() bool {
		return len(h.a.reader.fetching) == 0 && h.a.reader.cross.kind == crossFailed
	})
	if h.a.reader.continuing != nil {
		t.Fatalf("failed continueRewind left r.continuing set: %+v", h.a.reader.continuing)
	}

	h.fake.SetFailOperation("ChapterPages", false)
	act(h.a.retryCross)()
	h.until("retryCross entered chapter 3", func() bool {
		return len(h.a.reader.fetching) == 0 && h.chapterNow() == "第 3 话"
	})
	h.settle()

	r := h.a.reader
	if got := r.pages[r.index].num; got != 2 {
		t.Fatalf("retryCross continue landed on page index %d, want 2 (3 / 5)", got)
	}
	if r.rewind == nil {
		t.Fatal("retryCross continue cleared r.rewind")
	}
}

// Boundary cases for retryCross intent snapshots: consecutive failures keep the
// intent, jumping to another chapter clears the stale capsule without polluting
// the new jump, and ending the look-back before retrying a failed return does
// not resurrect r.returning.
func TestLookBackRetryCrossEdgeCases(t *testing.T) {
	t.Run("consecutiveFailures", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
		ch4, ch5 := apitest.ChapterID(2, 4), apitest.ChapterID(2, 5)

		h.fake.SetFailOperation("ChapterPages", true)
		act(func() { h.a.startRewind(step{h.a.reader.d, ch4}) })()
		h.until("first failure", func() bool {
			return len(h.a.reader.fetching) == 0 && h.a.reader.cross.kind == crossFailed
		})

		// Retry once while ChapterPages is still failing.
		seq := h.a.reader.cross.seq
		act(h.a.retryCross)()
		h.until("second failure", func() bool {
			return len(h.a.reader.fetching) == 0 && h.a.reader.cross.kind == crossFailed && h.a.reader.cross.seq > seq
		})
		if h.a.reader.rewindPending != nil || h.a.reader.rewind != nil {
			t.Fatalf("second failure left rewind=%+v pending=%+v", h.a.reader.rewind, h.a.reader.rewindPending)
		}

		// Third attempt succeeds and must still establish the look-back.
		h.fake.SetFailOperation("ChapterPages", false)
		act(h.a.retryCross)()
		h.until("third attempt entered chapter 4", func() bool {
			return len(h.a.reader.fetching) == 0 && h.chapterNow() == "第 4 话"
		})
		if r := h.a.reader; r.rewind == nil || r.rewind.Origin.Chapter != ch5 || r.rewind.Origin.Page != 3 {
			t.Fatalf("after consecutive failures r.rewind = %+v, want origin chapter %d page 3", r.rewind, ch5)
		}
	})

	t.Run("switchChapterAfterFailure", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
		ch3, ch4 := apitest.ChapterID(2, 3), apitest.ChapterID(2, 4)

		h.fake.SetFailOperation("ChapterPages", true)
		act(func() { h.a.startRewind(step{h.a.reader.d, ch4}) })()
		h.until("failed look-back capsule", func() bool {
			return len(h.a.reader.fetching) == 0 && h.a.reader.cross.kind == crossFailed
		})

		// Jump to a different chapter instead of retrying; old intent must not pollute it.
		h.fake.SetFailOperation("ChapterPages", false)
		act(func() { h.a.goChapter(step{h.a.reader.d, ch3}) })()
		h.until("jumped to chapter 3", func() bool {
			return len(h.a.reader.fetching) == 0 && h.chapterNow() == "第 3 话"
		})
		h.settle()
		if r := h.a.reader; r.rewind != nil || r.rewindPending != nil {
			t.Fatalf("jumping elsewhere after failed look-back left rewind=%+v pending=%+v", r.rewind, r.rewindPending)
		}
		if h.a.reader.cross.kind == crossFailed {
			t.Fatal("stale crossFailed capsule survived jumping to another chapter")
		}
	})

	t.Run("returnRetryAfterRewindEnded", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
		ch4 := apitest.ChapterID(2, 4)
		act(func() { h.a.startRewind(step{h.a.reader.d, ch4}) })()
		h.until("looking back at chapter 4", func() bool { return h.chapterNow() == "第 4 话" && h.a.reader.rewind != nil })
		h.settle()

		h.fake.SetFailOperation("ChapterPages", true)
		act(h.a.returnFromRewind)()
		h.until("failed return capsule", func() bool {
			return len(h.a.reader.fetching) == 0 && h.a.reader.cross.kind == crossFailed
		})

		// End the look-back while the failure capsule is still visible, then retry.
		act(func() {
			h.a.endRewind()
			h.a.reader.resume = resumeNote{}
		})()
		h.fake.SetFailOperation("ChapterPages", false)
		act(h.a.retryCross)()
		h.until("entered chapter 5", func() bool {
			return len(h.a.reader.fetching) == 0 && h.chapterNow() == "第 5 话"
		})
		h.settle()
		if r := h.a.reader; r.rewind != nil || r.returning != nil || r.resume.kind == resumeReturned {
			t.Fatalf("ended look-back was resurrected: rewind=%+v returning=%+v resume=%v", r.rewind, r.returning, r.resume.kind)
		}
	})
}

// Manually turning into the preloaded original chapter while returnFromRewind is
// in flight must not end the look-back early or consume r.returning before
// joinReplace lands; releasing the fetch must land on the saved original page,
// and a fetch failure must keep r.rewind active while clearing r.returning.
func TestLookBackReturnManualEntryDuringInFlightReturn(t *testing.T) {
	setupPreloadedReturn := func(t *testing.T) (*harness, func()) {
		t.Helper()
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
		ch4, ch5 := apitest.ChapterID(2, 4), apitest.ChapterID(2, 5)
		// Mark chapter 5 read with lastPage=0 so joinReplace cannot accidentally land on page 4 via c.inProgress().
		act(func() {
			r := h.a.reader
			i := r.d.indexOf(ch5)
			r.d.chapters[i].read = true
			r.d.chapters[i].lastPage = 0
			h.a.startRewind(step{r.d, ch4})
		})()
		h.until("looking back at chapter 4", func() bool { return h.chapterNow() == "第 4 话" && h.a.reader.rewind != nil })
		h.pageDown(4)
		h.waitRewindPrefetch()
		h.settle()

		release := h.fake.Hold("ChapterPages")
		t.Cleanup(release)
		act(h.a.returnFromRewind)()
		h.until("return fetch held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return waiting == 1 && h.a.reader.returning != nil
		})
		return h, release
	}

	t.Run("manualTurnBeforeResponseLandsOnOrigin", func(t *testing.T) {
		h, release := setupPreloadedReturn(t)
		writes := progressWrites(h)

		// Manually turn forward into the preloaded original chapter (page 1) before ChapterPages arrives.
		h.pageDown(1)
		h.until("manually entered chapter 5 page 1", func() bool {
			return h.chapterNow() == "第 5 话" && h.tt.HasText("1 / 5")
		})
		h.settle()

		r := h.a.reader
		if r.rewind == nil {
			t.Fatal("manual entry into preloaded original chapter cleared r.rewind while returnFromRewind was in flight")
		}
		if r.returning == nil {
			t.Fatal("manual entry into preloaded original chapter cleared r.returning while returnFromRewind was in flight")
		}
		if r.resume.kind == resumeReturned {
			t.Fatalf("manual entry into preloaded original chapter showed resumeReturned prematurely: %+v", r.resume)
		}
		if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); !ok {
			t.Fatal("manual entry into preloaded original chapter dropped persisted look-back prematurely")
		}
		if got := progressWrites(h); got != writes {
			t.Fatalf("manual entry while returnFromRewind was in flight wrote progress %d times", got-writes)
		}

		// Releasing ChapterPages must land on the saved original page (4 / 5) and finish the look-back cleanly.
		release()
		h.until("return fetch landed", func() bool { return len(h.a.reader.fetching) == 0 })
		h.settle()

		r = h.a.reader
		if h.chapterNow() != "第 5 话" || r.pages[r.index].num != 3 {
			t.Fatalf("after releasing return fetch: chapter=%q page=%d, want 第 5 话 page 3 (4 / 5)", h.chapterNow(), r.pages[r.index].num)
		}
		if r.rewind != nil || r.returning != nil || r.returnLanded {
			t.Fatalf("after return fetch landed: rewind=%+v returning=%+v returnLanded=%v, want cleared", r.rewind, r.returning, r.returnLanded)
		}
		if r.resume.kind != resumeReturned {
			t.Fatalf("after return fetch landed: resume.kind=%v, want resumeReturned", r.resume.kind)
		}
		if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); ok {
			t.Fatal("after return fetch landed: look-back still persisted in rewindStore")
		}
	})

	t.Run("manualTurnThenFetchFailureKeepsRewind", func(t *testing.T) {
		h, release := setupPreloadedReturn(t)

		h.pageDown(1)
		h.until("manually entered chapter 5 page 1", func() bool {
			return h.chapterNow() == "第 5 话" && h.tt.HasText("1 / 5")
		})
		h.settle()

		h.fake.SetFailOperation("ChapterPages", true)
		release()
		h.until("failed return settled", func() bool {
			return len(h.a.reader.fetching) == 0 && h.a.reader.cross.kind == crossFailed
		})
		h.settle()

		r := h.a.reader
		if r.returning != nil || r.returnLanded {
			t.Fatalf("failed return left returning=%+v returnLanded=%v", r.returning, r.returnLanded)
		}
		if r.rewind == nil {
			t.Fatal("failed return after manual entry should keep r.rewind active")
		}
		if r.resume.kind == resumeReturned {
			t.Fatalf("failed return after manual entry should not show resumeReturned: %+v", r.resume)
		}

		// User can still complete the return from page 1 of chapter 5.
		h.fake.SetFailOperation("ChapterPages", false)
		act(h.a.returnFromRewind)()
		h.until("same-chapter return landed on origin page", func() bool {
			return h.chapterNow() == "第 5 话" && h.a.reader.pages[h.a.reader.index].num == 3 &&
				h.a.reader.rewind == nil && !h.a.reader.returnLanded && h.a.reader.resume.kind == resumeReturned
		})
	})

	t.Run("manualTurnThenFetchFailureRetryCrossLandsOnOrigin", func(t *testing.T) {
		h, release := setupPreloadedReturn(t)

		h.pageDown(1)
		h.until("manually entered chapter 5 page 1", func() bool {
			return h.chapterNow() == "第 5 话" && h.tt.HasText("1 / 5")
		})
		h.settle()

		h.fake.SetFailOperation("ChapterPages", true)
		release()
		h.until("failed return settled", func() bool {
			return len(h.a.reader.fetching) == 0 && h.a.reader.cross.kind == crossFailed
		})
		h.settle()

		// Retrying via retryCross restores r.returning with returnLanded=false and lands on the saved origin page.
		h.fake.SetFailOperation("ChapterPages", false)
		act(h.a.retryCross)()
		h.until("retry return landed on origin page", func() bool {
			return len(h.a.reader.fetching) == 0 && h.chapterNow() == "第 5 话" &&
				h.a.reader.pages[h.a.reader.index].num == 3 &&
				h.a.reader.rewind == nil && h.a.reader.returning == nil && !h.a.reader.returnLanded &&
				h.a.reader.resume.kind == resumeReturned
		})
		if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); ok {
			t.Fatal("after retryCross return landed: look-back still persisted in rewindStore")
		}
	})

	t.Run("manualTurnThenSecondReturnCancelsInFlightFetch", func(t *testing.T) {
		for _, lateErr := range []bool{false, true} {
			name := "lateSuccess"
			if lateErr {
				name = "lateFailure"
			}
			t.Run(name, func(t *testing.T) {
				h, release := setupPreloadedReturn(t)
				ch5 := apitest.ChapterID(2, 5)

				// Manually turn forward into the preloaded original chapter (page 1) while the first return is still loading.
				h.pageDown(1)
				h.until("manually entered chapter 5 page 1", func() bool {
					return h.chapterNow() == "第 5 话" && h.tt.HasText("1 / 5")
				})
				h.settle()

				r := h.a.reader
				if r.rewind == nil || r.returning == nil {
					t.Fatalf("expected active look-back before second return: rewind=%+v returning=%+v", r.rewind, r.returning)
				}
				seqBefore := r.replaceSeq

				// Click the still-visible "return to original place" button a second time:
				// must restore the saved page locally and invalidate the in-flight joinReplace generation.
				act(h.a.returnFromRewind)()
				h.until("second return restored origin page locally", func() bool {
					return h.chapterNow() == "第 5 话" && h.a.reader.pages[h.a.reader.index].num == 3 &&
						h.a.reader.rewind == nil && h.a.reader.returning == nil && !h.a.reader.returnLanded &&
						h.a.reader.resume.kind == resumeReturned
				})
				h.settle()

				r = h.a.reader
				if r.replaceSeq == seqBefore {
					t.Fatalf("second same-chapter returnFromRewind did not bump replaceSeq (still %d)", r.replaceSeq)
				}
				if _, ok := r.replaceReq[step{r.d, ch5}]; ok {
					t.Fatal("second same-chapter returnFromRewind left stale replaceReq entry for original chapter")
				}
				ch5ReloadBefore := r.pages[r.index].reload

				// Release the delayed ChapterPages response from the first return request.
				if lateErr {
					h.fake.SetFailOperation("ChapterPages", true)
				}
				release()
				h.until("stale in-flight return fetch drained", func() bool { return len(h.a.reader.fetching) == 0 })
				h.settle()

				r = h.a.reader
				if h.chapterNow() != "第 5 话" || r.pages[r.index].num != 3 {
					t.Fatalf("delayed return response moved reader: chapter=%q page=%d, want 第 5 话 page 3 (4 / 5)", h.chapterNow(), r.pages[r.index].num)
				}
				if r.pages[r.index].reload != ch5ReloadBefore {
					t.Fatalf("delayed return response replaced chapter 5 pages: reload=%d, want %d", r.pages[r.index].reload, ch5ReloadBefore)
				}
				if r.rewind != nil || r.returning != nil || r.returnLanded {
					t.Fatalf("delayed return response altered rewind state: rewind=%+v returning=%+v returnLanded=%v", r.rewind, r.returning, r.returnLanded)
				}
				if r.resume.kind != resumeReturned {
					t.Fatalf("delayed return response altered resume.kind=%v, want resumeReturned", r.resume.kind)
				}
				if r.cross.kind == crossFailed || r.cross.kind == crossJump {
					t.Fatalf("delayed return response showed stale cross state: %+v", r.cross)
				}
			})
		}
	})

	t.Run("shortenedOriginChapterStillLandsRewind", func(t *testing.T) {
		h := rewindHarness(t, 90*24*time.Hour)
		h.until("offer", func() bool { return h.a.reader.resume.kind == resumeAsk })
		ch4 := apitest.ChapterID(2, 4)
		act(func() { h.a.startRewind(step{h.a.reader.d, ch4}) })()
		h.until("looking back at chapter 4", func() bool { return h.chapterNow() == "第 4 话" && h.a.reader.rewind != nil })
		h.settle()

		// Shorten chapters so origin page index 3 is now out of range on chapter 5.
		h.fake.Pages = 2
		act(h.a.returnFromRewind)()
		h.until("returned to shortened chapter 5", func() bool {
			return len(h.a.reader.fetching) == 0 && h.chapterNow() == "第 5 话"
		})
		h.settle()

		r := h.a.reader
		if r.rewind != nil || r.returning != nil || r.returnLanded {
			t.Fatalf("shortened origin return left rewind=%+v returning=%+v returnLanded=%v", r.rewind, r.returning, r.returnLanded)
		}
		if r.resume.kind != resumeReturned {
			t.Fatalf("shortened origin return resume.kind=%v, want resumeReturned", r.resume.kind)
		}
		if got := r.pages[r.index].num; got < 0 || got >= 2 {
			t.Fatalf("shortened origin return landed on invalid page index %d (len=%d)", got, len(r.pages))
		}
	})

	t.Run("discardJumpAndOtherChapterResetReturnLanded", func(t *testing.T) {
		ch3, ch5 := apitest.ChapterID(2, 3), apitest.ChapterID(2, 5)
		origin := rewind.Spot{Manga: 2, Chapter: ch5, Page: 3}

		r := &reader{returning: &origin, returnLanded: true}
		r.discardJump(step{id: ch5})
		if r.returning != nil || r.returnLanded {
			t.Fatalf("discardJump left returning=%+v returnLanded=%v", r.returning, r.returnLanded)
		}

		originCopy := origin
		r = &reader{returning: &originCopy, returnLanded: true}
		if got := r.returnPage(step{id: ch3}); got != -1 {
			t.Fatalf("returnPage(other) = %d, want -1", got)
		}
		if r.returning != nil || r.returnLanded {
			t.Fatalf("returnPage(other) left returning=%+v returnLanded=%v", r.returning, r.returnLanded)
		}
	})
}
