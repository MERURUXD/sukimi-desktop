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
	"github.com/MERURUXD/sukimi-desktop/locales"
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

// TestHomeContinueButtonsTextScaleAndFormAlignment verifies:
// 1. contButtons uses explicit style.FontSize(fontBody), so real laid-out button widths stay identical across TextScale 1.0/1.25/1.5.
// 2. contForm, contSig, and rendered contTwo thumbnails stay aligned across locales (zh-Hans/en/ja), TextScale 1.0/1.25/1.5, and bidirectional sidebar fold.
func TestHomeContinueButtonsTextScaleAndFormAlignment(t *testing.T) {
	scales := []float32{1.0, 1.25, 1.5}
	for _, loc := range []string{"zh-Hans", "en", "ja"} {
		t.Run(loc, func(t *testing.T) {
			msgs := locales.In(loc)
			var baseContW, baseDetailW float32

			for _, sc := range scales {
				a, tt := newHomeSideFoldPerfHarness(t, 1020, 760, 1, false)
				a.cfg.Home.Hidden = []string{"week", "stats", "stale", "later", "random", "downloads", "month"}
				tt.SetLocale(loc)
				tt.SetPreferences(ui.Preferences{TextScale: sc, ReduceMotion: false})
				touch()
				tt.Frame()
				tt.Advance(time.Second)
				tt.Frame()

				card, ok := tt.Find(msgs.HomeModuleContinue())
				if !ok {
					tt.Close()
					t.Fatalf("scale=%v: missing Continue card %q", sc, msgs.HomeModuleContinue())
				}
				if tier := contTierFor(card.W); tier != contTwo {
					tt.Close()
					t.Fatalf("scale=%v: cardW=%v tier=%v, want contTwo", sc, card.W, tier)
				}

				lead := a.homeManga(a.homePage.reads[0])
				contLabel := msgs.HomeContinueAction("other", lead.title, a.homePage.reads[0].Target.Chapter.Name)
				detailLabel := msgs.HomeMangaDetails(lead.title)
				var contRect, detailRect ui.Rect
				foundCont, foundDetail := false, false
				for _, acc := range tt.AccessAll() {
					if acc.Role != ui.RoleButton {
						continue
					}
					if acc.Name == contLabel && acc.Bounds.H <= ctrlH+4 {
						contRect, foundCont = acc.Bounds, true
					}
					if acc.Name == detailLabel && acc.Bounds.H <= ctrlH+4 {
						detailRect, foundDetail = acc.Bounds, true
					}
				}
				if !foundCont || !foundDetail {
					tt.Close()
					t.Fatalf("scale=%v: missing buttons foundCont=%v foundDetail=%v", sc, foundCont, foundDetail)
				}
				if sc == 1.0 {
					baseContW, baseDetailW = contRect.W, detailRect.W
				} else {
					if contRect.W != baseContW || detailRect.W != baseDetailW {
						tt.Close()
						t.Fatalf("scale=%v: button widths changed (cont=%.2f vs %.2f, detail=%.2f vs %.2f)", sc, contRect.W, baseContW, detailRect.W, baseDetailW)
					}
				}

				// Verify rendered thumbnail count matches contForm and contTwoThumbs, with zero overlap.
				wantThumbs := a.contTwoThumbs(a.homePage, card.W, contTwo, msgs)
				gotThumbs := 0
				for i := 1; i < len(a.homePage.reads); i++ {
					m := a.homeManga(a.homePage.reads[i])
					if acc, ok := tt.AccessByRole(ui.RoleButton, msgs.HomeSwitchManga(m.title)); ok {
						gotThumbs++
						if detailRect.X+detailRect.W >= acc.Bounds.X {
							tt.Close()
							t.Fatalf("scale=%v: Details %+v overlaps thumb %+v", sc, detailRect, acc.Bounds)
						}
					}
				}
				if gotThumbs != wantThumbs {
					tt.Close()
					t.Fatalf("scale=%v cardW=%.1f: rendered thumbs=%d, want %d", sc, card.W, gotThumbs, wantThumbs)
				}
				wantForm := formOf(false, contTwo, " ", wantThumbs)
				if gotForm := a.contForm(a.homePage, card.W); gotForm != wantForm {
					tt.Close()
					t.Fatalf("scale=%v: contForm=%+v, want %+v", sc, gotForm, wantForm)
				}

				// Bidirectional sidebar fold (open -> folded -> open):
				// card rebuild count must match form change (0 if form unchanged, <=1 per direction if form changed).
				openForm := a.contForm(a.homePage, card.W)
				before := len(tt.Remakes())
				tt.Key(ui.Ctrl, ui.KeyB)
				for range 36 {
					tt.Frame()
				}
				_, foldCards := countCardRemakesSince(tt, before)
				foldedCard, ok := tt.Find(msgs.HomeModuleContinue())
				if !ok {
					tt.Close()
					t.Fatalf("scale=%v: missing Continue card after fold", sc)
				}
				foldedForm := a.contForm(a.homePage, foldedCard.W)
				wantFoldCards := 0
				if openForm != foldedForm {
					wantFoldCards = 1
				}
				if foldCards != wantFoldCards {
					tt.Close()
					t.Errorf("scale=%v open->fold: cardRemakes=%d, want %d (openForm=%+v foldedForm=%+v)", sc, foldCards, wantFoldCards, openForm, foldedForm)
				}

				before = len(tt.Remakes())
				tt.Key(ui.Ctrl, ui.KeyB)
				for range 36 {
					tt.Frame()
				}
				_, unfoldCards := countCardRemakesSince(tt, before)
				if unfoldCards != wantFoldCards {
					tt.Close()
					t.Errorf("scale=%v fold->open: cardRemakes=%d, want %d (openForm=%+v foldedForm=%+v)", sc, unfoldCards, wantFoldCards, openForm, foldedForm)
				}
				tt.Close()
			}
		})
	}
}

