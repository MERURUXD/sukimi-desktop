package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

func TestShelfFilterPanelConditions(t *testing.T) {
	all := []*manga{
		{title: "没开始", total: 3, unread: 3, status: backend.StatusOngoing, source: "1"},
		{title: "在读", total: 3, unread: 1, read: 10, downloaded: 2, status: backend.StatusOngoing, source: "2"},
		{title: "追平", total: 3, read: 10, status: backend.StatusCompleted, source: "2"},
		{title: "停更", total: 3, read: 10, unread: 2, status: backend.StatusOnHiatus, source: "1"},
	}
	var two shelfFilter
	two.toggleSource("2")
	cases := []struct {
		name string
		f    shelfFilter
		want []string
	}{
		{"全部", shelfFilter{}, []string{"停更", "在读", "没开始", "追平"}},
		{"未开始", shelfFilter{read: 1}, []string{"没开始"}},
		{"有未读", shelfFilter{read: 2}, []string{"停更", "在读"}},
		{"已追平", shelfFilter{read: 3}, []string{"追平"}},
		{"有下载", shelfFilter{dl: triOnly}, []string{"在读"}},
		{"无下载", shelfFilter{dl: triExclude}, []string{"停更", "没开始", "追平"}},
		{"已完结", shelfFilter{done: triOnly}, []string{"追平"}},
		{"未完结含停更", shelfFilter{done: triExclude}, []string{"停更", "在读", "没开始"}},
		{"图源", two, []string{"在读", "追平"}},
	}
	for _, tc := range cases {
		got := titles(shelf{category: allCategories, filter: tc.f}.apply(all, 0))
		slices.SortFunc(got, naturalCompare)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: filtered to %q, want %q", tc.name, got, tc.want)
		}
	}
	if two.toggleSource("1"); two.sources != "1,2" || two.active() != 1 {
		t.Errorf("Source multiselect was stored as %q (%d entries), want \"1,2\" (one entry)", two.sources, two.active())
	}
}

func shelfHarness(t *testing.T) *harness {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 8
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 8 && h.tt.HasText("虚构作品 1") })
	// Wait for covers to finish landing before comparing pixels; otherwise a cover swap during the animation looks like a jump.
	h.until("cover", h.coversLoaded)
	return h
}

func TestWorkShelfFiltersUseDisplayedSource(t *testing.T) {
	const primarySource = "首选版本图源"
	const primaryTag = "首选版本标签"
	a := &app{
		cfg:   &config{},
		shelf: shelf{category: allCategories},
		mangas: []*manga{
			{id: 4, title: "收藏版", source: "41", sourceName: "收藏版本图源", genre: []string{"收藏版本标签"}},
			{id: 9, title: "独立作品", source: "91", sourceName: "独立作品图源"},
		},
	}
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{
		Work:  backend.Work{ID: 2, PrimaryMangaID: 5, MangaIDs: []int{4, 5}},
		Manga: backend.Manga{ID: 5, Title: "首选版", SourceID: "51", SourceName: primarySource, Genre: []string{primaryTag}},
	}}})
	a.indexTags()
	tt := newTester(a.filterPanel)
	levels := []struct{ open, pick, hidden string }{
		{zh.FilterOpenRow(zh.LibrarySource(), zh.CommonAll()), primarySource, "收藏版本图源"},
		{zh.FilterOpenRow(zh.LibraryTags(), zh.BrowseFilterAny()), primaryTag, "收藏版本标签"},
	}
	for _, lv := range levels {
		if err := tt.Click(lv.open); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click(lv.pick); err != nil {
			t.Fatalf("Library should provide the filter for the preferred version %q: %v", lv.pick, err)
		}
		if tt.HasText(lv.hidden) {
			t.Fatalf("Filter should not include a favorite version that is not displayed: %q", lv.hidden)
		}
		if err := tt.Click(zh.FilterBack()); err != nil {
			t.Fatal(err)
		}
	}
	if err := tt.Click(zh.LibraryFilterApply(1)); err != nil {
		t.Fatal(err)
	}
	a.refreshShelf()
	if got := titles(a.visible); !slices.Equal(got, []string{"首选版"}) {
		t.Fatalf("Library after applying the filter: %v", got)
	}
}

