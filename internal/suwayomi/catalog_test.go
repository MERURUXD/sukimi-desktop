package suwayomi

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func ptr[T any](v T) *T { return &v }

const catalogTestFilters = `[
	{"__typename":"HeaderFilter","name":"虚构筛选"},
	{"__typename":"TextFilter","name":"标题","textDefault":"默认"},
	{"__typename":"CheckBoxFilter","name":"复选","checkBoxDefault":true},
	{"__typename":"TriStateFilter","name":"三态","triStateDefault":"IGNORE"},
	{"__typename":"SelectFilter","name":"单选","values":["甲","乙"],"selectDefault":0},
	{"__typename":"SortFilter","name":"排序","values":["编号","书名"],"sortDefault":{"index":1,"ascending":false}},
	{"__typename":"SeparatorFilter","name":""},
	{"__typename":"GroupFilter","name":"分组","filters":[
		{"__typename":"TextFilter","name":"组内标题","textDefault":""},
		{"__typename":"GroupFilter","name":"内层","filters":[
			{"__typename":"CheckBoxFilter","name":"内层复选","checkBoxDefault":false},
			{"__typename":"SelectFilter","name":"内层单选","values":["甲","乙"],"selectDefault":0}
		]}
	]}
]`

func catalogTestFields(t *testing.T, filters string) []backend.Field {
	t.Helper()
	var r SourceFiltersResponse
	if err := json.Unmarshal([]byte(`{"source":{"id":"1","filters":`+filters+`}}`), &r); err != nil {
		t.Fatal(err)
	}
	return filterFields(r.Source.Filters, "")
}

func TestFilterFieldsKeysAndDefaults(t *testing.T) {
	two := []backend.Option{{Value: "0", Name: "甲"}, {Value: "1", Name: "乙"}}
	want := []backend.Field{
		{Type: backend.FieldHeader, Name: "虚构筛选"},
		{Key: "1/text", Type: backend.FieldText, Name: "标题", Default: "默认"},
		{Key: "2/toggle", Type: backend.FieldToggle, Name: "复选", Default: "true"},
		{Key: "3/tristate", Type: backend.FieldTristate, Name: "三态", Default: backend.TriIgnore},
		{Key: "4/select", Type: backend.FieldSelect, Name: "单选", Options: two, Default: "0"},
		{Key: "5/sort", Type: backend.FieldSort, Name: "排序", Options: []backend.Option{{Value: "0", Name: "编号"}, {Value: "1", Name: "书名"}}, Default: "1:desc"},
		{Type: backend.FieldSeparator},
		{Type: backend.FieldGroup, Name: "分组", Fields: []backend.Field{
			{Key: "7.0/text", Type: backend.FieldText, Name: "组内标题"},
			{Type: backend.FieldGroup, Name: "内层", Fields: []backend.Field{
				{Key: "7.1.0/toggle", Type: backend.FieldToggle, Name: "内层复选", Default: "false"},
				{Key: "7.1.1/select", Type: backend.FieldSelect, Name: "内层单选", Options: two, Default: "0"},
			}},
		}},
	}
	if got := catalogTestFields(t, catalogTestFilters); !reflect.DeepEqual(got, want) {
		t.Fatalf("Filter model = %+v\nwant %+v", got, want)
	}
	if got := catalogTestFields(t, "[]"); got == nil || len(got) != 0 {
		t.Fatal("A valid empty filter list cannot be distinguished from a missing one")
	}
}

// The query expands four group levels. Deeper groups have nil Fields and must be rejected as unusable, rather than treated as empty groups.
func TestFilterFieldsTooDeepGroupHasNoFields(t *testing.T) {
	leaf := `{"__typename":"TextFilter","name":"末层","textDefault":""}`
	for depth := 1; depth <= 5; depth++ {
		fields := leaf
		for range depth {
			fields = `{"__typename":"GroupFilter","name":"分组","filters":[` + fields + `]}`
		}
		f := catalogTestFields(t, "["+fields+"]")[0]
		for range depth - 1 {
			f = f.Fields[0]
		}
		if expanded := f.Fields != nil; expanded != (depth <= 4) {
			t.Fatalf("Expansion for group at depth %d = %v", depth, expanded)
		}
	}
}

// Wire changes must remain byte-for-byte equivalent to the previous implementation: order by position path, and wrap nested edits in GroupChange.
func TestFilterChangesWirePayload(t *testing.T) {
	got, err := filterChanges(map[string]string{
		"7.1.1/select": "1", "1/text": "修改", "2/toggle": "false", "3/tristate": "exclude", "4/select": "1", "5/sort": "1:desc",
		"7.0/text": "组内", "7.1.0/toggle": "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []FilterChangeInput{
		{Position: 1, TextState: ptr("修改")},
		{Position: 2, CheckBoxState: ptr(false)},
		{Position: 3, TriState: ptr(TriStateExclude)},
		{Position: 4, SelectState: ptr(1)},
		{Position: 5, SortState: &SortSelectionInput{Index: 1, Ascending: false}},
		{Position: 7, GroupChange: &FilterChangeInput{Position: 0, TextState: ptr("组内")}},
		{Position: 7, GroupChange: &FilterChangeInput{Position: 1, GroupChange: &FilterChangeInput{Position: 0, CheckBoxState: ptr(true)}}},
		{Position: 7, GroupChange: &FilterChangeInput{Position: 1, GroupChange: &FilterChangeInput{Position: 1, SelectState: ptr(1)}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Changes = %+v\nwant %+v", got, want)
	}
	// Compare positions numerically, not lexically: 10 follows 2.
	got, _ = filterChanges(map[string]string{"10/text": "后", "2/text": "前"})
	if len(got) != 2 || got[0].Position != 2 || got[1].Position != 10 {
		t.Fatalf("Unexpected position order: %+v", got)
	}
	if got, err := filterChanges(nil); err != nil || got != nil {
		t.Fatal("No changes should be sent when there are no filters")
	}
	for _, bad := range []map[string]string{
		{"1": "无类型"}, {"x/text": "坏路径"}, {"1/toggle": "是"}, {"1/tristate": "IGNORE"}, {"1/select": "甲"},
		{"1/sort": "1"}, {"1/sort": "1:up"}, {"1/group": ""}, {"-1/text": "负数"},
	} {
		_, err := filterChanges(bad)
		if !errors.Is(err, backend.ErrInvalidSourceFilter) {
			t.Errorf("%v returned %v; want ErrInvalidSourceFilter", bad, err)
			continue
		}
		for key, value := range bad {
			if detail := fmt.Sprintf("filter %q has value %q", key, value); !strings.Contains(err.Error(), detail) {
				t.Errorf("diagnostic %q does not contain %q", err, detail)
			}
		}
	}
}