// TestHomeWeekHeadMetricsCacheZeroThrashWhenMetaHidden verifies that when showMeta=false
// on a non-compact Week card (weekBlock/weekSig pass sum while weekHeaderActions passes ""),
// neither headMetrics nor headMetaW thrashes across repeated touch() calls and sidebar folds.
func TestHomeWeekHeadMetricsCacheZeroThrashWhenMetaHidden(t *testing.T) {
	// Window width 845 with open sidebar puts Week card inner width at ~521 (>= weekCompactAt 520).
	// Populate all 3 lanes (favorite, updates, recent) so the header summary does not fit (showMeta=false).
	a, tt := newHomeSideFoldPerfHarness(t, 845, 760, 1, false)
	defer tt.Close()
	a.cfg.Home.Hidden = []string{"continue", "stats", "stale", "later", "random", "downloads", "month"}
	a.homePage.week.reads = []home.WeekRead{
		{Manga: 50, At: a.now.Unix()},
		{Manga: 51, At: a.now.Add(-24 * time.Hour).Unix()},
	}
	a.homePage.week.readsFull = true
	a.homePage.week.oldestRead = a.now.Unix()
	a.homePage.week.rev++
	a.shell.locale = func() string { return "en" }
	tt.SetLocale("en")
	touch()
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	msgs := locales.In("en")
	card, ok := tt.Find(msgs.HomeModuleWeek())
	if !ok {
		t.Fatalf("missing Week card %q", msgs.HomeModuleWeek())
	}
	innerW := card.W - 2*homeCardPad
	if innerW < weekCompactAt {
		t.Fatalf("expected non-compact Week card (innerW=%.1f >= %d)", innerW, weekCompactAt)
	}
	wk := &a.homePage.week
	lanes := a.weekLanes(a.homePage)
	stats := home.WeekDayStats(lanes)
	sum := homeWeekSummary(msgs, lanes, home.Partial([]int64{wk.oldestRead}, wk.readsFull, a.now))
	if sum == "" {
		t.Fatalf("expected non-empty week summary")
	}
	lay := a.weekHeadLayout(msgs, wk, lanes, stats, sum, innerW, false)
	if lay.showMeta {
		t.Fatalf("expected showMeta=false at innerW=%.1f (lanes=%d sum=%q titleW=%.1f metaW=%.1f metrics=%+v)", innerW, len(lanes), sum, wk.headMetrics.titleW, wk.headMetaW, wk.headMetrics.metrics)
	}

	// Repeated touch() + frames and multiple fold/unfold cycles must not re-shape title/legend/meta.
	baseHeadBuilds := wk.headBuilds
	baseMetaBuilds := wk.headMetaBuilds
	for range 8 {
		touch()
		tt.Frame()
	}
	for range 2 {
		tt.Key(ui.Ctrl, ui.KeyB)
		for range 36 {
			tt.Frame()
		}
		tt.Key(ui.Ctrl, ui.KeyB)
		for range 36 {
			tt.Frame()
		}
	}
	if wk.headBuilds != baseHeadBuilds {
		t.Errorf("weekHeadLayout re-shaped title/legend metrics %d times with unchanged data, want 0", wk.headBuilds-baseHeadBuilds)
	}
	if wk.headMetaBuilds != baseMetaBuilds {
		t.Errorf("weekHeadLayout re-shaped metaW %d times with unchanged summary, want 0", wk.headMetaBuilds-baseMetaBuilds)
	}
}

