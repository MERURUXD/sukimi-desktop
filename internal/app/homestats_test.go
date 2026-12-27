package app

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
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
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// Fix the clock at the next Wednesday at 10:00 so fixtures land consistently on the first three days and the previous Sunday.
func statsHarness(t *testing.T) (*harness, time.Time) {
	t.Helper()
	h := homeHarness(t)
	act(func() { h.a.cfg.Home.Hidden = []string{"week", "downloads"} })()
	y, m, d := time.Now().Date()
	ahead := (int(time.Wednesday) - int(time.Now().Weekday()) + 7) % 7
	if ahead == 0 {
		ahead = 7
	}
	now := pinDay(h, time.Date(y, m, d+ahead, 0, 0, 0, 0, time.Local))
	at := func(daysAgo, hour int) int64 {
		return time.Date(now.Year(), now.Month(), now.Day()-daysAgo, hour, 0, 0, 0, time.Local).Unix()
	}
	set := func(manga, k int, read bool, last int, readAt int64) {
		h.fake.SetChapter(apitest.ChapterID(manga, k), apitest.Chapter{Order: k, Name: "第 " + strconv.Itoa(k) + " 话", PageCount: 10,
			Read: read, LastPage: last, LastReadAt: readAt})
	}
	set(1, 1, true, 9, at(0, 9))
	set(1, 2, true, 9, at(1, 20))
	set(2, 1, true, 9, at(2, 8))
	set(2, 2, false, 4, at(0, 9))
	set(3, 1, true, 9, at(3, 22))
	set(3, 2, false, 0, 0)
	return h, now
}

func (h *harness) statsLoaded() bool {
	return h.homeLoaded() && h.a.homePage.stats.loaded && !h.a.homePage.stats.loading
}

func statsMonth(now time.Time) int {
	n := 0
	for _, ago := range []int{0, 1, 2, 3} {
		if time.Date(now.Year(), now.Month(), now.Day()-ago, 12, 0, 0, 0, time.Local).Month() == now.Month() {
			n++
		}
	}
	return n
}

func TestHomeStatsFromFakeData(t *testing.T) {
	was := statsPage
	statsPage = 2
	t.Cleanup(func() { statsPage = was })
	h, now := statsHarness(t)
	h.connect()
	h.until("reading stats", func() bool {
		return h.statsLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
	})
	// At window width 1000, the card has the full 716-wide row and the heatmap fits 34 weeks.
	month := zh.HomeStatsMonthAriaMore(zh.HomeStatsMonthDone(int(now.Month())), statsMonth(now), statsMonth(now))
	for _, s := range []string{
		zh.HomeStatsBasis(),
		zh.HomeStatsWeekDoneAria(3),
		zh.HomeStatsWeekReadAria(2),
		zh.HomeStatsStreakAria(4),
		month,
		zh.HomeStatsRangeRead(zh.HomeStatsRangeWeeks(34), 4),
		zh.HomeStatsLess(),
		zh.HomeStatsMore(),
		zh.HomeStatsHeatAria(zh.HomeStatsRangeWeeks(34)),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("Reading Stats is missing %q; UI text: %q", s, h.tt.Texts())
		}
	}
	if n := h.fake.Requests("ReadStats"); n != 3 {
		t.Errorf("Fetched %d pages, want 3", n)
	}
	sum := h.a.homePage.stats.sum
	last := (home.HeatWeeks - 1) * 7
	if got := sum.Heat[last : last+7]; !slices.Equal(got, []int{1, 1, 1, -1, -1, -1, -1}) {
		t.Errorf("Unexpected last column: %v", got)
	}
}

func TestHomeStatsHiddenWithoutReads(t *testing.T) {
	h, _ := statsHarness(t)
	h.fake.Hidden = map[int]int64{}
	for m := 1; m <= 3; m++ {
		for k := 1; k <= 2; k++ {
			h.fake.Hidden[apitest.ChapterID(m, k)] = testerNow(h.tt).Add(time.Hour).Unix()
		}
	}
	h.connect()
	h.until("Home", h.statsLoaded)
	h.tt.Frame()
	if h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats())) {
		t.Errorf("Reading Stats was visible without reading records: %q", h.tt.Texts())
	}

	h, _ = statsHarness(t)
	h.fake.Hidden = map[int]int64{apitest.ChapterID(1, 1): testerNow(h.tt).Add(time.Hour).Unix()}
	h.connect()
	h.until("reading stats", func() bool { return h.statsLoaded() && h.tt.HasText(zh.HomeStatsWeekDoneAria(2)) })
	if !h.tt.HasText(zh.HomeStatsStreakAria(3)) {
		t.Errorf("After deleting today's record, the streak should end yesterday: %q", h.tt.Texts())
	}
}

