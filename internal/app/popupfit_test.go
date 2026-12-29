package app

import (
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// The smallest window the app allows. See windowMinWidth and windowMinHeight in run.go.
const minFitW, minFitH = 860, 480

// dialogInfo returns the dialog named name and fails unless the whole panel is inside the window.
func dialogInfo(t *testing.T, h *harness, name string) ui.AccessInfo {
	t.Helper()
	d, ok := h.tt.AccessByRole(ui.RoleDialog, name)
	if !ok {
		t.Fatalf("no dialog %q in %q", name, h.tt.Texts())
	}
	if r := d.UnclippedBounds; r.Y < 0 || r.Y+r.H > minFitH+0.5 || r.X < 0 || r.X+r.W > minFitW+0.5 {
		t.Errorf("dialog %q is %+v, outside the %dx%d window", name, r, minFitW, minFitH)
	}
	return d
}

// assertDialogContains fails for anything that shows outside the dialog's panel. Content that is
// scrolled away is clipped by its scroll view and therefore does not show.
func assertDialogContains(t *testing.T, h *harness, name string) {
	t.Helper()
	d := dialogInfo(t, h, name)
	all := h.tt.AccessAll()
	inside := map[uint64]bool{d.ID: true}
	for _, n := range all { // parents precede children
		if !inside[n.ParentID] {
			continue
		}
		inside[n.ID] = true
		if r := n.Bounds; r.H > 0 && (r.Y+r.H > d.UnclippedBounds.Y+d.UnclippedBounds.H+0.5 || r.Y < d.UnclippedBounds.Y-0.5) {
			t.Errorf("%q: %v %q shows at y=%.0f..%.0f outside the panel y=%.0f..%.0f",
				name, n.Role, n.Name, r.Y, r.Y+r.H, d.UnclippedBounds.Y, d.UnclippedBounds.Y+d.UnclippedBounds.H)
		}
	}
}

// assertWholeButton fails unless the button is entirely visible without scrolling.
func assertWholeButton(t *testing.T, h *harness, label string) {
	t.Helper()
	b, ok := h.tt.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatalf("no button %q in %q", label, h.tt.Texts())
	}
	r, full := b.Bounds, b.UnclippedBounds
	if r.H < full.H-0.5 || full.H <= 0 || full.Y < 0 || full.Y+full.H > minFitH+0.5 {
		t.Errorf("button %q shows %+v of %+v", label, r, full)
	}
}

// scrollDialog scrolls the middle of the panel to its end.
func scrollDialog(h *harness, name string) {
	d, ok := h.tt.AccessByRole(ui.RoleDialog, name)
	if !ok {
		return
	}
	r := d.UnclippedBounds
	h.tt.Scroll(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, 0, 5000)
	h.tt.Advance(time.Second)
}

func TestRestoreSheetFitsTheSmallestWindow(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	openSettingsTab(h, "backup")
	h.until("backup settings", func() bool { return h.tt.HasText(zh.SettingsBackupInterval()) })
	var missing []backend.MissingBackupSource
	for i := range 40 {
		missing = append(missing, backend.MissingBackupSource{ID: strconv.Itoa(i), Name: "虚构图源 " + strconv.Itoa(i)})
	}
	h.tt.Resize(minFitW, minFitH)
	b := h.a.backupView
	act(func() {
		b.validated, b.sheet = accountsBackup{accounts: []int{0, 7}, missing: missing}, true
	})()
	h.until("restore dialog", func() bool { return h.tt.HasText(zh.SettingsRestoreStart()) })
	h.tt.Advance(time.Second)
	name := zh.SettingsRestoreSheetTitle()
	assertDialogContains(t, h, name)
	assertWholeButton(t, h, zh.SettingsRestoreStart())
	assertWholeButton(t, h, zh.CommonCancel())
	scrollDialog(h, name)
	// The last option is reachable by scrolling, and the actions stay put.
	if r, ok := h.tt.Find(zh.SettingsRestorePersonalSettings()); !ok || r.H <= 0 {
		t.Errorf("the last restore option cannot be scrolled into view: %+v %v", r, ok)
	}
	assertDialogContains(t, h, name)
	assertWholeButton(t, h, zh.SettingsRestoreStart())
}

func TestMigrationPreviewFitsTheSmallestWindow(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	target := apitest.FakeManga(4)
	target.Source, target.Category = 3, 2
	h.fake.SetManga(4, target)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") && h.a.mangaByID(1) != nil })
	h.fake.SetDownloaded(1001, true)
	act(func() { h.a.openMigrationTo(h.a.mangaByID(1), h.a.mangaRef(4, "虚构作品 4", "")) })()
	h.until("preview", func() bool { return h.tt.HasText(zh.MigrationUiOriginal()) })
	h.tt.Resize(minFitW, minFitH)
	h.tt.Advance(time.Second)
	name := zh.MigrationUiTitle()
	assertDialogContains(t, h, name)
	assertWholeButton(t, h, zh.MigrationUiStart())
	assertWholeButton(t, h, zh.CommonCancel())
	scrollDialog(h, name)
	assertDialogContains(t, h, name)
	assertWholeButton(t, h, zh.MigrationUiStart())
}

