package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// Home treats multiple sources as one work: reading any source removes the work from Not started.
// For Haven't read in a while, use the most recently read source; an older read on another source does not qualify the work.
func TestLibraryWorksJudgesMultiSourceWorkAsWhole(t *testing.T) {
	a := nsfwWorkFixture()
	now := int64(1_800_000_000)
	stale := now - 60*24*3600
	fresh := now - 3600
	notRead := &manga{id: 1, unread: 5}
	readLongAgo := &manga{id: 2, unread: 3, read: stale}
	readRecently := &manga{id: 3, unread: 2, read: fresh}
	single := &manga{id: 4, unread: 4}
	a.mangas = []*manga{notRead, readLongAgo, readRecently, single}
	group := &backend.WorkMarkGroup{
		Work:   backend.Work{ID: 9, PrimaryMangaID: notRead.id, MangaIDs: []int{1, 2, 3}},
		Values: map[string]string{},
	}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group, 3: group}}

	notStarted := a.libraryWorks(showAllWorks, func(_ *manga, w home.Work) bool { return home.NotStarted(w) })
	if len(notStarted) != 1 || notStarted[0] != single {
		t.Errorf("Not Started = %v, want only single-source work 4", mangaIDs(notStarted))
	}
	staleWorks := a.libraryWorks(showAllWorks, func(_ *manga, w home.Work) bool { return home.Stale(w, now) })
	if len(staleWorks) != 0 {
		t.Errorf("Not Read in a While = %v; the work was just read on source 3", mangaIDs(staleWorks))
	}
	all := a.libraryWorks(showAllWorks, func(*manga, home.Work) bool { return true })
	if len(all) != 2 || all[0] != readRecently || all[1] != single {
		t.Errorf("Works = %v; the multi-source work should appear once, represented by the last-read source 3", mangaIDs(all))
	}
}

// If neither source has been read and the first has no chapters, another source's unread chapters still qualify the work for Not started.
func TestLibraryWorksNotStartedSkipsEmptySource(t *testing.T) {
	a := nsfwWorkFixture()
	empty := &manga{id: 1}
	withChapters := &manga{id: 2, unread: 6}
	a.mangas = []*manga{empty, withChapters}
	group := &backend.WorkMarkGroup{
		Work:   backend.Work{ID: 9, PrimaryMangaID: empty.id, MangaIDs: []int{1, 2}},
		Values: map[string]string{},
	}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group}}

	notStarted := a.libraryWorks(showAllWorks, func(_ *manga, w home.Work) bool { return home.NotStarted(w) })
	if len(notStarted) != 1 || notStarted[0] != withChapters {
		t.Errorf("Not Started = %v, want source 2 to represent the work because it has unread chapters", mangaIDs(notStarted))
	}
}

// A multi-source work can still qualify for Haven't read in a while if its most recently read source is finished but an older source has unread chapters.
// Use the latest reading time across sources and unread status across the whole work.
func TestLibraryWorksStaleCountsUnreadAcrossSources(t *testing.T) {
	a := nsfwWorkFixture()
	now := int64(1_800_000_000)
	older := &manga{id: 1, unread: 4, read: now - 90*24*3600}
	finished := &manga{id: 2, read: now - 60*24*3600, everRead: true}
	a.mangas = []*manga{older, finished}
	group := &backend.WorkMarkGroup{
		Work:   backend.Work{ID: 9, PrimaryMangaID: older.id, MangaIDs: []int{1, 2}},
		Values: map[string]string{},
	}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group}}

	var judged home.Work
	staleWorks := a.libraryWorks(showAllWorks, func(_ *manga, w home.Work) bool { judged = w; return home.Stale(w, now) })
	if len(staleWorks) != 1 || staleWorks[0] != finished || judged.LastReadAt != finished.read {
		t.Errorf("Not Read in a While = %v (calculated from %+v), want source 2 to represent the work and unread chapters across the whole work to qualify it", mangaIDs(staleWorks), judged)
	}
}

func mangaIDs(ms []*manga) []int {
	ids := make([]int, len(ms))
	for i, m := range ms {
		ids[i] = m.id
	}
	return ids
}

// Even without personal groups, treat sources grouped by a server library work card as one work on Home.
// Once one source has been started, the unread source no longer qualifies for Not started.
func TestLibraryWorksGroupByShelfWithoutWorkMarks(t *testing.T) {
	a := nsfwWorkFixture()
	now := int64(1_800_000_000)
	started := &manga{id: 1, unread: 3, read: now - 3600, everRead: true}
	unread := &manga{id: 2, unread: 5}
	a.mangas = []*manga{started, unread}
	card := &manga{id: 1, work: &shelfWork{Work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}}
	a.shelfWorks = map[int]*manga{1: card, 2: card}

	notStarted := a.libraryWorks(showAllWorks, func(_ *manga, w home.Work) bool { return home.NotStarted(w) })
	if len(notStarted) != 0 {
		t.Errorf("Not Started = %v; the work was started on source 1", mangaIDs(notStarted))
	}
	all := a.libraryWorks(showAllWorks, func(*manga, home.Work) bool { return true })
	if len(all) != 1 || all[0] != started {
		t.Errorf("Works = %v, want one entry for the library work card", mangaIDs(all))
	}
}

