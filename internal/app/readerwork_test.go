package app

import (
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/readerprefs"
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
