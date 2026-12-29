package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readerprefs"
	"github.com/egoist/mygo/ui"
)

// reopen leaves the reader and the details, then opens another work's first chapter.
func (h *harness) reopen(title, row string) {
	h.t.Helper()
	act(h.a.leaveReader)()
	h.settle()
	act(h.a.closeDetail)()
	h.settle()
	h.openReader(title, row)
	h.until("reader for "+title, func() bool { return h.a.screen == screenReader && h.a.reader.d.m.title == title })
}

var (
	row2 = zh.DetailChapterRowProgress("第 1 话", zh.DetailRead())
	row3 = zh.DetailChapterRowProgress("第 1 话", zh.DetailPageProgressUnknownTotal(3))
)

// A work's own setting stays with it, while a global change reaches every item it does not override.
func TestWorkOverrideAndGlobalChange(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.setDouble(true) })()
	if !h.a.reader.twoUp || h.a.cfg.ReaderDouble {
		t.Fatal("Two-page mode should apply to this work only")
	}
	h.reopen("虚构作品 3", row3)
	if h.a.reader.twoUp {
		t.Fatal("Another work should keep the global single-page layout")
	}
	act(func() { h.a.readerScope = scopeGlobal })()
	act(func() { h.a.setSharpen(true) })()
	if !savedConfig(h).readerSharpen() || len(h.a.overrideNames()) != 0 {
		t.Fatal("A change in global scope should save the default, not an override")
	}
	h.reopen("虚构作品 2", row2)
	if !h.a.reader.twoUp || !h.a.rc().readerSharpen() {
		t.Errorf("Work 2 should keep two-page mode and follow the new global sharpening: twoUp=%v sharpen=%v", h.a.reader.twoUp, h.a.rc().readerSharpen())
	}
	if h.a.readerScope != scopeWork {
		t.Error("Opening a work should return the panel to this-work scope")
	}
}

// Restoring an item makes it follow the global default again, here and on the server.
func TestRestoreFollowsGlobal(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.setDouble(true) })()
	h.until("override written", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.mode"] == "double" })
	act(func() { h.a.restorePrefs("double") })()
	if h.a.reader.twoUp || len(h.a.overrideNames()) != 0 {
		t.Fatal("Restoring should drop the override and return to single page")
	}
	h.until("restored value written", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.mode"] == "single" })
	act(func() { h.a.cfg.ReaderDouble = true; h.a.saveConfig() })()
	if !h.a.reader.twoUp {
		t.Error("A restored item should follow a later global change")
	}
}

// Making this work's overrides the default keeps its look and passes them to other works.
func TestApplyOverridesGlobally(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.setReaderBg("black") })()
	act(h.a.applyPrefsGlobally)()
	if len(h.a.overrideNames()) != 0 || savedConfig(h).ReaderBg != "black" || h.a.rc().readerBg() != "black" {
		t.Fatal("Applying globally should move the override into the config")
	}
	h.reopen("虚构作品 3", row3)
	if h.a.rc().readerBg() != "black" {
		t.Error("Another work should follow the new default")
	}
}

// Other sources of the same work share one record, and it survives a restart.
func TestWorkRecordSharedAcrossSourcesAndRestart(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	act(func() {
		acct := h.a.prefAccount(true)
		acct.Link(2, 9)
		acct.Link(3, 9)
	})()
	h.openReader("虚构作品 2", row2)
	h.until("reader", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setGap(true) })()
	act(func() { h.a.setMode("strip") })()
	h.reopen("虚构作品 3", row3)
	if h.a.reader.mode != "strip" || !h.a.reader.gap {
		t.Fatalf("Another source of the work should share its settings: %+v", h.a.reader.layout)
	}
	st := readerprefs.Open(filepath.Dir(h.a.cfg.path))
	acct := st.Account(h.a.account.Key(), false)
	if acct == nil || acct.Record(acct.Key(3, 9), false) == nil || acct.Record(acct.Key(3, 9), false).Set["strip"] != prefOn {
		t.Fatal("The work's settings were not saved to disk")
	}
	if st.Account("another-account", false) != nil {
		t.Error("Another account should have no records")
	}
}

// A change saved in the web app since the last agreement is taken over on the next open.
func TestRemoteChangeAdoptedOnOpen(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.setFit("width") })()
	h.until("written", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.fit"] == "width" && !h.a.metaWrites.busy() })
	h.fake.SetMangaMeta(2, "sukimi.reader.fit", "height")
	h.reopen("虚构作品 3", row3)
	h.reopen("虚构作品 2", row2)
	if h.a.reader.fit != "height" {
		t.Errorf("The value changed elsewhere should be taken over: %q", h.a.reader.fit)
	}
	h.settle()
	if got := h.fake.MangaMeta(2)["sukimi.reader.fit"]; got != "height" {
		t.Errorf("Taking over a remote value should not write it back differently: %q", got)
	}
}

// The panel shows the scope, a count of this work's overrides, and the global-scope text.
func TestReaderScopePanelText(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.setDouble(true) })()
	h.click(zh.ReaderSettings())
	h.until("panel with the override count", func() bool {
		return h.tt.HasText(zh.ReaderWorkOverrides(1)) && h.tt.HasText(zh.ReaderRestoreAll())
	})
	h.click(zh.ReaderScopeGlobal())
	h.until("global scope", func() bool { return h.tt.HasText(zh.ReaderGlobalKeepsWork("虚构作品 2", 1)) })
	h.click(zh.ReaderScopeWorkCount(1))
	h.until("back in this-work scope", func() bool { return h.tt.HasText(zh.ReaderRestoreAll()) })
	h.click(zh.ReaderRestoreAll())
	h.until("restored", func() bool { return h.tt.HasText(zh.ReaderPrefsRestored()) && !h.a.reader.twoUp })
}

// Going back to the last agreed value while another write is in flight must still write it.
func TestReturnToAgreedValueDuringWrite(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	g := gateOps(t, h)
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", row2)
	h.until("reader", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setFit("width") })()
	h.until("first value agreed", func() bool { return !h.a.metaWrites.busy() && h.fake.MangaMeta(2)["sukimi.reader.fit"] == "width" })
	g.arm("SetReaderMeta")
	act(func() { h.a.setFit("height") })()
	g.wait(t, "SetReaderMeta")
	act(func() { h.a.setFit("width") })()
	g.release("SetReaderMeta")
	h.until("writes done", func() bool { return !h.a.metaWrites.busy() })
	if got := h.fake.MangaMeta(2)["sukimi.reader.fit"]; got != "width" {
		t.Errorf("The server kept the in-flight value instead of the newest one: %q", got)
	}
}

