package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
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

func assertBoundsInside(t *testing.T, name string, inner, outer ui.Rect) {
	t.Helper()
	if inner.W <= 0 || inner.H <= 0 {
		t.Fatalf("%s has empty bounds: %+v", name, inner)
	}
	if inner.X < outer.X-0.5 || inner.X+inner.W > outer.X+outer.W+0.5 {
		t.Fatalf("%s (%+v) clipped outside pickbar (%+v)", name, inner, outer)
	}
	if inner.Y < outer.Y-0.5 || inner.Y+inner.H > outer.Y+outer.H+0.5 {
		t.Fatalf("%s (%+v) vertically outside pickbar (%+v)", name, inner, outer)
	}
}

func TestPickBarNeedsCompactMeasuresActualWidths(t *testing.T) {
	// A 1100px window gives barW = 848px, well below 1240-60 = 1180px.
	// With fewer or shorter actions that genuinely fit, pickBarNeedsCompact must not short-circuit to compact mode.
	var fitsOne, fitsDetailZh, overflowsEightEn bool
	tt := newTester(func() {
		en := locales.In("en")
		zhMsg := locales.In("zh-Hans")
		fitsOne = !pickBarNeedsCompact(848, en.LibrarySelectedCount(1, en.LibraryUnitTitle()), en.LibrarySelectAll(), []string{en.LibraryRemoveFromLater()})
		fitsDetailZh = !pickBarNeedsCompact(760, zhMsg.DetailPickSelected(2), zhMsg.DetailSelectAll(), []string{
			zhMsg.DetailMarkRead(), zhMsg.DetailMarkUnread(), zhMsg.DetailDownload(), zhMsg.DetailAddBookmarks(),
		})
		overflowsEightEn = pickBarNeedsCompact(608, en.LibrarySelectedCount(1, en.LibraryUnitTitle()), en.LibrarySelectAll(), []string{
			en.LibraryFavorite(), en.LibraryShelve(), en.LibraryMarkNSFW(),
			en.LibraryBulkMarkRead(), en.LibraryBulkMarkUnread(), en.LibraryBulkEditCategories(),
			en.LibraryBulkDownloadUnread(), en.LibraryRemoveFromLibrary(),
		})
	})
	tt.Frame()
	if !fitsOne {
		t.Fatal("pickBarNeedsCompact prematurely collapsed a single-action bar at 848px")
	}
	if !fitsDetailZh {
		t.Fatal("pickBarNeedsCompact prematurely collapsed a 4-action zh-Hans detail bar at 760px")
	}
	if !overflowsEightEn {
		t.Fatal("pickBarNeedsCompact should enable compact mode for 8 English actions at 608px")
	}
}

func TestShelfPickBarNarrowExitAndArmedRemove(t *testing.T) {
	h := shelfHarness(t)
	h.until("marks", func() bool { return h.a.marksReady(marks.Favorite) && h.a.marksReady(marks.NSFW) })
	h.tt.Resize(860, 700)

	cases := []struct {
		locale string
		name   string
		dark   bool
	}{
		{"en", "light", false},
		{"en", "dark", true},
		{"zh-Hans", "light", false},
		{"zh-Hans", "dark", true},
	}
	for _, tc := range cases {
		t.Run(tc.locale+"/"+tc.name, func(t *testing.T) {
			h.tt.SetLocale(tc.locale)
			h.tt.SetDark(tc.dark)
			act(func() {
				h.a.removeConfirm = nil
				if h.a.picking {
					h.a.togglePicking()
				}
			})()
			h.tt.Frame()

			m := locales.In(tc.locale)
			h.click(m.LibraryMultiSelect())
			h.click("虚构作品 1")
			h.tt.Frame()

			bar, ok := h.tt.AccessNamed(m.LibrarySelectionActions())
			if !ok {
				t.Fatalf("pickbar not found for %s/%s", tc.locale, tc.name)
			}
			exit, ok := h.tt.AccessNamed(m.LibraryExitSelection())
			if !ok {
				t.Fatalf("exit button not found for %s/%s", tc.locale, tc.name)
			}
			assertBoundsInside(t, "exit (normal)", exit.Bounds, bar.Bounds)

			// Arm two-step removal and verify both the confirmation pill and exit stay inside the bar.
			h.click(m.LibraryRemoveFromLibrary())
			h.tt.Frame()
			if !h.a.removalConfirmed([]int{1}) {
				t.Fatalf("expected removal to be armed after first click")
			}
			if !h.tt.HasText(m.LibraryConfirmRemoveFromLibrary()) {
				t.Fatalf("armed confirmation label %q not visible; texts=%q", m.LibraryConfirmRemoveFromLibrary(), h.tt.Texts())
			}
			bar, _ = h.tt.AccessNamed(m.LibrarySelectionActions())
			removeBtn, ok := h.tt.AccessNamed(m.LibraryConfirmRemoveFromLibrary())
			if !ok {
				t.Fatalf("armed remove button not found")
			}
			if removeBtn.Bounds.W <= barBtn+16 {
				t.Fatalf("armed remove button did not expand to show confirmation label: bounds=%+v", removeBtn.Bounds)
			}
			assertBoundsInside(t, "armed remove", removeBtn.Bounds, bar.Bounds)
			exit, ok = h.tt.AccessNamed(m.LibraryExitSelection())
			if !ok {
				t.Fatalf("exit button not found when removal is armed")
			}
			assertBoundsInside(t, "exit (armed)", exit.Bounds, bar.Bounds)

			// Clicking Exit must work cleanly and leave selection mode.
			h.click(m.LibraryExitSelection())
			h.until("exit selection", func() bool { return !h.a.picking })
		})
	}
}