func TestShelfFilterAppliesOnlyOnConfirm(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.click(zh.LibraryFilter())
	h.click(zh.LibraryFilterCaughtUp())
	if len(h.a.visible) != 8 {
		t.Fatalf("Filter took effect before clicking Apply: %d titles remain", len(h.a.visible))
	}
	// Works 4 and 8 in the fake library have been read and have no unread chapters.
	h.click(zh.LibraryFilterApply(2))
	h.until("filter applied", func() bool { return len(h.a.visible) == 2 && !h.a.filterOpen })
	if !h.tt.HasText("1") {
		t.Error("Filter button is missing its badge")
	}
	if !h.tt.HasText(zh.LibraryCaughtUp(2)) {
		t.Errorf("Caught-up titles do not show chapter counts; visible text %q", h.tt.Texts())
	}
	h.click(zh.LibraryFilterActiveCount(1))
	h.click(zh.LibraryReset())
	h.tt.Key(0, ui.KeyEscape)
	h.until("panel closed", func() bool { return !h.a.filterOpen })
	if len(h.a.visible) != 2 {
		t.Errorf("Reset should not take effect when the panel is closed without applying: %d titles remain", len(h.a.visible))
	}
}

func TestShelfPickAndEscape(t *testing.T) {
	h := shelfHarness(t)
	h.click(zh.LibraryMultiSelect())
	h.until("action bar", func() bool { return h.tt.HasText(zh.LibrarySelectedCount(0, zh.LibraryUnitTitles())) })
	h.click("虚构作品 2")
	h.click("虚构作品 3")
	if h.a.detail != nil {
		t.Fatal("Clicking a cover in selection mode opened details")
	}
	h.until("two titles selected", func() bool { return h.tt.HasText(zh.LibrarySelectedCount(2, zh.LibraryUnitTitles())) })
	h.click(zh.LibrarySelectAll())
	h.until("select all", func() bool {
		return h.tt.HasText(zh.LibrarySelectedCount(8, zh.LibraryUnitTitles())) && h.tt.HasText(zh.LibraryDeselectAll())
	})
	h.tt.Key(0, ui.KeyEscape)
	h.until("exit selection mode", func() bool { return !h.a.picking && !h.tt.HasText(zh.LibraryDeselectAll()) })
}