// TestHomeWeekBarTooltipTracksLiveGeometryAndSyncsHover verifies that when hovering a compact
// weekBarChart column and then resizing the window or folding the sidebar without moving the mouse,
// weekTip stays within chart bounds and synchronizes its position and hovered day/kind.
func TestHomeWeekBarTooltipTracksLiveGeometryAndSyncsHover(t *testing.T) {
	a, tt := newHomeSideFoldPerfHarness(t, 700, 760, 1, true)
	defer tt.Close()
	a.cfg.Home.Hidden = []string{"continue", "stats", "stale", "later", "random", "downloads", "month"}
	tt.SetLocale("en")
	touch()
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	msgs := locales.In("en")
	chartAcc, ok := tt.AccessByRole(ui.RoleGroup, msgs.HomeWeekDayRegionLabel())
	if !ok {
		t.Fatalf("missing weekChart region %q", msgs.HomeWeekDayRegionLabel())
	}
	chart := chartAcc.Bounds
	if chart.W >= weekCompactAt {
		t.Fatalf("expected compact weekChart width < %d, got %.1f", weekCompactAt, chart.W)
	}

	// Hover near the right-most column (day 6) at the vertical midpoint of the chart.
	px := chart.X + chart.W - 8
	py := chart.Y + chart.H*0.5
	tt.MoveTo(ui.Point{X: px, Y: py})
	tt.Frame()

	days := home.Days(a.now)
	findTipDate := func(day int) (ui.Rect, bool) {
		dayName := homeWeekDayName(msgs, days[day].Date, day)
		date := homeDateShort(msgs, days[day].Date)
		if r, ok := tt.Find(dayName + " " + date); ok {
			return r, true
		}
		return tt.Find(dayName + " · " + date)
	}
	tipBefore, ok := findTipDate(home.WeekDays - 1)
	if !ok {
		t.Fatalf("expected weekTip for day 6 to appear on hover at (%.1f, %.1f); texts=%q", px, py, tt.Texts())
	}
	if tipBefore.X < chart.X-0.5 || tipBefore.X+tipBefore.W > chart.X+chart.W+0.5 {
		t.Fatalf("initial weekTip text %+v outside chart %+v", tipBefore, chart)
	}

	// Resize narrower (keeping compact mode) WITHOUT moving the pointer:
	// the stationary pointer is now outside the shrunken chart, so hover must clear rather than point at a stale column.
	tt.Resize(600, 760)
	tt.Frame()
	tt.Frame()
	if _, stillOpen := findTipDate(home.WeekDays - 1); stillOpen {
		t.Errorf("expected weekTip to dismiss when chart shrank away from stationary pointer")
	}

	// Now hover near the middle column (day 3) and resize wider (still compact) without moving pointer.
	chartAcc, ok = tt.AccessByRole(ui.RoleGroup, msgs.HomeWeekDayRegionLabel())
	if !ok {
		t.Fatalf("missing weekChart after shrink")
	}
	chart = chartAcc.Bounds
	px = chart.X + chart.W*0.5
	py = chart.Y + chart.H*0.5
	tt.MoveTo(ui.Point{X: px, Y: py})
	tt.Frame()
	if _, ok := findTipDate(3); !ok {
		t.Fatalf("expected weekTip for day 3 on hover at center; texts=%q", tt.Texts())
	}

	tt.Resize(720, 760)
	tt.Frame()
	tt.Frame()
	chartAfterAcc, ok := tt.AccessByRole(ui.RoleGroup, msgs.HomeWeekDayRegionLabel())
	if !ok {
		t.Fatalf("missing weekChart after widen")
	}
	chartAfter := chartAfterAcc.Bounds
	// Verify the tooltip's day matches the column now under the stationary pointer and stays inside chart bounds.
	colGap := float32(weekSlotGap)
	cw := (chartAfter.W - float32(home.WeekDays-1)*colGap) / float32(home.WeekDays)
	pitch := cw + colGap
	wantDay := min(max(int((px-chartAfter.X)/pitch), 0), home.WeekDays-1)
	tipAfter, ok := findTipDate(wantDay)
	if !ok {
		t.Fatalf("after resize, expected weekTip to show synced day %d (%q); texts=%q", wantDay, homeDateShort(msgs, days[wantDay].Date), tt.Texts())
	}
	if tipAfter.X < chartAfter.X-0.5 || tipAfter.X+tipAfter.W > chartAfter.X+chartAfter.W+0.5 {
		t.Errorf("resized weekTip %+v outside widened chart %+v", tipAfter, chartAfter)
	}

	// Also verify sidebar fold keeps tooltip within bounds or cleanly dismisses if pointer leaves chart.
	tt.Key(ui.Ctrl, ui.KeyB)
	tt.Frame()
	tt.Frame()
	if chartFoldAcc, ok := tt.AccessByRole(ui.RoleGroup, msgs.HomeWeekDayRegionLabel()); ok {
		chartFold := chartFoldAcc.Bounds
		for d := range home.WeekDays {
			if tipFold, ok := findTipDate(d); ok {
				if tipFold.X < chartFold.X-0.5 || tipFold.X+tipFold.W > chartFold.X+chartFold.W+0.5 {
					t.Errorf("folded weekTip %+v outside folded chart %+v", tipFold, chartFold)
				}
			}
		}
	}
}

