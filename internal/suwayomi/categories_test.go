package suwayomi

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func categoryFields(t *testing.T, s *Session) []CategoriesFullCategoriesCategoryNodeListNodesCategoryType {
	t.Helper()
	r, err := CategoriesFull(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	return r.Categories.Nodes
}

func TestCategoryManagementRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := librarySession(t, apitest.New("NONE"))
	initial := categoryFields(t, s)
	if len(initial) != 3 || !initial[0].Default || initial[1].Name != "在追" || initial[2].Order != 2 {
		t.Fatal("initial category metadata is incomplete")
	}
	for _, category := range initial {
		if category.Mangas.TotalCount != 1 || category.IncludeInUpdate != IncludeOrExcludeUnset {
			t.Fatal("category count or update rule is incorrect")
		}
	}
	created, err := CreateCategory(ctx, s, "虚构分类")
	if err != nil || created.CreateCategory == nil {
		t.Fatalf("could not create category: %v", err)
	}
	id := created.CreateCategory.Category.Id
	name := "虚构新名称"
	exclude := IncludeOrExcludeExclude
	updated, err := UpdateCategory(ctx, s, id, UpdateCategoryPatchInput{Name: &name, IncludeInUpdate: &exclude})
	if err != nil || updated.UpdateCategory == nil || updated.UpdateCategory.Category.Name != name || updated.UpdateCategory.Category.IncludeInUpdate != exclude {
		t.Fatalf("could not update category: %v", err)
	}
	if _, err = MoveCategory(ctx, s, id, 1); err != nil {
		t.Fatalf("could not move category: %v", err)
	}
	after := categoryFields(t, s)
	if len(after) != 4 || after[1].Id != id || after[1].Order != 1 || after[1].Mangas.TotalCount != 0 || after[1].Name != name {
		t.Fatal("reloading after reorder lost category metadata")
	}
	library, err := Library(ctx, s)
	if err != nil || len(library.Categories.Nodes) != 4 || library.Categories.Nodes[1].Id != id || library.Categories.Nodes[1].Name != name {
		t.Fatalf("library categories and the management list are out of sync: %v", err)
	}
	removed, err := DeleteCategory(ctx, s, id)
	if err != nil || removed.DeleteCategory == nil || removed.DeleteCategory.Category == nil || removed.DeleteCategory.Category.Id != id {
		t.Fatalf("could not delete category: %v", err)
	}
	removed, err = DeleteCategory(ctx, s, id)
	if err != nil || removed.DeleteCategory == nil || removed.DeleteCategory.Category != nil {
		t.Fatalf("repeated delete did not return a valid empty record: %v", err)
	}
}

