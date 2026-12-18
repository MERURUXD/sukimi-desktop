package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
)

// Reading one linked work through two sources counts as one title for weekly totals and Most Read.
func TestHomeStatsCountsMultiSourceWorkOnce(t *testing.T) {
	a := nsfwWorkFixture()
	a.now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	group := &backend.WorkMarkGroup{
		Work:   backend.Work{ID: 9, PrimaryMangaID: 2, MangaIDs: []int{1, 2}},
		Values: map[string]string{},
	}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group}}
	at := a.now.Add(-time.Hour).Unix()
	p := &homePage{}
	for i, id := range []int{1, 2, 2, 3} {
		p.stats.reads = append(p.stats.reads, statRead{StatRead: home.StatRead{Manga: id, At: at - int64(i), Read: true}})
	}
	p.stats.rev++
	sum := a.homeStatsSum(p)
	if !slices.Equal(sum.WeekWorks, []int{1, 3}) || sum.TopWorks != 2 {
		t.Fatalf("This week's titles %v; %d most-read entries. Want the multi-source work represented by its most recently read source, source 1, and title 3", sum.WeekWorks, sum.TopWorks)
	}
	if top := sum.Top[0]; top.Manga != 1 || top.N != 3 {
		t.Errorf("Most read = %+v, want three chapters of the multi-source work", top)
	}
	if sum.WeekDone != 4 {
		t.Errorf("Finished %d chapters this week, want 4", sum.WeekDone)
	}

	// After unlinking, personal groups update before the library loses its stale work card.
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{
		Work: group.Work, Manga: backend.Manga{ID: 2, Title: "来源二"},
	}}})
	if a.shelfWorks[2] == nil {
		t.Fatal("Could not create the old work card")
	}
	a.marks.personal.groups = nil
	a.marks.rev++
	if sum := a.homeStatsSum(p); len(sum.WeekWorks) != 3 {
		t.Errorf("This week's titles after separating the sources: %v; want three titles counted by source", sum.WeekWorks)
	}
}

// With only library work cards and no personal groups from the server, the cards still group multi-source works into one.
// A library revision changing the group triggers recomputation.
func TestHomeStatsGroupsByShelfWorksWithoutWorkMarks(t *testing.T) {
	a := nsfwWorkFixture()
	a.now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	a.mangas = []*manga{{id: 2, title: "来源二"}, {id: 3, title: "作品三"}}
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{
		Work:  backend.Work{ID: 9, Revision: 1, PrimaryMangaID: 2, MangaIDs: []int{1, 2}},
		Manga: backend.Manga{ID: 2, Title: "来源二"},
	}}})
	at := a.now.Add(-time.Hour).Unix()
	p := &homePage{}
	for i, id := range []int{2, 1, 3} {
		p.stats.reads = append(p.stats.reads, statRead{StatRead: home.StatRead{Manga: id, At: at - int64(i), Read: true}})
	}
	p.stats.rev++
	if sum := a.homeStatsSum(p); !slices.Equal(sum.WeekWorks, []int{2, 3}) {
		t.Fatalf("This week's titles %v; want sources 1 and 2 counted as one work based on the library work card", sum.WeekWorks)
	}

	a.acceptShelfWorks(backend.WorkLibrary{})
	a.libraryRev++
	if sum := a.homeStatsSum(p); len(sum.WeekWorks) != 3 {
		t.Errorf("This week's titles after splitting the work card: %v; want three titles counted by source", sum.WeekWorks)
	}
}

