package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// TestDownloadSettingsSaveFailureReloadsAndKeepsDraft verifies that a failed download settings save
// does not offer a blind retry button, immediately rereads authoritative server state, preserves unsaved
// text drafts, and handles a subsequent reread failure safely.
func TestDownloadSettingsSaveFailureReloadsAndKeepsDraft(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })

	var failSave, failGlobalRead atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "GlobalDownloadSettingsWrite" && failSave.Load() {
			return []byte(`{"data":null,"errors":[{"message":"Save timeout"}]}`)
		}
		if op == "GlobalDownloadSettingsRead" && failGlobalRead.Load() {
			return []byte(`{"data":null,"errors":[{"message":"Reread unavailable"}]}`)
		}
		return body
	})

	openSettingsTab(h, "downloads")
	h.until("download settings loaded", func() bool {
		s := h.a.downloadSettings
		return s != nil && !s.loading && s.global != nil && s.personal != nil && h.tt.HasText(zh.SettingsDownloadPath())
	})

	// 1. Write fails while server has an updated authoritative value: must reread without showing CommonRetry,
	// refresh authoritative non-draft state (CBZ), keep saveErr visible, and keep unsaved text draft.
	s := h.a.downloadSettings
	d := h.a.draftText("dl-path", s.global.Path)
	act(func() { d.text = "/fiction/unsaved-dl" })()
	h.tt.Frame()

	readsBefore := h.fake.Requests("GlobalDownloadSettingsRead")
	failSave.Store(true)
	cbzOn := true
	h.a.dlSaving = string(settingsGroupServerDownloads)
	if err := h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{CBZ: &cbzOn}); err != nil {
		t.Fatalf("saveGlobalDownloadSettings: %v", err)
	}
	h.until("download save failed and reread finished", func() bool {
		return !s.saving && !s.loading && s.saveErr != nil && h.fake.Requests("GlobalDownloadSettingsRead") > readsBefore
	})
	h.tt.Frame()
	if h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("download save failure should not render blind Retry button; visible: %q", h.tt.Texts())
	}
	if !h.tt.HasText(zh.SettingsSaveFailed(settingsErrorMessage(zh, s.saveErr))) {
		t.Fatalf("download save failure did not keep saveErr after reread; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["dl-path"].text != "/fiction/unsaved-dl" {
		t.Fatalf("reread overwrote unsaved download path draft: got %q", h.a.settingTexts["dl-path"].text)
	}

	// 2. Write fails AND automatic reread also fails: keep loaded rows, saveErr, draft, show GET-only retry,
	// block new writes until reread succeeds, and clicking Retry only triggers GET (no write).
	writesBefore := h.fake.Requests("GlobalDownloadSettingsWrite")
	failGlobalRead.Store(true)
	h.a.dlSaving = string(settingsGroupServerDownloads)
	if err := h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{CBZ: &cbzOn}); err != nil {
		t.Fatalf("saveGlobalDownloadSettings: %v", err)
	}
	h.until("download save and reread both failed", func() bool {
		return !s.saving && !s.loading && s.saveErr != nil && s.globalErr != nil
	})
	h.tt.Frame()
	if !h.tt.HasText(zh.SettingsDownloadPath()) {
		t.Fatalf("reread failure wiped download settings rows; visible: %q", h.tt.Texts())
	}
	if !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("reread failure did not show safe reread Retry button; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["dl-path"].text != "/fiction/unsaved-dl" {
		t.Fatalf("reread failure lost unsaved draft: got %q", h.a.settingTexts["dl-path"].text)
	}
	if err := h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{CBZ: &cbzOn}); err == nil {
		t.Fatal("saveGlobalDownloadSettings allowed write while reread error was active")
	}

	writesAfterFail := h.fake.Requests("GlobalDownloadSettingsWrite")
	if writesAfterFail != writesBefore+1 {
		t.Fatalf("unexpected write count: got %d, want %d", writesAfterFail, writesBefore+1)
	}
	readsBeforeRetry := h.fake.Requests("GlobalDownloadSettingsRead")
	failGlobalRead.Store(false)
	failSave.Store(false)
	scrollInto(h, zh.CommonRetry())
	h.click(zh.CommonRetry())
	h.until("download reread retry recovered", func() bool {
		return !s.loading && s.globalErr == nil && !h.tt.HasText(zh.CommonRetry())
	})
	if h.fake.Requests("GlobalDownloadSettingsWrite") != writesAfterFail {
		t.Fatal("reread Retry resent write request")
	}
	if h.fake.Requests("GlobalDownloadSettingsRead") <= readsBeforeRetry {
		t.Fatal("reread Retry did not send read request")
	}
	if h.a.settingTexts["dl-path"].text != "/fiction/unsaved-dl" {
		t.Fatalf("reread Retry overwrote unsaved draft: got %q", h.a.settingTexts["dl-path"].text)
	}
}

