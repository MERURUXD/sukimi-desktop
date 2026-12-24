package suwayomi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

const (
	DefaultMaxBackupUploadBytes   int64 = 512 << 20
	DefaultMaxBackupDownloadBytes int64 = 512 << 20
	maxBackupGraphQLResponseBytes int64 = 4 << 20
	maxBackupPathBytes                  = 4096
	maxRestoreIDBytes                   = 256
)

type BackupFlags struct {
	IncludeCategories     *bool `json:"includeCategories,omitempty"`
	IncludeChapters       *bool `json:"includeChapters,omitempty"`
	IncludeClientData     *bool `json:"includeClientData,omitempty"`
	IncludeHistory        *bool `json:"includeHistory,omitempty"`
	IncludeManga          *bool `json:"includeManga,omitempty"`
	IncludeServerSettings *bool `json:"includeServerSettings,omitempty"`
	IncludeTracking       *bool `json:"includeTracking,omitempty"`
	IncludeUserSettings   *bool `json:"includeUserSettings,omitempty"`
}

// ValidatedBackup is issued only after successful multipart validation. Restore checks the file digest and session again.
type ValidatedBackup struct {
	valid           bool
	id              [32]byte
	name            string
	size            int64
	digest          [32]byte
	session         *Session
	sessionEpoch    int
	missingSources  []backend.MissingBackupSource
	missingTrackers []backend.MissingBackupTracker
}

func (v ValidatedBackup) Name() string {
	return v.name
}

func (v ValidatedBackup) Size() int64 {
	return v.size
}

func (v ValidatedBackup) MissingSources() []backend.MissingBackupSource {
	return append([]backend.MissingBackupSource(nil), v.missingSources...)
}

func (v ValidatedBackup) MissingTrackers() []backend.MissingBackupTracker {
	return append([]backend.MissingBackupTracker(nil), v.missingTrackers...)
}

// MetaAccounts returns nil because Suwayomi restores page bookmarks to their original accounts without prompting for an account.
func (v ValidatedBackup) MetaAccounts() []int { return nil }

// RestoreConfirmation authorizes one restore attempt for a specific validation result. Create it only after the user explicitly approves the restore.
type RestoreConfirmation struct {
	valid        bool
	validationID [32]byte
	options      backend.RestoreOptions
	state        *restoreConfirmationState
}

type restoreConfirmationState struct {
	used atomic.Bool
}

func (c RestoreConfirmation) Options() backend.RestoreOptions {
	return c.options
}

func (v ValidatedBackup) Confirm(options backend.RestoreOptions) RestoreConfirmation {
	if !v.valid {
		return RestoreConfirmation{}
	}
	return RestoreConfirmation{
		valid:        true,
		validationID: v.id,
		options:      options,
		state:        &restoreConfirmationState{},
	}
}

type RestoreJob struct {
	valid        bool
	id           string
	session      *Session
	sessionEpoch int
}

func (j RestoreJob) ID() string {
	return j.id
}

type BackupArtifact struct {
	rawURL       string
	name         string
	session      *Session
	sessionEpoch int
}

func (a BackupArtifact) Name() string {
	return a.name
}

type BackupClient struct {
	session                 *Session
	maxUploadBytes          int64
	maxDownloadBytes        int64
	maxGraphQLResponseBytes int64
	uploadTimeout           time.Duration
	beforeUploadSend        func()
}

func NewBackupClient(session *Session) *BackupClient {
	return &BackupClient{
		session:                 session,
		maxUploadBytes:          DefaultMaxBackupUploadBytes,
		maxDownloadBytes:        DefaultMaxBackupDownloadBytes,
		maxGraphQLResponseBytes: maxBackupGraphQLResponseBytes,
		uploadTimeout:           10 * time.Minute,
	}
}

func (b *BackupClient) ReadSettingsAccess(ctx context.Context) (backend.BackupSettingsAccess, error) {
	if b == nil || b.session == nil {
		return backend.BackupSettingsAccess{}, backend.ErrBackupNoSession
	}
	var data struct {
		User *settingsAccountWire `json:"user"`
	}
	err := b.graphQL(ctx, &graphql.Request{
		Query:     `query BackupSettingsAccount { user { id roles permissions } }`,
		OpName:    "BackupSettingsAccount",
		Variables: map[string]any{},
	}, &data)
	if err != nil {
		if backupBoundaryError(err) {
			return backend.BackupSettingsAccess{}, err
		}
		if isLegacyAccountError(err) {
			return backend.BackupSettingsAccess{Legacy: true, CanManageGlobal: true}, nil
		}
		return backend.BackupSettingsAccess{}, backend.ErrBackupSettingsAccess
	}
	if data.User == nil {
		return backend.BackupSettingsAccess{}, backend.ErrBackupSettingsAccess
	}
	access, err := data.User.value()
	if err != nil {
		return backend.BackupSettingsAccess{}, backend.ErrBackupSettingsAccess
	}
	return backend.BackupSettingsAccess{
		Legacy:          access.Legacy,
		CanManageGlobal: access.CanManageGlobal,
		UserID:          access.UserID,
	}, nil
}

