package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readerprefs"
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

// clearMetaGate intercepts ClearReaderMeta to hold and optionally fail it with HTTP 500
// while letting SetReaderMeta succeed, and counts SetReaderMeta requests.
type clearMetaGate struct {
	mu       sync.Mutex
	hold     chan struct{}
	failNext bool
	entered  chan struct{}
	sets     atomic.Int32
}

func newClearMetaGate(t *testing.T, h *harness) *clearMetaGate {
	t.Helper()
	g := &clearMetaGate{entered: make(chan struct{}, 4)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct{ OperationName string }
		_ = json.Unmarshal(body, &req)
		switch req.OperationName {
		case "SetReaderMeta":
			g.sets.Add(1)
		case "ClearReaderMeta":
			g.mu.Lock()
			hold, fail := g.hold, g.failNext
			g.mu.Unlock()
			if hold != nil {
				g.entered <- struct{}{}
				<-hold
				if fail {
					http.Error(w, "clear failed (test)", http.StatusInternalServerError)
					return
				}
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		h.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		g.release()
		srv.Close()
	})
	h.url = srv.URL
	return g
}

func (g *clearMetaGate) arm(fail bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hold = make(chan struct{})
	g.failNext = fail
}

func (g *clearMetaGate) wait(t *testing.T) {
	t.Helper()
	select {
	case <-g.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Timed out waiting for ClearReaderMeta")
	}
}

func (g *clearMetaGate) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.hold != nil {
		close(g.hold)
		g.hold = nil
	}
}

// If a bulk clear fails while edits are queued, nothing may be written to the server
// while ClearPending remains true. Local overrides and Dirty markers stay intact so a
// later resumeLayoutClear writes both overrides and restored defaults for open and closed works.
func TestLayoutClearFailureDropsQueuedWritesAndRecovers(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.fit", "height")
	h.fake.SetMangaMeta(3, "sukimi.reader.mode", "webtoon")
	g := newClearMetaGate(t, h)
	act(func() { h.a.cfg.Reading = "rtl" })()
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })

	// Establish a remembered override first (as required for Clear to be offered in Settings).
	h.openReader("虚构作品 2", row2)
	h.until("initial reader 2", func() bool { return h.a.screen == screenReader && h.a.reader.d.m.id == 2 })
	act(func() { h.a.setFit("height") })()
	h.until("initial override written", func() bool {
		return !h.a.metaWrites.busy() && h.fake.MangaMeta(2)["sukimi.reader.fit"] == "height"
	})
	act(h.a.leaveReader)()
	h.settle()
	act(h.a.closeDetail)()
	h.settle()
	setsBeforeClear := g.sets.Load()

	// Start a bulk clear and hold it in flight.
	g.arm(true)
	act(h.a.clearLayouts)()
	g.wait(t)

	// While clearing is in flight, edit work 3 (non-default override + restore to global default) and close it.
	h.openReader("虚构作品 3", row3)
	h.until("reader 3", func() bool { return h.a.screen == screenReader && h.a.reader.d.m.id == 3 })
	act(func() {
		h.a.setMode("ltr")
		h.a.setFit("width")
		h.a.setFit("screen") // Back to global default: removed from rec.Set, kept in rec.Dirty.
	})()
	act(h.a.leaveReader)()
	h.settle()
	act(h.a.closeDetail)()
	h.settle()

	// Also edit work 2 (non-default override + restore to global default) and leave it open.
	h.openReader("虚构作品 2", row2)
	h.until("reader 2", func() bool { return h.a.screen == screenReader && h.a.reader.d.m.id == 2 })
	act(func() {
		h.a.setMode("ltr")
		h.a.setFit("width")
		h.a.setFit("screen")
	})()
	if w := &h.a.metaWrites; len(w.queued[2]) == 0 || len(w.queued[3]) == 0 || len(w.flying) != 0 {
		t.Fatalf("Edits during clear should be queued for both works; queued=%v flying=%v", w.queued, w.flying)
	}

	// Fail the in-flight bulk clear.
	g.release()
	h.until("clear finished", func() bool { return !h.a.metaWrites.clearing })
	h.settle()

	if got := g.sets.Load(); got != setsBeforeClear {
		t.Fatalf("SetReaderMeta called %d times while ClearPending is true, want 0", got-setsBeforeClear)
	}
	if !h.a.clearPending() {
		t.Fatal("ClearPending should remain true after a failed bulk clear")
	}
	if h.a.metaWrites.busy() || len(h.a.metaWrites.queued) != 0 {
		t.Fatalf("metaWrites should not remain busy after clear failure; queued=%v flying=%v", h.a.metaWrites.queued, h.a.metaWrites.flying)
	}
	for _, id := range []int{2, 3} {
		rec := h.a.prefAccount(false).Record(readerprefs.MangaKey(id), false)
		if rec == nil {
			t.Fatalf("Missing local record for work %d", id)
		}
		if rec.Set["dir"] != "ltr" || rec.Set["fit"] != "" {
			t.Errorf("Work %d Set = %v, want dir=ltr and no fit override", id, rec.Set)
		}
		dirty := rec.DirtyFor(id)
		if !slices.Contains(dirty, "dir") || !slices.Contains(dirty, "fit") {
			t.Errorf("Work %d Dirty = %v, want both dir and fit preserved", id, dirty)
		}
	}

	// Defense-in-depth: sendLayout must refuse to send while ClearPending is true.
	act(func() {
		h.a.metaWrites.queued = map[int]map[string]string{2: {"sukimi.reader.fit": "width"}}
		h.a.sendLayout(2)
		clear(h.a.metaWrites.queued)
	})()
	h.settle()
	if got := g.sets.Load(); got != setsBeforeClear {
		t.Fatalf("sendLayout wrote %d times while ClearPending is true, want 0", got-setsBeforeClear)
	}

	// Recovery path 1: resumeLayoutClear succeeds.
	act(h.a.resumeLayoutClear)()
	h.until("resumed clear and open work 2 pushed", func() bool {
		return !h.a.clearPending() && !h.a.metaWrites.busy() &&
			h.fake.MangaMeta(2)["sukimi.reader.dir"] == "ltr" &&
			h.fake.MangaMeta(2)["sukimi.reader.fit"] == "screen"
	})
	if h.fake.MetaClears() != 1 {
		t.Fatalf("MetaClears = %d, want 1", h.fake.MetaClears())
	}
	if dirty := h.a.prefAccount(false).Record(readerprefs.MangaKey(2), false).DirtyFor(2); len(dirty) != 0 {
		t.Errorf("Work 2 Dirty should be settled after sync, got %v", dirty)
	}

	// Closed work 3 pushes both its override and restored default upon reopen.
	h.reopen("虚构作品 3", row2)
	h.until("reopened work 3 pushed", func() bool {
		return !h.a.metaWrites.busy() &&
			h.fake.MangaMeta(3)["sukimi.reader.dir"] == "ltr" &&
			h.fake.MangaMeta(3)["sukimi.reader.fit"] == "screen"
	})
	if got := h.fake.MangaMeta(3)["sukimi.reader.mode"]; got != "single" {
		t.Errorf("Work 3 mode = %q, want single (pre-clear webtoon should not remain)", got)
	}
	if dirty := h.a.prefAccount(false).Record(readerprefs.MangaKey(3), false).DirtyFor(3); len(dirty) != 0 {
		t.Errorf("Work 3 Dirty should be settled after reopen sync, got %v", dirty)
	}

	// Idempotency: repeated resumeLayoutClear is a no-op.
	setsBefore := g.sets.Load()
	act(h.a.resumeLayoutClear)()
	h.settle()
	if h.fake.MetaClears() != 1 || g.sets.Load() != setsBefore {
		t.Errorf("Repeated resumeLayoutClear should be idempotent; clears=%d sets=%d->%d", h.fake.MetaClears(), setsBefore, g.sets.Load())
	}
}