func TestDetailChartSheetsFitTheSmallestWindow(t *testing.T) {
	h, d, now := detailInfoFitHarness(t)
	seedHundredChapterTimeline(h.a, d, now)
	seedReadPaceForDetail(h.a, d.m.id)
	bumpEpoch()
	h.tt.Resize(minFitW, minFitH)
	for _, sheet := range []struct {
		open *bool
		name string
	}{
		{&d.catchUpSheet, zh.DetailCatchUpTitle()},
		{&d.timelineSheet, zh.DetailTimelineLabel()},
	} {
		act(func() { d.openInfoSheet(sheet.open) })()
		h.tt.Advance(2 * time.Second)
		assertDialogContains(t, h, sheet.name)
		scrollDialog(h, sheet.name)
		assertDialogContains(t, h, sheet.name)
		act(func() { *sheet.open = false })()
		h.tt.Advance(2 * time.Second)
	}
}

func TestSourcePreferencesReachTheLastSettingInTheSmallestWindow(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	var prefs []map[string]any
	for i := range 14 {
		prefs = append(prefs, map[string]any{"__typename": "SwitchPreference", "key": "k" + strconv.Itoa(i),
			"title": "虚构选项 " + strconv.Itoa(i+1), "summary": "用于检查长列表的说明文字", "visible": true, "enabled": true, "switchDefault": true})
	}
	h.fake.SetSourcePreferences("1", prefs)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.tt.Resize(minFitW, minFitH)
	act(func() { h.a.openSourcePreferences("1"); h.a.prefsOpen = true })()
	h.until("settings panel", func() bool { return h.tt.HasText("虚构选项 1") })
	h.tt.Advance(time.Second)
	d, ok := h.tt.AccessByRole(ui.RoleDialog, "")
	if !ok {
		t.Fatal("no source settings dialog")
	}
	dialogInfo(t, h, d.Name)
	scrollDialog(h, d.Name)
	if r, ok := h.tt.Find("虚构选项 14"); !ok || r.H <= 0 || r.Y+r.H > minFitH {
		t.Errorf("the last source setting cannot be scrolled into view: %+v %v", r, ok)
	}
}

func TestLicensesFitTheSmallestWindow(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	h.tt.Resize(minFitW, minFitH)
	act(func() { h.a.licensesOpen = true })()
	openSettingsTab(h, "about")
	h.until("licenses", func() bool { _, ok := h.tt.AccessByRole(ui.RoleDialog, zh.SettingsAboutLicensesTitle()); return ok })
	h.tt.Advance(time.Second)
	assertDialogContains(t, h, zh.SettingsAboutLicensesTitle())
}

// A sync result must show as soon as it arrives, not below the editor's fold.
func TestTrackSyncResultStaysVisible(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 12
	tracker := fakeTracker(1)
	tracker.Scores = []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}
	tracker.Statuses = []apitest.TrackStatus{{Name: "在读", Value: 1}, {Name: "读完", Value: 2}, {Name: "搁置", Value: 3}, {Name: "弃坑", Value: 4}, {Name: "想读", Value: 5}}
	h.fake.SetTrackers([]apitest.Tracker{tracker})
	record := fakeTrack(11, 1, 1)
	h.fake.SetTracks([]apitest.Track{record})
	h.tt.Resize(1100, 720)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("tracking", func() bool {
		return h.a.detail != nil && !h.a.detail.loading && h.a.mangaTracking(1).loaded && len(h.a.mangaTracking(1).records) == 1
	})
	act(func() { h.a.openTrackSheet(trackSheetEdit, 1, 1, 11) })()
	h.until("editor", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	mt := h.a.mangaTracking(1)
	for _, size := range [][2]float32{{1100, 720}, {minFitW, minFitH}} {
		h.tt.Resize(size[0], size[1])
		act(func() {
			mt.result.message = func(m locales.Messages) string { return m.TrackingErrorConflict() }
		})()
		h.tt.Advance(time.Second)
		r, ok := h.tt.Find(zh.TrackingErrorConflict())
		if !ok || r.H <= 0 || r.Y+r.H > size[1] {
			t.Errorf("at %vx%v the sync result is out of view: %+v %v", size[0], size[1], r, ok)
		}
		act(func() { mt.result.message = nil })()
		h.tt.Advance(time.Second)
	}
}

func detailInfoFitHarness(t *testing.T) (*harness, *detail, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.Local)
	h := newHarnessAt(t, "NONE", nil, "", nil, now)
	h.fake.Chapters = 12
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	return h, h.a.detail, now
}
