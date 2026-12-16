package app

import (
	"testing"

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
		t.Errorf("还没开始读 = %v，应只有单来源的作品 4", mangaIDs(notStarted))
	}
	staleWorks := a.libraryWorks(false, func(_ *manga, w home.Work) bool { return home.Stale(w, now) })
	if len(staleWorks) != 0 {
		t.Errorf("好久没看 = %v，作品刚在来源 3 读过", mangaIDs(staleWorks))
	}
	all := a.libraryWorks(false, func(*manga, home.Work) bool { return true })
	if len(all) != 2 || all[0] != readRecently || all[1] != single {
		t.Errorf("作品 = %v，多来源作品应只出一次，并以最近读的来源 3 为代表", mangaIDs(all))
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
		t.Errorf("还没开始读 = %v，应以有未读章节的来源 2 代表整部作品", mangaIDs(notStarted))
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
		t.Errorf("好久没看 = %v（按 %+v 判断），应以最近读的来源 2 代表、按整部的未读算入", mangaIDs(staleWorks), judged)
	}
}

// 一个来源早已读完，另一个来源只有同几话的未读副本：统一视图里这些话都读过了，不算还有未读。
func TestLibraryWorksStaleUsesUnifiedTally(t *testing.T) {
	a := nsfwWorkFixture()
	now := int64(1_800_000_000)
	finished := &manga{id: 1, read: now - 60*24*3600, everRead: true}
	copies := &manga{id: 2, unread: 5}
	a.mangas = []*manga{finished, copies}
	work := backend.Work{ID: 9, PrimaryMangaID: finished.id, MangaIDs: []int{1, 2}, Revision: 3}
	group := &backend.WorkMarkGroup{Work: work, Values: map[string]string{}}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group}}
	card := &manga{id: 1, work: &shelfWork{Work: work}}
	a.shelfWorks = map[int]*manga{1: card, 2: card}
	a.tallies = map[int64]workTally{9: {revision: 3, members: []int{1, 2}, marks: a.memberMarks(work.MangaIDs),
		count: shelfCount{unread: 0, total: 5, read: finished.read}}}

	if stale := a.libraryWorks(false, func(_ *manga, w home.Work) bool { return home.Stale(w, now) }); len(stale) != 0 {
		t.Errorf("好久没看 = %v，统一视图里没有未读，不该入选", mangaIDs(stale))
	}
	// 统一计数不可信（修订号变了）时仍按各来源的未读算
	a.shelfWorks[1].work.Revision = 4
	a.shelfWorks[2].work.Revision = 4
	if stale := a.libraryWorks(false, func(_ *manga, w home.Work) bool { return home.Stale(w, now) }); len(stale) != 1 {
		t.Errorf("好久没看 = %v，没有可信统一计数时应按来源的未读入选", mangaIDs(stale))
	}
}

func mangaIDs(ms []*manga) []int {
	ids := make([]int, len(ms))
	for i, m := range ms {
		ids[i] = m.id
	}
	return ids
}