func (b *BackupClient) ReadAutoBackupSettings(ctx context.Context, access backend.BackupSettingsAccess) (backend.AutoBackupSettings, error) {
	if b == nil || b.session == nil {
		return backend.AutoBackupSettings{}, backend.ErrBackupNoSession
	}
	if !access.CanManageGlobal {
		return backend.AutoBackupSettings{}, backend.ErrBackupPermission
	}
	settings, err := b.readAutoBackupSettings(ctx)
	if err != nil {
		if backupBoundaryError(err) {
			return backend.AutoBackupSettings{}, err
		}
		return backend.AutoBackupSettings{}, backend.ErrBackupSettings
	}
	if access.Legacy {
		return settings, nil
	}
	var extra struct {
		Settings *struct {
			IncludeUserSettings *bool `json:"autoBackupIncludeUserSettings"`
		} `json:"settings"`
	}
	err = b.graphQL(ctx, &graphql.Request{
		Query:     `query AutoBackupUserSettings { settings { autoBackupIncludeUserSettings } }`,
		OpName:    "AutoBackupUserSettings",
		Variables: map[string]any{},
	}, &extra)
	if err != nil || extra.Settings == nil || extra.Settings.IncludeUserSettings == nil {
		if backupBoundaryError(err) {
			return backend.AutoBackupSettings{}, err
		}
		return backend.AutoBackupSettings{}, backend.ErrBackupSettings
	}
	settings.IncludeUserSettings = copyBool(extra.Settings.IncludeUserSettings)
	return settings, nil
}

func (b *BackupClient) SaveAutoBackupSettings(
	ctx context.Context,
	expected backend.BackupSettingsAccess,
	patch backend.AutoBackupSettingsPatch,
) (backend.AutoBackupSettings, error) {
	if b == nil || b.session == nil {
		return backend.AutoBackupSettings{}, backend.ErrBackupNoSession
	}
	if !expected.CanManageGlobal {
		return backend.AutoBackupSettings{}, backend.ErrBackupPermission
	}
	now, err := b.ReadSettingsAccess(ctx)
	if err != nil || now != expected {
		return backend.AutoBackupSettings{}, backend.ErrBackupSettingsChanged
	}
	patch, err = normalizeAutoBackupPatch(patch)
	if err != nil {
		return backend.AutoBackupSettings{}, err
	}
	if expected.Legacy && patch.IncludeUserSettings != nil {
		return backend.AutoBackupSettings{}, backend.ErrBackupLegacyUserSwitch
	}
	if emptyAutoBackupPatch(patch) {
		return backend.AutoBackupSettings{}, backend.ErrBackupNoChanges
	}

	query := `mutation SaveLegacyAutoBackupSettings($input: SetSettingsInput!) {
  setSettings(input: $input) {
    settings {
      backupInterval backupTime backupTTL backupPath
      autoBackupIncludeManga autoBackupIncludeCategories autoBackupIncludeChapters
      autoBackupIncludeHistory autoBackupIncludeTracking autoBackupIncludeClientData
      autoBackupIncludeServerSettings
    }
  }
}`
	opName := "SaveLegacyAutoBackupSettings"
	if !expected.Legacy {
		query = `mutation SaveAutoBackupSettings($input: SetSettingsInput!) {
  setSettings(input: $input) {
    settings {
      backupInterval backupTime backupTTL backupPath
      autoBackupIncludeManga autoBackupIncludeCategories autoBackupIncludeChapters
      autoBackupIncludeHistory autoBackupIncludeTracking autoBackupIncludeClientData
      autoBackupIncludeServerSettings autoBackupIncludeUserSettings
    }
  }
}`
		opName = "SaveAutoBackupSettings"
	}
	var data struct {
		SetSettings *struct {
			Settings *autoBackupSettingsWire `json:"settings"`
		} `json:"setSettings"`
	}
	err = b.graphQL(ctx, &graphql.Request{
		Query:  query,
		OpName: opName,
		Variables: map[string]any{
			"input": map[string]any{"settings": autoBackupSettingsPatchWire(patch)},
		},
	}, &data)
	if err != nil || data.SetSettings == nil || data.SetSettings.Settings == nil {
		if backupBoundaryError(err) {
			return backend.AutoBackupSettings{}, err
		}
		return backend.AutoBackupSettings{}, backend.ErrBackupRequestFailed
	}
	settings, err := data.SetSettings.Settings.value()
	if err != nil {
		return backend.AutoBackupSettings{}, backend.ErrBackupNotConfirmed
	}
	if expected.Legacy {
		settings.IncludeUserSettings = nil
	}
	if !autoBackupMatchesPatch(settings, patch) {
		return backend.AutoBackupSettings{}, backend.ErrBackupNotConfirmed
	}
	return settings, nil
}

func (b *BackupClient) CreateBackup(ctx context.Context, flags *BackupFlags) (BackupArtifact, error) {
	if b == nil || b.session == nil {
		return BackupArtifact{}, backend.ErrBackupNoSession
	}
	epoch := b.session.currentEpoch()
	input := map[string]any{}
	if flags != nil {
		input["flags"] = flags
	}
	var data struct {
		CreateBackup *struct {
			URL *string `json:"url"`
		} `json:"createBackup"`
	}
	err := b.graphQLAt(ctx, &graphql.Request{
		Query: `mutation CreateBackup($input: CreateBackupInput!) {
  createBackup(input: $input) { url }
}`,
		OpName:    "CreateBackup",
		Variables: map[string]any{"input": input},
	}, &data, epoch)
	if err != nil || data.CreateBackup == nil || data.CreateBackup.URL == nil || *data.CreateBackup.URL == "" {
		// Propagate specific errors so the UI can distinguish them from a generic backup request failure.
		if err != nil && !errors.Is(err, backend.ErrBackupRequestFailed) {
			return BackupArtifact{}, err
		}
		if backupBoundaryError(err) {
			return BackupArtifact{}, err
		}
		return BackupArtifact{}, backend.ErrBackupRequestFailed
	}
	return newBackupArtifact(b.session, epoch, *data.CreateBackup.URL)
}

