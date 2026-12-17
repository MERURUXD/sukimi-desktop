package app

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func sourcePreferencesHarness(t *testing.T, setup func(*apitest.Server)) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	if setup != nil {
		setup(h.fake)
	}
	h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	h.a.openSourcePreferences("1")
	h.until("图源设置载入", func() bool { return h.a.sourcePrefs.state.loaded })
	return h
}

func sourcePreferenceFind(t *testing.T, p *sourcePreferences, key string) *sourcePreference {
	t.Helper()
	for i := range p.items {
		if p.items[i].key == key {
			return &p.items[i]
		}
	}
	t.Fatalf("找不到虚构图源设置 %q", key)
	return nil
}

func sourcePreferenceDone(h *harness) {
	h.t.Helper()
	h.until("图源设置写入结束", func() bool { return !h.a.sourcePrefs.writing })
}

func TestSourcePreferencesLoadPreservesOrderAndValues(t *testing.T) {
	h := sourcePreferencesHarness(t, nil)
	p := h.a.sourcePrefs
	var keys []string
	for i, row := range p.items {
		keys = append(keys, row.key)
		if row.position != i {
			t.Fatal("设置位置未保留完整服务端列表顺序")
		}
	}
	if !slices.Equal(keys, []string{"hidden", "color", "compact", "domain", "quality", "languages", "disabled"}) {
		t.Fatal("隐藏项丢失或服务端列表顺序改变")
	}
	if sourcePreferenceFind(t, p, "hidden").visible || sourcePreferenceFind(t, p, "disabled").enabled {
		t.Fatal("隐藏和禁用状态没有保留")
	}
	for key, expected := range map[string]sourcePreferenceValue{
		"color": sourcePreferenceBool(true), "compact": sourcePreferenceBool(false),
		"domain": sourcePreferenceText(""), "quality": sourcePreferenceText("retired"),
		"disabled": sourcePreferenceText("固定值"),
	} {
		if sourcePreferenceFind(t, p, key).value != expected {
			t.Fatalf("设置 %s 没有使用当前值或空值回退错误", key)
		}
	}
	if values := sourcePreferenceFind(t, p, "languages").value.(sourcePreferenceMulti); len(values) != 0 {
		t.Fatal("空多选列表退回了默认值")
	}
	quality := sourcePreferenceFind(t, p, "quality")
	if !slices.Contains(quality.choices(), sourcePreferenceOption{"retired", "retired"}) {
		t.Fatal("旧单选值无法展示")
	}
	domain := sourcePreferenceFind(t, p, "domain")
	if domain.draft != "" || p.title == "" {
		t.Fatal("标题、文本草稿或对话提示未保留")
	}
	h.a.openSourcePreferences("0")
	h.until("空图源设置", func() bool { return h.a.sourcePrefs.state.loaded })
	if len(h.a.sourcePrefs.items) != 0 {
		t.Fatal("合法空设置列表没有清空上一个图源")
	}
}

func TestSourcePreferencesNullCurrentUsesDefaults(t *testing.T) {
	h := sourcePreferencesHarness(t, func(f *apitest.Server) {
		f.SetSourcePreferences("1", []map[string]any{
			{"__typename": "CheckBoxPreference", "key": "check", "visible": true, "enabled": true, "checkDefault": true},
			{"__typename": "SwitchPreference", "key": "switch", "visible": true, "enabled": true, "switchDefault": true},
			{"__typename": "EditTextPreference", "key": "text", "visible": true, "enabled": true, "textDefault": "默认文本"},
			{"__typename": "ListPreference", "key": "list", "visible": true, "enabled": true, "listDefault": "std", "entries": []string{}, "entryValues": []string{"std"}},
			{"__typename": "MultiSelectListPreference", "key": "multi", "visible": true, "enabled": true, "multiDefault": []string{"zh"}, "entries": []string{"中文"}, "entryValues": []string{"zh"}},
		})
	})
	p := h.a.sourcePrefs
	for key, expected := range map[string]sourcePreferenceValue{
		"check": sourcePreferenceBool(true), "switch": sourcePreferenceBool(true),
		"text": sourcePreferenceText("默认文本"), "list": sourcePreferenceText("std"),
	} {
		if sourcePreferenceFind(t, p, key).value != expected {
			t.Fatalf("设置 %s 未使用默认值", key)
		}
	}
	if !slices.Equal(sourcePreferenceFind(t, p, "multi").value.(sourcePreferenceMulti), []string{"zh"}) {
		t.Fatal("多选设置未使用默认值")
	}
	if options := sourcePreferenceFind(t, p, "list").choices(); len(options) != 1 || options[0].label != "std" {
		t.Fatal("选项缺少标签时未回退为选项值")
	}
}

