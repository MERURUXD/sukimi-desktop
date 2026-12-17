package suwayomi

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func sourceConfigPtr[T any](v T) *T { return &v }

func TestSourceFiltersDecodeAndSearch(t *testing.T) {
	ctx := context.Background()
	s := librarySession(t, apitest.New("NONE"))
	r, err := SourceFilters(ctx, s, "1")
	if err != nil || r.Source.Id != "1" || len(r.Source.Filters) != 8 {
		t.Fatalf("could not load filter definition: %v", err)
	}
	want := []string{"HeaderFilter", "TextFilter", "CheckBoxFilter", "TriStateFilter", "SelectFilter", "SortFilter", "SeparatorFilter", "GroupFilter"}
	for i, filter := range r.Source.Filters {
		if filter.GetTypename() == nil || *filter.GetTypename() != want[i] {
			t.Fatalf("filter %d has an unexpected type", i)
		}
	}
	q := ""
	changes := []FilterChangeInput{
		{Position: 2, CheckBoxState: sourceConfigPtr(true)},
		{Position: 4, SelectState: sourceConfigPtr(1)},
		{Position: 7, GroupChange: &FilterChangeInput{Position: 0, TextState: sourceConfigPtr("2")}},
	}
	filtered, err := FetchSourceManga(ctx, s, "1", FetchSourceMangaTypeSearch, 1, &q, changes)
	if err != nil || len(filtered.FetchSourceManga.Mangas) != 1 || filtered.FetchSourceManga.Mangas[0].Id != 2 {
		t.Fatalf("combined filters did not apply by path: %v", err)
	}
	filtered, err = FetchSourceManga(ctx, s, "1", FetchSourceMangaTypeSearch, 1, &q, []FilterChangeInput{
		{Position: 7, GroupChange: &FilterChangeInput{Position: 1, GroupChange: &FilterChangeInput{Position: 0, CheckBoxState: sourceConfigPtr(true)}}},
	})
	if err != nil || len(filtered.FetchSourceManga.Mangas) == 0 {
		t.Fatalf("nested group returned no results: %v", err)
	}
	for _, m := range filtered.FetchSourceManga.Mangas {
		if m.Id%3 != 0 {
			t.Fatal("nested filter did not apply")
		}
	}
	defaults, err := FetchSourceManga(ctx, s, "1", FetchSourceMangaTypeSearch, 1, &q, nil)
	if err != nil || len(defaults.FetchSourceManga.Mangas) != apitest.SourcePageSize || defaults.FetchSourceManga.Mangas[0].Id != 1 {
		t.Fatalf("previous filter affected default search results: %v", err)
	}
	invalid := []FilterChangeInput{{Position: 4, SelectState: sourceConfigPtr(99)}}
	if _, err := FetchSourceManga(ctx, s, "1", FetchSourceMangaTypeSearch, 1, &q, invalid); err == nil {
		t.Fatal("out-of-range option did not return an error")
	}
}

func TestSourceFiltersPaginationAndSort(t *testing.T) {
	ctx := context.Background()
	s := librarySession(t, apitest.New("NONE"))
	q := "虚构作品"
	filters := []FilterChangeInput{
		{Position: 4, SelectState: sourceConfigPtr(1)},
		{Position: 5, SortState: &SortSelectionInput{Index: 0, Ascending: false}},
	}
	var ids []int
	for page := 1; ; page++ {
		r, err := FetchSourceManga(ctx, s, "1", FetchSourceMangaTypeSearch, page, &q, filters)
		if err != nil {
			t.Fatal(err)
		}
		for _, manga := range r.FetchSourceManga.Mangas {
			if manga.Id%2 != 0 || slices.Contains(ids, manga.Id) {
				t.Fatal("filtered pagination returned odd-numbered or duplicate manga")
			}
			ids = append(ids, manga.Id)
		}
		if !r.FetchSourceManga.HasNextPage {
			break
		}
		if page > 3 {
			t.Fatal("filtered pagination never terminated")
		}
	}
	if len(ids) != 30 || ids[0] != 658 || ids[len(ids)-1] != 2 || !slices.IsSortedFunc(ids, func(a, b int) int { return b - a }) {
		t.Fatalf("incorrect filtered page order: %v", ids)
	}
}