// TestLibSrcSaveFailureReloadsAndKeepsDraft verifies that library/source settings save failures
// reread authoritative state, omit the blind retry button, keep unsaved drafts, and handle reread failures.
func TestLibSrcSaveFailureReloadsAndKeepsDraft(t *testing.T) {
	h, fakeSrv := serverSettingsHarness(t)
	var failWrite, failRead atomic.Bool
	var readCount, writeCount atomic.Int32
	origExtra := h.fake.Extra
	h.fake.Extra = func(op string, vars map[string]any) (string, bool) {
		switch op {
		case "GlobalLibrarySourceSettingsRead":
			readCount.Add(1)
			if failRead.Load() {
				return "", false
			}
		case "GlobalLibrarySourceSettingsWrite":
			writeCount.Add(1)
			if failWrite.Load() {
				return "", false
			}
		}
		return origExtra(op, vars)
	}

	openSettingsTab(h, "sources")
	h.until("source settings loaded", func() bool {
		s := h.a.libSrc
		return s != nil && s.loaded && !s.loading && h.tt.HasText(zh.SettingsMaxSources())
	})

	// 1. Server value changes externally, write fails: must reread, update authoritative value (KCEF),
	// keep unsaved draft for localpath, and render save error without CommonRetry.
	s := h.a.libSrc
	d := h.a.draftText("localpath", s.settings.Global.LocalSourcePath)
	act(func() { d.text = "/fiction/local-draft" })()
	h.tt.Frame()

	fakeSrv.mu.Lock()
	fakeSrv.values["kcefEnabled"] = true
	fakeSrv.mu.Unlock()

	readsBefore := readCount.Load()
	failWrite.Store(true)
	n := 4
	h.a.saveLibSrcGlobal(settingsGroupSources, backend.GlobalLibrarySourceSettingsPatch{MaxSourcesInParallel: &n})
	h.until("libsrc save failed and reread finished", func() bool {
		return s.saving == "" && !s.loading && s.saveErr != nil && readCount.Load() > readsBefore
	})
	h.tt.Frame()
	if !s.settings.Global.KCEFEnabled {
		t.Fatal("libsrc reread did not refresh authoritative server state")
	}
	if h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("libsrc save failure should not render blind Retry button; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["localpath"].text != "/fiction/local-draft" {
		t.Fatalf("libsrc reread overwrote unsaved draft: got %q", h.a.settingTexts["localpath"].text)
	}

	// 2. Write fails AND automatic reread fails: keep rows, saveErr, draft, block writes, and GET-only retry recovers.
	writesBefore := writeCount.Load()
	failRead.Store(true)
	h.a.saveLibSrcGlobal(settingsGroupSources, backend.GlobalLibrarySourceSettingsPatch{MaxSourcesInParallel: &n})
	h.until("libsrc save and reread both failed", func() bool {
		return s.saving == "" && !s.loading && s.saveErr != nil && s.err != nil
	})
	h.tt.Frame()
	if !h.tt.HasText(zh.SettingsMaxSources()) {
		t.Fatalf("libsrc reread failure wiped rows; visible: %q", h.tt.Texts())
	}
	if !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("libsrc reread failure did not show safe reread Retry button; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["localpath"].text != "/fiction/local-draft" {
		t.Fatalf("libsrc reread failure lost draft: got %q", h.a.settingTexts["localpath"].text)
	}
	writesAfterFail := writeCount.Load()
	if writesAfterFail != writesBefore+1 {
		t.Fatalf("unexpected write count: got %d, want %d", writesAfterFail, writesBefore+1)
	}
	// New writes blocked while s.err != nil.
	h.a.saveLibSrcGlobal(settingsGroupSources, backend.GlobalLibrarySourceSettingsPatch{MaxSourcesInParallel: &n})
	h.settle()
	if writeCount.Load() != writesAfterFail {
		t.Fatal("saveLibSrcGlobal sent write while reread error was active")
	}

	readsBeforeRetry := readCount.Load()
	failRead.Store(false)
	failWrite.Store(false)
	scrollInto(h, zh.CommonRetry())
	h.click(zh.CommonRetry())
	h.until("libsrc reread retry recovered", func() bool {
		return !s.loading && s.err == nil && !h.tt.HasText(zh.CommonRetry())
	})
	if writeCount.Load() != writesAfterFail {
		t.Fatal("libsrc reread Retry resent write")
	}
	if readCount.Load() <= readsBeforeRetry {
		t.Fatal("libsrc reread Retry did not trigger read")
	}
	if h.a.settingTexts["localpath"].text != "/fiction/local-draft" {
		t.Fatalf("libsrc reread Retry overwrote draft: got %q", h.a.settingTexts["localpath"].text)
	}
}