func TestSourcePreferencesSaveFiveTypesAndExplicitTextCommit(t *testing.T) {
	h := sourcePreferencesHarness(t, nil)
	p := h.a.sourcePrefs
	for _, test := range []struct {
		key   string
		value sourcePreferenceValue
	}{
		{"color", sourcePreferenceBool(true)}, {"color", sourcePreferenceBool(false)},
		{"compact", sourcePreferenceBool(true)}, {"compact", sourcePreferenceBool(false)},
		{"quality", sourcePreferenceText("hd")}, {"languages", sourcePreferenceMulti{"en"}},
		{"languages", sourcePreferenceMulti{}},
	} {
		row := sourcePreferenceFind(t, p, test.key)
		if err := h.a.saveSourcePreference(row.position, test.value); err != nil {
			t.Fatalf("设置 %s 无法保存", test.key)
		}
		sourcePreferenceDone(h)
		if p.actionStatus.text(zh) != zh.BrowseSourcePreferencesSaved() {
			t.Fatalf("设置 %s 保存失败", test.key)
		}
		got := sourcePreferenceFind(t, p, test.key).value
		if multi, ok := test.value.(sourcePreferenceMulti); ok {
			if !slices.Equal(got.(sourcePreferenceMulti), multi) {
				t.Fatal("保存后多选值未按服务端确认结果同步")
			}
		} else if got != test.value {
			t.Fatalf("设置 %s 保存后未同步确认值", test.key)
		}
	}
	position := sourcePreferenceFind(t, p, "domain").position
	count := h.fake.Requests("UpdateSourcePreference")
	for _, draft := range []string{"虚", "虚构域名"} {
		if err := h.a.editSourcePreferenceText(position, draft); err != nil {
			t.Fatal("不能修改文本草稿")
		}
	}
	if h.fake.Requests("UpdateSourcePreference") != count || sourcePreferenceFind(t, p, "domain").value != sourcePreferenceText("") {
		t.Fatal("编辑文本时写入了服务端或覆盖了确认值")
	}
	if err := h.a.commitSourcePreferenceText(position); err != nil {
		t.Fatal("文本无法显式保存")
	}
	sourcePreferenceDone(h)
	if row := sourcePreferenceFind(t, p, "domain"); row.value != sourcePreferenceText("虚构域名") || row.draft != "虚构域名" {
		t.Fatal("文本保存后未同步确认值")
	}
	if err := h.a.editSourcePreferenceText(position, ""); err != nil {
		t.Fatal("不能清空文本草稿")
	}
	if err := h.a.commitSourcePreferenceText(position); err != nil {
		t.Fatal("不能提交空串")
	}
	sourcePreferenceDone(h)
	if sourcePreferenceFind(t, p, "domain").value != sourcePreferenceText("") {
		t.Fatal("空串保存后退回默认文本")
	}
	count = h.fake.Requests("UpdateSourcePreference")
	if err := h.a.commitSourcePreferenceText(position); err != nil || h.fake.Requests("UpdateSourcePreference") != count {
		t.Fatal("未修改的文本发出了重复写入")
	}
	h.a.loadSourcePreferences()
	h.until("重新读取已保存偏好", func() bool { return p.state.loaded })
	if sourcePreferenceFind(t, p, "color").value != sourcePreferenceBool(false) || sourcePreferenceFind(t, p, "domain").value != sourcePreferenceText("") {
		t.Fatal("写入未按完整服务端位置保存")
	}
}

