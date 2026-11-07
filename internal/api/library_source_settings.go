package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strings"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

type LibrarySourceSettingsAccess struct {
	Legacy          bool
	CanManageGlobal bool
	UserID          int
}

type FlareSolverrSettings struct {
	Enabled          bool
	URL              string
	Timeout          int
	SessionName      string
	SessionTTL       int
	ResponseFallback bool
}

type GlobalLibrarySourceSettings struct {
	UpdateInterval       float64
	MaxSourcesInParallel int
	LocalSourcePath      string
	KCEFEnabled          bool
	FlareSolverr         FlareSolverrSettings
}

type PersonalLibraryUpdateSettings struct {
	ExcludeUnreadChapters bool
	ExcludeNotStarted     bool
	ExcludeCompleted      bool
	UpdateMangas          bool
}

type LibrarySourceSettingsSnapshot struct {
	Global   *GlobalLibrarySourceSettings
	Personal *PersonalLibraryUpdateSettings
}

type FlareSolverrSettingsPatch struct {
	Enabled          *bool   `json:"flareSolverrEnabled,omitempty"`
	URL              *string `json:"flareSolverrUrl,omitempty"`
	Timeout          *int    `json:"flareSolverrTimeout,omitempty"`
	SessionName      *string `json:"flareSolverrSessionName,omitempty"`
	SessionTTL       *int    `json:"flareSolverrSessionTtl,omitempty"`
	ResponseFallback *bool   `json:"flareSolverrAsResponseFallback,omitempty"`
}

type GlobalLibrarySourceSettingsPatch struct {
	UpdateInterval       *float64 `json:"globalUpdateInterval,omitempty"`
	MaxSourcesInParallel *int     `json:"maxSourcesInParallel,omitempty"`
	LocalSourcePath      *string  `json:"localSourcePath,omitempty"`
	KCEFEnabled          *bool    `json:"kcefEnabled,omitempty"`
	FlareSolverrSettingsPatch
}

type PersonalLibraryUpdateSettingsPatch struct {
	ExcludeUnreadChapters *bool `json:"excludeUnreadChapters,omitempty"`
	ExcludeNotStarted     *bool `json:"excludeNotStarted,omitempty"`
	ExcludeCompleted      *bool `json:"excludeCompleted,omitempty"`
	UpdateMangas          *bool `json:"updateMangas,omitempty"`
}

var (
	errLibrarySourceSettingsAccess   = errors.New("读取书库与图源设置权限失败")
	errGlobalLibrarySourceSettings   = errors.New("读取全局书库与图源设置失败")
	errPersonalLibraryUpdateSettings = errors.New("读取个人书库更新设置失败")
	errSaveGlobalLibrarySource       = errors.New("保存全局书库与图源设置失败")
	errSavePersonalLibraryUpdate     = errors.New("保存个人书库更新设置失败")
	errLibrarySourceSettingsResponse = errors.New("书库与图源设置响应不完整")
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

func ReadLibrarySourceSettingsAccess(ctx context.Context, c graphql.Client) (LibrarySourceSettingsAccess, error) {
	raw, err := librarySourceSettingsField(ctx, c, "LibrarySourceSettingsAccount", librarySourceSettingsAccountQuery, nil, "user")
	if err != nil {
		if isLegacyLibrarySourceSettingsAccountError(err) {
			return LibrarySourceSettingsAccess{Legacy: true, CanManageGlobal: true}, nil
		}
		return LibrarySourceSettingsAccess{}, errLibrarySourceSettingsAccess
	}
	var wire librarySourceSettingsAccountWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return LibrarySourceSettingsAccess{}, errLibrarySourceSettingsAccess
	}
	access, err := wire.value()
	if err != nil {
		return LibrarySourceSettingsAccess{}, errLibrarySourceSettingsAccess
	}
	return access, nil
}

