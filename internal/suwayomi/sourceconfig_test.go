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
		t.Fatalf("筛选结构载入失败：%v", err)
	}
	want := []string{"HeaderFilter", "TextFilter", "CheckBoxFilter", "TriStateFilter", "SelectFilter", "SortFilter", "SeparatorFilter", "GroupFilter"}
	for i, filter := range r.Source.Filters {
		if filter.GetTypename() == nil || *filter.GetTypename() != want[i] {
			t.Fatalf("第 %d 项筛选类型不符", i)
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
		t.Fatalf("组合筛选没有按路径生效：%v", err)
	}
	filtered, err = FetchSourceManga(ctx, s, "1", FetchSourceMangaTypeSearch, 1, &q, []FilterChangeInput{
		{Position: 7, GroupChange: &FilterChangeInput{Position: 1, GroupChange: &FilterChangeInput{Position: 0, CheckBoxState: sourceConfigPtr(true)}}},
	})
	if err != nil || len(filtered.FetchSourceManga.Mangas) == 0 {
		t.Fatalf("嵌套分组没有结果：%v", err)
	}
	for _, m := range filtered.FetchSourceManga.Mangas {
		if m.Id%3 != 0 {
			t.Fatal("嵌套筛选没有生效")
		}
	}
	defaults, err := FetchSourceManga(ctx, s, "1", FetchSourceMangaTypeSearch, 1, &q, nil)
	if err != nil || len(defaults.FetchSourceManga.Mangas) != apitest.SourcePageSize || defaults.FetchSourceManga.Mangas[0].Id != 1 {
		t.Fatalf("上次筛选污染了默认搜索：%v", err)
	}
	invalid := []FilterChangeInput{{Position: 4, SelectState: sourceConfigPtr(99)}}
	if _, err := FetchSourceManga(ctx, s, "1", FetchSourceMangaTypeSearch, 1, &q, invalid); err == nil {
		t.Fatal("越界选项没有报错")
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
				t.Fatal("筛选分页出现奇数或重复作品")
			}
			ids = append(ids, manga.Id)
		}
		if !r.FetchSourceManga.HasNextPage {
			break
		}
		if page > 3 {
			t.Fatal("筛选分页无法结束")
		}
	}
	if len(ids) != 30 || ids[0] != 658 || ids[len(ids)-1] != 2 || !slices.IsSortedFunc(ids, func(a, b int) int { return b - a }) {
		t.Fatalf("筛选分页顺序错误：%v", ids)
	}
}

func TestSourcePreferencesRoundTripAndIsolation(t *testing.T) {
	ctx := context.Background()
	s := librarySession(t, apitest.New("NONE"))
	before, err := SourcePreferences(ctx, s, "2")
	if err != nil || len(before.Source.Preferences) != 7 {
		t.Fatalf("来源偏好载入失败：%v", err)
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
		t.Fatal("初始空值、假值或默认值没有按接口传递")
	}
	for _, change := range []SourcePreferenceChangeInput{
		{Position: 1, CheckBoxState: sourceConfigPtr(true)},
		{Position: 2, SwitchState: sourceConfigPtr(true)},
		{Position: 3, EditTextState: sourceConfigPtr("https://other.example.test")},
		{Position: 5, MultiSelectState: []string{"en"}},
	} {
		if _, err := UpdateSourcePreference(ctx, s, "1", change); err != nil {
			t.Fatalf("准备待清空的第 %d 项设置失败：%v", change.Position, err)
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
			t.Fatalf("保存偏好第 %d 项失败：%v", change.Position, err)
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
		t.Fatal("假值或空值没有正确保存")
	}
	after, err := SourcePreferences(ctx, s, "2")
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("保存污染了其他来源：%v", err)
	}
	empty, err := SourcePreferences(ctx, s, "0")
	if err != nil || len(empty.Source.Preferences) != 0 {
		t.Fatalf("无设置来源没有返回空列表：%v", err)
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
			t.Fatalf("不合法的第 %d 项设置未被拒绝", change.Position)
		}
	}
	f.SetFailWrites(true)
	if _, err := UpdateSourcePreference(ctx, s, "1", SourcePreferenceChangeInput{Position: 1, CheckBoxState: sourceConfigPtr(false)}); err == nil {
		t.Fatal("写入失败未返回错误")
	}
	after, err := SourcePreferences(ctx, s, "1")
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("失败设置改变了原值：%v", err)
	}
	f.SetFailWrites(false)
	if _, err := UpdateSourcePreference(ctx, s, "1", SourcePreferenceChangeInput{Position: 1, CheckBoxState: sourceConfigPtr(false)}); err != nil {
		t.Fatalf("写入失败后无法重试：%v", err)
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
		t.Fatalf("设置请求没有正常续期：%d", f.Refreshes())
	}
}
