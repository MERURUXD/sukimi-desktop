package apitest

import (
	"encoding/json"
	"fmt"
)

type downloadSettingsState struct {
	legacy, admin, manage bool
	global                downloadSettingsValues
	personal              personalDownloadSettingsValues
	legacyPersonal        personalDownloadSettingsValues
}

type downloadSettingsValues struct {
	downloadsPath       string
	downloadAsCbz       bool
	downloadConversions []downloadConversion
}

type personalDownloadSettingsValues struct {
	autoDownloadNewChapters        bool
	excludeEntryWithUnreadChapters bool
	autoDownloadIgnoreReUploads    bool
	autoDownloadNewChaptersLimit   int
	serveConversions               []downloadConversion
}

type downloadConversion struct {
	mimeType, target string
	compressionLevel *float64
	callTimeout      *string
	connectTimeout   *string
	headers          []downloadConversionHeader
}

type downloadConversionHeader struct {
	typename string
}

func newDownloadSettingsState() *downloadSettingsState {
	return &downloadSettingsState{
		admin: true,
		global: downloadSettingsValues{
			downloadsPath:       "/demo/downloads",
			downloadConversions: []downloadConversion{},
		},
		personal: personalDownloadSettingsValues{
			serveConversions: []downloadConversion{},
		},
		legacyPersonal: personalDownloadSettingsValues{
			serveConversions: []downloadConversion{},
		},
	}
}

func (f *Server) downloadSettingsOrDefault() *downloadSettingsState {
	if f.downloadSettings == nil {
		f.downloadSettings = newDownloadSettingsState()
	}
	return f.downloadSettings
}

// SetDownloadSettingsAccount 配置当前账号的权限和旧版 schema 行为。
func (f *Server) SetDownloadSettingsAccount(legacy, admin, manage bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state := f.downloadSettingsOrDefault()
	state.legacy, state.admin, state.manage = legacy, admin, manage
}

// SetDownloadSettingsAdvanced 在全局或新账号个人设置里插入一条虚构的转换规则。
func (f *Server) SetDownloadSettingsAdvanced(personal bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state := f.downloadSettingsOrDefault()
	rule := advancedDownloadConversion()
	if personal {
		state.personal.serveConversions = append(state.personal.serveConversions, rule)
		return
	}
	state.global.downloadConversions = append(state.global.downloadConversions, rule)
}

func advancedDownloadConversion() downloadConversion {
	quality := 0.82
	callTimeout, connectTimeout := "PT30S", "PT5S"
	return downloadConversion{
		mimeType:         "image/webp",
		target:           "image/jpeg",
		compressionLevel: &quality,
		callTimeout:      &callTimeout,
		connectTimeout:   &connectTimeout,
		headers: []downloadConversionHeader{{
			typename: "SettingsDownloadConversionHeaderType",
		}},
	}
}

func (f *Server) serveDownloadSettings(op string, vars map[string]any) (string, bool) {
	state := f.downloadSettingsOrDefault()
	switch op {
	case "DownloadSettingsAccount":
		if state.legacy {
			return "!Cannot query field 'user' on type 'Query'", true
		}
		roles := []string{"USER"}
		if state.admin {
			roles = []string{"ADMIN"}
		}
		permissions := []string{}
		if state.manage {
			permissions = []string{"MANAGE_SETTINGS"}
		}
		return fmt.Sprintf(`{"user":{"id":%d,"roles":%s,"permissions":%s}}`,
			UserID, jsonValue(roles), jsonValue(permissions)), true
	case "GlobalDownloadSettingsRead":
		if !state.legacy && !state.admin && !state.manage {
			return "!没有 MANAGE_SETTINGS 权限（测试）", true
		}
		return `{"settings":` + jsonValue(state.global) + `}`, true
	case "GlobalDownloadSettingsWrite":
		if !state.legacy && !state.admin && !state.manage {
			return "!没有 MANAGE_SETTINGS 权限（测试）", true
		}
		if f.failWrites {
			return "!写入失败（测试）", true
		}
		state.global.apply(patchFrom(vars))
		return `{"setSettings":{"settings":` + jsonValue(state.global) + `}}`, true
	case "PersonalDownloadSettingsRead":
		if state.legacy {
			return "!Cannot query field 'userSettings' on type 'Query'", true
		}
		return `{"userSettings":` + jsonValue(state.personal) + `}`, true
	case "PersonalDownloadSettingsWrite":
		if state.legacy {
			return "!Cannot query field 'setUserSettings' on type 'Mutation'", true
		}
		if f.failWrites {
			return "!写入失败（测试）", true
		}
		state.personal.apply(patchFrom(vars))
		return `{"setUserSettings":{"userSettings":` + jsonValue(state.personal) + `}}`, true
	case "LegacyDownloadSettingsRead":
		return `{"settings":` + jsonValue(state.legacyPersonal) + `}`, true
	case "LegacyDownloadSettingsWrite":
		if f.failWrites {
			return "!写入失败（测试）", true
		}
		state.legacyPersonal.apply(patchFrom(vars))
		return `{"setSettings":{"settings":` + jsonValue(state.legacyPersonal) + `}}`, true
	}
	return "", false
}

func patchFrom(vars map[string]any) map[string]any {
	patch, _ := vars["patch"].(map[string]any)
	return patch
}

