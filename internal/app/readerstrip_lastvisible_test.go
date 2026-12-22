package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/rewind"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func stripJumpHarness(t *testing.T, chapters, pages, w, height int) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 6, chapters
	h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = pages, w, height
	h.a.cfg.Reading = "strip"
	h.a.cfg.ReaderAutoNext = "off"
	h.connect()
	h.openReader("虚构作品 2", "第 3 话")
	h.until("reader opened at chapter 3", func() bool {
		return h.a.screen == screenReader && h.reading("第 3 话", 1)
	})
	return h
}

// Jumping from the bottom of one chapter to the first page of an unread chapter in strip mode must not mark the new chapter ended or read, even after jumping back.
func TestStripJumpResetsLastVisibleOnChapterSwitchAndBack(t *testing.T) {
	h := stripJumpHarness(t, 6, 5, 400, 1000)
	r := h.a.reader
	h.stripToEnd()

	ch3 := step{r.d, apitest.ChapterID(2, 3)}
	ch4 := step{r.d, apitest.ChapterID(2, 4)}
	if r.ended[ch4] || h.fake.ChapterState(ch4.id).Read {
		t.Fatalf("chapter 4 should start unread: ended=%v read=%v", r.ended[ch4], h.fake.ChapterState(ch4.id).Read)
	}

	h.post(act(func() { h.a.goChapter(ch4) }))
	h.until("landed on chapter 4 page 1", func() bool {
		return h.reading("第 4 话", 1) && len(r.fetching) == 0
	})
	h.post(act(func() { h.a.progress().Flush() }))
	h.until("progress flushed after forward jump", func() bool { return !h.a.progress().Pending() })

	if r.ended[ch4] {
		t.Fatalf("stale r.lastVisible falsely marked chapter 4 ended on page 1")
	}
	if st := h.fake.ChapterState(ch4.id); st.Read {
		t.Fatalf("stale r.lastVisible wrote Read=true for unread chapter 4: %+v", st)
	}

	h.post(act(func() { h.a.goChapter(ch3) }))
	h.until("returned to chapter 3", func() bool {
		return r.here() == ch3 && len(r.fetching) == 0
	})
	h.post(act(func() { h.a.progress().Flush() }))
	h.until("progress flushed after returning to chapter 3", func() bool { return !h.a.progress().Pending() })

	if r.ended[ch4] {
		t.Fatalf("chapter 4 remained falsely marked ended after jumping back to chapter 3")
	}
	if st := h.fake.ChapterState(ch4.id); st.Read {
		t.Fatalf("chapter 4 remained falsely marked read on server after jumping back to chapter 3: %+v", st)
	}
}

// Cross-source continuation into an unread chapter in strip mode must not falsely mark the destination chapter read on its first page.
func TestStripJumpResetsLastVisibleOnCrossSourceContinue(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	u.a.cfg.Reading = "strip"
	u.a.cfg.ReaderAutoNext = "off"
	u.readAt(0, "第10话")
	r := u.a.reader
	u.until("scrolled to bottom of source A chapter 10", func() bool {
		r.list.ScrollToEnd()
		u.tt.Frame()
		s := r.list.state()
		return s.MaxY() > 0 && r.seesEnd() && r.lastVisible == len(r.pages)-1
	})

	u.post(act(func() { u.a.stepNext() }))
	u.until("switched to source B chapter 11 page 1", func() bool {
		return u.reading(1, "第 11 话", 1)
	})
	u.post(act(func() { u.a.progress().Flush() }))
	u.until("progress flushed after cross-source switch", func() bool { return u.flushed() })

	if r.ended[r.here()] {
		t.Fatalf("stale r.lastVisible falsely marked cross-source chapter 11 ended on page 1")
	}
	if read, last, _ := u.state(1, "第 11 话"); read {
		t.Fatalf("cross-source continuation wrote Read=true for unread chapter 11 (lastPage=%d)", last)
	}
}

