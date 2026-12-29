package suwayomi

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func sourceRating(w ContentWarning) backend.ContentRating {
	switch w {
	case ContentWarningNsfw:
		return backend.Adult
	case ContentWarningMixed:
		return backend.Mixed
	default:
		return backend.Safe
	}
}

func (s *Session) Sources(ctx context.Context) ([]backend.Source, error) {
	r, err := Sources(ctx, s)
	if err != nil {
		return nil, err
	}
	if r == nil || r.Sources.Nodes == nil {
		return nil, backend.ErrIncomplete
	}
	out := make([]backend.Source, len(r.Sources.Nodes))
	for i, n := range r.Sources.Nodes {
		out[i] = backend.Source{
			ID: n.Id, Name: n.DisplayName, Lang: n.Lang, Icon: n.IconUrl, Extension: n.Extension.Name,
			Version: n.Extension.VersionName, Latest: n.SupportsLatest, Rating: sourceRating(n.ContentWarning),
		}
	}
	return out, nil
}

func (s *Session) Extensions(ctx context.Context) ([]backend.Extension, error) {
	r, err := Extensions(ctx, s)
	if err != nil {
		return nil, err
	}
	if r == nil || r.Extensions.Nodes == nil {
		return nil, backend.ErrIncomplete
	}
	out := make([]backend.Extension, 0, len(r.Extensions.Nodes))
	for _, n := range r.Extensions.Nodes {
		if n.IsObsolete && !n.IsInstalled {
			continue
		}
		out = append(out, backend.Extension{
			ID: n.PkgName, Name: n.Name, Lang: n.Lang, Version: n.VersionName, Icon: n.IconUrl,
			Installed: n.IsInstalled, Update: n.HasUpdate, Rating: sourceRating(n.ContentWarning),
		})
	}
	return out, nil
}

func (s *Session) ChangeExtension(ctx context.Context, target backend.Extension, action backend.ExtensionAction) error {
	yes := true
	var patch UpdateExtensionPatchInput
	switch action {
	case backend.InstallExtension:
		patch.Install = &yes
	case backend.UpdateExtension:
		patch.Update = &yes
	case backend.UninstallExtension:
		patch.Uninstall = &yes
	default:
		return fmt.Errorf("unknown extension action %q", action)
	}
	r, err := ChangeExtension(ctx, s, target.ID, patch)
	if err != nil {
		return err
	}
	if r == nil || r.UpdateExtension == nil || action != backend.UninstallExtension && r.UpdateExtension.Extension == nil {
		return backend.ErrIncomplete
	}
	return nil
}

func (s *Session) UpdateExtensions(ctx context.Context, ids []string) error {
	r, err := UpgradeExtensions(ctx, s, ids)
	if err != nil {
		return err
	}
	if r == nil || r.UpdateExtensions == nil || len(r.UpdateExtensions.Extensions) != len(ids) {
		return backend.ErrIncomplete
	}
	return nil
}

// ExtensionStores uses the index URL as the repository ID because Suwayomi removes repositories by that URL.
func (s *Session) ExtensionStores(ctx context.Context) ([]backend.Store, error) {
	r, err := ExtensionStores(ctx, s)
	if err != nil {
		return nil, err
	}
	if r == nil || r.ExtensionStores.Nodes == nil {
		return nil, backend.ErrIncomplete
	}
	out := make([]backend.Store, len(r.ExtensionStores.Nodes))
	for i, n := range r.ExtensionStores.Nodes {
		out[i] = backend.Store{ID: n.IndexUrl, URL: n.IndexUrl, Name: n.Name, Badge: n.BadgeLabel, Legacy: n.IsLegacy}
	}
	return out, nil
}

func (s *Session) AddExtensionStore(ctx context.Context, url, _ string) (backend.Store, error) {
	r, err := AddExtensionStore(ctx, s, url)
	if err != nil {
		return backend.Store{}, err
	}
	if r == nil || r.AddExtensionStore == nil || r.AddExtensionStore.ExtensionStore.IndexUrl == "" {
		return backend.Store{}, backend.ErrIncomplete
	}
	n := r.AddExtensionStore.ExtensionStore
	return backend.Store{ID: n.IndexUrl, URL: n.IndexUrl, Name: n.Name, Badge: n.BadgeLabel, Legacy: n.IsLegacy}, nil
}

func (s *Session) RemoveExtensionStore(ctx context.Context, id string) error {
	r, err := RemoveExtensionStore(ctx, s, id)
	if err != nil {
		return err
	}
	if r == nil || r.RemoveExtensionStore == nil || r.RemoveExtensionStore.ExtensionStore != nil && r.RemoveExtensionStore.ExtensionStore.IndexUrl != id {
		return backend.ErrIncomplete
	}
	return nil
}

func (s *Session) SourceSettings(ctx context.Context, source string) (backend.SourceSettings, error) {
	r, err := SourcePreferences(ctx, s, source)
	if err != nil {
		return backend.SourceSettings{}, err
	}
	if r == nil || r.Source.Id != source {
		return backend.SourceSettings{}, backend.ErrIncomplete
	}
	settings, err := sourceSettings(r.Source.Preferences)
	return backend.SourceSettings{Name: r.Source.DisplayName, Settings: settings}, err
}

