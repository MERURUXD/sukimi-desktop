package app

import (
	"slices"
	"strings"
	"testing"
	"time"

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
	act(func() { h.a.pickChapter(step{h.a.reader.d, apitest.ChapterID(2, 1)}) })()
	h.until("looking back at chapter 1", func() bool { return h.chapterNow() == "第 1 话" && h.a.reader.rewind != nil })
	if o := h.a.reader.rewind.Origin; o.Chapter != apitest.ChapterID(2, 5) || o.Page != 3 {
		t.Errorf("Original place %+v", o)
	}
}