// scriptedSyncBackend wraps fakeSyncBackend with read/write counters and injectable read/startSync failures.
type scriptedSyncBackend struct {
	*fakeSyncBackend
	readErr      error
	startSyncErr error
	readBlock    chan struct{}
	connectBlock chan struct{}
	readCount    atomic.Int32
	writeCount   atomic.Int32
	startCount   atomic.Int32
}

func (b *scriptedSyncBackend) ReadSyncSettings(ctx context.Context, access backend.DownloadSettingsAccess) (backend.SyncSettings, error) {
	b.readCount.Add(1)
	b.mu.Lock()
	block := b.readBlock
	err := b.readErr
	b.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return backend.SyncSettings{}, ctx.Err()
		}
	}
	if err != nil {
		return backend.SyncSettings{}, err
	}
	return b.fakeSyncBackend.ReadSyncSettings(ctx, access)
}

func (b *scriptedSyncBackend) ConnectKoSync(ctx context.Context, access backend.DownloadSettingsAccess, c backend.KoSyncCredentials) (backend.KoSyncConnectResult, error) {
	b.mu.Lock()
	block := b.connectBlock
	b.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return backend.KoSyncConnectResult{}, ctx.Err()
		}
	}
	return b.fakeSyncBackend.ConnectKoSync(ctx, access, c)
}

func (b *scriptedSyncBackend) SaveSyncSettings(ctx context.Context, access backend.DownloadSettingsAccess, p backend.SyncSettingsPatch, key *string) (backend.SyncSettings, error) {
	b.writeCount.Add(1)
	return b.fakeSyncBackend.SaveSyncSettings(ctx, access, p, key)
}

func (b *scriptedSyncBackend) StartSync(ctx context.Context, access backend.DownloadSettingsAccess) (backend.StartSyncResult, error) {
	b.startCount.Add(1)
	b.mu.Lock()
	err := b.startSyncErr
	b.mu.Unlock()
	if err != nil {
		return "", err
	}
	return b.fakeSyncBackend.StartSync(ctx, access)
}

