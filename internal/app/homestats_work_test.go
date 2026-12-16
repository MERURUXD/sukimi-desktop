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

	// 解除关联后个人分组先刷新，书库仍有旧作品卡。
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{
		Work: group.Work, Manga: backend.Manga{ID: 2, Title: "来源二"},
	}}})
	if a.shelfWorks[2] == nil {
		t.Fatal("未建立旧作品卡")
	}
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
	if got, _ := a.statWorks(sum.WeekWorks, func(id int) []int { return sum.WeekSources[id] }, 4); len(got) != 1 || got[0] != inLibrary {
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

// 代表成员在某处要隐藏（比如只有它标了敏感）时，换同一作品在这段时间里读过的别的来源露出，
// 不让整部作品消失；这段时间没读过的来源不拿来露出，免得隐藏来源上的阅读借它露出来。
func TestHomeStatsShowsAnotherMemberWhenRepresentativeHidden(t *testing.T) {
	a := nsfwWorkFixture()
	a.now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	a.mangas = []*manga{{id: 1, title: "来源一"}, {id: 2, title: "来源二"}}
	group := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Values: map[string]string{}}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group}}
	hidden := func(m *manga) bool { return m.id != 1 }
	// 同 statWorks，只是隐藏的按 hidden 算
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
	// 两个来源这周都读过：代表 1 要隐藏，换来源 2
	sum := summarize(a.now.Add(-2 * time.Hour))
	rep := sum.WeekWorks[0]
	week := func(id int) []int { return sum.WeekSources[id] }
	if got, reps := shownAll(sum.WeekWorks, week); len(got) != 1 || got[0] != 2 || reps[0] != rep {
		t.Fatalf("代表 %d 要隐藏时露出 %v（计数按 %v），应换成同一作品的来源 2", rep, got, reps)
	}
	if top := sum.Top[0]; a.statShown(top.Manga, top.Sources, hidden) == nil {
		t.Errorf("读得最多里两个来源都读过，应换成来源 2 露出")
	}
	// 来源 2 几个月前读过，这周和近 30 天只在要隐藏的 1 上读：不借 2 露出
	sum = summarize(a.now.AddDate(0, -3, 0))
	if got, _ := shownAll(sum.WeekWorks, func(id int) []int { return sum.WeekSources[id] }); len(got) != 0 {
		t.Errorf("本周只读了要隐藏的来源，仍露出了 %v", got)
	}
	if top := sum.Top[0]; a.statShown(top.Manga, top.Sources, hidden) != nil {
		t.Errorf("近 %d 天只读了要隐藏的来源，读得最多仍露出了作品", home.TopDays)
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

// 个人分组作废、重新取的路上：不在书库的条目没有作品卡可看，仍按留着的分组归到作品，
// 不让没动过的作品在统计页拆成几个来源、又和服务端按作品排的时长对不上。
func TestStatsWorkKeyKeepsStaleGroupOutsideLibrary(t *testing.T) {
	a := nsfwWorkFixture()
	a.mangas = []*manga{{id: 1}}
	other := &backend.WorkMarkGroup{Work: backend.Work{ID: 7, PrimaryMangaID: 3, MangaIDs: []int{3, 4}}, Values: map[string]string{}}
	split := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Values: map[string]string{}}
	a.marks.personal = personalMarkState{groups: map[int]*backend.WorkMarkGroup{1: split, 2: split, 3: other, 4: other}}
	if k := a.statsWorkKey(3); k != 7 {
		t.Errorf("不在书库的条目归到 %d，应仍按留着的分组归到作品 7", k)
	}
	if k := a.statsWorkKey(1); k != -1 {
		t.Errorf("书库里的条目不在作品卡上，归到 %d，应按没分组算", k)
	}
}

// 个人分组作废期间拆开了作品：不在书库的来源仍按留着的分组归作品，但书库里那个来源已经不归它，
// 不拿来给拆出去的这一行当书名、封面和点开的目标。
func TestStatsWorkMembersSkipDetachedLibrarySource(t *testing.T) {
	a := nsfwWorkFixture()
	a.mangas = []*manga{{id: 1}}
	split := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Values: map[string]string{}}
	a.marks.personal = personalMarkState{groups: map[int]*backend.WorkMarkGroup{1: split, 2: split}}
	if got := a.statsWorkMembers([]int{2}); !slices.Equal(got, []int{2}) {
		t.Errorf("拆出去的来源 2 的成员 = %v，书库里的来源 1 已不归这部作品", got)
	}
	a.marks.personal.ready = true
	if got := a.statsWorkMembers([]int{2}); !slices.Equal(got, []int{2, 1}) {
		t.Errorf("分组可用时成员 = %v，应为 [2 1]", got)
	}
}