// In global scope the controls show and edit the global value, even where this work overrides it.
func TestGlobalScopeEditsGlobalValue(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.setDouble(true) })()
	h.click(zh.ReaderSettings())
	h.until("panel", func() bool { return h.tt.HasText(zh.ReaderDoublePage()) })
	h.click(zh.ReaderScopeGlobal())
	h.tt.Frame()
	if h.a.pc().ReaderDouble {
		t.Fatal("Global scope should show the global value, not this work's override")
	}
	panelClick(h, zh.ReaderDoublePage())
	h.until("global default turned on", func() bool { return savedConfig(h).ReaderDouble })
	if !h.a.reader.twoUp || h.a.readerOverrides()["double"] != prefOn {
		t.Error("The work's own setting should stay as it was")
	}
}

// A restore whose write failed is written again on the next open.
func TestFailedRestoreRetriedOnReopen(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.setDouble(true) })()
	h.until("override written", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.mode"] == "double" && !h.a.metaWrites.busy() })
	h.fake.SetFailWrites(true)
	act(func() { h.a.restorePrefs("double") })()
	h.until("failed write settled", func() bool { return !h.a.metaWrites.busy() })
	h.fake.SetFailWrites(false)
	h.reopen("虚构作品 3", row3)
	h.reopen("虚构作品 2", row2)
	h.until("restore written again", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.mode"] == "single" })
	if h.a.reader.twoUp {
		t.Error("The work should follow the global single page")
	}
}

// When the open source turns out to belong to a work with its own settings, the reader applies them.
func TestLearnedWorkAppliesItsSettings(t *testing.T) {
	h := readerHarness(t, "rtl", 3, row3)
	act(func() {
		h.a.prefAccount(true).Record(readerprefs.WorkKey(9), true).Put("double", prefOn)
		d := h.a.reader.home
		if d == nil {
			d = h.a.reader.d
		}
		prev := d.work
		d.work = &workDetail{work: backend.Work{ID: 9, MangaIDs: []int{2, 3}}}
		h.a.learnWork(d)
		d.work = prev
	})()
	if !h.a.reader.twoUp {
		t.Error("The work's two-page setting should apply once its membership is known")
	}
}

// A shared value picked again while a bulk clear runs is written after the clear, not dropped.
func TestEditDuringClearMatchingOldValue(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	g := gateOps(t, h)
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", row2)
	h.until("reader", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setFit("width") })()
	h.until("agreed", func() bool { return !h.a.metaWrites.busy() && h.fake.MangaMeta(2)["sukimi.reader.fit"] == "width" })
	g.arm("ClearReaderMeta")
	act(h.a.clearLayouts)()
	g.wait(t, "ClearReaderMeta")
	act(func() { h.a.setFit("width") })()
	g.release("ClearReaderMeta")
	h.until("clear and write done", func() bool { return h.fake.MetaClears() == 1 && !h.a.metaWrites.busy() })
	if got := h.fake.MangaMeta(2)["sukimi.reader.fit"]; got != "width" {
		t.Fatalf("The value picked during the clear was not written: %q", got)
	}
	h.reopen("虚构作品 3", row3)
	h.reopen("虚构作品 2", row2)
	if h.a.reader.fit != "width" {
		t.Errorf("The next open dropped the override: %q", h.a.reader.fit)
	}
}

// Acknowledging an older write keeps a restore made while it was in flight owed to the server.
func TestRestoreDuringWriteSurvivesOlderAck(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	g := gateOps(t, h)
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", row2)
	h.until("reader", func() bool { return h.a.screen == screenReader })
	global := h.a.cfg.readerFit()
	if global == "height" {
		t.Fatal("The test needs a global fit other than height")
	}
	g.arm("SetReaderMeta")
	act(func() { h.a.setFit("height") })()
	g.wait(t, "SetReaderMeta")
	act(func() { h.a.restorePrefs("fit") })()
	g.release("SetReaderMeta")
	g.arm("SetReaderMeta")
	// The restore is sent once the height write is acknowledged on the UI thread.
	h.until("restore sent", func() bool { return len(g.entered) > 0 })
	g.wait(t, "SetReaderMeta")
	h.fake.SetFailWrites(true)
	g.release("SetReaderMeta")
	h.until("writes done", func() bool { return !h.a.metaWrites.busy() })
	h.fake.SetFailWrites(false)
	h.reopen("虚构作品 3", row3)
	h.reopen("虚构作品 2", row2)
	h.until("restore written again", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.fit"] == global && !h.a.metaWrites.busy() })
	if h.a.reader.fit != global {
		t.Errorf("The work should follow the global fit %q, got %q", global, h.a.reader.fit)
	}
}

// Reopening while a write is in flight does not take the unconfirmed value as the server's.
func TestReopenDuringWriteKeepsServerBaseline(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	g := gateOps(t, h)
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", row2)
	h.until("reader", func() bool { return h.a.screen == screenReader })
	g.arm("SetReaderMeta")
	act(func() { h.a.setFit("width") })()
	g.wait(t, "SetReaderMeta")
	h.reopen("虚构作品 2", row2)
	h.fake.SetFailWrites(true)
	g.release("SetReaderMeta")
	h.until("failed write settled", func() bool { return !h.a.metaWrites.busy() })
	h.fake.SetFailWrites(false)
	h.reopen("虚构作品 3", row3)
	h.reopen("虚构作品 2", row2)
	h.until("override written again", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.fit"] == "width" && !h.a.metaWrites.busy() })
	if h.a.reader.fit != "width" {
		t.Errorf("The local override was dropped: %q", h.a.reader.fit)
	}
}

// A write confirmed while the reader opens is not undone by the older metadata fetched for it.
func TestAckDuringOpenNotTakenAsRemoteChange(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	g := gateOps(t, h)
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", row2)
	h.until("reader", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setFit("height") })()
	h.until("height agreed", func() bool { return !h.a.metaWrites.busy() && h.fake.MangaMeta(2)["sukimi.reader.fit"] == "height" })
	g.arm("SetReaderMeta")
	act(func() { h.a.setFit("width") })()
	g.wait(t, "SetReaderMeta")
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	h.settle()
	g.arm("ChapterPages")
	g.arm("ReaderMangaMeta")
	h.click(row2)
	for range 2 { // The page list and the metadata are requested together, in either order.
		select {
		case <-g.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("Opening did not request the page list and metadata")
		}
	}
	g.release("ReaderMangaMeta")
	time.Sleep(100 * time.Millisecond) // Let the metadata read finish with height before the write lands.
	g.release("SetReaderMeta")
	h.until("write confirmed", func() bool { return !h.a.metaWrites.busy() })
	g.release("ChapterPages")
	h.until("reader reopened", func() bool { return h.a.screen == screenReader })
	h.settle()
	if h.a.reader.fit != "width" || h.a.readerOverrides()["fit"] == "" {
		t.Errorf("The older fetched value replaced the confirmed override: fit %q", h.a.reader.fit)
	}
}

// When the global defaults cannot be saved, the work keeps its overrides.
func TestApplyGloballyKeepsOverridesWhenConfigSaveFails(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.setReaderBg("black") })()
	h.a.cfg.path = t.TempDir() // A directory: the config cannot be replaced.
	act(h.a.applyPrefsGlobally)()
	if h.a.readerOverrides()["bg"] == "" && len(h.a.overrideNames()) == 0 {
		t.Fatal("The overrides were dropped although the defaults were not saved")
	}
	if h.a.cfg.readerBg() == "black" {
		t.Error("The unsaved default stayed in memory")
	}
}

