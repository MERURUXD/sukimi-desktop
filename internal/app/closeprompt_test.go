package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func libraryUIHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") && len(h.a.categories) > 1 })
	return h
}

func TestCloseAsksInsideReader(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	f := &fakeShell{}
	f.install(h.a)
	h.a.cfg.OnClose = ""
	if h.a.allowClose() {
		t.Fatal("The window closed before asking what to do")
	}
	h.until("confirmation prompt over the reader", func() bool { return h.tt.HasText(zh.CloseWindowPrompt()) })
	if h.a.screen != screenReader {
		t.Fatal("Asking about the close behavior should not leave the reader")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("Escape dismisses the prompt", func() bool { return h.a.closeAsk == nil && !h.tt.HasText(zh.CloseWindowPrompt()) })
	if h.a.screen != screenReader {
		t.Fatal("Escape on the prompt should not also close the reader")
	}
}

func TestFirstCloseAsksOnceAndRemembers(t *testing.T) {
	h := libraryUIHarness(t)
	f := &fakeShell{}
	f.install(h.a)
	h.a.cfg.OnClose = ""
	if h.a.allowClose() {
		t.Fatal("The window closed before asking what to do")
	}
	h.until("confirmation prompt", func() bool { return h.tt.HasText(zh.CloseWindowPrompt()) })
	h.tt.Key(0, ui.KeyEscape)
	h.until("Escape dismisses without a choice", func() bool { return h.a.closeAsk == nil })
	if h.a.cfg.OnClose != "" || f.hidden != 0 || f.quits != 0 {
		t.Fatal("Esc should leave the window open")
	}
	h.a.allowClose()
	h.until("confirmation opens again", func() bool { return h.tt.HasText(zh.CloseQuitSukimi()) })
	// A close request can recur while confirmation is open (repeated WM_CLOSE on Windows). After cancellation, a new request can prompt again.
	h.a.allowClose()
	h.click(zh.CommonCancel())
	h.until("cancellation", func() bool { return h.a.closeAsk == nil && !h.tt.HasText(zh.CloseWindowPrompt()) })
	h.a.allowClose()
	h.until("confirmation reopens after cancellation", func() bool { return h.tt.HasText(zh.CloseQuitSukimi()) })
	h.click(zh.CloseQuitSukimi())
	h.tt.Frame()
	h.click(zh.AppTrayQuit())
	h.until("exit", func() bool { return f.quits == 1 })
	if h.a.cfg.OnClose != "quit" || loadConfig(filepath.Dir(h.a.cfg.path)).OnClose != "quit" {
		t.Fatal("The chosen close behavior was not remembered")
	}
	if !h.a.allowClose() {
		t.Fatal("Closing the window should not ask again after remembering the quit choice")
	}
}
