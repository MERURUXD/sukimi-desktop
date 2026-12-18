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
	errDownloadSettingsAccess   = errors.New("could not read download settings permissions")
	errGlobalDownloadSettings   = errors.New("could not read global download settings")
	errPersonalDownloadSettings = errors.New("could not read personal download settings")
	errSaveGlobalSettings       = errors.New("could not save global download settings")
	errSavePersonalSettings     = errors.New("could not save personal download settings")
	errDownloadSettingsResponse = errors.New("incomplete download settings response")
)

func ReadDownloadSettingsAccess(ctx context.Context, c graphql.Client) (backend.DownloadSettingsAccess, error) {
	r, err := DownloadSettingsAccount(ctx, c)
	if err != nil {
		if isLegacyAccountError(err) {
			return backend.DownloadSettingsAccess{Legacy: true, CanManageGlobal: true}, nil
		}
		return backend.DownloadSettingsAccess{}, errDownloadSettingsAccess
	}
	access, err := r.User.value()
	if err != nil {
		return backend.DownloadSettingsAccess{}, errDownloadSettingsAccess
	}
	return access, nil
}

func ReadGlobalDownloadSettings(ctx context.Context, c graphql.Client) (backend.GlobalDownloadSettings, error) {
	r, err := GlobalDownloadSettingsRead(ctx, c)
	if err != nil {
		return backend.GlobalDownloadSettings{}, errGlobalDownloadSettings
	}
	settings, err := r.Settings.value()
	if err != nil {
		return backend.GlobalDownloadSettings{}, errGlobalDownloadSettings
	}
	return settings, nil
}

func ReadPersonalDownloadSettings(ctx context.Context, c graphql.Client, legacy bool) (backend.PersonalDownloadSettings, error) {
	if legacy {
		r, err := LegacyDownloadSettingsRead(ctx, c)
		if err != nil {
			return backend.PersonalDownloadSettings{}, errPersonalDownloadSettings
		}
		settings, err := r.Settings.value()
		if err != nil {
			return backend.PersonalDownloadSettings{}, errPersonalDownloadSettings
		}
		return settings, nil
	}

	r, err := PersonalDownloadSettingsRead(ctx, c)
	if err != nil {
		return backend.PersonalDownloadSettings{}, errPersonalDownloadSettings
	}
	settings, err := r.UserSettings.value()
	if err != nil {
		return backend.PersonalDownloadSettings{}, errPersonalDownloadSettings
	}
	return settings, nil
}

func SaveGlobalDownloadSettings(ctx context.Context, c graphql.Client, p backend.GlobalDownloadSettingsPatch) (backend.GlobalDownloadSettings, error) {
	r, err := GlobalDownloadSettingsWrite(ctx, c, globalDownloadSettingsPatchWire{
		Path: p.Path, CBZ: p.CBZ, Conversions: downloadConversionsWire(p.Conversions),
	})
	if err != nil {
		return backend.GlobalDownloadSettings{}, errSaveGlobalSettings
	}
	settings, err := r.SetSettings.Settings.value()
	if err != nil {
		return backend.GlobalDownloadSettings{}, errSaveGlobalSettings
	}
	return settings, nil
}

func SavePersonalDownloadSettings(ctx context.Context, c graphql.Client, legacy bool, patch backend.PersonalDownloadSettingsPatch) (backend.PersonalDownloadSettings, error) {
	p := personalDownloadSettingsPatchWire{
		Auto: patch.Auto, SkipUnread: patch.SkipUnread, IgnoreReuploads: patch.IgnoreReuploads,
		Limit: patch.Limit, Conversions: downloadConversionsWire(patch.Conversions),
	}
	if legacy {
		r, err := LegacyDownloadSettingsWrite(ctx, c, p)
		if err != nil {
			return backend.PersonalDownloadSettings{}, errSavePersonalSettings
		}
		settings, err := r.SetSettings.Settings.value()
		if err != nil {
			return backend.PersonalDownloadSettings{}, errSavePersonalSettings
		}
		return settings, nil
	}

	r, err := PersonalDownloadSettingsWrite(ctx, c, p)
	if err != nil {
		return backend.PersonalDownloadSettings{}, errSavePersonalSettings
	}
	settings, err := r.SetUserSettings.UserSettings.value()
	if err != nil {
		return backend.PersonalDownloadSettings{}, errSavePersonalSettings
	}
	return settings, nil
}

type downloadConversionWire struct {
	MIMEType string   `json:"mimeType"`
	Target   string   `json:"target"`
	Quality  *float64 `json:"compressionLevel"`
}

func downloadConversionsWire(rules *[]backend.DownloadConversion) *[]downloadConversionWire {
	if rules == nil {
		return nil
	}
	out := make([]downloadConversionWire, len(*rules))
	for i, rule := range *rules {
		out[i] = downloadConversionWire(rule)
	}
	return &out
}

type globalDownloadSettingsPatchWire struct {
	Path        *string                   `json:"downloadsPath,omitempty"`
	CBZ         *bool                     `json:"downloadAsCbz,omitempty"`
	Conversions *[]downloadConversionWire `json:"downloadConversions,omitempty"`
}