func TestSourcePreferencesRejectInvalidWrites(t *testing.T) {
	h := sourcePreferencesHarness(t, nil)
	p := h.a.sourcePrefs
	for _, test := range []struct {
		key   string
		value sourcePreferenceValue
	}{
		{"hidden", sourcePreferenceBool(false)}, {"disabled", sourcePreferenceText("修改")},
		{"color", sourcePreferenceText("false")}, {"compact", sourcePreferenceMulti{}},
		{"quality", sourcePreferenceText("retired")}, {"quality", sourcePreferenceText("不存在")},
		{"quality", sourcePreferenceBool(true)}, {"languages", sourcePreferenceMulti{"不存在"}},
		{"languages", sourcePreferenceText("zh")}, {"domain", sourcePreferenceText("直接保存")}, {"color", nil},
	} {
		if err := h.a.saveSourcePreference(sourcePreferenceFind(t, p, test.key).position, test.value); err == nil {
			t.Fatalf("设置 %s 接受了无效写入", test.key)
		}
	}
	for _, position := range []int{-1, len(p.items)} {
		if h.a.saveSourcePreference(position, sourcePreferenceBool(true)) == nil || h.a.editSourcePreferenceText(position, "修改") == nil || h.a.commitSourcePreferenceText(position) == nil {
			t.Fatal("无效位置未被拒绝")
		}
	}
	for _, key := range []string{"hidden", "disabled", "compact"} {
		position := sourcePreferenceFind(t, p, key).position
		if h.a.editSourcePreferenceText(position, "修改") == nil || h.a.commitSourcePreferenceText(position) == nil {
			t.Fatal("不可编辑或非文本项接受了文本操作")
		}
	}
	if h.fake.Requests("UpdateSourcePreference") != 0 {
		t.Fatal("无效写入抵达服务端")
	}
}

func TestSourcePreferencesOtherSavePreservesTextDraft(t *testing.T) {
	h := sourcePreferencesHarness(t, nil)
	p := h.a.sourcePrefs
	position := sourcePreferenceFind(t, p, "domain").position
	if h.a.editSourcePreferenceText(position, "未提交文本") != nil {
		t.Fatal("不能编辑文本草稿")
	}
	var textWrites atomic.Int32
	extensionProxy(h, func(op string, vars map[string]any, _ http.ResponseWriter) bool {
		if op == "UpdateSourcePreference" && vars["change"].(map[string]any)["editTextState"] != nil {
			textWrites.Add(1)
		}
		return false
	})
	if h.a.saveSourcePreference(sourcePreferenceFind(t, p, "compact").position, sourcePreferenceBool(true)) != nil {
		t.Fatal("不能保存开关")
	}
	sourcePreferenceDone(h)
	if row := sourcePreferenceFind(t, p, "domain"); row.draft != "未提交文本" || row.value != sourcePreferenceText("") || textWrites.Load() != 0 {
		t.Fatal("保存开关丢失了文本草稿或自动保存了文本")
	}
	h.fake.SetFailWrites(true)
	if h.a.commitSourcePreferenceText(position) != nil {
		t.Fatal("不能发起文本保存")
	}
	sourcePreferenceDone(h)
	if row := sourcePreferenceFind(t, p, "domain"); row.draft != "未提交文本" || row.value != sourcePreferenceText("") || !strings.Contains(p.actionStatus.text(zh), zh.BrowseSourcePreferencesSaveFailed()) {
		t.Fatal("失败后丢失草稿、覆盖确认值或没有重试反馈")
	}
	h.fake.SetFailWrites(false)
	if h.a.commitSourcePreferenceText(position) != nil {
		t.Fatal("不能重试文本保存")
	}
	sourcePreferenceDone(h)
	if row := sourcePreferenceFind(t, p, "domain"); row.value != sourcePreferenceText("未提交文本") || row.draft != "未提交文本" || p.actionStatus.text(zh) != zh.BrowseSourcePreferencesSaved() {
		t.Fatal("重试后未同步文本确认值")
	}
}

