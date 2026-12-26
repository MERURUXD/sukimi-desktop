package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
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

// Home lays out its cards again on every touch, so a larger library must not cost an allocation per work.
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
	if few, many := allocs(200), allocs(2000); many-few > 200 {
		t.Errorf("1800 more works cost %.0f more allocations", many-few)
	}
}

func BenchmarkHomeCards(b *testing.B) {
	for _, works := range []int{200, 1500} {
		b.Run(fmt.Sprintf("%dworks", works), func(b *testing.B) {
			a, p := homeLibraryApp(works), &homePage{seed: "s"}
			b.ReportAllocs()
			for b.Loop() {
				a.homeCards(p, 1200)
			}
		})
	}
}