func TestHomeStatsEmptyThenFailureShowsRetry(t *testing.T) {
	h, _ := statsHarness(t)
	h.fake.Hidden = map[int]int64{}
	for m := 1; m <= 3; m++ {
		for k := 1; k <= 2; k++ {
			h.fake.Hidden[apitest.ChapterID(m, k)] = testerNow(h.tt).Add(time.Hour).Unix()
		}
	}
	h.connect()
	h.until("Home", h.statsLoaded)

	h.fake.FailDownload("ReadStats", 1)
	act(h.a.homeStale)()
	h.until("retry button", func() bool { return h.statsLoaded() && h.tt.HasText(zh.HomeRetryStats()) })

	h.fake.Hidden = nil
	h.click(zh.HomeRetryStats())
	h.until("reading stats", func() bool { return h.statsLoaded() && h.tt.HasText(zh.HomeStatsWeekDoneAria(3)) })
}

func TestHomeStatsRefetches(t *testing.T) {
	h, now := statsHarness(t)
	h.connect()
	h.until("reading stats", func() bool { return h.statsLoaded() && h.tt.HasText(zh.HomeStatsStreakAria(4)) })

	before := h.fake.Requests("ReadStats")
	h.fake.SetChapter(apitest.ChapterID(3, 2), apitest.Chapter{Order: 2, Name: "第 2 话", PageCount: 10, Read: true, LastPage: 9,
		LastReadAt: now.Unix()})
	act(h.a.homeStale)()
	h.until("refetch", func() bool {
		return h.fake.Requests("ReadStats") > before && h.statsLoaded() &&
			h.tt.HasText(zh.HomeStatsWeekDoneAria(4)) && h.tt.HasText(zh.HomeStatsWeekReadAria(3))
	})

	before = h.fake.Requests("ReadStats")
	pinDay(h, now.AddDate(0, 0, 1))
	h.until("next day", func() bool {
		return h.fake.Requests("ReadStats") > before && h.statsLoaded() &&
			h.tt.HasText(zh.HomeStatsStreakAria(4)) && h.tt.HasText(zh.HomeStatsWeekDoneAria(4))
	})
	if got := h.a.homePage.stats.sum.Heat[(home.HeatWeeks-1)*7+3]; got != 0 {
		t.Errorf("Thursday has a count of %d, want 0 (elapsed day with no reading)", got)
	}
}

func TestHomeStatsNotFetchedWhileHidden(t *testing.T) {
	h, _ := statsHarness(t)
	h.a.cfg.Home.Hidden = append(h.a.cfg.Home.Hidden, "stats")
	h.connect()
	h.until("Home", func() bool { return h.homeLoaded() && !h.a.homePage.loading })
	act(h.a.homeStale)()
	h.until("refetch", func() bool { return h.homeLoaded() && !h.a.homePage.loading })
	h.tt.Advance(time.Second)
	if n := h.fake.Requests("ReadStats"); n != 0 {
		t.Fatalf("Reading stats were fetched %d times while hidden", n)
	}
	act(func() { h.a.cfg.Home.Hidden = []string{"week", "downloads"} })()
	h.until("add back", func() bool { return h.statsLoaded() && h.tt.HasText(zh.HomeStatsWeekDoneAria(3)) })
	if n := h.fake.Requests("ReadStats"); n != 1 {
		t.Errorf("Reading stats fetches after restoration: got %d, want 1", n)
	}
}