func TestSourcePreferencesRoundTripAndIsolation(t *testing.T) {
	ctx := context.Background()
	s := librarySession(t, apitest.New("NONE"))
	before, err := SourcePreferences(ctx, s, "2")
	if err != nil || len(before.Source.Preferences) != 7 {
		t.Fatalf("could not load source preferences: %v", err)
	}
	initialCheck := before.Source.Preferences[1].(interface {
		GetCheckValue() *bool
		GetCheckDefault() bool
	})
	initialSwitch := before.Source.Preferences[2].(interface {
		GetSwitchValue() *bool
		GetSwitchDefault() bool
	})
	if initialCheck.GetCheckValue() != nil || !initialCheck.GetCheckDefault() || initialSwitch.GetSwitchValue() == nil || *initialSwitch.GetSwitchValue() || !initialSwitch.GetSwitchDefault() {
		t.Fatal("the API did not preserve initial empty, false or default values")
	}
	for _, change := range []SourcePreferenceChangeInput{
		{Position: 1, CheckBoxState: sourceConfigPtr(true)},
		{Position: 2, SwitchState: sourceConfigPtr(true)},
		{Position: 3, EditTextState: sourceConfigPtr("https://other.example.test")},
		{Position: 5, MultiSelectState: []string{"en"}},
	} {
		if _, err := UpdateSourcePreference(ctx, s, "1", change); err != nil {
			t.Fatalf("could not prepare setting %d for clearing: %v", change.Position, err)
		}
	}
	changes := []SourcePreferenceChangeInput{
		{Position: 1, CheckBoxState: sourceConfigPtr(false)},
		{Position: 2, SwitchState: sourceConfigPtr(false)},
		{Position: 3, EditTextState: sourceConfigPtr("")},
		{Position: 4, ListState: sourceConfigPtr("std")},
		{Position: 5, MultiSelectState: []string{}},
	}
	for _, change := range changes {
		r, err := UpdateSourcePreference(ctx, s, "1", change)
		if err != nil || r.UpdateSourcePreference == nil || r.UpdateSourcePreference.Source.Id != "1" {
			t.Fatalf("could not save preference %d: %v", change.Position, err)
		}
	}
	r, err := SourcePreferences(ctx, s, "1")
	if err != nil {
		t.Fatal(err)
	}
	check := r.Source.Preferences[1].(interface{ GetCheckValue() *bool }).GetCheckValue()
	switchValue := r.Source.Preferences[2].(interface{ GetSwitchValue() *bool }).GetSwitchValue()
	text := r.Source.Preferences[3].(interface{ GetTextValue() *string }).GetTextValue()
	list := r.Source.Preferences[4].(interface{ GetListValue() *string }).GetListValue()
	multi := r.Source.Preferences[5].(interface{ GetMultiValue() []string }).GetMultiValue()
	if check == nil || *check || switchValue == nil || *switchValue || text == nil || *text != "" || list == nil || *list != "std" || multi == nil || len(multi) != 0 {
		t.Fatal("false or empty value was not saved correctly")
	}
	after, err := SourcePreferences(ctx, s, "2")
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("saving affected another source: %v", err)
	}
	empty, err := SourcePreferences(ctx, s, "0")
	if err != nil || len(empty.Source.Preferences) != 0 {
		t.Fatalf("source without settings did not return an empty list: %v", err)
	}
}

func TestSourcePreferencesRejectInvalidWithoutChanges(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	s := librarySession(t, f)
	before, err := SourcePreferences(ctx, s, "1")
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []SourcePreferenceChangeInput{
		{Position: 0, CheckBoxState: sourceConfigPtr(false)},
		{Position: 6, EditTextState: sourceConfigPtr("不可写")},
		{Position: 3, SwitchState: sourceConfigPtr(true)},
		{Position: 4, ListState: sourceConfigPtr("不存在")},
		{Position: 5, MultiSelectState: []string{"不存在"}},
		{Position: 1, CheckBoxState: sourceConfigPtr(false), SwitchState: sourceConfigPtr(true)},
	} {
		if _, err := UpdateSourcePreference(ctx, s, "1", change); err == nil {
			t.Fatalf("invalid setting %d was not rejected", change.Position)
		}
	}
	f.SetFailWrites(true)
	if _, err := UpdateSourcePreference(ctx, s, "1", SourcePreferenceChangeInput{Position: 1, CheckBoxState: sourceConfigPtr(false)}); err == nil {
		t.Fatal("failed write did not return an error")
	}
	after, err := SourcePreferences(ctx, s, "1")
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("failed settings write changed the original value: %v", err)
	}
	f.SetFailWrites(false)
	if _, err := UpdateSourcePreference(ctx, s, "1", SourcePreferenceChangeInput{Position: 1, CheckBoxState: sourceConfigPtr(false)}); err != nil {
		t.Fatalf("could not retry after the failed write: %v", err)
	}
}

func TestSourceConfigAuthenticationRefresh(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	f.ExpireAll()
	if _, err := SourceFilters(ctx, s, "1"); err != nil {
		t.Fatal(err)
	}
	f.ExpireAll()
	if _, err := SourcePreferences(ctx, s, "1"); err != nil {
		t.Fatal(err)
	}
	f.ExpireAll()
	if _, err := UpdateSourcePreference(ctx, s, "1", SourcePreferenceChangeInput{Position: 1, CheckBoxState: sourceConfigPtr(false)}); err != nil {
		t.Fatal(err)
	}
	if f.Refreshes() != 3 {
		t.Fatalf("unexpected token refresh count for settings request: %d", f.Refreshes())
	}
}
