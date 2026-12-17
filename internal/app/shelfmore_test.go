package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

func TestShelfFilterPanelConditions(t *testing.T) {
	all := []*manga{
		{title: "没开始", total: 3, unread: 3, status: backend.StatusOngoing, source: "1"},
		{title: "在读", total: 3, unread: 1, read: 10, downloaded: 2, status: backend.StatusOngoing, source: "2"},
		{title: "追平", total: 3, read: 10, status: backend.StatusCompleted, source: "2"},
		{title: "停更", total: 3, read: 10, unread: 2, status: backend.StatusOnHiatus, source: "1"},
	}
	var two shelfFilter
	two.toggleSource("2")
	cases := []struct {
		name string
		f    shelfFilter
		want []string
	}{
		{"全部", shelfFilter{}, []string{"停更", "在读", "没开始", "追平"}},
		{"未开始", shelfFilter{read: 1}, []string{"没开始"}},
		{"有未读", shelfFilter{read: 2}, []string{"停更", "在读"}},
		{"已追平", shelfFilter{read: 3}, []string{"追平"}},
		{"有下载", shelfFilter{dl: triOnly}, []string{"在读"}},
		{"无下载", shelfFilter{dl: triExclude}, []string{"停更", "没开始", "追平"}},
		{"已完结", shelfFilter{done: triOnly}, []string{"追平"}},
		{"未完结含停更", shelfFilter{done: triExclude}, []string{"停更", "在读", "没开始"}},
		{"图源", two, []string{"在读", "追平"}},
	}
	for _, tc := range cases {
		got := titles(shelf{category: allCategories, filter: tc.f}.apply(all, 0))
		slices.SortFunc(got, naturalCompare)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s：筛出 %q，应为 %q", tc.name, got, tc.want)
		}
	}
	if two.toggleSource("1"); two.sources != "1,2" || two.active() != 1 {
		t.Errorf("图源多选存成 %q（%d 项），应为 \"1,2\"（1 项）", two.sources, two.active())
	}
}

func shelfHarness(t *testing.T) *harness {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 8
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 8 && h.tt.HasText("虚构作品 1") })
	// 逐像素比对的测试要封面都落地了再比，不然中途换上的封面算成跳变
	h.until("封面", h.coversLoaded)
	return h
}

func TestWorkShelfFiltersUseDisplayedSource(t *testing.T) {
	const primarySource = "首选版本图源"
	const primaryTag = "首选版本标签"
	a := &app{
		cfg:   &config{},
		shelf: shelf{category: allCategories},
		mangas: []*manga{
			{id: 4, title: "收藏版", source: "41", sourceName: "收藏版本图源", genre: []string{"收藏版本标签"}},
			{id: 9, title: "独立作品", source: "91", sourceName: "独立作品图源"},
		},
	}
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{
		Work:  backend.Work{ID: 2, PrimaryMangaID: 5, MangaIDs: []int{4, 5}},
		Manga: backend.Manga{ID: 5, Title: "首选版", SourceID: "51", SourceName: primarySource, Genre: []string{primaryTag}},
	}}})
	a.indexTags()
	tt := newTester(a.filterPanel)
	levels := []struct{ open, pick, hidden string }{
		{zh.FilterOpenRow(zh.LibrarySource(), zh.CommonAll()), primarySource, "收藏版本图源"},
		{zh.FilterOpenRow(zh.LibraryTags(), zh.BrowseFilterAny()), primaryTag, "收藏版本标签"},
	}
	for _, lv := range levels {
		if err := tt.Click(lv.open); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click(lv.pick); err != nil {
			t.Fatalf("书库应提供首选版本的筛选项 %q：%v", lv.pick, err)
		}
		if tt.HasText(lv.hidden) {
			t.Fatalf("筛选项不应来自未显示的收藏版：%q", lv.hidden)
		}
		if err := tt.Click(zh.FilterBack()); err != nil {
			t.Fatal(err)
		}
	}
	if err := tt.Click(zh.LibraryFilterApply(1)); err != nil {
		t.Fatal(err)
	}
	a.refreshShelf()
	if got := titles(a.visible); !slices.Equal(got, []string{"首选版"}) {
		t.Fatalf("应用筛选后书库显示 %v", got)
	}
}