func TestHomeStatsEnterRollsOnce(t *testing.T) {
	h, _ := statsHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	// The card shows, and its entrance starts, as soon as the history arrives, whatever the rest of Home is still loading.
	// Keep recent reads back so that waiting for all of Home here would always see an entrance already under way.
	release := h.fake.Hold("RecentReads")
	defer release()
	h.connect()
	h.until("the first frame of the stats card", func() bool {
		return h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
	})
	// The visual counters animate from zero, but accessible labels start at their final values.
	if !h.tt.HasText(zh.HomeStatsRangeRead(zh.HomeStatsRangeWeeks(34), 0)) || !h.tt.HasText(zh.HomeStatsWeekDoneAria(3)) {
		t.Fatalf("Unexpected initial text: %q", h.tt.Texts())
	}
	release()
	h.until("the rest of Home", h.statsLoaded)
	h.tt.Advance(2 * time.Second)
	if !h.tt.HasText(zh.HomeStatsRangeRead(zh.HomeStatsRangeWeeks(34), 4)) {
		t.Fatalf("Unexpected text after the entrance animation: %q", h.tt.Texts())
	}
	h.tt.Frame()
	if h.tt.FrameRequested() {
		t.Error("Frames were still requested after the entrance animation ended")
	}
	before := h.fake.Requests("ReadStats")
	act(h.a.homeStale)()
	h.until("refetch", func() bool { return h.fake.Requests("ReadStats") > before && h.statsLoaded() })
	if !h.tt.HasText(zh.HomeStatsRangeRead(zh.HomeStatsRangeWeeks(34), 4)) {
		t.Errorf("Refetch replayed the count-up animation from 0: %q", h.tt.Texts())
	}
}

func TestHomeStatsWidthRules(t *testing.T) {
	// Check the design's card variant at several outer widths: counter count, heatmap weeks, and whether Most Read fits on the right.
	for _, c := range []struct {
		card    float32
		figures int
		weeks   int
		side    bool
	}{
		{398, 3, 17, false},
		{568, 4, 26, false},
		{576, 4, 27, false},
		{808, 5, 39, false},
		{816, 5, 39, false},
		{1156, 6, 53, false},
		{1636, 6, 53, true},
	} {
		inner := c.card - 2*homeCardPad
		if got := statsFigures(c.card); got != c.figures {
			t.Errorf("Card width %v: got %d numeric metrics, want %d", c.card, got, c.figures)
		}
		if got := heatWeeks(inner); got != c.weeks {
			t.Errorf("Card width %v: got %d weeks, want %d", c.card, got, c.weeks)
		}
		if got := statsSide(inner); got != c.side {
			t.Errorf("Card width %v: most-read metric visibility = %v, want %v", c.card, got, c.side)
		}
	}
}
func TestHomeModuleOrderPlacesStatsAndDownloads(t *testing.T) {
	ids := homeDefaults().Order
	if want := []string{"continue", "week", "month", "stats", "stale", "later", "random", "downloads"}; !slices.Equal(ids, want) {
		t.Fatalf("Unexpected default order: %v", ids)
	}
	got := home.Normalize(home.Layout{Order: []string{"week", "random", "stale", "later"}}, homeDefaults())
	if want := []string{"continue", "week", "month", "stats", "random", "downloads", "stale", "later"}; !slices.Equal(got.Order, want) {
		t.Errorf("Order after filling in missing modules: %v, want %v", got.Order, want)
	}
	if want := []string{"month"}; !slices.Equal(got.Hidden, want) {
		t.Errorf("Hidden modules = %v, want %v", got.Hidden, want)
	}
}

