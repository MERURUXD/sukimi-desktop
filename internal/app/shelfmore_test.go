package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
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
		got := titles(shelf{filter: tc.f}.apply(all))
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
		shelf: shelf{},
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
	a := &app{shelf: shelf{}, mangas: all}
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

type shelfBenchTier struct {
	name            string
	works           int
	tags            int
	sources         int
	includeTags     int
	excludeTags     int
	selectedSources int
}

var shelfBenchTiers = []shelfBenchTier{
	{name: "Empty", works: 0, tags: 0, sources: 0},
	{name: "Typical", works: 150, tags: 25, sources: 8, includeTags: 2, excludeTags: 1, selectedSources: 2},
	{name: "Stress", works: 1000, tags: 100, sources: 20, includeTags: 3, excludeTags: 2, selectedSources: 4},
}

func makeShelfBenchApp(tier shelfBenchTier) *app {
	mangas := make([]*manga, tier.works)
	for i := 0; i < tier.works; i++ {
		var genre []string
		if tier.tags > 0 {
			genre = make([]string, 0, 5)
			for k := 0; k < 5; k++ {
				genre = append(genre, fmt.Sprintf("标签%03d", (i*7+k*13)%tier.tags+1))
			}
		}
		var srcID, srcName string
		if tier.sources > 0 {
			s := i%tier.sources + 1
			srcID = fmt.Sprintf("src-%02d", s)
			srcName = fmt.Sprintf("虚构图源 %02d", s)
		}
		status := backend.StatusOngoing
		if i%4 == 0 {
			status = backend.StatusCompleted
		}
		mangas[i] = &manga{
			id:         i + 1,
			title:      fmt.Sprintf("虚构作品 %04d", i+1),
			search:     fmt.Sprintf("虚构作品 %04d", i+1),
			genre:      genre,
			source:     srcID,
			sourceName: srcName,
			status:     status,
			total:      20,
			read:       int64((i % 3) * 10),
			unread:     (i % 5),
			downloaded: i % 3,
			shelved:    i%20 == 0,
			updated:    int64(10000 - i),
		}
	}
	var f shelfFilter
	for i := 0; i < tier.includeTags && i < tier.tags; i++ {
		f.cycleTag(fmt.Sprintf("标签%03d", i+1))
	}
	for i := 0; i < tier.excludeTags && tier.includeTags+i < tier.tags; i++ {
		name := fmt.Sprintf("标签%03d", tier.includeTags+i+1)
		f.cycleTag(name)
		f.cycleTag(name)
	}
	for i := 0; i < tier.selectedSources && i < tier.sources; i++ {
		f.toggleSource(fmt.Sprintf("src-%02d", i+1))
	}
	a := &app{
		cfg:         &config{},
		shelf:       shelf{sort: "updated", desc: true, filter: f},
		filterDraft: f,
		mangas:      mangas,
		libraryRev:  1,
	}
	a.indexTags()
	return a
}

func BenchmarkShelfFilterPanelEpochTick(b *testing.B) {
	for _, tier := range shelfBenchTiers {
		b.Run(tier.name, func(b *testing.B) {
			a := makeShelfBenchApp(tier)
			tt := newTester(a.filterPanel)
			defer tt.Close()
			tt.Frame()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				touch()
				tt.Frame()
			}
		})
	}
}

func BenchmarkShelfFilterTagsLevelEpochTick(b *testing.B) {
	for _, tier := range shelfBenchTiers {
		b.Run(tier.name, func(b *testing.B) {
			a := makeShelfBenchApp(tier)
			tt := newTester(a.filterPanel)
			defer tt.Close()
			tt.Frame()
			if tier.tags > 0 {
				val, _ := a.filterTagsValue(zh, &a.filterDraft)
				if err := tt.Click(zh.FilterOpenRow(zh.LibraryTags(), val)); err != nil {
					b.Fatal(err)
				}
				tt.Advance(time.Second)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				touch()
				tt.Frame()
			}
		})
	}
}

