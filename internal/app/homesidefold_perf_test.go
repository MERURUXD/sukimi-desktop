package app

import (
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

// newHomeSideFoldPerfHarness builds a deterministic 200-manga Home screen at 1280x800@2x
// with all default cards populated (continue, week, stats, stale, later, random) for offscreen CPU measurements.
func newHomeSideFoldPerfHarness(tb testing.TB, width, height, scale float32, reduceMotion bool) (*app, *ui.Tester) {
	tb.Helper()
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.Local)
	a := newApp(loadConfig(tb.TempDir()), nil, func(func()) {})
	tb.Cleanup(a.stop)
	a.now = now
	a.screen = screenMain
	a.landing, a.section = sectionHome, sectionHome
	a.libraryLoaded = true
	a.libraryRev = 1
	a.marks.noUser = true
	a.downloads = &downloads{loaded: true, loading: true}

	const totalMangas = 200
	a.mangas = make([]*manga, 0, totalMangas)
	laterItems := make([]*manga, 0, 12)
	laterAt := make(map[int]int64, 12)
	for i := 1; i <= totalMangas; i++ {
		m := &manga{
			id:         i,
			title:      "虚构作品 " + strconv.Itoa(i),
			source:     "1",
			sourceName: "虚构图源",
			total:      20,
			unread:     5,
		}
		switch {
		case i <= 5:
			m.read = now.Add(-time.Duration(i*3) * time.Hour).Unix()
			m.everRead = true
			m.readName = "第 4 话"
		case i <= 25:
			// Stale halfway-read works (> StaleDays old).
			m.read = now.AddDate(0, 0, -(home.StaleDays + i)).Unix()
			m.everRead = true
			m.readName = "第 2 话"
		case i <= 37:
			// Later list works.
			laterItems = append(laterItems, m)
			laterAt[i] = now.Add(-time.Duration(i) * time.Hour).Unix()
		default:
			// Unstarted works for random picks.
			m.unread = 12
		}
		a.mangas = append(a.mangas, m)
	}
	a.laterList.items = laterItems
	a.marks.times = map[string]map[int]int64{marks.Later: laterAt}

	reads := make([]homeRead, 0, homeReads)
	for i := 1; i <= homeReads; i++ {
		m := a.mangas[i-1]
		ch := home.Chapter{
			ID:         i*100 + 4,
			Name:       "第 4 话",
			Number:     4,
			Pages:      24,
			LastPage:   10,
			LastReadAt: m.read,
		}
		reads = append(reads, homeRead{
			Reading: home.Reading{
				Manga:   m.id,
				Chapter: ch,
				Target:  home.Target{Chapter: ch, Started: true, Bar: true, Page: 11, Pct: 11.0 / 24.0},
			},
			title:      m.title,
			source:     m.source,
			author:     "虚构作者",
			sourceName: m.sourceName,
			status:     backend.StatusOngoing,
			unread:     m.unread,
			at:         m.read,
		})
	}

	weekUps := make([]home.Update, 0, 28)
	weekWorks := make(map[int]weekWork, 30)
	for i := 1; i <= 28; i++ {
		m := a.mangas[i-1]
		dayOff := (i - 1) % home.WeekDays
		at := time.Date(now.Year(), now.Month(), now.Day()-dayOff, 10+(i%8), 0, 0, 0, time.Local).Unix()
		weekUps = append(weekUps, home.Update{
			Manga:     m.id,
			Chapter:   "第 " + strconv.Itoa(5+i%4) + " 话",
			At:        at,
			ChapterID: 10000 + i,
		})
		weekWorks[m.id] = weekWork{title: m.title, source: m.source}
	}

	statReads := make([]statRead, 0, 240)
	for daysAgo := range 120 {
		for k := range 2 {
			id := 1 + (daysAgo*2+k)%30
			at := time.Date(now.Year(), now.Month(), now.Day()-daysAgo, 9+(k%6), 0, 0, 0, time.Local).Unix()
			statReads = append(statReads, statRead{
				StatRead: home.StatRead{Manga: id, At: at, Read: true},
			})
		}
	}

	a.homePage = &homePage{
		seed:    "perf-seed",
		gen:     1,
		loaded:  true,
		anyRead: true,
		reads:   reads,
		scroll:  ui.NewScrollState(),
		week: homeWeek{
			want:   home.Since(now, false),
			loaded: true,
			ups:    weekUps,
			works:  weekWorks,
			rev:    1,
		},
		stats: homeStats{
			reads:  statReads,
			gen:    1,
			loaded: true,
			rev:    1,
		},
	}

	tt := ui.NewTesterWith(a.view, width, height, ui.TesterOptions{
		Now:         now,
		Preferences: ui.Preferences{TextScale: 1, ReduceMotion: reduceMotion},
	})
	tt.SetScale(scale)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	// Settle initial mount and entrance animations before measuring sidebar fold.
	tt.Advance(2 * time.Second)
	tt.Frame()
	return a, tt
}