// TestSyncSettingsSaveFailureReloadsAndKeepsStartSyncRetry verifies that saveSync rereads on failure
// without showing a blind retry button, handles reread failure safely, and keeps startSyncNow's retry button.
func TestSyncSettingsSaveFailureReloadsAndKeepsStartSyncRetry(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	b := &scriptedSyncBackend{fakeSyncBackend: newFakeSyncBackend()}
	act(func() { h.a.syncBackend = b })()
	openSettingsTab(h, "sync")
	h.until("sync settings loaded", func() bool {
		return h.a.syncView != nil && h.a.syncView.loaded && !h.a.syncView.loading && h.tt.HasText(zh.SettingsSyncEnable())
	})
	s := h.a.syncView

	// 1. Save fails while server changed host externally: must reread, update host, keep interval draft, no CommonRetry.
	act(func() { h.a.settingTexts["sy-interval"].text = "45" })()
	h.tt.Frame()

	b.mu.Lock()
	b.settings.SyncYomi.Host = "https://updated.example.com"
	b.saveErr = errors.New("虚构的保存超时")
	b.mu.Unlock()

	readsBefore := b.readCount.Load()
	h.click(zh.SettingsActionSave())
	h.until("sync save failed and reread completed", func() bool {
		return s.saving == "" && !s.loading && s.saveErr != nil && b.readCount.Load() > readsBefore
	})
	h.tt.Frame()
	if s.snap.Settings.SyncYomi.Host != "https://updated.example.com" {
		t.Fatalf("sync reread did not refresh authoritative server host: got %q", s.snap.Settings.SyncYomi.Host)
	}
	if h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("sync save failure should not render blind Retry button; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["sy-interval"].text != "45" {
		t.Fatalf("sync reread overwrote unsaved interval draft: got %q", h.a.settingTexts["sy-interval"].text)
	}

	// 2. Save fails AND reread fails: preserve rows, saveErr, draft, block writes, GET-only retry recovers.
	writesBefore := b.writeCount.Load()
	b.mu.Lock()
	b.readErr = errors.New("虚构的重读失败")
	b.mu.Unlock()

	h.click(zh.SettingsActionSave())
	h.until("sync save and reread both failed", func() bool {
		return s.saving == "" && !s.loading && s.saveErr != nil && s.err != nil
	})
	h.tt.Frame()
	if !h.tt.HasText(zh.SettingsSyncEnable()) || !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("sync reread failure did not keep rows and reread Retry; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["sy-interval"].text != "45" {
		t.Fatalf("sync reread failure lost draft: got %q", h.a.settingTexts["sy-interval"].text)
	}
	writesAfterFail := b.writeCount.Load()
	if writesAfterFail != writesBefore+1 {
		t.Fatalf("unexpected write count: got %d, want %d", writesAfterFail, writesBefore+1)
	}
	on := false
	h.a.saveSync(settingsGroupSyncYomi, backend.SyncSettingsPatch{SyncYomiEnabled: &on}, nil)
	h.settle()
	if b.writeCount.Load() != writesAfterFail {
		t.Fatal("saveSync sent write while reread error was active")
	}

	readsBeforeRetry := b.readCount.Load()
	b.mu.Lock()
	b.readErr, b.saveErr = nil, nil
	b.mu.Unlock()
	scrollInto(h, zh.CommonRetry())
	h.click(zh.CommonRetry())
	h.until("sync reread retry recovered", func() bool {
		return !s.loading && s.err == nil && !h.tt.HasText(zh.CommonRetry())
	})
	if b.writeCount.Load() != writesAfterFail {
		t.Fatal("sync reread Retry resent write")
	}
	if b.readCount.Load() <= readsBeforeRetry {
		t.Fatal("sync reread Retry did not trigger read")
	}
	if h.a.settingTexts["sy-interval"].text != "45" {
		t.Fatalf("sync reread Retry overwrote draft: got %q", h.a.settingTexts["sy-interval"].text)
	}

	// 3. startSyncNow is an idempotent action: failure MUST still render Retry and clicking it triggers StartSync again.
	b.mu.Lock()
	b.startSyncErr = errors.New("虚构的同步启动失败")
	b.mu.Unlock()
	scrollInto(h, zh.SettingsSyncNow())
	clickControl(h, zh.SettingsSyncNow())
	h.until("startSyncNow failed with retry", func() bool {
		return !s.starting && h.tt.HasText(zh.CommonRetry())
	})
	startsBefore := b.startCount.Load()
	b.mu.Lock()
	b.startSyncErr = nil
	b.mu.Unlock()
	scrollInto(h, zh.CommonRetry())
	h.click(zh.CommonRetry())
	h.until("startSyncNow retried", func() bool {
		return b.startCount.Load() > startsBefore
	})
}