// Set SUKIMI_HOME_PERF=1 to enable the performance benchmark.
func TestHomeStatsFetchSize(t *testing.T) {
	if os.Getenv("SUKIMI_HOME_PERF") == "" {
		t.Skip("Run only when measuring fetch duration")
	}
	h := homeHarness(t)
	act(func() { h.a.cfg.Home.Hidden = []string{"week", "downloads"} })()
	h.fake.Mangas, h.fake.Chapters = 100, 50
	now := testerNow(h.tt)
	for m := 1; m <= 100; m++ {
		for k := 1; k <= 50; k++ {
			i := (m-1)*50 + k
			at := now.Add(-time.Duration(i%371)*24*time.Hour - time.Duration(i%13)*time.Hour).Unix()
			h.fake.SetChapter(apitest.ChapterID(m, k), apitest.Chapter{Order: k, Name: "第 " + strconv.Itoa(k) + " 话", PageCount: 20,
				Read: i%5 != 0, LastPage: 19, LastReadAt: at})
		}
	}
	h.tt.Resize(float32(1280), float32(900))
	start := time.Now()
	h.connect()
	h.until("reading stats", func() bool { return h.statsLoaded() })
	t.Logf("From connection to complete stats: %d chapters, %d pages (%d per page), %.0f ms", len(h.a.homePage.stats.reads), h.fake.Requests("ReadStats"), statsPage,
		float64(time.Since(start).Microseconds())/1000)
	var ms []float64
	for range 5 {
		before, start := h.fake.Requests("ReadStats"), time.Now()
		act(h.a.homeStale)()
		h.until("refetch", func() bool { return h.fake.Requests("ReadStats") > before && h.statsLoaded() })
		ms = append(ms, float64(time.Since(start).Microseconds())/1000)
	}
	t.Logf("Five refetches after homeStale: %v ms", ms)
	start = time.Now()
	for range 20 {
		h.a.homePage.stats.rev++
		h.a.homeStatsSum(h.a.homePage)
	}
	t.Logf("Compute stats once (%d chapters): %.2f ms", len(h.a.homePage.stats.reads), float64(time.Since(start).Microseconds())/1000/20)
}

// Set SUKIMI_UI_ARTIFACTS to an output directory to export the card at design widths and one hovered-overlay shot.
func TestHomeStatsVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	for _, c := range []struct {
		name  string
		w     int
		full  bool
		dark  bool
		hover bool
	}{
		{"stats-860.png", 860, false, false, false},
		{"stats-1100-half.png", 1100, false, false, false},
		{"stats-1100-full-dark.png", 1100, true, true, false},
		{"stats-1440-half-dark.png", 1440, false, true, false},
		{"stats-1440-full.png", 1440, true, false, false},
		{"stats-1920-full.png", 1920, true, false, false},
		{"stats-1920-full-dark.png", 1920, true, true, false},
		{"stats-hover.png", 1440, true, false, true},
	} {
		h := homeHarness(t)
		if err := useDemoData(h.fake, cmp.Or(os.Getenv("SUKIMI_DEMO_DATA"), demoDataDir)); err != nil {
			t.Skip("Demo assets are unavailable:", err)
		}
		h.a.cfg.Home.Hidden = []string{"continue", "week", "stale", "later", "random", "downloads"}
		if c.full {
			h.a.cfg.Home = home.SetSpan(h.a.cfg.Home, homeDefaults(), "stats", home.Full)
		}
		h.fake.Chapters = 12
		// Move to Wednesday so the final column has four empty cells below today.
		y, mo, d := testerNow(h.tt).Date()
		now := pinDay(h, time.Date(y, mo, d+(int(time.Wednesday)-int(testerNow(h.tt).Weekday())+6)%7+1, 0, 0, 0, 0, time.Local))
		seed := uint32(7)
		next := func(n int) int {
			seed = seed*1664525 + 1013904223
			return int(seed>>8) % n
		}
		for m := 1; m <= h.fake.Mangas; m++ {
			for k := 1; k <= h.fake.Chapters; k++ {
				ago := next(371)
				if next(3) == 0 {
					ago = next(30)
				}
				h.fake.SetChapter(apitest.ChapterID(m, k), apitest.Chapter{Order: k, Name: "第 " + strconv.Itoa(k) + " 话", PageCount: 20,
					Read: next(6) != 0, LastPage: 19, LastReadAt: now.Add(-time.Duration(ago)*24*time.Hour - time.Duration(next(10))*time.Hour).Unix()})
			}
		}
		h.tt.Resize(float32(c.w), float32(700))
		h.tt.SetDark(c.dark)
		h.connect()
		h.until("reading stats", func() bool {
			return h.statsLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
		})
		h.until("cover in stats", func() bool {
			s := h.a.homePage.stats.sum
			top := make([]int, len(s.Top))
			for i, w := range s.Top {
				top[i] = w.Manga
			}
			week := func(id int) []int { return s.WeekSources[id] }
			for i, ids := range [][]int{s.WeekWorks, top} {
				works, _ := h.a.statWorks(ids, []func(int) []int{week, countSources(s.Top)}[i], 3)
				for _, m := range works {
					if h.a.cover(m) == nil {
						return false
					}
				}
			}
			return true
		})
		h.tt.Advance(2 * time.Second)
		if c.hover {
			heat, ok := h.tt.Find(zh.HomeStatsHeatAria(zh.HomeStatsRangeYear()))
			if !ok {
				t.Fatalf("Heatmap not found: %q", h.tt.Texts())
			}
			// Sample the third row of the third column from the right.
			h.tt.MoveTo(ui.Point{X: heat.X + heat.W - 2*heatStep - heatCell/2, Y: heat.Y + heatTop + 2*heatStep + heatCell/2})
			h.tt.Advance(time.Second)
		} else {
			h.tt.MoveTo(ui.Point{X: 1, Y: 699})
		}
		h.tt.Advance(time.Second)
		setForTest(t, &glassShaderOnCPU, true)
		saveShot(t, h, c.name)
		setForTest(t, &glassShaderOnCPU, false)
	}
}