func countCardRemakesSince(tt *ui.Tester, since int) (total, cards int) {
	for _, rm := range tt.Remakes()[since:] {
		if rm.Remade() {
			total++
			if strings.Contains(rm.At, "homeedit.go") {
				cards++
			}
		}
	}
	return total, cards
}

func TestHomeSideFoldSkipsUnchangedCardRebuilds(t *testing.T) {
	// 1. At 1280x800@2x, folding, unfolding, and reversing mid-fold only rebuild cards whose discrete form changes.
	a, tt := newHomeSideFoldPerfHarness(t, 1280, 800, 2, false)
	defer tt.Close()

	// Fold sidebar.
	before := len(tt.Remakes())
	groupBefore := a.homePage.groupBuilds
	tt.Key(ui.Ctrl, ui.KeyB)
	for range 36 {
		tt.Frame()
	}
	totalFold, cardsFold := countCardRemakesSince(tt, before)
	if cardsFold > 6 || totalFold > 12 {
		t.Errorf("fold 1280x800: got totalRemakes=%d cardRemakes=%d, want total<=12 cards<=6", totalFold, cardsFold)
	}
	if got := a.homePage.groupBuilds - groupBefore; got != 0 {
		t.Errorf("fold 1280x800: groupLibrary ran %d times with unchanged revisions, want 0", got)
	}

	// Unfold sidebar.
	before = len(tt.Remakes())
	groupBefore = a.homePage.groupBuilds
	tt.Key(ui.Ctrl, ui.KeyB)
	for range 36 {
		tt.Frame()
	}
	totalUnfold, cardsUnfold := countCardRemakesSince(tt, before)
	if cardsUnfold > 6 || totalUnfold > 12 {
		t.Errorf("unfold 1280x800: got totalRemakes=%d cardRemakes=%d, want total<=12 cards<=6", totalUnfold, cardsUnfold)
	}
	if got := a.homePage.groupBuilds - groupBefore; got != 0 {
		t.Errorf("unfold 1280x800: groupLibrary ran %d times with unchanged revisions, want 0", got)
	}

	// Reverse mid-fold (start folding, turn back after 6 frames, settle).
	before = len(tt.Remakes())
	groupBefore = a.homePage.groupBuilds
	tt.Key(ui.Ctrl, ui.KeyB)
	for range 6 {
		tt.Frame()
	}
	tt.Key(ui.Ctrl, ui.KeyB)
	for range 36 {
		tt.Frame()
	}
	totalRev, cardsRev := countCardRemakesSince(tt, before)
	if cardsRev > 12 || totalRev > 20 {
		t.Errorf("mid-fold reversal 1280x800: got totalRemakes=%d cardRemakes=%d, want total<=20 cards<=12", totalRev, cardsRev)
	}
	if got := a.homePage.groupBuilds - groupBefore; got != 0 {
		t.Errorf("mid-fold reversal 1280x800: groupLibrary ran %d times with unchanged revisions, want 0", got)
	}

	// 2. When only non-form-changing cards (week) are visible, folding and unfolding trigger 0 card rebuilds.
	a2, tt2 := newHomeSideFoldPerfHarness(t, 1280, 800, 2, false)
	defer tt2.Close()
	a2.cfg.Home.Hidden = []string{"continue", "stats", "stale", "later", "random", "downloads", "month"}
	touch()
	tt2.Frame()
	tt2.Advance(time.Second)
	tt2.Frame()

	before = len(tt2.Remakes())
	tt2.Key(ui.Ctrl, ui.KeyB)
	for range 36 {
		tt2.Frame()
	}
	tt2.Key(ui.Ctrl, ui.KeyB)
	for range 36 {
		tt2.Frame()
	}
	if _, cards := countCardRemakesSince(tt2, before); cards != 0 {
		t.Errorf("non-form-changing week card rebuilt %d times across fold+unfold, want 0", cards)
	}
}