func TestShelfPickBarRegularArmedRemove(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			h := shelfHarness(t)
			h.until("marks", func() bool { return h.a.marksReady(marks.Favorite) && h.a.marksReady(marks.NSFW) })
			h.tt.Resize(1100, 720)
			h.tt.SetLocale(locale)
			h.tt.Frame()

			m := locales.In(locale)
			h.click(m.LibraryMultiSelect())
			h.click("虚构作品 1")
			h.tt.Frame()

			bar, ok := h.tt.AccessNamed(m.LibrarySelectionActions())
			if !ok {
				t.Fatal("pickbar not found")
			}
			exit, ok := h.tt.AccessNamed(m.LibraryExitSelection())
			if !ok {
				t.Fatal("exit button not found")
			}
			assertBoundsInside(t, "exit", exit.Bounds, bar.Bounds)

			// First click arms removal and expands the filled danger confirmation pill.
			h.click(m.LibraryRemoveFromLibrary())
			h.tt.Frame()
			if !h.a.removalConfirmed([]int{1}) {
				t.Fatal("removal should be armed after first click")
			}
			if !h.tt.HasText(m.LibraryConfirmRemoveFromLibrary()) {
				t.Fatalf("confirmation label %q not visible; texts=%q", m.LibraryConfirmRemoveFromLibrary(), h.tt.Texts())
			}
			removeBtn, ok := h.tt.AccessNamed(m.LibraryConfirmRemoveFromLibrary())
			if !ok {
				t.Fatal("armed remove button not found")
			}
			if removeBtn.Bounds.W <= barBtn+16 {
				t.Fatalf("armed remove button should render label pill; bounds=%+v", removeBtn.Bounds)
			}
			bar, _ = h.tt.AccessNamed(m.LibrarySelectionActions())
			assertBoundsInside(t, "armed remove", removeBtn.Bounds, bar.Bounds)

			// Sample the filled pill interior pixel to confirm danger fill is rendered.
			img := h.tt.Image()
			sx := float32(img.Bounds().Dx()) / 1100
			sy := float32(img.Bounds().Dy()) / 720
			px := int((removeBtn.Bounds.X + 8) * sx)
			py := int((removeBtn.Bounds.Y + removeBtn.Bounds.H/2) * sy)
			r, g, b, _ := img.At(px, py).RGBA()
			if r>>8 <= (g>>8)+40 || r>>8 <= (b>>8)+40 {
				t.Fatalf("expected filled danger red pill at (%d,%d), got rgb(%d,%d,%d)", px, py, r>>8, g>>8, b>>8)
			}

			// Second click confirms and removes the selected title.
			h.click(m.LibraryConfirmRemoveFromLibrary())
			h.until("removed", func() bool { return len(h.a.mangas) == 7 && !h.a.libraryWriting })
		})
	}
}

func TestSelectionBarLongTextAndOverflow(t *testing.T) {
	a := &app{cfg: &config{}}
	exited := false
	overflowRan := false
	tt := newTester(func() {
		a.selectionBar(860, 1240, selectionBarText{
			status:  "999 titles selected across multiple library categories with a very long localized status text",
			toggle:  "Select every visible title in this filtered library",
			label:   "Selection actions",
			exit:    "Exit selection",
			exitTip: "Exit selection (Esc)",
		}, func() {}, func() { exited = true }, []shelfPickAction{
			{key: "favorite", label: "Add selected titles to favorites", icon: iconStar, run: func() { overflowRan = true }},
			{key: "shelve", label: "Move selected titles to archive shelf", icon: iconArchive, run: func() {}},
			{key: "nsfw", label: "Mark selected titles as 18+ content", icon: iconEyeOff, run: func() {}},
			{key: "mark-read", label: "Mark all chapters as read", icon: iconCheckAll, primary: true, run: func() {}},
			{key: "mark-unread", label: "Mark all chapters as unread", icon: iconCircle, run: func() {}},
			{key: "categories", label: "Edit categories for selected titles", icon: iconFolders, primary: true, run: func() {}},
			{key: "download", label: "Download all unread chapters", icon: iconDownloaded, primary: true, run: func() {}},
			{key: "remove", label: "Confirm permanent removal of all selected titles from library", icon: iconTrash, danger: true, armed: true, run: func() {}},
		}, false)
	})
	tt.Resize(860, 700)
	tt.SetLocale("en")
	tt.Frame()

	bar, ok := tt.AccessNamed("Selection actions")
	if !ok {
		t.Fatal("pickbar not found")
	}
	exit, ok := tt.AccessNamed("Exit selection")
	if !ok {
		t.Fatal("exit button not found")
	}
	assertBoundsInside(t, "exit (long text)", exit.Bounds, bar.Bounds)

	moreLabel := locales.In("en").DetailMoreActions()
	more, ok := tt.AccessNamed(moreLabel)
	if !ok {
		t.Fatal("overflow menu trigger not found")
	}
	assertBoundsInside(t, "overflow trigger", more.Bounds, bar.Bounds)

	// Open the overflow menu and execute an overflowed action.
	if err := tt.Click(moreLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Add selected titles to favorites"); err != nil {
		t.Fatalf("failed to click overflowed action: %v (texts=%q)", err, tt.Texts())
	}
	tt.Frame()
	if !overflowRan {
		t.Fatal("overflowed action did not execute")
	}

	if err := tt.Click("Exit selection"); err != nil {
		t.Fatal(err)
	}
	if !exited {
		t.Fatal("exit callback did not fire")
	}
}