// Restoring a shared setting while reading one source still reaches the work's other sources.
func TestRestoreReachesOtherSources(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	act(func() {
		acct := h.a.prefAccount(true)
		acct.Link(2, 9)
		acct.Link(3, 9)
	})()
	h.openReader("虚构作品 2", row2)
	h.until("reader", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setFit("width") })()
	h.until("written to 2", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.fit"] == "width" && !h.a.metaWrites.busy() })
	h.reopen("虚构作品 3", row3)
	h.until("written to 3", func() bool { return h.fake.MangaMeta(3)["sukimi.reader.fit"] == "width" && !h.a.metaWrites.busy() })
	global := h.a.cfg.readerFit()
	act(func() { h.a.restorePrefs("fit") })()
	h.until("restore written to 3", func() bool { return h.fake.MangaMeta(3)["sukimi.reader.fit"] == global && !h.a.metaWrites.busy() })
	h.reopen("虚构作品 2", row2)
	h.until("restore written to 2", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.fit"] == global && !h.a.metaWrites.busy() })
}

// A work's membership learned before this account has any record is kept.
func TestLearnWorkCreatesAccount(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	if h.a.prefAccount(false) != nil {
		t.Fatal("The test needs an account without records")
	}
	act(func() {
		h.a.learnWork(&detail{m: &manga{id: 2}, work: &workDetail{work: backend.Work{ID: 9, MangaIDs: []int{2, 3}}}})
	})()
	acct := h.a.prefAccount(false)
	if acct == nil || acct.Links[2] != 9 || acct.Links[3] != 9 {
		t.Fatal("The work's membership was dropped")
	}
}

// A record made by a local-only setting before any server agreement still takes over the saved layout.
func TestFirstAgreementAdoptsAfterLocalOnlyEdit(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	h.fake.SetMangaMeta(2, "sukimi.reader.fit", "width")
	act(func() { h.a.prefAccount(true).Record(readerprefs.MangaKey(2), true).Put("bg", "black") })()
	h.openReader("虚构作品 2", row2)
	h.until("reader", func() bool { return h.a.screen == screenReader })
	if h.a.reader.fit != "width" {
		t.Errorf("The layout saved on the server was not taken over: %q", h.a.reader.fit)
	}
}

// offlineClear clears every work's settings as if the server were unreachable.
func offlineClear(h *harness) {
	act(func() {
		conn := h.a.conn
		h.a.conn = nil
		h.a.clearLayouts()
		h.a.conn = conn
	})()
}

// A clear made offline deletes the server values in the next session, including
// for works never agreed with the server, whose values would otherwise be taken over.
func TestOfflineClearRunsInNextSession(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.cfg.ReaderPerDevice = true })()
	act(func() { h.a.setFit("width") })()
	h.until("written", func() bool {
		return h.fake.MangaMeta(2)["sukimi.reader.desktop.fit"] == "width" && !h.a.metaWrites.busy()
	})
	h.fake.SetMangaMeta(2, "sukimi.reader.fit", "height") // The shared key another client left behind.
	h.fake.SetMangaMeta(3, "sukimi.reader.fit", "width")
	act(func() { h.a.prefAccount(true).Record(readerprefs.MangaKey(3), true).Put("bg", "black") })() // No server baseline yet.
	offlineClear(h)
	if !h.a.clearPending() {
		t.Fatal("An offline clear should stay pending")
	}
	act(h.a.resumeLayoutClear)()
	h.until("server cleared", func() bool { return h.fake.MetaClears() == 1 && !h.a.metaWrites.busy() })
	for _, id := range []int{2, 3} {
		for k := range h.fake.MangaMeta(id) {
			if strings.HasPrefix(k, readerMetaPrefix) {
				t.Errorf("Title %d still has %s", id, k)
			}
		}
	}
	if h.a.clearPending() {
		t.Error("The clear should no longer be pending")
	}
	h.reopen("虚构作品 3", row3)
	if h.a.reader.fit == "width" || len(h.a.overrideNames()) != 0 {
		t.Errorf("A cleared setting came back: fit %q, overrides %v", h.a.reader.fit, h.a.overrideNames())
	}
}

// While a clear is pending, opening a work neither takes over the server's values nor writes them.
func TestPendingClearHoldsSync(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.setFit("width") })()
	h.until("written", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.fit"] == "width" && !h.a.metaWrites.busy() })
	h.fake.SetFailWrites(true)
	act(h.a.clearLayouts)()
	h.until("clear failed", func() bool { return !h.a.metaWrites.busy() })
	if !h.a.clearPending() {
		t.Fatal("A failed clear should stay pending")
	}
	h.fake.SetMangaMeta(2, "sukimi.reader.fit", "height")
	writes := len(h.fake.Writes())
	h.reopen("虚构作品 3", row3)
	h.reopen("虚构作品 2", row2)
	act(func() { h.a.setMode("ltr") })()
	h.settle()
	if h.a.reader.fit == "height" || h.a.readerOverrides()["fit"] != "" {
		t.Errorf("A value about to be cleared was taken over: %q", h.a.reader.fit)
	}
	if len(h.fake.Writes()) != writes || h.a.metaWrites.busy() {
		t.Fatalf("Nothing should be written while the clear is pending: %+v", h.fake.Writes()[writes:])
	}
	h.fake.SetFailWrites(false)
	act(h.a.resumeLayoutClear)()
	h.until("cleared, then the later edit written", func() bool {
		return !h.a.clearPending() && h.fake.MangaMeta(2)["sukimi.reader.dir"] == "ltr" && h.fake.MangaMeta(2)["sukimi.reader.fit"] == "" && !h.a.metaWrites.busy()
	})
}

// A value changed elsewhere on one source reaches the work's other sources, even when it is the global default.
func TestRemoteChangeReachesOtherSources(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	act(func() {
		acct := h.a.prefAccount(true)
		acct.Link(2, 9)
		acct.Link(3, 9)
	})()
	h.openReader("虚构作品 2", row2)
	h.until("reader", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setFit("width") })()
	h.until("written to 2", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.fit"] == "width" && !h.a.metaWrites.busy() })
	h.reopen("虚构作品 3", row3)
	h.until("written to 3", func() bool { return h.fake.MangaMeta(3)["sukimi.reader.fit"] == "width" && !h.a.metaWrites.busy() })
	global := h.a.cfg.readerFit()
	h.fake.SetMangaMeta(2, "sukimi.reader.fit", global)
	h.reopen("虚构作品 2", row2)
	if h.a.readerOverrides()["fit"] != "" {
		t.Fatal("The change back to the default should be taken over")
	}
	var owed []string
	act(func() { owed = h.a.readerRecord(false).DirtyFor(3) })()
	if !slices.Contains(owed, "fit") {
		t.Errorf("The other source should still owe the change; owed %v", owed)
	}
}

