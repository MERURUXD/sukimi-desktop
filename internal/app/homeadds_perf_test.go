package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

// Two sources per work. Each shelf has the same number of works and
// half of them have unread chapters. No widget has been added yet.
func homeAddShelfApp(tb testing.TB, works, shelves int) *app {
	tb.Helper()
	a := nsfwWorkFixture()
	a.marks.personal.legacy = true
	a.shell.locale = func() string { return "zh-Hans" }
	a.libraryRev = 1
	a.shelfDefs = shelfDefs{loaded: true, rev: 1}
	for i := range shelves {
		a.shelfDefs.list = append(a.shelfDefs.list, backend.CategoryDetail{
			Category: backend.Category{ID: i + 1, Name: fmt.Sprintf("虚构书架 %d", i+1)},
			Order:    i,
		})
	}
	a.shelfWorks = make(map[int]*manga, 2*works)
	for i := range works {
		id := 2*i + 1
		work := backend.Work{ID: int64(i + 1), PrimaryMangaID: id, MangaIDs: []int{id, id + 1}}
		card := &manga{id: id, title: fmt.Sprintf("虚构作品 %d", i+1), categories: []int{i%shelves + 1},
			fetched: int64(i * 37 % 97), work: &shelfWork{Work: work}}
		for j, member := range work.MangaIDs {
			m := &manga{id: member, title: card.title, source: fmt.Sprint(j + 1), categories: card.categories, total: 10, unread: i / shelves % 2}
			a.mangas = append(a.mangas, m)
			a.shelfWorks[member] = card
		}
	}

	// Verify that the fixture reaches the count path, including the privacy checks.
	found := 0
	for _, row := range a.homeAdds() {
		if row.shelf {
			found++
			if want := shelfWorksMeta(zh, works/shelves, works/shelves/2); row.hint != want {
				tb.Fatalf("shelf %q hint = %q, want %q", row.title, row.hint, want)
			}
		}
	}
	if found != shelves {
		tb.Fatalf("picker offers %d shelves, want %d", found, shelves)
	}
	return a
}

func homeAddPanelTester(tb testing.TB, a *app) *ui.Tester {
	tb.Helper()
	p := &homePage{editing: true, adding: true}
	tt := ui.NewTesterWith(func() { a.homeAddPanel(p) }, 1100, 800, ui.TesterOptions{
		Preferences: ui.Preferences{TextScale: 1, ReduceMotion: true},
	})
	tb.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(zh.HomeAddWidgetTitle("虚构书架 1")) {
		tb.Fatalf("shelf missing from widget picker: %q", tt.Texts())
	}
	return tt
}

func TestHomeAddsShareGroupedSources(t *testing.T) {
	allocs := func(shelves int) float64 {
		a := homeAddShelfApp(t, 1500, shelves)
		return testing.AllocsPerRun(3, func() { a.homeAdds() })
	}
	// The same 3,000 source records need grouping only once, regardless
	// of how many shelves the works are distributed over.
	if one, six := allocs(1), allocs(6); six > 3*one {
		t.Errorf("grouped picker allocated %.0f times for one shelf and %.0f for six", one, six)
	}
}

func TestHomeAddsKeepOtherShelfCountsAfterFavorites(t *testing.T) {
	a := homeAddShelfApp(t, 2, 1)
	a.shelfDefs.list = append(a.shelfDefs.list, backend.CategoryDetail{
		Category: backend.Category{ID: 2, Name: "虚构收藏", Preset: backend.PresetFavorite}, Order: -1,
	})
	// The last two sources tie on recency but disagree on unread chapters.
	// Favorites counts them in member order (5 first), the shelf in library order (2 first).
	card := a.shelfWorks[1]
	card.work.MangaIDs = []int{1, 5, 2}
	a.mangas[0].unread = 10
	a.mangas[1].read = 100
	a.mangas = append(a.mangas, &manga{id: 5, total: 10, unread: 1, read: 100})
	a.shelfWorks[5] = card
	group := &backend.WorkMarkGroup{Work: card.work.Work}
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group, 5: group}}
	a.marks.loads[marks.Favorite] = &markLoad{ok: true}
	a.marks.values[marks.Key(marks.Favorite, 1)] = "1"
	a.marks.rev++
	var hints []string
	for _, row := range a.homeAdds() {
		if row.shelf {
			hints = append(hints, row.hint)
		}
	}
	if len(hints) != 2 || hints[0] != shelfWorksMeta(zh, 1, 1) || hints[1] != shelfWorksMeta(zh, 2, 1) {
		t.Fatalf("unexpected picker counts after Favorites: %q", hints)
	}
}

func TestHomeAddPanelRefreshesOnlyForContent(t *testing.T) {
	a := homeAddShelfApp(t, 4, 2)
	// This isolated panel reads the app locale only when computing its rows.
	reads := 0
	a.shell.locale = func() string {
		reads++
		return "zh-Hans"
	}
	tt := homeAddPanelTester(t, a)
	reads = 0
	touchCovers()
	tt.Frame()
	if reads != 0 {
		t.Errorf("cover arrivals caused %d picker locale reads", reads)
	}
	check := func(want string) {
		t.Helper()
		touch()
		tt.Frame()
		if !tt.HasText(want) {
			t.Fatalf("picker missing %q after refresh: %q", want, tt.Texts())
		}
	}
	// Both members of the first work now have unread chapters.
	a.mangas[0].unread, a.mangas[1].unread = 1, 1
	a.libraryRev++
	check(shelfWorksMeta(zh, 2, 2))
	a.marks.values[marks.NSFWMangaKey(1)] = "1"
	a.marks.rev++
	check(shelfWorksMeta(zh, 1, 1))
	a.libraryLoaded = false
	check(zh.HomeEmptyShelf())
	a.libraryLoaded, a.nsfwRevealed = true, true
	check(shelfWorksMeta(zh, 2, 2))
}

func BenchmarkHomeAdds(b *testing.B) {
	a := homeAddShelfApp(b, 1500, 6)
	b.ReportAllocs()
	for b.Loop() {
		a.homeAdds()
	}
}

func BenchmarkHomeAddPanel(b *testing.B) {
	for _, tc := range []struct {
		name   string
		update func()
	}{{"content", touch}, {"covers", touchCovers}} {
		b.Run(tc.name, func(b *testing.B) {
			a := homeAddShelfApp(b, 1500, 6)
			tt := homeAddPanelTester(b, a)
			b.ReportAllocs()
			for b.Loop() {
				tc.update()
				tt.Frame()
			}
		})
	}
}
