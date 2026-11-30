package api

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

var (
	ErrBackupNoSession        = errors.New("备份功能需要已连接的会话")
	ErrBackupSettingsAccess   = errors.New("读取备份设置权限失败")
	ErrBackupSettings         = errors.New("读取自动备份设置失败")
	ErrBackupPermission       = errors.New("当前账号没有管理服务端设置的权限")
	ErrBackupSettingsChanged  = errors.New("备份设置权限或账号已变化，请重新载入")
	ErrBackupLegacyUserSwitch = errors.New("旧版服务端不支持恢复个人设置")
	ErrBackupInvalidPatch     = errors.New("自动备份设置无效")
	ErrBackupNoChanges        = errors.New("没有要保存的自动备份设置")
	ErrBackupNotConfirmed     = errors.New("服务端未确认自动备份设置已保存")
	ErrBackupRequestFailed    = errors.New("备份服务端请求失败")
	ErrBackupResponseTooLarge = errors.New("备份服务端响应过大")
	ErrBackupURL              = errors.New("服务端返回的备份地址无效")
	ErrBackupCrossOrigin      = errors.New("备份地址不属于当前服务端")
	ErrBackupDownloadFailed   = errors.New("下载备份失败")
	ErrBackupDownloadWrite    = errors.New("写入备份文件失败")
	ErrBackupTooLarge         = errors.New("备份文件超过大小上限")
	ErrBackupEmpty            = errors.New("备份文件为空")
	ErrBackupChanged          = errors.New("备份文件在校验后发生了变化")
	ErrBackupSessionChanged   = errors.New("连接会话已变化，请重新校验备份")
	ErrBackupValidation       = errors.New("校验备份失败")
	ErrBackupValidationResult = errors.New("备份校验结果不完整")
	ErrBackupConfirmation     = errors.New("恢复备份前需要确认本次校验结果")
	ErrBackupUploadFailed     = errors.New("上传备份失败")
	ErrBackupUploadUnauth     = errors.New("登录已失效，请重新校验备份")
	ErrBackupRestoreFailed    = errors.New("开始恢复备份失败")
	ErrBackupRestoreResult    = errors.New("恢复任务响应不完整")
	ErrBackupRestoreStatus    = errors.New("读取恢复进度失败")
	ErrBackupRestoreState     = errors.New("服务端返回了未知的恢复状态")
)

// BackupSettingsAccess：旧版服务端没有账号时按管理员处理。
type BackupSettingsAccess struct {
	Legacy          bool
	CanManageGlobal bool
	UserID          int
}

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

type AutoBackupSettings struct {
	Interval              int
	Time                  string
	TTL                   int
	Path                  string
	IncludeManga          bool
	IncludeCategories     bool
	IncludeChapters       bool
	IncludeHistory        bool
	IncludeTracking       bool
	IncludeClientData     bool
	IncludeServerSettings bool
	IncludeUserSettings   *bool
}

