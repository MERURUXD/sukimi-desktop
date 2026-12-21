package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func nsfwHarness(t *testing.T, metas map[string]string) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	for k, v := range metas {
		h.fake.SetGlobalMeta(k, v)
	}
	h.connect()
	h.until("library and marks", func() bool { return len(h.a.mangas) == 3 && h.a.marksReady(marks.NSFW) })
	return h
}

// Fake work 1 is in category 1 and source 2; work 2 is in category 2 and source 3; work 3 is in the default category and source 1.
func TestNSFWMarksFromWebDecideBlur(t *testing.T) {
	heavyTest(t)
	u := apitest.UserID
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(u, marks.NSFWCategoryKey(1)): "1", apitest. // Work 1 is marked by category.
														AccountKey(u, marks.NSFWMangaKey(1)): "0", apitest.    // Override the category mark for this work.
														AccountKey(u, marks.NSFWSourceKey("3")): "1", apitest. // Work 2 is marked by source.
														AccountKey(u, marks.NSFWMangaKey(3)): "1",             // Work 3 is marked manually.
		"sukimi.nsfw.99.m.1": "1", // A different account.
	})
	m1, m2, m3 := h.a.mangaByID(1), h.a.mangaByID(2), h.a.mangaByID(3)
	if h.a.isNSFW(m1) || h.a.nsfwReason(m2) != marks.NSFWSource || h.a.nsfwReason(m3) != marks.NSFWManual {
		t.Fatalf("Unexpected NSFW classifications: %v %v %v", h.a.nsfwReason(m1), h.a.nsfwReason(m2), h.a.nsfwReason(m3))
	}
	if !h.a.nsfwBlurred(m2) || h.a.nsfwBlurred(m1) {
		t.Fatal("Wrong covers were blurred")
	}
	h.tt.Key(ui.Shift, ui.KeyH)
	h.tt.Frame()
	if !h.a.nsfwRevealed || h.a.nsfwBlurred(m2) {
		t.Fatal("Shift + H did not temporarily reveal covers")
	}
	h.tt.Key(ui.Shift, ui.KeyH)
	h.tt.Frame()
	if h.a.nsfwRevealed {
		t.Fatal("Pressing Shift + H again did not restore blur")
	}
	h.a.cfg.setNSFWBlur(false)
	if h.a.nsfwBlurred(m2) {
		t.Fatal("Covers stayed blurred after turning blur off")
	}
}

func TestNSFWSetMangaWritesOnlyWhatDiffers(t *testing.T) {
	u := apitest.UserID
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(u, marks.NSFWSourceKey("3")): "1", apitest.AccountKey(u, marks.NSFWMangaKey(3)): "1"})
	m1, m2, m3 := h.a.mangaByID(1), h.a.mangaByID(2), h.a.mangaByID(3)
	h.a.setNSFW([]*manga{m1, m2}, true)
	h.until("marked", func() bool { return h.a.isNSFW(m1) })
	if v, _ := h.fake.GlobalMeta(apitest.AccountKey(u, marks.NSFWMangaKey(1))); v != "1" {
		t.Fatalf("Saved value for work 1 = %q", v)
	}
	if _, ok := h.fake.GlobalMeta(apitest.AccountKey(u, marks.NSFWMangaKey(2))); ok {
		t.Fatal("Manual key was written even though the source already marked the work")
	}
	h.a.setNSFW([]*manga{m2, m3}, false)
	h.until("cancellation", func() bool { return !h.a.isNSFW(m2) && !h.a.isNSFW(m3) })
	if v, _ := h.fake.GlobalMeta(apitest.AccountKey(u, marks.NSFWMangaKey(2))); v != "0" {
		t.Fatalf("Allow override for work 2 was saved as %q", v)
	}
	if _, ok := h.fake.GlobalMeta(apitest.AccountKey(u, marks.NSFWMangaKey(3))); ok {
		t.Fatal("Manual key for work 3 was not removed")
	}
}

