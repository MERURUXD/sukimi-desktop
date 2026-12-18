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
	h.until("source settings to load", func() bool { return h.a.sourcePrefs.state.loaded })
	return h
}

func sourcePreferenceFind(t *testing.T, p *sourcePreferences, key string) *sourcePreference {
	t.Helper()
	for i := range p.items {
		if p.items[i].key == key {
			return &p.items[i]
		}
	}
	t.Fatalf("could not find fake source setting %q", key)
	return nil
}

func sourcePreferenceDone(h *harness) {
	h.t.Helper()
	h.until("source settings write to finish", func() bool { return !h.a.sourcePrefs.writing })
}

func TestSourcePreferencesLoadPreservesOrderAndValues(t *testing.T) {
	h := sourcePreferencesHarness(t, nil)
	p := h.a.sourcePrefs
	var keys []string
	for i, row := range p.items {
		keys = append(keys, row.key)
		if row.position != i {
			t.Fatal("setting positions did not preserve the full server list order")
		}
	}
	if !slices.Equal(keys, []string{"hidden", "color", "compact", "domain", "quality", "languages", "disabled"}) {
		t.Fatal("hidden item was lost or server list order changed")
	}
	if sourcePreferenceFind(t, p, "hidden").visible || sourcePreferenceFind(t, p, "disabled").enabled {
		t.Fatal("hidden and disabled states were not preserved")
	}
	for key, expected := range map[string]sourcePreferenceValue{
		"color": sourcePreferenceBool(true), "compact": sourcePreferenceBool(false),
		"domain": sourcePreferenceText(""), "quality": sourcePreferenceText("retired"),
		"disabled": sourcePreferenceText("固定值"),
	} {
		if sourcePreferenceFind(t, p, key).value != expected {
			t.Fatalf("setting %s did not use the current value or fell back incorrectly when empty", key)
		}
	}
	if values := sourcePreferenceFind(t, p, "languages").value.(sourcePreferenceMulti); len(values) != 0 {
		t.Fatal("empty multiple-choice list fell back to defaults")
	}
	quality := sourcePreferenceFind(t, p, "quality")
	if !slices.Contains(quality.choices(), sourcePreferenceOption{"retired", "retired"}) {
		t.Fatal("previous single-choice value was not displayable")
	}
	domain := sourcePreferenceFind(t, p, "domain")
	if domain.draft != "" || p.title == "" {
		t.Fatal("title, text draft or dialog hint was not retained")
	}
	h.a.openSourcePreferences("0")
	h.until("empty source settings", func() bool { return h.a.sourcePrefs.state.loaded })
	if len(h.a.sourcePrefs.items) != 0 {
		t.Fatal("valid empty settings list did not clear the previous source's settings")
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
			t.Fatalf("setting %s did not use its default", key)
		}
	}
	if !slices.Equal(sourcePreferenceFind(t, p, "multi").value.(sourcePreferenceMulti), []string{"zh"}) {
		t.Fatal("multiple-choice setting did not use its defaults")
	}
	if options := sourcePreferenceFind(t, p, "list").choices(); len(options) != 1 || options[0].label != "std" {
		t.Fatal("missing choice label did not fall back to its value")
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
			t.Fatalf("could not save setting %s", test.key)
		}
		sourcePreferenceDone(h)
		if p.actionStatus.text(zh) != zh.BrowseSourcePreferencesSaved() {
			t.Fatalf("save failed for setting %s", test.key)
		}
		got := sourcePreferenceFind(t, p, test.key).value
		if multi, ok := test.value.(sourcePreferenceMulti); ok {
			if !slices.Equal(got.(sourcePreferenceMulti), multi) {
				t.Fatal("multiple-choice value did not sync with the confirmed server value")
			}
		} else if got != test.value {
			t.Fatalf("setting %s did not sync with its confirmed value after saving", test.key)
		}
	}
	position := sourcePreferenceFind(t, p, "domain").position
	count := h.fake.Requests("UpdateSourcePreference")
	for _, draft := range []string{"虚", "虚构域名"} {
		if err := h.a.editSourcePreferenceText(position, draft); err != nil {
			t.Fatal("could not edit the text draft")
		}
	}
	if h.fake.Requests("UpdateSourcePreference") != count || sourcePreferenceFind(t, p, "domain").value != sourcePreferenceText("") {
		t.Fatal("editing text wrote to the server or replaced the confirmed value")
	}
	if err := h.a.commitSourcePreferenceText(position); err != nil {
		t.Fatal("could not commit the text explicitly")
	}
	sourcePreferenceDone(h)
	if row := sourcePreferenceFind(t, p, "domain"); row.value != sourcePreferenceText("虚构域名") || row.draft != "虚构域名" {
		t.Fatal("saved text did not sync with the confirmed value")
	}
	if err := h.a.editSourcePreferenceText(position, ""); err != nil {
		t.Fatal("could not clear the text draft")
	}
	if err := h.a.commitSourcePreferenceText(position); err != nil {
		t.Fatal("could not commit an empty string")
	}
	sourcePreferenceDone(h)
	if sourcePreferenceFind(t, p, "domain").value != sourcePreferenceText("") {
		t.Fatal("saving an empty string reverted to the default text")
	}
	count = h.fake.Requests("UpdateSourcePreference")
	if err := h.a.commitSourcePreferenceText(position); err != nil || h.fake.Requests("UpdateSourcePreference") != count {
		t.Fatal("unchanged text caused an extra write")
	}
	h.a.loadSourcePreferences()
	h.until("saved preferences to reload", func() bool { return p.state.loaded })
	if sourcePreferenceFind(t, p, "color").value != sourcePreferenceBool(false) || sourcePreferenceFind(t, p, "domain").value != sourcePreferenceText("") {
		t.Fatal("write did not use the position in the full server list")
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
			t.Fatalf("setting %s accepted an invalid write", test.key)
		}
	}
	for _, position := range []int{-1, len(p.items)} {
		if h.a.saveSourcePreference(position, sourcePreferenceBool(true)) == nil || h.a.editSourcePreferenceText(position, "修改") == nil || h.a.commitSourcePreferenceText(position) == nil {
			t.Fatal("invalid position was not rejected")
		}
	}
	for _, key := range []string{"hidden", "disabled", "compact"} {
		position := sourcePreferenceFind(t, p, key).position
		if h.a.editSourcePreferenceText(position, "修改") == nil || h.a.commitSourcePreferenceText(position) == nil {
			t.Fatal("uneditable or non-text setting accepted a text operation")
		}
	}
	if h.fake.Requests("UpdateSourcePreference") != 0 {
		t.Fatal("invalid write reached the server")
	}
}