// Columns start on Monday. Hover on rows labeled 「一」「三」「五」 to get Monday, Wednesday, and Friday dates.
func TestHomeStatsWeekdayLabelsMatchRows(t *testing.T) {
	h, _ := statsHarness(t)
	h.tt.Resize(testerW, 900) // The pointer cannot reach the lower half of the heatmap at the default window size.
	h.connect()
	h.until("reading stats", func() bool {
		return h.statsLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
	})
	h.tt.Advance(5 * time.Second)
	heat, ok := h.tt.Find(zh.HomeStatsHeatAria(zh.HomeStatsRangeWeeks(34)))
	if !ok {
		t.Fatalf("Heatmap not found; UI text: %q", h.tt.Texts())
	}
	for _, day := range []string{"一", "三", "五"} {
		label, ok := h.tt.Find(day)
		if !ok {
			t.Fatalf("Missing weekday label %q", day)
		}
		h.tt.MoveTo(ui.Point{X: heat.X + heat.W - heatStep - heatCell/2, Y: label.Y + label.H/2})
		h.tt.Advance(time.Second)
		want := "周" + day
		hit := false
		for _, s := range h.tt.Texts() {
			if strings.Contains(s, " 日 "+want) {
				hit = true
			}
		}
		if !hit {
			t.Errorf("Hovering over row %s did not show %s: %q", day, want, h.tt.Texts())
		}
	}
}

// Hovering a tile and then leaving should animate its growth and shrinkage, not snap.
func TestHomeStatsHeatCellGrowsOnHover(t *testing.T) {
	heavyTest(t)
	h, _ := statsHarness(t)
	h.tt.Resize(testerW, 900)
	h.connect()
	h.until("reading stats", func() bool {
		return h.statsLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
	})
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Advance(5 * time.Second)
	heat, ok := h.tt.Find(zh.HomeStatsHeatAria(zh.HomeStatsRangeWeeks(34)))
	if !ok {
		t.Fatalf("Heatmap not found; UI text: %q", h.tt.Texts())
	}
	// Wednesday is the third row in the last column. At full scale it extends about 3.6 into the 3-unit gap on the left.
	// The spring travels about one pixel per frame: a point three units out is initially uncovered on entry, while one unit out remains covered just after exit.
	cell := ui.Point{X: heat.X + heat.W - heatCell/2, Y: heat.Y + heatTop + 2*heatStep + heatCell/2}
	gapIn := func(img *image.RGBA, far bool) [4]uint8 {
		k := float32(img.Bounds().Dx()) / testerW
		x := cell.X - heatCell/2 - 0.5
		if far {
			x = cell.X - heatCell/2 - heatGap + 0.5
		}
		c := img.RGBAAt(int(x*k), int(cell.Y*k))
		return [4]uint8{c.R, c.G, c.B, c.A}
	}
	gap := func(far bool) [4]uint8 {
		return gapIn(h.tt.Image(), far)
	}
	bare := gap(true)
	h.tt.MoveTo(cell)
	h.tt.Frame()
	if got := gap(true); got != bare {
		t.Errorf("Cell reached full size on the first hover frame: gap %v, originally %v", got, bare)
	}
	h.tt.Advance(time.Second)
	fullImg := h.tt.Image()
	full := gapIn(fullImg, true)
	if full == bare || gapIn(fullImg, false) != full {
		t.Fatalf("Hovered cell did not grow: gaps %v / %v, originally %v", full, gapIn(fullImg, false), bare)
	}
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Frame()
	if got := gap(false); got == bare {
		t.Errorf("Cell snapped back on the first frame after pointer exit: adjacent gap %v, originally %v", got, bare)
	}
	h.tt.Advance(time.Second)
	if got := gap(false); got != bare {
		t.Errorf("Cell did not shrink back after pointer exit: gap %v, originally %v", got, bare)
	}
}