type AutoBackupSettingsPatch struct {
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

type MissingBackupSource struct {
	ID   string
	Name string
}

type MissingBackupTracker struct {
	Name string
}

// ValidatedBackup 只能由一次成功的 multipart 校验产生。恢复时还会核对文件摘要和会话。
type ValidatedBackup struct {
	valid           bool
	id              [32]byte
	name            string
	size            int64
	digest          [32]byte
	session         *Session
	sessionEpoch    int
	missingSources  []MissingBackupSource
	missingTrackers []MissingBackupTracker
}

func (v ValidatedBackup) Name() string {
	return v.name
}

func (v ValidatedBackup) Size() int64 {
	return v.size
}

func (v ValidatedBackup) MissingSources() []MissingBackupSource {
	return append([]MissingBackupSource(nil), v.missingSources...)
}

func (v ValidatedBackup) MissingTrackers() []MissingBackupTracker {
	return append([]MissingBackupTracker(nil), v.missingTrackers...)
}

type RestoreOptions struct {
	IncludeServerSettings bool
	IncludeUserSettings   bool
}

// RestoreConfirmation 是调用方在用户明确确认后，从某个具体校验结果生成的一次性确认。
type RestoreConfirmation struct {
	valid        bool
	validationID [32]byte
	options      RestoreOptions
	state        *restoreConfirmationState
}

type restoreConfirmationState struct {
	used atomic.Bool
}

func (v ValidatedBackup) Confirm(options RestoreOptions) RestoreConfirmation {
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

type RestoreState string

const (
	RestoreIdle         RestoreState = "IDLE"
	RestoreSuccess      RestoreState = "SUCCESS"
	RestoreFailure      RestoreState = "FAILURE"
	RestoreCategories   RestoreState = "RESTORING_CATEGORIES"
	RestoreManga        RestoreState = "RESTORING_MANGA"
	RestoreMeta         RestoreState = "RESTORING_META"
	RestoreSettings     RestoreState = "RESTORING_SETTINGS"
	RestoreUserSettings RestoreState = "RESTORING_USER_SETTINGS"
)

type RestoreJob struct {
	valid        bool
	id           string
	session      *Session
	sessionEpoch int
}

func (j RestoreJob) ID() string {
	return j.id
}

type RestoreStatus struct {
	State         RestoreState
	MangaProgress int
	TotalManga    int
}

func (s RestoreStatus) Terminal() bool {
	return s.State == RestoreSuccess || s.State == RestoreFailure
}

func (s RestoreStatus) Succeeded() bool {
	return s.State == RestoreSuccess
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

func (b *BackupClient) ReadSettingsAccess(ctx context.Context) (BackupSettingsAccess, error) {
	if b == nil || b.session == nil {
		return BackupSettingsAccess{}, ErrBackupNoSession
	}
	var data struct {
		User *downloadSettingsAccountWire `json:"user"`
	}
	err := b.graphQL(ctx, &graphql.Request{
		Query:     `query BackupSettingsAccount { user { id roles permissions } }`,
		OpName:    "BackupSettingsAccount",
		Variables: map[string]any{},
	}, &data)
	if err != nil {
		if backupBoundaryError(err) {
			return BackupSettingsAccess{}, err
		}
		if isLegacyDownloadSettingsAccountError(err) {
			return BackupSettingsAccess{Legacy: true, CanManageGlobal: true}, nil
		}
		return BackupSettingsAccess{}, ErrBackupSettingsAccess
	}
	if data.User == nil {
		return BackupSettingsAccess{}, ErrBackupSettingsAccess
	}
	access, err := data.User.value()
	if err != nil {
		return BackupSettingsAccess{}, ErrBackupSettingsAccess
	}
	return BackupSettingsAccess{
		Legacy:          access.Legacy,
		CanManageGlobal: access.CanManageGlobal,
		UserID:          access.UserID,
	}, nil
}

func (b *BackupClient) ReadAutoBackupSettings(ctx context.Context, access BackupSettingsAccess) (AutoBackupSettings, error) {
	if b == nil || b.session == nil {
		return AutoBackupSettings{}, ErrBackupNoSession
	}
	if !access.CanManageGlobal {
		return AutoBackupSettings{}, ErrBackupPermission
	}
	settings, err := b.readAutoBackupSettings(ctx)
	if err != nil {
		if backupBoundaryError(err) {
			return AutoBackupSettings{}, err
		}
		return AutoBackupSettings{}, ErrBackupSettings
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
			return AutoBackupSettings{}, err
		}
		return AutoBackupSettings{}, ErrBackupSettings
	}
	settings.IncludeUserSettings = copyBool(extra.Settings.IncludeUserSettings)
	return settings, nil
}

func (b *BackupClient) SaveAutoBackupSettings(
	ctx context.Context,
	expected BackupSettingsAccess,
	patch AutoBackupSettingsPatch,
) (AutoBackupSettings, error) {
	if b == nil || b.session == nil {
		return AutoBackupSettings{}, ErrBackupNoSession
	}
	if !expected.CanManageGlobal {
		return AutoBackupSettings{}, ErrBackupPermission
	}
	now, err := b.ReadSettingsAccess(ctx)
	if err != nil || now != expected {
		return AutoBackupSettings{}, ErrBackupSettingsChanged
	}
	patch, err = normalizeAutoBackupPatch(patch)
	if err != nil {
		return AutoBackupSettings{}, err
	}
	if expected.Legacy && patch.IncludeUserSettings != nil {
		return AutoBackupSettings{}, ErrBackupLegacyUserSwitch
	}
	if emptyAutoBackupPatch(patch) {
		return AutoBackupSettings{}, ErrBackupNoChanges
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
			"input": map[string]any{"settings": patch},
		},
	}, &data)
	if err != nil || data.SetSettings == nil || data.SetSettings.Settings == nil {
		if backupBoundaryError(err) {
			return AutoBackupSettings{}, err
		}
		return AutoBackupSettings{}, ErrBackupRequestFailed
	}
	settings, err := data.SetSettings.Settings.value()
	if err != nil {
		return AutoBackupSettings{}, ErrBackupNotConfirmed
	}
	if expected.Legacy {
		settings.IncludeUserSettings = nil
	}
	if !autoBackupMatchesPatch(settings, patch) {
		return AutoBackupSettings{}, ErrBackupNotConfirmed
	}
	return settings, nil
}

