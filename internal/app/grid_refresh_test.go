package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func gridRefreshFixture(tb testing.TB, section string, n int) (*app, *ui.Tester) {
	tb.Helper()
	resetEpoch()
	a := &app{
		cfg: &config{}, section: section, reduceMotion: true, stripsUnder: ui.NewSignal(0),
		libraryLoaded: true, libraryRev: 1,
	}
	view := a.libraryView
	if section == sectionLib {
		a.mangas = benchLibrary(n)
	} else {
		p := &sourcePage{src: source{id: "1", name: "虚构来源", lang: "zh"}, items: benchLibrary(n)}
		a.browse = &browse{open: p}
		view = func() { a.sourceView(p) }
	}
	tt := newTester(view)
	tb.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()
	return a, tt
}

func TestGridCoverRefresh(t *testing.T) {
	for _, section := range []string{sectionLib, sectionBrowse} {
		t.Run(section, func(t *testing.T) {
			a, tt := gridRefreshFixture(t, section, 24)
			list, cols, items := &a.shelfList, &a.shelfCols, a.visible
			if section == sectionBrowse {
				p := a.browse.open
				list, cols, items = &p.list, &p.cols, p.items
			}
			if len(items) != 24 || list.first == nil || !items[0].coverWaited {
				t.Fatal("first grid cover is not mounted")
			}
			// Both grids read the scroll anchor when constructing their row keys, even if all keys compare equal.
			first, reads := list.first, 0
			list.first = func() int {
				reads++
				return first()
			}
			checkRefreshCover(t, tt, items[0])
			if reads != 0 {
				t.Errorf("landing a cover rebuilt the grid %d times", reads)
			}
			before := *cols
			tt.Resize(1500, 700)
			tt.Frame()
			tt.Frame()
			if reads == 0 || *cols <= before {
				t.Fatalf("resize did not reflow the grid from %d columns: got %d", before, *cols)
			}
			last := items[len(items)-1]
			if section == sectionLib {
				a.shelf.query = last.title
			} else {
				a.browse.open.items = []*manga{last}
			}
			touch()
			tt.Frame()
			tt.Frame()
			if !tt.HasText(last.title) || tt.HasText(items[0].title) {
				t.Fatalf("stale grid after filtering: %q", tt.Texts())
			}
			checkReactiveInvariants(t, tt)
		})
	}
}

func BenchmarkGridCoverRefresh(b *testing.B) {
	for _, section := range []string{sectionLib, sectionBrowse} {
		b.Run(section, func(b *testing.B) {
			_, tt := gridRefreshFixture(b, section, 5000)
			b.ReportAllocs()
			for b.Loop() {
				touchCovers()
				tt.Frame()
			}
		})
	}
}
