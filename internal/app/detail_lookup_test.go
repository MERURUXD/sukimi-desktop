package app

import (
	"fmt"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestMergeFreshChaptersByID(t *testing.T) {
	a := &app{}
	d := &detail{m: &manga{id: 1}, lastRead: 2, chapters: []chapter{
		{id: 1, bookmarked: true, pageMarks: []int{4}},
		{id: 2, read: true, lastPage: 6},
		{id: 2, lastPage: 1},
		{id: 3, downloaded: true},
	}}
	fresh := backend.MangaDetail{Chapters: []backend.Chapter{
		{ID: 3},
		{ID: 2, PageBookmarks: []int{1, 3}, ChapterState: backend.ChapterState{Bookmarked: true, Downloaded: true}},
		{ID: 2, PageBookmarks: []int{5}},
	}}
	a.mergeFreshChapters(d, fresh, 0, 0)
	if d.newer || !d.fresh || !d.refetch || d.listed != 1 || d.lastRead != 2 || len(d.chapters) != 4 {
		t.Fatal("removing or reordering chapters changed the retained list or signaled an addition")
	}
	fresh.Chapters[1].PageBookmarks[0] = 2
	for _, i := range []int{1, 2} {
		c := d.chapters[i]
		if c.id != 2 || !c.bookmarked || !c.downloaded || !slices.Equal(c.pageMarks, []int{1, 3}) {
			t.Fatalf("row %d did not retain its own copy of the first match: %+v", i, c)
		}
	}
	if c := d.chapters[0]; c.id != 1 || !c.bookmarked || !slices.Equal(c.pageMarks, []int{4}) {
		t.Fatalf("unmatched chapter changed: %+v", c)
	}
	if !d.chapters[1].read || d.chapters[1].lastPage != 6 || d.chapters[2].lastPage != 1 || d.chapters[3].downloaded {
		t.Fatal("refresh overwrote reading progress or missed the download change")
	}

	// The request started at bookmark revision 1 and download revision 3.
	// A confirmation at revision 2 is newer only for bookmarks.
	a.bookmarks.chapters[2] = chapterBookmarkState{bookmarked: false, revision: 1}
	a.bookmarks.chapters[3] = chapterBookmarkState{bookmarked: true, revision: 2}
	a.bookmarks.pages[3] = pageBookmarkState{pages: []int{5}, revision: 2}
	a.downloadChanges.chapters = map[int]downloadedChapter{
		2: {value: false, revision: 2},
		3: {value: true, revision: 4},
	}
	fresh.Chapters[2].ID = 4
	a.mergeFreshChapters(d, fresh, 1, 3)
	if c := d.chapters[1]; !c.bookmarked || !c.downloaded || !slices.Equal(c.pageMarks, []int{2, 3}) {
		t.Fatalf("stale confirmation overwrote response: %+v", c)
	}
	if c := d.chapters[3]; !c.bookmarked || !c.downloaded || !slices.Equal(c.pageMarks, []int{5}) {
		t.Fatalf("response overwrote newer confirmations: %+v", c)
	}
	if !d.newer {
		t.Fatal("an added chapter was missed in a shorter response")
	}
	a.mergeFreshChapters(d, backend.MangaDetail{}, 0, 0)
	if !d.newer || d.listed != 3 {
		t.Fatal("later refresh lost the indication that a chapter had appeared")
	}
}

func TestMergeFreshChaptersSkipsUnusedBookmarks(t *testing.T) {
	a := &app{}
	d := benchDetailChapters(1, 1, 32)
	fresh := backend.MangaDetail{Chapters: make([]backend.Chapter, 160)}
	for i := range fresh.Chapters {
		fresh.Chapters[i].ID = i + 1
	}
	allocs := func() float64 {
		return testing.AllocsPerRun(5, func() { a.mergeFreshChapters(d, fresh, 0, 0) })
	}
	before := allocs()
	// Bookmarks on chapters absent from the reader should cost no per-chapter allocation.
	for i := len(d.chapters); i < len(fresh.Chapters); i++ {
		fresh.Chapters[i].PageBookmarks = []int{3}
	}
	if extra := allocs() - before; extra > 8 {
		t.Fatalf("merging discarded page marks took %.0f extra allocations", extra)
	}
}

func TestChapterLocationsFollowCurrentMembers(t *testing.T) {
	a := &app{}
	d := benchDetailChapters(1, 1, 64)
	other := benchDetailChapters(2, 65, 64)
	d.work = &workDetail{others: map[int]*detail{2: other}}
	ids := []int{65, 9, 1, 9, 101, 129, 2, 99, 4}
	for i := range 128 {
		ids = append(ids, 128-i)
	}
	check := func(ids []int) {
		t.Helper()
		var want []chapterLoc
		for _, id := range ids {
			if l, ok := a.chapterAt(d, id); ok {
				want = append(want, l)
			}
		}
		if got := a.locsOf(d, ids); !slices.Equal(got, want) || (got == nil) != (want == nil) {
			t.Fatalf("chapter locations changed order or missed a member: got %v, want %v", got, want)
		}
	}
	check(nil)
	check(ids[:1])
	check(ids[:32])
	check(ids[:33])
	check(ids)
	// Missing IDs leave gaps to compact before the last duplicate is read.
	check(slices.Repeat([]int{129, 65, 1, 65, 130, 2, 1}, 6))
	check([]int{129, 130})
	// The source directory can change between opening the menu and acting on it.
	d.chapters = []chapter{{id: 65}, {id: 1}, {id: 65}}
	other.chapters = other.chapters[:16]
	check(ids)
	check(make([]int, 64))
}

func TestChapterLocationsAllocateResultsOnce(t *testing.T) {
	a := &app{}
	d := benchDetailChapters(1, 1, 1000)
	ids := make([]int, len(d.chapters))
	for i := range ids {
		ids[i] = i + 1
	}
	if n := testing.AllocsPerRun(5, func() { a.locsOf(d, ids[:16]) }); n > 1 {
		t.Errorf("a small selection took %.0f allocations", n)
	}
	allocs := func() float64 {
		return testing.AllocsPerRun(5, func() { a.locsOf(d, ids) })
	}
	full := allocs()
	d.chapters = nil
	// Allow for variation in the map allocation while catching repeated growth of the result slice.
	if extra := full - allocs(); extra > 4 {
		t.Fatalf("returning %d matches took %.0f extra allocations", len(ids), extra)
	}
}

func BenchmarkChapterLookup(b *testing.B) {
	for _, n := range []int{16, 1000, 3000} {
		b.Run(fmt.Sprintf("ReaderRefresh/%d", n), func(b *testing.B) {
			a := &app{}
			d := benchDetailChapters(1, 1, n)
			fresh := backend.MangaDetail{Chapters: make([]backend.Chapter, n)}
			for i := range fresh.Chapters {
				fresh.Chapters[i].ID = i + 1
				if i%50 == 0 {
					fresh.Chapters[i].PageBookmarks = []int{2, 4}
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				a.mergeFreshChapters(d, fresh, 0, 0)
			}
		})
		b.Run(fmt.Sprintf("SelectAll/%d", n), func(b *testing.B) {
			a := &app{}
			d := benchDetailChapters(1, 1, n)
			ids := make([]int, n)
			for i := range ids {
				ids[i] = n - i
			}
			b.ReportAllocs()
			for b.Loop() {
				if len(a.locsOf(d, ids)) != n {
					b.Fatal("missing selected chapters")
				}
			}
		})
	}
}