// TestBackupSettingsSaveFailureReloadsAndKeepsDraft verifies that automatic backup settings save failure
// rereads settings without showing a blind retry button, preserves unsaved drafts, and handles reread failure safely.
func TestBackupSettingsSaveFailureReloadsAndKeepsDraft(t *testing.T) {
	h, fakeSrv := serverSettingsHarness(t)
	var failWrite, failRead atomic.Bool
	var readCount, writeCount atomic.Int32
	origExtra := h.fake.Extra
	h.fake.Extra = func(op string, vars map[string]any) (string, bool) {
		switch op {
		case "AutoBackupSettings":
			readCount.Add(1)
			if failRead.Load() {
				return "", false
			}
		case "SaveAutoBackupSettings":
			writeCount.Add(1)
			if failWrite.Load() {
				return "", false
			}
		}
		return origExtra(op, vars)
	}

	openSettingsTab(h, "backup")
	h.until("backup settings loaded", func() bool {
		s := h.a.backupView
		return s != nil && s.loaded && !s.loading && h.tt.HasText(zh.SettingsBackupInterval())
	})
	s := h.a.backupView

	// 1. Server value changed externally, write fails: must reread, update authoritative TTL,
	// keep unsaved draft for bk-path, and omit CommonRetry.
	d := h.a.draftText("bk-path", s.snap.Settings.Path)
	act(func() { d.text = "/fiction/backup-draft" })()
	h.tt.Frame()

	fakeSrv.mu.Lock()
	fakeSrv.values["backupTTL"] = 30
	fakeSrv.mu.Unlock()

	readsBefore := readCount.Load()
	failWrite.Store(true)
	interval := 7
	h.a.saveBackupSettings(settingsGroupAutomaticBackup, backend.AutoBackupSettingsPatch{BackupInterval: &interval})
	h.until("backup save failed and reread completed", func() bool {
		return s.saving == "" && !s.loading && s.saveErr != nil && readCount.Load() > readsBefore
	})
	h.tt.Frame()
	if s.snap.Settings.TTL != 30 {
		t.Fatalf("backup reread did not refresh authoritative server TTL: got %d, want 30", s.snap.Settings.TTL)
	}
	if h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("backup save failure should not render blind Retry button; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["bk-path"].text != "/fiction/backup-draft" {
		t.Fatalf("backup reread overwrote unsaved draft: got %q", h.a.settingTexts["bk-path"].text)
	}

	// 2. Write fails AND reread fails: keep loaded rows, saveErr, draft, block writes, GET-only retry recovers.
	writesBefore := writeCount.Load()
	failRead.Store(true)
	h.a.saveBackupSettings(settingsGroupAutomaticBackup, backend.AutoBackupSettingsPatch{BackupInterval: &interval})
	h.until("backup save and reread both failed", func() bool {
		return s.saving == "" && !s.loading && s.saveErr != nil && s.err != nil
	})
	h.tt.Frame()
	if !h.tt.HasText(zh.SettingsBackupInterval()) || !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("backup reread failure did not keep rows and reread Retry; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["bk-path"].text != "/fiction/backup-draft" {
		t.Fatalf("backup reread failure lost draft: got %q", h.a.settingTexts["bk-path"].text)
	}
	writesAfterFail := writeCount.Load()
	if writesAfterFail != writesBefore+1 {
		t.Fatalf("unexpected write count: got %d, want %d", writesAfterFail, writesBefore+1)
	}
	h.a.saveBackupSettings(settingsGroupAutomaticBackup, backend.AutoBackupSettingsPatch{BackupInterval: &interval})
	h.settle()
	if writeCount.Load() != writesAfterFail {
		t.Fatal("saveBackupSettings sent write while reread error was active")
	}

	readsBeforeRetry := readCount.Load()
	failRead.Store(false)
	failWrite.Store(false)
	scrollInto(h, zh.CommonRetry())
	h.click(zh.CommonRetry())
	h.until("backup reread retry recovered", func() bool {
		return !s.loading && s.err == nil && !h.tt.HasText(zh.CommonRetry())
	})
	if writeCount.Load() != writesAfterFail {
		t.Fatal("backup reread Retry resent write")
	}
	if readCount.Load() <= readsBeforeRetry {
		t.Fatal("backup reread Retry did not trigger read")
	}
	if h.a.settingTexts["bk-path"].text != "/fiction/backup-draft" {
		t.Fatalf("backup reread Retry overwrote draft: got %q", h.a.settingTexts["bk-path"].text)
	}
}