func TestHomeGroupLibraryCacheReusesAndInvalidates(t *testing.T) {
	a, tt := newHomeSideFoldPerfHarness(t, 1280, 800, 2, true)
	defer tt.Close()
	p := a.homePage

	base := p.groupBuilds
	if base == 0 {
		t.Fatalf("expected initial Home build to run groupLibrary at least once")
	}

	// Repeated homeCards calls with different widths but identical revisions must hit cache.
	for _, w := range []float32{960, 1020, 1100, 1140} {
		a.homeCards(p, w)
	}
	if p.groupBuilds != base {
		t.Errorf("width-only homeCards calls rebuilt groupLibrary %d times, want 0", p.groupBuilds-base)
	}

	// Each revision change must invalidate the cache.
	checkInvalidates := func(name string, mutate func()) {
		t.Helper()
		before := p.groupBuilds
		mutate()
		a.homeCards(p, 1100)
		if p.groupBuilds != before+1 {
			t.Errorf("%s: groupBuilds went from %d to %d, want +1", name, before, p.groupBuilds)
		}
	}
	checkInvalidates("libraryRev", func() { a.libraryRev++ })
	checkInvalidates("marks.rev", func() { a.marks.rev++ })
	checkInvalidates("shelfWrites.rev", func() { a.shelfWrites.rev++ })
	checkInvalidates("nsfwRevealed", func() { a.nsfwRevealed = !a.nsfwRevealed })

	// Un-versioned fixtures (libraryRev == 0) must bypass cross-frame caching so direct mutations remain visible.
	a.libraryRev = 0
	before := p.groupBuilds
	a.homeCards(p, 1100)
	a.homeCards(p, 1100)
	if p.groupBuilds != before+2 {
		t.Errorf("libraryRev==0: groupBuilds went from %d to %d, want +2 (bypass cache)", before, p.groupBuilds)
	}
}

