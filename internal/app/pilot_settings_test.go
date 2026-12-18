package app

import (
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestPilotSettingsPages(t *testing.T) {
	setForTest(t, &buildIcon, appIconCoral)
	m := locales.In("zh-CN")
	fake := apitest.New("NONE")
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	var mu sync.Mutex
	var pending []func()
	cfg := loadConfig(t.TempDir())
	cfg.Server = srv.URL
	a := newApp(cfg, &backend.MemoryTokens{}, func(fn func()) {
		mu.Lock()
		pending = append(pending, act(fn))
		mu.Unlock()
	})
	a.offlineRoot = t.TempDir()
	a.reduceMotion = true
	a.landing = sectionLib
	t.Cleanup(func() { a.stop() })

	tt := ui.NewTester(a.view, 1160, 760)
	tt.SetLocale("zh-CN")
	until := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			fns := pending
			pending = nil
			mu.Unlock()
			for _, fn := range fns {
				fn()
			}
			tt.Frame()
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("Timed out waiting for %s; tab=%q page=%q texts=%q", what, a.settingsTab, a.settingsPage, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	a.start()
	until("library opened", func() bool { return a.screen == screenMain && a.libraryLoaded })

	// Open Settings to the default General pane.
	if err := tt.Click(m.NavSettings()); err != nil {
		t.Fatalf("Open Settings: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.SettingsGeneralStartup()) {
		t.Fatalf("General tab did not render: %q", tt.Texts())
	}

	// Switch to Appearance and change the app icon.
	if err := tt.Click(m.SettingsTabLook()); err != nil {
		t.Fatalf("Switch to Appearance: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.SettingsTheme()) {
		t.Fatalf("Appearance tab did not render: %q", tt.Texts())
	}
	if err := tt.Click(m.SettingsAppIconDev()); err != nil {
		t.Fatalf("Select the blue-purple app icon: %v", err)
	}
	tt.Frame()
	if a.cfg.appIcon() != appIconDev {
		t.Fatalf("Unexpected app icon=%q", a.cfg.appIcon())
	}

	// Open Controls and Shortcuts from Reading, then use Back to return to Reading.
	if err := tt.Click(m.SettingsTabRead()); err != nil {
		t.Fatalf("Switch to Reading: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.SettingsReadingModeSection()) {
		t.Fatalf("Reading tab did not render: %q", tt.Texts())
	}
	// Reading is long, so scroll to the bottom before clicking Shortcuts and Gestures.
	for range 12 {
		tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 120, true, 0)
	}
	tt.Frame()
	if err := tt.Click(m.SettingsReaderOperations()); err != nil {
		r, _ := tt.Find(m.SettingsReaderOperations())
		t.Fatalf("Open the controls subpage (rect=%+v): %v", r, err)
	}
	tt.Frame()
	if a.settingsPage != pageReaderKeys || !tt.HasText("← →") {
		t.Fatalf("Shortcuts subpage did not render: page=%q texts=%q", a.settingsPage, tt.Texts())
	}
	if err := tt.Click(m.SettingsBackTo(m.SettingsTabRead())); err != nil {
		t.Fatalf("Return to Reading: %v", err)
	}
	tt.Frame()
	if a.settingsPage != "" {
		t.Fatalf("The subpage did not close: page=%q", a.settingsPage)
	}

	// Switch to Library (categories, updates, tags, and Read Later).
	if err := tt.Click(m.SettingsTabLibrary()); err != nil {
		t.Fatalf("Switch to Library: %v", err)
	}
	until("Library settings loaded", func() bool {
		return tt.HasText(m.SettingsCategories()) && tt.HasText(m.SettingsAutoCheckUpdates())
	})

	// Switch to Sources (extension repos and source settings).
	if err := tt.Click(m.SettingsTabSources()); err != nil {
		t.Fatalf("Switch to Sources: %v", err)
	}
	until("Sources settings loaded", func() bool {
		return tt.HasText(m.SettingsExtensionStores()) && tt.HasText(m.SettingsSourceSection())
	})

	// Switch to Downloads (offline cache, server downloads, and automatic downloads).
	if err := tt.Click(m.SettingsTabDownloads()); err != nil {
		t.Fatalf("Switch to Downloads: %v", err)
	}
	until("Downloads settings loaded", func() bool {
		return tt.HasText(m.SettingsServerDownloads())
	})

	// Switch to Tracking.
	if err := tt.Click(m.SettingsTabTracking()); err != nil {
		t.Fatalf("Switch to Tracking: %v", err)
	}
	until("Tracking settings loaded", func() bool {
		return tt.HasText(m.SettingsTrackingSites())
	})

	// Switch to Backup.
	if err := tt.Click(m.SettingsTabBackup()); err != nil {
		t.Fatalf("Switch to Backup: %v", err)
	}
	until("Backup settings loaded", func() bool {
		return tt.HasText(m.SettingsBackupAndRestore()) && tt.HasText(m.SettingsAutomaticBackup())
	})

	// Switch to Sync.
	if err := tt.Click(m.SettingsTabSync()); err != nil {
		t.Fatalf("Switch to Sync: %v", err)
	}
	until("Sync settings loaded", func() bool {
		return tt.HasText(m.SettingsSyncYomiTitle())
	})

	// Visit Server and About.
	if err := tt.Click(m.SettingsTabServer()); err != nil {
		t.Fatalf("Switch to Server: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.SettingsServerCurrent()) {
		t.Fatalf("Server tab did not render: %q", tt.Texts())
	}
	if err := tt.Click(m.SettingsTabAbout()); err != nil {
		t.Fatalf("Switch to About: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.SettingsActionCheckUpdate()) {
		t.Fatalf("About tab did not render: %q", tt.Texts())
	}

	// Use sidebar Back to return to Library.
	if err := tt.Click(m.SettingsActionBack()); err != nil {
		t.Fatalf("Exit Settings: %v", err)
	}
	tt.Frame()
	if a.section != sectionLib {
		t.Fatalf("Unexpected section=%q after leaving Settings", a.section)
	}

	pilotReports(t, tt)
}

func TestPilotLangPicker(t *testing.T) {
	m := locales.In("zh-CN")
	var f langFilter
	changes := 0
	counts := []langCount{{lang: "zh", n: 12}, {lang: "en", n: 8}, {lang: "ja", n: 5}}
	tt := ui.NewTester(func() {
		ui.Current().SetTheme(appTheme(false, false))
		langPicker(&f, func() []string { return []string{"zh"} }, func() []langCount { return counts }, func() { changes++ })
	}, 600, 600)
	tt.SetLocale("zh-CN")
	tt.Frame()

	// Click the trigger to open the language selector.
	if err := tt.Click(m.BrowseLanguageFilter(languageName(m, "zh"))); err != nil {
		t.Fatalf("Open the language picker: %v", err)
	}
	for range 25 {
		tt.Advance(16 * time.Millisecond)
	}
	if !f.open || !tt.HasText(m.BrowseShowLanguages()) {
		t.Fatalf("The language picker did not open: open=%v texts=%q", f.open, tt.Texts())
	}
	// Select English.
	if err := tt.Click(m.BrowseLanguageChip(languageName(m, "en"), 8)); err != nil {
		t.Fatalf("Click the English language chip: %v", err)
	}
	tt.Frame()
	if changes != 1 || len(f.current([]string{"zh"})) != 2 {
		t.Fatalf("Changing the language did not take effect: changes=%d cur=%v", changes, f.current([]string{"zh"}))
	}
	// Select All Languages.
	if err := tt.Click(m.BrowseAllLanguages()); err != nil {
		t.Fatalf("Click All languages: %v", err)
	}
	tt.Frame()
	if changes != 2 || len(f.current([]string{"zh"})) != 0 {
		t.Fatalf("Selecting All languages did not take effect: changes=%d cur=%v", changes, f.current([]string{"zh"}))
	}

	pilotReports(t, tt)
}
