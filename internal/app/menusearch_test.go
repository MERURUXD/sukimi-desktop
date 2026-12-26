package app

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func TestMenuMatchesWordStartsFirst(t *testing.T) {
	labels := []string{"18 分", "8 分", "80 分", "Score: 85", "不评分", "第12话"}
	got := menuMatches(len(labels), func(i int) string { return labels[i] }, " 8")
	want := []int{1, 2, 3, 0}
	if !slices.Equal(got, want) {
		t.Errorf("Searching for 8 gave %v, want word-start matches first and original order within each rank: %v", got, want)
	}
	if got := menuMatches(len(labels), func(i int) string { return labels[i] }, "12"); !slices.Equal(got, []int{5}) {
		t.Errorf("A number after Han characters also counts as a word start: got %v", got)
	}
	if got := menuMatches(3, func(i int) string { return labels[i] }, ""); !slices.Equal(got, []int{0, 1, 2}) {
		t.Errorf("An empty search should list all items, got %v", got)
	}
}

// The 101-entry percentage menu has search at the top. Typing filters, Enter selects the first result, and Escape clears search before closing. Reopening starts clear.
func TestTrackScoreMenuSearch(t *testing.T) {
	heavyTest(t)
	scores := make([]string, 101)
	for i := range scores {
		scores[i] = strconv.Itoa(i)
	}
	h := trackPanelHarness(t, []apitest.Tracker{{ID: 2, Name: "AniList", IsLoggedIn: true, Scores: scores,
		Statuses: []apitest.TrackStatus{{Name: "Reading", Value: 1}}}})
	h.fake.SetTracks([]apitest.Track{{ID: 6, TrackerID: 2, MangaID: 1, RemoteID: "21", Title: "Kakuu Sakuhin", Status: 1, TotalChapters: 3}})
	act(func() { h.a.reloadMangaTracks(1) })()
	// The sheet closes itself when its tracker is unknown, so wait for the tracker list as well as the record.
	h.until("linked status", func() bool { return h.a.trackingData().loaded && len(h.a.mangaTracking(1).records) == 1 })
	act(func() { h.a.openTrackSheet(trackSheetEdit, 1, 2, 6) })()
	h.until("edit mode", func() bool { return h.tt.HasText(zh.TrackingPush()) })
	picker := zh.SettingsPickerAria(zh.TrackingRating(), zh.TrackingUnrated())

	h.click(picker)
	h.tt.Advance(time.Second)
	if !h.tt.Focused(zh.CommonSearch()) {
		t.Fatal("Search field did not gain focus when the score menu opened")
	}
	typeKeys(h.tt, "8")
	h.tt.Advance(100 * time.Millisecond)
	if !h.tt.HasText(zh.TrackingScore("85")) || h.tt.HasText(zh.TrackingScore("70")) {
		t.Fatalf("Searching for 8 did not find 85 or left 70 visible; UI: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(100 * time.Millisecond)
	if m := h.a.menus["score"]; m == nil || !m.open || m.query != "" {
		t.Fatal("When the search field is nonempty, Esc should clear it without closing the menu")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if m := h.a.menus["score"]; m != nil && m.open {
		t.Fatal("When the search field is empty, Esc should close the menu")
	}

	h.click(picker)
	h.tt.Advance(time.Second)
	typeKeys(h.tt, "85")
	h.tt.Advance(100 * time.Millisecond)
	h.tt.Key(0, ui.KeyEnter)
	h.until("score set to 85", func() bool {
		r := h.a.mangaTracking(1).records
		return len(r) == 1 && r[0].DisplayScore == "85"
	})

	h.click(zh.SettingsPickerAria(zh.TrackingRating(), zh.TrackingScore("85")))
	h.tt.Advance(time.Second)
	if m := h.a.menus["score"]; m == nil || m.query != "" || !h.tt.HasText(zh.TrackingClearRating()) {
		t.Fatal("Reopening the score menu retained the previous search")
	}
}

// The chapter-switcher gets search when it needs scrolling. A result opens its original chapter, and Enter chooses the first result.
func TestChapterMenuSearch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 30, 2
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowUnread("第 30 话"))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.tt.Advance(time.Second)
	h.click(zh.ReaderChapters())
	h.tt.Advance(time.Second)
	if !h.tt.Focused(zh.CommonSearch()) {
		t.Fatal("Search field did not gain focus when the chapter menu opened")
	}
	typeKeys(h.tt, "12")
	h.tt.Advance(100 * time.Millisecond)
	if _, ok := h.tt.Find("第 12 话 · " + zh.ReaderStatusUnread()); !ok || h.tt.HasText("第 3 话") {
		t.Fatalf("Searching for 12 did not find Chapter 12; UI: %q", h.tt.Texts())
	}
	typeKeys(h.tt, "x")
	h.tt.Advance(100 * time.Millisecond)
	if !h.tt.HasText(zh.CommonNoMatch("12x")) {
		t.Fatalf("No matches should be indicated; UI: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyBackspace)
	h.tt.Advance(100 * time.Millisecond)
	h.tt.Key(0, ui.KeyEnter)
	h.until("Chapter 12 opens", func() bool { return h.at("第 12 话", "1 / 2") })

	h.tt.Advance(time.Second)
	h.click(zh.ReaderChapters())
	h.tt.Advance(time.Second)
	if h.a.reader.chQuery != "" || h.a.reader.chShown != nil {
		t.Fatal("Reopening the chapter menu retained the previous search")
	}
}
