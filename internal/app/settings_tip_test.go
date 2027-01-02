package app

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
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

func rectOverlapArea(a, b ui.Rect) float32 {
	x0 := max(a.X, b.X)
	y0 := max(a.Y, b.Y)
	x1 := min(a.X+a.W, b.X+b.W)
	y1 := min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	return (x1 - x0) * (y1 - y0)
}

func focusTipButtonByTab(t *testing.T, tt *ui.Tester, target string) ui.AccessInfo {
	t.Helper()
	for range 64 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		for _, n := range tt.AccessAll() {
			if n.Focused && n.Role == ui.RoleButton && n.Name == target {
				return n
			}
		}
	}
	t.Fatalf("could not focus tip button %q via Tab", target)
	return ui.AccessInfo{}
}

func settingTipPopoverBounds(tt *ui.Tester, tipLabel string) (ui.Rect, bool) {
	for _, n := range tt.AccessAll() {
		if n.Name == tipLabel && n.Role != ui.RoleButton && n.Bounds.W > 0 && n.Bounds.H > 0 {
			return n.Bounds, true
		}
	}
	return ui.Rect{}, false
}

func TestSettingTipA11yAndFocusObscuration(t *testing.T) {
	for _, loc := range []string{"zh-Hans", "en"} {
		t.Run(loc, func(t *testing.T) {
			h := shikiSettingsHarness(t)
			h.tt.SetLocale(loc)
			h.tt.Frame()
			h.tt.UseScreenReader()
			h.tt.Frame()

			m := locales.In(loc)
			openSettingsTab(h, "backup")
			backupTipLabel := m.SettingsTipAria(m.SettingsBackupNow())
			suwayomiTipLabel := m.SettingsTipAria(m.SettingsSuwayomiImport())
			h.until("backup tab tips mounted", func() bool {
				_, ok1 := h.tt.AccessNamed(backupTipLabel)
				_, ok2 := h.tt.AccessNamed(suwayomiTipLabel)
				return ok1 && ok2 && !h.a.backupView.loadingWorkPreview
			})

			// 1. Alerting state (omissions) exposes HasPopup, collapsed Expanded, and non-empty Description.
			h.a.backupView.backupOmissions = backend.WorkBackupOmissions{Groups: 2, MarkedWorks: 5}
			h.a.backupView.previewFailed = false
			epoch.Set(epoch.Get() + 1)
			h.tt.Frame()

			btn, ok := h.tt.AccessNamed(backupTipLabel)
			if !ok {
				t.Fatalf("missing backup-now tip button %q", backupTipLabel)
			}
			if btn.Role != ui.RoleButton {
				t.Errorf("Role = %v, want %v", btn.Role, ui.RoleButton)
			}
			if btn.HasPopup != ui.PopupDialog {
				t.Errorf("HasPopup = %v, want %v", btn.HasPopup, ui.PopupDialog)
			}
			if btn.Expanded {
				t.Errorf("Expanded = true when collapsed, want false")
			}
			if btn.Description == "" {
				t.Errorf("Description = %q when alerting (omissions), want non-empty warning description", btn.Description)
			}

			// Alerting via previewFailed also exposes non-empty Description.
			h.a.backupView.backupOmissions = backend.WorkBackupOmissions{}
			h.a.backupView.previewFailed = true
			epoch.Set(epoch.Get() + 1)
			h.tt.Frame()
			if btn, _ = h.tt.AccessNamed(backupTipLabel); btn.Description == "" {
				t.Errorf("Description = %q when alerting (previewFailed), want non-empty warning description", btn.Description)
			}

			// Clearing alert clears Description.
			h.a.backupView.previewFailed = false
			epoch.Set(epoch.Get() + 1)
			h.tt.Frame()
			if btn, _ = h.tt.AccessNamed(backupTipLabel); btn.Description != "" {
				t.Errorf("Description = %q when not alerting, want empty", btn.Description)
			}

			// Restore omissions for open/announcement/focus-obscuration checks.
			h.a.backupView.backupOmissions = backend.WorkBackupOmissions{Groups: 2, MarkedWorks: 5}
			epoch.Set(epoch.Get() + 1)
			h.tt.Frame()

			// 2. Focus tip button and press Enter: opens popover, Expanded=true, announces full lines.
			focusTipButtonByTab(t, h.tt, backupTipLabel)
			_ = h.tt.Announcements()
			h.tt.Key(0, ui.KeyEnter)
			h.tt.Frame()
			h.until("backup-now tip opened by Enter", func() bool {
				return settingTipOpen("backup-now") && h.tt.HasText(m.SettingsBackupNowHint())
			})
			if btn, _ = h.tt.AccessNamed(backupTipLabel); !btn.Expanded {
				t.Errorf("Expanded = false after Enter, want true")
			}
			anns := h.tt.Announcements()
			wantParts := []string{
				m.SettingsBackupNowHint(),
				m.SettingsBackupWorksOmitted(2),
				m.SettingsBackupWorkMarksOmitted(5),
			}
			matched := false
			for _, ann := range anns {
				all := true
				for _, part := range wantParts {
					if !strings.Contains(ann, part) {
						all = false
						break
					}
				}
				if all {
					matched = true
					break
				}
			}
			if !matched {
				t.Errorf("Announcements() = %q, want an announcement containing %q", anns, wantParts)
			}

			// 3. Escape closes the popover and retains focus on the anchor tip button without announcing.
			_ = h.tt.Announcements()
			h.tt.Key(0, ui.KeyEscape)
			h.tt.Frame()
			h.until("backup-now tip closed by Escape", func() bool {
				return !settingTipOpen("backup-now")
			})
			btn, _ = h.tt.AccessNamed(backupTipLabel)
			if btn.Expanded {
				t.Errorf("Expanded = true after Escape, want false")
			}
			if !btn.Focused {
				t.Errorf("backup-now tip button lost focus on Escape")
			}
			if closeAnns := h.tt.Announcements(); len(closeAnns) != 0 {
				t.Errorf("unexpected announcements on Escape close: %q", closeAnns)
			}

			// 4. Re-open with Enter, then press Tab 5 times: first Tab closes tip and 0 DIP² overlap for all 5 steps.
			h.tt.Key(0, ui.KeyEnter)
			h.tt.Frame()
			h.until("backup-now tip reopened by Enter", func() bool {
				return settingTipOpen("backup-now")
			})
			h.tt.Advance(400 * time.Millisecond)
			h.tt.Frame()

			for step := 1; step <= 5; step++ {
				h.tt.Key(0, ui.KeyTab)
				h.tt.Frame()
				h.tt.Advance(500 * time.Millisecond)
				h.tt.Frame()

				if step == 1 {
					if settingTipOpen("backup-now") {
						t.Errorf("Tab #1 left backup-now tip open, want auto-closed on focus leave")
					}
					if btn, _ = h.tt.AccessNamed(backupTipLabel); btn.Expanded {
						t.Errorf("Tab #1 left Expanded = true, want false")
					}
				}
				focused, hasFocus := focusedAccessNode(h)
				if !hasFocus {
					t.Errorf("Tab #%d: no focused control", step)
					continue
				}
				if popBounds, popVisible := settingTipPopoverBounds(h.tt, backupTipLabel); popVisible {
					if overlap := rectOverlapArea(focused.Bounds, popBounds); overlap > 0 {
						t.Errorf("Tab #%d: focused %q (bounds %+v) obscured by tip popover (bounds %+v) by %.1f DIP²",
							step, focused.Name, focused.Bounds, popBounds, overlap)
					}
				}
			}

			// 5. Shift+Tab away from open tip also auto-closes without pulling focus back.
			focusTipButtonByTab(t, h.tt, backupTipLabel)
			h.tt.Key(0, ui.KeyEnter)
			h.tt.Frame()
			h.until("backup-now tip reopened for Shift+Tab", func() bool {
				return settingTipOpen("backup-now")
			})
			h.tt.Key(ui.Shift, ui.KeyTab)
			h.tt.Frame()
			h.tt.Advance(500 * time.Millisecond)
			h.tt.Frame()
			if settingTipOpen("backup-now") {
				t.Errorf("Shift+Tab left backup-now tip open, want auto-closed on focus leave")
			}
			if focused, ok := focusedAccessNode(h); !ok || focused.Name == backupTipLabel {
				t.Errorf("Shift+Tab did not move focus away from %q (focused=%q ok=%v)", backupTipLabel, focused.Name, ok)
			}
		})
	}
}