func ReadLibrarySourceSettings(ctx context.Context, c graphql.Client, access LibrarySourceSettingsAccess) (LibrarySourceSettingsSnapshot, error) {
	if access.Legacy {
		wire, err := legacyLibrarySourceSettingsRead(ctx, c)
		if err != nil {
			return LibrarySourceSettingsSnapshot{}, errGlobalLibrarySourceSettings
		}
		snapshot, err := wire.value()
		if err != nil {
			return LibrarySourceSettingsSnapshot{}, errGlobalLibrarySourceSettings
		}
		return snapshot, nil
	}

	p, err := ReadPersonalLibraryUpdateSettings(ctx, c)
	if err != nil {
		return LibrarySourceSettingsSnapshot{}, err
	}
	out := LibrarySourceSettingsSnapshot{Personal: &p}
	if access.CanManageGlobal {
		g, err := ReadGlobalLibrarySourceSettings(ctx, c)
		if err != nil {
			return LibrarySourceSettingsSnapshot{}, err
		}
		out.Global = &g
	}
	return out, nil
}

func ReadGlobalLibrarySourceSettings(ctx context.Context, c graphql.Client) (GlobalLibrarySourceSettings, error) {
	raw, err := librarySourceSettingsField(ctx, c, "GlobalLibrarySourceSettingsRead", globalLibrarySourceSettingsReadQuery, nil, "settings")
	if err != nil {
		return GlobalLibrarySourceSettings{}, errGlobalLibrarySourceSettings
	}
	var wire globalLibrarySourceSettingsWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return GlobalLibrarySourceSettings{}, errGlobalLibrarySourceSettings
	}
	settings, err := wire.value()
	if err != nil {
		return GlobalLibrarySourceSettings{}, errGlobalLibrarySourceSettings
	}
	return settings, nil
}

func ReadPersonalLibraryUpdateSettings(ctx context.Context, c graphql.Client) (PersonalLibraryUpdateSettings, error) {
	raw, err := librarySourceSettingsField(ctx, c, "PersonalLibraryUpdateSettingsRead", personalLibraryUpdateSettingsReadQuery, nil, "userSettings")
	if err != nil {
		return PersonalLibraryUpdateSettings{}, errPersonalLibraryUpdateSettings
	}
	var wire personalLibraryUpdateSettingsWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return PersonalLibraryUpdateSettings{}, errPersonalLibraryUpdateSettings
	}
	settings, err := wire.value()
	if err != nil {
		return PersonalLibraryUpdateSettings{}, errPersonalLibraryUpdateSettings
	}
	return settings, nil
}

