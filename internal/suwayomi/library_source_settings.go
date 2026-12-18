package suwayomi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

var (
	errLibrarySourceSettingsAccess   = errors.New("could not read library and source settings permissions")
	errGlobalLibrarySourceSettings   = errors.New("could not read global library and source settings")
	errPersonalLibraryUpdateSettings = errors.New("could not read personal library update settings")
	errSaveGlobalLibrarySource       = errors.New("could not save global library and source settings")
	errSavePersonalLibraryUpdate     = errors.New("could not save personal library update settings")
	errLibrarySourceSettingsResponse = errors.New("incomplete library and source settings response")
)

const (
	librarySourceSettingsAccountQuery = `query LibrarySourceSettingsAccount {
  user {
    id
    roles
    permissions
  }
}`

	globalLibrarySourceSettingsReadQuery = `query GlobalLibrarySourceSettingsRead {
  settings {
    globalUpdateInterval
    maxSourcesInParallel
    localSourcePath
    kcefEnabled
    flareSolverrEnabled
    flareSolverrUrl
    flareSolverrTimeout
    flareSolverrSessionName
    flareSolverrSessionTtl
    flareSolverrAsResponseFallback
  }
}`

	personalLibraryUpdateSettingsReadQuery = `query PersonalLibraryUpdateSettingsRead {
  userSettings {
    excludeUnreadChapters
    excludeNotStarted
    excludeCompleted
    updateMangas
  }
}`

	legacyLibrarySourceSettingsReadQuery = `query LegacyLibrarySourceSettingsRead {
  settings {
    globalUpdateInterval
    maxSourcesInParallel
    localSourcePath
    kcefEnabled
    flareSolverrEnabled
    flareSolverrUrl
    flareSolverrTimeout
    flareSolverrSessionName
    flareSolverrSessionTtl
    flareSolverrAsResponseFallback
    excludeUnreadChapters
    excludeNotStarted
    excludeCompleted
    updateMangas
  }
}`

	globalLibrarySourceSettingsWriteQuery = `mutation GlobalLibrarySourceSettingsWrite($patch: PartialSettingsTypeInput!) {
  setSettings(input: {settings: $patch}) {
    settings {
      globalUpdateInterval
      maxSourcesInParallel
      localSourcePath
      kcefEnabled
      flareSolverrEnabled
      flareSolverrUrl
      flareSolverrTimeout
      flareSolverrSessionName
      flareSolverrSessionTtl
      flareSolverrAsResponseFallback
    }
  }
}`

	personalLibraryUpdateSettingsWriteQuery = `mutation PersonalLibraryUpdateSettingsWrite($patch: PartialUserSettingsTypeInput!) {
  setUserSettings(input: {userSettings: $patch}) {
    userSettings {
      excludeUnreadChapters
      excludeNotStarted
      excludeCompleted
      updateMangas
    }
  }
}`

	legacyLibraryUpdateSettingsWriteQuery = `mutation LegacyLibraryUpdateSettingsWrite($patch: PartialSettingsTypeInput!) {
  setSettings(input: {settings: $patch}) {
    settings {
      excludeUnreadChapters
      excludeNotStarted
      excludeCompleted
      updateMangas
    }
  }
}`
)

func ReadLibrarySourceSettingsAccess(ctx context.Context, c graphql.Client) (backend.LibrarySourceSettingsAccess, error) {
	raw, err := librarySourceSettingsField(ctx, c, "LibrarySourceSettingsAccount", librarySourceSettingsAccountQuery, nil, "user")
	if err != nil {
		if isLegacyAccountError(err) {
			return backend.LibrarySourceSettingsAccess{Legacy: true, CanManageGlobal: true}, nil
		}
		return backend.LibrarySourceSettingsAccess{}, errLibrarySourceSettingsAccess
	}
	var wire settingsAccountWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return backend.LibrarySourceSettingsAccess{}, errLibrarySourceSettingsAccess
	}
	id, global, err := wire.access()
	if err != nil {
		return backend.LibrarySourceSettingsAccess{}, errLibrarySourceSettingsAccess
	}
	return backend.LibrarySourceSettingsAccess{UserID: id, CanManageGlobal: global}, nil
}