func TestLayoutClearFailureFirstOpenResumesAcrossMetadataRead(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.mode", "webtoon")
	g := gateOps(t, h)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	act(func() { h.a.prefAccount(true).Record(readerprefs.MangaKey(3), true).Put("fit", "width") })()
	g.arm("ClearReaderMeta")
	act(h.a.clearLayouts)()
	g.wait(t, "ClearReaderMeta")
	h.openReader("虚构作品 2", row2)
	h.until("first open during clear", func() bool { return h.a.reader != nil && h.a.reader.cfg != nil })
	act(func() {
		h.a.setFit("width")
		h.a.setFit("screen")
	})()
	h.fake.SetFailWrites(true)
	g.release("ClearReaderMeta")
	h.until("failed clear", func() bool { return !h.a.metaWrites.busy() })
	h.fake.SetFailWrites(false)
	act(h.a.leaveReader)()
	h.settle()
	act(h.a.closeDetail)()
	h.settle()

	// Restore only the persisted intent, then finish the clear before the reader opens.
	act(func() {
		h.a.prefs = openPrefs(h.a.cfg)
		h.a.metaWrites = metaWriter{}
	})()
	if !h.a.clearPending() {
		t.Fatal("pending clear was not persisted")
	}
	rec := h.a.prefAccount(false).Record(readerprefs.MangaKey(2), false)
	if rec == nil || !slices.Contains(rec.DirtyFor(2), "fit") || len(rec.Synced) != 0 {
		t.Fatalf("missing pending first-open reset after reload: %+v", rec)
	}
	g.arm("ClearReaderMeta")
	act(h.a.resumeLayoutClear)()
	g.wait(t, "ClearReaderMeta")
	g.arm("ChapterPages")
	h.openReader("虚构作品 2", row2)
	g.wait(t, "ChapterPages")
	g.release("ClearReaderMeta")
	h.until("resumed clear", func() bool { return !h.a.clearPending() })
	g.release("ChapterPages")
	h.until("reopened and settled", func() bool {
		return h.a.reader != nil && h.a.reader.cfg != nil && !h.a.metaWrites.busy()
	})
	meta := h.fake.MangaMeta(2)
	if meta["sukimi.reader.fit"] != "screen" || meta["sukimi.reader.mode"] != "" || len(rec.DirtyFor(2)) != 0 {
		t.Fatalf("first-open reset did not survive the clear: metadata=%v, dirty=%v", meta, rec.DirtyFor(2))
	}
}