func (b *BackupClient) CreateBackup(ctx context.Context, flags *BackupFlags) (BackupArtifact, error) {
	if b == nil || b.session == nil {
		return BackupArtifact{}, ErrBackupNoSession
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
		// 会话级失败（要重新登录、状态码）原样上抛，归成「请求失败」界面就说不清了
		if err != nil && !errors.Is(err, ErrBackupRequestFailed) {
			return BackupArtifact{}, err
		}
		if backupBoundaryError(err) {
			return BackupArtifact{}, err
		}
		return BackupArtifact{}, ErrBackupRequestFailed
	}
	return newBackupArtifact(b.session, epoch, *data.CreateBackup.URL)
}

func (b *BackupClient) DownloadBackup(ctx context.Context, artifact BackupArtifact, dst io.Writer) error {
	if b == nil || b.session == nil {
		return ErrBackupNoSession
	}
	if dst == nil {
		return ErrBackupDownloadWrite
	}
	if artifact.session != b.session || artifact.sessionEpoch != b.session.currentEpoch() {
		return ErrBackupSessionChanged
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
			return ErrBackupDownloadFailed
		}
		if epoch != artifact.sessionEpoch || b.session.currentEpoch() != epoch {
			return ErrBackupSessionChanged
		}
		res, err := client.Do(req)
		if err != nil {
			if errors.Is(err, ErrBackupCrossOrigin) {
				return ErrBackupCrossOrigin
			}
			return ErrBackupDownloadFailed
		}
		if res.StatusCode == http.StatusUnauthorized && attempt == 0 && b.session.auth != backend.AuthNone {
			res.Body.Close()
			b.session.rejectAt(tok, epoch)
			tok, err = b.session.refreshAt(ctx, tok, epoch)
			if err != nil {
				return backupSessionError(err)
			}
			if b.session.currentEpoch() != epoch {
				return ErrBackupSessionChanged
			}
			continue
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return ErrBackupDownloadFailed
		}
		if res.ContentLength > b.maxDownloadBytes {
			return ErrBackupTooLarge
		}
		limited := &backupDownloadWriter{writer: dst, remaining: b.maxDownloadBytes}
		_, err = io.Copy(limited, res.Body)
		if errors.Is(err, ErrBackupTooLarge) {
			return ErrBackupTooLarge
		}
		if err != nil {
			return ErrBackupDownloadWrite
		}
		if b.session.currentEpoch() != epoch {
			return ErrBackupSessionChanged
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
		return ValidatedBackup{}, ErrBackupNoSession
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
		if errors.Is(err, ErrBackupUploadFailed) {
			return ValidatedBackup{}, ErrBackupValidation
		}
		return ValidatedBackup{}, err
	}
	validationID := [32]byte{}
	if _, err := rand.Read(validationID[:]); err != nil {
		return ValidatedBackup{}, ErrBackupValidation
	}
	return ValidatedBackup{
		valid:           true,
		id:              validationID,
		name:            safeBackupName(name),
		size:            size,
		digest:          uploaded.digest,
		session:         b.session,
		sessionEpoch:    uploaded.epoch,
		missingSources:  append([]MissingBackupSource(nil), uploaded.missingSources...),
		missingTrackers: append([]MissingBackupTracker(nil), uploaded.missingTrackers...),
	}, nil
}

