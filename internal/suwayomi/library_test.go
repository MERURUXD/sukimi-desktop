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
			t.Fatalf("The library returned title %d more than once", node.Id)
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
	t.Fatalf("The source did not return test title %d", id)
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
		t.Fatal("The title already had a library badge before being added")
	}
	r, err := AddLibraryManga(ctx, s, 601)
	if err != nil || r.UpdateManga == nil {
		t.Fatalf("Could not add the title to the library: %v", err)
	}
	added := r.UpdateManga.Manga.LibraryMangaFields
	if added.Id != 601 || added.Title != m.Title || !added.User.InLibrary || added.User.InLibraryAt != "1800000000" || len(added.Categories.Nodes) != 0 {
		t.Fatalf("Adding the title returned incorrect metadata: %+v", added)
	}
	if added.Author == nil || *added.Author != m.Author || added.Source == nil || added.Source.Id != "2" || added.Chapters.TotalCount != 2 || added.LatestFetchedChapter == nil {
		t.Fatalf("Adding the title did not return all library fields: %+v", added)
	}
	after := libraryFields(t, s)
	if len(after) != 4 || !reflect.DeepEqual(added, after[601]) || !sourceBadge(t, s, 601) || f.Mangas != 3 {
		t.Fatal("After adding a title with sparse metadata, the query, badge, or existing library membership was inconsistent")
	}
	for id, m := range before {
		if !reflect.DeepEqual(m, after[id]) {
			t.Fatalf("Adding a title with sparse metadata modified existing title %d", id)
		}
	}
	f.SetNow(now.Add(time.Hour))
	r, err = AddLibraryManga(ctx, s, 601)
	if err != nil || !reflect.DeepEqual(added, r.UpdateManga.Manga.LibraryMangaFields) || len(libraryFields(t, s)) != 4 {
		t.Fatalf("Adding the title again reset its date or metadata, or created a duplicate: %v", err)
	}
	r, err = AddLibraryManga(ctx, s, 1)
	if err != nil || !reflect.DeepEqual(before[1], r.UpdateManga.Manga.LibraryMangaFields) {
		t.Fatalf("Adding an existing library title again changed its metadata: %v", err)
	}
	if _, err = RemoveLibraryMangas(ctx, s, []int{601, 1}); err != nil {
		t.Fatal(err)
	}
	removed := libraryFields(t, s)
	if len(removed) != 2 || sourceBadge(t, s, 601) || sourceBadge(t, s, 1) {
		t.Fatal("The query or source badge still showed the removed title as in the library")
	}
	for _, id := range []int{601, 1} {
		r, err = AddLibraryManga(ctx, s, id)
		if err != nil || r.UpdateManga.Manga.User.InLibraryAt != "1800003600" || !sourceBadge(t, s, id) {
			t.Fatalf("Incorrect date or badge after adding title %d back: %v", id, err)
		}
	}
	if len(libraryFields(t, s)) != 4 {
		t.Fatal("The library count was incorrect after adding the title back")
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
				t.Fatal("The updates query's library addition time did not match the library")
			}
		}
	}
	if !seen {
		t.Fatal("The updates query omitted the added title with sparse metadata")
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
			t.Fatalf("Bulk category addition failed: %v", err)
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
				t.Fatalf("Categories for title %d: got %v, want %v", m.Id, got, want)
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
				t.Fatalf("Categories for title %d after reloading: got %v, want %v", id, got, cats)
			}
		}
		if !reflect.DeepEqual(untouched, library[2]) {
			t.Fatal("Changing categories in bulk affected an unselected title")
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
		t.Fatal("Adding the title failed without returning an error")
	}
	if _, err := SetLibraryCategories(ctx, s, []int{1, 2}, []int{2}, []int{1}); err == nil {
		t.Fatal("Changing categories failed without returning an error")
	}
	if _, err := RemoveLibraryMangas(ctx, s, []int{1, 2}); err == nil {
		t.Fatal("Removing the title failed without returning an error")
	}
	if !reflect.DeepEqual(before, libraryFields(t, s)) || sourceBadge(t, s, 601) {
		t.Fatal("A failed write changed library state")
	}
	f.SetFailWrites(false)
	if _, err := SetLibraryCategories(ctx, s, []int{1, 2}, []int{0}, []int{1}); err == nil {
		t.Fatal("The Default category was written as an ordinary category")
	}
	if !reflect.DeepEqual(before, libraryFields(t, s)) {
		t.Fatal("An invalid category write changed state")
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
		t.Fatal("Adding the removed title back failed without returning an error")
	}
	if _, exists := libraryFields(t, s)[601]; exists || sourceBadge(t, s, 601) {
		t.Fatal("A failed re-add restored library membership")
	}
	f.SetFailWrites(false)
	r, err := AddLibraryManga(ctx, s, 601)
	if err != nil {
		t.Fatal(err)
	}
	cats := r.UpdateManga.Manga.Categories.Nodes
	if len(cats) != 1 || cats[0].Id != 2 || !reflect.DeepEqual(r.UpdateManga.Manga.LibraryMangaFields, libraryFields(t, s)[601]) {
		t.Fatal("Adding the title back lost its categories or returned metadata inconsistent with the query")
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
		t.Fatal("The library did not use the test fixture override")
	}
	for _, id := range []int{1, 601} {
		r, err := MangaDetail(ctx, s, id)
		if err != nil || r.Manga.Title != map[int]string{1: "虚构月兔", 601: "  虚构月兔  "}[id] {
			t.Fatalf("Details did not use the test fixture override: %v", err)
		}
	}
	q := "虚构月兔"
	r, err := FetchSourceManga(ctx, s, "1", FetchSourceMangaTypeSearch, 1, &q, nil)
	if err != nil || len(r.FetchSourceManga.Mangas) != 2 || r.FetchSourceManga.Mangas[0].Title != "虚构月兔" || r.FetchSourceManga.Mangas[1].Title != "  虚构月兔  " {
		t.Fatalf("Source search did not use the test fixture override: %v", err)
	}
}

func TestLibraryReadingCountsWithoutHistory(t *testing.T) {
	var n LibraryMangaFields
	n.Chapters.TotalCount, n.User.UnreadCount = 4, 2
	m := mangaOf(n, nil)
	if !m.EverRead || m.LastRead != nil || m.Unread != 2 {
		t.Fatalf("Read count without reading time: %+v", m)
	}
}
