package main

import (
	"context"
	"sync"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

type LibrarySourceSettingsController struct {
	// opMu 串行化网络操作；mu 只保护快照，界面读状态时不用等网络。
	opMu     sync.Mutex
	mu       sync.Mutex
	client   graphql.Client
	access   api.LibrarySourceSettingsAccess
	settings api.LibrarySourceSettingsSnapshot
	loaded   bool
}

type LibrarySourceSettingsSaveResult struct {
	Settings            api.LibrarySourceSettingsSnapshot
	KCEFRestartRequired bool
}

func NewLibrarySourceSettingsController(client graphql.Client) *LibrarySourceSettingsController {
	return &LibrarySourceSettingsController{client: client}
}

func (c *LibrarySourceSettingsController) Load(ctx context.Context) error {
	if c == nil {
		return newSettingError(settingsErrLibraryMissing, "书库与图源设置控制器不存在")
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if c.client == nil {
		return newSettingError(settingsErrLibraryNoConnection, "尚未连接服务端")
	}
	access, err := api.ReadLibrarySourceSettingsAccess(ctx, c.client)
	if err != nil {
		c.mu.Lock()
		c.loaded = false
		c.mu.Unlock()
		return newSettingError(settingsErrLibraryAccess, "未能确认书库与图源设置权限，请重新载入")
	}
	settings, err := api.ReadLibrarySourceSettings(ctx, c.client, access)
	if err != nil {
		c.mu.Lock()
		c.loaded = false
		c.mu.Unlock()
		return newSettingError(settingsErrLibraryLoad, "书库与图源设置未能完整载入，请重试")
	}
	c.mu.Lock()
	c.access, c.settings, c.loaded = access, settings, true
	c.mu.Unlock()
	return nil
}

func (c *LibrarySourceSettingsController) Access() (api.LibrarySourceSettingsAccess, bool) {
	if c == nil {
		return api.LibrarySourceSettingsAccess{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded {
		return api.LibrarySourceSettingsAccess{}, false
	}
	return c.access, true
}

func (c *LibrarySourceSettingsController) Settings() (api.LibrarySourceSettingsSnapshot, bool) {
	if c == nil {
		return api.LibrarySourceSettingsSnapshot{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded {
		return api.LibrarySourceSettingsSnapshot{}, false
	}
	return cloneLibrarySourceSettings(c.settings), true
}

func (c *LibrarySourceSettingsController) SaveGlobal(ctx context.Context, patch api.GlobalLibrarySourceSettingsPatch) (LibrarySourceSettingsSaveResult, error) {
	if c == nil {
		return LibrarySourceSettingsSaveResult{}, newSettingError(settingsErrLibraryMissing, "书库与图源设置控制器不存在")
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.mu.Lock()
	if !c.loaded || c.settings.Global == nil || !c.access.CanManageGlobal {
		c.mu.Unlock()
		return LibrarySourceSettingsSaveResult{}, newSettingError(settingsErrLibraryGlobalMissing, "全局书库与图源设置未载入或没有修改权限")
	}
	current := *c.settings.Global
	access := c.access
	settings := cloneLibrarySourceSettings(c.settings)
	c.mu.Unlock()
	normalized, err := api.NormalizeGlobalLibrarySourceSettingsPatch(current, patch)
	if err != nil {
		return LibrarySourceSettingsSaveResult{}, newSettingError(settingsErrLibraryInvalid, "书库与图源设置值无效")
	}
	if emptyGlobalLibrarySourcePatch(normalized) {
		return LibrarySourceSettingsSaveResult{Settings: settings}, nil
	}
	if err := c.recheckAccess(ctx, access); err != nil {
		return LibrarySourceSettingsSaveResult{}, err
	}
	if !access.CanManageGlobal {
		return LibrarySourceSettingsSaveResult{}, newSettingError(settingsErrLibraryPermission, "全局设置权限已收回，请重新载入")
	}

	saved, err := api.SaveGlobalLibrarySourceSettings(ctx, c.client, normalized)
	if err != nil || !matchesGlobalLibrarySourcePatch(normalized, saved) {
		return LibrarySourceSettingsSaveResult{}, newSettingError(settingsErrLibraryGlobalSave, "服务端未确认全局书库与图源设置已保存")
	}
	restart := normalized.KCEFEnabled != nil && *normalized.KCEFEnabled != current.KCEFEnabled
	c.mu.Lock()
	c.settings.Global = &saved
	settings = cloneLibrarySourceSettings(c.settings)
	c.mu.Unlock()
	return LibrarySourceSettingsSaveResult{
		Settings:            settings,
		KCEFRestartRequired: restart,
	}, nil
}

func (c *LibrarySourceSettingsController) SavePersonal(ctx context.Context, patch api.PersonalLibraryUpdateSettingsPatch) (LibrarySourceSettingsSaveResult, error) {
	if c == nil {
		return LibrarySourceSettingsSaveResult{}, newSettingError(settingsErrLibraryMissing, "书库与图源设置控制器不存在")
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.mu.Lock()
	if !c.loaded || c.settings.Personal == nil {
		c.mu.Unlock()
		return LibrarySourceSettingsSaveResult{}, newSettingError(settingsErrLibraryPersonalMissing, "个人书库更新设置未载入")
	}
	access := c.access
	settings := cloneLibrarySourceSettings(c.settings)
	c.mu.Unlock()
	if emptyPersonalLibraryUpdatePatch(patch) {
		return LibrarySourceSettingsSaveResult{Settings: settings}, nil
	}
	if err := c.recheckAccess(ctx, access); err != nil {
		return LibrarySourceSettingsSaveResult{}, err
	}

	saved, err := api.SavePersonalLibraryUpdateSettings(ctx, c.client, access.Legacy, patch)
	if err != nil || !matchesPersonalLibraryUpdatePatch(patch, saved) {
		return LibrarySourceSettingsSaveResult{}, newSettingError(settingsErrLibraryPersonalSave, "服务端未确认个人书库更新设置已保存")
	}
	c.mu.Lock()
	c.settings.Personal = &saved
	settings = cloneLibrarySourceSettings(c.settings)
	c.mu.Unlock()
	return LibrarySourceSettingsSaveResult{Settings: settings}, nil
}

func (c *LibrarySourceSettingsController) recheckAccess(ctx context.Context, access api.LibrarySourceSettingsAccess) error {
	now, err := api.ReadLibrarySourceSettingsAccess(ctx, c.client)
	if err != nil {
		return newSettingError(settingsErrAccessRecheck, "未能复核书库与图源设置权限，未发出保存请求")
	}
	if now != access {
		return newSettingError(settingsErrAccountChanged, "账号或设置权限已变化，请重新载入")
	}
	return nil
}

func emptyGlobalLibrarySourcePatch(p api.GlobalLibrarySourceSettingsPatch) bool {
	return p.UpdateInterval == nil && p.MaxSourcesInParallel == nil && p.LocalSourcePath == nil && p.KCEFEnabled == nil &&
		p.Enabled == nil && p.URL == nil && p.Timeout == nil && p.SessionName == nil && p.SessionTTL == nil && p.ResponseFallback == nil
}

func emptyPersonalLibraryUpdatePatch(p api.PersonalLibraryUpdateSettingsPatch) bool {
	return p.ExcludeUnreadChapters == nil && p.ExcludeNotStarted == nil && p.ExcludeCompleted == nil && p.UpdateMangas == nil
}

func matchesGlobalLibrarySourcePatch(p api.GlobalLibrarySourceSettingsPatch, got api.GlobalLibrarySourceSettings) bool {
	return matchesSetting(p.UpdateInterval, got.UpdateInterval) &&
		matchesSetting(p.MaxSourcesInParallel, got.MaxSourcesInParallel) &&
		matchesSetting(p.LocalSourcePath, got.LocalSourcePath) &&
		matchesSetting(p.KCEFEnabled, got.KCEFEnabled) &&
		matchesSetting(p.Enabled, got.FlareSolverr.Enabled) &&
		matchesSetting(p.URL, got.FlareSolverr.URL) &&
		matchesSetting(p.Timeout, got.FlareSolverr.Timeout) &&
		matchesSetting(p.SessionName, got.FlareSolverr.SessionName) &&
		matchesSetting(p.SessionTTL, got.FlareSolverr.SessionTTL) &&
		matchesSetting(p.ResponseFallback, got.FlareSolverr.ResponseFallback)
}

func matchesPersonalLibraryUpdatePatch(p api.PersonalLibraryUpdateSettingsPatch, got api.PersonalLibraryUpdateSettings) bool {
	return matchesSetting(p.ExcludeUnreadChapters, got.ExcludeUnreadChapters) &&
		matchesSetting(p.ExcludeNotStarted, got.ExcludeNotStarted) &&
		matchesSetting(p.ExcludeCompleted, got.ExcludeCompleted) &&
		matchesSetting(p.UpdateMangas, got.UpdateMangas)
}

func cloneLibrarySourceSettings(settings api.LibrarySourceSettingsSnapshot) api.LibrarySourceSettingsSnapshot {
	return api.LibrarySourceSettingsSnapshot{
		Global:   copySetting(settings.Global),
		Personal: copySetting(settings.Personal),
	}
}