func SaveGlobalLibrarySourceSettings(ctx context.Context, c graphql.Client, patch GlobalLibrarySourceSettingsPatch) (GlobalLibrarySourceSettings, error) {
	if err := validateGlobalLibrarySourceSettingsFields(patch); err != nil {
		return GlobalLibrarySourceSettings{}, err
	}
	vars := map[string]any{"patch": patch}
	raw, err := librarySourceSettingsField(ctx, c, "GlobalLibrarySourceSettingsWrite", globalLibrarySourceSettingsWriteQuery, vars, "setSettings")
	if err != nil {
		return GlobalLibrarySourceSettings{}, errSaveGlobalLibrarySource
	}
	var payload struct {
		Settings json.RawMessage `json:"settings"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || librarySourceSettingsNull(payload.Settings) {
		return GlobalLibrarySourceSettings{}, errSaveGlobalLibrarySource
	}
	var wire globalLibrarySourceSettingsWire
	if err := json.Unmarshal(payload.Settings, &wire); err != nil {
		return GlobalLibrarySourceSettings{}, errSaveGlobalLibrarySource
	}
	settings, err := wire.value()
	if err != nil {
		return GlobalLibrarySourceSettings{}, errSaveGlobalLibrarySource
	}
	return settings, nil
}

func SavePersonalLibraryUpdateSettings(ctx context.Context, c graphql.Client, legacy bool, patch PersonalLibraryUpdateSettingsPatch) (PersonalLibraryUpdateSettings, error) {
	op, query, field, root := "PersonalLibraryUpdateSettingsWrite", personalLibraryUpdateSettingsWriteQuery, "userSettings", "setUserSettings"
	if legacy {
		op, query, field, root = "LegacyLibraryUpdateSettingsWrite", legacyLibraryUpdateSettingsWriteQuery, "settings", "setSettings"
	}
	raw, err := librarySourceSettingsField(ctx, c, op, query, map[string]any{"patch": patch}, root)
	if err != nil {
		return PersonalLibraryUpdateSettings{}, errSavePersonalLibraryUpdate
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return PersonalLibraryUpdateSettings{}, errSavePersonalLibraryUpdate
	}
	settingsRaw, ok := payload[field]
	if !ok || librarySourceSettingsNull(settingsRaw) {
		return PersonalLibraryUpdateSettings{}, errSavePersonalLibraryUpdate
	}
	var wire personalLibraryUpdateSettingsWire
	if err := json.Unmarshal(settingsRaw, &wire); err != nil {
		return PersonalLibraryUpdateSettings{}, errSavePersonalLibraryUpdate
	}
	settings, err := wire.value()
	if err != nil {
		return PersonalLibraryUpdateSettings{}, errSavePersonalLibraryUpdate
	}
	return settings, nil
}

func NormalizeGlobalLibrarySourceSettingsPatch(current GlobalLibrarySourceSettings, patch GlobalLibrarySourceSettingsPatch) (GlobalLibrarySourceSettingsPatch, error) {
	if patch.LocalSourcePath != nil {
		value := strings.TrimSpace(*patch.LocalSourcePath)
		patch.LocalSourcePath = &value
	}
	if patch.URL != nil {
		value := strings.TrimSpace(*patch.URL)
		patch.URL = &value
	}
	if patch.SessionName != nil {
		value := strings.TrimSpace(*patch.SessionName)
		patch.SessionName = &value
	}
	if err := validateGlobalLibrarySourceSettingsFields(patch); err != nil {
		return GlobalLibrarySourceSettingsPatch{}, err
	}

	enabled := current.FlareSolverr.Enabled
	if patch.Enabled != nil {
		enabled = *patch.Enabled
	}
	flareURL := current.FlareSolverr.URL
	if patch.URL != nil {
		flareURL = *patch.URL
	}
	if (patch.Enabled != nil || patch.URL != nil) && enabled && flareURL == "" {
		return GlobalLibrarySourceSettingsPatch{}, errors.New("启用 FlareSolverr 前请填写地址")
	}
	return patch, nil
}

func validateGlobalLibrarySourceSettingsFields(patch GlobalLibrarySourceSettingsPatch) error {
	if patch.UpdateInterval != nil {
		value := *patch.UpdateInterval
		if math.IsNaN(value) || math.IsInf(value, 0) || !isLibraryUpdateInterval(value) {
			return errors.New("自动检查更新间隔无效")
		}
	}
	if patch.MaxSourcesInParallel != nil && (*patch.MaxSourcesInParallel < 1 || *patch.MaxSourcesInParallel > 20) {
		return errors.New("图源并发数须在 1 到 20 之间")
	}
	if patch.LocalSourcePath != nil && strings.ContainsRune(*patch.LocalSourcePath, 0) {
		return errors.New("本机图源目录包含无效字符")
	}

	flare := patch.FlareSolverrSettingsPatch
	if flare.URL != nil && *flare.URL != "" {
		u, err := url.Parse(*flare.URL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" {
			return errors.New("FlareSolverr 地址须是有效的 HTTP 或 HTTPS 地址")
		}
	}
	if flare.Timeout != nil && (*flare.Timeout < 0 || *flare.Timeout > math.MaxInt32) {
		return errors.New("FlareSolverr 超时须为非负整数")
	}
	if flare.SessionName != nil && strings.ContainsRune(*flare.SessionName, 0) {
		return errors.New("FlareSolverr 会话名包含无效字符")
	}
	if flare.SessionTTL != nil && (*flare.SessionTTL < 0 || *flare.SessionTTL > math.MaxInt32) {
		return errors.New("FlareSolverr 会话时长须为非负整数")
	}
	return nil
}

func isLibraryUpdateInterval(value float64) bool {
	switch value {
	case 0, 6, 12, 24, 48, 72, 168:
		return true
	default:
		return false
	}
}

type librarySourceSettingsAccountWire struct {
	ID          *int      `json:"id"`
	Roles       *[]string `json:"roles"`
	Permissions *[]string `json:"permissions"`
}

func (w librarySourceSettingsAccountWire) value() (LibrarySourceSettingsAccess, error) {
	if w.ID == nil || w.Roles == nil || w.Permissions == nil || *w.ID < 0 {
		return LibrarySourceSettingsAccess{}, errLibrarySourceSettingsResponse
	}
	access := LibrarySourceSettingsAccess{UserID: *w.ID}
	for _, role := range *w.Roles {
		if role == "ADMIN" {
			access.CanManageGlobal = true
		}
	}
	for _, permission := range *w.Permissions {
		if permission == "MANAGE_SETTINGS" {
			access.CanManageGlobal = true
		}
	}
	return access, nil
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

func (w globalLibrarySourceSettingsWire) value() (GlobalLibrarySourceSettings, error) {
	if w.UpdateInterval == nil || w.MaxSourcesInParallel == nil || w.LocalSourcePath == nil || w.KCEFEnabled == nil ||
		w.FlareEnabled == nil || w.FlareURL == nil || w.FlareTimeout == nil || w.FlareSessionName == nil ||
		w.FlareSessionTTL == nil || w.FlareFallback == nil {
		return GlobalLibrarySourceSettings{}, errLibrarySourceSettingsResponse
	}
	return GlobalLibrarySourceSettings{
		UpdateInterval:       *w.UpdateInterval,
		MaxSourcesInParallel: *w.MaxSourcesInParallel,
		LocalSourcePath:      *w.LocalSourcePath,
		KCEFEnabled:          *w.KCEFEnabled,
		FlareSolverr: FlareSolverrSettings{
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

func (w personalLibraryUpdateSettingsWire) value() (PersonalLibraryUpdateSettings, error) {
	if w.ExcludeUnreadChapters == nil || w.ExcludeNotStarted == nil || w.ExcludeCompleted == nil || w.UpdateMangas == nil {
		return PersonalLibraryUpdateSettings{}, errLibrarySourceSettingsResponse
	}
	return PersonalLibraryUpdateSettings{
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

func (w legacyLibrarySourceSettingsWire) value() (LibrarySourceSettingsSnapshot, error) {
	global, err := w.globalLibrarySourceSettingsWire.value()
	if err != nil {
		return LibrarySourceSettingsSnapshot{}, err
	}
	personal, err := w.personalLibraryUpdateSettingsWire.value()
	if err != nil {
		return LibrarySourceSettingsSnapshot{}, err
	}
	return LibrarySourceSettingsSnapshot{Global: &global, Personal: &personal}, nil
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

func isLegacyLibrarySourceSettingsAccountError(err error) bool {
	var list gqlerror.List
	if !errors.As(err, &list) || len(list) == 0 {
		return false
	}
	for _, item := range list {
		if item == nil || !isLegacyLibrarySourceSettingsAccountMessage(item.Message) {
			return false
		}
	}
	return true
}

func isLegacyLibrarySourceSettingsAccountMessage(message string) bool {
	message = strings.ToLower(message)
	validation := strings.Contains(message, "validation") ||
		strings.Contains(message, "cannot query field") ||
		strings.Contains(message, "fieldundefined") ||
		strings.Contains(message, "unknown field")
	if !validation {
		return false
	}
	unknown := strings.Contains(message, "undefined") ||
		strings.Contains(message, "unknown") ||
		strings.Contains(message, "cannot query field") ||
		strings.Contains(message, "does not exist") ||
		strings.Contains(message, "not defined") ||
		strings.Contains(message, "not found")
	if !unknown {
		return false
	}
	for _, field := range []string{"user", "roles", "permissions"} {
		if librarySourceSettingsMessageNamesMissingField(message, field) {
			return true
		}
	}
	return false
}

func librarySourceSettingsMessageNamesMissingField(message, field string) bool {
	patterns := []string{
		"cannot query field '" + field + "'",
		`cannot query field "` + field + `"`,
		"cannot query field `" + field + "`",
		"field '" + field + "'",
		`field "` + field + `"`,
		"field `" + field + "`",
		"fieldundefined@[" + field + "]",
		"fieldundefined@[" + field + " ",
	}
	for _, pattern := range patterns {
		if strings.Contains(message, pattern) {
			return true
		}
	}
	return false
}
