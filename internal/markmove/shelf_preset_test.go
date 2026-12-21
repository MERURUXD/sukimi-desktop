package markmove

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Shiki restores a legacy shelf category into its discarded preset, so the
// destination holds the shelf state under another name.
func TestMakeKeepsShelfRestoredIntoDiscardedPreset(t *testing.T) {
	from, to := suwayomi(), shiki()
	from.Marks = nil
	from.Categories = []backend.Category{{ID: 0, Default: true}, {ID: 3, Name: "搁置箱", Meta: map[string]string{"sukimi.shelf": "1"}}}
	to.Categories = []backend.Category{{ID: 0, Default: true}, {ID: 8, Name: "弃置", Meta: map[string]string{"sukimi.shelf": "1"}}}
	p := Make(from, to, nil)
	if p.Unmatched != 0 || p.Kept != 1 || len(p.Shelve) != 0 {
		t.Fatalf("The discarded preset should keep the legacy shelf state: %+v", p)
	}
	to.Categories = []backend.Category{{ID: 0, Default: true}, {ID: 8, Name: "弃置"}}
	if p := Make(from, to, nil); p.Unmatched != 1 || p.Kept != 0 {
		t.Fatalf("Without a shelf on the destination the category stays unmatched: %+v", p)
	}
}