// Closing the settings popover from any path resets readerScope back to scopeWork
// and clears transient footer state, while holding peek keeps the current scope.
func TestReaderScopeResetOnSettingsClose(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.setDouble(true) })()

	openGlobal := func() {
		t.Helper()
		h.click(zh.ReaderSettings())
		h.tt.Advance(400 * time.Millisecond)
		if h.a.reader.pop != popSettings || h.a.reader.setMotion.closed() {
			t.Fatalf("Settings panel did not open: pop=%v phase=%v", h.a.reader.pop, h.a.reader.setMotion.phase)
		}
		h.click(zh.ReaderScopeGlobal())
		h.until("global scope selected", func() bool { return h.a.readerScope == scopeGlobal })
		act(func() { h.a.prefsConfirm, h.a.prefsDone = true, prefsRestored })()
	}

	// 1. Escape closes settings: scope/footer stay intact while closing animates, then reset once setMotion.closed().
	openGlobal()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(48 * time.Millisecond)
	if h.a.reader.pop != popNone || h.a.reader.setMotion.closed() {
		t.Fatalf("Settings panel should still be animating closed at 48ms: pop=%v phase=%v", h.a.reader.pop, h.a.reader.setMotion.phase)
	}
	if h.a.readerScope != scopeGlobal || !h.a.prefsConfirm || h.a.prefsDone != prefsRestored {
		t.Fatalf("Scope and footer state should not jump while closing animation is running: scope=%d confirm=%v done=%q", h.a.readerScope, h.a.prefsConfirm, h.a.prefsDone)
	}
	h.tt.Advance(400 * time.Millisecond)
	if !h.a.reader.setMotion.closed() {
		t.Fatalf("Settings panel should be fully closed after 448ms: phase=%v", h.a.reader.setMotion.phase)
	}
	if h.a.readerScope != scopeWork || h.a.prefsConfirm || h.a.prefsDone != "" {
		t.Fatalf("Escape close should reset scope and footer state after motion closes: scope=%d confirm=%v done=%q", h.a.readerScope, h.a.prefsConfirm, h.a.prefsDone)
	}

	// 2. Peek hides the panel without closing popSettings, so scope must stay scopeGlobal;
	// clicking outside afterward closes popSettings and resets scope once setMotion.closed().
	openGlobal()
	act(func() { h.a.reader.peek = true })()
	h.tt.Frame()
	if h.a.reader.pop != popSettings || h.a.readerScope != scopeGlobal {
		t.Fatalf("Peeking should keep popSettings open and preserve scopeGlobal: pop=%v scope=%d", h.a.reader.pop, h.a.readerScope)
	}
	act(func() { h.a.reader.peek = false })()
	h.tt.Frame()
	h.tt.ClickAt(ui.Point{X: 20, Y: 300})
	h.tt.Advance(400 * time.Millisecond)
	if h.a.reader.pop != popNone || !h.a.reader.setMotion.closed() {
		t.Fatalf("Outside click should close settings panel: pop=%v phase=%v", h.a.reader.pop, h.a.reader.setMotion.phase)
	}
	if h.a.readerScope != scopeWork || h.a.prefsConfirm || h.a.prefsDone != "" {
		t.Fatalf("Outside click close should reset scope and footer state: scope=%d confirm=%v done=%q", h.a.readerScope, h.a.prefsConfirm, h.a.prefsDone)
	}

	// 3. Clicking the toolbar settings button toggles popSettings closed and resets scope once setMotion.closed().
	openGlobal()
	h.click(zh.ReaderSettings())
	h.tt.Advance(400 * time.Millisecond)
	if h.a.reader.pop != popNone || !h.a.reader.setMotion.closed() {
		t.Fatalf("Toolbar toggle should close settings panel: pop=%v phase=%v", h.a.reader.pop, h.a.reader.setMotion.phase)
	}
	if h.a.readerScope != scopeWork || h.a.prefsConfirm || h.a.prefsDone != "" {
		t.Fatalf("Toolbar toggle close should reset scope and footer state: scope=%d confirm=%v done=%q", h.a.readerScope, h.a.prefsConfirm, h.a.prefsDone)
	}

	// 4. Switching directly from settings to the chapter menu leaves popSettings and resets scope once setMotion.closed().
	openGlobal()
	h.click(zh.ReaderChapters())
	h.tt.Advance(400 * time.Millisecond)
	if h.a.reader.pop != popChapters || !h.a.reader.setMotion.closed() {
		t.Fatalf("Switching to chapter menu should close settings panel: pop=%v phase=%v", h.a.reader.pop, h.a.reader.setMotion.phase)
	}
	if h.a.readerScope != scopeWork || h.a.prefsConfirm || h.a.prefsDone != "" {
		t.Fatalf("Switching to another popover should reset scope and footer state: scope=%d confirm=%v done=%q", h.a.readerScope, h.a.prefsConfirm, h.a.prefsDone)
	}
}

