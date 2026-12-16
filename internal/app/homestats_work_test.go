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
