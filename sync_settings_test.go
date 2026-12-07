//go:build mygo1pending

package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type fakeSyncSettingsBackend struct {
	access    backend.DownloadSettingsAccess
	settings  backend.SyncSettings
	koStatus  backend.KoSyncStatus
	lastSync  *backend.SyncStatus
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
	savedPatch      backend.SyncSettingsPatch
	connected       backend.KoSyncCredentials
	startSyncResult backend.StartSyncResult
}

func (f *fakeSyncSettingsBackend) ReadDownloadSettingsAccess(context.Context) (backend.DownloadSettingsAccess, error) {
	f.readAccessCalls++
	return f.access, f.accessErr
}

func (f *fakeSyncSettingsBackend) ReadSyncSettings(context.Context, backend.DownloadSettingsAccess) (backend.SyncSettings, error) {
	f.readSettingsCalls++
	return f.settings, nil
}

func (f *fakeSyncSettingsBackend) SaveSyncSettings(_ context.Context, _ backend.DownloadSettingsAccess, patch backend.SyncSettingsPatch, newAPIKey *string) (backend.SyncSettings, error) {
	f.saveCalls++
	f.savedPatch = patch
	if newAPIKey != nil {
		value := *newAPIKey
		f.savedAPIKey = &value
	}
	return f.settings, nil
}

func (f *fakeSyncSettingsBackend) ReadKoSyncStatus(context.Context, backend.DownloadSettingsAccess) (backend.KoSyncStatus, error) {
	f.readKoSyncCalls++
	return f.koStatus, nil
}

func (f *fakeSyncSettingsBackend) ConnectKoSync(_ context.Context, _ backend.DownloadSettingsAccess, credentials backend.KoSyncCredentials) (backend.KoSyncConnectResult, error) {
	f.connectKoSyncCalls++
	f.connected = credentials
	return backend.KoSyncConnectResult{Status: f.koStatus}, nil
}

func (f *fakeSyncSettingsBackend) DisconnectKoSync(context.Context, backend.DownloadSettingsAccess) (backend.KoSyncStatus, error) {
	f.disconnectKoSyncCalls++
	return backend.KoSyncStatus{}, nil
}

func (f *fakeSyncSettingsBackend) StartSync(context.Context, backend.DownloadSettingsAccess) (backend.StartSyncResult, error) {
	f.startSyncCalls++
	return f.startSyncResult, nil
}

func (f *fakeSyncSettingsBackend) ReadLastSyncStatus(context.Context, backend.DownloadSettingsAccess) (*backend.SyncStatus, error) {
	f.readLastSyncCalls++
	return f.lastSync, nil
}

func syncControllerFixture() (*syncSettingsController, *fakeSyncSettingsBackend) {
	started := time.UnixMilli(1700000000000)
	fake := &fakeSyncSettingsBackend{
		access: backend.DownloadSettingsAccess{UserID: 7},
		settings: backend.SyncSettings{
			SyncYomi: backend.SyncYomiSettings{
				Enabled:  true,
				Host:     "https://sync.example.test",
				Interval: "PT15M",
			},
			KOReader: backend.KoreaderSettings{
				ChecksumMethod:      backend.KoreaderChecksumBinary,
				PercentageTolerance: 0.01,
				StrategyForward:     backend.KoreaderConflictPrompt,
				StrategyBackward:    backend.KoreaderConflictKeepRemote,
			},
		},
		koStatus:        backend.KoSyncStatus{IsLoggedIn: false},
		lastSync:        &backend.SyncStatus{State: backend.SyncStateSuccess, StartDate: started},
		startSyncResult: backend.StartSyncSuccess,
	}
	return &syncSettingsController{server: fake}, fake
}

func TestSyncSettingsControllerCreatesWithoutSideEffects(t *testing.T) {
	controller, fake := syncControllerFixture()
	if fake.readAccessCalls != 0 ||
		fake.startSyncCalls != 0 ||
		fake.connectKoSyncCalls != 0 ||
		fake.disconnectKoSyncCalls != 0 {
		t.Fatal("创建 controller 时触发了外部动作")
	}
	snapshot, err := controller.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Access.UserID != 7 ||
		snapshot.Settings.SyncYomi.Host != "https://sync.example.test" ||
		snapshot.LastSyncStatus == nil ||
		snapshot.LastSyncStatus.State != backend.SyncStateSuccess {
		t.Fatalf("载入结果 = %+v", snapshot)
	}
	if fake.readAccessCalls != 1 ||
		fake.readSettingsCalls != 1 ||
		fake.readKoSyncCalls != 1 ||
		fake.readLastSyncCalls != 1 {
		t.Fatal("载入没有读取完整状态")
	}
	if fake.startSyncCalls != 0 ||
		fake.connectKoSyncCalls != 0 ||
		fake.disconnectKoSyncCalls != 0 {
		t.Fatal("载入时触发了手动同步或 KOReader 连接动作")
	}
}