func BenchmarkShelfFilterSourcesLevelEpochTick(b *testing.B) {
	for _, tier := range shelfBenchTiers {
		b.Run(tier.name, func(b *testing.B) {
			a := makeShelfBenchApp(tier)
			tt := newTester(a.filterPanel)
			defer tt.Close()
			tt.Frame()
			if tier.sources > 1 {
				val, _ := a.filterSourcesValue(zh, &a.filterDraft)
				if err := tt.Click(zh.FilterOpenRow(zh.LibrarySource(), val)); err != nil {
					b.Fatal(err)
				}
				tt.Advance(time.Second)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				touch()
				tt.Frame()
			}
		})
	}
}

func BenchmarkShelfFilterApply(b *testing.B) {
	for _, tier := range shelfBenchTiers {
		b.Run(tier.name, func(b *testing.B) {
			a := makeShelfBenchApp(tier)
			b.ReportAllocs()
			b.ResetTimer()
			var got []*manga
			for i := 0; i < b.N; i++ {
				got = a.shelf.apply(a.mangas)
			}
			_ = got
		})
	}
}

func TestShelfFilterMetaCacheSkipsRebuildOnEpochTicks(t *testing.T) {
	a := makeShelfBenchApp(shelfBenchTiers[1]) // Typical tier with libraryRev == 1
	tt := newTester(a.filterPanel)
	defer tt.Close()
	tt.Frame()

	initialRebuilds := a.filterMeta.rebuilds
	if initialRebuilds != 1 {
		t.Fatalf("Initial filter panel render rebuilt metadata %d times, want 1", initialRebuilds)
	}
	for i := 0; i < 10; i++ {
		touch()
		tt.Frame()
	}
	if a.filterMeta.rebuilds != initialRebuilds {
		t.Fatalf("10 unrelated epoch ticks caused %d extra shelfFilterMeta rebuilds, want 0", a.filterMeta.rebuilds-initialRebuilds)
	}

	// Each cache key component must invalidate the cache.
	checkInvalidates := func(name string, mutate func()) {
		before := a.filterMeta.rebuilds
		mutate()
		_ = a.shelfFilterMeta()
		if a.filterMeta.rebuilds != before+1 {
			t.Errorf("%s: expected cache invalidation (rebuilds %d -> %d), got %d", name, before, before+1, a.filterMeta.rebuilds)
		}
	}
	checkInvalidates("libraryRev", func() { a.libraryRev++ })
	checkInvalidates("marks.rev", func() { a.marks.rev++ })
	checkInvalidates("shelf.category", func() { a.shelf.key = shelfKey{shelfCategory, 42} })
	checkInvalidates("picking", func() { a.picking = true })
	checkInvalidates("workEditor", func() { a.workEditor = nopWorkEditor{} })

	// Un-versioned fixture (libraryRev == 0) must bypass caching.
	u := &app{
		cfg:    &config{},
		shelf:  shelf{},
		mangas: []*manga{{id: 1, title: "A", genre: []string{"标签A"}, source: "s1", sourceName: "图源1"}},
	}
	u.indexTags()
	if got := u.shelfFilterMeta().tags; len(got) != 1 || got[0].Name != "标签A" {
		t.Fatalf("Un-versioned fixture initial tags: %v", got)
	}
	u.mangas = append(u.mangas, &manga{id: 2, title: "B", genre: []string{"标签B"}, source: "s2", sourceName: "图源2"})
	u.indexTags()
	if got := u.shelfFilterMeta().tags; len(got) != 2 {
		t.Fatalf("Un-versioned fixture (libraryRev == 0) should bypass cache; got %d tags, want 2", len(got))
	}
}

