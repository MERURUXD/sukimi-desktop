package main

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

func filterTestPtr[T any](v T) *T { return &v }

func filterTestModel(t *testing.T, fields string) []sourceFilter {
	t.Helper()
	var response api.SourceFiltersResponse
	if err := json.Unmarshal([]byte(`{"source":{"id":"1","filters":`+fields+`}}`), &response); err != nil {
		t.Fatal(err)
	}
	model, err := sourceFilterModel(response.Source.Filters)
	if err != nil {
		t.Fatal(err)
	}
	return model
}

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

func TestSourceFilterChangesAllTypesAndFullPaths(t *testing.T) {
	model := filterTestModel(t, filterTestFields)
	if len(model) != 8 || model[0].kind != sourceFilterHeader || model[6].kind != sourceFilterSeparator || model[7].children[1].children[1].name != "内层单选" {
		t.Fatal("类型、名称或分组位置丢失")
	}
	values := sourceFilterValues{
		"0":     {kind: sourceFilterHeader},
		"1":     {kind: sourceFilterText, text: "修改"},
		"2":     {kind: sourceFilterCheckBox, checked: false},
		"3":     {kind: sourceFilterTriState, tri: api.TriStateExclude},
		"4":     {kind: sourceFilterSelect, index: 1},
		"5":     {kind: sourceFilterSort, sort: &api.SortSelectionInput{Index: 1, Ascending: false}},
		"6":     {kind: sourceFilterSeparator},
		"7.0":   {kind: sourceFilterText, text: "组内"},
		"7.1.0": {kind: sourceFilterCheckBox, checked: true},
		"7.1.1": {kind: sourceFilterSelect, index: 1},
	}
	changes, err := sourceFilterChanges(model, values)
	if err != nil {
		t.Fatal(err)
	}
	want := []api.FilterChangeInput{
		{Position: 1, TextState: filterTestPtr("修改")},
		{Position: 2, CheckBoxState: filterTestPtr(false)},
		{Position: 3, TriState: filterTestPtr(api.TriStateExclude)},
		{Position: 4, SelectState: filterTestPtr(1)},
		{Position: 5, SortState: &api.SortSelectionInput{Index: 1, Ascending: false}},
		{Position: 7, GroupChange: &api.FilterChangeInput{Position: 0, TextState: filterTestPtr("组内")}},
		{Position: 7, GroupChange: &api.FilterChangeInput{Position: 1, GroupChange: &api.FilterChangeInput{Position: 0, CheckBoxState: filterTestPtr(true)}}},
		{Position: 7, GroupChange: &api.FilterChangeInput{Position: 1, GroupChange: &api.FilterChangeInput{Position: 1, SelectState: filterTestPtr(1)}}},
	}
	if !reflect.DeepEqual(changes, want) {
		t.Fatalf("提交条件 %+v，应为 %+v", changes, want)
	}
	delete(values, "0")
	delete(values, "6")
	if got := restoreSourceFilterValues(model, changes); !reflect.DeepEqual(got, values) {
		t.Fatalf("恢复条件 %+v", got)
	}
	*changes[0].TextState = "后来编辑"
	*changes[4].SortState = api.SortSelectionInput{Index: 0, Ascending: true}
	if values["1"].text != "修改" || values["5"].sort.Index != 1 {
		t.Fatal("提交值与草稿共用了可变内存")
	}
}

func TestSourceFilterDefaultsNullAndInvalidValues(t *testing.T) {
	model := filterTestModel(t, filterTestFields)
	values := sourceFilterValues{}
	for i, f := range model {
		values[sourceFilterPath("", i)] = f.initial
	}
	if changes, err := sourceFilterChanges(model, values); err != nil || len(changes) != 0 {
		t.Fatal("默认值也被提交")
	}
	for _, tc := range []struct {
		path  string
		value sourceFilterValue
	}{
		{"1", sourceFilterValue{kind: sourceFilterCheckBox}},
		{"3", sourceFilterValue{kind: sourceFilterTriState, tri: "失效"}},
		{"4", sourceFilterValue{kind: sourceFilterSelect, index: -1}},
		{"4", sourceFilterValue{kind: sourceFilterSelect, index: 2}},
		{"5", sourceFilterValue{kind: sourceFilterSort, sort: &api.SortSelectionInput{Index: 2}}},
		{"5", sourceFilterValue{kind: sourceFilterSort}},
		{"7.9", sourceFilterValue{kind: sourceFilterText, text: "无效路径"}},
	} {
		if changes, err := sourceFilterChanges(model, sourceFilterValues{tc.path: tc.value}); err != nil || len(changes) != 0 {
			t.Errorf("无效值或空排序被提交 %+v", tc)
		}
	}
	model[5].initial.sort = &api.SortSelectionInput{Index: 1, Ascending: true}
	for _, selection := range []*api.SortSelectionInput{nil, {Index: 1, Ascending: true}} {
		if changes, err := sourceFilterChanges(model, sourceFilterValues{"5": {kind: sourceFilterSort, sort: selection}}); err != nil || len(changes) != 0 {
			t.Fatal("恢复默认排序未省略变更")
		}
	}
}

