package app

import (
	"errors"
	"sync/atomic"
	"testing"
)

func TestAboutOpensDataDirectoryAndReportsError(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.openSettings(zh.SettingsTabAbout())
	var called atomic.Int32
	h.a.shell.openDataDir = func() error { called.Add(1); return errors.New("无法访问（测试）") }
	h.click(zh.SettingsActionOpenFolder())
	h.until("Open failure notice", func() bool { return h.shownText(zh.SettingsDataDirOpenFailed("")) != "" })
	if called.Load() != 1 {
		t.Fatal("The system open action was not called")
	}
	h.a.shell.openDataDir = func() error { called.Add(1); return nil }
	h.tt.Advance(failLife)
	h.until("Failure notice expired", func() bool { return h.failures() == 0 })
	h.click(zh.SettingsActionOpenFolder())
	h.until("retry opening", func() bool { return called.Load() == 2 })
	if n := h.failures(); n != 0 {
		t.Fatalf("Still showing %d failure notices after the retry succeeded", n)
	}
}
