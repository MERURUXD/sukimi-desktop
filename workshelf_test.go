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
	if len(cards) != 2 || cards[0].workID != 9 || cards[0].id != 5 || cards[1] != other ||
		!slices.Equal(cards[0].categories, []int{12}) {
		t.Fatalf("书库作品卡 = %+v", cards)
	}
	if member := a.shelfWorkSource(cards[0]); member.id != 5 || member.workID != 0 || len(member.categories) != 0 {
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
	const alternateTitle = "星海单行本"
	s := shikitest.Start(t)
	admin := s.Admin()
	seed := shikiBook()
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
		return h.tt.HasExactText("星海") && h.tt.HasExactText(alternateTitle)
	})
	h.click("星海")
	h.until("来源操作已启用", func() bool {
		return h.a.detail != nil && h.a.detail.work != nil && h.a.detail.work.supported && !h.a.detail.work.loading
	})
	h.click(zh.DetailMoreActions())
	h.until("作品来源入口", func() bool { return h.tt.HasText(zh.WorkSources()) })
	h.click(zh.WorkSources())
	h.until("关联来源入口", func() bool { return h.tt.HasText(zh.WorkLinkSource()) })
	h.click(zh.WorkLinkSource())
	h.until("单行本候选", func() bool { return h.tt.HasText(alternateTitle) })
	h.click(alternateTitle)
	h.until("作品卡和详情都收到关联", func() bool {
		d := h.a.detail
		return d != nil && d.work.work.ID != 0 && !d.work.loading && len(h.a.libraryShelfManga()) == 1
	})
	work, err := admin.WorkForManga(ctx, ids[alternateTitle])
	if err != nil || work.PrimaryMangaID != ids["星海"] || len(work.MangaIDs) != 2 {
		t.Fatalf("关联结果 %+v, %v", work, err)
	}
	h.click(alternateTitle)
	h.until("打开单行本及其实际章节", func() bool {
		d := h.a.detail
		return d != nil && d.m.id == int(ids[alternateTitle]) && len(d.chapters) == 1 && d.chapters[0].name == "卷一"
	})
}