func ReadLibrarySourceSettings(ctx context.Context, c graphql.Client, access backend.LibrarySourceSettingsAccess) (backend.LibrarySourceSettingsSnapshot, error) {
	if access.Legacy {
		wire, err := legacyLibrarySourceSettingsRead(ctx, c)
		if err != nil {
			return backend.LibrarySourceSettingsSnapshot{}, errGlobalLibrarySourceSettings
		}
		snapshot, err := wire.value()
		if err != nil {
			return backend.LibrarySourceSettingsSnapshot{}, errGlobalLibrarySourceSettings
		}
		return snapshot, nil
	}

	p, err := ReadPersonalLibraryUpdateSettings(ctx, c)
	if err != nil {
		return backend.LibrarySourceSettingsSnapshot{}, err
	}
	out := backend.LibrarySourceSettingsSnapshot{Personal: &p}
	if access.CanManageGlobal {
		g, err := ReadGlobalLibrarySourceSettings(ctx, c)
		if err != nil {
			return backend.LibrarySourceSettingsSnapshot{}, err
		}
		out.Global = &g
	}
	return out, nil
}

func ReadGlobalLibrarySourceSettings(ctx context.Context, c graphql.Client) (backend.GlobalLibrarySourceSettings, error) {
	raw, err := librarySourceSettingsField(ctx, c, "GlobalLibrarySourceSettingsRead", globalLibrarySourceSettingsReadQuery, nil, "settings")
	if err != nil {
		return backend.GlobalLibrarySourceSettings{}, errGlobalLibrarySourceSettings
	}
	var wire globalLibrarySourceSettingsWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return backend.GlobalLibrarySourceSettings{}, errGlobalLibrarySourceSettings
	}
	settings, err := wire.value()
	if err != nil {
		return backend.GlobalLibrarySourceSettings{}, errGlobalLibrarySourceSettings
	}
	return settings, nil
}

func ReadPersonalLibraryUpdateSettings(ctx context.Context, c graphql.Client) (backend.PersonalLibraryUpdateSettings, error) {
	raw, err := librarySourceSettingsField(ctx, c, "PersonalLibraryUpdateSettingsRead", personalLibraryUpdateSettingsReadQuery, nil, "userSettings")
	if err != nil {
		return backend.PersonalLibraryUpdateSettings{}, errPersonalLibraryUpdateSettings
	}
	var wire personalLibraryUpdateSettingsWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return backend.PersonalLibraryUpdateSettings{}, errPersonalLibraryUpdateSettings
	}
	settings, err := wire.value()
	if err != nil {
		return backend.PersonalLibraryUpdateSettings{}, errPersonalLibraryUpdateSettings
	}
	return settings, nil
}

