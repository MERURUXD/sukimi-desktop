package app

import (
	"context"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type LibrarySourceSettingsController struct {
	// opMu serializes network operations; mu protects just the snapshot so UI reads do not wait for the network.
	opMu     sync.Mutex
	mu       sync.Mutex
	client   backend.LibrarySourceSettings
	access   backend.LibrarySourceSettingsAccess
	settings backend.LibrarySourceSettingsSnapshot
	loaded   bool
}

type LibrarySourceSettingsSaveResult struct {
	Settings            backend.LibrarySourceSettingsSnapshot
	KCEFRestartRequired bool
}

func NewLibrarySourceSettingsController(client backend.LibrarySourceSettings) *LibrarySourceSettingsController {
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
	access, err := c.client.ReadLibrarySourceSettingsAccess(ctx)
	if err != nil {
		c.mu.Lock()
		c.loaded = false
		c.mu.Unlock()
		return newSettingError(settingsErrLibraryAccess, "未能确认书库与图源设置权限，请重新载入")
	}
	settings, err := c.client.ReadLibrarySourceSettings(ctx, access)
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

func (c *LibrarySourceSettingsController) Access() (backend.LibrarySourceSettingsAccess, bool) {
	if c == nil {
		return backend.LibrarySourceSettingsAccess{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded {
		return backend.LibrarySourceSettingsAccess{}, false
	}
	return c.access, true
}

func (c *LibrarySourceSettingsController) Settings() (backend.LibrarySourceSettingsSnapshot, bool) {
	if c == nil {
		return backend.LibrarySourceSettingsSnapshot{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded {
		return backend.LibrarySourceSettingsSnapshot{}, false
	}
	return cloneLibrarySourceSettings(c.settings), true
}

func (c *LibrarySourceSettingsController) SaveGlobal(ctx context.Context, patch backend.GlobalLibrarySourceSettingsPatch) (LibrarySourceSettingsSaveResult, error) {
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
	normalized, err := backend.NormalizeGlobalLibrarySourceSettingsPatch(current, patch)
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

	saved, err := c.client.SaveGlobalLibrarySourceSettings(ctx, normalized)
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

func (c *LibrarySourceSettingsController) SavePersonal(ctx context.Context, patch backend.PersonalLibraryUpdateSettingsPatch) (LibrarySourceSettingsSaveResult, error) {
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

	saved, err := c.client.SavePersonalLibraryUpdateSettings(ctx, access.Legacy, patch)
	if err != nil || !matchesPersonalLibraryUpdatePatch(patch, saved) {
		return LibrarySourceSettingsSaveResult{}, newSettingError(settingsErrLibraryPersonalSave, "服务端未确认个人书库更新设置已保存")
	}
	c.mu.Lock()
	c.settings.Personal = &saved
	settings = cloneLibrarySourceSettings(c.settings)
	c.mu.Unlock()
	return LibrarySourceSettingsSaveResult{Settings: settings}, nil
}

func (c *LibrarySourceSettingsController) recheckAccess(ctx context.Context, access backend.LibrarySourceSettingsAccess) error {
	now, err := c.client.ReadLibrarySourceSettingsAccess(ctx)
	if err != nil {
		return newSettingError(settingsErrAccessRecheck, "未能复核书库与图源设置权限，未发出保存请求")
	}
	if now != access {
		return newSettingError(settingsErrAccountChanged, "账号或设置权限已变化，请重新载入")
	}
	return nil
}

func emptyGlobalLibrarySourcePatch(p backend.GlobalLibrarySourceSettingsPatch) bool {
	return p.UpdateInterval == nil && p.MaxSourcesInParallel == nil && p.LocalSourcePath == nil && p.KCEFEnabled == nil &&
		p.Enabled == nil && p.URL == nil && p.Timeout == nil && p.SessionName == nil && p.SessionTTL == nil && p.ResponseFallback == nil
}

func emptyPersonalLibraryUpdatePatch(p backend.PersonalLibraryUpdateSettingsPatch) bool {
	return p.ExcludeUnreadChapters == nil && p.ExcludeNotStarted == nil && p.ExcludeCompleted == nil && p.UpdateMangas == nil
}

func matchesGlobalLibrarySourcePatch(p backend.GlobalLibrarySourceSettingsPatch, got backend.GlobalLibrarySourceSettings) bool {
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

func matchesPersonalLibraryUpdatePatch(p backend.PersonalLibraryUpdateSettingsPatch, got backend.PersonalLibraryUpdateSettings) bool {
	return matchesSetting(p.ExcludeUnreadChapters, got.ExcludeUnreadChapters) &&
		matchesSetting(p.ExcludeNotStarted, got.ExcludeNotStarted) &&
		matchesSetting(p.ExcludeCompleted, got.ExcludeCompleted) &&
		matchesSetting(p.UpdateMangas, got.UpdateMangas)
}

func cloneLibrarySourceSettings(settings backend.LibrarySourceSettingsSnapshot) backend.LibrarySourceSettingsSnapshot {
	return backend.LibrarySourceSettingsSnapshot{
		Global:   copySetting(settings.Global),
		Personal: copySetting(settings.Personal),
	}
}