func TestNSFWFromDetailMoreMenuShowsReason(t *testing.T) {
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(apitest.UserID, marks.NSFWCategoryKey(1)): "1"})
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	h.click(zh.LibraryMarkNSFW())
	h.until("individual item allowed", func() bool {
		v, _ := h.fake.GlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)))
		return v == "0" && !h.a.isNSFW(h.a.mangaByID(1))
	})
	h.click(zh.DetailMoreActions())
	if !h.tt.HasText(zh.LibraryMarkNSFW()) {
		t.Fatalf("Unexpected menu after allowing the work: %q", h.tt.Texts())
	}
}

func TestNSFWSettingsToggleCategoryAndSource(t *testing.T) {
	h := nsfwHarness(t, nil)
	h.openSettings(zh.SettingsTabLook())
	h.until("marking entry point", func() bool { return h.tt.HasText(zh.SettingsNSFWMarks()) })
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 300, false, 0)
	h.tt.Frame()
	h.clickSettingControl(zh.LibraryBlurNSFWCovers())
	if h.a.cfg.nsfwBlur() {
		t.Fatal("Blur toggle did not turn off")
	}
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 2000, false, 0)
	h.tt.Frame()
	h.click(zh.SettingsNSFWMarks())
	h.until("source list", func() bool { return h.tt.HasText(zh.LibraryAllSourceNSFW()) })
	h.clickSettingControl("在追")
	h.until("category marked", func() bool {
		v, _ := h.fake.GlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWCategoryKey(1)))
		return v == "1" && h.a.isNSFW(h.a.mangaByID(1))
	})
	pickMenu(h, zh.SettingsPickerAria("MangaHarbor", zh.SettingsSourceFollowDefault()), zh.SettingsSourceMark())
	h.until("source marked", func() bool {
		v, _ := h.fake.GlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWSourceKey("3")))
		return v == "1" && h.a.isNSFW(h.a.mangaByID(2))
	})
	h.clickSettingControl("在追")
	h.until("category mark removed", func() bool {
		_, ok := h.fake.GlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWCategoryKey(1)))
		return !ok
	})
}

func TestNSFWSourceOverrideAndReset(t *testing.T) {
	h := nsfwHarness(t, nil)
	h.openSettings(zh.SettingsTabLook())
	h.until("marking entry point", func() bool { return h.tt.HasText(zh.SettingsNSFWMarks()) && h.a.nsfwMarks().SourceMarked("4") })
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 2000, false, 0)
	h.tt.Frame()
	h.click(zh.SettingsNSFWMarks())
	hint := joinDot(zh.BrowseLanguageEnglish(), zh.BrowseRatingAdult(), zh.SettingsSourceDefaultOn())
	h.until("default source policy", func() bool { return h.tt.HasText(hint) })
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 2000, false, 0)
	h.tt.Frame()
	key := marks.NSFWSourceKey("4")
	pick := func(from, to, want string, marked bool) {
		t.Helper()
		pickMenu(h, zh.SettingsPickerAria("Comic Atlas", from), to)
		h.until(to, func() bool {
			v, ok := h.fake.GlobalMeta(apitest.AccountKey(apitest.UserID, key))
			return !h.a.nsfwKeyPending(key) && ok == (want != "") && v == want && h.a.nsfwMarks().SourceMarked("4") == marked && h.tt.HasText(hint)
		})
	}
	pick(zh.SettingsSourceFollowDefault(), zh.SettingsSourceUnmark(), "0", false)
	pick(zh.SettingsSourceUnmark(), zh.SettingsSourceFollowDefault(), "", true)
}

func TestNSFWWholeSourceCoversStrays(t *testing.T) {
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(apitest.UserID, marks.NSFWSourceKey("5")): "1"})
	m := h.a.strayFrom(h.a.mangaRef(777, "图源里的作品", ""), "5")
	if !h.a.nsfwBlurred(m) {
		t.Fatal("Works from a source marked entirely NSFW were not blurred")
	}
}

func TestNSFWHistoryStrayFollowsSource(t *testing.T) {
	h := historyHarness(t, func(f *apitest.Server) {
		f.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWSourceKey("3")), "1")
	})
	h.until("mark", func() bool { return h.a.marksReady(marks.NSFW) })
	// Fake work 2 belongs to source 3.
	h.a.mangas = slices.DeleteFunc(h.a.mangas, func(m *manga) bool { return m.id == 2 })
	for _, r := range h.a.history.rows {
		if r.manga != 2 {
			continue
		}
		if r.source != "3" {
			t.Fatalf("History did not carry the source: %q", r.source)
		}
		if !h.a.nsfwBlurred(h.a.strayFrom(h.a.mangaRef(r.manga, r.title, r.cover), r.source)) {
			t.Fatal("History cover was not blurred for a work from a source marked entirely NSFW")
		}
		return
	}
	t.Fatal("Work 2 is missing from History")
}