func TestCompiledShelfFilterParityAndAllocs(t *testing.T) {
	items := []*manga{
		{id: 1, title: "M1", total: 5, filterTags: []string{"Action", "Comedy"}, source: "s1", status: backend.StatusOngoing, read: 0, unread: 5, downloaded: 0, shelved: false},
		{id: 2, title: "M2", total: 3, filterTags: []string{"action", "Horror"}, source: "s2", status: backend.StatusCompleted, read: 10, unread: 0, downloaded: 2, shelved: true},
		{id: 3, title: "M3", total: 3, filterTags: []string{"Sci-Fi", "Drama"}, source: "s1", status: backend.StatusPublishingFinished, read: 10, unread: 2, downloaded: 1, shelved: false},
		{id: 4, title: "M4", total: 4, filterTags: []string{"奇幻", "冒险"}, source: "s3", status: backend.StatusOnHiatus, read: 5, unread: 3, downloaded: 0, shelved: true},
		{id: 5, title: "M5", total: 1, filterTags: nil, source: "", status: backend.StatusOngoing, read: 0, unread: 1, downloaded: 0, shelved: false},
	}

	var fInc, fExc, fBoth, fSrc shelfFilter
	fInc.cycleTag("action") // lowercase vs "Action"
	fExc.cycleTag("HORROR")
	fExc.cycleTag("HORROR")
	fBoth.cycleTag("ACTION")
	fBoth.cycleTag("horror")
	fBoth.cycleTag("horror")
	fBoth.toggleSource("s1")
	fBoth.toggleSource("s2")
	fSrc.toggleSource("s1")
	fSrc.toggleSource("s3")

	filters := []shelfFilter{
		{},
		{read: 1},
		{read: 2},
		{read: 3},
		{done: triOnly},
		{done: triExclude},
		{dl: triOnly},
		{dl: triExclude},
		{shelved: triOnly},
		{shelved: triExclude},
		fInc,
		fExc,
		fBoth,
		fSrc,
	}

	for _, f := range filters {
		compiled := f.compile()
		picks := f.tagPicks()
		for _, m := range items {
			got := compiled.pass(m)
			// Reference check using matchTags and source membership directly.
			want := true
			switch f.read {
			case 1:
				want = m.id == 1 || m.id == 5
			case 2:
				want = m.id == 3 || m.id == 4
			case 3:
				want = m.id == 2
			}
			want = want && f.dl.admits(m.downloaded > 0) && f.shelved.admits(m.shelved) &&
				f.done.admits(m.status == backend.StatusCompleted || m.status == backend.StatusPublishingFinished)
			if want && f.tags != "" {
				want = matchTags(m.filterTags, picks)
			}
			if want && f.sources != "" {
				want = f.hasSource(m.source)
			}
			if got != want {
				t.Errorf("filter %+v on %s: compiled.pass=%v, want %v", f, m.title, got, want)
			}
		}
	}

	// Verify zero per-manga allocations when evaluating compiled matcher with active tags and sources.
	benchApp := makeShelfBenchApp(shelfBenchTiers[1])
	match := benchApp.shelf.matcher()
	pool := benchApp.mangas
	allocs := testing.AllocsPerRun(20, func() {
		hits := 0
		for _, m := range pool {
			if match(m) {
				hits++
			}
		}
		if hits == 0 {
			t.Fatal("expected at least one matching manga")
		}
	})
	if allocs != 0 {
		t.Fatalf("compiled matcher allocated %.1f times across %d mangas, want 0", allocs, len(pool))
	}
}

func TestShelfFilterSourcesLevelNoRebuildOnToggle(t *testing.T) {
	a := &app{
		cfg:        &config{},
		shelf:      shelf{},
		libraryRev: 1,
		mangas: []*manga{
			{id: 1, title: "作品1", source: "s1", sourceName: "图源 1"},
			{id: 2, title: "作品2", source: "s2", sourceName: "图源 2"},
			{id: 3, title: "作品3", source: "s3", sourceName: "图源 3"},
		},
	}
	a.filterDraft.toggleSource("s-orphan")
	tt := newTester(a.filterPanel)
	defer tt.Close()
	tt.Frame()

	val, _ := a.filterSourcesValue(zh, &a.filterDraft)
	if err := tt.Click(zh.FilterOpenRow(zh.LibrarySource(), val)); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)

	if !tt.HasText("s-orphan") {
		t.Fatalf("Orphaned selected source should be visible so the user can clear it; texts: %q", tt.Texts())
	}
	metaBefore := a.filterMeta.rebuilds
	rowsBefore := a.filterMeta.sourceRowRebuilds
	if rowsBefore != 1 {
		t.Fatalf("Expected 1 initial source row build, got %d", rowsBefore)
	}

	// Toggling a present source updates selection without rebuilding rows or metadata.
	if err := tt.Click("图源 1"); err != nil {
		t.Fatal(err)
	}
	if !a.filterDraft.hasSource("s1") {
		t.Fatalf("Expected s1 to be selected after click; sources=%q", a.filterDraft.sources)
	}
	if err := tt.Click("图源 1"); err != nil {
		t.Fatal(err)
	}
	if a.filterDraft.hasSource("s1") {
		t.Fatalf("Expected s1 to be deselected after second click; sources=%q", a.filterDraft.sources)
	}
	for i := 0; i < 5; i++ {
		touch()
		tt.Frame()
	}
	if a.filterMeta.rebuilds != metaBefore {
		t.Fatalf("Toggling present source and ticking epoch rebuilt metadata %d times, want 0", a.filterMeta.rebuilds-metaBefore)
	}
	if a.filterMeta.sourceRowRebuilds != rowsBefore {
		t.Fatalf("Toggling present source rebuilt source rows %d times, want 0", a.filterMeta.sourceRowRebuilds-rowsBefore)
	}

	// Clearing the orphaned source removes its row cleanly.
	if err := tt.Click("s-orphan"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.filterDraft.hasSource("s-orphan") || tt.HasText("s-orphan") {
		t.Fatalf("Clearing orphaned source should remove it from selection and UI; sources=%q texts=%q", a.filterDraft.sources, tt.Texts())
	}
}