// TestHomeDownloadsLiveColumnWidthNeverOverflows verifies that downloadsBlock's live colW
// divides liveW by the fixed rendered cols count, preventing overflow when liveW narrows below homeDLFit.
func TestHomeDownloadsLiveColumnWidthNeverOverflows(t *testing.T) {
	a, tt := newHomeSideFoldPerfHarness(t, 1280, 800, 1, false)
	defer tt.Close()
	a.cfg.Home.Hidden = []string{"continue", "week", "stats", "stale", "later", "random", "month"}
	a.cfg.Home.Size = map[string]home.Span{"downloads": home.Full}
	queue := make([]download, 0, 8)
	for i := 1; i <= 8; i++ {
		queue = append(queue, download{
			manga:   i,
			chapter: 100 + i,
			title:   "Download " + strconv.Itoa(i),
			name:    "Ch " + strconv.Itoa(i),
			state:   backend.DownloadQueued,
			source:  "1",
		})
	}
	a.downloads = &downloads{loaded: true, loading: true, running: true, queue: queue}
	tt.SetLocale("en")
	touch()
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	msgs := locales.In("en")
	if _, ok := tt.Find(msgs.HomeModuleDownloads()); !ok {
		t.Fatalf("missing Downloads card")
	}
	// Fold and unfold across widths near the 2<->1 column threshold (innerW ~ 704).
	tt.Resize(960, 800)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyB)
	for range 36 {
		tt.Frame()
		cRect, ok := tt.Find(msgs.HomeModuleDownloads())
		if !ok {
			continue
		}
		for i := 1; i <= 8; i++ {
			if row, ok := tt.Find("Download " + strconv.Itoa(i)); ok {
				if row.X+row.W > cRect.X+cRect.W+1 {
					t.Fatalf("download row %d %+v overflows card %+v", i, row, cRect)
				}
			}
		}
	}
}