func (s *downloadSettingsValues) apply(patch map[string]any) {
	if patch == nil {
		return
	}
	if value, ok := patch["downloadsPath"]; ok {
		s.downloadsPath, _ = value.(string)
	}
	if value, ok := patch["downloadAsCbz"]; ok {
		s.downloadAsCbz, _ = value.(bool)
	}
	if value, ok := patch["downloadConversions"]; ok {
		s.downloadConversions = parseDownloadConversions(value)
	}
}

func (s *personalDownloadSettingsValues) apply(patch map[string]any) {
	if patch == nil {
		return
	}
	if value, ok := patch["autoDownloadNewChapters"]; ok {
		s.autoDownloadNewChapters, _ = value.(bool)
	}
	if value, ok := patch["excludeEntryWithUnreadChapters"]; ok {
		s.excludeEntryWithUnreadChapters, _ = value.(bool)
	}
	if value, ok := patch["autoDownloadIgnoreReUploads"]; ok {
		s.autoDownloadIgnoreReUploads, _ = value.(bool)
	}
	if value, ok := patch["autoDownloadNewChaptersLimit"]; ok {
		s.autoDownloadNewChaptersLimit = intValue(value)
	}
	if value, ok := patch["serveConversions"]; ok {
		s.serveConversions = parseDownloadConversions(value)
	}
}

func parseDownloadConversions(value any) []downloadConversion {
	items, ok := value.([]any)
	if !ok {
		return []downloadConversion{}
	}
	out := make([]downloadConversion, 0, len(items))
	for _, item := range items {
		fields, ok := item.(map[string]any)
		if !ok {
			continue
		}
		conversion := downloadConversion{}
		conversion.mimeType, _ = fields["mimeType"].(string)
		conversion.target, _ = fields["target"].(string)
		conversion.compressionLevel = floatPointer(fields["compressionLevel"])
		conversion.callTimeout = stringPointer(fields["callTimeout"])
		conversion.connectTimeout = stringPointer(fields["connectTimeout"])
		conversion.headers = parseDownloadConversionHeaders(fields["headers"])
		out = append(out, conversion)
	}
	return out
}

func parseDownloadConversionHeaders(value any) []downloadConversionHeader {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]downloadConversionHeader, 0, len(items))
	for _, item := range items {
		fields, ok := item.(map[string]any)
		if !ok {
			continue
		}
		header := downloadConversionHeader{
			typename: stringValue(fields["__typename"]),
		}
		if header.typename == "" {
			header.typename = "SettingsDownloadConversionHeaderType"
		}
		out = append(out, header)
	}
	return out
}

func floatPointer(value any) *float64 {
	if value == nil {
		return nil
	}
	number, ok := value.(float64)
	if !ok {
		return nil
	}
	return &number
}

func stringPointer(value any) *string {
	if value == nil {
		return nil
	}
	text, ok := value.(string)
	if !ok {
		return nil
	}
	return &text
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func intValue(value any) int {
	number, ok := value.(float64)
	if !ok {
		return 0
	}
	return int(number)
}

func jsonValue(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func (s downloadSettingsValues) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		DownloadsPath       string               `json:"downloadsPath"`
		DownloadAsCbz       bool                 `json:"downloadAsCbz"`
		DownloadConversions []downloadConversion `json:"downloadConversions"`
	}{
		DownloadsPath:       s.downloadsPath,
		DownloadAsCbz:       s.downloadAsCbz,
		DownloadConversions: s.downloadConversions,
	})
}

func (s personalDownloadSettingsValues) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		AutoDownloadNewChapters        bool                 `json:"autoDownloadNewChapters"`
		ExcludeEntryWithUnreadChapters bool                 `json:"excludeEntryWithUnreadChapters"`
		AutoDownloadIgnoreReUploads    bool                 `json:"autoDownloadIgnoreReUploads"`
		AutoDownloadNewChaptersLimit   int                  `json:"autoDownloadNewChaptersLimit"`
		ServeConversions               []downloadConversion `json:"serveConversions"`
	}{
		AutoDownloadNewChapters:        s.autoDownloadNewChapters,
		ExcludeEntryWithUnreadChapters: s.excludeEntryWithUnreadChapters,
		AutoDownloadIgnoreReUploads:    s.autoDownloadIgnoreReUploads,
		AutoDownloadNewChaptersLimit:   s.autoDownloadNewChaptersLimit,
		ServeConversions:               s.serveConversions,
	})
}

func (c downloadConversion) MarshalJSON() ([]byte, error) {
	headers := c.headers
	if headers == nil {
		headers = []downloadConversionHeader{}
	}
	return json.Marshal(struct {
		MimeType         string                     `json:"mimeType"`
		Target           string                     `json:"target"`
		CompressionLevel *float64                   `json:"compressionLevel"`
		CallTimeout      *string                    `json:"callTimeout"`
		ConnectTimeout   *string                    `json:"connectTimeout"`
		Headers          []downloadConversionHeader `json:"headers"`
	}{
		MimeType:         c.mimeType,
		Target:           c.target,
		CompressionLevel: c.compressionLevel,
		CallTimeout:      c.callTimeout,
		ConnectTimeout:   c.connectTimeout,
		Headers:          headers,
	})
}

func (h downloadConversionHeader) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Typename string `json:"__typename"`
	}{Typename: h.typename})
}