func TestNSFWBlursEverythingUntilMarksLoad(t *testing.T) {
	h := nsfwHarness(t, nil)
	m1 := h.a.mangaByID(1)
	if h.a.nsfwBlurred(m1) {
		t.Fatal("Unmarked works were blurred after marks finished loading")
	}
	h.a.marks.loads[marks.NSFW].ok = false
	if !h.a.nsfwBlurred(m1) {
		t.Fatal("Cover was revealed before marks were loaded")
	}
	h.a.nsfwRevealed = true
	if h.a.nsfwBlurred(m1) {
		t.Fatal("Covers remained blurred while temporary reveal was active")
	}
	h.a.nsfwRevealed, h.a.marks.noUser = false, true
	adult := &manga{id: 4444, source: "4"}
	if !h.a.homeHidden(adult) || !h.a.nsfwBlurred(adult) {
		t.Fatal("Known adult sources should still be blurred when the account cannot be fetched")
	}
	if h.a.nsfwBlurred(m1) {
		t.Fatal("Not all covers should be blurred if the account cannot be fetched and marks are unavailable")
	}
}

func TestNSFWLibraryFilter(t *testing.T) {
	u := apitest.UserID
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(u, marks.NSFWSourceKey("3")): "1", apitest.AccountKey(u, marks.NSFWMangaKey(3)): "1"})
	ids := func(nsfw tri) []int {
		h.a.shelf.filter.nsfw = nsfw
		h.a.refreshShelf()
		var out []int
		for _, m := range h.a.visible {
			out = append(out, m.id)
		}
		slices.Sort(out)
		return out
	}
	if got := ids(1); !slices.Equal(got, []int{2, 3}) {
		t.Errorf("NSFW only: %v", got)
	}
	if got := ids(2); !slices.Equal(got, []int{1}) {
		t.Errorf("Exclude NSFW: %v", got)
	}
	if got := ids(0); len(got) != 3 {
		t.Errorf("All: %v", got)
	}
}

// If NSFW marks fail to load, Settings reports the failure and offers Retry rather than hiding the category and source toggles.
func TestNSFWSettingsShowsLoadFailureAndRetries(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailDownload("GlobalMetas", 1000)
	h.connect()
	h.until("marks failed to load", func() bool {
		l := h.a.marks.loads[marks.NSFW]
		return len(h.a.mangas) == 3 && l != nil && l.err != nil && !l.busy
	})
	h.openSettings(zh.SettingsTabLook())
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 2000, false, 0)
	h.until("failure explanation", func() bool { return h.hasTextLike(zh.LibraryNSFWLoadFailed(""), "") })
	h.fake.FailDownload("GlobalMetas", 0)
	h.click(zh.CommonRetry())
	h.until("marking entry point", func() bool { return h.a.marksReady(marks.NSFW) && h.tt.HasText(zh.SettingsNSFWMarks()) })
	h.click(zh.SettingsNSFWMarks())
	h.until("source list", func() bool { return h.tt.HasText(zh.LibraryAllSourceNSFW()) })
}

