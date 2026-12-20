package app

import (
	"context"
	"errors"
	"slices"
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
		t.Fatal("Constructing the controller triggered an external action")
	}
	snapshot, err := controller.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Access.UserID != 7 ||
		snapshot.Settings.SyncYomi.Host != "https://sync.example.test" ||
		snapshot.LastSyncStatus == nil ||
		snapshot.LastSyncStatus.State != backend.SyncStateSuccess {
		t.Fatalf("Load result = %+v", snapshot)
	}
	if fake.readAccessCalls != 1 ||
		fake.readSettingsCalls != 1 ||
		fake.readKoSyncCalls != 1 ||
		fake.readLastSyncCalls != 1 {
		t.Fatal("Loading did not read the full state")
	}
	if fake.startSyncCalls != 0 ||
		fake.connectKoSyncCalls != 0 ||
		fake.disconnectKoSyncCalls != 0 {
		t.Fatal("Loading triggered a manual sync or KOReader connection")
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
		t.Fatal("The explicit API key was not passed unchanged to the save request")
	}
	if fake.savedPatch.SyncYomiHost == nil || *fake.savedPatch.SyncYomiHost != "https://new.example.test" {
		t.Fatal("Host address was not normalized at the controller boundary")
	}

	fake.access = backend.DownloadSettingsAccess{UserID: 8}
	if _, err := controller.Save(context.Background(), access, patch, &apiKey); err == nil {
		t.Fatal("Saving was still allowed after the account changed")
	}
	if fake.saveCalls != 1 {
		t.Fatal("A save request was sent after the account changed")
	}
}

func TestSyncSettingsControllerManualActionsRequireExplicitCalls(t *testing.T) {
	controller, fake := syncControllerFixture()
	access := fake.access
	if _, err := controller.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fake.startSyncCalls != 0 || fake.connectKoSyncCalls != 0 || fake.disconnectKoSyncCalls != 0 {
		t.Fatal("Loading automatically triggered an external action")
	}

	result, err := controller.StartSync(context.Background(), access)
	if err != nil || result != backend.StartSyncSuccess || fake.startSyncCalls != 1 {
		t.Fatalf("Manual sync = %q, %v", result, err)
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
		t.Fatal("KOReader credentials should be passed unchanged, only when connecting explicitly")
	}
	if _, err := controller.DisconnectKoSync(context.Background(), access); err != nil {
		t.Fatal(err)
	}
	if fake.disconnectKoSyncCalls != 1 {
		t.Fatal("Disconnect was not performed when called explicitly")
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
		t.Fatal("A stale account was allowed to sync manually")
	}
	if _, err := controller.ConnectKoSync(context.Background(), stale, credentials); err == nil {
		t.Fatal("A stale account was allowed to connect to KOReader")
	}
	if _, err := controller.DisconnectKoSync(context.Background(), stale); err == nil {
		t.Fatal("A stale account was allowed to disconnect KOReader")
	}
	if fake.startSyncCalls != 0 || fake.connectKoSyncCalls != 0 || fake.disconnectKoSyncCalls != 0 {
		t.Fatal("A stale account triggered an external action")
	}
}

func TestSyncSettingsControllerRejectsEmptyOrInvalidWrites(t *testing.T) {
	controller, fake := syncControllerFixture()
	if _, err := controller.Save(context.Background(), fake.access, backend.SyncSettingsPatch{}, nil); err == nil {
		t.Fatal("An empty save was accepted")
	}
	invalidInterval := "15 minutes"
	if _, err := controller.Save(context.Background(), fake.access, backend.SyncSettingsPatch{SyncInterval: &invalidInterval}, nil); err == nil {
		t.Fatal("An invalid sync interval was accepted")
	}
	if fake.saveCalls != 0 {
		t.Fatal("An invalid save still sent a request")
	}
	if _, err := controller.ConnectKoSync(context.Background(), fake.access, backend.KoSyncCredentials{}); err == nil {
		t.Fatal("Empty KOReader credentials were accepted")
	}
	if fake.connectKoSyncCalls != 0 {
		t.Fatal("Empty KOReader credentials still triggered a connection request")
	}
}

func TestSyncSettingsControllerPreservesAccessErrors(t *testing.T) {
	controller, fake := syncControllerFixture()
	fake.accessErr = errors.New("demo access failure")
	if _, err := controller.Load(context.Background()); err == nil {
		t.Fatal("State was returned despite failing to read the account")
	}
}

