package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func bookmarkPickA11yMarks() []bookmarkMark {
	d := func(m time.Month, day int) time.Time { return time.Date(2026, m, day, 9, 0, 0, 0, time.Local) }
	return []bookmarkMark{
		{0, 4, 7, d(12, 24)},
		{1, 2, 3, d(12, 20)},
		{0, 1, 2, d(11, 15)},
		{1, 0, 5, d(10, 8)},
	}
}

func accessButtonsByName(tt *ui.Tester, name string) (out []ui.AccessInfo) {
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == name {
			out = append(out, info)
		}
	}
	return out
}

func bookmarkFocusedAccess(tt *ui.Tester) (ui.AccessInfo, bool) {
	for _, info := range tt.AccessAll() {
		if info.Focused {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func TestBookmarkPickA11yGroupLabels(t *testing.T) {
	titles := []string{"雾港灯塔与远航观测日志长标题回归样例", "山雀与剑"}
	b := newBookmarkHarness(t, titles, bookmarkPickA11yMarks())
	b.tt.Resize(1280, 960)
	b.openBookmarks()
	b.startPicking()

	// By time: 3 month groups (12 月, 11 月, 10 月).
	h := b.a.history
	groups := b.a.buildBookmarkPage(h).groups
	if len(groups) != 3 {
		t.Fatalf("expected 3 month groups, got %d", len(groups))
	}

	if bare := accessButtonsByName(b.tt, zh.DetailSelectAll()); len(bare) != 1 {
		t.Errorf("by-time: expected exactly 1 bare %q button (global bar), got %d", zh.DetailSelectAll(), len(bare))
	}
	for _, g := range groups {
		label := g.label(zh, b.a.now)
		btns := accessButtonsByName(b.tt, zh.GallerySelectGroupAll(label))
		if len(btns) != 1 {
			t.Errorf("by-time: expected 1 button named %q, got %d", zh.GallerySelectGroupAll(label), len(btns))
			continue
		}
		if btns[0].Bounds.H != 28 {
			t.Errorf("by-time: group %q select button height = %.1f, want 28", label, btns[0].Bounds.H)
		}
	}

	// Clicking the first group button updates its accessible name to select-none while keeping visible text short.
	firstMonth := groups[0].label(zh, b.a.now)
	b.click(zh.GallerySelectGroupAll(firstMonth))
	b.settle()
	if got := accessButtonsByName(b.tt, zh.GallerySelectGroupNone(firstMonth)); len(got) != 1 {
		t.Errorf("by-time: expected 1 button named %q after selecting group, got %d", zh.GallerySelectGroupNone(firstMonth), len(got))
	}
	if !b.tt.HasText(zh.DetailSelectNone()) {
		t.Errorf("by-time: expected visible short text %q after selecting group", zh.DetailSelectNone())
	}

	// Switch to by work: 2 work groups (including a long title) and verify scoped names and height invariance.
	act(func() { h.marks.seg = 1 })()
	b.settle()
	groups = b.a.buildBookmarkPage(h).groups
	if len(groups) != 2 {
		t.Fatalf("expected 2 work groups, got %d", len(groups))
	}
	if bare := accessButtonsByName(b.tt, zh.DetailSelectAll()); len(bare) != 1 {
		t.Errorf("by-work: expected exactly 1 bare %q button (global bar), got %d", zh.DetailSelectAll(), len(bare))
	}
	for _, g := range groups {
		label := g.label(zh, b.a.now)
		btns := accessButtonsByName(b.tt, zh.GallerySelectGroupAll(label))
		if len(btns) != 1 {
			t.Errorf("by-work: expected 1 button named %q, got %d", zh.GallerySelectGroupAll(label), len(btns))
			continue
		}
		if btns[0].Bounds.H != 28 {
			t.Errorf("by-work: group %q select button height = %.1f, want 28", label, btns[0].Bounds.H)
		}
	}

	// Verify English locale scoped accessible names.
	b.tt.SetLocale("en")
	b.settle()
	en := locales.In("en")
	if bare := accessButtonsByName(b.tt, en.DetailSelectAll()); len(bare) != 1 {
		t.Errorf("en by-work: expected exactly 1 bare %q button (global bar), got %d", en.DetailSelectAll(), len(bare))
	}
	for _, g := range groups {
		label := g.label(en, b.a.now)
		if btns := accessButtonsByName(b.tt, en.GallerySelectGroupAll(label)); len(btns) != 1 {
			t.Errorf("en by-work: expected 1 button named %q, got %d", en.GallerySelectGroupAll(label), len(btns))
		}
	}
}

func TestBookmarkPickA11yFocusRestore(t *testing.T) {
	t.Run("confirm_back_enter", func(t *testing.T) {
		b := newBookmarkHarness(t, bookmarkTitles, bookmarkPickA11yMarks())
		b.tt.Resize(1280, 820)
		b.openBookmarks()
		b.startPicking(b.key(0, 4, 7))

		if err := b.tt.Focus(zh.GalleryRemove()); err != nil {
			t.Fatal(err)
		}
		b.tt.Key(0, ui.KeyEnter)
		b.settle()
		if !b.stage(pickConfirming)() {
			t.Fatal("expected pickConfirming stage")
		}
		if !b.tt.Focused(zh.SettingsActionBack()) {
			got, ok := bookmarkFocusedAccess(b.tt)
			t.Fatalf("expected %q to be focused in pickConfirming, got ok=%v %+v", zh.SettingsActionBack(), ok, got)
		}

		// Press Enter on "back" to cancel removal.
		b.tt.Key(0, ui.KeyEnter)
		b.settle()
		if !b.stage(pickChoosing)() {
			t.Fatal("expected pickChoosing stage after back Enter")
		}
		if !b.tt.Focused(zh.GalleryRemove()) {
			got, ok := bookmarkFocusedAccess(b.tt)
			t.Errorf("expected focus restored to %q after back Enter, got ok=%v %+v", zh.GalleryRemove(), ok, got)
		}
	})

	t.Run("confirm_esc", func(t *testing.T) {
		b := newBookmarkHarness(t, bookmarkTitles, bookmarkPickA11yMarks())
		b.tt.Resize(1280, 820)
		b.openBookmarks()
		b.startPicking(b.key(0, 4, 7))

		if err := b.tt.Focus(zh.GalleryRemove()); err != nil {
			t.Fatal(err)
		}
		b.tt.Key(0, ui.KeyEnter)
		b.settle()
		if !b.stage(pickConfirming)() {
			t.Fatal("expected pickConfirming stage")
		}

		// Press Esc to cancel removal.
		b.tt.Key(0, ui.KeyEscape)
		b.settle()
		if !b.stage(pickChoosing)() {
			t.Fatal("expected pickChoosing stage after Esc")
		}
		if !b.tt.Focused(zh.GalleryRemove()) {
			got, ok := bookmarkFocusedAccess(b.tt)
			t.Errorf("expected focus restored to %q after Esc, got ok=%v %+v", zh.GalleryRemove(), ok, got)
		}
	})

	t.Run("selection_exit", func(t *testing.T) {
		b := newBookmarkHarness(t, bookmarkTitles, bookmarkPickA11yMarks())
		b.tt.Resize(1280, 820)
		b.openBookmarks()
		b.startPicking(b.key(0, 4, 7))

		if err := b.tt.Focus(zh.LibraryExitSelection()); err != nil {
			t.Fatal(err)
		}
		b.tt.Key(0, ui.KeyEnter)
		b.settle()
		if b.a.history.marks.pick != nil {
			t.Fatal("expected picking to end")
		}
		if !b.tt.Focused(zh.LibraryMultiSelect()) {
			got, ok := bookmarkFocusedAccess(b.tt)
			t.Errorf("expected focus restored to %q after selectionExit, got ok=%v %+v", zh.LibraryMultiSelect(), ok, got)
		}
		if !b.a.history.marks.pickBtn.FocusVisible() {
			t.Errorf("expected FocusVisible on %q after keyboard selectionExit", zh.LibraryMultiSelect())
		}
	})

	t.Run("remove_complete", func(t *testing.T) {
		b := newBookmarkHarness(t, bookmarkTitles, bookmarkPickA11yMarks())
		b.tt.Resize(1280, 820)
		b.openBookmarks()
		b.startPicking(b.key(0, 4, 7))

		if err := b.tt.Focus(zh.GalleryRemove()); err != nil {
			t.Fatal(err)
		}
		b.tt.Key(0, ui.KeyEnter)
		b.settle()
		if !b.stage(pickConfirming)() {
			t.Fatal("expected pickConfirming stage")
		}
		if err := b.tt.Focus(zh.GalleryRemoveConfirm(1)); err != nil {
			t.Fatal(err)
		}
		b.tt.Key(0, ui.KeyEnter)
		b.until("removal complete", func() bool { return b.a.history.marks.pick == nil })
		b.settle()
		if !b.tt.Focused(zh.LibraryMultiSelect()) {
			got, ok := bookmarkFocusedAccess(b.tt)
			t.Errorf("expected focus restored to %q after removal complete, got ok=%v %+v", zh.LibraryMultiSelect(), ok, got)
		}
		if !b.a.history.marks.pickBtn.FocusVisible() {
			t.Errorf("expected FocusVisible on %q after keyboard removal complete", zh.LibraryMultiSelect())
		}
	})

	t.Run("mouse_click_no_steal", func(t *testing.T) {
		b := newBookmarkHarness(t, bookmarkTitles, bookmarkPickA11yMarks())
		b.tt.Resize(1280, 820)
		b.openBookmarks()
		b.startPicking(b.key(0, 4, 7))

		// Mouse click "remove" -> "back": should not steal focus onto "remove".
		b.click(zh.GalleryRemove())
		b.settle()
		b.click(zh.SettingsActionBack())
		b.settle()
		if !b.stage(pickChoosing)() {
			t.Fatal("expected pickChoosing after clicking back")
		}
		if b.tt.Focused(zh.GalleryRemove()) {
			t.Errorf("mouse click on back should not steal focus onto %q", zh.GalleryRemove())
		}

		// Mouse click selectionExit: should not steal focus onto bookmarkPickButton.
		b.click(zh.LibraryExitSelection())
		b.settle()
		if b.a.history.marks.pick != nil {
			t.Fatal("expected picking to end after clicking exit")
		}
		if b.tt.Focused(zh.LibraryMultiSelect()) {
			t.Errorf("mouse click on exit should not steal focus onto %q", zh.LibraryMultiSelect())
		}
	})

	t.Run("remove_failed_pick_removed", func(t *testing.T) {
		b := newBookmarkHarness(t, bookmarkTitles, bookmarkPickA11yMarks())
		b.tt.Resize(1280, 820)
		b.openBookmarks()
		b.startPicking(b.key(0, 4, 7), b.key(0, 1, 2))

		b.mu.Lock()
		b.deny = b.chs[0][1]
		b.mu.Unlock()

		if err := b.tt.Focus(zh.GalleryRemove()); err != nil {
			t.Fatal(err)
		}
		b.tt.Key(0, ui.KeyEnter)
		b.settle()
		if !b.stage(pickConfirming)() {
			t.Fatal("expected pickConfirming stage")
		}
		if err := b.tt.Focus(zh.GalleryRemoveConfirm(2)); err != nil {
			t.Fatal(err)
		}
		b.tt.Key(0, ui.KeyEnter)
		b.until("partial removal", b.stage(pickRemoved))
		b.settle()

		p := b.a.history.marks.pick
		if p == nil {
			t.Fatal("expected pick state to remain active in pickRemoved")
		}
		if p.restoreFocus {
			t.Errorf("expected p.restoreFocus to be consumed on entering pickRemoved")
		}
		if !b.tt.Focused(zh.CommonRetry()) {
			got, ok := bookmarkFocusedAccess(b.tt)
			t.Errorf("expected focus restored to %q in pickRemoved, got ok=%v %+v", zh.CommonRetry(), ok, got)
		}
		if !p.retryBtn.FocusVisible() {
			t.Errorf("expected FocusVisible on %q in pickRemoved", zh.CommonRetry())
		}

		// Retrying via keyboard should re-arm restoreFocus and return focus to bookmarkPickButton on success.
		b.mu.Lock()
		b.deny = 0
		b.mu.Unlock()
		b.until("reload", func() bool { g := b.a.bookmarkGallery; return !g.stale && g.state == bookmarkGalleryReady })
		b.settle()
		b.tt.Key(0, ui.KeyEnter)
		b.until("retry removal complete", func() bool { return b.a.history.marks.pick == nil })
		b.settle()
		if !b.tt.Focused(zh.LibraryMultiSelect()) {
			got, ok := bookmarkFocusedAccess(b.tt)
			t.Errorf("expected focus restored to %q after keyboard retry complete, got ok=%v %+v", zh.LibraryMultiSelect(), ok, got)
		}
		if !b.a.history.marks.pickBtn.FocusVisible() {
			t.Errorf("expected FocusVisible on %q after keyboard retry complete", zh.LibraryMultiSelect())
		}
	})

	t.Run("remove_all_fallback_focus", func(t *testing.T) {
		marks := bookmarkPickA11yMarks()[:2]
		b := newBookmarkHarness(t, bookmarkTitles, marks)
		b.tt.Resize(1280, 820)
		b.openBookmarks()
		b.startPicking(b.key(0, 4, 7), b.key(1, 2, 3))

		if err := b.tt.Focus(zh.GalleryRemove()); err != nil {
			t.Fatal(err)
		}
		b.tt.Key(0, ui.KeyEnter)
		b.settle()
		if !b.stage(pickConfirming)() {
			t.Fatal("expected pickConfirming stage")
		}
		if err := b.tt.Focus(zh.GalleryRemoveConfirm(2)); err != nil {
			t.Fatal(err)
		}
		b.tt.Key(0, ui.KeyEnter)
		b.until("all bookmarks removed", func() bool { return b.a.history.marks.pick == nil })
		b.settle()

		h := b.a.history
		if groups := b.a.buildBookmarkPage(h).groups; len(groups) != 0 {
			t.Fatalf("expected 0 bookmark groups after removing all, got %d", len(groups))
		}
		if h.marks.focusPickBtn {
			t.Errorf("expected focusPickBtn flag to be cleared when pickBtn is disabled")
		}
		got, ok := bookmarkFocusedAccess(b.tt)
		if !ok {
			t.Fatalf("expected fallback focus on header control when pickBtn is disabled, got <none>")
		}
		wantArrange := zh.SettingsPickerAria(zh.GalleryArrange(), zh.GalleryByTime())
		if !b.tt.Focused(wantArrange) {
			t.Errorf("expected fallback focus on %q, got %+v", wantArrange, got)
		}
		if !h.marks.arrangeBtn.FocusVisible() {
			t.Errorf("expected FocusVisible on fallback header control %q", wantArrange)
		}
	})
}