func TestShelfFilterSemanticsAcrossShelves(t *testing.T) {
	m1 := &manga{id: 1, title: "作品1", search: "作品1", genre: []string{"标签2", "标签10"}, source: "s2", sourceName: "图源 10", shelved: true}
	m2 := &manga{id: 2, title: "作品2", search: "作品2", genre: []string{"标签2", "标签1"}, source: "s1", sourceName: "图源 2"}
	m3 := &manga{id: 3, title: "作品3", search: "作品3", genre: []string{"标签1"}, source: "s1", sourceName: "图源 2"}
	stray := &manga{id: 99, title: "稍后作品", search: "稍后作品", genre: []string{"稍后标签"}, source: "s9", sourceName: "图源 9"}

	a := &app{
		cfg:        &config{},
		shelf:      shelf{},
		mangas:     []*manga{m1, m2, m3},
		strays:     map[int]*manga{99: stray},
		libraryRev: 1,
	}
	a.marks.user = new(1)
	a.marks.loads = map[string]*markLoad{
		marks.Favorite: {ok: true},
		marks.Later:    {ok: true},
	}
	a.marks.values = map[string]string{
		marks.Key(marks.Favorite, 1): "1",
		marks.Key(marks.Later, 99):   "1",
	}
	a.marks.rev = 1
	a.laterList.items = []*manga{stray}
	a.indexTags()
	stray.filterTags = marks.FilterTags(stray.genre, marks.TagEdit{})

	// Library shelf: check naturalCompare ordering on tags and sources, plus missing selected tag/source.
	wantTags := []marks.TagCount{{Name: "标签1", Count: 2}, {Name: "标签2", Count: 2}, {Name: "标签10", Count: 1}}
	if got := a.shelfFilterMeta().tags; !slices.Equal(got, wantTags) {
		t.Fatalf("Library shelfTags = %+v, want %+v", got, wantTags)
	}
	wantSources := [][2]string{{"s1", "图源 2"}, {"s2", "图源 10"}}
	if got := a.shelfFilterMeta().sources; !slices.Equal(got, wantSources) {
		t.Fatalf("Library shelfSources = %+v, want %+v", got, wantSources)
	}

	var f shelfFilter
	f.cycleTag("标签2")
	f.cycleTag("已删标签")
	f.toggleSource("s1")
	f.toggleSource("s-missing")
	tagList := a.filterTagList(&f)
	if len(tagList) != 4 || tagList[3].Name != "已删标签" || tagList[3].Count != 0 {
		t.Fatalf("filterTagList should append missing selected tag at end; got %+v", tagList)
	}
	if val, on := a.filterTagsValue(zh, &f); !on || val != "标签2"+zh.FilterValueSeparator()+"已删标签" {
		t.Fatalf("filterTagsValue = (%q, %v)", val, on)
	}
	srcList := a.filterSourceList(&f)
	if len(srcList) != 3 || srcList[2][0] != "s-missing" {
		t.Fatalf("filterSourceList should append missing selected source at end; got %+v", srcList)
	}

	// Favorites shelf.
	a.shelf.key = shelfKey{kind: shelfFavorite}
	if got := a.shelfFilterMeta().tags; len(got) != 2 || got[0].Name != "标签2" || got[1].Name != "标签10" {
		t.Fatalf("Favorites shelfTags = %+v", got)
	}

	// Read Later shelf (includes stray outside library).
	a.shelf.key = shelfKey{kind: shelfLater}
	if got := a.shelfFilterMeta().tags; len(got) != 1 || got[0].Name != "稍后标签" {
		t.Fatalf("Read Later shelfTags = %+v", got)
	}

	// Grouped work shelf.
	a.shelf.key = allShelves
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{
		Work:  backend.Work{ID: 7, PrimaryMangaID: 10, MangaIDs: []int{1, 2, 10}},
		Manga: backend.Manga{ID: 10, Title: "合并作品", SourceID: "s10", SourceName: "首选图源", Genre: []string{"合并标签"}},
	}}})
	a.indexTags()
	a.libraryRev++
	if got := a.shelfFilterMeta().sources; len(got) != 2 || got[0][0] != "s1" || got[1][0] != "s10" {
		t.Fatalf("Grouped work shelfSources = %+v", got)
	}
	// Verify Apply count matches shelf.apply count on grouped work shelf.
	a.filterDraft = shelfFilter{}
	a.filterDraft.cycleTag("合并标签")
	tt := newTester(a.filterPanel)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText(zh.LibraryFilterApply(1)) {
		t.Fatalf("Expected Apply(1) on grouped work shelf; texts: %q", tt.Texts())
	}
}

