package app

import (
	"cmp"
	"image"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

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
	h.connect()
	h.until("reading stats", func() bool {
		return h.statsLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
	})
	// The visual counters animate from zero, but accessible labels start at their final values.
	if !h.tt.HasText(zh.HomeStatsRangeRead(zh.HomeStatsRangeWeeks(34), 0)) || !h.tt.HasText(zh.HomeStatsWeekDoneAria(3)) {
		t.Fatalf("Unexpected initial text: %q", h.tt.Texts())
	}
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