func TestSourcePreferencesOtherSavePreservesTextDraft(t *testing.T) {
	h := sourcePreferencesHarness(t, nil)
	p := h.a.sourcePrefs
	position := sourcePreferenceFind(t, p, "domain").position
	if h.a.editSourcePreferenceText(position, "未提交文本") != nil {
		t.Fatal("could not edit the text draft")
	}
	var textWrites atomic.Int32
	extensionProxy(h, func(op string, vars map[string]any, _ http.ResponseWriter) bool {
		if op == "UpdateSourcePreference" && vars["change"].(map[string]any)["editTextState"] != nil {
			textWrites.Add(1)
		}
		return false
	})
	if h.a.saveSourcePreference(sourcePreferenceFind(t, p, "compact").position, sourcePreferenceBool(true)) != nil {
		t.Fatal("could not save the toggle")
	}
	sourcePreferenceDone(h)
	if row := sourcePreferenceFind(t, p, "domain"); row.draft != "未提交文本" || row.value != sourcePreferenceText("") || textWrites.Load() != 0 {
		t.Fatal("saving the toggle discarded the text draft or committed it automatically")
	}
	h.fake.SetFailWrites(true)
	if h.a.commitSourcePreferenceText(position) != nil {
		t.Fatal("could not start saving the text")
	}
	sourcePreferenceDone(h)
	if row := sourcePreferenceFind(t, p, "domain"); row.draft != "未提交文本" || row.value != sourcePreferenceText("") || !strings.Contains(p.actionStatus.text(zh), zh.BrowseSourcePreferencesSaveFailed()) {
		t.Fatal("failed save lost the draft, overwrote the confirmed value or offered no retry")
	}
	h.fake.SetFailWrites(false)
	if h.a.commitSourcePreferenceText(position) != nil {
		t.Fatal("could not retry saving the text")
	}
	sourcePreferenceDone(h)
	if row := sourcePreferenceFind(t, p, "domain"); row.value != sourcePreferenceText("未提交文本") || row.draft != "未提交文本" || p.actionStatus.text(zh) != zh.BrowseSourcePreferencesSaved() {
		t.Fatal("text did not sync with the confirmed value after retry")
	}
}