func TestSourcePreferencesSaveUsesFullServerResponse(t *testing.T) {
	prefs := []map[string]any{
		{"__typename": "CheckBoxPreference", "key": "check", "visible": true, "enabled": true, "checkDefault": false, "checkValue": false},
		{"__typename": "EditTextPreference", "key": "text", "visible": true, "enabled": true, "textValue": "原确认值"},
	}
	h := sourcePreferencesHarness(t, func(f *apitest.Server) { f.SetSourcePreferences("1", prefs) })
	if h.a.editSourcePreferenceText(1, "旧草稿") != nil {
		t.Fatal("不能编辑草稿")
	}
	prefs[0]["enabled"] = false
	prefs[1]["textValue"] = "服务端更新值"
	prefs[1]["visible"] = false
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op != "UpdateSourcePreference" {
			return false
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"updateSourcePreference": map[string]any{"source": map[string]any{"id": "1", "preferences": prefs}}}})
		return true
	})
	if h.a.saveSourcePreference(0, sourcePreferenceBool(true)) != nil {
		t.Fatal("不能发起设置保存")
	}
	sourcePreferenceDone(h)
	p := h.a.sourcePrefs
	if p.actionStatus.text(zh) != zh.BrowseSourcePreferencesSaved() || p.items[0].enabled || p.items[0].value != sourcePreferenceBool(false) || p.items[1].visible || p.items[1].value != sourcePreferenceText("服务端更新值") || p.items[1].draft != "服务端更新值" {
		t.Fatal("未采用服务端完整响应，或确认值变化后仍保留旧草稿")
	}
}

func TestSourcePreferencesBadSaveKeepsConfirmedValueAndCanRetry(t *testing.T) {
	for _, response := range []string{
		"HTTP", `{"data":null}`, `{"data":{"updateSourcePreference":null}}`,
		`{"data":{"updateSourcePreference":{"source":null}}}`,
		`{"data":{"updateSourcePreference":{"source":{"id":"2","preferences":[]}}}}`,
		`{"data":{"updateSourcePreference":{"source":{"id":"1","preferences":[]}}}}`,
		`{"data":{"updateSourcePreference":{"source":{"id":"1","preferences":[null]}}}}`,
		`{"errors":[{"message":"虚构失败"}],"data":null}`,
	} {
		t.Run(response, func(t *testing.T) {
			h := sourcePreferencesHarness(t, nil)
			var fail atomic.Bool
			fail.Store(true)
			extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
				if op != "UpdateSourcePreference" || !fail.Load() {
					return false
				}
				if response == "HTTP" {
					http.Error(w, "虚构失败", http.StatusBadGateway)
				} else {
					_, _ = io.WriteString(w, response)
				}
				return true
			})
			p := h.a.sourcePrefs
			position := sourcePreferenceFind(t, p, "color").position
			if h.a.saveSourcePreference(position, sourcePreferenceBool(false)) != nil {
				t.Fatal("不能发起保存")
			}
			sourcePreferenceDone(h)
			if sourcePreferenceFind(t, p, "color").value != sourcePreferenceBool(true) || !strings.Contains(p.actionStatus.text(zh), zh.BrowseSourcePreferencesSaveFailed()) {
				t.Fatal("坏响应覆盖了确认值或被当作成功")
			}
			fail.Store(false)
			if h.a.saveSourcePreference(position, sourcePreferenceBool(false)) != nil {
				t.Fatal("不能重试保存")
			}
			sourcePreferenceDone(h)
			if sourcePreferenceFind(t, p, "color").value != sourcePreferenceBool(false) || p.actionStatus.text(zh) != zh.BrowseSourcePreferencesSaved() {
				t.Fatal("失败后不能重试")
			}
		})
	}
}

