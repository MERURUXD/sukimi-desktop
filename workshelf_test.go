package main

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestWorkShelfKeepsSourceMutationTargets(t *testing.T) {
	favorite := &manga{id: 4, title: "收藏版本", categories: []int{12}}
	other := &manga{id: 9, title: "独立作品"}
	a := &app{mangas: []*manga{favorite, other}}
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{
		{
			Work:  backend.Work{ID: 9, Revision: 1, PrimaryMangaID: 5, MangaIDs: []int{4, 5}},
			Manga: backend.Manga{ID: 5, Title: "首选版本", Categories: []backend.Category{{ID: 12}}},
		},
	}})

	cards := a.libraryShelfManga()
	if len(cards) != 2 || cards[0].work == nil || cards[0].work.ID != 9 || cards[0].id != 5 || cards[1] != other ||
		!slices.Equal(cards[0].categories, []int{12}) {
		t.Fatalf("书库作品卡 = %+v", cards)
	}
	if member := a.shelfWorkSource(cards[0]); member.id != 5 || member.work != nil || len(member.categories) != 0 {
		t.Fatalf("首选条目使用了作品的合并分类: %+v", member)
	}
	a.picking = true
	if got := a.libraryShelfManga(); !slices.Equal(got, []*manga{favorite, other}) {
		t.Fatalf("多选应操作实际收藏: %+v", got)
	}
	a.picking = false
	a.mangas = []*manga{other}
	if got := a.libraryShelfManga(); !slices.Equal(got, []*manga{other}) {
		t.Fatalf("最后一个成员移出收藏后，仍有作品卡: %+v", got)
	}
}

type workShelfBackend struct {
	backend.Conn
	backend.Works
	supported    bool
	probeErr     error
	raw, grouped int
	entries      []backend.WorkLibraryEntry
}

func (s *workShelfBackend) WorksSupported(context.Context) (bool, error) {
	return s.supported, s.probeErr
}

func (s *workShelfBackend) Library(context.Context) (backend.Library, error) {
	s.raw++
	return backend.Library{Manga: []backend.Manga{{ID: 1}, {ID: 2}}}, nil
}

func (s *workShelfBackend) LibraryWorks(context.Context) (backend.WorkLibrary, error) {
	s.grouped++
	return backend.WorkLibrary{Entries: s.entries}, nil
}

func TestWorkShelfLoadsSourceRowsOnlyWhenNeeded(t *testing.T) {
	single := backend.WorkLibraryEntry{Manga: backend.Manga{ID: 1}}
	group := backend.WorkLibraryEntry{Manga: backend.Manga{ID: 1}, Work: backend.Work{ID: 8, MangaIDs: []int{1, 2}}}
	for _, tc := range []struct {
		name      string
		supported bool
		probeErr  error
		entry     backend.WorkLibraryEntry
		raw       int
		grouped   int
		manga     int
	}{
		{"older Shiki", false, nil, single, 1, 0, 2},
		{"failed capability probe", false, errors.New("fixture unavailable"), single, 1, 0, 2},
		{"no works", true, nil, single, 0, 1, 1},
		{"grouped favorites", true, nil, group, 1, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &workShelfBackend{supported: tc.supported, probeErr: tc.probeErr, entries: []backend.WorkLibraryEntry{tc.entry}}
			lib, _, err := loadLibraryWithWorks(t.Context(), s)
			if err != nil || s.raw != tc.raw || s.grouped != tc.grouped || len(lib.Manga) != tc.manga {
				t.Fatalf("原书库查询 %d 次，作品查询 %d 次，返回 %d 部漫画，错误 %v", s.raw, s.grouped, len(lib.Manga), err)
			}
		})
	}
}

func TestShikiWorkLinksFromDetailAndOpensOtherSource(t *testing.T) {
	const primaryTitle, alternateTitle = "星海旅团", "星海旅團"
	s := shikitest.Start(t)
	admin := s.Admin()
	seed := shikiBook()
	seed.Manga[0].Title = primaryTitle
	seed.Sources = append(seed.Sources, shikitest.Source{Name: "虚构单行本图源", SourceID: 4343})
	seed.Manga = append(seed.Manga, shikitest.Manga{
		Source: 4343, URL: "/a/volume", Title: alternateTitle, Favorite: true,
		Chapters: []shikitest.Chapter{{URL: "/a/volume/1", Name: "卷一", ChapterNumber: 1}},
	})
	s.Import(admin, seed)
	ctx := context.Background()
	lib, err := admin.Library(ctx)
	if err != nil || len(lib.Entries) != 2 {
		t.Fatalf("书库 %+v, %v", lib, err)
	}
	ids := make(map[string]int64)
	for _, e := range lib.Entries {
		ids[e.Manga.Title] = e.Manga.ID
	}

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("两张来源卡片", func() bool {
		return h.tt.HasExactText(primaryTitle) && h.tt.HasExactText(alternateTitle)
	})
	h.click(primaryTitle)
	h.until("来源操作已启用", func() bool {
		return h.a.detail != nil && h.a.detail.work != nil && h.a.detail.work.supported && !h.a.detail.work.loading
	})
	h.click(zh.DetailMoreActions())
	h.until("作品来源入口", func() bool { return h.tt.HasText(zh.WorkSources()) })
	h.click(zh.WorkSources())
	h.until("书库里繁简同名的候选", func() bool { return h.tt.HasText(zh.WorkMaybeSame()) && h.tt.HasText(zh.WorkVariantTitle()) })
	h.click(zh.WorkLinkNamed(joinNonEmpty(" · ", alternateTitle, "虚构单行本图源")))
	h.until("作品卡和详情都收到关联", func() bool {
		d := h.a.detail
		return d != nil && d.work.work.ID != 0 && !d.work.loading && len(h.a.libraryShelfManga()) == 1
	})
	work, err := admin.WorkForManga(ctx, ids[alternateTitle])
	if err != nil || work.PrimaryMangaID != ids[primaryTitle] || len(work.MangaIDs) != 2 {
		t.Fatalf("关联结果 %+v, %v", work, err)
	}
	h.click(zh.WorkSwitch())
	h.until("打开单行本及其实际章节", func() bool {
		d := h.a.detail
		return d != nil && d.m.id == int(ids[alternateTitle]) && len(d.chapters) == 1 && d.chapters[0].name == "卷一"
	})
}