// TestSyncSettingsReenterInteractiveWhileRefreshing verifies that re-entering the sync settings page
// keeps controls interactive while the background refresh is still in-flight.
func TestSyncSettingsReenterInteractiveWhileRefreshing(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	b := &scriptedSyncBackend{fakeSyncBackend: newFakeSyncBackend()}
	act(func() { h.a.syncBackend = b })()
	openSettingsTab(h, "sync")
	h.until("sync settings loaded", func() bool {
		return h.a.syncView != nil && h.a.syncView.loaded && !h.a.syncView.loading && h.tt.HasText(zh.SettingsSyncEnable())
	})
	s := h.a.syncView
	initialEnabled := s.snap.Settings.SyncYomi.Enabled

	// Leave and re-enter while the background refresh is blocked.
	openSettingsTab(h, "downloads")
	releaseRead := make(chan struct{})
	b.mu.Lock()
	b.readBlock = releaseRead
	b.mu.Unlock()
	t.Cleanup(func() {
		select {
		case <-releaseRead:
		default:
			close(releaseRead)
		}
	})

	openSettingsTab(h, "sync")
	h.until("sync background refresh in-flight", func() bool {
		return s.loading && h.tt.HasText(zh.SettingsSyncEnable())
	})

	// Clicking the enable switch during normal background refresh must still save immediately.
	writesBefore := b.writeCount.Load()
	clickControl(h, zh.SettingsSyncEnable())
	h.until("sync toggle saved while refresh still in-flight", func() bool {
		return b.writeCount.Load() > writesBefore && s.saving == "" && s.snap.Settings.SyncYomi.Enabled == !initialEnabled
	})

	close(releaseRead)
	h.until("sync background refresh finished", func() bool {
		return !s.loading
	})
}

// TestBackupSettingsReenterInteractiveWhileRefreshing verifies that re-entering the backup settings page
// keeps controls interactive while the background refresh is still in-flight.
func TestBackupSettingsReenterInteractiveWhileRefreshing(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	var blockRead atomic.Bool
	releaseRead := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-releaseRead:
		default:
			close(releaseRead)
		}
	})
	var writeCount atomic.Int32
	origExtra := h.fake.Extra
	h.fake.Extra = func(op string, vars map[string]any) (string, bool) {
		switch op {
		case "AutoBackupSettings":
			if blockRead.Load() {
				<-releaseRead
			}
		case "SaveAutoBackupSettings":
			writeCount.Add(1)
		}
		return origExtra(op, vars)
	}

	openSettingsTab(h, "backup")
	h.until("backup settings loaded", func() bool {
		s := h.a.backupView
		return s != nil && s.loaded && !s.loading && h.tt.HasText(zh.SettingsBackupInterval())
	})
	s := h.a.backupView
	initialManga := s.snap.Settings.IncludeManga

	openSettingsTab(h, "downloads")
	blockRead.Store(true)
	openSettingsTab(h, "backup")
	h.until("backup background refresh in-flight", func() bool {
		return s.loading && h.tt.HasText(zh.SettingsManga())
	})

	// Clicking an include switch during normal background refresh must still be accepted immediately.
	writesBefore := writeCount.Load()
	scrollInto(h, zh.SettingsManga())
	clickControl(h, zh.SettingsManga())
	h.until("backup toggle accepted while refresh still in-flight", func() bool {
		return s.loading && (s.saving == string(settingsGroupBackupIncludes) || writeCount.Load() > writesBefore) // The save may finish before this first looks.
	})

	blockRead.Store(false)
	close(releaseRead)
	h.until("backup toggle finished saving", func() bool {
		return !s.loading && s.saving == "" && writeCount.Load() > writesBefore && s.snap.Settings.IncludeManga == !initialManga
	})
}

