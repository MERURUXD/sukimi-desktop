package app

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// layoutSettings opens works 2 and 3 once so each takes over its remembered layout, then opens Settings > Reading.
func layoutSettings(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.mode", "webtoon")
	h.fake.SetMangaMeta(3, "sukimi.reader.fit", "width")
	h.fake.SetMangaMeta(3, "别的客户端.键", "留着")
	h.fake.SetMangaMeta(4, "别的客户端.键", "留着")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	for n, row := range map[string]string{
		"2": zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()),
		"3": zh.DetailChapterRowProgress("第 1 话", zh.DetailPageProgressUnknownTotal(3)),
	} {
		h.openReader("虚构作品 "+n, row)
		h.until("reader "+n, func() bool { return h.a.screen == screenReader })
		act(h.a.leaveReader)()
		h.settle()
		act(h.a.closeDetail)()
		h.settle()
	}
	h.openSettings(zh.SettingsTabRead())
	return h
}

// clickRowButton clicks the Remember Per Work row in Settings, scrolling to it first if necessary.
func clickRowButton(h *harness, label string) {
	h.t.Helper()
	for range 10 {
		if r, ok := h.tt.Find(label); ok && r.Y > 0 && r.Y+r.H < 680 {
			h.tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
			h.tt.Frame()
			return
		}
		h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 200, false, 0)
		h.tt.Frame()
	}
	h.t.Fatalf("Missing %s; UI text: %q", label, h.tt.Texts())
}

func TestLayoutIndexCountsAndClears(t *testing.T) {
	heavyTest(t)
	h := layoutSettings(t)
	h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
	h.fake.SetMangaMeta(5, "sukimi.reader.dir", "ltr") // Another work gains saved settings elsewhere after the count.
	clickRowButton(h, zh.ReaderClear())
	h.until("initial confirmation", func() bool { return h.tt.HasText(zh.ReaderClearAll()) })
	if h.fake.MetaClears() != 0 {
		t.Fatal("Settings were deleted without confirmation")
	}
	h.settle() // Outlast the repeated-click guard.
	clickRowButton(h, zh.ReaderClearAll())
	h.until("cleanup completed", func() bool { return h.tt.HasText(zh.ReaderMetaCleared()) })
	for _, id := range []int{2, 3, 5} {
		for k := range h.fake.MangaMeta(id) {
			if strings.HasPrefix(k, readerMetaPrefix) {
				t.Errorf("Title %d still has %s", id, k)
			}
		}
	}
	if h.fake.MangaMeta(3)["别的客户端.键"] != "留着" || h.fake.MangaMeta(4)["别的客户端.键"] != "留着" {
		t.Error("Other metadata should not be deleted")
	}
}

func TestLayoutIndexCancelAndFailure(t *testing.T) {
	h := layoutSettings(t)
	h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
	clickRowButton(h, zh.ReaderClear())
	clickRowButton(h, zh.ReaderCancel())
	if !h.tt.HasText(zh.ReaderMetaRemembered(2)) || h.fake.MetaClears() != 0 {
		t.Fatal("Canceling should not delete settings")
	}
	h.fake.SetFailWrites(true)
	clickRowButton(h, zh.ReaderClear())
	h.settle() // Outlast the repeated-click guard.
	clickRowButton(h, zh.ReaderClearAll())
	h.until("error notice", func() bool { return h.tt.HasText(zh.ReaderMetaClearFailed("")) })
	h.fake.SetFailWrites(false)
	clickRowButton(h, zh.ReaderClearAgain())
	h.until("confirmation reopened", func() bool { return h.tt.HasText(zh.ReaderClearAll()) })
	if h.fake.MetaClears() != 0 {
		t.Fatal("Retrying a failed clear should still require confirmation")
	}
	h.settle() // Outlast the repeated-click guard.
	clickRowButton(h, zh.ReaderClearAll())
	h.until("clear succeeds on retry", func() bool { return h.tt.HasText(zh.ReaderMetaCleared()) })
}

func TestLayoutIndexShot(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := layoutSettings(t)
	h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
	clickRowButton(h, zh.ReaderClear())
	saveShot(t, h, "layout-clear.png")
}

