package suwayomi

import (
	"errors"
	"reflect"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestSourceSettingsRejectsBrokenLists(t *testing.T) {
	var typedNil *SourcePreferenceFieldsCheckBoxPreference
	for _, fields := range [][]SourcePreferenceFields{nil, {nil}, {typedNil}, {&SourcePreferenceFieldsCheckBoxPreference{}}} {
		if _, err := sourceSettings(fields); !errors.Is(err, backend.ErrIncomplete) {
			t.Fatalf("An empty or malformed preference response %v was not rejected: %v", fields, err)
		}
	}
	if items, err := sourceSettings([]SourcePreferenceFields{}); err != nil || items == nil || len(items) != 0 {
		t.Fatal("valid empty list was rejected")
	}
}

// Match the previous wire changes: use positions and type-specific fields, and encode an empty multi-select as [].
func TestPreferenceChangeWirePayload(t *testing.T) {
	yes, no, text := true, false, "虚构域名"
	for id, want := range map[string]SourcePreferenceChangeInput{
		"1/checkbox/check": {Position: 1, CheckBoxState: &yes},
		"2/switch/color":   {Position: 2, SwitchState: &no},
		"3/text/domain":    {Position: 3, EditTextState: &text},
		"4/list/quality":   {Position: 4, ListState: &text},
	} {
		value := text
		if want.CheckBoxState != nil {
			value = "true"
		} else if want.SwitchState != nil {
			value = "false"
		}
		if got, err := preferenceChange(id, value); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s → %+v %v", id, got, err)
		}
	}
	got, err := preferenceChange("5/multi/languages", "[]")
	if err != nil || got.Position != 5 || got.MultiSelectState == nil || len(got.MultiSelectState) != 0 {
		t.Fatalf("Unexpected empty multi-select payload: %+v %v", got, err)
	}
	for _, bad := range [][2]string{{"x/text/a", "值"}, {"1/switch/a", "是"}, {"1/multi/a", "null"}, {"1/ring/a", "值"}, {"1", "值"}} {
		if _, err := preferenceChange(bad[0], bad[1]); err == nil {
			t.Errorf("%v was not rejected", bad)
		}
	}
}