// TestSettingTipShots captures Before/After screenshots of the backup-now tip popover after keyboard Enter + Tab.
// Run with SUKIMI_TIP_SHOTS=/tmp/tip-shots SUKIMI_TIP_SHOT_PREFIX=before- (or after-).
func TestSettingTipShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_TIP_SHOTS")
	if dir == "" {
		t.Skip("run only when exporting settingTip screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	prefix := os.Getenv("SUKIMI_TIP_SHOT_PREFIX")
	for _, theme := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		h := shikiSettingsHarness(t)
		h.tt.Resize(960, 560)
		h.tt.SetLocale("en")
		h.tt.SetDark(theme.dark)
		h.tt.Frame()
		m := locales.In("en")
		openSettingsTab(h, "backup")
		backupTipLabel := m.SettingsTipAria(m.SettingsBackupNow())
		suwayomiTipLabel := m.SettingsTipAria(m.SettingsSuwayomiImport())
		h.until("backup tab ready for shot", func() bool {
			_, ok1 := h.tt.AccessNamed(backupTipLabel)
			_, ok2 := h.tt.AccessNamed(suwayomiTipLabel)
			return ok1 && ok2 && !h.a.backupView.loadingWorkPreview
		})
		h.a.backupView.backupOmissions = backend.WorkBackupOmissions{Groups: 2, MarkedWorks: 5}
		epoch.Set(epoch.Get() + 1)
		h.tt.Frame()

		focusTipButtonByTab(t, h.tt, backupTipLabel)
		h.tt.Key(0, ui.KeyEnter)
		h.tt.Frame()
		h.until("tip opened for shot", func() bool { return settingTipOpen("backup-now") })
		h.tt.Advance(500 * time.Millisecond)
		h.tt.Frame()

		// Tab until focus moves to the Suwayomi import tip button below (obscured in Before, visible in After).
		for range 8 {
			h.tt.Key(0, ui.KeyTab)
			h.tt.Frame()
			h.tt.Advance(500 * time.Millisecond)
			h.tt.Frame()
			if focused, ok := focusedAccessNode(h); ok && focused.Name == suwayomiTipLabel {
				break
			}
		}
		f, err := os.Create(filepath.Join(dir, prefix+"tip-tab-en-"+theme.name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, h.tt.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
	}
}

// Clicking a tip redraws the window; the NSFW sources page must not rebuild and drop the popover it just opened.
func TestNSFWSourcesTipStaysOpen(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "look")
	h.until("sources and marks", func() bool {
		_, sources := h.a.nsfwTargets()
		return len(sources) > 0 && h.a.marksReady(marks.NSFW)
	})
	act(func() { h.a.openSettingsPage(pageNSFWMarks) })()
	h.settle()

	h.click(zh.SettingsTipAria(zh.LibraryAllSourceNSFW()))
	h.tt.Frame()
	if !settingTipOpen("nsfw-sources") || !h.tt.HasText(zh.LibraryAllSourceNSFWHint()) {
		t.Fatalf("the sources tip did not stay open: %q", h.tt.Texts())
	}
}