// 多来源作品卡上的数：本次运行算过完整统一视图、成员集与修订号没变、各成员在书库摘要与进度记录里也没变时用合并的；
// 否则用最近读过的已收藏成员的，都没读过用首选的（首选没收藏时用分组投影里的）。
func TestWorkCardCountSource(t *testing.T) {
	work := backend.Work{ID: 9, Revision: 2, PrimaryMangaID: 1, MangaIDs: []int{1, 2, 3}}
	projection := backend.Manga{ID: 1, Title: "潮汐之间", SourceName: "竹林书屋", Unread: 9, Chapters: 12}
	primary := func() *manga {
		return &manga{id: 1, title: "潮汐之间", sourceName: "竹林书屋", unread: 7, total: 12, read: 100}
	}
	other := func() *manga {
		return &manga{id: 2, title: "潮汐之间 连载版", sourceName: "青空漫画", unread: 4, total: 14, read: 300}
	}
	shelf := func(members ...*manga) *app {
		a := &app{mangas: members}
		a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{Work: work, Manga: projection}}})
		return a
	}
	check := func(name string, a *app, want shelfCount, from unreadFrom) {
		t.Helper()
		cards := a.libraryShelfManga()
		if len(cards) != 1 || cards[0].work == nil {
			t.Fatalf("%s：书库卡片 %+v", name, cards)
		}
		card := cards[0]
		if got := countOf(card); got != want || card.work.from != from {
			t.Errorf("%s：卡上 %+v，按 %+v，应为 %+v，按 %+v", name, got, card.work.from, want, from)
		}
	}

	check("最近读过的来源", shelf(primary(), other()), shelfCount{4, 14, 300}, unreadFrom{source: "青空漫画"})
	unread := primary()
	unread.read = 0
	fresh := other()
	fresh.read = 0
	check("都没读过用首选", shelf(unread, fresh), shelfCount{7, 12, 0}, unreadFrom{source: "竹林书屋"})
	check("首选没收藏、其他成员没读过用分组投影", shelf(fresh), shelfCount{9, 12, 0}, unreadFrom{source: "竹林书屋"})
	stray := shelf(other())
	check("首选没收藏、其他成员读过", stray, shelfCount{4, 14, 300}, unreadFrom{source: "青空漫画"})
	if got := countOf(stray.shelfWorkSource(stray.libraryShelfManga()[0])); got != (shelfCount{9, 12, 0}) {
		t.Errorf("从作品卡打开的首选条目带着卡上的数 %+v，应是它自己的", got)
	}

	b := other()
	a := shelf(primary(), b)
	rev := a.libraryRev
	a.noteTally(work, shelfCount{3, 15, 200})
	a.noteTally(work, shelfCount{3, 15, 200})
	if a.libraryRev != rev+1 {
		t.Errorf("记下合并计数后书库重排 %d 次，应为 1 次（同样的数再记不重排）", a.libraryRev-rev)
	}
	check("算过完整统一视图", a, shelfCount{3, 15, 300}, unreadFrom{unified: true})

	a.progressChanges.mangas = map[int]progressManga{3: {unread: 2, revision: 1}}
	check("没收藏的成员读过之后", a, shelfCount{4, 14, 300}, unreadFrom{source: "青空漫画"})
	a.noteTally(work, shelfCount{2, 15, 400})
	check("再算一遍", a, shelfCount{2, 15, 400}, unreadFrom{unified: true})
	b.unread = 3
	check("书库摘要变了之后", a, shelfCount{3, 14, 300}, unreadFrom{source: "青空漫画"})

	changed := work
	changed.Revision, changed.MangaIDs = 3, []int{1, 2}
	a.noteTally(changed, shelfCount{1, 15, 400})
	check("统一视图算的是别的成员集", a, shelfCount{3, 14, 300}, unreadFrom{source: "青空漫画"})
}
