package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

func TestSettingTipBehavior(t *testing.T) {
	h := shikiSettingsHarness(t)

	// Open the Backup tab where both the row tip (backup-now) and section tip (suwayomi-import) are present.
	openSettingsTab(h, "backup")
	backupTipLabel := zh.SettingsTipAria(zh.SettingsBackupNow())
	suwayomiTipLabel := zh.SettingsTipAria(zh.SettingsSuwayomiImport())
	h.until("backup tab tips mounted", func() bool {
		_, ok1 := h.tt.AccessNamed(backupTipLabel)
		_, ok2 := h.tt.AccessNamed(suwayomiTipLabel)
		return ok1 && ok2
	})

	// Both static/live explanations should be collapsed initially.
	if h.tt.HasText(zh.SettingsBackupNowHint()) {
		t.Fatal("backup now hint should be collapsed inside its info tip")
	}
	if h.tt.HasText(zh.SettingsSuwayomiImportIntro()) {
		t.Fatal("suwayomi import intro should be collapsed inside its section info tip")
	}

	// Opening the tab requests the real omissions. Wait for that result, or it may land later and overwrite the simulated one.
	h.until("backup omissions loaded", func() bool { return !h.a.backupView.loadingWorkPreview })

	// Simulate omitted works and verify alert indicator flips on.
	h.a.backupView.backupOmissions = backend.WorkBackupOmissions{Groups: 2, MarkedWorks: 5}
	epoch.Set(epoch.Get() + 1)
	h.tt.Frame()
	if h.tt.HasText(zh.SettingsBackupWorksOmitted(2)) || h.tt.HasText(zh.SettingsBackupWorkMarksOmitted(5)) {
		t.Fatal("backup omission notes should not render inline")
	}

	// Clicking the backup-now tip opens it and reveals both the format note and omission details.
	h.click(backupTipLabel)
	h.until("backup now tip opened", func() bool {
		return h.tt.HasText(zh.SettingsBackupNowHint()) &&
			h.tt.HasText(zh.SettingsBackupWorksOmitted(2)) &&
			h.tt.HasText(zh.SettingsBackupWorkMarksOmitted(5))
	})

	// Pressing Escape closes only the tip and keeps the user on the Backup tab.
	h.tt.Key(0, ui.KeyEscape)
	h.until("tip closed on escape", func() bool {
		return !settingTipOpen("backup-now")
	})
	if h.a.section != sectionSettings || h.a.settingsTab != "backup" {
		t.Fatalf("Escape left backup tab: section=%q tab=%q", h.a.section, h.a.settingsTab)
	}

	// Opening a second tip automatically closes the first tip (single-open mutual exclusion).
	// Open the lower section tip first so the upper row tip remains unobstructed above it.
	h.click(suwayomiTipLabel)
	h.until("suwayomi tip opened", func() bool {
		return settingTipOpen("suwayomi-import") && h.tt.HasText(zh.SettingsSuwayomiImportIntro())
	})
	h.click(backupTipLabel)
	h.until("backup tip opened and suwayomi tip closed", func() bool {
		return settingTipOpen("backup-now") && !settingTipOpen("suwayomi-import")
	})

	// Switching tabs closes any open tip.
	openSettingsTab(h, tabGeneral)
	h.until("tip closed on tab switch", func() bool {
		return !settingTipOpen("backup-now") && activeSettingTip == nil
	})
}

func TestSettingsGeneralTrimsRedundantHints(t *testing.T) {
	h := shikiSettingsHarness(t)
	h.a.cfg.NoticeFavorites = true
	openSettingsTab(h, tabGeneral)
	h.until("general tab rendered", func() bool {
		return h.tt.HasText(zh.SettingsNewChapterNotice())
	})
	// Dynamic shelf names should stay visible inline (e.g. Special Attention / NoticeFavorites label).
	if !h.tt.HasText(zh.SettingsNoticeFavorites()) && !h.tt.HasText(zh.SettingsNoticeShelves()) {
		t.Fatal("expected notice shelf row to remain visible on general tab")
	}
	// General tab should not carry any redundant info tips.
	for _, label := range []string{
		zh.SettingsTipAria(zh.SettingsNewChapterNotice()),
		zh.SettingsTipAria(zh.SettingsStartAtLoginMac()),
		zh.SettingsTipAria(zh.SettingsStartAtLogin()),
		zh.SettingsTipAria(zh.SettingsMenuBarIcon()),
		zh.SettingsTipAria(zh.TouchBarBrowseSetting()),
	} {
		if _, ok := h.tt.AccessNamed(label); ok {
			t.Fatalf("unexpected info tip button %q on general tab", label)
		}
	}
}
