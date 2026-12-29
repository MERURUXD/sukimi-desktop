package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readerprefs"
	"github.com/egoist/mygo/ui"
)

func TestLayoutMetaMatchesWeb(t *testing.T) {
	cases := []struct {
		l    layout
		mode string
	}{
		{layout{mode: "rtl", dir: "rtl"}, "single"},
		{layout{mode: "ltr", dir: "ltr", twoUp: true}, "double"},
		{layout{mode: "strip", dir: "rtl", gap: true}, "vertical"},
		{layout{mode: "strip", dir: "ltr"}, "webtoon"},
	}
	for _, tc := range cases {
		tc.l.fit = "width"
		f := tc.l.fields()
		if f["mode"] != tc.mode || f["dir"] != tc.l.dir || f["fit"] != "width" {
			t.Errorf("%+v was translated to the wrong web layout representation: %v", tc.l, f)
		}
		meta := map[string]string{"sukimi.reader.mode": f["mode"], "sukimi.reader.dir": f["dir"], "sukimi.reader.fit": f["fit"]}
		if got := metaLayout(&config{Reading: "rtl", ReaderFit: "screen"}, meta, false); got != tc.l {
			t.Errorf("decoding metadata %v: got %+v, want %+v", meta, got, tc.l)
		}
	}
	def := &config{Reading: "rtl", ReaderFit: "screen"}
	if got := metaLayout(def, map[string]string{"sukimi.reader.mode": "manga", "sukimi.reader.fit": ""}, false); got != def.layout() {
		t.Errorf("Unrecognized values should be ignored: %+v", got)
	}
	both := map[string]string{"sukimi.reader.mode": "webtoon", "sukimi.reader.desktop.mode": "double"}
	if got := metaLayout(def, both, true); got.mode != "rtl" || !got.twoUp {
		t.Errorf("With This computer only enabled, computer-specific keys should take priority: %+v", got)
	}
	if got := metaLayout(def, both, false); got.mode != "strip" {
		t.Errorf("With This computer only disabled, computer-specific keys should be ignored: %+v", got)
	}
	if got := metaLayout(def, map[string]string{"sukimi.reader.dir": "ltr"}, true); got.mode != "ltr" {
		t.Errorf("Computer-specific keys that have not been written should fall back to shared keys: %+v", got)
	}
}

// metaLayout decodes web metadata the way a work opened for the first time takes it over.
func metaLayout(base *config, meta map[string]string, perDevice bool) layout {
	rec := &readerprefs.Record{}
	adoptWeb(rec, rec.Remote(1, serverWebValues(meta, perDevice), webShared, true), nil)
	return withPrefs(base, rec.Set).layout()
}

func TestRememberedLayoutOpensPerManga(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.mode", "webtoon")
	h.a.cfg.Reading, h.a.cfg.ReaderGap = "ltr", true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	if r := h.a.reader; r.d.m.id != 2 || r.mode != "strip" || r.gap {
		t.Fatalf("This title remembers seamless webtoon mode, but opened with %+v", r.layout)
	}
	if h.a.cfg.Reading != "ltr" || !h.a.cfg.ReaderGap {
		t.Error("Opening a title should not change the global defaults")
	}
}