func TestSourcePreferencesBusyBlocksOverlappingRequests(t *testing.T) {
	h := sourcePreferencesHarness(t, nil)
	p := h.a.sourcePrefs
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	extensionProxy(h, func(op string, _ map[string]any, _ http.ResponseWriter) bool {
		if op == "UpdateSourcePreference" {
			close(started)
			<-release
		}
		return false
	})
	defer finish()
	position := sourcePreferenceFind(t, p, "color").position
	if h.a.saveSourcePreference(position, sourcePreferenceBool(false)) != nil {
		t.Fatal("不能发起保存")
	}
	extensionStoreWait(t, started)
	if !p.writing || !strings.Contains(p.actionStatus.text(zh), zh.BrowseSavingPreferences()) || sourcePreferenceFind(t, p, "color").value != sourcePreferenceBool(true) {
		t.Fatal("没有明确忙状态或提前改变了确认值")
	}
	if h.a.saveSourcePreference(position, sourcePreferenceBool(true)) == nil || h.a.editSourcePreferenceText(sourcePreferenceFind(t, p, "domain").position, "修改") == nil || h.a.commitSourcePreferenceText(sourcePreferenceFind(t, p, "domain").position) == nil {
		t.Fatal("忙时接受了新写入或草稿操作")
	}
	reads := h.fake.Requests("SourcePreferences")
	h.a.loadSourcePreferences()
	if h.fake.Requests("SourcePreferences") != reads {
		t.Fatal("保存期间启动了可能覆盖结果的读取")
	}
	finish()
	sourcePreferenceDone(h)
	if h.fake.Requests("UpdateSourcePreference") != 1 || sourcePreferenceFind(t, p, "color").value != sourcePreferenceBool(false) {
		t.Fatal("连续保存未被阻止或确认值错误")
	}
}

func TestSourcePreferencesLoadFailureAndRetry(t *testing.T) {
	for _, response := range []string{
		"HTTP", `{"data":null}`, `{"data":{"source":null}}`,
		`{"data":{"source":{"id":"2","preferences":[]}}}`,
		`{"data":{"source":{"id":"1","preferences":[null]}}}`,
		`{"data":{"source":{"id":"1","preferences":[{"__typename":"UnknownPreference"}]}}}`,
		`{"data":{"source":{"id":"1","preferences":[{"__typename":"CheckBoxPreference","checkValue":"无效类型"}]}}}`,
	} {
		t.Run(response, func(t *testing.T) {
			h := sourcePreferencesHarness(t, nil)
			p := h.a.sourcePrefs
			var fail atomic.Bool
			fail.Store(true)
			extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
				if op != "SourcePreferences" || !fail.Load() {
					return false
				}
				if response == "HTTP" {
					http.Error(w, "虚构失败", http.StatusBadGateway)
				} else {
					_, _ = io.WriteString(w, response)
				}
				return true
			})
			h.a.loadSourcePreferences()
			h.until("图源设置载入失败", func() bool { return !p.state.loading })
			if p.state.loaded || !strings.Contains(p.state.err(zh), "重试") || len(p.items) == 0 || h.a.saveSourcePreference(sourcePreferenceFind(t, p, "color").position, sourcePreferenceBool(false)) == nil {
				t.Fatal("读取失败丢失确认值、允许写入或没有重试反馈")
			}
			fail.Store(false)
			h.a.loadSourcePreferences()
			h.until("图源设置载入重试", func() bool { return p.state.loaded })
			if p.state.err != nil {
				t.Fatal("重试后没有清除读取错误")
			}
		})
	}
}

func TestSourcePreferencesSourceSwitchDiscardsOldLoad(t *testing.T) {
	h := sourcePreferencesHarness(t, nil)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	extensionProxy(h, func(op string, vars map[string]any, _ http.ResponseWriter) bool {
		if op == "SourcePreferences" && vars["id"] == "1" {
			close(started)
			<-release
		}
		return false
	})
	defer finish()
	h.a.loadSourcePreferences()
	extensionStoreWait(t, started)
	old := h.a.sourcePrefs
	current := h.a.openSourcePreferences("2")
	if current == old || len(current.items) != 0 || !current.state.loading {
		t.Fatal("切换图源时混入了上一图源状态")
	}
	h.until("第二图源设置载入", func() bool { return current.state.loaded })
	title := current.title
	finish()
	extensionStoreQueued(h)
	h.drain("旧图源结果丢弃", func() bool { return true })
	if h.a.sourcePrefs != current || current.sourceID != "2" || current.title != title {
		t.Fatal("旧查询覆盖了新图源")
	}
}