func (b *BackupClient) DownloadBackup(ctx context.Context, artifact BackupArtifact, dst io.Writer) error {
	if b == nil || b.session == nil {
		return backend.ErrBackupNoSession
	}
	if dst == nil {
		return backend.ErrBackupDownloadWrite
	}
	if artifact.session != b.session || artifact.sessionEpoch != b.session.currentEpoch() {
		return backend.ErrBackupSessionChanged
	}
	target, err := backupURLForSession(b.session.base, artifact.rawURL)
	if err != nil {
		return err
	}
	tok, epoch, err := b.session.tokenAndEpoch(ctx)
	if err != nil {
		return backupSessionError(err)
	}
	client := b.httpClient(0, true)
	for attempt := 0; ; attempt++ {
		req, err := b.request(ctx, http.MethodGet, target.String(), nil, tok, "")
		if err != nil {
			return backend.ErrBackupDownloadFailed
		}
		if epoch != artifact.sessionEpoch || b.session.currentEpoch() != epoch {
			return backend.ErrBackupSessionChanged
		}
		res, err := client.Do(req)
		if err != nil {
			if errors.Is(err, backend.ErrBackupCrossOrigin) {
				return backend.ErrBackupCrossOrigin
			}
			return backend.ErrBackupDownloadFailed
		}
		if res.StatusCode == http.StatusUnauthorized && attempt == 0 && b.session.auth != backend.AuthNone {
			res.Body.Close()
			b.session.rejectAt(tok, epoch)
			tok, err = b.session.refreshAt(ctx, tok, epoch)
			if err != nil {
				return backupSessionError(err)
			}
			if b.session.currentEpoch() != epoch {
				return backend.ErrBackupSessionChanged
			}
			continue
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return backend.ErrBackupDownloadFailed
		}
		if res.ContentLength > b.maxDownloadBytes {
			return backend.ErrBackupTooLarge
		}
		limited := &backupDownloadWriter{writer: dst, remaining: b.maxDownloadBytes}
		_, err = io.Copy(limited, res.Body)
		if errors.Is(err, backend.ErrBackupTooLarge) {
			return backend.ErrBackupTooLarge
		}
		if err != nil {
			return backend.ErrBackupDownloadWrite
		}
		if b.session.currentEpoch() != epoch {
			return backend.ErrBackupSessionChanged
		}
		return nil
	}
}

func (b *BackupClient) ValidateBackup(
	ctx context.Context,
	file io.ReadSeeker,
	name string,
) (ValidatedBackup, error) {
	if b == nil || b.session == nil {
		return ValidatedBackup{}, backend.ErrBackupNoSession
	}
	epoch := b.session.currentEpoch()
	size, err := backupFileSize(file, b.maxUploadBytes)
	if err != nil {
		return ValidatedBackup{}, err
	}
	variables := map[string]any{
		"input": map[string]any{"backup": nil},
	}
	uploaded, err := b.upload(ctx, "ValidateBackup", `query ValidateBackup($input: ValidateBackupInput!) {
  validateBackup(input: $input) {
    missingSources { id name }
    missingTrackers { name }
  }
}`, variables, file, size, name, epoch, nil)
	if err != nil {
		if errors.Is(err, backend.ErrBackupUploadFailed) {
			return ValidatedBackup{}, backend.ErrBackupValidation
		}
		return ValidatedBackup{}, err
	}
	validationID := [32]byte{}
	if _, err := rand.Read(validationID[:]); err != nil {
		return ValidatedBackup{}, backend.ErrBackupValidation
	}
	return ValidatedBackup{
		valid:           true,
		id:              validationID,
		name:            safeBackupName(name),
		size:            size,
		digest:          uploaded.digest,
		session:         b.session,
		sessionEpoch:    uploaded.epoch,
		missingSources:  append([]backend.MissingBackupSource(nil), uploaded.missingSources...),
		missingTrackers: append([]backend.MissingBackupTracker(nil), uploaded.missingTrackers...),
	}, nil
}

func (b *BackupClient) RestoreBackup(
	ctx context.Context,
	validated ValidatedBackup,
	file io.ReadSeeker,
	confirmation RestoreConfirmation,
) (RestoreJob, error) {
	if b == nil || b.session == nil {
		return RestoreJob{}, backend.ErrBackupNoSession
	}
	if !validated.valid || !confirmation.valid || confirmation.validationID != validated.id {
		return RestoreJob{}, backend.ErrBackupConfirmation
	}
	if confirmation.state == nil || !confirmation.state.used.CompareAndSwap(false, true) {
		return RestoreJob{}, backend.ErrBackupConfirmation
	}
	if validated.session != b.session || validated.sessionEpoch != b.session.currentEpoch() {
		return RestoreJob{}, backend.ErrBackupSessionChanged
	}
	size, err := backupFileSize(file, b.maxUploadBytes)
	if err != nil {
		return RestoreJob{}, err
	}
	if size != validated.size {
		return RestoreJob{}, backend.ErrBackupChanged
	}
	access, err := b.ReadSettingsAccess(ctx)
	if err != nil {
		return RestoreJob{}, err
	}
	if access.Legacy && confirmation.options.IncludeUserSettings {
		return RestoreJob{}, backend.ErrBackupLegacyUserSwitch
	}
	flags := map[string]any{
		"includeServerSettings": confirmation.options.IncludeServerSettings,
	}
	if !access.Legacy {
		flags["includeUserSettings"] = confirmation.options.IncludeUserSettings
	}
	variables := map[string]any{
		"input": map[string]any{
			"backup": nil,
			"flags":  flags,
		},
	}
	uploaded, err := b.upload(ctx, "RestoreBackup", `mutation RestoreBackup($input: RestoreBackupInput!) {
  restoreBackup(input: $input) { id }
}`, variables, file, size, validated.name, validated.sessionEpoch, &validated.digest)
	if err != nil {
		if errors.Is(err, backend.ErrBackupUploadFailed) {
			return RestoreJob{}, backend.ErrBackupRestoreFailed
		}
		return RestoreJob{}, err
	}
	return RestoreJob{
		valid:        true,
		id:           uploaded.restoreID,
		session:      b.session,
		sessionEpoch: uploaded.epoch,
	}, nil
}