// Reveal and reblur with a transition. When the same element switches to another NSFW work, start fully blurred on the first frame; do not fade from the previous work's clear state.
func TestNSFWBlurFadesAndSwappedCoverStartsBlurred(t *testing.T) {
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(3)): "1"})
	cur, show := ui.NewSignal(h.a.mangaByID(1)), ui.NewSignal(false)
	var level *ui.Animated
	tt := ui.NewTester(func() {
		ui.DynamicOn(cur.Get, func(m *manga) { level = h.a.nsfwBlurLevel(m, show.Get) })
	}, float32(100), float32(100))
	k := func() float32 { return level.Peek() }
	tt.Frame()
	if k() != 0 {
		t.Fatalf("Non-NSFW work should not be blurred: %v", k())
	}
	cur.Set(h.a.mangaByID(3))
	tt.Frame()
	if k() != 1 {
		t.Fatalf("Replacement NSFW cover was not fully blurred on its first frame: %v", k())
	}
	show.Set(true)
	tt.Frame()
	tt.Advance(80 * time.Millisecond)
	if k() <= 0 || k() >= 1 {
		t.Fatalf("Hover reveal did not animate: %v", k())
	}
	tt.Advance(time.Second)
	if k() != 0 {
		t.Fatalf("Cover was not fully clear after hovering: %v", k())
	}
	show.Set(false)
	tt.Frame()
	tt.Advance(80 * time.Millisecond)
	if k() <= 0 || k() >= 1 {
		t.Fatalf("Restoring blur on pointer exit did not animate: %v", k())
	}
	tt.Advance(time.Second)
	if k() != 1 {
		t.Fatalf("Pointer exit did not restore full blur: %v", k())
	}
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	show.Set(true)
	tt.Frame()
	if k() != 0 {
		t.Fatalf("With reduced motion, the cover should clear immediately: %v", k())
	}
}

// Shift+H still temporarily reveals covers when focus remains in the sidebar; sidebar navigation must not swallow it.
func TestNSFWRevealShortcutWithSidebarFocus(t *testing.T) {
	h := nsfwHarness(t, nil)
	h.click(zh.NavDownloads())
	if !h.tt.Focused(zh.NavDownloads()) {
		t.Fatal("Test precondition failed: sidebar should be focused after clicking it")
	}
	h.tt.Key(ui.Shift, ui.KeyH)
	if !h.a.nsfwRevealed {
		t.Fatal("Shift + H did not temporarily reveal covers with the sidebar focused")
	}
	if h.a.section != sectionDownload {
		t.Fatalf("Shift + H should not navigate the sidebar to another page: %v", h.a.section)
	}
}

// Main privacy settings must not render a loading row while NSFW marks are loading (avoiding layout shift),
// while the secondary nsfwMarksPage must cover noUser, loading, and load-failure with Retry.
func TestNSFWSettingsAndMarksPageStates(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailDownload("GlobalMetas", 1000)
	h.connect()
	h.until("nsfw marks failed to load", func() bool {
		l := h.a.marks.loads[marks.NSFW]
		return len(h.a.mangas) == 3 && l != nil && l.err != nil && !l.busy
	})
	openSettingsTab(h, "look")
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 2000, false, 0)
	h.tt.Frame()

	// 1. Main nsfwSettings section does not insert settingsLoading while loading.
	act(func() { h.a.marks.loads[marks.NSFW].busy = true })()
	h.tt.Frame()
	if hasProgressNode(h.tt) {
		t.Fatal("unexpected settingsLoading progress indicator in main nsfwSettings while loading")
	}

	// 2. Secondary nsfwMarksPage: noUser -> settingsNote.
	act(func() {
		h.a.openSettingsPage(pageNSFWMarks)
		h.a.marks.noUser = true
	})()
	h.tt.Frame()
	if !h.tt.HasText(zh.LibraryNSFWNoUser()) {
		t.Fatalf("expected no-user note on nsfwMarksPage, got %v", h.tt.Texts())
	}

	// 3. Secondary nsfwMarksPage: loading -> settingsLoading.
	act(func() {
		h.a.marks.noUser = false
		h.a.marks.loads[marks.NSFW].busy = true
	})()
	h.tt.Frame()
	if !hasProgressNode(h.tt) {
		t.Fatal("expected settingsLoading progress indicator on nsfwMarksPage while loading")
	}

	// 4. Secondary nsfwMarksPage: load failed -> settingsProblem with Retry; clicking Retry loads marks.
	act(func() { h.a.marks.loads[marks.NSFW].busy = false })()
	h.tt.Frame()
	if !h.hasTextLike(zh.LibraryNSFWLoadFailed(""), "") {
		t.Fatalf("expected load failure problem on nsfwMarksPage, got %v", h.tt.Texts())
	}
	h.fake.FailDownload("GlobalMetas", 0)
	h.click(zh.CommonRetry())
	h.until("nsfwMarksPage loaded after retry", func() bool {
		return h.a.marksReady(marks.NSFW) && h.tt.HasText(zh.LibraryAllSourceNSFW())
	})
}