// TestHomeStatsHiddenSidePanelTakesZeroWidth verifies that when statsSide(to) != statsSide(other),
// the mounted-but-hidden statsTop (in() == 0) occupies zero layout width and does not steal room.
func TestHomeStatsHiddenSidePanelTakesZeroWidth(t *testing.T) {
	a, tt := newHomeSideFoldPerfHarness(t, 1280, 800, 1, false)
	defer tt.Close()
	a.cfg.Home.Hidden = []string{"continue", "week", "stale", "later", "random", "downloads", "month"}
	a.cfg.Home.Size = map[string]home.Span{"stats": home.Full}
	tt.SetLocale("en")
	touch()
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	msgs := locales.In("en")
	// Fold sidebar (widening stats card across statsSide threshold), then unfold back.
	// At the final frame of unfolding back to narrow, statsTop must either be unmounted or have 0 width.
	tt.Resize(1120, 800)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyB) // fold (wider -> statsSide=true)
	for range 36 {
		tt.Frame()
	}
	tt.Key(ui.Ctrl, ui.KeyB) // unfold (narrower -> statsSide=false)
	for range 36 {
		tt.Frame()
	}
	if topAcc, ok := tt.AccessByRole(ui.RoleGroup, msgs.HomeStatsTop()); ok && topAcc.Bounds.W > 0.5 {
		t.Errorf("hidden statsTop still occupies width %.1f after unfolding to narrow width", topAcc.Bounds.W)
	}
}