func TestSyncSettingsControllerSaveUsesExplicitAPIKeyAndFreshAccess(t *testing.T) {
	controller, fake := syncControllerFixture()
	access := fake.access
	host := "  https://new.example.test  "
	patch := backend.SyncSettingsPatch{SyncYomiHost: &host}
	apiKey := "demo-explicit-api-key"
	if _, err := controller.Save(context.Background(), access, patch, &apiKey); err != nil {
		t.Fatal(err)
	}
	if fake.saveCalls != 1 || fake.savedAPIKey == nil || *fake.savedAPIKey != apiKey {
		t.Fatal("显式 API key 没有原样交给保存请求")
	}
	if fake.savedPatch.SyncYomiHost == nil || *fake.savedPatch.SyncYomiHost != "https://new.example.test" {
		t.Fatal("主机地址没有在 controller 边界整理")
	}

	fake.access = backend.DownloadSettingsAccess{UserID: 8}
	if _, err := controller.Save(context.Background(), access, patch, &apiKey); err == nil {
		t.Fatal("账号变化后仍允许保存")
	}
	if fake.saveCalls != 1 {
		t.Fatal("账号变化后仍发出了保存请求")
	}
}

func TestSyncSettingsControllerManualActionsRequireExplicitCalls(t *testing.T) {
	controller, fake := syncControllerFixture()
	access := fake.access
	if _, err := controller.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fake.startSyncCalls != 0 || fake.connectKoSyncCalls != 0 || fake.disconnectKoSyncCalls != 0 {
		t.Fatal("载入时自动触发了外部动作")
	}

	result, err := controller.StartSync(context.Background(), access)
	if err != nil || result != backend.StartSyncSuccess || fake.startSyncCalls != 1 {
		t.Fatalf("手动同步 = %q, %v", result, err)
	}
	credentials := backend.KoSyncCredentials{
		ServerAddress: "https://ko.example.test",
		Username:      "demo-reader",
		Password:      "demo-ko-password",
	}
	if _, err := controller.ConnectKoSync(context.Background(), access, credentials); err != nil {
		t.Fatal(err)
	}
	if fake.connectKoSyncCalls != 1 || fake.connected != credentials {
		t.Fatal("KOReader 凭据没有只在显式连接时原样传递")
	}
	if _, err := controller.DisconnectKoSync(context.Background(), access); err != nil {
		t.Fatal(err)
	}
	if fake.disconnectKoSyncCalls != 1 {
		t.Fatal("断开没有在显式调用时执行")
	}
}

func TestSyncSettingsControllerRejectsStaleAccessBeforeSideEffects(t *testing.T) {
	controller, fake := syncControllerFixture()
	stale := fake.access
	fake.access = backend.DownloadSettingsAccess{UserID: 8}
	credentials := backend.KoSyncCredentials{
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
	if fake.startSyncCalls != 0 || fake.connectKoSyncCalls != 0 || fake.disconnectKoSyncCalls != 0 {
		t.Fatal("过期账号仍发出了外部动作")
	}
}

func TestSyncSettingsControllerRejectsEmptyOrInvalidWrites(t *testing.T) {
	controller, fake := syncControllerFixture()
	if _, err := controller.Save(context.Background(), fake.access, backend.SyncSettingsPatch{}, nil); err == nil {
		t.Fatal("空保存被接受")
	}
	invalidInterval := "15 minutes"
	if _, err := controller.Save(context.Background(), fake.access, backend.SyncSettingsPatch{SyncInterval: &invalidInterval}, nil); err == nil {
		t.Fatal("非法同步间隔被接受")
	}
	if fake.saveCalls != 0 {
		t.Fatal("非法保存仍发出了请求")
	}
	if _, err := controller.ConnectKoSync(context.Background(), fake.access, backend.KoSyncCredentials{}); err == nil {
		t.Fatal("空 KOReader 凭据被接受")
	}
	if fake.connectKoSyncCalls != 0 {
		t.Fatal("空 KOReader 凭据仍发出了连接请求")
	}
}

func TestSyncSettingsControllerPreservesAccessErrors(t *testing.T) {
	controller, fake := syncControllerFixture()
	fake.accessErr = errors.New("demo access failure")
	if _, err := controller.Load(context.Background()); err == nil {
		t.Fatal("账号读取失败时仍返回了状态")
	}
}
