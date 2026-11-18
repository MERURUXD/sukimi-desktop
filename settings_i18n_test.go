package main

import (
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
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
		{"preload plural", m.SettingsPreloadPages(2), "2 pages"},
		{"offline plural", m.SettingsOfflineStored(2, "40 MB"), "2 chapters stored · 40 MB"},
	} {
		if tt.got != tt.want {
			t.Errorf("%s = %q, want %q", tt.name, tt.got, tt.want)
		}
	}

	status := &api.SyncStatus{
		State:     api.SyncStateSuccess,
		StartDate: time.Date(2026, 11, 8, 9, 20, 0, 0, time.Local),
	}
	if got := syncStateText("en", m, status); !strings.HasPrefix(got, "Last sync succeeded") || !strings.Contains(got, "Nov 8") {
		t.Errorf("localized sync status = %q", got)
	}
	tabs := map[string]string{
		tabGeneral: "General", "look": "Appearance", "read": "Reading", "library": "Library",
		"downloads": "Downloads", "sources": "Sources and extensions", "backup": "Backup",
		"sync": "Sync", "tracking": "Tracking", tabServer: "Server", "about": "About",
	}
	for id, want := range tabs {
		if got := currentSettingsTab(id).label(m); got != want {
			t.Errorf("settings tab %q = %q, want %q", id, got, want)
		}
	}
}

func TestAboutSettingsRendersEnglishCatalogText(t *testing.T) {
	a := &app{}
	tt := newTester(func(c *ui.Context) { a.aboutSettings(c) })
	tt.SetLocale("en")
	for _, text := range []string{"Version 0.1.0", "Check for updates", "Data directory", "Open-source licenses"} {
		if !tt.HasText(text) {
			t.Errorf("English about settings does not contain %q; texts: %q", text, tt.Texts())
		}
	}
}