// If the last-read source is outside the library and lacks a title and cover, represent the work with another source from the library so it stays visible.
func TestHomeStatsRepresentsWorkByLibraryMember(t *testing.T) {
	a := nsfwWorkFixture()
	a.now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	inLibrary := &manga{id: 2, title: "收藏的来源"}
	a.mangas = []*manga{inLibrary}
	group := &backend.WorkMarkGroup{
		Work:   backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}},
		Values: map[string]string{},
	}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group}}
	at := a.now.Add(-time.Hour).Unix()
	p := &homePage{}
	for i, id := range []int{1, 1, 2} {
		p.stats.reads = append(p.stats.reads, statRead{StatRead: home.StatRead{Manga: id, At: at - int64(i), Read: true}})
	}
	p.stats.rev++
	sum := a.homeStatsSum(p)
	if !slices.Equal(sum.WeekWorks, []int{2}) || sum.Top[0].Manga != 2 || sum.Top[0].N != 3 {
		t.Fatalf("This week's titles %v, most read %+v; want library source 2 to represent all three chapters of the work", sum.WeekWorks, sum.Top)
	}
	if got, _ := a.statWorks(sum.WeekWorks, func(id int) []int { return sum.WeekSources[id] }, 4); len(got) != 1 || got[0] != inLibrary {
		t.Errorf("Title displayed on home page = %v, want library source 2", got)
	}
}

// A library revision alone, such as a progress write, does not recompute the year summary if grouping and representative members are unchanged.
func TestHomeStatsSkipsResummarizeOnLibraryOnlyChange(t *testing.T) {
	a := nsfwWorkFixture()
	a.now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	a.mangas = []*manga{{id: 1}, {id: 2}}
	at := a.now.Add(-time.Hour).Unix()
	p := &homePage{}
	for i, id := range []int{1, 2} {
		p.stats.reads = append(p.stats.reads, statRead{StatRead: home.StatRead{Manga: id, At: at - int64(i), Read: true}})
	}
	p.stats.rev++
	a.homeStatsSum(p)
	// Seed a value the summary could not produce so recomputation would overwrite it.
	p.stats.sum.TopWorks = -1
	a.libraryRev++
	if sum := a.homeStatsSum(p); sum.TopWorks != -1 {
		t.Fatalf("Only the library revision changed, but the summary was recomputed (%d most-read titles)", sum.TopWorks)
	}
	// A real change in grouping triggers recomputation.
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{
		Work: backend.Work{ID: 9, Revision: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Manga: backend.Manga{ID: 1},
	}}})
	a.libraryRev++
	if sum := a.homeStatsSum(p); sum.TopWorks != 1 {
		t.Errorf("Combining two sources in a work card gave %d most-read titles, want 1", sum.TopWorks)
	}
}

// If the representative is hidden (for example only it is marked sensitive), use another source read within the same period.
// Do not use a source unread in that period to reveal reading on the hidden source; if no eligible source remains, the work stays hidden.
func TestHomeStatsShowsAnotherMemberWhenRepresentativeHidden(t *testing.T) {
	a := nsfwWorkFixture()
	a.now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	a.mangas = []*manga{{id: 1, title: "来源一"}, {id: 2, title: "来源二"}}
	group := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Values: map[string]string{}}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group}}
	hidden := func(m *manga) bool { return m.id != 1 }
	// Use statWorks with hidden items classified by hidden.
	shownAll := func(ids []int, sources func(int) []int) (out []int, reps []int) {
		for _, id := range ids {
			if m := a.statShown(id, sources(id), hidden); m != nil {
				out, reps = append(out, m.id), append(reps, id)
			}
		}
		return out, reps
	}
	summarize := func(at2 time.Time) home.Stats {
		p := &homePage{}
		p.stats.reads = []statRead{
			{StatRead: home.StatRead{Manga: 1, At: a.now.Add(-time.Hour).Unix(), Read: true}},
			{StatRead: home.StatRead{Manga: 2, At: at2.Unix(), Read: true}},
		}
		p.stats.rev++
		return a.homeStatsSum(p)
	}
	// Both sources were read this week. If representative 1 is hidden, use source 2.
	sum := summarize(a.now.Add(-2 * time.Hour))
	rep := sum.WeekWorks[0]
	week := func(id int) []int { return sum.WeekSources[id] }
	if got, reps := shownAll(sum.WeekWorks, week); len(got) != 1 || got[0] != 2 || reps[0] != rep {
		t.Fatalf("Hiding representative %d showed %v (counted as %v); want source 2 of the same work", rep, got, reps)
	}
	if top := sum.Top[0]; a.statShown(top.Manga, top.Sources, hidden) == nil {
		t.Errorf("Both sources were read; Most Read should show source 2 instead")
	}
	// Source 2 was read months ago. The week and trailing 30 days contain reads only on hidden source 1, so do not show it through source 2.
	sum = summarize(a.now.AddDate(0, -3, 0))
	if got, _ := shownAll(sum.WeekWorks, func(id int) []int { return sum.WeekSources[id] }); len(got) != 0 {
		t.Errorf("Only the hidden source was read this week, but %v was still shown", got)
	}
	if top := sum.Top[0]; a.statShown(top.Manga, top.Sources, hidden) != nil {
		t.Errorf("Only the hidden source was read in the past %d days, but Most Read still shows the work", home.TopDays)
	}
}