func SaveGlobalLibrarySourceSettings(ctx context.Context, c graphql.Client, patch backend.GlobalLibrarySourceSettingsPatch) (backend.GlobalLibrarySourceSettings, error) {
	if err := backend.ValidateGlobalLibrarySourceSettingsPatch(patch); err != nil {
		return backend.GlobalLibrarySourceSettings{}, err
	}
	vars := map[string]any{"patch": globalLibrarySourceSettingsPatchWire{
		UpdateInterval: patch.UpdateInterval, MaxSourcesInParallel: patch.MaxSourcesInParallel,
		LocalSourcePath: patch.LocalSourcePath, KCEFEnabled: patch.KCEFEnabled,
		flareSolverrSettingsPatchWire: flareSolverrSettingsPatchWire(patch.FlareSolverrSettingsPatch),
	}}
	raw, err := librarySourceSettingsField(ctx, c, "GlobalLibrarySourceSettingsWrite", globalLibrarySourceSettingsWriteQuery, vars, "setSettings")
	if err != nil {
		return backend.GlobalLibrarySourceSettings{}, errSaveGlobalLibrarySource
	}
	var payload struct {
		Settings json.RawMessage `json:"settings"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || librarySourceSettingsNull(payload.Settings) {
		return backend.GlobalLibrarySourceSettings{}, errSaveGlobalLibrarySource
	}
	var wire globalLibrarySourceSettingsWire
	if err := json.Unmarshal(payload.Settings, &wire); err != nil {
		return backend.GlobalLibrarySourceSettings{}, errSaveGlobalLibrarySource
	}
	settings, err := wire.value()
	if err != nil {
		return backend.GlobalLibrarySourceSettings{}, errSaveGlobalLibrarySource
	}
	return settings, nil
}

func SavePersonalLibraryUpdateSettings(ctx context.Context, c graphql.Client, legacy bool, patch backend.PersonalLibraryUpdateSettingsPatch) (backend.PersonalLibraryUpdateSettings, error) {
	op, query, field, root := "PersonalLibraryUpdateSettingsWrite", personalLibraryUpdateSettingsWriteQuery, "userSettings", "setUserSettings"
	if legacy {
		op, query, field, root = "LegacyLibraryUpdateSettingsWrite", legacyLibraryUpdateSettingsWriteQuery, "settings", "setSettings"
	}
	raw, err := librarySourceSettingsField(ctx, c, op, query, map[string]any{"patch": personalLibraryUpdateSettingsPatchWire(patch)}, root)
	if err != nil {
		return backend.PersonalLibraryUpdateSettings{}, errSavePersonalLibraryUpdate
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return backend.PersonalLibraryUpdateSettings{}, errSavePersonalLibraryUpdate
	}
	settingsRaw, ok := payload[field]
	if !ok || librarySourceSettingsNull(settingsRaw) {
		return backend.PersonalLibraryUpdateSettings{}, errSavePersonalLibraryUpdate
	}
	var wire personalLibraryUpdateSettingsWire
	if err := json.Unmarshal(settingsRaw, &wire); err != nil {
		return backend.PersonalLibraryUpdateSettings{}, errSavePersonalLibraryUpdate
	}
	settings, err := wire.value()
	if err != nil {
		return backend.PersonalLibraryUpdateSettings{}, errSavePersonalLibraryUpdate
	}
	return settings, nil
}

type flareSolverrSettingsPatchWire struct {
	Enabled          *bool   `json:"flareSolverrEnabled,omitempty"`
	URL              *string `json:"flareSolverrUrl,omitempty"`
	Timeout          *int    `json:"flareSolverrTimeout,omitempty"`
	SessionName      *string `json:"flareSolverrSessionName,omitempty"`
	SessionTTL       *int    `json:"flareSolverrSessionTtl,omitempty"`
	ResponseFallback *bool   `json:"flareSolverrAsResponseFallback,omitempty"`
}

type globalLibrarySourceSettingsPatchWire struct {
	UpdateInterval       *float64 `json:"globalUpdateInterval,omitempty"`
	MaxSourcesInParallel *int     `json:"maxSourcesInParallel,omitempty"`
	LocalSourcePath      *string  `json:"localSourcePath,omitempty"`
	KCEFEnabled          *bool    `json:"kcefEnabled,omitempty"`
	flareSolverrSettingsPatchWire
}

type personalLibraryUpdateSettingsPatchWire struct {
	ExcludeUnreadChapters *bool `json:"excludeUnreadChapters,omitempty"`
	ExcludeNotStarted     *bool `json:"excludeNotStarted,omitempty"`
	ExcludeCompleted      *bool `json:"excludeCompleted,omitempty"`
	UpdateMangas          *bool `json:"updateMangas,omitempty"`
}

type globalLibrarySourceSettingsWire struct {
	UpdateInterval       *float64 `json:"globalUpdateInterval"`
	MaxSourcesInParallel *int     `json:"maxSourcesInParallel"`
	LocalSourcePath      *string  `json:"localSourcePath"`
	KCEFEnabled          *bool    `json:"kcefEnabled"`
	FlareEnabled         *bool    `json:"flareSolverrEnabled"`
	FlareURL             *string  `json:"flareSolverrUrl"`
	FlareTimeout         *int     `json:"flareSolverrTimeout"`
	FlareSessionName     *string  `json:"flareSolverrSessionName"`
	FlareSessionTTL      *int     `json:"flareSolverrSessionTtl"`
	FlareFallback        *bool    `json:"flareSolverrAsResponseFallback"`
}

func (w globalLibrarySourceSettingsWire) value() (backend.GlobalLibrarySourceSettings, error) {
	if w.UpdateInterval == nil || w.MaxSourcesInParallel == nil || w.LocalSourcePath == nil || w.KCEFEnabled == nil ||
		w.FlareEnabled == nil || w.FlareURL == nil || w.FlareTimeout == nil || w.FlareSessionName == nil ||
		w.FlareSessionTTL == nil || w.FlareFallback == nil {
		return backend.GlobalLibrarySourceSettings{}, errLibrarySourceSettingsResponse
	}
	return backend.GlobalLibrarySourceSettings{
		UpdateInterval:       *w.UpdateInterval,
		MaxSourcesInParallel: *w.MaxSourcesInParallel,
		LocalSourcePath:      *w.LocalSourcePath,
		KCEFEnabled:          *w.KCEFEnabled,
		FlareSolverr: backend.FlareSolverrSettings{
			Enabled:          *w.FlareEnabled,
			URL:              *w.FlareURL,
			Timeout:          *w.FlareTimeout,
			SessionName:      *w.FlareSessionName,
			SessionTTL:       *w.FlareSessionTTL,
			ResponseFallback: *w.FlareFallback,
		},
	}, nil
}

type personalLibraryUpdateSettingsWire struct {
	ExcludeUnreadChapters *bool `json:"excludeUnreadChapters"`
	ExcludeNotStarted     *bool `json:"excludeNotStarted"`
	ExcludeCompleted      *bool `json:"excludeCompleted"`
	UpdateMangas          *bool `json:"updateMangas"`
}

func (w personalLibraryUpdateSettingsWire) value() (backend.PersonalLibraryUpdateSettings, error) {
	if w.ExcludeUnreadChapters == nil || w.ExcludeNotStarted == nil || w.ExcludeCompleted == nil || w.UpdateMangas == nil {
		return backend.PersonalLibraryUpdateSettings{}, errLibrarySourceSettingsResponse
	}
	return backend.PersonalLibraryUpdateSettings{
		ExcludeUnreadChapters: *w.ExcludeUnreadChapters,
		ExcludeNotStarted:     *w.ExcludeNotStarted,
		ExcludeCompleted:      *w.ExcludeCompleted,
		UpdateMangas:          *w.UpdateMangas,
	}, nil
}

type legacyLibrarySourceSettingsWire struct {
	globalLibrarySourceSettingsWire
	personalLibraryUpdateSettingsWire
}

func (w legacyLibrarySourceSettingsWire) value() (backend.LibrarySourceSettingsSnapshot, error) {
	global, err := w.globalLibrarySourceSettingsWire.value()
	if err != nil {
		return backend.LibrarySourceSettingsSnapshot{}, err
	}
	personal, err := w.personalLibraryUpdateSettingsWire.value()
	if err != nil {
		return backend.LibrarySourceSettingsSnapshot{}, err
	}
	return backend.LibrarySourceSettingsSnapshot{Global: &global, Personal: &personal}, nil
}

func legacyLibrarySourceSettingsRead(ctx context.Context, c graphql.Client) (legacyLibrarySourceSettingsWire, error) {
	raw, err := librarySourceSettingsField(ctx, c, "LegacyLibrarySourceSettingsRead", legacyLibrarySourceSettingsReadQuery, nil, "settings")
	if err != nil {
		return legacyLibrarySourceSettingsWire{}, errGlobalLibrarySourceSettings
	}
	var settings legacyLibrarySourceSettingsWire
	if err := json.Unmarshal(raw, &settings); err != nil {
		return legacyLibrarySourceSettingsWire{}, errGlobalLibrarySourceSettings
	}
	return settings, nil
}

func librarySourceSettingsField(ctx context.Context, c graphql.Client, op, query string, vars any, field string) (json.RawMessage, error) {
	data := map[string]json.RawMessage{}
	err := c.MakeRequest(ctx, &graphql.Request{OpName: op, Query: query, Variables: vars}, &graphql.Response{Data: &data})
	if err != nil {
		return nil, err
	}
	raw, ok := data[field]
	if !ok || librarySourceSettingsNull(raw) {
		return nil, errLibrarySourceSettingsResponse
	}
	return raw, nil
}

func librarySourceSettingsNull(raw json.RawMessage) bool {
	return len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