func TestSourceFilterRestorePrunesObsoletePathsAndValues(t *testing.T) {
	model := filterTestModel(t, filterTestFields)
	changes := []api.FilterChangeInput{
		{Position: 1, TextState: filterTestPtr("")},
		{Position: 2, CheckBoxState: filterTestPtr(false)},
		{Position: 3, TriState: filterTestPtr(api.TriState("失效"))},
		{Position: 4, SelectState: filterTestPtr(2)},
		{Position: 5, SortState: &api.SortSelectionInput{Index: -1}},
		{Position: -1, TextState: filterTestPtr("无效")},
		{Position: 99, TextState: filterTestPtr("已删除")},
		{Position: 1, CheckBoxState: filterTestPtr(true)},
		{Position: 7, GroupChange: &api.FilterChangeInput{Position: 1, GroupChange: &api.FilterChangeInput{Position: 99, CheckBoxState: filterTestPtr(true)}}},
		{Position: 7, GroupChange: &api.FilterChangeInput{Position: 0, TextState: filterTestPtr("保留")}},
	}
	want := sourceFilterValues{
		"1":   {kind: sourceFilterText, text: ""},
		"2":   {kind: sourceFilterCheckBox, checked: false},
		"7.0": {kind: sourceFilterText, text: "保留"},
	}
	if got := restoreSourceFilterValues(model, changes); !reflect.DeepEqual(got, want) {
		t.Fatalf("失效条件未剔除 %+v", got)
	}
}

func TestSourceFilterDepthAndEmptyGroups(t *testing.T) {
	leaf := `{"__typename":"TextFilter","name":"末层","textDefault":""}`
	for depth := 0; depth <= 5; depth++ {
		fields := leaf
		for i := 0; i < depth; i++ {
			fields = `{"__typename":"GroupFilter","name":"分组","filters":[` + fields + `]}`
		}
		model := filterTestModel(t, "["+fields+"]")
		_, err := sourceFilterChanges(model, sourceFilterValues{})
		if depth <= 4 && err != nil {
			t.Fatalf("四层以内的分组被拒绝 %d %v", depth, err)
		}
		if depth == 5 && !errors.Is(err, errIncompleteSourceFilters) {
			t.Fatal("末层未展开分组没有明确报错")
		}
	}
	for _, fields := range [][]api.SourceFiltersSourceSourceTypeFiltersFilter{
		{&api.SourceFiltersSourceSourceTypeFiltersGroupFilter{Typename: filterTestPtr("GroupFilter")}},
	} {
		model, err := sourceFilterModel(fields)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sourceFilterChanges(model, nil); !errors.Is(err, errIncompleteSourceFilters) {
			t.Fatal("未载入分组被当作空分组")
		}
	}
	model := filterTestModel(t, `[{"__typename":"GroupFilter","name":"空分组","filters":[]}]`)
	if _, err := sourceFilterChanges(model, nil); err != nil {
		t.Fatal("合法空分组不能应用")
	}
	if got, _ := sourceFilterModel([]api.SourceFiltersSourceSourceTypeFiltersFilter(nil)); got != nil {
		t.Fatal("缺失顶层筛选被转成已知空模型")
	}
	if got := filterTestModel(t, "[]"); got == nil {
		t.Fatal("合法空模型与缺失无法区分")
	}
}

func TestSourceFilterDraftResetCancelAndValidation(t *testing.T) {
	p := &sourcePage{filters: sourceFilterState{loaded: true, model: filterTestModel(t, filterTestFields), applied: []api.FilterChangeInput{
		{Position: 5, SortState: &api.SortSelectionInput{Index: 1, Ascending: true}},
	}}}
	a := &app{}
	a.openSourceFilters(p)
	selection := &api.SortSelectionInput{Index: 0, Ascending: false}
	if err := p.setSourceFilter([]int{5}, sourceFilterValue{kind: sourceFilterSort, sort: selection}); err != nil {
		t.Fatal(err)
	}
	selection.Index = 99
	if p.filters.draft["5"].sort.Index != 0 || p.filters.applied[0].SortState.Index != 1 {
		t.Fatal("编辑草稿修改了应用条件")
	}
	for _, path := range [][]int{nil, {-1}, {99}, {0}, {1, 0}, {7, 99}} {
		if err := p.setSourceFilter(path, sourceFilterValue{kind: sourceFilterText, text: "无效"}); err == nil {
			t.Errorf("无效路径通过 %v", path)
		}
	}
	p.resetSourceFilterDraft()
	if len(p.filters.draft) != 0 || len(p.filters.applied) != 1 {
		t.Fatal("重置草稿改变了已应用条件")
	}
	p.cancelSourceFilters()
	a.openSourceFilters(p)
	if !p.filters.editing || p.filters.draft["5"].sort.Index != 1 {
		t.Fatal("取消后重新打开没恢复应用条件")
	}
	p.filters.draft["5"].sort.Index = 0
	if p.filters.applied[0].SortState.Index != 1 {
		t.Fatal("恢复条件仍与已应用条件共享指针")
	}
	copy := cloneSourceFilterChanges(p.filters.applied)
	copy[0].SortState.Index = 99
	if p.filters.applied[0].SortState.Index != 1 {
		t.Fatal("请求快照未深拷贝")
	}
	p.cancelSourceFilters()
	if err := p.setSourceFilter([]int{1}, sourceFilterValue{kind: sourceFilterText}); err == nil {
		t.Fatal("关闭草稿后仍可编辑")
	}
}
