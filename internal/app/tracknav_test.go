package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// trackNavHarness opens a work whose Bangumi record is linked, with AniList still to link.
func trackNavHarness(t *testing.T) *harness {
	t.Helper()
	h := trackPanelHarness(t, fakeTrackers)
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 1, TotalChapters: 3}})
	h.a.reloadMangaTracks(1)
	h.until("linked status", func() bool { return h.tt.HasText(zh.TrackingDetails()) })
	return h
}

func openAllTrackers(h *harness) {
	h.post(act(func() { h.a.openTrackSheet(trackSheetAll, 1, 0, 0) }))
	h.until("all trackers", func() bool { return h.tt.HasText(zh.TrackingExpired()) || h.tt.HasText(zh.TrackingExpiredInSettings()) })
}

func (h *harness) atTrackPage(kind trackSheetKind) func() bool {
	return func() bool { return h.a.trackSheet != nil && h.a.trackSheet.kind == kind }
}

// A page opened from the list stays in the same window: back and Escape return to the list, and only then does
// Escape close it. The close button leaves from any page.
func TestTrackWindowNavigatesInPlace(t *testing.T) {
	heavyTest(t)
	h := trackNavHarness(t)
	openAllTrackers(h)
	if _, ok := h.tt.Find(zh.WorkBack()); ok {
		t.Fatal("the first page has nowhere to go back to")
	}
	window := h.a.trackSheet.win
	row := func() string {
		r := h.a.mangaTracking(1).records[0]
		return zh.SettingsTrackingStatus("Bangumi", joinNonEmpty(" · ", zh.TrackingStatusReading(), readToText(zh, r), zh.TrackingUnrated()))
	}
	h.click(row())
	h.until("record page", h.atTrackPage(trackSheetEdit))
	h.until("record shown", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	if h.a.trackSheet.win != window {
		t.Fatal("opening a record made a new window")
	}
	h.until("back button focused", func() bool { return h.tt.Focused(zh.WorkBack()) })
	h.click(zh.WorkBack())
	h.until("back to the list", h.atTrackPage(trackSheetAll))
	h.until("the opening row has the focus again", func() bool { return h.tt.Focused(row()) })

	h.click(row())
	h.until("record again", func() bool { return h.a.trackSheet.kind == trackSheetEdit && h.tt.HasText(zh.TrackingPush()) })
	h.tt.Key(0, ui.KeyEscape)
	h.until("Escape goes back", h.atTrackPage(trackSheetAll))
	h.tt.Key(0, ui.KeyEscape)
	h.until("Escape closes the list", func() bool { return h.a.trackSheet == nil })

	openAllTrackers(h)
	h.click(row())
	h.until("record page", func() bool { return h.a.trackSheet.kind == trackSheetEdit && h.tt.HasText(zh.TrackingPush()) })
	h.click(zh.CommonClose())
	h.until("close leaves the whole window", func() bool { return h.a.trackSheet == nil })
}

// A search opened from the list is abandoned with back, which also stops it; opened on its own it keeps Cancel.
func TestTrackSearchPageBackAndCancel(t *testing.T) {
	heavyTest(t)
	h := trackNavHarness(t)
	openAllTrackers(h)
	h.click(zh.SettingsTrackingStatus("AniList", zh.TrackingNotLinked()))
	h.until("search page", func() bool { return h.tt.HasText(zh.TrackingSearchIn("AniList")) })
	if h.tt.HasText(zh.CommonCancel()) {
		t.Fatal("a search with a back button needs no Cancel")
	}
	h.click(zh.WorkBack())
	h.until("back to the list", h.atTrackPage(trackSheetAll))
	if st := h.a.mangaTracking(1).searches[2]; st != nil && st.loading {
		t.Fatal("the search left behind is still loading")
	}
	h.click(zh.CommonClose())
	h.until("closed", func() bool { return h.a.trackSheet == nil })

	h.post(act(func() { h.a.openTrackerSearch(h.a.detail, 2) }))
	h.until("search on its own", func() bool { return h.tt.HasText(zh.CommonCancel()) })
	if _, ok := h.tt.Find(zh.WorkBack()); ok {
		t.Fatal("a search opened on its own has nowhere to go back to")
	}
}

// A sync reports by its own buttons; a later change to the record drops that report.
func TestTrackSyncReportsByItsButtons(t *testing.T) {
	heavyTest(t)
	h := trackNavHarness(t)
	h.click(zh.TrackingBgmEntry())
	h.until("record page", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	mt := h.a.mangaTracking(1)
	h.fake.FailTrack(5, "FetchTrack", 1)
	h.click(zh.TrackingPull())
	h.until("failure told", func() bool {
		return !mt.running && mt.result.message != nil && h.tt.HasText(mt.result.message.text(zh))
	})
	message := mt.result.message.text(zh)
	push, ok := h.tt.Find(zh.TrackingPush())
	if !ok {
		t.Fatal("no sync button")
	}
	status, _ := h.tt.Find(zh.TrackingStatus())
	at, ok := h.tt.Find(message)
	if !ok || at.Y < push.Y || at.Y > status.Y {
		t.Fatalf("the sync failure is not between its buttons and the next field: %+v, buttons %+v, status %+v", at, push, status)
	}
	h.click(zh.TrackingIncrement())
	h.until("change saved", func() bool { return !mt.running && mt.records[0].LastChapterRead == 2 })
	if h.a.trackSheet.synced != 0 || h.tt.HasText(message) {
		t.Fatal("the sync report outlived the change after it")
	}
}

// Unlinking asks first with Cancel focused, so Enter backs out.
func TestTrackUnbindConfirmationDefaultsToCancel(t *testing.T) {
	heavyTest(t)
	h := trackNavHarness(t)
	h.click(zh.TrackingBgmEntry())
	h.until("record page", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	h.click(zh.TrackingUnbind())
	h.until("confirmation", func() bool { return h.tt.HasText(zh.TrackingConfirmUnbind("Bangumi")) })
	// The window's own close button is at the top right; the dialog must add none of its own.
	panel, _ := h.tt.Find(zh.TrackingUnbindService("Bangumi"))
	if r, ok := h.tt.Find(zh.CommonClose()); ok && r.Y > panel.Y {
		t.Fatalf("the confirmation already has Cancel: close %+v in %+v", r, panel)
	}
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEnter)
	h.until("cancelled", func() bool { return h.a.mangaTracking(1).confirmation == nil })
	if len(h.a.mangaTracking(1).records) != 1 {
		t.Fatal("Enter on the confirmation unlinked the record")
	}
}