func TestShelfFilterAppliesOnlyOnConfirm(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.click(zh.LibraryFilter())
	h.click(zh.LibraryFilterCaughtUp())
	if len(h.a.visible) != 8 {
		t.Fatalf("还没点应用就筛了：剩 %d 部", len(h.a.visible))
	}
	// 假书库里读过且没有未读的是第 4、8 部
	h.click(zh.LibraryFilterApply(2))
	h.until("筛好", func() bool { return len(h.a.visible) == 2 && !h.a.filterOpen })
	if !h.tt.HasText("1") {
		t.Error("筛选按钮上没有角标")
	}
	if !h.tt.HasText(zh.LibraryCaughtUp(2)) {
		t.Errorf("已追平的作品没写话数；界面文字 %q", h.tt.Texts())
	}
	h.click(zh.LibraryFilterActiveCount(1))
	h.click(zh.LibraryReset())
	h.tt.Key(0, ui.KeyEscape)
	h.until("关面板", func() bool { return !h.a.filterOpen })
	if len(h.a.visible) != 2 {
		t.Errorf("关掉面板没点应用，重置也不该生效：剩 %d 部", len(h.a.visible))
	}
}

func TestShelfPickAndEscape(t *testing.T) {
	h := shelfHarness(t)
	h.click(zh.LibraryMultiSelect())
	h.until("操作栏", func() bool { return h.tt.HasText(zh.LibrarySelectedCount(0, zh.LibraryUnitTitles())) })
	h.click("虚构作品 2")
	h.click("虚构作品 3")
	if h.a.detail != nil {
		t.Fatal("多选时点封面打开了详情")
	}
	h.until("选了两部", func() bool { return h.tt.HasText(zh.LibrarySelectedCount(2, zh.LibraryUnitTitles())) })
	h.click(zh.LibrarySelectAll())
	h.until("全选", func() bool {
		return h.tt.HasText(zh.LibrarySelectedCount(8, zh.LibraryUnitTitles())) && h.tt.HasText(zh.LibraryDeselectAll())
	})
	h.tt.Key(0, ui.KeyEscape)
	h.until("退出多选", func() bool { return !h.a.picking && !h.tt.HasText(zh.LibraryDeselectAll()) })
}

