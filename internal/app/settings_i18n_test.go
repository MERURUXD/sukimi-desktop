package app

import (
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

func TestSettingsEnglishCatalogUsesCountsAndDates(t *testing.T) {
	m := locales.In("en")
	for _, tt := range []struct {
		name string
		got  string
		want string
	}{
		{"category singular", m.SettingsCategoryCount(1), "1 manga"},
		{"category plural", m.SettingsCategoryCount(2), "2 manga"},
		{"offline plural", m.SettingsOfflineStored(2, "40 MB"), "2 chapters on this device · 40 MB"},
	} {
		if tt.got != tt.want {
			t.Errorf("%s = %q, want %q", tt.name, tt.got, tt.want)
		}
	}

	status := &backend.SyncStatus{
		State:     backend.SyncStateSuccess,
		StartDate: time.Date(2026, 11, 8, 9, 20, 0, 0, time.Local),
	}
	if got := syncStateText("en", m, status); !strings.HasPrefix(got, "Last sync succeeded") || !strings.Contains(got, "Nov 8") {
		t.Errorf("localized sync status = %q", got)
	}
	tabs := map[string]string{
		tabGeneral: "General", "look": "Appearance", "read": "Reading", "library": "Library",
		"downloads": "Downloads", "sources": "Sources and extensions", "backup": "Backup",
		"sync": "Sync", "tracking": "Tracking", tabServer: "Connection and account", "about": "About",
	}
	for id, want := range tabs {
		if got := currentSettingsTab(id).label(m); got != want {
			t.Errorf("settings tab %q = %q, want %q", id, got, want)
		}
	}
}

func TestAboutSettingsRendersEnglishCatalogText(t *testing.T) {
	a := &app{}
	tt := newTester(func() { a.aboutSettings() })
	tt.SetLocale("en")
	for _, text := range []string{"Version 0.1.0", "Check for new version", "Data directory", "Open-source licenses"} {
		if !tt.HasText(text) {
			t.Errorf("English about settings does not contain %q; texts: %q", text, tt.Texts())
		}
	}
}

func TestBackupDraftValidationFollowsLocale(t *testing.T) {
	for _, tc := range []struct{ key, zhErr, enErr string }{
		{"bk-interval", "备份间隔应为 0 或正整数", "Backup interval must be 0 or a positive integer."},
		{"bk-time", "时间格式应为 03:00", "Enter the time in 03:00 format."},
	} {
		t.Run(tc.key, func(t *testing.T) {
			h, s := serverSettingsHarness(t)
			openSettingsTab(h, "backup")
			h.until("automatic backup settings", func() bool { return h.a.settingTexts[tc.key] != nil })
			d := h.a.settingTexts[tc.key]
			act(func() { d.text = "invalid" })()
			h.tt.Frame()
			h.click(zh.SettingsActionSave())
			checkLocaleRoundTrip(h, tc.zhErr, tc.enErr)
			if d.text != "invalid" || h.lastWrite(s) != nil {
				t.Error("Changing UI language should neither discard the draft nor submit invalid settings")
			}
		})
	}
}