func (b *BackupClient) RestoreStatus(ctx context.Context, job RestoreJob) (backend.RestoreStatus, error) {
	if b == nil || b.session == nil {
		return backend.RestoreStatus{}, backend.ErrBackupNoSession
	}
	if !job.valid || job.session != b.session || job.sessionEpoch != b.session.currentEpoch() {
		return backend.RestoreStatus{}, backend.ErrBackupSessionChanged
	}
	type progress struct {
		State         *string `json:"state"`
		MangaProgress *int    `json:"mangaProgress"`
		TotalManga    *int    `json:"totalManga"`
	}
	// After a successful query, an explicit null restoreStatus means the job was not found. An omitted status or missing required fields means it could not be read.
	data := struct {
		RestoreStatus *progress `json:"restoreStatus"`
	}{RestoreStatus: &progress{}}
	err := b.graphQLAt(ctx, &graphql.Request{
		Query: `query RestoreStatus($id: String!) {
  restoreStatus(id: $id) { state mangaProgress totalManga }
}`,
		OpName:    "RestoreStatus",
		Variables: map[string]any{"id": job.id},
	}, &data, job.sessionEpoch)
	if err == nil && data.RestoreStatus == nil {
		return backend.RestoreStatus{}, backend.ErrNotFound
	}
	if err != nil ||
		data.RestoreStatus.State == nil || data.RestoreStatus.MangaProgress == nil || data.RestoreStatus.TotalManga == nil {
		if backupBoundaryError(err) {
			return backend.RestoreStatus{}, err
		}
		return backend.RestoreStatus{}, backend.ErrBackupRestoreStatus
	}
	state := backend.RestoreState(strings.ToLower(*data.RestoreStatus.State))
	if !validRestoreState(state) {
		return backend.RestoreStatus{}, backend.ErrBackupRestoreState
	}
	if *data.RestoreStatus.MangaProgress < 0 || *data.RestoreStatus.TotalManga < 0 ||
		(*data.RestoreStatus.TotalManga > 0 && *data.RestoreStatus.MangaProgress > *data.RestoreStatus.TotalManga) {
		return backend.RestoreStatus{}, backend.ErrBackupRestoreStatus
	}
	return backend.RestoreStatus{
		State:         state,
		MangaProgress: *data.RestoreStatus.MangaProgress,
		TotalManga:    *data.RestoreStatus.TotalManga,
	}, nil
}

func (b *BackupClient) readAutoBackupSettings(ctx context.Context) (backend.AutoBackupSettings, error) {
	var data struct {
		Settings *autoBackupSettingsWire `json:"settings"`
	}
	err := b.graphQL(ctx, &graphql.Request{
		Query: `query AutoBackupSettings {
  settings {
    backupInterval backupTime backupTTL backupPath
    autoBackupIncludeManga autoBackupIncludeCategories autoBackupIncludeChapters
    autoBackupIncludeHistory autoBackupIncludeTracking autoBackupIncludeClientData
    autoBackupIncludeServerSettings
  }
}`,
		OpName:    "AutoBackupSettings",
		Variables: map[string]any{},
	}, &data)
	if err != nil || data.Settings == nil {
		return backend.AutoBackupSettings{}, backend.ErrBackupSettings
	}
	return data.Settings.value()
}

type autoBackupSettingsPatchWire struct {
	BackupInterval        *int    `json:"backupInterval,omitempty"`
	BackupTime            *string `json:"backupTime,omitempty"`
	BackupTTL             *int    `json:"backupTTL,omitempty"`
	BackupPath            *string `json:"backupPath,omitempty"`
	IncludeManga          *bool   `json:"autoBackupIncludeManga,omitempty"`
	IncludeCategories     *bool   `json:"autoBackupIncludeCategories,omitempty"`
	IncludeChapters       *bool   `json:"autoBackupIncludeChapters,omitempty"`
	IncludeHistory        *bool   `json:"autoBackupIncludeHistory,omitempty"`
	IncludeTracking       *bool   `json:"autoBackupIncludeTracking,omitempty"`
	IncludeClientData     *bool   `json:"autoBackupIncludeClientData,omitempty"`
	IncludeServerSettings *bool   `json:"autoBackupIncludeServerSettings,omitempty"`
	IncludeUserSettings   *bool   `json:"autoBackupIncludeUserSettings,omitempty"`
}

