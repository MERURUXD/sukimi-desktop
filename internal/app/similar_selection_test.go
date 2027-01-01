package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/anilist"
	"github.com/egoist/mygo/ui"
)

func similarSelectionTester(tb testing.TB) (*app, *ui.Tester, *anilist.Similar) {
	tb.Helper()
	a := nsfwWorkFixture()
	a.marks.personal.legacy = true
	a.section, a.reduceMotion = sectionSimilar, true
	a.shell.locale = func() string { return "en" } // Returning to a cached step must not request names.
	got := &anilist.Similar{Media: anilist.Media{ID: 90000, Native: "虚构起点", Tags: []string{"Fantasy", "Travel"}}}
	for i := range 25 {
		tag := "Fantasy"
		if i >= 12 {
			tag = "Travel"
		}
		got.Recommendations = append(got.Recommendations, anilist.Media{
			ID: int64(90001 + i), MALID: int64(80001 + i), Native: fmt.Sprintf("虚构推荐 %02d", i+1), Tags: []string{tag},
		})
	}
	a.similarStore().setResult(got.Media.ID, got)
	step := &similarStep{seed: got.Media, state: loadState{loaded: true}}
	a.similar = &similarPage{trail: []*similarStep{step}}
	tt := ui.NewTesterWith(a.similarView, 1600, 1100, ui.TesterOptions{
		Preferences: ui.Preferences{TextScale: 1, ReduceMotion: true},
	})
	tb.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Advance(300 * time.Millisecond)
	if card, ok := tt.AccessByRole(ui.RoleListItem, got.Recommendations[0].Native); !ok || !card.Selected {
		tb.Fatal("first recommendation is not selected")
	}
	return a, tt, got
}

func TestSimilarSelectionFollowsVisibleWorks(t *testing.T) {
	a, tt, got := similarSelectionTester(t)
	step := a.similar.step()
	first, second, travel := got.Recommendations[0], got.Recommendations[1], got.Recommendations[12]
	check := func(want string) {
		t.Helper()
		touch()
		tt.Frame()
		var selected string
		for _, card := range tt.AccessAll() {
			if card.Role == ui.RoleListItem && card.Selected {
				if selected != "" {
					t.Fatalf("both %q and %q selected", selected, card.Name)
				}
				selected = card.Name
			}
		}
		if selected != want {
			t.Fatalf("selected %q, want %q", selected, want)
		}
	}
	if err := tt.Click(second.Native); err != nil {
		t.Fatal(err)
	}
	check(second.Native)
	if err := tt.Focus(second.Native); err != nil {
		t.Fatal(err)
	}
	step.sel = first.ID
	check(first.Native)
	if !tt.Focused(second.Native) {
		t.Fatal("changing selection moved keyboard focus")
	}
	step.sel = second.ID
	a.cfg.SimilarHidden = []int64{second.ID}
	check(first.Native)
	step.tags = map[string]bool{"Travel": true}
	check(travel.Native)
	step.shelf = similarInLibrary
	check("")
	if !tt.HasText(zh.SimilarNoMatch()) {
		t.Fatal("empty selection did not show the filtered empty state")
	}
	a.mangas = []*manga{{id: 1, title: travel.Native}}
	a.libraryRev++
	check(zh.SimilarTileInLibrary(travel.Native))
	step.tags, step.shelf, a.cfg.SimilarHidden = nil, similarAll, nil
	check(second.Native)

	next := &anilist.Similar{Media: got.Recommendations[2], Recommendations: got.Recommendations[3:6]}
	a.similarStore().setResult(next.Media.ID, next)
	a.hopSimilar(a.similar, next.Media)
	check(next.Recommendations[0].Native)
	a.similarBack()
	check(second.Native)
}

func TestSimilarSelectionSharesFiltering(t *testing.T) {
	a, tt, got := similarSelectionTester(t)
	step, all := a.similar.step(), got.Recommendations
	step.tags = map[string]bool{"Fantasy": true}
	// Keep the same twelve cards mounted. Measure the extra work of
	// thirteen filtered-out results against one pass over those results.
	measure := func(n int) (frame, scan float64) {
		t.Helper()
		got.Recommendations = all[:n]
		touch()
		tt.Advance(300 * time.Millisecond)
		if _, ok := tt.AccessByRole(ui.RoleListItem, all[11].Native); !ok {
			t.Fatal("missing last visible recommendation")
		}
		frame = testing.AllocsPerRun(5, func() { touch(); tt.Frame() })
		scan = testing.AllocsPerRun(5, func() { a.similarItems(step) })
		return frame, scan
	}
	few, short := measure(12)
	many, full := measure(25)
	// Allow separate passes for the header, filters and footer, but not
	// another scan for each card's selection border and accessible state.
	if many-few > 10*(full-short)+20 {
		t.Fatalf("extra allocations per frame %.0f, per scan %.0f", many-few, full-short)
	}
}

func BenchmarkSimilarSelectionFrame(b *testing.B) {
	a, tt, got := similarSelectionTester(b)
	step := a.similar.step()
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		step.sel = got.Recommendations[(i+1)%2].ID
		touch()
		tt.Frame()
	}
}
