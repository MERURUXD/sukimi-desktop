package app

import (
	"errors"
	"maps"
	"reflect"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func filterTestModel(t *testing.T, fields []backend.Field) []sourceFilter {
	t.Helper()
	model, err := sourceFilterModel(fields)
	if err != nil {
		t.Fatal(err)
	}
	return model
}

// filterTestFields and filterTestDomain represent the same fake filters: the first is the fake server's GraphQL form, the other the domain model produced by the Suwayomi implementation.
const filterTestFields = `[
	{"__typename":"HeaderFilter","name":"虚构筛选"},
	{"__typename":"TextFilter","name":"标题","textDefault":"默认"},
	{"__typename":"CheckBoxFilter","name":"复选","checkBoxDefault":true},
	{"__typename":"TriStateFilter","name":"三态","triStateDefault":"IGNORE"},
	{"__typename":"SelectFilter","name":"单选","values":["甲","乙"],"selectDefault":0},
	{"__typename":"SortFilter","name":"排序","values":["编号","书名"],"sortDefault":null},
	{"__typename":"SeparatorFilter","name":""},
	{"__typename":"GroupFilter","name":"分组","filters":[
		{"__typename":"TextFilter","name":"组内标题","textDefault":""},
		{"__typename":"GroupFilter","name":"内层","filters":[
			{"__typename":"CheckBoxFilter","name":"内层复选","checkBoxDefault":false},
			{"__typename":"SelectFilter","name":"内层单选","values":["甲","乙"],"selectDefault":0}
		]}
	]}
]`

func filterTestDomain() []backend.Field {
	two := []backend.Option{{Value: "0", Name: "甲"}, {Value: "1", Name: "乙"}}
	return []backend.Field{
		{Type: backend.FieldHeader, Name: "虚构筛选"},
		{Key: "1/text", Type: backend.FieldText, Name: "标题", Default: "默认"},
		{Key: "2/toggle", Type: backend.FieldToggle, Name: "复选", Default: "true"},
		{Key: "3/tristate", Type: backend.FieldTristate, Name: "三态", Default: backend.TriIgnore},
		{Key: "4/select", Type: backend.FieldSelect, Name: "单选", Options: two, Default: "0"},
		{Key: "5/sort", Type: backend.FieldSort, Name: "排序", Options: []backend.Option{{Value: "0", Name: "编号"}, {Value: "1", Name: "书名"}}},
		{Type: backend.FieldSeparator},
		{Type: backend.FieldGroup, Name: "分组", Fields: []backend.Field{
			{Key: "7.0/text", Type: backend.FieldText, Name: "组内标题"},
			{Type: backend.FieldGroup, Name: "内层", Fields: []backend.Field{
				{Key: "7.1.0/toggle", Type: backend.FieldToggle, Name: "内层复选", Default: "false"},
				{Key: "7.1.1/select", Type: backend.FieldSelect, Name: "内层单选", Options: two, Default: "0"},
			}},
		}},
	}
}

func TestSourceFilterChangesAllTypesAndFullPaths(t *testing.T) {
	model := filterTestModel(t, filterTestDomain())
	if len(model) != 8 || model[0].kind != sourceFilterHeader || model[6].kind != sourceFilterSeparator || model[7].children[1].children[1].name != "内层单选" {
		t.Fatal("Filter type, name, or position in its group was lost")
	}
	values := sourceFilterValues{
		"0":     {kind: sourceFilterHeader},
		"1":     {kind: sourceFilterText, text: "修改"},
		"2":     {kind: sourceFilterCheckBox, checked: false},
		"3":     {kind: sourceFilterTriState, tri: backend.TriExclude},
		"4":     {kind: sourceFilterSelect, index: 1},
		"5":     {kind: sourceFilterSort, sort: &sourceSort{Index: 1, Ascending: false}},
		"6":     {kind: sourceFilterSeparator},
		"7.0":   {kind: sourceFilterText, text: "组内"},
		"7.1.0": {kind: sourceFilterCheckBox, checked: true},
		"7.1.1": {kind: sourceFilterSelect, index: 1},
	}
	changes, err := sourceFilterChanges(model, values)
	if err != nil {
		t.Fatal(err)
	}
	// Use the same fixture values as internal/suwayomi's TestFilterChangesWirePayload. Together, they verify the outgoing payload matches the original verbatim.
	want := map[string]string{
		"1/text": "修改", "2/toggle": "false", "3/tristate": "exclude", "4/select": "1", "5/sort": "1:desc",
		"7.0/text": "组内", "7.1.0/toggle": "true", "7.1.1/select": "1",
	}
	if !reflect.DeepEqual(changes, want) {
		t.Fatalf("Submitted filters = %+v, want %+v", changes, want)
	}
	delete(values, "0")
	delete(values, "6")
	if got := restoreSourceFilterValues(model, changes); !reflect.DeepEqual(got, values) {
		t.Fatalf("Unexpected restored filters: %+v", got)
	}
}

func TestSourceFilterDefaultsNullAndInvalidValues(t *testing.T) {
	model := filterTestModel(t, filterTestDomain())
	values := sourceFilterValues{}
	for i, f := range model {
		values[sourceFilterPath("", i)] = f.initial
	}
	if changes, err := sourceFilterChanges(model, values); err != nil || len(changes) != 0 {
		t.Fatal("Default values were submitted")
	}
	for _, tc := range []struct {
		path  string
		value sourceFilterValue
	}{
		{"1", sourceFilterValue{kind: sourceFilterCheckBox}},
		{"3", sourceFilterValue{kind: sourceFilterTriState, tri: "失效"}},
		{"4", sourceFilterValue{kind: sourceFilterSelect, index: -1}},
		{"4", sourceFilterValue{kind: sourceFilterSelect, index: 2}},
		{"5", sourceFilterValue{kind: sourceFilterSort, sort: &sourceSort{Index: 2}}},
		{"5", sourceFilterValue{kind: sourceFilterSort}},
		{"7.9", sourceFilterValue{kind: sourceFilterText, text: "无效路径"}},
	} {
		if changes, err := sourceFilterChanges(model, sourceFilterValues{tc.path: tc.value}); err != nil || len(changes) != 0 {
			t.Errorf("Invalid value or empty sort was submitted: %+v", tc)
		}
	}
	fields := filterTestDomain()
	fields[5].Default = "1:asc"
	model = filterTestModel(t, fields)
	for _, selection := range []*sourceSort{nil, {Index: 1, Ascending: true}} {
		if changes, err := sourceFilterChanges(model, sourceFilterValues{"5": {kind: sourceFilterSort, sort: selection}}); err != nil || len(changes) != 0 {
			t.Fatal("Restoring the default sort did not omit the change")
		}
	}
}

func TestSourceFilterRestorePrunesObsoletePathsAndValues(t *testing.T) {
	model := filterTestModel(t, filterTestDomain())
	applied := map[string]string{
		"1/text":        "",
		"2/toggle":      "false",
		"3/tristate":    "失效",
		"4/select":      "2",
		"5/sort":        "9:asc",
		"99/text":       "已删除",
		"1/toggle":      "true",
		"7.1.99/toggle": "true",
		"7.0/text":      "保留",
	}
	want := sourceFilterValues{
		"1":   {kind: sourceFilterText, text: ""},
		"2":   {kind: sourceFilterCheckBox, checked: false},
		"7.0": {kind: sourceFilterText, text: "保留"},
	}
	if got := restoreSourceFilterValues(model, applied); !reflect.DeepEqual(got, want) {
		t.Fatalf("Obsolete filters were not pruned: %+v", got)
	}
}

func TestSourceFilterModelTypesAndGroups(t *testing.T) {
	for _, tc := range []struct {
		typ  string
		kind browseErrorKind
	}{{"", browseErrSourceFiltersMissingType}, {"FancyFilter", browseErrSourceFiltersUnsupported}} {
		_, err := sourceFilterModel([]backend.Field{{Type: tc.typ}})
		if !errors.Is(err, newBrowseError(tc.kind)) {
			t.Errorf("Type %q reported %v", tc.typ, err)
		}
	}
	model := filterTestModel(t, []backend.Field{{Type: backend.FieldGroup, Name: "没展开"}})
	if _, err := sourceFilterChanges(model, nil); !errors.Is(err, errIncompleteSourceFilters) {
		t.Fatal("Unloaded group was treated as an empty group")
	}
	model = filterTestModel(t, []backend.Field{{Type: backend.FieldGroup, Name: "空分组", Fields: []backend.Field{}}})
	if _, err := sourceFilterChanges(model, nil); err != nil {
		t.Fatal("Valid empty group could not be applied")
	}
	if got, _ := sourceFilterModel(nil); got != nil {
		t.Fatal("Missing top-level filters were converted to a known-empty model")
	}
	if got := filterTestModel(t, []backend.Field{}); got == nil {
		t.Fatal("Valid empty model could not be distinguished from a missing model")
	}
}

func TestSourceFilterDraftResetCancelAndValidation(t *testing.T) {
	p := &sourcePage{filters: sourceFilterState{loaded: true, model: filterTestModel(t, filterTestDomain()), applied: map[string]string{"5/sort": "1:asc"}}}
	a := &app{}
	a.openSourceFilters(p)
	selection := &sourceSort{Index: 0, Ascending: false}
	if err := p.setSourceFilter([]int{5}, sourceFilterValue{kind: sourceFilterSort, sort: selection}); err != nil {
		t.Fatal(err)
	}
	selection.Index = 99
	if p.filters.draft["5"].sort.Index != 0 || p.filters.applied["5/sort"] != "1:asc" {
		t.Fatal("Editing the draft changed applied filters")
	}
	for _, path := range [][]int{nil, {-1}, {99}, {0}, {1, 0}, {7, 99}} {
		if err := p.setSourceFilter(path, sourceFilterValue{kind: sourceFilterText, text: "无效"}); err == nil {
			t.Errorf("Invalid path passed validation: %v", path)
		}
	}
	p.resetSourceFilterDraft()
	if len(p.filters.draft) != 0 || len(p.filters.applied) != 1 {
		t.Fatal("Resetting the draft changed applied filters")
	}
	p.cancelSourceFilters()
	a.openSourceFilters(p)
	if !p.filters.editing || p.filters.draft["5"].sort.Index != 1 {
		t.Fatal("Reopening after cancellation did not restore applied filters")
	}
	applied := maps.Clone(p.filters.applied)
	p.filters.draft["5"].sort.Index = 0
	if !maps.Equal(p.filters.applied, applied) {
		t.Fatal("Restored filters still share memory with applied filters")
	}
	p.cancelSourceFilters()
	if err := p.setSourceFilter([]int{1}, sourceFilterValue{kind: sourceFilterText}); err == nil {
		t.Fatal("Draft could still be edited after closing")
	}
}