func TestDeleteCategoryPreservesLibraryAndOtherMemberships(t *testing.T) {
	ctx := context.Background()
	s := librarySession(t, apitest.New("NONE"))
	if _, err := SetLibraryCategories(ctx, s, []int{1}, []int{2}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := AddLibraryManga(ctx, s, 601); err != nil {
		t.Fatal(err)
	}
	if _, err := SetLibraryCategories(ctx, s, []int{601}, []int{2}, []int{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveLibraryMangas(ctx, s, []int{601}); err != nil {
		t.Fatal(err)
	}
	if _, err := DeleteCategory(ctx, s, 2); err != nil {
		t.Fatal(err)
	}
	library := libraryFields(t, s)
	if len(library) != 3 || len(library[1].Categories.Nodes) != 1 || library[1].Categories.Nodes[0].Id != 1 || len(library[2].Categories.Nodes) != 0 || !library[2].User.InLibrary {
		t.Fatal("deleting a category changed the library or removed other category memberships")
	}
	counts := categoryFields(t, s)
	if len(counts) != 2 || counts[0].Mangas.TotalCount != 3 || counts[1].Mangas.TotalCount != 1 {
		t.Fatal("default and remaining category counts are incorrect after deletion")
	}
	readded, err := AddLibraryManga(ctx, s, 601)
	if err != nil || len(readded.UpdateManga.Manga.Categories.Nodes) != 0 {
		t.Fatalf("adding the title back to the library restored a deleted category: %v", err)
	}
	if _, err := SetLibraryCategories(ctx, s, []int{1}, []int{2}, nil); err == nil {
		t.Fatal("a deleted category could still be assigned")
	}
}

func TestCategoryManagementFailuresPreserveData(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	s := librarySession(t, f)
	before, libraryBefore := categoryFields(t, s), libraryFields(t, s)
	f.SetFailWrites(true)
	name := "失败改名"
	if _, err := CreateCategory(ctx, s, "失败新增"); err == nil {
		t.Fatal("failed creation did not return an error")
	}
	if _, err := UpdateCategory(ctx, s, 1, UpdateCategoryPatchInput{Name: &name}); err == nil {
		t.Fatal("failed update did not return an error")
	}
	if _, err := DeleteCategory(ctx, s, 1); err == nil {
		t.Fatal("failed deletion did not return an error")
	}
	if _, err := MoveCategory(ctx, s, 1, 2); err == nil {
		t.Fatal("failed reorder did not return an error")
	}
	if !reflect.DeepEqual(before, categoryFields(t, s)) || !reflect.DeepEqual(libraryBefore, libraryFields(t, s)) {
		t.Fatal("failed writes changed categories or the library")
	}
	f.SetFailWrites(false)
	if _, err := UpdateCategory(ctx, s, 0, UpdateCategoryPatchInput{Name: &name}); err == nil {
		t.Fatal("the default category was modified")
	}
	if _, err := DeleteCategory(ctx, s, 0); err == nil {
		t.Fatal("the default category was deleted")
	}
	if _, err := CreateCategory(ctx, s, "   "); err == nil {
		t.Fatal("empty name was accepted")
	}
	if _, err := UpdateCategory(ctx, s, 1, UpdateCategoryPatchInput{Name: &name}); err != nil {
		t.Fatalf("could not retry after failure: %v", err)
	}
}

func TestCategoryManagementHiddenMetadataAndSparseOrder(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	meta := map[string]string{"sukimi.shelf": "0"}
	f.SetCategories([]apitest.Category{
		{ID: 0, Name: "Default", Default: true},
		{ID: 1, Name: "甲", Order: 10},
		{ID: 8, Name: "不按名称识别", Order: 20, Meta: meta},
		{ID: 2, Name: "乙", Order: 30, IncludeInUpdate: "INCLUDE"},
	})
	delete(meta, "sukimi.shelf")
	s := librarySession(t, f)
	before := categoryFields(t, s)
	if len(before[2].Meta) != 1 || before[2].Meta[0].Key != "sukimi.shelf" || before[3].IncludeInUpdate != IncludeOrExcludeInclude {
		t.Fatal("hidden marker or existing update rule was not retained")
	}
	if _, err := MoveCategory(ctx, s, 2, before[1].Order); err != nil {
		t.Fatal(err)
	}
	var ids []int
	for _, category := range categoryFields(t, s) {
		ids = append(ids, category.Id)
	}
	if !slices.Equal(ids, []int{0, 2, 1, 8}) {
		t.Fatalf("unexpected order after moving across a hidden category: %v", ids)
	}
	other := categoryFields(t, librarySession(t, apitest.New("NONE")))
	if len(other) != 3 || other[1].Name != "在追" {
		t.Fatal("category state leaked into another instance")
	}
}

func TestCategoryManagementAuthenticationRefresh(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	f.ExpireAll()
	categoryFields(t, s)
	f.ExpireAll()
	created, err := CreateCategory(ctx, s, "续期分类")
	if err != nil || created.CreateCategory == nil {
		t.Fatalf("new category was not returned after token refresh: %v", err)
	}
	id, name := created.CreateCategory.Category.Id, "续期改名"
	f.ExpireAll()
	if _, err := UpdateCategory(ctx, s, id, UpdateCategoryPatchInput{Name: &name}); err != nil {
		t.Fatal(err)
	}
	f.ExpireAll()
	if _, err := MoveCategory(ctx, s, id, 1); err != nil {
		t.Fatal(err)
	}
	f.ExpireAll()
	if _, err := DeleteCategory(ctx, s, id); err != nil {
		t.Fatal(err)
	}
	if f.Refreshes() != 5 {
		t.Fatalf("unexpected token refresh count for the category request: %d", f.Refreshes())
	}
}
