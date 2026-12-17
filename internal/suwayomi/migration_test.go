package suwayomi

import (
	"context"
	"reflect"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func TestMigrationMangaAndTargetReflectFixtureAndWrites(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	s := librarySession(t, f)
	const id = 601
	f.SetCategories([]apitest.Category{
		{ID: 0, Default: true},
		{ID: 7, Meta: map[string]string{"虚构书架": "所属书架"}},
	})
	f.SetManga(id, apitest.Manga{Title: "虚构迁移目标", Source: 2, Category: 7})
	first, second := apitest.ChapterID(id, 1), apitest.ChapterID(id, 2)
	f.SetChapter(first, apitest.Chapter{Order: 1, Read: true, Bookmarked: true})
	f.SetChapter(second, apitest.Chapter{Order: 2})
	f.SetTrackChapterNumber(first, 1.5)
	f.SetDownloaded(first, true)

	r, err := MigrationTarget(ctx, s, id)
	if err != nil || r.FetchMangaAndChapters == nil {
		t.Fatalf("Reading the destination failed: %v", err)
	}
	target := r.FetchMangaAndChapters
	manga := target.Manga.MigrationMangaFields
	if manga.Id != id || manga.Title != "虚构迁移目标" || manga.Source == nil || manga.Source.Id != "2" || manga.Source.DisplayName != "竹林书屋" {
		t.Fatalf("Incorrect destination title or source: %+v", manga)
	}
	if manga.User.InLibrary || manga.User.UnreadCount != 1 || manga.User.DownloadCount != 1 {
		t.Fatalf("Fetching changed library membership or failed to return current unread and download counts: %+v", manga.User)
	}
	cats := manga.Categories.Nodes
	if len(cats) != 1 || cats[0].Id != 7 || cats[0].Default || len(cats[0].Meta) != 1 || cats[0].Meta[0].Key != "虚构书架" || cats[0].Meta[0].Value != "所属书架" {
		t.Fatalf("Incorrect destination category or category metadata: %+v", cats)
	}
	want := MigrationChapterFields{Id: first, ChapterNumber: 1.5, User: MigrationChapterFieldsUserChapterUserType{
		IsRead: true, IsBookmarked: true, IsDownloaded: true,
	}}
	if len(target.Chapters) != 2 || target.Chapters[0].MigrationChapterFields != want || target.Chapters[1].Id != second || target.Chapters[1].ChapterNumber != 2 {
		t.Fatalf("Fetch did not return the fixture's chapter numbers and states: %+v", target.Chapters)
	}
	read, err := MigrationManga(ctx, s, id)
	if err != nil || !reflect.DeepEqual(read.Manga.MigrationMangaFields, manga) || len(read.Chapters.Nodes) != 2 || read.Chapters.Nodes[0].MigrationChapterFields != want {
		t.Fatalf("Readback did not match the fetch response: %+v, error %v", read, err)
	}
	if _, err = AddLibraryManga(ctx, s, id); err != nil {
		t.Fatal(err)
	}
	if _, err = MarkChapters(ctx, s, []int{second}, true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = SetBookmarks(ctx, s, []int{first}, false); err != nil {
		t.Fatal(err)
	}
	if _, err = DeleteDownloads(ctx, s, []int{first}); err != nil {
		t.Fatal(err)
	}
	read, err = MigrationManga(ctx, s, id)
	if err != nil {
		t.Fatal(err)
	}
	u := read.Manga.User
	if !u.InLibrary || u.UnreadCount != 0 || u.DownloadCount != 0 {
		t.Fatalf("Readback did not reflect library addition, read status, or counts after deleting downloads: %+v", u)
	}
	if len(read.Chapters.Nodes) != 2 || read.Chapters.Nodes[0].User.IsDownloaded || read.Chapters.Nodes[0].User.IsBookmarked || !read.Chapters.Nodes[1].User.IsRead {
		t.Fatalf("Readback did not reflect chapter writes: %+v", read.Chapters.Nodes)
	}
	if _, err = RemoveLibraryMangas(ctx, s, []int{id}); err != nil {
		t.Fatal(err)
	}
	read, err = MigrationManga(ctx, s, id)
	if err != nil || read.Manga.User.InLibrary {
		t.Fatalf("Title still appeared in the library after removal: %+v, error %v", read, err)
	}
}

func TestMigrationMangaAllowsMissingSource(t *testing.T) {
	f := apitest.New("NONE")
	f.SetManga(1, apitest.Manga{Title: "图源已移除的虚构作品", Source: 99})
	r, err := MigrationManga(context.Background(), librarySession(t, f), 1)
	if err != nil || r.Manga.Id != 1 || r.Manga.SourceId != "99" || r.Manga.Source != nil {
		t.Fatalf("A title with a missing source should return an empty source: %+v, error %v", r, err)
	}
}