func (b *BackupClient) RestoreBackup(
	ctx context.Context,
	validated ValidatedBackup,
	file io.ReadSeeker,
	confirmation RestoreConfirmation,
) (RestoreJob, error) {
	if b == nil || b.session == nil {
		return RestoreJob{}, ErrBackupNoSession
	}
	if !validated.valid || !confirmation.valid || confirmation.validationID != validated.id {
		return RestoreJob{}, ErrBackupConfirmation
	}
	if confirmation.state == nil || !confirmation.state.used.CompareAndSwap(false, true) {
		return RestoreJob{}, ErrBackupConfirmation
	}
	if validated.session != b.session || validated.sessionEpoch != b.session.currentEpoch() {
		return RestoreJob{}, ErrBackupSessionChanged
	}
	size, err := backupFileSize(file, b.maxUploadBytes)
	if err != nil {
		return RestoreJob{}, err
	}
	if size != validated.size {
		return RestoreJob{}, ErrBackupChanged
	}
	access, err := b.ReadSettingsAccess(ctx)
	if err != nil {
		return RestoreJob{}, err
	}
	if access.Legacy && confirmation.options.IncludeUserSettings {
		return RestoreJob{}, ErrBackupLegacyUserSwitch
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
		if errors.Is(err, ErrBackupUploadFailed) {
			return RestoreJob{}, ErrBackupRestoreFailed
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

func (b *BackupClient) RestoreStatus(ctx context.Context, job RestoreJob) (RestoreStatus, error) {
	if b == nil || b.session == nil {
		return RestoreStatus{}, ErrBackupNoSession
	}
	if !job.valid || job.session != b.session || job.sessionEpoch != b.session.currentEpoch() {
		return RestoreStatus{}, ErrBackupSessionChanged
	}
	var data struct {
		RestoreStatus *struct {
			State         *string `json:"state"`
			MangaProgress *int    `json:"mangaProgress"`
			TotalManga    *int    `json:"totalManga"`
		} `json:"restoreStatus"`
	}
	err := b.graphQLAt(ctx, &graphql.Request{
		Query: `query RestoreStatus($id: String!) {
  restoreStatus(id: $id) { state mangaProgress totalManga }
}`,
		OpName:    "RestoreStatus",
		Variables: map[string]any{"id": job.id},
	}, &data, job.sessionEpoch)
	if err != nil || data.RestoreStatus == nil ||
		data.RestoreStatus.State == nil || data.RestoreStatus.MangaProgress == nil || data.RestoreStatus.TotalManga == nil {
		if backupBoundaryError(err) {
			return RestoreStatus{}, err
		}
		return RestoreStatus{}, ErrBackupRestoreStatus
	}
	state := RestoreState(*data.RestoreStatus.State)
	if !validRestoreState(state) {
		return RestoreStatus{}, ErrBackupRestoreState
	}
	if *data.RestoreStatus.MangaProgress < 0 || *data.RestoreStatus.TotalManga < 0 ||
		(*data.RestoreStatus.TotalManga > 0 && *data.RestoreStatus.MangaProgress > *data.RestoreStatus.TotalManga) {
		return RestoreStatus{}, ErrBackupRestoreStatus
	}
	return RestoreStatus{
		State:         state,
		MangaProgress: *data.RestoreStatus.MangaProgress,
		TotalManga:    *data.RestoreStatus.TotalManga,
	}, nil
}

func (b *BackupClient) readAutoBackupSettings(ctx context.Context) (AutoBackupSettings, error) {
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
		return AutoBackupSettings{}, ErrBackupSettings
	}
	return data.Settings.value()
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

func (w autoBackupSettingsWire) value() (AutoBackupSettings, error) {
	if w.Interval == nil || w.Time == nil || w.TTL == nil || w.Path == nil ||
		w.IncludeManga == nil || w.IncludeCategories == nil || w.IncludeChapters == nil ||
		w.IncludeHistory == nil || w.IncludeTracking == nil || w.IncludeClientData == nil ||
		w.IncludeServerSettings == nil {
		return AutoBackupSettings{}, ErrBackupSettings
	}
	return AutoBackupSettings{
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

func normalizeAutoBackupPatch(p AutoBackupSettingsPatch) (AutoBackupSettingsPatch, error) {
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
		return AutoBackupSettingsPatch{}, ErrBackupInvalidPatch
	}
	if p.BackupTime != nil && *p.BackupTime != "" {
		if _, err := time.Parse("15:04", *p.BackupTime); err != nil {
			return AutoBackupSettingsPatch{}, ErrBackupInvalidPatch
		}
	}
	if p.BackupPath != nil {
		*p.BackupPath = strings.TrimSpace(*p.BackupPath)
		if len(*p.BackupPath) > maxBackupPathBytes || !utf8.ValidString(*p.BackupPath) ||
			strings.ContainsRune(*p.BackupPath, 0) {
			return AutoBackupSettingsPatch{}, ErrBackupInvalidPatch
		}
	}
	return p, nil
}

func emptyAutoBackupPatch(p AutoBackupSettingsPatch) bool {
	return p.BackupInterval == nil && p.BackupTime == nil && p.BackupTTL == nil && p.BackupPath == nil &&
		p.IncludeManga == nil && p.IncludeCategories == nil && p.IncludeChapters == nil &&
		p.IncludeHistory == nil && p.IncludeTracking == nil && p.IncludeClientData == nil &&
		p.IncludeServerSettings == nil && p.IncludeUserSettings == nil
}

func autoBackupMatchesPatch(settings AutoBackupSettings, p AutoBackupSettingsPatch) bool {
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
		return nil, ErrBackupURL
	}
	ref, err := url.Parse(raw)
	if err != nil || ref.User != nil {
		return nil, ErrBackupURL
	}
	if ref.Scheme == "" && ref.Host != "" {
		return nil, ErrBackupURL
	}
	target := ref
	if !ref.IsAbs() {
		target = baseURL.ResolveReference(ref)
	}
	if target.User != nil || !sameOriginURL(target, baseURL) {
		return nil, ErrBackupCrossOrigin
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
		return 0, ErrBackupValidation
	}
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil || size < 0 {
		return 0, ErrBackupValidation
	}
	if size == 0 {
		return 0, ErrBackupEmpty
	}
	if size > limit {
		return 0, ErrBackupTooLarge
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return 0, ErrBackupValidation
	}
	return size, nil
}

type backupUploadResult struct {
	digest          [32]byte
	epoch           int
	missingSources  []MissingBackupSource
	missingTrackers []MissingBackupTracker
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
		return backupUploadResult{}, ErrBackupSessionChanged
	}
	operations, err := json.Marshal(graphql.Request{
		Query:     query,
		OpName:    opName,
		Variables: variables,
	})
	if err != nil {
		return backupUploadResult{}, ErrBackupUploadFailed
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
		return backupUploadResult{}, ErrBackupUploadFailed
	}
	if b.beforeUploadSend != nil {
		b.beforeUploadSend()
	}
	if b.session.currentEpoch() != epoch {
		pr.CloseWithError(ErrBackupSessionChanged)
		<-result
		return backupUploadResult{}, ErrBackupSessionChanged
	}
	res, err := client.Do(req)
	if err != nil {
		pr.CloseWithError(err)
		uploaded := <-result
		if errors.Is(uploaded.err, ErrBackupChanged) {
			return backupUploadResult{}, ErrBackupChanged
		}
		return backupUploadResult{}, ErrBackupUploadFailed
	}
	defer res.Body.Close()
	uploaded := <-result
	if uploaded.err != nil {
		if errors.Is(uploaded.err, ErrBackupChanged) {
			return backupUploadResult{}, ErrBackupChanged
		}
		return backupUploadResult{}, ErrBackupUploadFailed
	}
	if res.StatusCode == http.StatusUnauthorized {
		return backupUploadResult{}, ErrBackupUploadUnauth
	}
	if res.StatusCode != http.StatusOK {
		return backupUploadResult{}, ErrBackupUploadFailed
	}
	body, err := readLimitedBackupResponse(res.Body, b.maxGraphQLResponseBytes)
	if err != nil {
		return backupUploadResult{}, err
	}
	envelope, err := decodeBackupEnvelope(body)
	if err != nil {
		return backupUploadResult{}, ErrBackupUploadFailed
	}
	data, err := backupEnvelopeData(envelope)
	if err != nil {
		return backupUploadResult{}, ErrBackupUploadFailed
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
			return backupUploadResult{}, ErrBackupValidationResult
		}
		sources := make([]MissingBackupSource, 0, len(*validation.ValidateBackup.MissingSources))
		for _, source := range *validation.ValidateBackup.MissingSources {
			if source.ID == nil || *source.ID == "" || source.Name == nil || *source.Name == "" {
				return backupUploadResult{}, ErrBackupValidationResult
			}
			sources = append(sources, MissingBackupSource{ID: *source.ID, Name: *source.Name})
		}
		trackers := make([]MissingBackupTracker, 0, len(*validation.ValidateBackup.MissingTrackers))
		for _, tracker := range *validation.ValidateBackup.MissingTrackers {
			if tracker.Name == nil || *tracker.Name == "" {
				return backupUploadResult{}, ErrBackupValidationResult
			}
			trackers = append(trackers, MissingBackupTracker{Name: *tracker.Name})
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
			return backupUploadResult{}, ErrBackupRestoreResult
		}
		uploaded.restoreID = *restore.RestoreBackup.ID
	default:
		return backupUploadResult{}, ErrBackupUploadFailed
	}
	if b.session.currentEpoch() != epoch {
		return backupUploadResult{}, ErrBackupSessionChanged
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
		return 0, ErrBackupChanged
	}
	if remaining == 0 {
		var probe [1]byte
		n, err := io.ReadFull(r.reader, probe[:])
		if n > 0 {
			r.done = true
			return 0, ErrBackupChanged
		}
		if err != nil && err != io.EOF {
			return 0, err
		}
		r.done = true
		if r.expected != nil {
			var actual [32]byte
			copy(actual[:], r.hash.Sum(nil))
			if actual != *r.expected {
				return 0, ErrBackupChanged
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
			return n, ErrBackupChanged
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
		return 0, ErrBackupTooLarge
	}
	if int64(len(p)) > w.remaining {
		allowed := int(w.remaining)
		n, err := w.writer.Write(p[:allowed])
		w.remaining -= int64(n)
		if err != nil {
			return n, err
		}
		return n, ErrBackupTooLarge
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
		return ErrBackupSessionChanged
	}
	envelope, status, err := b.doGraphQL(ctx, tok, request)
	if err != nil {
		return err
	}
	if (status == http.StatusUnauthorized || envelopeUnauthorized(envelope)) && !hasGraphQLResult(envelope.Data) {
		if b.session.auth == backend.AuthNone {
			return ErrBackupRequestFailed
		}
		b.session.rejectAt(tok, epoch)
		tok, err = b.session.refreshAt(ctx, tok, epoch)
		if err != nil {
			return err
		}
		if b.session.currentEpoch() != epoch {
			return ErrBackupSessionChanged
		}
		envelope, status, err = b.doGraphQL(ctx, tok, request)
		if err != nil {
			return err
		}
	}
	if status != http.StatusOK {
		return ErrBackupRequestFailed
	}
	data, err := backupEnvelopeData(envelope)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return ErrBackupRequestFailed
	}
	if b.session.currentEpoch() != epoch {
		return ErrBackupSessionChanged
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
		return backupGraphQLEnvelope{}, 0, ErrBackupRequestFailed
	}
	client := b.httpClient(0, false)
	req, err := b.request(ctx, http.MethodPost, b.session.base+"/api/graphql", bytes.NewReader(body), token, "application/json")
	if err != nil {
		return backupGraphQLEnvelope{}, 0, ErrBackupRequestFailed
	}
	res, err := client.Do(req)
	if err != nil {
		return backupGraphQLEnvelope{}, 0, ErrBackupRequestFailed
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
			return ErrBackupCrossOrigin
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
		return backupGraphQLEnvelope{}, ErrBackupRequestFailed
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
		return nil, ErrBackupRequestFailed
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
		return nil, ErrBackupRequestFailed
	}
	if int64(len(body)) > limit {
		return nil, ErrBackupResponseTooLarge
	}
	return body, nil
}

func backupSessionError(err error) error {
	for _, safe := range [...]error{backend.ErrNoToken, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, safe) {
			return categorizedRequestError{kind: safe, cause: err}
		}
	}
	return categorizedRequestError{kind: ErrBackupRequestFailed, cause: err}
}

func backupBoundaryError(err error) bool {
	return errors.Is(err, ErrBackupResponseTooLarge) || errors.Is(err, ErrBackupSessionChanged)
}

func validRestoreState(state RestoreState) bool {
	switch state {
	case RestoreIdle, RestoreSuccess, RestoreFailure, RestoreCategories, RestoreManga,
		RestoreMeta, RestoreSettings, RestoreUserSettings:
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