func TestSourcePreferencesSaveBlocksSourceSwitchUntilConfirmed(t *testing.T) {
	h := sourcePreferencesHarness(t, nil)
	old := h.a.sourcePrefs
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	extensionProxy(h, func(op string, _ map[string]any, _ http.ResponseWriter) bool {
		if op == "UpdateSourcePreference" {
			close(started)
			<-release
		}
		return false
	})
	defer finish()
	if err := h.a.saveSourcePreference(sourcePreferenceFind(t, old, "color").position, sourcePreferenceBool(false)); err != nil {
		t.Fatal(err)
	}
	extensionStoreWait(t, started)
	reads := h.fake.Requests("SourcePreferences")
	if h.a.openSourcePreferences("2") != old || h.a.openSourcePreferences("1") != old || !old.writing {
		t.Fatal("保存完成前切源丢失了在途写入状态")
	}
	if h.fake.Requests("SourcePreferences") != reads {
		t.Fatal("保存完成前启动了会读到旧值的切源查询")
	}
	finish()
	sourcePreferenceDone(h)
	if sourcePreferenceFind(t, old, "color").value != sourcePreferenceBool(false) {
		t.Fatal("保存确认值丢失")
	}
	other := h.a.openSourcePreferences("2")
	h.until("保存后切源", func() bool { return other.state.loaded })
	current := h.a.openSourcePreferences("1")
	h.until("返回已保存图源", func() bool { return current.state.loaded })
	if current == old || sourcePreferenceFind(t, current, "color").value != sourcePreferenceBool(false) {
		t.Fatal("返回图源后展示了保存前的旧值")
	}
}

func TestSourcePreferencesQueuedSaveCannotCrossSession(t *testing.T) {
	h := sourcePreferencesHarness(t, nil)
	old := h.a.sourcePrefs
	if h.a.saveSourcePreference(sourcePreferenceFind(t, old, "color").position, sourcePreferenceBool(false)) != nil {
		t.Fatal("不能发起保存")
	}
	extensionStoreQueued(h)
	h.a.resetSession()
	if h.a.sourcePrefs != nil {
		t.Fatal("换会话没有清理图源设置")
	}
	current := h.a.openSourcePreferences("1")
	h.until("当前图源载入", func() bool { return current.state.loaded })
	if current == old || h.a.sourcePrefs != current || current.writing || current.actionStatus != nil || old.actionStatus.text(zh) == zh.BrowseSourcePreferencesSaved() {
		t.Fatal("旧保存结果越过会话边界")
	}
}

func TestSourcePreferenceDomainNilBoundaries(t *testing.T) {
	a := &app{}
	a.loadSourcePreferences()
	if a.saveSourcePreference(0, sourcePreferenceBool(true)) == nil || a.editSourcePreferenceText(0, "草稿") == nil || a.commitSourcePreferenceText(0) == nil {
		t.Fatal("未载入设置时接受了修改")
	}
	for _, bad := range []backend.Setting{
		{Type: backend.SettingToggle, Value: "是"}, {Type: backend.SettingMulti, Value: "null"},
	} {
		if _, err := decodeSourcePreferences([]backend.Setting{bad}); err == nil {
			t.Fatalf("坏设置 %+v 未被拒绝", bad)
		}
	}
	if items, err := decodeSourcePreferences([]backend.Setting{}); err != nil || len(items) != 0 {
		t.Fatal("合法空列表被拒绝")
	}
}