func TestShelfFilterMetaInvalidatesOnNSFWKnownChange(t *testing.T) {
	a := &app{
		cfg:           &config{},
		shelf:         shelf{},
		libraryRev:    1,
		libraryLoaded: true,
		libraryStale:  true,
		mangas: []*manga{
			{id: 1, title: "作品1", source: "s1", sourceName: "图源 1"},
		},
	}
	a.marks.user = new(1)
	a.marks.personal.ready = true
	a.marks.loads = map[string]*markLoad{
		marks.NSFW: {ok: true},
	}
	a.marks.values = map[string]string{
		marks.PersonalKey(marks.NSFW, 1): "1",
	}
	a.marks.rev = 1

	tt := newTester(a.filterPanel)
	defer tt.Close()
	tt.Frame()

	if a.nsfwKnown() {
		t.Fatal("Expected nsfwKnown() == false while libraryStale == true")
	}
	if tt.HasText(zh.LibraryFilterNSFW()) {
		t.Fatalf("18+ chip should be hidden while nsfwKnown() is false; texts: %q", tt.Texts())
	}

	// Snapshot becomes fresh without changing libraryRev or marks.rev.
	rebuildsBefore := a.filterMeta.rebuilds
	a.libraryStale = false
	touch()
	tt.Frame()

	if !a.nsfwKnown() {
		t.Fatal("Expected nsfwKnown() == true after clearing libraryStale")
	}
	if a.filterMeta.rebuilds != rebuildsBefore+1 {
		t.Fatalf("Expected nsfwKnown change to invalidate shelfFilterMeta cache (rebuilds %d -> %d), got %d", rebuildsBefore, rebuildsBefore+1, a.filterMeta.rebuilds)
	}
	if !tt.HasText(zh.LibraryFilterNSFW()) {
		t.Fatalf("18+ chip should appear once nsfwKnown() becomes true; texts: %q", tt.Texts())
	}

	// Reverting libraryStale back to true should hide the 18+ chip again.
	a.libraryStale = true
	touch()
	tt.Frame()
	if tt.HasText(zh.LibraryFilterNSFW()) {
		t.Fatalf("18+ chip should hide again when nsfwKnown() returns to false; texts: %q", tt.Texts())
	}
}