func TestShelfTileMenu(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	if err := h.tt.RightClick("虚构作品 3"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if !h.tt.HasText(zh.LibraryRemoveFromLibrary()) {
		t.Fatalf("Menu did not open; UI text: %q", h.tt.Texts())
	}
	h.click(zh.LibraryOrganize())
	h.click(zh.LibrarySelect())
	h.until("selection mode with this title selected", func() bool {
		return h.a.picking && h.a.picked[3] && h.tt.HasText(zh.LibrarySelectedCount(1, zh.LibraryUnitTitle()))
	})
	h.tt.Key(0, ui.KeyEscape)
	if err := h.tt.RightClick("虚构作品 3"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.LibraryOpenDetails())
	h.until("detail page", func() bool { return h.a.detail != nil && h.a.detail.m.id == 3 })
}

func TestShelfFilterPanelTriChipsAndTagLevel(t *testing.T) {
	var all []*manga
	for i := 1; i <= 12; i++ {
		genre := make([]string, i)
		for j := range genre {
			genre[j] = fmt.Sprintf("标签%02d", j+1)
		}
		all = append(all, &manga{id: i, title: fmt.Sprintf("虚构作品 %d", i), genre: genre})
	}
	a := &app{shelf: shelf{category: allCategories}, mangas: all}
	a.indexTags()
	a.filterDraft.cycleTag("标签12") // Select the least-used tag before opening the menu.
	tt := newTester(a.filterPanel)

	spoken := []string{zh.LibraryFilterDownloaded(), zh.LibraryFilterDownloaded() + zh.LibraryTagIncludeSuffix(), zh.LibraryFilterDownloaded() + zh.LibraryTagExcludeSuffix()}
	for i, want := range []tri{triOnly, triExclude, triAny} {
		if err := tt.Click(spoken[i]); err != nil {
			t.Fatal(err)
		}
		if a.filterDraft.dl != want {
			t.Fatalf("Clicked %s: got %d, want %d", zh.LibraryFilterDownloaded(), a.filterDraft.dl, want)
		}
	}

	// The first level shows one row summarizing the selection rather than listing tags.
	if tt.HasText("标签01") || !tt.HasText("标签12") {
		t.Errorf("First level should list only selected tag 12 on the Tags row; visible text %q", tt.Texts())
	}
	if err := tt.Click(zh.FilterOpenRow(zh.LibraryTags(), "标签12")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	texts := tt.Texts()
	first, last := slices.Index(texts, "标签12"), slices.Index(texts, "标签01")
	if first < 0 || last < 0 || first > last {
		t.Errorf("Second level should list all tags with selected tag 12 first; visible text %q", texts)
	}
	if err := tt.Click("标签01"); err != nil {
		t.Fatal(err)
	}
	if got := a.filterDraft.tagPicks()["标签01"]; got != 1 {
		t.Fatalf("After clicking tag 01, got %d, want Include", got)
	}
	if texts := tt.Texts(); slices.Index(texts, "标签01") > slices.Index(texts, "标签02") || slices.Index(texts, "标签12") > slices.Index(texts, "标签01") {
		t.Errorf("Tags should not move when selected; visible text %q", texts)
	}

	if err := tt.Click(zh.LibraryTagFind()); err != nil {
		t.Fatal(err)
	}
	tt.Type("11")
	tt.Frame()
	if !tt.HasText("标签11") || tt.HasText("标签02") {
		t.Errorf("Searching for 11 should show only tag 11; visible text %q", tt.Texts())
	}
	tt.Type("x")
	tt.Frame()
	if !tt.HasText(zh.LibraryTagsNoMatch()) {
		t.Errorf("No-match state should be explained; visible text %q", tt.Texts())
	}

	if err := tt.Click(zh.CommonClear()); err != nil {
		t.Fatal(err)
	}
	if a.filterDraft.tags != "" {
		t.Errorf("Clearing should remove the tag filter; draft is %q", a.filterDraft.tags)
	}
	if err := tt.Click(zh.FilterBack()); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText(zh.LibraryFilterReadingProgress()) || tt.HasText(zh.LibraryTagFind()) {
		t.Errorf("Going back should return to the first level; visible text %q", tt.Texts())
	}
}

// Press Esc halfway into the submenu and reopen it immediately. After animation, only one level remains, the panel fits it, and all tags remain clickable.
func TestShelfFilterDrillInterrupted(t *testing.T) {
	h := shelfHarness(t)
	h.motionOn()
	h.click(zh.LibraryFilter())
	h.tt.Advance(time.Second)
	root, ok := h.tt.Find(zh.LibraryFilterLibrary())
	if !ok {
		t.Fatal("Filter panel did not open")
	}
	open := zh.FilterOpenRow(zh.LibraryTags(), zh.BrowseFilterAny())
	h.click(open)
	h.tt.Advance(60 * time.Millisecond)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(60 * time.Millisecond)
	if !h.a.filterOpen {
		t.Fatal("Esc closed the entire panel from the second level")
	}
	h.click(open)
	if settled(h) {
		t.Fatal("Animation did not settle after being interrupted")
	}
	if !hasLabel(h, zh.FilterBack()) || hasLabel(h, open) {
		t.Fatalf("Only the tag level should remain after settling; visible text %q", h.tt.Texts())
	}
	tags, _ := h.tt.Find(zh.LibraryFilterLibrary())
	if tags.H == root.H {
		t.Fatalf("Panel height did not follow the second level: %v to %v", root, tags)
	}
	h.click(zh.FilterBack())
	if settled(h) {
		t.Fatal("Animation did not settle after going back")
	}
	back, _ := h.tt.Find(zh.LibraryFilterLibrary())
	if back.H != root.H || !hasLabel(h, open) {
		t.Fatalf("Panel height after returning to the first level is %v, previously %v", back, root)
	}
}