// TestHomeCardInnerWTracksResizeAfterFoldFormChange verifies that after a sidebar fold changes a card's
// discrete form and settles, subsequent window resizes still update live inner geometry for every card
// using cardInnerW (continue plain/empty, week compact, downloads, stats) as well as homeTileRow.
func TestHomeCardInnerWTracksResizeAfterFoldFormChange(t *testing.T) {
	settle := func(tt *ui.Tester) {
		for range 45 {
			tt.Frame()
		}
		tt.Advance(2 * time.Second)
		tt.Frame()
	}

	t.Run("continue_plain_1280_to_1317", func(t *testing.T) {
		a, tt := newHomeSideFoldPerfHarness(t, 1280, 800, 1, false)
		defer tt.Close()
		msgs := locales.In("zh-Hans")

		// Fold sidebar at 1280 (continue changes form from contTwo -> contThree), wait to settle.
		tt.Key(ui.Ctrl, ui.KeyB)
		settle(tt)

		// Widen window to 1317 without rebuilding the card.
		tt.Resize(1317, 800)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()

		cardAcc, ok := tt.AccessByRole(ui.RoleGroup, msgs.HomeModuleContinue())
		if !ok {
			t.Fatalf("missing continue card after resize")
		}
		card := cardAcc.Bounds
		shelfHead, ok := tt.Find(msgs.HomeAlsoReading())
		if !ok {
			t.Fatalf("missing contShelfHead after resize")
		}
		heroLabel := msgs.HomeMangaDetails(a.mangas[0].title)
		heroAcc, ok := tt.AccessByRole(ui.RoleButton, heroLabel)
		if !ok {
			t.Fatalf("missing continue lead cover button after resize")
		}
		unreadBefore, ok := tt.Find(msgs.HomeUnreadChapters(a.homePage.reads[0].unread))
		if !ok {
			t.Fatalf("missing continue unread text after resize")
		}
		glowBefore := a.homePage.contGlow

		// Force a clean rebuild at 1317 and compare geometry.
		a.homePage.rebuilds++
		touch()
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()

		shelfHeadRef, ok := tt.Find(msgs.HomeAlsoReading())
		if !ok {
			t.Fatalf("missing contShelfHead after rebuild")
		}
		heroRefAcc, ok := tt.AccessByRole(ui.RoleButton, heroLabel)
		if !ok {
			t.Fatalf("missing continue lead cover button after rebuild")
		}
		unreadRef, ok := tt.Find(msgs.HomeUnreadChapters(a.homePage.reads[0].unread))
		if !ok {
			t.Fatalf("missing continue unread text after rebuild")
		}
		glowRef := a.homePage.contGlow

		if absFloat32(shelfHead.X-shelfHeadRef.X) > 1 {
			t.Errorf("contShelfHead.X stayed stale after post-fold resize: got %.1f, want %.1f (cardW=%.1f)", shelfHead.X, shelfHeadRef.X, card.W)
		}
		if absFloat32(heroAcc.Bounds.X-heroRefAcc.Bounds.X) > 1 {
			t.Errorf("continue cover X stayed stale after post-fold resize: got %.1f, want %.1f", heroAcc.Bounds.X, heroRefAcc.Bounds.X)
		}
		if absFloat32(unreadBefore.X-unreadRef.X) > 1 {
			t.Errorf("continue infoW unread X stayed stale after post-fold resize: got %.1f, want %.1f", unreadBefore.X, unreadRef.X)
		}
		if absFloat32(glowBefore.x-glowRef.x) > 1 {
			t.Errorf("contAura glow center X stayed stale after post-fold resize: got %.1f, want %.1f", glowBefore.x, glowRef.x)
		}
	})

	t.Run("continue_empty", func(t *testing.T) {
		a, tt := newHomeSideFoldPerfHarness(t, 820, 800, 1, false)
		defer tt.Close()
		a.cfg.Home.Hidden = []string{"week", "stats", "stale", "later", "random", "downloads", "month"}
		a.homePage.reads = nil
		touch()
		settle(tt)
		msgs := locales.In("zh-Hans")

		// Fold sidebar across contCompact -> contTwo threshold, settle, then widen by 60 DIP.
		tt.Key(ui.Ctrl, ui.KeyB)
		settle(tt)
		tt.Resize(880, 800)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()

		titleBefore, ok := tt.Find(msgs.HomeCaughtUpTitle())
		if !ok {
			t.Fatalf("missing contEmpty title after resize")
		}
		a.homePage.rebuilds++
		touch()
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()

		titleRef, ok := tt.Find(msgs.HomeCaughtUpTitle())
		if !ok {
			t.Fatalf("missing contEmpty title after rebuild")
		}
		if absFloat32(titleBefore.W-titleRef.W) > 1 || absFloat32(titleBefore.H-titleRef.H) > 1 {
			t.Errorf("contEmpty title stayed stale after post-fold resize: got %+v, want %+v", titleBefore, titleRef)
		}
	})

	t.Run("week_compact", func(t *testing.T) {
		a, tt := newHomeSideFoldPerfHarness(t, 760, 800, 1, false)
		defer tt.Close()
		a.cfg.Home.Hidden = []string{"continue", "stats", "stale", "later", "random", "downloads", "month"}
		a.cfg.Home.Size = map[string]home.Span{"week": home.Full}
		a.cfg.SidebarFolded = true
		touch()
		settle(tt)
		msgs := locales.In("zh-Hans")

		// Unfold sidebar: week crosses full -> compact (weekCompactAt=540).
		tt.Key(ui.Ctrl, ui.KeyB)
		settle(tt)

		// Widen window by 40 DIP while staying compact.
		tt.Resize(800, 800)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()

		chartBefore, ok := tt.AccessByRole(ui.RoleGroup, msgs.HomeWeekDayRegionLabel())
		if !ok {
			t.Fatalf("missing compact weekChart after resize")
		}
		a.homePage.rebuilds++
		touch()
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()

		chartRef, ok := tt.AccessByRole(ui.RoleGroup, msgs.HomeWeekDayRegionLabel())
		if !ok {
			t.Fatalf("missing compact weekChart after rebuild")
		}
		if absFloat32(chartBefore.Bounds.W-chartRef.Bounds.W) > 1 {
			t.Errorf("compact weekChart width stayed stale after post-fold resize: got %.1f, want %.1f", chartBefore.Bounds.W, chartRef.Bounds.W)
		}
	})

	t.Run("downloads", func(t *testing.T) {
		a, tt := newHomeSideFoldPerfHarness(t, 960, 800, 1, false)
		defer tt.Close()
		a.cfg.Home.Hidden = []string{"continue", "week", "stats", "stale", "later", "random", "month"}
		a.cfg.Home.Size = map[string]home.Span{"downloads": home.Full}
		queue := make([]download, 0, 8)
		for i := 1; i <= 8; i++ {
			queue = append(queue, download{
				manga:   i,
				chapter: 200 + i,
				title:   "DL Item " + strconv.Itoa(i),
				name:    "Ch " + strconv.Itoa(i),
				state:   backend.DownloadQueued,
				source:  "1",
			})
		}
		a.downloads = &downloads{loaded: true, loading: true, running: true, queue: queue}
		touch()
		settle(tt)

		// Fold sidebar at 960 (downloads crosses 1 -> 2 columns), settle, then widen to 1020.
		tt.Key(ui.Ctrl, ui.KeyB)
		settle(tt)
		tt.Resize(1020, 800)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()

		col2Before, ok := tt.Find("DL Item 5")
		if !ok {
			t.Fatalf("missing second-column download item after resize")
		}
		a.homePage.rebuilds++
		touch()
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()

		col2Ref, ok := tt.Find("DL Item 5")
		if !ok {
			t.Fatalf("missing second-column download item after rebuild")
		}
		if absFloat32(col2Before.X-col2Ref.X) > 1 {
			t.Errorf("downloads col 2 X stayed stale after post-fold resize: got %.1f, want %.1f", col2Before.X, col2Ref.X)
		}
	})

	t.Run("stats", func(t *testing.T) {
		a, tt := newHomeSideFoldPerfHarness(t, 1540, 800, 1, false)
		defer tt.Close()
		a.cfg.Home.Hidden = []string{"continue", "week", "stale", "later", "random", "downloads", "month"}
		a.cfg.Home.Size = map[string]home.Span{"stats": home.Full}
		touch()
		settle(tt)
		msgs := locales.In("zh-Hans")

		// Fold sidebar at 1540 (crosses statsSide threshold: open inner < 1340, folded inner >= 1340).
		tt.Key(ui.Ctrl, ui.KeyB)
		settle(tt)
		tt.Resize(1600, 800)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()

		topBefore, ok := tt.AccessByRole(ui.RoleGroup, msgs.HomeStatsTop())
		if !ok {
			t.Fatalf("missing statsTop after fold+resize")
		}
		a.homePage.rebuilds++
		touch()
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()

		topRef, ok := tt.AccessByRole(ui.RoleGroup, msgs.HomeStatsTop())
		if !ok {
			t.Fatalf("missing statsTop after rebuild")
		}
		if absFloat32(topBefore.Bounds.X-topRef.Bounds.X) > 1 || absFloat32(topBefore.Bounds.W-topRef.Bounds.W) > 1 {
			t.Errorf("statsTop stayed stale after post-fold resize: got %+v, want %+v", topBefore.Bounds, topRef.Bounds)
		}
	})

	t.Run("tiles_mid_and_post_fold", func(t *testing.T) {
		a, tt := newHomeSideFoldPerfHarness(t, 1050, 800, 1, false)
		defer tt.Close()
		a.cfg.Home.Hidden = []string{"continue", "week", "stats", "later", "random", "downloads", "month"}
		a.cfg.Home.Size = map[string]home.Span{"stale": home.Full}
		touch()
		settle(tt)
		msgs := locales.In("zh-Hans")

		// Start folding (crosses homeTileCount threshold), then resize mid-fold without crossing another threshold.
		tt.Key(ui.Ctrl, ui.KeyB)
		for range 6 {
			tt.Frame()
		}
		// Measure the first tile (at the left edge, unclipped by the card's Overflow(Clip)) so we observe
		// the true row width during the fold animation.
		firstTitle := a.mangas[5].title
		tileBefore, ok := tt.AccessByRole(ui.RoleListItem, firstTitle)
		if !ok {
			t.Fatalf("missing first stale tile %q mid-fold before resize", firstTitle)
		}
		tt.Resize(1087, 800)
		tt.Frame()
		tt.Frame()
		tileMid, ok := tt.AccessByRole(ui.RoleListItem, firstTitle)
		if !ok {
			t.Fatalf("missing first stale tile %q mid-fold after resize", firstTitle)
		}
		// Still in the same 6-column form: +37 DIP target width adds 37/6 ≈ 6.17 DIP per tile.
		wantDelta := float32(37) / float32(homeTileCount(a.pageRoom(1087)-2*homeCardPad))
		if gotDelta := tileMid.Bounds.W - tileBefore.Bounds.W; absFloat32(gotDelta-wantDelta) > 1 {
			t.Errorf("homeTileRow mid-fold tile width delta: got %.2f, want %.2f (before=%.2f mid=%.2f)", gotDelta, wantDelta, tileBefore.Bounds.W, tileMid.Bounds.W)
		}

		// Settle fold, then resize again after fold ends.
		settle(tt)
		tt.Resize(1124, 800)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()

		cardAcc, ok := tt.AccessByRole(ui.RoleGroup, msgs.HomeModuleStale())
		if !ok {
			t.Fatalf("missing stale card after post-fold resize")
		}
		listAfter, ok := tt.AccessByRole(ui.RoleList, "")
		if !ok {
			t.Fatalf("missing tile row list after post-fold resize")
		}
		wantAfterW := cardAcc.Bounds.W - 2*homeCardPad
		if absFloat32(listAfter.Bounds.W-wantAfterW) > 1 {
			t.Errorf("homeTileRow width after post-fold resize: got %.1f, want %.1f", listAfter.Bounds.W, wantAfterW)
		}
	})
}

