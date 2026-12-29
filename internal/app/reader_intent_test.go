package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestReaderReusesSupersededJumpForTurn(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 8
	h.a.cfg.Reading, h.a.cfg.ReaderPreload = "ltr", preloadMin
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("first chapter", func() bool { return h.a.reader != nil && h.at("第 1 话", "1 / 8") })
	r := h.a.reader
	third := r.chapterStep(2)
	release := h.fake.Hold("ChapterPages")
	defer release()
	h.a.pickListed(third)
	h.until("third chapter held", func() bool { n, _ := h.fake.Held("ChapterPages"); return n == 1 && r.fetching[third] == joinReplace })
	h.fake.Hold("ChapterPages")()
	h.a.pickListed(r.chapterStep(1))
	h.until("second chapter", func() bool { return h.at("第 2 话", "1 / 8") })
	before := h.fake.Requests("ChapterPages")
	for range 7 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("end of second chapter", func() bool { return h.at("第 2 话", "8 / 8") && r.seesEnd() })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("turn waiting", func() bool { return r.pushed && r.cross.kind == crossLoading })
	release()
	h.until("chapter request finished", func() bool { return len(r.fetching) == 0 })
	if r.here() != third || r.pages[r.index].num != 0 || r.pushed || r.cross.kind == crossLoading || len(r.path) != 2 {
		t.Fatalf("turn lost or replaced the path: path=%v index=%d pushed=%v cross=%v", r.path, r.index, r.pushed, r.cross.kind)
	}
	if got := h.fake.Requests("ChapterPages"); got != before+1 {
		t.Fatalf("expected one more chapter request, count went from %d to %d", before, got)
	}
}

func TestReaderReusesSupersededJumpForBackwardRetry(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 8
	h.a.cfg.Reading, h.a.cfg.ReaderPreload = "ltr", preloadMin
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	h.until("second chapter", func() bool { return h.a.reader != nil && h.at("第 2 话", "1 / 8") })
	r := h.a.reader
	first := r.chapterStep(0)
	release := h.fake.Hold("ChapterPages")
	defer release()
	h.a.reroute(first, rerouted{})
	h.until("previous chapter held", func() bool {
		n, _ := h.fake.Held("ChapterPages")
		return n == 1 && r.fetching[first] == joinReplace
	})
	h.a.pickListed(r.here())
	h.tt.Key(0, ui.KeyPageUp)
	h.fake.SetFailOperation("ChapterPages", true)
	release()
	h.until("previous chapter failed", func() bool { return r.cross.kind == crossFailed && r.cross.retry != nil })
	h.fake.SetFailOperation("ChapterPages", false)
	h.a.retryCross()
	h.until("retry reached previous chapter", func() bool { return r.here() == first })
	if r.pages[r.index].num != 7 || len(r.path) != 2 {
		t.Fatalf("retry inherited the discarded route: path=%v index=%d", r.path, r.index)
	}
}
