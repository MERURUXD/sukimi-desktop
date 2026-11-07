package apitest

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

func copySourceConfig(items []map[string]any) []map[string]any {
	b, _ := json.Marshal(items)
	var result []map[string]any
	_ = json.Unmarshal(b, &result)
	if result == nil {
		result = []map[string]any{}
	}
	return result
}

func fakeSourceFilters() []map[string]any {
	return []map[string]any{
		{"__typename": "HeaderFilter", "name": "虚构图源筛选"},
		{"__typename": "TextFilter", "name": "书名包含", "textDefault": ""},
		{"__typename": "CheckBoxFilter", "name": "仅书库", "checkBoxDefault": false},
		{"__typename": "TriStateFilter", "name": "已完结", "triStateDefault": "IGNORE"},
		{"__typename": "SelectFilter", "name": "编号", "values": []string{"全部", "偶数", "奇数"}, "selectDefault": 0},
		{"__typename": "SortFilter", "name": "顺序", "values": []string{"编号"}, "sortDefault": nil},
		{"__typename": "SeparatorFilter", "name": ""},
		{"__typename": "GroupFilter", "name": "更多", "filters": []map[string]any{
			{"__typename": "TextFilter", "name": "另一个关键词", "textDefault": ""},
			{"__typename": "GroupFilter", "name": "编号条件", "filters": []map[string]any{
				{"__typename": "CheckBoxFilter", "name": "三的倍数", "checkBoxDefault": false},
			}},
		}},
	}
}

func fakeSourcePreferences() []map[string]any {
	return []map[string]any{
		{"__typename": "CheckBoxPreference", "key": "hidden", "title": "隐藏项", "visible": false, "enabled": true, "checkDefault": true, "checkValue": nil},
		{"__typename": "CheckBoxPreference", "key": "color", "title": "保留彩图", "summary": "使用彩色页面", "visible": true, "enabled": true, "checkDefault": true, "checkValue": nil},
		{"__typename": "SwitchPreference", "key": "compact", "title": "紧凑页码", "visible": true, "enabled": true, "switchDefault": true, "switchValue": false},
		{"__typename": "EditTextPreference", "key": "domain", "title": "站点域名", "dialogTitle": "修改域名", "dialogMessage": "填写虚构域名", "visible": true, "enabled": true, "textDefault": "https://source.example.test", "textValue": ""},
		{"__typename": "ListPreference", "key": "quality", "title": "图片质量", "summary": "当前为 %s", "visible": true, "enabled": true, "entries": []string{"标准", "高清"}, "entryValues": []string{"std", "hd"}, "listDefault": "hd", "listValue": "retired"},
		{"__typename": "MultiSelectListPreference", "key": "languages", "title": "内容语言", "visible": true, "enabled": true, "entries": []string{"中文", "英文"}, "entryValues": []string{"zh", "en"}, "multiDefault": []string{"zh"}, "multiValue": []string{}},
		{"__typename": "EditTextPreference", "key": "disabled", "title": "不可修改", "visible": true, "enabled": false, "textDefault": "固定值", "textValue": nil},
	}
}

// SetSourceFilters 用虚构结构模拟图源升级，数据会复制到此服务端实例。
func (f *Server) SetSourceFilters(source string, filters []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sourceFilters == nil {
		f.sourceFilters = map[string][]map[string]any{}
	}
	f.sourceFilters[source] = copySourceConfig(filters)
}

// SetSourcePreferences 模拟其他客户端修改图源的共享设置。
func (f *Server) SetSourcePreferences(source string, prefs []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sourcePreferences == nil {
		f.sourcePreferences = map[string][]map[string]any{}
	}
	f.sourcePreferences[source] = copySourceConfig(prefs)
}

func (f *Server) filtersFor(source string) []map[string]any {
	if filters, ok := f.sourceFilters[source]; ok {
		return copySourceConfig(filters)
	}
	if source == "0" {
		return []map[string]any{}
	}
	return copySourceConfig(fakeSourceFilters())
}

func (f *Server) preferencesFor(source string) []map[string]any {
	if f.sourcePreferences == nil {
		f.sourcePreferences = map[string][]map[string]any{}
	}
	if _, ok := f.sourcePreferences[source]; !ok {
		prefs := fakeSourcePreferences()
		if source == "0" {
			prefs = nil
		}
		f.sourcePreferences[source] = copySourceConfig(prefs)
	}
	return f.sourcePreferences[source]
}

func sourceConfigJSON(source string, fields map[string]any) string {
	fields["id"] = source
	b, _ := json.Marshal(fields)
	return string(b)
}

