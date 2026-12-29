package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// confirmDissolve clicks the confirmation's own button, which shares its name with the page's title.
func confirmDissolve(t *testing.T, h *harness) {
	t.Helper()
	hint, ok := h.tt.Find(zh.WorkDissolveHint())
	if !ok {
		t.Fatalf("no dissolve confirmation: %q", h.tt.Texts())
	}
	for _, el := range h.tt.AccessAll() {
		if el.Name == zh.WorkDissolve() && el.Bounds.Y > hint.Y {
			h.tt.ClickAt(el.Bounds.Center())
			return
		}
	}
	t.Fatalf("no dissolve button under the explanation: %q", h.tt.Texts())
}

// workNavHarness opens the source panel of a work with two sources.
func workNavHarness(t *testing.T) *unifiedHarness {
	t.Helper()
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 3)},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 3)},
	))
	u.openSources()
	return u
}

// A level of the source panel leads back by its own button or Escape, returns the focus to what opened it, and needs no Cancel.
func TestWorkSourcesPagesLeadBack(t *testing.T) {
	heavyTest(t)
	u := workNavHarness(t)
	w := u.a.detail.work
	if _, ok := u.tt.Find(zh.WorkBack()); ok {
		t.Fatal("the source list has nowhere to go back to")
	}
	for _, page := range []struct {
		opener string
		mode   workSheetMode
	}{
		{zh.WorkLinkMore(), workSheetLink},
		{zh.WorkDissolve(), workSheetDissolve},
	} {
		for _, leave := range []func(){
			func() { u.click(zh.WorkBack()) },
			func() { u.tt.Key(0, ui.KeyEscape) },
		} {
			u.click(page.opener)
			u.until("page opened", func() bool { return w.mode == page.mode && u.tt.HasText(zh.WorkBack()) })
			u.settle()
			if u.tt.HasText(zh.CommonCancel()) {
				t.Fatalf("%q still has a Cancel beside its back button", page.opener)
			}
			leave()
			u.until("back on the list", func() bool { return w.open && w.mode == workSheetSources })
			u.until("the opener has the focus again", func() bool { return u.tt.Focused(page.opener) })
			u.settle()
		}
	}
	u.tt.Key(0, ui.KeyEscape)
	u.until("Escape closes the list", func() bool { return !w.open })
}

// The second click of a double click on "dissolve" must not land on the confirmation that replaces it.
func TestWorkDissolveIgnoresTheRepeatClick(t *testing.T) {
	heavyTest(t)
	u := workNavHarness(t)
	w := u.a.detail.work
	u.click(zh.WorkDissolve())
	u.until("confirmation", func() bool { return u.tt.HasText(zh.WorkDissolveHint()) })
	confirmDissolve(t, u.harness)
	u.tt.Frame()
	if w.writing || w.mode != workSheetDissolve {
		t.Fatal("an immediate second click dissolved the group")
	}
	u.tt.Advance(repeatClickTime)
	confirmDissolve(t, u.harness)
	u.until("dissolved after a deliberate click", func() bool { return w.work.ID == 0 && !w.writing && !w.loading })
}

// Opened by something else straight onto a level, Escape dismisses the panel; the back button still reaches the list.
func TestWorkSourceChoiceRaisedDirectlyClosesOnEscape(t *testing.T) {
	heavyTest(t)
	u := workNavHarness(t)
	w := u.a.detail.work
	raise := func() {
		u.tt.Key(0, ui.KeyEscape)
		u.until("closed", func() bool { return !w.open })
		u.post(act(func() { w.open, w.mode = true, workSheetChooseRead }))
		u.until("source choice", func() bool { return u.tt.HasText(zh.WorkLastReadUnavailable()) })
		u.settle()
	}
	raise()
	u.tt.Key(0, ui.KeyEscape)
	u.until("Escape closes it", func() bool { return !w.open })
	u.post(act(func() { w.open, w.mode = true, workSheetChooseRead }))
	u.until("source choice", func() bool { return u.tt.HasText(zh.WorkLastReadUnavailable()) })
	u.settle()
	u.click(zh.WorkBack())
	u.until("back shows the list", func() bool { return w.open && w.mode == workSheetSources })
}