func saveSideFoldShot(tb testing.TB, dir, name string, tt *ui.Tester) {
	tb.Helper()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		tb.Fatalf("mkdir %s: %v", dir, err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		tb.Fatalf("create %s: %v", name, err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		tb.Fatalf("encode %s: %v", name, err)
	}
}

func BenchmarkHomeSideFoldOffscreen(b *testing.B) {
	const framesPerRound = 36
	const rounds = 3
	shotDir := os.Getenv("SUKIMI_HOME_SIDEFOLD_SHOTS_DIR")

	for _, tc := range []struct {
		name         string
		reduceMotion bool
	}{
		{name: "home_200_sideFold_anim_2x", reduceMotion: false},
		{name: "home_200_sideFold_reduceMotion_2x", reduceMotion: true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			type roundStats struct {
				over167     int
				remakes     int
				cardRemakes int
				madePerF    float64
				kibPerF     float64
				allocsPerF  float64
				p95Ms       float64
				maxMs       float64
				avgMs       float64
			}
			results := make([]roundStats, 0, rounds)

			for r := range rounds {
				a, tt := newHomeSideFoldPerfHarness(b, 1280, 800, 2, tc.reduceMotion)
				if r == 0 && !tc.reduceMotion {
					saveSideFoldShot(b, shotDir, "home_open.png", tt)
				}

				beforeRemakes := len(tt.Remakes())
				beforeMade := tt.Stats().Made
				runtime.GC()
				var m0, m1 runtime.MemStats
				runtime.ReadMemStats(&m0)

				tt.Key(ui.Ctrl, ui.KeyB)
				durations := make([]time.Duration, 0, framesPerRound)
				over167 := 0
				var sumDur time.Duration
				for range framesPerRound {
					t0 := time.Now()
					tt.Frame()
					d := time.Since(t0)
					durations = append(durations, d)
					sumDur += d
					if d > 16700*time.Microsecond {
						over167++
					}
				}

				runtime.ReadMemStats(&m1)
				if r == 0 && !tc.reduceMotion {
					saveSideFoldShot(b, shotDir, "home_folded.png", tt)
				}

				allRemakes := tt.Remakes()[beforeRemakes:]
				remakes, cardRemakes := 0, 0
				for _, rm := range allRemakes {
					if rm.Remade() {
						remakes++
						if strings.Contains(rm.At, "homeedit.go") {
							cardRemakes++
						}
					}
				}
				made := tt.Stats().Made - beforeMade
				var allocBytes, mallocs uint64
				if m1.TotalAlloc >= m0.TotalAlloc {
					allocBytes = m1.TotalAlloc - m0.TotalAlloc
				}
				if m1.Mallocs >= m0.Mallocs {
					mallocs = m1.Mallocs - m0.Mallocs
				}
				slices.Sort(durations)
				p95 := durations[(len(durations)*95)/100]
				maxD := durations[len(durations)-1]
				results = append(results, roundStats{
					over167:     over167,
					remakes:     remakes,
					cardRemakes: cardRemakes,
					madePerF:    float64(made) / framesPerRound,
					kibPerF:     float64(allocBytes) / framesPerRound / 1024.0,
					allocsPerF:  float64(mallocs) / framesPerRound,
					p95Ms:       float64(p95.Microseconds()) / 1000.0,
					maxMs:       float64(maxD.Microseconds()) / 1000.0,
					avgMs:       float64(sumDur.Microseconds()) / framesPerRound / 1000.0,
				})
				_ = a
				tt.Close()
			}

			medInt := func(get func(roundStats) int) int {
				xs := make([]int, len(results))
				for i, r := range results {
					xs[i] = get(r)
				}
				slices.Sort(xs)
				return xs[len(xs)/2]
			}
			medF := func(get func(roundStats) float64) float64 {
				xs := make([]float64, len(results))
				for i, r := range results {
					xs[i] = get(r)
				}
				slices.Sort(xs)
				return xs[len(xs)/2]
			}
			b.ReportMetric(float64(medInt(func(r roundStats) int { return r.over167 })), "over16.7ms")
			b.ReportMetric(float64(medInt(func(r roundStats) int { return r.remakes })), "remakes")
			b.ReportMetric(float64(medInt(func(r roundStats) int { return r.cardRemakes })), "card_remakes")
			b.ReportMetric(medF(func(r roundStats) float64 { return r.madePerF }), "made/f")
			b.ReportMetric(medF(func(r roundStats) float64 { return r.kibPerF }), "KiB/f")
			b.ReportMetric(medF(func(r roundStats) float64 { return r.allocsPerF }), "allocs/f")
			b.ReportMetric(medF(func(r roundStats) float64 { return r.avgMs }), "avg_ms")
			b.ReportMetric(medF(func(r roundStats) float64 { return r.p95Ms }), "p95_ms")
			b.ReportMetric(medF(func(r roundStats) float64 { return r.maxMs }), "max_ms")
		})
	}
}