func TestSourcePreferencesSaveUsesFullServerResponse(t *testing.T) {
	prefs := []map[string]any{
		{"__typename": "CheckBoxPreference", "key": "check", "visible": true, "enabled": true, "checkDefault": false, "checkValue": false},
		{"__typename": "EditTextPreference", "key": "text", "visible": true, "enabled": true, "textValue": "原确认值"},
	}
	h := sourcePreferencesHarness(t, func(f *apitest.Server) { f.SetSourcePreferences("1", prefs) })
	if h.a.editSourcePreferenceText(1, "旧草稿") != nil {
		t.Fatal("could not edit the draft")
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
		t.Fatal("could not start saving settings")
	}
	sourcePreferenceDone(h)
	p := h.a.sourcePrefs
	if p.actionStatus.text(zh) != zh.BrowseSourcePreferencesSaved() || p.items[0].enabled || p.items[0].value != sourcePreferenceBool(false) || p.items[1].visible || p.items[1].value != sourcePreferenceText("服务端更新值") || p.items[1].draft != "服务端更新值" {
		t.Fatal("did not apply the full server response, or kept an obsolete draft after the confirmed value changed")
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
				t.Fatal("could not start save")
			}
			sourcePreferenceDone(h)
			if sourcePreferenceFind(t, p, "color").value != sourcePreferenceBool(true) || !strings.Contains(p.actionStatus.text(zh), zh.BrowseSourcePreferencesSaveFailed()) {
				t.Fatal("invalid response replaced the confirmed value or was treated as success")
			}
			fail.Store(false)
			if h.a.saveSourcePreference(position, sourcePreferenceBool(false)) != nil {
				t.Fatal("could not retry save")
			}
			sourcePreferenceDone(h)
			if sourcePreferenceFind(t, p, "color").value != sourcePreferenceBool(false) || p.actionStatus.text(zh) != zh.BrowseSourcePreferencesSaved() {
				t.Fatal("save could not be retried after failure")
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
		t.Fatal("could not start save")
	}
	extensionStoreWait(t, started)
	if !p.writing || !strings.Contains(p.actionStatus.text(zh), zh.BrowseSavingPreferences()) || sourcePreferenceFind(t, p, "color").value != sourcePreferenceBool(true) {
		t.Fatal("busy state was not shown or the confirmed value changed early")
	}
	if h.a.saveSourcePreference(position, sourcePreferenceBool(true)) == nil || h.a.editSourcePreferenceText(sourcePreferenceFind(t, p, "domain").position, "修改") == nil || h.a.commitSourcePreferenceText(sourcePreferenceFind(t, p, "domain").position) == nil {
		t.Fatal("new writes or draft operations were accepted while busy")
	}
	reads := h.fake.Requests("SourcePreferences")
	h.a.loadSourcePreferences()
	if h.fake.Requests("SourcePreferences") != reads {
		t.Fatal("save allowed a concurrent read that could overwrite the result")
	}
	finish()
	sourcePreferenceDone(h)
	if h.fake.Requests("UpdateSourcePreference") != 1 || sourcePreferenceFind(t, p, "color").value != sourcePreferenceBool(false) {
		t.Fatal("overlapping saves were not blocked or the confirmed value was incorrect")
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
			h.until("source settings load failure", func() bool { return !p.state.loading })
			if p.state.loaded || !strings.Contains(p.state.err(zh), "重试") || len(p.items) == 0 || h.a.saveSourcePreference(sourcePreferenceFind(t, p, "color").position, sourcePreferenceBool(false)) == nil {
				t.Fatal("a failed load lost confirmed values, allowed writes or offered no retry")
			}
			fail.Store(false)
			h.a.loadSourcePreferences()
			h.until("source settings load retry", func() bool { return p.state.loaded })
			if p.state.err != nil {
				t.Fatal("retry did not clear the load error")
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
		t.Fatal("switching sources mixed in the previous source's state")
	}
	h.until("second source's settings to load", func() bool { return current.state.loaded })
	title := current.title
	finish()
	extensionStoreQueued(h)
	h.drain("previous source's result discarded", func() bool { return true })
	if h.a.sourcePrefs != current || current.sourceID != "2" || current.title != title {
		t.Fatal("old request overwrote the new source")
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
		t.Fatal("switching sources before save completion lost the in-flight write state")
	}
	if h.fake.Requests("SourcePreferences") != reads {
		t.Fatal("a source switch started a request that could read old values before saving finished")
	}
	finish()
	sourcePreferenceDone(h)
	if sourcePreferenceFind(t, old, "color").value != sourcePreferenceBool(false) {
		t.Fatal("confirmed saved value was lost")
	}
	other := h.a.openSourcePreferences("2")
	h.until("switch source after saving", func() bool { return other.state.loaded })
	current := h.a.openSourcePreferences("1")
	h.until("return to the source whose settings were saved", func() bool { return current.state.loaded })
	if current == old || sourcePreferenceFind(t, current, "color").value != sourcePreferenceBool(false) {
		t.Fatal("returning to the source displayed the old value from before saving")
	}
}

func TestSourcePreferencesQueuedSaveCannotCrossSession(t *testing.T) {
	h := sourcePreferencesHarness(t, nil)
	old := h.a.sourcePrefs
	if h.a.saveSourcePreference(sourcePreferenceFind(t, old, "color").position, sourcePreferenceBool(false)) != nil {
		t.Fatal("could not start save")
	}
	extensionStoreQueued(h)
	h.a.resetSession()
	if h.a.sourcePrefs != nil {
		t.Fatal("changing sessions did not clear source settings")
	}
	current := h.a.openSourcePreferences("1")
	h.until("current source to load", func() bool { return current.state.loaded })
	if current == old || h.a.sourcePrefs != current || current.writing || current.actionStatus != nil || old.actionStatus.text(zh) == zh.BrowseSourcePreferencesSaved() {
		t.Fatal("old save result crossed the session boundary")
	}
}

func TestSourcePreferenceDomainNilBoundaries(t *testing.T) {
	a := &app{}
	a.loadSourcePreferences()
	if a.saveSourcePreference(0, sourcePreferenceBool(true)) == nil || a.editSourcePreferenceText(0, "草稿") == nil || a.commitSourcePreferenceText(0) == nil {
		t.Fatal("settings were accepted before loading")
	}
	for _, bad := range []backend.Setting{
		{Type: backend.SettingToggle, Value: "是"}, {Type: backend.SettingMulti, Value: "null"},
	} {
		if _, err := decodeSourcePreferences([]backend.Setting{bad}); err == nil {
			t.Fatalf("invalid setting %+v was not rejected", bad)
		}
	}
	if items, err := decodeSourcePreferences([]backend.Setting{}); err != nil || len(items) != 0 {
		t.Fatal("valid empty list was rejected")
	}
}

// Credential preferences do not echo their values and can only be replaced. Unknown types are read-only. Neither blocks other preferences for the source.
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
		t.Fatal("an empty value would clear stored credentials")
	}
	if v, err := secret.change(sourcePreferenceText("新的")); err != nil || v != "新的" {
		t.Fatalf("change = %q, %v", v, err)
	}
	if _, err := unknown.change(sourcePreferenceText("y")); err == nil {
		t.Fatal("an unknown setting could be changed")
	}
	if !toggle.enabled {
		t.Fatal("other settings for the same source were affected")
	}
}