func newHomeStatsPerfHarness(tb testing.TB, width, height, scale float32, reduceMotion, fullSpan bool) (*app, *ui.Tester, time.Time) {
	tb.Helper()
	resetEpoch()
	now := time.Date(2026, time.July, 15, 10, 0, 0, 0, time.Local) // Wednesday
	cfg := loadConfig(tb.TempDir())
	cfg.Home.Hidden = []string{"continue", "week", "month", "stale", "later", "random", "downloads"}
	if fullSpan {
		cfg.Home = home.SetSpan(cfg.Home, homeDefaults(), "stats", home.Full)
	}
	a := newApp(cfg, &backend.MemoryTokens{}, func(func()) {})
	tb.Cleanup(func() { stopApp(a) })
	a.screen = screenMain
	a.section = sectionHome
	a.landing = sectionHome
	a.nsfwRevealed = true
	a.now = now
	a.reduceMotion = reduceMotion
	a.offlineRoot = tb.TempDir()
	a.shell.locale = func() string { return "zh-Hans" }

	// Build 12 synthetic works x 8 chapters = 96 reads covering today, this week, this month, and the past year.
	const workCount = 12
	const chapCount = 8
	var reads []statRead
	for m := 1; m <= workCount; m++ {
		bmp := solidBitmap(24, 32, color.RGBA{
			R: uint8(50 + m*15),
			G: uint8(90 + (m*23)%130),
			B: uint8(140 + (m*17)%100),
			A: 255,
		})
		mg := &manga{
			id:        m,
			title:     fmt.Sprintf("虚构统计作品 %02d", m),
			image:     bmp,
			requested: true,
		}
		a.mangas = append(a.mangas, mg)
		for k := 1; k <= chapCount; k++ {
			var daysAgo int
			switch {
			case m <= 4 && k <= 2:
				// Recent 7 days so WeekDone, WeekWorks (>=3), Streak, MonthDone, and Top are populated.
				daysAgo = (m + k) % 7
			case m <= 6 && k <= 5:
				// Within last 30 days so statsTop has 3+ works with distinct counts.
				daysAgo = (m*3 + k*4) % 28
			default:
				// Distributed across the past year.
				daysAgo = ((m-1)*chapCount + k) * 37 % 350
			}
			at := time.Date(now.Year(), now.Month(), now.Day()-daysAgo, 9+(k%10), 0, 0, 0, time.Local).Unix()
			reads = append(reads, statRead{
				StatRead: home.StatRead{Manga: m, At: at, Read: true},
			})
		}
	}
	a.homePage = &homePage{
		gen:    1,
		loaded: true,
		week:   homeWeek{want: home.Since(now, false), loaded: true},
		stats: homeStats{
			reads:   reads,
			gen:     1,
			loaded:  true,
			rev:     1,
			enterAt: now,
		},
	}

	tt := ui.NewTesterWith(a.view, width, height, ui.TesterOptions{
		Now:         now,
		Preferences: ui.Preferences{TextScale: 1, ReduceMotion: reduceMotion},
	})
	tt.SetScale(scale)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	return a, tt, now
}

func saveHomeStatsShot(t *testing.T, dir, name string, img *image.RGBA) {
	t.Helper()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", name, err)
	}
}