type autoBackupSettingsWire struct {
	Interval              *int    `json:"backupInterval"`
	Time                  *string `json:"backupTime"`
	TTL                   *int    `json:"backupTTL"`
	Path                  *string `json:"backupPath"`
	IncludeManga          *bool   `json:"autoBackupIncludeManga"`
	IncludeCategories     *bool   `json:"autoBackupIncludeCategories"`
	IncludeChapters       *bool   `json:"autoBackupIncludeChapters"`
	IncludeHistory        *bool   `json:"autoBackupIncludeHistory"`
	IncludeTracking       *bool   `json:"autoBackupIncludeTracking"`
	IncludeClientData     *bool   `json:"autoBackupIncludeClientData"`
	IncludeServerSettings *bool   `json:"autoBackupIncludeServerSettings"`
	IncludeUserSettings   *bool   `json:"autoBackupIncludeUserSettings"`
}

func (w autoBackupSettingsWire) value() (backend.AutoBackupSettings, error) {
	if w.Interval == nil || w.Time == nil || w.TTL == nil || w.Path == nil ||
		w.IncludeManga == nil || w.IncludeCategories == nil || w.IncludeChapters == nil ||
		w.IncludeHistory == nil || w.IncludeTracking == nil || w.IncludeClientData == nil ||
		w.IncludeServerSettings == nil {
		return backend.AutoBackupSettings{}, backend.ErrBackupSettings
	}
	return backend.AutoBackupSettings{
		Interval:              *w.Interval,
		Time:                  *w.Time,
		TTL:                   *w.TTL,
		Path:                  *w.Path,
		IncludeManga:          *w.IncludeManga,
		IncludeCategories:     *w.IncludeCategories,
		IncludeChapters:       *w.IncludeChapters,
		IncludeHistory:        *w.IncludeHistory,
		IncludeTracking:       *w.IncludeTracking,
		IncludeClientData:     *w.IncludeClientData,
		IncludeServerSettings: *w.IncludeServerSettings,
		IncludeUserSettings:   copyBool(w.IncludeUserSettings),
	}, nil
}

func normalizeAutoBackupPatch(p backend.AutoBackupSettingsPatch) (backend.AutoBackupSettingsPatch, error) {
	p.BackupInterval = copyInt(p.BackupInterval)
	p.BackupTTL = copyInt(p.BackupTTL)
	p.BackupTime = copyString(p.BackupTime)
	p.BackupPath = copyString(p.BackupPath)
	p.IncludeManga = copyBool(p.IncludeManga)
	p.IncludeCategories = copyBool(p.IncludeCategories)
	p.IncludeChapters = copyBool(p.IncludeChapters)
	p.IncludeHistory = copyBool(p.IncludeHistory)
	p.IncludeTracking = copyBool(p.IncludeTracking)
	p.IncludeClientData = copyBool(p.IncludeClientData)
	p.IncludeServerSettings = copyBool(p.IncludeServerSettings)
	p.IncludeUserSettings = copyBool(p.IncludeUserSettings)
	if p.BackupInterval != nil && *p.BackupInterval < 0 ||
		p.BackupTTL != nil && *p.BackupTTL < 0 {
		return backend.AutoBackupSettingsPatch{}, backend.ErrBackupInvalidPatch
	}
	if p.BackupTime != nil && *p.BackupTime != "" {
		if _, err := time.Parse("15:04", *p.BackupTime); err != nil {
			return backend.AutoBackupSettingsPatch{}, backend.ErrBackupInvalidPatch
		}
	}
	if p.BackupPath != nil {
		*p.BackupPath = strings.TrimSpace(*p.BackupPath)
		if len(*p.BackupPath) > maxBackupPathBytes || !utf8.ValidString(*p.BackupPath) ||
			strings.ContainsRune(*p.BackupPath, 0) {
			return backend.AutoBackupSettingsPatch{}, backend.ErrBackupInvalidPatch
		}
	}
	return p, nil
}

func emptyAutoBackupPatch(p backend.AutoBackupSettingsPatch) bool {
	return p.BackupInterval == nil && p.BackupTime == nil && p.BackupTTL == nil && p.BackupPath == nil &&
		p.IncludeManga == nil && p.IncludeCategories == nil && p.IncludeChapters == nil &&
		p.IncludeHistory == nil && p.IncludeTracking == nil && p.IncludeClientData == nil &&
		p.IncludeServerSettings == nil && p.IncludeUserSettings == nil
}

func autoBackupMatchesPatch(settings backend.AutoBackupSettings, p backend.AutoBackupSettingsPatch) bool {
	return matchesBackupValue(p.BackupInterval, settings.Interval) &&
		matchesBackupValue(p.BackupTime, settings.Time) &&
		matchesBackupValue(p.BackupTTL, settings.TTL) &&
		matchesBackupValue(p.BackupPath, settings.Path) &&
		matchesBackupValue(p.IncludeManga, settings.IncludeManga) &&
		matchesBackupValue(p.IncludeCategories, settings.IncludeCategories) &&
		matchesBackupValue(p.IncludeChapters, settings.IncludeChapters) &&
		matchesBackupValue(p.IncludeHistory, settings.IncludeHistory) &&
		matchesBackupValue(p.IncludeTracking, settings.IncludeTracking) &&
		matchesBackupValue(p.IncludeClientData, settings.IncludeClientData) &&
		matchesBackupValue(p.IncludeServerSettings, settings.IncludeServerSettings) &&
		(p.IncludeUserSettings == nil ||
			settings.IncludeUserSettings != nil && *settings.IncludeUserSettings == *p.IncludeUserSettings)
}

func matchesBackupValue[T comparable](expected *T, got T) bool {
	return expected == nil || *expected == got
}

func copyBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func copyInt(value *int) *int {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func copyString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func newBackupArtifact(session *Session, epoch int, raw string) (BackupArtifact, error) {
	target, err := backupURLForSession(session.base, raw)
	if err != nil {
		return BackupArtifact{}, err
	}
	return BackupArtifact{
		rawURL:       target.String(),
		name:         backupNameFromURL(target),
		session:      session,
		sessionEpoch: epoch,
	}, nil
}

func backupURLForSession(base, raw string) (*url.URL, error) {
	baseURL, err := url.Parse(base)
	if err != nil || baseURL.Scheme == "" || baseURL.Host == "" || baseURL.User != nil {
		return nil, backend.ErrBackupURL
	}
	ref, err := url.Parse(raw)
	if err != nil || ref.User != nil {
		return nil, backend.ErrBackupURL
	}
	if ref.Scheme == "" && ref.Host != "" {
		return nil, backend.ErrBackupURL
	}
	target := ref
	if !ref.IsAbs() {
		target = baseURL.ResolveReference(ref)
	}
	if target.User != nil || !sameOriginURL(target, baseURL) {
		return nil, backend.ErrBackupCrossOrigin
	}
	target.Fragment = ""
	return target, nil
}

func mustParseURL(raw string) *url.URL {
	u, _ := url.Parse(raw)
	return u
}

func backupNameFromURL(target *url.URL) string {
	name := path.Base(target.Path)
	if name == "." || name == "/" || name == "" {
		return "backup.tachibk"
	}
	return safeBackupName(name)
}

func safeBackupName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == "/" {
		return "backup.tachibk"
	}
	return name
}

func backupFileSize(file io.ReadSeeker, limit int64) (int64, error) {
	if file == nil {
		return 0, backend.ErrBackupValidation
	}
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil || size < 0 {
		return 0, backend.ErrBackupValidation
	}
	if size == 0 {
		return 0, backend.ErrBackupEmpty
	}
	if size > limit {
		return 0, backend.ErrBackupTooLarge
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return 0, backend.ErrBackupValidation
	}
	return size, nil
}

type backupUploadResult struct {
	digest          [32]byte
	epoch           int
	missingSources  []backend.MissingBackupSource
	missingTrackers []backend.MissingBackupTracker
	restoreID       string
	err             error
}