// Shelving the only source that was read does not return the work to Not started when an unread source remains.
func TestLibraryWorksShelvedSourceKeepsStarted(t *testing.T) {
	a := nsfwWorkFixture()
	read := &manga{id: 1, read: 1_700_000_000, everRead: true, shelved: true}
	unread := &manga{id: 2, unread: 5}
	a.mangas = []*manga{read, unread}
	group := &backend.WorkMarkGroup{
		Work:   backend.Work{ID: 9, PrimaryMangaID: read.id, MangaIDs: []int{1, 2}},
		Values: map[string]string{},
	}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group}}

	notStarted := a.libraryWorks(showAllWorks, func(_ *manga, w home.Work) bool { return home.NotStarted(w) })
	if len(notStarted) != 0 {
		t.Errorf("Not Started = %v; the work was read on shelved source 1", mangaIDs(notStarted))
	}
	all := a.libraryWorks(showAllWorks, func(*manga, home.Work) bool { return true })
	if len(all) != 1 || all[0] != unread {
		t.Errorf("Works = %v; the shelved source should not be selected", mangaIDs(all))
	}
}

// If the recently finished source was shelved, older unread chapters on a non-shelved source do not make the work qualify for Haven't read in a while.
func TestLibraryWorksShelvedRecentReadNotStale(t *testing.T) {
	a := nsfwWorkFixture()
	now := int64(1_800_000_000)
	recent := &manga{id: 1, read: now - 3600, everRead: true, shelved: true}
	old := &manga{id: 2, unread: 4, read: now - 90*24*3600, everRead: true}
	a.mangas = []*manga{recent, old}
	group := &backend.WorkMarkGroup{
		Work:   backend.Work{ID: 9, PrimaryMangaID: old.id, MangaIDs: []int{1, 2}},
		Values: map[string]string{},
	}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group}}

	staleWorks := a.libraryWorks(showAllWorks, func(_ *manga, w home.Work) bool { return home.Stale(w, now) })
	if len(staleWorks) != 0 {
		t.Errorf("Not Read in a While = %v; the work was just read on shelved source 1", mangaIDs(staleWorks))
	}
}

func TestStaleTilesUseShelvedReadTime(t *testing.T) {
	a := nsfwWorkFixture()
	a.now = time.Unix(1_800_000_000, 0)
	const age = 30 * 24 * 3600
	target := &manga{id: 2, unread: 4}
	a.mangas = []*manga{
		{id: 3, unread: 1, read: a.now.Unix() - 2*age},
		{id: 1, shelved: true, read: a.now.Unix() - age},
		target,
	}
	group := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: 2, MangaIDs: []int{1, 2}}}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group}}
	tiles := a.staleTiles(&homePage{}, 1)
	msgs := a.messages()
	want := msgs.HomeNotOpenedFor(homeElapsed(msgs, age))
	if len(tiles) != 1 || tiles[0].m != target || tiles[0].sub != want {
		t.Fatalf("First entry in Not Read in a While = %+v, want it to open source 2 and show %q", tiles, want)
	}
}

func TestHomeRandomCandidatesFollowProgressAndVisibility(t *testing.T) {
	a, p := homeLibraryApp(6), &homePage{}
	p.library = func() workGroups { return a.homeWorkGroups(p) }
	check := func(want ...int) {
		t.Helper()
		if got := mangaIDs(a.randomWorks(p)); !slices.Equal(got, want) {
			t.Fatalf("random candidates %v, want %v", got, want)
		}
	}
	check(2, 4, 6)
	p.batch++
	check(2, 4, 6)
	a.mangas[3].everRead = true
	a.libraryRev++
	check(2, 6)
	a.marks.values[marks.NSFWMangaKey(2)] = "1"
	a.marks.rev++
	check(6)
	a.nsfwRevealed = true
	check(2, 6)
	a.nsfwRevealed = false
	delete(a.marks.cached, marks.NSFW)
	a.marks.loads[marks.NSFW].ok = false
	check()
	a.marks.loads[marks.NSFW].ok = true
	check(6)
}

func TestStaleTilesKeepLibraryOrderAndRecheckEligibility(t *testing.T) {
	a, p := homeLibraryApp(9), &homePage{}
	// The first two works become stale a second apart. Other stale works tie.
	cut := a.now.AddDate(0, 0, -home.StaleDays).Unix()
	a.mangas[0].read, a.mangas[2].read = cut, cut-1
	a.mangas[4].read, a.mangas[6].read, a.mangas[8].read = cut-2, cut-2, cut-2
	p.library = func() workGroups { return a.homeWorkGroups(p) }
	check := func(want ...int) {
		t.Helper()
		var got []int
		for _, tile := range a.staleTiles(p, len(want)) {
			got = append(got, tile.m.id)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("stale works %v, want %v", got, want)
		}
	}
	check(3, 5, 7)
	p.reads = []homeRead{{Reading: home.Reading{Read: home.Read{Manga: 3}}}}
	check(5, 7, 9)
	a.now = a.now.Add(time.Second)
	check(1, 5, 7)
	a.mangas[4].readHiddenAt = cut
	a.libraryRev++
	check(1, 7, 9)
}