// TestHomeStatsHeatMapHoverSyncsOnFoldAndResize verifies that hovering a heatmap cell and then
// folding the sidebar or shrinking the window updates or clears the tooltip instead of leaving it stale.
func TestHomeStatsHeatMapHoverSyncsOnFoldAndResize(t *testing.T) {
	a, tt := newHomeSideFoldPerfHarness(t, 1440, 800, 1, false)
	defer tt.Close()
	a.cfg.Home.Hidden = []string{"continue", "week", "stale", "later", "random", "downloads", "month"}
	a.cfg.Home.Size = map[string]home.Span{"stats": home.Full}
	tt.SetLocale("en")
	touch()
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()

	msgs := locales.In("en")
	heatAcc, ok := tt.AccessByRole(ui.RoleImage, msgs.HomeStatsHeatAria(msgs.HomeStatsRangeYear()))
	if !ok {
		t.Fatalf("missing heatmap element")
	}
	heat := heatAcc.Bounds
	// Hover near the right-most column (today's week) of the heatmap.
	px := heat.X + heat.W - heatCell/2
	py := heat.Y + heatTop + heatCell/2
	tt.MoveTo(ui.Point{X: px, Y: py})
	tt.Frame()

	hasHeatTip := func() bool {
		for _, s := range tt.Texts() {
			if s == msgs.HomeStatsDayNone() || s == msgs.HomeStatsDayRead(2) || strings.HasPrefix(s, msgs.HomeStatsTodayPrefix()) {
				return true
			}
		}
		return false
	}
	if !hasHeatTip() {
		t.Fatalf("expected heatTip to open on hover at (%.1f, %.1f); texts=%q", px, py, tt.Texts())
	}

	// Fold sidebar without moving the pointer: the heatmap shifts left with the sidebar,
	// so the stationary pointer near the old right edge is now outside the heatmap and the tooltip must dismiss.
	tt.Key(ui.Ctrl, ui.KeyB)
	for range 45 {
		tt.Frame()
	}
	tt.Advance(time.Second)
	tt.Frame()
	if hasHeatTip() {
		t.Errorf("expected heatTip to dismiss after sidebar fold shifted heatmap away from stationary pointer; texts=%q", tt.Texts())
	}

	// Re-hover near the right-most column, then shrink window so stationary pointer is outside the heatmap.
	heatAcc, ok = tt.AccessByRole(ui.RoleImage, msgs.HomeStatsHeatAria(msgs.HomeStatsRangeYear()))
	if !ok {
		t.Fatalf("missing heatmap element after fold")
	}
	heat = heatAcc.Bounds
	px = heat.X + heat.W - heatCell/2
	py = heat.Y + heatTop + heatCell/2
	tt.MoveTo(ui.Point{X: px, Y: py})
	tt.Frame()
	if !hasHeatTip() {
		t.Fatalf("expected heatTip to reopen on hover after fold")
	}

	tt.Resize(700, 800)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if hasHeatTip() {
		t.Errorf("expected heatTip to dismiss when heatmap shrank away from stationary pointer; texts=%q", tt.Texts())
	}
}