func (b *BackupClient) upload(
	ctx context.Context,
	opName, query string,
	variables map[string]any,
	file io.ReadSeeker,
	size int64,
	name string,
	sessionEpoch int,
	expected *[32]byte,
) (backupUploadResult, error) {
	tok, epoch, err := b.session.tokenAndEpoch(ctx)
	if err != nil {
		return backupUploadResult{}, backupSessionError(err)
	}
	if epoch != sessionEpoch || b.session.currentEpoch() != epoch {
		return backupUploadResult{}, backend.ErrBackupSessionChanged
	}
	operations, err := json.Marshal(graphql.Request{
		Query:     query,
		OpName:    opName,
		Variables: variables,
	})
	if err != nil {
		return backupUploadResult{}, backend.ErrBackupUploadFailed
	}
	fileMap, _ := json.Marshal(map[string][]string{"0": {"variables.input.backup"}})

	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)
	contentType := writer.FormDataContentType()
	result := make(chan backupUploadResult, 1)
	go func() {
		digest := sha256.New()
		err := writer.WriteField("operations", string(operations))
		if err == nil {
			err = writer.WriteField("map", string(fileMap))
		}
		var part io.Writer
		if err == nil {
			part, err = writer.CreateFormFile("0", safeBackupName(name))
		}
		if err == nil {
			_, err = io.Copy(part, &backupDigestReader{
				reader:   file,
				hash:     digest,
				size:     size,
				expected: expected,
			})
		}
		if err == nil {
			err = writer.Close()
		}
		var sum [32]byte
		copy(sum[:], digest.Sum(nil))
		result <- backupUploadResult{digest: sum, epoch: epoch, err: err}
		_ = pw.CloseWithError(err)
	}()

	client := b.httpClient(b.uploadTimeout, false)
	req, err := b.request(ctx, http.MethodPost, b.session.base+"/api/graphql", pr, tok, contentType)
	if err != nil {
		pr.CloseWithError(err)
		<-result
		return backupUploadResult{}, backend.ErrBackupUploadFailed
	}
	if b.beforeUploadSend != nil {
		b.beforeUploadSend()
	}
	if b.session.currentEpoch() != epoch {
		pr.CloseWithError(backend.ErrBackupSessionChanged)
		<-result
		return backupUploadResult{}, backend.ErrBackupSessionChanged
	}
	// Once the whole file is sent, a missing answer no longer means that nothing happened.
	unanswered := backend.ErrBackupUploadFailed
	if opName == "RestoreBackup" {
		unanswered = backend.ErrBackupRestoreUnconfirmed
	}
	res, err := client.Do(req)
	if err != nil {
		pr.CloseWithError(err)
		uploaded := <-result
		if errors.Is(uploaded.err, backend.ErrBackupChanged) {
			return backupUploadResult{}, backend.ErrBackupChanged
		}
		if uploaded.err == nil {
			return backupUploadResult{}, unanswered
		}
		return backupUploadResult{}, backend.ErrBackupUploadFailed
	}
	defer res.Body.Close()
	uploaded := <-result
	if uploaded.err != nil {
		if errors.Is(uploaded.err, backend.ErrBackupChanged) {
			return backupUploadResult{}, backend.ErrBackupChanged
		}
		return backupUploadResult{}, backend.ErrBackupUploadFailed
	}
	if res.StatusCode == http.StatusUnauthorized {
		return backupUploadResult{}, backend.ErrBackupUploadUnauth
	}
	if res.StatusCode >= http.StatusInternalServerError {
		return backupUploadResult{}, unanswered
	}
	if res.StatusCode != http.StatusOK {
		return backupUploadResult{}, backend.ErrBackupUploadFailed
	}
	body, err := readLimitedBackupResponse(res.Body, b.maxGraphQLResponseBytes)
	if err != nil {
		if opName == "RestoreBackup" {
			err = unanswered
		}
		return backupUploadResult{}, err
	}
	envelope, err := decodeBackupEnvelope(body)
	if err != nil {
		return backupUploadResult{}, unanswered
	}
	data, err := backupEnvelopeData(envelope)
	if err != nil {
		return backupUploadResult{}, backend.ErrBackupUploadFailed
	}
	switch opName {
	case "ValidateBackup":
		var validation struct {
			ValidateBackup *struct {
				MissingSources *[]struct {
					ID   *string `json:"id"`
					Name *string `json:"name"`
				} `json:"missingSources"`
				MissingTrackers *[]struct {
					Name *string `json:"name"`
				} `json:"missingTrackers"`
			} `json:"validateBackup"`
		}
		if json.Unmarshal(data, &validation) != nil || validation.ValidateBackup == nil ||
			validation.ValidateBackup.MissingSources == nil || validation.ValidateBackup.MissingTrackers == nil {
			return backupUploadResult{}, backend.ErrBackupValidationResult
		}
		sources := make([]backend.MissingBackupSource, 0, len(*validation.ValidateBackup.MissingSources))
		for _, source := range *validation.ValidateBackup.MissingSources {
			if source.ID == nil || *source.ID == "" || source.Name == nil || *source.Name == "" {
				return backupUploadResult{}, backend.ErrBackupValidationResult
			}
			sources = append(sources, backend.MissingBackupSource{ID: *source.ID, Name: *source.Name})
		}
		trackers := make([]backend.MissingBackupTracker, 0, len(*validation.ValidateBackup.MissingTrackers))
		for _, tracker := range *validation.ValidateBackup.MissingTrackers {
			if tracker.Name == nil || *tracker.Name == "" {
				return backupUploadResult{}, backend.ErrBackupValidationResult
			}
			trackers = append(trackers, backend.MissingBackupTracker{Name: *tracker.Name})
		}
		uploaded.missingSources, uploaded.missingTrackers = sources, trackers
	case "RestoreBackup":
		var restore struct {
			RestoreBackup *struct {
				ID *string `json:"id"`
			} `json:"restoreBackup"`
		}
		if json.Unmarshal(data, &restore) != nil || restore.RestoreBackup == nil ||
			restore.RestoreBackup.ID == nil || *restore.RestoreBackup.ID == "" ||
			len(*restore.RestoreBackup.ID) > maxRestoreIDBytes {
			return backupUploadResult{}, backend.ErrBackupRestoreResult
		}
		uploaded.restoreID = *restore.RestoreBackup.ID
	default:
		return backupUploadResult{}, backend.ErrBackupUploadFailed
	}
	if b.session.currentEpoch() != epoch {
		return backupUploadResult{}, backend.ErrBackupSessionChanged
	}
	return uploaded, nil
}

type backupDigestReader struct {
	reader   io.Reader
	hash     hash.Hash
	size     int64
	read     int64
	expected *[32]byte
	done     bool
}

func (r *backupDigestReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	remaining := r.size - r.read
	if remaining < 0 {
		r.done = true
		return 0, backend.ErrBackupChanged
	}
	if remaining == 0 {
		var probe [1]byte
		n, err := io.ReadFull(r.reader, probe[:])
		if n > 0 {
			r.done = true
			return 0, backend.ErrBackupChanged
		}
		if err != nil && err != io.EOF {
			return 0, err
		}
		r.done = true
		if r.expected != nil {
			var actual [32]byte
			copy(actual[:], r.hash.Sum(nil))
			if actual != *r.expected {
				return 0, backend.ErrBackupChanged
			}
		}
		return 0, io.EOF
	}
	if int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := r.reader.Read(p)
	if n > 0 {
		r.read += int64(n)
		_, _ = r.hash.Write(p[:n])
	}
	if err == io.EOF {
		if r.read != r.size {
			r.done = true
			return n, backend.ErrBackupChanged
		}
		return n, nil
	}
	if err != nil {
		return n, err
	}
	return n, nil
}

type backupDownloadWriter struct {
	writer    io.Writer
	remaining int64
}

func (w *backupDownloadWriter) Write(p []byte) (int, error) {
	if w.remaining <= 0 {
		return 0, backend.ErrBackupTooLarge
	}
	if int64(len(p)) > w.remaining {
		allowed := int(w.remaining)
		n, err := w.writer.Write(p[:allowed])
		w.remaining -= int64(n)
		if err != nil {
			return n, err
		}
		return n, backend.ErrBackupTooLarge
	}
	n, err := w.writer.Write(p)
	w.remaining -= int64(n)
	return n, err
}

type backupGraphQLEnvelope struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

func (b *BackupClient) graphQL(ctx context.Context, request *graphql.Request, out any) error {
	return b.graphQLAt(ctx, request, out, b.session.currentEpoch())
}