// TestLibSrcSettingsReenterInteractiveWhileRefreshing verifies that re-entering the library and source
// settings pages keeps controls interactive while the background refresh is still in-flight.
func TestLibSrcSettingsReenterInteractiveWhileRefreshing(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	var blockRead atomic.Bool
	var releaseRead chan struct{}
	var writeCount atomic.Int32
	origExtra := h.fake.Extra
	h.fake.Extra = func(op string, vars map[string]any) (string, bool) {
		switch op {
		case "GlobalLibrarySourceSettingsRead":
			if blockRead.Load() {
				<-releaseRead
			}
		case "GlobalLibrarySourceSettingsWrite", "PersonalLibraryUpdateSettingsWrite":
			writeCount.Add(1)
		}
		return origExtra(op, vars)
	}

	// 1. Source settings tab: re-enter while refresh is blocked, click KCEF switch.
	openSettingsTab(h, "sources")
	h.until("source settings loaded", func() bool {
		s := h.a.libSrc
		return s != nil && s.loaded && !s.loading && h.tt.HasText(zh.SettingsKCEF())
	})
	s := h.a.libSrc
	initialKCEF := s.settings.Global.KCEFEnabled

	openSettingsTab(h, "downloads")
	releaseRead = make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-releaseRead:
		default:
			close(releaseRead)
		}
	})
	blockRead.Store(true)
	openSettingsTab(h, "sources")
	h.until("source background refresh in-flight", func() bool {
		return s.loading && h.tt.HasText(zh.SettingsKCEF())
	})

	writesBefore := writeCount.Load()
	scrollInto(h, zh.SettingsKCEF())
	clickControl(h, zh.SettingsKCEF())
	h.until("source toggle accepted while refresh still in-flight", func() bool {
		return s.loading && (s.saving == string(settingsGroupSources) || writeCount.Load() > writesBefore) // The save may finish before this first looks.
	})
	blockRead.Store(false)
	close(releaseRead)
	h.until("source toggle finished saving", func() bool {
		return !s.loading && s.saving == "" && writeCount.Load() > writesBefore && s.settings.Global.KCEFEnabled == !initialKCEF
	})

	// 2. Library settings tab: re-enter while refresh is blocked, click SkipUnread switch.
	openSettingsTab(h, "library")
	h.until("library settings loaded", func() bool {
		return !s.loading && h.tt.HasText(zh.SettingsSkipUnread())
	})
	initialSkip := s.settings.Personal.ExcludeUnreadChapters

	openSettingsTab(h, "downloads")
	releaseRead2 := make(chan struct{})
	releaseRead = releaseRead2
	t.Cleanup(func() {
		select {
		case <-releaseRead2:
		default:
			close(releaseRead2)
		}
	})
	blockRead.Store(true)
	openSettingsTab(h, "library")
	h.until("library background refresh in-flight", func() bool {
		return s.loading && h.tt.HasText(zh.SettingsSkipUnread())
	})

	writesBefore = writeCount.Load()
	scrollInto(h, zh.SettingsSkipUnread())
	clickControl(h, zh.SettingsSkipUnread())
	h.until("library toggle accepted while refresh still in-flight", func() bool {
		return s.loading && (s.saving == string(settingsGroupCheck) || writeCount.Load() > writesBefore) // The save may finish before this first looks.
	})
	blockRead.Store(false)
	close(releaseRead2)
	h.until("library toggle finished saving", func() bool {
		return !s.loading && s.saving == "" && writeCount.Load() > writesBefore && s.settings.Personal.ExcludeUnreadChapters == !initialSkip
	})
}

