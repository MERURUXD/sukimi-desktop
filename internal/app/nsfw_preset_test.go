package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// A category-wide NSFW mark on a hidden Favorite or Read Later preset must keep protecting its works.
func TestNSFWCategoryMarkCoversHiddenPresets(t *testing.T) {
	u := apitest.UserID
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(u, marks.NSFWCategoryKey(1)): "1"})
	m := h.a.mangaByID(1)
	if m == nil || h.a.nsfwReason(m) != marks.NSFWCategory {
		t.Fatalf("work 1 should inherit the category mark first: %+v", m)
	}
	// Simulate category 1 being a Shiki preset that splitShelf hides from visible categories.
	m.categories, m.presets = nil, []int{1}
	if got := h.a.nsfwReason(m); got != marks.NSFWCategory {
		t.Fatalf("NSFW reason for a work in a hidden preset = %v; want category", got)
	}
}