// 凭据类设置不回传值，只能换新值；不认识的类型只显示、不让改，都不拖累同一图源的别的设置。
func TestSourcePreferenceSecretAndUnknownKinds(t *testing.T) {
	items, err := decodeSourcePreferences([]backend.Setting{
		{ID: "k", Key: "apiKey", Type: backend.SettingSecret, Set: true},
		{ID: "r", Key: "ring", Type: "RingtonePreference", Value: "x"},
		{ID: "n", Key: "nsfw", Type: backend.SettingToggle, Value: "true"},
	})
	if err != nil || len(items) != 3 {
		t.Fatalf("items = %d, err = %v", len(items), err)
	}
	secret, unknown, toggle := items[0], items[1], items[2]
	if !secret.set || secret.value != sourcePreferenceText("") || !secret.typed() {
		t.Fatalf("secret = %+v", secret)
	}
	if _, err := secret.change(sourcePreferenceText("")); err == nil {
		t.Fatal("空值会把存着的凭据清掉")
	}
	if v, err := secret.change(sourcePreferenceText("新的")); err != nil || v != "新的" {
		t.Fatalf("change = %q, %v", v, err)
	}
	if _, err := unknown.change(sourcePreferenceText("y")); err == nil {
		t.Fatal("不认识的设置能改")
	}
	if !toggle.enabled {
		t.Fatal("同一图源的别的设置被连累")
	}
}

// 偏好点了就写服务端，扩展声明成勾选框的也画成开关。
func TestSourcePreferenceCheckBoxShowsAsSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	act(func() { h.a.openSourcePreferences("1") })()
	h.until("图源设置载入", func() bool { return h.a.sourcePrefs.state.loaded })
	act(func() { h.a.prefsOpen = true })()
	h.until("图源设置面板", func() bool { return h.tt.HasText("保留彩图") })
	for _, title := range []string{"保留彩图", "紧凑页码"} {
		if _, ok := h.tt.AccessByRole(ui.RoleSwitch, title); !ok {
			t.Fatalf("「%s」应画成开关", title)
		}
		if _, ok := h.tt.AccessByRole(ui.RoleCheckBox, title); ok {
			t.Fatalf("「%s」不该再是勾选框", title)
		}
	}
	before := sourcePreferenceFind(t, h.a.sourcePrefs, "color").value
	el, _ := h.tt.AccessByRole(ui.RoleSwitch, "保留彩图")
	h.tt.ClickAt(ui.Point{X: el.Bounds.X + el.Bounds.W/2, Y: el.Bounds.Y + el.Bounds.H/2})
	sourcePreferenceDone(h)
	if got := sourcePreferenceFind(t, h.a.sourcePrefs, "color").value; got == before {
		t.Fatal("点开关没有写入")
	}
}

func TestSourcePreferenceSaveLocaleRoundTrip(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	act(func() { h.a.openSourcePreferences("1"); h.a.prefsOpen = true })()
	h.until("图源设置面板", func() bool { return h.tt.HasText("保留彩图") })
	p := h.a.sourcePrefs
	row := sourcePreferenceFind(t, p, "color")
	act(func() {
		if err := h.a.saveSourcePreference(row.position, !row.value.(sourcePreferenceBool)); err != nil {
			t.Fatal(err)
		}
	})()
	h.until("保存成功", func() bool { return h.tt.HasExactText("图源设置已保存") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("关闭图源设置", func() bool { return !h.a.prefsOpen })
	h.tt.Frame()
	h.tt.SetLocale("en")
	act(func() { h.a.openSourcePreferences("1"); h.a.prefsOpen = true })()
	h.until("同一图源", func() bool { return h.tt.HasText("保留彩图") })
	if h.a.sourcePrefs != p || !h.tt.HasExactText("Source setting saved") || h.tt.HasExactText("图源设置已保存") {
		t.Error("重开图源设置应保留成功状态并切换为英文，图源自己的选项名不翻译")
	}
	h.tt.SetLocale("zh-Hans")
	if !h.tt.HasExactText("图源设置已保存") {
		t.Error("保存状态未恢复中文")
	}
}