// After unlinking, use refreshed library cards rather than the old personal group while fresh membership is being fetched.
func TestHomeStatsIgnoresInvalidatedPersonalGroups(t *testing.T) {
	a := nsfwWorkFixture()
	a.now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	a.mangas = []*manga{{id: 1}, {id: 2}}
	group := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Values: map[string]string{}}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group}}
	at := a.now.Add(-time.Hour).Unix()
	p := &homePage{}
	for i, id := range []int{1, 2} {
		p.stats.reads = append(p.stats.reads, statRead{StatRead: home.StatRead{Manga: id, At: at - int64(i), Read: true}})
	}
	p.stats.rev++
	if sum := a.homeStatsSum(p); len(sum.WeekWorks) != 1 {
		t.Fatalf("This week's linked titles %v; want one work", sum.WeekWorks)
	}
	// Mirror reloadPersonalMembership: invalidate the old groups without discarding them, and reload the library.
	a.marks.personal.ready = false
	a.marks.rev++
	a.libraryRev++
	if sum := a.homeStatsSum(p); len(sum.WeekWorks) != 2 {
		t.Errorf("This week's titles after unlinking: %v; the invalidated personal group should no longer combine the two sources", sum.WeekWorks)
	}
}

// While personal groups are invalidated and being refreshed, entries outside the library have no work card. Keep grouping these entries by retained membership.
// This avoids splitting unaffected works by source and disagreeing with server-side time totals per work.
func TestStatsWorkKeyKeepsStaleGroupOutsideLibrary(t *testing.T) {
	a := nsfwWorkFixture()
	a.mangas = []*manga{{id: 1}}
	other := &backend.WorkMarkGroup{Work: backend.Work{ID: 7, PrimaryMangaID: 3, MangaIDs: []int{3, 4}}, Values: map[string]string{}}
	split := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Values: map[string]string{}}
	a.marks.personal = personalMarkState{groups: map[int]*backend.WorkMarkGroup{1: split, 2: split, 3: other, 4: other}}
	if k := a.statsWorkKey(3); k != 7 {
		t.Errorf("Non-library entry grouped under %d; want work 7 from the retained group", k)
	}
	if k := a.statsWorkKey(1); k != -1 {
		t.Errorf("Library entry not on the work card grouped under %d; should be ungrouped", k)
	}
}

// If a work is split while membership is invalidated, an out-of-library source can still resolve via retained membership, but its former library counterpart no longer belongs to it.
// Do not use that former counterpart for the split row's title, cover, or open target.
func TestStatsWorkMembersSkipDetachedLibrarySource(t *testing.T) {
	a := nsfwWorkFixture()
	a.mangas = []*manga{{id: 1}}
	split := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Values: map[string]string{}}
	a.marks.personal = personalMarkState{groups: map[int]*backend.WorkMarkGroup{1: split, 2: split}}
	if got := a.statsWorkMembers([]int{2}); !slices.Equal(got, []int{2}) {
		t.Errorf("Members for detached source 2 = %v; library source 1 no longer belongs to this work", got)
	}
	a.marks.personal.ready = true
	if got := a.statsWorkMembers([]int{2}); !slices.Equal(got, []int{2, 1}) {
		t.Errorf("Members when the group is available = %v, want [2 1]", got)
	}
}