// After a bulk clear fails with multiple works queued, clearing w.queued unblocks both
// manual retry from Settings and app quit without waiting for quitWait.
func TestLayoutClearFailureAllowsSettingsRetryAndQuit(t *testing.T) {
	t.Run("settings retry", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 3
		h.fake.SetMangaMeta(2, "sukimi.reader.fit", "height")
		h.fake.SetMangaMeta(3, "sukimi.reader.fit", "height")
		g := newClearMetaGate(t, h)
		h.connect()
		h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
		act(func() { h.a.prefAccount(true).Record(readerprefs.MangaKey(2), true).Put("fit", "height") })()

		g.arm(true)
		act(h.a.clearLayouts)()
		g.wait(t)

		// Queue edits for two works during the clear, then close the reader.
		for _, tc := range []struct {
			title string
			row   string
		}{
			{"虚构作品 2", row2},
			{"虚构作品 3", row3},
		} {
			h.openReader(tc.title, tc.row)
			h.until("reader "+tc.title, func() bool { return h.a.screen == screenReader })
			act(func() { h.a.setFit("width") })()
			act(h.a.leaveReader)()
			h.settle()
			act(h.a.closeDetail)()
			h.settle()
		}

		// Fail the clear: all queued entries must be dropped so Settings retry is not blocked.
		g.release()
		h.until("clear failed", func() bool { return !h.a.metaWrites.clearing })
		h.settle()
		if g.sets.Load() != 0 {
			t.Fatalf("SetReaderMeta called %d times on failed clear, want 0", g.sets.Load())
		}
		if !h.a.clearPending() {
			t.Fatal("ClearPending should remain true after failed clear")
		}
		if h.a.metaWrites.busy() {
			t.Fatalf("metaWrites.busy() = true after failed clear; queued=%v", h.a.metaWrites.queued)
		}

		// Manual retry from Settings succeeds.
		h.openSettings(zh.SettingsTabRead())
		h.until("failure shown", func() bool { return h.tt.HasText(zh.ReaderMetaClearFailed("")) })
		clickRowButton(h, zh.ReaderClearAgain())
		h.settle() // Outlast the repeated-click guard.
		clickRowButton(h, zh.ReaderClearAll())
		h.until("cleared on manual retry", func() bool {
			return h.tt.HasText(zh.ReaderMetaCleared()) && !h.a.clearPending() && !h.a.metaWrites.busy()
		})
		if h.fake.MetaClears() != 1 {
			t.Fatalf("MetaClears = %d, want 1", h.fake.MetaClears())
		}
		for _, id := range []int{2, 3} {
			if got := h.fake.MangaMeta(id)["sukimi.reader.fit"]; got != "" {
				t.Errorf("Work %d still has fit=%q after manual retry", id, got)
			}
		}
	})

	t.Run("quit unblocked", func(t *testing.T) {
		setQuitWait(t, time.Hour) // Only clearing completion may trigger finishQuit.
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 3
		h.fake.SetMangaMeta(2, "sukimi.reader.fit", "height")
		g := newClearMetaGate(t, h)
		var quits atomic.Int32
		h.a.shell.quit = func() { quits.Add(1) }
		h.connect()
		h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
		act(func() { h.a.prefAccount(true).Record(readerprefs.MangaKey(2), true).Put("fit", "height") })()

		g.arm(true)
		act(h.a.clearLayouts)()
		g.wait(t)

		h.openReader("虚构作品 2", row2)
		h.until("reader 2", func() bool { return h.a.screen == screenReader })
		act(func() { h.a.setFit("width") })()
		act(h.a.leaveReader)()
		h.settle()
		act(h.a.closeDetail)()
		h.settle()

		// Initiate quit while the bulk clear is still in flight.
		if h.a.readyToQuit() {
			t.Fatal("readyToQuit() = true while bulk clear is still in flight")
		}
		g.release()
		h.until("quit completes immediately on clear failure", func() bool { return quits.Load() == 1 })
		if g.sets.Load() != 0 {
			t.Fatalf("SetReaderMeta called %d times on failed clear during quit, want 0", g.sets.Load())
		}
		if !h.a.clearPending() {
			t.Fatal("ClearPending should remain true after failed clear during quit")
		}
		if h.a.quitPending() || h.a.metaWrites.busy() {
			t.Fatalf("quitPending=%v busy=%v after clear failure", h.a.quitPending(), h.a.metaWrites.busy())
		}
	})
}