func TestReaderChangeWritesOnlyThatField(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	act(func() { h.a.setDouble(true) })()
	h.until("change saved to this title", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.mode"] == "double" })
	if got := h.fake.MangaMeta(2); len(got) != 1 {
		t.Errorf("Only the modified setting should have been written: %v", got)
	}
	if h.a.cfg.ReaderDouble || savedConfig(h).ReaderDouble {
		t.Error("Remembering settings per title should not change the global defaults")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	h.settle()
	act(h.a.closeDetail)()
	h.settle()
	h.openReader("虚构作品 3", zh.DetailChapterRowProgress("第 1 话", zh.DetailPageProgressUnknownTotal(3)))
	h.until("other manga", func() bool { return h.a.screen == screenReader && h.a.reader.d.m.id == 3 })
	if h.a.reader.twoUp {
		t.Error("Another title should retain the default single-page layout")
	}
}

// Remembering per work was off before this device kept its own settings: a work opened for the
// first time must not take over the server's old values, but reader edits still apply to this work only.
func TestRememberOffSkipsMigration(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.mode", "webtoon")
	h.a.cfg.Reading, h.a.cfg.ReaderRemember = "rtl", "off"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	if h.a.reader.mode != "rtl" {
		t.Fatalf("A value remembered while remembering was off was taken over: %q", h.a.reader.mode)
	}
	act(func() { h.a.setDouble(true) })()
	h.until("two-page display", func() bool { return h.a.reader.twoUp })
	if savedConfig(h).ReaderDouble {
		t.Error("A reader edit should apply to this work, not the global default")
	}
	h.until("the work's layout is shared with the web app", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.mode"] == "double" })
}

func TestPerDeviceWritesDesktopKey(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.fit", "height")
	h.fake.SetMangaMeta(2, "sukimi.reader.desktop.fit", "width")
	h.a.cfg.Reading, h.a.cfg.ReaderPerDevice = "rtl", true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	if h.a.reader.fit != "width" {
		t.Errorf("The computer-specific key should take priority: %q", h.a.reader.fit)
	}
	act(func() { h.a.setFit("original") })()
	h.until("value saved under the computer-specific key", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.desktop.fit"] == "original" })
	if got := h.fake.MangaMeta(2)["sukimi.reader.fit"]; got != "height" {
		t.Errorf("The shared key should remain unchanged: %q", got)
	}
}

func TestQuickChangesLandInOrder(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	entered, release := bookmarkRequestGate(t, h, "SetReaderMeta")
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setFit("width") })()
	<-entered // Block the first write at the server.
	act(func() { h.a.setFit("height") })()
	act(func() { h.a.setFit("original") })()
	act(func() { h.a.setFit("width") })()
	release()
	h.until("write completion", func() bool { return !h.a.metaWrites.busy() })
	if got := h.fake.MangaMeta(2)["sukimi.reader.fit"]; got != "width" {
		t.Errorf("The server should retain the last value: %q", got)
	}
	if n := h.fake.Requests("SetReaderMeta"); n != 2 {
		t.Errorf("Three changes while a write was in flight should cause only one additional write; got %d writes in total", n)
	}
}

func TestReopenWhileWriteInFlightKeepsNewValue(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	entered, release := bookmarkRequestGate(t, h, "SetReaderMeta")
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setMode("strip") })()
	<-entered
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	h.settle()
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader reopened", func() bool { return h.a.screen == screenReader })
	if h.a.reader.mode != "strip" {
		t.Errorf("The pending change should still apply before it is written: %q", h.a.reader.mode)
	}
	if got := h.a.overrideNames(); len(got) != 1 || got[0] != "strip" {
		t.Errorf("Our own pending write was taken over as an edit from elsewhere: %v", got)
	}
	release()
	h.until("write completion", func() bool { return !h.a.metaWrites.busy() })
}

