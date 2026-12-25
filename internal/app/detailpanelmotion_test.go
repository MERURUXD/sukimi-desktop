package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDetailPanelOrigins(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.settle()
	fc, cu, tc := h.a.buildForecastCell(d, zh), h.a.buildCatchUpCell(d, zh), h.a.buildTimelineCell(d, zh)
	for _, tc := range []struct {
		button, title string
		open          *bool
	}{
		{stripCellAria(zh, fc.label, fc.value, fc.sub), zh.DetailForecastNextLabel(), &d.forecastSheet},
		{zh.DetailCatchUpButtonAria(formatEstShort(zh, cu.dur), cu.unread), zh.DetailCatchUpTitle(), &d.catchUpSheet},
		{stripCellAria(zh, zh.DetailTimelineLabel(), tc.value, tc.sub), zh.DetailTimelineLabel(), &d.timelineSheet},
		{zh.DetailForecastAccessible(zh.DetailBookmarksLabel(), zh.DetailBookmarksCount(1)), zh.DetailBookmarksLabel(), &d.bookmarksSheet},
	} {
		source, ok := h.tt.Find(tc.button)
		if !ok {
			t.Fatalf("missing trigger %s", tc.button)
		}
		h.click(tc.button)
		if !*tc.open || d.strip.origin.open != tc.open {
			t.Fatalf("incorrect anchor for %s", tc.title)
		}
		early, ok := h.tt.AccessByRole(ui.RoleDialog, tc.title)
		if !ok {
			t.Fatalf("missing dialog %s", tc.title)
		}
		h.tt.Advance(time.Second)
		end, ok := h.tt.AccessByRole(ui.RoleDialog, tc.title)
		if !ok || early.Bounds.H >= end.Bounds.H || early.Bounds.H < source.H-1 {
			t.Errorf("%s: expected growth from %v, got %v -> %v", tc.title, source, early.Bounds, end.Bounds)
		}
		h.tt.Key(0, ui.KeyEscape)
		h.settle()
		if d.anyInfoSheet() || h.a.detail != d {
			t.Fatalf("Escape didn't return from %s", tc.title)
		}
	}
}

func TestDetailPanelReverseDuringEntry(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.settle()
	name := zh.DetailForecastAccessible(zh.DetailBookmarksLabel(), zh.DetailBookmarksCount(1))
	h.click(name)
	h.tt.Advance(50 * time.Millisecond)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.click(name)
	h.settle()
	if !d.bookmarksSheet || !h.tt.HasText(zh.DetailBookmarksPageLabel(4)) {
		t.Fatal("bookmark panel did not reopen")
	}
	h.click(zh.DetailBookmarksClose())
	h.settle()
	if d.anyInfoSheet() {
		t.Fatal("bookmark panel did not close")
	}
}

func TestDetailPanelReducedMotion(t *testing.T) {
	h, d, _ := setupDetailInfoA11yFixture(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	h.tt.Resize(860, 760)
	h.settle()
	h.click(zh.DetailForecastAccessible(zh.DetailBookmarksLabel(), zh.DetailBookmarksCount(1)))
	first, ok := h.tt.AccessByRole(ui.RoleDialog, zh.DetailBookmarksLabel())
	if !ok || !d.bookmarksSheet {
		t.Fatal("bookmarks did not open")
	}
	h.tt.Advance(time.Second)
	end, ok := h.tt.AccessByRole(ui.RoleDialog, zh.DetailBookmarksLabel())
	if !ok || first.Bounds != end.Bounds {
		t.Fatalf("reduced motion moved the panel: %v -> %v", first.Bounds, end.Bounds)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if d.anyInfoSheet() {
		t.Fatal("Escape did not close the panel")
	}
}
