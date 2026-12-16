package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
)

// 同一部多来源作品从两个来源读，统计里仍算一部：本周读过的部数和读得最多的作品不按来源拆开。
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
		t.Fatalf("本周作品 %v、读得最多 %d 部，应为多来源作品（以最近读的来源 1 代表）与作品 3 两部", sum.WeekWorks, sum.TopWorks)
	}
	if top := sum.Top[0]; top.Manga != 1 || top.N != 3 {
		t.Errorf("读得最多 = %+v，应为多来源作品的 3 话", top)
	}
	if sum.WeekDone != 4 {
		t.Errorf("本周读完 %d 话，应为 4", sum.WeekDone)
	}

	// 作品拆开后（标记修订号变了）重新按来源算
	a.marks.personal.groups = nil
	a.marks.rev++
	if sum := a.homeStatsSum(p); len(sum.WeekWorks) != 3 {
		t.Errorf("拆开后本周作品 %v，应按来源算三部", sum.WeekWorks)
	}
}

// 服务端还没有个人作品分组（只有书库的作品卡）时，统计同样按书库的作品卡把多来源作品算作一部；
// 书库分组变了（书库修订号变了）就重算。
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
		t.Fatalf("本周作品 %v，应按书库的作品卡把来源 1、2 算作一部", sum.WeekWorks)
	}

	a.acceptShelfWorks(backend.WorkLibrary{})
	a.libraryRev++
	if sum := a.homeStatsSum(p); len(sum.WeekWorks) != 3 {
		t.Errorf("作品卡拆开后本周作品 %v，应按来源算三部", sum.WeekWorks)
	}
}

// 多来源作品最近读的来源不在书库、也没取到书名封面时，用书库里的另一个来源代表，作品照样露出。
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
		t.Fatalf("本周作品 %v、读得最多 %+v，应以书库里的来源 2 代表整部作品的 3 话", sum.WeekWorks, sum.Top)
	}
	if got, _ := a.statWorks(sum.WeekWorks, 4); len(got) != 1 || got[0] != inLibrary {
		t.Errorf("首页露出的作品 = %v，应为书库里的来源 2", got)
	}
}

// 书库修订号变了而分组与代表成员没变（比如只是存了阅读进度）时，不重算一年的汇总。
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
	// 记一个汇总里不会出现的值：重算了就会被盖掉
	p.stats.sum.TopWorks = -1
	a.libraryRev++
	if sum := a.homeStatsSum(p); sum.TopWorks != -1 {
		t.Fatalf("只是书库修订号变了，汇总却重算了（读得最多 %d 部）", sum.TopWorks)
	}
	// 分组真的变了就重算
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{
		Work: backend.Work{ID: 9, Revision: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Manga: backend.Manga{ID: 1},
	}}})
	a.libraryRev++
	if sum := a.homeStatsSum(p); sum.TopWorks != 1 {
		t.Errorf("作品卡把两个来源合成一部后读得最多 %d 部，应为 1", sum.TopWorks)
	}
}

// 代表成员在某处要隐藏（比如只有它标了敏感）时，换同一作品里读过的别的来源露出，不让整部作品消失。
func TestHomeStatsShowsAnotherMemberWhenRepresentativeHidden(t *testing.T) {
	a := nsfwWorkFixture()
	a.now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	a.mangas = []*manga{{id: 1, title: "来源一"}, {id: 2, title: "来源二"}}
	group := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Values: map[string]string{}}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group}}
	at := a.now.Add(-time.Hour).Unix()
	p := &homePage{}
	a.homePage = p
	for i, id := range []int{1, 2} {
		p.stats.reads = append(p.stats.reads, statRead{StatRead: home.StatRead{Manga: id, At: at - int64(i), Read: true}})
	}
	p.stats.rev++
	sum := a.homeStatsSum(p)
	rep := sum.WeekWorks[0]
	if m := a.statShown(rep, func(m *manga) bool { return m.id != rep }); m == nil || m.id == rep {
		t.Fatalf("代表 %d 要隐藏时露出的是 %v，应换成同一作品的另一个来源", rep, m)
	}
	if m := a.statShown(rep, func(*manga) bool { return false }); m != nil {
		t.Errorf("都要隐藏时仍露出了 %d", m.id)
	}
}

// 解除关联后个人分组作废、正在重取：不再用解除前的分组，按书库重新载入的作品卡算。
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
		t.Fatalf("关联着时本周作品 %v，应为一部", sum.WeekWorks)
	}
	// 同 reloadPersonalMembership：作废旧的个人分组（组还留着），书库也重新载入了
	a.marks.personal.ready = false
	a.marks.rev++
	a.libraryRev++
	if sum := a.homeStatsSum(p); len(sum.WeekWorks) != 2 {
		t.Errorf("解除关联后本周作品 %v，作废的个人分组不该再把两个来源合成一部", sum.WeekWorks)
	}
}