func TestShelfFilterOrphanSourceUpdatesWhenAsyncLabelsLoad(t *testing.T) {
	a := &app{
		cfg:        &config{},
		shelf:      shelf{},
		libraryRev: 1,
		mangas: []*manga{
			{id: 1, title: "作品1", source: "s1", sourceName: "图源 1"},
			{id: 2, title: "作品2", source: "s2", sourceName: "图源 2"},
		},
	}
	a.filterDraft.toggleSource("s-browse")

	tt := newTester(a.filterPanel)
	defer tt.Close()
	tt.Frame()

	if val, on := a.filterSourcesValue(zh, &a.filterDraft); !on || val != "s-browse" {
		t.Fatalf("Initial filterSourcesValue = (%q, %v), want (%q, true)", val, on, "s-browse")
	}
	if err := tt.Click(zh.FilterOpenRow(zh.LibrarySource(), "s-browse")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("s-browse") {
		t.Fatalf("Expected raw source ID before browse sources load; texts: %q", tt.Texts())
	}

	// Async browse.sources load resolves the label without bumping libraryRev.
	a.browse = &browse{sources: []source{{id: "s-browse", name: "异步浏览图源"}}}
	touch()
	tt.Frame()

	if val, on := a.filterSourcesValue(zh, &a.filterDraft); !on || val != "异步浏览图源" {
		t.Fatalf("filterSourcesValue after browse.sources load = (%q, %v), want (%q, true)", val, on, "异步浏览图源")
	}
	if !tt.HasText("异步浏览图源") || tt.HasText("s-browse") {
		t.Fatalf("Sources sub-panel should replace raw ID with browse source name; texts: %q", tt.Texts())
	}

	// Async strays load should likewise update an orphaned selected source without bumping libraryRev.
	a.filterDraft.sources = ""
	a.filterDraft.toggleSource("s-stray")
	touch()
	tt.Frame()
	if !tt.HasText("s-stray") {
		t.Fatalf("Expected raw stray source ID before strays load; texts: %q", tt.Texts())
	}

	a.strays = map[int]*manga{99: {id: 99, source: "s-stray", sourceName: "异步游离图源"}}
	touch()
	tt.Frame()

	if val, on := a.filterSourcesValue(zh, &a.filterDraft); !on || val != "异步游离图源" {
		t.Fatalf("filterSourcesValue after strays load = (%q, %v), want (%q, true)", val, on, "异步游离图源")
	}
	if !tt.HasText("异步游离图源") || tt.HasText("s-stray") {
		t.Fatalf("Sources sub-panel should replace raw ID with stray source name; texts: %q", tt.Texts())
	}
}

// The bar names its actions whenever the names fit, not only when it is near its widest.
func TestPickBarNamesActionsThatFit(t *testing.T) {
	h := shelfHarness(t)
	// Wide enough for all six names, yet short of the bar's full width.
	h.tt.Resize(1280, 720)
	h.until("marks", func() bool { return h.a.marksReady(marks.NSFW) })
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 2")
	h.settle()
	b, ok := h.tt.AccessNamed(zh.LibraryRemoveFromLibrary())
	if !ok || b.Bounds.W <= 60 {
		t.Fatalf("remove action has no name on a bar with room for it: ok=%v width=%.1f", ok, b.Bounds.W)
	}
}

// The confirmation keeps its name on a compact bar, and must not push Exit off it.
func TestPickBarConfirmationKeepsExitOnTheBar(t *testing.T) {
	h := shelfHarness(t)
	h.until("marks", func() bool { return h.a.marksReady(marks.NSFW) })
	h.a.shell.locale = func() string { return "en" }
	h.tt.SetLocale("en")
	// The smallest window, with all six actions.
	h.tt.Resize(860, 480)
	h.settle()
	m := h.a.messages()
	h.click(m.LibraryMultiSelect())
	h.click("虚构作品 2")
	h.settle()
	if _, ok := h.tt.AccessNamed(m.LibrarySelectAll()); !ok {
		t.Fatal("Select all missing before asking to remove")
	}
	h.click(m.LibraryRemoveFromLibrary())
	h.settle()
	bar, ok := h.tt.AccessNamed(m.LibrarySelectionActions())
	exit, ok2 := h.tt.AccessNamed(m.LibraryExitSelection())
	confirm, ok3 := h.tt.AccessNamed(m.LibraryConfirmRemoveFromLibrary())
	if !ok || !ok2 || !ok3 {
		t.Fatalf("missing bar parts: bar=%v exit=%v confirm=%v", ok, ok2, ok3)
	}
	if exit.Bounds.W < barBtn || exit.Bounds.X+exit.Bounds.W > bar.Bounds.X+bar.Bounds.W {
		t.Errorf("exit button left the bar: exit %v, bar %v", exit.Bounds, bar.Bounds)
	}
	if confirm.Bounds.W <= 60 || confirm.Bounds.X+confirm.Bounds.W > exit.Bounds.X {
		t.Errorf("confirmation does not fit before exit: confirm %v, exit %v", confirm.Bounds, exit.Bounds)
	}
}