// Shortcuts (D, M, Z) and top-toolbar mode/direction buttons always target the current work
// when per-work overrides are supported, even if readerScope was left at scopeGlobal.
func TestReaderShortcutsAndToolbarAlwaysTargetCurrentWork(t *testing.T) {
	t.Run("dir_override_D", func(t *testing.T) {
		h := readerHarness(t, "rtl", 2, row2)
		act(func() { h.a.setMode("ltr") })()
		act(func() { h.a.readerScope = scopeGlobal })()

		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		if h.a.reader.mode != "rtl" || h.a.reader.dir != "rtl" {
			t.Fatalf("D should flip work from ltr to rtl: mode=%q dir=%q", h.a.reader.mode, h.a.reader.dir)
		}
		if h.a.cfg.Reading != "rtl" {
			t.Fatalf("D should not alter global Reading: %q", h.a.cfg.Reading)
		}

		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		if h.a.reader.mode != "ltr" || h.a.reader.dir != "ltr" {
			t.Fatalf("Second D should flip work back to ltr: mode=%q dir=%q", h.a.reader.mode, h.a.reader.dir)
		}
		if h.a.cfg.Reading != "rtl" {
			t.Fatalf("Second D should keep global Reading rtl, got %q", h.a.cfg.Reading)
		}
	})

	t.Run("strip_override_M", func(t *testing.T) {
		h := readerHarness(t, "rtl", 2, row2)
		act(func() { h.a.setMode("strip") })()
		act(func() { h.a.readerScope = scopeGlobal })()

		h.tt.Key(0, ui.KeyM)
		h.tt.Frame()
		if h.a.reader.mode != "rtl" {
			t.Fatalf("M should switch work from strip to rtl: mode=%q", h.a.reader.mode)
		}
		if h.a.cfg.Reading != "rtl" {
			t.Fatalf("M should not alter global Reading: %q", h.a.cfg.Reading)
		}

		h.tt.Key(0, ui.KeyM)
		h.tt.Frame()
		if h.a.reader.mode != "strip" {
			t.Fatalf("Second M should switch work back to strip: mode=%q", h.a.reader.mode)
		}
		if h.a.cfg.Reading != "rtl" {
			t.Fatalf("Second M should keep global Reading rtl, got %q", h.a.cfg.Reading)
		}
	})

	t.Run("fit_override_Z", func(t *testing.T) {
		h := readerHarness(t, "rtl", 2, row2)
		globalFit := h.a.cfg.ReaderFit
		act(func() { h.a.setFit("width") })()
		act(func() { h.a.readerScope = scopeGlobal })()

		h.tt.Key(0, ui.KeyZ)
		h.tt.Frame()
		if h.a.reader.fit != "height" {
			t.Fatalf("Z should cycle work fit from width to height: fit=%q", h.a.reader.fit)
		}
		if h.a.cfg.ReaderFit != globalFit {
			t.Fatalf("Z should not overwrite global ReaderFit: got %q, want %q", h.a.cfg.ReaderFit, globalFit)
		}

		for _, want := range []string{"original", "screen", "width"} {
			h.tt.Key(0, ui.KeyZ)
			h.tt.Frame()
			if h.a.reader.fit != want {
				t.Fatalf("Z cycle expected fit %q, got %q", want, h.a.reader.fit)
			}
			if h.a.cfg.ReaderFit != globalFit {
				t.Fatalf("Z cycle altered global ReaderFit: got %q, want %q", h.a.cfg.ReaderFit, globalFit)
			}
		}
	})

	t.Run("combined_overrides_and_shortcuts", func(t *testing.T) {
		h := readerHarness(t, "rtl", 2, row2)
		globalFit := h.a.cfg.ReaderFit
		act(func() {
			h.a.setMode("ltr")
			h.a.setFit("width")
			h.a.setMode("strip")
			h.a.readerScope = scopeGlobal
		})()

		h.tt.Key(0, ui.KeyM)
		h.tt.Frame()
		if h.a.reader.mode != "ltr" || h.a.cfg.Reading != "rtl" {
			t.Fatalf("M should restore work ltr without changing global: mode=%q global=%q", h.a.reader.mode, h.a.cfg.Reading)
		}

		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		if h.a.reader.mode != "rtl" || h.a.reader.dir != "rtl" || h.a.cfg.Reading != "rtl" {
			t.Fatalf("D should flip work to rtl without changing global: mode=%q dir=%q global=%q", h.a.reader.mode, h.a.reader.dir, h.a.cfg.Reading)
		}

		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		if h.a.reader.mode != "ltr" || h.a.reader.dir != "ltr" || h.a.cfg.Reading != "rtl" {
			t.Fatalf("Second D should flip work back to ltr without changing global: mode=%q dir=%q global=%q", h.a.reader.mode, h.a.reader.dir, h.a.cfg.Reading)
		}

		h.tt.Key(0, ui.KeyM)
		h.tt.Frame()
		if h.a.reader.mode != "strip" || h.a.cfg.Reading != "rtl" {
			t.Fatalf("M should switch work to strip without changing global: mode=%q global=%q", h.a.reader.mode, h.a.cfg.Reading)
		}

		h.tt.Key(0, ui.KeyM)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyZ)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		if h.a.reader.mode != "rtl" || h.a.reader.fit != "height" {
			t.Fatalf("Combined shortcuts should update current work: mode=%q fit=%q", h.a.reader.mode, h.a.reader.fit)
		}
		if h.a.cfg.Reading != "rtl" || h.a.cfg.ReaderFit != globalFit {
			t.Fatalf("Combined shortcuts should keep global config untouched: reading=%q fit=%q", h.a.cfg.Reading, h.a.cfg.ReaderFit)
		}
	})
}

// Without per-work preference storage (!canPerWork), shortcuts
// fall back cleanly to editing the global config.
func TestReaderShortcutsFallbackGlobalWithoutPerWork(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.prefs = nil })()
	if h.a.canPerWork() {
		t.Fatal("Test requires !canPerWork()")
	}

	h.tt.Key(0, ui.KeyD)
	h.tt.Frame()
	if h.a.reader.mode != "ltr" || h.a.cfg.Reading != "ltr" {
		t.Fatalf("D without per-work store should update global Reading to ltr: mode=%q global=%q", h.a.reader.mode, h.a.cfg.Reading)
	}

	h.tt.Key(0, ui.KeyZ)
	h.tt.Frame()
	if h.a.reader.fit != "width" || h.a.cfg.ReaderFit != "width" {
		t.Fatalf("Z without per-work store should update global ReaderFit to width: fit=%q global=%q", h.a.reader.fit, h.a.cfg.ReaderFit)
	}

	h.tt.Key(0, ui.KeyM)
	h.tt.Frame()
	if h.a.reader.mode != "strip" || h.a.cfg.Reading != "strip" {
		t.Fatalf("M without per-work store should update global Reading to strip: mode=%q global=%q", h.a.reader.mode, h.a.cfg.Reading)
	}

	h.tt.Key(0, ui.KeyM)
	h.tt.Frame()
	if h.a.reader.mode != "ltr" || h.a.cfg.Reading != "ltr" {
		t.Fatalf("M back to paged without per-work store should update global Reading to ltr: mode=%q global=%q", h.a.reader.mode, h.a.cfg.Reading)
	}

	h.tt.Key(0, ui.KeyD)
	h.tt.Frame()
	if h.a.reader.mode != "rtl" || h.a.cfg.Reading != "rtl" {
		t.Fatalf("D again without per-work store should update global Reading to rtl: mode=%q global=%q", h.a.reader.mode, h.a.cfg.Reading)
	}
}