func TestShelfTileMenu(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	if err := h.tt.RightClick("虚构作品 3"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if !h.tt.HasText(zh.LibraryRemoveFromLibrary()) {
		t.Fatalf("菜单没开；界面文字 %q", h.tt.Texts())
	}
	h.click(zh.LibraryOrganize())
	h.click(zh.LibrarySelect())
	h.until("进多选并选上这部", func() bool {
		return h.a.picking && h.a.picked[3] && h.tt.HasText(zh.LibrarySelectedCount(1, zh.LibraryUnitTitle()))
	})
	h.tt.Key(0, ui.KeyEscape)
	if err := h.tt.RightClick("虚构作品 3"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.LibraryOpenDetails())
	h.until("详情页", func() bool { return h.a.detail != nil && h.a.detail.m.id == 3 })
}

func TestShelfFilterPanelTriChipsAndTagLevel(t *testing.T) {
	var all []*manga
	for i := 1; i <= 12; i++ {
		genre := make([]string, i)
		for j := range genre {
			genre[j] = fmt.Sprintf("标签%02d", j+1)
		}
		all = append(all, &manga{id: i, title: fmt.Sprintf("虚构作品 %d", i), genre: genre})
	}
	a := &app{shelf: shelf{category: allCategories}, mangas: all}
	a.indexTags()
	a.filterDraft.cycleTag("标签12") // 打开前就选了用得最少的标签
	tt := newTester(a.filterPanel)

	spoken := []string{zh.LibraryFilterDownloaded(), zh.LibraryFilterDownloaded() + zh.LibraryTagIncludeSuffix(), zh.LibraryFilterDownloaded() + zh.LibraryTagExcludeSuffix()}
	for i, want := range []tri{triOnly, triExclude, triAny} {
		if err := tt.Click(spoken[i]); err != nil {
			t.Fatal(err)
		}
		if a.filterDraft.dl != want {
			t.Fatalf("点「%s」后是 %d，应为 %d", zh.LibraryFilterDownloaded(), a.filterDraft.dl, want)
		}
	}

	// 标签不铺在一级，一级只有一行写着选了什么
	if tt.HasText("标签01") || !tt.HasText("标签12") {
		t.Errorf("一级应只在标签行里写出已选的标签12；界面文字 %q", tt.Texts())
	}
	if err := tt.Click(zh.FilterOpenRow(zh.LibraryTags(), "标签12")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	texts := tt.Texts()
	first, last := slices.Index(texts, "标签12"), slices.Index(texts, "标签01")
	if first < 0 || last < 0 || first > last {
		t.Errorf("二级应列出全部标签，已选的标签12排最前；界面文字 %q", texts)
	}
	if err := tt.Click("标签01"); err != nil {
		t.Fatal(err)
	}
	if got := a.filterDraft.tagPicks()["标签01"]; got != 1 {
		t.Fatalf("点标签01后是 %d，应为包含", got)
	}
	if texts := tt.Texts(); slices.Index(texts, "标签01") > slices.Index(texts, "标签02") || slices.Index(texts, "标签12") > slices.Index(texts, "标签01") {
		t.Errorf("点选时不应挪位；界面文字 %q", texts)
	}

	if err := tt.Click(zh.LibraryTagFind()); err != nil {
		t.Fatal(err)
	}
	tt.Type("11")
	tt.Frame()
	if !tt.HasText("标签11") || tt.HasText("标签02") {
		t.Errorf("找「11」应只剩标签11；界面文字 %q", tt.Texts())
	}
	tt.Type("x")
	tt.Frame()
	if !tt.HasText(zh.LibraryTagsNoMatch()) {
		t.Errorf("没有匹配时应说明；界面文字 %q", tt.Texts())
	}

	if err := tt.Click(zh.CommonClear()); err != nil {
		t.Fatal(err)
	}
	if a.filterDraft.tags != "" {
		t.Errorf("清除后标签应不限，草稿是 %q", a.filterDraft.tags)
	}
	if err := tt.Click(zh.FilterBack()); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText(zh.LibraryFilterReadingProgress()) || tt.HasText(zh.LibraryTagFind()) {
		t.Errorf("返回后应回到一级；界面文字 %q", tt.Texts())
	}
}

// 进二级的过渡走到一半就按 Esc 退回、再马上点进去：落定后只剩一层，面板高度跟着这一层，标签都点得到。
func TestShelfFilterDrillInterrupted(t *testing.T) {
	h := shelfHarness(t)
	h.motionOn()
	h.click(zh.LibraryFilter())
	h.tt.Advance(time.Second)
	root, ok := h.tt.Find(zh.LibraryFilterLibrary())
	if !ok {
		t.Fatal("筛选面板没打开")
	}
	open := zh.FilterOpenRow(zh.LibraryTags(), zh.BrowseFilterAny())
	h.click(open)
	h.tt.Advance(60 * time.Millisecond)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(60 * time.Millisecond)
	if !h.a.filterOpen {
		t.Fatal("二级里按 Esc 把面板关了")
	}
	h.click(open)
	if settled(h) {
		t.Fatal("打断后动画停不下来")
	}
	if !hasLabel(h, zh.FilterBack()) || hasLabel(h, open) {
		t.Fatalf("落定后应只剩标签这一层；界面文字 %q", h.tt.Texts())
	}
	tags, _ := h.tt.Find(zh.LibraryFilterLibrary())
	if tags.H == root.H {
		t.Fatalf("面板高度没跟着二级变：%v → %v", root, tags)
	}
	h.click(zh.FilterBack())
	if settled(h) {
		t.Fatal("退回后动画停不下来")
	}
	back, _ := h.tt.Find(zh.LibraryFilterLibrary())
	if back.H != root.H || !hasLabel(h, open) {
		t.Fatalf("退回一级后高度 %v，原来 %v", back, root)
	}
}
