package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

type fakeSyncSettingsBackend struct {
	access    api.DownloadSettingsAccess
	settings  api.SyncSettings
	koStatus  api.KoSyncStatus
	lastSync  *api.SyncStatus
	accessErr error

	readAccessCalls       int
	readSettingsCalls     int
	saveCalls             int
	readKoSyncCalls       int
	connectKoSyncCalls    int
	disconnectKoSyncCalls int
	startSyncCalls        int
	readLastSyncCalls     int

	savedAPIKey     *string
	savedPatch      api.SyncSettingsPatch
	connected       api.KoSyncCredentials
	startSyncResult api.StartSyncResult
}

func (f *fakeSyncSettingsBackend) ReadAccess(context.Context) (api.DownloadSettingsAccess, error) {
	f.readAccessCalls++
	return f.access, f.accessErr
}

func (f *fakeSyncSettingsBackend) ReadSettings(context.Context, api.DownloadSettingsAccess) (api.SyncSettings, error) {
	f.readSettingsCalls++
	return f.settings, nil
}

func (f *fakeSyncSettingsBackend) SaveSettings(_ context.Context, _ api.DownloadSettingsAccess, patch api.SyncSettingsPatch, newAPIKey *string) (api.SyncSettings, error) {
	f.saveCalls++
	f.savedPatch = patch
	if newAPIKey != nil {
		value := *newAPIKey
		f.savedAPIKey = &value
	}
	return f.settings, nil
}

func (f *fakeSyncSettingsBackend) ReadKoSyncStatus(context.Context, api.DownloadSettingsAccess) (api.KoSyncStatus, error) {
	f.readKoSyncCalls++
	return f.koStatus, nil
}

func (f *fakeSyncSettingsBackend) ConnectKoSync(_ context.Context, _ api.DownloadSettingsAccess, credentials api.KoSyncCredentials) (api.KoSyncConnectResult, error) {
	f.connectKoSyncCalls++
	f.connected = credentials
	return api.KoSyncConnectResult{Status: f.koStatus}, nil
}

func (f *fakeSyncSettingsBackend) DisconnectKoSync(context.Context, api.DownloadSettingsAccess) (api.KoSyncStatus, error) {
	f.disconnectKoSyncCalls++
	return api.KoSyncStatus{}, nil
}

func (f *fakeSyncSettingsBackend) StartSync(context.Context, api.DownloadSettingsAccess) (api.StartSyncResult, error) {
	f.startSyncCalls++
	return f.startSyncResult, nil
}

func (f *fakeSyncSettingsBackend) ReadLastSyncStatus(context.Context, api.DownloadSettingsAccess) (*api.SyncStatus, error) {
	f.readLastSyncCalls++
	return f.lastSync, nil
}

func syncControllerFixture() (*syncSettingsController, *fakeSyncSettingsBackend) {
	started := time.UnixMilli(1700000000000)
	backend := &fakeSyncSettingsBackend{
		access: api.DownloadSettingsAccess{UserID: 7},
		settings: api.SyncSettings{
			SyncYomi: api.SyncYomiSettings{
				Enabled:  true,
				Host:     "https://sync.example.test",
				Interval: "PT15M",
			},
			KOReader: api.KoreaderSettings{
				ChecksumMethod:      api.KoreaderChecksumBinary,
				PercentageTolerance: 0.01,
				StrategyForward:     api.KoreaderConflictPrompt,
				StrategyBackward:    api.KoreaderConflictKeepRemote,
			},
		},
		koStatus:        api.KoSyncStatus{IsLoggedIn: false},
		lastSync:        &api.SyncStatus{State: api.SyncStateSuccess, StartDate: started},
		startSyncResult: api.StartSyncSuccess,
	}
	return newSyncSettingsControllerWithBackend(backend), backend
}

func TestSyncSettingsControllerCreatesWithoutSideEffects(t *testing.T) {
	controller, backend := syncControllerFixture()
	if backend.readAccessCalls != 0 ||
		backend.startSyncCalls != 0 ||
		backend.connectKoSyncCalls != 0 ||
		backend.disconnectKoSyncCalls != 0 {
		t.Fatal("创建 controller 时触发了外部动作")
	}
	snapshot, err := controller.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Access.UserID != 7 ||
		snapshot.Settings.SyncYomi.Host != "https://sync.example.test" ||
		snapshot.LastSyncStatus == nil ||
		snapshot.LastSyncStatus.State != api.SyncStateSuccess {
		t.Fatalf("载入结果 = %+v", snapshot)
	}
	if backend.readAccessCalls != 1 ||
		backend.readSettingsCalls != 1 ||
		backend.readKoSyncCalls != 1 ||
		backend.readLastSyncCalls != 1 {
		t.Fatal("载入没有读取完整状态")
	}
	if backend.startSyncCalls != 0 ||
		backend.connectKoSyncCalls != 0 ||
		backend.disconnectKoSyncCalls != 0 {
		t.Fatal("载入时触发了手动同步或 KOReader 连接动作")
	}
}

