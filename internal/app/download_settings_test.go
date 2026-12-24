package app

import (
	"bytes"
	"context"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
)

func downloadSettingsHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	return h
}

func loadTestDownloadSettings(h *harness) *downloadSettingsState {
	h.t.Helper()
	s := h.a.loadDownloadSettings()
	h.until("download settings loaded", func() bool { return s != nil && !s.loading })
	return s
}

func finishTestDownloadSettingsSave(h *harness, s *downloadSettingsState, err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
	h.until("download settings save completed", func() bool { return !s.saving })
}

func TestDownloadSettingsSaveEachScopeAndKeepExplicitZeroValues(t *testing.T) {
	h := downloadSettingsHarness(t)
	s := loadTestDownloadSettings(h)
	if s.global == nil || s.personal == nil {
		t.Fatal("The administrator did not load both global and personal download settings", s.accountErr, s.globalErr, s.personalErr)
	}
	path, enabled, limit := " /fiction/downloads ", true, 3
	finishTestDownloadSettingsSave(h, s, h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{Path: &path, CBZ: &enabled}))
	if s.saveErr != nil || s.global.Path != "/fiction/downloads" || !s.global.CBZ {
		t.Fatal("Download directory or CBZ save was not confirmed", s.saveErr)
	}
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{
		Auto: &enabled, SkipUnread: &enabled, IgnoreReuploads: &enabled, Limit: &limit,
	}))
	if s.saveErr != nil || !s.personal.Auto || !s.personal.SkipUnread || !s.personal.IgnoreReuploads || s.personal.Limit != 3 {
		t.Fatal("Automatic download settings were not confirmed", s.saveErr)
	}
	path, enabled, limit = "", false, 0
	finishTestDownloadSettingsSave(h, s, h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{Path: &path, CBZ: &enabled}))
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Auto: &enabled, Limit: &limit}))
	s = loadTestDownloadSettings(h)
	if s.global == nil || s.global.Path != "" || s.global.CBZ || s.personal == nil || s.personal.Auto || s.personal.Limit != 0 ||
		!s.personal.SkipUnread || !s.personal.IgnoreReuploads {
		t.Fatal("The empty directory, disabled option, or unlimited value was not saved, or the save overwrote untouched fields")
	}
	if h.fake.Requests("GlobalDownloadSettingsWrite") != 2 || h.fake.Requests("PersonalDownloadSettingsWrite") != 2 ||
		h.fake.Requests("LegacyDownloadSettingsWrite") != 0 {
		t.Fatal("Global and personal settings were not written separately")
	}
}

func TestDownloadSettingsUsePersonalScopeAndLegacyFallback(t *testing.T) {
	for _, tc := range []struct {
		name           string
		legacy, manage bool
		write          string
	}{
		{"普通账号", false, false, "PersonalDownloadSettingsWrite"},
		{"有管理权限的账号", false, true, "PersonalDownloadSettingsWrite"},
		{"旧服务端", true, false, "LegacyDownloadSettingsWrite"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := downloadSettingsHarness(t)
			h.fake.SetDownloadSettingsAccount(tc.legacy, false, tc.manage)
			s := loadTestDownloadSettings(h)
			if s.personal == nil || (s.global != nil) != (tc.manage || tc.legacy) {
				t.Fatal("The available settings do not match the current permissions", s.accountErr, s.globalErr, s.personalErr)
			}
			on := true
			if !tc.manage && !tc.legacy {
				if err := h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{CBZ: &on}); err == nil {
					t.Fatal("A regular account attempted to save global settings")
				}
				if h.fake.Requests("GlobalDownloadSettingsRead") != 0 || h.fake.Requests("GlobalDownloadSettingsWrite") != 0 {
					t.Fatal("A regular account accessed global settings")
				}
			}
			finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Auto: &on}))
			if s.saveErr != nil || !s.personal.Auto || h.fake.Requests(tc.write) != 1 || h.fake.Requests("GlobalDownloadSettingsWrite") != 0 {
				t.Fatal("Personal settings were written to the wrong scope", s.saveErr)
			}
		})
	}
}