func TestLayoutWriteFailureKeepsReading(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.fake.SetFailWrites(true)
	act(func() { h.a.setDouble(true) })()
	h.until("save failure notice", func() bool { return strings.Contains(h.a.reader.notice.text(zh), zh.ReaderLayoutSaveFailed("")) })
	if !h.a.reader.twoUp || h.a.metaWrites.busy() {
		t.Error("After a failed write, the new layout should remain visible and the queue should clear")
	}
	// The next open finds the value still differs from the server and writes it again.
	h.fake.SetFailWrites(false)
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	h.settle()
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader reopened", func() bool { return h.a.screen == screenReader && h.a.reader.twoUp })
	h.until("retried write", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.mode"] == "double" })
}

func TestLayoutReadFailureStillOpens(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct{ OperationName string }
		json.Unmarshal(body, &req)
		if req.OperationName == "ReaderMangaMeta" {
			w.Write([]byte(`{"errors":[{"message":"取不到（测试）"}],"data":null}`))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		h.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("item opens normally", func() bool { return h.a.screen == screenReader })
	if h.a.reader.mode != "ltr" {
		t.Errorf("A failed metadata fetch should use the default: %q", h.a.reader.mode)
	}
}

func TestSessionResetDropsQueuedLayout(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	entered, release := bookmarkRequestGate(t, h, "SetReaderMeta")
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setFit("width") })()
	<-entered
	act(func() { h.a.setFit("height") })() // Queue it behind the first operation.
	h.a.signOut()
	release()
	h.until("in-flight write response received", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.fit"] == "width" })
	h.settle()
	if n := h.fake.Requests("SetReaderMeta"); n != 1 || h.a.metaWrites.busy() {
		t.Errorf("Queued writes should not be sent after changing accounts; got %d writes", n)
	}
}

// opGate intercepts the chosen operation; each request arriving after arm blocks until release.
type opGate struct {
	mu      sync.Mutex
	armed   map[string]chan struct{}
	entered chan string
}

func gateOps(t *testing.T, h *harness) *opGate {
	t.Helper()
	g := &opGate{armed: map[string]chan struct{}{}, entered: make(chan string, 10)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct{ OperationName string }
		json.Unmarshal(body, &req)
		g.mu.Lock()
		hold := g.armed[req.OperationName]
		g.mu.Unlock()
		if hold != nil {
			g.entered <- req.OperationName
			<-hold
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		h.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		g.mu.Lock()
		for op, c := range g.armed {
			close(c)
			delete(g.armed, op)
		}
		g.mu.Unlock()
		srv.Close()
	})
	h.url = srv.URL
	return g
}

func (g *opGate) arm(op string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.armed[op] = make(chan struct{})
}

func (g *opGate) release(op string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c := g.armed[op]; c != nil {
		close(c)
		delete(g.armed, op)
	}
}

func (g *opGate) wait(t *testing.T, op string) {
	t.Helper()
	select {
	case got := <-g.entered:
		if got != op {
			t.Fatalf("The first blocked request was %s, want %s", got, op)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Timed out waiting for %s", op)
	}
}

// A pending edit finishes while the reader is reopening, after the metadata read but before the page list returns. Open with the newly saved setting.
func TestWriteSettlingDuringOpenStillApplies(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	g := gateOps(t, h)
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	g.arm("SetReaderMeta")
	act(func() { h.a.setFit("width") })()
	g.wait(t, "SetReaderMeta")
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	h.settle()
	g.arm("ChapterPages")
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	g.wait(t, "ChapterPages") // The metadata read has already returned the stale value.
	g.release("SetReaderMeta")
	h.until("write completion", func() bool { return !h.a.metaWrites.busy() })
	g.release("ChapterPages")
	h.until("reader reopened", func() bool { return h.a.screen == screenReader })
	if h.a.reader.fit != "width" {
		t.Errorf("A stale result overwrote a change saved while opening the reader: %q", h.a.reader.fit)
	}
}

func TestQuitWaitsForLayoutWrite(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	g := gateOps(t, h)
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	g.arm("SetReaderMeta")
	act(func() { h.a.setFit("width") })()
	g.wait(t, "SetReaderMeta")
	quits := 0
	h.a.shell.quit = func() { quits++ }
	if h.a.readyToQuit() {
		t.Fatal("Quit occurred before the reading mode finished saving")
	}
	g.release("SetReaderMeta")
	h.until("quit after the write", func() bool { return quits == 1 })
	if h.fake.MangaMeta(2)["sukimi.reader.fit"] != "width" {
		t.Error("The reading mode was not saved before quitting")
	}
}

func TestRememberShots(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderSettings())
	h.until("panel", func() bool { return h.tt.HasText(zh.ReaderDoublePage()) })
	r, _ := h.tt.Find(zh.ReaderDoublePage())
	h.tt.Wheel(ui.Point{X: r.X, Y: r.Y}, 0, 250, false, 0)
	saveShot(t, h, "remember-panel.png")
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	act(h.a.leaveReader)()
	h.settle()
	h.openSettings(zh.SettingsTabRead())
	saveShot(t, h, "remember-settings.png")
}

// An unreachable server must not indefinitely block opening on work settings; wait briefly after the page list arrives, then use remembered settings.
func TestLayoutLookupDoesNotHoldOpening(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	g := gateOps(t, h)
	h.a.cfg.Reading = "ltr"
	h.connect()
	g.arm("ReaderMangaMeta") // Never return a response.
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	if err := h.drainWithin("reader open before the per-title settings response", func() bool {
		return h.a.screen == screenReader && len(h.a.reader.pages) > 0
	}, time.Second); err != nil {
		t.Fatal(err)
	}
	if h.a.reader.mode != "ltr" {
		t.Errorf("A failed lookup should use the default: %q", h.a.reader.mode)
	}
}
