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
		t.Fatalf("This week's titles %v; %d most-read entries. Want the multi-source work represented by its most recently read source, source 1, and title 3", sum.WeekWorks, sum.TopWorks)
	}
	if top := sum.Top[0]; top.Manga != 1 || top.N != 3 {
		t.Errorf("Most read = %+v, want three chapters of the multi-source work", top)
	}
	if sum.WeekDone != 4 {
		t.Errorf("Finished %d chapters this week, want 4", sum.WeekDone)
	}

	// 解除关联后个人分组先刷新，书库仍有旧作品卡。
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
		t.Fatalf("This week's titles %v; want sources 1 and 2 counted as one work based on the library work card", sum.WeekWorks)
	}

	a.acceptShelfWorks(backend.WorkLibrary{})
	a.libraryRev++
	if sum := a.homeStatsSum(p); len(sum.WeekWorks) != 3 {
		t.Errorf("This week's titles after splitting the work card: %v; want three titles counted by source", sum.WeekWorks)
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
		t.Fatalf("This week's titles %v, most read %+v; want library source 2 to represent all three chapters of the work", sum.WeekWorks, sum.Top)
	}
	if got, _ := a.statWorks(sum.WeekWorks, func(id int) []int { return sum.WeekSources[id] }, 4); len(got) != 1 || got[0] != inLibrary {
		t.Errorf("Title displayed on home page = %v, want library source 2", got)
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
		t.Fatalf("Only the library revision changed, but the summary was recomputed (%d most-read titles)", sum.TopWorks)
	}
	// 分组真的变了就重算
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{
		Work: backend.Work{ID: 9, Revision: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Manga: backend.Manga{ID: 1},
	}}})
	a.libraryRev++
	if sum := a.homeStatsSum(p); sum.TopWorks != 1 {
		t.Errorf("Combining two sources in a work card gave %d most-read titles, want 1", sum.TopWorks)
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
		t.Fatalf("Hiding representative %d showed %v (counted as %v); want source 2 of the same work", rep, got, reps)
	}
	if top := sum.Top[0]; a.statShown(top.Manga, top.Sources, hidden) == nil {
		t.Errorf("Both sources were read; Most Read should show source 2 instead")
	}
	// 来源 2 几个月前读过，这周和近 30 天只在要隐藏的 1 上读：不借 2 露出
	sum = summarize(a.now.AddDate(0, -3, 0))
	if got, _ := shownAll(sum.WeekWorks, func(id int) []int { return sum.WeekSources[id] }); len(got) != 0 {
		t.Errorf("Only the hidden source was read this week, but %v was still shown", got)
	}
	if top := sum.Top[0]; a.statShown(top.Manga, top.Sources, hidden) != nil {
		t.Errorf("Only the hidden source was read in the past %d days, but Most Read still shows the work", home.TopDays)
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
		t.Fatalf("This week's linked titles %v; want one work", sum.WeekWorks)
	}
	// 同 reloadPersonalMembership：作废旧的个人分组（组还留着），书库也重新载入了
	a.marks.personal.ready = false
	a.marks.rev++
	a.libraryRev++
	if sum := a.homeStatsSum(p); len(sum.WeekWorks) != 2 {
		t.Errorf("This week's titles after unlinking: %v; the invalidated personal group should no longer combine the two sources", sum.WeekWorks)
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
		t.Errorf("Non-library entry grouped under %d; want work 7 from the retained group", k)
	}
	if k := a.statsWorkKey(1); k != -1 {
		t.Errorf("Library entry not on the work card grouped under %d; should be ungrouped", k)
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
		t.Errorf("Members for detached source 2 = %v; library source 1 no longer belongs to this work", got)
	}
	a.marks.personal.ready = true
	if got := a.statsWorkMembers([]int{2}); !slices.Equal(got, []int{2, 1}) {
		t.Errorf("Members when the group is available = %v, want [2 1]", got)
	}
}