func TestSyncSettingsRefreshFailureKeepsContentAndDraft(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	ctrl, fake := syncControllerFixture()
	h.a.syncBackend = ctrl.server
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })

	// First load fails -> shows whole-group problem with retry.
	fake.accessErr = errors.New("demo initial failure")
	openSettingsTab(h, "sync")
	h.until("sync initial load failed", func() bool {
		return h.a.syncView != nil && !h.a.syncView.loading && h.a.syncView.err != nil && h.tt.HasText(zh.CommonRetry())
	})
	if h.tt.HasText(zh.SettingsSyncServerAddress()) {
		t.Fatal("initial failed load should not render sync form controls")
	}

	// Retry succeeds.
	fake.accessErr = nil
	h.click(zh.CommonRetry())
	h.until("sync loaded", func() bool {
		return h.a.syncView != nil && h.a.syncView.loaded && h.tt.HasText(zh.SettingsSyncServerAddress())
	})

	// Edit unsaved draft in SyncYomi host and KOReader address.
	d := h.a.draftText("sy-host", fake.settings.SyncYomi.Host)
	act(func() {
		d.text = "https://draft-sync.example.test"
		h.a.syncView.koAddr = "https://draft-ko.example.test"
	})()
	h.tt.Frame()

	// Refresh fails on revisit: must keep SyncYomi/KOReader controls and drafts, plus non-destructive retry.
	fake.accessErr = errors.New("demo refresh failure")
	openSettingsTab(h, tabGeneral)
	openSettingsTab(h, "sync")
	h.until("sync refresh failed", func() bool {
		return h.a.syncView != nil && !h.a.syncView.loading && h.a.syncView.err != nil
	})
	h.tt.Frame()
	if !h.tt.HasText(zh.SettingsSyncServerAddress()) || !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("sync refresh failure wiped loaded settings or missed retry; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["sy-host"].text != "https://draft-sync.example.test" || h.a.syncView.koAddr != "https://draft-ko.example.test" {
		t.Fatalf("sync refresh failure lost drafts: sy=%q ko=%q", h.a.settingTexts["sy-host"].text, h.a.syncView.koAddr)
	}
	if slices.Contains(h.tt.Texts(), zh.SettingsActionSave()) {
		t.Fatal("sync refresh failure should disable editing and hide Save button while snapshot may be stale")
	}
	draftHost := "https://draft-sync.example.test"
	h.a.saveSync(settingsGroupSyncYomi, backend.SyncSettingsPatch{SyncYomiHost: &draftHost}, nil)
	h.a.startSyncNow()
	h.a.connectKoSync()
	h.a.disconnectKoSync()
	h.settle()
	if fake.saveCalls != 0 || fake.startSyncCalls != 0 || fake.connectKoSyncCalls != 0 || fake.disconnectKoSyncCalls != 0 {
		t.Fatalf("sync actions ran while refresh error was active: save=%d start=%d connect=%d disconnect=%d",
			fake.saveCalls, fake.startSyncCalls, fake.connectKoSyncCalls, fake.disconnectKoSyncCalls)
	}

	// Retry recovers while keeping unsaved draft and re-enables editing.
	fake.accessErr = nil
	h.click(zh.CommonRetry())
	h.until("sync retry recovered", func() bool {
		return h.a.syncView != nil && !h.a.syncView.loading && h.a.syncView.err == nil && !h.tt.HasText(zh.CommonRetry())
	})
	if h.a.settingTexts["sy-host"].text != "https://draft-sync.example.test" {
		t.Fatalf("sync retry lost draft: got %q", h.a.settingTexts["sy-host"].text)
	}
	if !slices.Contains(h.tt.Texts(), zh.SettingsActionSave()) {
		t.Fatal("sync retry recovery should re-enable editing and show Save button for unsaved draft")
	}

	// Unchanged refresh must not rebuild the sync settings view or drop focus.
	h.tt.Frame()
	remakesBefore := len(h.tt.Remakes())
	h.a.loadSyncView()
	h.until("sync unchanged refresh settled", func() bool {
		return h.a.syncView != nil && !h.a.syncView.loading && h.a.syncView.err == nil
	})
	h.tt.Frame()
	for _, r := range h.tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Fatalf("unchanged sync refresh rebuilt %d nodes at %s (%s)", r.Made, r.At, r.Cause)
		}
	}

	// Session reset clears sync state and drafts.
	h.a.resetSession()
	if h.a.syncView != nil || h.a.settingTexts != nil {
		t.Fatal("resetSession did not clear syncView and settingTexts")
	}
}
