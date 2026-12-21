package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// Shiki 20+ stores Favorite and Read Later as preset categories. Until shelves
// replace the dedicated entries, they must not show up as ordinary categories.
func TestMarkPresetsStayOutOfCategoryLists(t *testing.T) {
	shelf := map[string]string{marks.ShelfKey: "1"}
	lib := backend.Library{Categories: []backend.Category{
		{ID: 0, Default: true},
		{ID: 1, Name: "特别关心", Preset: backend.PresetFavorite},
		{ID: 2, Name: "稍后再看", Preset: backend.PresetLater},
		{ID: 3, Name: "弃置", Preset: backend.PresetDiscarded, Meta: shelf},
		{ID: 4, Name: "追更"},
	}}
	var names []string
	for _, c := range libraryCategories(lib) {
		names = append(names, c.name)
	}
	if !slices.Equal(names, []string{"", "追更"}) {
		t.Fatalf("library categories = %q", names)
	}
	ids, presets, shelved := splitShelf([]backend.Category{lib.Categories[1], lib.Categories[4], lib.Categories[3]})
	if !slices.Equal(ids, []int{4}) || !slices.Equal(presets, []int{1}) || !shelved {
		t.Fatalf("splitShelf = %v, %v, %v", ids, presets, shelved)
	}
	if c := (managedCategory{category: category{id: 1}, markPreset: isMarkPreset(lib.Categories[1])}); c.editable() {
		t.Fatal("the Favorite preset must not be editable in the category manager")
	}
}