// TestSyncSettingsSaveFailureDuringKoConnectDefersReload verifies that a SyncYomi save failure while
// KOReader connect is in-flight defers the authoritative reread until connect completes instead of dropping it.
func TestSyncSettingsSaveFailureDuringKoConnectDefersReload(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	b := &scriptedSyncBackend{fakeSyncBackend: newFakeSyncBackend()}
	act(func() { h.a.syncBackend = b })()
	openSettingsTab(h, "sync")
	h.until("sync settings loaded", func() bool {
		return h.a.syncView != nil && h.a.syncView.loaded && !h.a.syncView.loading && h.tt.HasText(zh.SettingsSyncEnable())
	})
	s := h.a.syncView

	releaseConnect := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-releaseConnect:
		default:
			close(releaseConnect)
		}
	})
	b.mu.Lock()
	b.connectBlock = releaseConnect
	b.mu.Unlock()

	act(func() {
		s.koAddr = "https://kosync.example.com"
		s.koUser = "demo-user"
		s.koPass = "demo-pass"
		h.a.connectKoSync()
	})()
	h.until("ko connect in-flight", func() bool { return s.connecting })

	b.mu.Lock()
	b.settings.SyncYomi.Host = "https://deferred.example.com"
	b.saveErr = errors.New("虚构的保存超时")
	b.mu.Unlock()

	readsBefore := b.readCount.Load()
	on := false
	act(func() {
		h.a.saveSync(settingsGroupSyncYomi, backend.SyncSettingsPatch{SyncYomiEnabled: &on}, nil)
	})()
	h.until("sync save failed with deferred reload", func() bool {
		return s.saving == "" && s.failed != "" && s.reloadPending && s.reloading()
	})

	// Further writes stay blocked until the deferred reread finishes.
	writesAfterFail := b.writeCount.Load()
	act(func() {
		h.a.saveSync(settingsGroupSyncYomi, backend.SyncSettingsPatch{SyncYomiEnabled: &on}, nil)
	})()
	h.settle()
	if b.writeCount.Load() != writesAfterFail {
		t.Fatal("saveSync sent write while deferred reload was pending")
	}

	close(releaseConnect)
	h.until("deferred reload completed after ko connect", func() bool {
		return !s.connecting && !s.loading && !s.reloadPending && b.readCount.Load() > readsBefore
	})
	if s.snap.Settings.SyncYomi.Host != "https://deferred.example.com" {
		t.Fatalf("deferred reread did not refresh authoritative host: got %q", s.snap.Settings.SyncYomi.Host)
	}
}

// TestLibSrcKCEFSaveFailureAppliedOnServerShowsRestartNotice verifies that when toggling KCEF fails
// with an unconfirmed response/timeout but the server applied the change, the automatic reread still
// sets the restart notice.
func TestLibSrcKCEFSaveFailureAppliedOnServerShowsRestartNotice(t *testing.T) {
	h, fakeSrv := serverSettingsHarness(t)
	origExtra := h.fake.Extra
	h.fake.Extra = func(op string, vars map[string]any) (string, bool) {
		if op == "GlobalLibrarySourceSettingsWrite" {
			// Simulate server applying KCEF change before the response is lost/times out.
			fakeSrv.mu.Lock()
			fakeSrv.values["kcefEnabled"] = true
			fakeSrv.mu.Unlock()
			return "", false
		}
		return origExtra(op, vars)
	}

	openSettingsTab(h, "sources")
	h.until("source settings loaded", func() bool {
		s := h.a.libSrc
		return s != nil && s.loaded && !s.loading && h.tt.HasText(zh.SettingsKCEF())
	})
	s := h.a.libSrc
	if s.settings.Global.KCEFEnabled || s.restart {
		t.Fatalf("unexpected initial KCEF state: enabled=%v restart=%v", s.settings.Global.KCEFEnabled, s.restart)
	}

	scrollInto(h, zh.SettingsKCEF())
	clickControl(h, zh.SettingsKCEF())
	h.until("KCEF save failed and reread finished", func() bool {
		return s.saving == "" && !s.loading && s.saveErr != nil && s.settings.Global.KCEFEnabled
	})
	h.tt.Frame()
	if !s.restart {
		t.Fatal("expected s.restart to be true when KCEF changed on server across reread")
	}
	if !h.tt.HasText(zh.SettingsKCEFRestart()) {
		t.Fatalf("expected KCEF restart notice to be visible; visible: %q", h.tt.Texts())
	}
}