func (f *Server) serveSourceConfig(op string, vars map[string]any) (string, bool) {
	switch op {
	case "SourceFilters", "SourcePreferences":
		id, _ := vars["id"].(string)
		fields := map[string]any{"displayName": "虚构图源 " + id}
		if op == "SourceFilters" {
			fields["filters"] = f.filtersFor(id)
		} else {
			fields["preferences"] = f.preferencesFor(id)
		}
		return `{"source":` + sourceConfigJSON(id, fields) + `}`, true
	case "UpdateSourcePreference":
		if f.failWrites {
			return "!图源设置写入失败（测试）", true
		}
		id, _ := vars["source"].(string)
		prefs := f.preferencesFor(id)
		change, _ := vars["change"].(map[string]any)
		position, ok := change["position"].(float64)
		if !ok || position != float64(int(position)) || int(position) < 0 || int(position) >= len(prefs) {
			return "!图源设置位置无效（测试）", true
		}
		p := prefs[int(position)]
		if p["visible"] != true || p["enabled"] != true {
			return "!图源设置不可修改（测试）", true
		}
		field, current := "", ""
		switch p["__typename"] {
		case "CheckBoxPreference":
			field, current = "checkBoxState", "checkValue"
		case "SwitchPreference":
			field, current = "switchState", "switchValue"
		case "EditTextPreference":
			field, current = "editTextState", "textValue"
		case "ListPreference":
			field, current = "listState", "listValue"
		case "MultiSelectListPreference":
			field, current = "multiSelectState", "multiValue"
		}
		if !singleSourceState(change, field) {
			return "!图源设置值类型无效（测试）", true
		}
		value := change[field]
		valid := false
		switch field {
		case "checkBoxState", "switchState":
			_, valid = value.(bool)
		case "editTextState":
			_, valid = value.(string)
		case "listState":
			v, ok := value.(string)
			valid = ok && configChoice(p["entryValues"], v)
		case "multiSelectState":
			values, ok := value.([]any)
			valid = ok
			for _, v := range values {
				s, ok := v.(string)
				valid = valid && ok && configChoice(p["entryValues"], s)
			}
		}
		if !valid {
			return "!图源设置选项无效（测试）", true
		}
		p[current] = value
		return `{"updateSourcePreference":{"source":` + sourceConfigJSON(id, map[string]any{"preferences": prefs}) + `}}`, true
	}
	return "", false
}

func singleSourceState(change map[string]any, field string) bool {
	if field == "" || change[field] == nil {
		return false
	}
	for k, v := range change {
		if k != "position" && k != field && v != nil {
			return false
		}
	}
	return true
}

func configChoice(raw any, value string) bool {
	values, _ := raw.([]any)
	return slices.Contains(values, any(value))
}

func changeSourceFilter(filters []map[string]any, raw any) error {
	change, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("筛选变更无效（测试）")
	}
	position, ok := change["position"].(float64)
	if !ok || position != float64(int(position)) || position < 0 || int(position) >= len(filters) {
		return fmt.Errorf("筛选位置无效（测试）")
	}
	filter := filters[int(position)]
	field := map[string]string{"TextFilter": "textState", "CheckBoxFilter": "checkBoxState", "TriStateFilter": "triState", "SelectFilter": "selectState", "SortFilter": "sortState", "GroupFilter": "groupChange"}[fmt.Sprint(filter["__typename"])]
	if !singleSourceState(change, field) {
		return fmt.Errorf("筛选变更类型无效（测试）")
	}
	value := change[field]
	valid := false
	switch field {
	case "textState":
		_, valid = value.(string)
	case "checkBoxState":
		_, valid = value.(bool)
	case "triState":
		valid = value == "IGNORE" || value == "INCLUDE" || value == "EXCLUDE"
	case "selectState":
		n, ok := value.(float64)
		values, _ := filter["values"].([]any)
		valid = ok && n == float64(int(n)) && n >= 0 && int(n) < len(values)
	case "sortState":
		v, ok := value.(map[string]any)
		n, nok := v["index"].(float64)
		_, bok := v["ascending"].(bool)
		values, _ := filter["values"].([]any)
		valid = ok && nok && bok && n == float64(int(n)) && n >= 0 && int(n) < len(values)
	case "groupChange":
		return changeSourceFilter(configChildren(filter), value)
	}
	if !valid {
		return fmt.Errorf("筛选值无效（测试）")
	}
	filter["state"] = value
	return nil
}

func configChildren(filter map[string]any) []map[string]any {
	var children []map[string]any
	values, _ := filter["filters"].([]any)
	for _, value := range values {
		if child, ok := value.(map[string]any); ok {
			children = append(children, child)
		}
	}
	return children
}

func (f *Server) sourceFilterPass(id int, filters []map[string]any) bool {
	for _, filter := range filters {
		value, changed := filter["state"]
		switch filter["__typename"] {
		case "GroupFilter":
			if !f.sourceFilterPass(id, configChildren(filter)) {
				return false
			}
		case "TextFilter":
			if !changed {
				value = filter["textDefault"]
			}
			if text, ok := value.(string); ok && !strings.Contains(f.manga(id).Title, text) {
				return false
			}
		case "CheckBoxFilter":
			if !changed {
				value = filter["checkBoxDefault"]
			}
			if value == true && (filter["name"] == "仅书库" && !f.inLibrary(id) || filter["name"] == "三的倍数" && id%3 != 0) {
				return false
			}
		case "TriStateFilter":
			if !changed {
				value = filter["triStateDefault"]
			}
			complete := f.manga(id).Status == "COMPLETED"
			if value == "INCLUDE" && !complete || value == "EXCLUDE" && complete {
				return false
			}
		case "SelectFilter":
			if !changed {
				value = filter["selectDefault"]
			}
			n, _ := value.(float64)
			if n == 1 && id%2 != 0 || n == 2 && id%2 == 0 {
				return false
			}
		}
	}
	return true
}

func sourceFilterSort(filters []map[string]any) (ascending bool, ok bool) {
	for _, filter := range filters {
		if filter["__typename"] == "GroupFilter" {
			if asc, found := sourceFilterSort(configChildren(filter)); found {
				return asc, true
			}
		}
		if filter["__typename"] == "SortFilter" {
			value, changed := filter["state"]
			if !changed {
				value = filter["sortDefault"]
			}
			if v, ok := value.(map[string]any); ok {
				asc, _ := v["ascending"].(bool)
				return asc, true
			}
		}
	}
	return false, false
}