type personalDownloadSettingsPatchWire struct {
	Auto            *bool                     `json:"autoDownloadNewChapters,omitempty"`
	SkipUnread      *bool                     `json:"excludeEntryWithUnreadChapters,omitempty"`
	IgnoreReuploads *bool                     `json:"autoDownloadIgnoreReUploads,omitempty"`
	Limit           *int                      `json:"autoDownloadNewChaptersLimit,omitempty"`
	Conversions     *[]downloadConversionWire `json:"serveConversions,omitempty"`
}

type globalDownloadSettingsWire struct {
	Path        *string                             `json:"downloadsPath"`
	CBZ         *bool                               `json:"downloadAsCbz"`
	Conversions *downloadSettingsConversionListWire `json:"downloadConversions"`
}

func (w globalDownloadSettingsWire) value() (backend.GlobalDownloadSettings, error) {
	if w.Path == nil || w.CBZ == nil || w.Conversions == nil {
		return backend.GlobalDownloadSettings{}, errDownloadSettingsResponse
	}
	conversions, err := w.Conversions.value()
	if err != nil {
		return backend.GlobalDownloadSettings{}, err
	}
	return backend.GlobalDownloadSettings{
		Path:        *w.Path,
		CBZ:         *w.CBZ,
		Conversions: conversions,
	}, nil
}

type personalDownloadSettingsWire struct {
	Auto            *bool                               `json:"autoDownloadNewChapters"`
	SkipUnread      *bool                               `json:"excludeEntryWithUnreadChapters"`
	IgnoreReuploads *bool                               `json:"autoDownloadIgnoreReUploads"`
	Limit           *int                                `json:"autoDownloadNewChaptersLimit"`
	Conversions     *downloadSettingsConversionListWire `json:"serveConversions"`
}

func (w personalDownloadSettingsWire) value() (backend.PersonalDownloadSettings, error) {
	if w.Auto == nil || w.SkipUnread == nil || w.IgnoreReuploads == nil || w.Limit == nil || w.Conversions == nil {
		return backend.PersonalDownloadSettings{}, errDownloadSettingsResponse
	}
	conversions, err := w.Conversions.value()
	if err != nil {
		return backend.PersonalDownloadSettings{}, err
	}
	return backend.PersonalDownloadSettings{
		Auto:            *w.Auto,
		SkipUnread:      *w.SkipUnread,
		IgnoreReuploads: *w.IgnoreReuploads,
		Limit:           *w.Limit,
		Conversions:     conversions,
	}, nil
}

type downloadSettingsConversionListWire []downloadSettingsConversionWire

func (w downloadSettingsConversionListWire) value() (backend.DownloadConversionList, error) {
	out := backend.DownloadConversionList{Rules: make([]backend.DownloadConversion, len(w))}
	for i, rule := range w {
		conversion, advanced, err := rule.value()
		if err != nil {
			return backend.DownloadConversionList{}, err
		}
		out.Rules[i] = conversion
		if advanced {
			out.HasAdvancedOptions = true
		}
	}
	return out, nil
}

type downloadSettingsConversionWire struct {
	MIMEType       *string         `json:"mimeType"`
	Target         *string         `json:"target"`
	Quality        json.RawMessage `json:"compressionLevel"`
	CallTimeout    json.RawMessage `json:"callTimeout"`
	ConnectTimeout json.RawMessage `json:"connectTimeout"`
	Headers        json.RawMessage `json:"headers"`
}

func (w downloadSettingsConversionWire) value() (backend.DownloadConversion, bool, error) {
	if w.MIMEType == nil || w.Target == nil ||
		w.Quality == nil || w.CallTimeout == nil || w.ConnectTimeout == nil || w.Headers == nil {
		return backend.DownloadConversion{}, false, errDownloadSettingsResponse
	}
	quality, err := downloadSettingsNullableFloat(w.Quality)
	if err != nil {
		return backend.DownloadConversion{}, false, err
	}
	callTimeout, err := downloadSettingsNullableString(w.CallTimeout)
	if err != nil {
		return backend.DownloadConversion{}, false, err
	}
	connectTimeout, err := downloadSettingsNullableString(w.ConnectTimeout)
	if err != nil {
		return backend.DownloadConversion{}, false, err
	}
	hasHeaders, err := downloadSettingsHeadersPresent(w.Headers)
	if err != nil {
		return backend.DownloadConversion{}, false, err
	}
	return backend.DownloadConversion{
		MIMEType: *w.MIMEType,
		Target:   *w.Target,
		Quality:  quality,
	}, callTimeout != nil || connectTimeout != nil || hasHeaders, nil
}

func downloadSettingsNullableFloat(raw json.RawMessage) (*float64, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var value float64
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, errDownloadSettingsResponse
	}
	return &value, nil
}

func downloadSettingsNullableString(raw json.RawMessage) (*string, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, errDownloadSettingsResponse
	}
	return &value, nil
}

func downloadSettingsHeadersPresent(raw json.RawMessage) (bool, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return false, nil
	}
	var headers []json.RawMessage
	if err := json.Unmarshal(raw, &headers); err != nil {
		return false, errDownloadSettingsResponse
	}
	return len(headers) > 0, nil
}
