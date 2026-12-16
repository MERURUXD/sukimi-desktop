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

	notStarted := a.libraryWorks(false, func(m *manga) bool { return home.NotStarted(a.homeWork(nil, m)) })
	if len(notStarted) != 1 || notStarted[0] != single {
		t.Errorf("还没开始读 = %v，应只有单来源的作品 4", mangaIDs(notStarted))
	}
	staleWorks := a.libraryWorks(false, func(m *manga) bool { return home.Stale(a.homeWork(nil, m), now) })
	if len(staleWorks) != 0 {
		t.Errorf("好久没看 = %v，作品刚在来源 3 读过", mangaIDs(staleWorks))
	}
	all := a.libraryWorks(false, func(*manga) bool { return true })
	if len(all) != 2 || all[0] != readRecently || all[1] != single {
		t.Errorf("作品 = %v，多来源作品应只出一次，并以最近读的来源 3 为代表", mangaIDs(all))
	}
}

func mangaIDs(ms []*manga) []int {
	ids := make([]int, len(ms))
	for i, m := range ms {
		ids[i] = m.id
	}
	return ids
}