func (s *Session) SetSourceSetting(ctx context.Context, source, id, value string) ([]backend.Setting, error) {
	change, err := preferenceChange(id, value)
	if err != nil {
		return nil, err
	}
	r, err := UpdateSourcePreference(ctx, s, source, change)
	if err != nil {
		return nil, err
	}
	if r == nil || r.UpdateSourcePreference == nil || r.UpdateSourcePreference.Source.Id != source {
		return nil, backend.ErrIncomplete
	}
	return sourceSettings(r.UpdateSourcePreference.Source.Preferences)
}

// Preference handles encode position/kind/key, for example "3/switch/color". Writes use position and the payload field selected by kind, not the key suffix.
var preferenceKinds = map[string]struct{ kind, typ string }{
	"CheckBoxPreference":        {"checkbox", backend.SettingToggle},
	"SwitchPreference":          {"switch", backend.SettingToggle},
	"EditTextPreference":        {"text", backend.SettingText},
	"ListPreference":            {"list", backend.SettingSelect},
	"MultiSelectListPreference": {"multi", backend.SettingMulti},
}

type preferenceMeta interface {
	GetKey() *string
	GetTitle() *string
	GetSummary() *string
	GetVisible() bool
	GetEnabled() bool
}

func orElse[T any](value *T, fallback T) T {
	if value != nil {
		return *value
	}
	return fallback
}

func sourceSettings[P SourcePreferenceFields](fields []P) ([]backend.Setting, error) {
	if fields == nil {
		return nil, backend.ErrIncomplete
	}
	out := make([]backend.Setting, len(fields))
	for i, field := range fields {
		// Check both nil interfaces and typed nil pointers before calling generated getters.
		if any(field) == nil || reflect.ValueOf(field).Kind() == reflect.Pointer && reflect.ValueOf(field).IsNil() {
			return nil, backend.ErrIncomplete
		}
		meta, ok := any(field).(preferenceMeta)
		if !ok || field.GetTypename() == nil {
			return nil, backend.ErrIncomplete
		}
		x := &out[i]
		x.Key, x.Name, x.Summary = orElse(meta.GetKey(), ""), orElse(meta.GetTitle(), ""), orElse(meta.GetSummary(), "")
		x.Hidden, x.Disabled = !meta.GetVisible(), !meta.GetEnabled()
		k, known := preferenceKinds[*field.GetTypename()]
		if !known {
			x.Type = *field.GetTypename()
			continue
		}
		x.Type, x.ID = k.typ, strconv.Itoa(i)+"/"+k.kind+"/"+x.Key
		switch v := any(field).(type) {
		case interface {
			GetCheckValue() *bool
			GetCheckDefault() bool
		}:
			x.Value = strconv.FormatBool(orElse(v.GetCheckValue(), v.GetCheckDefault()))
		case interface {
			GetSwitchValue() *bool
			GetSwitchDefault() bool
		}:
			x.Value = strconv.FormatBool(orElse(v.GetSwitchValue(), v.GetSwitchDefault()))
		case interface {
			GetTextValue() *string
			GetTextDefault() *string
		}:
			x.Value = orElse(v.GetTextValue(), orElse(v.GetTextDefault(), ""))
		case interface {
			GetListValue() *string
			GetListDefault() *string
		}:
			x.Value = orElse(v.GetListValue(), orElse(v.GetListDefault(), ""))
		case interface {
			GetMultiValue() []string
			GetMultiDefault() []string
		}:
			values := v.GetMultiValue()
			if values == nil {
				values = v.GetMultiDefault()
			}
			data, _ := json.Marshal(append([]string{}, values...))
			x.Value = string(data)
		default:
			return nil, backend.ErrIncomplete
		}
		if v, ok := any(field).(interface {
			GetEntries() []string
			GetEntryValues() []string
		}); ok {
			labels := v.GetEntries()
			for j, value := range v.GetEntryValues() {
				label := value
				if j < len(labels) {
					label = labels[j]
				}
				x.Options = append(x.Options, backend.Option{Value: value, Name: label})
			}
		}
		if v, ok := any(field).(interface {
			GetDialogTitle() *string
			GetDialogMessage() *string
		}); ok {
			x.DialogTitle, x.DialogMessage = orElse(v.GetDialogTitle(), ""), orElse(v.GetDialogMessage(), "")
		}
	}
	return out, nil
}

// Do not include the setting value in errors; it may contain credentials.
func preferenceChange(id, value string) (SourcePreferenceChangeInput, error) {
	bad := fmt.Errorf("invalid value for source setting %q", id)
	at, rest, _ := strings.Cut(id, "/")
	kind, _, ok := strings.Cut(rest, "/")
	position, err := strconv.Atoi(at)
	if !ok || err != nil || position < 0 {
		return SourcePreferenceChangeInput{}, bad
	}
	change := SourcePreferenceChangeInput{Position: position}
	switch kind {
	case "checkbox", "switch":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return change, bad
		}
		if kind == "checkbox" {
			change.CheckBoxState = &b
		} else {
			change.SwitchState = &b
		}
	case "text":
		change.EditTextState = &value
	case "list":
		change.ListState = &value
	case "multi":
		// An empty multi-select must be sent as [], not null or an omitted write.
		values := []string{}
		if json.Unmarshal([]byte(value), &values) != nil || values == nil {
			return change, bad
		}
		change.MultiSelectState = values
	default:
		return change, bad
	}
	return change, nil
}