// Changing a preference writes immediately to the server. Plugin-declared checkboxes also render as toggles.
func TestSourcePreferenceCheckBoxShowsAsSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	act(func() { h.a.openSourcePreferences("1") })()
	h.until("source settings to load", func() bool { return h.a.sourcePrefs.state.loaded })
	act(func() { h.a.prefsOpen = true })()
	h.until("source settings panel", func() bool { return h.tt.HasText("保留彩图") })
	for _, title := range []string{"保留彩图", "紧凑页码"} {
		if _, ok := h.tt.AccessByRole(ui.RoleSwitch, title); !ok {
			t.Fatalf("%s should render as a toggle", title)
		}
		if _, ok := h.tt.AccessByRole(ui.RoleCheckBox, title); ok {
			t.Fatalf("%s should no longer be a checkbox", title)
		}
	}
	before := sourcePreferenceFind(t, h.a.sourcePrefs, "color").value
	el, _ := h.tt.AccessByRole(ui.RoleSwitch, "保留彩图")
	h.tt.ClickAt(ui.Point{X: el.Bounds.X + el.Bounds.W/2, Y: el.Bounds.Y + el.Bounds.H/2})
	sourcePreferenceDone(h)
	if got := sourcePreferenceFind(t, h.a.sourcePrefs, "color").value; got == before {
		t.Fatal("clicking the toggle did not write the value")
	}
}

func TestSourcePreferenceSaveLocaleRoundTrip(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	act(func() { h.a.openSourcePreferences("1"); h.a.prefsOpen = true })()
	h.until("source settings panel", func() bool { return h.tt.HasText("保留彩图") })
	p := h.a.sourcePrefs
	row := sourcePreferenceFind(t, p, "color")
	act(func() {
		if err := h.a.saveSourcePreference(row.position, !row.value.(sourcePreferenceBool)); err != nil {
			t.Fatal(err)
		}
	})()
	h.until("save succeeded", func() bool { return h.tt.HasExactText("图源设置已保存") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("source settings panel to close", func() bool { return !h.a.prefsOpen })
	h.tt.Frame()
	h.tt.SetLocale("en")
	act(func() { h.a.openSourcePreferences("1"); h.a.prefsOpen = true })()
	h.until("same source", func() bool { return h.tt.HasText("保留彩图") })
	if h.a.sourcePrefs != p || !h.tt.HasExactText("Source setting saved") || h.tt.HasExactText("图源设置已保存") {
		t.Error("reopening source settings should retain the success state in English without translating source-provided option names")
	}
	h.tt.SetLocale("zh-Hans")
	if !h.tt.HasExactText("图源设置已保存") {
		t.Error("save status did not return to Chinese")
	}
}