// A reader edit made during clearing must queue after the clear so it is saved, not wiped.
func TestLayoutWriteDuringClearLandsAfter(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.mode", "webtoon")
	g := gateOps(t, h)
	act(func() { h.a.cfg.Reading = "rtl" })()
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	h.openSettings(zh.SettingsTabRead())
	g.arm("ClearReaderMeta")
	act(func() { h.a.clearLayouts() })()
	g.wait(t, "ClearReaderMeta")
	h.click(zh.SettingsActionBack())
	h.until("leave Settings", func() bool { return h.a.section != sectionSettings })
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setFit("width") })()
	if w := h.a.metaWrites; len(w.flying[2]) != 0 || len(w.queued[2]) == 0 {
		t.Fatal("Layout writes should stay queued while clearing is in progress")
	}
	g.release("ClearReaderMeta")
	h.until("Clear and write both complete", func() bool { return h.fake.MetaClears() == 1 && !h.a.metaWrites.busy() })
	if got := h.fake.MangaMeta(2)["sukimi.reader.fit"]; got != "width" {
		t.Errorf("Changes made while clearing should be written afterward; got %q", got)
	}
	if _, ok := h.fake.MangaMeta(2)["sukimi.reader.mode"]; ok {
		t.Error("Layouts saved before clearing should be removed")
	}
	if got := h.a.reader.layout.fit; got != "width" {
		t.Errorf("The edit made during the clear was lost; fit is %q", got)
	}
}

// If clearing finishes while opening the reader, a pre-clear response must not overwrite the cache or reapply stale settings.
func TestLayoutOpenSpanningClearDropsOldMeta(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.mode", "webtoon")
	g := gateOps(t, h)
	act(func() { h.a.cfg.Reading = "rtl" })()
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	h.openSettings(zh.SettingsTabRead())
	g.arm("ClearReaderMeta")
	act(func() { h.a.clearLayouts() })()
	g.wait(t, "ClearReaderMeta")
	h.click(zh.SettingsActionBack())
	h.until("leave Settings", func() bool { return h.a.section != sectionSettings })
	g.arm("ChapterPages")
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	g.wait(t, "ChapterPages") // The metadata response captured before the clear still reports webtoon.
	g.release("ClearReaderMeta")
	h.until("cleanup completed", func() bool { return h.fake.MetaClears() == 1 && !h.a.metaWrites.busy() })
	g.release("ChapterPages")
	h.until("reader", func() bool { return h.a.screen == screenReader })
	if m := h.a.reader.layout.mode; m != "rtl" {
		t.Errorf("Reader opened with pre-clear settings after the clear; mode is %q", m)
	}
	if v, ok := h.a.reader.d.readerMeta["sukimi.reader.mode"]; ok {
		t.Errorf("Cache still contains cleared settings %q", v)
	}
}

// A clear resumed at startup that fails is reported in Settings, opened later,
// with a retry even though no overrides remain to count.
func TestResumedClearFailureOffersRetry(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.setFit("width") })()
	h.until("written", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.fit"] == "width" && !h.a.metaWrites.busy() })
	act(h.a.leaveReader)()
	h.settle()
	offlineClear(h)
	act(func() { h.a.layoutIndex = nil })() // As in a new session.
	h.fake.SetFailWrites(true)
	act(h.a.resumeLayoutClear)()
	h.until("resumed clear failed", func() bool { return !h.a.metaWrites.busy() })
	h.fake.SetFailWrites(false)
	act(h.a.closeDetail)()
	h.settle()
	h.openSettings(zh.SettingsTabRead())
	h.until("failure shown", func() bool { return h.tt.HasText(zh.ReaderMetaClearFailed("")) })
	clickRowButton(h, zh.ReaderClearAgain())
	clickRowButton(h, zh.ReaderCancel())
	h.until("retry still offered", func() bool { return h.tt.HasText(zh.ReaderClearAgain()) })
	clickRowButton(h, zh.ReaderClearAgain())
	h.settle() // Outlast the repeated-click guard.
	clickRowButton(h, zh.ReaderClearAll())
	h.until("cleared on retry", func() bool { return h.tt.HasText(zh.ReaderMetaCleared()) && !h.a.clearPending() })
	if _, ok := h.fake.MangaMeta(2)["sukimi.reader.fit"]; ok {
		t.Error("The server value should be deleted")
	}
}
