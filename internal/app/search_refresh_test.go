package app

import (
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A match at the end of the library keeps the whole title scan in the workload.
func searchRefreshFixture(tb testing.TB, works, sources int) (*app, *ui.Tester) {
	tb.Helper()
	resetEpoch()
	s := &search{q: "星图"}
	a := &app{
		cfg: &config{}, search: s, section: sectionSearch, reduceMotion: true,
		browse: &browse{srcState: loadState{loaded: true}}, stripsUnder: ui.NewSignal(0),
	}
	for i := range works {
		name := "虚构作品" + strconv.Itoa(i)
		a.mangas = append(a.mangas, &manga{id: i + 1, title: name, search: name})
	}
	a.mangas[works-1].title, a.mangas[works-1].search = "远方星图", "远方星图"
	for i := range sources {
		src := source{id: strconv.Itoa(i + 1), name: "虚构来源" + strconv.Itoa(i+1), lang: "zh"}
		a.browse.sources = append(a.browse.sources, src)
		s.hits = append(s.hits, &searchHit{src: src, state: searchNone})
	}
	s.order = s.hits
	tt := newTester(a.searchView)
	tb.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()
	return a, tt
}

// A cover-only notification must still repaint the mounted tile.
func checkRefreshCover(t *testing.T, tt *ui.Tester, m *manga) {
	t.Helper()
	before := tt.Image()
	m.image = makeSyntheticThumbBitmap(3)
	touchCovers()
	tt.Frame()
	tt.Frame()
	if changedPixels(before, tt.Image()) < 100 {
		t.Fatal("the visible cover did not repaint")
	}
}

func TestSearchRefreshKeepsStatusAndFooter(t *testing.T) {
	a, tt := searchRefreshFixture(t, 100, 2)
	empty := zh.BrowseNoResults("虚构来源1" + zh.BrowseListSeparator() + "虚构来源2")
	if !tt.HasText(zh.BrowseSearchComplete(2)) || !tt.HasText(empty) || !tt.HasText("远方星图") {
		t.Fatalf("missing status, footer or library result: %q", tt.Texts())
	}
	for _, update := range []struct {
		name string
		fn   func()
	}{{"cover", touchCovers}, {"unrelated content", touch}} {
		before := tt.Stats()
		update.fn()
		tt.Frame()
		if made := tt.Stats().Made - before.Made; made != 0 {
			t.Errorf("%s update made %d nodes on an unchanged search page", update.name, made)
		}
	}
	checkRefreshCover(t, tt, a.mangas[99])
	a.search.hits[0].state = searchWait
	touch()
	tt.Frame()
	if !tt.HasText(zh.BrowseSearchProgress(2, 1)) || tt.HasText(empty) {
		t.Fatalf("waiting source was not reflected: %q", tt.Texts())
	}
	a.search.hits[0].state = searchNone
	a.mangas[99] = &manga{id: 100, title: "另一部星图", search: "另一部星图"}
	a.libraryRev++
	touch()
	tt.Frame()
	tt.Frame()
	if !tt.HasText(zh.BrowseSearchComplete(2)) || !tt.HasText(empty) || !tt.HasText("另一部星图") || tt.HasText("远方星图") {
		t.Fatalf("stale status, footer or library hit after refresh: %q", tt.Texts())
	}
	checkReactiveInvariants(t, tt)
}

func BenchmarkSearchCoverRefresh(b *testing.B) {
	_, tt := searchRefreshFixture(b, 5000, 40)
	before := tt.Stats()
	b.ReportAllocs()
	for b.Loop() {
		touchCovers()
		tt.Frame()
	}
	b.ReportMetric(float64(tt.Stats().Made-before.Made)/float64(b.N), "nodes/op")
}