func TestHomeStatsEnterRollSinksToLeaves(t *testing.T) {
	heavyTest(t)
	shotDir := os.Getenv("SUKIMI_HOMESTATS_SHOTS_DIR")

	for _, tc := range []struct {
		name      string
		width     float32
		scale     float32
		fullSpan  bool
		wantSide  bool
		wantWeeks int
	}{
		{name: "1280x800_2x", width: 1280, scale: 2, fullSpan: true, wantSide: false, wantWeeks: 49},
		{name: "1280x800_1x", width: 1280, scale: 1, fullSpan: true, wantSide: false, wantWeeks: 49},
		{name: "1720x800_2x_side", width: 1720, scale: 2, fullSpan: true, wantSide: true, wantWeeks: home.HeatWeeks},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 1. ReduceMotion=false: entrance animation runs across 50 frames with 0 Remakes and 0 Made.
			a, tt, _ := newHomeStatsPerfHarness(t, tc.width, 800, tc.scale, false, tc.fullSpan)
			defer tt.Close()

			sum := a.homeStatsSum(a.homePage)
			if !sum.Any || sum.WeekDone == 0 || len(sum.WeekWorks) < 3 || len(sum.Top) < 3 {
				t.Fatalf("fixture incomplete: any=%v weekDone=%d weekWorks=%d top=%d", sum.Any, sum.WeekDone, len(sum.WeekWorks), len(sum.Top))
			}
			if tc.wantSide {
				if !tt.HasText(zh.HomeStatsTop()) {
					t.Fatalf("expected statsTop visible at width %v; texts=%q", tc.width, tt.Texts())
				}
				if !tt.HasText("虚构统计作品 06") {
					t.Fatalf("expected statsTop work rows visible at width %v; texts=%q", tc.width, tt.Texts())
				}
			}

			span := zh.HomeStatsRangeWeeks(tc.wantWeeks)
			if tc.wantWeeks == home.HeatWeeks {
				span = zh.HomeStatsRangeYear()
			}
			from := (home.HeatWeeks - tc.wantWeeks) * 7
			wantTotal := sum.Done(from)

			// Keyframe roll == 0 (at t=0, before enterRollAt=120ms).
			saveHomeStatsShot(t, shotDir, tc.name+"-roll0.png", tt.Image())
			if !tt.HasText(zh.HomeStatsRangeRead(span, 0)) {
				t.Errorf("roll=0: expected range read count 0 (%q); texts=%q", zh.HomeStatsRangeRead(span, 0), tt.Texts())
			}

			beforeRemakes := len(tt.Remakes())
			beforeMade := tt.Stats().Made

			// Step 50 entrance frames (16ms each via Frame -> 800ms total across the active roll window).
			// At frame 18 (t=304ms, 184ms into 900ms roll), statsEase(184/900) ≈ 0.50.
			midCount := -1
			for f := range 50 {
				tt.Frame()
				if f == 18 {
					saveHomeStatsShot(t, shotDir, tc.name+"-roll05.png", tt.Image())
					for n := 1; n < wantTotal; n++ {
						if tt.HasText(zh.HomeStatsRangeRead(span, n)) {
							midCount = n
							break
						}
					}
				}
			}
			if midCount <= 0 || midCount >= wantTotal {
				t.Errorf("roll≈0.5: expected intermediate range read count in (0, %d), got %d", wantTotal, midCount)
			}

			remakes := countRemakesSince(tt, beforeRemakes)
			made := tt.Stats().Made - beforeMade
			if remakes != 0 {
				t.Errorf("reduceMotion=false 50 entrance frames: got %d Remakes, want 0", remakes)
			}
			if made != 0 {
				t.Errorf("reduceMotion=false 50 entrance frames: got %d Made nodes (%.2f/f), want 0", made, float64(made)/50.0)
			}

			// Finish entrance and verify roll == 1 final state and zero residual frames.
			tt.Advance(600 * time.Millisecond)
			saveHomeStatsShot(t, shotDir, tc.name+"-roll1.png", tt.Image())
			if !tt.HasText(zh.HomeStatsRangeRead(span, wantTotal)) {
				t.Errorf("roll=1: expected final range read count %d (%q); texts=%q", wantTotal, zh.HomeStatsRangeRead(span, wantTotal), tt.Texts())
			}
			tt.Frame()
			if tt.FrameRequested() {
				t.Errorf("frames still requested after entrance animation ended")
			}

			// Resize across width tier after entrance finished must not replay roll from 0.
			altW := float32(960)
			if tc.width < 1300 {
				altW = 1720
			}
			tt.Resize(altW, 800)
			tt.Frame()
			if tt.HasText(zh.HomeStatsRangeRead(zh.HomeStatsRangeYear(), 0)) || tt.HasText(zh.HomeStatsRangeRead(span, 0)) {
				t.Errorf("resize after entrance replayed roll from 0; texts=%q", tt.Texts())
			}

			checkReactiveInvariants(t, tt)

			// 2. ReduceMotion=true: immediately at final state with 0 Remakes, 0 Made, and no frames requested.
			_, ttRM, _ := newHomeStatsPerfHarness(t, tc.width, 800, tc.scale, true, tc.fullSpan)
			defer ttRM.Close()
			saveHomeStatsShot(t, shotDir, tc.name+"-reduce-motion.png", ttRM.Image())
			if !ttRM.HasText(zh.HomeStatsRangeRead(span, wantTotal)) {
				t.Errorf("reduceMotion=true: expected immediate final count %d (%q); texts=%q", wantTotal, zh.HomeStatsRangeRead(span, wantTotal), ttRM.Texts())
			}
			rmRemakes := len(ttRM.Remakes())
			rmMade := ttRM.Stats().Made
			for range 50 {
				ttRM.Frame()
			}
			if got := countRemakesSince(ttRM, rmRemakes); got != 0 {
				t.Errorf("reduceMotion=true 50 frames: got %d Remakes, want 0", got)
			}
			if got := ttRM.Stats().Made - rmMade; got != 0 {
				t.Errorf("reduceMotion=true 50 frames: got %d Made nodes, want 0", got)
			}
			if ttRM.FrameRequested() {
				t.Errorf("reduceMotion=true: unexpected FrameRequested")
			}
			checkReactiveInvariants(t, ttRM)
		})
	}
}

