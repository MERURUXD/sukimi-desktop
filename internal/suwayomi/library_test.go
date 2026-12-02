package suwayomi

import (
	"context"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func librarySession(t *testing.T, f *apitest.Server) *Session {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
}

func libraryFields(t *testing.T, s *Session) map[int]LibraryMangaFields {
	t.Helper()
	r, err := Library(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	result := map[int]LibraryMangaFields{}
	for _, node := range r.Mangas.Nodes {
		if _, ok := result[node.Id]; ok {
			t.Fatalf("书库重复返回作品 %d", node.Id)
		}
		result[node.Id] = node.LibraryMangaFields
	}
	return result
}

func sourceBadge(t *testing.T, s *Session, id int) bool {
	t.Helper()
	r, err := FetchSourceManga(context.Background(), s, "1", FetchSourceMangaTypePopular, 1, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range r.FetchSourceManga.Mangas {
		if m.Id == id {
			return m.User.InLibrary
		}
	}
	t.Fatalf("图源没有返回虚构作品 %d", id)
	return false
}

func TestLibraryAddSparseAndReadd(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	now := time.Unix(1_800_000_000, 0)
	f.SetNow(now)
	m := apitest.FakeManga(601)
	m.Title, m.Category = "虚构的月下花园", 0
	f.SetManga(601, m)
	s := librarySession(t, f)
	before := libraryFields(t, s)
	if sourceBadge(t, s, 601) {
		t.Fatal("入库前已有书库徽标")
	}
	r, err := AddLibraryManga(ctx, s, 601)
	if err != nil || r.UpdateManga == nil {
		t.Fatalf("加入书库失败：%v", err)
	}
	added := r.UpdateManga.Manga.LibraryMangaFields
	if added.Id != 601 || added.Title != m.Title || !added.User.InLibrary || added.User.InLibraryAt != "1800000000" || len(added.Categories.Nodes) != 0 {
		t.Fatalf("加入返回的作品资料不正确：%+v", added)
	}
	if added.Author == nil || *added.Author != m.Author || added.Source == nil || added.Source.Id != "2" || added.Chapters.TotalCount != 2 || added.LatestFetchedChapter == nil {
		t.Fatalf("加入未返回完整书库字段：%+v", added)
	}
	after := libraryFields(t, s)
	if len(after) != 4 || !reflect.DeepEqual(added, after[601]) || !sourceBadge(t, s, 601) || f.Mangas != 3 {
		t.Fatal("稀疏作品入库后查询、徽标或初始作品范围不一致")
	}
	for id, m := range before {
		if !reflect.DeepEqual(m, after[id]) {
			t.Fatalf("加入稀疏作品改变了原作品 %d", id)
		}
	}
	f.SetNow(now.Add(time.Hour))
	r, err = AddLibraryManga(ctx, s, 601)
	if err != nil || !reflect.DeepEqual(added, r.UpdateManga.Manga.LibraryMangaFields) || len(libraryFields(t, s)) != 4 {
		t.Fatalf("重复入库重置了时间、资料或生成重复项：%v", err)
	}
	r, err = AddLibraryManga(ctx, s, 1)
	if err != nil || !reflect.DeepEqual(before[1], r.UpdateManga.Manga.LibraryMangaFields) {
		t.Fatalf("初始书库作品重复入库改变了资料：%v", err)
	}
	if _, err = RemoveLibraryMangas(ctx, s, []int{601, 1}); err != nil {
		t.Fatal(err)
	}
	removed := libraryFields(t, s)
	if len(removed) != 2 || sourceBadge(t, s, 601) || sourceBadge(t, s, 1) {
		t.Fatal("移出后查询或图源徽标仍显示在书库")
	}
	for _, id := range []int{601, 1} {
		r, err = AddLibraryManga(ctx, s, id)
		if err != nil || r.UpdateManga.Manga.User.InLibraryAt != "1800003600" || !sourceBadge(t, s, id) {
			t.Fatalf("作品 %d 重加后的时间或徽标不正确：%v", id, err)
		}
	}
	if len(libraryFields(t, s)) != 4 {
		t.Fatal("重加作品后书库数量不正确")
	}
	feed, err := UpdatesFeed(ctx, s, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, chapter := range feed.Chapters.Nodes {
		if chapter.Manga.Id == 601 {
			seen = true
			if chapter.Manga.User.InLibraryAt != "1800003600" {
				t.Fatal("更新查询的入库时间与书库不一致")
			}
		}
	}
	if !seen {
		t.Fatal("更新查询漏掉稀疏入库作品")
	}
}

func TestLibraryCategoriesPreserveUnrelatedAndBatch(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	s := librarySession(t, f)
	untouched := libraryFields(t, s)[2]
	for range 2 {
		r, err := SetLibraryCategories(ctx, s, []int{1, 3}, []int{2}, nil)
		if err != nil || r.UpdateMangasCategories == nil || len(r.UpdateMangasCategories.Mangas) != 2 {
			t.Fatalf("批量添加分类失败：%v", err)
		}
		for _, m := range r.UpdateMangasCategories.Mangas {
			want := []int{2}
			if m.Id == 1 {
				want = []int{1, 2}
			}
			var got []int
			for _, cat := range m.Categories.Nodes {
				got = append(got, cat.Id)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("作品 %d 的分类 = %v，预期 %v", m.Id, got, want)
			}
		}
	}
	assertCats := func(want map[int][]int) {
		t.Helper()
		library := libraryFields(t, s)
		for id, cats := range want {
			var got []int
			for _, c := range library[id].Categories.Nodes {
				got = append(got, c.Id)
			}
			if !slices.Equal(got, cats) {
				t.Fatalf("重新查询作品 %d 的分类 = %v，预期 %v", id, got, cats)
			}
		}
		if !reflect.DeepEqual(untouched, library[2]) {
			t.Fatal("批量改分类影响了未选作品")
		}
	}
	assertCats(map[int][]int{1: {1, 2}, 3: {2}})
	if _, err := SetLibraryCategories(ctx, s, []int{1, 3}, nil, []int{2}); err != nil {
		t.Fatal(err)
	}
	assertCats(map[int][]int{1: {1}, 3: nil})
	if _, err := SetLibraryCategories(ctx, s, []int{1}, []int{2}, []int{1}); err != nil {
		t.Fatal(err)
	}
	assertCats(map[int][]int{1: {2}, 3: nil})
	if _, err := SetLibraryCategories(ctx, s, []int{1}, nil, []int{2}); err != nil {
		t.Fatal(err)
	}
	assertCats(map[int][]int{1: nil, 3: nil})
}

func TestLibraryWritesFailWithoutChangingState(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	s := librarySession(t, f)
	before := libraryFields(t, s)
	f.SetFailWrites(true)
	if _, err := AddLibraryManga(ctx, s, 601); err == nil {
		t.Fatal("加入失败没有返回错误")
	}
	if _, err := SetLibraryCategories(ctx, s, []int{1, 2}, []int{2}, []int{1}); err == nil {
		t.Fatal("分类失败没有返回错误")
	}
	if _, err := RemoveLibraryMangas(ctx, s, []int{1, 2}); err == nil {
		t.Fatal("移出失败没有返回错误")
	}
	if !reflect.DeepEqual(before, libraryFields(t, s)) || sourceBadge(t, s, 601) {
		t.Fatal("失败的写入改变了书库状态")
	}
	f.SetFailWrites(false)
	if _, err := SetLibraryCategories(ctx, s, []int{1, 2}, []int{0}, []int{1}); err == nil {
		t.Fatal("默认分类被当作普通分类写入")
	}
	if !reflect.DeepEqual(before, libraryFields(t, s)) {
		t.Fatal("无效分类写入改变了状态")
	}
}

func TestLibrarySparseCategoriesSurviveRemoval(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	s := librarySession(t, f)
	if _, err := AddLibraryManga(ctx, s, 601); err != nil {
		t.Fatal(err)
	}
	if _, err := SetLibraryCategories(ctx, s, []int{601}, []int{2}, []int{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveLibraryMangas(ctx, s, []int{601}); err != nil {
		t.Fatal(err)
	}
	f.SetFailWrites(true)
	if _, err := AddLibraryManga(ctx, s, 601); err == nil {
		t.Fatal("移出后重加失败没有返回错误")
	}
	if _, exists := libraryFields(t, s)[601]; exists || sourceBadge(t, s, 601) {
		t.Fatal("失败的重加恢复了书库状态")
	}
	f.SetFailWrites(false)
	r, err := AddLibraryManga(ctx, s, 601)
	if err != nil {
		t.Fatal(err)
	}
	cats := r.UpdateManga.Manga.Categories.Nodes
	if len(cats) != 1 || cats[0].Id != 2 || !reflect.DeepEqual(r.UpdateManga.Manga.LibraryMangaFields, libraryFields(t, s)[601]) {
		t.Fatal("移出后重加丢失了稀疏作品的分类或返回资料与查询不一致")
	}
}

func TestMangaOverrideIsSharedByQueries(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	m := apitest.FakeManga(1)
	m.Title = "虚构月兔"
	f.SetManga(1, m)
	m.Title = "  虚构月兔  "
	f.SetManga(601, m)
	s := librarySession(t, f)
	if libraryFields(t, s)[1].Title != "虚构月兔" {
		t.Fatal("书库未采用虚构覆盖")
	}
	for _, id := range []int{1, 601} {
		r, err := MangaDetail(ctx, s, id)
		if err != nil || r.Manga.Title != map[int]string{1: "虚构月兔", 601: "  虚构月兔  "}[id] {
			t.Fatalf("详情未采用虚构覆盖：%v", err)
		}
	}
	q := "虚构月兔"
	r, err := FetchSourceManga(ctx, s, "1", FetchSourceMangaTypeSearch, 1, &q, nil)
	if err != nil || len(r.FetchSourceManga.Mangas) != 2 || r.FetchSourceManga.Mangas[0].Title != "虚构月兔" || r.FetchSourceManga.Mangas[1].Title != "  虚构月兔  " {
		t.Fatalf("图源搜索没有使用虚构覆盖：%v", err)
	}
}
