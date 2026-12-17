package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
)

// 多来源作品在首页按整部算：一个来源读过，就不算「还没开始读」；
// 「好久没看」也按最近读过的来源算，不因另一个来源读得早就列进去。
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

	notStarted := a.libraryWorks(false, func(_ *manga, w home.Work) bool { return home.NotStarted(w) })
	if len(notStarted) != 1 || notStarted[0] != single {
		t.Errorf("Not Started = %v, want only single-source work 4", mangaIDs(notStarted))
	}
	staleWorks := a.libraryWorks(false, func(_ *manga, w home.Work) bool { return home.Stale(w, now) })
	if len(staleWorks) != 0 {
		t.Errorf("Not Read in a While = %v; the work was just read on source 3", mangaIDs(staleWorks))
	}
	all := a.libraryWorks(false, func(*manga, home.Work) bool { return true })
	if len(all) != 2 || all[0] != readRecently || all[1] != single {
		t.Errorf("Works = %v; the multi-source work should appear once, represented by the last-read source 3", mangaIDs(all))
	}
}

// 多来源作品都没读过时，排在前面的来源没有章节，也要按另一个有未读章节的来源算「还没开始读」。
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

	notStarted := a.libraryWorks(false, func(_ *manga, w home.Work) bool { return home.NotStarted(w) })
	if len(notStarted) != 1 || notStarted[0] != withChapters {
		t.Errorf("Not Started = %v, want source 2 to represent the work because it has unread chapters", mangaIDs(notStarted))
	}
}

// 多来源作品最近读的来源已经读完、读得早的来源还有未读时，整部仍算「好久没看」：
// 阅读时间按最近读的来源算，有没有未读按整部算。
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
	staleWorks := a.libraryWorks(false, func(_ *manga, w home.Work) bool { judged = w; return home.Stale(w, now) })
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

// 服务端没有个人分组、只有书库作品卡时，首页也按作品卡把几个来源算成一部：
// 一个来源已经开始读，另一个没读的来源不再进「还没开始读」。
func TestLibraryWorksGroupByShelfWithoutWorkMarks(t *testing.T) {
	a := nsfwWorkFixture()
	now := int64(1_800_000_000)
	started := &manga{id: 1, unread: 3, read: now - 3600, everRead: true}
	unread := &manga{id: 2, unread: 5}
	a.mangas = []*manga{started, unread}
	card := &manga{id: 1, work: &shelfWork{Work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}}
	a.shelfWorks = map[int]*manga{1: card, 2: card}

	notStarted := a.libraryWorks(false, func(_ *manga, w home.Work) bool { return home.NotStarted(w) })
	if len(notStarted) != 0 {
		t.Errorf("Not Started = %v; the work was started on source 1", mangaIDs(notStarted))
	}
	all := a.libraryWorks(false, func(*manga, home.Work) bool { return true })
	if len(all) != 1 || all[0] != started {
		t.Errorf("Works = %v, want one entry for the library work card", mangaIDs(all))
	}
}

// 搁置了唯一读过的来源、另一个没读的来源还留着时，作品已经开始读了，不进「还没开始读」。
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

	notStarted := a.libraryWorks(false, func(_ *manga, w home.Work) bool { return home.NotStarted(w) })
	if len(notStarted) != 0 {
		t.Errorf("Not Started = %v; the work was read on shelved source 1", mangaIDs(notStarted))
	}
	all := a.libraryWorks(false, func(*manga, home.Work) bool { return true })
	if len(all) != 1 || all[0] != unread {
		t.Errorf("Works = %v; the shelved source should not be selected", mangaIDs(all))
	}
}

// 最近在搁置的来源上读完、没搁置的来源读得早还有未读时，作品不算「好久没看」。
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

	staleWorks := a.libraryWorks(false, func(_ *manga, w home.Work) bool { return home.Stale(w, now) })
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