func BenchmarkHomeStatsEnterOffscreen(b *testing.B) {
	const framesPerRound = 50
	const rounds = 3
	for _, tc := range []struct {
		name         string
		width        float32
		reduceMotion bool
	}{
		{name: "1280x800_2x_motion", width: 1280, reduceMotion: false},
		{name: "1280x800_2x_reduceMotion", width: 1280, reduceMotion: true},
		{name: "1720x800_2x_side_motion", width: 1720, reduceMotion: false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var totalRemakes int
			var totalMade int
			var totalAlloc uint64
			var totalMallocs uint64
			durations := make([]time.Duration, 0, rounds*framesPerRound)

			for range rounds {
				_, tt, _ := newHomeStatsPerfHarness(b, tc.width, 800, 2, tc.reduceMotion, true)
				// Advance past enterRollAt (120ms) so all 50 measured frames are inside the active roll window.
				if !tc.reduceMotion {
					tt.Advance(enterRollAt - 16*time.Millisecond)
				}
				beforeRemakes := len(tt.Remakes())
				beforeMade := tt.Stats().Made
				runtime.GC()
				var m0, m1 runtime.MemStats
				runtime.ReadMemStats(&m0)

				for range framesPerRound {
					t0 := time.Now()
					tt.Frame()
					durations = append(durations, time.Since(t0))
				}

				runtime.ReadMemStats(&m1)
				totalRemakes += len(tt.Remakes()) - beforeRemakes
				totalMade += tt.Stats().Made - beforeMade
				if m1.TotalAlloc >= m0.TotalAlloc {
					totalAlloc += m1.TotalAlloc - m0.TotalAlloc
				}
				if m1.Mallocs >= m0.Mallocs {
					totalMallocs += m1.Mallocs - m0.Mallocs
				}
				tt.Close()
			}

			slices.Sort(durations)
			n := len(durations)
			p50 := durations[n/2]
			p95 := durations[(n*95)/100]
			maxD := durations[n-1]
			b.ReportMetric(float64(totalRemakes)/float64(n), "remakes/f")
			b.ReportMetric(float64(totalMade)/float64(n), "made/f")
			b.ReportMetric(float64(totalAlloc)/float64(n)/1024.0, "KiB/f")
			b.ReportMetric(float64(totalMallocs)/float64(n), "allocs/f")
			b.ReportMetric(float64(p50.Microseconds())/1000.0, "p50_ms")
			b.ReportMetric(float64(p95.Microseconds())/1000.0, "p95_ms")
			b.ReportMetric(float64(maxD.Microseconds())/1000.0, "max_ms")
		})
	}
}
