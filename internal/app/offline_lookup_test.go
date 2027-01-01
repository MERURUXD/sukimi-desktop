package app

import (
	"fmt"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

func TestStoredDetailReadsJustOneWork(t *testing.T) {
	st, err := offline.Open(t.TempDir(), testSyncOwner(), "https://example.invalid")
	if err != nil {
		t.Fatal(err)
	}
	a := &app{off: &offlineState{store: st}}
	ref := &manga{id: 1}
	if a.storedDetail(ref) != nil {
		t.Fatal("missing title returned a detail")
	}
	add := func(id int) {
		m := offline.Manga{ID: id, Title: "星河", Author: "远山", LastRead: id * 10, Chapters: []offline.Chapter{
			{ID: id * 10, Name: "初见", Order: 1, Read: true, LastReadAt: 10},
			{ID: id*10 + 1, Name: "重逢", Order: 2},
		}}
		if err := st.PutManga(m, 1); err != nil {
			t.Fatal(err)
		}
		writeTestChapter(t, st, id, id*10)
	}
	add(1)
	load := func() { a.off.open = a.storedDetail(ref) }
	one := testing.AllocsPerRun(5, load)
	for id := 2; id <= 17; id++ {
		add(id)
	}
	if many := testing.AllocsPerRun(5, load); many > one+1 {
		t.Errorf("loading one title with 16 unrelated titles cost %.0f extra allocations", many-one)
	}
	d := a.off.open
	if d == nil || d.m != ref || d.author != "远山" || d.lastRead != 10 || len(d.chapters) != 2 {
		t.Fatal("missing title, progress or chapter list")
	}
	if c, next := d.chapters[0], d.chapters[1]; c.id != 10 || !c.read || c.pages != 1 || c.lastReadAt != 10 || next.id != 11 || next.pages != 0 {
		t.Fatalf("unexpected chapters: %+v", d.chapters)
	}
	if err := st.MarkChapters([]int{10}, false, 20); err != nil {
		t.Fatal(err)
	}
	if latest := a.storedDetail(ref); latest == nil || latest.chapters[0].read || !d.chapters[0].read {
		t.Fatal("reopening should read fresh progress without changing the previous detail")
	}
}

func BenchmarkStoredDetail(b *testing.B) {
	for _, n := range []int{1, 200} {
		b.Run(fmt.Sprintf("%dtitles", n), func(b *testing.B) {
			st, _, _ := setupSyncBenchStore(b, n, 200, 0, 1, 0)
			a := &app{off: &offlineState{store: st}}
			for _, id := range []int{n, n + 1} {
				name := "last"
				if id > n {
					name = "absent"
				}
				b.Run(name, func(b *testing.B) {
					ref := &manga{id: id}
					if d := a.storedDetail(ref); (d != nil) != (id == n) {
						b.Fatal("wrong title")
					}
					b.ReportAllocs()
					for b.Loop() {
						a.storedDetail(ref)
					}
				})
			}
		})
	}
}

func BenchmarkStoredWorks(b *testing.B) {
	st, _, _ := setupSyncBenchStore(b, 200, 200, 0, 1, 0)
	if len(storedWorks(st)) != 200 {
		b.Fatal("shelf not loaded")
	}
	b.ReportAllocs()
	for b.Loop() {
		storedWorks(st)
	}
}