func TestSyncReaderPrefsPreservesAnchors(t *testing.T) {
	t.Run("double_page_pin_and_zoom_roundtrip_dir", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 2, 6
		h.a.cfg.Reading = "rtl"
		h.a.cfg.ReaderDouble = true
		h.connect()
		h.openReader("虚构作品 2", row2)
		h.until("reader ready", func() bool { return h.a.screen == screenReader && len(h.a.reader.pages) >= 6 })

		r := h.a.reader
		// Default offset pairs [0], [1,2], [3,4], [5]; pin [2,3] so reflow->show(2) would drift to [1,2].
		act(func() {
			h.a.showSpread(2, []int{2, 3}, 0)
			r.zoomTo(r.viewW/2, r.viewH/2, 2.0)
		})()
		h.tt.Frame()

		wantPin := []int{2, 3}
		if !slices.Equal(r.pin, wantPin) || !slices.Equal(r.spread(), wantPin) || r.zoom != 2.0 {
			t.Fatalf("setup failed: pin=%v spread=%v zoom=%v", r.pin, r.spread(), r.zoom)
		}
		slots := r.slots(r.current())
		if len(slots) != 2 || slots[0].at != r.key(r.pages[3]) || slots[1].at != r.key(r.pages[2]) {
			t.Fatalf("initial RTL slots = %v, want [page4, page3]", slots)
		}

		// Flip RTL -> LTR via D shortcut.
		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		if r.mode != "ltr" || r.dir != "ltr" {
			t.Fatalf("D should switch to ltr: mode=%q dir=%q", r.mode, r.dir)
		}
		if !slices.Equal(r.pin, wantPin) || !slices.Equal(r.spread(), wantPin) {
			t.Fatalf("RTL->LTR cleared pinned spread: pin=%v spread=%v, want %v", r.pin, r.spread(), wantPin)
		}
		if r.zoom != 2.0 {
			t.Fatalf("RTL->LTR reset zoom: got %v, want 2.0", r.zoom)
		}
		slots = r.slots(r.current())
		if len(slots) != 2 || slots[0].at != r.key(r.pages[2]) || slots[1].at != r.key(r.pages[3]) {
			t.Fatalf("LTR slots = %v, want [page3, page4]", slots)
		}
		if r.forward(true) != -1 || r.forward(false) != 1 {
			t.Fatalf("LTR navigation direction not updated: left=%d right=%d", r.forward(true), r.forward(false))
		}

		// Flip LTR -> RTL via D shortcut (strictly reversible).
		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		if r.mode != "rtl" || r.dir != "rtl" {
			t.Fatalf("second D should switch back to rtl: mode=%q dir=%q", r.mode, r.dir)
		}
		if !slices.Equal(r.pin, wantPin) || !slices.Equal(r.spread(), wantPin) {
			t.Fatalf("LTR->RTL cleared pinned spread: pin=%v spread=%v, want %v", r.pin, r.spread(), wantPin)
		}
		if r.zoom != 2.0 {
			t.Fatalf("LTR->RTL reset zoom: got %v, want 2.0", r.zoom)
		}
		slots = r.slots(r.current())
		if len(slots) != 2 || slots[0].at != r.key(r.pages[3]) || slots[1].at != r.key(r.pages[2]) {
			t.Fatalf("restored RTL slots = %v, want [page4, page3]", slots)
		}
		if r.forward(true) != 1 || r.forward(false) != -1 {
			t.Fatalf("RTL navigation direction not restored: left=%d right=%d", r.forward(true), r.forward(false))
		}
	})

	t.Run("split_wide_page_half_and_zoom_roundtrip_dir", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 2, 3
		wideAt(t, h, 1)
		h.a.cfg.Reading = "rtl"
		h.a.cfg.ReaderSplit = true
		h.connect()
		h.openReader("虚构作品 2", row2)
		h.until("wide page loaded", func() bool {
			return h.a.screen == screenReader && len(h.a.reader.pages) >= 2 && h.a.reader.pages[1].image != nil
		})

		r := h.a.reader
		// Advance to page 2 first half, then second half (r.half == 1).
		h.tt.Key(0, ui.KeyPageDown)
		h.until("page 2 first half", func() bool { return r.index == 1 && r.half == 0 })
		h.tt.Key(0, ui.KeyPageDown)
		h.until("page 2 second half", func() bool { return r.index == 1 && r.half == 1 })
		if got := shownColor(t, h, zh.ReaderPageSecondHalf(2)); !halfColorIs(got, splitLeft) {
			t.Fatalf("RTL second half should render left (red) side; got %v", got)
		}
		act(func() { r.zoomTo(r.viewW/2, r.viewH/2, 1.8) })()
		h.tt.Frame()

		// Flip RTL -> LTR: keep r.half == 1 and zoom, redraw second half as right (blue) side.
		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		if r.mode != "ltr" || r.half != 1 || r.index != 1 {
			t.Fatalf("RTL->LTR changed split half: mode=%q index=%d half=%d, want ltr/1/1", r.mode, r.index, r.half)
		}
		if r.zoom != 1.8 {
			t.Fatalf("RTL->LTR reset zoom on split page: got %v, want 1.8", r.zoom)
		}
		if !r.firstHalfLeft() {
			t.Fatalf("LTR should have firstHalfLeft() == true")
		}
		if got := shownColor(t, h, zh.ReaderPageSecondHalf(2)); !halfColorIs(got, splitRight) {
			t.Fatalf("LTR second half should redraw right (blue) side; got %v", got)
		}

		// Flip LTR -> RTL: keep r.half == 1 and zoom, redraw second half back as left (red) side.
		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		if r.mode != "rtl" || r.half != 1 || r.index != 1 {
			t.Fatalf("LTR->RTL changed split half: mode=%q index=%d half=%d, want rtl/1/1", r.mode, r.index, r.half)
		}
		if r.zoom != 1.8 {
			t.Fatalf("LTR->RTL reset zoom on split page: got %v, want 1.8", r.zoom)
		}
		if r.firstHalfLeft() {
			t.Fatalf("RTL should have firstHalfLeft() == false")
		}
		if got := shownColor(t, h, zh.ReaderPageSecondHalf(2)); !halfColorIs(got, splitLeft) {
			t.Fatalf("RTL second half should redraw back to left (red) side; got %v", got)
		}
	})

	t.Run("wide_page_overflow_dir_flip_rehomes_unzoomed_and_preserves_zoomed_pan", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 3
		h.fake.PageWidth, h.fake.PageHeight = 180, 90
		act(func() { h.a.cfg.Reading, h.a.cfg.ReaderFit = "rtl", "height" })()
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("first page loaded", func() bool { return h.a.screen == screenReader && h.a.reader.pages[0].image != nil })
		h.tt.Frame()

		r := h.a.reader
		w, _ := r.shownSize()
		edge := (w - r.viewW) / 2
		if edge <= 0 {
			t.Fatalf("expected horizontal overflow for 180x90 fit=height, got shownW=%v viewW=%v", w, r.viewW)
		}
		if r.zoom != 1 || r.panX != -edge {
			t.Fatalf("initial RTL wide page should start at right leading edge: zoom=%v panX=%v want -%v", r.zoom, r.panX, edge)
		}

		// Unzoomed RTL -> LTR: panX must re-home to the new left leading edge (+edge).
		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		if r.mode != "ltr" || r.zoom != 1 || r.panX != edge {
			t.Fatalf("unzoomed RTL->LTR did not re-home panX: mode=%q zoom=%v panX=%v want %v", r.mode, r.zoom, r.panX, edge)
		}

		// Unzoomed LTR -> RTL: panX must re-home back to the right leading edge (-edge).
		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		if r.mode != "rtl" || r.zoom != 1 || r.panX != -edge {
			t.Fatalf("unzoomed LTR->RTL did not re-home panX: mode=%q zoom=%v panX=%v want -%v", r.mode, r.zoom, r.panX, edge)
		}

		// Zoomed RTL -> LTR: preserve zoom and valid pan instead of re-homing, and clamp out-of-bounds pan.
		act(func() {
			r.zoomTo(r.viewW/2, r.viewH/2, 2.0)
			r.panX, r.panY = 40, 15
			r.clampPan()
		})()
		h.tt.Frame()
		wantX, wantY := r.panX, r.panY
		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		if r.mode != "ltr" || r.zoom != 2.0 || r.panX != wantX || r.panY != wantY {
			t.Fatalf("zoomed RTL->LTR did not preserve zoom/pan: mode=%q zoom=%v pan=(%v,%v) want (2.0, %v, %v)", r.mode, r.zoom, r.panX, r.panY, wantX, wantY)
		}

		// Out-of-bounds pan while zoomed should be clamped on direction flip.
		act(func() { r.panX = 1e6 })()
		h.tt.Key(0, ui.KeyD)
		h.tt.Frame()
		sw, _ := r.shownSize()
		maxX := max(float32(0), (sw-r.viewW)/2)
		if r.mode != "rtl" || r.zoom != 2.0 || r.panX != maxX {
			t.Fatalf("zoomed LTR->RTL did not clamp panX: mode=%q zoom=%v panX=%v want %v", r.mode, r.zoom, r.panX, maxX)
		}
	})

	t.Run("paged_mode_gap_change_preserves_pin_and_zoom", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 2, 6
		h.a.cfg.Reading = "rtl"
		h.a.cfg.ReaderDouble = true
		h.a.cfg.ReaderGap = false
		h.connect()
		h.openReader("虚构作品 2", row2)
		h.until("reader ready", func() bool { return h.a.screen == screenReader && len(h.a.reader.pages) >= 6 })

		r := h.a.reader
		act(func() {
			h.a.showSpread(2, []int{2, 3}, 0)
			r.zoomTo(r.viewW/2, r.viewH/2, 2.0)
		})()
		h.tt.Frame()

		act(func() {
			h.a.editPrefs(func(c *config) { c.ReaderGap = true }, "gap")
		})()
		h.tt.Frame()

		wantPin := []int{2, 3}
		if !r.gap {
			t.Fatalf("ReaderGap should still update r.gap to true in paged mode")
		}
		if !slices.Equal(r.pin, wantPin) || !slices.Equal(r.spread(), wantPin) {
			t.Fatalf("paged ReaderGap change cleared pinned spread: pin=%v spread=%v, want %v", r.pin, r.spread(), wantPin)
		}
		if r.zoom != 2.0 {
			t.Fatalf("paged ReaderGap change reset zoom: got %v, want 2.0", r.zoom)
		}
	})

	t.Run("strip_mode_gap_change_reflows_and_updates_look", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 2, 4
		h.a.cfg.Reading = "strip"
		h.a.cfg.ReaderGap = false
		h.a.cfg.ReaderCrop = true
		h.a.cfg.ReaderSplit = true
		h.connect()
		h.openReader("虚构作品 2", row2)
		h.until("strip reader ready", func() bool {
			return h.a.screen == screenReader && h.a.reader.mode == "strip" && len(h.a.reader.pages) >= 4
		})

		r := h.a.reader
		if r.gap || r.look.crop || r.maySplit() {
			t.Fatalf("seamless strip setup unexpected: gap=%v crop=%v maySplit=%v", r.gap, r.look.crop, r.maySplit())
		}

		act(func() {
			h.a.editPrefs(func(c *config) { c.ReaderGap = true }, "gap")
		})()
		h.tt.Frame()
		if !r.gap || !r.look.crop || !r.maySplit() {
			t.Fatalf("strip ReaderGap=true did not reflow/update look: gap=%v crop=%v maySplit=%v", r.gap, r.look.crop, r.maySplit())
		}

		act(func() {
			h.a.editPrefs(func(c *config) { c.ReaderGap = false }, "gap")
		})()
		h.tt.Frame()
		if r.gap || r.look.crop || r.maySplit() {
			t.Fatalf("strip ReaderGap=false did not reflow/update look: gap=%v crop=%v maySplit=%v", r.gap, r.look.crop, r.maySplit())
		}
	})
}