func (b *BackupClient) graphQLAt(ctx context.Context, request *graphql.Request, out any, expectedEpoch int) error {
	tok, epoch, err := b.session.tokenAndEpoch(ctx)
	if err != nil {
		return err
	}
	if epoch != expectedEpoch || b.session.currentEpoch() != epoch {
		return backend.ErrBackupSessionChanged
	}
	envelope, status, err := b.doGraphQL(ctx, tok, request)
	if err != nil {
		return err
	}
	if (status == http.StatusUnauthorized || envelopeUnauthorized(envelope)) && !hasGraphQLResult(envelope.Data) {
		if b.session.auth == backend.AuthNone {
			return backend.ErrBackupRequestFailed
		}
		b.session.rejectAt(tok, epoch)
		tok, err = b.session.refreshAt(ctx, tok, epoch)
		if err != nil {
			return err
		}
		if b.session.currentEpoch() != epoch {
			return backend.ErrBackupSessionChanged
		}
		envelope, status, err = b.doGraphQL(ctx, tok, request)
		if err != nil {
			return err
		}
	}
	if status != http.StatusOK {
		return backend.ErrBackupRequestFailed
	}
	data, err := backupEnvelopeData(envelope)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return backend.ErrBackupRequestFailed
	}
	if b.session.currentEpoch() != epoch {
		return backend.ErrBackupSessionChanged
	}
	return nil
}

func (b *BackupClient) doGraphQL(
	ctx context.Context,
	token string,
	request *graphql.Request,
) (backupGraphQLEnvelope, int, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return backupGraphQLEnvelope{}, 0, backend.ErrBackupRequestFailed
	}
	client := b.httpClient(0, false)
	req, err := b.request(ctx, http.MethodPost, b.session.base+"/api/graphql", bytes.NewReader(body), token, "application/json")
	if err != nil {
		return backupGraphQLEnvelope{}, 0, backend.ErrBackupRequestFailed
	}
	res, err := client.Do(req)
	if err != nil {
		return backupGraphQLEnvelope{}, 0, backend.ErrBackupRequestFailed
	}
	defer res.Body.Close()
	responseBody, err := readLimitedBackupResponse(res.Body, b.maxGraphQLResponseBytes)
	if err != nil {
		return backupGraphQLEnvelope{}, res.StatusCode, err
	}
	envelope, err := decodeBackupEnvelope(responseBody)
	if err != nil {
		return backupGraphQLEnvelope{}, res.StatusCode, err
	}
	return envelope, res.StatusCode, nil
}

func (b *BackupClient) httpClient(timeout time.Duration, allowSameOriginRedirect bool) *http.Client {
	client := *b.session.http
	if timeout > 0 {
		client.Timeout = timeout
	}
	base := mustParseURL(b.session.base)
	client.CheckRedirect = func(req *http.Request, _ []*http.Request) error {
		if !allowSameOriginRedirect || req.URL.User != nil || !sameOriginURL(req.URL, base) {
			return backend.ErrBackupCrossOrigin
		}
		return nil
	}
	return &client
}

func (b *BackupClient) request(
	ctx context.Context,
	method, target string,
	body io.Reader,
	token, contentType string,
) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req, nil
}

func decodeBackupEnvelope(body []byte) (backupGraphQLEnvelope, error) {
	var envelope backupGraphQLEnvelope
	if len(body) == 0 {
		return envelope, nil
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return backupGraphQLEnvelope{}, backend.ErrBackupRequestFailed
	}
	return envelope, nil
}

func backupEnvelopeData(envelope backupGraphQLEnvelope) (json.RawMessage, error) {
	if len(envelope.Errors) > 0 {
		list := make(gqlerror.List, 0, len(envelope.Errors))
		for _, item := range envelope.Errors {
			list = append(list, &gqlerror.Error{Message: item.Message})
		}
		return nil, list
	}
	if len(envelope.Data) == 0 || bytes.Equal(bytes.TrimSpace(envelope.Data), []byte("null")) {
		return nil, backend.ErrBackupRequestFailed
	}
	return envelope.Data, nil
}

func envelopeUnauthorized(envelope backupGraphQLEnvelope) bool {
	for _, item := range envelope.Errors {
		if strings.Contains(item.Message, "Unauthorized") {
			return true
		}
	}
	return false
}

func readLimitedBackupResponse(r io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, backend.ErrBackupRequestFailed
	}
	if int64(len(body)) > limit {
		return nil, backend.ErrBackupResponseTooLarge
	}
	return body, nil
}

func backupSessionError(err error) error {
	for _, safe := range [...]error{backend.ErrNoToken, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, safe) {
			return categorizedRequestError{kind: safe, cause: err}
		}
	}
	return categorizedRequestError{kind: backend.ErrBackupRequestFailed, cause: err}
}

func backupBoundaryError(err error) bool {
	return errors.Is(err, backend.ErrBackupResponseTooLarge) || errors.Is(err, backend.ErrBackupSessionChanged)
}

func validRestoreState(state backend.RestoreState) bool {
	switch state {
	case backend.RestoreIdle, backend.RestoreSuccess, backend.RestoreFailure, backend.RestoreCategories, backend.RestoreManga, backend.RestoreMeta, backend.RestoreSettings, backend.RestoreUserSettings:
		return true
	default:
		return false
	}
}

func (b *BackupClient) String() string {
	if b == nil || b.session == nil {
		return "backup(disconnected)"
	}
	return fmt.Sprintf("backup(%s)", serverOrigin(b.session.base))
}

func serverOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "invalid"
	}
	return u.Scheme + "://" + u.Host
}