// Jumping back from the bottom via showSpread or goSpot must immediately reset r.lastVisible before trackProgress runs,
// and atEnd must guard against stale r.lastVisible below r.index while preserving single-page and last-page end detection.
func TestStripJumpResetsLastVisibleOnShowSpreadAndGoSpot(t *testing.T) {
	h := progressHarness(t, 2)
	h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 5, 400, 1000
	h.a.cfg.Reading = "strip"
	h.a.cfg.ReaderAutoNext = "off"
	h.read("第 3 话")
	r := h.a.reader
	h.stripToEnd()

	var afterShowSpreadLastVis int
	var afterShowSpreadAtEnd bool
	h.post(act(func() {
		h.a.showSpread(0, nil, 0)
		afterShowSpreadLastVis = r.lastVisible
		afterShowSpreadAtEnd = r.atEnd()
	}))
	h.until("showSpread moved to page 1", func() bool { return r.index == 0 })
	if afterShowSpreadLastVis != 0 || afterShowSpreadAtEnd {
		t.Fatalf("showSpread left stale lastVisible=%d or atEnd=%v on page 1", afterShowSpreadLastVis, afterShowSpreadAtEnd)
	}

	h.stripToEnd()

	var afterGoSpotLastVis int
	var afterGoSpotAtEnd bool
	var land *rewind.Spot
	h.post(act(func() {
		h.a.goSpot(rewind.Spot{Manga: r.d.m.id, Chapter: r.here().id, Page: 0}, &land)
		afterGoSpotLastVis = r.lastVisible
		afterGoSpotAtEnd = r.atEnd()
	}))
	h.until("goSpot moved to page 1", func() bool { return r.index == 0 })
	if afterGoSpotLastVis != 0 || afterGoSpotAtEnd {
		t.Fatalf("goSpot left stale lastVisible=%d or atEnd=%v on page 1", afterGoSpotLastVis, afterGoSpotAtEnd)
	}

	// Verify atEnd lower-bound guard and edge cases (stale lower lastVisible, landing on last page, single-page chapter).
	var lowerGuardAtEnd, lastPageAtEnd, singlePageAtEnd, edgeChecked bool
	h.post(act(func() {
		r.index, r.lastVisible = 2, 0
		lowerGuardAtEnd = r.atEnd()

		r.index, r.lastVisible = len(r.pages)-1, len(r.pages)-1
		lastPageAtEnd = r.atEnd()

		single := &reader{
			cfg:         r.cfg,
			mode:        "strip",
			pages:       []page{{step: 0, num: 0, total: 1}},
			index:       0,
			lastVisible: 0,
		}
		singlePageAtEnd = single.atEnd()
		edgeChecked = true
	}))
	h.until("atEnd edge cases checked", func() bool { return edgeChecked })
	if lowerGuardAtEnd {
		t.Fatal("atEnd should be false when r.lastVisible < r.index on a non-final page")
	}
	if !lastPageAtEnd {
		t.Fatal("atEnd should be true when landing directly on the last page")
	}
	if !singlePageAtEnd {
		t.Fatal("atEnd should be true for a single-page chapter")
	}
}

// Resetting r.lastVisible on chapter entry must not prevent next-frame stripView sync from marking a genuinely short chapter read.
func TestStripJumpToShortChapterStillMarksReadOnSync(t *testing.T) {
	h := stripJumpHarness(t, 6, 5, 400, 1000)
	r := h.a.reader
	h.stripToEnd()

	h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 2, 400, 100
	ch4 := step{r.d, apitest.ChapterID(2, 4)}
	h.post(act(func() { h.a.goChapter(ch4) }))
	h.until("short chapter 4 fully visible after next-frame sync", func() bool {
		return r.here() == ch4 && len(r.pages) == 2 && r.lastVisible == 1 && r.ended[ch4]
	})

	h.tt.Key(0, ui.KeyEscape)
	h.until("reader closed", func() bool { return h.a.screen != screenReader })
	h.until("short chapter 4 marked read", func() bool { return h.fake.ChapterState(ch4.id).Read })
}