func TestStaleTilesOnlyAllocateForVisiblePicks(t *testing.T) {
	allocs := func(works int) float64 {
		a, p := homeLibraryApp(works), &homePage{}
		p.library = func() workGroups { return a.homeWorkGroups(p) }
		if len(a.staleTiles(p, 6)) != 6 {
			t.Fatal("missing stale works")
		}
		return testing.AllocsPerRun(5, func() { a.staleTiles(p, 6) })
	}
	if small, large := allocs(100), allocs(5000); large-small > 5 {
		t.Errorf("selecting six stale works allocated %.0f more times for a larger library", large-small)
	}
}

func homeLaterFixture(n int) *app {
	a := homeLibraryApp(n)
	a.marks.loads[marks.Later] = &markLoad{ok: true}
	times := make(map[int]int64, n)
	for i, m := range a.mangas {
		times[m.id] = a.now.Unix() - int64((i*997)%n)*3600
	}
	a.marks.times = map[string]map[int]int64{marks.Later: times}
	a.marks.timesRev = a.marks.rev
	a.laterList.items = a.mangas
	return a
}

func TestHomeLaterTilesKeepTotalAndOrder(t *testing.T) {
	a := homeLaterFixture(8)
	a.marks.values[marks.NSFWMangaKey(1)] = "1"
	a.marks.rev++
	a.marks.timesRev = a.marks.rev
	times := a.marks.times[marks.Later]
	times[1] = a.now.Unix()
	times[2], times[4], times[5] = times[6], times[6], times[6]
	// Ordered by most recent first. The equally recent items keep list order.
	times[3] = a.now.Unix() - 1
	for _, id := range []int{7, 8} {
		times[id] = times[6] - 1
	}
	tiles, count := a.laterTiles(3)
	var got []int
	for _, tile := range tiles {
		got = append(got, tile.m.id)
	}
	if count != 7 || !slices.Equal(got, []int{3, 2, 4}) {
		t.Fatalf("showed %v out of %d, want [3 2 4] out of 7", got, count)
	}
	if got := mangaIDs(a.laterList.items); !slices.Equal(got, []int{1, 2, 3, 4, 5, 6, 7, 8}) {
		t.Fatalf("changed the source list: %v", got)
	}
}

func BenchmarkHomeLaterBlock(b *testing.B) {
	for _, n := range []int{5, 50, 1500, 5000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			a, p := homeLaterFixture(n), &homePage{}
			if _, ok := a.laterBlock(p, 880); !ok || len(a.laterItems()) != n {
				b.Fatal("missing Read Later titles")
			}
			b.ReportAllocs()
			for b.Loop() {
				a.laterBlock(p, 880)
			}
		})
	}
}

// homeLibraryApp has works that qualify for Not started and for Haven't read in a while, and hides NSFW from Home.
func homeLibraryApp(works int) *app {
	a := nsfwWorkFixture()
	a.now = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	a.marks.personal.ready = true
	for i := range works {
		m := &manga{id: i + 1, title: fmt.Sprintf("虚构作品 %d", i), categories: []int{1}, source: "1", sourceName: "虚构图源", unread: 3, total: 10}
		if i%2 == 0 {
			m.read, m.everRead = a.now.AddDate(0, 0, -60-i%30).Unix(), true
		}
		a.mangas = append(a.mangas, m)
	}
	a.libraryRev++
	return a
}

// Home lays out its cards again on every touch. With unchanged groups and
// the same number of tiles, it shouldn't rebuild a growing list of candidates.
func TestHomeCardsDoNotAllocatePerWork(t *testing.T) {
	allocs := func(works int) float64 {
		a, p := homeLibraryApp(works), &homePage{seed: "s"}
		cards, _, _ := a.homeCards(p, 1200)
		shown := map[string]bool{}
		for _, k := range cards {
			shown[k.mod.id] = true
		}
		if !shown["stale"] || !shown["random"] || !a.nsfwHides() || a.homeHidePending() {
			t.Fatalf("the library is not on Home as expected: %v", shown)
		}
		return testing.AllocsPerRun(5, func() { a.homeCards(p, 1200) })
	}
	if few, many := allocs(100), allocs(5000); many-few > 5 {
		t.Errorf("4900 more works cost %.0f more allocations", many-few)
	}
}

func BenchmarkHomeCards(b *testing.B) {
	for _, tc := range []struct{ works, batch int }{{200, 0}, {1500, 0}, {5000, 0}, {5000, 10}} {
		name := fmt.Sprintf("%dworks", tc.works)
		if tc.batch != 0 {
			name += fmt.Sprintf("_batch%d", tc.batch)
		}
		b.Run(name, func(b *testing.B) {
			a, p := homeLibraryApp(tc.works), &homePage{seed: "s", batch: tc.batch}
			a.homeCards(p, 1200)
			b.ReportAllocs()
			for b.Loop() {
				a.homeCards(p, 1200)
			}
		})
	}
}