func TestSyncReaderPrefsBatchChanges(t *testing.T) {
	t.Run("restore_offset_and_split_reflows_cover_without_stale_pin", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 1, 6
		h.fake.PageWidth, h.fake.PageHeight = 100, 160
		h.a.cfg.Reading = "rtl"
		h.a.cfg.ReaderDouble = true
		h.a.cfg.ReaderOffset = "on"
		h.a.cfg.ReaderSplit = false
		h.connect()
		h.openReader("虚构作品 2", row2)
		h.until("reader ready", func() bool {
			return h.a.screen == screenReader && len(h.a.reader.pages) == 6 && h.a.reader.pages[0].image != nil
		})

		r := h.a.reader
		act(func() {
			h.a.setOffsetFirst(false)
			h.a.setSplit(true)
		})()
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{0, 1}) {
			t.Fatalf("initial overridden spread = %v, want [0 1]", got)
		}

		act(h.a.restoreAllPrefs)()
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{0}) {
			t.Fatalf("spread after restoreAllPrefs = %v (pin=%v), want [0]", got, r.pin)
		}
		if r.index != 0 {
			t.Fatalf("index after restoreAllPrefs = %d, want 0", r.index)
		}

		act(func() { h.a.turn(1) })()
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{1, 2}) {
			t.Fatalf("spread after turn(+1) = %v, want [1 2]", got)
		}

		act(func() { h.a.turn(-1) })()
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{0}) {
			t.Fatalf("spread after turn(-1) = %v, want [0]", got)
		}
	})

	t.Run("restore_offset_and_stitch_off_clears_toast_and_reflows", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 1, 6
		h.fake.PageWidth, h.fake.PageHeight = 100, 160
		h.a.cfg.Reading = "rtl"
		h.a.cfg.ReaderDouble = true
		h.a.cfg.ReaderOffset = "on"
		h.a.cfg.ReaderStitch = false
		h.connect()
		h.openReader("虚构作品 2", row2)
		h.until("reader ready", func() bool {
			return h.a.screen == screenReader && len(h.a.reader.pages) == 6 && h.a.reader.pages[0].image != nil
		})

		r := h.a.reader
		act(func() {
			h.a.setOffsetFirst(false)
			h.a.setStitch(true)
			h.a.showStitchToast(stitchToastSoloBefore, 3, 4)
		})()
		h.tt.Frame()
		if r.stitchToast.kind == stitchToastNone {
			t.Fatal("expected active stitchToast before restoreAllPrefs")
		}

		act(h.a.restoreAllPrefs)()
		h.tt.Frame()
		if r.stitchToast.kind != stitchToastNone {
			t.Fatalf("stitchToast not cleared after restoreAllPrefs: %+v", r.stitchToast)
		}
		if r.stitchToasted != nil || r.stitched != nil {
			t.Fatalf("stitch state not cleared after restoreAllPrefs: toasted=%v stitched=%v", r.stitchToasted, r.stitched)
		}
		if got := r.spread(); !slices.Equal(got, []int{0}) {
			t.Fatalf("spread after restoreAllPrefs = %v (pin=%v), want [0]", got, r.pin)
		}
	})

	t.Run("restore_offset_and_stitch_on_triggers_seam_scan", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.a.cacheRoot = t.TempDir()
		h.fake.Chapters, h.fake.Pages = 1, 6
		h.a.cfg.Reading = "rtl"
		h.a.cfg.ReaderDouble = true
		h.a.cfg.ReaderOffset = "on"
		h.a.cfg.ReaderStitch = true

		const halfW, pageH = 160, 240
		s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)
		h.fake.PageImage = func(_, n int) []byte {
			switch n {
			case 2:
				return s1
			case 3:
				return s2
			default:
				return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
			}
		}

		h.connect()
		h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
		act(func() {
			acct := h.a.prefAccount(true)
			rec := acct.Record(acct.Key(2, 0), true)
			rec.Put("offset", prefOff)
			rec.Put("stitch", prefOff)
		})()
		h.openReader("虚构作品 2", row2)
		h.until("reader ready", func() bool {
			return h.a.screen == screenReader && len(h.a.reader.pages) == 6 && h.a.reader.pages[0].image != nil
		})

		r := h.a.reader
		if got := r.spread(); !slices.Equal(got, []int{0, 1}) {
			t.Fatalf("initial overridden spread = %v, want [0 1]", got)
		}
		if r.stitchedAt(2) {
			t.Fatal("seam should not be active while stitch override is off")
		}

		act(h.a.restoreAllPrefs)()
		h.until("seam detected after restoreAllPrefs", func() bool { return r.stitchedAt(2) })
		h.tt.Frame()

		if got := r.spread(); !slices.Equal(got, []int{0}) {
			t.Fatalf("spread after restoreAllPrefs = %v (pin=%v), want [0]", got, r.pin)
		}
		act(func() { h.a.turn(1) })()
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{1}) {
			t.Fatalf("spread after turn(+1) = %v, want [1] before stitched [2 3]", got)
		}
		act(func() { h.a.turn(1) })()
		h.tt.Frame()
		if got := r.spread(); !slices.Equal(got, []int{2, 3}) {
			t.Fatalf("spread after second turn(+1) = %v, want [2 3]", got)
		}
	})

	t.Run("learn_work_applies_offset_split_and_stitch_together", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.a.cacheRoot = t.TempDir()
		h.fake.Chapters, h.fake.Pages = 1, 6
		h.a.cfg.Reading = "rtl"
		h.a.cfg.ReaderDouble = true
		h.a.cfg.ReaderOffset = "off"
		h.a.cfg.ReaderSplit = true
		h.a.cfg.ReaderStitch = false

		const halfW, pageH = 160, 240
		s1, s2 := syntheticSplitSpreadPNG(t, halfW, pageH, 0, 0, true)
		h.fake.PageImage = func(_, n int) []byte {
			switch n {
			case 2:
				return s1
			case 3:
				return s2
			default:
				return syntheticDistinctPagePNG(t, halfW, pageH, n+1)
			}
		}

		h.connect()
		h.openReader("虚构作品 2", row2)
		h.until("reader ready", func() bool {
			return h.a.screen == screenReader && len(h.a.reader.pages) == 6 && h.a.reader.pages[0].image != nil
		})

		r := h.a.reader
		if got := r.spread(); !slices.Equal(got, []int{0, 1}) {
			t.Fatalf("initial spread = %v, want [0 1]", got)
		}

		act(func() {
			rec := h.a.prefAccount(true).Record(readerprefs.WorkKey(11), true)
			rec.Put("offset", prefOn)
			rec.Put("split", prefOff)
			rec.Put("stitch", prefOn)
			d := r.home
			if d == nil {
				d = r.d
			}
			prev := d.work
			d.work = &workDetail{work: backend.Work{ID: 11, MangaIDs: []int{2, 3}}}
			h.a.learnWork(d)
			d.work = prev
		})()
		h.until("seam detected after learnWork", func() bool { return r.stitchedAt(2) })
		h.tt.Frame()

		if got := r.spread(); !slices.Equal(got, []int{0}) {
			t.Fatalf("spread after learnWork = %v (pin=%v), want [0]", got, r.pin)
		}
		if r.cfg.ReaderSplit {
			t.Fatal("ReaderSplit should be off after learnWork")
		}
	})
}