func TestDownloadSettingsAccountErrorDoesNotFallback(t *testing.T) {
	for _, tc := range []struct{ name, response string }{
		{"权限拒绝", `{"data":null,"errors":[{"message":"Forbidden"}]}`},
		{"账号编号字段缺失", `{"data":null,"errors":[{"message":"Cannot query field 'id' on type 'User'"}]}`},
		{"账号响应不完整", `{"data":{"user":{"id":1}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := downloadSettingsHarness(t)
			trackingResponses(t, h, func(op string, body []byte) []byte {
				if op == "DownloadSettingsAccount" {
					return []byte(tc.response)
				}
				return body
			})
			s := loadTestDownloadSettings(h)
			if s.accountErr == nil || s.global != nil || s.personal != nil || h.fake.Requests("LegacyDownloadSettingsRead") != 0 ||
				h.fake.Requests("GlobalDownloadSettingsRead") != 0 {
				t.Fatal("A permission lookup failure incorrectly fell back to global scope")
			}
		})
	}
}

func TestDownloadSettingsFailedSaveReloadsAndRequiresExplicitResave(t *testing.T) {
	h := downloadSettingsHarness(t)
	s := loadTestDownloadSettings(h)
	if s.personal == nil {
		t.Fatal("Personal settings were not loaded")
	}
	before := s.personal.Limit
	limit := before + 5
	want := limit
	readsBefore := h.fake.Requests("PersonalDownloadSettingsRead")
	h.fake.SetFailWrites(true)
	err := h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Limit: &limit})
	limit = 99
	finishTestDownloadSettingsSave(h, s, err)
	h.until("download settings reread after failed save", func() bool {
		return !s.loading && h.fake.Requests("PersonalDownloadSettingsRead") > readsBefore
	})
	if s.saveErr == nil || s.personal.Limit != before {
		t.Fatal("The failed write overwrote confirmed settings or lost saveErr after reread", s.saveErr)
	}
	h.fake.SetFailWrites(false)
	resave := want
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Limit: &resave}))
	if s.saveErr != nil || s.personal.Limit != want {
		t.Fatal("Explicit re-save did not save the intended value", s.saveErr)
	}
}

func TestDownloadConversionValidationAndClear(t *testing.T) {
	h := downloadSettingsHarness(t)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "PersonalDownloadSettingsWrite" {
			return bytes.ReplaceAll(body, []byte(`"headers":[]`), []byte(`"headers":null`))
		}
		return body
	})
	s := loadTestDownloadSettings(h)
	if s.personal == nil {
		t.Fatal("Personal settings were not loaded")
	}
	nan := math.NaN()
	invalid := [][]backend.DownloadConversion{
		{{MIMEType: "image/webp", Target: "image/jpeg", Quality: &nan}},
		{{MIMEType: "image/webp", Target: "image/gif"}},
		{{MIMEType: "default", Target: "image/jpeg"}, {MIMEType: "default", Target: "image/png"}},
	}
	for _, rules := range invalid {
		if err := h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Conversions: &rules}); err == nil {
			t.Fatal("An invalid conversion rule was accepted")
		}
	}
	negative := -1
	if err := h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Limit: &negative}); err == nil {
		t.Fatal("A negative automatic download chapter count was accepted")
	}
	if h.fake.Requests("PersonalDownloadSettingsWrite") != 0 {
		t.Fatal("Invalid input triggered a write request")
	}
	rules := []backend.DownloadConversion{{MIMEType: "image/webp", Target: "image/jpeg"}}
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Conversions: &rules}))
	if s.saveErr != nil || len(s.personal.Conversions.Rules) != 1 || s.personal.Conversions.Rules[0].Quality != nil {
		t.Fatal("Conversion rules or default quality were not saved", s.saveErr)
	}
	rules = nil
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Conversions: &rules}))
	if s.saveErr != nil || len(s.personal.Conversions.Rules) != 0 {
		t.Fatal("Explicitly clearing conversion rules did not take effect", s.saveErr)
	}
}

func TestDownloadConversionDoesNotOverwriteAdvancedOrChangedRules(t *testing.T) {
	h := downloadSettingsHarness(t)
	h.fake.SetDownloadSettingsAdvanced(true)
	s := loadTestDownloadSettings(h)
	if s.global == nil || s.personal == nil || !s.personal.Conversions.HasAdvancedOptions {
		t.Fatal("Advanced rules on the server were not marked as protected")
	}
	empty := []backend.DownloadConversion{}
	if err := h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Conversions: &empty}); err == nil {
		t.Fatal("A rule with advanced options could be overwritten")
	}
	on := true
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Auto: &on}))
	if s.saveErr != nil || !s.personal.Auto || !s.personal.Conversions.HasAdvancedOptions || h.fake.Requests("PersonalDownloadSettingsWrite") != 1 {
		t.Fatal("Saving other fields did not preserve the advanced rules", s.saveErr)
	}
	external := []backend.DownloadConversion{{MIMEType: "image/png", Target: "image/webp"}}
	if _, err := suwayomi.SaveGlobalDownloadSettings(context.Background(), h.a.gql(), backend.GlobalDownloadSettingsPatch{Conversions: &external}); err != nil {
		t.Fatal(err)
	}
	stale := []backend.DownloadConversion{{MIMEType: "image/jpeg", Target: "image/png"}}
	finishTestDownloadSettingsSave(h, s, h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{Conversions: &stale}))
	if s.saveErr == nil || !strings.Contains(settingsErrorMessage(zh, s.saveErr), zh.SettingsErrorDownloadRulesChanged()) || h.fake.Requests("GlobalDownloadSettingsWrite") != 1 {
		t.Fatal("A stale list overwrote rules written by another client", s.saveErr)
	}
}

func TestDownloadSettingsRechecksPermissionBeforeWrite(t *testing.T) {
	h := downloadSettingsHarness(t)
	s := loadTestDownloadSettings(h)
	h.fake.SetDownloadSettingsAccount(false, false, false)
	on := true
	finishTestDownloadSettingsSave(h, s, h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{CBZ: &on}))
	if s.saveErr == nil || h.fake.Requests("GlobalDownloadSettingsWrite") != 0 {
		t.Fatal("Global settings were submitted after permission was revoked")
	}
}

func TestDownloadSettingsRejectsDifferentAccountWithSamePermission(t *testing.T) {
	h := downloadSettingsHarness(t)
	var changed atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "DownloadSettingsAccount" && changed.Load() {
			return []byte(`{"data":{"user":{"id":987,"roles":["ADMIN"],"permissions":[]}}}`)
		}
		return body
	})
	s := loadTestDownloadSettings(h)
	changed.Store(true)
	on := true
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Auto: &on}))
	if s.saveErr == nil || h.fake.Requests("PersonalDownloadSettingsWrite") != 0 {
		t.Fatal("A different account with the same permissions received the previous account's settings")
	}
}

func TestDownloadSettingsIncompleteWriteReplyDoesNotConfirmZero(t *testing.T) {
	h := downloadSettingsHarness(t)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "PersonalDownloadSettingsWrite" {
			return []byte(`{"data":{"setUserSettings":{"userSettings":{}}}}`)
		}
		return body
	})
	s := loadTestDownloadSettings(h)
	limit := 0
	before := s.personal
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Limit: &limit}))
	if s.saveErr == nil || s.personal != before {
		t.Fatal("A save response with missing fields was treated as confirmation of zero values")
	}
}

func TestDownloadSettingsDiscardsReplyFromEndedSession(t *testing.T) {
	h := downloadSettingsHarness(t)
	callbacks := 0
	h.a.post = func(fn func()) {
		h.post(func() {
			fn()
			callbacks++
		})
	}
	old := loadTestDownloadSettings(h)
	ready, release := gateDownloadResponse(t, h, "GlobalDownloadSettingsWrite")
	path := "/fiction/old-session"
	if err := h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{Path: &path}); err != nil {
		t.Fatal(err)
	}
	waitGatedResponse(t, ready)
	h.a.resetSession()
	h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	h.fake.SetDownloadSettingsAccount(false, false, false)
	close(release)
	current := loadTestDownloadSettings(h)
	h.until("save callback from the previous session received", func() bool { return callbacks == 3 })
	if current == old || h.a.downloadSettings != current || current.global != nil || !old.saving {
		t.Fatal("A save response from the previous session was applied")
	}
}

// Retry replaces the failed load state. Settings must follow it and show the fetched values instead of the error without reopening the page.
func TestDownloadSettingsRetryAfterLoadFailureShowsResult(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	var failing atomic.Bool
	failing.Store(true)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "DownloadSettingsAccount" && failing.Load() {
			return []byte(`{"data":null,"errors":[{"message":"Forbidden"}]}`)
		}
		return body
	})
	h.openSettings(zh.SettingsTabDownloads())
	h.until("read failure", func() bool {
		s := h.a.downloadSettings
		return s != nil && !s.loading && s.accountErr != nil && h.tt.HasText(zh.CommonRetry())
	})
	failed := h.a.downloadSettings
	failing.Store(false)
	h.click(zh.CommonRetry())
	group := settingsGroupTitle(zh, settingsGroupAutoDownload)
	h.until("settings visible after retry", func() bool {
		s := h.a.downloadSettings
		return s != failed && !s.loading && s.accountErr == nil && !h.tt.HasText(zh.CommonRetry()) && h.tt.HasText(group)
	})
}

func TestDownloadSettingsRefreshKeepsContentDraftAndSessionIsolation(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })

	var failAccess, failGlobal, failSave, gateAccess atomic.Bool
	ready := make(chan struct{}, 2)
	release := make(chan struct{}, 2)
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "DownloadSettingsAccount" {
			if gateAccess.CompareAndSwap(true, false) {
				select {
				case ready <- struct{}{}:
				case <-done:
					return body
				}
				select {
				case <-release:
				case <-done:
					return body
				}
			}
			if failAccess.Load() {
				return []byte(`{"data":null,"errors":[{"message":"Forbidden"}]}`)
			}
		}
		if op == "GlobalDownloadSettingsRead" && failGlobal.Load() {
			return []byte(`{"data":null,"errors":[{"message":"Temporary outage"}]}`)
		}
		if op == "GlobalDownloadSettingsWrite" && failSave.Load() {
			return []byte(`{"data":null,"errors":[{"message":"Save failed"}]}`)
		}
		return body
	})

	// Initial load succeeds.
	openSettingsTab(h, "downloads")
	h.until("download settings loaded", func() bool {
		s := h.a.downloadSettings
		return s != nil && !s.loading && s.global != nil && s.personal != nil && h.tt.HasText(zh.SettingsDownloadPath())
	})

	// Edit unsaved draft.
	d := h.a.draftText("dl-path", h.a.downloadSettings.global.Path)
	act(func() { d.text = "/fiction/unsaved-draft" })()
	h.tt.Frame()

	// Refresh in-flight: existing settings and draft must remain visible.
	gateAccess.Store(true)
	failAccess.Store(true)
	openSettingsTab(h, tabGeneral)
	openSettingsTab(h, "downloads")
	waitGatedResponse(t, ready)
	h.tt.Frame()
	if !h.tt.HasText(zh.SettingsDownloadPath()) || h.a.settingTexts["dl-path"].text != "/fiction/unsaved-draft" {
		t.Fatalf("refreshing download settings cleared loaded content or draft; visible: %q", h.tt.Texts())
	}

	// Refresh fails: existing global/personal settings and draft stay visible, with non-destructive retry.
	release <- struct{}{}
	h.until("download refresh failure", func() bool {
		s := h.a.downloadSettings
		return s != nil && !s.loading && s.accountErr != nil
	})
	h.tt.Frame()
	if h.a.downloadSettings.global == nil || h.a.downloadSettings.personal == nil {
		t.Fatal("failed refresh cleared cached global/personal download settings")
	}
	if !h.tt.HasText(zh.SettingsDownloadPath()) || !h.tt.HasText(zh.SettingsAutoDownloadChapters()) || !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("failed refresh did not preserve settings alongside retry; visible: %q", h.tt.Texts())
	}
	if h.a.settingTexts["dl-path"].text != "/fiction/unsaved-draft" {
		t.Fatalf("failed refresh lost unsaved draft: got %q", h.a.settingTexts["dl-path"].text)
	}
	if slices.Contains(h.tt.Texts(), zh.SettingsActionSave()) {
		t.Fatal("download refresh failure should disable editing and hide Save button while snapshot may be stale")
	}
	draftPath := "/fiction/unsaved-draft"
	autoOn := true
	if err := h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{Path: &draftPath}); err == nil {
		t.Fatal("saveGlobalDownloadSettings should be blocked while refresh error is active")
	}
	if err := h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Auto: &autoOn}); err == nil {
		t.Fatal("savePersonalDownloadSettings should be blocked while refresh error is active")
	}
	if h.a.downloadSettings.saving {
		t.Fatal("download settings started saving while refresh error was active")
	}

	// Manual retry recovers and clears the refresh error while keeping the unsaved draft and re-enabling editing.
	failAccess.Store(false)
	h.click(zh.CommonRetry())
	h.until("download retry recovered", func() bool {
		s := h.a.downloadSettings
		return s != nil && !s.loading && s.accountErr == nil && !h.tt.HasText(zh.CommonRetry())
	})
	if h.a.settingTexts["dl-path"].text != "/fiction/unsaved-draft" {
		t.Fatalf("retry overwrote unsaved draft: got %q", h.a.settingTexts["dl-path"].text)
	}
	if !slices.Contains(h.tt.Texts(), zh.SettingsActionSave()) {
		t.Fatal("download retry recovery should re-enable editing and show Save button for unsaved draft")
	}

	// A failed save shows an error banner without blind retry, rereads server state, and keeps saveErr until a new save starts.
	readsBeforeSaveFail := h.fake.Requests("GlobalDownloadSettingsRead")
	failSave.Store(true)
	h.a.dlSaving = string(settingsGroupServerDownloads)
	wantPath := "/fiction/failed-save"
	if err := h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{Path: &wantPath}); err != nil {
		t.Fatalf("saveGlobalDownloadSettings failed to start: %v", err)
	}
	h.until("download save failed and reread finished", func() bool {
		s := h.a.downloadSettings
		return s != nil && !s.saving && !s.loading && s.saveErr != nil && h.fake.Requests("GlobalDownloadSettingsRead") > readsBeforeSaveFail
	})
	h.tt.Frame()
	if h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("failed save should not render blind Retry button; visible: %q", h.tt.Texts())
	}
	failSave.Store(false)
	if err := h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{Path: &wantPath}); err != nil {
		t.Fatalf("explicit re-save failed to start: %v", err)
	}
	h.until("new save cleared saveErr", func() bool {
		s := h.a.downloadSettings
		return s != nil && !s.saving && s.saveErr == nil && s.global.Path == wantPath
	})

	// Late response from a previous session must be discarded by session gen and resetSession must clear drafts.
	prev := h.a.downloadSettings
	gateAccess.Store(true)
	failAccess.Store(true)
	h.a.loadDownloadSettings()
	waitGatedResponse(t, ready)
	h.a.resetSession()
	release <- struct{}{}
	h.settle()
	if h.a.downloadSettings != nil || h.a.settingTexts != nil {
		t.Fatalf("resetSession did not clear download settings state and drafts")
	}
	if prev.accountErr != nil {
		t.Fatalf("stale download settings response from previous session mutated old state: %v", prev.accountErr)
	}
}
