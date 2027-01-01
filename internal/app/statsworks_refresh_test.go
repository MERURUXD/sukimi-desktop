package app

import (
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/egoist/mygo/ui"
)

func statsWorksRefreshFixture(tb testing.TB, n int) (*app, *readStatsPage, *ui.Tester) {
	tb.Helper()
	resetEpoch()
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	a := &app{cfg: &config{}, now: now, section: sectionStats, reduceMotion: true, stripsUnder: ui.NewSignal(0)}
	entries := make([]backend.ReadingEntry, n)
	for i := range n {
		a.mangas = append(a.mangas, &manga{id: i + 1, title: "虚构作品" + strconv.Itoa(i+1)})
		entries[i] = backend.ReadingEntry{
			Manga: i + 1, Chapter: i + 1, Started: now.Add(-time.Duration(i) * time.Hour),
			Active: time.Duration(1+i*37%59) * time.Minute,
		}
	}
	p := &readStatsPage{
		rng: readstats.Year, period: readstats.Current(readstats.Year, now, now), placed: true,
		log: a.statsLogOf(entries, nil), timed: true,
	}
	a.stats = p
	a.openStatsWorks(p, statsShowAll, "")
	tt := newTesterAt(func() { a.rsWorksView(p) }, now)
	tb.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()
	if got := len(a.rsWorksShown(p)); got != n || !tt.HasText(zh.StatsWorks()) {
		tb.Fatalf("expected a mounted works list with %d titles, got %d: %q", n, got, tt.Texts())
	}
	return a, p, tt
}

func TestStatsWorksRefresh(t *testing.T) {
	a, p, tt := statsWorksRefreshFixture(t, 2)
	refresh := func() {
		touch()
		tt.Frame()
		tt.Frame()
	}
	initial := a.rsWorksShown(p)
	if got := initial[0].m.id; got != 2 {
		t.Fatalf("expected the longest read first, got %d", got)
	}
	checkRefreshCover(t, tt, initial[0].m)
	refresh()
	if got := a.rsWorksShown(p); len(got) != 2 || &got[0] != &initial[0] {
		t.Error("cover or unrelated content update replaced the ordering")
	}
	if allocs := testing.AllocsPerRun(10, func() { a.rsWorksShown(p) }); allocs != 0 {
		t.Errorf("reading unchanged works allocated %g times", allocs)
	}
	p.book = readstats.NewBook([]backend.StatsDay{{Date: a.now, Duration: 39 * time.Minute}}, time.UTC)
	refresh()
	if !tt.HasText(zh.StatsWorksSummaryTimed(2, zh.StatsDurationM(39), 0)) {
		t.Fatalf("daily report did not update the summary: %q", tt.Texts())
	}
	p.works.sort = statsByRecent
	refresh()
	if got := a.rsWorksShown(p)[0].m.id; got != 1 {
		t.Errorf("expected the most recent work first, got %d", got)
	}
	p.works.filter = statsShowDone
	refresh()
	if !tt.HasText(zh.StatsWorksFilterEmpty()) || tt.HasText("虚构作品1") {
		t.Fatalf("expected empty filter: %q", tt.Texts())
	}
	a.mangas[0] = &manga{id: 1, title: "完结作品", total: 1, status: backend.StatusCompleted}
	a.libraryRev++
	refresh()
	if !tt.HasText("完结作品") || tt.HasText("虚构作品2") {
		t.Fatalf("library change left stale rows: %q", tt.Texts())
	}
	p.log = &statsLog{loading: true}
	refresh()
	if tt.HasText("完结作品") || tt.HasText(zh.StatsWorksEmpty()) {
		t.Fatalf("unexpected rows while loading: %q", tt.Texts())
	}
	p.log.loading, p.log.err = false, errStatsIncomplete
	refresh()
	if !tt.HasText(zh.HomeStatsIncomplete()) {
		t.Fatalf("missing error: %q", tt.Texts())
	}
	p.log = a.statsLogOf(nil, []statsRead{{manga: 1, at: a.now.Unix(), read: true}})
	refresh()
	if !tt.HasText("完结作品") || !tt.HasText(zh.StatsWorksFootUntimed()) || tt.HasText(zh.HomeStatsIncomplete()) {
		t.Fatalf("replacement log was not reflected: %q", tt.Texts())
	}
	p.timed = false
	refresh()
	if tt.HasText(zh.StatsMetricTime()) || tt.HasText(zh.StatsWorksFootUntimed()) || !tt.HasText(zh.StatsWorksSummary(1, 0)) {
		t.Fatalf("stale timing columns, note or summary: %q", tt.Texts())
	}
	p.period = p.period.Step(-1)
	refresh()
	if !tt.HasText(zh.StatsWorksEmpty()) || tt.HasText("完结作品") {
		t.Fatalf("previous period left stale rows: %q", tt.Texts())
	}
	checkReactiveInvariants(t, tt)
}

func BenchmarkStatsWorksRefresh(b *testing.B) {
	for _, tc := range []struct {
		name string
		fn   func()
	}{{"cover", touchCovers}, {"content", touch}} {
		b.Run(tc.name, func(b *testing.B) {
			_, _, tt := statsWorksRefreshFixture(b, 1000)
			b.ReportAllocs()
			for b.Loop() {
				tc.fn()
				tt.Frame()
			}
		})
	}
}