// "Reset all" drops every override at once, so the footer offers it back.
func TestReaderResetAllCanBeUndone(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderSettings())
	h.until("settings open", func() bool { return h.a.reader.setMotion.phase == popOpen })
	h.click(zh.ReaderDoublePage())
	h.until("one override", func() bool { return h.tt.HasText(zh.ReaderWorkOverrides(1)) })
	want := h.a.reader.double()
	h.click(zh.ReaderRestoreAll())
	h.until("overrides dropped", func() bool { return len(h.a.overrideNames()) == 0 && h.tt.HasText(zh.SettingsUndo()) })
	h.tt.Advance(time.Second)
	h.click(zh.SettingsUndo())
	h.until("override back", func() bool { return h.tt.HasText(zh.ReaderWorkOverrides(1)) })
	if h.a.reader.double() != want {
		t.Fatalf("Undo left two-page at %v, want %v", h.a.reader.double(), want)
	}
	// A later edit retires the offer.
	h.click(zh.ReaderRestoreAll())
	h.until("overrides dropped again", func() bool { return h.tt.HasText(zh.SettingsUndo()) })
	h.click(zh.ReaderDoublePage())
	h.until("undo retired", func() bool { return !h.tt.HasText(zh.SettingsUndo()) })
}

// Failures from the panel's own actions must not cover the panel.
func TestReaderToastStaysBesideSettingsPanel(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.Resize(860, 480)
	h.settle()
	h.click(zh.ReaderSettings())
	h.until("settings open", func() bool { return h.a.reader.setMotion.phase == popOpen })
	act(func() { h.a.fail(zh.LibraryLoadingChapters()) })()
	h.until("toast", func() bool { return h.tt.HasText(zh.LibraryLoadingChapters()) })
	for range 10 {
		h.tt.Advance(100 * time.Millisecond)
	}
	toast, ok := h.tt.Find(zh.LibraryLoadingChapters())
	panel, ok2 := h.tt.Find(zh.ReaderSettingsTabs())
	if !ok || !ok2 {
		t.Fatalf("Missing toast or panel: %q", h.tt.Texts())
	}
	if toast.X+toast.W > panel.X {
		t.Fatalf("The toast %+v reaches into the panel at x=%v", toast, panel.X)
	}
}