func TestSyncSettingsControllerSaveUsesExplicitAPIKeyAndFreshAccess(t *testing.T) {
	controller, backend := syncControllerFixture()
	access := backend.access
	host := "  https://new.example.test  "
	patch := api.SyncSettingsPatch{SyncYomiHost: &host}
	apiKey := "demo-explicit-api-key"
	if _, err := controller.Save(context.Background(), access, patch, &apiKey); err != nil {
		t.Fatal(err)
	}
	if backend.saveCalls != 1 || backend.savedAPIKey == nil || *backend.savedAPIKey != apiKey {
		t.Fatal("显式 API key 没有原样交给保存请求")
	}
	if backend.savedPatch.SyncYomiHost == nil || *backend.savedPatch.SyncYomiHost != "https://new.example.test" {
		t.Fatal("主机地址没有在 controller 边界整理")
	}

	backend.access = api.DownloadSettingsAccess{UserID: 8}
	if _, err := controller.Save(context.Background(), access, patch, &apiKey); err == nil {
		t.Fatal("账号变化后仍允许保存")
	}
	if backend.saveCalls != 1 {
		t.Fatal("账号变化后仍发出了保存请求")
	}
}

func TestSyncSettingsControllerManualActionsRequireExplicitCalls(t *testing.T) {
	controller, backend := syncControllerFixture()
	access := backend.access
	if _, err := controller.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if backend.startSyncCalls != 0 || backend.connectKoSyncCalls != 0 || backend.disconnectKoSyncCalls != 0 {
		t.Fatal("载入时自动触发了外部动作")
	}

	result, err := controller.StartSync(context.Background(), access)
	if err != nil || result != api.StartSyncSuccess || backend.startSyncCalls != 1 {
		t.Fatalf("手动同步 = %q, %v", result, err)
	}
	credentials := api.KoSyncCredentials{
		ServerAddress: "https://ko.example.test",
		Username:      "demo-reader",
		Password:      "demo-ko-password",
	}
	if _, err := controller.ConnectKoSync(context.Background(), access, credentials); err != nil {
		t.Fatal(err)
	}
	if backend.connectKoSyncCalls != 1 || backend.connected != credentials {
		t.Fatal("KOReader 凭据没有只在显式连接时原样传递")
	}
	if _, err := controller.DisconnectKoSync(context.Background(), access); err != nil {
		t.Fatal(err)
	}
	if backend.disconnectKoSyncCalls != 1 {
		t.Fatal("断开没有在显式调用时执行")
	}
}

func TestSyncSettingsControllerRejectsStaleAccessBeforeSideEffects(t *testing.T) {
	controller, backend := syncControllerFixture()
	stale := backend.access
	backend.access = api.DownloadSettingsAccess{UserID: 8}
	credentials := api.KoSyncCredentials{
		ServerAddress: "https://ko.example.test",
		Username:      "demo-reader",
		Password:      "demo-ko-password",
	}
	if _, err := controller.StartSync(context.Background(), stale); err == nil {
		t.Fatal("过期账号仍允许手动同步")
	}
	if _, err := controller.ConnectKoSync(context.Background(), stale, credentials); err == nil {
		t.Fatal("过期账号仍允许连接 KOReader")
	}
	if _, err := controller.DisconnectKoSync(context.Background(), stale); err == nil {
		t.Fatal("过期账号仍允许断开 KOReader")
	}
	if backend.startSyncCalls != 0 || backend.connectKoSyncCalls != 0 || backend.disconnectKoSyncCalls != 0 {
		t.Fatal("过期账号仍发出了外部动作")
	}
}

func TestSyncSettingsControllerRejectsEmptyOrInvalidWrites(t *testing.T) {
	controller, backend := syncControllerFixture()
	if _, err := controller.Save(context.Background(), backend.access, api.SyncSettingsPatch{}, nil); err == nil {
		t.Fatal("空保存被接受")
	}
	invalidInterval := "15 minutes"
	if _, err := controller.Save(context.Background(), backend.access, api.SyncSettingsPatch{SyncInterval: &invalidInterval}, nil); err == nil {
		t.Fatal("非法同步间隔被接受")
	}
	if backend.saveCalls != 0 {
		t.Fatal("非法保存仍发出了请求")
	}
	if _, err := controller.ConnectKoSync(context.Background(), backend.access, api.KoSyncCredentials{}); err == nil {
		t.Fatal("空 KOReader 凭据被接受")
	}
	if backend.connectKoSyncCalls != 0 {
		t.Fatal("空 KOReader 凭据仍发出了连接请求")
	}
}

func TestSyncSettingsControllerPreservesAccessErrors(t *testing.T) {
	controller, backend := syncControllerFixture()
	backend.accessErr = errors.New("demo access failure")
	if _, err := controller.Load(context.Background()); err == nil {
		t.Fatal("账号读取失败时仍返回了状态")
	}
}
